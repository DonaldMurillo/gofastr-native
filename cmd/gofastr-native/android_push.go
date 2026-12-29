package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

func (l pushLibrary) file() string {
	return l.group + "_" + l.name + "-" + l.version + "." + l.ext
}

func (l pushLibrary) url() string {
	return string(l.repo) + strings.ReplaceAll(l.group, ".", "/") + "/" + l.name + "/" + l.version + "/" + l.name + "-" + l.version + "." + l.ext
}

func (l pushLibrary) proprietary() bool {
	return strings.HasPrefix(l.group, "com.google.firebase") || strings.HasPrefix(l.group, "com.google.android.gms") || strings.HasPrefix(l.group, "com.google.android.datatransport")
}

const pushLicenseNotice = `Firebase Cloud Messaging needs Firebase and Google Play services libraries
that are licensed under the Android Software Development Kit License
(https://developer.android.com/studio/terms) and Google APIs Terms of Service
(https://developers.google.com/terms); their use is also covered by the
Firebase terms (https://firebase.google.com/terms). The AndroidX, Kotlin,
okio and other supporting libraries are Apache-2.0. gofastr-native does not
redistribute any of them: this command downloads them for your own build.
`

func runAndroidLibraryCommand(ctx context.Context, cmd, outDesc, acceptDesc, notice string, libraries []pushLibrary, doneMsg func(int, string) string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", outDesc)
	accept := fs.Bool("accept-licenses", false, acceptDesc)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *out == "" || fs.NArg() != 0 {
		fmt.Fprintf(stderr, "usage: gofastr-native %s --out DIR --accept-licenses\n", cmd)
		return 2
	}
	if !*accept {
		fmt.Fprint(stderr, notice)
		return 2
	}
	if err := fetchAndroidLibraries(ctx, *out, libraries, stdout); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, doneMsg(len(libraries), *out))
	return 0
}

func pushLibrariesCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runAndroidLibraryCommand(ctx, "push-libraries",
		"directory for the pinned Firebase Messaging libraries",
		"accept the Android SDK License and Firebase terms for the downloaded libraries",
		pushLicenseNotice+"\nRe-run with --accept-licenses to download them.\n",
		pushLibraries,
		func(n int, out string) string {
			return fmt.Sprintf("Verified %d libraries in %s. Build with --push-libraries %s --push-config google-services.json.", n, out, out)
		}, args, stdout, stderr)
}

func fetchPushLibraries(ctx context.Context, dir string, stdout io.Writer) error {
	return fetchAndroidLibraries(ctx, dir, pushLibraries, stdout)
}

func fetchAndroidLibraries(ctx context.Context, dir string, libraries []pushLibrary, stdout io.Writer) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	client := &http.Client{Timeout: 2 * time.Minute}
	for _, library := range libraries {
		name := library.file()
		info, err := root.Lstat(name)
		if err == nil {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s must be a regular file", name)
			}
			if _, err := verifiedLibrary(root, library); err == nil {
				continue
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fmt.Fprintln(stdout, "download", library.url())
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, library.url(), nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, maxLibrarySize+1))
		response.Body.Close()
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("download %s: %s", library.url(), response.Status)
		}
		if len(body) > maxLibrarySize || projectfs.BytesSHA256(body) != library.sha256 {
			return fmt.Errorf("download %s: SHA-256 does not match the pinned value", library.url())
		}
		if err := publishLibrary(ctx, root, name, body); err != nil {
			return err
		}
	}
	return nil
}

const maxLibrarySize = 64 << 20

func verifiedLibrary(root *os.Root, library pushLibrary) ([]byte, error) {
	data, err := readRegularAsset(root, library.file(), maxLibrarySize)
	if err != nil {
		return nil, err
	}
	if projectfs.BytesSHA256(data) != library.sha256 {
		return nil, fmt.Errorf("%s does not match the pinned SHA-256", library.file())
	}
	return data, nil
}

