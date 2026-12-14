package dev.gofastr.nativeui;

import android.animation.Animator;
import android.animation.AnimatorListenerAdapter;
import android.animation.ObjectAnimator;
import android.animation.ValueAnimator;
import android.content.Context;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.GradientDrawable;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.HapticFeedbackConstants;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.animation.LinearInterpolator;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.function.BiConsumer;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

/** Composable native Android view-tree renderer for Go-authored view/v1 screens. */
final class ViewTree {
    static final String CAPABILITY = "view/v1";
    static final String VIEW_ID = "native.view.root";

    interface ComponentMount {
        View mount(String componentId);
    }

    private final Context context;
    private final FrameLayout root;
    private final Handler handler = new Handler(Looper.getMainLooper());
    private final List<ValueAnimator> animators = new ArrayList<>();
    private final List<DropEntry> dropZones = new ArrayList<>();

    private BiConsumer<String, Map<String, String>> onAction;
    private Consumer<String> onDestination;
    private ComponentMount onMountComponent;
    private final Map<String, View> scrollViewsById = new HashMap<>();
    private final Map<String, int[]> savedScrollOffsets = new HashMap<>();
    private final Map<String, MountedOneShotAnim> mountedOneShotAnims = new HashMap<>();
    private final Set<String> seenOneShotAnimIds = new HashSet<>();
    private String lastSerialized = "";
    private boolean dragActive = false;
    private long lastDragEndMs = 0L;
    private ActiveHold activeHold = null;
    private long lastHoldEndMs = 0L;
    private boolean rebuilding = false;

    private static final class ActiveHold {
        final float startRawX;
        final float startRawY;
        final float cancelPx;
        final String action;
        final Map<String, String> values;
        final long repeatMs;
        boolean fired = false;
        Runnable startTask;
        Runnable repeatTask;

        ActiveHold(float startRawX, float startRawY, float cancelPx, String action, Map<String, String> values, long repeatMs) {
            this.startRawX = startRawX;
            this.startRawY = startRawY;
            this.cancelPx = cancelPx;
            this.action = action;
            this.values = values;
            this.repeatMs = repeatMs;
        }
    }

    private static final class MountedOneShotAnim {
        final String kind;
        final long startedAtMs;
        final long delayMs;
        final long durationMs;
        MountedOneShotAnim(String kind, long startedAtMs, long delayMs, long durationMs) {
            this.kind = kind;
            this.startedAtMs = startedAtMs;
            this.delayMs = delayMs;
            this.durationMs = durationMs;
        }
    }

    private static final class DropEntry {
        final String id;
        final View view;
        final JSONObject zone;
        DropEntry(String id, View view, JSONObject zone) {
            this.id = id;
            this.view = view;
            this.zone = zone;
        }
    }

    ViewTree(Context context) {
        this.context = context;
        this.root = new FrameLayout(context) {
            @Override
            public boolean dispatchTouchEvent(MotionEvent ev) {
                ActiveHold hold = activeHold;
                if (hold != null) {
                    switch (ev.getActionMasked()) {
                        case MotionEvent.ACTION_MOVE:
                            if (Math.hypot(ev.getRawX() - hold.startRawX, ev.getRawY() - hold.startRawY) > hold.cancelPx) {
                                cancelActiveHold(true);
                            }
                            break;
                        case MotionEvent.ACTION_UP:
                        case MotionEvent.ACTION_CANCEL:
                            cancelActiveHold(true);
                            break;
                        default:
                            break;
                    }
                }
                boolean handled = super.dispatchTouchEvent(ev);
                return handled || activeHold != null;
            }
        };
        GofastrActivity.identify(this.root, VIEW_ID);
    }

    View view() {
        return root;
    }

