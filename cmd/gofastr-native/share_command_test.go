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
	testWriteFile(t, p, content, 0o600)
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
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key><string>dev.example.notes</string>
	<key>UIDeviceFamily</key><array><integer>1</integer></array>
	<key>CFBundleShortVersionString</key><string>1.2.0</string>
	<key>CFBundleVersion</key><string>12</string>
	<key>NSExtension</key><dict><key>CFBundleVersion</key><string>nested-must-not-win</string></dict>
	<key>CFBundleDisplayName</key><string>Notes &amp; Co</string>
</dict></plist>`

func mustPrepareShare(t *testing.T, o shareOptions) *shareServer {
	t.Helper()
	srv, _, err := prepareShare(o, noInterfaces)
	must(t, err)
	return srv
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func waitShareURL(t *testing.T, out *syncBuffer, prefix string) string {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if i := strings.Index(out.String(), prefix); i >= 0 {
			return strings.Fields(out.String()[i:])[0]
		}
	}
	t.Fatalf("no %s URL printed:\n%s", prefix, out.String())
	return ""
}

func httpGetString(t *testing.T, client *http.Client, target string) string {
	t.Helper()
	resp := mustVal(client.Get(target))(t)
	defer resp.Body.Close()
	return string(mustVal(io.ReadAll(resp.Body))(t))
}

func TestShareBuildDirectory(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed APK"))
	dir := filepath.Dir(apk)
	for _, name := range []string{"Notes.aab", "Other.ipa", "private.key", "work/unsigned.apk"} {
		mustWrite(t, filepath.Join(dir, name), "private")
	}
	t.Setenv(buildhistory.Env, filepath.Join(t.TempDir(), "builds.jsonl"))
	a := app{Name: "Notes & <More>", ID: "dev.example.notes", Version: "1.5.2", VersionCode: 18}
	recordBuild("build", "android-device", a, apk, "", io.Discard)
	for _, platform := range []string{"android", "android-device"} {
		s := mustPrepareShare(t, shareOptions{platform: platform, out: dir, host: "127.0.0.1"})
		if page := get(t, s, "GET", s.pageURL()); page.Code != 200 || page.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("page %d %v", page.Code, page.Header())
		} else {
			assertContainsAll(t, "page", page.Body.String(), "Notes &amp; &lt;More&gt;", a.ID, "1.5.2 (18)", sha256Hex("signed APK"))
		}
		if rec := get(t, s, "GET", s.fileURL()); rec.Body.String() != "signed APK" {
			t.Errorf("%s: served %q", platform, rec.Body)
		}
		for _, p := range []string{"..", "%2e%2e/Notes.apk", "..%2fprivate.key", "work%5Cunsigned.apk", "/Notes.apk", "work/unsigned.apk", "private.key", "Notes.aab", "Other.ipa"} {
			if rec := get(t, s, "GET", s.pageURL()+p); rec.Code != 404 {
				t.Errorf("GET %s = %d", p, rec.Code)
			}
		}
	}
	mustWrite(t, apk, "rebuild")
	if s := mustPrepareShare(t, shareOptions{platform: "android", out: dir, host: "127.0.0.1"}); s.meta.ID != "" {
		t.Errorf("used stale history: %+v", s.meta)
	}
	mustWrite(t, filepath.Join(dir, "Other.apk"), "")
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
			t.Errorf("%+v: %v want %q", tc.opts, err, tc.want)
		}
	}
}

func TestShareRejectsArtifactSymlink(t *testing.T) {
	target, dir := writeShareFile(t, "secret.txt", []byte("private")), t.TempDir()
	link := filepath.Join(dir, "Notes.apk")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, o := range []shareOptions{{platform: "android", out: dir, host: "127.0.0.1"}, {file: link, host: "127.0.0.1"}} {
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
		{"GET", s.pageURL() + "../Notes.ipa", 404}, {"POST", s.fileURL(), 404},
		{"GET", s.pageURL(), 200}, {"GET", s.manifestURL(), 200}, {"HEAD", s.fileURL(), 200},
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
		if rec := <-results; rec.Code == 200 && int64(rec.Body.Len()) == s.meta.Size && rec.Header().Get("Accept-Ranges") == "none" {
			success++
		} else if rec.Code != 404 {
			t.Errorf("unexpected %d len=%d", rec.Code, rec.Body.Len())
		}
	}
	if success != 1 || s.downloads.Load() != 1 {
		t.Fatalf("%d ok, %d downloads", success, s.downloads.Load())
	}
	for _, target := range []string{s.pageURL(), s.manifestURL(), s.fileURL()} {
		if get(t, s, "GET", target).Code != 404 {
			t.Errorf("used token accepted at %s", target)
		}
	}
	for _, tok := range []string{"short", "../unsafe-token-path", "invalid token value", strings.Repeat("x", 129)} {
		o.token = tok
		if _, _, err := prepareShare(o, noInterfaces); err == nil || !strings.Contains(err.Error(), "--token") {
			t.Errorf("token %q: %v", tok, err)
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
		prof := p
		tc.change(&prof)
		ipa := writeOrderedZip(t, "Notes.ipa", [][2]string{{"Payload/Notes.app/Info.plist", notesPlist}, {"Payload/Notes.app/embedded.mobileprovision", "\x00\x01" + string(prof.xml()) + "\x00\xff"}})
		_, _, err := prepareShare(shareOptions{file: ipa, host: "127.0.0.1", baseURL: "https://example.test"}, noInterfaces)
		if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want))) {
			t.Errorf("%s: %v want %q", tc.name, err, tc.want)
		}
	}
	ipa := writeOrderedZip(t, "Notes.ipa", [][2]string{{"Payload/Notes.app/Info.plist", notesPlist}, {"Payload/Other.app/embedded.mobileprovision", string(p.xml())}})
	if _, err := ipaInfoPlist(ipa); err == nil || !strings.Contains(err.Error(), "embedded") {
		t.Fatalf("other bundle profile: %v", err)
	}
}

func TestShareServesOnlyTheTokenisedAPK(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("PK fake apk"))
	srv, listen, err := prepareShare(shareOptions{file: apk, host: "192.168.1.20", port: 8787}, noInterfaces)
	if err != nil || listen != "192.168.1.20:8787" || !strings.HasPrefix(srv.pageURL(), "http://192.168.1.20:8787/"+srv.token+"/") || len(srv.token) != 32 {
		t.Fatalf("prepare: %q %v", listen, err)
	}
	var log bytes.Buffer
	srv.log = &log
	prefix := "/" + srv.token + "/"
	page := get(t, srv, "GET", prefix)
	if page.Code != 200 || !strings.Contains(page.Header().Get("Content-Security-Policy"), "default-src 'none'") ||
		page.Header().Get("X-Content-Type-Options") != "nosniff" || page.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("page %d %v", page.Code, page.Header())
	}
	assertContainsAll(t, "page", page.Body.String(), `href="`+srv.fileURL()+`"`, "Install unknown apps", srv.meta.SHA256)
	file := get(t, srv, "GET", prefix+"Notes.apk")
	if file.Code != 200 || file.Body.String() != "PK fake apk" || file.Header().Get("Content-Type") != "application/vnd.android.package-archive" ||
		file.Header().Get("Content-Disposition") != `attachment; filename="Notes.apk"` || file.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(log.String(), "download 1: Notes.apk to 192.0.2.1") {
		t.Fatalf("file %d %v %q log=%q", file.Code, file.Header(), file.Body.String(), log.String())
	}
	for _, target := range []string{"/", "/Notes.apk", "/" + strings.Repeat("0", 32) + "/Notes.apk", prefix + "manifest.plist", prefix + "../Notes.apk", prefix + "x/../Notes.apk", prefix + "other.apk", prefix + "Notes.apk/", "/" + srv.token} {
		if get(t, srv, "GET", target).Code != 404 {
			t.Errorf("GET %s != 404", target)
		}
	}
	if get(t, srv, "POST", prefix+"Notes.apk").Code != 404 {
		t.Error("POST != 404")
	}
	if rec := get(t, srv, "HEAD", prefix+"Notes.apk"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d len=%d", rec.Code, rec.Body.Len())
	}
	req := httptest.NewRequest("GET", prefix+"Notes.apk", nil)
	req.Header.Set("Range", "bytes=3-6")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 206 || rec.Body.String() != "fake" || srv.downloads.Load() != 1 {
		t.Errorf("range = %d %q downloads=%d", rec.Code, rec.Body.String(), srv.downloads.Load())
	}
}

func TestShareUsesAMatchingReleaseReport(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed"))
	sum := mustVal(fileSHA256(apk))(t)
	report := func(sha string) {
		writeJSONFile(t, filepath.Dir(apk), "release-report.json", releaseReport{Name: "Native Notes", ID: "dev.example.notes", Version: "1.4.0", BuildNumber: 12, Artifacts: []reportArtifact{{Name: "Notes.apk", SHA256: sha}}})
	}
	report(sum)
	srv := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	if m := srv.meta; m.Title != "Native Notes" || m.ID != "dev.example.notes" || m.Version != "1.4.0" || m.BuildNumber != "12" {
		t.Fatalf("meta %+v", m)
	}
	assertContainsAll(t, "page", get(t, srv, "GET", "/"+srv.token+"/").Body.String(), "1.4.0 (12)", "dev.example.notes")
	report(strings.Repeat("a", 64))
	if srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"}); srv.meta.Title != "Notes" || srv.meta.Version != "" {
		t.Fatalf("stale report: %+v", srv.meta)
	}
	if srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: "QA build"}); srv.meta.Title != "QA build" {
		t.Fatalf("--name: %+v", srv.meta)
	}
}

func TestShareIOSManifest(t *testing.T) {
	ipa := writeIPA(t, notesPlist)
	if _, _, err := prepareShare(shareOptions{file: ipa, host: "192.168.1.20"}, noInterfaces); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("HTTP IPA: %v", err)
	}
	srv := mustPrepareShare(t, shareOptions{file: ipa, host: "192.168.1.20", baseURL: "https://notes.example.test/share/"})
	if m := srv.meta; m.ID != "dev.example.notes" || m.Version != "1.2.0" || m.BuildNumber != "12" || m.Title != "Notes & Co" || !m.IOS || srv.fileURL() != "https://notes.example.test/share/"+srv.token+"/Notes.ipa" {
		t.Fatalf("meta=%+v url=%s", m, srv.fileURL())
	}
	prefix := "/" + srv.token + "/"
	rec := get(t, srv, "GET", prefix+"manifest.plist")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/xml" {
		t.Fatalf("manifest %d %v", rec.Code, rec.Header())
	}
	manifest := rec.Body.String()
	assertContainsAll(t, "manifest", manifest, "<string>"+srv.fileURL()+"</string>", "<string>dev.example.notes</string>", "<string>1.2.0</string>", "<string>Notes &amp; Co</string>", "software-package")
	root := mustVal(decodePlist(manifest))(t)
	item := root.(map[string]any)["items"].([]any)[0].(map[string]any)
	asset, meta := item["assets"].([]any)[0].(map[string]any), item["metadata"].(map[string]any)
	if asset["kind"] != "software-package" || asset["url"] != srv.fileURL() {
		t.Errorf("asset = %#v", asset)
	}
	for k, w := range map[string]string{"bundle-identifier": "dev.example.notes", "bundle-version": "1.2.0", "kind": "software", "title": "Notes & Co"} {
		if meta[k] != w {
			t.Errorf("metadata[%s] = %#v want %q", k, meta[k], w)
		}
	}
	for _, target := range []string{"/share" + prefix, prefix} {
		if get(t, srv, "GET", target+"manifest.plist").Code != 200 {
			t.Errorf("GET %smanifest.plist != 200", target)
		}
	}
	for _, target := range []string{"/other" + prefix, "/share/" + strings.Repeat("0", 32) + "/", "/sharex" + prefix, "/share" + srv.token + "/"} {
		if get(t, srv, "GET", target).Code != 404 {
			t.Errorf("GET %s != 404", target)
		}
	}
	assertContainsAll(t, "page", get(t, srv, "GET", prefix).Body.String(), `href="itms-services://?action=download-manifest&amp;url=https%3A%2F%2Fnotes.example.test%2Fshare%2F`+srv.token+`%2Fmanifest.plist"`, "provisioning profile")
	if ct := get(t, srv, "GET", prefix+"Notes.ipa").Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("IPA content-type %q", ct)
	}
	if _, err := ipaInfoPlist(writeIPA(t, "bplist00\x00\x01")); err == nil || !strings.Contains(err.Error(), "binary plist") {
		t.Errorf("binary plist: %v", err)
	}
}

func TestShareRejectsBadOptions(t *testing.T) {
	apk, zipFile := writeShareFile(t, "Notes.apk", []byte("x")), writeShareFile(t, "Notes.zip", []byte("x"))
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
			t.Errorf("%+v: %v want %q", tc.o, err, tc.want)
		}
	}
}

func TestShareIgnoresAnOversizedReleaseReport(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("signed"))
	sum := mustVal(fileSHA256(apk))(t)
	b := append(mustMarshalJSON(t, releaseReport{Name: "Native Notes", Version: "1.4.0", Artifacts: []reportArtifact{{Name: "Notes.apk", SHA256: sum}}}), bytes.Repeat([]byte(" "), 4<<20)...)
	testWriteFile(t, filepath.Join(filepath.Dir(apk), "release-report.json"), b, 0o600)
	if srv := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"}); srv.meta.Version != "" || srv.meta.Title != "Notes" {
		t.Fatalf("oversized report read: %+v", srv.meta)
	}
}

func TestLANAddressesPicksAPrivateAddress(t *testing.T) {
	ipnet := func(s string) net.Addr { return &net.IPNet{IP: net.ParseIP(s), Mask: net.CIDRMask(24, 32)} }
	ifs := []shareIface{
		{name: "lo", flags: net.FlagUp | net.FlagLoopback, addrs: []net.Addr{ipnet("127.0.0.1"), ipnet("10.9.9.9")}},
		{name: "eth9", flags: 0, addrs: []net.Addr{ipnet("192.168.7.7")}},
		{name: "eth0", flags: net.FlagUp, addrs: []net.Addr{ipnet("203.0.113.5"), ipnet("fd00::1"), ipnet("172.16.4.2")}},
	}
	list := func() ([]shareIface, error) { return ifs, nil }
	if addrs, err := lanAddresses(list); err != nil || len(addrs) != 1 || addrs[0].iface != "eth0" || addrs[0].ip.String() != "172.16.4.2" {
		t.Fatalf("addrs %v %v", addrs, err)
	}
	if _, listen, err := prepareShare(shareOptions{file: writeShareFile(t, "Notes.apk", []byte("x")), port: 8787}, list); err != nil || listen != "172.16.4.2:8787" {
		t.Fatalf("listen %q %v", listen, err)
	}
}

func TestShareWarnsAboutAPublicHost(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	for host, warn := range map[string]bool{"8.8.8.8": true, "192.168.1.20": false, "127.0.0.1": false} {
		var out bytes.Buffer
		printShare(&out, mustPrepareShare(t, shareOptions{file: apk, host: host}), false, shareOptions{})
		if strings.Contains(out.String(), "Warning: "+host+" is not a private network address") != warn {
			t.Errorf("%s: warn mismatch:\n%s", host, out.String())
		}
	}
}

func TestShareMountWithAnEscapedPath(t *testing.T) {
	srv := mustPrepareShare(t, shareOptions{file: writeShareFile(t, "Notes.apk", []byte("x")), host: "10.0.0.5", baseURL: "https://x.test/my%20share/"})
	if !strings.HasPrefix(srv.pageURL(), "https://x.test/my%20share/"+srv.token+"/") || get(t, srv, "GET", "/my%20share/"+srv.token+"/").Code != 200 {
		t.Fatalf("page %s", srv.pageURL())
	}
}

func TestShareServesASnapshot(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("first build"))
	srv := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	remove := mustVal(srv.snapshot(context.Background()))(t)
	if srv.file == apk {
		t.Fatalf("snapshot kept original %q", srv.file)
	}
	mustWrite(t, apk, "other build")
	if rec := get(t, srv, "GET", "/"+srv.token+"/Notes.apk"); rec.Code != 200 || rec.Body.String() != "first build" {
		t.Fatalf("served %d %q", rec.Code, rec.Body.String())
	}
	copyPath := srv.file
	remove()
	if _, err := os.Stat(filepath.Dir(copyPath)); !os.IsNotExist(err) {
		t.Errorf("copy kept: %v", err)
	}
	srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	mustWrite(t, apk, "third build")
	tmp := setTempDir(t)
	if _, err := srv.snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "changed while share was reading it") || srv.file != apk || len(shareCopies(t, tmp)) != 0 {
		t.Fatalf("changed file: %v", err)
	}
	srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srv.snapshot(stopped); !errors.Is(err, context.Canceled) || len(shareCopies(t, tmp)) != 0 {
		t.Fatalf("canceled: %v", err)
	}
	srv = mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5"})
	srv.meta.Size++
	if _, err := srv.snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "changed while share was reading it") {
		t.Fatalf("stale size: %v", err)
	}
}

func TestShareFileNameAndTitleAreSanitised(t *testing.T) {
	apk := writeShareFile(t, "Notes.apk", []byte("x"))
	srv := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: "QA\x1b[31m build\n"})
	srv.meta.FileName = `No"tes.apk`
	if rec := get(t, srv, "GET", "/"+srv.token+"/"+url.PathEscape(srv.meta.FileName)); rec.Code != 200 || rec.Header().Get("Content-Disposition") != `attachment; filename="Notes.apk"` || srv.meta.Title != "QA[31m build" {
		t.Errorf("rec=%d disp=%q title=%q", rec.Code, rec.Header().Get("Content-Disposition"), srv.meta.Title)
	}
	if s := mustPrepareShare(t, shareOptions{file: apk, host: "10.0.0.5", name: "\x1b\x07"}); s.meta.Title != "Notes" {
		t.Errorf("title %q", s.meta.Title)
	}
	if s := mustPrepareShare(t, shareOptions{file: writeShareFile(t, ".apk", []byte("x")), host: "10.0.0.5"}); s.meta.Title != "app" {
		t.Errorf("title %q", s.meta.Title)
	}
}

