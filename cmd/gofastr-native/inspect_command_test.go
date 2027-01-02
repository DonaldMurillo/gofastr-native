package main

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/DonaldMurillo/gofastr-native/render/tui"
)

const inspectCanary = "zqxcanary7f3a"

const inspectFixtureSource = `package fixture
import ("encoding/json"; "errors"; "fmt"; "log"; "os"; "syscall")
const canary = "` + inspectCanary + `"
var privacy bool
func noise() {
	fmt.Println("stdout " + canary); fmt.Fprintln(os.Stderr, "stderr "+canary); log.Print("log " + canary)
	if raw := os.NewFile(uintptr(syscall.Stdout), "raw-stdout"); raw != nil { fmt.Fprintln(raw, "raw "+canary) }
}
func Start(dataDir string) error {
	noise()
	if os.Getenv("INSPECT_FIXTURE_FAIL") == "start" { return fmt.Errorf("fixture start failed for %s in %s", canary, dataDir) }
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 { return fmt.Errorf("data directory not empty: %v", err) }
	return nil
}
func Stop() error { noise(); return nil }
func Root() string { return "/" }
type row struct { ID string ` + "`json:\"id\"`" + `; Title string ` + "`json:\"title\"`" + `; Subtitle string ` + "`json:\"subtitle,omitempty\"`" + `; Destination string ` + "`json:\"destination\"`" + `; Disabled bool ` + "`json:\"disabled,omitempty\"`" + ` }
const query, record = "/b?token=" + canary, "/notes/" + canary + "-42"
func Command(payload string) (string, error) {
	var c struct { Kind, Route, Instance string; Hello *struct { Capabilities map[string]string; Operations map[string][]string } }
	if err := json.Unmarshal([]byte(payload), &c); err != nil { return "", err }
	if p := os.Getenv("INSPECT_FIXTURE_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil { fmt.Fprintln(f, c.Kind); f.Close() }
	}
	reply := map[string]any{"version": 1, "connection": "conn-" + canary}
	switch c.Kind {
	case "hello":
		if c.Hello.Capabilities["calendar/v1"] == "available" {
			ops := c.Hello.Operations["calendar/v1"]
			if os.Getenv("INSPECT_FIXTURE_LEGACY") == "1" {
				if len(ops) != 0 { return "", errors.New("nativeui: invalid command") }
			} else if len(ops) != 1 || ops[0] != "edit" { return "", errors.New("fixture: missing calendar editor operation") }
		}
		privacy = c.Hello.Capabilities["privacy/v1"] == "available"
	case "close":
	case "open":
		noise()
		if c.Route == query {
			if os.Getenv("INSPECT_FIXTURE_FAIL") == "command" { return "", errors.New("fixture command failed: " + canary) }
			if os.Getenv("INSPECT_FIXTURE_FAIL") == "panic" { panic("fixture panic " + canary) }
		}
		reply["instance"] = "inst-" + canary + c.Route
		switch c.Route {
		case "/":
			reply["screen"] = map[string]any{"route": "/", "title": "Home " + canary, "prompt": canary,
				"actions": []map[string]string{{"id": canary, "label": canary}},
				"tabs":    []map[string]string{{"id": canary, "label": canary, "route": "/"}, {"id": "a", "label": canary, "route": "/a"}},
				"list": map[string]any{"searchKey": canary, "empty": canary, "rows": []row{
					{ID: canary, Title: "Row " + canary, Subtitle: canary, Destination: query},
					{ID: "locked", Title: canary, Destination: "/locked"},
					{ID: "off", Title: canary, Destination: "/off", Disabled: true},
					{ID: "weird", Title: canary, Destination: "/weird"},
				}}}
		case "/a":
			reply["screen"] = map[string]any{"route": "/a", "title": canary, "values": map[string]string{"name": canary},
				"form": map[string]any{"status": canary, "fields": []map[string]any{
					{"key": canary, "label": canary, "kind": "text", "value": canary, "required": true},
					{"key": "choice", "label": canary, "kind": "select", "value": "x", "options": []map[string]string{{"value": "x", "label": canary}}},
					{"key": "odd", "label": canary, "kind": canary},
				}}}
		case query:
			reply["screen"] = map[string]any{"route": query, "title": canary, "text": "Body " + canary, "list": map[string]any{"rows": []row{{ID: canary, Title: canary, Destination: record}}}}
		case record:
			reply["screen"] = map[string]any{"route": record, "title": canary, "text": canary, "requires": []map[string]string{{"capability": canary + "/v1"}, {"capability": "iap/v1"}, {"capability": "text-to-speech/v1"}, {"capability": "speech-recognition/v1"}, {"capability": "scanner/v1"}}}
		case "/locked":
			if !privacy { delete(reply, "instance"); reply["error"] = map[string]string{"code": "unsupported", "message": "nativeui: required capability \"privacy/v1\" is unavailable " + canary} } else {
				reply["screen"] = map[string]any{"route": "/locked", "title": canary, "text": canary, "requires": []map[string]string{{"capability": "privacy/v1"}}, "protection": map[string]string{"lockRoute": "/"}}
			}
		case "/weird":
			delete(reply, "instance"); reply["error"] = map[string]string{"code": canary, "message": canary}
		default:
			return "", errors.New("fixture: unexpected route " + c.Route)
		}
	default:
		return "", errors.New("fixture: forbidden command kind " + c.Kind)
	}
	encoded, err := json.Marshal(reply)
	return string(encoded), err
}
`

func requireGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
}

func fixtureModule(t *testing.T, goMod, source string) (module, log, temp string) {
	t.Helper()
	requireGo(t)
	root := t.TempDir()
	module, temp = filepath.Join(root, "module"), filepath.Join(root, "tmp")
	mustMkdir(t, temp)
	mustWrite(t, filepath.Join(module, "go.mod"), goMod)
	mustWrite(t, filepath.Join(module, "fixture", "fixture.go"), source)
	log = filepath.Join(root, "kinds.log")
	for k, v := range map[string]string{"INSPECT_FIXTURE_LOG": log, "GOWORK": "off", "GOFLAGS": "-mod=mod", "TMP": temp, "TEMP": temp, "TMPDIR": temp} {
		t.Setenv(k, v)
	}
	t.Chdir(module)
	return module, log, temp
}

func protocolFixture(t *testing.T) (string, string, string) {
	return fixtureModule(t, "module example.com/inspectfixture\n\ngo 1.22\n", inspectFixtureSource)
}

func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(dir, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if path != dir {
				files[path+"/"] = ""
			}
			return nil
		}
		b, err := os.ReadFile(path)
		if err == nil {
			files[path] = string(b)
		}
		return err
	}))
	return files
}

func assertNoInspectLeftovers(t *testing.T, module, temp string, before map[string]string) {
	t.Helper()
	for _, e := range mustVal(os.ReadDir(temp))(t) {
		if strings.HasPrefix(e.Name(), "gofastr-inspect-") {
			t.Errorf("leftover temp dir: %s", e.Name())
		}
	}
	if after := snapshotDir(t, module); !maps.Equal(after, before) {
		t.Errorf("module changed: before=%d after=%d", len(before), len(after))
	}
}

func assertRedacted(t *testing.T, temp string, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		assertNotContainsAny(t, "output", out, inspectCanary, "conn-", "inst-", "gofastr-inspect-", temp, filepath.ToSlash(temp), "/notes/", "token=", "?")
	}
}

func commandKinds(t *testing.T, log string) map[string]int {
	t.Helper()
	kinds := map[string]int{}
	for _, k := range strings.Fields(mustReadStr(t, log)) {
		if k != "hello" && k != "open" && k != "close" {
			t.Errorf("forbidden kind %q", k)
		}
		kinds[k]++
	}
	return kinds
}

func runInspect(t *testing.T, args ...string) (int, string, string) {
	return runCommand(t, inspectcmd.Run, args...)
}

func decodeReport(t *testing.T, stdout string) inspectcmd.InspectReport {
	t.Helper()
	var report inspectcmd.InspectReport
	must(t, json.Unmarshal([]byte(stdout), &report))
	return report
}

