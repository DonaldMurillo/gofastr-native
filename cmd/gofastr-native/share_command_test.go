package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func noInterfaces() ([]shareIface, error) { return nil, nil }

func writeShareFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeIPA(t *testing.T, plist string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Notes.ipa")
	writeZip(t, p, map[string]string{
		"Payload/Notes.app/Info.plist":                     plist,
		"Payload/Notes.app/Notes":                          "bin",
		"Payload/Notes.app/embedded.mobileprovision":       string(newFakeProfile("dev.example.notes").xml()),
		"Payload/Notes.app/PlugIns/Share.appex/Info.plist": "<plist/>",
	})
	return p
}

const notesPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>dev.example.notes</string>
	<key>UIDeviceFamily</key>
	<array><integer>1</integer></array>
	<key>CFBundleShortVersionString</key>
	<string>1.2.0</string>
	<key>CFBundleVersion</key>
	<string>12</string>
	<key>NSExtension</key>
	<dict><key>CFBundleVersion</key><string>nested-must-not-win</string></dict>
	<key>CFBundleDisplayName</key>
	<string>Notes &amp; Co</string>
</dict>
</plist>`

// mustPrepareShare fails the test, rather than return a nil server, when
// prepareShare refuses the options.
func mustPrepareShare(t *testing.T, o shareOptions) *shareServer {
	t.Helper()
	srv, _, err := prepareShare(o, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	return srv
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestShareBuildDirectory(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed APK"))
	dir := filepath.Dir(apk)
	if err := os.Mkdir(filepath.Join(dir, "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Notes.aab", "Other.ipa", "private.key", "work/unsigned.apk"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("private"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(buildhistory.Env, filepath.Join(t.TempDir(), "builds.jsonl"))
	a := app{Name: "Notes & <More>", ID: "dev.example.notes", Version: "1.5.2", VersionCode: 18}
	recordBuild("build", "android-device", a, apk, "", io.Discard)
	for _, platform := range []string{"android", "android-device"} {
		s := mustPrepareShare(t, shareOptions{platform: platform, out: dir, host: "127.0.0.1"})
		page := get(t, s, "GET", s.pageURL())
		if page.Code != 200 || page.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("page %d %v", page.Code, page.Header())
		}
		for _, want := range []string{"Notes &amp; &lt;More&gt;", a.ID, "1.5.2 (18)", sha256Hex("signed APK")} {
			if !strings.Contains(page.Body.String(), want) {
				t.Errorf("page lacks %q:\n%s", want, page.Body)
			}
		}
		if rec := get(t, s, "GET", s.fileURL()); rec.Body.String() != "signed APK" {
			t.Errorf("%s: served %q", platform, rec.Body)
		}
		for _, path := range []string{"..", "%2e%2e/Notes.apk", "..%2fprivate.key", "work%5Cunsigned.apk", "/Notes.apk", "work/unsigned.apk", "private.key", "Notes.aab", "Other.ipa"} {
			if rec := get(t, s, "GET", s.pageURL()+path); rec.Code != 404 {
				t.Errorf("GET %s = %d", path, rec.Code)
			}
		}
	}
	if err := os.WriteFile(apk, []byte("rebuild"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := mustPrepareShare(t, shareOptions{platform: "android", out: dir, host: "127.0.0.1"}); s.meta.ID != "" {
		t.Errorf("used stale history: %+v", s.meta)
	}
	if err := os.WriteFile(filepath.Join(dir, "Other.apk"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		opts shareOptions
		want string
	}{
		{shareOptions{platform: "android", out: dir}, "multiple .apk"},
		{shareOptions{platform: "ios-device", out: t.TempDir()}, "no .ipa"},
		{shareOptions{platform: "ios-sim", out: dir}, "--platform"},
		{shareOptions{platform: "android"}, "--out"},
		{shareOptions{out: dir}, "--platform"},
		{shareOptions{file: apk, platform: "android", out: dir}, "either --file"},
	} {
		if _, err := tc.opts.artifact(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: got %v, want %q", tc.opts, err, tc.want)
		}
	}
}

func TestShareRejectsArtifactSymlink(t *testing.T) {
	target := writeShareFile(t, "secret.txt", []byte("private"))
	dir := t.TempDir()
	link := filepath.Join(dir, "Notes.apk")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, o := range []shareOptions{{platform: "android", out: dir}, {file: link}} {
		o.host = "127.0.0.1"
		if _, _, err := prepareShare(o, noInterfaces); err == nil {
			t.Errorf("accepted symlink: %+v", o)
		}
	}
}

func TestShareOneTime(t *testing.T) {
	ipa := writeIPA(t, notesPlist)
	o := shareOptions{platform: "ios-device", out: filepath.Dir(ipa), host: "127.0.0.1", baseURL: "https://app.example.test", oneTime: true, token: "abcDEF0123456789_-"}
	s := mustPrepareShare(t, o)
	if s.pageURL() != o.baseURL+"/"+o.token+"/" {
		t.Fatal(s.pageURL())
	}
	for _, tc := range []struct {
		method, url string
		status      int
	}{
		{"GET", o.baseURL + "/wrongDEF0123456789/Notes.ipa", 404},
		{"GET", s.pageURL() + "../Notes.ipa", 404},
		{"POST", s.fileURL(), 404},
		{"GET", s.pageURL(), 200},
		{"GET", s.manifestURL(), 200},
		{"HEAD", s.fileURL(), 200},
	} {
		if rec := get(t, s, tc.method, tc.url); rec.Code != tc.status {
			t.Errorf("%s %s = %d", tc.method, tc.url, rec.Code)
		}
	}
	const clients = 12
	results := make(chan *httptest.ResponseRecorder, clients)
	for range clients {
		go func() {
			req := httptest.NewRequest("GET", s.fileURL(), nil)
			req.Header.Set("Range", "bytes=0-1")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			results <- rec
		}()
	}
	success := 0
	for range clients {
		rec := <-results
		if rec.Code == 200 && int64(rec.Body.Len()) == s.meta.Size && rec.Header().Get("Accept-Ranges") == "none" {
			success++
		} else if rec.Code != 404 {
			t.Errorf("unexpected response %d, %d bytes", rec.Code, rec.Body.Len())
		}
	}
	if success != 1 || s.downloads.Load() != 1 {
		t.Fatalf("%d successful requests, %d downloads", success, s.downloads.Load())
	}
	for _, target := range []string{s.pageURL(), s.manifestURL(), s.fileURL()} {
		if rec := get(t, s, "GET", target); rec.Code != 404 {
			t.Errorf("used token accepted at %s", target)
		}
	}
	for _, token := range []string{"short", "../unsafe-token-path", "invalid token value", strings.Repeat("x", 129)} {
		o.token = token
		if _, _, err := prepareShare(o, noInterfaces); err == nil || !strings.Contains(err.Error(), "--token") {
			t.Errorf("token %q: %v", token, err)
		}
	}
}

func TestShareIPAProfiles(t *testing.T) {
	p := newFakeProfile("dev.example.notes")
	p.getTaskAllow = false
	for _, tc := range []struct {
		name   string
		change func(*fakeProfile)
		want   string
	}{
		{"ad hoc", func(*fakeProfile) {}, ""},
		{"App Store", func(p *fakeProfile) { p.devices = nil }, "app-store"},
		{"enterprise", func(p *fakeProfile) { p.allDevices = true }, "enterprise"},
		{"expired", func(p *fakeProfile) { p.expiry = time.Now().Add(-time.Hour) }, "expired"},
		{"another app", func(p *fakeProfile) { p.appID += ".other" }, "does not cover"},
	} {
		profile := p
		tc.change(&profile)
		ipa := writeOrderedZip(t, "Notes.ipa", [][2]string{
			{"Payload/Notes.app/Info.plist", notesPlist},
			{"Payload/Notes.app/embedded.mobileprovision", "\x00\x01" + string(profile.xml()) + "\x00\xff"},
		})
		_, _, err := prepareShare(shareOptions{file: ipa, host: "127.0.0.1", baseURL: "https://example.test"}, noInterfaces)
		if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
	ipa := writeOrderedZip(t, "Notes.ipa", [][2]string{
		{"Payload/Notes.app/Info.plist", notesPlist},
		{"Payload/Other.app/embedded.mobileprovision", string(p.xml())},
	})
	if _, err := ipaInfoPlist(ipa); err == nil || !strings.Contains(err.Error(), "embedded") {
		t.Fatalf("another bundle's profile: %v", err)
	}
}

func TestShareServesOnlyTheTokenisedAPK(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("PK fake apk"))
	srv, listen, err := prepareShare(shareOptions{file: apk, host: "192.168.1.20", port: 8787}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	if listen != "192.168.1.20:8787" || !strings.HasPrefix(srv.pageURL(), "http://192.168.1.20:8787/"+srv.token+"/") || len(srv.token) != 32 {
		t.Fatalf("listen %s, page %s", listen, srv.pageURL())
	}
	var log bytes.Buffer
	srv.log = &log
	prefix := "/" + srv.token + "/"

	page := get(t, srv, "GET", prefix)
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, `href="`+srv.fileURL()+`"`) || !strings.Contains(body, "Install unknown apps") || !strings.Contains(body, srv.meta.SHA256) {
		t.Fatalf("page %d:\n%s", page.Code, body)
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("page CSP = %q", csp)
	}
	if page.Header().Get("X-Content-Type-Options") != "nosniff" || page.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("page headers %v", page.Header())
	}

	file := get(t, srv, "GET", prefix+"Notes.apk")
	if file.Code != 200 || file.Body.String() != "PK fake apk" || file.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		file.Header().Get("Content-Disposition") != `attachment; filename="Notes.apk"` || file.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("file %d %v %q", file.Code, file.Header(), file.Body.String())
	}
	if !strings.Contains(log.String(), "download 1: Notes.apk to 192.0.2.1") {
		t.Errorf("download not logged: %q", log.String())
	}

	for _, target := range []string{
		"/", "/Notes.apk", "/" + strings.Repeat("0", 32) + "/Notes.apk", prefix + "manifest.plist",
		prefix + "../Notes.apk", prefix + "x/../Notes.apk", prefix + "other.apk", prefix + "Notes.apk/", "/" + srv.token,
	} {
		if rec := get(t, srv, "GET", target); rec.Code != 404 {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
	if rec := get(t, srv, "POST", prefix+"Notes.apk"); rec.Code != 404 {
		t.Errorf("POST = %d", rec.Code)
	}
	if rec := get(t, srv, "HEAD", prefix+"Notes.apk"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d bytes", rec.Code, rec.Body.Len())
	}
	req := httptest.NewRequest("GET", prefix+"Notes.apk", nil)
	req.Header.Set("Range", "bytes=3-6")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 206 || rec.Body.String() != "fake" {
		t.Errorf("range = %d %q", rec.Code, rec.Body.String())
	}
	if srv.downloads.Load() != 1 {
		t.Errorf("HEAD or a range request counted as a download: %d", srv.downloads.Load())
	}
}

func TestShareUsesAMatchingReleaseReport(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed"))
	sum, err := fileSHA256(apk)
	if err != nil {
		t.Fatal(err)
	}
	report := func(sha string) {
		rep := releaseReport{Name: "Native Notes", ID: "dev.example.notes", Version: "1.4.0", BuildNumber: 12, Artifacts: []reportArtifact{{Name: "Notes.apk", SHA256: sha}}}
		b, _ := json.Marshal(rep)
		if err := os.WriteFile(filepath.Join(filepath.Dir(apk), "release-report.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report(sum)
	srv, _, err := prepareShare(shareOptions{file: apk, host: "10.0.0.5"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	if m := srv.meta; m.Title != "Native Notes" || m.ID != "dev.example.notes" || m.Version != "1.4.0" || m.BuildNumber != "12" {
		t.Fatalf("meta %+v", m)
	}
	body := get(t, srv, "GET", "/"+srv.token+"/").Body.String()
	if !strings.Contains(body, "1.4.0 (12)") || !strings.Contains(body, "dev.example.notes") {
		t.Errorf("page lacks the report's version:\n%s", body)
	}

	report(strings.Repeat("a", 64)) // a report for some other build
	if srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: ""}); srv.meta.Title != "Notes" || srv.meta.Version != "" {
		t.Fatalf("a stale report was used: %+v", srv.meta)
	}
	if srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: "QA build"}); srv.meta.Title != "QA build" {
		t.Fatalf("--name: %+v", srv.meta)
	}
}

func TestShareIOSManifest(t *testing.T) {
	ipa := writeIPA(t, notesPlist)
	if _, _, err := prepareShare(shareOptions{file: ipa, host: "192.168.1.20"}, noInterfaces); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("an IPA over plain HTTP: %v", err)
	}
	srv, _, err := prepareShare(shareOptions{file: ipa, host: "192.168.1.20", baseURL: "https://notes.example.test/share/"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	m := srv.meta
	if m.ID != "dev.example.notes" || m.Version != "1.2.0" || m.BuildNumber != "12" || m.Title != "Notes & Co" || !m.IOS {
		t.Fatalf("meta %+v", m)
	}
	prefix := "/" + srv.token + "/"
	if srv.fileURL() != "https://notes.example.test/share/"+srv.token+"/Notes.ipa" {
		t.Fatalf("file URL %s", srv.fileURL())
	}
	rec := get(t, srv, "GET", prefix+"manifest.plist")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/xml" {
		t.Fatalf("manifest %d %v", rec.Code, rec.Header())
	}
	manifest := rec.Body.String()
	for _, w := range []string{"<string>" + srv.fileURL() + "</string>", "<string>dev.example.notes</string>", "<string>1.2.0</string>", "<string>Notes &amp; Co</string>", "software-package"} {
		if !strings.Contains(manifest, w) {
			t.Errorf("manifest lacks %q:\n%s", w, manifest)
		}
	}
	root, err := decodePlist(manifest)
	if err != nil {
		t.Fatalf("the manifest is not a well-formed plist: %v\n%s", err, manifest)
	}
	items, _ := root.(map[string]any)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("manifest items = %#v", root)
	}
	item, _ := items[0].(map[string]any)
	assets, _ := item["assets"].([]any)
	metadata, _ := item["metadata"].(map[string]any)
	if len(assets) != 1 || metadata == nil {
		t.Fatalf("manifest item = %#v", item)
	}
	asset, _ := assets[0].(map[string]any)
	if asset["kind"] != "software-package" || asset["url"] != srv.fileURL() {
		t.Errorf("asset = %#v", asset)
	}
	for key, want := range map[string]string{"bundle-identifier": "dev.example.notes", "bundle-version": "1.2.0", "kind": "software", "title": "Notes & Co"} {
		if metadata[key] != want {
			t.Errorf("metadata[%s] = %#v, want %q", key, metadata[key], want)
		}
	}
	// A proxy may forward the --base-url path or strip it.
	for _, target := range []string{"/share" + prefix, prefix} {
		if rec := get(t, srv, "GET", target+"manifest.plist"); rec.Code != 200 {
			t.Errorf("GET %smanifest.plist = %d", target, rec.Code)
		}
	}
	// "/share"+token is not under the mount: the boundary is the slash.
	for _, target := range []string{"/other" + prefix, "/share/" + strings.Repeat("0", 32) + "/", "/sharex" + prefix, "/share" + srv.token + "/"} {
		if rec := get(t, srv, "GET", target); rec.Code != 404 {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
	page := get(t, srv, "GET", prefix).Body.String()
	want := `href="itms-services://?action=download-manifest&amp;url=https%3A%2F%2Fnotes.example.test%2Fshare%2F` + srv.token + `%2Fmanifest.plist"`
	if !strings.Contains(page, want) || !strings.Contains(page, "provisioning profile") {
		t.Errorf("page lacks %s:\n%s", want, page)
	}
	if rec := get(t, srv, "GET", prefix+"Notes.ipa"); rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("IPA content type %q", rec.Header().Get("Content-Type"))
	}

	if _, err := ipaInfoPlist(writeIPA(t, "bplist00\x00\x01")); err == nil || !strings.Contains(err.Error(), "binary plist") {
		t.Errorf("binary plist: %v", err)
	}
}

func TestShareRejectsBadOptions(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	zipFile := writeShareFile(t, "Notes.zip", []byte("x"))
	for _, tc := range []struct {
		o    shareOptions
		want string
	}{
		{shareOptions{}, "--file is required"},
		{shareOptions{file: filepath.Join(t.TempDir(), "missing.apk")}, "not a readable file"},
		{shareOptions{file: filepath.Dir(apk)}, "not a readable file"},
		{shareOptions{file: zipFile, host: "10.0.0.1"}, ".apk or an .ipa"},
		{shareOptions{file: apk, host: "10.0.0.1", port: 70000}, "--port"},
		{shareOptions{file: apk, host: "10.0.0.1", port: -1}, "--port"},
		{shareOptions{file: apk, host: "10.0.0.1", serveFor: -time.Second}, "--for"},
		{shareOptions{file: apk, host: "10.0.0.1", cert: "c.pem"}, "go together"},
		{shareOptions{file: apk, host: "10.0.0.1", cert: "c.pem", key: "k.pem", baseURL: "https://x.test"}, "not both"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "http://x.test"}, "https://"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https://x.test/?a=1"}, "no query"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https://x.test/?"}, "no query"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https://x.test/apps/%2e%2e/"}, "dot segments"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https:///x"}, "https://"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https://x.test/#f"}, "fragment"},
		{shareOptions{file: apk, host: "10.0.0.1", baseURL: "https://u:p@x.test/"}, "user info"},
		{shareOptions{file: apk, host: "my-laptop"}, "IP address"},
		{shareOptions{file: apk, host: "0.0.0.0"}, "not one address"},
		{shareOptions{file: apk, host: "::"}, "not one address"},
		{shareOptions{file: apk, host: "224.0.0.1"}, "not one address"},
		{shareOptions{file: apk}, "no private network address"},
	} {
		if _, _, err := prepareShare(tc.o, noInterfaces); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v, want %q", tc.o, err, tc.want)
		}
	}
}

func TestShareIgnoresAnOversizedReleaseReport(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed"))
	sum, err := fileSHA256(apk)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(releaseReport{Name: "Native Notes", Version: "1.4.0", Artifacts: []reportArtifact{{Name: "Notes.apk", SHA256: sum}}})
	b = append(b, bytes.Repeat([]byte(" "), 4<<20)...) // still valid JSON
	if err := os.WriteFile(filepath.Join(filepath.Dir(apk), "release-report.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if srv := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"}); srv.meta.Version != "" || srv.meta.Title != "Notes" {
		t.Fatalf("a report over 4 MiB was read: %+v", srv.meta)
	}
}

// lanAddresses picks private IPv4 addresses on interfaces that are up and
// not loopback; prepareShare listens on the first.
func TestLANAddressesPicksAPrivateAddress(t *testing.T) {
	ipnet := func(s string) net.Addr { return &net.IPNet{IP: net.ParseIP(s), Mask: net.CIDRMask(24, 32)} }
	ifs := []shareIface{
		{name: "lo", flags: net.FlagUp | net.FlagLoopback, addrs: []net.Addr{ipnet("127.0.0.1"), ipnet("10.9.9.9")}},
		{name: "eth9", flags: 0, addrs: []net.Addr{ipnet("192.168.7.7")}}, // down
		{name: "eth0", flags: net.FlagUp, addrs: []net.Addr{ipnet("203.0.113.5"), ipnet("fd00::1"), ipnet("172.16.4.2")}},
	}
	addrs, err := lanAddresses(func() ([]shareIface, error) { return ifs, nil })
	if err != nil || len(addrs) != 1 || addrs[0].iface != "eth0" || addrs[0].ip.String() != "172.16.4.2" {
		t.Fatalf("addresses %v %v", addrs, err)
	}
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	_, listen, err := prepareShare(shareOptions{file: apk, port: 8787}, func() ([]shareIface, error) { return ifs, nil })
	if err != nil || listen != "172.16.4.2:8787" {
		t.Fatalf("listen %q %v", listen, err)
	}
}

func TestShareWarnsAboutAPublicHost(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	for host, warn := range map[string]bool{"8.8.8.8": true, "192.168.1.20": false, "127.0.0.1": false} {
		srv, _, err := prepareShare(shareOptions{file: apk, host: host}, noInterfaces)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		var out bytes.Buffer
		printShare(&out, srv, false, shareOptions{})
		if strings.Contains(out.String(), "Warning: "+host+" is not a private network address") != warn {
			t.Errorf("%s: warning %v wanted %v:\n%s", host, !warn, warn, out.String())
		}
	}
}

func TestShareMountWithAnEscapedPath(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	srv, _, err := prepareShare(shareOptions{file: apk, host: "10.0.0.5", baseURL: "https://x.test/my%20share/"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(srv.pageURL(), "https://x.test/my%20share/"+srv.token+"/") {
		t.Fatalf("page URL %s", srv.pageURL())
	}
	if rec := get(t, srv, "GET", "/my%20share/"+srv.token+"/"); rec.Code != 200 {
		t.Errorf("a proxy that keeps the escaped prefix: %d", rec.Code)
	}
}

// share serves a copy taken when it starts: a rebuild of --file while it
// runs is not served, and the copy is deleted afterwards.
func TestShareServesASnapshot(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("first build"))
	srv, _, err := prepareShare(shareOptions{file: apk, host: "10.0.0.5"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	remove, err := srv.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if srv.file == apk {
		t.Fatal("snapshot kept serving --file")
	}
	// Same size, so only the content differs.
	if err := os.WriteFile(apk, []byte("other build"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := get(t, srv, "GET", "/"+srv.token+"/Notes.apk"); rec.Code != 200 || rec.Body.String() != "first build" {
		t.Fatalf("served %d %q, want the bytes share hashed", rec.Code, rec.Body.String())
	}
	copyPath := srv.file
	remove()
	if _, err := os.Stat(filepath.Dir(copyPath)); !os.IsNotExist(err) {
		t.Errorf("the copy was not removed: %v", err)
	}

	// A file that changed between hashing and copying is refused.
	srv, _, err = prepareShare(shareOptions{file: apk, host: "10.0.0.5"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(apk, []byte("third build"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmp := setTempDir(t)
	if _, err := srv.snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "changed while share was reading it") {
		t.Fatalf("snapshot of a changed file: %v", err)
	}
	if srv.file != apk {
		t.Errorf("a failed snapshot changed the served file to %s", srv.file)
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Errorf("a failed snapshot left %v", copies)
	}

	// A stop during the copy ends it and leaves nothing behind.
	srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srv.snapshot(stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot after a stop: %v", err)
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Errorf("a stopped snapshot left %v", copies)
	}

	// The page shows a size read before the hash: the copy must match it.
	srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	srv.meta.Size++
	if _, err := srv.snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "changed while share was reading it") {
		t.Fatalf("snapshot with a stale size: %v", err)
	}
}

func TestShareFileNameAndTitleAreSanitised(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	srv, _, err := prepareShare(shareOptions{file: apk, host: "10.0.0.5", name: "QA\x1b[31m build\n"}, noInterfaces)
	if err != nil {
		t.Fatal(err)
	}
	// Windows forbids quotes in file names. Exercise the wire name separately.
	srv.meta.FileName = `No"tes.apk`
	rec := get(t, srv, "GET", "/"+srv.token+"/"+url.PathEscape(srv.meta.FileName))
	if rec.Code != 200 || rec.Header().Get("Content-Disposition") != `attachment; filename="Notes.apk"` {
		t.Errorf("file %d, Content-Disposition %q", rec.Code, rec.Header().Get("Content-Disposition"))
	}
	if srv.meta.Title != "QA[31m build" {
		t.Errorf("title %q", srv.meta.Title)
	}
	// A title that is only control characters falls back to the file name.
	if srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: "\x1b\x07"}); srv.meta.Title != "Notes" {
		t.Errorf("title %q", srv.meta.Title)
	}
	// With no name at all, the page still has a title.
	if srv = mustPrepareShare(t, shareOptions{file: writeShareFile(t, ".apk", []byte("x")), host: "10.0.0.5"}); srv.meta.Title != "app" {
		t.Errorf("title %q", srv.meta.Title)
	}
}

