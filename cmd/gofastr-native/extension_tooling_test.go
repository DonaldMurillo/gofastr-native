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
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/extgencmd"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func toolingManifest(name string, kind extension.Kind, factory string) extension.Manifest {
	return extension.Manifest{Name: name, API: extension.APIVersion, Kind: kind, Capabilities: []string{name}, IOS: extension.IOS{Factory: factory, Sources: []string{"Adapter.swift"}}, WebView: extension.WebView{Script: "adapter.js"}}
}

func toolingPackage(t *testing.T, manifest extension.Manifest) string {
	t.Helper()
	dir := t.TempDir()
	protocol, collection, method := "MobileFileExtensionFactory", "__gofastr_file_extension_definitions", "prepare"
	if manifest.Kind == extension.ComponentKind {
		protocol, collection, method = "MobileComponentExtensionFactory", "__gofastr_component_extension_definitions", "mount"
	}
	swift := fmt.Sprintf("import UIKit\nenum %s: %s { static let name = %q }\n", manifest.IOS.Factory, protocol, manifest.Name)
	script := fmt.Sprintf("(window.%s ||= []).push({ name: %q, capabilities: () => ({ %q: 'available' }), %s() {} });", collection, manifest.Name, manifest.Name, method)
	for name, val := range map[string][]byte{extension.ManifestName: mustMarshalJSON(t, manifest), "Adapter.swift": []byte(swift), "adapter.js": []byte(script)} {
		testWriteFile(t, filepath.Join(dir, name), val, 0o600)
	}
	return dir
}

func toolingGraph(dirs ...string) []byte {
	var b bytes.Buffer
	for _, d := range dirs {
		_ = json.NewEncoder(&b).Encode(struct{ Dir string }{d})
	}
	return b.Bytes()
}

func TestExtensionCheckCatalogAndCollisions(t *testing.T) {
	for _, conflict := range []string{"identity", "factory", "capability", "none"} {
		t.Run(conflict, func(t *testing.T) {
			first, second := toolingManifest("example.file/v1", "", "First"), toolingManifest("example.component/v1", extension.ComponentKind, "Second")
			switch conflict {
			case "identity":
				second.Name, second.Capabilities = first.Name, []string{first.Name}
			case "factory":
				second.IOS.Factory = first.IOS.Factory
			case "capability":
				second.Kind, second.Capabilities = extension.FileKind, first.Capabilities
			}
			d1, d2 := toolingPackage(t, first), toolingPackage(t, second)
			defs, err := discoverExtensionManifests(toolingGraph(d1, d2))
			if conflict != "none" {
				if err == nil || !strings.Contains(err.Error(), conflict) || !strings.Contains(err.Error(), "example.file/v1") {
					t.Fatalf("%s: %v", conflict, err)
				}
				return
			}
			must(t, err)
			other := mustVal(discoverExtensionManifests(toolingGraph(d2, d1)))(t)
			var r1, r2 bytes.Buffer
			printExtensionReport(&r1, defs)
			printExtensionReport(&r2, other)
			if r1.String() != r2.String() {
				t.Fatalf("order changed:\n%s\n%s", &r1, &r2)
			}
			assertContainsAll(t, "report", r1.String(), "kind=file", "kind=component", "no identity/capability/factory collisions")
		})
	}
}

func TestExtensionCheckBoundsAndInvalidAssets(t *testing.T) {
	for _, issue := range []string{"missing", "empty", "oversized", "symlink", "directory", "unknown-kind", "component-capability", "trailing-json"} {
		t.Run(issue, func(t *testing.T) {
			m := toolingManifest("example.test/v1", extension.FileKind, "TestAdapter")
			if issue == "unknown-kind" {
				m.Kind = "dynamic"
			} else if issue == "component-capability" {
				m.Kind, m.Capabilities = extension.ComponentKind, []string{"other/v1"}
			}
			dir := toolingPackage(t, m)
			asset := filepath.Join(dir, "Adapter.swift")
			switch issue {
			case "missing":
				_ = os.Remove(asset)
			case "empty":
				mustWrite(t, asset, "")
			case "oversized":
				testWriteFile(t, asset, bytes.Repeat([]byte("x"), 512*1024+1), 0o600)
			case "symlink":
				_ = os.Remove(asset)
				_ = os.Symlink(filepath.Join(dir, "adapter.js"), asset)
			case "directory":
				_ = os.Remove(asset)
				mustMkdir(t, asset)
			case "trailing-json":
				p := filepath.Join(dir, extension.ManifestName)
				mustWrite(t, p, mustReadStr(t, p)+" {}")
			}
			if _, err := discoverExtensionManifests(toolingGraph(dir)); err == nil {
				t.Fatal("accepted invalid")
			}
		})
	}
	var dirs []string
	for i := range 17 {
		dirs = append(dirs, toolingPackage(t, toolingManifest(fmt.Sprintf("example.item%d/v1", i), extension.FileKind, fmt.Sprintf("Factory%d", i))))
	}
	if _, err := discoverExtensionManifests(toolingGraph(dirs...)); err == nil || !strings.Contains(err.Error(), "limit is 16") {
		t.Fatal(err)
	}
	if _, err := discoverExtensionManifests([]byte("not JSON")); err == nil {
		t.Fatal("accepted malformed graph")
	}
}

func TestCompiledExtensionCoreOnlyCatalog(t *testing.T) {
	sources := mustVal(copyIOSExtensions(&runner{ctx: context.Background(), out: io.Discard}, nil, t.TempDir()))(t)
	if len(sources) != 1 {
		t.Fatal(sources)
	}
	content := mustReadStr(t, sources[0])
	assertContainsAll(t, "catalog", content, "MobileFileExtensions.install([])", "MobileComponentExtensions.install([])")
	assertNotContainsAny(t, "catalog", content, "GofastrMedia", "GofastrPhoto")
}

