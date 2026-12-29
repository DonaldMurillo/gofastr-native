package dev.gofastr.nativeui;

import android.content.res.ColorStateList;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PixelFormat;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.view.View;
import android.widget.EditText;
import android.widget.CheckBox;
import android.widget.ProgressBar;
import android.widget.SeekBar;
import android.widget.Switch;
import android.widget.TextView;
import java.util.Map;
import java.util.WeakHashMap;

/** Semantic styling reapplies to retained controls without rebuilding editors. */
final class Appearance {
    enum Tone { BODY, SECONDARY, HEADING, SECTION, DOCUMENT_TITLE, DOCUMENT_BODY, SEARCH, INPUT, SURFACE, SUBTLE, ACTION, PRIMARY, OUTLINE }

    private final GofastrActivity host;
    private final Map<View, Tone> tones = new WeakHashMap<>();

    Appearance(GofastrActivity host) { this.host = host; }

    int surface() {
        if (host.hasThemeSolidBackground()) {
            return GofastrActivity.adjustColorBrightness(host.background(), host.effectiveDark() ? 0.08f : -0.03f);
        }
        return host.effectiveDark() ? 0xff262522 : 0xffffffff;
    }
    int subtle() {
        if (host.hasThemeSolidBackground()) {
            return GofastrActivity.adjustColorBrightness(host.background(), host.effectiveDark() ? 0.09f : -0.06f);
        }
        return host.effectiveDark() ? 0xff302e29 : 0xffeeece6;
    }
    int border() {
        if (host.hasThemeSolidBackground()) {
            return GofastrActivity.adjustColorBrightness(host.background(), host.effectiveDark() ? 0.16f : -0.18f);
        }
        return host.effectiveDark() ? 0xff5a554c : 0xffb3afa6;
    }
    int selectedPill() {
        return GofastrActivity.blendColor(surface(), host.accent(), host.effectiveDark() ? 0.18f : 0.14f);
    }
    int onAccent() { return GofastrActivity.onAccentColor(host.accent()); }

    void apply(View view, Tone tone) {
        tones.put(view, tone);
        style(view, tone);
    }

    void refresh() {
        refresh(null);
    }

    void refresh(View scope) {
        for (Map.Entry<View, Tone> entry : tones.entrySet()) {
            View view = entry.getKey();
            if (view != null && (scope == null || isDescendantOf(view, scope))) {
                style(view, entry.getValue());
            }
        }
    }

    private static boolean isDescendantOf(View view, View ancestor) {
        View current = view;
        while (current != null) {
            if (current == ancestor) return true;
            Object parent = current.getParent();
            current = parent instanceof View ? (View) parent : null;
        }
        return false;
    }

    private void style(View view, Tone tone) {
        if (view instanceof TextView) {
            TextView text = (TextView) view;
            text.setTextColor(tone == Tone.SECONDARY || tone == Tone.SECTION ? host.muted() : host.ink());
            text.setHintTextColor(host.muted());
            if (tone == Tone.PRIMARY) text.setTextColor(onAccent());
            if (tone == Tone.ACTION) text.setTextColor(host.accent());
            int iconColor = tone == Tone.PRIMARY ? onAccent() : tone == Tone.ACTION ? host.accent() : host.muted();
            for (Drawable icon : text.getCompoundDrawables()) if (icon != null) icon.setTint(iconColor);
            for (Drawable icon : text.getCompoundDrawablesRelative()) if (icon != null) icon.setTint(iconColor);
            if (view instanceof EditText) {
                text.setBackgroundTintList(null);
                text.setHighlightColor((host.accent() & 0x00ffffff) | 0x44000000);
            }
        }
        ColorStateList checked = new ColorStateList(new int[][] { new int[] { android.R.attr.state_checked }, new int[] {} },
                new int[] { host.accent(), host.muted() });
        if (view instanceof CheckBox) ((CheckBox) view).setButtonTintList(checked);
        if (view instanceof Switch) {
            ((Switch) view).setThumbTintList(checked);
            ((Switch) view).setTrackTintList(checked.withAlpha(80));
        }
        if (view instanceof SeekBar) {
            ColorStateList tint = ColorStateList.valueOf(host.accent());
            ((SeekBar) view).setThumbTintList(tint);
            ((SeekBar) view).setProgressTintList(tint);
        } else if (view instanceof ProgressBar) {
            ((ProgressBar) view).setProgressTintList(ColorStateList.valueOf(host.accent()));
        }
        switch (tone) {
            case SURFACE:
                view.setBackground(shape(surface(), 18, 0)); break;
            case INPUT:
                view.setBackground(shape(surface(), 12, border())); break;
            case SEARCH: case SUBTLE:
                view.setBackground(shape(subtle(), 16, 0)); break;
            case PRIMARY:
                view.setBackground(ripple(host.accent(), 24, 0)); break;
            case OUTLINE:
                view.setBackground(ripple(surface(), 12, border())); break;
            default: break;
        }
    }