func writeOrderedZip(t *testing.T, name string, entries [][2]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, e[1])
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

// An IPA may come from someone else's build: ipaInfoPlist reads only
// Payload/<App>.app/Info.plist, at most 1 MiB of it.
func TestIPAInfoPlistIsCareful(t *testing.T) {
	other := strings.Replace(notesPlist, "dev.example.notes", "dev.example.decoy", 1)
	plist, err := ipaInfoPlist(writeOrderedZip(t, "Notes.ipa", [][2]string{
		{"Payload/Notes.app", ""},
		{"Other/Notes.app/Info.plist", other},
		{"Payload/Notes.app/PlugIns/Info.plist", other},
		{"Payload/Notes.app/Info.plist", notesPlist},
		{"Payload/Notes.app/embedded.mobileprovision", string(newFakeProfile("dev.example.notes").xml())},
	}))
	if err != nil || plist["CFBundleIdentifier"] != "dev.example.notes" || plist["CFBundleVersion"] != "12" {
		t.Fatalf("plist %v %v", plist, err)
	}
	big := notesPlist + strings.Repeat(" ", 1<<20)
	if _, err := ipaInfoPlist(writeOrderedZip(t, "Notes.ipa", [][2]string{{"Payload/Notes.app/Info.plist", big}})); err == nil || !strings.Contains(err.Error(), "over 1 MiB") {
		t.Errorf("an Info.plist over 1 MiB: %v", err)
	}
	noID := strings.Replace(notesPlist, "<key>CFBundleIdentifier</key>", "<key>Other</key>", 1)
	_, _, err = prepareShare(shareOptions{file: writeIPA(t, noID), host: "10.0.0.5", baseURL: "https://x.test/"}, noInterfaces)
	if err == nil || !strings.Contains(err.Error(), "no CFBundleIdentifier") {
		t.Errorf("an IPA without CFBundleIdentifier: %v", err)
	}
}

