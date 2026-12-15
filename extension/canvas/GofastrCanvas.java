package dev.gofastr.canvas;

import android.animation.ValueAnimator;
import android.content.Context;
import android.graphics.Camera;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Matrix;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PathMeasure;
import android.graphics.RadialGradient;
import android.graphics.RectF;
import android.graphics.Shader;
import android.graphics.Typeface;
import android.os.Build;
import android.os.SystemClock;
import android.provider.Settings;
import android.view.View;
import android.view.ViewGroup;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.animation.LinearInterpolator;
import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** Compiled canvas/v1 adapter: vector layers drawn with android.graphics and animated on the display's frame clock. */
public final class GofastrCanvas implements Extensions.ComponentFactory {
    private static final String CAPABILITY = "gofastr.canvas/v1";

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(CAPABILITY, "available");
    }

    @Override public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws JSONException {
        Stage stage = new Stage(host);
        try {
            stage.update(payload, emit);
            return stage;
        } catch (JSONException | RuntimeException error) {
            stage.dispose();
            throw error;
        }
    }

    // ---- Payload model ----

    static int color(String hex) throws JSONException {
        if (hex == null || !hex.startsWith("#") || (hex.length() != 7 && hex.length() != 9)) throw new JSONException("Invalid canvas colour");
        for (int i = 1; i < hex.length(); i++) {
            if (Character.digit(hex.charAt(i), 16) < 0) throw new JSONException("Invalid canvas colour");
        }
        long value = Long.parseLong(hex.substring(1), 16);
        if (hex.length() == 7) return (int) (0xFF000000L | value);
        return (int) (((value & 0xFF) << 24) | (value >>> 8));
    }

    static double finite(JSONObject object, String key, double fallback) throws JSONException {
        double value = object.optDouble(key, fallback);
        if (Double.isNaN(value) || Double.isInfinite(value)) throw new JSONException("Invalid canvas number: " + key);
        return value;
    }

    static final class Fill {
        final Integer color;
        final boolean radial;
        final float x1, y1, x2, y2, cx, cy, r;
        final int[] colors;
        final float[] offsets;

        Fill(JSONObject value) throws JSONException {
            JSONObject gradient = value.optJSONObject("gradient");
            if (gradient == null) {
                color = color(value.getString("color"));
                radial = false;
                x1 = y1 = x2 = y2 = cx = cy = r = 0;
                colors = null;
                offsets = null;
                return;
            }
            color = null;
            radial = "radial".equals(gradient.getString("kind"));
            x1 = (float) finite(gradient, "x1", 0); y1 = (float) finite(gradient, "y1", 0);
            x2 = (float) finite(gradient, "x2", 0); y2 = (float) finite(gradient, "y2", 0);
            cx = (float) finite(gradient, "cx", 0); cy = (float) finite(gradient, "cy", 0);
            r = (float) finite(gradient, "r", 0);
            JSONArray stops = gradient.getJSONArray("stops");
            if (stops.length() < 2 || stops.length() > 8) throw new JSONException("Expected 2 to 8 gradient stops");
            colors = new int[stops.length()];
            offsets = new float[stops.length()];
            for (int i = 0; i < stops.length(); i++) {
                JSONObject stop = stops.getJSONObject(i);
                colors[i] = color(stop.getString("color"));
                offsets[i] = (float) finite(stop, "offset", 0);
            }
            if (radial && r <= 0) throw new JSONException("Radial gradient needs a radius");
        }

        void apply(Paint paint) {
            if (color != null) {
                paint.setShader(null);
                paint.setColor(color);
                return;
            }
            paint.setColor(0xFF000000);
            paint.setShader(radial
                    ? new RadialGradient(cx, cy, r, colors, offsets, Shader.TileMode.CLAMP)
                    : new LinearGradient(x1, y1, x2, y2, colors, offsets, Shader.TileMode.CLAMP));
        }
    }

    static final class Shape {
        final String kind;
        final Path path = new Path();
        final Paint fill, stroke, text;
        final float strokeStart, strokeEnd, opacity;
        final String label;
        final float x, y;
        float[] contours;
        float length = -1;

        Shape(JSONObject value, ExtensionHost host) throws JSONException {
            kind = value.getString("kind");
            opacity = (float) finite(value, "opacity", 1);
            strokeStart = (float) finite(value, "strokeStart", 0);
            strokeEnd = (float) finite(value, "strokeEnd", 1);
            x = (float) finite(value, "x", 0);
            y = (float) finite(value, "y", 0);
            JSONObject fillValue = value.optJSONObject("fill");
            JSONObject shadow = value.optJSONObject("shadow");
            if ("text".equals(kind)) {
                label = value.getString("text");
                text = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.SUBPIXEL_TEXT_FLAG);
                text.setColor(fillValue == null ? host.ink() : color(fillValue.getString("color")));
                text.setTextSize((float) finite(value, "fontSize", 12));
                text.setTypeface(typeface(value.optString("weight", "regular")));
                if (value.optBoolean("tabular")) text.setFontFeatureSettings("tnum");
                String align = value.optString("align", "left");
                text.setTextAlign("center".equals(align) ? Paint.Align.CENTER : "right".equals(align) ? Paint.Align.RIGHT : Paint.Align.LEFT);
                if (shadow != null) shadow(text, shadow);
                fill = stroke = null;
                return;
            }
            label = null;
            text = null;
            build(value);
            if (fillValue != null) {
                fill = new Paint(Paint.ANTI_ALIAS_FLAG);
                fill.setStyle(Paint.Style.FILL);
                new Fill(fillValue).apply(fill);
            } else {
                fill = null;
            }
            String strokeColor = value.optString("stroke", "");
            double width = finite(value, "strokeWidth", 0);
            if (!strokeColor.isEmpty() && width > 0) {
                stroke = new Paint(Paint.ANTI_ALIAS_FLAG);
                stroke.setStyle(Paint.Style.STROKE);
                stroke.setColor(color(strokeColor));
                stroke.setStrokeWidth((float) width);
                String cap = value.optString("lineCap", "butt");
                stroke.setStrokeCap("round".equals(cap) ? Paint.Cap.ROUND : "square".equals(cap) ? Paint.Cap.SQUARE : Paint.Cap.BUTT);
                String join = value.optString("lineJoin", "miter");
                stroke.setStrokeJoin("round".equals(join) ? Paint.Join.ROUND : "bevel".equals(join) ? Paint.Join.BEVEL : Paint.Join.MITER);
                JSONArray dash = value.optJSONArray("lineDash");
                if (dash != null && dash.length() >= 2) {
                    float[] intervals = new float[dash.length()];
                    for (int i = 0; i < dash.length(); i++) intervals[i] = (float) dash.getDouble(i);
                    stroke.setPathEffect(new android.graphics.DashPathEffect(intervals, 0f));
                }
            } else {
                stroke = null;
            }
            if (fill == null && stroke == null) throw new JSONException("Canvas shape needs a fill or a stroke");
            if (shadow != null) shadow(fill != null ? fill : stroke, shadow);
        }

        private static Typeface typeface(String weight) {
            int value;
            switch (weight) {
                case "medium": value = 500; break;
                case "semibold": value = 600; break;
                case "bold": value = 700; break;
                case "heavy": value = 800; break;
                default: value = 400;
            }
            if (Build.VERSION.SDK_INT >= 28) return Typeface.create(Typeface.DEFAULT, value, false);
            return value >= 600 ? Typeface.DEFAULT_BOLD : Typeface.DEFAULT;
        }

        private static void shadow(Paint paint, JSONObject shadow) throws JSONException {
            int base = color(shadow.getString("color"));
            double opacity = finite(shadow, "opacity", 1);
            int alpha = (int) Math.round(((base >>> 24) & 0xFF) * Math.max(0, Math.min(1, opacity)));
            paint.setShadowLayer(Math.max(0.01f, (float) finite(shadow, "blur", 0) / 2),
                    (float) finite(shadow, "dx", 0), (float) finite(shadow, "dy", 0), (alpha << 24) | (base & 0xFFFFFF));
        }

        private void build(JSONObject value) throws JSONException {
            switch (kind) {
                case "rect":
                case "roundrect": {
                    float w = (float) finite(value, "w", 0), h = (float) finite(value, "h", 0);
                    float radius = Math.min((float) finite(value, "radius", 0), Math.min(w, h) / 2);
                    RectF rect = new RectF(x, y, x + w, y + h);
                    if (radius > 0) path.addRoundRect(rect, radius, radius, Path.Direction.CW);
                    else path.addRect(rect, Path.Direction.CW);
                    break;
                }
                case "circle": {
                    float r = (float) finite(value, "r", 0);
                    path.addCircle((float) finite(value, "cx", 0), (float) finite(value, "cy", 0), r, Path.Direction.CW);
                    break;
                }
                case "ellipse": {
                    float cx = (float) finite(value, "cx", 0), cy = (float) finite(value, "cy", 0);
                    float rx = (float) finite(value, "rx", 0), ry = (float) finite(value, "ry", 0);
                    path.addOval(new RectF(cx - rx, cy - ry, cx + rx, cy + ry), Path.Direction.CW);
                    break;
                }
                case "line":
                    path.moveTo((float) finite(value, "x1", 0), (float) finite(value, "y1", 0));
                    path.lineTo((float) finite(value, "x2", 0), (float) finite(value, "y2", 0));
                    break;
                case "arc": {
                    float cx = (float) finite(value, "cx", 0), cy = (float) finite(value, "cy", 0), r = (float) finite(value, "r", 0);
                    double start = finite(value, "startDeg", 0);
                    double sweep = sweep(start, finite(value, "endDeg", 0), value.optBoolean("clockwise"));
                    RectF oval = new RectF(cx - r, cy - r, cx + r, cy + r);
                    // Two halves keep a full circle starting at startDeg, which stroke trimming needs.
                    path.arcTo(oval, (float) start, (float) (sweep / 2), true);
                    path.arcTo(oval, (float) (start + sweep / 2), (float) (sweep / 2), false);
                    break;
                }
                case "polygon":
                case "polyline": {
                    JSONArray points = value.getJSONArray("points");
                    if (points.length() < 2 || points.length() > 256) throw new JSONException("Expected 2 to 256 points");
                    for (int i = 0; i < points.length(); i++) {
                        JSONObject point = points.getJSONObject(i);
                        float px = (float) finite(point, "x", 0), py = (float) finite(point, "y", 0);
                        if (i == 0) path.moveTo(px, py); else path.lineTo(px, py);
                    }
                    if ("polygon".equals(kind)) path.close();
                    break;
                }
                case "path": {
                    JSONArray commands = value.getJSONArray("commands");
                    if (commands.length() < 1 || commands.length() > 256) throw new JSONException("Expected 1 to 256 path commands");
                    for (int i = 0; i < commands.length(); i++) {
                        JSONObject command = commands.getJSONObject(i);
                        float cx = (float) finite(command, "x", 0), cy = (float) finite(command, "y", 0);
                        float ax = (float) finite(command, "x1", 0), ay = (float) finite(command, "y1", 0);
                        float bx = (float) finite(command, "x2", 0), by = (float) finite(command, "y2", 0);
                        switch (command.getString("op")) {
                            case "M": path.moveTo(cx, cy); break;
                            case "L": path.lineTo(cx, cy); break;
                            case "Q": path.quadTo(ax, ay, cx, cy); break;
                            case "C": path.cubicTo(ax, ay, bx, by, cx, cy); break;
                            case "Z": path.close(); break;
                            default: throw new JSONException("Unknown path command");
                        }
                    }
                    break;
                }
                default:
                    throw new JSONException("Unknown canvas shape: " + kind);
            }
        }

        /** The stroke between two fractions of the shape's total length, across every contour. */
        Path trimmed(float start, float end) {
            if (length < 0) {
                PathMeasure measure = new PathMeasure(path, false);
                List<Float> lengths = new ArrayList<>();
                length = 0;
                do {
                    lengths.add(measure.getLength());
                    length += measure.getLength();
                } while (measure.nextContour());
                contours = new float[lengths.size()];
                for (int i = 0; i < contours.length; i++) contours[i] = lengths.get(i);
            }
            Path result = new Path();
            if (end <= start || length <= 0) return result;
            PathMeasure measure = new PathMeasure(path, false);
            float from = start * length, to = end * length, offset = 0;
            for (float contour : contours) {
                float a = Math.max(0, from - offset), b = Math.min(contour, to - offset);
                if (b > a) measure.getSegment(a, b, result, true);
                offset += contour;
                if (!measure.nextContour()) break;
            }
            return result;
        }

        void draw(Canvas canvas, Float animatedEnd, String textOverride) {
            int saved = opacity < 1 ? canvas.saveLayerAlpha(null, Math.round(opacity * 255)) : -1;
            if (text != null) {
                Paint.FontMetrics metrics = text.getFontMetrics();
                canvas.drawText(textOverride != null ? textOverride : label, x, y - (metrics.ascent + metrics.descent) / 2, text);
            } else {
                if (fill != null) canvas.drawPath(path, fill);
                if (stroke != null) {
                    float end = animatedEnd != null ? animatedEnd : strokeEnd;
                    canvas.drawPath(strokeStart == 0 && end >= 1 ? path : trimmed(strokeStart, end), stroke);
                }
            }
            if (saved >= 0) canvas.restoreToCount(saved);
        }
    }

    static double sweep(double start, double end, boolean clockwise) {
        double delta = end - start;
        if (clockwise) return delta >= 360 ? 360 : ((delta % 360) + 360) % 360;
        return delta <= -360 ? -360 : -((((-delta) % 360) + 360) % 360);
    }

    static final class Animation {
        final String kind, property, source, easing;
        final double from, to, duration, delayMs, damping, scalePeak, idleDurationMs;
        final int repeat;
        final boolean reverse, decelerate, endSpring;
        final String[] frames;
        final double[] opacityFrames;
        final double[] frameTimes;
        final double[] opacityTimes;
        final double cycleTotalMs;
        final double opacityTotalMs;

        Animation(JSONObject value) throws JSONException {
            source = value.toString();
            kind = value.getString("kind");
            property = value.optString("property", "");
            easing = value.optString("easing", "");
            delayMs = Math.max(0, finite(value, "delayMs", 0));
            scalePeak = finite(value, "scalePeak", 0);
            idleDurationMs = finite(value, "idleDurationMs", 0);
            decelerate = value.optBoolean("decelerate");
            endSpring = value.optBoolean("endSpring");
            double a = finite(value, "from", 0), b = finite(value, "to", 0);
            if (a == 0 && b == 0) {
                switch (kind) {
                    case "spin": b = 360; break;
                    case "flip-y": b = 180; break;
                    case "pulse": a = 1; b = "opacity".equals(property) ? 0.5 : 1.06; break;
                    case "stroke": b = 1; break;
                    default: break;
                }
            }
            from = a;
            to = b;
            int ms = value.optInt("durationMs", 0);
            double fallback;
            switch (kind) {
                case "spin": fallback = 1000; break;
                case "pulse": fallback = 1200; break;
                case "stroke": fallback = 800; break;
                case "flip-y": case "spring": case "cycle": fallback = 600; break;
                default: throw new JSONException("Unknown canvas animation: " + kind);
            }
            duration = ms > 0 ? ms : fallback;
            repeat = value.optInt("repeatCount", 0);
            reverse = value.optBoolean("autoReverse");
            double ratio = finite(value, "damping", 0);
            damping = ratio <= 0 || ratio > 1 ? 0.6 : ratio;
            JSONArray rawFrames = value.optJSONArray("frames");
            if (rawFrames != null && rawFrames.length() > 0) {
                frames = new String[rawFrames.length()];
                frameTimes = new double[rawFrames.length()];
                double baseStep = Math.max(16, value.optInt("stepMs", 72));
                double acc = 0;
                for (int i = 0; i < rawFrames.length(); i++) {
                    frames[i] = rawFrames.getString(i);
                    frameTimes[i] = acc;
                    double p = rawFrames.length() > 1 ? (double) i / (rawFrames.length() - 1) : 1.0;
                    acc += decelerate ? baseStep * (0.72 + p * p * 1.95) : baseStep;
                }
                cycleTotalMs = acc;
            } else {
                frames = null;
                frameTimes = null;
                cycleTotalMs = 0;
            }
            JSONArray rawOp = value.optJSONArray("opacityFrames");
            if (rawOp != null && rawOp.length() > 0) {
                opacityFrames = new double[rawOp.length()];
                opacityTimes = new double[rawOp.length()];
                double baseStep = Math.max(16, value.optInt("stepMs", 72));
                double acc = 0;
                for (int i = 0; i < rawOp.length(); i++) {
                    opacityFrames[i] = Math.max(0.0, Math.min(1.0, rawOp.optDouble(i, 1.0)));
                    opacityTimes[i] = acc;
                    double p = rawOp.length() > 1 ? (double) i / (rawOp.length() - 1) : 1.0;
                    acc += decelerate ? baseStep * (0.72 + p * p * 1.95) : baseStep;
                }
                opacityTotalMs = acc;
            } else {
                opacityFrames = null;
                opacityTimes = null;
                opacityTotalMs = 0;
            }
        }

        boolean endless() { return repeat < 0 || ("spin".equals(kind) && idleDurationMs > 0); }

        private double easeFraction(double f) {
            if ("linear".equals(easing)) return f;
            if ("decelerate".equals(easing) || "ease-out".equals(easing)) {
                double inv = 1.0 - f;
                return 1.0 - inv * inv * inv;
            }
            if ("ease-in-out".equals(easing)) return 0.5 - 0.5 * Math.cos(Math.PI * f);
            return "spin".equals(kind) ? f : 0.5 - 0.5 * Math.cos(Math.PI * f);
        }

        /** The animated value at elapsed milliseconds, and whether it is still moving. */
        double value(double elapsed, boolean[] live) {
            double t = elapsed - delayMs;
            if (t < 0) { live[0] = true; return from; }
            double cycle = reverse ? 2 * duration : duration;
            double total = repeat < 0 ? Double.POSITIVE_INFINITY : cycle * (repeat + 1);
            if (t >= total) {
                if ("spin".equals(kind) && idleDurationMs > 0) {
                    live[0] = true;
                    double extra = (t - total) % idleDurationMs;
                    return to + 360.0 * (extra / idleDurationMs);
                }
                return reverse ? from : to;
            }
            live[0] = true;
            double local = Math.max(0, t) % cycle;
            double fraction = local < duration ? local / duration : 2 - local / duration;
            return from + (to - from) * easeFraction(fraction);
        }

        double swellScale(double elapsed) {
            if (scalePeak <= 0) return 1.0;
            double t = elapsed - delayMs;
            if (t <= 0 || t >= duration) return 1.0;
            double f = t / duration;
            if (f < 0.4) return 0.88 + (scalePeak - 0.88) * (f / 0.4);
            return scalePeak + (1.0 - scalePeak) * ((f - 0.4) / 0.6);
        }

        String cycleFrame(double elapsed, boolean[] live) {
            if (frames == null || frames.length == 0) return null;
            double t = elapsed - delayMs;
            if (t < 0) { live[0] = true; return frames[0]; }
            int idx = frames.length - 1;
            for (int i = 0; i < frameTimes.length; i++) {
                if (t >= frameTimes[i]) idx = i;
            }
            if (t < cycleTotalMs + (endSpring ? 260 : 0)) live[0] = true;
            return frames[idx];
        }

        String finalCycleFrame() {
            return frames == null || frames.length == 0 ? null : frames[frames.length - 1];
        }

        double opacityFrame(double elapsed, boolean[] live, boolean still) {
            if (opacityFrames == null || opacityFrames.length == 0) return 1.0;
            if (still) return opacityFrames[opacityFrames.length - 1];
            double t = elapsed - delayMs;
            if (t < 0) { live[0] = true; return opacityFrames[0]; }
            int idx = opacityFrames.length - 1;
            for (int i = 0; i < opacityTimes.length; i++) {
                if (t >= opacityTimes[i]) idx = i;
            }
            if (t < opacityTotalMs) live[0] = true;
            return opacityFrames[idx];
        }

        double cycleScale(double elapsed) {
            if (!endSpring || frameTimes == null || frameTimes.length == 0) return 1.0;
            double landAt = delayMs + frameTimes[frameTimes.length - 1];
            double dt = elapsed - landAt;
            if (dt <= 0 || dt >= 260) return 1.0;
            double p = dt / 260.0;
            return 1.0 + 0.24 * Math.exp(-5.0 * p) * Math.cos(Math.PI * 2.0 * p);
        }

        double still() { return repeat < 0 || reverse ? from : to; }

        /** Remaining spring displacement, from 1 at the start to 0 at rest. */
        double spring(double elapsed, boolean[] live) {
            if (elapsed >= duration) return 0;
            live[0] = true;
            double omega = Math.min(6.9 / (damping * duration / 1000), 200), t = Math.max(0, elapsed) / 1000;
            if (damping >= 1) return (1 + omega * t) * Math.exp(-omega * t);
            double damped = omega * Math.sqrt(1 - damping * damping);
            return Math.exp(-damping * omega * t) * (Math.cos(damped * t) + damping * omega / damped * Math.sin(damped * t));
        }
    }

    static final class Rest {
        final double rotation, scaleX, scaleY, offsetX, offsetY;
        Rest(double rotation, double scaleX, double scaleY, double offsetX, double offsetY) {
            this.rotation = rotation; this.scaleX = scaleX; this.scaleY = scaleY; this.offsetX = offsetX; this.offsetY = offsetY;
        }
        boolean same(Rest other) {
            return other.rotation == rotation && other.scaleX == scaleX && other.scaleY == scaleY && other.offsetX == offsetX && other.offsetY == offsetY;
        }
        Rest toward(Rest target, double remaining) {
            return new Rest(target.rotation + (rotation - target.rotation) * remaining, target.scaleX + (scaleX - target.scaleX) * remaining,
                    target.scaleY + (scaleY - target.scaleY) * remaining, target.offsetX + (offsetX - target.offsetX) * remaining,
                    target.offsetY + (offsetY - target.offsetY) * remaining);
        }
    }

    static final class Layer {
        final String id;
        final float opacity, pivotX, pivotY;
        final Rest rest;
        final RectF clip;
        final Animation animation;
        final List<Shape> shapes = new ArrayList<>();
        long start;
        Rest springFrom;
        boolean mountSpring;

        Layer(JSONObject value, double width, double height, ExtensionHost host) throws JSONException {
            id = value.getString("id");
            opacity = (float) finite(value, "opacity", 1);
            rest = new Rest(finite(value, "rotationDeg", 0), finite(value, "scaleX", 1), finite(value, "scaleY", 1),
                    finite(value, "offsetX", 0), finite(value, "offsetY", 0));
            pivotX = (float) finite(value, "pivotX", width / 2);
            pivotY = (float) finite(value, "pivotY", height / 2);
            JSONObject rect = value.optJSONObject("clip");
            clip = rect == null ? null : new RectF((float) finite(rect, "x", 0), (float) finite(rect, "y", 0),
                    (float) (finite(rect, "x", 0) + finite(rect, "w", 0)), (float) (finite(rect, "y", 0) + finite(rect, "h", 0)));
            JSONObject motion = value.optJSONObject("animation");
            animation = motion == null ? null : new Animation(motion);
            JSONArray values = value.getJSONArray("shapes");
            for (int i = 0; i < values.length(); i++) shapes.add(new Shape(values.getJSONObject(i), host));
        }
    }

    static final class Region {
        final String key, label;
        final RectF rect;
        Region(JSONObject value) throws JSONException {
            key = value.getString("key");
            label = value.getString("label");
            float x = (float) finite(value, "x", 0), y = (float) finite(value, "y", 0);
            rect = new RectF(x, y, x + (float) finite(value, "w", 0), y + (float) finite(value, "h", 0));
        }
    }

    static final class Scene {
        final double width, height, minHeight;
        final String fit, label;
        final Fill background;
        final List<Layer> layers = new ArrayList<>();
        final List<Region> regions = new ArrayList<>();

        Scene(JSONObject value, ExtensionHost host) throws JSONException {
            width = finite(value, "width", 0);
            height = finite(value, "height", 0);
            if (width <= 0 || height <= 0 || width > 10000 || height > 10000) throw new JSONException("Invalid canvas size");
            minHeight = Math.max(0, Math.min(2000, finite(value, "minHeight", 0)));
            fit = value.optString("fit", "contain");
            label = value.optString("accessibilityLabel", "");
            JSONObject backgroundValue = value.optJSONObject("background");
            background = backgroundValue == null ? null : new Fill(backgroundValue);
            JSONArray layerValues = value.getJSONArray("layers");
            if (layerValues.length() < 1 || layerValues.length() > 64) throw new JSONException("Expected 1 to 64 canvas layers");
            Set<String> ids = new HashSet<>();
            int shapes = 0;
            for (int i = 0; i < layerValues.length(); i++) {
                Layer layer = new Layer(layerValues.getJSONObject(i), width, height, host);
                if (!ids.add(layer.id)) throw new JSONException("Duplicate canvas layer");
                shapes += layer.shapes.size();
                if (shapes > 512) throw new JSONException("Too many canvas shapes");
                layers.add(layer);
            }
            JSONArray regionValues = value.optJSONArray("hitRegions");
            if (regionValues != null) {
                if (regionValues.length() > 64) throw new JSONException("Too many canvas hit regions");
                for (int i = 0; i < regionValues.length(); i++) regions.add(new Region(regionValues.getJSONObject(i)));
            }
        }
    }

    // ---- Views ----

    /** Lays out the drawing and one accessible, tappable view per hit region. */
    static final class Stage extends ViewGroup implements Extensions.Component {
        private final ExtensionHost host;
        private final Drawing drawing;
        private final List<View> regionViews = new ArrayList<>();
        private Scene scene;
        private Consumer<String> emit;
        private boolean disposed;

        Stage(ExtensionHost host) {
            super(host.activity());
            this.host = host;
            drawing = new Drawing(host.activity(), this);
            // A labeled scene reads as one image, matching the UIKit and WebView adapters.
            drawing.setAccessibilityDelegate(new View.AccessibilityDelegate() {
                @Override public void onInitializeAccessibilityNodeInfo(View host, AccessibilityNodeInfo info) {
                    super.onInitializeAccessibilityNodeInfo(host, info);
                    info.setClassName("android.widget.ImageView");
                }
            });
            host.identifyView(this, "native.canvas");
            addView(drawing);
        }

        @Override public View view() { return this; }

        @Override public void update(JSONObject payload, Consumer<String> emit) throws JSONException {
            if (disposed) return;
            Scene next = new Scene(payload, host);
            this.emit = emit;
            drawing.show(next);
            scene = next;
            for (View view : regionViews) removeView(view);
            regionViews.clear();
            drawing.setContentDescription(scene.label.isEmpty() ? null : scene.label);
            drawing.setImportantForAccessibility(scene.label.isEmpty() ? IMPORTANT_FOR_ACCESSIBILITY_NO : IMPORTANT_FOR_ACCESSIBILITY_YES);
            // One focusable, clickable virtual button per hit region, in declaration order
            // after the optional summary image. TalkBack, Switch Access and keyboards reach each one.
            for (Region region : scene.regions) {
                View view = new View(getContext());
                view.setContentDescription(region.label);
                view.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES);
                view.setFocusable(true);
                view.setClickable(true);
                view.setAccessibilityDelegate(new View.AccessibilityDelegate() {
                    @Override public void onInitializeAccessibilityNodeInfo(View host, AccessibilityNodeInfo info) {
                        super.onInitializeAccessibilityNodeInfo(host, info);
                        info.setClassName("android.widget.Button");
                    }
                });
                final String key = region.key;
                view.setOnClickListener(clicked -> {
                    if (!disposed && this.emit != null) this.emit.accept(key);
                });
                host.identifyView(view, "native.canvas.region." + key);
                regionViews.add(view);
                addView(view);
            }
            requestLayout();
        }

        RectF fit(int width, int height) {
            float sx = (float) (width / scene.width), sy = (float) (height / scene.height);
            float kx, ky;
            if ("stretch".equals(scene.fit)) { kx = sx; ky = sy; }
            else if ("cover".equals(scene.fit)) { kx = ky = Math.max(sx, sy); }
            else { kx = ky = Math.min(sx, sy); }
            return new RectF(kx, ky, (float) (width - scene.width * kx) / 2, (float) (height - scene.height * ky) / 2);
        }

        @Override protected void onMeasure(int widthSpec, int heightSpec) {
            int width = MeasureSpec.getSize(widthSpec);
            int height;
            if (MeasureSpec.getMode(heightSpec) == MeasureSpec.EXACTLY || scene == null) {
                height = MeasureSpec.getSize(heightSpec);
            } else {
                height = Math.max(host.dp((int) Math.ceil(scene.minHeight)), (int) Math.round(width * scene.height / scene.width));
                if (MeasureSpec.getMode(heightSpec) == MeasureSpec.AT_MOST) height = Math.min(height, MeasureSpec.getSize(heightSpec));
            }
            setMeasuredDimension(width, height);
            drawing.measure(MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(height, MeasureSpec.EXACTLY));
            for (View view : regionViews) view.measure(MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED));
        }

        @Override protected void onLayout(boolean changed, int left, int top, int right, int bottom) {
            int width = right - left, height = bottom - top;
            drawing.layout(0, 0, width, height);
            if (scene == null) return;
            RectF k = fit(width, height);
            for (int i = 0; i < regionViews.size(); i++) {
                RectF rect = scene.regions.get(i).rect;
                float x1 = rect.left * k.left + k.right, x2 = rect.right * k.left + k.right;
                float y1 = rect.top * k.top + k.bottom, y2 = rect.bottom * k.top + k.bottom;
                View view = regionViews.get(i);
                int l = Math.round(Math.min(x1, x2)), t = Math.round(Math.min(y1, y2)), r = Math.round(Math.max(x1, x2)), b = Math.round(Math.max(y1, y2));
                view.measure(MeasureSpec.makeMeasureSpec(r - l, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(b - t, MeasureSpec.EXACTLY));
                view.layout(l, t, r, b);
            }
        }

        @Override public void resume() { if (!disposed) drawing.play(); }
        @Override public void suspend() { drawing.pause(); }

        @Override public void dispose() {
            if (disposed) return;
            disposed = true;
            emit = null;
            drawing.dispose();
            for (View view : regionViews) view.setOnClickListener(null);
            removeAllViews();
            regionViews.clear();
        }
    }

    /** Draws the scene and drives its animations with one ValueAnimator ticking on the display's frame clock. */
    static final class Drawing extends View {
        private final Stage stage;
        private final Camera camera = new Camera();
        private final Matrix flip = new Matrix();
        private final Paint backgroundPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final ValueAnimator ticker = ValueAnimator.ofFloat(0f, 1f);
        private Scene scene;
        private final Map<String, Rest> presented = new HashMap<>();
        private boolean suspended, disposed;
        private Object scaleListener;

        Drawing(Context context, Stage stage) {
            super(context);
            this.stage = stage;
            ticker.setDuration(1000);
            ticker.setRepeatCount(ValueAnimator.INFINITE);
            ticker.setInterpolator(new LinearInterpolator());
            ticker.addUpdateListener(animator -> invalidate());
        }

        boolean reduceMotion() {
            if (Build.VERSION.SDK_INT >= 26) return !ValueAnimator.areAnimatorsEnabled();
            return Settings.Global.getFloat(getContext().getContentResolver(), Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f;
        }

        void show(Scene next) {
            long now = SystemClock.uptimeMillis();
            Map<String, Layer> prior = new HashMap<>();
            if (scene != null) for (Layer layer : scene.layers) prior.put(layer.id, layer);
            for (Layer layer : next.layers) {
                Layer old = prior.get(layer.id);
                boolean same = old != null && old.animation != null && layer.animation != null && old.animation.source.equals(layer.animation.source);
                layer.start = same ? old.start : now;
                if (layer.animation != null && "spring".equals(layer.animation.kind)) {
                    Rest current = presented.get(layer.id);
                    if (old == null) {
                        layer.mountSpring = !layer.animation.property.isEmpty();
                        layer.start = now;
                    } else if (current != null && !current.same(layer.rest)) {
                        layer.springFrom = current;
                        layer.start = now;
                    } else if (same) {
                        layer.mountSpring = old.mountSpring;
                        layer.springFrom = old.springFrom;
                    }
                }
            }
            scene = next;
            presented.clear();
            for (Layer layer : next.layers) presented.put(layer.id, layer.rest);
            play();
            invalidate();
        }

        void play() {
            suspended = false;
            if (!disposed && isAttachedToWindow() && !ticker.isStarted()) ticker.start();
        }

        void pause() {
            suspended = true;
            ticker.cancel();
        }

        void dispose() {
            disposed = true;
            unwatchAnimatorScale();
            ticker.removeAllUpdateListeners();
            ticker.cancel();
            scene = null;
        }

        @Override protected void onAttachedToWindow() {
            super.onAttachedToWindow();
            watchAnimatorScale();
            if (!suspended) play();
        }

        @Override protected void onDetachedFromWindow() {
            unwatchAnimatorScale();
            ticker.cancel();
            super.onDetachedFromWindow();
        }

        /** Redraws with final frames, or restarts the clock, when the system animator scale changes. */
        private void watchAnimatorScale() {
            if (Build.VERSION.SDK_INT < 33 || scaleListener != null || disposed) return;
            ValueAnimator.DurationScaleChangeListener listener = scale -> post(() -> {
                if (disposed) return;
                if (!suspended) play();
                invalidate();
            });
            if (ValueAnimator.registerDurationScaleChangeListener(listener)) scaleListener = listener;
        }

        private void unwatchAnimatorScale() {
            if (Build.VERSION.SDK_INT < 33 || scaleListener == null) return;
            ValueAnimator.unregisterDurationScaleChangeListener((ValueAnimator.DurationScaleChangeListener) scaleListener);
            scaleListener = null;
        }

        @Override protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            Scene scene = this.scene;
            if (scene == null || getWidth() == 0 || getHeight() == 0) return;
            boolean still = reduceMotion();
            boolean[] live = new boolean[1];
            long now = SystemClock.uptimeMillis();
            int root = canvas.save();
            canvas.clipRect(0, 0, getWidth(), getHeight());
            RectF k = stage.fit(getWidth(), getHeight());
            if (scene.background != null) {
                Matrix fit = new Matrix();
                fit.setScale(k.left, k.top);
                fit.postTranslate(k.right, k.bottom);
                scene.background.apply(backgroundPaint);
                if (backgroundPaint.getShader() != null) backgroundPaint.getShader().setLocalMatrix(fit);
                canvas.drawRect(0, 0, getWidth(), getHeight(), backgroundPaint);
            }
            canvas.translate(k.right, k.bottom);
            canvas.scale(k.left, k.top);
            for (Layer layer : scene.layers) {
                Animation motion = layer.animation;
                double elapsed = now - layer.start;
                double value = 0;
                boolean spring = motion != null && "spring".equals(motion.kind);
                boolean cycle = motion != null && "cycle".equals(motion.kind);
                if (motion != null && !spring && !cycle) value = still ? motion.still() : motion.value(elapsed, live);
                String cycleText = !cycle ? null : still ? motion.finalCycleFrame() : motion.cycleFrame(elapsed, live);
                Rest rest = layer.rest;
                double remaining = spring && !still ? motion.spring(elapsed, live) : 0;
                if (spring && layer.springFrom != null) rest = layer.springFrom.toward(layer.rest, remaining);
                presented.put(layer.id, rest);

                int saved = canvas.save();
                canvas.translate(layer.pivotX, layer.pivotY);
                float alpha = layer.opacity;
                if (motion != null && motion.opacityFrames != null) {
                    alpha *= (float) motion.opacityFrame(elapsed, live, still);
                }
                if (motion != null) {
                    switch (motion.kind) {
                        case "spin":
                            if (!still && motion.scalePeak > 0) {
                                float sw = (float) motion.swellScale(elapsed);
                                canvas.scale(sw, sw);
                            }
                            canvas.rotate((float) value);
                            break;
                        case "flip-y":
                            if (!still && motion.scalePeak > 0) {
                                float sw = (float) motion.swellScale(elapsed);
                                canvas.scale(sw, sw);
                            }
                            camera.save();
                            camera.setLocation(0, 0, -2.5f * (float) Math.max(scene.width, scene.height) / 72f);
                            camera.rotateY(-(float) value);
                            camera.getMatrix(flip);
                            camera.restore();
                            canvas.concat(flip);
                            break;
                        case "cycle":
                            if (!still) {
                                float cs = (float) motion.cycleScale(elapsed);
                                canvas.scale(cs, cs);
                            }
                            break;
                        case "pulse":
                            if ("opacity".equals(motion.property)) alpha *= (float) value;
                            else canvas.scale((float) value, (float) value);
                            break;
                        case "spring":
                            if (layer.mountSpring && !still) {
                                double from = motion.from;
                                switch (motion.property) {
                                    case "scale": { float s = (float) (1 + (from - 1) * remaining); canvas.scale(s, s); break; }
                                    case "rotation": canvas.rotate((float) (from * remaining)); break;
                                    case "offset-x": canvas.translate((float) (from * remaining), 0); break;
                                    case "offset-y": canvas.translate(0, (float) (from * remaining)); break;
                                    default: break;
                                }
                            }
                            break;
                        default: break;
                    }
                }
                canvas.translate((float) rest.offsetX, (float) rest.offsetY);
                canvas.rotate((float) rest.rotation);
                canvas.scale((float) rest.scaleX, (float) rest.scaleY);
                canvas.translate(-layer.pivotX, -layer.pivotY);
                if (alpha < 1) canvas.saveLayerAlpha(null, Math.round(Math.max(0, alpha) * 255));
                if (layer.clip != null) canvas.clipRect(layer.clip);
                Float strokeEnd = motion != null && "stroke".equals(motion.kind) ? (float) value : null;
                for (Shape shape : layer.shapes) shape.draw(canvas, strokeEnd, cycleText);
                canvas.restoreToCount(saved);
            }
            canvas.restoreToCount(root);
            if (!live[0] || still) ticker.cancel();
        }
    }
}
