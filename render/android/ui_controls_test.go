//gofastr:test-reads nativeui/screen.go
//gofastr:test-reads render/android/testdata/ActionOpenChecks.java

package android_test

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAndroidThemeFormControlsContracts(t *testing.T) {
	t.Parallel()
	viewTree := readAndroidSrc(t, "ViewTree.java")
	mountCase := javaSectionBetween(t, viewTree, `            case "text-input": {`, `            case "slider": {`)
	chromeIdx, rememberIdx := strings.Index(mountCase, "applyTextInputChrome("), strings.Index(mountCase, "rememberNativeLook(mounted);")
	if chromeIdx < 0 || rememberIdx < 0 || chromeIdx > rememberIdx {
		t.Fatalf("ViewTree buildMountedNode text-input must call applyTextInputChrome before rememberNativeLook:\n%s", mountCase)
	}
	assertContainsAll(t, "ViewTree.java theme/form", viewTree,
		"mounted.nativeBackground = chrome;",
		"mounted.nativePadding = new int[] { hPad, vPad, hPad, vPad };",
		"if (themeChanged) {\n                    restyleTextInputs(rootMounted);",
	)
	picker := javaSectionBetween(t, viewTree, "    private final class PickerControl {", "    private static int contrastInk(")
	assertContainsAll(t, "ViewTree.PickerControl", picker, "rebuild |= updateInk();", "contrastInk(tint), ink }", "setTextColor(ink)")

	activity := readAndroidSrc(t, "GofastrActivity.java")
	buildSection := javaSectionBetween(t, activity, "        void build() {", "        void scheduleRefresh() {")
	assertContainsAll(t, "GofastrActivity.Frame.build", buildSection,
		`buildingTheme = screen == null ? null : screen.optJSONObject("theme");`,
		"buildingTheme = previousTheme;",
		"addPanel(details,detailsToggle);",
		"addPanel(filterControls,filtersButton);",
	)
	assertNotContainsAny(t, "GofastrActivity hardcoded amber", activity, "0xff433721", "0xfff5e7cc")
	assertContainsAll(t, "GofastrActivity controls", activity,
		"appearance.selectedPill()",
		`select.setCompoundDrawablesRelative(null,null,appearance.icon("down",muted(),18),null);`,
		`else if(kind.equals("combobox"))`,
		`showComboboxDialog(field,key,(Button)v,filter)`,
	)
	assertContainsAll(t, "showFieldErrors", javaSectionBetween(t, activity, "        void showFieldErrors(", "        void addField("),
		"fieldErrors.show(message,texts);", "status(fieldErrors.status());", "scroll.announceForAccessibility(fieldErrors.spoken());",
		"if(parent==panel)return true;", "return panel.getVisibility()==View.VISIBLE;", "toggle.callOnClick();",
	)
	assertContainsAll(t, "addField", javaSectionBetween(t, activity, "        void addField(", "        void showComboboxDialog("),
		`identify(control,"native.field."+key,error);`, "target.addView(error,",
		"error.setText(message);error.setVisibility(message.isEmpty()?View.GONE:View.VISIBLE);",
		"showError=fieldControls.get(key)::setError;",
		"            } else showError=fieldControls.get(key)::setError;\n            fieldErrors.put(key,new FieldErrors.Field() {",
		"panels.open(control);", "control.requestRectangleOnScreen(",
	)
	assertContainsAll(t, "changed", javaSectionBetween(t, activity, "        void changed(", "        void secureChanged("), "fieldErrors.clear(key);")
	assertContainsAll(t, "identify", javaSectionBetween(t, activity, "    static void identify(View view,String id,TextView error)", "    public static void identify("),
		"info.setContentInvalid(invalid);info.setError(invalid?error.getText():null);")
	assertContainsAll(t, "showComboboxDialog", javaSectionBetween(t, activity, "        void showComboboxDialog(", "        void adoptEditor("),
		`if(retired || field==null || field.optBoolean("disabled")) return;`, `comboboxDialog=dialog;`,
		`"Clear selection"`, `"No matches"`, `emptyView.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);`,
		`if(retired || optDisabled) return;`, `item.setEnabled(!optDisabled);`, `item.setSelected(isSelected);`,
		`item.setContentDescription(comboboxOptionDescription(optLabel,isSelected));`,
	)
	assertContainsAll(t, "adoptEditor", javaSectionBetween(t, activity, "        void adoptEditor(", "        private Grids.Host gridHost()"),
		`if("select".equals(defKind) || "combobox".equals(defKind)) ((Button)control).setText(pickerDisplayLabel(def,e.getValue()));`)
	assertContainsAll(t, "syncComposerBar", javaSectionBetween(t, activity, "        void syncComposerBar(JSONObject composer) {", "        void reconcileComponents() {"),
		"composerDivider = null;")
	assertContainsAll(t, "Frame.dispose", javaSectionBetween(t, activity, "        void dispose() {", "\n    }"),
		"composerDivider=null;", "if(comboboxDialog!=null){comboboxDialog.dismiss();comboboxDialog=null;}")
	assertContainsAll(t, "syncDisplayRoot", javaSectionBetween(t, activity, "    private void syncDisplayRoot(Frame frame) {", "    private void show(Frame frame) {"),
		"applyModalScreenTheme(frame);")
	assertContainsAll(t, "applyModalScreenTheme", javaSectionBetween(t, activity, "    private void applyModalScreenTheme(Frame frame) {", "    private void systemBars() {"),
		"appearance.refresh(modalScope);")
}

