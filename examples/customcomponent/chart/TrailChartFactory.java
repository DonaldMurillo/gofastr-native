package com.example.trailchart;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.view.Gravity;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;

import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.util.Collections;
import java.util.Map;
import java.util.function.Consumer;

public final class TrailChartFactory implements Extensions.ComponentFactory {
    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap("com.example.trailchart/v1", "available");
    }

    @Override public Extensions.Component mount(ExtensionHost host, JSONObject payload,
                                                Consumer<String> emit) throws JSONException {
        Chart chart = new Chart(host.activity());
        chart.update(payload, emit);
        return chart;
    }

    private static final class Chart implements Extensions.Component {
        private final LinearLayout column;
        private boolean active;
        private boolean disposed;

        Chart(Context context) {
            column = new LinearLayout(context);
            column.setOrientation(LinearLayout.VERTICAL);
        }

        @Override public View view() { return column; }

        @Override public void update(JSONObject payload, Consumer<String> emit) throws JSONException {
            if (disposed) return;
            JSONArray points = payload.getJSONArray("points");
            String unit = payload.getString("unit");
            int peak = 1;
            for (int i = 0; i < points.length(); i++) {
                peak = Math.max(peak, points.getJSONObject(i).getInt("value"));
            }
            for (int i = 0; i < points.length(); i++) {
                JSONObject point = points.getJSONObject(i);
                String key = point.getString("id");
                Bar bar = (Bar) column.getChildAt(i);
                if (bar == null || !key.equals(bar.getTag())) {
                    if (bar != null) remove(i);
                    bar = new Bar(column.getContext());
                    bar.setTag(key);
                    column.addView(bar, i);
                }
                int value = point.getInt("value");
                bar.setText(point.getString("label") + "   " + value + " " + unit);
                bar.fraction = (float) value / peak;
                bar.invalidate();
                bar.setOnClickListener(v -> {
                    if (active && !disposed) emit.accept(key);
                });
            }
            while (column.getChildCount() > points.length()) remove(points.length());
        }

        private void remove(int index) {
            column.getChildAt(index).setOnClickListener(null);
            column.removeViewAt(index);
        }

        @Override public void resume() { active = !disposed; }
        @Override public void suspend() { active = false; }
        @Override public void dispose() {
            disposed = true;
            active = false;
            while (column.getChildCount() > 0) remove(column.getChildCount() - 1);
        }
    }

    // One native button per point keeps the label, value and click together
    // for TalkBack and keyboard users. The proportional fill is decorative.
    private static final class Bar extends Button {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final float dp;
        float fraction;

        Bar(Context context) {
            super(context);
            dp = getResources().getDisplayMetrics().density;
            setAllCaps(false);
            setSingleLine(false);
            setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
            setPaddingRelative(Math.round(16 * dp), Math.round(12 * dp),
                               Math.round(16 * dp), Math.round(24 * dp));
            setMinHeight(Math.round(64 * dp));
        }

        @Override protected void onDraw(Canvas canvas) {
            super.onDraw(canvas);
            float left = getPaddingLeft();
            float right = getWidth() - getPaddingRight();
            float bottom = getHeight() - 12 * dp;
            paint.setColor(getCurrentTextColor());
            paint.setAlpha(48);
            canvas.drawRoundRect(left, bottom - 7 * dp, right, bottom, 3 * dp, 3 * dp, paint);
            float length = (right - left) * fraction;
            paint.setAlpha(255);
            if (getLayoutDirection() == LAYOUT_DIRECTION_RTL) left = right - length;
            canvas.drawRoundRect(left, bottom - 7 * dp, left + length, bottom, 3 * dp, 3 * dp, paint);
        }
    }
}
