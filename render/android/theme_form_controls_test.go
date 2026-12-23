package android_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidThemeFormControlsContracts verifies source ordering and wiring
// invariants in ViewTree.java, GofastrActivity.java, and Appearance.java.
func TestAndroidThemeFormControlsContracts(t *testing.T) {
	t.Parallel()
	viewTreeBytes, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	viewTree := string(viewTreeBytes)

	mountCase := javaSectionBetween(t, viewTree, `            case "text-input": {`, `            case "slider": {`)
	chromeIdx := strings.Index(mountCase, "applyTextInputChrome(")
	rememberIdx := strings.Index(mountCase, "rememberNativeLook(mounted);")
	if chromeIdx < 0 || rememberIdx < 0 || chromeIdx > rememberIdx {
		t.Fatalf("ViewTree buildMountedNode text-input must call applyTextInputChrome before rememberNativeLook:\n%s", mountCase)
	}
	if !strings.Contains(viewTree, "mounted.nativeBackground = chrome;") || !strings.Contains(viewTree, "mounted.nativePadding = new int[] { hPad, vPad, hPad, vPad };") {
		t.Fatalf("ViewTree applyTextInputChrome must refresh mounted.nativeBackground and mounted.nativePadding")
	}
	if !strings.Contains(viewTree, "if (themeChanged) {\n                    restyleTextInputs(rootMounted);") {
		t.Fatalf("ViewTree reconcileTree must restyle mounted text-input nodes when theme or night mode changes")
	}
	picker := javaSectionBetween(t, viewTree, "    private final class PickerControl {", "    private static int contrastInk(")
	for _, want := range []string{"rebuild |= updateInk();", "contrastInk(tint), ink }", "setTextColor(ink)"} {
		if !strings.Contains(picker, want) {
			t.Fatalf("a picker must take its text color from the screen's theme, missing %q", want)
		}
	}

	activityBytes, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(activityBytes)
	buildSection := javaSectionBetween(t, activity, "        void build() {", "        void scheduleRefresh() {")
	if !strings.Contains(buildSection, `buildingTheme = screen == null ? null : screen.optJSONObject("theme");`) ||
		!strings.Contains(buildSection, "buildingTheme = previousTheme;") {
		t.Fatalf("GofastrActivity Frame.build must bind and restore buildingTheme")
	}
	if strings.Contains(activity, "0xff433721") || strings.Contains(activity, "0xfff5e7cc") {
		t.Fatalf("GofastrActivity toolbar must derive selected tab pill from theme instead of hardcoded amber")
	}
	if !strings.Contains(activity, "appearance.selectedPill()") {
		t.Fatalf("GofastrActivity toolbar must use appearance.selectedPill()")
	}
	if !strings.Contains(activity, `select.setCompoundDrawablesRelative(null,null,appearance.icon("down",muted(),18),null);`) {
		t.Fatalf("GofastrActivity select control must use setCompoundDrawablesRelative for RTL support")
	}
	if !strings.Contains(activity, `else if(kind.equals("combobox"))`) || !strings.Contains(activity, `showComboboxDialog(field,key,(Button)v,filter)`) {
		t.Fatalf("GofastrActivity addField must handle combobox via showComboboxDialog")
	}
	for section, wants := range map[string][]string{
		javaSectionBetween(t, activity, "        void showFieldErrors(", "        void addField("): {
			"fieldErrors.show(message,texts);",
			"status(fieldErrors.status());",
			"scroll.announceForAccessibility(fieldErrors.spoken());",
			"if(parent==panel)return true;",
			"return panel.getVisibility()==View.VISIBLE;",
			"toggle.callOnClick();",
		},
		javaSectionBetween(t, activity, "        void addField(", "        void showComboboxDialog("): {
			`identify(control,"native.field."+key,error);`,
			"target.addView(error,",
			"error.setText(message);error.setVisibility(message.isEmpty()?View.GONE:View.VISIBLE);",
			"showError=fieldControls.get(key)::setError;",
			// Right after both branches, so that every kind of field is registered.
			"            } else showError=fieldControls.get(key)::setError;\n            fieldErrors.put(key,new FieldErrors.Field() {",
			"panels.open(control);",
			"control.requestRectangleOnScreen(",
		},
		buildSection: {
			"addPanel(details,detailsToggle);",
			"addPanel(filterControls,filtersButton);",
		},
		javaSectionBetween(t, activity, "        void changed(", "        void secureChanged("): {
			"fieldErrors.clear(key);",
		},
		javaSectionBetween(t, activity, "    static void identify(View view,String id,TextView error)", "    public static void identify("): {
			"info.setContentInvalid(invalid);info.setError(invalid?error.getText():null);",
		},
	} {
		for _, want := range wants {
			if !strings.Contains(section, want) {
				t.Fatalf("a refused action must show its errors at the fields, missing %q", want)
			}
		}
	}
	comboDialog := javaSectionBetween(t, activity, "        void showComboboxDialog(", "        void adoptEditor(")
	for _, want := range []string{
		`if(retired || field==null || field.optBoolean("disabled")) return;`,
		`comboboxDialog=dialog;`,
		`"Clear selection"`,
		`"No matches"`,
		`emptyView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);`,
		`if(retired || optDisabled) return;`,
		`item.setEnabled(!optDisabled);`,
		`item.setSelected(isSelected);`,
		`item.setContentDescription(comboboxOptionDescription(optLabel,isSelected));`,
	} {
		if !strings.Contains(comboDialog, want) {
			t.Fatalf("GofastrActivity showComboboxDialog missing %q", want)
		}
	}
	adoptSection := javaSectionBetween(t, activity, "        void adoptEditor(", "        private Grids.Host gridHost()")
	if !strings.Contains(adoptSection, `if("select".equals(defKind) || "combobox".equals(defKind)) ((Button)control).setText(pickerDisplayLabel(def,e.getValue()));`) {
		t.Fatalf("GofastrActivity adoptEditor must restore pickerDisplayLabel for select and combobox buttons")
	}
	syncComposer := javaSectionBetween(t, activity, "        void syncComposerBar(JSONObject composer) {", "        void reconcileComponents() {")
	if !strings.Contains(syncComposer, "composerDivider = null;") {
		t.Fatalf("GofastrActivity syncComposerBar must clear composerDivider when composer is removed")
	}
	disposeLine := javaSectionBetween(t, activity, "        void dispose() {", "\n    }")
	if !strings.Contains(disposeLine, "composerDivider=null;") {
		t.Fatalf("GofastrActivity Frame.dispose must clear composerDivider")
	}
	if !strings.Contains(disposeLine, "if(comboboxDialog!=null){comboboxDialog.dismiss();comboboxDialog=null;}") {
		t.Fatalf("GofastrActivity Frame.dispose must dismiss active comboboxDialog")
	}
	syncDisplay := javaSectionBetween(t, activity, "    private void syncDisplayRoot(Frame frame) {", "    private void show(Frame frame) {")
	if !strings.Contains(syncDisplay, "applyModalScreenTheme(frame);") {
		t.Fatalf("GofastrActivity syncDisplayRoot must delegate modal theming to applyModalScreenTheme")
	}
	modalTheme := javaSectionBetween(t, activity, "    private void applyModalScreenTheme(Frame frame) {", "    private void systemBars() {")
	if !strings.Contains(modalTheme, "appearance.refresh(modalScope);") {
		t.Fatalf("GofastrActivity applyModalScreenTheme must scope modal appearance refresh to modal subtree")
	}
}