func writeOrderedZip(t *testing.T, name string, entries [][2]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f := mustVal(os.Create(p))(t)
	zw := zip.NewWriter(f)
	for _, e := range entries {
		_, _ = io.WriteString(mustVal(zw.Create(e[0]))(t), e[1])
	}
	must(t, zw.Close())
	_ = f.Close()
	return p
}

func TestIPAInfoPlistIsCareful(t *testing.T) {
	other := strings.Replace(notesPlist, "dev.example.notes", "dev.example.decoy", 1)
	plist := mustVal(ipaInfoPlist(writeOrderedZip(t, "Notes.ipa", [][2]string{
		{"Payload/Notes.app", ""}, {"Other/Notes.app/Info.plist", other}, {"Payload/Notes.app/PlugIns/Info.plist", other},
		{"Payload/Notes.app/Info.plist", notesPlist}, {"Payload/Notes.app/embedded.mobileprovision", string(newFakeProfile("dev.example.notes").xml())},
	})))(t)
	if plist["CFBundleIdentifier"] != "dev.example.notes" || plist["CFBundleVersion"] != "12" {
		t.Fatalf("plist %v", plist)
	}
	if _, err := ipaInfoPlist(writeOrderedZip(t, "Notes.ipa", [][2]string{{"Payload/Notes.app/Info.plist", notesPlist + strings.Repeat(" ", 1<<20)}})); err == nil || !strings.Contains(err.Error(), "over 1 MiB") {
		t.Errorf("oversized: %v", err)
	}
	noID := strings.Replace(notesPlist, "<key>CFBundleIdentifier</key>", "<key>Other</key>", 1)
	if _, _, err := prepareShare(shareOptions{file: writeIPA(t, noID), host: "10.0.0.5", baseURL: "https://x.test/"}, noInterfaces); err == nil || !strings.Contains(err.Error(), "no CFBundleIdentifier") {
		t.Errorf("no id: %v", err)
	}
}

