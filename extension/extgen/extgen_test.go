//gofastr:test-reads render/ios/

package extgen

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

var update = flag.Bool("update", false, "rewrite testdata/golden")

func generateFixture(t *testing.T) []File {
	t.Helper()
	files, err := Generate(Config{Dir: "testdata/wire", Skeleton: true})
	mustErr(t, err)
	return files
}

func fileNamed(t *testing.T, files []File, name string) File {
	t.Helper()
	for _, file := range files {
		if file.Name == name {
			return file
		}
	}
	t.Fatalf("no generated %s", name)
	return File{}
}

func TestGenerateGolden(t *testing.T) {
	t.Parallel()
	files := generateFixture(t)
	kotlin, err := Generate(Config{Dir: "testdata/wire", Languages: []Language{Kotlin}, Skeleton: true})
	mustErr(t, err)
	var names []string
	for _, file := range append(slices.Clone(files), kotlin...) {
		names = append(names, file.Name)
		golden := filepath.Join("testdata", "golden", file.Name+".golden")
		if *update {
			mustErr(t, os.MkdirAll(filepath.Dir(golden), 0o755))
			mustErr(t, os.WriteFile(golden, file.Content, 0o644))
			continue
		}
		want, err := os.ReadFile(golden)
		mustErrIf(t, err != nil, "%v (run go test -run TestGenerateGolden -update)", err)
		mustErrLogIf(t, !bytes.Equal(file.Content, want), "%s differs from %s; run go test -run TestGenerateGolden -update and review the diff", file.Name, golden)
	}
	if want := []string{"WireFactory.java", "WireFactory.swift", "WireWire.java", "WireWire.swift", "WireFactory.kt", "WireWire.kt"}; !slices.Equal(names, want) {
		t.Fatalf("files = %q, want %q", names, want)
	}
	for _, file := range files {
		mustErrLogIf(t, file.Skeleton != strings.HasPrefix(file.Name, "WireFactory"), "%s Skeleton = %v", file.Name, file.Skeleton)
	}
	again := generateFixture(t)
	mustErrIf(t, !reflect.DeepEqual(files, again), "generation is not deterministic")
}

func TestGenerateMapsFieldsFromJSONTags(t *testing.T) {
	t.Parallel()
	files, err := Generate(Config{Dir: "testdata/wire", Languages: []Language{Swift}})
	mustErr(t, err)
	mustErrIf(t, len(files) != 1 || files[0].Name != "WireWire.swift", "files = %+v", files)
	swift := string(files[0].Content)
	for _, want := range []string{
		"struct Request: Codable, Equatable {",
		"struct LineItem: Codable, Equatable {",
		"struct PaymentResult: Codable, Equatable {",
		"var operation: String\n",
		"var countryCode: String?\n",
		"var limit: Int?\n",
		"var retries: Int32\n",
		"var scale: Float\n",
		"var groups: [String: [Int64]]?\n",
		"var matrix: [[Double]]\n",
		"var maybe: [LineItem?]\n",
		"var tags: [String]\n",
		"var `default`: String\n",
		"var timeoutMillis: Int?\n",
		"case httpStatus = \"status\"\n",
		"case noTag = \"NoTag\"\n",
		"self.networks = try container.decodeIfPresent([String].self, forKey: .networks) ?? []\n",
		"self.labels = try container.decodeIfPresent([String: String].self, forKey: .labels) ?? [:]\n",
		"self.countryCode = try container.decodeIfPresent(String.self, forKey: .countryCode)\n",
	} {
		mustErrLogIf(t, !strings.Contains(swift, want), "Swift missing %q", want)
	}
	for _, unwanted := range []string{"Config", "Ignored", "unexported", "callback", "struct Operation", "struct Tags"} {
		mustErrLogIf(t, strings.Contains(swift, unwanted), "Swift contains %q", unwanted)
	}
	mustErrLogIf(t, strings.Contains(swift, "extension WireWire.LineItem") || strings.Contains(swift, "extension WireWire.Result"),
		"structs without required slices or maps should use synthesized decoding")
}