    void bind(
            JSONObject screen,
            BiConsumer<String, Map<String, String>> onAction,
            Consumer<String> onDestination,
            ComponentMount onMountComponent) {
        this.onAction = onAction;
        this.onDestination = onDestination;
        this.onMountComponent = onMountComponent;
        JSONObject viewNode = screen == null ? null : screen.optJSONObject("view");
        JSONObject theme = screen == null ? null : screen.optJSONObject("theme");
        String serialized = (viewNode == null ? "" : viewNode.toString()) + "|" + (theme == null ? "" : theme.toString());
        if (serialized.equals(lastSerialized)) {
            return;
        }
        for (Map.Entry<String, View> entry : scrollViewsById.entrySet()) {
            View sv = entry.getValue();
            savedScrollOffsets.put(entry.getKey(), new int[] { sv.getScrollX(), sv.getScrollY() });
        }
        clearLayout();
        seenOneShotAnimIds.clear();
        lastSerialized = serialized;
        if (theme != null) {
            JSONObject bg = theme.optJSONObject("background");
            if (bg != null) {
                applyFill(root, bg, 0f, null);
            }
        }
        if (viewNode != null) {
            View built = buildNode(viewNode);
            root.addView(built, new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.WRAP_CONTENT));
        }
        mountedOneShotAnims.keySet().retainAll(seenOneShotAnimIds);
    }

    private void clearLayout() {
        rebuilding = true;
        try {
            for (ValueAnimator anim : animators) {
                anim.cancel();
            }
            animators.clear();
            dropZones.clear();
            scrollViewsById.clear();
            root.removeAllViews();
            root.setBackground(null);
            lastSerialized = "";
        } finally {
            rebuilding = false;
        }
    }

    void clear() {
        cancelActiveHold(false);
        mountedOneShotAnims.clear();
        seenOneShotAnimIds.clear();
        clearLayout();
    }

    private void beginHold(float startRawX, float startRawY, float cancelPx, long delayMs, long repeatMs, String action, Map<String, String> values) {
        cancelActiveHold(false);
        final ActiveHold hold = new ActiveHold(startRawX, startRawY, cancelPx, action, values, repeatMs);
        activeHold = hold;
        hold.repeatTask = () -> {
            if (activeHold != hold || dragActive) {
                return;
            }
            root.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
            if (onAction != null && !hold.action.isEmpty()) {
                onAction.accept(hold.action, new LinkedHashMap<>(hold.values));
            }
            if (hold.repeatMs > 0L && activeHold == hold) {
                handler.postDelayed(hold.repeatTask, hold.repeatMs);
            }
        };
        hold.startTask = () -> {
            if (activeHold != hold || dragActive) {
                return;
            }
            hold.fired = true;
            if (root.getParent() != null) {
                root.getParent().requestDisallowInterceptTouchEvent(true);
            }
            root.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
            if (onAction != null && !hold.action.isEmpty()) {
                onAction.accept(hold.action, new LinkedHashMap<>(hold.values));
            }
            if (hold.repeatMs > 0L && activeHold == hold) {
                handler.postDelayed(hold.repeatTask, hold.repeatMs);
            }
        };
        handler.postDelayed(hold.startTask, delayMs);
    }

    private boolean cancelActiveHold(boolean recordCooldownIfFired) {
        ActiveHold hold = activeHold;
        if (hold == null) return false;
        activeHold = null;
        if (hold.startTask != null) handler.removeCallbacks(hold.startTask);
        if (hold.repeatTask != null) handler.removeCallbacks(hold.repeatTask);
        if (root.getParent() != null) {
            root.getParent().requestDisallowInterceptTouchEvent(false);
        }
        if (recordCooldownIfFired && hold.fired) {
            lastHoldEndMs = System.currentTimeMillis();
        }
        return hold.fired;
    }

    private View buildNode(JSONObject node) {
        String kind = node.optString("kind", "box");
        View inner;
        switch (kind) {
            case "vstack":
                inner = buildStack(node, LinearLayout.VERTICAL);
                break;
            case "hstack":
                inner = buildStack(node, LinearLayout.HORIZONTAL);
                break;
            case "zstack":
                inner = buildZStack(node);
                break;
            case "scroll":
                inner = buildScroll(node);
                break;
            case "spacer":
                inner = new View(context);
                break;
            case "text":
                inner = buildText(node);
                break;
            case "button":
                inner = buildButton(node);
                break;
            case "badge":
                inner = buildBadge(node);
                break;
            case "switch":
                inner = buildSwitch(node);
                break;
            case "divider":
                inner = buildDivider(node);
                break;
            case "vector":
                inner = buildVector(node);
                break;
            case "slot":
                inner = buildSlot(node);
                break;
            default:
                inner = buildBox(node);
                break;
        }
        applyStyleAndGestures(inner, node);
        applyAccessibility(inner, node);
        applyAnimation(inner, node.optJSONObject("animation"), node.optString("id", ""));
        return inner;
    }

    private View buildStack(JSONObject node, int orientation) {
        LinearLayout layout = new LinearLayout(context);
        layout.setOrientation(orientation);
        layout.setGravity(gravityFor(node.optString("align"), node.optString("justify"), orientation));
        int spacing = dp(node.optDouble("spacing", 0));
        JSONArray children = node.optJSONArray("children");
        if (children != null) {
            boolean equal = "equal".equals(node.optString("justify"));
            for (int i = 0; i < children.length(); i++) {
                JSONObject child = children.optJSONObject(i);
                if (child == null) continue;
                View childView = buildNode(child);
                JSONObject style = child.optJSONObject("style");
                float flex = style != null ? (float) style.optDouble("flex", 0) : 0f;
                if (equal && flex <= 0f) flex = 1f;
                int w = orientation == LinearLayout.HORIZONTAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
                int h = orientation == LinearLayout.VERTICAL && flex > 0f ? 0 : ViewGroup.LayoutParams.WRAP_CONTENT;
                if (orientation == LinearLayout.VERTICAL && (style == null || style.optDouble("width", 0) <= 0)) {
                    w = ViewGroup.LayoutParams.MATCH_PARENT;
                }
                LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(w, h, flex);
                applyExplicitSize(lp, style);
                if (i > 0 && spacing > 0) {
                    if (orientation == LinearLayout.VERTICAL) lp.topMargin = spacing;
                    else lp.leftMargin = spacing;
                }
                layout.addView(childView, lp);
            }
        }
        return layout;
    }

    private View buildZStack(JSONObject node) {
        FrameLayout frame = new FrameLayout(context);
        int gravity = Gravity.FILL;
        String align = node.optString("align", "");
        switch (align) {
            case "center": gravity = Gravity.CENTER; break;
            case "leading": gravity = Gravity.START | Gravity.CENTER_VERTICAL; break;
            case "trailing": gravity = Gravity.END | Gravity.CENTER_VERTICAL; break;
            case "top": gravity = Gravity.TOP | Gravity.CENTER_HORIZONTAL; break;
            case "bottom": gravity = Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL; break;
            case "top-leading": gravity = Gravity.TOP | Gravity.START; break;
            case "top-trailing": gravity = Gravity.TOP | Gravity.END; break;
            case "bottom-leading": gravity = Gravity.BOTTOM | Gravity.START; break;
            case "bottom-trailing": gravity = Gravity.BOTTOM | Gravity.END; break;
            default: gravity = Gravity.FILL; break;
        }
        JSONArray children = node.optJSONArray("children");
        if (children != null) {
            for (int i = 0; i < children.length(); i++) {
                JSONObject child = children.optJSONObject(i);
                if (child == null) continue;
                View childView = buildNode(child);
                FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                        gravity == Gravity.CENTER ? ViewGroup.LayoutParams.WRAP_CONTENT : ViewGroup.LayoutParams.MATCH_PARENT,
                        gravity == Gravity.CENTER ? ViewGroup.LayoutParams.WRAP_CONTENT : ViewGroup.LayoutParams.MATCH_PARENT,
                        gravity);
                applyExplicitSize(lp, child.optJSONObject("style"));
                frame.addView(childView, lp);
            }
        }
        return frame;
    }

    private View buildScroll(JSONObject node) {
        boolean horizontal = "horizontal".equals(node.optString("axis"));
        JSONObject style = node.optJSONObject("style");
        boolean showInd = style != null && style.optBoolean("showsIndicator", false);
        String scrollKey = node.optString("id", "");
        if (scrollKey.isEmpty()) {
            scrollKey = "__scroll_" + scrollViewsById.size();
        }
        View stack = buildStack(node, horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        View scrollView;
        if (horizontal) {
            HorizontalScrollView hsv = new HorizontalScrollView(context);
            hsv.setHorizontalScrollBarEnabled(showInd);
            hsv.addView(stack);
            scrollView = hsv;
        } else {
            ScrollView sv = new ScrollView(context);
            sv.setVerticalScrollBarEnabled(showInd);
            sv.addView(stack);
            scrollView = sv;
        }
        scrollViewsById.put(scrollKey, scrollView);
        int[] saved = savedScrollOffsets.get(scrollKey);
        if (saved != null) {
            final int sx = saved[0];
            final int sy = saved[1];
            scrollView.post(() -> scrollView.scrollTo(sx, sy));
        }
        return scrollView;
    }

    private View buildBox(JSONObject node) {
        FrameLayout box = new FrameLayout(context);
        JSONArray children = node.optJSONArray("children");
        if (children != null && children.length() == 1) {
            JSONObject child = children.optJSONObject(0);
            if (child != null) {
                box.addView(buildNode(child), new FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.MATCH_PARENT));
            }
        } else if (children != null && children.length() > 1) {
            box.addView(buildStack(node, LinearLayout.VERTICAL), new FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT));
        }
        return box;
    }

    private View buildText(JSONObject node) {
        TextView tv = new TextView(context);
        tv.setText(node.optString("text", ""));
        int maxLines = node.optInt("maxLines", 0);
        if (maxLines > 0) tv.setMaxLines(maxLines);
        applyTypography(tv, node.optJSONObject("typography"));
        return tv;
    }

    private View buildButton(JSONObject node) {
        Button btn = new Button(context, null, android.R.attr.borderlessButtonStyle);
        btn.setAllCaps(false);
        btn.setText(node.optString("label", ""));
        btn.setEnabled(!node.optBoolean("disabled", false));
        applyTypography(btn, node.optJSONObject("typography"));
        String dest = node.optString("destination", "");
        String action = node.optString("action", "");
        Map<String, String> vals = decodeValues(node.optJSONObject("values"));
        btn.setOnClickListener(v -> {
            if (!dest.isEmpty() && onDestination != null) {
                onDestination.accept(dest);
            } else if (!action.isEmpty() && onAction != null) {
                onAction.accept(action, new LinkedHashMap<>(vals));
            }
        });
        return btn;
    }

    private View buildBadge(JSONObject node) {
        TextView tv = new TextView(context);
        tv.setText(node.optString("label", ""));
        tv.setGravity(Gravity.CENTER);
        JSONObject typo = node.optJSONObject("typography");
        if (typo == null) {
            tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f);
            tv.setTypeface(Typeface.DEFAULT_BOLD);
            tv.setTextColor(Color.WHITE);
        } else {
            applyTypography(tv, typo);
        }
        return tv;
    }

    private View buildSwitch(JSONObject node) {
        LinearLayout row = new LinearLayout(context);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        TextView lbl = new TextView(context);
        lbl.setText(node.optString("label", ""));
        applyTypography(lbl, node.optJSONObject("typography"));
        Switch sw = new Switch(context);
        sw.setChecked(node.optBoolean("checked", false));
        sw.setEnabled(!node.optBoolean("disabled", false));
        String action = node.optString("action", "");
        Map<String, String> vals = decodeValues(node.optJSONObject("values"));
        sw.setOnCheckedChangeListener((buttonView, isChecked) -> {
            if (!action.isEmpty() && onAction != null) {
                Map<String, String> next = new LinkedHashMap<>(vals);
                next.put("checked", isChecked ? "true" : "false");
                onAction.accept(action, next);
            }
        });
        row.addView(lbl, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));
        row.addView(sw, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        return row;
    }

    private View buildDivider(JSONObject node) {
        View div = new View(context);
        String hex = node.optString("tintHex", "#FFFFFF24");
        div.setBackgroundColor(parseHexColor(hex, 0x24FFFFFF));
        int thickness = Math.max(1, dp(node.optDouble("thickness", 1)));
        div.setMinimumHeight(thickness);
        return div;
    }

    private View buildVector(JSONObject node) {
        final String pathData = node.optString("pathData", "");
        final int color = parseHexColor(node.optString("tintHex", "#F8FAFC"), Color.WHITE);
        final float strokeW = (float) node.optDouble("thickness", 0);
        final android.graphics.Path raw = parseSvgPath(pathData);
        final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        paint.setColor(color);
        if (strokeW > 0f) {
            paint.setStyle(android.graphics.Paint.Style.STROKE);
            paint.setStrokeCap(android.graphics.Paint.Cap.ROUND);
            paint.setStrokeJoin(android.graphics.Paint.Join.ROUND);
        } else {
            paint.setStyle(android.graphics.Paint.Style.FILL);
        }
        return new View(context) {
            private final android.graphics.Matrix matrix = new android.graphics.Matrix();
            private final android.graphics.Path scaled = new android.graphics.Path();
            @Override
            protected void onDraw(android.graphics.Canvas canvas) {
                super.onDraw(canvas);
                int w = getWidth(), h = getHeight();
                if (w <= 0 || h <= 0) return;
                float s = Math.min(w / 24f, h / 24f);
                matrix.reset();
                matrix.setScale(s, s);
                matrix.postTranslate((w - 24f * s) * 0.5f, (h - 24f * s) * 0.5f);
                raw.transform(matrix, scaled);
                if (strokeW > 0f) paint.setStrokeWidth(strokeW * s);
                canvas.drawPath(scaled, paint);
            }
        };
    }

    private static android.graphics.Path parseSvgPath(String data) {
        android.graphics.Path path = new android.graphics.Path();
        if (data == null || data.isEmpty()) return path;
        java.util.List<String> tokens = new java.util.ArrayList<>();
        StringBuilder buf = new StringBuilder();
        for (int i = 0; i < data.length(); i++) {
            char ch = data.charAt(i);
            if ("MLQCZmlqcz".indexOf(ch) >= 0) {
                if (buf.length() > 0) { tokens.add(buf.toString()); buf.setLength(0); }
                tokens.add(String.valueOf(ch));
            } else if (ch == ',' || ch == ' ' || ch == '\t' || ch == '\n') {
                if (buf.length() > 0) { tokens.add(buf.toString()); buf.setLength(0); }
            } else if (ch == '-' && buf.length() > 0) {
                tokens.add(buf.toString());
                buf.setLength(0);
                buf.append('-');
            } else {
                buf.append(ch);
            }
        }
        if (buf.length() > 0) tokens.add(buf.toString());
        int idx = 0;
        char cmd = 'M';
        float cx = 0f, cy = 0f;
        while (idx < tokens.size()) {
            String tok = tokens.get(idx);
            if (tok.length() == 1 && "MLQCZmlqcz".indexOf(tok.charAt(0)) >= 0) {
                cmd = tok.charAt(0);
                idx++;
                if (cmd == 'Z' || cmd == 'z') { path.close(); continue; }
            }
            try {
                if (cmd == 'M' || cmd == 'm') {
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'm') { cx += x; cy += y; cmd = 'l'; } else { cx = x; cy = y; cmd = 'L'; }
                    path.moveTo(cx, cy);
                } else if (cmd == 'L' || cmd == 'l') {
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'l') { cx += x; cy += y; } else { cx = x; cy = y; }
                    path.lineTo(cx, cy);
                } else if (cmd == 'Q' || cmd == 'q') {
                    float x1 = Float.parseFloat(tokens.get(idx++)), y1 = Float.parseFloat(tokens.get(idx++));
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'q') { path.quadTo(cx + x1, cy + y1, cx + x, cy + y); cx += x; cy += y; }
                    else { path.quadTo(x1, y1, x, y); cx = x; cy = y; }
                } else if (cmd == 'C' || cmd == 'c') {
                    float x1 = Float.parseFloat(tokens.get(idx++)), y1 = Float.parseFloat(tokens.get(idx++));
                    float x2 = Float.parseFloat(tokens.get(idx++)), y2 = Float.parseFloat(tokens.get(idx++));
                    float x = Float.parseFloat(tokens.get(idx++)), y = Float.parseFloat(tokens.get(idx++));
                    if (cmd == 'c') { path.cubicTo(cx + x1, cy + y1, cx + x2, cy + y2, cx + x, cy + y); cx += x; cy += y; }
                    else { path.cubicTo(x1, y1, x2, y2, x, y); cx = x; cy = y; }
                } else {
                    idx++;
                }
            } catch (Exception e) {
                break;
            }
        }
        return path;
    }

    private View buildSlot(JSONObject node) {
        FrameLayout holder = new FrameLayout(context);
        String componentId = node.optString("componentId", "");
        if (!componentId.isEmpty() && onMountComponent != null) {
            View mounted = onMountComponent.mount(componentId);
            if (mounted != null) {
                if (mounted.getParent() instanceof ViewGroup) {
                    ((ViewGroup) mounted.getParent()).removeView(mounted);
                }
                holder.addView(mounted, new FrameLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT));
            }
        }
        return holder;
    }

    private void applyStyleAndGestures(View view, JSONObject node) {
        JSONObject style = node.optJSONObject("style");
        if (style != null) {
            JSONObject border = style.optJSONObject("border");
            float radius = border != null ? dpFloat(border.optDouble("radius", 0)) : 0f;
            JSONObject bg = style.optJSONObject("background");
            if (bg != null || border != null) {
                applyFill(view, bg, radius, border);
            }
            JSONObject pad = style.optJSONObject("padding");
            if (pad != null) {
                view.setPadding(
                        dp(pad.optDouble("leading", 0)),
                        dp(pad.optDouble("top", 0)),
                        dp(pad.optDouble("trailing", 0)),
                        dp(pad.optDouble("bottom", 0)));
            }
            if (style.has("opacity")) {
                view.setAlpha((float) style.optDouble("opacity", 1.0));
            }
            double rot = style.optDouble("rotationDeg", 0);
            if (Math.abs(rot) > 0.01) {
                view.setRotation((float) rot);
            }
            double sc = style.optDouble("scale", 0);
            if (sc > 0 && Math.abs(sc - 1.0) > 0.001) {
                view.setScaleX((float) sc);
                view.setScaleY((float) sc);
            }
            double ox = style.optDouble("offsetX", 0);
            double oy = style.optDouble("offsetY", 0);
            if (Math.abs(ox) > 0.01) view.setTranslationX(dpFloat(ox));
            if (Math.abs(oy) > 0.01) view.setTranslationY(dpFloat(oy));
            if (style.optDouble("minWidth", 0) > 0) {
                view.setMinimumWidth(dp(style.optDouble("minWidth", 0)));
            }
            if (style.optDouble("minHeight", 0) > 0) {
                view.setMinimumHeight(dp(style.optDouble("minHeight", 0)));
            }
            JSONObject shadow = style.optJSONObject("shadow");
            if (shadow != null) {
                view.setElevation(dpFloat(Math.max(1, shadow.optDouble("radius", 6) * 0.5)));
            }
        }

        JSONObject gestures = node.optJSONObject("gestures");
        if (gestures == null) return;
        JSONObject tap = gestures.optJSONObject("onTap");
        JSONObject hold = gestures.optJSONObject("onHold");
        JSONObject drag = gestures.optJSONObject("draggable");
        JSONObject drop = gestures.optJSONObject("dropTarget");

        if (drop != null) {
            String id = node.optString("id", "drop-" + dropZones.size());
            dropZones.add(new DropEntry(id, view, drop));
        }

        if (drag != null) {
            attachDragGesture(view, drag);
        } else if (tap != null || hold != null) {
            attachTapHoldGesture(view, tap, hold);
        }
    }

    private void attachTapHoldGesture(View view, JSONObject tap, JSONObject hold) {
        final float guardPx = tap != null ? dpFloat(tap.optDouble("guardInset", 0)) : 0f;
        JSONObject gi = tap != null ? tap.optJSONObject("guardInsets") : null;
        final float guardTop = gi != null ? dpFloat(gi.optDouble("top", 0)) : guardPx;
        final float guardLead = gi != null ? dpFloat(gi.optDouble("leading", 0)) : guardPx;
        final float guardBot = gi != null ? dpFloat(gi.optDouble("bottom", 0)) : guardPx;
        final float guardTrail = gi != null ? dpFloat(gi.optDouble("trailing", 0)) : guardPx;
        final String flashHex = tap != null ? tap.optString("flashHex", "") : "";
        final float cancelPx = hold != null ? dpFloat(hold.optDouble("dragCancelPt", 20)) : dpFloat(20);
        final long delayMs = hold != null ? Math.max(50L, hold.optLong("delayMs", 380L)) : 380L;
        final long repeatMs = hold != null ? hold.optLong("repeatMs", 300L) : 0L;

        if (!(view instanceof Button)) {
            view.setFocusable(true);
            view.setClickable(true);
            view.setOnClickListener(v -> {
                if (tap != null) {
                    String tAct = tap.optString("action", "");
                    if (onAction != null && !tAct.isEmpty()) {
                        onAction.accept(tAct, decodeValues(tap.optJSONObject("values")));
                    }
                } else if (hold != null) {
                    String hAct = hold.optString("action", "");
                    if (onAction != null && !hAct.isEmpty()) {
                        onAction.accept(hAct, decodeValues(hold.optJSONObject("values")));
                    }
                }
            });
            if (hold != null) {
                view.setLongClickable(true);
                view.setOnLongClickListener(v -> {
                    String hAct = hold.optString("action", "");
                    if (onAction != null && !hAct.isEmpty()) {
                        onAction.accept(hAct, decodeValues(hold.optJSONObject("values")));
                        return true;
                    }
                    return false;
                });
            }
        }

        view.setOnTouchListener(new View.OnTouchListener() {
            float startX, startY;
            boolean active = false;

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                long now = System.currentTimeMillis();
                if (dragActive || now - lastDragEndMs < 240L) {
                    active = false;
                    // Keep suppressed touches out of the platform click and long-click path.
                    return true;
                }
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        if ((guardLead > 0f && ev.getX() < guardLead)
                                || (guardTrail > 0f && ev.getX() > v.getWidth() - guardTrail)
                                || (guardTop > 0f && ev.getY() < guardTop)
                                || (guardBot > 0f && ev.getY() > v.getHeight() - guardBot)) {
                            active = false;
                            return true;
                        }
                        startX = ev.getX();
                        startY = ev.getY();
                        active = true;
                        if (!flashHex.isEmpty() && v.getWidth() > 0 && v.getHeight() > 0) {
                            int color = parseHexColor(flashHex, Color.TRANSPARENT);
                            int startAlpha = Color.alpha(color);
                            if (startAlpha > 0) {
                                final ColorDrawable wash = new ColorDrawable(color);
                                wash.setBounds(0, 0, v.getWidth(), v.getHeight());
                                v.getOverlay().add(wash);
                                ValueAnimator fade = ValueAnimator.ofInt(startAlpha, 0);
                                fade.setDuration(220L);
                                fade.addUpdateListener(a -> wash.setAlpha((Integer) a.getAnimatedValue()));
                                fade.addListener(new AnimatorListenerAdapter() {
                                    @Override
                                    public void onAnimationEnd(Animator animation) {
                                        v.getOverlay().remove(wash);
                                    }
                                });
                                fade.start();
                                animators.add(fade);
                            }
                        }
                        if (hold != null) {
                            String hAct = hold.optString("action", "");
                            Map<String, String> hVals = decodeValues(hold.optJSONObject("values"));
                            beginHold(ev.getRawX(), ev.getRawY(), cancelPx, delayMs, repeatMs, hAct, hVals);
                        }
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (active && Math.hypot(ev.getX() - startX, ev.getY() - startY) > cancelPx) {
                            active = false;
                            cancelActiveHold(true);
                        }
                        return active;
                    case MotionEvent.ACTION_UP:
                        boolean holdHadFired = cancelActiveHold(true) || (now - lastHoldEndMs < 240L);
                        boolean fireTap = active && !holdHadFired && tap != null;
                        active = false;
                        if (fireTap) {
                            v.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY);
                            String tAct = tap.optString("action", "");
                            if (onAction != null && !tAct.isEmpty()) {
                                onAction.accept(tAct, decodeValues(tap.optJSONObject("values")));
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_CANCEL:
                        active = false;
                        if (!rebuilding) {
                            cancelActiveHold(true);
                        }
                        return false;
                    default:
                        return active;
                }
            }
        });
    }

    private void attachDragGesture(View view, JSONObject drag) {
        final String payload = drag.optString("payload", "");
        final boolean multiRemove = drag.optBoolean("multiTouchRemove", false);
        final boolean swirlEnabled = drag.optBoolean("swirlMultiply", false);
        final int swirlMax = Math.max(1, drag.optInt("swirlMax", 20));

        view.setOnTouchListener(new View.OnTouchListener() {
            boolean removeMode = false;
            int count = 1;
            String hoveredId = null;
            double lastX, lastY, prevVx, prevVy, accAngle;
            boolean hasLast = false, hasPrevVec = false;

            void resetSwirl() {
                count = 1;
                accAngle = 0;
                hasLast = false;
                hasPrevVec = false;
            }

            @Override
            public boolean onTouch(View v, MotionEvent ev) {
                float rawX = ev.getRawX();
                float rawY = ev.getRawY();
                switch (ev.getActionMasked()) {
                    case MotionEvent.ACTION_DOWN:
                        cancelActiveHold(false);
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        dragActive = true;
                        removeMode = multiRemove && ev.getPointerCount() >= 2;
                        hoveredId = null;
                        resetSwirl();
                        v.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
                        return true;
                    case MotionEvent.ACTION_POINTER_DOWN:
                        if (multiRemove && ev.getPointerCount() >= 2) removeMode = true;
                        return true;
                    case MotionEvent.ACTION_MOVE:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(true);
                        }
                        if (multiRemove && ev.getPointerCount() >= 2) removeMode = true;
                        DropEntry hit = findDropZone(rawX, rawY);
                        String hitId = hit == null ? null : hit.id;
                        if ((hitId == null && hoveredId != null) || (hitId != null && !hitId.equals(hoveredId))) {
                            hoveredId = hitId;
                            resetSwirl();
                        }
                        if (swirlEnabled && hitId != null) {
                            if (!hasLast) {
                                lastX = rawX; lastY = rawY; hasLast = true;
                            } else {
                                double vx = rawX - lastX;
                                double vy = rawY - lastY;
                                if (Math.hypot(vx, vy) >= dpFloat(7)) {
                                    lastX = rawX; lastY = rawY;
                                    if (hasPrevVec) {
                                        double dTheta = Math.atan2(prevVx * vy - prevVy * vx, prevVx * vx + prevVy * vy);
                                        if (Math.abs(dTheta) >= 1.8) accAngle *= 0.5;
                                        else if (Math.abs(dTheta) < 0.05) accAngle *= 0.82;
                                        else accAngle += dTheta;
                                        if (Math.abs(accAngle) >= 5.4) {
                                            accAngle = 0;
                                            if (count < swirlMax) {
                                                count++;
                                                v.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK);
                                            }
                                        }
                                    }
                                    prevVx = vx; prevVy = vy; hasPrevVec = true;
                                }
                            }
                        }
                        return true;
                    case MotionEvent.ACTION_UP:
                    case MotionEvent.ACTION_CANCEL:
                        if (v.getParent() != null) {
                            v.getParent().requestDisallowInterceptTouchEvent(false);
                        }
                        boolean commit = ev.getActionMasked() == MotionEvent.ACTION_UP;
                        DropEntry target = commit ? findDropZone(rawX, rawY) : null;
                        int finalCount = Math.max(1, count);
                        boolean wasRemove = removeMode;
                        dragActive = false;
                        lastDragEndMs = System.currentTimeMillis();
                        hoveredId = null;
                        resetSwirl();
                        if (target != null && onAction != null) {
                            String act = target.zone.optString("action", "");
                            if (!act.isEmpty()) {
                                Map<String, String> vals = decodeValues(target.zone.optJSONObject("values"));
                                vals.put("dragPayload", payload);
                                vals.put("dropTarget", target.id);
                                vals.put("count", String.valueOf(wasRemove ? -finalCount : finalCount));
                                vals.put("remove", wasRemove ? "true" : "false");
                                onAction.accept(act, vals);
                            }
                        }
                        return true;
                    default:
                        return true;
                }
            }
        });
    }

    private DropEntry findDropZone(float rawX, float rawY) {
        int[] loc = new int[2];
        for (DropEntry entry : dropZones) {
            entry.view.getLocationOnScreen(loc);
            if (rawX >= loc[0] && rawX <= loc[0] + entry.view.getWidth()
                    && rawY >= loc[1] && rawY <= loc[1] + entry.view.getHeight()) {
                return entry;
            }
        }
        return null;
    }

    private void applyAnimation(View view, JSONObject anim) {
        applyAnimation(view, anim, "");
    }

    private void applyAnimation(View view, JSONObject anim, String nodeId) {
        if (anim == null) return;
        String kind = anim.optString("kind", "");
        long delayMs = Math.max(0L, anim.optLong("delayMs", 0L));
        long duration = Math.max(120L, anim.optLong("durationMs", 800L));
        boolean isOneShot = "spring".equals(kind) || "ease-out".equals(kind) || "fade-out".equals(kind);
        boolean reduceMotion = false;
        try {
            reduceMotion = Settings.Global.getFloat(context.getContentResolver(), Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f;
        } catch (Throwable ignored) {}
        if (isOneShot && nodeId != null && !nodeId.isEmpty()) {
            seenOneShotAnimIds.add(nodeId);
            MountedOneShotAnim existing = mountedOneShotAnims.get(nodeId);
            if (existing != null && existing.kind.equals(kind)) {
                if ("spring".equals(kind)) {
                    return;
                }
                long elapsed = Math.max(0L, (System.nanoTime() / 1_000_000L) - existing.startedAtMs);
                if ("ease-out".equals(kind)) {
                    if (elapsed >= existing.delayMs + existing.durationMs || reduceMotion) {
                        view.setAlpha(1f);
                        return;
                    }
                    if (elapsed < existing.delayMs) {
                        view.setAlpha(0f);
                        ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", 0f, 1f);
                        oa.setStartDelay(existing.delayMs - elapsed);
                        oa.setDuration(existing.durationMs);
                        oa.start();
                        animators.add(oa);
                    } else {
                        long remDur = Math.max(10L, existing.delayMs + existing.durationMs - elapsed);
                        float startAlpha = Math.max(0f, Math.min(1f, (float) (elapsed - existing.delayMs) / (float) existing.durationMs));
                        view.setAlpha(startAlpha);
                        ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", startAlpha, 1f);
                        oa.setDuration(remDur);
                        oa.start();
                        animators.add(oa);
                    }
                    return;
                }
                if (elapsed >= existing.delayMs + existing.durationMs) {
                    view.setAlpha(0f);
                    return;
                }
                if (reduceMotion) {
                    long remDelay = existing.delayMs - elapsed;
                    if (remDelay <= 0L) {
                        view.setAlpha(0f);
                    } else {
                        view.setAlpha(1f);
                        handler.postDelayed(() -> view.setAlpha(0f), remDelay);
                    }
                    return;
                }
                if (elapsed < existing.delayMs) {
                    view.setAlpha(1f);
                    ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", 1f, 0f);
                    oa.setStartDelay(existing.delayMs - elapsed);
                    oa.setDuration(existing.durationMs);
                    oa.start();
                    animators.add(oa);
                } else {
                    long remDur = Math.max(10L, existing.delayMs + existing.durationMs - elapsed);
                    float startAlpha = Math.max(0f, Math.min(1f, (float) remDur / (float) existing.durationMs));
                    view.setAlpha(startAlpha);
                    ObjectAnimator oa = ObjectAnimator.ofFloat(view, "alpha", startAlpha, 0f);
                    oa.setDuration(remDur);
                    oa.start();
                    animators.add(oa);
                }
                return;
            }
            mountedOneShotAnims.put(nodeId, new MountedOneShotAnim(kind, System.nanoTime() / 1_000_000L, delayMs, duration));
        }
        if (reduceMotion) {
            if ("fade-out".equals(kind)) {
                if (delayMs <= 0L) {
                    view.setAlpha(0f);
                } else {
                    view.setAlpha(1f);
                    handler.postDelayed(() -> view.setAlpha(0f), delayMs);
                }
            }
            return;
        }
        int repeat = anim.optInt("repeatCount", 0);
        int repeatCount = repeat < 0 ? ValueAnimator.INFINITE : repeat;
        ObjectAnimator oa = null;
        switch (kind) {
            case "spin":
                oa = ObjectAnimator.ofFloat(view, "rotation", 0f, 360f);
                oa.setInterpolator(new LinearInterpolator());
                break;
            case "flip-y":
                oa = ObjectAnimator.ofFloat(view, "rotationY", 0f, 360f);
                oa.setInterpolator(new LinearInterpolator());
                break;
            case "pulse":
                oa = ObjectAnimator.ofFloat(view, "alpha", 0.65f, 1.0f);
                oa.setRepeatMode(ValueAnimator.REVERSE);
                break;
            case "ease-out":
                view.setAlpha(0f);
                oa = ObjectAnimator.ofFloat(view, "alpha", 0f, 1f);
                break;
            case "fade-out":
                view.setAlpha(1f);
                oa = ObjectAnimator.ofFloat(view, "alpha", 1f, 0f);
                break;
            case "spring":
                view.setScaleX(0.94f);
                view.setScaleY(0.94f);
                view.animate().scaleX(1f).scaleY(1f).setDuration(duration).start();
                return;
            default:
                return;
        }
        if (delayMs > 0L) {
            oa.setStartDelay(delayMs);
        }
        oa.setDuration(duration);
        oa.setRepeatCount(repeatCount);
        oa.start();
        animators.add(oa);
    }

    private void applyFill(View view, JSONObject fill, float radiusPx, JSONObject border) {
        GradientDrawable gd = new GradientDrawable();
        gd.setCornerRadius(radiusPx);
        if (fill != null) {
            String solid = fill.optString("solidHex", "");
            JSONObject grad = fill.optJSONObject("gradient");
            if (!solid.isEmpty()) {
                gd.setColor(parseHexColor(solid, Color.TRANSPARENT));
            } else if (grad != null) {
                JSONArray stops = grad.optJSONArray("stops");
                if (stops != null && stops.length() >= 2) {
                    int[] colors = new int[stops.length()];
                    for (int i = 0; i < stops.length(); i++) {
                        colors[i] = parseHexColor(stops.optJSONObject(i).optString("colorHex"), Color.TRANSPARENT);
                    }
                    gd.setColors(colors);
                    if ("radial".equals(grad.optString("kind"))) {
                        gd.setGradientType(GradientDrawable.RADIAL_GRADIENT);
                        gd.setGradientRadius(dpFloat(160));
                    } else {
                        gd.setOrientation(gradientOrientation(grad.optDouble("angleDeg", 180)));
                    }
                }
            }
        }
        if (border != null) {
            int widthPx = dp(border.optDouble("width", 0));
            String colorHex = border.optString("colorHex", "");
            if (widthPx > 0 && !colorHex.isEmpty()) {
                gd.setStroke(widthPx, parseHexColor(colorHex, Color.WHITE));
            }
        }
        view.setBackground(gd);
    }

    private void applyTypography(TextView tv, JSONObject typo) {
        if (typo == null) return;
        double size = typo.optDouble("size", 0);
        if (size > 0) tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, (float) size);
        String weight = typo.optString("weight", "");
        boolean bold = "bold".equals(weight) || "heavy".equals(weight) || "semibold".equals(weight);
        Typeface base = typo.optBoolean("monospace", false) ? Typeface.MONOSPACE : Typeface.DEFAULT;
        tv.setTypeface(base, bold ? Typeface.BOLD : Typeface.NORMAL);
        if (typo.optBoolean("tabular", false)) {
            tv.setFontFeatureSettings("tnum");
        }
        String colorHex = typo.optString("colorHex", "");
        if (!colorHex.isEmpty()) {
            tv.setTextColor(parseHexColor(colorHex, Color.WHITE));
        }
        switch (typo.optString("align", "")) {
            case "center": tv.setGravity(Gravity.CENTER); break;
            case "trailing": tv.setGravity(Gravity.END | Gravity.CENTER_VERTICAL); break;
            case "leading": tv.setGravity(Gravity.START | Gravity.CENTER_VERTICAL); break;
            default: break;
        }
        JSONObject shadow = typo.optJSONObject("shadow");
        if (shadow != null) {
            int baseColor = parseHexColor(shadow.optString("colorHex", "#000000"), Color.BLACK);
            double op = shadow.has("opacity") ? shadow.optDouble("opacity", 0.8) : 0.8;
            int alpha = Math.max(0, Math.min(255, (int) Math.round(Color.alpha(baseColor) * Math.max(0.0, Math.min(1.0, op)))));
            int shadowColor = Color.argb(alpha, Color.red(baseColor), Color.green(baseColor), Color.blue(baseColor));
            float radiusPx = Math.max(0.5f, dpFloat(shadow.optDouble("radius", 3.0)));
            float dxPx = dpFloat(shadow.optDouble("dx", 0.0));
            float dyPx = dpFloat(shadow.optDouble("dy", 1.0));
            tv.setShadowLayer(radiusPx, dxPx, dyPx, shadowColor);
        }
    }

    private void applyAccessibility(View view, JSONObject node) {
        String label = node.optString("accessibilityLabel", "");
        if (!label.isEmpty()) view.setContentDescription(label);
        String id = node.optString("accessibilityId", node.optString("id", ""));
        if (!id.isEmpty()) GofastrActivity.identify(view, id);
    }

    private void applyExplicitSize(ViewGroup.LayoutParams lp, JSONObject style) {
        if (style == null) return;
        double w = style.optDouble("width", 0);
        double h = style.optDouble("height", 0);
        if (w > 0) lp.width = dp(w);
        if (h > 0) lp.height = dp(h);
    }

    private static int gravityFor(String align, String justify, int orientation) {
        int g = Gravity.NO_GRAVITY;
        if ("center".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.CENTER_HORIZONTAL : Gravity.CENTER_VERTICAL);
        else if ("trailing".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.END : Gravity.BOTTOM);
        else if ("leading".equals(align)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.START : Gravity.TOP);
        if ("center".equals(justify)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.CENTER_VERTICAL : Gravity.CENTER_HORIZONTAL);
        else if ("end".equals(justify)) g |= (orientation == LinearLayout.VERTICAL ? Gravity.BOTTOM : Gravity.END);
        return g == Gravity.NO_GRAVITY ? Gravity.START : g;
    }

    private static GradientDrawable.Orientation gradientOrientation(double angleDeg) {
        double norm = ((angleDeg % 360) + 360) % 360;
        if (norm >= 45 && norm < 135) return GradientDrawable.Orientation.LEFT_RIGHT;
        if (norm >= 135 && norm < 225) return GradientDrawable.Orientation.TOP_BOTTOM;
        if (norm >= 225 && norm < 315) return GradientDrawable.Orientation.RIGHT_LEFT;
        return GradientDrawable.Orientation.BOTTOM_TOP;
    }

    private static Map<String, String> decodeValues(JSONObject obj) {
        Map<String, String> out = new HashMap<>();
        if (obj == null) return out;
        Iterator<String> keys = obj.keys();
        while (keys.hasNext()) {
            String k = keys.next();
            out.put(k, obj.optString(k, ""));
        }
        return out;
    }

    private static int parseHexColor(String hex, int fallback) {
        if (hex == null || hex.isEmpty()) return fallback;
        String clean = hex.startsWith("#") ? hex.substring(1) : hex;
        try {
            if (clean.length() == 8) {
                long rgba = Long.parseLong(clean, 16);
                int r = (int) ((rgba >> 24) & 0xFF);
                int g = (int) ((rgba >> 16) & 0xFF);
                int b = (int) ((rgba >> 8) & 0xFF);
                int a = (int) (rgba & 0xFF);
                return Color.argb(a, r, g, b);
            }
            if (clean.length() == 6) {
                return Color.parseColor("#" + clean);
            }
        } catch (IllegalArgumentException ignored) {
        }
        return fallback;
    }

    private int dp(double value) {
        return Math.round(dpFloat(value));
    }

    private float dpFloat(double value) {
        return (float) (value * context.getResources().getDisplayMetrics().density);
    }
}