func TestSortLANAddresses(t *testing.T) {
	addrs := []lanAddr{
		{"docker0", net.IPv4(172, 17, 0, 1).To4()}, {"eth1", net.IPv4(172, 20, 1, 4).To4()},
		{"wlan0", net.IPv4(10, 0, 0, 7).To4()}, {"vboxnet0", net.IPv4(192, 168, 56, 1).To4()}, {"en0", net.IPv4(192, 168, 1, 23).To4()},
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

func TestTerminalQRDecodes(t *testing.T) {
	const text = "http://192.168.1.20:8787/0123456789abcdef0123456789abcdef/"
	for _, invert := range []bool{false, true} {
		qr := mustVal(terminalQR(text, invert))(t)
		bmp := mustVal(gozxing.NewBinaryBitmapFromImage(qrImage(qr, invert)))(t)
		if res, err := qrcode.NewQRCodeReader().Decode(bmp, nil); err != nil || res.GetText() != text {
			t.Fatalf("invert=%v: %v %v", invert, res, err)
		}
	}
}

func qrImage(qr string, invert bool) image.Image {
	lines := strings.Split(strings.TrimRight(qr, "\n"), "\n")
	const scale, border = 4, 16
	img := image.NewGray(image.Rect(0, 0, len([]rune(lines[0]))*scale+2*border, len(lines)*2*scale+2*border))
	fg, bg := color.Gray{Y: 255}, color.Gray{Y: 0}
	if invert {
		fg, bg = bg, fg
	}
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			img.SetGray(x, y, color.Gray{Y: 255})
		}
	}
	for row, line := range lines {
		for col, r := range []rune(line) {
			for half, on := range []bool{r == '█' || r == '▀', r == '█' || r == '▄'} {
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
	out, _ := assertCLI(t, 0, "", "share", "--file", apk, "--host", "192.168.1.20", "--port", "9000", "--dry-run")
	assertContainsAll(t, "cli", out, "Sharing Notes", "http://192.168.1.20:9000/", "█", "Install unknown apps", "Stops after 30m0s", "would listen on 192.168.1.20:9000")
	help, _ := assertCLI(t, 0, "", "share", "--help")
	assertContainsAll(t, "help", help, "gofastr-native share")
	assertCLI(t, 2, "--tls-cert", "share", "--file", writeIPA(t, notesPlist), "--host", "192.168.1.20", "--dry-run")
}

func TestShareDirectoryDryRun(t *testing.T) {
	ipa, tmp := writeIPA(t, notesPlist), setTempDir(t)
	args := []string{"share", "--platform", "ios-device", "--out", filepath.Dir(ipa), "--bind", "192.168.1.20", "--port", "9000", "--one-time", "--token", "0123456789abcdef", "--dry-run"}
	for _, extra := range [][]string{nil, {"--public-url", "http://example.test"}} {
		if code, out, errOut := runCLI(t, append(args, extra...)...); code != 2 || !strings.Contains(strings.ToLower(errOut), "https") || out != "" {
			t.Fatalf("insecure: %d %s %s", code, out, errOut)
		}
	}
	out, _ := assertCLI(t, 0, "", append(args, "--public-url", "https://example.test/apps")...)
	assertContainsAll(t, "dry-run", out, "Notes.ipa", "https://example.test/apps/0123456789abcdef/", "█", "One download only", "would listen on 192.168.1.20:9000")
	if len(shareCopies(t, tmp)) != 0 {
		t.Fatal("dry run copied IPA")
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestShareServesAndStops(t *testing.T) {
	apk, tmp := writeShareFile(t, "Notes.apk", []byte("real bytes")), setTempDir(t)
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "3s"}, &out, &errOut)
	}()
	page := waitShareURL(t, &out, "http://127.0.0.1:")
	if strings.HasSuffix(strings.Split(page, "/")[2], ":0") || len(shareCopies(t, tmp)) != 1 {
		t.Fatalf("page=%s copies=%v", page, shareCopies(t, tmp))
	}
	mustWrite(t, apk, "fake bytes")
	if got := httpGetString(t, http.DefaultClient, page+"Notes.apk"); got != "real bytes" {
		t.Fatalf("got %q", got)
	}
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "Stopped after 1 download(s).") || len(shareCopies(t, tmp)) != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout")
	}
}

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
	return mustVal(filepath.Glob(filepath.Join(dir, "gofastr-share-*")))(t)
}