func TestAndroidThemeFormControlsJVM(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	activitySrc := readAndroidSrc(t, "GofastrActivity.java")
	viewTreeSrc := readAndroidSrc(t, "ViewTree.java")
	activityHelpers := javaSectionBetween(t, activitySrc, "    static boolean isDarkColor(int color) {", "    private static boolean isFullBleed(")
	activityThemeBg := javaSectionBetween(t, activitySrc, "    private int themeBackgroundColor(", "    private void applyScreenTheme(")
	activityColors := javaSectionBetween(t, activitySrc, "    public int ink(){", "    public LinearLayout column(){")
	activityAdoptEditor := javaSectionBetween(t, activitySrc, "        void adoptEditor(", "        private Grids.Host gridHost()")
	viewTreeChrome := javaSectionBetween(t, viewTreeSrc, "    private String themeKey(", "    private final class TextInputControl {")
	viewTreeInk := javaSectionBetween(t, viewTreeSrc, "    private void applyDefaultEditTextInk(", "    private void applyAccessibility(")
	viewTreeParse := javaSectionBetween(t, viewTreeSrc, "    static int parseColorHex(", "    private int dp(double value) {")
	viewTreeRemember := javaSectionBetween(t, viewTreeSrc, "    private void rememberNativeLook(", "\n    private ")
	pickerInk := javaSectionBetween(t, viewTreeSrc, "        private boolean updateInk()", "        private void buildSegments()")

	dir := t.TempDir()
	files := writeJavaFiles(t, dir, orgJSONStubs)
	files = append(files, writeJavaFiles(t, dir, map[string]string{
		"android/R.java":                                  "package android; public final class R { public static final class attr { public static final int state_checked = 16842912; } }",
		"android/content/res/Configuration.java":          "package android.content.res; public class Configuration { public static final int UI_MODE_NIGHT_MASK = 0x30, UI_MODE_NIGHT_NO = 0x10, UI_MODE_NIGHT_YES = 0x20; public int uiMode = UI_MODE_NIGHT_NO; }",
		"android/content/res/Resources.java":              "package android.content.res; public class Resources { public Configuration config = new Configuration(); public Configuration getConfiguration() { return config; } }",
		"android/content/Context.java":                    "package android.content; import android.content.res.Resources; public class Context { public final Resources resources = new Resources(); public Resources getResources() { return resources; } }",
		"android/content/res/ColorStateList.java":         "package android.content.res; public class ColorStateList { public final int defaultColor; public ColorStateList(int[][] s, int[] c) { defaultColor = c.length > 0 ? c[0] : 0; } public static ColorStateList valueOf(int c) { return new ColorStateList(new int[0][0], new int[]{c}); } public ColorStateList withAlpha(int a) { return this; } public int getDefaultColor() { return defaultColor; } public int getColorForState(int[] s, int fb) { return defaultColor; } }",
		"android/graphics/Color.java":                     "package android.graphics; public class Color { public static final int WHITE = 0xffffffff, BLACK = 0xff000000; public static int alpha(int c) { return (c >>> 24) & 0xff; } public static int red(int c) { return (c >>> 16) & 0xff; } public static int green(int c) { return (c >>> 8) & 0xff; } public static int blue(int c) { return c & 0xff; } public static int argb(int a, int r, int g, int b) { return ((a & 0xff) << 24) | ((r & 0xff) << 16) | ((g & 0xff) << 8) | (b & 0xff); } public static int parseColor(String hex) { if (hex == null || !hex.startsWith(\"#\") || hex.length() != 7) throw new IllegalArgumentException(hex); return 0xff000000 | Integer.parseInt(hex.substring(1), 16); } }",
		"android/graphics/Rect.java":                      "package android.graphics; public class Rect { public int left, top, right, bottom; public Rect(int l, int t, int r, int b) { left = l; top = t; right = r; bottom = b; } public int width() { return right - left; } public int height() { return bottom - top; } }",
		"android/graphics/ColorFilter.java":               "package android.graphics; public class ColorFilter {}",
		"android/graphics/PixelFormat.java":               "package android.graphics; public class PixelFormat { public static final int TRANSLUCENT = -3; }",
		"android/graphics/Path.java":                      "package android.graphics; public class Path { public void moveTo(float x, float y) {} public void lineTo(float x, float y) {} }",
		"android/graphics/Paint.java":                     "package android.graphics; public class Paint { public static final int ANTI_ALIAS_FLAG = 1; public enum Style { STROKE, FILL } public enum Cap { ROUND } public enum Join { ROUND } private int color; public Paint(int f) {} public void setColor(int c) { color = c; } public int getColor() { return color; } public void setStyle(Style s) {} public void setStrokeWidth(float w) {} public void setStrokeCap(Cap c) {} public void setStrokeJoin(Join j) {} public void setAlpha(int a) {} public void setColorFilter(ColorFilter f) {} }",
		"android/graphics/Canvas.java":                    "package android.graphics; public class Canvas { public int circles, paths; public int save() { return 0; } public void restore() {} public void restoreToCount(int n) {} public void translate(float x, float y) {} public void scale(float x, float y) {} public void rotate(float d, float px, float py) {} public void drawPath(Path p, Paint pt) { paths++; } public void drawCircle(float x, float y, float r, Paint pt) { circles++; } public void drawRoundRect(float l, float t, float r, float b, float rx, float ry, Paint pt) {} public void drawArc(float l, float t, float r, float b, float s, float sw, boolean u, Paint pt) {} }",
		"android/graphics/Typeface.java":                  "package android.graphics; public class Typeface { public static final int NORMAL = 0, BOLD = 1; public static Typeface create(String f, int s) { return new Typeface(); } }",
		"android/graphics/drawable/Drawable.java":         "package android.graphics.drawable; import android.content.res.ColorStateList; import android.graphics.*; public abstract class Drawable { private Rect bounds = new Rect(0,0,0,0); public void setBounds(int l, int t, int r, int b) { bounds = new Rect(l,t,r,b); } public Rect getBounds() { return bounds; } public int[] getState() { return new int[0]; } public void invalidateSelf() {} public void setTint(int c) {} public void setTintList(ColorStateList t) {} public abstract void draw(Canvas c); public abstract void setAlpha(int a); public abstract void setColorFilter(ColorFilter f); public abstract int getOpacity(); }",
		"android/graphics/drawable/GradientDrawable.java": "package android.graphics.drawable; import android.graphics.*; public class GradientDrawable extends Drawable { public int fillColor, strokeWidth, strokeColor; public float cornerRadius; public void setColor(int c) { fillColor = c; } public void setCornerRadius(float r) { cornerRadius = r; } public void setStroke(int w, int c) { strokeWidth = w; strokeColor = c; } @Override public void draw(Canvas c) {} @Override public void setAlpha(int a) {} @Override public void setColorFilter(ColorFilter f) {} @Override public int getOpacity() { return 0; } }",
		"android/graphics/drawable/RippleDrawable.java":   "package android.graphics.drawable; import android.content.res.ColorStateList; import android.graphics.*; public class RippleDrawable extends Drawable { public final Drawable content; public RippleDrawable(ColorStateList c, Drawable ct, Drawable m) { content = ct; } @Override public void draw(Canvas c) {} @Override public void setAlpha(int a) {} @Override public void setColorFilter(ColorFilter f) {} @Override public int getOpacity() { return 0; } }",
		"android/view/View.java":                          "package android.view; import android.content.res.ColorStateList; import android.graphics.drawable.Drawable; public class View { public View parent; private Drawable background; public int padL, padT, padR, padB; public ColorStateList bgTint; public View getParent() { return parent; } public void setBackground(Drawable d) { background = d; } public Drawable getBackground() { return background; } public void setBackgroundTintList(ColorStateList l) { bgTint = l; } public void setPadding(int l, int t, int r, int b) { padL = l; padT = t; padR = r; padB = b; } public int getPaddingLeft() { return padL; } public int getPaddingTop() { return padT; } public int getPaddingRight() { return padR; } public int getPaddingBottom() { return padB; } }",
		"android/widget/TextView.java":                    "package android.widget; import android.graphics.Typeface; import android.graphics.drawable.Drawable; import android.view.View; public class TextView extends View { public String text = \"\"; public int textColor, hintColor, highlightColor; private Drawable[] compound = new Drawable[4], compoundRel = new Drawable[4]; public void setText(CharSequence t) { text = t == null ? \"\" : t.toString(); } public CharSequence getText() { return text; } public void setTextColor(int c) { textColor = c; } public void setHintTextColor(int c) { hintColor = c; } public void setHighlightColor(int c) { highlightColor = c; } public void setCompoundDrawables(Drawable l, Drawable t, Drawable r, Drawable b) { compound = new Drawable[]{l,t,r,b}; } public Drawable[] getCompoundDrawables() { return compound; } public void setCompoundDrawablesRelative(Drawable s, Drawable t, Drawable e, Drawable b) { compoundRel = new Drawable[]{s,t,e,b}; } public Drawable[] getCompoundDrawablesRelative() { return compoundRel; } public void setIncludeFontPadding(boolean i) {} public void setLineSpacing(float a, float m) {} public void setTextSize(float s) {} public void setTypeface(Typeface tf) {} }",
		"android/widget/EditText.java":                    "package android.widget; import android.graphics.*; import android.graphics.drawable.Drawable; public class EditText extends TextView { public static final class StockDrawable extends Drawable { @Override public void draw(Canvas c) {} @Override public void setAlpha(int a) {} @Override public void setColorFilter(ColorFilter f) {} @Override public int getOpacity() { return 0; } } public EditText() { setBackground(new StockDrawable()); setPadding(4,4,4,4); } }",
		"android/widget/CheckBox.java":                    "package android.widget; import android.content.res.ColorStateList; public class CheckBox extends TextView { public void setButtonTintList(ColorStateList l) {} }",
		"android/widget/Switch.java":                      "package android.widget; import android.content.res.ColorStateList; public class Switch extends TextView { public boolean checked; public void setChecked(boolean c) { checked = c; } public void setThumbTintList(ColorStateList l) {} public void setTrackTintList(ColorStateList l) {} }",
		"android/widget/Button.java":                      "package android.widget; public class Button extends TextView {}",
		"android/widget/ProgressBar.java":                 "package android.widget; import android.content.res.ColorStateList; import android.view.View; public class ProgressBar extends View { public void setProgressTintList(ColorStateList l) {} }",
		"android/widget/SeekBar.java":                     "package android.widget; import android.content.res.ColorStateList; public class SeekBar extends ProgressBar { public void setThumbTintList(ColorStateList l) {} }",
		"dev/gofastr/nativeui/Appearance.java":            readAndroidSrc(t, "Appearance.java"),
		"dev/gofastr/nativeui/JSON.java":                  readAndroidSrc(t, "JSON.java"),
		"dev/gofastr/nativeui/FormControls.java":          "package dev.gofastr.nativeui; final class FormControls { interface FieldControl { void setValue(String v); } interface SecureTextControl {} }",
		"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.graphics.Color; import android.view.View; import android.widget.*; import java.util.*; import org.json.*;
public class GofastrActivity {
    boolean systemDark = false; JSONObject currentTheme, buildingTheme;
    public int dp(int size) { return size; }
    public boolean dark() { return systemDark; }
    JSONObject activeTheme() { return buildingTheme != null ? buildingTheme : currentTheme; }
    boolean hasThemeSolidBackground() { JSONObject t = activeTheme(); JSONObject bg = t == null ? null : t.optJSONObject("background"); return bg != null && !bg.optString("solidHex", "").isEmpty(); }
` + activityHelpers + activityThemeBg + activityColors + `
    final class Frame {
        boolean retired, updating; long revision; JSONObject screen, editor; String lastStatus = "";
        final Map<String, String> values = new LinkedHashMap<>();
        final Map<String, View> controls = new LinkedHashMap<>();
        final Map<String, JSONObject> fieldDefs = new LinkedHashMap<>();
        final Map<String, FormControls.FieldControl> fieldControls = new LinkedHashMap<>();
        final Map<String, FormControls.SecureTextControl> secureControls = new LinkedHashMap<>();
        void status(String msg) { lastStatus = msg; }
` + activityAdoptEditor + `    }
}`,
		"dev/gofastr/nativeui/ViewTree.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.graphics.Color; import android.graphics.drawable.*; import android.view.View; import android.widget.*; import java.util.*; import org.json.JSONObject;
final class ViewTree {
    final Context context; JSONObject currentTheme; MountedNode rootMounted;
    ViewTree(Context context) { this.context = context; }
    static final class TextInputControl { final EditText edit = new EditText(); }
    final class PickerControl {
        int configured, ink; boolean inkChanged;
        void configure(JSONObject node) { configured++; inkChanged = updateInk(); }
` + pickerInk + `    }
    static final class MountedNode {
        final String kind; JSONObject node; final View view; TextInputControl textInput; PickerControl picker;
        Drawable nativeBackground; int[] nativePadding; final List<MountedNode> children = new ArrayList<>();
        MountedNode(String k, JSONObject n, View v) { kind = k; node = n; view = v; }
        View contentView() { return view; }
    }
    private int dp(double value) { return (int) Math.round(value); }
    private void applyTypography(TextView tv, JSONObject typo) { if (typo == null || typo.optString("colorHex", "").isEmpty()) applyDefaultEditTextInk(tv); }
    void applyStyleAndGestures(MountedNode m, JSONObject node) {
        if (node.optJSONObject("style") == null) {
            m.contentView().setBackground(m.nativeBackground);
            if (m.nativePadding != null) m.contentView().setPadding(m.nativePadding[0], m.nativePadding[1], m.nativePadding[2], m.nativePadding[3]);
        }
    }
    MountedNode mountTextInput(JSONObject node) {
        TextInputControl input = new TextInputControl();
        MountedNode m = new MountedNode("text-input", node, input.edit); m.textInput = input;
        applyTextInputChrome(m, input.edit, node.optJSONObject("typography")); rememberNativeLook(m);
        applyTypography(input.edit, node.optJSONObject("typography")); applyStyleAndGestures(m, node);
        return m;
    }
    void patchTextInput(MountedNode m, JSONObject next) {
        m.node = next; applyTextInputChrome(m, m.textInput.edit, next.optJSONObject("typography"));
        applyTypography(m.textInput.edit, next.optJSONObject("typography")); applyStyleAndGestures(m, next);
    }
    void restyleAll() { restyleTextInputs(rootMounted); }
` + viewTreeParse + viewTreeRemember + viewTreeInk + viewTreeChrome + `}`,
		"dev/gofastr/nativeui/ThemeControlsFixture.java": `package dev.gofastr.nativeui;
import android.content.Context; import android.content.res.*; import android.graphics.drawable.*; import android.view.View; import android.widget.*; import java.util.List; import org.json.*;
public final class ThemeControlsFixture {
    static void check(boolean ok, String msg) { if (!ok) throw new AssertionError(msg); }
    static JSONObject theme(String app, String bg, String acc) {
        JSONObject t = new JSONObject();
        if (app != null && !app.isEmpty()) t.put("appearance", app);
        if (bg != null && !bg.isEmpty()) t.put("background", new JSONObject().put("solidHex", bg));
        if (acc != null && !acc.isEmpty()) t.put("accentHex", acc);
        return t;
    }
    static int symbolColor(Drawable d) throws Exception { return ((Integer) d.getClass().getDeclaredMethod("color").invoke(d)).intValue(); }
    public static void main(String[] args) throws Exception {
        GofastrActivity host = new GofastrActivity();
        Appearance appearance = new Appearance(host);

        host.systemDark = false; host.currentTheme = theme("", "#0b0e14", "#6366f1");
        check(host.effectiveDark() && host.accent() == 0xff6366f1 && appearance.surface() == 0xff1f2127 && appearance.border() == 0xff32353a, "dark solidHex");
        int darkPill = appearance.selectedPill();
        check(darkPill != 0xff433721 && darkPill != 0xfff5e7cc && darkPill != appearance.surface(), "dark pill");

        host.systemDark = true; host.currentTheme = theme("", "#ffffff", "#0066cc");
        check(!host.effectiveDark() && appearance.surface() == 0xfff7f7f7 && appearance.border() == 0xffd1d1d1, "light solidHex");
        int lightPill = appearance.selectedPill();
        check(lightPill != 0xff433721 && lightPill != 0xfff5e7cc && lightPill != appearance.surface(), "light pill");

        host.currentTheme = theme("light", "#0b0e14", ""); check(!host.effectiveDark(), "explicit light");
        host.currentTheme = theme("dark", "#ffffff", ""); check(host.effectiveDark(), "explicit dark");

        check(GofastrActivity.onAccentColor(0xff0a84ff) == 0xff1c1917 && GofastrActivity.onAccentColor(0xffef4444) == 0xff1c1917
            && GofastrActivity.onAccentColor(0xffffcc68) == 0xff1c1917 && GofastrActivity.onAccentColor(0xff1d4ed8) == 0xffffffff
            && GofastrActivity.onAccentColor(0xff111827) == 0xffffffff, "onAccentColor");
        host.currentTheme = theme("dark", "#0b0e14", "#0a84ff"); check(appearance.onAccent() == 0xff1c1917, "onAccent dark");
        host.currentTheme = theme("dark", "#0b0e14", "#1d4ed8"); check(appearance.onAccent() == 0xffffffff, "onAccent white");

        host.systemDark = false; host.currentTheme = theme("light", "#ffffff", "#0066cc"); host.buildingTheme = theme("dark", "#0b0e14", "#6366f1");
        check(host.effectiveDark() && host.accent() == 0xff6366f1, "buildingTheme precedence");
        host.buildingTheme = null; check(!host.effectiveDark(), "buildingTheme cleared");

        View parentRoot = new View(), modalRoot = new View();
        TextView parentSelect = new TextView(); parentSelect.parent = parentRoot;
        android.graphics.Canvas symbols = new android.graphics.Canvas();
        appearance.icon("unknown", host.muted(), 18).draw(symbols);
        check(symbols.circles == 0 && symbols.paths == 0, "unknown icon draws nothing");
        appearance.icon("share", host.muted(), 18).draw(symbols);
        check(symbols.circles == 3 && symbols.paths == 2, "share links three points");
        appearance.icon("notes", host.muted(), 18).draw(symbols);
        check(symbols.paths == 5, "notes draws a sheet and two lines");
        Drawable chevron = appearance.icon("down", host.muted(), 18);
        parentSelect.setCompoundDrawablesRelative(null, null, chevron, null);
        appearance.apply(parentSelect, Appearance.Tone.OUTLINE);
        check(parentSelect.textColor == 0xff24231f, "parent light");
        TextView modalInput = new TextView(); modalInput.parent = modalRoot;
        host.buildingTheme = theme("dark", "#0b0e14", "#6366f1");
        appearance.apply(modalInput, Appearance.Tone.INPUT); appearance.refresh(modalRoot); host.buildingTheme = null;
        check(modalInput.textColor == 0xffeeeae3 && parentSelect.textColor == 0xff24231f, "modal scoped");
        host.currentTheme = theme("dark", "#0b0e14", "#6366f1"); appearance.refresh(parentRoot);
        check(parentSelect.textColor == 0xffeeeae3, "parent dark");
        chevron.setTintList(ColorStateList.valueOf(0xff123456)); check(symbolColor(chevron) == 0xff123456, "tintList");
        chevron.setTint(0xffa8a49c); check(symbolColor(chevron) == 0xffa8a49c, "setTint");

        JSONObject docForm = new JSONObject().put("style", "document"), plainForm = new JSONObject(), groupedForm = new JSONObject().put("style", "grouped");
        JSONObject ml = new JSONObject().put("kind", "multiline"), title = new JSONObject().put("kind", "text").put("style", "title");
        JSONObject body = new JSONObject().put("kind", "text").put("style", "body"), detail = new JSONObject().put("kind", "text").put("style", "detail");
        check(GofastrActivity.isDocumentProseField(docForm, ml) && GofastrActivity.isDocumentProseField(docForm, title) && GofastrActivity.isDocumentProseField(docForm, body), "doc prose");
        check(!GofastrActivity.isDocumentProseField(docForm, detail) && !GofastrActivity.isDocumentProseField(plainForm, ml)
            && !GofastrActivity.isDocumentProseField(plainForm, title) && !GofastrActivity.isDocumentProseField(plainForm, body)
            && !GofastrActivity.isDocumentProseField(groupedForm, ml), "non-prose");

        Context ctx = new Context(); ctx.resources.config.uiMode = Configuration.UI_MODE_NIGHT_NO;
        ViewTree vt = new ViewTree(ctx); vt.currentTheme = theme("dark", "#0b0e14", "#6366f1");
        ViewTree.MountedNode mounted = vt.mountTextInput(new JSONObject().put("kind", "text-input")); vt.rootMounted = mounted;
        EditText edit = mounted.textInput.edit;
        check(edit.getBackground() instanceof GradientDrawable, "mounted bg");
        GradientDrawable mbg = (GradientDrawable) edit.getBackground();
        check(mbg.fillColor == 0xff1f2127 && mbg.strokeColor == 0xff32353a && edit.padL == 12 && edit.padT == 10 && edit.padR == 12 && edit.padB == 10 && edit.textColor == 0xffeeeae3, "mounted dark");

        vt.currentTheme = theme("light", "#ffffff", "#0066cc");
        vt.patchTextInput(mounted, new JSONObject().put("kind", "text-input").put("value", "Updated"));
        GradientDrawable pbg = (GradientDrawable) edit.getBackground();
        check(pbg.fillColor == 0xfff7f7f7 && pbg.strokeColor == 0xffd1d1d1 && edit.padL == 12 && edit.padT == 10 && edit.textColor == 0xff24231f, "patched light");

        vt.currentTheme = theme("", "#0b0e14", "#6366f1");
        ViewTree.PickerControl tp = vt.new PickerControl(); vt.rootMounted.picker = tp; vt.restyleAll();
        GradientDrawable rbg = (GradientDrawable) edit.getBackground();
        check(tp.configured == 1 && tp.inkChanged && tp.ink == 0xffeeeae3 && rbg.fillColor == 0xff1f2127 && rbg.strokeColor == 0xff32353a && edit.textColor == 0xffeeeae3, "restyle dark");

        ctx.resources.config.uiMode = Configuration.UI_MODE_NIGHT_YES;
        vt.currentTheme = theme("", "#ffffff", "#0066cc"); vt.restyleAll();
        check(tp.inkChanged && tp.ink == 0xff24231f, "restyle light");
        vt.restyleAll(); check(!tp.inkChanged && tp.ink == 0xff24231f, "same picker ink");
        vt.currentTheme = null; vt.restyleAll();
        check(((GradientDrawable) edit.getBackground()).fillColor == 0xff262522 && edit.textColor == 0xffeeeae3, "night restyle");

        JSONArray comboOpts = new JSONArray()
            .put(new JSONObject().put("value", "proj-alpha").put("label", "Alpha Launch"))
            .put(new JSONObject().put("value", "proj-beta").put("label", "Beta Migration"))
            .put(new JSONObject().put("value", "ops-old").put("label", "Old Archive").put("disabled", true));
        check(GofastrActivity.filterComboboxOptions(comboOpts, "").size() == 3 && GofastrActivity.filterComboboxOptions(comboOpts, "   ").size() == 3, "combo all");
        List<JSONObject> byLabel = GofastrActivity.filterComboboxOptions(comboOpts, "MIGRA");
        List<JSONObject> byVal = GofastrActivity.filterComboboxOptions(comboOpts, "PROJ-ALPHA");
        check(byLabel.size() == 1 && "proj-beta".equals(byLabel.get(0).optString("value")), "combo label");
        check(byVal.size() == 1 && "Alpha Launch".equals(byVal.get(0).optString("label")), "combo val");
        check(GofastrActivity.filterComboboxOptions(comboOpts, "no-such-item").isEmpty(), "combo empty");

        JSONObject optCombo = new JSONObject().put("key", "project").put("label", "Project").put("kind", "combobox").put("placeholder", "Search projects…").put("options", comboOpts);
        JSONObject reqCombo = new JSONObject().put("key", "owner").put("label", "Owner").put("kind", "combobox").put("required", true).put("options", comboOpts);
        check(GofastrActivity.canClearCombobox(optCombo, "proj-alpha") && !GofastrActivity.canClearCombobox(optCombo, "") && !GofastrActivity.canClearCombobox(reqCombo, "proj-alpha"), "combo clear");
        check("Beta Migration".equals(GofastrActivity.pickerDisplayLabel(optCombo, "proj-beta")) && "Search projects…".equals(GofastrActivity.pickerDisplayLabel(optCombo, ""))
            && "Choose…".equals(GofastrActivity.pickerDisplayLabel(reqCombo, "")), "picker label");
        check("Alpha Launch, selected".equals(GofastrActivity.comboboxOptionDescription("Alpha Launch", true))
            && "Beta Migration".equals(GofastrActivity.comboboxOptionDescription("Beta Migration", false)), "combo desc");

        GofastrActivity.Frame frame = host.new Frame();
        JSONObject selectDef = new JSONObject().put("key", "team").put("label", "Team").put("kind", "select").put("options",
            new JSONArray().put(new JSONObject().put("value", "eng").put("label", "Engineering")).put(new JSONObject().put("value", "ops").put("label", "Operations")));
        Button selectBtn = new Button(), comboBtn = new Button(), dateBtn = new Button();
        frame.controls.put("team", selectBtn); frame.controls.put("project", comboBtn); frame.controls.put("due", dateBtn);
        frame.fieldDefs.put("team", selectDef); frame.fieldDefs.put("project", optCombo); frame.fieldDefs.put("due", new JSONObject().put("key", "due").put("label", "Due").put("kind", "date"));
        frame.values.put("team", "eng"); frame.values.put("project", "proj-alpha"); frame.values.put("due", "2026-12-01");
        frame.screen = new JSONObject().put("form", new JSONObject());
        frame.adoptEditor(new JSONObject().put("editor", new JSONObject().put("values", new JSONObject().put("team", "ops").put("project", "proj-beta").put("due", "2026-12-20"))), 0);
        check("Operations".equals(selectBtn.text) && "Beta Migration".equals(comboBtn.text) && "2026-12-20".equals(dateBtn.text), "adoptEditor restore");
        frame.adoptEditor(new JSONObject().put("editor", new JSONObject().put("values", new JSONObject().put("project", ""))), 0);
        check("Search projects…".equals(comboBtn.text), "adoptEditor clear");
        System.out.println("PASS");
    }
}`,
	})...)
	out := runJavaClass(t, compileJava(t, dir, files), "dev.gofastr.nativeui.ThemeControlsFixture", nil, nil)
	if !strings.Contains(out, "PASS") {
		t.Fatalf("ThemeControlsFixture failed:\n%s", out)
	}
}