func writePackage(t *testing.T, source string, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	mustErr(t, os.WriteFile(filepath.Join(dir, "lib.go"), []byte(source), 0o644))
	for index := 0; index+1 < len(extra); index += 2 {
		mustErr(t, os.WriteFile(filepath.Join(dir, extra[index]), []byte(extra[index+1]), 0o644))
	}
	return dir
}

func structNames(t *testing.T, cfg Config) []string {
	t.Helper()
	pkg, err := load(cfg.Dir, cfg.Types)
	mustErr(t, err)
	var names []string
	for _, s := range pkg.structs {
		names = append(names, s.name)
	}
	return names
}

func TestTypeDiscovery(t *testing.T) {
	t.Parallel()
	const source = `package ble_scan

type Peer struct{ Name string ` + "`json:\"name\"`" + ` }

// Props is marked.
//
//gofastr:extgen
type Props struct{ Peers []Peer ` + "`json:\"peers\"`" + ` }

type (
	// Event is marked inside a group.
	//
	//gofastr:extgen
	Event struct{ Kind string ` + "`json:\"kind\"`" + ` }
	Other struct{ Value int }
)

type hidden struct{ Value int }
`
	const test = "package ble_scan\n\ntype Fixture struct{ Value int }\n"
	dir := writePackage(t, source, "lib_test.go", test)
	if got, want := structNames(t, Config{Dir: dir}), []string{"Event", "Peer", "Props"}; !slices.Equal(got, want) {
		t.Errorf("marked = %q, want %q", got, want)
	}
	if got, want := structNames(t, Config{Dir: dir, Types: []string{"Other", "hidden"}}), []string{"Other", "hidden"}; !slices.Equal(got, want) {
		t.Errorf("explicit = %q, want %q", got, want)
	}
	unmarked := writePackage(t, strings.ReplaceAll(source, "//gofastr:extgen", "//"))
	if got, want := structNames(t, Config{Dir: unmarked}), []string{"Event", "Other", "Peer", "Props"}; !slices.Equal(got, want) {
		t.Errorf("exported = %q, want %q", got, want)
	}
	files, err := Generate(Config{Dir: dir, Languages: []Language{Java}})
	mustErr(t, err)
	if files[0].Name != "BleScanWire.java" || !strings.Contains(string(files[0].Content), "package dev.gofastr.nativeui;") {
		t.Fatalf("default namespace or Java package: %s\n%s", files[0].Name, files[0].Content)
	}
	files, err = Generate(Config{Dir: dir, Namespace: "PeerTypes", JavaPackage: "com.example.peers"})
	mustErr(t, err)
	if files[0].Name != "PeerTypes.java" || files[1].Name != "PeerTypes.swift" || !strings.Contains(string(files[0].Content), "package com.example.peers;") {
		t.Fatalf("explicit namespace or Java package: %s %s", files[0].Name, files[1].Name)
	}
}