type shareTLSListener struct {
	net.Listener
	first net.Conn
}

func (l *shareTLSListener) Accept() (net.Conn, error) {
	if l.first != nil {
		c := l.first
		l.first = nil
		return c, nil
	}
	return l.Listener.Accept()
}

func TestShareServesHTTPS(t *testing.T) {
	setTempDir(t)
	dir, ipa := t.TempDir(), writeIPA(t, notesPlist)
	certPEM, keyPEM, pool := selfSignedLoopback(t)
	cert, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	testWriteFile(t, cert, certPEM, 0o600)
	testWriteFile(t, key, keyPEM, 0o600)
	ln := mustVal(net.Listen("tcp", "127.0.0.1:0"))(t)
	defer ln.Close()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()
	listen := func(network, address string) (net.Listener, error) {
		if network != "tcp" || address != "127.0.0.1:0" {
			return nil, errors.New("unexpected address")
		}
		return &shareTLSListener{Listener: ln, first: serverConn}, nil
	}
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- shareWithListener(t.Context(), []string{"--file", ipa, "--host", "127.0.0.1", "--port", "0", "--for", "2s", "--tls-cert", cert, "--tls-key", key}, &out, &errOut, listen)
	}()
	page := waitShareURL(t, &out, "https://127.0.0.1:")
	if !strings.HasPrefix(page, "https://"+ln.Addr().String()+"/") {
		t.Fatalf("page=%s", page)
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext:     func(context.Context, string, string) (net.Conn, error) { return clientConn, nil },
	}}
	if body := httpGetString(t, client, page+"manifest.plist"); !strings.Contains(body, "<string>"+page+"Notes.ipa</string>") || <-done != 0 {
		t.Fatalf("manifest=%s err=%s", body, errOut.String())
	}
}

