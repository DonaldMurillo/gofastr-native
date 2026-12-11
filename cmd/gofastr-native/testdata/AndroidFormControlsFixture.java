package dev.gofastr.nativeui;

import android.content.Context;
import android.text.InputType;
import android.text.method.HideReturnsTransformationMethod;
import android.text.method.PasswordTransformationMethod;
import android.view.View;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.EditorInfo;
import org.json.JSONArray;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Controlled JVM fixture exercising unmodified render/android/FormControls.java
 * against real Go-marshaled nativeui.Screen JSON payloads.
 */
public final class AndroidFormControlsFixture {
    public static void main(String[] args) throws Exception {
        if (args.length < 9) {
            throw new AssertionError("expected 9 JSON payload paths, got " + args.length);
        }
        JSONObject numberScreen = readJSON(args[0]);
        JSONObject secureScreen = readJSON(args[1]);
        JSONObject sliderScreen = readJSON(args[2]);
        JSONObject progress0Screen = readJSON(args[3]);
        JSONObject progress1Screen = readJSON(args[4]);
        JSONObject progress2Screen = readJSON(args[5]);
        JSONObject progress4Screen = readJSON(args[6]);
        JSONObject customSecureScreen = readJSON(args[7]);
        JSONObject customSliderScreen = readJSON(args[8]);

        verifyNumberControls(numberScreen);
        verifySecureTextControls(secureScreen, customSecureScreen);
        verifySliderControls(sliderScreen, customSliderScreen);
        verifyPasswordAccessibility(secureScreen);
        verifySliderKeyboard(customSliderScreen);
        verifyProgressControls(progress0Screen, progress1Screen, progress2Screen, progress4Screen);
    }

    private static JSONObject readJSON(String path) throws Exception {
        String raw = Files.readString(Path.of(path), StandardCharsets.UTF_8);
        return new JSONObject(raw);
    }

