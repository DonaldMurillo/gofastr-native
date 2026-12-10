package dev.gofastr.maps;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.Rect;
import android.os.SystemClock;
import android.util.LruCache;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.widget.Button;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import dev.gofastr.nativeui.ExtensionHost;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.URL;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Map;
import java.util.Objects;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import javax.net.ssl.HttpsURLConnection;

/** Android views over a viewport-sized grid of online 256 pixel XYZ tiles. */
final class RasterMap extends FrameLayout {
    private static final int TILE_SIZE = 256;
    private static final int MAX_RESPONSE = 512 * 1024;
    private static final int TIMEOUT = 5000;
    private static final int WORKERS = 2;

    private static final class Tile {
        final int z, x, y;

        Tile(int z, int x, int y) { this.z = z; this.x = x; this.y = y; }

        @Override public boolean equals(Object other) {
            if (!(other instanceof Tile)) return false;
            Tile tile = (Tile) other;
            return z == tile.z && x == tile.x && y == tile.y;
        }

        @Override public int hashCode() { return Objects.hash(z, x, y); }
    }

    private static final class Marker {
        final Button button;
        double x, y;

        Marker(Button button) { this.button = button; }
    }

    private final ExtensionHost host;
    private final String template;
    private final int tilePixels, maxZoom;
    private final TileCanvas canvas;
    private final LinearLayout zoomControls;
    private final Button zoomIn, zoomOut;
    private final Map<String, Marker> markers = new HashMap<>();
    private final Set<Tile> pending = new HashSet<>();
    private final LruCache<Tile, Bitmap> cache = new LruCache<>(48);
    private final LruCache<Tile, Long> failed = new LruCache<>(48);
    private final ExecutorService workers = Executors.newFixedThreadPool(WORKERS);
    private int zoom;
    private volatile long generation;
    private boolean active;
    private volatile boolean disposed;
    private double centerX = .5, centerY = .5;
    private double locationX = Double.NaN, locationY;
    private MapViewport.Region pendingRegion;
    private MapViewport.Polyline route;