func TestGenerateRejectsUnsupportedTypes(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, body, want string
	}{
		{"channel", "Events chan int", "extgen: Root.Events: channels are not supported"},
		{"function", "Hook func()", "extgen: Root.Hook: functions are not supported"},
		{"any", "Value any", "extgen: Root.Value: any is not supported; use a named struct"},
		{"interface", "Value interface{}", "extgen: Root.Value: interface types are not supported; use a named struct"},
		{"array", "Values [4]int", "extgen: Root.Values: fixed-size arrays are not supported; use a slice"},
		{"uint16", "Count uint16", "extgen: Root.Count: type uint16 is not supported"},
		{"other package", "At time.Time", "extgen: Root.At: type time.Time from another package is not supported; declare the wire shape in this package"},
		{"integer keys", "Values map[int]string", "extgen: Root.Values: map keys must be strings"},
		{"embedded", "Inner", "extgen: Root: embedded field Inner is not supported; give it a field name"},
		{"anonymous", "Inner struct{ A int }", "extgen: Root.Inner: anonymous structs are not supported; declare a named struct"},
		{"string option", "Count int `json:\"count,string\"`", "extgen: Root.Count: the json \",string\" option is not supported"},
		{"duplicate key", "A int `json:\"x\"`\n\tB int `json:\"x\"`", "extgen: Root.B: json key \"x\" is used twice"},
		{"property clash", "ID int `json:\"a\"`\n\tId int `json:\"b\"`", "extgen: Root: fields ID and Id both map to property id"},
		{"recursive pointer", "Next *Root", "extgen: Root contains itself through Root -> Root; use a slice for recursive data"},
		{"generic", "Box Box[int]", "extgen: Root.Box: generic types are not supported"},
		{"reserved name", "Value Data", "extgen: Data: the name clashes with a Swift or Java built-in type; rename the Go type"},
		{"unsupported named", "Kind Kind", "extgen: Root.Kind (Kind): type uint8 is not supported"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := "package lib\n\nimport \"time\"\n\nvar _ time.Time\n\ntype Inner struct{ A int }\n\ntype Box[T any] struct{ Value T }\n\ntype Data struct{ A int }\n\ntype Kind uint8\n\ntype Root struct {\n\t" + test.body + "\n}\n"
			_, err := Generate(Config{Dir: writePackage(t, source), Types: []string{"Root"}})
			if err == nil || !strings.HasPrefix(err.Error(), test.want) {
				t.Fatalf("error = %v, want prefix %q", err, test.want)
			}
		})
	}
	if _, err := Generate(Config{Dir: writePackage(t, "package lib\n\ntype Node struct{ Children []Node }\n")}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		cfg  Config
		want string
	}{
		{Config{Types: []string{"Missing"}}, "extgen: package lib has no type Missing"},
		{Config{Types: []string{"Name"}}, "extgen: Name is not a struct type"},
		{Config{Namespace: "lower"}, "extgen: namespace \"lower\" must be an UpperCamelCase identifier"},
		{Config{Namespace: "Root"}, "extgen: namespace \"Root\" has the same name as a generated type"},
		{Config{JavaPackage: "Com.Example"}, "extgen: invalid Java package \"Com.Example\""},
		{Config{Languages: []Language{"rust"}}, "extgen: unknown language \"rust\""},
		{Config{Skeleton: true}, "extgen: adapter skeletons need gofastr-native.extension.json"},
	} {
		test.cfg.Dir = writePackage(t, "package lib\n\ntype Name string\n\ntype Root struct{ Name Name }\n")
		if _, err := Generate(test.cfg); err == nil || !strings.HasPrefix(err.Error(), test.want) {
			t.Errorf("%+v: error = %v, want prefix %q", test.cfg, err, test.want)
		}
	}
}

func TestLowerCamel(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"ID": "id", "TokenJSON": "tokenJSON", "HTTPStatus": "httpStatus", "AmountMinor": "amountMinor",
		"A": "a", "X1": "x1", "ID2": "id2", "Last4": "last4", "lower": "lower",
	} {
		if got := lowerCamel(name); got != want {
			t.Errorf("lowerCamel(%q) = %q, want %q", name, got, want)
		}
	}
}

type goRequest struct {
	Operation     string             `json:"operation"`
	Networks      []string           `json:"networks"`
	CountryCode   string             `json:"countryCode,omitempty"`
	AmountMinor   int64              `json:"amountMinor"`
	Retries       int32              `json:"retries"`
	Scale         float32            `json:"scale"`
	Ratio         float64            `json:"ratio,omitempty"`
	Count         int                `json:"count"`
	Enabled       bool               `json:"enabled"`
	Limit         *int               `json:"limit"`
	LineItems     []goLineItem       `json:"lineItems,omitempty"`
	Labels        map[string]string  `json:"labels"`
	Groups        map[string][]int64 `json:"groups,omitempty"`
	Matrix        [][]float64        `json:"matrix"`
	Maybe         []*goLineItem      `json:"maybe"`
	Tags          []string           `json:"tags"`
	Default       string             `json:"default"`
	Class         bool               `json:"class,omitempty"`
	ID            string             `json:"id"`
	TokenJSON     string             `json:"tokenJSON"`
	HTTPStatus    int                `json:"status"`
	NoTag         string
	TimeoutMillis int             `json:"timeoutMillis,omitzero"`
	Mode          string          `json:"mode"`
	Fallback      *string         `json:"fallback,omitempty"`
	Priority      int             `json:"priority"`
	Blob          []byte          `json:"blob"`
	Thumbnail     []byte          `json:"thumbnail,omitempty"`
	Size          uint64          `json:"size"`
	Small         uint32          `json:"small"`
	Plain         uint            `json:"plain"`
	Extra         json.RawMessage `json:"extra"`
	Note          json.RawMessage `json:"note,omitempty"`
}

