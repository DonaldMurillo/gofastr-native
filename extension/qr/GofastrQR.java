package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import org.json.JSONObject;

/**
 * Android adapter for gofastr.qr/v1. Go encodes the matrix; this class only
 * paints it on a Canvas with whole-pixel modules, so it shows the same
 * modules as the iOS and WebView adapters.
 */
public final class GofastrQR implements Extensions.ComponentFactory {
    static final String CAPABILITY = "gofastr.qr/v1";

    public GofastrQR() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(CAPABILITY, "available");
    }

    @Override public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) {
        Activity activity = host == null ? null : host.activity();
        if (activity == null) throw new IllegalStateException("The QR code needs an activity.");
        return new QRComponent(activity, Payload.parse(payload));
    }

    /** A validated snapshot. Go checks the matrix against the data first. */
    static final class Payload {
        private static final Set<String> KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
            "data", "caption", "darkHex", "lightHex", "size", "quietZone", "correction", "matrixSize", "matrix")));
        private static final Set<String> LEVELS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList("L", "M", "Q", "H")));

        final String caption;
        final int dark;
        final int light;
        final int size;
        final int quietZone;
        final int matrixSize;
        final boolean[] modules;

        private Payload(String caption, int dark, int light, int size, int quietZone, int matrixSize, boolean[] modules) {
            this.caption = caption;
            this.dark = dark;
            this.light = light;
            this.size = size;
            this.quietZone = quietZone;
            this.matrixSize = matrixSize;
            this.modules = modules;
        }

        static Payload parse(JSONObject json) {
            if (json == null) throw new IllegalArgumentException("The QR payload is missing.");
            Iterator<String> keys = json.keys();
            while (keys.hasNext()) {
                if (!KEYS.contains(keys.next())) throw new IllegalArgumentException("The QR payload contains an unknown field.");
            }
            String data = string(json, "data");
            if (data.isEmpty() || data.getBytes(StandardCharsets.UTF_8).length > 2048) throw invalid();
            String caption = json.has("caption") ? string(json, "caption") : "";
            if (caption.getBytes(StandardCharsets.UTF_8).length > 256) throw invalid();
            for (int i = 0; i < caption.length(); ) {
                int cp = caption.codePointAt(i);
                if (Character.isISOControl(cp)) throw invalid();
                i += Character.charCount(cp);
            }
            int size = integer(json, "size");
            int quietZone = integer(json, "quietZone");
            int side = integer(json, "matrixSize");
            if (size < 64 || size > 1024 || quietZone < 0 || quietZone > 8 || side < 21 || side > 177 || (side - 21) % 4 != 0) {
                throw invalid();
            }
            if (!LEVELS.contains(string(json, "correction"))) throw invalid();
            String matrix = string(json, "matrix");
            if (matrix.length() != side * side) throw invalid();
            boolean[] modules = new boolean[side * side];
            for (int i = 0; i < modules.length; i++) {
                char c = matrix.charAt(i);
                if (c != '0' && c != '1') throw invalid();
                modules[i] = c == '1';
            }
            return new Payload(caption, color(string(json, "darkHex")), color(string(json, "lightHex")),
                size, quietZone, side, modules);
        }

        private static IllegalArgumentException invalid() {
            return new IllegalArgumentException("The QR payload is invalid.");
        }

        private static String string(JSONObject json, String key) {
            Object value = json.opt(key);
            if (!(value instanceof String)) throw invalid();
            return (String) value;
        }

        private static int integer(JSONObject json, String key) {
            Object value = json.opt(key);
            if (value instanceof Integer) return (Integer) value;
            throw invalid();
        }

        static int color(String hex) {
            if (hex.length() != 7 || hex.charAt(0) != '#') throw invalid();
            int rgb = 0;
            for (int i = 1; i < 7; i++) {
                char c = hex.charAt(i);
                int digit = c >= '0' && c <= '9' ? c - '0' : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1;
                if (digit < 0) throw invalid();
                rgb = rgb << 4 | digit;
            }
            return Color.rgb(rgb >> 16 & 0xff, rgb >> 8 & 0xff, rgb & 0xff);
        }
    }

    private static final class QRComponent implements Extensions.Component {
        private final LinearLayout root;
        private final QRView code;
        private final TextView caption;

        QRComponent(Context context, Payload payload) {
            root = new LinearLayout(context);
            root.setOrientation(LinearLayout.VERTICAL);
            root.setGravity(Gravity.CENTER_HORIZONTAL);
            code = new QRView(context);
            caption = new TextView(context);
            caption.setTextAppearance(android.R.style.TextAppearance_Material_Small);
            caption.setGravity(Gravity.CENTER_HORIZONTAL);
            caption.setTextAlignment(View.TEXT_ALIGNMENT_CENTER);
            LinearLayout.LayoutParams captionLayout = new LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT);
            captionLayout.topMargin = Math.round(8 * context.getResources().getDisplayMetrics().density);
            root.addView(code, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            root.addView(caption, captionLayout);
            apply(payload);
        }

        private void apply(Payload payload) {
            code.apply(payload);
            caption.setText(payload.caption);
            caption.setVisibility(payload.caption.isEmpty() ? View.GONE : View.VISIBLE);
        }

        @Override public View view() { return root; }

        @Override public void update(JSONObject payload, Consumer<String> emit) {
            apply(Payload.parse(payload));
        }

        @Override public void suspend() {}

        @Override public void dispose() {
            root.removeAllViews();
        }
    }

    /** Paints the modules with whole-pixel squares and no anti-aliasing. */
    static final class QRView extends View {
        private final Paint paint = new Paint();
        private Payload payload;

        QRView(Context context) {
            super(context);
            paint.setAntiAlias(false);
            paint.setStyle(Paint.Style.FILL);
            setContentDescription("QR code");
            setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
        }

        void apply(Payload next) {
            boolean resized = payload == null || payload.size != next.size;
            payload = next;
            if (resized) requestLayout();
            invalidate();
        }

        @Override protected void onMeasure(int widthSpec, int heightSpec) {
            int desired = payload == null ? 0 : Math.round(payload.size * getResources().getDisplayMetrics().density);
            int mode = MeasureSpec.getMode(widthSpec);
            int side = mode == MeasureSpec.UNSPECIFIED ? desired : Math.min(desired, MeasureSpec.getSize(widthSpec));
            setMeasuredDimension(side, side);
        }

        @Override protected void onDraw(Canvas canvas) {
            Payload current = payload;
            if (current == null) return;
            int width = getWidth(), height = getHeight();
            canvas.drawColor(current.light);
            int side = Math.min(width, height);
            int total = current.matrixSize + 2 * current.quietZone;
            if (side <= 0) return;
            // Whole pixels per module when the view is large enough.
            float module = side >= total ? side / total : (float) side / total;
            float originX = Math.round((width - module * total) / 2f) + module * current.quietZone;
            float originY = Math.round((height - module * total) / 2f) + module * current.quietZone;
            paint.setColor(current.dark);
            int count = current.matrixSize;
            for (int row = 0; row < count; row++) {
                int column = 0;
                while (column < count) {
                    if (!current.modules[row * count + column]) { column++; continue; }
                    int start = column;
                    while (column < count && current.modules[row * count + column]) column++;
                    float top = originY + row * module;
                    canvas.drawRect(originX + start * module, top, originX + column * module, top + module, paint);
                }
            }
        }
    }
}