func TestAndroidComposerContracts(t *testing.T) {
	t.Parallel()
	text := readAndroidSrc(t, "GofastrActivity.java")
	assertContainsAll(t, "GofastrActivity.java composer", text,
		`static String composerValueKey(JSONObject composer)`, `static String composerSendLabel(JSONObject composer)`,
		`static boolean composerCanSubmit(JSONObject composer, String raw, boolean canAct, boolean sending)`,
		`static Map<String, String> composerActionValues(JSONObject composer, String raw, String editID)`,
		`static boolean composerIsNearBottom(int contentBottom, int scrollHeight, int paddingBottom, int scrollY, int thresholdPx)`,
		`static boolean composerShouldAutoScrollOnRefresh(JSONObject composer, boolean didInitialAutoScroll, boolean pendingSendScroll, boolean nearBottom)`,
		`if (composerHost != null) return composerHost;`,
		`if (current != null && current.composerBar != null) current.composerBar.setVisibility(View.GONE);`,
		`f.updateComposerSendState();`, `syncComposerBar(screen.optJSONObject("composer"));`,
		`identify(composerInput, "native.composer.input");`,
		`composerSend = button(composerSendLabel(composer), "native.composer.send", v -> submitComposer());`,
		`EditorInfo.IME_ACTION_SEND`, `scrollContentToBottom()`, `consumeInitialComposerAutoScroll()`,
		`shouldAutoScrollOnRefresh(screen.optJSONObject("composer"))`,
		`if(settledAccepted!=null){if(composerSettledAccepted(settled))settledAccepted.run();else if(rejected!=null)rejected.run();}`,
		`if(settledAccepted!=null && composerSettledAccepted(settled))settledAccepted.run();`,
		`composerInput.setContentDescription(composerInputDescription(composer));`,
		`if (composerEditorActionSubmits(actionId, android.view.inputmethod.EditorInfo.IME_ACTION_SEND,`,
		`composerAllowsTextChange(composerSerializeEditable(dest), composerSerializeEditable(preview), maxLength)`,
		`android.text.InputFilter[] filters = composerInput.getFilters();`,
		`composerInput.setFilters(new android.text.InputFilter[0]);`, `composerInput.setFilters(filters);`,
		`static boolean composerIsMultiline(JSONObject composer)`, `static boolean composerUsesCardLayout(JSONObject composer)`,
		`static boolean composerActionCanRun(JSONObject composer, JSONObject action, boolean canAct, boolean sending)`,
		`static int composerPinnedScrollY(int contentBottom, int scrollHeight, int paddingBottom)`,
		`static boolean composerShouldPinOnViewportShrink(`, `static boolean composerHoldsBottom(long now, long settleUntil, int scrollY, int pinnedY, int slopPx)`,
		`watched.addOnLayoutChangeListener(composerSettleListener);`,
		`for (View watched : composerSettleViews) watched.removeOnLayoutChangeListener(composerSettleListener);`,
		`void dispose() { detachComposerScrollListener(); releaseComposerSettle(); `, `settleComposerScroll(target);`,
		`static boolean composerPrefersInnerScroll(int innerContent, int innerHeight, int outerContent, int outerHeight)`,
		`pinComposerScroll(activeComposerScrollView());`, `InputType.TYPE_TEXT_FLAG_MULTI_LINE`, `EditorInfo.IME_ACTION_NONE`,
		`"native.composer.action." + id`, `observeComposerScrollLayout();`, `viewTree.primaryVerticalScrollView()`,
		`identify(composerHeaderTree.view(), "native.composer.header");`, `identify(composerTriggerTray, "native.composer.trigger.popover");`,
		`identify(sheet, "native.composer.trigger.sheet");`, `identify(search, "native.composer.trigger.sheet.search");`,
		`"native.composer.trigger.item." + item.optString("id", "")`, `static ComposerTriggerMatch composerDetectTrigger(`,
		`static List<JSONObject> composerFilterTriggerItems(`, `static String composerSerializeTokenizedText(`,
		`ComposerTokenSpan`, `composerSerializeEditable(composerInput.getText())`,
		"return draft == null ? null : new android.text.SpannableStringBuilder(draft);",
	)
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
	assertContainsAll(t, "syncComposerEdit", javaSectionBetween(t, text, "        void syncComposerEdit(", "        private void setComposerText("),
		"\n            if (!composerEdits.follow(wanted, composerInput == null ? null : composerField)) return;")
	assertContainsAll(t, "insertIntoComposer", javaSectionBetween(t, text, "        void insertIntoComposer(", "        void syncComposerEdit("),
		"if (editable.length() != previousLength) composerChanged();")
	for call, count := range map[string]int{"composerEdits.follow(": 1, "composerEdits.sent(": 1, "composerEdits.reset(": 1, "composerEdits.editing(": 3} {
		if got := strings.Count(text, call); got != count {
			t.Errorf("GofastrActivity.java calls %s %d times, want %d", call, got, count)
		}
	}
	assertNotContainsAny(t, "GofastrActivity focus steal", text, "fullScroll(View.FOCUS_DOWN)")
	assertContainsAll(t, "view patch autoscroll", javaSectionBetween(t, text, "                    if (f.viewTree.applyPatch(patch)) {", "                JSONObject updated = reply.optJSONObject(\"screen\");"),
		`if (f.shouldAutoScrollOnRefresh(f.screen.optJSONObject("composer"))) f.scrollContentToBottom();`)
	syncBar := javaSectionBetween(t, text, "        void syncComposerBar(", "        void reconcileComponents()")
	assertContainsAll(t, "syncComposerBar", syncBar, "\n            syncComposerEdit(composer);")
	bindH, clearH, showH := strings.LastIndex(syncBar, "composerHeaderTree.bindNode("), strings.Index(syncBar, "composerHeaderTree.view().setBackground(null);"), strings.Index(syncBar, "composerHeaderContainer.setVisibility(View.VISIBLE);")
	if bindH < 0 || clearH <= bindH || showH <= clearH {
		t.Error("syncComposerBar must clear the composer header background after binding and before showing it")
	}
	assertNotContainsAny(t, "syncComposerBar focus", syncBar, "composerInput.setOnFocusChangeListener(")
}