    GradientDrawable shape(int color, int radius, int stroke) {
        GradientDrawable drawable = new GradientDrawable();
        drawable.setColor(color);
        drawable.setCornerRadius(host.dp(radius));
        if (stroke != 0) drawable.setStroke(host.dp(1), stroke);
        return drawable;
    }

    Drawable ripple(int color, int radius, int stroke) {
        return new RippleDrawable(ColorStateList.valueOf(host.effectiveDark() ? 0x24ffffff : 0x18000000),
                shape(color, radius, stroke), shape(0xffffffff, radius, 0));
    }

    void typography(TextView text, Tone tone) {
        apply(text, tone);
        text.setIncludeFontPadding(false);
        text.setLineSpacing(host.dp(3), 1);
        switch (tone) {
            case HEADING:
                text.setTextSize(34); text.setTypeface(Typeface.create("sans-serif", Typeface.BOLD)); break;
            case DOCUMENT_TITLE:
                text.setTextSize(30); text.setTypeface(Typeface.create("sans-serif", Typeface.BOLD)); break;
            case DOCUMENT_BODY:
                text.setTextSize(18); text.setLineSpacing(host.dp(6), 1); break;
            case SECTION:
                text.setTextSize(13); text.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL)); break;
            case SECONDARY:
                text.setTextSize(13); break;
            default: break;
        }
    }

    Drawable icon(String name, int color, int size) {
        Drawable icon = new Symbol(name, color);
        icon.setBounds(0, 0, host.dp(size), host.dp(size));
        return icon;
    }

    /** Small library-owned semantic icons, drawn at the device's resolution. */
    private static final class Symbol extends Drawable {
        private final String name;
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        Symbol(String name, int color) {
            this.name = name;
            paint.setColor(color);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(1.7f);
            paint.setStrokeCap(Paint.Cap.ROUND);
            paint.setStrokeJoin(Paint.Join.ROUND);
        }

        private void line(Canvas canvas, float... points) {
            Path path = new Path(); path.moveTo(points[0], points[1]);
            for (int i = 2; i < points.length; i += 2) path.lineTo(points[i], points[i + 1]);
            canvas.drawPath(path, paint);
        }

        @Override public void draw(Canvas canvas) {
            int saved = canvas.save();
            canvas.translate(getBounds().left, getBounds().top);
            canvas.scale(getBounds().width() / 24f, getBounds().height() / 24f);
            switch (name == null ? "" : name) {
                case "back": line(canvas, 15,5, 8,12, 15,19); break;
                case "chevron": line(canvas, 9,6, 15,12, 9,18); break;
                case "down": line(canvas, 6,9, 12,15, 18,9); break;
                case "check": line(canvas, 5,12.5f, 10,17.5f, 19,7); break;
                case "close": line(canvas, 6,6, 18,18); line(canvas, 18,6, 6,18); break;
                case "compose":
                    line(canvas, 14,4, 4,4, 4,20, 20,20, 20,10);
                    line(canvas, 10,14, 11,10, 19,2, 22,5, 14,13, 10,14); break;
                case "search":
                    canvas.drawCircle(10.5f,10.5f,6.5f,paint); line(canvas, 16,16, 21,21); break;
                case "info":
                    canvas.drawCircle(12,12,9,paint); line(canvas, 12,11, 12,17); line(canvas, 12,7, 12,7.2f); break;
                case "more":
                    canvas.drawCircle(12,5,0.7f,paint); canvas.drawCircle(12,12,0.7f,paint); canvas.drawCircle(12,19,0.7f,paint); break;
                case "file": case "files": case "folder":
                    line(canvas, 3,7, 3,5, 9,5, 11,7, 21,7, 21,20, 3,20, 3,7); break;
                case "settings":
                    canvas.drawCircle(12,12,4,paint);
                    for (int i=0;i<8;i++) { canvas.save(); canvas.rotate(i*45,12,12); line(canvas, 12,2, 12,5); canvas.restore(); }
                    canvas.drawCircle(12,12,8,paint); break;
                case "photo":
                    canvas.drawRoundRect(3,3,21,21,3,3,paint); canvas.drawCircle(8,8,1.5f,paint);
                    line(canvas, 4,18, 10,12, 14,16, 17,12, 21,16); break;
                case "refresh":
                    canvas.drawArc(5,5,19,19,-60,300,false,paint); line(canvas, 15,3, 18,6.5f, 14,9); break;
                case "device":
                    canvas.drawRoundRect(7,2,17,22,2.5f,2.5f,paint); line(canvas, 11,18.5f, 13,18.5f); break;
                case "build":
                    line(canvas, 3,8, 12,3, 21,8, 21,17, 12,22, 3,17, 3,8); line(canvas, 3,8, 12,13, 21,8); line(canvas, 12,13, 12,22); break;
                case "audio":
                    line(canvas, 4,10, 4,14); line(canvas, 8,6, 8,18); line(canvas, 12,3, 12,21);
                    line(canvas, 16,7, 16,17); line(canvas, 20,10, 20,14); break;
                case "add": case "plus":
                    line(canvas, 12,5, 12,19); line(canvas, 5,12, 19,12); break;
                case "paperclip":
                    line(canvas, 16,6, 8.5f,13.5f);
                    canvas.drawArc(6,11,11,16,45,180,false,paint);
                    line(canvas, 7.5f,12.5f, 15.5f,4.5f);
                    canvas.drawArc(13.5f,2.5f,19.5f,8.5f,-135,180,false,paint);
                    line(canvas, 18.5f,7.5f, 10,16);
                    canvas.drawArc(6,12,14,20,45,180,false,paint); break;
                case "mic":
                    canvas.drawRoundRect(9,3,15,13,3,3,paint);
                    canvas.drawArc(6,9,18,17,0,180,false,paint);
                    line(canvas, 12,17, 12,21); line(canvas, 9,21, 15,21); break;
                case "arrow_up": case "send":
                    line(canvas, 12,19, 12,5); line(canvas, 6,11, 12,5, 18,11); break;
                case "share":
                    line(canvas, 7.5f,10.6f, 15.5f,6.4f);
                    line(canvas, 7.5f,13.4f, 15.5f,17.6f);
                    canvas.drawCircle(5,12,2.8f,paint);
                    canvas.drawCircle(18,5,2.8f,paint);
                    canvas.drawCircle(18,19,2.8f,paint); break;
                case "notes":
                    line(canvas, 14,3, 5,3, 5,21, 19,21, 19,8, 14,3, 14,8, 19,8);
                    line(canvas, 9,12, 15,12); line(canvas, 9,16, 15,16); break;
            }
            canvas.restoreToCount(saved);
        }

        @Override public void setAlpha(int alpha) { paint.setAlpha(alpha); invalidateSelf(); }
        @Override public void setColorFilter(ColorFilter filter) { paint.setColorFilter(filter); invalidateSelf(); }
        @Override public void setTint(int tintColor) { paint.setColor(tintColor); invalidateSelf(); }
        @Override public void setTintList(ColorStateList tint) {
            if (tint != null) {
                paint.setColor(tint.getColorForState(getState(), tint.getDefaultColor()));
                invalidateSelf();
            }
        }
        int color() { return paint.getColor(); }
        @Override public int getOpacity() { return PixelFormat.TRANSLUCENT; }
    }
}