func TestExtensionCheckCommandBoundary(t *testing.T) {
	dir, bin := toolingPackage(t, toolingManifest("example.test/v1", extension.FileKind, "TestAdapter")), t.TempDir()
	graphPath := filepath.Join(bin, "graph.json")
	testWriteFile(t, graphPath, toolingGraph(dir), 0o600)
	testWriteFile(t, filepath.Join(bin, "go"), []byte("#!/bin/sh\n[ \"$*\" = 'list -deps -json ./consumer' ] || exit 27\ncat \"$EXTENSION_GRAPH\"\n"), 0o700)
	if runtime.GOOS == "windows" {
		src := filepath.Join(t.TempDir(), "fakego.go")
		mustWrite(t, src, "package main\nimport(\"os\";\"strings\")\nfunc main(){if strings.Join(os.Args[1:],\" \")!=\"list -deps -json ./consumer\"{os.Exit(27)};b,e:=os.ReadFile(os.Getenv(\"EXTENSION_GRAPH\"));if e!=nil{os.Exit(28)};os.Stdout.Write(b)}")
		if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "go.exe"), src).CombinedOutput(); err != nil {
			t.Fatalf("fake go: %v %s", err, out)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EXTENSION_GRAPH", graphPath)
	out, _ := assertCLI(t, 0, "", "extension", "check", "--pkg", "./consumer")
	assertContainsAll(t, "check", out, "example.test/v1 kind=file")
	empty := filepath.Join(bin, "empty.json")
	testWriteFile(t, empty, toolingGraph(t.TempDir()), 0o600)
	t.Setenv("EXTENSION_GRAPH", empty)
	out, _ = assertCLI(t, 1, "", "extension", "check", "--pkg", "./consumer")
	assertContainsAll(t, "empty", out, "no compiled extensions")
	for _, args := range [][]string{{"extension", "check"}, {"extension", "check", "--pkg=-exec=oops"}, {"extension", "wrong"}, {"extension", "check", "--pkg", "./consumer", "extra"}} {
		assertCLI(t, 2, "", args...)
	}
}

func TestTransfersExtensionCheckJava(t *testing.T) {
	const name = "gofastr.transfers/v1"
	stdout, _ := assertCLI(t, 0, "", "extension", "check", "--pkg", "../../extension/transfers", "--java")
	assertContainsAll(t, "transfers", stdout, name+" kind=service")
	t.Run("SDKCompilation", func(t *testing.T) {
		if _, err := findAndroidSDK(false); err != nil {
			t.Skipf("Android SDK unavailable: %v", err)
		}
		assertContainsAll(t, "check", stdout, name+": Java compiles against the Android SDK")
	})
}

func TestExtensionScaffoldCLIAndRollback(t *testing.T) {
	module, r := t.TempDir(), &runner{ctx: context.Background(), out: io.Discard}
	mustWrite(t, filepath.Join(module, "go.mod"), "module example.test/author\n\ngo 1.27.3\n")
	if err := scaffoldExtension(r, "example.file/v1", "file", filepath.Join(module, "unrequired"), "", "java"); err == nil || !strings.Contains(err.Error(), "go get "+nativeModulePath) {
		t.Fatalf("no dep: %v", err)
	}
	mustWrite(t, filepath.Join(module, "go.mod"), "module example.test/author\n\ngo 1.27.3\n\nrequire "+nativeModulePath+" v0.0.1\n")
	for _, kind := range []string{"file", "component", "service"} {
		dir := filepath.Join(module, kind)
		args := []string{"extension", "init", "--name", "example." + kind + "/v1", "--kind", kind, "--out", dir}
		assertCLI(t, 0, "", append(args, "--dry-run")...)
		if projectfs.FileExists(dir) {
			t.Fatal("dry-run wrote dir")
		}
		assertCLI(t, 0, "", args...)
		before := mustRead(t, filepath.Join(dir, "adapter.go"))
		if code, _, _ := runCLI(t, args...); code == 0 || !bytes.Equal(before, mustRead(t, filepath.Join(dir, "adapter.go"))) {
			t.Fatal("overwrote existing")
		}
		if defs, err := discoverExtensionManifests(toolingGraph(dir)); err != nil || len(defs) != 1 || !bytes.Contains(before, []byte("package "+kind+"\n")) {
			t.Fatalf("discover: %v %v", defs, err)
		}
		if out, err := exec.Command("go", "test", filepath.Join(dir, "adapter.go"), filepath.Join(dir, "adapter_test.go")).CombinedOutput(); err != nil {
			t.Fatalf("go test: %v\n%s", err, out)
		}
	}
	files := mustVal(scaffoldFiles("example.rollback/v1", "file", "rollback"))(t)
	failDir, writes := filepath.Join(module, "rollback"), 0
	if err := writeScaffold(failDir, files, func(p string, c []byte) error {
		if writes++; writes == 3 {
			return errors.New("disk failure")
		}
		return writeNewScaffoldFile(p, c)
	}); err == nil || projectfs.FileExists(failDir) {
		t.Fatalf("rollback: %v", err)
	}
	for _, name := range []string{"../escape/v1", "safe/v1\nattack", `bad"/v1`, "safe;exec/v1", "Bad/v1", "no-version", strings.Repeat("a", 81) + "/v1"} {
		if _, err := scaffoldFiles(name, "file", "adapter"); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	if _, err := scaffoldFiles("example/v1", "remote", "adapter"); err == nil {
		t.Fatal("invalid kind")
	}
	if err := scaffoldExtension(r, "example/v1", "file", filepath.Join(t.TempDir(), "no-module"), "", "java"); err == nil {
		t.Fatal("outside module")
	}
	link := filepath.Join(module, "link")
	must(t, os.Symlink(t.TempDir(), link))
	if err := scaffoldExtension(r, "example/v1", "file", link, "", "java"); err == nil {
		t.Fatal("symlink accepted")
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
	dir, r := t.TempDir(), &runner{ctx: context.Background(), out: io.Discard}
	sources := mustVal(copyIOSLibrary(r, renderios.Sources, filepath.Join(dir, "renderer"), "renderer"))(t)
	var defs []compiledExtension
	for _, kind := range []string{"file", "component", "service"} {
		files, p := mustVal(scaffoldFiles("example."+kind+"/v1", kind, "adapter"))(t), filepath.Join(dir, kind)
		must(t, writeScaffold(p, files, writeNewScaffoldFile))
		defs = append(defs, compiledExtension{manifest: mustVal(extension.ParseManifest(files[extension.ManifestName]))(t), directory: p})
	}
	exts := mustVal(copyIOSExtensions(r, defs, filepath.Join(dir, "renderer")))(t)
	args := append(append([]string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-typecheck", "-module-name", "ScaffoldChecks", "-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)), "-module-cache-path", filepath.Join(dir, "module-cache")}, sources...), exts...)
	if out, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v\n%s", err, out)
	}
}