type goLineItem struct {
	Label       string `json:"label"`
	AmountMinor int64  `json:"amountMinor"`
}

type goResult struct {
	Operation string `json:"operation"`
	Ready     *bool  `json:"ready,omitempty"`
	Payment   *struct {
		Provider string `json:"provider"`
		Last4    string `json:"last4,omitempty"`
	} `json:"payment,omitempty"`
}

func roundTripInputs(t *testing.T) (string, string) {
	t.Helper()
	request, err := json.Marshal(goRequest{
		Operation: "pay", AmountMinor: 1250, Retries: 3, Scale: 0.25, Count: 7, Enabled: true,
		LineItems: []goLineItem{{Label: "Tea", AmountMinor: 450}},
		Labels:    map[string]string{"b": "2", "a": "1"},
		Groups:    map[string][]int64{"odd": {1, 3}},
		Matrix:    [][]float64{{1.5, 2}, {}},
		Maybe:     []*goLineItem{nil, {Label: "Cake", AmountMinor: 800}},
		Default:   "d", ID: "x1", TokenJSON: "{}", HTTPStatus: 200, NoTag: "n",
		Mode: "safe", Priority: 1, Blob: []byte("hi\x00\xff"), Size: 1<<53 + 1, Small: 4294967295, Plain: 7,
		Extra: json.RawMessage(`{"nested":[1,2.5,"x",null,true,{"k":-9007199254740993}]}`),
	})
	mustErr(t, err)
	ready := true
	result, err := json.Marshal(goResult{Operation: "pay", Ready: &ready, Payment: &struct {
		Provider string `json:"provider"`
		Last4    string `json:"last4,omitempty"`
	}{Provider: "card"}})
	mustErr(t, err)
	return string(request), string(result)
}

const (
	wantRequest = `{"NoTag":"n","amountMinor":1250,"blob":"aGkA/w==","count":7,"default":"d","enabled":true,"extra":{"nested":[1,2.5,"x",null,true,{"k":-9007199254740993}]},"groups":{"odd":[1,3]},"id":"x1","labels":{"a":"1","b":"2"},"lineItems":[{"amountMinor":450,"label":"Tea"}],"matrix":[[1.5,2],[]],"maybe":[null,{"amountMinor":800,"label":"Cake"}],"mode":"safe","networks":[],"operation":"pay","plain":7,"priority":1,"retries":3,"scale":0.25,"size":9007199254740993,"small":4294967295,"status":200,"tags":[],"tokenJSON":"{}"}`
	wantResult  = `{"operation":"pay","payment":{"provider":"card"},"ready":true}`
)

func checkRoundTrip(t *testing.T, language, output, want string, target any) {
	t.Helper()
	var got, expected any
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("%s output is not JSON: %v\n%s", language, err, output)
	}
	mustErr(t, json.Unmarshal([]byte(want), &expected))
	mustErrLogIf(t, !reflect.DeepEqual(got, expected), "%s round trip:\n got %s\nwant %s", language, output, want)
	decoder := json.NewDecoder(strings.NewReader(output))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		t.Errorf("Go cannot decode %s output: %v", language, err)
	}
}

func writeFiles(t *testing.T, dir string, files []File) []string {
	t.Helper()
	var paths []string
	for _, file := range files {
		path := filepath.Join(dir, file.Name)
		mustErr(t, os.WriteFile(path, file.Content, 0o644))
		paths = append(paths, path)
	}
	return paths
}

