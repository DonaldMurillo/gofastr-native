package dev.gofastr.nativeui;

import android.app.Activity;
import android.app.Application;
import android.content.Context;
import android.location.Address;
import android.location.Geocoder;
import android.os.Build;
import android.os.Bundle;
import java.io.IOException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.HashSet;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * Compiled Android service adapter for gofastr.geocoding/v1 backed by the
 * platform android.location.Geocoder without external dependencies.
 */
public final class GofastrGeocoding implements Extensions.ServiceFactory {
    private static final Set<String> REQUEST_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "operation", "query", "bounds", "latitude", "longitude", "maxResults", "timeoutMillis"
    )));
    private static final Set<String> BOUNDS_KEYS = Collections.unmodifiableSet(new HashSet<>(Arrays.asList(
        "south", "west", "north", "east"
    )));

    private GeocodingPolicy.Controller controller;
    private Activity boundActivity;
    private Application boundApplication;
    private Application.ActivityLifecycleCallbacks lifecycle;

    public GofastrGeocoding() {}

    @Override public Map<String, String> capabilities(ExtensionHost host) {
        return GeocodingPolicy.capabilities(Geocoder.isPresent());
    }

    @Override public Map<String, List<String>> supportedOperations(ExtensionHost host) {
        return GeocodingPolicy.supportedOperations(Geocoder.isPresent());
    }

    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        if (result == null) {
            return;
        }
        GeocodingPolicy.Request parsed;
        try {
            parsed = parseRequest(request);
        } catch (IllegalArgumentException | JSONException error) {
            result.accept(encodeOutcome(GeocodingPolicy.Outcome.failed(GeocodingPolicy.MSG_INVALID_REQUEST)));
            return;
        }
        if (host == null) {
            result.accept(encodeOutcome(GeocodingPolicy.Outcome.failed(GeocodingPolicy.MSG_FAILED)));
            return;
        }
        Activity activity = host.activity();
        if (activity == null || activity.isFinishing() || activity.isDestroyed()) {
            result.accept(encodeOutcome(GeocodingPolicy.Outcome.cancelled(GeocodingPolicy.MSG_CANCELLED)));
            return;
        }
        if (!Geocoder.isPresent()) {
            result.accept(encodeOutcome(GeocodingPolicy.Outcome.unsupported(GeocodingPolicy.MSG_UNAVAILABLE)));
            return;
        }
        if (controller != null && boundActivity != activity) {
            teardownBoundController();
        }
        if (controller == null) {
            GeocodingPolicy.Scheduler scheduler = new HostScheduler(host);
            GeocodingPolicy.Provider provider = new AndroidGeocoderProvider(host, activity.getApplicationContext());
            controller = new GeocodingPolicy.Controller(scheduler, provider);
            boundActivity = activity;
            registerLifecycle(activity);
        } else if (lifecycle == null) {
            registerLifecycle(activity);
        }
        GeocodingPolicy.Controller activeController = controller;
        activeController.start(parsed, activity, outcome -> {
            if (controller == activeController && !activeController.isActive()) {
                controller = null;
                boundActivity = null;
                unregisterLifecycle();
            }
            result.accept(encodeOutcome(outcome));
        });
    }

    private void registerLifecycle(Activity activity) {
        Application application = activity.getApplication();
        if (application == null) {
            return;
        }
        unregisterLifecycle();
        Application.ActivityLifecycleCallbacks callbacks = new Application.ActivityLifecycleCallbacks() {
            @Override public void onActivityPaused(Activity current) {
                if (current == boundActivity && controller != null) {
                    controller.pause();
                }
            }

            @Override public void onActivityStopped(Activity current) {
                if (current == boundActivity && controller != null) {
                    controller.ownerLost(current);
                }
            }

            @Override public void onActivityDestroyed(Activity current) {
                if (current == boundActivity) {
                    teardownBoundController();
                }
            }

            @Override public void onActivityCreated(Activity current, Bundle savedInstanceState) {}
            @Override public void onActivityStarted(Activity current) {}
            @Override public void onActivityResumed(Activity current) {}
            @Override public void onActivitySaveInstanceState(Activity current, Bundle outState) {}
        };
        boundApplication = application;
        lifecycle = callbacks;
        application.registerActivityLifecycleCallbacks(callbacks);
    }

    private void unregisterLifecycle() {
        if (boundApplication != null && lifecycle != null) {
            boundApplication.unregisterActivityLifecycleCallbacks(lifecycle);
        }
        boundApplication = null;
        lifecycle = null;
    }

    private void teardownBoundController() {
        GeocodingPolicy.Controller current = controller;
        Activity owner = boundActivity;
        controller = null;
        boundActivity = null;
        unregisterLifecycle();
        if (current != null) {
            current.ownerLost(owner);
            current.dispose();
        }
    }

    private static GeocodingPolicy.Request parseRequest(JSONObject request) throws JSONException {
        if (request == null) {
            throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
        }
        for (Iterator<String> keys = request.keys(); keys.hasNext(); ) {
            String key = keys.next();
            if (!REQUEST_KEYS.contains(key) || request.isNull(key)) {
                throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
            }
        }
        Object operationValue = request.opt("operation");
        if (!(operationValue instanceof String)) {
            throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
        }
        String operation = (String) operationValue;

        boolean hasQuery = request.has("query");
        String query = null;
        if (hasQuery) {
            Object rawQuery = request.get("query");
            if (!(rawQuery instanceof String)) {
                throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
            }
            query = (String) rawQuery;
        }

        boolean hasBounds = request.has("bounds");
        GeocodingPolicy.Bounds bounds = null;
        if (hasBounds) {
            Object rawBounds = request.get("bounds");
            if (!(rawBounds instanceof JSONObject)) {
                throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
            }
            bounds = parseBounds((JSONObject) rawBounds);
        }

        boolean hasLatitude = request.has("latitude");
        double latitude = Double.NaN;
        if (hasLatitude) {
            latitude = requireNumber(request, "latitude");
        }

        boolean hasLongitude = request.has("longitude");
        double longitude = Double.NaN;
        if (hasLongitude) {
            longitude = requireNumber(request, "longitude");
        }

        int maxResults = request.has("maxResults") ? requireInt(request, "maxResults") : 0;
        int timeoutMillis = request.has("timeoutMillis") ? requireInt(request, "timeoutMillis") : 0;

        return GeocodingPolicy.validateRequest(
            operation,
            hasQuery,
            query,
            hasBounds,
            bounds,
            hasLatitude,
            latitude,
            hasLongitude,
            longitude,
            maxResults,
            timeoutMillis
        );
    }

    private static GeocodingPolicy.Bounds parseBounds(JSONObject bounds) throws JSONException {
        for (Iterator<String> keys = bounds.keys(); keys.hasNext(); ) {
            String key = keys.next();
            if (!BOUNDS_KEYS.contains(key) || bounds.isNull(key)) {
                throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
            }
        }
        if (!bounds.has("south") || !bounds.has("west") || !bounds.has("north") || !bounds.has("east")) {
            throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
        }
        return new GeocodingPolicy.Bounds(
            requireNumber(bounds, "south"),
            requireNumber(bounds, "west"),
            requireNumber(bounds, "north"),
            requireNumber(bounds, "east")
        );
    }

    private static double requireNumber(JSONObject object, String key) throws JSONException {
        Object value = object.get(key);
        if (!(value instanceof Number)) {
            throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
        }
        return ((Number) value).doubleValue();
    }

    private static int requireInt(JSONObject object, String key) throws JSONException {
        Object value = object.get(key);
        if (value instanceof Integer) {
            return (Integer) value;
        }
        if (value instanceof Long) {
            long longValue = (Long) value;
            if (longValue >= Integer.MIN_VALUE && longValue <= Integer.MAX_VALUE) {
                return (int) longValue;
            }
        }
        throw new IllegalArgumentException(GeocodingPolicy.MSG_INVALID_REQUEST);
    }

    private static JSONObject encodeOutcome(GeocodingPolicy.Outcome outcome) {
        JSONObject envelope = new JSONObject();
        try {
            if (outcome == null) {
                envelope.put("status", "failed");
                envelope.put("message", GeocodingPolicy.MSG_FAILED);
                return envelope;
            }
            envelope.put("status", outcome.status);
            if ("completed".equals(outcome.status)) {
                JSONArray places = new JSONArray();
                if (outcome.places != null) {
                    for (GeocodingPolicy.Place place : outcome.places) {
                        JSONObject item = new JSONObject();
                        item.put("latitude", place.latitude);
                        item.put("longitude", place.longitude);
                        item.put("label", place.label);
                        if (!place.street.isEmpty()) item.put("street", place.street);
                        if (!place.city.isEmpty()) item.put("city", place.city);
                        if (!place.region.isEmpty()) item.put("region", place.region);
                        if (!place.postalCode.isEmpty()) item.put("postalCode", place.postalCode);
                        if (!place.country.isEmpty()) item.put("country", place.country);
                        if (!place.countryCode.isEmpty()) item.put("countryCode", place.countryCode);
                        places.put(item);
                    }
                }
                JSONObject payload = new JSONObject();
                payload.put("places", places);
                envelope.put("result", payload);
            } else if (outcome.message != null && !outcome.message.isEmpty()) {
                envelope.put("message", outcome.message);
            }
        } catch (JSONException error) {
            JSONObject fallback = new JSONObject();
            try {
                fallback.put("status", "failed");
                fallback.put("message", GeocodingPolicy.MSG_FAILED);
            } catch (JSONException ignored) {}
            return fallback;
        }
        return envelope;
    }

    private static final class HostScheduler implements GeocodingPolicy.Scheduler {
        private final ExtensionHost host;

        HostScheduler(ExtensionHost host) {
            this.host = host;
        }

        @Override public void post(Runnable work) {
            host.post(work);
        }

        @Override public void postDelayed(Runnable work, long delayMillis) {
            host.postDelayed(work, delayMillis);
        }

        @Override public void removeCallbacks(Runnable work) {
            host.removeCallbacks(work);
        }
    }

    private static final class AndroidGeocoderProvider implements GeocodingPolicy.Provider {
        private final ExtensionHost host;
        private final Context appContext;

        AndroidGeocoderProvider(ExtensionHost host, Context appContext) {
            this.host = host;
            this.appContext = appContext;
        }

        @Override public boolean isPresent() {
            return Geocoder.isPresent();
        }

        @Override public void geocode(GeocodingPolicy.Request request, GeocodingPolicy.Callback callback) {
            Geocoder geocoder = new Geocoder(appContext, Locale.getDefault());
            if (Build.VERSION.SDK_INT >= 33) {
                Api33.geocode(geocoder, request, callback);
            } else {
                geocodeLegacy(geocoder, request, callback);
            }
        }

        @SuppressWarnings("deprecation")
        private void geocodeLegacy(Geocoder geocoder, GeocodingPolicy.Request request, GeocodingPolicy.Callback callback) {
            host.execute(() -> {
                if (!callback.isActive()) return;
                try {
                    List<Address> addresses;
                    if (GeocodingPolicy.OP_FORWARD.equals(request.operation)) {
                        if (request.bounds != null) {
                            addresses = geocoder.getFromLocationName(
                                request.query,
                                request.maxResults,
                                request.bounds.south,
                                request.bounds.west,
                                request.bounds.north,
                                request.bounds.east
                            );
                        } else {
                            addresses = geocoder.getFromLocationName(request.query, request.maxResults);
                        }
                    } else {
                        addresses = geocoder.getFromLocation(request.latitude, request.longitude, request.maxResults);
                    }
                    callback.onResults(toRawAddresses(addresses));
                } catch (IOException | RuntimeException error) {
                    callback.onError(error.getMessage());
                }
            });
        }
    }

    private static final class Api33 {
        private Api33() {}

        static void geocode(Geocoder geocoder, GeocodingPolicy.Request request, GeocodingPolicy.Callback callback) {
            Geocoder.GeocodeListener listener = new Geocoder.GeocodeListener() {
                @Override public void onGeocode(List<Address> addresses) {
                    callback.onResults(toRawAddresses(addresses));
                }

                @Override public void onError(String errorMessage) {
                    callback.onError(errorMessage);
                }
            };
            if (GeocodingPolicy.OP_FORWARD.equals(request.operation)) {
                if (request.bounds != null) {
                    geocoder.getFromLocationName(
                        request.query,
                        request.maxResults,
                        request.bounds.south,
                        request.bounds.west,
                        request.bounds.north,
                        request.bounds.east,
                        listener
                    );
                } else {
                    geocoder.getFromLocationName(request.query, request.maxResults, listener);
                }
            } else {
                geocoder.getFromLocation(request.latitude, request.longitude, request.maxResults, listener);
            }
        }
    }

    private static List<GeocodingPolicy.RawAddress> toRawAddresses(List<Address> addresses) {
        if (addresses == null || addresses.isEmpty()) {
            return Collections.emptyList();
        }
        List<GeocodingPolicy.RawAddress> converted = new ArrayList<>(addresses.size());
        for (Address address : addresses) {
            if (address == null) {
                continue;
            }
            String line = null;
            int maxIndex = address.getMaxAddressLineIndex();
            for (int i = 0; i <= maxIndex; i++) {
                String candidate = address.getAddressLine(i);
                if (candidate != null && !candidate.trim().isEmpty()) {
                    line = candidate;
                    break;
                }
            }
            boolean hasLat = address.hasLatitude();
            boolean hasLng = address.hasLongitude();
            converted.add(new GeocodingPolicy.RawAddress(
                hasLat,
                hasLng,
                hasLat ? address.getLatitude() : Double.NaN,
                hasLng ? address.getLongitude() : Double.NaN,
                line,
                address.getFeatureName(),
                address.getSubThoroughfare(),
                address.getThoroughfare(),
                address.getLocality(),
                address.getAdminArea(),
                address.getPostalCode(),
                address.getCountryName(),
                address.getCountryCode()
            ));
        }
        return converted;
    }
}
