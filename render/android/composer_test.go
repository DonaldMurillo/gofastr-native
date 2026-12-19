package android_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidComposerContracts verifies that GofastrActivity.java renders,
// updates, submits, and disposes Screen.Composer bars without tearing down
// live input state or bypassing Go action dispatch.
func TestAndroidComposerContracts(t *testing.T) {
	t.Parallel()
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, token := range []string{
		`static String composerValueKey(JSONObject composer)`,
		`static String composerSendLabel(JSONObject composer)`,
		`static boolean composerCanSubmit(JSONObject composer, String raw, boolean canAct, boolean sending)`,
		`static Map<String, String> composerActionValues(JSONObject composer, String raw)`,
		`static boolean composerIsNearBottom(int contentBottom, int scrollHeight, int paddingBottom, int scrollY, int thresholdPx)`,
		`static boolean composerShouldAutoScrollOnRefresh(JSONObject composer, boolean didInitialAutoScroll, boolean pendingSendScroll, boolean nearBottom)`,
		`if (composerHost != null) return composerHost;`,
		`if (current != null && current.composerBar != null) current.composerBar.setVisibility(View.GONE);`,
		`f.updateComposerSendState();`,
		`syncComposerBar(screen.optJSONObject("composer"));`,
		`identify(composerInput, "native.composer.input");`,
		`composerSend = button(composerSendLabel(composer), "native.composer.send", v -> submitComposer());`,
		`EditorInfo.IME_ACTION_SEND`,
		`composerActionValues(composer, raw)`,
		`if (composerInput != null) composerInput.setText("");`,
		`scrollContentToBottom()`,
		`consumeInitialComposerAutoScroll()`,
		`shouldAutoScrollOnRefresh(screen.optJSONObject("composer"))`,
	} {
		if !strings.Contains(text, token) {
			t.Errorf("GofastrActivity.java lost composer contract token: %s", token)
		}
	}
	if strings.Contains(text, "fullScroll(View.FOCUS_DOWN)") {
		t.Errorf("GofastrActivity.java must not call fullScroll(View.FOCUS_DOWN), which steals focus from composerInput")
	}
}

// TestAndroidComposerHelpersJVM runs GofastrActivity.java's static composer
// helpers on a JVM against Go-rendered Screen JSON payloads.
func TestAndroidComposerHelpersJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	helpers := javaSectionBetween(t, string(source), "    static String composerValueKey(", "\n    final class Frame {")

	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			mode := req.Values["mode"]
			composer := &nativeui.Composer{
				Action:      "send",
				Placeholder: "Message #general",
				AutoScroll:  true,
			}
			switch mode {
			case "custom":
				composer.ValueKey = "message"
				composer.SendLabel = "Post"
			case "disabled":
				composer.Disabled = true
			}
			return nativeui.Screen{
				Title:    "Chat",
				Text:     "Welcome",
				Composer: composer,
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Sent"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	renderComposer := func(mode string) string {
		values := map[string]string{}
		if mode != "" {
			values["mode"] = mode
		}
		screen, err := app.Render(context.Background(), "/chat", values)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(screen.Composer)
		if err != nil {
			t.Fatal(err)
		}
		return strconv.Quote(string(raw))
	}

	dir := t.TempDir()
	fixture := `import java.util.*;

public class ComposerHelpersFixture {
` + viewFixtureJSONStubs + `
` + helpers + `
    static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        JSONObject def = new JSONObject(` + renderComposer("") + `);
        JSONObject custom = new JSONObject(` + renderComposer("custom") + `);
        JSONObject disabled = new JSONObject(` + renderComposer("disabled") + `);

        check("body".equals(composerValueKey(def)), "default valueKey: " + composerValueKey(def));
        check("Send".equals(composerSendLabel(def)), "default sendLabel: " + composerSendLabel(def));
        check("message".equals(composerValueKey(custom)), "custom valueKey: " + composerValueKey(custom));
        check("Post".equals(composerSendLabel(custom)), "custom sendLabel: " + composerSendLabel(custom));

        check(composerCanSubmit(def, "  Hello Android  ", true, false), "valid text should submit");
        check(!composerCanSubmit(def, "   ", true, false), "whitespace-only text must not submit");
        check(!composerCanSubmit(def, "Hello", false, false), "blocked frame must not submit");
        check(!composerCanSubmit(def, "Hello", true, true), "in-flight send must not double-submit");
        check(!composerCanSubmit(disabled, "Hello", true, false), "disabled composer must not submit");
        check(!composerCanSubmit(null, "Hello", true, false), "null composer must not submit");

        Map<String, String> defValues = composerActionValues(def, "  Hello Android  ");
        check(defValues.size() == 1 && "Hello Android".equals(defValues.get("body")), "default payload: " + defValues);
        Map<String, String> customValues = composerActionValues(custom, "  Ship it\n");
        check(customValues.size() == 1 && "Ship it".equals(customValues.get("message")), "custom payload: " + customValues);

        JSONObject legacy = new JSONObject("{\"action\":\"send\"}");
        check("body".equals(composerValueKey(legacy)), "omitted valueKey falls back to body");
        check("Send".equals(composerSendLabel(legacy)), "omitted sendLabel falls back to Send");

        check(composerIsNearBottom(1200, 600, 0, 560, 80), "within 80px of bottom is near bottom");
        check(!composerIsNearBottom(1200, 600, 0, 200, 80), "scrolled up far from bottom is not near bottom");
        check(composerShouldAutoScrollOnRefresh(def, false, false, false), "initial autoScroll triggers");
        check(composerShouldAutoScrollOnRefresh(def, true, true, false), "post-send autoScroll triggers even when scrolled up");
        check(composerShouldAutoScrollOnRefresh(def, true, false, true), "near-bottom refresh triggers autoScroll");
        check(!composerShouldAutoScrollOnRefresh(def, true, false, false), "scrolled-up refresh does not fight user scroll");
        check(!composerShouldAutoScrollOnRefresh(legacy, false, true, true), "autoScroll=false never auto-scrolls");
        System.out.println("PASS");
    }
}
`
	file := writeJavaFile(t, dir, "ComposerHelpersFixture.java", fixture)
	out, err := exec.Command(javac, file).CombinedOutput()
	if err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	out, err = exec.Command(java, "-cp", filepath.Dir(file), "ComposerHelpersFixture").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "PASS" {
		t.Fatalf("ComposerHelpersFixture failed: %v\n%s", err, out)
	}
}
