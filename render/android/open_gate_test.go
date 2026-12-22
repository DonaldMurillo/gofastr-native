package android_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidOpenGateJVM covers a tap, a tab change and Back made while a live
// refresh or another open is on its way.
func TestAndroidOpenGateJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	source, err := renderandroid.Sources.ReadFile("OpenGate.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{
		"int id=opens.begin(reuse!=null);",
		"if(generation!=privacyGeneration || !opens.end(id)){",
		"if(current!=null && current!=frame) cancelRefresh();",
		`open(tab.optString("route"),new LinkedHashMap<>(),"push",null,id);`,
		"else if(!target.isEmpty()) activeTab=target;",
		"if(opens.cancelAsked()) { navigationPending=false;",
	} {
		if !strings.Contains(string(activity), token) {
			t.Errorf("GofastrActivity.java lost its open wiring: %s", token)
		}
	}
	dir := t.TempDir()
	files := []string{
		writeJavaFile(t, dir, "dev/gofastr/nativeui/OpenGate.java", string(source)),
		writeJavaFile(t, dir, "dev/gofastr/nativeui/OpenGateCheck.java", `package dev.gofastr.nativeui;
public final class OpenGateCheck {
    static void check(boolean ok, String message) { if (!ok) throw new AssertionError(message); }
    public static void main(String[] args) {
        OpenGate gate = new OpenGate();
        int refresh = gate.begin(true);
        check(refresh != 0 && gate.pending(), "a refresh starts");
        int tap = gate.begin(false);
        check(tap != 0, "a tap during a refresh is not ignored");
        check(!gate.end(refresh), "the replaced refresh changes nothing");
        check(gate.begin(false) == 0, "a second tap waits for the first");
        check(gate.begin(true) == 0, "a refresh waits for the tap");
        check(gate.end(tap) && !gate.pending(), "the tap opens its screen");

        refresh = gate.begin(true);
        gate.cancelRefresh();
        check(!gate.end(refresh), "a refresh does not bring back a closed screen");
        int next = gate.begin(true);
        check(next != 0 && !gate.end(refresh) && gate.end(next), "the screen below refreshes");

        tap = gate.begin(false);
        gate.cancelRefresh();
        check(gate.pending(), "only a refresh is cancelled");
        gate.cancel();
        check(!gate.end(tap), "a tab change drops the open before it");

        tap = gate.begin(false);
        check(gate.cancelAsked() && !gate.end(tap), "choosing the visible tab stays there");
        check(!gate.cancelAsked(), "nothing is left to drop");
        refresh = gate.begin(true);
        check(!gate.cancelAsked() && gate.end(refresh), "choosing the visible tab keeps its refresh");
        System.out.println("open gate ok");
    }
}
`),
	}
	if out, err := exec.Command(javac, append([]string{"-d", filepath.Join(dir, "out")}, files...)...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	out, err := exec.Command(java, "-cp", filepath.Join(dir, "out"), "dev.gofastr.nativeui.OpenGateCheck").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "open gate ok") {
		t.Fatalf("java: %v\n%s", err, out)
	}
}
