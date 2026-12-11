package dev.gofastr.nativeui;

import android.content.Context;
import android.os.Build;
import android.text.Editable;
import android.text.InputType;
import android.text.TextWatcher;
import android.text.method.HideReturnsTransformationMethod;
import android.text.method.PasswordTransformationMethod;
import android.view.Gravity;
import android.view.View;
import android.view.accessibility.AccessibilityEvent;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.EditorInfo;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.SeekBar;
import android.widget.TextView;
import org.json.JSONObject;
import java.math.BigDecimal;
import java.util.Arrays;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;

/**
 * Native Android form and status controls for number-field/v1,
 * secure-text-field/v1, slider/v1, and progress/v1.
 */
final class FormControls {
    static final String CAPABILITY_NUMBER_FIELD = "number-field/v1";
    static final String CAPABILITY_SECURE_TEXT_FIELD = "secure-text-field/v1";
    static final String CAPABILITY_SLIDER = "slider/v1";
    static final String CAPABILITY_PROGRESS = "progress/v1";

    static final int SECURE_MASKED_INPUT_TYPE =
            InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS;
    static final int SECURE_REVEALED_INPUT_TYPE =
            InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS;

    private FormControls() {}

    /** Minimal styling and identification hooks supplied by the host activity. */
    interface Stylist {
        int dp(int size);
        void styleSectionLabel(TextView view);
        void styleValueLabel(TextView view);
        void styleErrorLabel(TextView view);
        void styleInput(EditText view);
        void styleToggleButton(Button view);
        void styleSurface(View view);
        void styleSlider(SeekBar view);
        void styleProgress(ProgressBar view);
        void identify(View view, String id);

        Stylist DEFAULT = new Stylist() {
            @Override public int dp(int size) { return size; }
            @Override public void styleSectionLabel(TextView view) {}
            @Override public void styleValueLabel(TextView view) {}
            @Override public void styleErrorLabel(TextView view) {}
            @Override public void styleInput(EditText view) {}
            @Override public void styleToggleButton(Button view) {}
            @Override public void styleSurface(View view) {}
            @Override public void styleSlider(SeekBar view) {}
            @Override public void styleProgress(ProgressBar view) {}
            @Override public void identify(View view, String id) { view.setTag(id); }
        };
    }

    /** Common surface for error display and value adoption on a mounted control. */
    interface FieldControl {
        View rootView();
        View inputView();
        void setValue(String value);
        void setError(String message);
        void setInteractive(boolean interactive);
    }

    static boolean isWholeNumber(double value) {
        return Double.isFinite(value) && Math.rint(value) == value;
    }

    /**
     * Resolves Android EditText inputType flags from field.number metadata.
     * Supports standard nativeui.NumberRange (min/max floats) as well as optional
     * decimals/step constraints.
     */
    static int numberInputType(JSONObject numberSpec) {
        int type = InputType.TYPE_CLASS_NUMBER;
        if (numberSpec == null || !numberSpec.has("min") || numberSpec.optDouble("min", -1.0) < 0.0) {
            type |= InputType.TYPE_NUMBER_FLAG_SIGNED;
        }
        boolean decimal;
        if (numberSpec != null && numberSpec.has("decimals")) {
            decimal = numberSpec.optInt("decimals", 0) > 0;
        } else if (numberSpec != null && numberSpec.has("step")) {
            double step = numberSpec.optDouble("step", 0.0);
            double min = numberSpec.optDouble("min", 0.0);
            double max = numberSpec.optDouble("max", 0.0);
            decimal = !(step >= 1.0 && isWholeNumber(step) && isWholeNumber(min) && isWholeNumber(max));
        } else {
            decimal = true;
        }
        if (decimal) {
            type |= InputType.TYPE_NUMBER_FLAG_DECIMAL;
        }
        return type;
    }

    private static String accessibleLabel(String label, boolean required) {
        return required && !label.isEmpty() ? label + " (required)" : label;
    }

    private static void applyReadOnly(EditText input) {
        input.setKeyListener(null);
        input.setFocusable(true);
        input.setFocusableInTouchMode(true);
        input.setCursorVisible(false);
    }

    private static TextView newErrorView(Context context, Stylist stylist, String key) {
        TextView error = new TextView(context);
        error.setText("");
        error.setVisibility(View.GONE);
        stylist.styleErrorLabel(error);
        stylist.identify(error, "native.field." + key + ".error");
        return error;
    }