    RasterMap(ExtensionHost host, String template, int maxZoom) {
        super(host.activity());
        this.host = host;
        this.template = template;
        this.maxZoom = maxZoom;
        tilePixels = host.dp(TILE_SIZE);
        setClipChildren(true);
        canvas = new TileCanvas();
        canvas.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_NO);
        addView(canvas, new LayoutParams(-1, -1));
        zoomControls = new LinearLayout(host.activity());
        zoomControls.setOrientation(LinearLayout.VERTICAL);
        zoomIn = zoomButton("+", "Zoom in", 1);
        zoomOut = zoomButton("\u2212", "Zoom out", -1);
        addView(zoomControls, new LayoutParams(-2, -2, Gravity.TOP | Gravity.END));
    }

    private Button zoomButton(String text, String label, int step) {
        Button button = new Button(host.activity());
        button.setText(text);
        button.setContentDescription(label);
        button.setOnClickListener(view -> {
            if (!active) return;
            zoom = Math.max(0, Math.min(maxZoom, zoom + step));
            reposition();
        });
        zoomControls.addView(button, new LinearLayout.LayoutParams(host.dp(48), host.dp(48)));
        return button;
    }

    void region(MapViewport.Region region) {
        pendingRegion = region;
        applyRegion();
    }

    @Override protected void onSizeChanged(int w, int h, int oldW, int oldH) {
        super.onSizeChanged(w, h, oldW, oldH);
        applyRegion();
        reposition();
    }

    private void applyRegion() {
        if (pendingRegion == null || getWidth() == 0 || getHeight() == 0) return;
        centerX = pendingRegion.x;
        centerY = pendingRegion.y;
        zoom = MapViewport.fit(pendingRegion, getWidth(), getHeight(), host.dp(32), tilePixels, maxZoom);
        pendingRegion = null;
        reposition();
    }

    void pin(MapPresentation.Pin pin, Runnable select) {
        Marker marker = markers.get(pin.id);
        if (marker == null) {
            Button button = new Button(host.activity());
            button.setText("\u25CF");
            button.setPadding(0, 0, 0, 0);
            host.identifyView(button, "native.map.pin." + pin.id);
            int size = host.dp(48);
            addView(button, getChildCount() - 1, new LayoutParams(size, size, Gravity.TOP | Gravity.LEFT));
            marker = new Marker(button);
            markers.put(pin.id, marker);
        }
        marker.button.setContentDescription(pin.title.isEmpty() ? "Map pin" : pin.title);
        marker.button.setOnClickListener(view -> select.run());
        marker.x = MapViewport.easting(pin.longitude);
        marker.y = MapViewport.northing(pin.latitude);
        positionMarker(marker, worldPixels());
    }

    void removePin(String id) {
        Marker marker = markers.remove(id);
        if (marker != null) {
            marker.button.setOnClickListener(null);
            removeView(marker.button);
        }
    }

    void route(MapViewport.Polyline line) {
        route = line;
        canvas.invalidate();
    }

    void select(MapPresentation.Pin pin) {
        for (Map.Entry<String, Marker> entry : markers.entrySet()) {
            boolean selected = pin != null && pin.id.equals(entry.getKey());
            entry.getValue().button.setSelected(selected);
            entry.getValue().button.setTextColor(selected ? host.accent() : host.ink());
        }
    }

    void position(android.location.Location fix) {
        locationX = fix == null ? Double.NaN : MapViewport.easting(fix.getLongitude());
        locationY = fix == null ? Double.NaN : MapViewport.northing(fix.getLatitude());
        canvas.invalidate();
    }

    void active(boolean active) {
        this.active = active;
        ++generation;
        if (active) failed.evictAll();
        canvas.invalidate();
    }

    void dispose() {
        disposed = true;
        workers.shutdownNow();
        cache.evictAll();
        failed.evictAll();
        pending.clear();
        for (Marker marker : markers.values()) marker.button.setOnClickListener(null);
        markers.clear();
        route = null;
        removeAllViews();
    }

    private double worldPixels() { return (double)tilePixels * (1 << zoom); }

    private void reposition() {
        double world = worldPixels();
        for (Marker marker : markers.values()) positionMarker(marker, world);
        zoomIn.setEnabled(zoom < maxZoom);
        zoomOut.setEnabled(zoom > 0);
        canvas.invalidate();
    }

    private void positionMarker(Marker marker, double world) {
        double x = getWidth() / 2.0 + MapViewport.deltaX(marker.x, centerX) * world;
        double y = getHeight() / 2.0 + (marker.y - centerY) * world;
        marker.button.setVisibility(x >= 0 && x <= getWidth() && y >= 0 && y <= getHeight() ? VISIBLE : INVISIBLE);
        marker.button.setTranslationX((float)(x - host.dp(24)));
        marker.button.setTranslationY((float)(y - host.dp(24)));
    }

    private void fetch(Tile tile, long expected) {
        pending.add(tile);
        workers.execute(() -> {
            Bitmap bitmap = load(tile, expected);
            host.post(() -> {
                pending.remove(tile);
                if (disposed) return;
                if (expected == generation) {
                    if (bitmap == null) failed.put(tile, SystemClock.elapsedRealtime());
                    else cache.put(tile, bitmap);
                }
                if (active) canvas.invalidate();
            });
        });
    }

    private Bitmap load(Tile tile, long expected) {
        if (expected != generation || disposed) return null;
        HttpsURLConnection connection = null;
        try {
            String target = template.replace("{z}", Integer.toString(tile.z))
                    .replace("{x}", Integer.toString(tile.x)).replace("{y}", Integer.toString(tile.y));
            connection = (HttpsURLConnection)new URL(target).openConnection();
            connection.setInstanceFollowRedirects(false);
            connection.setConnectTimeout(TIMEOUT);
            connection.setReadTimeout(TIMEOUT);
            connection.setUseCaches(false);
            if (connection.getResponseCode() != 200) return null;
            byte[] encoded;
            long deadline = SystemClock.elapsedRealtime() + TIMEOUT;
            try (InputStream in = connection.getInputStream(); ByteArrayOutputStream out = new ByteArrayOutputStream()) {
                byte[] buffer = new byte[8192];
                for (int n; (n = in.read(buffer)) != -1;) {
                    if (disposed || expected != generation || SystemClock.elapsedRealtime() > deadline ||
                            out.size() + n > MAX_RESPONSE) return null;
                    out.write(buffer, 0, n);
                }
                encoded = out.toByteArray();
            }
            BitmapFactory.Options options = new BitmapFactory.Options();
            options.inJustDecodeBounds = true;
            BitmapFactory.decodeByteArray(encoded, 0, encoded.length, options);
            if (!"image/png".equals(options.outMimeType) || options.outWidth != TILE_SIZE || options.outHeight != TILE_SIZE) return null;
            options.inJustDecodeBounds = false;
            return BitmapFactory.decodeByteArray(encoded, 0, encoded.length, options);
        } catch (IOException | IllegalArgumentException error) {
            return null;
        } finally {
            if (connection != null) connection.disconnect();
        }
    }

    private final class TileCanvas extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.FILTER_BITMAP_FLAG);
        private final Paint routePaint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path routePath = new Path();
        private final Rect frame = new Rect();
        private float touchX, touchY;

        TileCanvas() {
            super(host.activity());
            routePaint.setStyle(Paint.Style.STROKE);
            routePaint.setStrokeCap(Paint.Cap.ROUND);
        }

        @Override protected void onDraw(Canvas out) {
            out.drawColor(host.dark() ? 0xff252b33 : 0xffe6e9ec);
            double world = worldPixels();
            double left = centerX * world - getWidth() / 2.0;
            double top = centerY * world - getHeight() / 2.0;
            int count = 1 << zoom;
            int firstX = (int)Math.floor(left / tilePixels);
            int firstY = Math.max(0, (int)Math.floor(top / tilePixels));
            int lastX = (int)Math.ceil((left + getWidth()) / tilePixels);
            int lastY = Math.min(count, (int)Math.ceil((top + getHeight()) / tilePixels));
            boolean visibleTile = false, hasError = false;
            for (int y = firstY; y < lastY; y++) {
                for (int x = firstX; x < lastX; x++) {
                    Tile tile = new Tile(zoom, Math.floorMod(x, count), y);
                    Bitmap bitmap = cache.get(tile);
                    if (bitmap != null) {
                        int dx = (int)Math.round((double)x * tilePixels - left);
                        int dy = (int)Math.round((double)y * tilePixels - top);
                        frame.set(dx, dy, dx + tilePixels, dy + tilePixels);
                        out.drawBitmap(bitmap, null, frame, paint);
                        visibleTile = true;
                    } else {
                        Long error = failed.get(tile);
                        if (error != null && SystemClock.elapsedRealtime() - error < 30_000) hasError = true;
                        else if (active && pending.size() < WORKERS && !pending.contains(tile)) fetch(tile, generation);
                    }
                }
            }
            drawRoute(out, left, top, world);
            if (!visibleTile && hasError) {
                paint.setColor(host.ink());
                paint.setTextSize(host.dp(14));
                out.drawText("Map tiles unavailable", host.dp(12), host.dp(24), paint);
            }
            if (Double.isFinite(locationX)) {
                float x = (float)(getWidth() / 2.0 + MapViewport.deltaX(locationX, centerX) * world);
                float y = (float)(getHeight() / 2.0 + (locationY - centerY) * world);
                paint.setColor(0xffffffff);
                out.drawCircle(x, y, host.dp(8), paint);
                paint.setColor(0xff1769d1);
                out.drawCircle(x, y, host.dp(6), paint);
            }
        }

        private void drawRoute(Canvas out, double left, double top, double world) {
            if (route == null) return;
            routePath.rewind();
            route.drawSegments(left, top, world, getWidth(), getHeight(), host.dp(4), (x0, y0, x1, y1) -> {
                routePath.moveTo(x0, y0);
                routePath.lineTo(x1, y1);
            });
            routePaint.setColor(0xffffffff);
            routePaint.setStrokeWidth(host.dp(7));
            out.drawPath(routePath, routePaint);
            routePaint.setColor(host.accent());
            routePaint.setStrokeWidth(host.dp(4));
            out.drawPath(routePath, routePaint);
        }

        @Override public boolean onTouchEvent(MotionEvent event) {
            if (!active) return false;
            switch (event.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    getParent().requestDisallowInterceptTouchEvent(true);
                    break;
                case MotionEvent.ACTION_MOVE:
                    centerX = MapViewport.wrap(centerX - (event.getX() - touchX) / worldPixels());
                    centerY = MapViewport.clamp(centerY - (event.getY() - touchY) / worldPixels());
                    reposition();
                    break;
                case MotionEvent.ACTION_UP:
                case MotionEvent.ACTION_CANCEL:
                    getParent().requestDisallowInterceptTouchEvent(false);
                    return true;
                default:
                    return true;
            }
            touchX = event.getX();
            touchY = event.getY();
            return true;
        }
    }
}