    private static void verifyNumberControls(JSONObject screen) {
        Context ctx = new Context();
        JSONArray fields = screen.getJSONObject("form").getJSONArray("fields");
        JSONObject offsetField = fields.getJSONObject(0);
        JSONObject referenceField = fields.getJSONObject(1);

        List<String> edits = new ArrayList<>();
        AtomicBoolean interactive = new AtomicBoolean(true);
        FormControls.NumberControl offset = new FormControls.NumberControl(
                ctx, FormControls.Stylist.DEFAULT, offsetField, "", interactive::get, edits::add);

        int expectedSignedDecimal = InputType.TYPE_CLASS_NUMBER
                | InputType.TYPE_NUMBER_FLAG_SIGNED
                | InputType.TYPE_NUMBER_FLAG_DECIMAL;
        check(offset.input.inputType == expectedSignedDecimal,
                "Gallery offset inputType=" + offset.input.inputType);
        check(offset.input.singleLine, "number field must be single-line");
        check(offset.input.isEnabled(), "enabled number field should be enabled");
        check("native.field.offset".equals(offset.input.getTag()), "number field tag");

        offset.setError("Enter a number from -10.5 to 10.5.");
        check("Enter a number from -10.5 to 10.5.".equals(offset.input.error), "EditText error set");
        check(offset.errorView.getVisibility() == View.VISIBLE, "error view visible");
        check(offset.input.getContentDescription().contains("Enter a number from -10.5 to 10.5."),
                "error reflected in description");

        offset.input.simulateUserText("-1.");
        offset.input.simulateUserText("-1.50");
        check(edits.equals(List.of("-1.", "-1.50")), "number edits propagated: " + edits);
        check(offset.input.error == null && offset.errorView.getVisibility() == View.GONE,
                "editing clears number field error");

        offset.setValue("2.25");
        check("2.25".equals(offset.input.getText().toString()), "programmatic setValue updated text");
        check(edits.size() == 2, "programmatic setValue must not fire onChange");

        interactive.set(false);
        offset.input.simulateUserText("9.9");
        check(edits.size() == 2, "inactive number field must not fire onChange");

        List<String> disabledEdits = new ArrayList<>();
        FormControls.NumberControl reference = new FormControls.NumberControl(
                ctx, FormControls.Stylist.DEFAULT, referenceField, referenceField.optString("value"),
                () -> true, disabledEdits::add);
        int expectedUnsignedDecimal = InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_DECIMAL;
        check(reference.input.inputType == expectedUnsignedDecimal,
                "non-negative number range must omit SIGNED flag: " + reference.input.inputType);
        check(!reference.input.isEnabled(), "disabled number field must be disabled");
        check("0".equals(reference.input.getText().toString()), "disabled number keeps initial value");
        reference.input.simulateUserText("5");
        check(disabledEdits.isEmpty(), "disabled number field ignored user edits");

        // Input type matrix: integer vs decimal vs signed.
        check(FormControls.numberInputType(json("{\"min\":0,\"max\":100,\"decimals\":0}"))
                == InputType.TYPE_CLASS_NUMBER, "unsigned integer via decimals=0");
        check(FormControls.numberInputType(json("{\"min\":-50,\"max\":50,\"decimals\":0}"))
                == (InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_SIGNED),
                "signed integer via decimals=0");
        check(FormControls.numberInputType(json("{\"min\":0,\"max\":100,\"step\":1}"))
                == InputType.TYPE_CLASS_NUMBER, "unsigned integer via step=1");
        check(FormControls.numberInputType(json("{\"min\":-10,\"max\":10,\"step\":1}"))
                == (InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_SIGNED),
                "signed integer via step=1");
        check(FormControls.numberInputType(json("{\"min\":0,\"max\":100,\"step\":0.5}"))
                == expectedUnsignedDecimal, "unsigned decimal via fractional step");
        check(FormControls.numberInputType(json("{\"min\":-10,\"max\":10,\"decimals\":2}"))
                == expectedSignedDecimal, "signed decimal via decimals=2");
        check(FormControls.numberInputType(json("{\"min\":0,\"max\":100}"))
                == expectedUnsignedDecimal, "standard unsigned nativeui.NumberRange allows decimals");

        // Read-only number field.
        List<String> readOnlyEdits = new ArrayList<>();
        FormControls.NumberControl readOnly = new FormControls.NumberControl(
                ctx, FormControls.Stylist.DEFAULT,
                json("{\"key\":\"ro\",\"label\":\"Fixed\",\"kind\":\"number\",\"readOnly\":true,\"number\":{\"min\":0,\"max\":10}}"),
                "4", () -> true, readOnlyEdits::add);
        check(readOnly.input.isEnabled() && readOnly.input.focusable && readOnly.input.keyListener == null
                && !readOnly.input.cursorVisible, "read-only number field keeps focus and blocks keyboard edits");
        readOnly.input.simulateUserText("7");
        check(readOnlyEdits.isEmpty(), "read-only number field ignored edits");
    }