    /** Single-line numeric form control for number-field/v1. */
    static final class NumberControl implements FieldControl {
        final String key;
        final String label;
        final boolean disabled;
        final boolean readOnly;
        final boolean required;
        final LinearLayout container;
        final TextView labelView;
        final EditText input;
        final TextView errorView;
        private boolean updating;

        NumberControl(Context context, Stylist stylist, JSONObject field, String initialValue,
                BooleanSupplier canInteract, Consumer<String> onChange) {
            this.key = field.optString("key");
            this.label = field.optString("label");
            this.disabled = field.optBoolean("disabled");
            this.readOnly = field.optBoolean("readOnly");
            this.required = field.optBoolean("required");

            this.container = new LinearLayout(context);
            this.container.setOrientation(LinearLayout.VERTICAL);

            this.labelView = new TextView(context);
            this.labelView.setText(label);
            stylist.styleSectionLabel(labelView);
            this.container.addView(labelView, new LinearLayout.LayoutParams(-1, -2));

            this.input = new EditText(context);
            this.input.setSingleLine(true);
            this.input.setInputType(numberInputType(field.optJSONObject("number")));
            this.input.setGravity(Gravity.CENTER_VERTICAL | Gravity.START);
            String placeholder = field.optString("placeholder");
            this.input.setHint(placeholder.isEmpty() ? label : placeholder);
            this.input.setContentDescription(accessibleLabel(label, required));
            stylist.styleInput(input);

            String start = initialValue == null ? "" : initialValue;
            this.updating = true;
            this.input.setText(start);
            this.updating = false;

            if (disabled) {
                this.input.setEnabled(false);
            } else if (readOnly) {
                applyReadOnly(this.input);
            }

            stylist.identify(input, "native.field." + key);
            this.container.addView(input, new LinearLayout.LayoutParams(-1, -2));

            this.errorView = newErrorView(context, stylist, key);
            this.container.addView(errorView, new LinearLayout.LayoutParams(-1, -2));

            this.input.addTextChangedListener(new TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
                @Override public void onTextChanged(CharSequence s, int start, int before, int count) {
                    if (updating || disabled || readOnly) return;
                    if (canInteract != null && !canInteract.getAsBoolean()) return;
                    setError("");
                    if (onChange != null) onChange.accept(s.toString());
                }
                @Override public void afterTextChanged(Editable s) {}
            });
        }

        @Override public View rootView() { return container; }
        @Override public View inputView() { return input; }

        @Override public void setValue(String value) {
            String next = value == null ? "" : value;
            if (next.equals(input.getText().toString())) return;
            updating = true;
            input.setText(next);
            updating = false;
        }

        @Override public void setError(String message) {
            String text = message == null ? "" : message;
            input.setError(text.isEmpty() ? null : text);
            errorView.setText(text);
            errorView.setVisibility(text.isEmpty() ? View.GONE : View.VISIBLE);
            String base = accessibleLabel(label, required);
            input.setContentDescription(text.isEmpty() ? base : base + ", " + text);
        }