func TestExtensionScaffoldJavaScriptAdapters(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node needed")
	}
	dir := t.TempDir()
	for _, kind := range []string{"file", "component", "service"} {
		testWriteFile(t, filepath.Join(dir, kind+".js"), mustVal(scaffoldFiles("example."+kind+"/v1", kind, "adapter"))(t)["adapter.js"], 0o600)
	}
	p := filepath.Join(dir, "checks.cjs")
	mustWrite(t, p, `const assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm'),path=require('node:path');
const dir=process.argv[2],window={},el=()=>({style:{},textContent:'',children:[],replaceChildren(...c){this.children=c;}});
const ctx=vm.createContext({window,File,Blob,btoa,TextEncoder,Uint8Array,Intl,document:{createElement:el}});
for(const k of['file','component','service'])vm.runInContext(fs.readFileSync(path.join(dir,k+'.js'),'utf8'),ctx);
(async()=>{
 const f=window.__gofastr_file_extension_definitions[0];assert.equal(f.capabilities()['example.file/v1'],'fallback');assert.equal(f.prepare({title:'Pick',maxBytes:0}),null);
 const pr=f.prepare({title:'Pick',maxBytes:8,extensions:['.txt']});assert.equal((await pr.normalize(new File(['hi'],'note.txt'),pr.job())).data,'aGk=');
 await assert.rejects(pr.normalize(new File(['hi'],'note.exe'),pr.job()));await assert.rejects(pr.normalize(new File(['123456789'],'note.txt'),pr.job()));
 const c=pr.job();c.cancel();await assert.rejects(pr.normalize(new File(['hi'],'note.txt'),c),e=>e.name==='AbortError');
 const comp=window.__gofastr_component_extension_definitions[0],box=el(),snap={id:'text',name:'example.component/v1',payload:JSON.stringify({text:'<b>plain text</b>'})};
 const inst=comp.mount(box,snap,{});assert.equal(box.children[0].textContent,'<b>plain text</b>');
 inst.update({...snap,payload:JSON.stringify({text:'updated'})});assert.equal(box.children[0].textContent,'updated');
 assert.throws(()=>inst.update({...snap,destinations:{bad:'/arbitrary'}}));
 inst.dispose();inst.dispose();assert.equal(box.children.length,0);inst.update(snap);assert.equal(box.children.length,0);
 const svc=window.__gofastr_service_extension_definitions[0];assert.equal(svc.capabilities()['example.service/v1'],'available');
 const r=await svc.perform({fields:['timeZone','locale']});assert.equal(r.status,'completed');assert.equal(typeof r.result.timeZone,'string');
 assert.equal((await svc.perform({})).status,'failed');
})().catch(e=>{console.error(e);process.exitCode=1;});`)
	if out, err := exec.Command("node", p, dir).CombinedOutput(); err != nil {
		t.Fatalf("JS contract: %v\n%s", err, out)
	}
}

func TestBuildNamesTheRendererABindPackageServes(t *testing.T) {
	if code, out, errOut := runCLI(t, "build", "--platform", "android-emu", "--pkg", "../../examples/starter/starter", "--dry-run"); code == 0 || !strings.Contains(out+errOut, "pass --renderer native") {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
}

func TestCheckBindExportsReadsPlatformAndCgoFiles(t *testing.T) {
	module := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":             "module example.test/bind\n\ngo 1.27.3\n",
		"b/stop.go":          "package b\nfunc Stop() error { return nil }\nfunc Root() string { return \"/\" }\n",
		"b/start_android.go": "package b\nfunc Start(string) error { return nil }\n",
		"b/start_ios.go":     "package b\nfunc Start(string) error { return nil }\n",
		"b/start_windows.go": "package b\nfunc Start(string) error { return nil }\n",
		"b/render.go":        "package b\n// #include <stdlib.h>\nimport \"C\"\nfunc Render(string, string) (string, error) { return \"\", nil }\nfunc Dispatch(string, string, string) (string, error) { return \"\", nil }\n",
	} {
		mustWrite(t, filepath.Join(module, filepath.FromSlash(name)), content)
	}
	t.Chdir(module)
	r := &runner{ctx: context.Background(), out: io.Discard}
	for _, goos := range []string{"android", "ios"} {
		must(t, checkBindExports(r, "./b", "native", "", goos))
	}
	if err := checkBindExports(r, "./b", "webview", "", "android"); err == nil || !strings.Contains(err.Error(), "pass --renderer native") {
		t.Errorf("webview: %v", err)
	}
	if err := checkBindExports(r, "./b", "win32", "", "windows"); err == nil || !strings.Contains(err.Error(), "does not export Command") || strings.Contains(err.Error(), "pass --renderer") {
		t.Errorf("win32: %v", err)
	}
}

func TestScaffoldAcceptsReplaceOnlyModulesAndRejectsSkippedDirectories(t *testing.T) {
	module := t.TempDir()
	mustWrite(t, filepath.Join(module, "go.mod"), "module example.test/author\n\ngo 1.27.3\n\nreplace "+nativeModulePath+" => ../gofastr-native\n")
	r := &runner{ctx: context.Background(), out: io.Discard, dryRun: true}
	must(t, scaffoldExtension(r, "example.ok/v1", "file", filepath.Join(module, "ok"), "", "java"))
	for _, out := range []string{"_hidden", ".dot", "testdata"} {
		if scaffoldExtension(r, "example.ok/v1", "file", filepath.Join(module, out), "", "java") == nil {
			t.Errorf("accepted %s", out)
		}
	}
}

func TestPluginScaffoldBuildsAndTests(t *testing.T) {
	module := t.TempDir()
	mustWrite(t, filepath.Join(module, "go.mod"), "module example.test/author\n\ngo 1.27.3\n\nrequire "+nativeModulePath+" v0.0.1\n")
	dir := filepath.Join(module, "feedback")
	args := []string{"plugin", "init", "--name", "example.feedback", "--out", dir}
	assertCLI(t, 0, "", append(args, "--dry-run")...)
	if projectfs.FileExists(dir) {
		t.Fatal("dry-run wrote dir")
	}
	assertCLI(t, 0, "", args...)
	if code, _, _ := runCLI(t, args...); code == 0 {
		t.Fatal("overwrote plugin")
	}
	if out, err := exec.Command("go", "test", filepath.Join(dir, "plugin.go"), filepath.Join(dir, "plugin_test.go")).CombinedOutput(); err != nil {
		t.Fatalf("plugin test: %v\n%s", err, out)
	}
	for _, name := range []string{"Bad", "a..b", "a/b", "", strings.Repeat("a", 41)} {
		if _, err := pluginFiles(name, "x"); err == nil {
			t.Errorf("accepted %q", name)
		}
		if code, _, _ := runCLI(t, "plugin", "init", "--name", name, "--out", filepath.Join(module, "bad")); code == 0 {
			t.Errorf("cli accepted %q", name)
		}
	}
}