func findInspectProfile(t *testing.T, name string) inspectcmd.InspectProfile {
	t.Helper()
	for _, p := range inspectcmd.InspectProfiles() {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("missing %s inspect profile", name)
	return inspectcmd.InspectProfile{}
}

func TestInspectWalksFixtureWithRedactedStructure(t *testing.T) {
	module, log, temp := protocolFixture(t)
	before := snapshotDir(t, module)
	code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--profile", "all", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	assertRedacted(t, temp, stdout, stderr)
	report, n := decodeReport(t, stdout), len(inspectcmd.InspectProfiles())
	if report.Synthetic != inspectcmd.InspectSyntheticNote || report.RoutePatterns || report.Redaction != inspectcmd.InspectOpaqueNote || len(report.Results) != n || report.Failure != nil {
		t.Fatalf("report: %+v", report)
	}
	byProfile := map[string]map[string]inspectcmd.InspectScreen{}
	wantReq := []inspectcmd.InspectRequirement{{Capability: "iap/v1"}, {Capability: "text-to-speech/v1"}, {Capability: "speech-recognition/v1"}, {Capability: "scanner/v1"}}
	for _, res := range report.Results {
		if !res.Connected {
			t.Fatalf("%s not connected", res.Profile)
		}
		screens := map[string]inspectcmd.InspectScreen{}
		for _, s := range res.Screens {
			if s.Pattern != "" {
				t.Errorf("%s pattern %q", res.Profile, s.Pattern)
			}
			screens[s.ID] = s
		}
		byProfile[res.Profile] = screens
		if len(screens) != 6 || screens["s6"].Depth != 2 || screens["s6"].Parent != "s3" || screens["s2"].Parent != "s1" {
			t.Errorf("%s walked %+v", res.Profile, res.Screens)
		}
		if r := screens["s1"].Outline; r == nil || r.Content != "list" || r.Rows != 4 || r.DisabledRows != 1 || r.Tabs != 2 || r.Actions != 1 || !r.Search || strings.Join(r.Links, ",") != "s1,s2,s3,s4,s5" || len(r.ActionIDs) != 0 {
			t.Errorf("%s root %+v", res.Profile, r)
		}
		if f := screens["s2"].Outline; f == nil || f.Content != "form" || f.Fields["text"] != 1 || f.Fields["select"] != 1 || f.Fields["other"] != 1 || f.RequiredFields != 1 {
			t.Errorf("%s form %+v", res.Profile, f)
		}
		if q := screens["s3"].Outline; q == nil || q.Content != "list" || strings.Join(q.Links, ",") != "s6" {
			t.Errorf("%s query %+v", res.Profile, q)
		}
		if rec := screens["s6"].Outline; rec == nil || rec.Content != "text" || !slices.Equal(rec.Requires, wantReq) {
			t.Errorf("%s record %+v", res.Profile, rec)
		}
		if w := screens["s5"]; w.Status != "refused" || w.Code != "other" {
			t.Errorf("%s weird %+v", res.Profile, w)
		}
	}
	if g := byProfile["webview"]["s4"]; g.Status != "refused" || g.Code != "unsupported" || g.Capability != "privacy/v1" || g.Outline != nil {
		t.Errorf("webview s4 = %+v", g)
	}
	if g := byProfile["uikit"]["s4"]; g.Status != "ok" || !g.Outline.Protected || len(g.Outline.Requires) != 1 || g.Outline.Requires[0].Capability != "privacy/v1" {
		t.Errorf("uikit s4 = %+v", g)
	}
	if kinds := commandKinds(t, log); len(kinds) != 3 || kinds["hello"] != n || kinds["open"] != 6*n || kinds["close"] != 4*n+2 {
		t.Errorf("kinds = %v", kinds)
	}
	assertNoInspectLeftovers(t, module, temp, before)
}

func TestInspectKeepsLegacyHelloWorking(t *testing.T) {
	_, log, _ := protocolFixture(t)
	t.Setenv("INSPECT_FIXTURE_LEGACY", "1")
	code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--profile", "android", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	if report := decodeReport(t, stdout); len(report.Results) != 1 || !report.Results[0].Connected || commandKinds(t, log)["hello"] != 2 || !slices.Equal(report.Profiles[0].Operations["calendar/v1"], []string{"edit"}) {
		t.Fatalf("legacy: %+v", report)
	}
}

func TestInspectTextReportIsRedacted(t *testing.T) {
	module, _, temp := protocolFixture(t)
	before := snapshotDir(t, module)
	code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--profile", "webview")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	assertRedacted(t, temp, stdout, stderr)
	assertContainsAll(t, "text", stdout,
		"ok       s1  depth 0  list rows=4 disabled=1 actions=1 tabs=2 search links=s1,s2,s3,s4,s5",
		"refused  s4  depth 1 from s1  unsupported, needs privacy/v1",
		"refused  s5  depth 1 from s1  other",
		"ok       s2  depth 1 from s1  form fields=other:1,select:1,text:1 required=1",
		"4 opened, 2 refused", inspectcmd.InspectOpaqueNote)
	assertNoInspectLeftovers(t, module, temp, before)
}

func TestInspectDepthAndScreenLimits(t *testing.T) {
	protocolFixture(t)
	if code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--profile", "uikit", "--depth", "1", "--max-screens", "3"); code != 0 || strings.Contains(stdout, " s6 ") || !strings.Contains(stdout, "3 opened, 0 refused, 2 not visited") || !strings.Contains(stdout, "assumed") {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestInspectFailuresAreRedactedAndCleanedUp(t *testing.T) {
	for _, tc := range []struct {
		fail, phase, cause, screen string
		results                    int
	}{
		{"start", "start", "*fmt.wrapError", "", 0},
		{"command", "open", "*errors.errorString", "s3", 1},
		{"panic", "open", "panic", "s3", 1},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			module, log, temp := protocolFixture(t)
			before := snapshotDir(t, module)
			t.Setenv("INSPECT_FIXTURE_FAIL", tc.fail)
			code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--json")
			if code != 1 {
				t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
			}
			assertRedacted(t, temp, stdout, stderr)
			rep := decodeReport(t, stdout)
			f := rep.Failure
			if f == nil || f.Phase != tc.phase || f.Screen != tc.screen || len(rep.Results) != tc.results {
				t.Fatalf("rep=%+v f=%+v", rep, f)
			}
			if tc.fail == "start" {
				if f.Cause == "" || strings.Contains(f.Cause, " ") {
					t.Errorf("cause %q", f.Cause)
				}
			} else if f.Cause != tc.cause || f.Profile != "uikit" {
				t.Errorf("failure %+v", f)
			}
			assertContainsAll(t, "stderr", stderr, "inspect: harness stopped: phase "+tc.phase)
			if tc.fail != "start" {
				commandKinds(t, log)
			}
			_, text, textErr := runInspect(t, "--pkg", "./fixture")
			assertRedacted(t, temp, text, textErr)
			assertNoInspectLeftovers(t, module, temp, before)
		})
	}
}