func TestGeneratedSwiftCompilesAndRoundTrips(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("NOT RUN: swiftc is not on PATH")
	}
	files := generateFixture(t)
	dir := t.TempDir()
	paths := slices.DeleteFunc(writeFiles(t, dir, files), func(path string) bool { return !strings.HasSuffix(path, ".swift") })
	parse := exec.Command(swiftc, append([]string{"-parse"}, paths...)...)
	if output, err := parse.CombinedOutput(); err != nil {
		t.Fatalf("swiftc -parse: %v\n%s", err, output)
	}
	if testing.Short() {
		t.Skip("NOT RUN: Swift round trip (-short)")
	}
	main := filepath.Join(dir, "main.swift")
	mustErr(t, os.WriteFile(main, []byte(`import Foundation

let request = try WireWire.decode(WireWire.Request.self, from: CommandLine.arguments[1])
let result = try WireWire.decode(WireWire.Result.self, from: CommandLine.arguments[2])
let again = try WireWire.decode(WireWire.Request.self, from: try WireWire.encode(request))
precondition(request == again)
var built = WireWire.Result(operation: "built")
built.ready = false
print(try WireWire.encode(request))
print(try WireWire.encode(result))
print(try WireWire.encode(built))
let unsigned = try WireWire.JSONValue(json: #"{"ids":[9223372036854775807,9223372036854775808,18446744073709551615]}"#)
print(try unsigned.json())
`), 0o644))
	binary := filepath.Join(dir, "roundtrip")
	compile := exec.Command(swiftc, "-o", binary, main, filepath.Join(dir, "WireWire.swift"))
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("swiftc: %v\n%s", err, output)
	}
	request, result := roundTripInputs(t)
	output, err := exec.Command(binary, request, result).Output()
	mustErrIf(t, err != nil, "Swift round trip: %v\n%s", err, output)
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	mustErrIf(t, len(lines) != 4, "Swift output:\n%s", output)
	checkRoundTrip(t, "Swift", lines[0], wantRequest, new(goRequest))
	checkRoundTrip(t, "Swift", lines[1], wantResult, new(goResult))
	checkRoundTrip(t, "Swift", lines[2], `{"operation":"built","ready":false}`, new(goResult))
	var raw struct {
		IDs []uint64 `json:"ids"`
	}
	wantIDs := []uint64{1<<63 - 1, 1 << 63, 1<<64 - 1}
	if err := json.Unmarshal([]byte(lines[3]), &raw); err != nil || !slices.Equal(raw.IDs, wantIDs) {
		t.Errorf("Swift raw unsigned values: got %s (%v), want %v", lines[3], err, wantIDs)
	}
}

func javaStubs(t *testing.T) []string {
	t.Helper()
	var stubs []string
	err := filepath.WalkDir(filepath.Join("testdata", "javastubs"), func(path string, entry os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".java") {
			stubs = append(stubs, path)
		}
		return err
	})
	mustErr(t, err)
	return stubs
}

func TestGeneratedJavaCompilesAndRoundTrips(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("NOT RUN: javac is not on PATH")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("NOT RUN: java is not on PATH")
	}
	files := generateFixture(t)
	dir := t.TempDir()
	paths := slices.DeleteFunc(writeFiles(t, dir, files), func(path string) bool { return !strings.HasSuffix(path, ".java") })
	main := filepath.Join(dir, "RoundTrip.java")
	mustErr(t, os.WriteFile(main, []byte(`import com.example.wire.WireWire;
import org.json.JSONObject;

public final class RoundTrip {
    public static void main(String[] args) throws Exception {
        WireWire.Request request = WireWire.Request.fromJSON(new JSONObject(args[0]));
        if (request.limit != null || request.countryCode != null || request.networks.size() != 0) throw new AssertionError("optionals");
        System.out.println(request.toJSON());
        System.out.println(WireWire.Result.fromJSON(new JSONObject(args[1])).toJSON());
        WireWire.Result built = new WireWire.Result();
        built.operation = "built";
        built.ready = false;
        System.out.println(built.toJSON());
        try {
            WireWire.LineItem.fromJSON(new JSONObject("{\"label\":\"x\"}"));
            throw new AssertionError("missing required field accepted");
        } catch (org.json.JSONException expected) {
        }
        try {
            WireWire.LineItem.fromJSON(new JSONObject("{\"label\":\"x\",\"amountMinor\":1.5}"));
            throw new AssertionError("fractional integer accepted");
        } catch (org.json.JSONException expected) {
        }
    }
}
`), 0o644))
	classes := filepath.Join(dir, "classes")
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Werror", "-d", classes}, javaStubs(t)...)
	args = append(append(args, paths...), main)
	args = slices.DeleteFunc(args, func(arg string) bool { return strings.HasSuffix(arg, "WireFactory.java") })
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, output)
	}
	skeleton := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes, "-classpath", classes}, filepath.Join(dir, "WireFactory.java"))
	if output, err := exec.Command(javac, skeleton...).CombinedOutput(); err != nil {
		t.Fatalf("javac skeleton: %v\n%s", err, output)
	}
	request, result := roundTripInputs(t)
	cmd := exec.Command(java, "-cp", classes, "RoundTrip", request, result)
	output, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if exitErr, ok := err.(*exec.ExitError); ok {
			stderr = exitErr.Stderr
		}
		t.Fatalf("Java round trip: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	mustErrIf(t, len(lines) != 3, "Java output:\n%s", output)
	checkRoundTrip(t, "Java", lines[0], wantRequest, new(goRequest))
	checkRoundTrip(t, "Java", lines[1], wantResult, new(goResult))
	checkRoundTrip(t, "Java", lines[2], `{"operation":"built","ready":false}`, new(goResult))
}