func TestSortLANAddresses(t *testing.T) {
	addrs := []lanAddr{
		{"docker0", net.IPv4(172, 17, 0, 1).To4()},
		{"eth1", net.IPv4(172, 20, 1, 4).To4()},
		{"wlan0", net.IPv4(10, 0, 0, 7).To4()},
		{"vboxnet0", net.IPv4(192, 168, 56, 1).To4()},
		{"en0", net.IPv4(192, 168, 1, 23).To4()},
	}
	sortLANAddresses(addrs)
	var got []string
	for _, a := range addrs {
		got = append(got, a.iface)
	}
	if strings.Join(got, ",") != "en0,wlan0,eth1,vboxnet0,docker0" {
		t.Errorf("order = %v", got)
	}
}

// The terminal QR code decodes back to the URL, in both polarities.
func TestTerminalQRDecodes(t *testing.T) {
	const text = "http://192.168.1.20:8787/0123456789abcdef0123456789abcdef/"
	for _, invert := range []bool{false, true} {
		qr, err := terminalQR(text, invert)
		if err != nil {
			t.Fatal(err)
		}
		img := qrImage(qr, invert)
		bmp, err := gozxing.NewBinaryBitmapFromImage(img)
		if err != nil {
			t.Fatal(err)
		}
		res, err := qrcode.NewQRCodeReader().Decode(bmp, nil)
		if err != nil {
			t.Fatalf("invert=%v: %v\n%s", invert, err, qr)
		}
		if res.GetText() != text {
			t.Fatalf("decoded %q", res.GetText())
		}
	}
}