func TestKotlinSourceHelpers(t *testing.T) {
	srcs := []string{"a/One.java", "b/Two.kt", "c/Three.KT", "d/Four.java"}
	if !slices.Equal(splitKotlinSources(srcs), []string{"b/Two.kt", "c/Three.KT"}) || !slices.Equal(javaSources(srcs), []string{"a/One.java", "d/Four.java"}) || len(srcs) != 4 {
		t.Fatal("source split")
	}
	jars := []string{
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-1.8.22.jar"),
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-jdk8-1.8.22.jar"),
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-common-1.8.22.jar"),
		filepath.Join("billing", "com.android.billingclient_billing-9.2.1.jar"),
	}
	if !slices.Equal(withKotlinStdlib(jars, "pinned.jar"), append(slices.Clone(jars[1:]), "pinned.jar")) {
		t.Fatal("withKotlinStdlib")
	}
	if kotlinArgQuote(`C:\My Files\a "b".kt`) != `"C:\\My Files\\a \"b\".kt"` || kotlinArgQuote("/tmp/A.kt") != "/tmp/A.kt" {
		t.Fatal("kotlinArgQuote")
	}
}

func TestKotlinStdlibNoticesAreStagedForPackaging(t *testing.T) {
	assets := t.TempDir()
	must(t, writeKotlinStdlibNotices(assets))
	for name, want := range map[string]string{"LICENSE.txt": "TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION", "COPYRIGHT.txt": "JetBrains s.r.o. and Kotlin Programming Language contributors"} {
		assertContainsAll(t, name, mustReadStr(t, filepath.Join(assets, "kotlin", name)), want)
	}
}

func TestKotlinToolchainArgs(t *testing.T) {
	tc := kotlintoolchain.Toolchain{Command: []string{"kotlinc"}, Stdlib: "stdlib.jar"}
	joined := strings.Join(tc.Args("out", []string{"A.kt", "B.java"}, kotlintoolchain.Options{Classpath: []string{"android.jar", "classes.jar"}, Android: true}), " ")
	assertContainsAll(t, "args", joined, "-no-stdlib", "-no-reflect", "-jvm-target 11", "-d out", "-no-jdk", "-nowarn", "-classpath "+strings.Join([]string{"android.jar", "classes.jar", "stdlib.jar"}, string(os.PathListSeparator)))
	if !strings.HasSuffix(joined, "A.kt B.java") {
		t.Errorf("sources not last: %q", joined)
	}
	if jvm := tc.Args("out", nil, kotlintoolchain.Options{Warnings: true}); slices.Contains(jvm, "-no-jdk") || slices.Contains(jvm, "-nowarn") {
		t.Errorf("jvm=%q", jvm)
	}
}

func TestKotlinToolchainCommandCheck(t *testing.T) {
	cache := t.TempDir()
	t.Setenv(kotlintoolchain.EnvCompiler, "")
	t.Setenv("PATH", t.TempDir())
	code, out, errOut := runCLI(t, "kotlin-toolchain", "--check", "--dir", cache)
	if jdkTool("java") == "" {
		if code != 1 || !strings.Contains(errOut, "needs a JDK") {
			t.Fatalf("no JDK: %d %s %s", code, out, errOut)
		}
		return
	}
	if code != 1 || !strings.Contains(out, "pinned Kotlin "+kotlintoolchain.Version) || strings.Count(out, "missing ") != len(kotlintoolchain.Compiler) {
		t.Fatalf("empty: %d\n%s%s", code, out, errOut)
	}
	kotlinc := filepath.Join(t.TempDir(), "kotlinc")
	testWriteFile(t, kotlinc, []byte("#!/bin/sh\n"), 0o700)
	t.Setenv(kotlintoolchain.EnvCompiler, kotlinc)
	if out, _ = assertCLI(t, 1, "", "kotlin-toolchain", "--check", "--dir", cache); !strings.Contains(out, "Kotlin compiler: "+kotlintoolchain.EnvCompiler) || strings.Count(out, "missing ") != 1 {
		t.Fatalf("env kotlinc:\n%s", out)
	}
	mustWrite(t, filepath.Join(cache, kotlintoolchain.Stdlib.File()), "not the jar")
	if out, _ = assertCLI(t, 1, "", "kotlin-toolchain", "--check", "--dir", cache); !strings.Contains(out, "missing ") {
		t.Fatalf("damaged stdlib:\n%s", out)
	}
	t.Setenv(kotlintoolchain.EnvCompiler, filepath.Join(t.TempDir(), "absent"))
	assertCLI(t, 1, "is not a kotlinc executable", "kotlin-toolchain", "--check", "--dir", cache)
	assertCLI(t, 2, "", "kotlin-toolchain", "extra")
}