func TestInspectResolutionIsReadOnlyUnderModMod(t *testing.T) {
	const goMod = "module example.com/needsupdate\n\ngo 1.22\n\nreplace example.com/dep => ./dep\n"
	module, log, temp := fixtureModule(t, goMod, strings.Replace(inspectFixtureSource, "import (", "import (_ \"example.com/dep\"; ", 1))
	mustWrite(t, filepath.Join(module, "dep", "go.mod"), "module example.com/dep\n\ngo 1.22\n")
	mustWrite(t, filepath.Join(module, "dep", "dep.go"), "package dep\n")
	ctrl := filepath.Join(t.TempDir(), "control")
	must(t, os.CopyFS(ctrl, os.DirFS(module)))
	list := exec.Command("go", "list", "./fixture")
	list.Dir = ctrl
	if out, err := list.CombinedOutput(); err != nil {
		t.Fatalf("control: %v\n%s", err, out)
	}
	if mustReadStr(t, filepath.Join(ctrl, "go.mod")) == goMod {
		t.Fatal("control go.mod unchanged")
	}
	before := snapshotDir(t, module)
	for _, args := range [][]string{{"--pkg", "./fixture"}, {"--pkg", "./fixture", "--dry-run"}} {
		if code, stdout, stderr := runInspect(t, args...); code != 1 || !strings.Contains(stderr, "-mod=readonly") {
			t.Errorf("%v: %d %s %s", args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("app code ran")
	}
	if _, err := os.Stat(filepath.Join(module, "go.sum")); !os.IsNotExist(err) {
		t.Error("go.sum created")
	}
	assertNoInspectLeftovers(t, module, temp, before)
}

func TestInspectDryRunWritesNothing(t *testing.T) {
	module, log, temp := protocolFixture(t)
	before := snapshotDir(t, module)
	code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--dry-run")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	assertContainsAll(t, "dry-run", stdout, "dry run: nothing built", "profile webview (renderer webview): ", "not measurements from a device")
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("dry run ran app code")
	}
	assertNoInspectLeftovers(t, module, temp, before)
}

func TestInspectUsageErrors(t *testing.T) {
	module, _, _ := protocolFixture(t)
	mustWrite(t, filepath.Join(module, "nocommand", "x.go"), "package nocommand\nfunc Start(string) error { return nil }\n")
	mustWrite(t, filepath.Join(module, "badinspect", "x.go"), "package badinspect\nfunc Start(string) error { return nil }\nfunc Stop() error { return nil }\nfunc Root() string { return \"/\" }\nfunc Command(string) (string, error) { return \"\", nil }\nfunc InspectApp() string { return \"\" }\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "--pkg is required"}, {[]string{"--pkg", "-x"}, "want an import path"}, {[]string{"--pkg", "../escape"}, "want an import path"},
		{[]string{"--pkg", "./fixture", "--profile", "desktop"}, "--profile must be"}, {[]string{"--pkg", "./fixture", "--route", "relative"}, "--route must start with /"},
		{[]string{"--pkg", "./fixture", "--depth", "-1"}, "--depth must be"}, {[]string{"--pkg", "./nocommand"}, "inspect needs the versioned Command export"},
		{[]string{"--pkg", "./badinspect"}, "want func InspectApp() *nativeui.App"}, {[]string{"--pkg", "./fixture", "extra"}, "unexpected arguments"},
	} {
		if code, _, stderr := runInspect(t, tc.args...); code != 2 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: %d %q", tc.args, code, stderr)
		}
	}
}

func TestInspectRejectsResultsOutsideTheContract(t *testing.T) {
	profiles := inspectcmd.InspectProfiles()[:1]
	write := func(v any) string { return writeJSONFile(t, t.TempDir(), "result.json", v) }
	screen := func(edit func(map[string]any)) map[string]any {
		e := map[string]any{"id": "s1", "depth": 0, "status": "ok", "outline": map[string]any{"content": "list"}}
		edit(e)
		return map[string]any{"results": []any{map[string]any{"profile": "uikit", "renderer": "uikit", "connected": true, "screens": []any{e}, "unvisited": 0}}}
	}
	if res, f := inspectcmd.InspectReadResult(write(screen(func(map[string]any) {})), profiles, false); f != nil || len(res) != 1 {
		t.Fatalf("valid rejected: %+v", f)
	}
	for name, forged := range map[string]any{
		"route id":    screen(func(e map[string]any) { e["id"] = "/notes/" + inspectCanary }),
		"pattern":     screen(func(e map[string]any) { e["pattern"] = "/notes/{id}" }),
		"title field": screen(func(e map[string]any) { e["title"] = inspectCanary }),
		"code":        screen(func(e map[string]any) { e["status"], e["code"], e["outline"] = "refused", inspectCanary, nil }),
		"capability":  screen(func(e map[string]any) { e["capability"] = inspectCanary + "/v1" }),
		"action ids": screen(func(e map[string]any) {
			e["outline"] = map[string]any{"content": "list", "actionIds": []string{"save"}}
		}),
		"field kind": screen(func(e map[string]any) {
			e["outline"] = map[string]any{"content": "form", "fields": map[string]int{inspectCanary: 1}}
		}),
		"link":         screen(func(e map[string]any) { e["outline"] = map[string]any{"content": "list", "links": []string{"/b?x=1"}} }),
		"failure text": map[string]any{"results": []any{}, "failure": map[string]any{"phase": "start", "cause": "boom " + inspectCanary}},
	} {
		if res, f := inspectcmd.InspectReadResult(write(forged), profiles, false); f == nil || f.Phase != "result" || res != nil {
			t.Errorf("%s: accepted %+v %+v", name, res, f)
		}
	}
	if _, f := inspectcmd.InspectReadResult(filepath.Join(t.TempDir(), "missing.json"), profiles, false); f == nil || f.Cause != "exited-without-result" {
		t.Errorf("missing: %+v", f)
	}
}

const registryFixtureSource = `package fixture
import ("context"; "fmt"; "os"; "github.com/DonaldMurillo/gofastr-native/nativeui")
const canary = "` + inspectCanary + `"
var app *nativeui.App
var runtime *nativeui.Runtime
func handle(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
func Start(dataDir string) error {
	fmt.Println(canary, dataDir); fmt.Fprintln(os.Stderr, canary, dataDir)
	built, err := nativeui.New("/",
		nativeui.Route{Path: "/", Actions: map[string]nativeui.Handle{"archive": handle}, Screen: func(_ context.Context, r nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Route: r.Route, Title: "Home " + canary, List: &nativeui.List{Rows: []nativeui.Row{{ID: canary, Title: canary, Subtitle: canary, Destination: "/notes/" + canary + "?q=" + canary, TrailingActions: []nativeui.RowAction{{ID: "archive", Label: canary}}}}}}, nil
		}},
		nativeui.Route{Path: "/notes/{id}", Actions: map[string]nativeui.Handle{"save": handle}, Screen: func(_ context.Context, r nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Route: r.Route, Title: canary + r.Params["id"], Actions: []nativeui.Action{{ID: "save", Label: canary}}, Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: canary, Kind: "multiline", Value: canary}}}}, nil
		}},
	)
	if err != nil { return err }
	if started, err := nativeui.NewRuntime(built, nativeui.RuntimeOptions{}); err != nil { return err } else { app, runtime = built, started }
	return nil
}
func Stop() error { return nil }
func Root() string { return "/" }
func Command(payload string) (string, error) { return runtime.CommandJSON(context.Background(), payload) }
`

const registryInspectSource = `//go:build gofastr_inspect

package fixture

import "github.com/DonaldMurillo/gofastr-native/nativeui"

func InspectApp() *nativeui.App { return app }
`

func registryGoMod(t *testing.T, repo string) string {
	t.Helper()
	text := mustReadStr(t, filepath.Join(repo, "go.mod"))
	req := text[strings.Index(text, "require ("):]
	if tool := strings.Index(req, "tool ("); tool >= 0 {
		req = req[:tool]
	}
	goLine := ""
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "go ") {
			goLine = strings.TrimSpace(line)
		}
	}
	return "module example.com/registryfixture\n\n" + goLine + "\n\nrequire github.com/DonaldMurillo/gofastr-native v0.0.0\n\n" + req + "\nreplace github.com/DonaldMurillo/gofastr-native => " + filepath.ToSlash(repo) + "\n"
}