func selfSignedLoopback(t *testing.T) ([]byte, []byte, *x509.CertPool) {
	t.Helper()
	priv := mustVal(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))(t)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "share test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der := mustVal(x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv))(t)
	pool := x509.NewCertPool()
	pool.AddCert(mustVal(x509.ParseCertificate(der))(t))
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: mustVal(x509.MarshalECPrivateKey(priv))(t)}), pool
}

func decodePlist(doc string) (any, error) {
	d := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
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
					return nil, errors.New("multiple plist values")
				}
				if value, err = decodePlistValue(d, t); err != nil {
					return nil, err
				}
			case xml.EndElement:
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

func decodePlistValue(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "string":
		var s string
		return s, d.DecodeElement(&s, &start)
	case "array":
		out := []any{}
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			if _, ok := tok.(xml.EndElement); ok {
				return out, nil
			}
			if t, ok := tok.(xml.StartElement); ok {
				v, err := decodePlistValue(d, t)
				if err != nil {
					return nil, err
				}
				out = append(out, v)
			}
		}
	case "dict":
		out, key := map[string]any{}, ""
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
					return nil, fmt.Errorf("%s without key", t.Name.Local)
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
	for _, bad := range []string{"<plist><dict><key>a</key></dict></plist>", "<plist><dict><string>a</string></dict></plist>", "<plist><dict><key>a</key><string>b</dict></plist>", "<plist><integer>1</integer></plist>"} {
		if _, err := decodePlist(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestShareFinishesDownloadsInProgress(t *testing.T) {
	setTempDir(t)
	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<20)
	apk := writeShareFile(t, "Notes.apk", big)
	var out, errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(context.Background(), []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1s"}, &out, &errOut)
	}()
	resp := mustVal(http.Get(waitShareURL(t, &out, "http://127.0.0.1:") + "Notes.apk"))(t)
	defer resp.Body.Close()
	mustVal(io.ReadFull(resp.Body, make([]byte, 1)))(t)
	time.Sleep(1500 * time.Millisecond)
	select {
	case code := <-done:
		t.Fatalf("returned %d mid-download", code)
	default:
	}
	if rest, err := io.ReadAll(resp.Body); err != nil || len(rest)+1 != len(big) {
		t.Fatalf("download: %d %v", len(rest)+1, err)
	}
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "letting 1 download(s) in progress finish") {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
}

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

type shareChild struct {
	cmd    *exec.Cmd
	out    *os.File
	stderr *syncBuffer
	tmp    string
	page   string
	exited chan error
}

func startShareChild(t *testing.T, shell string) *shareChild {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix signals only")
	}
	apk := writeShareFile(t, "Notes.apk", []byte("real bytes"))
	r, w, err := os.Pipe()
	must(t, err)
	c := &shareChild{out: r, stderr: &syncBuffer{}, tmp: t.TempDir(), exited: make(chan error, 1)}
	t.Cleanup(func() { r.Close() })
	if shell != "" {
		c.cmd = exec.Command("sh", "-c", shell, os.Args[0])
	} else {
		c.cmd = exec.Command(os.Args[0])
	}
	c.cmd.Env = append(os.Environ(), "TMPDIR="+c.tmp, "GOFASTR_TEST_RUN_ARGS="+strings.Join([]string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "0"}, "\x1f"))
	c.cmd.Stdout, c.cmd.Stderr = w, c.stderr
	must(t, c.cmd.Start())
	w.Close()
	go func() { c.exited <- c.cmd.Wait() }()
	t.Cleanup(func() {
		if c.cmd.ProcessState == nil {
			_ = c.cmd.Process.Kill()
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
		t.Fatalf("no URL:\n%s\n%s", printed.String(), c.stderr.String())
	}
	for sc.Scan() && !strings.HasPrefix(sc.Text(), "Stops ") {
	}
	if len(shareCopies(t, c.tmp)) != 1 {
		t.Fatalf("copies=%v", shareCopies(t, c.tmp))
	}
	return c
}

func (c *shareChild) wait(t *testing.T, what string) int {
	t.Helper()
	select {
	case err := <-c.exited:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		if len(shareCopies(t, c.tmp)) != 0 {
			t.Errorf("copy outlived share")
		}
		if exit != nil && exit.ExitCode() < 0 {
			t.Fatalf("killed: %v\n%s", err, c.stderr.String())
		}
		return c.cmd.ProcessState.ExitCode()
	case <-time.After(20 * time.Second):
		t.Fatalf("did not stop %s", what)
		return -1
	}
}

func (c *shareChild) stopOK(t *testing.T, sig os.Signal, what string) {
	t.Helper()
	must(t, c.cmd.Process.Signal(sig))
	if code := c.wait(t, what); code != 0 {
		t.Errorf("exit %d\n%s", code, c.stderr.String())
	}
}

func TestShareSurvivesAClosedPipe(t *testing.T) {
	c := startShareChild(t, "")
	c.out.Close()
	c.stopOK(t, os.Interrupt, "on Ctrl-C")
}

func TestShareStopsWhenNobodyReadsItsOutput(t *testing.T) {
	c := startShareChild(t, "")
	c.out.Close()
	if b := httpGetString(t, http.DefaultClient, c.page+"Notes.apk"); b != "real bytes" || c.wait(t, "closed output") != 1 || !strings.Contains(c.stderr.String(), "its output could not be written") {
		t.Errorf("body=%q stderr=%s", b, c.stderr.String())
	}
}

func TestShareStopsWhenTheTerminalCloses(t *testing.T) {
	startShareChild(t, "").stopOK(t, syscall.SIGHUP, "on SIGHUP")
}

func TestShareStopsOnSIGTERM(t *testing.T) {
	startShareChild(t, "").stopOK(t, syscall.SIGTERM, "on SIGTERM")
}

func TestShareStoppedBeforeItServes(t *testing.T) {
	apk, tmp := writeShareFile(t, "Notes.apk", []byte("real bytes")), setTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errOut syncBuffer
	if code := run(ctx, []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1m"}, &out, &errOut); code != 130 || !strings.Contains(errOut.String(), "stopped before it started serving") || strings.Contains(out.String(), "http://") || len(shareCopies(t, tmp)) != 0 {
		t.Errorf("exit %d out=%s err=%s", code, out.String(), errOut.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestShareStopsWhenItCannotPrintItsURL(t *testing.T) {
	apk, tmp := writeShareFile(t, "Notes.apk", []byte("real bytes")), setTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errOut syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"share", "--file", apk, "--host", "127.0.0.1", "--port", "0", "--for", "1m"}, failingWriter{}, &errOut)
	}()
	select {
	case code := <-done:
		if code != 1 || !strings.Contains(errOut.String(), "its output could not be written") || len(shareCopies(t, tmp)) != 0 {
			t.Errorf("exit %d\n%s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		cancel()
		<-done
		t.Fatal("timeout")
	}
}

func TestShareKeepsRunningUnderNohup(t *testing.T) {
	c := startShareChild(t, `trap "" HUP; exec "$0"`)
	must(t, c.cmd.Process.Signal(syscall.SIGHUP))
	select {
	case err := <-c.exited:
		t.Fatalf("stopped on ignored SIGHUP: %v\n%s", err, c.stderr.String())
	case <-time.After(300 * time.Millisecond):
	}
	_ = httpGetString(t, http.DefaultClient, c.page)
	c.stopOK(t, os.Interrupt, "on Ctrl-C")
}
