package dev.gofastr.nativeui;

import android.graphics.Typeface;
import android.text.Selection;
import android.text.Spannable;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.style.StyleSpan;
import android.view.View;
import android.widget.TextView;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

public final class AndroidRichTextFixture {
    public static void main(String[] args) throws Exception {
        if (args.length != 4) {
            throw new AssertionError("expected 4 JSON screen fixture paths");
        }
        JSONObject galleryBefore = readObject(args[0]);
        JSONObject galleryAfter = readObject(args[1]);
        JSONObject unicodeMarkup = readObject(args[2]);
        JSONObject maxSpans = readObject(args[3]);

        checkGalleryInitialAndRefresh(galleryBefore, galleryAfter);
        checkSelectionClampingAndUnfocused(galleryBefore);
        checkUnicodeMarkupAndCoalescing(unicodeMarkup);
        checkSpanBounds(maxSpans);
        checkMalformedInputsAndClear();
    }

    private static void checkGalleryInitialAndRefresh(JSONObject beforeScreen, JSONObject afterScreen) {
        JSONArray before = beforeScreen.optJSONArray("richText");
        JSONArray after = afterScreen.optJSONArray("richText");
        RichText rich = new RichText();
        TextView view = new TextView();
        view.setVisibility(View.GONE);

        check(rich.bind(view, before), "initial gallery richText bind must update view");
        check(view.getVisibility() == View.VISIBLE, "richText view must be visible");
        check(view.lastBufferType == TextView.BufferType.SPANNABLE, "richText must bind as SPANNABLE");
        String expectedBefore = "Saturday\n10 a.m. to 4 p.m.\n\nCheck in at the front desk before you enter. Ask staff for a locker if you need to store a bag.";
        check(expectedBefore.equals(view.getText().toString()), "gallery initial text mismatch: " + view.getText());
        assertSingleBoldSpan(view, 0, "Saturday".length(), "gallery initial bold span");

        // Theme/configuration refresh with unchanged spans must not replace text or selection.
        int callsBefore = view.setTextCalls;
        Selection.setSelection((Spannable) view.getText(), 1, 7);
        check(!rich.bind(view, before), "identical spans must not rewrite view");
        check(view.setTextCalls == callsBefore, "identical spans called setText");
        check(view.getSelectionStart() == 1 && view.getSelectionEnd() == 7, "identical spans disturbed selection");

        // Switch hours updates the notice in place while preserving clamped selection.
        Selection.setSelection((Spannable) view.getText(), 2, 12);
        check(rich.bind(view, after), "updated gallery spans must update view");
        check(view.setTextCalls == callsBefore + 1, "updated spans must call setText once");
        String expectedAfter = "Saturday\nNoon to 6 p.m.\n\nCheck in at the front desk before you enter. Ask staff for a locker if you need to store a bag.";
        check(expectedAfter.equals(view.getText().toString()), "gallery updated text mismatch: " + view.getText());
        assertSingleBoldSpan(view, 0, "Saturday".length(), "gallery updated bold span");
        check(view.getSelectionStart() == 2 && view.getSelectionEnd() == 12, "in-place refresh lost selection");
    }

    private static void checkSelectionClampingAndUnfocused(JSONObject beforeScreen) {
        RichText rich = new RichText();
        TextView view = new TextView();
        check(rich.bind(view, beforeScreen.optJSONArray("richText")), "bind before clamping");

        // Selection beyond shorter updated text clamps safely.
        Selection.setSelection((Spannable) view.getText(), 5, 100);
        JSONArray shortArray = JSONArray.parse("[{\"text\":\"abc\"}]");
        check(rich.bind(view, shortArray), "shorter update must bind");
        check(view.getSelectionStart() == 3 && view.getSelectionEnd() == 3,
                "selection did not clamp to shorter text: " + view.getSelectionStart() + "," + view.getSelectionEnd());

        // Reverse selection preserves direction while clamping.
        JSONArray longerArray = JSONArray.parse("[{\"text\":\"0123456789ab\"}]");
        check(rich.bind(view, longerArray), "longer update must bind");
        Selection.setSelection((Spannable) view.getText(), 10, 2);
        JSONArray midArray = JSONArray.parse("[{\"text\":\"012345\"}]");
        check(rich.bind(view, midArray), "medium update must bind");
        check(view.getSelectionStart() == 6 && view.getSelectionEnd() == 2,
                "reverse selection did not clamp cleanly: " + view.getSelectionStart() + "," + view.getSelectionEnd());

        // Unfocused view without selection stays unselected across updates.
        TextView unfocused = new TextView();
        unfocused.focused = false;
        check(rich.bind(unfocused, longerArray), "unfocused initial bind");
        check(unfocused.getSelectionStart() == -1 && unfocused.getSelectionEnd() == -1,
                "unfocused bind created a selection");
        check(rich.bind(unfocused, shortArray), "unfocused refresh bind");
        check(unfocused.getSelectionStart() == -1 && unfocused.getSelectionEnd() == -1,
                "unfocused refresh created a selection");
    }

