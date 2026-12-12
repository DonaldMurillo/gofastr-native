package dev.gofastr.nativeui;

import android.graphics.Typeface;
import android.text.Selection;
import android.text.Spannable;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.style.StyleSpan;
import android.view.View;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

/** Read-only literal text spans with optional bold emphasis for rich-text/v1. */
final class RichText {
    static final String CAPABILITY = "rich-text/v1";
    static final String VIEW_ID = "native.rich-text";
    static final int MAX_SPANS = 64;

    static final class Span {
        final String text;
        final boolean bold;

        Span(String text, boolean bold) {
            this.text = text;
            this.bold = bold;
        }

        @Override public boolean equals(Object other) {
            if (this == other) return true;
            if (!(other instanceof Span)) return false;
            Span span = (Span) other;
            return bold == span.bold && text.equals(span.text);
        }

        @Override public int hashCode() {
            return 31 * text.hashCode() + (bold ? 1 : 0);
        }
    }

    private List<Span> current = Collections.emptyList();

    /**
     * Parses a wire richText JSON array into literal spans.
     * Malformed entries are skipped without throwing; spans concatenate
     * without separators and markup is never interpreted.
     */
    static List<Span> parse(JSONArray raw) {
        if (raw == null || raw.length() == 0) return Collections.emptyList();
        int limit = Math.min(raw.length(), MAX_SPANS);
        List<Span> spans = new ArrayList<>(limit);
        for (int i = 0; i < limit; i++) {
            JSONObject entry = raw.optJSONObject(i);
            if (entry == null || entry.isNull("text")) continue;
            Object value = entry.opt("text");
            if (!(value instanceof String)) continue;
            String text = (String) value;
            if (text.isEmpty()) continue;
            boolean bold = Boolean.TRUE.equals(entry.opt("bold"));
            spans.add(new Span(text, bold));
        }
        return spans;
    }

    /**
     * Formats parsed spans into a SpannableStringBuilder, coalescing adjacent
     * bold spans into a single StyleSpan(Typeface.BOLD).
     */
    static SpannableStringBuilder format(List<Span> spans) {
        SpannableStringBuilder out = new SpannableStringBuilder();
        if (spans == null || spans.isEmpty()) return out;
        int boldStart = -1;
        for (int i = 0; i < spans.size(); i++) {
            Span span = spans.get(i);
            int start = out.length();
            out.append(span.text);
            if (span.bold) {
                if (boldStart < 0) boldStart = start;
            } else if (boldStart >= 0) {
                out.setSpan(new StyleSpan(Typeface.BOLD), boldStart, start, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
                boldStart = -1;
            }
        }
        if (boldStart >= 0 && boldStart < out.length()) {
            out.setSpan(new StyleSpan(Typeface.BOLD), boldStart, out.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        return out;
    }

    /**
     * Updates a read-only selectable TextView in place. Identical span lists
     * leave the view's text, focus, and selection untouched. Updated spans
     * replace the text and restore any active selection clamped to the new
     * UTF-16 length. Empty or absent richText hides and clears the view.
     */
    boolean bind(TextView view, JSONArray raw) {
        List<Span> next = parse(raw);
        if (next.isEmpty()) {
            if (!current.isEmpty() || view.getVisibility() != View.GONE) {
                current = Collections.emptyList();
                view.setText("");
                view.setVisibility(View.GONE);
            }
            return false;
        }
        if (next.equals(current) && view.getVisibility() == View.VISIBLE) {
            return false;
        }
        int selStart = view.getSelectionStart();
        int selEnd = view.getSelectionEnd();
        boolean preserveSelection = selStart >= 0 && selEnd >= 0 && (selStart != selEnd || view.hasFocus());
        SpannableStringBuilder formatted = format(next);
        current = next;
        view.setVisibility(View.VISIBLE);
        view.setText(formatted, TextView.BufferType.SPANNABLE);
        if (preserveSelection && view.getText() instanceof Spannable) {
            int limit = formatted.length();
            int start = Math.max(0, Math.min(selStart, limit));
            int end = Math.max(0, Math.min(selEnd, limit));
            Selection.setSelection((Spannable) view.getText(), start, end);
        }
        return true;
    }

    void clear(TextView view) {
        current = Collections.emptyList();
        if (view != null) {
            view.setText("");
            view.setVisibility(View.GONE);
        }
    }
}