// qrImage paints the half-block text as a terminal would: ink in the
// foreground colour, the rest in the background, then pads it with a light
// border as a camera sees the screen around it.
func qrImage(qr string, invert bool) image.Image {
	lines := strings.Split(strings.TrimRight(qr, "\n"), "\n")
	const scale, border = 4, 16
	cols := len([]rune(lines[0]))
	img := image.NewGray(image.Rect(0, 0, cols*scale+2*border, len(lines)*2*scale+2*border))
	fg, bg := color.Gray{Y: 255}, color.Gray{Y: 0} // dark terminal
	if invert {
		fg, bg = bg, fg // light terminal
	}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for row, line := range lines {
		for col, r := range []rune(line) {
			top := r == '█' || r == '▀'
			bottom := r == '█' || r == '▄'
			for half, on := range []bool{top, bottom} {
				c := bg
				if on {
					c = fg
				}
				for dy := range scale {
					for dx := range scale {
						img.SetGray(border+col*scale+dx, border+(row*2+half)*scale+dy, c)
					}
				}
			}
		}
	}
	return img
}

func TestShareCLI(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"share", "--file", apk, "--host", "192.168.1.20", "--port", "9000", "--dry-run"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, w := range []string{"Sharing Notes", "http://192.168.1.20:9000/", "█", "Install unknown apps", "Stops after 30m0s", "would listen on 192.168.1.20:9000"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("output lacks %q:\n%s", w, out.String())
		}
	}
	out.Reset()
	if code := run(context.Background(), []string{"share", "--help"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "gofastr-native share") {
		t.Errorf("help: %d %s", code, out.String())
	}
	errOut.Reset()
	if code := run(context.Background(), []string{"share", "--file", writeIPA(t, notesPlist), "--host", "192.168.1.20", "--dry-run"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "--tls-cert") {
		t.Errorf("an IPA without HTTPS: %d %s", code, errOut.String())
	}
}

func TestShareDirectoryDryRun(t *testing.T) {
	ipa := writeIPA(t, notesPlist)
	tmp := setTempDir(t)
	args := []string{"share", "--platform", "ios-device", "--out", filepath.Dir(ipa), "--bind", "192.168.1.20", "--port", "9000", "--one-time", "--token", "0123456789abcdef", "--dry-run"}
	var out, errOut bytes.Buffer
	for _, extra := range [][]string{nil, {"--public-url", "http://example.test"}} {
		errOut.Reset()
		if code := run(context.Background(), append(args, extra...), &out, &errOut); code != 2 || !strings.Contains(strings.ToLower(errOut.String()), "https") || out.Len() != 0 {
			t.Fatalf("insecure URL: %d %s %s", code, out.String(), errOut.String())
		}
	}
	errOut.Reset()
	if code := run(context.Background(), append(args, "--public-url", "https://example.test/apps"), &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, want := range []string{"Notes.ipa", "https://example.test/apps/0123456789abcdef/", "█", "One download only", "would listen on 192.168.1.20:9000"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Fatalf("dry run copied the IPA: %v", copies)
	}
}

// syncBuffer is a bytes.Buffer the test reads while the server writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A real listener on loopback: the page and file arrive over HTTP and the
// server stops when its time is up.
func TestShareServesAndStops(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("real bytes"))
	tmp := setTempDir(t)
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "3s"}, &out, &errOut)
	}()
	var page string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		// out is written before Serve starts; read the URL from it.
		if i := strings.Index(out.String(), "http://127.0.0.1:"); i >= 0 {
			page = strings.Fields(out.String()[i:])[0]
			break
		}
	}
	if page == "" || strings.HasSuffix(strings.Split(page, "/")[2], ":0") {
		t.Fatalf("no URL with a real port printed:\n%s", out.String())
	}
	if copies := shareCopies(t, tmp); len(copies) != 1 {
		t.Fatalf("share made %d private copies, want 1: %v", len(copies), copies)
	}
	// A rebuild of the same size while share runs is not served.
	if err := os.WriteFile(apk, []byte("fake bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(page + "Notes.apk")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "real bytes" {
		t.Fatalf("got %q", b)
	}
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "Stopped after 1 download(s).") {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("share did not stop after --for")
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Errorf("the private copy outlived share: %v", copies)
	}
}