func TestExtGenLanguages(t *testing.T) {
	for val, want := range map[string]string{"": "", "all": "swift kotlin java", "kotlin": "kotlin", "swift, kotlin,swift": "swift kotlin"} {
		langs, err := extgencmd.ParseExtGenLanguages(val)
		var names []string
		for _, l := range langs {
			names = append(names, string(l))
		}
		if err != nil || strings.Join(names, " ") != want {
			t.Errorf("%q -> %q %v", val, names, err)
		}
	}
	for _, bad := range []string{"rust", "swift,", "Swift"} {
		if _, err := extgencmd.ParseExtGenLanguages(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestIOSFrameworkArgs(t *testing.T) {
	defs := []compiledExtension{
		{manifest: extension.Manifest{IOS: extension.IOS{Frameworks: []string{"CoreNFC", "HealthKit"}, WeakFrameworks: []string{"ARKit"}}}},
		{manifest: extension.Manifest{IOS: extension.IOS{WeakFrameworks: []string{"HealthKit", "WeatherKit"}}}},
	}
	if got := strings.Join(iosFrameworkArgs(defs), " "); got != "-framework CoreNFC -framework HealthKit -weak_framework ARKit -weak_framework WeatherKit" || len(iosFrameworkArgs(nil)) != 0 {
		t.Fatalf("args = %q", got)
	}
}

func TestAndroidExtensionQueriesAndFeaturesManifest(t *testing.T) {
	a := nativeApp(t).forAndroid(35)
	a.AndroidNFC, a.BluetoothLE = true, true
	a.Extensions = []compiledExtension{
		{manifest: extension.Manifest{Name: "example.one/v1", Android: &extension.Android{Queries: []string{"com.example.scanner", "android.media.action.IMAGE_CAPTURE"}, Features: []extension.AndroidFeature{{Name: "android.hardware.nfc", Required: true}, {Name: "android.hardware.usb.host"}}}}},
		{manifest: extension.Manifest{Name: "example.two/v1", Android: &extension.Android{Queries: []string{"com.example.scanner"}, Features: []extension.AndroidFeature{{Name: "android.hardware.nfc"}, {Name: "android.hardware.usb.host", Required: true}, {Name: "android.software.leanback"}}}}},
	}
	if q := a.AndroidExtensionQueries(); len(q) != 2 || q[0].Action != "android.media.action.IMAGE_CAPTURE" || q[1].Package != "com.example.scanner" {
		t.Fatalf("queries=%+v", q)
	}
	if !slices.Equal(a.AndroidManifestFeatures(), []extension.AndroidFeature{{Name: "android.hardware.bluetooth_le"}, {Name: "android.hardware.nfc", Required: true}, {Name: "android.hardware.usb.host", Required: true}, {Name: "android.software.leanback"}}) {
		t.Fatalf("features=%+v", a.AndroidManifestFeatures())
	}
	manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
	wellFormed(t, "manifest", manifest)
	assertContainsAll(t, "manifest", string(manifest), `<package android:name="com.example.scanner" />`, `<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`, `<uses-feature android:name="android.hardware.nfc" android:required="true" />`, `<uses-feature android:name="android.hardware.bluetooth_le" android:required="false" />`, `<uses-feature android:name="android.hardware.usb.host" android:required="true" />`, `<uses-feature android:name="android.software.leanback" android:required="false" />`)
	if bytes.Count(manifest, []byte(`android:name="android.hardware.nfc"`)) != 1 || bytes.Count(manifest, []byte(`<package android:name="com.example.scanner" />`)) != 1 {
		t.Error("duplicate entry")
	}
}

func TestIOSExtensionUsageKeepsAppOwnedKeys(t *testing.T) {
	a := nativeApp(t)
	a.Calendar, a.SecureStorage, a.Location, a.PhotoLibraryUsage = true, true, true, "Choose photos."
	a.Extensions = []compiledExtension{{manifest: extension.Manifest{Name: "example.keys/v1", IOS: extension.IOS{UsageDescriptions: map[string]string{
		"NSFaceIDUsageDescription": "Extension text", "NSCalendarsFullAccessUsageDescription": "Extension text",
		"NSLocationWhenInUseUsageDescription": "Extension text", "NSPhotoLibraryUsageDescription": "Extension text",
		"NSContactsUsageDescription": "Find friends.",
	}}}}}
	merged, _ := mergeIOSExtensionPlist(a)
	if len(merged.IOSExtensionUsage) != 1 || merged.IOSExtensionUsage[0].Key != "NSContactsUsageDescription" {
		t.Fatalf("usage=%+v", merged.IOSExtensionUsage)
	}
	plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", merged)
	wellFormed(t, "Info.plist", plist)
	for _, k := range []string{"NSFaceIDUsageDescription", "NSCalendarsFullAccessUsageDescription", "NSLocationWhenInUseUsageDescription", "NSPhotoLibraryUsageDescription", "NSContactsUsageDescription"} {
		if bytes.Count(plist, []byte("<key>"+k+"</key>")) != 1 {
			t.Errorf("%s count != 1", k)
		}
	}
}

func kotlinTestToolchain(t *testing.T) kotlintoolchain.Toolchain {
	t.Helper()
	r := &runner{ctx: context.Background(), out: io.Discard}
	cache, err := kotlinCacheDir(r, "")
	if err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	tc, missing, err := kotlintoolchain.Find(cache, kotlinLookup(r))
	if err != nil || len(missing) > 0 {
		t.Skipf("NOT RUN: kotlin toolchain missing (%v)", err)
	}
	return tc
}

func TestKotlinExtensionScaffoldsCompileAndDex(t *testing.T) {
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	if _, err := os.Stat(sdk.androidJar); err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	tc, dir, r := kotlinTestToolchain(t), t.TempDir(), &runner{ctx: context.Background(), out: io.Discard}
	sources := mustVal(prepareAndroidRenderer(r, filepath.Join(dir, "renderer")))(t)
	var defs []compiledExtension
	for _, kind := range []string{"file", "component", "service"} {
		files := mustVal(scaffoldFilesFor("example.kotlin-"+kind+"/v1", kind, "adapter", "kotlin"))(t)
		capKind := strings.ToUpper(kind[:1]) + kind[1:]
		if _, hasJava := files["ExampleKotlin"+capKind+"V1"+capKind+".java"]; hasJava {
			t.Fatal("wrote Java")
		}
		p := filepath.Join(dir, kind)
		must(t, writeScaffold(p, files, writeNewScaffoldFile))
		m, err := extension.ParseManifest(files[extension.ManifestName])
		if err != nil || !m.Android.HasKotlin() || !strings.HasSuffix(m.Android.Sources[0], ".kt") || !bytes.Contains(files["README.md"], []byte("native Android (Kotlin)")) {
			t.Fatalf("%s: %v", kind, err)
		}
		defs = append(defs, compiledExtension{manifest: m, directory: p})
		for _, s := range m.Android.Sources {
			sources = append(sources, filepath.Join(p, s))
		}
	}
	var rep bytes.Buffer
	if failures := compileExtensionAndroid(context.Background(), &rep, defs); failures != 0 || strings.Count(rep.String(), "Java and Kotlin compiles against the Android SDK") != 3 {
		t.Fatalf("check: %d\n%s", failures, &rep)
	}
	classes := filepath.Join(dir, "classes")
	must(t, compileKotlin(r, tc, classes, sources, []string{sdk.androidJar}, true))
	compileAndroidSDKJava(t, sdk, classes, []string{tc.Stdlib, classes}, javaSources(sources), "javac")
	for _, cls := range []string{"example/kotlin_file/v1/ExampleKotlinFileV1File.class", "example/kotlin_service/v1/ExampleKotlinServiceV1Service.class", "dev/gofastr/nativeui/Extensions.class"} {
		mustVal(os.Stat(filepath.Join(classes, filepath.FromSlash(cls))))(t)
	}
	classFiles, dex := mustVal(listFiles(classes, ".class"))(t), filepath.Join(dir, "dex")
	mustMkdir(t, dex)
	if out, err := exec.Command(sdk.tool("d8"), append(append([]string{"--release", "--min-api", "26", "--lib", sdk.androidJar, "--output", dex}, classFiles...), tc.Stdlib)...).CombinedOutput(); err != nil {
		t.Fatalf("d8: %v\n%s", err, out)
	}
	assertContainsAll(t, "classes.dex", mustReadStr(t, filepath.Join(dex, "classes.dex")), "Lexample/kotlin_component/v1/ExampleKotlinComponentV1Component;", "Lkotlin/collections/MapsKt;")
}

func TestExtensionCheckSwift(t *testing.T) {
	if testing.Short() {
		t.Skip("NOT RUN: -short")
	}
	if _, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output(); err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	dir := t.TempDir()
	var defs []compiledExtension
	for _, name := range []string{"good", "broken"} {
		files, p := mustVal(scaffoldFiles("example."+name+"/v1", "service", "adapter"))(t), filepath.Join(dir, name)
		if name == "broken" {
			files["Adapter.swift"] = append(files["Adapter.swift"], []byte("\nlet broken: Int = \"text\"\n")...)
		}
		must(t, writeScaffold(p, files, writeNewScaffoldFile))
		defs = append(defs, compiledExtension{manifest: mustVal(extension.ParseManifest(files[extension.ManifestName]))(t), directory: p})
	}
	var rep bytes.Buffer
	if failures := checkExtensionSwift(context.Background(), &rep, defs); failures != 1 {
		t.Fatalf("failures=%d\n%s", failures, &rep)
	}
	assertContainsAll(t, "swift check", rep.String(), "example.good/v1: Swift compiles against the UIKit renderer", "example.broken/v1: error: Swift does not compile", filepath.Join(dir, "broken", "Adapter.swift"))
}

func TestRunFilteredDropsD8KotlinMetadataNotes(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("NOT RUN: no sh")
	}
	var out bytes.Buffer
	r, lines := &runner{ctx: context.Background(), out: &out}, filepath.Join(t.TempDir(), "d8.txt")
	mustWrite(t, lines, "Warning: An error occurred when parsing kotlin metadata. This normally happens when using a newer version of kotlin.\nInfo: Unexpected error while reading kotlin.collections.ArraysKt's kotlin.Metadata: newer\nWarning: kept\nInfo: Unexpected error while reading kotlin.text.StringsKt's kotlin.Metadata: newer")
	must(t, r.runFiltered("dex", d8KotlinMetadataNote, "skipped notes", "sh", "-c", `cat "$1" >&2`, "sh", lines))
	assertContainsAll(t, "out", out.String(), "Warning: kept\n", "(skipped notes: 3)")
	assertNotContainsAny(t, "out", out.String(), "Unexpected error", "parsing kotlin metadata")
	if err := r.runFiltered("fail", d8KotlinMetadataNote, "skipped", "sh", "-c", "exit 3"); err == nil || !strings.Contains(err.Error(), "(fail)") {
		t.Fatalf("fail=%v", err)
	}
	if d8KotlinMetadataNote("Info: something else") || d8KotlinMetadataNote("Error: Unexpected error while reading kotlin.Metadata") {
		t.Fatal("matched unrelated")
	}
}

const extGenSource = `package badge

// Props is the component payload.
//
//gofastr:extgen
type Props struct {
	Title  string   ` + "`json:\"title\"`" + `
	Count  *int     ` + "`json:\"count,omitempty\"`" + `
	Labels []string ` + "`json:\"labels\"`" + `
}
`

const extGenManifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift","BadgeWire.swift"]},"android":{"factory":"com.example.badge.BadgeFactory","sources":["BadgeFactory.java","BadgeWire.java"]}}`

func extGenPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "badge.go"), extGenSource)
	mustWrite(t, filepath.Join(dir, "gofastr-native.extension.json"), extGenManifest)
	return dir
}

