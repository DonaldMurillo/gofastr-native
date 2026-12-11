package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidFormControlsWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, capability := range []string{
		`caps.put("number-field/v1", "available");`,
		`caps.put("secure-text-field/v1", "available");`,
		`caps.put("slider/v1", "available");`,
		`caps.put("progress/v1", "available");`,
	} {
		if !strings.Contains(hello, capability) {
			t.Errorf("hello missing %s", capability)
		}
	}
	for _, wiring := range []string{
		`new FormControls.ProgressControl(`,
		`new FormControls.NumberControl(`,
		`new FormControls.SecureTextControl(`,
		`new FormControls.SliderControl(`,
		`if(!kind.equals("secure-text")) values.put(key,value);`,
		`final Map<String,Long> sentSecure="action".equals(kind)?f.attachSecureValues(req.optJSONObject("values")):Collections.emptyMap();`,
		`f.clearSubmittedSecure(sentSecure);`,
		`secure.remask();`,
		`secure.clear();`,
		`progressControl.update(screen.optJSONObject("progress"));`,
		`syncSliderInteractivity();`,
	} {
		if !strings.Contains(activity, wiring) {
			t.Errorf("GofastrActivity.java missing %s", wiring)
		}
	}
}

func TestAndroidFormControlsFixture(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	ctx := context.Background()
	galleryApp, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(galleryApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := rt.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:          nativeui.SupportAvailable,
				nativeui.CapabilityNumberField:     nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilitySlider:          nativeui.SupportAvailable,
				nativeui.CapabilityProgress:        nativeui.SupportAvailable,
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("gallery hello: %+v", hello.Error)
	}

	openScreen := func(route string) (nativeui.Reply, []byte) {
		t.Helper()
		reply := rt.Handle(ctx, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "open",
			Connection: hello.Connection,
			Route:      route,
		})
		if reply.Error != nil || reply.Screen == nil {
			t.Fatalf("open %s: %+v", route, reply)
		}
		data, err := json.Marshal(reply.Screen)
		if err != nil {
			t.Fatal(err)
		}
		return reply, data
	}

	_, numberJSON := openScreen("/gallery/number")
	_, secureJSON := openScreen("/gallery/secure-text")
	_, sliderJSON := openScreen("/gallery/slider")

	progressReply, progress0JSON := openScreen("/gallery/progress")
	advanceProgress := func(reqID string) []byte {
		t.Helper()
		acted := rt.Handle(ctx, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "action",
			Connection: hello.Connection,
			Instance:   progressReply.Instance,
			Action:     "advance",
			RequestID:  reqID,
		})
		if acted.Error != nil {
			t.Fatalf("advance %s: %+v", reqID, acted.Error)
		}
		settled := rt.Handle(ctx, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "complete",
			Connection: hello.Connection,
			Instance:   progressReply.Instance,
			RequestID:  reqID,
		})
		if settled.Error != nil {
			t.Fatalf("complete %s: %+v", reqID, settled.Error)
		}
		reopened, data := openScreen("/gallery/progress")
		progressReply = reopened
		return data
	}
	progress1JSON := advanceProgress("step-1")
	progress2JSON := advanceProgress("step-2")
	_ = advanceProgress("step-3")
	progress4JSON := advanceProgress("step-4")

	// Additional Go-marshaled screens for disabled/read-only passwords and slider range limits.
	customApp, err := nativeui.New("/secure",
		nativeui.Route{
			Path: "/secure",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Custom secure",
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{Key: "disabledSecret", Label: "Disabled secret", Kind: nativeui.FieldSecureText, Disabled: true},
						{Key: "readOnlySecret", Label: "Read-only secret", Kind: nativeui.FieldSecureText, ReadOnly: true},
					}},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/slider",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Wide slider",
					Form: &nativeui.Form{Fields: []nativeui.Field{
						{
							Key:    "wide",
							Label:  "Wide range",
							Kind:   "slider",
							Value:  "-32768",
							Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -32768, Max: 32767}, Step: 65535},
						},
						{
							Key:    "keyboard",
							Label:  "Keyboard range",
							Kind:   "slider",
							Value:  "0",
							Slider: &nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -100, Max: 100}, Step: 2},
						},
					}},
				}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	customRT, err := nativeui.NewRuntime(customApp, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	customHello := customRT.Handle(ctx, nativeui.Command{
		Version: nativeui.ProtocolVersion,
		Kind:    "hello",
		Hello: &nativeui.Hello{
			Minimum:  1,
			Maximum:  1,
			Renderer: "android",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation:      nativeui.SupportAvailable,
				nativeui.CapabilityEditor:          nativeui.SupportAvailable,
				nativeui.CapabilitySecureTextField: nativeui.SupportAvailable,
				nativeui.CapabilitySlider:          nativeui.SupportAvailable,
			},
		},
	})
	if customHello.Error != nil {
		t.Fatalf("custom hello: %+v", customHello.Error)
	}
	openCustom := func(route string) []byte {
		t.Helper()
		reply := customRT.Handle(ctx, nativeui.Command{
			Version:    nativeui.ProtocolVersion,
			Kind:       "open",
			Connection: customHello.Connection,
			Route:      route,
		})
		if reply.Error != nil || reply.Screen == nil {
			t.Fatalf("custom open %s: %+v", route, reply)
		}
		data, err := json.Marshal(reply.Screen)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	customSecureJSON := openCustom("/secure")
	customSliderJSON := openCustom("/slider")

	dir := t.TempDir()
	payloads := [][]byte{
		numberJSON, secureJSON, sliderJSON,
		progress0JSON, progress1JSON, progress2JSON, progress4JSON,
		customSecureJSON, customSliderJSON,
	}
	payloadPaths := make([]string, len(payloads))
	for i, data := range payloads {
		path := filepath.Join(dir, "screen-"+string(rune('0'+i))+".json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		payloadPaths[i] = path
	}

	formControlsRaw, err := renderandroid.Sources.ReadFile("FormControls.java")
	if err != nil {
		t.Fatal(err)
	}
	fixtureRaw, err := os.ReadFile(filepath.Join("testdata", "AndroidFormControlsFixture.java"))
	if err != nil {
		t.Fatal(err)
	}

	sources := map[string]string{
		"FormControls.java":               string(formControlsRaw),
		"AndroidFormControlsFixture.java": string(fixtureRaw),
	}
	for name, body := range androidFormControlsStubs {
		sources[name] = body
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, content := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile FormControls fixture: %v\n%s", err, output)
	}
	runArgs := append([]string{"-cp", dir, "dev.gofastr.nativeui.AndroidFormControlsFixture"}, payloadPaths...)
	if output, err := exec.Command(java, runArgs...).CombinedOutput(); err != nil {
		t.Fatalf("FormControls fixture failed: %v\n%s", err, output)
	}
}

func TestAndroidFormControlsHelloDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "FormControlsHelloChecks", `
import java.util.*;

class FormControlsHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final Set<String> rejected;
    final boolean rejectOperations;
    int calls;

    FormControlsHelloChecks(Set<String> rejected, boolean rejectOperations) {
        this.rejected = rejected;
        this.rejectOperations = rejectOperations;
    }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (rejectOperations && hello.has("operations")) {
            throw new Exception("nativeui: invalid command");
        }
        JSONObject caps = hello.getJSONObject("capabilities");
        for (String capability : rejected) {
            if (caps.has(capability)) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
            }
        }
        return hello;
    }

    static Map<String, String> allFormCaps() {
        Map<String, String> caps = new LinkedHashMap<>();
        caps.put("navigation/v1", "available");
        caps.put("editor/v1", "available");
        caps.put("lifecycle/v1", "available");
        caps.put("number-field/v1", "available");
        caps.put("secure-text-field/v1", "available");
        caps.put("slider/v1", "available");
        caps.put("progress/v1", "available");
        return caps;
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    public static void main(String[] args) throws Exception {
        List<String> formCaps = List.of("number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1");
        Map<String, List<String>> ops = Map.of("deviceinfo/v1", List.of("info", "battery"));

        // Reject each capability individually.
        for (String cap : formCaps) {
            FormControlsHelloChecks checks = new FormControlsHelloChecks(Set.of(cap), false);
            JSONObject accepted = checks.connect(allFormCaps(), ops);
            JSONObject caps = accepted.getJSONObject("capabilities");
            check(checks.calls == 2, cap + " downgrade calls=" + checks.calls);
            check(!caps.has(cap), cap + " was not omitted");
            for (String other : formCaps) {
                if (!other.equals(cap)) check(caps.has(other), other + " should remain advertised");
            }
        }

        // Reject all four capabilities sequentially.
        FormControlsHelloChecks rejectAll = new FormControlsHelloChecks(new LinkedHashSet<>(formCaps), false);
        JSONObject acceptedAll = rejectAll.connect(allFormCaps(), ops);
        JSONObject capsAll = acceptedAll.getJSONObject("capabilities");
        check(rejectAll.calls == 5, "all four sequential downgrades should take 5 attempts, got " + rejectAll.calls);
        for (String cap : formCaps) check(!capsAll.has(cap), cap + " still present after downgrade");
        check(capsAll.has("navigation/v1") && capsAll.has("editor/v1"), "core capabilities preserved");

        // Reject lifecycle/v1 drops all four form-control capabilities together.
        FormControlsHelloChecks rejectLifecycle = new FormControlsHelloChecks(Set.of("lifecycle/v1"), false);
        JSONObject acceptedLifecycle = rejectLifecycle.connect(allFormCaps(), ops);
        JSONObject capsLifecycle = acceptedLifecycle.getJSONObject("capabilities");
        check(rejectLifecycle.calls == 2, "lifecycle downgrade calls=" + rejectLifecycle.calls);
        for (String cap : formCaps) check(!capsLifecycle.has(cap), cap + " still present after lifecycle downgrade");

        // Legacy binding rejecting operations drops all four form-control capabilities.
        FormControlsHelloChecks legacy = new FormControlsHelloChecks(new LinkedHashSet<>(formCaps), true);
        JSONObject acceptedLegacy = legacy.connect(allFormCaps(), ops);
        JSONObject capsLegacy = acceptedLegacy.getJSONObject("capabilities");
        check(legacy.calls == 2 && !acceptedLegacy.has("operations"), "legacy downgrade calls=" + legacy.calls);
        for (String cap : formCaps) check(!capsLegacy.has(cap), cap + " still present after legacy operations downgrade");
        check(capsLegacy.has("navigation/v1") && capsLegacy.has("editor/v1"), "core capabilities preserved on legacy binding");
    }
    `+connect+"\n}")
}