// setTempDir points os.TempDir at a new directory for this test.
func setTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, v := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(v, dir)
	}
	return dir
}

func shareCopies(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "gofastr-share-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// Pass the first connection directly to ServeTLS. This keeps the certificate
// under test independent of local HTTPS proxies while retaining the bound port.
type shareTLSListener struct {
	net.Listener
	first net.Conn
}

func (l *shareTLSListener) Accept() (net.Conn, error) {
	if l.first != nil {
		conn := l.first
		l.first = nil
		return conn, nil
	}
	return l.Listener.Accept()
}

// --tls-cert/--tls-key serve HTTPS, and the iOS manifest then points at
// https URLs on the real port.
func TestShareServesHTTPS(t *testing.T) {
	setTempDir(t)
	dir := t.TempDir()
	certPEM, keyPEM, pool := selfSignedLoopback(t)
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(cert, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	ipa := writeIPA(t, notesPlist)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	listen := func(network, address string) (net.Listener, error) {
		if network != "tcp" || address != "127.0.0.1:0" {
			return nil, errors.New("unexpected share listen address")
		}
		return &shareTLSListener{Listener: ln, first: serverConn}, nil
	}
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- shareWithListener(t.Context(), []string{"--file", ipa, "--host", "127.0.0.1", "--port", "0", "--for", "2s", "--tls-cert", cert, "--tls-key", key}, &out, &errOut, listen)
	}()
	var page string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && page == ""; time.Sleep(20 * time.Millisecond) {
		if i := strings.Index(out.String(), "https://127.0.0.1:"); i >= 0 {
			page = strings.Fields(out.String()[i:])[0]
		}
	}
	if !strings.HasPrefix(page, "https://"+ln.Addr().String()+"/") {
		t.Fatalf("expected https URL with the bound port:\n%s\n%s", out.String(), errOut.String())
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return clientConn, nil
		},
	}}
	resp, err := client.Get(page + "manifest.plist")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), "<string>"+page+"Notes.ipa</string>") {
		t.Fatalf("manifest does not point at %sNotes.ipa:\n%s", page, b)
	}
	if code := <-done; code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}