func TestAndroidComposerHelpersJVM(t *testing.T) {
	t.Parallel()
	helpers := javaSectionBetween(t, readAndroidSrc(t, "GofastrActivity.java"), "    static String composerValueKey(", "\n    final class Frame {")
	noop := func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }
	app := mustVal(nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			c := &nativeui.Composer{Action: "send", Placeholder: "Message #general", AutoScroll: true}
			switch req.Values["mode"] {
			case "custom":
				c.ValueKey, c.SendLabel, c.MaxLength = "message", "Post", 40
			case "disabled":
				c.Disabled = true
			case "multiline":
				c.Multiline = true
				c.LeadingActions = []nativeui.ComposerAction{{ID: "attach", Label: "Attach", Icon: nativeui.IconFile}, {ID: "locked", Label: "Locked", Icon: nativeui.IconPhoto, Disabled: true}}
				c.TrailingActions = []nativeui.ComposerAction{{ID: "voice", Label: "Voice", Icon: nativeui.IconAudio}}
			case "edit":
				c.AllowEmpty = true
				c.Edit = &nativeui.ComposerEdit{ID: "m4", Content: []nativeui.ComposerInsert{{Text: "Hello"}}}
			case "header_triggers":
				hdr := nativeui.HStack(8, nativeui.TextNode("Quoting note", nil), nativeui.ButtonNode("Clear", "clear_hdr", nil))
				c.Header = &hdr
				c.Triggers = []nativeui.ComposerTrigger{
					{Prefix: "@", Label: "Members", Presentation: "popover", QueryAction: "search_members", Items: []nativeui.ComposerTriggerItem{
						{ID: "u1", Label: "Alice Chen", Subtitle: "Design", Badge: "lead", Keywords: "ui ux", InsertText: "<@u1>", TokenLabel: "@Alice", Tint: "#3B82F6"},
						{ID: "u2", Label: "Bob Lee", Subtitle: "Infra", Badge: "ops", Action: "pick_member", Values: map[string]string{"dept": "infra"}},
					}},
					{Prefix: "[[", Label: "Docs", Presentation: "sheet", Items: []nativeui.ComposerTriggerItem{{ID: "d1", Label: "Roadmap 2026", InsertText: "[[d1]]", TokenLabel: "Roadmap"}}},
					{Prefix: "/", Label: "Commands", Presentation: "action", Action: "run_cmd"},
				}
			}
			return nativeui.Screen{Title: "Chat", Text: "Welcome", Composer: c}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Sent"}, nil
			},
			"attach": noop, "locked": noop, "voice": noop, "clear_hdr": noop, "search_members": noop, "pick_member": noop, "run_cmd": noop,
		},
	}))(t)
	renderComposer := func(mode string) string {
		vals := map[string]string{}
		if mode != "" {
			vals["mode"] = mode
		}
		screen := mustVal(app.Render(context.Background(), "/chat", vals))(t)
		return mustMarshalQuote(t, screen.Composer)
	}
	runtimeApp := mustVal(nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Chat", Text: "Welcome", Composer: &nativeui.Composer{Action: "send"}}, nil
		},
		Actions: map[string]nativeui.Handle{"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
			if req.Values["body"] == "reject" {
				return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Rejected."}
			}
			return nativeui.Result{}, nil
		}},
	}))(t)
	rt := mustVal(nativeui.NewRuntime(runtimeApp, nativeui.RuntimeOptions{}))(t)
	ctx := context.Background()
	hello := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}}})
	opened := rt.Handle(ctx, nativeui.Command{Version: 1, Connection: hello.Connection, Kind: "open", Route: "/chat"})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}
	replies := map[string]string{}
	for _, body := range []string{"reject", "accept"} {
		for _, kind := range []string{"action", "complete"} {
			r := rt.Handle(ctx, nativeui.Command{Version: 1, Connection: hello.Connection, Instance: opened.Instance, Revision: opened.Revision,
				Kind: kind, RequestID: "req-" + body, Action: "send", Values: map[string]string{"body": body}})
			replies[body+"-"+kind] = mustMarshalQuote(t, r)
		}
	}
	if !strings.Contains(replies["reject-complete"], `\"response\"`) || !strings.Contains(replies["reject-complete"], `\"error\"`) {
		t.Fatalf("rejected complete must carry response and error: %s", replies["reject-complete"])
	}
	runSingleJava(t, "ComposerHelpersFixture", `import java.util.*;
public class ComposerHelpersFixture {
`+viewFixtureJSONStubs+helpers+`
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        JSONObject def = new JSONObject(`+renderComposer("")+`), custom = new JSONObject(`+renderComposer("custom")+`),
            disabled = new JSONObject(`+renderComposer("disabled")+`), multi = new JSONObject(`+renderComposer("multiline")+`),
            trig = new JSONObject(`+renderComposer("header_triggers")+`), legacy = new JSONObject("{\"action\":\"send\"}");
        check("body".equals(composerValueKey(def)) && "Send".equals(composerSendLabel(def))
            && "message".equals(composerValueKey(custom)) && "Post".equals(composerSendLabel(custom))
            && "body".equals(composerValueKey(legacy)) && "Send".equals(composerSendLabel(legacy)), "keys/labels");
        check(composerCanSubmit(def, "  Hello Android  ", true, false) && !composerCanSubmit(def, "   ", true, false)
            && !composerCanSubmit(def, "Hello", false, false) && !composerCanSubmit(def, "Hello", true, true)
            && !composerCanSubmit(disabled, "Hello", true, false) && !composerCanSubmit(null, "Hello", true, false), "canSubmit");
        check(composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", 4)
            && !composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00a", 4)
            && composerAllowsTextChange("\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", "\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00\uD83D\uDE00", 3)
            && !composerAllowsTextChange("a", "a\u0301", 1), "codepoint cap");
        Map<String, String> dv = composerActionValues(def, "  Hello Android  ", ""), cv = composerActionValues(custom, "  Ship it\n", "");
        check(dv.size() == 2 && "Hello Android".equals(dv.get("body")) && "".equals(dv.get("_gfw_composer_edit"))
            && cv.size() == 2 && "Ship it".equals(cv.get("message")), "actionValues");
        check(composerIsNearBottom(1200, 600, 0, 560, 80) && !composerIsNearBottom(1200, 600, 0, 200, 80)
            && composerShouldAutoScrollOnRefresh(def, false, false, false) && composerShouldAutoScrollOnRefresh(def, true, true, false)
            && composerShouldAutoScrollOnRefresh(def, true, false, true) && !composerShouldAutoScrollOnRefresh(def, true, false, false)
            && !composerShouldAutoScrollOnRefresh(legacy, false, true, true)
            && composerHoldsBottom(1000, 1500, 0, 0, 4) && composerHoldsBottom(1000, 1500, 902, 900, 4)
            && !composerHoldsBottom(1000, 1500, 300, 900, 4) && !composerHoldsBottom(1600, 1500, 900, 900, 4)
            && composerPrefersInnerScroll(3000, 1200, 1300, 1600) && !composerPrefersInnerScroll(8799, 8799, 8909, 1668)
            && composerPrefersInnerScroll(0, 0, 0, 0) && composerPrefersInnerScroll(500, 500, 600, 1600), "scroll");
        check(!composerSettledAccepted(new JSONObject(`+replies["reject-action"]+`)) && !composerSettledAccepted(new JSONObject(`+replies["reject-complete"]+`))
            && composerSettledAccepted(new JSONObject().put("committed", true).put("error", new JSONObject().put("code", "draft")))
            && composerSettledAccepted(new JSONObject(`+replies["accept-complete"]+`)) && !composerSettledAccepted(null), "settled");
        check(composerMaxLength(def) == 2000 && composerMaxLength(custom) == 40 && composerMaxLength(legacy) == 2000
            && composerMaxLength(new JSONObject("{\"maxLength\":99999}")) == 8192, "maxLength");
        check("Message #general".equals(composerInputDescription(def)) && "Message".equals(composerInputDescription(legacy)), "description");
        check(composerEditorActionSubmits(4, 4, false) && !composerEditorActionSubmits(6, 4, false) && composerEditorActionSubmits(0, 4, true)
            && !composerIsMultiline(def) && !composerUsesCardLayout(def) && composerIsMultiline(multi) && composerUsesCardLayout(multi)
            && !composerEditorActionSubmits(4, 4, false, true) && !composerEditorActionSubmits(0, 4, true, true), "multiline");
        check("Line 1\nLine 2".equals(composerActionValues(multi, "  Line 1\nLine 2  ", "").get("body"))
            && !composerCanSubmit(multi, " \n\t\n ", true, false), "multiline body");
        JSONObject attach = multi.optJSONArray("leadingActions").optJSONObject(0), locked = multi.optJSONArray("leadingActions").optJSONObject(1),
            voice = multi.optJSONArray("trailingActions").optJSONObject(0);
        check("paperclip".equals(composerAccessoryIconName(attach.optString("icon", ""))) && "mic".equals(composerAccessoryIconName(voice.optString("icon", "")))
            && composerActionCanRun(multi, attach, true, false) && composerActionCanRun(multi, voice, true, false)
            && !composerActionCanRun(multi, locked, true, false) && !composerActionCanRun(multi, attach, false, false)
            && !composerActionCanRun(multi, attach, true, true) && !composerActionCanRun(disabled, attach, true, false), "accessories");
        check(composerPinnedScrollY(1200, 500, 16) == 716 && composerPinnedScrollY(200, 500, 0) == 0
            && composerShouldPinOnViewportShrink(legacy, 1200, 600, 320, 0, 560, 64) && !composerShouldPinOnViewportShrink(legacy, 1200, 600, 320, 0, 100, 64)
            && !composerShouldPinOnViewportShrink(multi, 1200, 600, 320, 0, 100, 64) && composerShouldPinOnViewportShrink(multi, 1200, 600, 320, 0, 560, 64)
            && !composerShouldPinOnViewportShrink(multi, 1200, 320, 600, 0, 560, 64) && composerUsesCardLayout(trig), "pin/card");

        ComposerTriggerMatch mAt = composerDetectTrigger(trig, "Hi @al", 6);
        check(mAt != null && "@".equals(mAt.prefix) && "al".equals(mAt.query) && mAt.start == 3 && mAt.end == 6, "@ trigger");
        check(composerDetectTrigger(trig, "email foo@bar", 13) == null, "mid-word @");
        ComposerTriggerMatch mWiki = composerDetectTrigger(trig, "See [[Road map", 14);
        check(mWiki != null && "[[".equals(mWiki.prefix) && "Road map".equals(mWiki.query) && mWiki.start == 4 && mWiki.end == 14, "[[ trigger");
        check(composerDetectTrigger(trig, "See [[Road map]]", 16) == null, "closed ]]");
        ComposerTriggerMatch mSlash = composerDetectTrigger(trig, "/", 1);
        check(mSlash != null && "/".equals(mSlash.prefix) && "action".equals(composerTriggerPresentation(mSlash.trigger)), "/ trigger");
        check(composerDetectTrigger(trig, "Hi @Alice", 9, Collections.singletonList(new int[]{3, 9})) == null, "token overlap");
        List<JSONObject> f1 = composerFilterTriggerItems(mAt.trigger, "ux"), f2 = composerFilterTriggerItems(mAt.trigger, "ops");
        check(f1.size() == 1 && "u1".equals(f1.get(0).optString("id", "")) && f2.size() == 1 && "u2".equals(f2.get(0).optString("id", "")), "filter");
        Map<String, String> iv = composerTriggerItemActionValues("@", f2.get(0)), qv = composerTriggerQueryValues("@", "al");
        check("infra".equals(iv.get("dept")) && "@".equals(iv.get("trigger")) && "u2".equals(iv.get("itemId")) && "@".equals(qv.get("trigger")) && "al".equals(qv.get("query")), "trigger vals");
        check("Ask <@u1> about [[d1]] please".equals(composerSerializeTokenizedText("Ask @Alice about Roadmap please",
            Arrays.asList(new int[]{4, 10}, new int[]{17, 24}), Arrays.asList("<@u1>", "[[d1]]"))), "tokens");

        JSONObject edit = new JSONObject(`+renderComposer("edit")+`);
        check("m4".equals(composerEditID(edit)) && composerEditID(def).isEmpty() && composerEditID(null).isEmpty()
            && "m4".equals(composerActionValues(edit, "", "m4").get("_gfw_composer_edit"))
            && "".equals(composerActionValues(edit, "draft", "").get("_gfw_composer_edit"))
            && composerCanSubmit(edit, " ", true, false) && !composerCanSubmit(edit, "", true, true), "edit");
        check("keep".equals(composerEditStep("", "", "")) && "begin".equals(composerEditStep("m4", "", "")) && "keep".equals(composerEditStep("m4", "m4", ""))
            && "begin".equals(composerEditStep("m5", "m4", "")) && "restore".equals(composerEditStep("", "m4", "")) && "keep".equals(composerEditStep("m4", "", "m4"))
            && "clear".equals(composerSentStep("", "")) && "drop".equals(composerSentStep("", "m4")) && "restore".equals(composerSentStep("m4", "m4"))
            && "keep".equals(composerSentStep("m4", "")), "edit steps");
        JSONObject scrolls = new JSONObject("{\"autoScroll\":true}");
        check(composerSendScrolls("", scrolls) && !composerSendScrolls("m4", scrolls) && !composerSendScrolls("", null), "sendScrolls");

        final StringBuilder shown = new StringBuilder("draft");
        ComposerField field = new ComposerField() {
            public CharSequence draft() { return shown.toString(); }
            public void show(CharSequence text) { shown.setLength(0); shown.append(text); }
            public void clear() { shown.setLength(0); }
        };
        ComposerEditState edits = new ComposerEditState();
        check(!edits.follow("", field) && edits.editing().isEmpty() && shown.toString().equals("draft"), "no edit");
        check(edits.follow("m4", field) && edits.editing().equals("m4"), "begin m4");
        field.show("message four"); check(!edits.follow("m4", field) && shown.toString().equals("message four"), "refresh m4");
        check(edits.follow("m5", field) && edits.editing().equals("m5"), "switch m5");
        field.show("message five"); check(!edits.follow("", field) && edits.editing().isEmpty() && shown.toString().equals("draft"), "cancel m5");
        check(edits.follow("m4", field), "re-edit m4"); field.show("changed"); edits.sent("m4", field);
        check(edits.editing().isEmpty() && shown.toString().equals("draft") && !edits.follow("m4", field) && !edits.follow("m4", field) && !edits.follow("", field), "saved m4");
        check(edits.follow("m4", field), "same id later"); field.show("changed twice"); edits.sent("", field);
        check(edits.editing().equals("m4") && shown.toString().equals("changed twice") && !edits.follow("", field) && shown.length() == 0, "earlier draft dropped");
        field.show("new message"); edits.sent("", field); check(shown.length() == 0, "sent clears");
        field.show("next draft"); edits.sent("m4", field); check(shown.toString().equals("next draft"), "late confirm");
        check(!edits.follow("m6", null) && edits.editing().isEmpty() && edits.follow("m6", field), "null field");
        edits.sent("m6", field); edits.reset(); check(edits.follow("m6", field), "reset restarts");
        edits.reset(); check(edits.editing().isEmpty() && !edits.follow("", field), "reset forgets");
        System.out.println("PASS");
    }
}`)
}