func TestInspectRegistryAddsPatternsWithoutContent(t *testing.T) {
	requireGo(t)
	if testing.Short() {
		t.Skip("builds nativeui")
	}
	repo := mustVal(filepath.Abs(filepath.Join("..", "..")))(t)
	module, _, temp := fixtureModule(t, registryGoMod(t, repo), registryFixtureSource)
	mustWrite(t, filepath.Join(module, "go.sum"), mustReadStr(t, filepath.Join(repo, "go.sum")))
	mustWrite(t, filepath.Join(module, "fixture", "inspect_on.go"), registryInspectSource)
	before := snapshotDir(t, module)
	code, stdout, stderr := runInspect(t, "--pkg", "./fixture", "--profile", "all", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	assertNotContainsAny(t, "out", stdout+stderr, inspectCanary, "gofastr-inspect-", temp, filepath.ToSlash(temp), "?", "body")
	rep := decodeReport(t, stdout)
	if !rep.RoutePatterns || rep.Redaction != inspectcmd.InspectRegistryNote || len(rep.Results) != len(inspectcmd.InspectProfiles()) {
		t.Fatalf("report: %+v", rep)
	}
	for _, res := range rep.Results {
		if len(res.Screens) != 2 {
			t.Fatalf("%s: %+v", res.Profile, res.Screens)
		}
		r, n := res.Screens[0], res.Screens[1]
		if r.ID != "s1" || r.Pattern != "/" || strings.Join(r.Outline.RowActionIDs, ",") != "archive" || strings.Join(r.Outline.Destinations, ",") != "/notes/{id}" || strings.Join(r.Outline.Links, ",") != "s2" ||
			n.ID != "s2" || n.Pattern != "/notes/{id}" || strings.Join(n.Outline.ActionIDs, ",") != "save" || n.Outline.Fields["multiline"] != 1 {
			t.Errorf("%s: %+v %+v", res.Profile, r, n)
		}
	}
	if code, text, textErr := runInspect(t, "--pkg", "./fixture", "--profile", "uikit"); code != 0 || !strings.Contains(text, "ok       s2 /notes/{id}  depth 1 from s1  form fields=multiline:1 actions=1 action-ids=save") || strings.Contains(text+textErr, inspectCanary) {
		t.Errorf("exit %d\n%s\n%s", code, text, textErr)
	}
	assertNoInspectLeftovers(t, module, temp, before)
}

func TestInspectGalleryUnderSyntheticProfiles(t *testing.T) {
	requireGo(t)
	if testing.Short() {
		t.Skip("builds the gallery")
	}
	code, stdout, stderr := runInspect(t, "--pkg", "github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative", "--profile", "all", "--json")
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, stderr)
	}
	rep := decodeReport(t, stdout)
	if !rep.RoutePatterns {
		t.Fatal("missing InspectApp")
	}
	refused, webviewScreens, opened := map[string]string{}, map[string]inspectcmd.InspectScreen{}, 0
	checks := []struct {
		pattern, cap string
		ok           func(*inspectcmd.InspectOutline) bool
		checkRefused bool
	}{
		{"/gallery/number", "number-field/v1", func(o *inspectcmd.InspectOutline) bool { return o.Fields["number"] == 2 }, true},
		{"/gallery/secure-text", "secure-text-field/v1", func(o *inspectcmd.InspectOutline) bool { return o.Fields["secure-text"] == 1 }, true},
		{"/gallery/slider", "slider/v1", func(o *inspectcmd.InspectOutline) bool { return o.Fields["slider"] == 2 }, true},
		{"/gallery/progress", "progress/v1", func(o *inspectcmd.InspectOutline) bool { return o.Progress }, true},
		{"/lists/reorder", "list-reorder/v1", nil, true},
		{"/lists/sections", "sectioned-list/v1", nil, true},
		{"/gallery/table", "table/v1", nil, true},
		{"/gallery/rich-text", "rich-text/v1", func(o *inspectcmd.InspectOutline) bool { return o.Content == "rich-text" }, true},
		{"/lists/grid", "grid/v1", func(o *inspectcmd.InspectOutline) bool { return o.Content == "list" && o.Rows == 6 }, false},
	}
	for _, res := range rep.Results {
		byPat := map[string]inspectcmd.InspectScreen{}
		for _, s := range res.Screens {
			byPat[s.Pattern] = s
			if res.Profile == "webview" {
				webviewScreens[s.Pattern] = s
				if s.Status == "refused" {
					refused[s.Pattern] = s.Capability
				} else {
					opened++
				}
			}
		}
		if m := byPat["/device/capabilities"]; m.Status != "ok" || m.Outline == nil || m.Outline.Content != "list" || !m.Outline.Search {
			t.Errorf("%s matrix: %+v", res.Profile, m)
		}
		for _, c := range checks {
			s := byPat[c.pattern]
			if inspectSupportsControl(res.Profile, c.cap) {
				if s.Status != "ok" || s.Outline == nil || (c.ok != nil && !c.ok(s.Outline)) {
					t.Errorf("%s %s: %+v", res.Profile, c.pattern, s)
				}
			} else if c.checkRefused && (s.Status != "refused" || s.Capability != c.cap) {
				t.Errorf("%s %s refused: %+v", res.Profile, c.pattern, s)
			}
		}
	}
	for _, pat := range []string{"/gallery/number", "/gallery/progress", "/gallery/secure-text", "/gallery/slider", "/gallery/rich-text"} {
		if s := webviewScreens[pat]; s.Status != "ok" || s.Outline == nil {
			t.Errorf("webview %s: %+v", pat, s)
		}
	}
	for pat, cap := range map[string]string{"/device/protected": "privacy/v1", "/device/clipboard": "clipboard/v1", "/device/share-text": "sharing/v1"} {
		if refused[pat] != cap {
			t.Errorf("%s refused %q want %q", pat, refused[pat], cap)
		}
	}
	if opened < 20 {
		t.Errorf("opened=%d", opened)
	}
	if _, ok := refused["/feedback/sheet"]; ok {
		t.Error("sheet refused")
	}
}

func inspectSupportsControl(profile, capability string) bool {
	return profile != "minimal" && !(profile == "tui" && capability == "grid/v1")
}

func assertSharedControlCap(t *testing.T, cap string) {
	t.Helper()
	for _, p := range inspectcmd.InspectProfiles() {
		if (p.Caps[cap] == "available") != inspectSupportsControl(p.Name, cap) {
			t.Errorf("%s: unexpected %s support", p.Name, cap)
		}
	}
}

func TestInspectTableProfiles(t *testing.T) { assertSharedControlCap(t, "table/v1") }

func TestInspectGridProfiles(t *testing.T) { assertSharedControlCap(t, "grid/v1") }

func TestInspectRichTextProfiles(t *testing.T) { assertSharedControlCap(t, "rich-text/v1") }

func TestInspectFormAndProgressProfiles(t *testing.T) {
	for kind, cap := range map[string]string{"number": "number-field/v1", "slider": "slider/v1", "secure-text": "secure-text-field/v1"} {
		if !slices.Contains(inspectcmd.InspectFieldKinds, kind) {
			t.Errorf("%s missing", kind)
		}
		assertSharedControlCap(t, cap)
	}
	assertSharedControlCap(t, "progress/v1")
}

func TestInspectOCRProfiles(t *testing.T) {
	for _, p := range inspectcmd.InspectProfiles() {
		want := p.Name == "win32" || p.Name == "windows-gpu"
		if (p.Caps["ocr/v1"] == "available") != want || slices.Equal(p.Operations["ocr/v1"], []string{"recognize"}) != want {
			t.Errorf("%s ocr: %q %v", p.Name, p.Caps["ocr/v1"], p.Operations["ocr/v1"])
		}
	}
}

func TestInspectAppKitSharingProfile(t *testing.T) {
	if p := findInspectProfile(t, "appkit"); p.Caps["sharing/v1"] != "available" || !slices.Equal(p.Operations["sharing/v1"], []string{"text", "files"}) || p.Caps["share/v1"] == "available" || p.Caps["secondary-windows/v1"] != "available" {
		t.Fatalf("appkit: %+v", p)
	}
}

func TestInspectAppKitClipboardProfile(t *testing.T) {
	if p := findInspectProfile(t, "appkit"); p.Caps["clipboard/v1"] != "available" || !slices.Equal(p.Operations["clipboard/v1"], []string{"read", "write", "read-image", "write-image", "read-files", "write-files"}) {
		t.Fatalf("appkit clipboard: %+v", p)
	}
}

func TestInspectUIKitClipboardProfile(t *testing.T) {
	if p := findInspectProfile(t, "uikit"); p.Caps["clipboard/v1"] != "available" || !slices.Equal(p.Operations["clipboard/v1"], []string{"write", "read-image", "write-image", "read-files", "write-files"}) {
		t.Fatalf("uikit clipboard: %+v", p)
	}
}

func TestPrintInspectProfiles(t *testing.T) {
	findInspectProfile(t, "appkit")
	for _, p := range inspectcmd.InspectProfiles() {
		want := slices.Contains([]string{"android", "appkit", "uikit", "win32", "windows-gpu"}, p.Name)
		if (p.Caps["print/v1"] == "available") != want || (want && !slices.Equal(p.Operations["print/v1"], []string{"pdf"})) || (!want && len(p.Operations["print/v1"]) != 0) {
			t.Errorf("%s print: %q %v", p.Name, p.Caps["print/v1"], p.Operations["print/v1"])
		}
	}
}

func TestInspectSecondaryWindowsProfiles(t *testing.T) {
	findInspectProfile(t, "windows-gpu")
	for _, p := range inspectcmd.InspectProfiles() {
		if want := slices.Contains([]string{"appkit", "gtk", "win32", "windows-gpu"}, p.Name); (p.Caps["secondary-windows/v1"] == "available") != want {
			t.Errorf("%s secondary-windows: want %v", p.Name, want)
		}
	}
}