func selfSignedLoopback(t *testing.T) (certPEM, keyPEM []byte, pool *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "share test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(parsed)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), pool
}

// decodePlist strictly parses an XML plist of dicts, arrays and strings
// into maps, slices and strings. Any other element is an error.
func decodePlist(doc string) (any, error) {
	d := xml.NewDecoder(strings.NewReader(doc)) // Strict by default
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		if start, ok := tok.(xml.StartElement); ok {
			if start.Name.Local != "plist" {
				return nil, fmt.Errorf("root element %s", start.Name.Local)
			}
			var value any
			for {
				tok, err := d.Token()
				if err != nil {
					return nil, err
				}
				switch t := tok.(type) {
				case xml.StartElement:
					if value != nil {
						return nil, errors.New("plist holds more than one value")
					}
					if value, err = decodePlistValue(d, t); err != nil {
						return nil, err
					}
				case xml.EndElement:
					// Everything after </plist> must still parse.
					for {
						if _, err := d.Token(); err == io.EOF {
							return value, nil
						} else if err != nil {
							return nil, err
						}
					}
				}
			}
		}
	}
}

func decodePlistValue(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "string":
		var s string
		err := d.DecodeElement(&s, &start)
		return s, err
	case "array":
		out := []any{}
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := decodePlistValue(d, t)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			case xml.EndElement:
				return out, nil
			}
		}
	case "dict":
		out := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					if key != "" {
						return nil, fmt.Errorf("key %q has no value", key)
					}
					if err := d.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				if key == "" {
					return nil, fmt.Errorf("%s value without a key", t.Name.Local)
				}
				v, err := decodePlistValue(d, t)
				if err != nil {
					return nil, err
				}
				out[key], key = v, ""
			case xml.EndElement:
				if key != "" {
					return nil, fmt.Errorf("key %q has no value", key)
				}
				return out, nil
			}
		}
	}
	return nil, fmt.Errorf("unexpected plist element %s", start.Name.Local)
}