func TestAndroidComponentActionsContracts(t *testing.T) {
	t.Parallel()
	text := readAndroidSrc(t, "GofastrActivity.java")
	assertContainsAll(t, "GofastrActivity.java component actions", text,
		`static boolean isSafeComponentToken(String token)`, `static String componentEventTarget(JSONObject map, String key)`,
		`static String componentActionTarget(JSONObject actions, String key)`, `static String componentDestinationTarget(JSONObject destinations, String key)`,
		`JSONObject componentActions=model.optJSONObject("actions");`, `String act=componentActionTarget(componentActions,key);`,
		`if(screen!=null && screen.has("view")) viewAction(this,act,null);`, `else action(this,act,null);`,
		`String route=componentDestinationTarget(routes,key);`, `if(!route.isEmpty())navigate(route);`,
	)
	reconcile := javaSectionBetween(t, text, "        void reconcileComponents() {", "        void resumeComponents() {")
	actionIdx, destIdx := strings.Index(reconcile, `componentActionTarget(componentActions,key)`), strings.Index(reconcile, `componentDestinationTarget(routes,key)`)
	if actionIdx < 0 || destIdx < 0 || actionIdx >= destIdx {
		t.Errorf("reconcileComponents must check actions before destinations:\n%s", reconcile)
	}
}