func TestInspectDeviceAndSpeechCapabilities(t *testing.T) {
	for _, p := range inspectcmd.InspectProfiles() {
		uikit, mobileWeb, win := p.Name == "uikit", p.Name == "android-webview" || p.Name == "ios-webview", p.Name == "win32" || p.Name == "windows-gpu"
		for cap, want := range map[string]bool{"deviceinfo/v1": uikit || p.Name == "android" || mobileWeb || win, "network/v1": uikit || mobileWeb || win, "text-to-speech/v1": uikit || win, "speech-recognition/v1": false} {
			if (p.Caps[cap] == "available") != want {
				t.Errorf("%s %s = %q", p.Name, cap, p.Caps[cap])
			}
		}
		if win && (!slices.Equal(p.Operations["text-to-speech/v1"], []string{"speak"}) || !slices.Equal(p.Operations["network/v1"], []string{"status"})) {
			t.Errorf("%s win ops: %v", p.Name, p.Operations)
		}
	}
	for _, cap := range []string{"deviceinfo/v1", "network/v1", "text-to-speech/v1", "speech-recognition/v1"} {
		if !slices.Contains(inspectcmd.InspectCapabilities, cap) {
			t.Errorf("%s missing", cap)
		}
	}
}

func TestInspectGTKClipboardAndOpenURLProfile(t *testing.T) {
	if p := findInspectProfile(t, "gtk"); p.Caps["clipboard/v1"] != "available" ||
		!slices.Equal(p.Operations["clipboard/v1"], []string{"read", "write", "read-image", "write-image"}) ||
		p.Caps["open-url/v1"] != "available" || !slices.Equal(p.Operations["open-url/v1"], []string{"open"}) ||
		p.Caps["sharing/v1"] != "available" || !slices.Equal(p.Operations["sharing/v1"], []string{"files"}) ||
		!slices.Equal(p.Operations["files/v1"], []string{"stream", "drop", "multi-import", "folder-import"}) {
		t.Fatalf("gtk: %+v", p)
	}
}

func TestInspectSectionedListAndReorderProfiles(t *testing.T) {
	assertSharedControlCap(t, "sectioned-list/v1")
	assertSharedControlCap(t, "list-reorder/v1")
}

func TestInspectNotificationAttachmentProfiles(t *testing.T) {
	findInspectProfile(t, "android")
	findInspectProfile(t, "uikit")
	for _, p := range inspectcmd.InspectProfiles() {
		mobile := p.Name == "android" || p.Name == "uikit"
		if slices.Contains(p.Operations["notifications/v1"], "attachment") != mobile {
			t.Errorf("%s notifications ops=%v", p.Name, p.Operations["notifications/v1"])
		}
		if (p.Caps["repeating-notifications/v1"] == "available") != mobile {
			t.Errorf("%s repeating-notifications=%q", p.Name, p.Caps["repeating-notifications/v1"])
		}
	}
}

func TestInspectBookmarkProfiles(t *testing.T) {
	findInspectProfile(t, "uikit")
	findInspectProfile(t, "webview")
	for _, p := range inspectcmd.InspectProfiles() {
		ops := p.Operations["files/v1"]
		if has, want := slices.Contains(ops, "bookmarks"), slices.Contains([]string{"android", "appkit", "uikit", "win32", "windows-gpu"}, p.Name); has != want || (has && !slices.Contains(ops, "stream")) {
			t.Errorf("%s files ops=%v", p.Name, ops)
		}
	}
}

func TestInspectFolderImportProfiles(t *testing.T) {
	for _, n := range []string{"appkit", "uikit", "webview"} {
		findInspectProfile(t, n)
	}
	for _, p := range inspectcmd.InspectProfiles() {
		ops := p.Operations["files/v1"]
		if has, want := slices.Contains(ops, "folder-import"), slices.Contains([]string{"uikit", "appkit", "android", "gtk", "win32", "windows-gpu", "macos-gpu", "linux-gpu-portal"}, p.Name); has != want || (has && !slices.Contains(ops, "stream")) {
			t.Errorf("%s files ops=%v", p.Name, ops)
		}
	}
}

func TestInspectLinuxPortalProfile(t *testing.T) {
	if p := findInspectProfile(t, "linux-gpu-portal"); p.Renderer != "gpu" || p.Caps["files/v1"] != "available" || !slices.Equal(p.Operations["files/v1"], []string{nativeui.FileStreamOperation, nativeui.FileDropOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation}) {
		t.Fatalf("linux-gpu-portal: %+v", p)
	}
}

func TestInspectStreamShareProfiles(t *testing.T) {
	for _, p := range inspectcmd.InspectProfiles() {
		if slices.Contains(p.Operations[string(nativeui.CapabilitySharing)], sharing.ShareStreamFiles) != (p.Name == "android" || p.Name == "win32" || p.Name == "windows-gpu") {
			t.Errorf("%s sharing ops=%v", p.Name, p.Operations[string(nativeui.CapabilitySharing)])
		}
	}
}

func TestInspectWindowsMediaControlsProfiles(t *testing.T) {
	for _, n := range []string{"uikit", "win32", "windows-gpu"} {
		if p := findInspectProfile(t, n); p.Caps["media-controls/v1"] != "available" || !slices.Equal(p.Operations["media-controls/v1"], []string{"publish", "clear", "observe-controls"}) {
			t.Fatalf("%s media-controls: %+v", n, p)
		}
	}
	for _, n := range []string{"ios-webview", "gpu", "linux-gpu-portal"} {
		if p := findInspectProfile(t, n); p.Caps["media-controls/v1"] != "" || len(p.Operations["media-controls/v1"]) != 0 {
			t.Fatalf("%s unexpected media-controls: %+v", n, p)
		}
	}
}

