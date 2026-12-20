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
		`if(settledAccepted!=null){if(composerSettledAccepted(settled))settledAccepted.run();else if(rejected!=null)rejected.run();}`,
		`if(settledAccepted!=null && composerSettledAccepted(settled))settledAccepted.run();`,
		`composerInput.setContentDescription(composerInputDescription(composer));`,
		`if (composerEditorActionSubmits(actionId, android.view.inputmethod.EditorInfo.IME_ACTION_SEND,`,
		`composerInput.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(composerMaxLength(composer))});`,
		`static boolean composerIsMultiline(JSONObject composer)`,
		`static boolean composerUsesCardLayout(JSONObject composer)`,
		`static boolean composerActionCanRun(JSONObject composer, JSONObject action, boolean canAct, boolean sending)`,
		`static int composerPinnedScrollY(int contentBottom, int scrollHeight, int paddingBottom)`,
		`static boolean composerShouldPinOnViewportShrink(`,
		`InputType.TYPE_TEXT_FLAG_MULTI_LINE`,
		`EditorInfo.IME_ACTION_NONE`,
		`"native.composer.action." + id`,
		`observeComposerScrollLayout();`,
		`viewTree.primaryVerticalScrollView()`,
	} {
		if !strings.Contains(text, token) {
			t.Errorf("GofastrActivity.java lost composer contract token: %s", token)
		}
	}
	// The admission callback runs before complete reports a handler
	// validation error, so the text may only be cleared by the settled one.
	submit := javaSectionBetween(t, text, "        void submitComposer() {", "        void syncComposerBar(")
	clear := strings.Index(submit, `composerInput.setText("")`)
	settled := strings.Index(submit, "null, null,")
	admission := strings.Index(submit, "composerActionValues(composer, raw),\n                    null,")
	if clear < 0 || settled < 0 || admission < 0 || clear < settled {
		t.Errorf("submitComposer must clear the input only in mutate's settledAccepted callback:\n%s", submit)
	}
	if strings.Contains(text, "fullScroll(View.FOCUS_DOWN)") {
		t.Errorf("GofastrActivity.java must not call fullScroll(View.FOCUS_DOWN), which steals focus from composerInput")
	}
	syncBar := javaSectionBetween(t, text, "        void syncComposerBar(", "        void reconcileComponents()")
	if strings.Contains(syncBar, "composerInput.setOnFocusChangeListener(") {
		t.Errorf("syncComposerBar must not register a focus-change scroll listener that jumps a scrolled-up reader")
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
				composer.MaxLength = 40
			case "disabled":
				composer.Disabled = true
			case "multiline":
				composer.Multiline = true
				composer.LeadingActions = []nativeui.ComposerAction{
					{ID: "attach", Label: "Attach", Icon: nativeui.IconFile},
					{ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true},
				}
				composer.TrailingActions = []nativeui.ComposerAction{
					{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio},
				}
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
			"attach": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"locked": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"voice":  func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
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

	// Real runtime replies: a handler validation failure answers both the
	// action and complete commands with a response and an error.
	runtimeApp, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Chat", Text: "Welcome", Composer: &nativeui.Composer{Action: "send"}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				if req.Values["body"] == "reject" {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Rejected."}
				}
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(runtimeApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hello := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}}})
	opened := runtime.Handle(ctx, nativeui.Command{Version: 1, Connection: hello.Connection, Kind: "open", Route: "/chat"})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}
	replies := map[string]string{}
	for _, body := range []string{"reject", "accept"} {
		for _, kind := range []string{"action", "complete"} {
			reply := runtime.Handle(ctx, nativeui.Command{Version: 1, Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision,
				Kind: kind, RequestID: "req-" + body, Action: "send", Values: map[string]string{"body": body}})
			raw, err := json.Marshal(reply)
			if err != nil {
				t.Fatal(err)
			}
			replies[body+"-"+kind] = strconv.Quote(string(raw))
		}
	}
	if !strings.Contains(replies["reject-complete"], `\"response\"`) || !strings.Contains(replies["reject-complete"], `\"error\"`) {
		t.Fatalf("the rejected complete reply must carry both response and error: %s", replies["reject-complete"])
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
        JSONObject multi = new JSONObject(` + renderComposer("multiline") + `);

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

        check(!composerSettledAccepted(new JSONObject(` + replies["reject-action"] + `)), "a rejected action reply must not clear the text");
        check(!composerSettledAccepted(new JSONObject(` + replies["reject-complete"] + `)), "a rejected complete reply must not clear the text");
        check(composerSettledAccepted(new JSONObject(` + replies["accept-complete"] + `)), "an accepted complete reply clears the text");
        check(!composerSettledAccepted(null), "a missing reply must not clear the text");

        check(composerMaxLength(def) == 2000, "default maxLength: " + composerMaxLength(def));
        check(composerMaxLength(custom) == 40, "custom maxLength: " + composerMaxLength(custom));
        check(composerMaxLength(legacy) == 2000, "omitted maxLength falls back to 2000");
        check(composerMaxLength(new JSONObject("{\"maxLength\":99999}")) == 8192, "maxLength is capped at 8192");

        check("Message #general".equals(composerInputDescription(def)), "TalkBack label uses the placeholder");
        check("Message".equals(composerInputDescription(legacy)), "TalkBack label falls back to Message");

        check(composerEditorActionSubmits(4, 4, false), "the keyboard Send action submits");
        check(!composerEditorActionSubmits(6, 4, false), "other editor actions do not submit");
        check(composerEditorActionSubmits(0, 4, true), "a hardware Enter key press submits");

        check(!composerIsMultiline(def) && !composerUsesCardLayout(def), "single-line composer keeps classic layout");
        check(composerIsMultiline(multi) && composerUsesCardLayout(multi), "multiline composer uses card layout");
        check(!composerEditorActionSubmits(4, 4, false, true), "multiline composer never submits on IME action");
        check(!composerEditorActionSubmits(0, 4, true, true), "multiline composer Enter inserts newline instead of sending");
        Map<String, String> multiValues = composerActionValues(multi, "  Line 1\nLine 2  ");
        check("Line 1\nLine 2".equals(multiValues.get("body")), "multiline payload preserves internal newline: " + multiValues);
        check(!composerCanSubmit(multi, " \n\t\n ", true, false), "whitespace/newline-only multiline text must not submit");

        JSONObject attach = multi.optJSONArray("leadingActions").optJSONObject(0);
        JSONObject locked = multi.optJSONArray("leadingActions").optJSONObject(1);
        JSONObject voice = multi.optJSONArray("trailingActions").optJSONObject(0);
        check("paperclip".equals(composerAccessoryIconName(attach.optString("icon", ""))), "file maps to paperclip");
        check("mic".equals(composerAccessoryIconName(voice.optString("icon", ""))), "audio maps to mic");
        check(composerActionCanRun(multi, attach, true, false), "enabled leading action can run");
        check(composerActionCanRun(multi, voice, true, false), "enabled trailing action can run");
        check(!composerActionCanRun(multi, locked, true, false), "disabled accessory action must not run");
        check(!composerActionCanRun(multi, attach, false, false), "blocked frame must not run accessory action");
        check(!composerActionCanRun(multi, attach, true, true), "in-flight send must not run accessory action");
        check(!composerActionCanRun(disabled, attach, true, false), "disabled composer must not run accessory action");

        check(composerPinnedScrollY(1200, 500, 16) == 716, "pinned scroll Y math");
        check(composerPinnedScrollY(200, 500, 0) == 0, "short content clamps scroll Y to 0");
        check(composerShouldPinOnViewportShrink(legacy, 1200, 600, 320, 0, 560, 64), "near-bottom viewport shrink pins even with autoScroll=false");
        check(!composerShouldPinOnViewportShrink(legacy, 1200, 600, 320, 0, 100, 64), "scrolled-up viewport shrink does not jump when autoScroll=false");
        check(!composerShouldPinOnViewportShrink(multi, 1200, 600, 320, 0, 100, 64), "scrolled-up viewport shrink does not jump even when autoScroll=true");
        check(composerShouldPinOnViewportShrink(multi, 1200, 600, 320, 0, 560, 64), "near-bottom viewport shrink pins when autoScroll=true");
        check(!composerShouldPinOnViewportShrink(multi, 1200, 320, 600, 0, 560, 64), "viewport growth does not trigger shrink pin");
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