    private static void checkUnicodeMarkupAndCoalescing(JSONObject screen) {
        JSONArray raw = screen.optJSONArray("richText");
        RichText rich = new RichText();
        TextView view = new TextView();
        check(rich.bind(view, raw), "unicode markup bind");

        String prefix = "{\\rtf1 <b>literal</b>}\n";
        String boldText = "\uD83D\uDE00 Caf\u00E9 hours";
        String suffix = " https://example.invalid";
        String expected = prefix + boldText + suffix;
        check(expected.equals(view.getText().toString()), "literal markup/unicode mismatch: " + view.getText());
        // Adjacent bold spans coalesce into one StyleSpan using exact UTF-16 offsets (emoji = 2 chars).
        assertSingleBoldSpan(view, prefix.length(), prefix.length() + boldText.length(), "unicode coalesced bold span");
    }

    private static void checkSpanBounds(JSONObject maxSpansScreen) {
        JSONArray raw = maxSpansScreen.optJSONArray("richText");
        List<RichText.Span> parsed = RichText.parse(raw);
        check(parsed.size() == RichText.MAX_SPANS, "expected 64 spans at bound, got " + parsed.size());
        SpannableStringBuilder formatted = RichText.format(parsed);
        check(formatted.length() == 64, "expected 64 UTF-16 chars, got " + formatted.length());
        check(formatted.spans.size() == 1 && formatted.spans.get(0).start == 0 && formatted.spans.get(0).end == 64,
                "64 adjacent bold spans should coalesce to [0,64)");

        // Over-limit malformed array is bounded at MAX_SPANS without throwing.
        StringBuilder oversized = new StringBuilder("[");
        for (int i = 0; i < 70; i++) {
            if (i > 0) oversized.append(',');
            oversized.append("{\"text\":\"x\"}");
        }
        oversized.append(']');
        check(RichText.parse(JSONArray.parse(oversized.toString())).size() == RichText.MAX_SPANS,
                "oversized span array was not bounded to MAX_SPANS");
    }

    private static void checkMalformedInputsAndClear() {
        RichText rich = new RichText();
        TextView view = new TextView();

        check(!rich.bind(view, null), "null array must not display");
        check(view.getVisibility() == View.GONE && view.getText().toString().isEmpty(), "null array must hide and clear view");

        JSONArray onlyMalformed = JSONArray.parse("[null,\"str\",42,{},{\"text\":null},{\"text\":123},{\"text\":\"\"}]");
        check(!rich.bind(view, onlyMalformed), "all-malformed array must not display");
        check(view.getVisibility() == View.GONE && view.getText().toString().isEmpty(), "malformed array must hide view");

        JSONArray mixed = JSONArray.parse("[null,{\"text\":\"First \",\"bold\":\"true\",\"kind\":\"heading\",\"href\":\"javascript:alert(1)\"},{\"text\":\"Second\",\"bold\":true,\"italic\":true}]");
        check(rich.bind(view, mixed), "mixed array must render valid spans");
        check("First Second".equals(view.getText().toString()), "mixed array text mismatch: " + view.getText());
        assertSingleBoldSpan(view, 6, 12, "non-boolean bold must be ignored and valid bold applied");

        // Transitioning to empty hides and wipes the text.
        check(!rich.bind(view, JSONArray.parse("[]")), "empty array clears view");
        check(view.getVisibility() == View.GONE && view.getText().toString().isEmpty(), "empty array did not clear view");

        // Re-binding after clear renders again.
        check(rich.bind(view, mixed), "re-bind after empty must update view");
        rich.clear(view);
        check(view.getVisibility() == View.GONE && view.getText().toString().isEmpty(), "clear did not reset view");
        check(rich.bind(view, mixed), "re-bind after clear must update view");
    }

    private static void assertSingleBoldSpan(TextView view, int start, int end, String label) {
        SpannableStringBuilder text = (SpannableStringBuilder) view.getText();
        check(text.spans.size() == 1, label + ": expected 1 span, got " + text.spans.size());
        SpannableStringBuilder.SpanEntry entry = text.spans.get(0);
        check(entry.what instanceof StyleSpan, label + ": span is not StyleSpan");
        StyleSpan style = (StyleSpan) entry.what;
        check(style.getStyle() == Typeface.BOLD, label + ": expected Typeface.BOLD");
        check(entry.start == start && entry.end == end,
                label + ": got [" + entry.start + "," + entry.end + "), want [" + start + "," + end + ")");
        check(entry.flags == Spanned.SPAN_EXCLUSIVE_EXCLUSIVE, label + ": unexpected span flags");
    }

    private static JSONObject readObject(String path) throws Exception {
        String raw = Files.readString(Path.of(path), StandardCharsets.UTF_8);
        return JSONObject.parse(raw);
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
