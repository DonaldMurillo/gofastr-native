package extgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
)

// kotlinToolchain returns a Kotlin compiler with every file it needs, or
// skips: tests never download it.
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

// compileKotlin compiles the Kotlin and Java sources into classes the way
// an app build does: kotlinc first, reading the Java, then javac with the
// Kotlin classes on its classpath.
func compileKotlin(t *testing.T, toolchain kotlintoolchain.Toolchain, classes string, sources []string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("NOT RUN: javac is not on PATH")
	}
	args := toolchain.Args(classes, sources, kotlintoolchain.Options{Warnings: true})
	output, err := exec.Command(toolchain.Command[0], append(append([]string(nil), toolchain.Command[1:]...), args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("kotlinc: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "warning:") {
		t.Errorf("kotlinc warnings:\n%s", output)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "WireFactory.kt" || files[1].Name != "WireWire.kt" {
		t.Fatalf("files = %+v", files)
	}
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
		if !strings.Contains(kotlin, want) {
			t.Errorf("Kotlin missing %q", want)
		}
	}
	toolchain, java := kotlinToolchain(t)
	dir := t.TempDir()
	sources := writeFiles(t, dir, files)
	main := filepath.Join(dir, "RoundTrip.kt")
	if err := os.WriteFile(main, []byte(`import com.example.wire.WireWire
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
`), 0o644); err != nil {
		t.Fatal(err)
	}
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
	if len(lines) != 3 {
		t.Fatalf("Kotlin output:\n%s", output)
	}
	checkRoundTrip(t, "Kotlin", lines[0], wantRequest, new(goRequest))
	checkRoundTrip(t, "Kotlin", lines[1], wantResult, new(goResult))
	checkRoundTrip(t, "Kotlin", lines[2], `{"operation":"built","ready":false}`, new(goResult))
}

func TestKotlinComponentSkeletonCompiles(t *testing.T) {
	t.Parallel()
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift"]},"android":{"factory":"BadgeFactory","sources":["BadgeFactory.kt","BadgeWire.kt"]}}`
	dir := writePackage(t, "package badge\n\ntype Props struct {\n\tTitle string `json:\"title\"`\n}\n", "gofastr-native.extension.json", manifest)
	files, err := Generate(Config{Dir: dir, Skeleton: true})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		names = append(names, file.Name)
	}
	// Kotlin sources in the manifest make Kotlin the default Android language.
	if want := "BadgeFactory.kt BadgeFactory.swift BadgeWire.kt BadgeWire.swift"; strings.Join(names, " ") != want {
		t.Fatalf("files = %s, want %s", strings.Join(names, " "), want)
	}
	skeleton := string(fileNamed(t, files, "BadgeFactory.kt").Content)
	for _, want := range []string{"package dev.gofastr.nativeui", "class BadgeFactory : Extensions.ComponentFactory {", "val props = BadgeWire.Props.fromJSON(payload)"} {
		if !strings.Contains(skeleton, want) {
			t.Errorf("Kotlin skeleton missing %q", want)
		}
	}
	toolchain, _ := kotlinToolchain(t)
	out := t.TempDir()
	var sources []string
	for _, path := range writeFiles(t, out, files) {
		if strings.HasSuffix(path, ".kt") {
			sources = append(sources, path)
		}
	}
	// Skeletons may warn about unused values; compile without -Werror.
	classes := filepath.Join(out, "classes")
	args := toolchain.Args(classes, append(sources, javaStubs(t)...), kotlintoolchain.Options{})
	if output, err := exec.Command(toolchain.Command[0], append(append([]string(nil), toolchain.Command[1:]...), args...)...).CombinedOutput(); err != nil {
		t.Fatalf("kotlinc: %v\n%s", err, output)
	}
}