func TestComponentSkeletonsCompile(t *testing.T) {
	t.Parallel()
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift"]},"android":{"factory":"BadgeFactory","sources":["BadgeFactory.java"]}}`
	dir := writePackage(t, "package badge\n\ntype Props struct {\n\tTitle string `json:\"title\"`\n}\n", "gofastr-native.extension.json", manifest)
	files, err := Generate(Config{Dir: dir, Skeleton: true})
	mustErr(t, err)
	swift := string(fileNamed(t, files, "BadgeFactory.swift").Content)
	java := string(fileNamed(t, files, "BadgeFactory.java").Content)
	for _, want := range []string{"enum BadgeFactory: MobileComponentExtensionFactory {", "try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: BadgeWire.Props, context) in", "struct BadgeFactoryView: View {"} {
		mustErrLogIf(t, !strings.Contains(swift, want), "Swift skeleton missing %q", want)
	}
	for _, want := range []string{"package dev.gofastr.nativeui;", "public final class BadgeFactory implements Extensions.ComponentFactory {", "BadgeWire.Props props = BadgeWire.Props.fromJSON(next);"} {
		mustErrLogIf(t, !strings.Contains(java, want), "Java skeleton missing %q", want)
	}
	out := t.TempDir()
	paths := writeFiles(t, out, files)
	if javac, err := exec.LookPath("javac"); err == nil {
		args := append(append([]string{"--release", "11", "-encoding", "UTF-8", "-d", filepath.Join(out, "classes")}, javaStubs(t)...), filepath.Join(out, "BadgeWire.java"), filepath.Join(out, "BadgeFactory.java"))
		if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
			t.Fatalf("javac: %v\n%s", err, output)
		}
	} else {
		t.Log("NOT RUN: Java skeleton compile (javac is not on PATH)")
	}
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Log("NOT RUN: Swift skeleton parse (swiftc is not on PATH)")
		return
	}
	var swiftPaths []string
	for _, path := range paths {
		if strings.HasSuffix(path, ".swift") {
			swiftPaths = append(swiftPaths, path)
		}
	}
	if output, err := exec.Command(swiftc, append([]string{"-parse"}, swiftPaths...)...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc -parse: %v\n%s", err, output)
	}
	fileManifest := strings.ReplaceAll(manifest, `"kind":"component"`, `"kind":"file"`)
	fileDir := writePackage(t, "package badge\n\ntype Props struct{ Title string }\n", "gofastr-native.extension.json", fileManifest)
	if _, err := Generate(Config{Dir: fileDir, Skeleton: true}); err == nil || !strings.Contains(err.Error(), "skeletons support service and component extensions, not file") {
		t.Fatalf("file skeleton error = %v", err)
	}
}

func rendererSwift(t *testing.T) []string {
	t.Helper()
	sources, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	mustErrIf(t, err != nil || len(sources) == 0, "renderer sources: %v", err)
	return sources
}