// Publish by rename so readers never see a partial download and an existing
// link cannot redirect writes to its target.
func publishLibrary(ctx context.Context, root *os.Root, name string, data []byte) error {
	tmp := ".download-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// Give the build the bytes that were verified. Reopening the shared cache
// during unpacking or compilation could pick up a different file.
func stageLibrary(ctx context.Context, source, dir string, library pushLibrary) (string, error) {
	src, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer src.Close()
	data, err := verifiedLibrary(src, library)
	if err != nil {
		return "", err
	}
	build, err := mkRoot(dir)
	if err != nil {
		return "", err
	}
	defer build.Close()
	if err := build.Mkdir("verified", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := build.Lstat("verified")
	if err != nil || !info.IsDir() {
		return "", errors.New("verified library directory must not be a symlink")
	}
	dst, err := build.OpenRoot("verified")
	if err != nil {
		return "", err
	}
	defer dst.Close()
	if err := publishLibrary(ctx, dst, library.file(), data); err != nil {
		return "", err
	}
	return filepath.Join(dir, "verified", library.file()), nil
}

type firebaseValues struct {
	AppID, SenderID, APIKey, ProjectID, StorageBucket string
}

func readGoogleServices(file, appID string) (firebaseValues, error) {
	var config struct {
		ProjectInfo struct {
			ProjectNumber string `json:"project_number"`
			ProjectID     string `json:"project_id"`
			StorageBucket string `json:"storage_bucket"`
		} `json:"project_info"`
		Client []struct {
			ClientInfo struct {
				MobileSDKAppID    string `json:"mobilesdk_app_id"`
				AndroidClientInfo struct {
					PackageName string `json:"package_name"`
				} `json:"android_client_info"`
			} `json:"client_info"`
			APIKey []struct {
				CurrentKey string `json:"current_key"`
			} `json:"api_key"`
		} `json:"client"`
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return firebaseValues{}, err
	}
	if err := json.Unmarshal(b, &config); err != nil {
		return firebaseValues{}, fmt.Errorf("%s: %w", file, err)
	}
	for _, client := range config.Client {
		if client.ClientInfo.AndroidClientInfo.PackageName != appID {
			continue
		}
		v := firebaseValues{AppID: client.ClientInfo.MobileSDKAppID, SenderID: config.ProjectInfo.ProjectNumber, ProjectID: config.ProjectInfo.ProjectID, StorageBucket: config.ProjectInfo.StorageBucket}
		if len(client.APIKey) > 0 {
			v.APIKey = client.APIKey[0].CurrentKey
		}
		if v.AppID == "" || v.SenderID == "" || v.APIKey == "" || v.ProjectID == "" {
			return firebaseValues{}, fmt.Errorf("%s: the %s client lacks an app id, project number, API key or project id", file, appID)
		}
		return v, nil
	}
	return firebaseValues{}, fmt.Errorf("%s has no Android client for application id %s; register the app in the Firebase console", file, appID)
}

func (v firebaseValues) resource() []byte {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<resources>\n")
	for _, entry := range [][2]string{{"google_app_id", v.AppID}, {"gcm_defaultSenderId", v.SenderID}, {"google_api_key", v.APIKey}, {"project_id", v.ProjectID}, {"google_storage_bucket", v.StorageBucket}} {
		if entry[1] != "" {
			b.WriteString("    <string name=\"" + entry[0] + "\" translatable=\"false\">")
			xml.EscapeText(&b, []byte(entry[1]))
			b.WriteString("</string>\n")
		}
	}
	b.WriteString("</resources>\n")
	return b.Bytes()
}

func unpackLibraryAAR(aar, dst string) ([]byte, []string, error) {
	zr, err := zip.OpenReader(aar)
	if err != nil {
		return nil, nil, err
	}
	defer zr.Close()
	root, err := mkRoot(dst)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	var manifest []byte
	var jars []string
	for _, f := range zr.File {
		name := path.Clean(f.Name)
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		switch {
		case name == "AndroidManifest.xml":
			if manifest, err = projectfs.ReadZipEntryLimited(f, 1<<20); err != nil {
				return nil, nil, err
			}
		case name == "classes.jar" || strings.HasPrefix(name, "libs/") && strings.HasSuffix(name, ".jar"):
			jars = append(jars, filepath.Join(dst, filepath.FromSlash(name)))
		case strings.HasPrefix(name, "res/") && strings.Count(name, "/") == 2:
		default:
			continue
		}
		if err := copyZipEntry(root, f, name); err != nil {
			return nil, nil, err
		}
	}
	if manifest == nil {
		return nil, nil, errors.New("no AndroidManifest.xml")
	}
	return manifest, jars, nil
}

func manifestPackage(manifest []byte) (string, error) {
	var m struct {
		Package string `xml:"package,attr"`
	}
	if err := xml.Unmarshal(manifest, &m); err != nil || m.Package == "" {
		return "", errors.New("manifest has no package")
	}
	return m.Package, nil
}

func androidHostPermissions(a app) map[string]bool {
	seen := map[string]bool{
		"android.permission.INTERNET": true, "android.permission.POST_NOTIFICATIONS": true, "android.permission.RECEIVE_BOOT_COMPLETED": true,
		"android.permission.ACCESS_LOCAL_NETWORK": a.AndroidLocalNetwork && a.TargetSDK >= 37,
		"android.permission.ACCESS_NETWORK_STATE": a.NetworkStatus,
		"android.permission.RECORD_AUDIO":         a.MicrophoneUsage != "",
		"android.permission.USE_BIOMETRIC":        a.SecureStorage && a.BiometricUsage != "",
	}
	for k, on := range seen {
		if !on {
			delete(seen, k)
		}
	}
	for _, p := range a.AndroidExtensionPermissions() {
		seen[p] = true
	}
	return seen
}

const androidNS = "http://schemas.android.com/apk/res/android"

type xmlNode struct {
	name     string
	attrs    []xml.Attr
	children []*xmlNode
}

func (n *xmlNode) attr(local string) string {
	for _, a := range n.attrs {
		if a.Name.Space == androidNS && a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func parseXMLNode(b []byte) (*xmlNode, error) {
	decoder := xml.NewDecoder(bytes.NewReader(b))
	var stack []*xmlNode
	var root *xmlNode
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			node := &xmlNode{name: t.Name.Local}
			for _, a := range t.Attr {
				if a.Name.Space == androidNS {
					node.attrs = append(node.attrs, a)
				}
			}
			if len(stack) > 0 {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, node)
			} else {
				root = node
			}
			stack = append(stack, node)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	if root == nil || root.name != "manifest" {
		return nil, errors.New("not an Android manifest")
	}
	return root, nil
}

func (n *xmlNode) write(b *strings.Builder, indent, appID string) {
	b.WriteString(indent + "<" + n.name)
	for _, a := range n.attrs {
		b.WriteString(" android:" + a.Name.Local + "=\"")
		xml.EscapeText(stringWriter{b}, []byte(strings.ReplaceAll(a.Value, "${applicationId}", appID)))
		b.WriteString("\"")
	}
	if len(n.children) == 0 {
		b.WriteString(" />\n")
		return
	}
	b.WriteString(">\n")
	for _, child := range n.children {
		child.write(b, indent+"    ", appID)
	}
	b.WriteString(indent + "</" + n.name + ">\n")
}

type stringWriter struct{ b *strings.Builder }

func (w stringWriter) Write(p []byte) (int, error) { return w.b.Write(p) }

func mergeLibraryManifests(manifests [][]byte, appID string, skip map[string]bool) (string, string, error) {
	var permissions, components []*xmlNode
	seen := map[string]*xmlNode{}
	for _, manifest := range manifests {
		root, err := parseXMLNode(manifest)
		if err != nil {
			return "", "", err
		}
		for _, child := range root.children {
			switch child.name {
			case "uses-permission", "permission":
				name := strings.ReplaceAll(child.attr("name"), "${applicationId}", appID)
				if name == "" || skip[child.name+":"+name] || child.name == "uses-permission" && skip[name] {
					continue
				}
				skip[child.name+":"+name] = true
				permissions = append(permissions, child)
			case "application":
				for _, comp := range child.children {
					name := comp.attr("name")
					if name == "" {
						continue
					}
					key := comp.name + ":" + name
					if existing := seen[key]; existing != nil {
						have := map[string]bool{}
						for _, c := range existing.children {
							have[c.name+":"+c.attr("name")] = true
						}
						for _, c := range comp.children {
							if !have[c.name+":"+c.attr("name")] {
								existing.children = append(existing.children, c)
							}
						}
						continue
					}
					seen[key] = comp
					components = append(components, comp)
				}
			}
		}
	}
	sort.SliceStable(components, func(i, j int) bool { return components[i].attr("name") < components[j].attr("name") })
	var p, c strings.Builder
	for _, node := range permissions {
		node.write(&p, "    ", appID)
	}
	for _, node := range components {
		node.write(&c, "        ", appID)
	}
	return p.String(), c.String(), nil
}

func compilePushResources(r *runner, sdk androidSDK, a app, dir string) ([]string, error) {
	root := filepath.Join(dir, "push")
	values := filepath.Join(root, "values", "res", "values", "gofastr_push.xml")
	if err := r.do("generate Firebase configuration resources", func() error {
		config, err := readGoogleServices(a.PushConfig, a.ID)
		if err != nil {
			return err
		}
		return writeSource(values, config.resource())
	}); err != nil {
		return nil, err
	}
	compiled := filepath.Join(root, "values.zip")
	if err := r.run("compile Firebase configuration resources", sdk.tool("aapt2"), "compile", "-o", compiled, values); err != nil {
		return nil, err
	}
	return []string{"-R", compiled}, nil
}