    private static void verifySecureTextControls(JSONObject galleryScreen, JSONObject customScreen) {
        Context ctx = new Context();
        JSONObject sampleField = galleryScreen.getJSONObject("form").getJSONArray("fields").getJSONObject(0);

        List<String> edits = new ArrayList<>();
        FormControls.SecureTextControl sample = new FormControls.SecureTextControl(
                ctx, FormControls.Stylist.DEFAULT, sampleField, () -> true, edits::add);

        check(!sample.isRevealed(), "secure field must start masked");
        check(sample.input.singleLine, "secure field must be single-line");
        check(sample.input.inputType == FormControls.SECURE_MASKED_INPUT_TYPE, "masked inputType");
        check(sample.input.transformationMethod instanceof PasswordTransformationMethod,
                "masked transformation method");
        check(!sample.input.saveEnabled, "secure field disables View state saving");
        check(sample.input.importantForAutofill == View.IMPORTANT_FOR_AUTOFILL_NO,
                "secure field opts out of autofill");
        check((sample.input.imeOptions & EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING) != 0,
                "secure field disables IME personalized learning");
        check("Show".equals(sample.toggleButton.getText()), "initial toggle text");
        check("Show Sample text".equals(sample.toggleButton.getContentDescription()),
                "initial toggle TalkBack description");
        check("Sample text (required)".equals(sample.input.getContentDescription()),
                "secure input accessible label");
        check("native.field.sample".equals(sample.input.getTag()), "secure input tag");
        check("native.field.sample.toggle".equals(sample.toggleButton.getTag()), "secure toggle tag");

        String secret = "blue kite secret-99";
        sample.input.simulateUserText(secret);
        check(edits.equals(List.of(secret)) && secret.equals(sample.value()), "live secret captured");
        assertNoSecretLeak(sample, secret);

        // Toggle reveal -> Hide.
        sample.input.setSelection(4, 9);
        sample.toggleButton.performClick();
        check(sample.isRevealed(), "toggle reveals secret");
        check(sample.input.inputType == FormControls.SECURE_REVEALED_INPUT_TYPE, "revealed inputType");
        check(sample.input.transformationMethod instanceof HideReturnsTransformationMethod,
                "revealed transformation method");
        check("Hide".equals(sample.toggleButton.getText()), "revealed toggle text");
        check("Hide Sample text".equals(sample.toggleButton.getContentDescription()),
                "revealed toggle TalkBack description");
        check(sample.input.getSelectionStart() == 4 && sample.input.getSelectionEnd() == 9,
                "toggle preserves caret selection");
        assertNoSecretLeak(sample, secret);

        // Re-mask on pause / screen leave.
        sample.remask();
        check(!sample.isRevealed(), "remask restores masked state");
        check(sample.input.inputType == FormControls.SECURE_MASKED_INPUT_TYPE, "remask restores inputType");
        check(sample.input.transformationMethod instanceof PasswordTransformationMethod,
                "remask restores PasswordTransformationMethod");
        check("Show".equals(sample.toggleButton.getText())
                && "Show Sample text".equals(sample.toggleButton.getContentDescription()),
                "remask restores toggle text and description");
        check(secret.equals(sample.value()), "remask does not destroy unsubmitted text");

        // Error display never echoes the secret.
        sample.setError("Type blue kite.");
        check("Type blue kite.".equals(sample.input.error), "secure field displays validation error");
        assertNoSecretLeak(sample, secret);

        // Draft restore cannot inject a value into a secure field.
        sample.setValue("should-not-restore");
        check(secret.equals(sample.value()), "setValue with non-empty draft value must not overwrite secure field");

        // Clear after accepted action / dispose.
        sample.toggleButton.performClick();
        check(sample.isRevealed(), "re-revealed before clear");
        sample.clear();
        check(!sample.isRevealed(), "clear re-masks secure field");
        check(sample.value().isEmpty() && sample.input.getText().toString().isEmpty(),
                "clear empties secure value and EditText");
        check(sample.input.error == null && sample.errorView.getVisibility() == View.GONE,
                "clear removes stale error");

        // Disabled and readOnly secure fields from real Go-marshaled screen.
        JSONArray customFields = customScreen.getJSONObject("form").getJSONArray("fields");
        JSONObject disabledField = customFields.getJSONObject(0);
        JSONObject readOnlyField = customFields.getJSONObject(1);

        List<String> blocked = new ArrayList<>();
        FormControls.SecureTextControl disabledCtrl = new FormControls.SecureTextControl(
                ctx, FormControls.Stylist.DEFAULT, disabledField, () -> true, blocked::add);
        check(!disabledCtrl.input.isEnabled() && !disabledCtrl.toggleButton.isEnabled(),
                "disabled secure field disables input and toggle");
        disabledCtrl.input.simulateUserText("x");
        disabledCtrl.toggleButton.performClick();
        check(blocked.isEmpty() && !disabledCtrl.isRevealed(), "disabled secure field rejects input and toggle");

        FormControls.SecureTextControl readOnlyCtrl = new FormControls.SecureTextControl(
                ctx, FormControls.Stylist.DEFAULT, readOnlyField, () -> true, blocked::add);
        check(readOnlyCtrl.input.isEnabled() && readOnlyCtrl.input.focusable
                && readOnlyCtrl.input.keyListener == null && !readOnlyCtrl.toggleButton.isEnabled(),
                "read-only secure field takes focus, refuses edits, disables toggle");
        readOnlyCtrl.input.simulateUserText("y");
        readOnlyCtrl.toggleButton.performClick();
        check(blocked.isEmpty() && !readOnlyCtrl.isRevealed(), "read-only secure field rejects input and toggle");
    }