func TestInspectProfilesMatchRendererDeclarations(t *testing.T) {
	read := func(path string) string { return mustReadStr(t, filepath.Join("..", "..", filepath.FromSlash(path))) }
	block := func(src, from, to string) string {
		_, tail, ok1 := strings.Cut(src, from)
		part, _, ok2 := strings.Cut(tail, to)
		if !ok1 || !ok2 {
			t.Fatalf("missing %q..%q", from, to)
		}
		return part
	}
	mustMatch := func(re, src string) []string {
		m := regexp.MustCompile(re).FindStringSubmatch(src)
		if len(m) < 2 {
			t.Fatalf("pattern %q not found", re)
		}
		return m
	}
	quoted := regexp.MustCompile(`"([a-z-]+)"`)
	quotedList := func(s string) (out []string) {
		for _, m := range quoted.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		return out
	}
	dictRE := regexp.MustCompile(`["']([a-z-]+/v1)["']:\s*(?:["'](available|fallback|unavailable)["'])?`)
	dictFacts := func(src string) map[string]string {
		m := map[string]string{}
		for _, g := range dictRE.FindAllStringSubmatch(src, -1) {
			m[g[1]] = g[2]
		}
		return m
	}

	iosSrc, runner := read("render/ios/GofastrNative.swift"), read("render/ios/GofastrServiceRunner.swift")
	ios := dictFacts(block(iosSrc, "private var advertisedCapabilities: [String: String] {", "].merging("))
	maps.Copy(ios, dictFacts(block(runner, "public static func capabilities()", "public func perform(")))
	maps.Copy(ios, dictFacts(block(runner, "static func nativeCapabilities()", "private static var speechCapabilities")))
	maps.Copy(ios, dictFacts(block(read("render/ios/GofastrSpeechSession.swift"), "var facts:", "enum MobileSpeechPermission")))
	iosOps := map[string][]string{}
	for _, m := range regexp.MustCompile(`operations\["([a-z-]+/v1)"\] = \[([^\]]+)\]`).FindAllStringSubmatch(iosSrc, -1) {
		iosOps[m[1]] = append(iosOps[m[1]], quotedList(m[2])...)
	}

	android, activity := map[string]string{}, read("render/android/GofastrActivity.java")
	aHello := block(activity, "Map<String,String> caps =", "Map<String,List<String>> operations =")
	for _, m := range regexp.MustCompile(`"([a-z]+)"`).FindAllStringSubmatch(block(aHello, "new String[]{", "}"), -1) {
		android[m[1]+"/v1"] = "available"
	}
	for _, m := range regexp.MustCompile(`caps\.put\("([a-z-]+/v1)",\s*(?:"(available|fallback|unavailable)")?`).FindAllStringSubmatch(aHello, -1) {
		android[m[1]] = m[2]
	}
	delete(android, "network/v1")
	capConst := func(file string) string {
		return mustMatch(`\bCAPABILITY\s*=\s*"([a-z-]+/v1)"`, read("render/android/"+file))[1]
	}
	brSrc := read("render/android/WindowBrightness.java")
	brCap, brOps := mustMatch(`\bCAPABILITY\s*=\s*"([a-z-]+/v1)"`, brSrc)[1], mustMatch(`\bSET\s*=\s*"([a-z-]+)",\s*RESET\s*=\s*"([a-z-]+)"`, brSrc)[1:]
	android[brCap] = mustMatch(`caps\.put\(WindowBrightness\.CAPABILITY,\s*"(available|fallback|unavailable)"\)`, activity)[1]
	for _, tc := range []struct{ needle, file, val string }{
		{"caps.put(BluetoothLE.CAPABILITY,", "BluetoothLE.java", ""}, {"caps.put(NfcReader.CAPABILITY,", "NfcReader.java", ""},
		{"caps.put(OAuthLogin.CAPABILITY,", "OAuthLogin.java", "unavailable"}, {"applyPasskeySupport(caps, operations);", "Passkeys.java", "unavailable"},
		{`caps.put(ScreenOrientation.CAPABILITY, "available")`, "ScreenOrientation.java", "available"}, {`caps.put(StatusBar.CAPABILITY, "available")`, "StatusBar.java", "available"},
		{`caps.put(Grids.CAPABILITY, "available")`, "Grids.java", "available"}, {`caps.put(RichText.CAPABILITY, "available")`, "RichText.java", "available"},
		{`if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");`, "PhotoLibrary.java", "available"},
		{`caps.put(VideoPlayer.CAPABILITY, "available")`, "VideoPlayer.java", "available"}, {"caps.put(StoreReview.CAPABILITY,", "StoreReview.java", "unavailable"},
		{"caps.put(QuickActions.CAPABILITY,", "QuickActions.java", "available"},
	} {
		assertContainsAll(t, tc.file, activity, tc.needle)
		android[capConst(tc.file)] = tc.val
	}
	assertContainsAll(t, "GofastrActivity.java", activity,
		`capabilities.put(Passkeys.CAPABILITY, passkeys ? "available" : "unavailable")`,
		"operations.put(ScreenOrientation.CAPABILITY, ScreenOrientation.operations())",
		"PhotoLibrary.mergeOperations(", `operations.put("clipboard/v1", clipboardModes)`,
		"operations.put(VideoPlayer.CAPABILITY, VideoPlayer.operations(this, pictureInPictureEnabled()))",
		`fileOps.add("stream");`, `if (services.supportsDocumentBookmarks()) fileOps.add(DocumentBookmarks.OPERATION);`,
		`if (services.supportsFolderImport()) fileOps.add(FolderImport.OPERATION);`,
		`if (services.supportsMultiImport()) fileOps.add(MultiImport.OPERATION);`,
		`operations.put("files/v1", fileOps)`, `operations.put(StreamShare.CAPABILITY, services.sharingOperations());`)
	aCal := mustMatch(`operations\.put\("calendar/v1", calendarProviderEnabled\(\)\s+\? Arrays\.asList\(([^)]+)\)\s+: Collections\.singletonList\("([a-z-]+)"\)\)`, activity)
	if !slices.Equal(quotedList(aCal[1]), []string{"edit", "status", "read", "calendars", "add", "update", "delete"}) {
		t.Errorf("calendar provider ops = %v", quotedList(aCal[1]))
	}
	aoSrc, plSrc, miSrc, ssSrc := read("render/android/AudioObserver.java"), read("render/android/PhotoLibrary.java"), read("render/android/MultiImport.java"), read("render/android/StreamShare.java")
	androidOps := map[string][]string{
		"navigation/v1":                    quotedList(block(activity, `operations.put("navigation/v1", Arrays.asList(`, "))")),
		brCap:                              brOps,
		"calendar/v1":                      {aCal[2]},
		capConst("ScreenOrientation.java"): quotedList(block(read("render/android/ScreenOrientation.java"), "private static final String PORTRAIT", ";")),
		capConst("StatusBar.java"):         quotedList(block(read("render/android/StatusBar.java"), "String LIGHT_ICONS", ";")),
		"audio/v1":                         {mustMatch(`\bOBSERVE_ROUTE\s*=\s*"([a-z-]+)"`, aoSrc)[1], mustMatch(`\bOBSERVE_INTERRUPTIONS\s*=\s*"([a-z-]+)"`, aoSrc)[1], mustMatch(`\bSELECT_ROUTE\s*=\s*"([a-z-]+)"`, aoSrc)[1]},
		capConst("PhotoLibrary.java"):      {mustMatch(`static final String SAVE = "([a-z-]+)"`, plSrc)[1], mustMatch(`static final String PICK_MEDIA = "([a-z-]+)"`, plSrc)[1]},
		"clipboard/v1":                     quotedList(block(read("render/android/ClipboardAccess.java"), "private static final String READ", ";")),
		capConst("VideoPlayer.java"):       quotedList(block(read("render/android/VideoPlayer.java"), "String PLAY_LOCAL", ";")),
		"files/v1":                         {mustMatch(`\bSTREAM_OPERATION\s*=\s*"([a-z-]+)"`, miSrc)[1], mustMatch(`static final String OPERATION = "([a-z-]+)"`, read("render/android/DocumentBookmarks.java"))[1], mustMatch(`\bOPERATION\s*=\s*"([a-z-]+)"`, miSrc)[1], mustMatch(`\bOPERATION\s*=\s*"([a-z-]+)"`, read("render/android/FolderImport.java"))[1]},
		"notifications/v1":                 quotedList(block(activity, `operations.put("notifications/v1", Arrays.asList(`, "))")),
		"print/v1":                         {mustMatch(`operations\.put\("print/v1",\s*Collections\.singletonList\("([a-z-]+)"\)\)`, activity)[1]},
		"sharing/v1":                       {mustMatch(`\bOP_TEXT\s*=\s*"([a-z-]+)"`, ssSrc)[1], mustMatch(`\bOP_FILES\s*=\s*"([a-z-]+)"`, ssSrc)[1], mustMatch(`\bOP_STREAM_FILES\s*=\s*"([a-z-]+)"`, ssSrc)[1]},
	}

	webview, wvSvc := dictFacts(block(read("render/webview/webview.js"), "renderer: 'webview', capabilities: {", "operations:")), read("render/webview/services.js")
	maps.Copy(webview, dictFacts(block(wvSvc, "const fallbackCapabilities =", "const serviceDefinitions =")))
	webview["files/v1"] = mustMatch(`capability: '(available|fallback|unavailable)'`, read("render/webview/files.js"))[1]
	awv, awvOps := maps.Clone(webview), map[string][]string{}
	opEntry := regexp.MustCompile(`(?:'([a-z-]+)'|([a-z-]+)):\s*'[a-z-]+'`)
	for _, m := range regexp.MustCompile(`capability: '([a-z-]+/v1)', operations: \{([^}]+)\}`).FindAllStringSubmatch(block(wvSvc, "const snapshotKinds =", "const androidBridged ="), -1) {
		for _, op := range opEntry.FindAllStringSubmatch(m[2], -1) {
			awvOps[m[1]] = append(awvOps[m[1]], op[1]+op[2])
		}
		awv[m[1]] = "available"
	}
	var javaCaps []string
	for _, m := range regexp.MustCompile(`"([a-z-]+/v1)"\s*,`).FindAllStringSubmatch(block(read("mobilehost/android/WebViewServices.java"), "private JSONObject capabilities()", "private boolean available("), -1) {
		javaCaps = append(javaCaps, m[1])
	}
	if !slices.Equal(slices.Sorted(slices.Values(javaCaps)), slices.Sorted(maps.Keys(awvOps))) {
		t.Fatalf("WebViewServices %v != JS %v", javaCaps, slices.Sorted(maps.Keys(awvOps)))
	}

	iwv, iwvOps := maps.Clone(webview), map[string][]string{}
	bridge := block(read("mobilehost/ios/GofastrWebViewServiceBridge.swift"), "static let supportedOperations", "private struct Pending")
	for _, m := range regexp.MustCompile(`"([a-z-]+/v1)": \[([^\]]+)\]`).FindAllStringSubmatch(bridge, -1) {
		if m[1] != "calendar/v1" && m[1] != "location/v1" {
			iwvOps[m[1]] = quotedList(m[2])
			iwv[m[1]] = "available"
		}
	}
	appkit, appkitOps := read("render/macos/GofastrMac.swift"), map[string][]string{}
	akOps := block(appkit, "var operations = [", "let hello:")
	for _, m := range regexp.MustCompile(`"([a-z-]+/v1)"(?:: |\] = )\[([^\]]+)\]`).FindAllStringSubmatch(akOps, -1) {
		appkitOps[m[1]] = append(appkitOps[m[1]], quotedList(m[2])...)
	}
	for _, m := range regexp.MustCompile(`operations\["([a-z-]+/v1)"\]\?\.append\("([a-z-]+)"\)`).FindAllStringSubmatch(akOps, -1) {
		appkitOps[m[1]] = append(appkitOps[m[1]], m[2])
	}
	decls := map[string]map[string]string{"android": android, "uikit": ios, "webview": webview, "android-webview": awv, "ios-webview": iwv, "appkit": dictFacts(block(appkit, "let capabilities = [", "]"))}

	consts := map[string]string{}
	for _, p := range []string{"nativeui/protocol.go", "nativeui/view.go", "nativeui/view_patch.go"} {
		for _, m := range regexp.MustCompile(`\b(Capability\w+)\s+Capability\s*=\s*"([a-z-]+/v1)"`).FindAllStringSubmatch(read(p), -1) {
			consts[m[1]] = m[2]
		}
	}
	winOps := map[string][]string{}
	fileOps := map[string]string{"FileStreamOperation": nativeui.FileStreamOperation, "FileDropOperation": nativeui.FileDropOperation, "FileMultiImportOperation": nativeui.FileMultiImportOperation, "FileFolderImportOperation": nativeui.FileFolderImportOperation, "FileBookmarkOperation": nativeui.FileBookmarkOperation}
	for _, m := range regexp.MustCompile(`nativeui\.(File\w+Operation)`).FindAllStringSubmatch(block(read("render/nativeframe/controller_lifecycle.go"), "if _, ok := c.surface.(StreamFileSurface)", "if surface, ok :="), -1) {
		op, ok := fileOps[m[1]]
		if !ok {
			t.Fatalf("unexpected %s", m[1])
		}
		winOps[string(nativeui.CapabilityFiles)] = append(winOps[string(nativeui.CapabilityFiles)], op)
	}
	for _, m := range regexp.MustCompile(`add\(nativeui\.(Capability\w+), (?:string\()?(\w+)\.(\w+)\)?\)`).FindAllStringSubmatch(read("render/nativeframe/services.go"), -1) {
		sp := "device/" + m[2] + "/" + m[2] + ".go"
		if m[2] == "nativeui" && m[3] == "PrintPDFOperation" {
			sp = "nativeui/print.go"
		}
		winOps[consts[m[1]]] = append(winOps[consts[m[1]]], mustMatch(`\b`+m[3]+`(?:\s+\w+)?\s*=\s*"([a-z-]+)"`, read(sp))[1])
	}
	for r, f := range map[string]string{"win32": "windows/windows.go", "gtk": "linux/linux.go"} {
		assertContainsAll(t, f, read("render/"+f), "Capabilities: nativeframe.DesktopCapabilities()")
		decls[r] = map[string]string{}
		for capability, support := range nativeframe.DesktopCapabilities() {
			decls[r][string(capability)] = string(support)
		}
	}
	gpu := block(read("render/desktop/screens.go"), "Capabilities: map[nativeui.Capability]nativeui.Support{", "}}")
	decls["gpu"] = map[string]string{}
	for _, m := range regexp.MustCompile(`nativeui\.(Capability\w+):\s*nativeui\.Support(\w+),`).FindAllStringSubmatch(gpu, -1) {
		decls["gpu"][consts[m[1]]] = strings.ToLower(m[2])
	}
	decls["tui"] = map[string]string{}
	for capability, support := range tui.Capabilities() {
		decls["tui"][string(capability)] = string(support)
	}
	decls["macos-gpu"] = maps.Clone(decls["gpu"])
	decls["windows-gpu"], decls["linux-gpu-portal"] = maps.Clone(decls["gpu"]), maps.Clone(decls["gpu"])
	decls["linux-gpu-portal"][string(nativeui.CapabilityFiles)] = "available"
	for _, m := range regexp.MustCompile(`renderer\.Capabilities\[nativeui\.(Capability\w+)\]\s*=\s*nativeui\.Support(\w+)`).FindAllStringSubmatch(block(read("render/desktop/screens.go"), `if secondaryWindows {`, "}"), -1) {
		decls["windows-gpu"][consts[m[1]]] = strings.ToLower(m[2])
	}
	gtkSvc := block(read("render/linux/services_policy.go"), "func (m *serviceManager) desktopServices()", "\n}")
	gtkDecl := read("render/linux/linux.go")
	gtkOps := map[string][]string{string(nativeui.CapabilityFiles): {nativeui.FileStreamOperation}}
	if regexp.MustCompile(`\bFileDrop:\s*true\b`).MatchString(gtkDecl) {
		gtkOps[string(nativeui.CapabilityFiles)] = append(gtkOps[string(nativeui.CapabilityFiles)], nativeui.FileDropOperation)
	}
	if regexp.MustCompile(`\bMultiFilePick:\s*true\b`).MatchString(gtkDecl) {
		gtkOps[string(nativeui.CapabilityFiles)] = append(gtkOps[string(nativeui.CapabilityFiles)], nativeui.FileMultiImportOperation)
	}
	if regexp.MustCompile(`\bFolderPick:\s*true\b`).MatchString(gtkDecl) {
		gtkOps[string(nativeui.CapabilityFiles)] = append(gtkOps[string(nativeui.CapabilityFiles)], nativeui.FileFolderImportOperation)
	}
	desktopServiceOps := map[string][2]string{
		"ReadClipboard": {"clipboard/v1", "read"}, "ReadClipboardAsync": {"clipboard/v1", "read"}, "WriteClipboard": {"clipboard/v1", "write"}, "WriteClipboardAsync": {"clipboard/v1", "write"},
		"ReadClipboardImage": {"clipboard/v1", "read-image"}, "ReadClipboardImageAsync": {"clipboard/v1", "read-image"}, "WriteClipboardImage": {"clipboard/v1", "write-image"},
		"OpenURL": {"open-url/v1", "open"}, "OpenURLAsync": {"open-url/v1", "open"}, "ShareText": {"sharing/v1", "text"},
		"ShareFiles": {"sharing/v1", "files"}, "PrintPDF": {"print/v1", "pdf"}, "NetworkStatus": {"network/v1", "status"},
	}
	gtkHas := map[string]bool{}
	for _, m := range regexp.MustCompile(`\bservices\.(\w+)\s*=`).FindAllStringSubmatch(gtkSvc, -1) {
		gtkHas[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`\b(\w+):`).FindAllStringSubmatch(block(gtkSvc, "nativeframe.DesktopServices{", "\n\t}"), -1) {
		gtkHas[m[1]] = true
	}
	for field := range gtkHas {
		if field == "CancelPending" {
			continue
		}
		if _, ok := desktopServiceOps[field]; !ok {
			t.Fatalf("unmapped GTK field %q", field)
		}
	}
	// Match nativeframe.DesktopServices.advertise() canonical operation order.
	for _, field := range []string{
		"ReadClipboard", "ReadClipboardAsync", "WriteClipboard", "WriteClipboardAsync",
		"ReadClipboardImage", "ReadClipboardImageAsync", "WriteClipboardImage",
		"OpenURL", "OpenURLAsync", "ShareText", "ShareFiles", "PrintPDF", "NetworkStatus",
	} {
		if gtkHas[field] {
			mp := desktopServiceOps[field]
			if !slices.Contains(gtkOps[mp[0]], mp[1]) {
				gtkOps[mp[0]] = append(gtkOps[mp[0]], mp[1])
			}
		}
	}
	macOps := map[string][]string{}
	if strings.Contains(read("render/desktop/files_darwin.go"), "newMacFileChooser") {
		macFileOps := []string{nativeui.FileStreamOperation}
		if strings.Contains(read("render/desktop/files_darwin.go"), "func platformFileDropsAvailable() bool { return true }") {
			macFileOps = append(macFileOps, nativeui.FileDropOperation)
		}
		if strings.Contains(read("render/desktop/files_darwin_policy.go"), "chooseMultiple:") {
			macFileOps = append(macFileOps, nativeui.FileMultiImportOperation)
		}
		if strings.Contains(read("render/desktop/files_darwin_policy.go"), "transferFolder:") {
			macFileOps = append(macFileOps, nativeui.FileFolderImportOperation)
		}
		macOps[string(nativeui.CapabilityFiles)] = macFileOps
	}
	macSvc := block(read("render/desktop/services_policy.go"), "func (h macServiceHost) services()", "\n}")
	for _, m := range regexp.MustCompile(`\b(\w+):`).FindAllStringSubmatch(macSvc, -1) {
		if m[1] == "CancelPending" {
			continue
		}
		op, ok := desktopServiceOps[m[1]]
		if !ok {
			t.Fatalf("unmapped macOS GPU field %q", m[1])
		}
		macOps[op[0]] = append(macOps[op[0]], op[1])
	}
	deskOps := map[string]map[string][]string{"win32": winOps, "windows-gpu": winOps, "gtk": gtkOps, "macos-gpu": macOps}
	for r, ops := range deskOps {
		for c := range ops {
			decls[r][c] = "available"
		}
	}

	for _, p := range inspectcmd.InspectProfiles() {
		t.Run(p.Name, func(t *testing.T) {
			caps, ops := map[nativeui.Capability]nativeui.Support{}, map[nativeui.Capability][]string{}
			for k, v := range p.Caps {
				caps[nativeui.Capability(k)] = nativeui.Support(v)
			}
			for k, v := range p.Operations {
				ops[nativeui.Capability(k)] = v
			}
			mustVal(nativeui.Negotiate(nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: p.Renderer, Capabilities: caps, Operations: ops}))(t)
			if p.Name == "minimal" {
				return
			}
			if p.Name == "android" {
				for k, want := range androidOps {
					if !slices.Equal(p.Operations[k], want) {
						t.Errorf("%s: got %v want %v", k, p.Operations[k], want)
					}
				}
			}
			if p.Name == "uikit" {
				if p.Caps["photos/v1"] != "available" || !slices.Equal(p.Operations["photos/v1"], []string{"pick-media"}) {
					t.Errorf("uikit photos: %q %v", p.Caps["photos/v1"], p.Operations["photos/v1"])
				}
				for k, dec := range iosOps {
					want := dec
					if p.Caps[k] != "available" {
						want = nil
					}
					if !slices.Equal(p.Operations[k], want) {
						t.Errorf("%s: %v != %v", k, p.Operations[k], dec)
					}
				}
				for k := range p.Operations {
					if _, ok := iosOps[k]; !ok {
						t.Errorf("extra uikit op %s", k)
					}
				}
			}
			if dec, ok := deskOps[p.Name]; ok && !maps.EqualFunc(p.Operations, dec, slices.Equal[[]string]) {
				t.Errorf("ops %v != %v", p.Operations, dec)
			}
			if p.Name == "ios-webview" && !maps.EqualFunc(p.Operations, iwvOps, slices.Equal[[]string]) {
				t.Errorf("iOS WebView ops %v != %v", p.Operations, iwvOps)
			}
			if p.Name == "android-webview" && !maps.EqualFunc(p.Operations, awvOps, slices.Equal[[]string]) {
				t.Errorf("awv ops %v != %v", p.Operations, awvOps)
			}
			if p.Name == "appkit" && !maps.EqualFunc(p.Operations, appkitOps, slices.Equal[[]string]) {
				t.Errorf("appkit ops %v != %v", p.Operations, appkitOps)
			}
			facts := decls[p.Name]
			for k, s := range facts {
				if got, ok := p.Caps[k]; !ok || (s != "" && got != s) {
					t.Errorf("%s: %q != %q", k, got, s)
				}
			}
			for k := range p.Caps {
				if _, ok := facts[k]; !ok {
					t.Errorf("extra cap %s", k)
				}
			}
			for k, support := range p.Caps {
				if support != "available" && support != "fallback" {
					continue
				}
				spec, ok := nativeui.CapabilityInfo(nativeui.Capability(k))
				if !ok {
					t.Errorf("%s missing from nativeui.CapabilityMatrix", k)
					continue
				}
				if !slices.Contains(spec.Renderers, p.Renderer) {
					t.Errorf("profile %s (%s) advertises %s=%s, but CapabilityMatrix lists %v", p.Name, p.Renderer, k, support, spec.Renderers)
				}
			}
		})
	}
	rendererSources := map[string][]string{
		"uikit":   {"render/ios/GofastrNative.swift", "render/ios/GofastrServiceRunner.swift", "extension/photos/gofastr-native.extension.json"},
		"android": {"render/android/GofastrActivity.java", "render/android/BluetoothLE.java", "render/android/MotionSensors.java", "render/android/SystemHandoff.java", "render/android/QuickActions.java", "extension/photos/gofastr-native.extension.json"},
		"webview": {"render/webview/webview.js", "render/webview/services.js", "render/webview/files.js", "mobilehost/android/WebViewServices.java"},
		"appkit":  {"render/macos/GofastrMac.swift"},
		"win32":   {"render/windows/windows.go", "render/nativeframe/model.go", "render/nativeframe/services.go", "render/internal/winhost/services_windows.go"},
		"gpu":     {"render/desktop/screens.go", "render/nativeframe/model.go", "render/nativeframe/services.go"},
		"gtk":     {"render/linux/linux.go", "render/linux/services_policy.go", "render/nativeframe/model.go"},
		"tui":     {"render/tui/tui.go", "render/tui/protocol.go"},
	}
	sourceBlob := map[string]string{}
	for r, paths := range rendererSources {
		var b strings.Builder
		for _, p := range paths {
			b.WriteString(read(p))
			b.WriteByte('\n')
		}
		sourceBlob[r] = b.String()
	}
	capToConst := map[string]string{}
	for k, v := range consts {
		capToConst[v] = k
	}
	for _, spec := range nativeui.CapabilityMatrix() {
		capStr := string(spec.Capability)
		constName := capToConst[capStr]
		for _, r := range spec.Renderers {
			profilesForRenderer := map[string][]string{
				"uikit": {"uikit"}, "android": {"android"}, "webview": {"webview", "android-webview"},
				"appkit": {"appkit"}, "win32": {"win32"}, "gpu": {"gpu", "windows-gpu", "linux-gpu-portal"}, "gtk": {"gtk"},
			}[r]
			found := false
			for _, pn := range profilesForRenderer {
				if _, ok := decls[pn][capStr]; ok {
					found = true
					break
				}
			}
			if !found {
				blob := sourceBlob[r]
				found = strings.Contains(blob, capStr) || (constName != "" && strings.Contains(blob, constName))
			}
			if !found {
				t.Errorf("CapabilityMatrix claims %s supports %s, but renderer sources omit it", r, spec.Capability)
			}
		}
	}
}

func TestInspectFlagsPendingRealDeviceChecks(t *testing.T) {
	protocolFixture(t)
	var out, errOut strings.Builder
	if code := inspectcmd.Run(t.Context(), []string{"--pkg", "./fixture", "--profile", "uikit", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("inspect exit=%d stderr=%s", code, errOut.String())
	}
	var report inspectcmd.InspectReport
	if err := json.Unmarshal([]byte(out.String()), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out.String())
	}
	got := map[string]string{}
	for _, c := range report.PendingRealDeviceChecks {
		got[c.Capability] = c.Status
	}
	for _, wantCap := range []string{"iap/v1", "privacy/v1", "scanner/v1", "speech-recognition/v1", "text-to-speech/v1"} {
		if got[wantCap] != "Pending real-device check" {
			t.Errorf("pending check for %s = %q, want Pending real-device check (all=%v)", wantCap, got[wantCap], got)
		}
	}
}