func TestDecodePlistIsStrict(t *testing.T) {
	for _, bad := range []string{
		"<plist><dict><key>a</key></dict></plist>",
		"<plist><dict><string>a</string></dict></plist>",
		"<plist><dict><key>a</key><string>b</dict></plist>",
		"<plist><integer>1</integer></plist>",
	} {
		if _, err := decodePlist(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// Stopping share (here --for running out) lets a download in progress
// finish instead of cutting it when the command returns.
func TestShareFinishesDownloadsInProgress(t *testing.T) {
	setTempDir(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<20) // 16 MiB: more than socket buffers hold
	apk := writeShareFile(t, "Notes.apk", big)
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1s"}, &out, &errOut)
	}()
	var page string
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline) && page == ""; time.Sleep(20 * time.Millisecond) {
		if i := strings.Index(out.String(), "http://127.0.0.1:"); i >= 0 {
			page = strings.Fields(out.String()[i:])[0]
		}
	}
	if page == "" {
		t.Fatalf("no URL printed:\n%s", out.String())
	}
	resp, err := http.Get(page + "Notes.apk")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, 1)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // --for expires while the client is paused
	select {
	case code := <-done:
		t.Fatalf("share returned %d with a download in progress", code)
	default:
	}
	rest, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("the download was cut: %v", err)
	}
	if len(rest)+1 != len(big) {
		t.Fatalf("got %d of %d bytes", len(rest)+1, len(big))
	}
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "letting 1 download(s) in progress finish") {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("share did not stop once the download finished")
	}
}

// TestMain lets a test run the command in a child process (see
// TestShareSurvivesAClosedPipe): writes to a closed pipe only kill a Go
// program when they go to its real standard output.
//
// Builds in tests must not add to the developer's real build history or
// tool cache.
func TestMain(m *testing.M) {
	if os.Getenv(buildhistory.Env) == "" {
		os.Setenv(buildhistory.Env, "off")
	}
	if os.Getenv(toolCacheEnv) == "" {
		os.Setenv(toolCacheEnv, "off")
	}
	if args := os.Getenv("GOFASTR_TEST_RUN_ARGS"); args != "" {
		os.Exit(runWithSignals(strings.Split(args, "\x1f"), os.Stdout, os.Stderr))
	}
	code := m.Run()
	cleanupSharedTestCaches()
	os.Exit(code)
}

// Ctrl-C on `share | tee log` stops tee too, closing share's stdout. share
// must still delete its private copy and exit normally, not die of SIGPIPE
// on its last message.
// shareChild runs `share` in a child process with its stdout on a pipe and
// waits for the page URL. shell, if set, is a sh script that execs "$0".
type shareChild struct {
	cmd    *exec.Cmd
	out    *os.File // read end of the child's stdout
	stderr *syncBuffer
	tmp    string
	page   string
	exited chan error
}