var androidFormControlsStubs = map[string]string{
	"Context.java": `package android.content;
public class Context {}`,
	"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
	"R.java": `package android;
public final class R {
    public static final class attr {
        public static final int borderlessButtonStyle = 1;
        public static final int progressBarStyleHorizontal = 2;
    }
}`,
	"Gravity.java": `package android.view;
public final class Gravity {
    public static final int START = 1, CENTER_VERTICAL = 2;
}`,
	"EditorInfo.java": `package android.view.inputmethod;
public final class EditorInfo {
    public static final int IME_FLAG_NO_PERSONALIZED_LEARNING = 0x01000000;
}`,
	"AccessibilityNodeInfo.java": `package android.view.accessibility;
public class AccessibilityNodeInfo {
    private CharSequence text;
    private boolean password;
    private int inputType;

    public CharSequence getText() { return text; }
    public void setText(CharSequence value) { text = value; }
    public boolean isPassword() { return password; }
    public void setPassword(boolean value) { password = value; }
    public int getInputType() { return inputType; }
    public void setInputType(int value) { inputType = value; }
}`,
	"AccessibilityEvent.java": `package android.view.accessibility;
import java.util.ArrayList;
import java.util.List;
public class AccessibilityEvent {
    private final List<CharSequence> text = new ArrayList<>();
    private CharSequence beforeText;
    private boolean password;

    public List<CharSequence> getText() { return text; }
    public CharSequence getBeforeText() { return beforeText; }
    public void setBeforeText(CharSequence value) { beforeText = value; }
    public boolean isPassword() { return password; }
    public void setPassword(boolean value) { password = value; }
}`,
	"View.java": `package android.view;
public class View {
    public static final int VISIBLE = 0, GONE = 8;
    public static final int IMPORTANT_FOR_AUTOFILL_NO = 2;
    public interface OnClickListener { void onClick(View v); }
    public int visibility = VISIBLE;
    public boolean enabled = true;
    public boolean focusable = false;
    public boolean focusableInTouchMode = false;
    public boolean saveEnabled = true;
    public int importantForAutofill = 0;
    private Object tag;
    private String contentDescription = "";
    private OnClickListener clickListener;

    public int getVisibility() { return visibility; }
    public void setVisibility(int v) { visibility = v; }
    public boolean isEnabled() { return enabled; }
    public void setEnabled(boolean v) { enabled = v; }
    public boolean isFocusable() { return focusable; }
    public void setFocusable(boolean v) { focusable = v; }
    public void setFocusableInTouchMode(boolean v) { focusableInTouchMode = v; }
    public void setSaveEnabled(boolean v) { saveEnabled = v; }
    public void setImportantForAutofill(int mode) { importantForAutofill = mode; }
    public void setPadding(int l, int t, int r, int b) {}
    public Object getTag() { return tag; }
    public void setTag(Object tag) { this.tag = tag; }
    public String getContentDescription() { return contentDescription; }
    public void setContentDescription(CharSequence desc) { contentDescription = desc == null ? "" : desc.toString(); }
    public void setOnClickListener(OnClickListener l) { clickListener = l; }
    public void performClick() { if (enabled && clickListener != null) clickListener.onClick(this); }
}`,
	"LinearLayout.java": `package android.widget;
import android.content.Context;
import android.view.View;
import java.util.ArrayList;
import java.util.List;
public class LinearLayout extends View {
    public static final int HORIZONTAL = 0, VERTICAL = 1;
    public static class LayoutParams {
        public int width, height, leftMargin, topMargin;
        public float weight;
        public LayoutParams(int w, int h) { width = w; height = h; }
        public LayoutParams(int w, int h, float weight) { width = w; height = h; this.weight = weight; }
    }
    public int orientation;
    public final List<View> children = new ArrayList<>();
    public LinearLayout(Context ctx) {}
    public void setOrientation(int orientation) { this.orientation = orientation; }
    public void setGravity(int gravity) {}
    public void addView(View child, LayoutParams params) { children.add(child); }
}`,
	"InputType.java": `package android.text;
public final class InputType {
    public static final int TYPE_CLASS_TEXT = 0x00000001;
    public static final int TYPE_CLASS_NUMBER = 0x00000002;
    public static final int TYPE_NUMBER_FLAG_SIGNED = 0x00001000;
    public static final int TYPE_NUMBER_FLAG_DECIMAL = 0x00002000;
    public static final int TYPE_TEXT_VARIATION_PASSWORD = 0x00000080;
    public static final int TYPE_TEXT_VARIATION_VISIBLE_PASSWORD = 0x00000090;
    public static final int TYPE_TEXT_FLAG_NO_SUGGESTIONS = 0x00080000;
}`,
	"Editable.java": `package android.text;
public interface Editable extends CharSequence {}`,
	"TextWatcher.java": `package android.text;
public interface TextWatcher {
    void beforeTextChanged(CharSequence s, int start, int count, int after);
    void onTextChanged(CharSequence s, int start, int before, int count);
    void afterTextChanged(Editable s);
}`,
	"TransformationMethod.java": `package android.text.method;
public interface TransformationMethod {}`,
	"KeyListener.java": `package android.text.method;
public interface KeyListener {}`,
	"PasswordTransformationMethod.java": `package android.text.method;
public final class PasswordTransformationMethod implements TransformationMethod {
    private static final PasswordTransformationMethod INSTANCE = new PasswordTransformationMethod();
    public static PasswordTransformationMethod getInstance() { return INSTANCE; }
}`,
	"HideReturnsTransformationMethod.java": `package android.text.method;
public final class HideReturnsTransformationMethod implements TransformationMethod {
    private static final HideReturnsTransformationMethod INSTANCE = new HideReturnsTransformationMethod();
    public static HideReturnsTransformationMethod getInstance() { return INSTANCE; }
}`,
	"TextView.java": `package android.widget;
import android.content.Context;
import android.text.Editable;
import android.text.TextWatcher;
import android.text.method.KeyListener;
import android.text.method.PasswordTransformationMethod;
import android.text.method.TransformationMethod;
import android.view.View;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
import java.util.ArrayList;
import java.util.List;
public class TextView extends View {
    private String text = "";
    public String hint = "";
    public String error;
    public int inputType;
    public int imeOptions;
    public boolean singleLine;
    public boolean cursorVisible = true;
    public TransformationMethod transformationMethod;
    public AccessibilityEvent lastTextChange;
    public KeyListener keyListener = new KeyListener() {};
    private final List<TextWatcher> watchers = new ArrayList<>();

    public TextView(Context ctx) {}
    public TextView(Context ctx, Object attrs, int defStyle) {}
    public CharSequence getText() { return text; }
    public void setText(CharSequence value) {
        String previous = text;
        String next = value == null ? "" : value.toString();
        text = next;
        for (TextWatcher watcher : watchers) watcher.onTextChanged(next, 0, 0, next.length());
        AccessibilityEvent event = new AccessibilityEvent();
        event.setBeforeText(previous);
        onInitializeAccessibilityEvent(event);
        onPopulateAccessibilityEvent(event);
        lastTextChange = event;
    }
    public AccessibilityNodeInfo createAccessibilityNodeInfo() {
        AccessibilityNodeInfo info = new AccessibilityNodeInfo();
        onInitializeAccessibilityNodeInfo(info);
        return info;
    }
    public void onInitializeAccessibilityNodeInfo(AccessibilityNodeInfo info) {
        info.setPassword(isPasswordTransformed());
        info.setText(displayedText());
        info.setInputType(inputType);
    }
    public void onInitializeAccessibilityEvent(AccessibilityEvent event) {
        event.setPassword(isPasswordTransformed());
    }
    public void onPopulateAccessibilityEvent(AccessibilityEvent event) {
        if (!displayedText().isEmpty()) event.getText().add(displayedText());
    }
    private boolean isPasswordTransformed() {
        return transformationMethod instanceof PasswordTransformationMethod;
    }
    private String displayedText() {
        if (text.isEmpty()) return hint;
        return isPasswordTransformed() ? "\u2022".repeat(text.length()) : text;
    }
    public int length() { return text.length(); }
    public void setHint(CharSequence value) { hint = value == null ? "" : value.toString(); }
    public void setError(CharSequence value) { error = value == null ? null : value.toString(); }
    public void setInputType(int type) { inputType = type; }
    public int getImeOptions() { return imeOptions; }
    public void setImeOptions(int options) { imeOptions = options; }
    public void setSingleLine(boolean single) { singleLine = single; }
    public void setGravity(int gravity) {}
    public void setAllCaps(boolean allCaps) {}
    public void setCursorVisible(boolean visible) { cursorVisible = visible; }
    public void setKeyListener(KeyListener listener) { keyListener = listener; }
    public void setTransformationMethod(TransformationMethod method) { transformationMethod = method; }
    public void addTextChangedListener(TextWatcher watcher) { watchers.add(watcher); }
}`,
	"EditText.java": `package android.widget;
import android.content.Context;
public class EditText extends TextView {
    private int selectionStart, selectionEnd;
    public EditText(Context ctx) { super(ctx); focusable = true; focusableInTouchMode = true; }
    public int getSelectionStart() { return selectionStart; }
    public int getSelectionEnd() { return selectionEnd; }
    public void setSelection(int start, int end) { selectionStart = start; selectionEnd = end; }
    public void simulateUserText(String next) { setText(next); }
}`,
	"Button.java": `package android.widget;
import android.content.Context;
public class Button extends TextView {
    public Button(Context ctx, Object attrs, int defStyle) { super(ctx, attrs, defStyle); }
}`,
	"ProgressBar.java": `package android.widget;
import android.content.Context;
import android.view.View;
public class ProgressBar extends View {
    private boolean indeterminate;
    private int max = 100;
    private int progress = 0;
    public ProgressBar(Context ctx) {}
    public ProgressBar(Context ctx, Object attrs, int defStyle) {}
    public boolean isIndeterminate() { return indeterminate; }
    public void setIndeterminate(boolean value) { indeterminate = value; }
    public int getMax() { return max; }
    public void setMax(int max) { this.max = max; }
    public int getProgress() { return progress; }
    public void setProgress(int progress) { this.progress = progress; }
}`,
	"SeekBar.java": `package android.widget;
import android.content.Context;
public class SeekBar extends ProgressBar {
    public interface OnSeekBarChangeListener {
        void onProgressChanged(SeekBar seekBar, int progress, boolean fromUser);
        void onStartTrackingTouch(SeekBar seekBar);
        void onStopTrackingTouch(SeekBar seekBar);
    }
    private OnSeekBarChangeListener listener;
    private int keyProgressIncrement;
    public SeekBar(Context ctx) { super(ctx); }
    @Override public void setMax(int max) {
        super.setMax(max);
        if (keyProgressIncrement == 0 || max / keyProgressIncrement > 20) {
            keyProgressIncrement = Math.max(1, Math.round(max / 20f));
        }
    }
    public void setKeyProgressIncrement(int increment) { keyProgressIncrement = increment; }
    public void simulateArrowKey(int direction) {
        int next = getProgress() + direction * keyProgressIncrement;
        simulateUserProgress(Math.max(0, Math.min(getMax(), next)));
    }
    public void setOnSeekBarChangeListener(OnSeekBarChangeListener l) { listener = l; }
    @Override public void setProgress(int progress) {
        super.setProgress(progress);
        if (listener != null) listener.onProgressChanged(this, progress, false);
    }
    public void simulateUserProgress(int progress) {
        super.setProgress(progress);
        if (listener != null) listener.onProgressChanged(this, progress, true);
    }
}`,
	"JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    final List<Object> items;
    public JSONArray() { this.items = new ArrayList<>(); }
    JSONArray(List<Object> items) { this.items = items; }
    public int length() { return items.size(); }
    public JSONObject getJSONObject(int index) { return (JSONObject) items.get(index); }
    public JSONObject optJSONObject(int index) {
        Object v = index >= 0 && index < items.size() ? items.get(index) : null;
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
}`,
	"JSONObject.java": `package org.json;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields;
    public JSONObject() { this.fields = new LinkedHashMap<>(); }
    JSONObject(Map<String, Object> fields) { this.fields = fields; }
    public JSONObject(String json) {
        Parser p = new Parser(json);
        Object value = p.parseValue();
        if (!(value instanceof JSONObject)) throw new IllegalArgumentException("expected JSON object");
        this.fields = ((JSONObject) value).fields;
    }
    public boolean has(String key) { return fields.containsKey(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v == null ? fallback : v.toString();
    }
    public boolean optBoolean(String key) { return optBoolean(key, false); }
    public boolean optBoolean(String key, boolean fallback) {
        Object v = fields.get(key);
        return v instanceof Boolean ? (Boolean) v : fallback;
    }
    public int optInt(String key, int fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).intValue() : fallback;
    }
    public double optDouble(String key, double fallback) {
        Object v = fields.get(key);
        return v instanceof Number ? ((Number) v).doubleValue() : fallback;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONObject getJSONObject(String key) {
        JSONObject v = optJSONObject(key);
        if (v == null) throw new IllegalArgumentException("missing object " + key);
        return v;
    }
    public JSONArray getJSONArray(String key) {
        Object v = fields.get(key);
        if (!(v instanceof JSONArray)) throw new IllegalArgumentException("missing array " + key);
        return (JSONArray) v;
    }

    private static final class Parser {
        private final String s;
        private int i;
        Parser(String s) { this.s = s; }
        void ws() { while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++; }
        Object parseValue() {
            ws();
            char c = s.charAt(i);
            if (c == '{') return parseObject();
            if (c == '[') return parseArray();
            if (c == '"') return parseString();
            if (c == 't') { i += 4; return Boolean.TRUE; }
            if (c == 'f') { i += 5; return Boolean.FALSE; }
            if (c == 'n') { i += 4; return null; }
            return parseNumber();
        }
        JSONObject parseObject() {
            i++; ws();
            Map<String, Object> map = new LinkedHashMap<>();
            if (s.charAt(i) == '}') { i++; return new JSONObject(map); }
            for (;;) {
                ws();
                String key = parseString();
                ws();
                if (s.charAt(i++) != ':') throw new IllegalArgumentException("expected :");
                map.put(key, parseValue());
                ws();
                char next = s.charAt(i++);
                if (next == '}') return new JSONObject(map);
                if (next != ',') throw new IllegalArgumentException("expected , or }");
            }
        }
        JSONArray parseArray() {
            i++; ws();
            List<Object> list = new ArrayList<>();
            if (s.charAt(i) == ']') { i++; return new JSONArray(list); }
            for (;;) {
                list.add(parseValue());
                ws();
                char next = s.charAt(i++);
                if (next == ']') return new JSONArray(list);
                if (next != ',') throw new IllegalArgumentException("expected , or ]");
            }
        }
        String parseString() {
            i++;
            StringBuilder out = new StringBuilder();
            while (i < s.length()) {
                char c = s.charAt(i++);
                if (c == '"') return out.toString();
                if (c == '\\') {
                    char e = s.charAt(i++);
                    switch (e) {
                        case '"': case '\\': case '/': out.append(e); break;
                        case 'b': out.append('\b'); break;
                        case 'f': out.append('\f'); break;
                        case 'n': out.append('\n'); break;
                        case 'r': out.append('\r'); break;
                        case 't': out.append('\t'); break;
                        case 'u':
                            out.append((char) Integer.parseInt(s.substring(i, i + 4), 16));
                            i += 4;
                            break;
                        default: throw new IllegalArgumentException("bad escape \\" + e);
                    }
                } else {
                    out.append(c);
                }
            }
            throw new IllegalArgumentException("unterminated string");
        }
        Number parseNumber() {
            int start = i;
            if (s.charAt(i) == '-') i++;
            while (i < s.length() && Character.isDigit(s.charAt(i))) i++;
            boolean frac = false;
            if (i < s.length() && s.charAt(i) == '.') {
                frac = true; i++;
                while (i < s.length() && Character.isDigit(s.charAt(i))) i++;
            }
            if (i < s.length() && (s.charAt(i) == 'e' || s.charAt(i) == 'E')) {
                frac = true; i++;
                if (i < s.length() && (s.charAt(i) == '+' || s.charAt(i) == '-')) i++;
                while (i < s.length() && Character.isDigit(s.charAt(i))) i++;
            }
            String token = s.substring(start, i);
            if (!frac) {
                try { return Long.parseLong(token); } catch (NumberFormatException ignored) {}
            }
            return Double.parseDouble(token);
        }
    }
}`,
}