    private static void assertNoSecretLeak(FormControls.SecureTextControl control, String secret) {
        for (String text : Arrays.asList(
                control.labelView.getText().toString(),
                control.input.getContentDescription(),
                control.input.hint,
                control.toggleButton.getText().toString(),
                control.toggleButton.getContentDescription(),
                control.errorView.getText().toString(),
                control.input.error)) {
            if (text != null && text.contains(secret)) {
                throw new AssertionError("secret value leaked into UI metadata: " + text);
            }
        }
    }

    private static void verifyPasswordAccessibility(JSONObject screen) {
        JSONObject field = screen.getJSONObject("form").getJSONArray("fields").getJSONObject(0);
        FormControls.SecureTextControl control = new FormControls.SecureTextControl(
                new Context(), FormControls.Stylist.DEFAULT, field, () -> true, null);
        check(control.input.hint.equals(control.input.createAccessibilityNodeInfo().getText()),
                "empty secure input retains its accessible hint");

        control.input.simulateUserText("initial password");
        control.toggleReveal();
        check(control.isRevealed(), "password is visually revealed before accessibility check");
        checkPasswordAccessibility(control, "initial password", "revealed edit", "revealed");

        control.remask();
        check(!control.isRevealed(), "password is visually masked before accessibility check");
        checkPasswordAccessibility(control, "revealed edit", "masked edit", "masked");
    }

    private static void checkPasswordAccessibility(FormControls.SecureTextControl control,
            String before, String after, String mode) {
        control.input.simulateUserText(after);
        AccessibilityNodeInfo info = control.input.createAccessibilityNodeInfo();
        String masked = "\u2022".repeat(after.length());
        check(masked.contentEquals(info.getText()), mode + " accessibility node must mask text");
        check(info.isPassword() && info.getInputType() == FormControls.SECURE_MASKED_INPUT_TYPE,
                mode + " accessibility node must identify as a password");

        AccessibilityEvent event = control.input.lastTextChange;
        check(event.isPassword(), mode + " accessibility text-change event must identify as a password");
        check(event.getText().equals(List.of(masked)), mode + " accessibility event must mask current text");
        check("\u2022".repeat(before.length()).contentEquals(event.getBeforeText()),
                mode + " accessibility event must mask previous text");
    }

    private static void verifySliderKeyboard(JSONObject screen) {
        JSONObject field = screen.getJSONObject("form").getJSONArray("fields").getJSONObject(1);
        List<String> edits = new ArrayList<>();
        FormControls.SliderControl control = new FormControls.SliderControl(
                new Context(), FormControls.Stylist.DEFAULT, field, field.optString("value"),
                () -> true, edits::add);
        check(control.seekBar.getMax() == 100 && control.seekBar.getProgress() == 50,
                "keyboard slider starts in the center of a 100-step range");
        control.seekBar.simulateArrowKey(1);
        check(control.seekBar.getProgress() == 51 && "2".equals(control.value()),
                "right arrow advances one slider step");
        control.seekBar.simulateArrowKey(-1);
        control.seekBar.simulateArrowKey(-1);
        check(control.seekBar.getProgress() == 49 && "-2".equals(control.value()),
                "left arrow advances one slider step");
        check(edits.equals(List.of("2", "0", "-2")), "each keyboard step emits its value");
    }