// TestAndroidThemeFormControlsJVM compiles and executes the real Appearance.java
// together with extracted theme, contrast, document-prose, and ViewTree
// text-input chrome helpers from GofastrActivity.java and ViewTree.java on a JVM.
func TestAndroidThemeFormControlsJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}

	appearanceSrc, err := renderandroid.Sources.ReadFile("Appearance.java")
	if err != nil {
		t.Fatal(err)
	}
	activitySrc, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	viewTreeSrc, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}

	activityHelpers := javaSectionBetween(t, string(activitySrc), "    static boolean isDarkColor(int color) {", "    private static boolean isFullBleed(")
	activityThemeBg := javaSectionBetween(t, string(activitySrc), "    private int themeBackgroundColor(", "    private void applyScreenTheme(")
	activityColors := javaSectionBetween(t, string(activitySrc), "    public int ink(){", "    public LinearLayout column(){")
	activityAdoptEditor := javaSectionBetween(t, string(activitySrc), "        void adoptEditor(", "        private Grids.Host gridHost()")

	viewTreeChrome := javaSectionBetween(t, string(viewTreeSrc), "    private String themeKey(", "    private final class TextInputControl {")
	viewTreeInk := javaSectionBetween(t, string(viewTreeSrc), "    private void applyDefaultEditTextInk(", "    private void applyAccessibility(")
	viewTreeParse := javaSectionBetween(t, string(viewTreeSrc), "    static int parseColorHex(", "    private int dp(double value) {")
	viewTreeRemember := javaSectionBetween(t, string(viewTreeSrc), "    private void rememberNativeLook(", "\n    private ")
	pickerInk := javaSectionBetween(t, string(viewTreeSrc), "        private boolean updateInk()", "        private void buildSegments()")

	dir := t.TempDir()
	writeJava := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Minimal Android SDK stubs for JVM compilation of Appearance.java + extracted helpers.
	writeJava("android/R.java", `package android;
public final class R {
    public static final class attr {
        public static final int state_checked = 16842912;
    }
}
`)
	writeJava("android/content/res/Configuration.java", `package android.content.res;
public class Configuration {
    public static final int UI_MODE_NIGHT_MASK = 0x30;
    public static final int UI_MODE_NIGHT_NO = 0x10;
    public static final int UI_MODE_NIGHT_YES = 0x20;
    public int uiMode = UI_MODE_NIGHT_NO;
}
`)
	writeJava("android/content/res/Resources.java", `package android.content.res;
public class Resources {
    public Configuration config = new Configuration();
    public Configuration getConfiguration() { return config; }
}
`)
	writeJava("android/content/Context.java", `package android.content;
import android.content.res.Resources;
public class Context {
    public final Resources resources = new Resources();
    public Resources getResources() { return resources; }
}
`)
	writeJava("android/content/res/ColorStateList.java", `package android.content.res;
public class ColorStateList {
    public final int defaultColor;
    public ColorStateList(int[][] states, int[] colors) { this.defaultColor = colors.length > 0 ? colors[0] : 0; }
    public static ColorStateList valueOf(int color) { return new ColorStateList(new int[0][0], new int[]{color}); }
    public ColorStateList withAlpha(int alpha) { return this; }
    public int getDefaultColor() { return defaultColor; }
    public int getColorForState(int[] stateSet, int fallback) { return defaultColor; }
}
`)
	writeJava("android/graphics/Color.java", `package android.graphics;
public class Color {
    public static final int WHITE = 0xffffffff;
    public static final int BLACK = 0xff000000;
    public static int alpha(int c) { return (c >>> 24) & 0xff; }
    public static int red(int c) { return (c >>> 16) & 0xff; }
    public static int green(int c) { return (c >>> 8) & 0xff; }
    public static int blue(int c) { return c & 0xff; }
    public static int argb(int a, int r, int g, int b) {
        return ((a & 0xff) << 24) | ((r & 0xff) << 16) | ((g & 0xff) << 8) | (b & 0xff);
    }
    public static int parseColor(String hex) {
        if (hex == null || !hex.startsWith("#") || hex.length() != 7) throw new IllegalArgumentException(hex);
        int rgb = Integer.parseInt(hex.substring(1), 16);
        return 0xff000000 | rgb;
    }
}
`)
	writeJava("android/graphics/Rect.java", `package android.graphics;
public class Rect {
    public int left, top, right, bottom;
    public Rect(int l, int t, int r, int b) { left = l; top = t; right = r; bottom = b; }
    public int width() { return right - left; }
    public int height() { return bottom - top; }
}
`)
	writeJava("android/graphics/ColorFilter.java", `package android.graphics; public class ColorFilter {}`)
	writeJava("android/graphics/PixelFormat.java", `package android.graphics; public class PixelFormat { public static final int TRANSLUCENT = -3; }`)
	writeJava("android/graphics/Path.java", `package android.graphics; public class Path { public void moveTo(float x, float y) {} public void lineTo(float x, float y) {} }`)
	writeJava("android/graphics/Paint.java", `package android.graphics;
public class Paint {
    public static final int ANTI_ALIAS_FLAG = 1;
    public enum Style { STROKE, FILL }
    public enum Cap { ROUND }
    public enum Join { ROUND }
    private int color;
    public Paint(int flags) {}
    public void setColor(int c) { this.color = c; }
    public int getColor() { return color; }
    public void setStyle(Style s) {}
    public void setStrokeWidth(float w) {}
    public void setStrokeCap(Cap c) {}
    public void setStrokeJoin(Join j) {}
    public void setAlpha(int a) {}
    public void setColorFilter(ColorFilter f) {}
}
`)
	writeJava("android/graphics/Canvas.java", `package android.graphics;
public class Canvas {
    public int save() { return 0; }
    public void restore() {}
    public void restoreToCount(int n) {}
    public void translate(float x, float y) {}
    public void scale(float x, float y) {}
    public void rotate(float d, float px, float py) {}
    public void drawPath(Path p, Paint paint) {}
    public void drawCircle(float x, float y, float r, Paint paint) {}
    public void drawRoundRect(float l, float t, float r, float b, float rx, float ry, Paint paint) {}
    public void drawArc(float l, float t, float r, float b, float s, float sw, boolean u, Paint paint) {}
}
`)
	writeJava("android/graphics/Typeface.java", `package android.graphics;
public class Typeface {
    public static final int NORMAL = 0;
    public static final int BOLD = 1;
    public static Typeface create(String family, int style) { return new Typeface(); }
}
`)
	writeJava("android/graphics/drawable/Drawable.java", `package android.graphics.drawable;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.Rect;
public abstract class Drawable {
    private Rect bounds = new Rect(0, 0, 0, 0);
    public void setBounds(int l, int t, int r, int b) { bounds = new Rect(l, t, r, b); }
    public Rect getBounds() { return bounds; }
    public int[] getState() { return new int[0]; }
    public void invalidateSelf() {}
    public void setTint(int color) {}
    public void setTintList(ColorStateList tint) {}
    public abstract void draw(Canvas canvas);
    public abstract void setAlpha(int alpha);
    public abstract void setColorFilter(ColorFilter filter);
    public abstract int getOpacity();
}
`)
	writeJava("android/graphics/drawable/GradientDrawable.java", `package android.graphics.drawable;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
public class GradientDrawable extends Drawable {
    public int fillColor;
    public float cornerRadius;
    public int strokeWidth;
    public int strokeColor;
    public void setColor(int color) { this.fillColor = color; }
    public void setCornerRadius(float radius) { this.cornerRadius = radius; }
    public void setStroke(int width, int color) { this.strokeWidth = width; this.strokeColor = color; }
    @Override public void draw(Canvas canvas) {}
    @Override public void setAlpha(int alpha) {}
    @Override public void setColorFilter(ColorFilter filter) {}
    @Override public int getOpacity() { return 0; }
}
`)
	writeJava("android/graphics/drawable/RippleDrawable.java", `package android.graphics.drawable;
import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
public class RippleDrawable extends Drawable {
    public final Drawable content;
    public RippleDrawable(ColorStateList color, Drawable content, Drawable mask) { this.content = content; }
    @Override public void draw(Canvas canvas) {}
    @Override public void setAlpha(int alpha) {}
    @Override public void setColorFilter(ColorFilter filter) {}
    @Override public int getOpacity() { return 0; }
}
`)
	writeJava("android/view/View.java", `package android.view;
import android.content.res.ColorStateList;
import android.graphics.drawable.Drawable;
public class View {
    public View parent;
    private Drawable background;
    public int padL, padT, padR, padB;
    public ColorStateList bgTint;
    public View getParent() { return parent; }
    public void setBackground(Drawable d) { this.background = d; }
    public Drawable getBackground() { return background; }
    public void setBackgroundTintList(ColorStateList list) { this.bgTint = list; }
    public void setPadding(int l, int t, int r, int b) { padL = l; padT = t; padR = r; padB = b; }
    public int getPaddingLeft() { return padL; }
    public int getPaddingTop() { return padT; }
    public int getPaddingRight() { return padR; }
    public int getPaddingBottom() { return padB; }
}
`)
	writeJava("android/widget/TextView.java", `package android.widget;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.view.View;
public class TextView extends View {
    public String text = "";
    public int textColor;
    public int hintColor;
    public int highlightColor;
    private Drawable[] compound = new Drawable[4];
    private Drawable[] compoundRel = new Drawable[4];
    public void setText(CharSequence t) { this.text = t == null ? "" : t.toString(); }
    public CharSequence getText() { return text; }
    public void setTextColor(int c) { this.textColor = c; }
    public void setHintTextColor(int c) { this.hintColor = c; }
    public void setHighlightColor(int c) { this.highlightColor = c; }
    public void setCompoundDrawables(Drawable l, Drawable t, Drawable r, Drawable b) { compound = new Drawable[]{l, t, r, b}; }
    public Drawable[] getCompoundDrawables() { return compound; }
    public void setCompoundDrawablesRelative(Drawable s, Drawable t, Drawable e, Drawable b) { compoundRel = new Drawable[]{s, t, e, b}; }
    public Drawable[] getCompoundDrawablesRelative() { return compoundRel; }
    public void setIncludeFontPadding(boolean include) {}
    public void setLineSpacing(float add, float mult) {}
    public void setTextSize(float size) {}
    public void setTypeface(Typeface tf) {}
}
`)
	writeJava("android/widget/EditText.java", `package android.widget;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.drawable.Drawable;
public class EditText extends TextView {
    public static final class StockDrawable extends Drawable {
        @Override public void draw(Canvas canvas) {}
        @Override public void setAlpha(int alpha) {}
        @Override public void setColorFilter(ColorFilter filter) {}
        @Override public int getOpacity() { return 0; }
    }
    public EditText() {
        setBackground(new StockDrawable());
        setPadding(4, 4, 4, 4);
    }
}
`)
	writeJava("android/widget/CheckBox.java", `package android.widget;
import android.content.res.ColorStateList;
public class CheckBox extends TextView { public void setButtonTintList(ColorStateList l) {} }
`)
	writeJava("android/widget/Switch.java", `package android.widget;
import android.content.res.ColorStateList;
public class Switch extends TextView {
    public boolean checked;
    public void setChecked(boolean c) { this.checked = c; }
    public void setThumbTintList(ColorStateList l) {}
    public void setTrackTintList(ColorStateList l) {}
}
`)
	writeJava("android/widget/Button.java", `package android.widget;
public class Button extends TextView {}
`)
	writeJava("android/widget/ProgressBar.java", `package android.widget;
import android.content.res.ColorStateList;
import android.view.View;
public class ProgressBar extends View { public void setProgressTintList(ColorStateList l) {} }
`)
	writeJava("android/widget/SeekBar.java", `package android.widget;
import android.content.res.ColorStateList;
public class SeekBar extends ProgressBar { public void setThumbTintList(ColorStateList l) {} }
`)
	writeJava("org/json/JSONObject.java", `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject put(String k, Object v) { map.put(k, v); return this; }
    public boolean has(String k) { return map.containsKey(k); }
    public Iterator<String> keys() { return map.keySet().iterator(); }
    public String optString(String k) { return optString(k, ""); }
    public String optString(String k, String fb) {
        Object v = map.get(k);
        return v == null ? fb : String.valueOf(v);
    }
    public boolean optBoolean(String k) {
        Object v = map.get(k);
        return v instanceof Boolean && (Boolean) v;
    }
    public JSONObject optJSONObject(String k) {
        Object v = map.get(k);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONArray optJSONArray(String k) {
        Object v = map.get(k);
        return v instanceof JSONArray ? (JSONArray) v : null;
    }
    @Override public String toString() { return map.toString(); }
}
`)
	writeJava("org/json/JSONArray.java", `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> list = new ArrayList<>();
    public JSONArray put(Object v) { list.add(v); return this; }
    public int length() { return list.size(); }
    public JSONObject optJSONObject(int i) {
        return i >= 0 && i < list.size() && list.get(i) instanceof JSONObject ? (JSONObject) list.get(i) : null;
    }
}
`)

	// Real Appearance.java unchanged.
	writeJava("dev/gofastr/nativeui/Appearance.java", string(appearanceSrc))

	// Real GofastrActivity theme/contrast/form helpers and Frame.adoptEditor wired into a lightweight JVM host.
	writeJava("dev/gofastr/nativeui/JSON.java", `package dev.gofastr.nativeui;
import java.util.*;
import org.json.JSONObject;
final class JSON {
    static Map<String, String> values(JSONObject obj) {
        Map<String, String> out = new LinkedHashMap<>();
        if (obj == null) return out;
        Iterator<String> it = obj.keys();
        while (it.hasNext()) {
            String k = it.next();
            out.put(k, obj.optString(k));
        }
        return out;
    }
}
`)
	writeJava("dev/gofastr/nativeui/FormControls.java", `package dev.gofastr.nativeui;
final class FormControls {
    interface FieldControl { void setValue(String v); }
    interface SecureTextControl {}
}
`)
	writeJava("dev/gofastr/nativeui/GofastrActivity.java", `package dev.gofastr.nativeui;
import android.graphics.Color;
import android.view.View;
import android.widget.Button;
import android.widget.EditText;
import android.widget.Switch;
import java.util.*;
import org.json.JSONArray;
import org.json.JSONObject;
public class GofastrActivity {
    boolean systemDark = false;
    JSONObject currentTheme;
    JSONObject buildingTheme;
    public int dp(int size) { return size; }
    public boolean dark() { return systemDark; }
    JSONObject activeTheme() {
        if (buildingTheme != null) return buildingTheme;
        return currentTheme;
    }
    boolean hasThemeSolidBackground() {
        JSONObject theme = activeTheme();
        if (theme == null) return false;
        JSONObject bg = theme.optJSONObject("background");
        return bg != null && !bg.optString("solidHex", "").isEmpty();
    }
`+activityHelpers+activityThemeBg+activityColors+`
    final class Frame {
        boolean retired, updating;
        long revision;
        JSONObject screen, editor;
        String lastStatus = "";
        final Map<String, String> values = new LinkedHashMap<>();
        final Map<String, View> controls = new LinkedHashMap<>();
        final Map<String, JSONObject> fieldDefs = new LinkedHashMap<>();
        final Map<String, FormControls.FieldControl> fieldControls = new LinkedHashMap<>();
        final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();
        void status(String msg) { lastStatus = msg; }
`+activityAdoptEditor+`
    }
}
`)

	// Real ViewTree input styling, picker ink, and style restoration pipeline.
	writeJava("dev/gofastr/nativeui/ViewTree.java", `package dev.gofastr.nativeui;
import android.content.Context;
import android.graphics.Color;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.view.View;
import android.widget.EditText;
import android.widget.TextView;
import java.util.*;
import org.json.JSONObject;

final class ViewTree {
    final Context context;
    JSONObject currentTheme;
    MountedNode rootMounted;

    ViewTree(Context context) { this.context = context; }

    static final class TextInputControl {
        final EditText edit = new EditText();
    }

    final class PickerControl {
        int configured;
        int ink;
        boolean inkChanged;
        void configure(JSONObject node) {
            configured++;
            inkChanged = updateInk();
        }
`+pickerInk+`
    }

    static final class MountedNode {
        final String kind;
        JSONObject node;
        final View view;
        TextInputControl textInput;
        PickerControl picker;
        Drawable nativeBackground;
        int[] nativePadding;
        final List<MountedNode> children = new ArrayList<>();
        MountedNode(String kind, JSONObject node, View view) { this.kind = kind; this.node = node; this.view = view; }
        View contentView() { return view; }
    }

    private int dp(double value) { return (int) Math.round(value); }
    private void applyTypography(TextView tv, JSONObject typo) {
        if (typo == null || typo.optString("colorHex", "").isEmpty()) {
            applyDefaultEditTextInk(tv);
        }
    }
    void applyStyleAndGestures(MountedNode mounted, JSONObject node) {
        View view = mounted.contentView();
        JSONObject style = node.optJSONObject("style");
        if (style == null) {
            view.setBackground(mounted.nativeBackground);
            if (mounted.nativePadding != null) {
                int[] p = mounted.nativePadding;
                view.setPadding(p[0], p[1], p[2], p[3]);
            }
        }
    }

    MountedNode mountTextInput(JSONObject node) {
        TextInputControl input = new TextInputControl();
        MountedNode mounted = new MountedNode("text-input", node, input.edit);
        mounted.textInput = input;
        applyTextInputChrome(mounted, input.edit, node.optJSONObject("typography"));
        rememberNativeLook(mounted);
        applyTypography(input.edit, node.optJSONObject("typography"));
        applyStyleAndGestures(mounted, node);
        return mounted;
    }

    void patchTextInput(MountedNode m, JSONObject next) {
        m.node = next;
        applyTextInputChrome(m, m.textInput.edit, next.optJSONObject("typography"));
        applyTypography(m.textInput.edit, next.optJSONObject("typography"));
        applyStyleAndGestures(m, next);
    }

    void restyleAll() {
        restyleTextInputs(rootMounted);
    }

`+viewTreeParse+viewTreeRemember+viewTreeInk+viewTreeChrome+`
}
`)

	writeJava("dev/gofastr/nativeui/ThemeControlsFixture.java", `package dev.gofastr.nativeui;
import android.content.Context;
import android.content.res.ColorStateList;
import android.content.res.Configuration;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.view.View;
import android.widget.EditText;
import android.widget.TextView;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public final class ThemeControlsFixture {
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static JSONObject theme(String appearance, String solidHex, String accentHex) {
        JSONObject t = new JSONObject();
        if (appearance != null && !appearance.isEmpty()) t.put("appearance", appearance);
        if (solidHex != null && !solidHex.isEmpty()) t.put("background", new JSONObject().put("solidHex", solidHex));
        if (accentHex != null && !accentHex.isEmpty()) t.put("accentHex", accentHex);
        return t;
    }

    public static void main(String[] args) {
        GofastrActivity host = new GofastrActivity();
        Appearance appearance = new Appearance(host);

        // 1. effectiveDark infers dark/light from solidHex when appearance is omitted.
        host.systemDark = false;
        host.currentTheme = theme("", "#0b0e14", "#6366f1");
        check(host.effectiveDark(), "dark solidHex without appearance must infer dark even in system light mode");
        check(host.accent() == 0xff6366f1, "accent() must use accentHex");
        check(appearance.surface() == 0xff1f2127, "dark surface delta (+8%) = " + Integer.toHexString(appearance.surface()));
        check(appearance.border() == 0xff32353a, "dark border delta (+16%) = " + Integer.toHexString(appearance.border()));
        int darkPill = appearance.selectedPill();
        check(darkPill != 0xff433721 && darkPill != 0xfff5e7cc && darkPill != appearance.surface(),
            "dark selectedPill must be theme-derived, got " + Integer.toHexString(darkPill));

        host.systemDark = true;
        host.currentTheme = theme("", "#ffffff", "#0066cc");
        check(!host.effectiveDark(), "light solidHex without appearance must infer light even in system dark mode");
        check(appearance.surface() == 0xfff7f7f7, "light surface delta (-3%) = " + Integer.toHexString(appearance.surface()));
        check(appearance.border() == 0xffd1d1d1, "light border delta (-18%) = " + Integer.toHexString(appearance.border()));
        int lightPill = appearance.selectedPill();
        check(lightPill != 0xff433721 && lightPill != 0xfff5e7cc && lightPill != appearance.surface(),
            "light selectedPill must be theme-derived, got " + Integer.toHexString(lightPill));

        // Explicit appearance overrides solidHex luminance.
        host.currentTheme = theme("light", "#0b0e14", "");
        check(!host.effectiveDark(), "explicit light appearance must override dark solidHex");
        host.currentTheme = theme("dark", "#ffffff", "");
        check(host.effectiveDark(), "explicit dark appearance must override light solidHex");

        // 2. onAccent() uses WCAG relative luminance contrast ratio (not gamma luma < 0.5).
        check(GofastrActivity.onAccentColor(0xff0a84ff) == 0xff1c1917, "#0a84ff has higher contrast with dark ink");
        check(GofastrActivity.onAccentColor(0xffef4444) == 0xff1c1917, "#ef4444 has higher contrast with dark ink");
        check(GofastrActivity.onAccentColor(0xffffcc68) == 0xff1c1917, "#ffcc68 has higher contrast with dark ink");
        check(GofastrActivity.onAccentColor(0xff1d4ed8) == 0xffffffff, "#1d4ed8 has higher contrast with white ink");
        check(GofastrActivity.onAccentColor(0xff111827) == 0xffffffff, "#111827 has higher contrast with white ink");
        host.currentTheme = theme("dark", "#0b0e14", "#0a84ff");
        check(appearance.onAccent() == 0xff1c1917, "appearance.onAccent() must select dark ink for #0a84ff");
        host.currentTheme = theme("dark", "#0b0e14", "#1d4ed8");
        check(appearance.onAccent() == 0xffffffff, "appearance.onAccent() must select white ink for #1d4ed8");

        // 3. buildingTheme overrides currentTheme while building a form.
        host.systemDark = false;
        host.currentTheme = theme("light", "#ffffff", "#0066cc");
        host.buildingTheme = theme("dark", "#0b0e14", "#6366f1");
        check(host.effectiveDark(), "buildingTheme must take precedence over currentTheme during form build");
        check(host.accent() == 0xff6366f1, "buildingTheme accent must take precedence");
        host.buildingTheme = null;
        check(!host.effectiveDark(), "clearing buildingTheme restores currentTheme");

        // 4. Symbol.setTint / setTintList + scoped refresh(scope) without bleeding to parent.
        View parentRoot = new View();
        View modalRoot = new View();
        TextView parentSelect = new TextView();
        parentSelect.parent = parentRoot;
        Drawable chevron = appearance.icon("down", host.muted(), 18);
        parentSelect.setCompoundDrawablesRelative(null, null, chevron, null);
        appearance.apply(parentSelect, Appearance.Tone.OUTLINE);
        check(parentSelect.textColor == 0xff24231f, "parent starts light");

        TextView modalInput = new TextView();
        modalInput.parent = modalRoot;
        host.buildingTheme = theme("dark", "#0b0e14", "#6366f1");
        appearance.apply(modalInput, Appearance.Tone.INPUT);
        appearance.refresh(modalRoot);
        host.buildingTheme = null;
        check(modalInput.textColor == 0xffeeeae3, "modal input is dark");
        check(parentSelect.textColor == 0xff24231f, "modal refresh must not bleed onto parent screen");

        // Refreshing parent under dark theme tints relative Symbol chevron via setTint.
        host.currentTheme = theme("dark", "#0b0e14", "#6366f1");
        appearance.refresh(parentRoot);
        check(parentSelect.textColor == 0xffeeeae3, "parent select updated to dark ink");
        chevron.setTintList(ColorStateList.valueOf(0xff123456));
        check(((Appearance.Symbol) chevron).color() == 0xff123456, "Symbol.setTintList must update paint color");
        chevron.setTint(0xffa8a49c);
        check(((Appearance.Symbol) chevron).color() == 0xffa8a49c, "Symbol.setTint must update paint color");

        // 5. form.style == "document" vs non-document prose rule.
        JSONObject docForm = new JSONObject().put("style", "document");
        JSONObject plainForm = new JSONObject();
        JSONObject groupedForm = new JSONObject().put("style", "grouped");
        JSONObject multilineField = new JSONObject().put("kind", "multiline");
        JSONObject titleField = new JSONObject().put("kind", "text").put("style", "title");
        JSONObject bodyField = new JSONObject().put("kind", "text").put("style", "body");
        JSONObject detailField = new JSONObject().put("kind", "text").put("style", "detail");
        check(GofastrActivity.isDocumentProseField(docForm, multilineField), "document multiline is borderless prose");
        check(GofastrActivity.isDocumentProseField(docForm, titleField), "document title is borderless prose");
        check(GofastrActivity.isDocumentProseField(docForm, bodyField), "document body is borderless prose");
        check(!GofastrActivity.isDocumentProseField(docForm, detailField), "document detail is NOT borderless prose");
        check(!GofastrActivity.isDocumentProseField(plainForm, multilineField), "non-document multiline must NOT be borderless");
        check(!GofastrActivity.isDocumentProseField(plainForm, titleField), "non-document title must NOT be borderless");
        check(!GofastrActivity.isDocumentProseField(plainForm, bodyField), "non-document body must NOT be borderless");
        check(!GofastrActivity.isDocumentProseField(groupedForm, multilineField), "grouped multiline must NOT be borderless");

        // 6. ViewTree text-input applyTextInputChrome survives applyStyleAndGestures on mount, patch, and theme/night-mode change.
        Context ctx = new Context();
        ctx.resources.config.uiMode = Configuration.UI_MODE_NIGHT_NO;
        ViewTree vt = new ViewTree(ctx);
        vt.currentTheme = theme("dark", "#0b0e14", "#6366f1");
        JSONObject node = new JSONObject().put("kind", "text-input");
        ViewTree.MountedNode mounted = vt.mountTextInput(node);
        vt.rootMounted = mounted;
        EditText edit = mounted.textInput.edit;
        check(edit.getBackground() instanceof GradientDrawable, "mounted text-input must keep themed GradientDrawable (not stock background)");
        GradientDrawable mountedBg = (GradientDrawable) edit.getBackground();
        check(mountedBg.fillColor == 0xff1f2127, "mounted dark surface = " + Integer.toHexString(mountedBg.fillColor));
        check(mountedBg.strokeColor == 0xff32353a, "mounted dark border = " + Integer.toHexString(mountedBg.strokeColor));
        check(edit.padL == 12 && edit.padT == 10 && edit.padR == 12 && edit.padB == 10, "mounted text-input padding preserved");
        check(edit.textColor == 0xffeeeae3, "mounted dark text ink");

        // Patch under light theme: background & padding survive applyStyleAndGestures.
        vt.currentTheme = theme("light", "#ffffff", "#0066cc");
        vt.patchTextInput(mounted, new JSONObject().put("kind", "text-input").put("value", "Updated"));
        check(edit.getBackground() instanceof GradientDrawable, "patched text-input must keep themed GradientDrawable");
        GradientDrawable patchedBg = (GradientDrawable) edit.getBackground();
        check(patchedBg.fillColor == 0xfff7f7f7, "patched light surface = " + Integer.toHexString(patchedBg.fillColor));
        check(patchedBg.strokeColor == 0xffd1d1d1, "patched light border = " + Integer.toHexString(patchedBg.strokeColor));
        check(edit.padL == 12 && edit.padT == 10, "patched padding preserved");
        check(edit.textColor == 0xff24231f, "patched light text ink");

        // Theme change (dark solidHex with empty appearance) without node JSON change restyles mounted text-input.
        vt.currentTheme = theme("", "#0b0e14", "#6366f1");
        ViewTree.PickerControl themedPicker = vt.new PickerControl();
        vt.rootMounted.picker = themedPicker;
        vt.restyleAll();
        check(themedPicker.configured == 1, "a theme change must recolor a mounted picker");
        check(themedPicker.inkChanged && themedPicker.ink == 0xffeeeae3,
            "dark canvas in system light mode must store light picker text");
        GradientDrawable restyledBg = (GradientDrawable) edit.getBackground();
        check(restyledBg.fillColor == 0xff1f2127, "restyled dark solidHex surface = " + Integer.toHexString(restyledBg.fillColor));
        check(restyledBg.strokeColor == 0xff32353a, "restyled dark solidHex border = " + Integer.toHexString(restyledBg.strokeColor));
        check(edit.textColor == 0xffeeeae3, "applyDefaultEditTextInk unified with isThemeDark for dark solidHex");

        ctx.resources.config.uiMode = Configuration.UI_MODE_NIGHT_YES;
        vt.currentTheme = theme("", "#ffffff", "#0066cc");
        vt.restyleAll();
        check(themedPicker.inkChanged && themedPicker.ink == 0xff24231f,
            "light canvas in system dark mode must store dark picker text");
        vt.restyleAll();
        check(!themedPicker.inkChanged && themedPicker.ink == 0xff24231f,
            "the same picker ink must not trigger a rebuild");

        // System night mode flip with nil theme restyles mounted text-input.
        vt.currentTheme = null;
        ctx.resources.config.uiMode = Configuration.UI_MODE_NIGHT_YES;
        vt.restyleAll();
        GradientDrawable nightBg = (GradientDrawable) edit.getBackground();
        check(nightBg.fillColor == 0xff262522 && edit.textColor == 0xffeeeae3, "system night mode restyle");

        // 7. Combobox filtering, optional clear, and display label resolution.
        JSONArray comboOptions = new JSONArray()
            .put(new JSONObject().put("value", "proj-alpha").put("label", "Alpha Launch"))
            .put(new JSONObject().put("value", "proj-beta").put("label", "Beta Migration"))
            .put(new JSONObject().put("value", "ops-old").put("label", "Old Archive").put("disabled", true));
        check(GofastrActivity.filterComboboxOptions(comboOptions, "").size() == 3, "empty query returns all combobox options");
        check(GofastrActivity.filterComboboxOptions(comboOptions, "   ").size() == 3, "whitespace query returns all combobox options");
        List<JSONObject> byLabel = GofastrActivity.filterComboboxOptions(comboOptions, "MIGRA");
        check(byLabel.size() == 1 && "proj-beta".equals(byLabel.get(0).optString("value")), "case-insensitive label filter");
        List<JSONObject> byValue = GofastrActivity.filterComboboxOptions(comboOptions, "PROJ-ALPHA");
        check(byValue.size() == 1 && "Alpha Launch".equals(byValue.get(0).optString("label")), "case-insensitive value filter");
        check(GofastrActivity.filterComboboxOptions(comboOptions, "no-such-item").isEmpty(), "unmatched query returns empty list");

        JSONObject optionalCombo = new JSONObject()
            .put("key", "project").put("label", "Project").put("kind", "combobox")
            .put("placeholder", "Search projects…").put("options", comboOptions);
        JSONObject requiredCombo = new JSONObject()
            .put("key", "owner").put("label", "Owner").put("kind", "combobox")
            .put("required", true).put("options", comboOptions);
        check(GofastrActivity.canClearCombobox(optionalCombo, "proj-alpha"), "optional non-empty combobox can clear");
        check(!GofastrActivity.canClearCombobox(optionalCombo, ""), "empty optional combobox does not offer clear");
        check(!GofastrActivity.canClearCombobox(requiredCombo, "proj-alpha"), "required combobox cannot clear");
        check("Beta Migration".equals(GofastrActivity.pickerDisplayLabel(optionalCombo, "proj-beta")), "display label resolves selected option");
        check("Search projects…".equals(GofastrActivity.pickerDisplayLabel(optionalCombo, "")), "display label falls back to placeholder");
        check("Choose…".equals(GofastrActivity.pickerDisplayLabel(requiredCombo, "")), "display label falls back to Choose… without placeholder");
        check("Alpha Launch, selected".equals(GofastrActivity.comboboxOptionDescription("Alpha Launch", true)), "selected combobox option includes TalkBack selected state");
        check("Beta Migration".equals(GofastrActivity.comboboxOptionDescription("Beta Migration", false)), "unselected combobox option omits selected suffix");

        // 8. Frame.adoptEditor restores display labels (not raw values) on select and combobox buttons.
        GofastrActivity.Frame frame = host.new Frame();
        JSONObject selectDef = new JSONObject()
            .put("key", "team").put("label", "Team").put("kind", "select")
            .put("options", new JSONArray()
                .put(new JSONObject().put("value", "eng").put("label", "Engineering"))
                .put(new JSONObject().put("value", "ops").put("label", "Operations")));
        JSONObject dateDef = new JSONObject().put("key", "due").put("label", "Due").put("kind", "date");
        android.widget.Button selectBtn = new android.widget.Button();
        android.widget.Button comboBtn = new android.widget.Button();
        android.widget.Button dateBtn = new android.widget.Button();
        frame.controls.put("team", selectBtn);
        frame.controls.put("project", comboBtn);
        frame.controls.put("due", dateBtn);
        frame.fieldDefs.put("team", selectDef);
        frame.fieldDefs.put("project", optionalCombo);
        frame.fieldDefs.put("due", dateDef);
        frame.values.put("team", "eng");
        frame.values.put("project", "proj-alpha");
        frame.values.put("due", "2026-12-01");
        frame.screen = new JSONObject().put("form", new JSONObject());
        JSONObject restoreReply = new JSONObject().put("editor", new JSONObject()
            .put("values", new JSONObject()
                .put("team", "ops")
                .put("project", "proj-beta")
                .put("due", "2026-12-20")));
        frame.adoptEditor(restoreReply, 0);
        check("Operations".equals(selectBtn.text), "adoptEditor must restore select option label, got: " + selectBtn.text);
        check("Beta Migration".equals(comboBtn.text), "adoptEditor must restore combobox option label, got: " + comboBtn.text);
        check("2026-12-20".equals(dateBtn.text), "adoptEditor keeps raw text for non-picker buttons, got: " + dateBtn.text);
        JSONObject clearReply = new JSONObject().put("editor", new JSONObject()
            .put("values", new JSONObject().put("project", "")));
        frame.adoptEditor(clearReply, 0);
        check("Search projects…".equals(comboBtn.text), "adoptEditor empty combobox restores placeholder, got: " + comboBtn.text);

        System.out.println("PASS");
    }
}
`)

	// Symbol is private; read its color reflectively.
	fixturePath := filepath.Join(dir, "dev/gofastr/nativeui/ThemeControlsFixture.java")
	fixtureBytes, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	fixedFixture := strings.ReplaceAll(string(fixtureBytes),
		"((Appearance.Symbol) chevron).color()",
		"((Integer) chevron.getClass().getDeclaredMethod(\"color\").invoke(chevron)).intValue()")
	fixedFixture = strings.Replace(fixedFixture, "public static void main(String[] args) {", "public static void main(String[] args) throws Exception {", 1)
	if err := os.WriteFile(fixturePath, []byte(fixedFixture), 0o600); err != nil {
		t.Fatal(err)
	}

	var javaFiles []string
	err = filepath.Walk(dir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !info.IsDir() && strings.HasSuffix(path, ".java") {
			javaFiles = append(javaFiles, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	outDir := filepath.Join(dir, "classes")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	compileArgs := append([]string{"-d", outDir}, javaFiles...)
	if out, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	out, err := exec.Command(java, "-cp", outDir, "dev.gofastr.nativeui.ThemeControlsFixture").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("ThemeControlsFixture failed: %v\n%s", err, out)
	}
}
