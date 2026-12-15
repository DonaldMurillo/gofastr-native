package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func toolingManifest(name string, kind extension.Kind, factory string) extension.Manifest {
	return extension.Manifest{Name: name, API: extension.APIVersion, Kind: kind, Capabilities: []string{name}, IOS: extension.IOS{Factory: factory, Sources: []string{"Adapter.swift"}}, WebView: extension.WebView{Script: "adapter.js"}}
}

func toolingPackage(t *testing.T, manifest extension.Manifest) string {
	t.Helper()
	directory := t.TempDir()
	content, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	protocol, collection, method := "MobileFileExtensionFactory", "__gofastr_file_extension_definitions", "prepare"
	if manifest.Kind == extension.ComponentKind {
		protocol, collection, method = "MobileComponentExtensionFactory", "__gofastr_component_extension_definitions", "mount"
	}
	swift := fmt.Sprintf("import UIKit\nenum %s: %s { static let name = %q }\n", manifest.IOS.Factory, protocol, manifest.Name)
	script := fmt.Sprintf("(window.%s ||= []).push({ name: %q, capabilities: () => ({ %q: 'available' }), %s() {} });", collection, manifest.Name, manifest.Name, method)
	for name, value := range map[string][]byte{extension.ManifestName: content, "Adapter.swift": []byte(swift), "adapter.js": []byte(script)} {
		if err := os.WriteFile(filepath.Join(directory, name), value, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

func toolingGraph(directories ...string) []byte {
	var content bytes.Buffer
	for _, directory := range directories {
		json.NewEncoder(&content).Encode(struct{ Dir string }{directory})
	}
	return content.Bytes()
}

func TestExtensionCheckCatalogAndCollisions(t *testing.T) {
	for _, conflict := range []string{"identity", "factory", "capability", "none"} {
		t.Run(conflict, func(t *testing.T) {
			first := toolingManifest("example.file/v1", "", "First")
			second := toolingManifest("example.component/v1", extension.ComponentKind, "Second")
			switch conflict {
			case "identity":
				second.Name = first.Name
				second.Capabilities = []string{first.Name}
			case "factory":
				second.IOS.Factory = first.IOS.Factory
			case "capability":
				second.Kind = extension.FileKind
				second.Capabilities = first.Capabilities
			}
			firstDir, secondDir := toolingPackage(t, first), toolingPackage(t, second)
			definitions, err := discoverExtensionManifests(toolingGraph(firstDir, secondDir))
			if conflict != "none" {
				if err == nil || !strings.Contains(err.Error(), conflict) || !strings.Contains(err.Error(), "example.file/v1") {
					t.Fatalf("%s: %v", conflict, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			other, err := discoverExtensionManifests(toolingGraph(secondDir, firstDir))
			if err != nil {
				t.Fatal(err)
			}
			var report, reordered bytes.Buffer
			printExtensionReport(&report, definitions)
			printExtensionReport(&reordered, other)
			if report.String() != reordered.String() || !strings.Contains(report.String(), "kind=file") || !strings.Contains(report.String(), "kind=component") || !strings.Contains(report.String(), "no identity/capability/factory collisions") {
				t.Fatal(report.String(), reordered.String())
			}
		})
	}
}

func TestExtensionCheckBoundsAndInvalidAssets(t *testing.T) {
	for _, issue := range []string{"missing", "empty", "oversized", "symlink", "directory", "unknown-kind", "component-capability", "trailing-json"} {
		t.Run(issue, func(t *testing.T) {
			manifest := toolingManifest("example.test/v1", extension.FileKind, "TestAdapter")
			if issue == "unknown-kind" {
				manifest.Kind = "dynamic"
			}
			if issue == "component-capability" {
				manifest.Kind = extension.ComponentKind
				manifest.Capabilities = []string{"other/v1"}
			}
			directory := toolingPackage(t, manifest)
			asset := filepath.Join(directory, "Adapter.swift")
			switch issue {
			case "missing":
				os.Remove(asset)
			case "empty":
				os.WriteFile(asset, nil, 0600)
			case "oversized":
				os.WriteFile(asset, bytes.Repeat([]byte("x"), 512*1024+1), 0600)
			case "symlink":
				os.Remove(asset)
				os.Symlink(filepath.Join(directory, "adapter.js"), asset)
			case "directory":
				os.Remove(asset)
				os.Mkdir(asset, 0700)
			case "trailing-json":
				content, _ := os.ReadFile(filepath.Join(directory, extension.ManifestName))
				os.WriteFile(filepath.Join(directory, extension.ManifestName), append(content, []byte(" {}")...), 0600)
			}
			if _, err := discoverExtensionManifests(toolingGraph(directory)); err == nil {
				t.Fatal("accepted invalid manifest/asset")
			}
		})
	}
	var directories []string
	for index := range 17 {
		directories = append(directories, toolingPackage(t, toolingManifest(fmt.Sprintf("example.item%d/v1", index), extension.FileKind, fmt.Sprintf("Factory%d", index))))
	}
	if _, err := discoverExtensionManifests(toolingGraph(directories...)); err == nil || !strings.Contains(err.Error(), "limit is 16") {
		t.Fatal(err)
	}
	if _, err := discoverExtensionManifests([]byte("not JSON")); err == nil {
		t.Fatal("accepted malformed dependency graph")
	}
}

func TestCompiledExtensionCoreOnlyCatalog(t *testing.T) {
	directory := t.TempDir()
	runner := &runner{ctx: context.Background(), out: io.Discard}
	sources, err := copyIOSExtensions(runner, nil, directory)
	if err != nil || len(sources) != 1 {
		t.Fatal(sources, err)
	}
	content, err := os.ReadFile(sources[0])
	if err != nil || !bytes.Contains(content, []byte("MobileFileExtensions.install([])")) || !bytes.Contains(content, []byte("MobileComponentExtensions.install([])")) {
		t.Fatal(string(content), err)
	}
	if bytes.Contains(content, []byte("GofastrMedia")) || bytes.Contains(content, []byte("GofastrPhoto")) {
		t.Fatal("core-only catalog contains pilot adapters")
	}
}

func TestExtensionCheckCommandBoundary(t *testing.T) {
	directory := toolingPackage(t, toolingManifest("example.test/v1", extension.FileKind, "TestAdapter"))
	bin := t.TempDir()
	graphPath := filepath.Join(bin, "graph.json")
	if err := os.WriteFile(graphPath, toolingGraph(directory), 0600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$*\" = 'list -deps -json ./consumer' ] || exit 27\ncat \"$EXTENSION_GRAPH\"\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		source := filepath.Join(t.TempDir(), "fakego.go")
		program := "package main\nimport(\"os\";\"strings\")\nfunc main(){if strings.Join(os.Args[1:],\" \")!=\"list -deps -json ./consumer\"{os.Exit(27)};b,e:=os.ReadFile(os.Getenv(\"EXTENSION_GRAPH\"));if e!=nil{os.Exit(28)};os.Stdout.Write(b)}"
		if err := os.WriteFile(source, []byte(program), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command("go", "build", "-o", filepath.Join(bin, "go.exe"), source).CombinedOutput(); err != nil {
			t.Fatalf("fake go: %v %s", err, output)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXTENSION_GRAPH", graphPath)
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"extension", "check", "--pkg", "./consumer"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "example.test/v1 kind=file") {
		t.Fatalf("%d %s %s", code, &stdout, &stderr)
	}
	empty := filepath.Join(bin, "empty.json")
	if err := os.WriteFile(empty, toolingGraph(t.TempDir()), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXTENSION_GRAPH", empty)
	stdout.Reset()
	if code := run(context.Background(), []string{"extension", "check", "--pkg", "./consumer"}, &stdout, &stderr); code != 1 || !strings.Contains(stdout.String(), "no compiled extensions") {
		t.Fatalf("empty graph: %d %s", code, &stdout)
	}
	for _, args := range [][]string{{"extension", "check"}, {"extension", "check", "--pkg=-exec=oops"}, {"extension", "wrong"}, {"extension", "check", "--pkg", "./consumer", "extra"}} {
		if code := run(context.Background(), args, io.Discard, io.Discard); code != 2 {
			t.Fatalf("%v: %d", args, code)
		}
	}
}

func TestTransfersExtensionCheckJava(t *testing.T) {
	const name = "gofastr.transfers/v1"
	var stdout, stderr bytes.Buffer
	args := []string{"extension", "check", "--pkg", "../../extension/transfers", "--java"}
	if code := run(t.Context(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("extension check exited %d\n%s\n%s", code, &stdout, &stderr)
	}
	if !strings.Contains(stdout.String(), name+" kind=service") {
		t.Fatalf("transfer service absent from extension check\n%s", &stdout)
	}
	t.Run("SDKCompilation", func(t *testing.T) {
		if _, err := findAndroidSDK(false); err != nil {
			t.Skipf("Android SDK unavailable: %v", err)
		}
		if !strings.Contains(stdout.String(), name+": Java compiles against the Android SDK") {
			t.Fatalf("transfer Java compilation was not verified\n%s", &stdout)
		}
	})
}

func TestExtensionScaffoldCLIAndRollback(t *testing.T) {
	module := t.TempDir()
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.test/author\n\ngo 1.27.3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := scaffoldExtension(&runner{ctx: context.Background(), out: io.Discard}, "example.file/v1", "file", filepath.Join(module, "unrequired"), "", "java"); err == nil || !strings.Contains(err.Error(), "go get "+nativeModulePath) {
		t.Fatalf("module without gofastr-native accepted: %v", err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.test/author\n\ngo 1.27.3\n\nrequire "+nativeModulePath+" v0.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"file", "component", "service"} {
		directory := filepath.Join(module, kind)
		var stdout, stderr bytes.Buffer
		args := []string{"extension", "init", "--name", "example." + kind + "/v1", "--kind", kind, "--out", directory}
		if code := run(context.Background(), append(args, "--dry-run"), &stdout, &stderr); code != 0 {
			t.Fatal(code, &stderr)
		}
		if _, err := os.Stat(directory); !os.IsNotExist(err) {
			t.Fatal("dry run wrote files")
		}
		if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
			t.Fatal(code, &stderr)
		}
		before, err := os.ReadFile(filepath.Join(directory, "adapter.go"))
		if err != nil {
			t.Fatal(err)
		}
		if code := run(context.Background(), args, &stdout, &stderr); code == 0 {
			t.Fatal("overwrote existing directory")
		}
		after, _ := os.ReadFile(filepath.Join(directory, "adapter.go"))
		if !bytes.Equal(before, after) {
			t.Fatal("existing source changed")
		}
		definitions, err := discoverExtensionManifests(toolingGraph(directory))
		if err != nil || len(definitions) != 1 {
			t.Fatal(definitions, err)
		}
		if content, _ := os.ReadFile(filepath.Join(directory, "adapter.go")); !bytes.Contains(content, []byte("package "+kind+"\n")) {
			t.Fatalf("package not derived from --out: %.80s", content)
		}
		command := exec.Command("go", "test", filepath.Join(directory, "adapter.go"), filepath.Join(directory, "adapter_test.go"))
		if content, err := command.CombinedOutput(); err != nil {
			t.Fatalf("generated Go library: %v\n%s", err, content)
		}
	}
	files, err := scaffoldFiles("example.rollback/v1", "file", "rollback")
	if err != nil {
		t.Fatal(err)
	}
	failedDirectory := filepath.Join(module, "rollback")
	writes := 0
	err = writeScaffold(failedDirectory, files, func(path string, content []byte) error {
		writes++
		if writes == 3 {
			return errors.New("disk failure")
		}
		return writeNewScaffoldFile(path, content)
	})
	if err == nil {
		t.Fatal("injected write did not fail")
	}
	if _, err := os.Stat(failedDirectory); !os.IsNotExist(err) {
		t.Fatal("partial scaffold was not rolled back", err)
	}
	for _, name := range []string{"../escape/v1", "safe/v1\nattack", `bad"/v1`, "safe;exec/v1", "Bad/v1", "no-version", strings.Repeat("a", 81) + "/v1"} {
		if _, err := scaffoldFiles(name, "file", "adapter"); err == nil {
			t.Fatalf("unsafe name accepted %q", name)
		}
	}
	if _, err := scaffoldFiles("example/v1", "remote", "adapter"); err == nil {
		t.Fatal("invalid kind accepted")
	}
	if err := scaffoldExtension(&runner{ctx: context.Background(), out: io.Discard}, "example/v1", "file", filepath.Join(t.TempDir(), "no-module"), "", "java"); err == nil {
		t.Fatal("scaffold outside module accepted")
	}
	symlink := filepath.Join(module, "link")
	if err := os.Symlink(t.TempDir(), symlink); err != nil {
		t.Fatal(err)
	}
	if err := scaffoldExtension(&runner{ctx: context.Background(), out: io.Discard}, "example/v1", "file", symlink, "", "java"); err == nil {
		t.Fatal("existing symlink accepted")
	}
}

func TestExtensionScaffoldUIKitAdaptersTypecheck(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit typechecking needs Xcode")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("no physical iOS SDK: %v", err)
	}
	directory := t.TempDir()
	runner := &runner{ctx: context.Background(), out: io.Discard}
	sources, err := copyIOSLibrary(runner, renderios.Sources, filepath.Join(directory, "renderer"), "renderer")
	if err != nil {
		t.Fatal(err)
	}
	var definitions []compiledExtension
	for _, kind := range []string{"file", "component", "service"} {
		files, err := scaffoldFiles("example."+kind+"/v1", kind, "adapter")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, kind)
		if err := writeScaffold(path, files, writeNewScaffoldFile); err != nil {
			t.Fatal(err)
		}
		manifest, err := extension.ParseManifest(files[extension.ManifestName])
		if err != nil {
			t.Fatal(err)
		}
		definitions = append(definitions, compiledExtension{manifest: manifest, directory: path})
	}
	extensions, err := copyIOSExtensions(runner, definitions, filepath.Join(directory, "renderer"))
	if err != nil {
		t.Fatal(err)
	}
	arguments := []string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-typecheck", "-module-name", "ScaffoldChecks", "-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)), "-module-cache-path", filepath.Join(directory, "module-cache")}
	arguments = append(arguments, sources...)
	arguments = append(arguments, extensions...)
	if content, err := exec.Command("xcrun", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("physical arm64 Swift adapter typecheck: %v\n%s", err, content)
	}
}

func TestExtensionScaffoldJavaScriptAdapters(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node is needed to exercise ordinary JavaScript adapters")
	}
	directory := t.TempDir()
	for _, kind := range []string{"file", "component", "service"} {
		files, err := scaffoldFiles("example."+kind+"/v1", kind, "adapter")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, kind+".js"), files["adapter.js"], 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(directory, "checks.cjs")
	if err := os.WriteFile(path, []byte(scaffoldJSChecks), 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("node", path, directory)
	if content, err := command.CombinedOutput(); err != nil {
		t.Fatalf("JavaScript adapter contract: %v\n%s", err, content)
	}
}

const scaffoldJSChecks = `const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const directory = process.argv[2];
const window = {};
const element = () => ({ style: {}, textContent: '', children: [], replaceChildren(...children) { this.children = children; } });
const context = vm.createContext({ window, File, Blob, btoa, TextEncoder, Uint8Array, Intl, document: { createElement: element } });
for (const kind of ['file', 'component', 'service']) vm.runInContext(fs.readFileSync(path.join(directory, kind + '.js'), 'utf8'), context);
(async () => {
  const file = window.__gofastr_file_extension_definitions[0];
  assert.equal(file.capabilities()['example.file/v1'], 'fallback');
  assert.equal(file.prepare({ title: 'Pick', maxBytes: 0 }), null);
  const prepared = file.prepare({ title: 'Pick', maxBytes: 8, extensions: ['.txt'] });
  const result = await prepared.normalize(new File(['hi'], 'note.txt'), prepared.job());
  assert.equal(result.data, 'aGk=');
  await assert.rejects(prepared.normalize(new File(['hi'], 'note.exe'), prepared.job()));
  await assert.rejects(prepared.normalize(new File(['123456789'], 'note.txt'), prepared.job()));
  const cancelled = prepared.job(); cancelled.cancel();
  await assert.rejects(prepared.normalize(new File(['hi'], 'note.txt'), cancelled), error => error.name === 'AbortError');
  const component = window.__gofastr_component_extension_definitions[0];
  const container = element();
  const snapshot = { id: 'text', name: 'example.component/v1', payload: JSON.stringify({ text: '<b>plain text</b>' }) };
  const instance = component.mount(container, snapshot, {});
  assert.equal(container.children[0].textContent, '<b>plain text</b>');
  instance.update({ ...snapshot, payload: JSON.stringify({ text: 'updated' }) });
  assert.equal(container.children[0].textContent, 'updated');
  assert.throws(() => instance.update({ ...snapshot, destinations: { bad: '/arbitrary' } }));
  instance.dispose(); instance.dispose();
  assert.equal(container.children.length, 0);
  instance.update(snapshot); assert.equal(container.children.length, 0);
  const service = window.__gofastr_service_extension_definitions[0];
  assert.equal(service.capabilities()['example.service/v1'], 'available');
  const reading = await service.perform({ fields: ['timeZone', 'locale'] });
  assert.equal(reading.status, 'completed');
  assert.equal(typeof reading.result.timeZone, 'string');
  assert.equal((await service.perform({})).status, 'failed');
})().catch(error => { console.error(error); process.exitCode = 1; });
`

func TestBuildNamesTheRendererABindPackageServes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"build", "--platform", "android-emu", "--pkg", "../../examples/starter/starter", "--dry-run"}, &stdout, &stderr)
	if code == 0 || !strings.Contains(stdout.String()+stderr.String(), "pass --renderer native") {
		t.Fatalf("exit %d\n%s\n%s", code, &stdout, &stderr)
	}
}

func TestCheckBindExportsReadsPlatformAndCgoFiles(t *testing.T) {
	module := t.TempDir()
	files := map[string]string{
		"go.mod":             "module example.test/bind\n\ngo 1.27.3\n",
		"b/stop.go":          "package b\n\nfunc Stop() error { return nil }\nfunc Root() string { return \"/\" }\n",
		"b/start_android.go": "package b\n\nfunc Start(string) error { return nil }\n",
		"b/start_ios.go":     "package b\n\nfunc Start(string) error { return nil }\n",
		"b/start_windows.go": "package b\n\nfunc Start(string) error { return nil }\n",
		"b/render.go":        "package b\n\n// #include <stdlib.h>\nimport \"C\"\n\nfunc Render(string, string) (string, error) { return \"\", nil }\nfunc Dispatch(string, string, string) (string, error) { return \"\", nil }\n",
	}
	for name, content := range files {
		path := filepath.Join(module, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(module)
	runner := &runner{ctx: context.Background(), out: io.Discard}
	for _, goos := range []string{"android", "ios"} {
		if err := checkBindExports(runner, "./b", "native", "", goos); err != nil {
			t.Errorf("%s: %v", goos, err)
		}
	}
	if err := checkBindExports(runner, "./b", "webview", "", "android"); err == nil || !strings.Contains(err.Error(), "pass --renderer native") {
		t.Errorf("webview: %v", err)
	}
	// The Windows host calls Command, which this package lacks.
	if err := checkBindExports(runner, "./b", "win32", "", "windows"); err == nil || !strings.Contains(err.Error(), "does not export Command") || strings.Contains(err.Error(), "pass --renderer") {
		t.Errorf("win32: %v", err)
	}
}

func TestScaffoldAcceptsReplaceOnlyModulesAndRejectsSkippedDirectories(t *testing.T) {
	module := t.TempDir()
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.test/author\n\ngo 1.27.3\n\nreplace "+nativeModulePath+" => ../gofastr-native\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := &runner{ctx: context.Background(), out: io.Discard, dryRun: true}
	if err := scaffoldExtension(runner, "example.ok/v1", "file", filepath.Join(module, "ok"), "", "java"); err != nil {
		t.Errorf("replace-only module: %v", err)
	}
	for _, out := range []string{"_hidden", ".dot", "testdata"} {
		if err := scaffoldExtension(runner, "example.ok/v1", "file", filepath.Join(module, out), "", "java"); err == nil {
			t.Errorf("--out %s accepted", out)
		}
	}
}

func TestPluginScaffoldBuildsAndTests(t *testing.T) {
	module := t.TempDir()
	if err := os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.test/author\n\ngo 1.27.3\n\nrequire "+nativeModulePath+" v0.0.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(module, "feedback")
	var stdout, stderr bytes.Buffer
	args := []string{"plugin", "init", "--name", "example.feedback", "--out", directory}
	if code := run(context.Background(), append(args, "--dry-run"), &stdout, &stderr); code != 0 {
		t.Fatal(code, &stderr)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("dry run wrote files")
	}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatal(code, &stderr)
	}
	if code := run(context.Background(), args, io.Discard, io.Discard); code == 0 {
		t.Fatal("overwrote an existing plugin")
	}
	command := exec.Command("go", "test", filepath.Join(directory, "plugin.go"), filepath.Join(directory, "plugin_test.go"))
	if content, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generated plugin: %v\n%s", err, content)
	}
	for _, name := range []string{"Bad", "a..b", "a/b", "", strings.Repeat("a", 41)} {
		if _, err := pluginFiles(name, "x"); err == nil {
			t.Errorf("name %q accepted", name)
		}
		if code := run(context.Background(), []string{"plugin", "init", "--name", name, "--out", filepath.Join(module, "bad")}, io.Discard, io.Discard); code == 0 {
			t.Errorf("plugin init accepted name %q", name)
		}
	}
}