    private static void verifySliderControls(JSONObject galleryScreen, JSONObject customScreen) {
        Context ctx = new Context();
        JSONArray fields = galleryScreen.getJSONObject("form").getJSONArray("fields");
        JSONObject gainField = fields.getJSONObject(0);
        JSONObject refField = fields.getJSONObject(1);

        AtomicBoolean interactive = new AtomicBoolean(true);
        List<String> edits = new ArrayList<>();
        FormControls.SliderControl gain = new FormControls.SliderControl(
                ctx, FormControls.Stylist.DEFAULT, gainField, gainField.optString("value"),
                interactive::get, edits::add);

        check(gain.seekBar.getMax() == 8, "(-12..12 step 3) max steps == 8, got " + gain.seekBar.getMax());
        check(gain.seekBar.getProgress() == 4, "initial 0 maps to progress 4, got " + gain.seekBar.getProgress());
        check("0".equals(gain.value()) && "0".equals(gain.valueView.getText().toString()), "initial slider label");
        check("Gain (dB): 0".equals(gain.seekBar.getContentDescription()), "initial slider TalkBack description");
        check("native.field.gain".equals(gain.seekBar.getTag()), "slider view tag");

        gain.seekBar.simulateUserProgress(0);
        check("-12".equals(gain.value()) && "-12".equals(gain.valueView.getText().toString())
                && "Gain (dB): -12".equals(gain.seekBar.getContentDescription()), "slider min endpoint");
        gain.seekBar.simulateUserProgress(5);
        check("3".equals(gain.value()) && "Gain (dB): 3".equals(gain.seekBar.getContentDescription()), "slider step 3");
        gain.seekBar.simulateUserProgress(8);
        check("12".equals(gain.value()) && "Gain (dB): 12".equals(gain.seekBar.getContentDescription()), "slider max endpoint");
        check(edits.equals(List.of("-12", "3", "12")), "slider edits: " + edits);

        // Out-of-range user progress clamps to endpoints.
        gain.seekBar.simulateUserProgress(99);
        check(gain.seekBar.getProgress() == 8 && "12".equals(gain.value()) && edits.size() == 3,
                "overflow clamps to max without duplicate edit");
        gain.seekBar.simulateUserProgress(-5);
        check(gain.seekBar.getProgress() == 0 && "-12".equals(gain.value()) && edits.size() == 4,
                "underflow clamps to min");

        // Programmatic clamping and snapping (tie toward max).
        gain.setValue("-100");
        check("-12".equals(gain.value()) && gain.seekBar.getProgress() == 0, "clamp low");
        gain.setValue("100");
        check("12".equals(gain.value()) && gain.seekBar.getProgress() == 8, "clamp high");
        gain.setValue("2");
        check("3".equals(gain.value()) && gain.seekBar.getProgress() == 5, "snap 2 -> 3");
        gain.setValue("-1.5");
        check("0".equals(gain.value()) && gain.seekBar.getProgress() == 4, "tie -1.5 rounds toward max (0)");
        check(edits.size() == 4, "programmatic setValue must not emit onChange");

        // Validation error display and clear on move.
        gain.setError("Choose a valid step.");
        check(gain.errorView.getVisibility() == View.VISIBLE
                && gain.seekBar.getContentDescription().contains("Choose a valid step."),
                "slider error exposed visually and to TalkBack");
        gain.seekBar.simulateUserProgress(6);
        check("6".equals(gain.value()) && gain.errorView.getVisibility() == View.GONE
                && "Gain (dB): 6".equals(gain.seekBar.getContentDescription()),
                "moving slider clears error");

        // Busy / modal gating blocks slider moves and reverts SeekBar position.
        interactive.set(false);
        gain.setInteractive(false);
        check(!gain.seekBar.isEnabled(), "busy/modal disables SeekBar");
        int countBeforeBusy = edits.size();
        gain.seekBar.simulateUserProgress(1);
        check(gain.seekBar.getProgress() == 6 && "6".equals(gain.value()) && edits.size() == countBeforeBusy,
                "busy/modal reverted SeekBar and blocked edit");

        // Disabled Gallery reference slider.
        List<String> refEdits = new ArrayList<>();
        FormControls.SliderControl ref = new FormControls.SliderControl(
                ctx, FormControls.Stylist.DEFAULT, refField, refField.optString("value"),
                () -> true, refEdits::add);
        check(!ref.seekBar.isEnabled(), "disabled slider is disabled");
        ref.seekBar.simulateUserProgress(7);
        check(ref.seekBar.getProgress() == 4 && "0".equals(ref.value()) && refEdits.isEmpty(),
                "disabled slider reverted and emitted no edit");

        // Extreme int16 range from real Go-marshaled screen (-32768..32767 step 65535).
        JSONObject wideField = customScreen.getJSONObject("form").getJSONArray("fields").getJSONObject(0);
        FormControls.SliderControl wide = new FormControls.SliderControl(
                ctx, FormControls.Stylist.DEFAULT, wideField, wideField.optString("value"),
                () -> true, v -> {});
        check(wide.seekBar.getMax() == 1 && wide.seekBar.getProgress() == 0 && "-32768".equals(wide.value()),
                "wide slider min endpoint");
        wide.seekBar.simulateUserProgress(1);
        check("32767".equals(wide.value()), "wide slider max endpoint");

        // Decimal slider range (negative to positive fractional steps).
        FormControls.SliderSpec decimalSpec = FormControls.SliderSpec.from(
                json("{\"min\":-1.5,\"max\":1.5,\"step\":0.5}"));
        check(decimalSpec.stepCount == 6, "decimal slider stepCount == 6");
        check("-1.5".equals(decimalSpec.valueForProgress(0)), "decimal min");
        check("0".equals(decimalSpec.valueForProgress(3)), "decimal zero");
        check("0.5".equals(decimalSpec.valueForProgress(4)), "decimal 0.5");
        check("1.5".equals(decimalSpec.valueForProgress(6)), "decimal max");
        check("0".equals(decimalSpec.canonicalValue("-0.2")), "decimal snap to 0");
        check("-1.5".equals(decimalSpec.canonicalValue("-9.9")), "decimal clamp low");
        check("1.5".equals(decimalSpec.canonicalValue("9.9")), "decimal clamp high");
    }