func TestSkeletonsTypeCheckAgainstUIKitRenderer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("NOT RUN: skeleton type check against the UIKit renderer (-short)")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("NOT RUN: skeleton type check (xcrun is not on PATH)")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skip("NOT RUN: skeleton type check (no iOS simulator SDK)")
	}
	dir := t.TempDir()
	var sources []string
	for _, path := range writeFiles(t, dir, generateFixture(t)) {
		if strings.HasSuffix(path, ".swift") {
			sources = append(sources, path)
		}
	}
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift"]}}`
	badge, err := Generate(Config{Dir: writePackage(t, "package badge\n\ntype Props struct {\n\tTitle string `json:\"title\"`\n}\n", "gofastr-native.extension.json", manifest), Languages: []Language{Swift}, Skeleton: true})
	mustErr(t, err)
	sources = append(sources, writeFiles(t, dir, badge)...)
	args := append([]string{"--sdk", "iphonesimulator", "swiftc", "-typecheck", "-parse-as-library", "-module-name", "GofastrHost",
		"-sdk", strings.TrimSpace(string(sdk)), "-target", "arm64-apple-ios16.0-simulator"}, rendererSwift(t)...)
	if output, err := exec.Command("xcrun", append(args, sources...)...).CombinedOutput(); err != nil {
		t.Fatalf("skeleton type check: %v\n%s", err, output)
	}
}

func kotlinToolchain(t *testing.T) (kotlintoolchain.Toolchain, string) {
	t.Helper()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("NOT RUN: java is not on PATH")
	}
	dir, err := kotlintoolchain.Dir(os.Getenv)
	if err != nil {
		t.Skipf("NOT RUN: Kotlin toolchain cache: %v", err)
	}
	toolchain, missing, err := kotlintoolchain.Find(dir, kotlintoolchain.Lookup{Getenv: os.Getenv, LookPath: exec.LookPath, Java: java})
	if err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	if len(missing) > 0 {
		t.Skipf("NOT RUN: the pinned Kotlin %s toolchain is not in %s; run gofastr-native kotlin-toolchain", kotlintoolchain.Version, dir)
	}
	return toolchain, java
}

func compileKotlin(t *testing.T, toolchain kotlintoolchain.Toolchain, classes string, sources []string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("NOT RUN: javac is not on PATH")
	}
	args := toolchain.Args(classes, sources, kotlintoolchain.Options{Warnings: true})
	output, err := exec.Command(toolchain.Command[0], append(append([]string(nil), toolchain.Command[1:]...), args...)...).CombinedOutput()
	mustErrIf(t, err != nil, "kotlinc: %v\n%s", err, output)
	mustErrLogIf(t, strings.Contains(string(output), "warning:"), "kotlinc warnings:\n%s", output)
	var java []string
	for _, source := range sources {
		if strings.HasSuffix(source, ".java") {
			java = append(java, source)
		}
	}
	javaArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes, "-classpath", classes + string(os.PathListSeparator) + toolchain.Stdlib}, java...)
	if output, err := exec.Command(javac, javaArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, output)
	}
}