func runExtGen(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return runCLI(t, append([]string{"extension", "gen"}, args...)...)
}

func TestExtGenWritesAndChecks(t *testing.T) {
	dir := extGenPackage(t)
	if code, stdout, _ := runExtGen(t, "--pkg", dir, "--check"); code != 1 || !strings.Contains(stdout, "BadgeWire.swift is missing") || !strings.Contains(stdout, "BadgeWire.java is missing") || projectfs.FileExists(filepath.Join(dir, "BadgeWire.swift")) {
		t.Fatalf("check before: %d\n%s", code, stdout)
	}
	if code, stdout, stderr := runExtGen(t, "--pkg", dir, "--dry-run", "--skeleton"); code != 0 || !strings.Contains(stdout, "would write "+filepath.Join(dir, "BadgeFactory.swift")) {
		t.Fatalf("dry-run: %d\n%s%s", code, stdout, stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatal("dry-run wrote")
	}
	stdout, _ := assertCLI(t, 0, "", "extension", "gen", "--pkg", dir, "--skeleton")
	for _, n := range []string{"BadgeWire.swift", "BadgeWire.java", "BadgeFactory.swift", "BadgeFactory.java"} {
		assertContainsAll(t, "gen", stdout, "wrote "+filepath.Join(dir, n))
	}
	assertContainsAll(t, "swift", mustReadStr(t, filepath.Join(dir, "BadgeWire.swift")), "enum BadgeWire {", "struct Props: Codable, Equatable {", "var count: Int?", "var labels: [String]")
	assertContainsAll(t, "java", mustReadStr(t, filepath.Join(dir, "BadgeWire.java")), "package com.example.badge;", "public final class BadgeWire {", "public Long count;", "public List<String> labels;")
	if stdout, _ = assertCLI(t, 0, "", "extension", "gen", "--pkg", dir, "--check", "--skeleton"); !strings.Contains(stdout, "PASS: generated files are up to date") || strings.Contains(stdout, "BadgeFactory") {
		t.Fatalf("check after:\n%s", stdout)
	}
	skel := filepath.Join(dir, "BadgeFactory.swift")
	mustWrite(t, skel, "// mine\n")
	if stdout, _ = assertCLI(t, 0, "", "extension", "gen", "--pkg", dir, "--skeleton"); mustReadStr(t, skel) != "// mine\n" || !strings.Contains(stdout, "kept "+skel) || !strings.Contains(stdout, "unchanged "+filepath.Join(dir, "BadgeWire.swift")) {
		t.Fatalf("rerun:\n%s", stdout)
	}
	mustWrite(t, filepath.Join(dir, "badge.go"), strings.Replace(extGenSource, "Labels []string", "Labels []int32", 1))
	if stdout, _ = assertCLI(t, 1, "", "extension", "gen", "--pkg", dir, "--check"); !strings.Contains(stdout, "BadgeWire.swift is out of date") || !strings.Contains(stdout, "BadgeWire.java is out of date") {
		t.Fatalf("stale:\n%s", stdout)
	}
	out := filepath.Join(t.TempDir(), "generated")
	assertCLI(t, 0, "", "extension", "gen", "--pkg", dir, "--lang", "swift", "--types", "Props", "--namespace", "BadgeTypes", "--out", out)
	if entries, _ := os.ReadDir(out); len(entries) != 1 || entries[0].Name() != "BadgeTypes.swift" {
		t.Fatalf("entries=%v", entries)
	}
	if swiftc, err := exec.LookPath("swiftc"); err == nil {
		if output, err := exec.Command(swiftc, "-parse", filepath.Join(dir, "BadgeWire.swift"), filepath.Join(out, "BadgeTypes.swift")).CombinedOutput(); err != nil {
			t.Fatalf("swiftc: %v\n%s", err, output)
		}
	}
}

func TestExtGenRejectsBadArguments(t *testing.T) {
	dir := extGenPackage(t)
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "extension gen requires --pkg <directory>"},
		{[]string{"--pkg", filepath.Join(dir, "missing")}, 2, "is not a directory"},
		{[]string{"--pkg", dir, "--lang", "rust"}, 2, `--lang must be swift, kotlin, java, all or a comma list of them, not "rust"`},
		{[]string{"--pkg", dir, "--lang", "swift,go"}, 2, `not "swift,go"`},
		{[]string{"--pkg", dir, "--types", "Missing"}, 1, "extgen: package badge has no type Missing"},
		{[]string{"--pkg", dir, "--java-package", "Bad.Package"}, 1, `extgen: invalid Java package "Bad.Package"`},
		{[]string{"--pkg", dir, "extra"}, 2, "unexpected extension arguments"},
	} {
		assertCLI(t, tc.code, tc.want, append([]string{"extension", "gen"}, tc.args...)...)
	}
	stdout, _ := assertCLI(t, 0, "", "extension", "help")
	assertContainsAll(t, "help", stdout, "gofastr-native extension gen --pkg <directory>")
}