func TestAndroidComponentActionsHelpersJVM(t *testing.T) {
	t.Parallel()
	helpers := javaSectionBetween(t, readAndroidSrc(t, "GofastrActivity.java"), "    static boolean isSafeComponentToken(", "\n    static String composerValueKey(")
	session := rtc.Session{ID: "call-1", Room: "call-1", Title: "Huddle", Mode: rtc.ModeHuddle, Kind: rtc.KindAudio, State: rtc.StateActive, LeaveEvent: "leave_call", EndAllEvent: "end_all_call"}
	mixed := mustVal(rtc.BlockWithActions("call_stage", session, map[string]string{"end_all_call": "/calls/1/end"}, map[string]string{"leave_call": "leave_huddle"}))(t)
	legacy := mustVal(rtc.Block("call_stage", session, map[string]string{"leave_call": "/calls/1/leave", "end_all_call": "/calls/1/end"}))(t)
	beComp := mustVal(blockeditor.BlockWithActions("editor", blockeditor.Document{
		ID:             "doc-and",
		Triggers:       []blockeditor.Trigger{{Prefix: ":", Presentation: blockeditor.TriggerPresentationAction, Event: "open_cmd"}},
		ToolbarActions: []blockeditor.ToolbarAction{{ID: "tb-pub", Label: "Publish", Icon: "doc", Event: "publish_doc"}},
	}, map[string]string{"open_cmd": "/commands"}, map[string]string{"publish_doc": "run_publish"}))(t)
	runSingleJava(t, "ComponentActionsFixture", `import java.util.*;
public class ComponentActionsFixture {
`+viewFixtureJSONStubs+helpers+`
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        JSONObject mixed = new JSONObject(`+mustMarshalQuote(t, mixed)+`), be = new JSONObject(`+mustMarshalQuote(t, beComp)+`), legacy = new JSONObject(`+mustMarshalQuote(t, legacy)+`);
        JSONObject ma = mixed.optJSONObject("actions"), md = mixed.optJSONObject("destinations");
        check("leave_huddle".equals(componentActionTarget(ma, "leave_call")) && "".equals(componentDestinationTarget(md, "leave_call"))
            && "".equals(componentActionTarget(ma, "end_all_call")) && "/calls/1/end".equals(componentDestinationTarget(md, "end_all_call"))
            && "".equals(componentActionTarget(ma, "unknown")) && "".equals(componentDestinationTarget(md, "unknown")), "mixed");
        check("run_publish".equals(componentActionTarget(be.optJSONObject("actions"), "publish_doc"))
            && "/commands".equals(componentDestinationTarget(be.optJSONObject("destinations"), "open_cmd")), "blockeditor");
        check(legacy.optJSONObject("actions") == null && "".equals(componentActionTarget(legacy.optJSONObject("actions"), "leave_call"))
            && "/calls/1/leave".equals(componentDestinationTarget(legacy.optJSONObject("destinations"), "leave_call")), "legacy");
        JSONObject bad = new JSONObject("{\"actions\":{\"bad_val\":\"../evil\",\"null_val\":null,\"num_val\":42,\"../bad_key\":\"ok\"},\"destinations\":{\"ok\":\"/good\",\"null_dest\":null}}");
        JSONObject ba = bad.optJSONObject("actions"), bd = bad.optJSONObject("destinations");
        check("".equals(componentActionTarget(ba, "bad_val")) && "".equals(componentActionTarget(ba, "null_val"))
            && "".equals(componentActionTarget(ba, "num_val")) && "".equals(componentActionTarget(ba, "../bad_key"))
            && "".equals(componentDestinationTarget(bd, "null_dest")) && "".equals(componentDestinationTarget(bd, "../bad_key"))
            && "/good".equals(componentDestinationTarget(bd, "ok")), "tampered");
        System.out.println("PASS");
    }
}`)
}

