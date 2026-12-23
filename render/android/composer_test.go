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
		`static Map<String, String> composerActionValues(JSONObject composer, String raw, String editID)`,
		`static boolean composerIsNearBottom(int contentBottom, int scrollHeight, int paddingBottom, int scrollY, int thresholdPx)`,
		`static boolean composerShouldAutoScrollOnRefresh(JSONObject composer, boolean didInitialAutoScroll, boolean pendingSendScroll, boolean nearBottom)`,
		`if (composerHost != null) return composerHost;`,
		`if (current != null && current.composerBar != null) current.composerBar.setVisibility(View.GONE);`,
		`f.updateComposerSendState();`,
		`syncComposerBar(screen.optJSONObject("composer"));`,
		`identify(composerInput, "native.composer.input");`,
		`composerSend = button(composerSendLabel(composer), "native.composer.send", v -> submitComposer());`,
		`EditorInfo.IME_ACTION_SEND`,
		`scrollContentToBottom()`,
		`consumeInitialComposerAutoScroll()`,
		`shouldAutoScrollOnRefresh(screen.optJSONObject("composer"))`,
		`if(settledAccepted!=null){if(composerSettledAccepted(settled))settledAccepted.run();else if(rejected!=null)rejected.run();}`,
		`if(settledAccepted!=null && composerSettledAccepted(settled))settledAccepted.run();`,
		`composerInput.setContentDescription(composerInputDescription(composer));`,
		`if (composerEditorActionSubmits(actionId, android.view.inputmethod.EditorInfo.IME_ACTION_SEND,`,
		`composerAllowsTextChange(composerSerializeEditable(dest), composerSerializeEditable(preview), maxLength)`,
		`android.text.InputFilter[] filters = composerInput.getFilters();`,
		`composerInput.setFilters(new android.text.InputFilter[0]);`,
		`composerInput.setFilters(filters);`,
		`static boolean composerIsMultiline(JSONObject composer)`,
		`static boolean composerUsesCardLayout(JSONObject composer)`,
		`static boolean composerActionCanRun(JSONObject composer, JSONObject action, boolean canAct, boolean sending)`,
		`static int composerPinnedScrollY(int contentBottom, int scrollHeight, int paddingBottom)`,
		`static boolean composerShouldPinOnViewportShrink(`,
		`static boolean composerHoldsBottom(long now, long settleUntil, int scrollY, int pinnedY, int slopPx)`,
		`watched.addOnLayoutChangeListener(composerSettleListener);`,
		`for (View watched : composerSettleViews) watched.removeOnLayoutChangeListener(composerSettleListener);`,
		`void dispose() { detachComposerScrollListener(); releaseComposerSettle(); `,
		`settleComposerScroll(target);`,
		`static boolean composerPrefersInnerScroll(int innerContent, int innerHeight, int outerContent, int outerHeight)`,
		`pinComposerScroll(activeComposerScrollView());`,
		`InputType.TYPE_TEXT_FLAG_MULTI_LINE`,
		`EditorInfo.IME_ACTION_NONE`,
		`"native.composer.action." + id`,
		`observeComposerScrollLayout();`,
		`viewTree.primaryVerticalScrollView()`,
		`identify(composerHeaderTree.view(), "native.composer.header");`,
		`identify(composerTriggerTray, "native.composer.trigger.popover");`,
		`identify(sheet, "native.composer.trigger.sheet");`,
		`identify(search, "native.composer.trigger.sheet.search");`,
		`"native.composer.trigger.item." + item.optString("id", "")`,
		`static ComposerTriggerMatch composerDetectTrigger(`,
		`static List<JSONObject> composerFilterTriggerItems(`,
		`static String composerSerializeTokenizedText(`,
		`ComposerTokenSpan`,
		`composerSerializeEditable(composerInput.getText())`,
	} {
		if !strings.Contains(text, token) {
			t.Errorf("GofastrActivity.java lost composer contract token: %s", token)
		}
	}
	// The admission callback runs before complete reports a handler
	// validation error, so the text may only be cleared by the settled one.
	submit := javaSectionBetween(t, text, "        void submitComposer() {", "        void syncComposerBar(")
	confirm := strings.Index(submit, "\n                        composerEdits.sent(sentEdit, composerField);")
	settled := strings.Index(submit, "null, null,")
	admission := strings.Index(submit, "composerActionValues(composer, raw, sentEdit),\n                    null,")
	if confirm < 0 || settled < 0 || admission < 0 || confirm < settled || strings.Contains(submit, `setText("")`) {
		t.Errorf("submitComposer must settle the text only in mutate's settledAccepted callback:\n%s", submit)
	}
	if capture := strings.Index(submit, "\n            final String sentEdit = composerEdits.editing();"); capture < 0 || capture >= admission {
		t.Error("submitComposer must capture the active edit ID before dispatch")
	}
	syncEdit := javaSectionBetween(t, text, "        void syncComposerEdit(", "        private void setComposerText(")
	if !strings.Contains(syncEdit, "\n            if (!composerEdits.follow(wanted, composerInput == null ? null : composerField)) return;") {
		t.Error("syncComposerEdit must follow the screen's edit")
	}
	if !strings.Contains(text, "return draft == null ? null : new android.text.SpannableStringBuilder(draft);") {
		t.Error("the draft set aside must be a copy that keeps its spans")
	}
	for call, count := range map[string]int{"composerEdits.follow(": 1, "composerEdits.sent(": 1, "composerEdits.reset(": 1, "composerEdits.editing(": 2} {
		if got := strings.Count(text, call); got != count {
			t.Errorf("GofastrActivity.java calls %s %d times, want %d", call, got, count)
		}
	}
	if strings.Contains(text, "fullScroll(View.FOCUS_DOWN)") {
		t.Errorf("GofastrActivity.java must not call fullScroll(View.FOCUS_DOWN), which steals focus from composerInput")
	}
	patched := javaSectionBetween(t, text, "                    if (f.viewTree.applyPatch(patch)) {", "                JSONObject updated = reply.optJSONObject(\"screen\");")
	if !strings.Contains(patched, `if (f.shouldAutoScrollOnRefresh(f.screen.optJSONObject("composer"))) f.scrollContentToBottom();`) {
		t.Errorf("a live view patch must follow the bottom like a full refresh does:\n%s", patched)
	}
	syncBar := javaSectionBetween(t, text, "        void syncComposerBar(", "        void reconcileComponents()")
	if !strings.Contains(syncBar, "\n            syncComposerEdit(composer);") {
		t.Error("syncComposerBar must reconcile the active edit with the current screen")
	}
	bindHeader := strings.LastIndex(syncBar, "composerHeaderTree.bindNode(")
	clearHeader := strings.Index(syncBar, "composerHeaderTree.view().setBackground(null);")
	showHeader := strings.Index(syncBar, "composerHeaderContainer.setVisibility(View.VISIBLE);")
	if bindHeader < 0 || clearHeader <= bindHeader || showHeader <= clearHeader {
		t.Error("syncComposerBar must clear the composer header background after binding and before showing it")
	}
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
			case "edit":
				composer.AllowEmpty = true
				composer.Edit = &nativeui.ComposerEdit{ID: "m4", Content: []nativeui.ComposerInsert{{Text: "Hello"}}}
			case "header_triggers":
				hdr := nativeui.HStack(8, nativeui.TextNode("Quoting note", nil), nativeui.ButtonNode("Clear", "clear_hdr", nil))
				composer.Header = &hdr
				composer.Triggers = []nativeui.ComposerTrigger{
					{
						Prefix:       "@",
						Label:        "Members",
						Presentation: "popover",
						QueryAction:  "search_members",
						Items: []nativeui.ComposerTriggerItem{
							{ID: "u1", Label: "Alice Chen", Subtitle: "Design", Badge: "lead", Keywords: "ui ux", InsertText: "<@u1>", TokenLabel: "@Alice", Tint: "#3B82F6"},
							{ID: "u2", Label: "Bob Lee", Subtitle: "Infra", Badge: "ops", Action: "pick_member", Values: map[string]string{"dept": "infra"}},
						},
					},
					{
						Prefix:       "[[",
						Label:        "Docs",
						Presentation: "sheet",
						Items: []nativeui.ComposerTriggerItem{
							{ID: "d1", Label: "Roadmap 2026", InsertText: "[[d1]]", TokenLabel: "Roadmap"},
						},
					},
					{
						Prefix:       "/",
						Label:        "Commands",
						Presentation: "action",
						Action:       "run_cmd",
					},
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
			"attach":         func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"locked":         func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"voice":          func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"clear_hdr":      func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"search_members": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"pick_member":    func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
			"run_cmd":        func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil },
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
        JSONObject trig = new JSONObject(` + renderComposer("header_triggers") + `);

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
        check(composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", 4), "four emoji fit a four-code-point limit");
        check(!composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00a", 4), "adding beyond the limit is refused");
        check(composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", 3), "an oversized draft can be shortened");
        check(!composerAllowsTextChange("a", "a\u0301", 1), "combining marks count separately");

        Map<String, String> defValues = composerActionValues(def, "  Hello Android  ", "");
        check(defValues.size() == 2 && "Hello Android".equals(defValues.get("body")) && "".equals(defValues.get("_gfw_composer_edit")), "default payload: " + defValues);
        Map<String, String> customValues = composerActionValues(custom, "  Ship it\n", "");
        check(customValues.size() == 2 && "Ship it".equals(customValues.get("message")), "custom payload: " + customValues);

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
        check(composerHoldsBottom(1000, 1500, 0, 0, 4), "content laid out after the first pin is pinned again");
        check(composerHoldsBottom(1000, 1500, 902, 900, 4), "a clamped pin within slop still holds");
        check(!composerHoldsBottom(1000, 1500, 300, 900, 4), "a reader who scrolled away is left alone");
        check(!composerHoldsBottom(1600, 1500, 900, 900, 4), "the hold ends once the settle window passes");
        check(composerPrefersInnerScroll(3000, 1200, 1300, 1600), "a bounded inner scroll with overflow is the one to pin");
        check(!composerPrefersInnerScroll(8799, 8799, 8909, 1668), "an inner scroll as tall as its content yields to the outer screen scroll");
        check(composerPrefersInnerScroll(0, 0, 0, 0), "before layout the inner scroll stays the default");
        check(composerPrefersInnerScroll(500, 500, 600, 1600), "when nothing overflows the inner scroll stays the default");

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
        Map<String, String> multiValues = composerActionValues(multi, "  Line 1\nLine 2  ", "");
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

        // Header forces card layout even on single-line composer.
        check(composerUsesCardLayout(trig), "composer with header must use card layout");

        // Trigger detection (@, [[ with spaces, ]], email ignored, / action, token overlap ignored).
        ComposerTriggerMatch mAt = composerDetectTrigger(trig, "Hi @al", 6);
        check(mAt != null && "@".equals(mAt.prefix) && "al".equals(mAt.query) && mAt.start == 3 && mAt.end == 6, "detect @ trigger");
        check(composerDetectTrigger(trig, "email foo@bar", 13) == null, "mid-word @ must not trigger");
        ComposerTriggerMatch mWiki = composerDetectTrigger(trig, "See [[Road map", 14);
        check(mWiki != null && "[[".equals(mWiki.prefix) && "Road map".equals(mWiki.query) && mWiki.start == 4 && mWiki.end == 14, "[[ allows spaces");
        check(composerDetectTrigger(trig, "See [[Road map]]", 16) == null, "closed ]] must not trigger");
        ComposerTriggerMatch mSlash = composerDetectTrigger(trig, "/", 1);
        check(mSlash != null && "/".equals(mSlash.prefix) && "action".equals(composerTriggerPresentation(mSlash.trigger)), "/ action trigger");
        List<int[]> tokBounds = Collections.singletonList(new int[]{3, 9});
        check(composerDetectTrigger(trig, "Hi @Alice", 9, tokBounds) == null, "existing token span must not re-trigger");

        // Trigger item filtering & action/query payloads.
        List<JSONObject> filtered = composerFilterTriggerItems(mAt.trigger, "ux");
        check(filtered.size() == 1 && "u1".equals(filtered.get(0).optString("id", "")), "keyword filter matches Alice");
        List<JSONObject> filteredOps = composerFilterTriggerItems(mAt.trigger, "ops");
        check(filteredOps.size() == 1 && "u2".equals(filteredOps.get(0).optString("id", "")), "badge filter matches Bob");
        Map<String, String> itemVals = composerTriggerItemActionValues("@", filteredOps.get(0));
        check("infra".equals(itemVals.get("dept")) && "@".equals(itemVals.get("trigger")) && "u2".equals(itemVals.get("itemId")), "item action values: " + itemVals);
        Map<String, String> qVals = composerTriggerQueryValues("@", "al");
        check("@".equals(qVals.get("trigger")) && "al".equals(qVals.get("query")), "query values: " + qVals);

        // Token serialization replaces display labels with exact wire insertText.
        String serialized = composerSerializeTokenizedText(
            "Ask @Alice about Roadmap please",
            Arrays.asList(new int[]{4, 10}, new int[]{17, 24}),
            Arrays.asList("<@u1>", "[[d1]]"));
        check("Ask <@u1> about [[d1]] please".equals(serialized), "serialized tokens: " + serialized);

        JSONObject edit = new JSONObject(` + renderComposer("edit") + `);
        check("m4".equals(composerEditID(edit)) && composerEditID(def).isEmpty() && composerEditID(null).isEmpty(), "edit id");
        check("m4".equals(composerActionValues(edit, "", "m4").get("_gfw_composer_edit")), "send captures the active edit id");
        check("".equals(composerActionValues(edit, "draft", "").get("_gfw_composer_edit")), "the restored draft does not carry the screen's old edit id");
        check(composerCanSubmit(edit, " ", true, false) && !composerCanSubmit(edit, "", true, true), "allowEmpty sends without text");
        check("keep".equals(composerEditStep("", "", "")), "no edit leaves the draft");
        check("begin".equals(composerEditStep("m4", "", "")), "a new id begins an edit");
        check("keep".equals(composerEditStep("m4", "m4", "")), "a refresh keeps the typed text");
        check("begin".equals(composerEditStep("m5", "m4", "")), "another id replaces the text");
        check("restore".equals(composerEditStep("", "m4", "")), "ending an edit restores the draft");
        check("keep".equals(composerEditStep("m4", "", "m4")), "a late screen does not reopen a sent edit");
        check("clear".equals(composerSentStep("", "")), "a sent draft is cleared");
        check("drop".equals(composerSentStep("", "m4")), "a draft sent before an edit does not come back");
        check("restore".equals(composerSentStep("m4", "m4")), "a sent edit restores the draft");
        check("keep".equals(composerSentStep("m4", "")), "a late confirmation keeps the restored draft");
        JSONObject scrolls = new JSONObject("{\"autoScroll\":true}");
        check(composerSendScrolls("", scrolls) && !composerSendScrolls("m4", scrolls) && !composerSendScrolls("", null), "only a new message scrolls to the bottom");

        // The field and the edit state together, as the activity uses them.
        final StringBuilder shown = new StringBuilder("draft");
        ComposerField field = new ComposerField() {
            public CharSequence draft() { return shown.toString(); }
            public void show(CharSequence text) { shown.setLength(0); shown.append(text); }
            public void clear() { shown.setLength(0); }
        };
        ComposerEditState edits = new ComposerEditState();
        check(!edits.follow("", field) && edits.editing().isEmpty() && shown.toString().equals("draft"), "no edit leaves the field alone");
        check(edits.follow("m4", field) && edits.editing().equals("m4"), "an edit begins and a send carries its id");
        field.show("message four");
        check(!edits.follow("m4", field) && shown.toString().equals("message four"), "a refresh keeps the typed text");
        check(edits.follow("m5", field) && edits.editing().equals("m5"), "another edit replaces the first");
        field.show("message five");
        check(!edits.follow("", field) && edits.editing().isEmpty() && shown.toString().equals("draft"), "cancelling after two edits brings the first draft back: " + shown);

        check(edits.follow("m4", field), "edit again");
        field.show("changed");
        edits.sent("m4", field);
        check(edits.editing().isEmpty() && shown.toString().equals("draft"), "a saved edit brings the draft back: " + shown);
        check(!edits.follow("m4", field) && shown.toString().equals("draft"), "a late screen does not reopen the saved edit");
        check(!edits.follow("m4", field) && shown.toString().equals("draft"), "nor does the next late screen");
        check(!edits.follow("", field) && shown.toString().equals("draft"), "the screen without the edit keeps the draft");
        check(edits.follow("m4", field), "the same id can be edited later");
        field.show("changed twice");

        edits.sent("", field);
        check(edits.editing().equals("m4") && shown.toString().equals("changed twice"), "confirming an earlier message leaves the edit alone");
        check(!edits.follow("", field) && shown.length() == 0, "the draft that was sent does not come back: " + shown);

        field.show("new message");
        edits.sent("", field);
        check(shown.length() == 0, "a sent message clears the field");
        field.show("next draft");
        edits.sent("m4", field);
        check(shown.toString().equals("next draft"), "a late confirmation keeps the text");

        check(!edits.follow("m6", null) && edits.editing().isEmpty(), "without a field no edit begins");
        check(edits.follow("m6", field), "it begins once there is one");
        edits.sent("m6", field);
        edits.reset();
        check(edits.follow("m6", field), "a composer that was removed starts over");
        edits.reset();
        check(edits.editing().isEmpty() && !edits.follow("", field), "reset forgets the edit");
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