func TestIndependentComponent(t *testing.T) {
	const module = "github.com/DonaldMurillo/gofastr-native/examples/customcomponent"
	t.Chdir(filepath.Join("..", "..", "examples", "customcomponent"))
	t.Setenv("GOWORK", "off")
	t.Run("imports", func(t *testing.T) {
		imports := mustVal(exec.CommandContext(t.Context(), "go", "list", "-f", "{{range .Imports}}{{println .}}{{end}}", "./chart", "./demo").CombinedOutput())(t)
		for _, p := range strings.Fields(string(imports)) {
			if strings.Contains(p, "/internal/") || strings.Contains(p, "/render/") || strings.Contains(p, "/cmd/") {
				t.Errorf("forbidden import %s", p)
			}
		}
	})
	t.Run("check", func(t *testing.T) {
		var out bytes.Buffer
		if code := extensionCommand(t.Context(), []string{"check", "--pkg", "./demo", "--java"}, &out, &out); code != 0 || !strings.Contains(out.String(), "PASS: 1 compiled extension(s)") {
			t.Fatalf("%d\n%s", code, &out)
		}
	})
	for _, target := range []string{"ios", "android"} {
		t.Run(target, func(t *testing.T) {
			r := &runner{ctx: t.Context(), out: io.Discard}
			defs := mustVal(discoverPlatformExtensions(r, "./demo", target))(t)
			if len(defs) != 1 || defs[0].importPath != module+"/chart" || defs[0].manifest.Kind != extension.ComponentKind {
				t.Fatalf("%+v", defs)
			}
			a := mustVal(newApp(module+"/demo", "demo", "com.example.trailrides", "Trail rides", ""))(t)
			a.Renderer, a.Extensions = "native", defs
			dir := t.TempDir()
			var sources []string
			var asset, install string
			if target == "ios" {
				sources = mustVal(prepareIOSHost(r, a.forIOS(), dir))(t)
				asset, install = "TrailChart.swift", "MobileComponentExtensions.install([TrailChartFactory.self])"
			} else {
				sources = mustVal(prepareAndroidHost(r, a.forAndroid(36), dir))(t)
				asset, install = "TrailChartFactory.java", `Extensions.install("com.example.trailchart/v1", new com.example.trailchart.TrailChartFactory());`
			}
			orig := mustRead(t, filepath.Join("chart", asset))
			var copied, registered int
			for _, p := range sources {
				c := mustRead(t, p)
				if bytes.Equal(c, orig) {
					copied++
				}
				registered += bytes.Count(c, []byte(install))
			}
			if copied != 1 || registered != 1 {
				t.Fatalf("%s: copied=%d reg=%d", asset, copied, registered)
			}
			if target == "ios" {
				t.Run("compile", func(t *testing.T) {
					if runtime.GOOS != "darwin" {
						t.Skip("UIKit requires macOS")
					}
					sdk := mustVal(swiftcheck.SDKPath("iphonesimulator"))(t)
					baseSources := swiftcheck.SourcesFromFS(t, renderios.Sources)
					baseMap := make(map[string][]byte, len(baseSources))
					for _, s := range baseSources {
						baseMap[s.Name] = s.Data
					}
					var extras []string
					matched := 0
					for _, p := range sources[1:] {
						if want, ok := baseMap[filepath.Base(p)]; ok && bytes.Equal(mustRead(t, p), want) {
							matched++
							continue
						}
						extras = append(extras, p)
					}
					if matched == len(baseSources) && len(extras) > 0 {
						pre := mustVal(swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpecWithMinIOS(minIOS, baseSources)))(t)
						must(t, pre.LinkLibrary(t.Context(), dir, filepath.Join(dir, "libTrailChecks.dylib"), nil, nil, extras...))
						return
					}
					args := []string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-emit-library", "-module-name", "TrailChecks", "-target", simArch() + "-apple-ios" + minIOS + "-simulator", "-sdk", sdk, "-module-cache-path", swiftcheck.ModuleCache(t, "iphonesimulator"), "-o", filepath.Join(dir, "libTrailChecks.dylib")}
					if out, err := exec.CommandContext(t.Context(), "xcrun", append(args, sources[1:]...)...).CombinedOutput(); err != nil {
						t.Fatalf("%v\n%s", err, out)
					}
				})
			}
		})
	}
}

func TestCompiledExtensionDiscoveryAndPackaging(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	defs := mustVal(discoverExtensions(r, "github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"))(t)
	if len(defs) != 2 || defs[0].manifest.Name != "gofastr.media/v1" || defs[0].manifest.Kind != extension.ComponentKind || defs[1].manifest.Name != "gofastr.photos/v1" {
		t.Fatalf("%+v", defs)
	}
	a := nativeApp(t)
	a.Extensions = defs
	dir := filepath.Join(t.TempDir(), "ios")
	sources := mustVal(prepareIOSHost(r, a, dir))(t)
	for _, d := range defs {
		for _, n := range d.manifest.IOS.Sources {
			orig := mustVal(extensionAsset(d.directory, n, 512*1024))(t)
			if !slices.ContainsFunc(sources, func(p string) bool { c, _ := os.ReadFile(p); return bytes.Equal(c, orig) }) {
				t.Fatalf("%s not copied", n)
			}
		}
	}
	assertContainsAll(t, "catalog", mustReadStr(t, filepath.Join(dir, "renderer", "GofastrCompiledExtensions.swift")), "MobileFileExtensions.install([GofastrPhotoExtension.self])", "MobileComponentExtensions.install([GofastrMediaComponent.self])", `GofastrPhotoExtension.name == "gofastr.photos/v1"`)
	boot := mustReadStr(t, sources[0])
	assertContainsAll(t, "bootstrap", boot, "GofastrCompiledExtensions.install()")
	assertNotContainsAny(t, "bootstrap", boot, "Photo")
}