func TestAndroidFieldErrorsJVM(t *testing.T) {
	t.Parallel()
	class := javaSectionBetween(t, readAndroidSrc(t, "GofastrActivity.java"), "    static final class FieldErrors {", "    /** Which edit a composer shows,")
	runSingleJava(t, "FieldErrorsFixture", `import java.util.*;
public class FieldErrorsFixture {
`+class+`
    static final class Row implements FieldErrors.Field {
        final String label; String error = ""; int opened, revealed;
        Row(String l) { label = l; }
        public String label() { return label; } public void setError(String m) { error = m; }
        public void open() { opened++; } public void reveal() { revealed++; }
    }
    static final class Section implements FieldPanels.Panel {
        final List<Object> fields; boolean open;
        Section(Object... f) { fields = Arrays.asList(f); }
        public boolean holds(Object f) { return fields.contains(f); } public boolean isOpen() { return open; } public void toggle() { open = !open; }
    }
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        FieldErrors form = new FieldErrors();
        Row title = new Row("Title"), day = new Row("Reminder date"), amount = new Row("Amount");
        form.put("title", title); form.put("day", day); form.put("amount", amount);
        Map<String, String> errors = new LinkedHashMap<>();
        errors.put("amount", "Enter a number."); errors.put("owner", "Choose an owner."); errors.put("day", "Choose a date.");
        form.show("Check the form.", errors);
        check(title.error.isEmpty() && title.opened == 0 && title.revealed == 0, "title untouched");
        check(day.error.equals("Choose a date.") && amount.error.equals("Enter a number.") && day.opened == 1 && amount.opened == 1 && day.revealed == 1 && amount.revealed == 0, "refused fields");
        check(form.status().equals("Check the form.\nChoose an owner.") && form.spoken().equals("Reminder date: Choose a date.\nAmount: Enter a number.") && !(form.status() + form.spoken()).contains("owner:"), "status/spoken");
        form.clear("day"); form.clear("missing"); check(day.error.isEmpty() && amount.error.equals("Enter a number."), "clear one");
        form.show("Enter a number.", Map.of("amount", "Enter a number.", "owner", "Enter a number."));
        check(amount.error.equals("Enter a number.") && day.error.isEmpty() && form.status().equals("Enter a number.") && form.spoken().isEmpty(), "dedup message");
        form.show("Try again.", Map.of());
        check(amount.error.isEmpty() && amount.revealed == 1 && form.spoken().isEmpty() && !form.isEmpty(), "empty refusal");
        form.clear(); check(form.isEmpty(), "clear all");

        FieldPanels panels = new FieldPanels();
        Section details = new Section("labels", "estimate"), filters = new Section("team");
        panels.add(details); panels.add(filters);
        panels.open("title"); check(!details.open && !filters.open, "outside");
        panels.open("labels"); check(details.open && !filters.open, "open details");
        panels.open("estimate"); check(details.open, "stays open");
        panels.open("team"); check(details.open && filters.open, "open filters");
        filters.open = false; panels.clear(); panels.open("team"); check(!filters.open, "cleared panels");
        System.out.println("PASS");
    }
}`)
}