func TestGeneratedKotlinCompilesAndRoundTrips(t *testing.T) {
	t.Parallel()
	files, err := Generate(Config{Dir: "testdata/wire", Languages: []Language{Kotlin}, Skeleton: true})
	mustErr(t, err)
	mustErrIf(t, len(files) != 2 || files[0].Name != "WireFactory.kt" || files[1].Name != "WireWire.kt", "files = %+v", files)
	kotlin := string(files[1].Content)
	for _, want := range []string{
		"object WireWire {",
		"enum class Mode(val wireValue: String) {",
		"enum class Priority(val wireValue: Long) {",
		"data class Request(",
		"val countryCode: String? = null,",
		"val blob: ByteArray,",
		"val extra: Any,",
		"val `class`: Boolean? = null,",
		"blob.contentEquals(other.blob)",
	} {
		mustErrLogIf(t, !strings.Contains(kotlin, want), "Kotlin missing %q", want)
	}
	toolchain, java := kotlinToolchain(t)
	dir := t.TempDir()
	sources := writeFiles(t, dir, files)
	main := filepath.Join(dir, "RoundTrip.kt")
	mustErr(t, os.WriteFile(main, []byte(`import com.example.wire.WireWire
import org.json.JSONException
import org.json.JSONObject

fun rejects(what: String, json: String, decode: (JSONObject) -> Any) {
    try {
        decode(JSONObject(json))
    } catch (expected: JSONException) {
        return
    }
    throw AssertionError("$what accepted")
}

fun main(args: Array<String>) {
    val request = WireWire.Request.fromJSON(JSONObject(args[0]))
    check(request.limit == null && request.countryCode == null && request.networks.isEmpty()) { "optionals" }
    check(request.mode == WireWire.Mode.SAFE && request.priority == WireWire.Priority.HIGH) { "enums" }
    check(request.copy(blob = request.blob.copyOf()) == request) { "ByteArray equality" }
    check(request.copy(blob = byteArrayOf(1)) != request) { "ByteArray inequality" }
    println(request.toJSON())
    println(WireWire.Result.fromJSON(JSONObject(args[1])).toJSON())
    println(WireWire.Result(operation = "built", ready = false).toJSON())
    rejects("missing required field", "{\"label\":\"x\"}") { WireWire.LineItem.fromJSON(it) }
    rejects("fractional integer", "{\"label\":\"x\",\"amountMinor\":1.5}") { WireWire.LineItem.fromJSON(it) }
    val good = JSONObject(args[0])
    rejects("unknown enum value", good.put("mode", "slow").toString()) { WireWire.Request.fromJSON(it) }
    rejects("negative unsigned", JSONObject(args[0]).put("size", -1).toString()) { WireWire.Request.fromJSON(it) }
    rejects("uint32 overflow", JSONObject(args[0]).put("small", 4294967296L).toString()) { WireWire.Request.fromJSON(it) }
    rejects("invalid base64", JSONObject(args[0]).put("blob", "a*").toString()) { WireWire.Request.fromJSON(it) }
}
`), 0o644))
	classes := filepath.Join(dir, "classes")
	compileKotlin(t, toolchain, classes, append(append(sources, main), javaStubs(t)...))
	request, result := roundTripInputs(t)
	output, err := exec.Command(java, "-cp", classes+string(os.PathListSeparator)+toolchain.Stdlib, "RoundTripKt", request, result).Output()
	if err != nil {
		var stderr []byte
		if exitErr, ok := err.(*exec.ExitError); ok {
			stderr = exitErr.Stderr
		}
		t.Fatalf("Kotlin round trip: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	mustErrIf(t, len(lines) != 3, "Kotlin output:\n%s", output)
	checkRoundTrip(t, "Kotlin", lines[0], wantRequest, new(goRequest))
	checkRoundTrip(t, "Kotlin", lines[1], wantResult, new(goResult))
	checkRoundTrip(t, "Kotlin", lines[2], `{"operation":"built","ready":false}`, new(goResult))
}

func TestKotlinComponentSkeletonCompiles(t *testing.T) {
	t.Parallel()
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift"]},"android":{"factory":"BadgeFactory","sources":["BadgeFactory.kt","BadgeWire.kt"]}}`
	dir := writePackage(t, "package badge\n\ntype Props struct {\n\tTitle string `json:\"title\"`\n}\n", "gofastr-native.extension.json", manifest)
	files, err := Generate(Config{Dir: dir, Skeleton: true})
	mustErr(t, err)
	var names []string
	for _, file := range files {
		names = append(names, file.Name)
	}
	if want := "BadgeFactory.kt BadgeFactory.swift BadgeWire.kt BadgeWire.swift"; strings.Join(names, " ") != want {
		t.Fatalf("files = %s, want %s", strings.Join(names, " "), want)
	}
	skeleton := string(fileNamed(t, files, "BadgeFactory.kt").Content)
	for _, want := range []string{"package dev.gofastr.nativeui", "class BadgeFactory : Extensions.ComponentFactory {", "val props = BadgeWire.Props.fromJSON(payload)"} {
		mustErrLogIf(t, !strings.Contains(skeleton, want), "Kotlin skeleton missing %q", want)
	}
	toolchain, _ := kotlinToolchain(t)
	out := t.TempDir()
	var sources []string
	for _, path := range writeFiles(t, out, files) {
		if strings.HasSuffix(path, ".kt") {
			sources = append(sources, path)
		}
	}
	classes := filepath.Join(out, "classes")
	args := toolchain.Args(classes, append(sources, javaStubs(t)...), kotlintoolchain.Options{})
	if output, err := exec.Command(toolchain.Command[0], append(append([]string(nil), toolchain.Command[1:]...), args...)...).CombinedOutput(); err != nil {
		t.Fatalf("kotlinc: %v\n%s", err, output)
	}
}
