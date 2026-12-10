package dev.gofastr.maps;

import android.Manifest;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.location.Location;
import android.location.LocationListener;
import android.location.LocationManager;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Base64;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;
import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/** Compiled maps/v1 adapter. The build supplies the tile source independently of Go screens. */
public final class GofastrMaps implements Extensions.ComponentFactory {
    private static final String CAPABILITY = "gofastr.maps/v1";
    private final JSONObject provider;

    public GofastrMaps() { provider = null; }

    public GofastrMaps(String encodedProvider) {
        try {
            provider = new JSONObject(new String(Base64.decode(encodedProvider, Base64.DEFAULT), StandardCharsets.UTF_8));
        } catch (JSONException error) {
            throw new IllegalArgumentException("Invalid Android map provider configuration", error);
        }
    }

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return Collections.singletonMap(CAPABILITY, provider == null ? "unavailable" : "available");
    }

    @Override public List<String> operations(ExtensionHost host) {
        return Collections.singletonList("route-overlay");
    }

    @Override public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws JSONException {
        if (provider == null) throw new IllegalStateException("No Android map tile provider configured");
        MapView view = new MapView(host, provider);
        try {
            view.update(payload, emit);
            return view;
        } catch (JSONException | RuntimeException error) {
            view.dispose();
            throw error;
        }
    }

    private static final class MapView implements Extensions.Component, MapPresentation.Surface {
        private final LinearLayout root, callout;
        private final TextView title, subtitle;
        private final ExtensionHost host;
        private final Button location, attribution;
        private Button details;
        private final RasterMap map;
        private final MapPresentation presentation;

        MapView(ExtensionHost host, JSONObject provider) throws JSONException {
            this.host = host;
            root = new LinearLayout(host.activity());
            root.setOrientation(LinearLayout.VERTICAL);
            map = new RasterMap(host, provider.getString("tiles"), provider.getInt("maxZoom"));
            host.identifyView(map, "native.map");
            root.addView(map, new LinearLayout.LayoutParams(-1, host.dp(360)));

            attribution = new Button(host.activity(), null, android.R.attr.borderlessButtonStyle);
            attribution.setText(provider.getString("attribution"));
            attribution.setTextSize(12);
            attribution.setAllCaps(false);
            Uri credits = Uri.parse(provider.getString("attributionURL"));
            attribution.setOnClickListener(view -> {
                try { host.activity().startActivity(new Intent(Intent.ACTION_VIEW, credits)); }
                catch (ActivityNotFoundException ignored) {}
            });
            root.addView(attribution, new LinearLayout.LayoutParams(-1, -2));

            callout = new LinearLayout(host.activity());
            callout.setOrientation(LinearLayout.VERTICAL);
            title = host.text("", 16);
            subtitle = host.text("", 14);
            callout.addView(title);
            callout.addView(subtitle);
            root.addView(callout);

            location = button(host, "Show my location", "native.map.location");
            root.addView(location);
            presentation = new MapPresentation(this, new AndroidPosition(host, map));
        }

        private static Button button(ExtensionHost host, String text, String id) {
            Button button = new Button(host.activity());
            button.setText(text);
            button.setAllCaps(false);
            host.identifyView(button, id);
            return button;
        }

        @Override public View view() { return root; }

        @Override public void update(JSONObject payload, Consumer<String> emit) throws JSONException {
            JSONObject value = payload.optJSONObject("region");
            MapViewport.Region region = value == null ? null : MapViewport.Region.degrees(
                    value.optDouble("latitude", 0), value.optDouble("longitude", 0),
                    value.getDouble("latitudeDelta"), value.getDouble("longitudeDelta"));
            JSONArray values = payload.optJSONArray("pins");
            List<MapPresentation.Pin> pins = new ArrayList<>();
            if (values != null) {
                for (int i = 0; i < values.length(); i++) {
                    JSONObject pin = values.getJSONObject(i);
                    pins.add(new MapPresentation.Pin(pin.getString("id"), text(pin, "title"), text(pin, "subtitle"),
                            pin.optDouble("latitude", 0), pin.optDouble("longitude", 0), !text(pin, "destination").isEmpty()));
                }
            }
            if (region == null && pins.isEmpty()) throw new JSONException("Map requires a region or pins");
            presentation.update(region, pins, route(payload.optJSONObject("route")), payload.optBoolean("showsUserLocation"), emit);
        }

        private static MapPresentation.Route route(JSONObject value) throws JSONException {
            if (value == null) return null;
            JSONArray points = value.getJSONArray("points");
            double[] x = new double[points.length()];
            double[] y = new double[points.length()];
            for (int i = 0; i < points.length(); i++) {
                JSONObject point = points.getJSONObject(i);
                x[i] = MapViewport.easting(point.getDouble("longitude"));
                y[i] = MapViewport.northing(point.getDouble("latitude"));
            }
            return new MapPresentation.Route(value.getString("id"), new MapViewport.Polyline(x, y));
        }

        private static String text(JSONObject payload, String key) {
            return payload.isNull(key) ? "" : payload.optString(key);
        }

        @Override public void resume() { presentation.resume(); }
        @Override public void suspend() { presentation.suspend(); }
        @Override public void dispose() { presentation.dispose(); }
        @Override public void camera(MapViewport.Region region) { map.region(region); }
        @Override public void pin(MapPresentation.Pin pin, Runnable select) { map.pin(pin, select); }
        @Override public void removePin(String id) { map.removePin(id); }
        @Override public void route(MapPresentation.Route route) { map.route(route == null ? null : route.line); }

        @Override public void selection(MapPresentation.Pin pin, Runnable open) {
            map.select(pin);
            callout.setVisibility(pin == null ? View.GONE : View.VISIBLE);
            if (pin != null) {
                title.setText(pin.title);
                title.setVisibility(pin.title.isEmpty() ? View.GONE : View.VISIBLE);
                subtitle.setText(pin.subtitle);
                subtitle.setVisibility(pin.subtitle.isEmpty() ? View.GONE : View.VISIBLE);
            }
            removeDetails();
            if (open != null) {
                details = button(host, "Open place details", "native.map.details");
                details.setOnClickListener(view -> open.run());
                callout.addView(details);
            }
        }

        @Override public void active(boolean active) { map.active(active); }
        @Override public void locationButton(Runnable request) { bind(location, request); }

        private void bind(Button button, Runnable action) {
            button.setVisibility(action == null ? View.GONE : View.VISIBLE);
            button.setOnClickListener(action == null ? null : view -> action.run());
        }

        @Override public void disposeSurface() {
            attribution.setOnClickListener(null);
            removeDetails();
            bind(location, null);
            map.dispose();
        }

        private void removeDetails() {
            if (details == null) return;
            // A View can post performClick after touch-up. Retire that view
            // with the snapshot so its queued click cannot use the new route.
            details.setOnClickListener(null);
            callout.removeView(details);
            details = null;
        }
    }

    private static final class AndroidPosition implements MapPresentation.Position {
        private final ExtensionHost host;
        private final RasterMap map;
        private final LocationManager manager;
        private LocationListener listener;

        AndroidPosition(ExtensionHost host, RasterMap map) {
            this.host = host;
            this.map = map;
            manager = (LocationManager) host.activity().getSystemService(Context.LOCATION_SERVICE);
        }

        @Override public boolean allowedByBuild() { return host.canUseLocation() && manager != null; }
        @Override public boolean granted() { return has(Manifest.permission.ACCESS_COARSE_LOCATION) || has(Manifest.permission.ACCESS_FINE_LOCATION); }

        private boolean has(String permission) {
            return host.activity().checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
        }

        @Override public void request(Runnable done) {
            host.requestExtensionPermissions(new String[]{Manifest.permission.ACCESS_COARSE_LOCATION}, result -> done.run());
        }

        @Override public void tracking(boolean track) {
            if (!track) {
                LocationListener previous = listener;
                listener = null;
                if (previous != null) {
                    try { manager.removeUpdates(previous); }
                    catch (SecurityException ignored) {}
                }
                map.position(null);
                return;
            }
            if (listener != null) return;
            try {
                String provider = provider();
                if (provider == null) return;
                listener = new LocationListener() {
                    @Override public void onLocationChanged(Location fix) {
                        if (listener == this) map.position(fix);
                    }
                    @Override public void onProviderDisabled(String name) {
                        if (listener == this) map.position(null);
                    }
                    @Override public void onProviderEnabled(String name) {}
                    @Override public void onStatusChanged(String name, int status, Bundle extras) {}
                };
                manager.requestLocationUpdates(provider, 1_000, 5, listener, Looper.getMainLooper());
                Location last = manager.getLastKnownLocation(provider);
                if (last != null && SystemClock.elapsedRealtimeNanos() - last.getElapsedRealtimeNanos() < 120_000_000_000L) {
                    map.position(last);
                }
            } catch (IllegalArgumentException | SecurityException error) {
                tracking(false);
            }
        }

        private String provider() {
            if (Build.VERSION.SDK_INT >= 31 && manager.isProviderEnabled(LocationManager.FUSED_PROVIDER)) return LocationManager.FUSED_PROVIDER;
            if (manager.isProviderEnabled(LocationManager.NETWORK_PROVIDER)) return LocationManager.NETWORK_PROVIDER;
            if (has(Manifest.permission.ACCESS_FINE_LOCATION) && manager.isProviderEnabled(LocationManager.GPS_PROVIDER)) return LocationManager.GPS_PROVIDER;
            return null;
        }
    }
}