func TestAndroidActionOpenJVM(t *testing.T) {
	t.Parallel()
	host := readAndroidSrc(t, "GofastrActivity.java")
	section := func(start, end string) string { return javaSectionBetween(t, host, start, end) }
	src := string(mustVal(os.ReadFile("testdata/ActionOpenChecks.java"))(t))
	src = strings.Replace(src, "// Hello reply", section("                connection = reply.getString(\"connection\");", "                eventSource ="), 1)
	src = strings.Replace(src, "// Activity methods", section("    private JSONObject request(Frame", "    private void syncDisplayRoot(")+
		section("    @Override public void startActivityForResult(", "    /** Static, because Android gives the answer")+
		section("    private void mutate(Frame", "    private long eligibleBrightnessGeneration(")+
		section("    private void applyDeferred(", "    private void apply(Frame f,")+
		section("    private void settleService(", "    private void present(")+
		section("    private boolean canAct(Frame", "    @Override public boolean leftSinceAction()")+
		section("    static String composerValueKey(", "    static boolean composerAllowsTextChange(")+
		section("    static boolean composerSettledAccepted(", "    /** Puts the errors")+
		section("    static final class ComposerEditState ", "    static int composerPinnedScrollY(")+
		section("    private void checkpoint(Frame", "    private void refresh(Frame")+
		section("    private static final String COMPOSER_CHANGED", "    private boolean interactionsAllowed(")+
		section("    private void switchTab(", "    @Override public void onBackPressed()")+
		section("    private void back()", "    private void leave(")+
		section("    private void stopWatch()", "    private boolean error("), 1)
	src = strings.Replace(src, "// Navigation effects", section("        JSONObject nav=response.optJSONObject(\"navigation\");", "        if(response.has(\"presentation\"))"), 1)
	src = strings.Replace(src, "// Deferred response", section("        if(!foreground){f.deferredResponse=", "        Map<String,String> effects=")+
		section("        if (response.has(\"composerInsert\")", "        if(response.has(\"share\"))"), 1)
	src = strings.Replace(src, "// Frame methods", section("        void changed(", "        void syncSliderInteractivity(")+
		section("        private void setComposerText(", "        void syncComposerBar("), 1)
	src = strings.Replace(src, "// Composer field methods", section("            @Override public void show(CharSequence text)", "        boolean composerSending,"), 1)
	dir := t.TempDir()
	files := append(writeJavaFiles(t, dir, orgJSONStubs), "JSON.java", "OpenGate.java",
		writeJavaFile(t, dir, "android/os/Build.java", baseBuildStub),
		writeJavaFile(t, dir, "android/text/InputFilter.java", "package android.text; public interface InputFilter {}"),
		writeJavaFile(t, dir, "ActionOpenChecks.java", src))
	out := runJavaClass(t, compileJava(t, dir, files), "dev.gofastr.nativeui.ActionOpenChecks", nil, nil)
	var traces map[string][]nativeui.Command
	must(t, json.Unmarshal([]byte(out), &traces))
	for _, kind := range []string{"push", "sheet", "replace"} {
		t.Run(kind, func(t *testing.T) { verifyAndroidCheckpointDuringOpen(t, kind, traces[kind]) })
	}
}

// Replay the host's commands against two editors sharing a durable draft key.
func verifyAndroidCheckpointDuringOpen(t *testing.T, kind string, commands []nativeui.Command) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	writes := 0
	editor := func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
		if req.Route == "/items/1" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nativeui.Screen{}, ctx.Err()
			}
		}
		return nativeui.Screen{Title: "Editor", Actions: []nativeui.Action{{ID: "save", Label: "Save", Commit: true}},
			Form: &nativeui.Form{Draft: &nativeui.Draft{Key: "shared"}, Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text"}}}}, nil
	}
	actions := map[string]nativeui.Handle{"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		writes++
		return nativeui.Result{Navigation: &nativeui.Navigation{Kind: kind, Route: "/items/1"}}, nil
	}}
	app := mustVal(nativeui.New("/new", nativeui.Route{Path: "/new", Screen: editor, Actions: actions},
		nativeui.Route{Path: "/items/1", Screen: editor, Actions: actions}))(t)
	store := mustVal(behavior.NewFileDraftStore(t.TempDir()))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: store}))(t)
	hello := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable},
		Operations:   map[nativeui.Capability][]string{nativeui.CapabilityNavigation: {"deferred-open", "replace"}},
	}})
	first := sendRuntimeJSON(t, rt, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/new"})
	instances := map[string]string{"form": first.Instance}
	opened := make(chan nativeui.Reply, 1)
	var effect string
	checkedOpen := false
	for _, cmd := range commands {
		cmd.Version, cmd.Connection, cmd.Instance = 1, hello.Connection, instances[cmd.Instance]
		if cmd.Kind == "open" {
			cmd.Retaining = instances[cmd.Retaining]
			go func() { opened <- rt.Handle(ctx, cmd) }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("destination read did not start")
			}
			continue
		}
		if cmd.Receipt != nil {
			cmd.Receipt.ID = effect
		}
		reply := sendRuntimeJSON(t, rt, cmd)
		if cmd.Kind == "complete" {
			effect = reply.EffectIDs["navigation"]
		}
		if cmd.Kind == "checkpoint" && !checkedOpen {
			draft, found, err := store.Load(ctx, "shared")
			if err != nil || !found || draft.Current["title"] != "Latest" || reply.Editor == nil || !reply.Editor.DraftStored || ctx.Err() != nil {
				t.Fatalf("draft not durable during open: %+v, %v", draft, err)
			}
			close(release)
			select {
			case next := <-opened:
				if kind != "replace" {
					if next.Error == nil || next.Error.Code != "conflict" || next.Instance != "" {
						t.Fatalf("expected a retained draft conflict, got %+v", next)
					}
				} else if next.Error != nil || next.Instance == "" {
					t.Fatalf("replacement failed: %+v", next.Error)
				}
				checkedOpen = true
				instances["next"] = next.Instance
			case <-ctx.Done():
				t.Fatal("destination read did not return after the checkpoint")
			}
		}
	}
	if writes != 1 || !checkedOpen {
		t.Fatalf("expected one write and a cancelled open, got %d writes and %v", writes, instances)
	}
}

func TestAndroidOpenGateJVM(t *testing.T) {
	t.Parallel()
	requireJDK(t)
	assertContainsAll(t, "GofastrActivity.java open wiring", readAndroidSrc(t, "GofastrActivity.java"),
		"int id=opens.begin(reuse!=null);", "if(generation!=privacyGeneration || !opens.end(id)){",
		"if(current!=null && current!=frame) cancelRefresh();",
		`open(tab.optString("route"),new LinkedHashMap<>(),"push",null,id);`,
		"else if(!target.isEmpty()) activeTab=target;", "if(opens.cancelAsked()) { navigationPending=false;",
	)
	dir := t.TempDir()
	files := writeJavaFiles(t, dir, map[string]string{
		"dev/gofastr/nativeui/OpenGate.java": readAndroidSrc(t, "OpenGate.java"),
		"dev/gofastr/nativeui/OpenGateCheck.java": `package dev.gofastr.nativeui;
public final class OpenGateCheck {
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    public static void main(String[] args) {
        OpenGate g = new OpenGate();
        int refresh = g.begin(true); check(refresh != 0 && g.pending(), "refresh starts");
        int tap = g.begin(false); check(tap != 0 && !g.end(refresh) && g.begin(false) == 0 && g.begin(true) == 0 && g.end(tap) && !g.pending(), "tap replaces refresh");
        refresh = g.begin(true); g.cancelRefresh(); check(!g.end(refresh), "cancelled refresh");
        int next = g.begin(true); check(next != 0 && !g.end(refresh) && g.end(next), "next refreshes");
        tap = g.begin(false); g.cancelRefresh(); check(g.pending(), "only refresh cancelled");
        g.cancel(); check(!g.end(tap), "tab cancels open");
        tap = g.begin(false); check(g.cancelAsked() && !g.end(tap) && !g.cancelAsked(), "cancelAsked");
        refresh = g.begin(true); check(!g.cancelAsked() && g.end(refresh), "visible tab keeps refresh");
        System.out.println("open gate ok");
    }
}`,
	})
	out := runJavaClass(t, compileJava(t, dir, files), "dev.gofastr.nativeui.OpenGateCheck", nil, nil)
	if !strings.Contains(out, "open gate ok") {
		t.Fatalf("unexpected output: %s", out)
	}
}

// A watch sent while an open is pending names the instance that open replaces.
// Go refuses it, and the refusal's message used to stay on the screen.
func TestAndroidWatchWaitsForPendingOpen(t *testing.T) {
	source := strings.ReplaceAll(readAndroidSrc(t, "GofastrActivity.java"), "\r\n", "\n")
	_, watch, ok := strings.Cut(source, "private void watch(Frame f) {")
	if !ok {
		t.Fatal("watch is missing")
	}
	guard, _, ok := strings.Cut(watch, "return;")
	if !ok || !strings.Contains(guard, "navigationPending") {
		t.Fatal("watch must not start while an open is pending")
	}
	_, open, ok := strings.Cut(source, "private void open(String route")
	if !ok {
		t.Fatal("open is missing")
	}
	settled, failed, shown := strings.Index(open, "navigationPending=false;"), strings.Index(open, "watch(current); return;"), strings.Index(open, "show(f);")
	if settled < 0 || failed < settled || shown < settled {
		t.Fatal("open must clear navigationPending before it resumes the watch")
	}
}

func TestAndroidSemanticIcons(t *testing.T) {
	src, err := os.ReadFile("../../nativeui/screen.go")
	if err != nil {
		t.Fatal(err)
	}
	symbols := readAndroidSrc(t, "Appearance.java")
	names := regexp.MustCompile(`(?m)^\s*Icon\w+\s+Icon\s*=\s*("[^"]+")`).FindAllSubmatch(src, -1)
	if len(names) == 0 {
		t.Fatal("no semantic icons found")
	}
	for _, match := range names {
		if !strings.Contains(symbols, "case "+string(match[1])+":") {
			t.Errorf("missing Android drawing for %s", match[1])
		}
	}
}