    private static void verifyProgressControls(JSONObject p0, JSONObject p1, JSONObject p2, JSONObject p4) {
        Context ctx = new Context();
        FormControls.ProgressControl control = new FormControls.ProgressControl(ctx, FormControls.Stylist.DEFAULT);
        check(control.view().getVisibility() == View.GONE, "progress hidden before first update");
        check("native.progress".equals(control.container.getTag()), "progress container tag");
        check("native.progress.bar".equals(control.bar.getTag()), "progress bar tag");

        // 0% (0 / 4)
        control.update(p0.getJSONObject("progress"));
        check(control.view().getVisibility() == View.VISIBLE, "progress visible at 0%");
        check(!control.bar.isIndeterminate() && control.bar.getMax() == 4 && control.bar.getProgress() == 0,
                "determinate 0/4");
        check("Files copied".equals(control.labelView.getText().toString()), "progress label");
        check("0 / 4 (0%)".equals(control.statusView.getText().toString()), "0% status text");
        check("Files copied: 0 of 4, 0%".equals(control.bar.getContentDescription()), "0% TalkBack description");

        // 25% (1 / 4)
        control.update(p1.getJSONObject("progress"));
        check(control.bar.getProgress() == 1 && "1 / 4 (25%)".equals(control.statusView.getText().toString())
                && "Files copied: 1 of 4, 25%".equals(control.bar.getContentDescription()), "25% update");

        // 50% (2 / 4)
        control.update(p2.getJSONObject("progress"));
        check(control.bar.getProgress() == 2 && "2 / 4 (50%)".equals(control.statusView.getText().toString())
                && "Files copied: 2 of 4, 50%".equals(control.bar.getContentDescription()), "50% update");

        // 100% (4 / 4)
        control.update(p4.getJSONObject("progress"));
        check(control.bar.getProgress() == 4 && "4 / 4 (100%)".equals(control.statusView.getText().toString())
                && "Files copied: 4 of 4, 100%".equals(control.bar.getContentDescription()), "100% update");

        // Clamped out-of-range values.
        control.update(json("{\"label\":\"Upload\",\"value\":-5,\"max\":10}"));
        check(!control.bar.isIndeterminate() && control.bar.getProgress() == 0
                && "0 / 10 (0%)".equals(control.statusView.getText().toString()), "negative progress clamped to 0");
        control.update(json("{\"label\":\"Upload\",\"value\":15,\"max\":10}"));
        check(!control.bar.isIndeterminate() && control.bar.getProgress() == 10
                && "10 / 10 (100%)".equals(control.statusView.getText().toString()), "overflow progress clamped to max");

        // Indeterminate flag and non-positive max.
        control.update(json("{\"label\":\"Syncing\",\"indeterminate\":true,\"value\":2,\"max\":10}"));
        check(control.bar.isIndeterminate() && "In progress".equals(control.statusView.getText().toString())
                && "Syncing: in progress".equals(control.bar.getContentDescription()), "explicit indeterminate");

        control.update(json("{\"label\":\"Preparing\",\"value\":0,\"max\":0}"));
        check(control.bar.isIndeterminate() && "In progress".equals(control.statusView.getText().toString())
                && "Preparing: in progress".equals(control.bar.getContentDescription()), "zero max becomes indeterminate");

        // Removal hides the progress container.
        control.update(null);
        check(control.view().getVisibility() == View.GONE, "null progress hides container");
    }

    private static JSONObject json(String raw) {
        return new JSONObject(raw);
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