func startShareChild(t *testing.T, shell string) *shareChild {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("SIGPIPE, SIGHUP and signals to a child are Unix behaviour")
	}
	apk := writeShareFile(t, "Notes.apk", []byte("real bytes"))
	c := &shareChild{stderr: &syncBuffer{}, tmp: t.TempDir(), exited: make(chan error, 1)}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	c.out = r
	t.Cleanup(func() { r.Close() })
	if shell != "" {
		c.cmd = exec.Command("sh", "-c", shell, os.Args[0])
	} else {
		c.cmd = exec.Command(os.Args[0])
	}
	c.cmd.Env = append(os.Environ(), "TMPDIR="+c.tmp,
		"GOFASTR_TEST_RUN_ARGS="+strings.Join([]string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "0"}, "\x1f"))
	c.cmd.Stdout, c.cmd.Stderr = w, c.stderr
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	go func() { c.exited <- c.cmd.Wait() }()
	t.Cleanup(func() {
		if c.cmd.ProcessState == nil {
			c.cmd.Process.Kill()
		}
	})

	_ = r.SetReadDeadline(time.Now().Add(20 * time.Second))
	var printed strings.Builder
	sc := bufio.NewScanner(r)
	for c.page == "" && sc.Scan() {
		printed.WriteString(sc.Text() + "\n")
		if i := strings.Index(sc.Text(), "http://127.0.0.1:"); i >= 0 {
			c.page = strings.Fields(sc.Text()[i:])[0]
		}
	}
	if c.page == "" {
		t.Fatalf("no URL printed:\n%s\n%s", printed.String(), c.stderr.String())
	}
	// Read the rest of printShare's output, up to its last line. A test
	// that closes the pipe earlier races the child's next write, which
	// stops share by itself.
	for sc.Scan() && !strings.HasPrefix(sc.Text(), "Stops ") {
	}
	if copies := shareCopies(t, c.tmp); len(copies) != 1 {
		t.Fatalf("share made %d private copies, want 1", len(copies))
	}
	return c
}

// wait returns the child's exit code once it stops, and checks that it
// deleted its private copy.
func (c *shareChild) wait(t *testing.T, what string) int {
	t.Helper()
	select {
	case err := <-c.exited:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if copies := shareCopies(t, c.tmp); len(copies) != 0 {
			t.Errorf("the private copy outlived share: %v", copies)
		}
		if exit != nil && exit.ExitCode() < 0 {
			t.Fatalf("share was killed: %v\n%s", err, c.stderr.String())
		}
		return c.cmd.ProcessState.ExitCode()
	case <-time.After(20 * time.Second):
		t.Fatalf("share did not stop %s", what)
		return -1
	}
}

func (c *shareChild) signal(t *testing.T, sig os.Signal) {
	t.Helper()
	if err := c.cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
}

func TestShareSurvivesAClosedPipe(t *testing.T) {
	c := startShareChild(t, "")
	c.out.Close() // Ctrl-C on `share | tee log` stops tee too
	c.signal(t, os.Interrupt)
	if code := c.wait(t, "on Ctrl-C"); code != 0 {
		t.Errorf("exit %d after Ctrl-C\n%s", code, c.stderr.String())
	}
}

func TestShareStopsWhenNobodyReadsItsOutput(t *testing.T) {
	c := startShareChild(t, "")
	c.out.Close() // `share | head -n 5` after head exits
	// The next line share writes is the download log; it must stop share,
	// letting this download finish.
	resp, err := http.Get(c.page + "Notes.apk")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "real bytes" {
		t.Errorf("download got %q", b)
	}
	if code := c.wait(t, "once its output closed"); code != 1 {
		t.Errorf("exit %d, want 1\n%s", code, c.stderr.String())
	}
	if !strings.Contains(c.stderr.String(), "its output could not be written") {
		t.Errorf("stderr does not say why share stopped:\n%s", c.stderr.String())
	}
}

func TestShareStopsWhenTheTerminalCloses(t *testing.T) {
	c := startShareChild(t, "")
	c.signal(t, syscall.SIGHUP)
	if code := c.wait(t, "on SIGHUP"); code != 0 {
		t.Errorf("exit %d after SIGHUP\n%s", code, c.stderr.String())
	}
}

func TestShareStopsOnSIGTERM(t *testing.T) {
	c := startShareChild(t, "")
	c.signal(t, syscall.SIGTERM) // timeout, kill, a service manager
	if code := c.wait(t, "on SIGTERM"); code != 0 {
		t.Errorf("exit %d after SIGTERM\n%s", code, c.stderr.String())
	}
}

func TestShareStoppedBeforeItServes(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("real bytes"))
	tmp := setTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Ctrl-C while the private copy is being made
	var out, errOut syncBuffer
	code := run(ctx, []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1m"}, &out, &errOut)
	if code != 130 || !strings.Contains(errOut.String(), "stopped before it started serving") {
		t.Errorf("exit %d, want 130\n%s\n%s", code, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "http://") {
		t.Errorf("printed a URL it never served:\n%s", out.String())
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Errorf("a stopped share left its copy: %v", copies)
	}
}

// failingWriter is a stdout nobody reads.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestShareStopsWhenItCannotPrintItsURL(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("real bytes"))
	tmp := setTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1m"}, failingWriter{}, &errOut)
	}()
	select {
	case code := <-done:
		if code != 1 || !strings.Contains(errOut.String(), "its output could not be written") {
			t.Errorf("exit %d, want 1\n%s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		cancel()
		<-done
		t.Fatal("share kept serving although nobody could see its URL")
	}
	if copies := shareCopies(t, tmp); len(copies) != 0 {
		t.Errorf("the private copy outlived share: %v", copies)
	}
}

func TestShareKeepsRunningUnderNohup(t *testing.T) {
	c := startShareChild(t, `trap "" HUP; exec "$0"`)
	c.signal(t, syscall.SIGHUP)
	select {
	case err := <-c.exited:
		t.Fatalf("share stopped on SIGHUP it was started ignoring: %v\n%s", err, c.stderr.String())
	case <-time.After(300 * time.Millisecond):
	}
	resp, err := http.Get(c.page)
	if err != nil {
		t.Fatalf("share stopped serving after SIGHUP: %v", err)
	}
	resp.Body.Close()
	c.signal(t, os.Interrupt)
	if code := c.wait(t, "on Ctrl-C"); code != 0 {
		t.Errorf("exit %d after Ctrl-C\n%s", code, c.stderr.String())
	}
}