func TestExtensionAssetsRejectSymlinksAndEscape(t *testing.T) {
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "outside.swift")
	mustWrite(t, outside, "import UIKit")
	_ = os.Symlink(outside, filepath.Join(dir, "link.swift"))
	mustWrite(t, filepath.Join(dir, "large.swift"), strings.Repeat("x", 513))
	for _, name := range []string{"link.swift", outside, "large.swift"} {
		if _, err := extensionAsset(dir, name, 512); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
}

func TestExtensionDiscoveryDryRunDoesNotReadOrWrite(t *testing.T) {
	dir, r := filepath.Join(t.TempDir(), "not-created"), &runner{ctx: context.Background(), out: &bytes.Buffer{}, dryRun: true}
	if defs, err := discoverExtensions(r, "example.invalid/not-installed"); err != nil || len(defs) != 0 {
		t.Fatal(defs, err)
	}
	if _, err := copyIOSExtensions(r, []compiledExtension{{manifest: extension.Manifest{Name: "example/v1", IOS: extension.IOS{Factory: "Example", Sources: []string{"missing.swift"}}}, directory: "/not-installed"}}, dir); err != nil || projectfs.FileExists(dir) {
		t.Fatalf("dry-run: %v", err)
	}
}

func TestLocalNetworkManifest(t *testing.T) {
	const perm = "android.permission.ACCESS_LOCAL_NETWORK"
	for _, tc := range []struct {
		target       int
		flag, nearby bool
		count        int
	}{
		{36, true, true, 0}, {37, false, false, 0}, {37, true, false, 1}, {37, false, true, 1}, {37, true, true, 1},
	} {
		a := nativeApp(t).forAndroid(tc.target)
		a.AndroidLocalNetwork = tc.flag
		if tc.nearby {
			a.Extensions = []compiledExtension{{manifest: extension.Manifest{Name: "gofastr.nearby/v1", Android: &extension.Android{Permissions: []string{perm}}}}}
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		if got := bytes.Count(manifest, []byte(perm)); got != tc.count {
			t.Errorf("%+v: permission count %d", tc, got)
		}
	}
	a := resolveBuildApp(t, "--platform", "android", "--renderer", "native", "--pkg", notesPkg, "--android-local-network")
	if !a.AndroidLocalNetwork {
		t.Fatal("local network flag was ignored")
	}
	assertCLI(t, 2, "requires Android and --renderer native", "build", "--platform", "android", "--pkg", notesPkg, "--renderer", "webview", "--android-local-network", "--dry-run")
}

func TestReadinessStreamsAndFilterFailure(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("NOT RUN: no sh")
	}
	probe := func(name, script string, args ...string) ([]byte, error) {
		return readinessOutput(exec.CommandContext(t.Context(), "sh", "-c", script), name, args)
	}
	got, err := probe("plutil", `echo warning >&2; printf '{"ok":true}'`)
	if err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("JSON: %q %v", got, err)
	}
	got, err = probe("codesign", `printf TeamIdentifier=TEAM >&2; echo other`, "-d")
	if err != nil || string(got) != "TeamIdentifier=TEAM" {
		t.Fatalf("signature: %q %v", got, err)
	}
	if _, err = probe("xcrun", "echo broken >&2; exit 1"); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("diagnostic: %v", err)
	}
	var out bytes.Buffer
	r := runner{ctx: t.Context(), out: &out}
	err = r.runFiltered("test", func(string) bool { panic("private") }, "dropped", "sh", "-c", `printf 'first\nlast'`)
	if err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(out.String(), "first\nlast") {
		t.Fatalf("filter: %v %q", err, out.String())
	}
}

func TestPinnedLibraryPublication(t *testing.T) {
	dir := t.TempDir()
	lib := pushLibrary{group: "test", name: "app", version: "1", ext: "jar", sha256: projectfs.BytesSHA256([]byte("new"))}
	root := mustVal(os.OpenRoot(dir))(t)
	defer root.Close()
	file := filepath.Join(dir, lib.file())
	mustWrite(t, file, "old")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := publishLibrary(ctx, root, lib.file(), []byte("new")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := mustReadStr(t, file); got != "old" {
		t.Fatalf("cancelled write: %q", got)
	}
	if entries := mustVal(os.ReadDir(dir))(t); len(entries) != 1 {
		t.Fatal("temporary file leaked")
	}
	must(t, publishLibrary(t.Context(), root, lib.file(), []byte("new")))
	must(t, fetchAndroidLibraries(t.Context(), dir, []pushLibrary{lib}, io.Discard))
	copy := mustVal(stageLibrary(t.Context(), dir, t.TempDir(), lib))(t)
	mustWrite(t, file, "changed")
	if mustReadStr(t, copy) != "new" {
		t.Fatal("staged file followed cache replacement")
	}
	if _, err := stageLibrary(t.Context(), dir, t.TempDir(), lib); err == nil {
		t.Fatal("wrong digest accepted")
	}
}

func TestLibraryAndAssetRejectLinks(t *testing.T) {
	dir := t.TempDir()
	lib := pushLibrary{group: "test", name: "app", version: "1", ext: "jar", sha256: projectfs.BytesSHA256([]byte("outside"))}
	victim := filepath.Join(t.TempDir(), "victim")
	mustWrite(t, victim, "outside")
	if err := os.Symlink(victim, filepath.Join(dir, lib.file())); err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	if err := fetchAndroidLibraries(t.Context(), dir, []pushLibrary{lib}, io.Discard); err == nil {
		t.Fatal("symlink hit in cache")
	}
	build := t.TempDir()
	must(t, os.Symlink(filepath.Dir(victim), filepath.Join(build, "verified")))
	source := t.TempDir()
	mustWrite(t, filepath.Join(source, lib.file()), "outside")
	if _, err := stageLibrary(t.Context(), source, build, lib); err == nil {
		t.Fatal("verified output followed symlink")
	}
	must(t, os.Symlink(filepath.Dir(victim), filepath.Join(dir, "sub")))
	if _, err := extensionAsset(dir, "sub/victim", 100); err == nil {
		t.Fatal("asset escaped through subdirectory")
	}
	if mustReadStr(t, victim) != "outside" {
		t.Fatal("outside file changed")
	}
}