        @Override public void setInteractive(boolean interactive) {
            input.setEnabled(!disabled && interactive);
        }
    }

    /**
     * Password-masked single-line input for secure-text-field/v1.
     * Keeps accessibility text masked independently of the visual transformation.
     */
    private static final class PasswordEditText extends EditText {
        PasswordEditText(Context context) {
            super(context);
        }

        @Override public void onInitializeAccessibilityNodeInfo(AccessibilityNodeInfo info) {
            super.onInitializeAccessibilityNodeInfo(info);
            info.setPassword(true);
            info.setInputType(SECURE_MASKED_INPUT_TYPE);
            if (length() > 0) info.setText(mask(info.getText()));
        }

        @Override public void onInitializeAccessibilityEvent(AccessibilityEvent event) {
            super.onInitializeAccessibilityEvent(event);
            event.setPassword(true);
            event.setBeforeText(mask(event.getBeforeText()));
            event.getText().replaceAll(PasswordEditText::mask);
        }

        @Override public void onPopulateAccessibilityEvent(AccessibilityEvent event) {
            int firstNewText = event.getText().size();
            super.onPopulateAccessibilityEvent(event);
            if (length() > 0) {
                event.getText().subList(firstNewText, event.getText().size()).replaceAll(PasswordEditText::mask);
            }
        }

        // Preserve the UTF-16 offsets used by accessibility selection and text-change events.
        private static CharSequence mask(CharSequence text) {
            if (text == null) return null;
            char[] masked = new char[text.length()];
            Arrays.fill(masked, '\u2022');
            return new String(masked);
        }
    }

    /**
     * Keeps values out of persisted state, autofill, keyboard learning, and
     * accessibility/error descriptions, and re-masks whenever the screen suspends.
     */
    static final class SecureTextControl implements FieldControl {
        final String key;
        final String label;
        final boolean disabled;
        final boolean readOnly;
        final boolean required;
        final LinearLayout container;
        final TextView labelView;
        final LinearLayout fieldRow;
        final EditText input;
        final Button toggleButton;
        final TextView errorView;
        private final BooleanSupplier canInteract;
        private boolean revealed;
        private boolean updating;
        private String currentValue = "";

        SecureTextControl(Context context, Stylist stylist, JSONObject field,
                BooleanSupplier canInteract, Consumer<String> onChange) {
            this.key = field.optString("key");
            this.label = field.optString("label");
            this.disabled = field.optBoolean("disabled");
            this.readOnly = field.optBoolean("readOnly");
            this.required = field.optBoolean("required");
            this.canInteract = canInteract;

            this.container = new LinearLayout(context);
            this.container.setOrientation(LinearLayout.VERTICAL);

            this.labelView = new TextView(context);
            this.labelView.setText(label);
            stylist.styleSectionLabel(labelView);
            this.container.addView(labelView, new LinearLayout.LayoutParams(-1, -2));

            this.fieldRow = new LinearLayout(context);
            this.fieldRow.setOrientation(LinearLayout.HORIZONTAL);
            this.fieldRow.setGravity(Gravity.CENTER_VERTICAL);

            this.input = new PasswordEditText(context);
            this.input.setSingleLine(true);
            this.input.setGravity(Gravity.CENTER_VERTICAL | Gravity.START);
            this.input.setSaveEnabled(false);
            if (Build.VERSION.SDK_INT >= 26) {
                this.input.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
                this.input.setImeOptions(this.input.getImeOptions() | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
            }
            String placeholder = field.optString("placeholder");
            this.input.setHint(placeholder.isEmpty() ? label : placeholder);
            this.input.setContentDescription(accessibleLabel(label, required));
            stylist.styleInput(input);
            applyMasking(false);

            if (disabled) {
                this.input.setEnabled(false);
            } else if (readOnly) {
                applyReadOnly(this.input);
            }

            stylist.identify(input, "native.field." + key);
            this.fieldRow.addView(input, new LinearLayout.LayoutParams(0, -2, 1));

            this.toggleButton = new Button(context, null, android.R.attr.borderlessButtonStyle);
            this.toggleButton.setAllCaps(false);
            stylist.styleToggleButton(toggleButton);
            stylist.identify(toggleButton, "native.field." + key + ".toggle");
            this.toggleButton.setEnabled(!disabled && !readOnly);
            this.toggleButton.setOnClickListener(v -> toggleReveal());
            LinearLayout.LayoutParams toggleLayout = new LinearLayout.LayoutParams(-2, -2);
            toggleLayout.leftMargin = stylist.dp(8);
            this.fieldRow.addView(toggleButton, toggleLayout);
            updateToggleLabels();

            this.container.addView(fieldRow, new LinearLayout.LayoutParams(-1, -2));

            this.errorView = newErrorView(context, stylist, key);
            this.container.addView(errorView, new LinearLayout.LayoutParams(-1, -2));

            this.input.addTextChangedListener(new TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
                @Override public void onTextChanged(CharSequence s, int start, int before, int count) {
                    if (updating || disabled || readOnly) return;
                    if (canInteract != null && !canInteract.getAsBoolean()) return;
                    currentValue = s.toString();
                    setError("");
                    if (onChange != null) onChange.accept(currentValue);
                }
                @Override public void afterTextChanged(Editable s) {}
            });
        }

        boolean isRevealed() { return revealed; }

        String value() { return currentValue; }

        void toggleReveal() {
            if (disabled || readOnly) return;
            if (canInteract != null && !canInteract.getAsBoolean()) return;
            applyMasking(!revealed);
            updateToggleLabels();
        }

        /** Restores masked mode without revealing or logging the entered value. */
        void remask() {
            if (!revealed) {
                updateToggleLabels();
                return;
            }
            applyMasking(false);
            updateToggleLabels();
        }

        /** Clears both visibility and volatile text (e.g. after accepted submit or dispose). */
        void clear() {
            remask();
            currentValue = "";
            updating = true;
            input.setText("");
            updating = false;
            setError("");
        }

        private void applyMasking(boolean show) {
            int start = input.getSelectionStart();
            int end = input.getSelectionEnd();
            boolean wasUpdating = updating;
            updating = true;
            revealed = show;
            input.setInputType(show ? SECURE_REVEALED_INPUT_TYPE : SECURE_MASKED_INPUT_TYPE);
            input.setTransformationMethod(show
                    ? HideReturnsTransformationMethod.getInstance()
                    : PasswordTransformationMethod.getInstance());
            int length = input.length();
            if (start >= 0 && end >= 0) {
                input.setSelection(Math.max(0, Math.min(start, length)), Math.max(0, Math.min(end, length)));
            }
            updating = wasUpdating;
        }

        private void updateToggleLabels() {
            toggleButton.setText(revealed ? "Hide" : "Show");
            String action = revealed ? "Hide" : "Show";
            toggleButton.setContentDescription(label.isEmpty() ? action : action + " " + label);
        }

        @Override public View rootView() { return container; }
        @Override public View inputView() { return input; }

        @Override public void setValue(String value) {
            // Secure fields never adopt restored draft values from Go.
            if (value == null || value.isEmpty()) {
                clear();
            }
        }

        @Override public void setError(String message) {
            String text = message == null ? "" : message;
            input.setError(text.isEmpty() ? null : text);
            errorView.setText(text);
            errorView.setVisibility(text.isEmpty() ? View.GONE : View.VISIBLE);
            String base = accessibleLabel(label, required);
            input.setContentDescription(text.isEmpty() ? base : base + ", " + text);
        }

        @Override public void setInteractive(boolean interactive) {
            input.setEnabled(!disabled && interactive);
            toggleButton.setEnabled(!disabled && !readOnly && interactive);
        }
    }

    /**
     * Bounded step mapping between a Go slider range and Android SeekBar's
     * zero-based integer progress (minSdk 24 compatible).
     */
    static final class SliderSpec {
        final double min;
        final double max;
        final double step;
        final boolean integerMode;
        final long intMin;
        final long intMax;
        final long intStep;
        final int stepCount;
        private final BigDecimal minDecimal;
        private final BigDecimal maxDecimal;
        private final BigDecimal stepDecimal;

        private SliderSpec(double min, double max, double step, boolean integerMode,
                long intMin, long intMax, long intStep, int stepCount,
                BigDecimal minDecimal, BigDecimal maxDecimal, BigDecimal stepDecimal) {
            this.min = min;
            this.max = max;
            this.step = step;
            this.integerMode = integerMode;
            this.intMin = intMin;
            this.intMax = intMax;
            this.intStep = intStep;
            this.stepCount = stepCount;
            this.minDecimal = minDecimal;
            this.maxDecimal = maxDecimal;
            this.stepDecimal = stepDecimal;
        }

        static SliderSpec from(JSONObject spec) {
            double min = spec != null ? spec.optDouble("min", 0.0) : 0.0;
            double max = spec != null ? spec.optDouble("max", 100.0) : 100.0;
            double step = spec != null ? spec.optDouble("step", 1.0) : 1.0;
            if (!Double.isFinite(min)) min = 0.0;
            if (!Double.isFinite(max)) max = min;
            if (max < min) max = min;
            if (!Double.isFinite(step) || step <= 0.0) step = 1.0;

            boolean integerMode = isWholeNumber(min) && isWholeNumber(max) && isWholeNumber(step)
                    && min >= Integer.MIN_VALUE && max <= Integer.MAX_VALUE && step <= Integer.MAX_VALUE;
            long intMin = Math.round(min);
            long intMax = Math.round(max);
            long intStep = Math.max(1L, Math.round(step));
            int count;
            if (max <= min) {
                count = 0;
            } else if (integerMode) {
                count = (int) Math.max(0L, Math.min(Integer.MAX_VALUE, (intMax - intMin) / intStep));
            } else {
                count = (int) Math.max(0L, Math.min(Integer.MAX_VALUE, Math.floor((max - min) / step + 1e-9)));
            }
            BigDecimal minBD = BigDecimal.valueOf(min);
            BigDecimal maxBD = BigDecimal.valueOf(max);
            BigDecimal stepBD = BigDecimal.valueOf(step);
            return new SliderSpec(min, max, step, integerMode, intMin, intMax, intStep, count, minBD, maxBD, stepBD);
        }

        int clampProgress(int progress) {
            return Math.max(0, Math.min(stepCount, progress));
        }

        int progressForValue(String raw) {
            if (stepCount == 0) return 0;
            double parsed = min;
            if (raw != null && !raw.trim().isEmpty()) {
                try {
                    double candidate = Double.parseDouble(raw.trim());
                    if (Double.isFinite(candidate)) parsed = candidate;
                } catch (NumberFormatException ignored) {}
            }
            double clamped = Math.max(min, Math.min(max, parsed));
            int index = (int) Math.floor((clamped - min) / step + 0.5);
            return clampProgress(index);
        }

        String valueForProgress(int progress) {
            int clamped = clampProgress(progress);
            if (integerMode) {
                long value = intMin + (long) clamped * intStep;
                if (value > intMax) value = intMax;
                return Long.toString(value);
            }
            BigDecimal value = minDecimal.add(stepDecimal.multiply(BigDecimal.valueOf(clamped)));
            if (value.compareTo(maxDecimal) > 0) value = maxDecimal;
            if (value.compareTo(minDecimal) < 0) value = minDecimal;
            if (value.compareTo(BigDecimal.ZERO) == 0) return "0";
            return value.stripTrailingZeros().toPlainString();
        }

        String canonicalValue(String raw) {
            return valueForProgress(progressForValue(raw));
        }
    }

    /** Bounded step SeekBar control for slider/v1. */
    static final class SliderControl implements FieldControl {
        final String key;
        final String label;
        final boolean disabled;
        final SliderSpec spec;
        final LinearLayout container;
        final LinearLayout headerRow;
        final TextView labelView;
        final TextView valueView;
        final SeekBar seekBar;
        final TextView errorView;
        private int lastProgress;
        private String currentValue;
        private String errorText = "";
        private boolean updating;

        SliderControl(Context context, Stylist stylist, JSONObject field, String initialValue,
                BooleanSupplier canInteract, Consumer<String> onChange) {
            this.key = field.optString("key");
            this.label = field.optString("label");
            this.disabled = field.optBoolean("disabled");
            this.spec = SliderSpec.from(field.optJSONObject("slider"));

            this.container = new LinearLayout(context);
            this.container.setOrientation(LinearLayout.VERTICAL);

            this.headerRow = new LinearLayout(context);
            this.headerRow.setOrientation(LinearLayout.HORIZONTAL);
            this.headerRow.setGravity(Gravity.CENTER_VERTICAL);

            this.labelView = new TextView(context);
            this.labelView.setText(label);
            stylist.styleSectionLabel(labelView);
            this.headerRow.addView(labelView, new LinearLayout.LayoutParams(0, -2, 1));

            this.valueView = new TextView(context);
            stylist.styleValueLabel(valueView);
            stylist.identify(valueView, "native.field." + key + ".value");
            this.headerRow.addView(valueView, new LinearLayout.LayoutParams(-2, -2));

            this.container.addView(headerRow, new LinearLayout.LayoutParams(-1, -2));

            this.seekBar = new SeekBar(context);
            this.seekBar.setMax(spec.stepCount);
            this.seekBar.setKeyProgressIncrement(1);
            this.seekBar.setEnabled(!disabled);
            stylist.styleSlider(seekBar);
            stylist.identify(seekBar, "native.field." + key);
            this.container.addView(seekBar, new LinearLayout.LayoutParams(-1, -2));

            this.errorView = newErrorView(context, stylist, key);
            this.container.addView(errorView, new LinearLayout.LayoutParams(-1, -2));

            this.lastProgress = spec.progressForValue(initialValue);
            this.currentValue = spec.valueForProgress(lastProgress);
            this.updating = true;
            this.seekBar.setProgress(lastProgress);
            this.valueView.setText(currentValue);
            updateAccessibility();
            this.updating = false;

            this.seekBar.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
                @Override public void onProgressChanged(SeekBar bar, int progress, boolean fromUser) {
                    if (updating) return;
                    if (disabled || (canInteract != null && !canInteract.getAsBoolean())) {
                        updating = true;
                        bar.setProgress(lastProgress);
                        updating = false;
                        return;
                    }
                    int clamped = spec.clampProgress(progress);
                    if (clamped != progress) {
                        updating = true;
                        bar.setProgress(clamped);
                        updating = false;
                    }
                    String next = spec.valueForProgress(clamped);
                    if (clamped == lastProgress && next.equals(currentValue)) return;
                    lastProgress = clamped;
                    currentValue = next;
                    valueView.setText(next);
                    setError("");
                    if (onChange != null) onChange.accept(next);
                }
                @Override public void onStartTrackingTouch(SeekBar bar) {}
                @Override public void onStopTrackingTouch(SeekBar bar) {}
            });
        }

        String value() { return currentValue; }

        int progress() { return lastProgress; }

        @Override public View rootView() { return container; }
        @Override public View inputView() { return seekBar; }

        @Override public void setValue(String value) {
            int nextProgress = spec.progressForValue(value);
            String canonical = spec.valueForProgress(nextProgress);
            lastProgress = nextProgress;
            currentValue = canonical;
            updating = true;
            seekBar.setProgress(nextProgress);
            valueView.setText(canonical);
            updateAccessibility();
            updating = false;
        }

        @Override public void setError(String message) {
            errorText = message == null ? "" : message;
            errorView.setText(errorText);
            errorView.setVisibility(errorText.isEmpty() ? View.GONE : View.VISIBLE);
            updateAccessibility();
        }

        @Override public void setInteractive(boolean interactive) {
            seekBar.setEnabled(!disabled && interactive);
        }

        private void updateAccessibility() {
            String base = label.isEmpty() ? currentValue : label + ": " + currentValue;
            seekBar.setContentDescription(errorText.isEmpty() ? base : base + ", " + errorText);
        }
    }

    /** Determinate / indeterminate progress indicator for progress/v1. */
    static final class ProgressControl {
        final LinearLayout container;
        final LinearLayout headerRow;
        final TextView labelView;
        final TextView statusView;
        final ProgressBar bar;

        ProgressControl(Context context, Stylist stylist) {
            this.container = new LinearLayout(context);
            this.container.setOrientation(LinearLayout.VERTICAL);
            int pad = stylist.dp(16);
            this.container.setPadding(pad, stylist.dp(12), pad, stylist.dp(14));
            stylist.styleSurface(container);
            stylist.identify(container, "native.progress");
            this.container.setVisibility(View.GONE);

            this.headerRow = new LinearLayout(context);
            this.headerRow.setOrientation(LinearLayout.HORIZONTAL);
            this.headerRow.setGravity(Gravity.CENTER_VERTICAL);

            this.labelView = new TextView(context);
            stylist.styleSectionLabel(labelView);
            this.headerRow.addView(labelView, new LinearLayout.LayoutParams(0, -2, 1));

            this.statusView = new TextView(context);
            stylist.styleValueLabel(statusView);
            stylist.identify(statusView, "native.progress.status");
            this.headerRow.addView(statusView, new LinearLayout.LayoutParams(-2, -2));

            this.container.addView(headerRow, new LinearLayout.LayoutParams(-1, -2));

            this.bar = new ProgressBar(context, null, android.R.attr.progressBarStyleHorizontal);
            stylist.styleProgress(bar);
            stylist.identify(bar, "native.progress.bar");
            LinearLayout.LayoutParams barLayout = new LinearLayout.LayoutParams(-1, -2);
            barLayout.topMargin = stylist.dp(8);
            this.container.addView(bar, barLayout);
        }

        View view() { return container; }

        void update(JSONObject progress) {
            if (progress == null) {
                container.setVisibility(View.GONE);
                labelView.setText("");
                statusView.setText("");
                bar.setContentDescription("");
                container.setContentDescription("");
                return;
            }
            container.setVisibility(View.VISIBLE);
            String label = progress.optString("label", "");
            boolean indeterminate = progress.optBoolean("indeterminate", false);
            int max = progress.optInt("max", 0);
            int rawValue = progress.optInt("value", 0);
            if (max <= 0) {
                indeterminate = true;
            }
            labelView.setText(label);
            if (indeterminate) {
                bar.setIndeterminate(true);
                statusView.setText("In progress");
                String desc = label.isEmpty() ? "In progress" : label + ": in progress";
                bar.setContentDescription(desc);
                container.setContentDescription(desc);
                return;
            }
            int clamped = Math.max(0, Math.min(max, rawValue));
            int percent = (int) Math.round((clamped * 100.0) / max);
            bar.setIndeterminate(false);
            bar.setMax(max);
            bar.setProgress(clamped);
            statusView.setText(clamped + " / " + max + " (" + percent + "%)");
            String desc = (label.isEmpty() ? "Progress" : label) + ": " + clamped + " of " + max + ", " + percent + "%";
            bar.setContentDescription(desc);
            container.setContentDescription(desc);
        }
    }
}
