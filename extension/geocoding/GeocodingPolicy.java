package dev.gofastr.nativeui;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Consumer;

/**
 * Pure-Java policy and lifecycle controller for bounded forward and reverse
 * geocoding. Keeps validation, coordinate checks, field sanitization, capping,
 * timeout, single-settlement, and teardown independent of Android APIs.
 */
final class GeocodingPolicy {
    static final String CAPABILITY = "gofastr.geocoding/v1";
    static final String OP_FORWARD = "forward";
    static final String OP_REVERSE = "reverse";

    static final int MAX_QUERY_BYTES = 256;
    static final int MAX_RESULTS = 10;
    static final int DEFAULT_FORWARD_RESULTS = 5;
    static final int MAX_REVERSE_RESULTS = 5;
    static final int DEFAULT_REVERSE_RESULTS = 3;
    static final int MAX_FIELD_BYTES = 128;
    static final int MAX_TIMEOUT_MILLIS = 15000;
    static final int DEFAULT_TIMEOUT_MILLIS = 8000;

    static final String MSG_UNAVAILABLE = "Geocoding is unavailable on this device.";
    static final String MSG_INVALID_REQUEST = "The geocoding request is invalid.";
    static final String MSG_BUSY = "Another geocoding lookup is already active.";
    static final String MSG_CANCELLED = "Geocoding lookup cancelled.";
    static final String MSG_TIMED_OUT = "Geocoding lookup timed out.";
    static final String MSG_FAILED = "Geocoding lookup failed.";

    private GeocodingPolicy() {}

    static final class Bounds {
        final double south;
        final double west;
        final double north;
        final double east;

        Bounds(double south, double west, double north, double east) {
            this.south = south;
            this.west = west;
            this.north = north;
            this.east = east;
        }
    }

    static final class Request {
        final String operation;
        final String query;
        final Bounds bounds;
        final Double latitude;
        final Double longitude;
        final int maxResults;
        final int timeoutMillis;

        Request(String operation, String query, Bounds bounds, Double latitude, Double longitude, int maxResults, int timeoutMillis) {
            this.operation = operation;
            this.query = query;
            this.bounds = bounds;
            this.latitude = latitude;
            this.longitude = longitude;
            this.maxResults = maxResults;
            this.timeoutMillis = timeoutMillis;
        }
    }

    static final class RawAddress {
        final boolean hasLatitude;
        final boolean hasLongitude;
        final double latitude;
        final double longitude;
        final String addressLine;
        final String featureName;
        final String subThoroughfare;
        final String thoroughfare;
        final String locality;
        final String adminArea;
        final String postalCode;
        final String countryName;
        final String countryCode;

        RawAddress(
            boolean hasLatitude,
            boolean hasLongitude,
            double latitude,
            double longitude,
            String addressLine,
            String featureName,
            String subThoroughfare,
            String thoroughfare,
            String locality,
            String adminArea,
            String postalCode,
            String countryName,
            String countryCode
        ) {
            this.hasLatitude = hasLatitude;
            this.hasLongitude = hasLongitude;
            this.latitude = latitude;
            this.longitude = longitude;
            this.addressLine = addressLine;
            this.featureName = featureName;
            this.subThoroughfare = subThoroughfare;
            this.thoroughfare = thoroughfare;
            this.locality = locality;
            this.adminArea = adminArea;
            this.postalCode = postalCode;
            this.countryName = countryName;
            this.countryCode = countryCode;
        }
    }

    static final class Place {
        final double latitude;
        final double longitude;
        final String label;
        final String street;
        final String city;
        final String region;
        final String postalCode;
        final String country;
        final String countryCode;

        Place(
            double latitude,
            double longitude,
            String label,
            String street,
            String city,
            String region,
            String postalCode,
            String country,
            String countryCode
        ) {
            this.latitude = latitude;
            this.longitude = longitude;
            this.label = label;
            this.street = street;
            this.city = city;
            this.region = region;
            this.postalCode = postalCode;
            this.country = country;
            this.countryCode = countryCode;
        }
    }

    static final class Outcome {
        final String status;
        final String message;
        final List<Place> places;

        private Outcome(String status, String message, List<Place> places) {
            this.status = status;
            this.message = message;
            this.places = places;
        }

        static Outcome completed(List<Place> places) {
            List<Place> copy = places == null ? Collections.emptyList() : Collections.unmodifiableList(new ArrayList<>(places));
            return new Outcome("completed", "", copy);
        }

        static Outcome cancelled(String message) {
            return new Outcome("cancelled", message == null ? "" : message, null);
        }

        static Outcome unsupported(String message) {
            return new Outcome("unsupported", message == null ? "" : message, null);
        }

        static Outcome failed(String message) {
            return new Outcome("failed", message == null ? "" : message, null);
        }
    }

    interface Scheduler {
        void post(Runnable work);
        void postDelayed(Runnable work, long delayMillis);
        void removeCallbacks(Runnable work);
    }

    interface Callback {
        boolean isActive();
        void onResults(List<RawAddress> addresses);
        void onError(String detail);
    }

    interface Provider {
        boolean isPresent();
        void geocode(Request request, Callback callback);
    }

    static Map<String, String> capabilities(boolean geocoderPresent) {
        return Collections.singletonMap(CAPABILITY, geocoderPresent ? "available" : "unavailable");
    }

    static Map<String, List<String>> supportedOperations(boolean geocoderPresent) {
        if (!geocoderPresent) {
            return Collections.emptyMap();
        }
        return Collections.singletonMap(CAPABILITY, Collections.unmodifiableList(Arrays.asList(OP_FORWARD, OP_REVERSE)));
    }

    static boolean validCoordinates(double latitude, double longitude) {
        return Double.isFinite(latitude)
            && Double.isFinite(longitude)
            && latitude >= -90.0
            && latitude <= 90.0
            && longitude >= -180.0
            && longitude <= 180.0;
    }

    static boolean validBounds(Bounds bounds) {
        return bounds != null
            && validCoordinates(bounds.south, bounds.west)
            && validCoordinates(bounds.north, bounds.east)
            && bounds.south <= bounds.north;
    }

    static boolean validQuery(String query) {
        if (query == null || query.isEmpty()) {
            return false;
        }
        if (query.getBytes(StandardCharsets.UTF_8).length > MAX_QUERY_BYTES) {
            return false;
        }
        boolean hasNonSpace = false;
        for (int i = 0; i < query.length(); ) {
            char ch = query.charAt(i);
            int cp;
            if (Character.isHighSurrogate(ch)) {
                if (i + 1 >= query.length() || !Character.isLowSurrogate(query.charAt(i + 1))) {
                    return false;
                }
                cp = Character.toCodePoint(ch, query.charAt(i + 1));
                i += 2;
            } else if (Character.isLowSurrogate(ch)) {
                return false;
            } else {
                cp = ch;
                i += 1;
            }
            if (Character.isISOControl(cp)) {
                return false;
            }
            if (!Character.isWhitespace(cp)) {
                hasNonSpace = true;
            }
        }
        return hasNonSpace;
    }

    static Request validateRequest(
        String operation,
        boolean hasQuery,
        String query,
        boolean hasBounds,
        Bounds bounds,
        boolean hasLatitude,
        double latitude,
        boolean hasLongitude,
        double longitude,
        int maxResults,
        int timeoutMillis
    ) {
        if (timeoutMillis < 0 || timeoutMillis > MAX_TIMEOUT_MILLIS) {
            throw new IllegalArgumentException(MSG_INVALID_REQUEST);
        }
        int effectiveTimeout = timeoutMillis == 0 ? DEFAULT_TIMEOUT_MILLIS : timeoutMillis;
        if (OP_FORWARD.equals(operation)) {
            if (hasLatitude || hasLongitude) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            if (!hasQuery || !validQuery(query)) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            if (hasBounds && !validBounds(bounds)) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            if (maxResults < 0 || maxResults > MAX_RESULTS) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            int effectiveMax = maxResults == 0 ? DEFAULT_FORWARD_RESULTS : maxResults;
            return new Request(OP_FORWARD, query.trim(), hasBounds ? bounds : null, null, null, effectiveMax, effectiveTimeout);
        }
        if (OP_REVERSE.equals(operation)) {
            if (hasQuery || hasBounds) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            if (!hasLatitude || !hasLongitude || !validCoordinates(latitude, longitude)) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            if (maxResults < 0 || maxResults > MAX_REVERSE_RESULTS) {
                throw new IllegalArgumentException(MSG_INVALID_REQUEST);
            }
            int effectiveMax = maxResults == 0 ? DEFAULT_REVERSE_RESULTS : maxResults;
            return new Request(OP_REVERSE, null, null, latitude, longitude, effectiveMax, effectiveTimeout);
        }
        throw new IllegalArgumentException(MSG_INVALID_REQUEST);
    }

    static String sanitizeField(String raw, int maxBytes) {
        if (raw == null || raw.isEmpty() || maxBytes <= 0) {
            return "";
        }
        StringBuilder cleaned = new StringBuilder(raw.length());
        boolean pendingSpace = false;
        for (int i = 0; i < raw.length(); ) {
            char ch = raw.charAt(i);
            int cp;
            if (Character.isHighSurrogate(ch)) {
                if (i + 1 < raw.length() && Character.isLowSurrogate(raw.charAt(i + 1))) {
                    cp = Character.toCodePoint(ch, raw.charAt(i + 1));
                    i += 2;
                } else {
                    i += 1;
                    continue;
                }
            } else if (Character.isLowSurrogate(ch)) {
                i += 1;
                continue;
            } else {
                cp = ch;
                i += 1;
            }
            // isSpaceChar adds the no-break spaces (U+00A0, U+2007, U+202F) that
            // isWhitespace excludes. Go's strings.TrimSpace removes them, so a
            // field made only of them would fail Go result validation.
            if (cp == '\t' || cp == '\n' || cp == '\r' || cp == '\f' || cp == 0x0B
                || Character.isWhitespace(cp) || Character.isSpaceChar(cp)) {
                if (cleaned.length() > 0) {
                    pendingSpace = true;
                }
                continue;
            }
            if (Character.isISOControl(cp)) {
                continue;
            }
            if (pendingSpace) {
                cleaned.append(' ');
                pendingSpace = false;
            }
            cleaned.appendCodePoint(cp);
        }
        if (cleaned.length() == 0) {
            return "";
        }
        StringBuilder bounded = new StringBuilder(Math.min(cleaned.length(), maxBytes));
        int bytes = 0;
        for (int i = 0; i < cleaned.length(); ) {
            int cp = cleaned.codePointAt(i);
            int width = utf8Bytes(cp);
            if (bytes + width > maxBytes) {
                break;
            }
            bounded.appendCodePoint(cp);
            bytes += width;
            i += Character.charCount(cp);
        }
        int end = bounded.length();
        while (end > 0 && bounded.charAt(end - 1) == ' ') {
            end--;
        }
        return end == 0 ? "" : bounded.substring(0, end);
    }

    private static int utf8Bytes(int codePoint) {
        if (codePoint <= 0x7F) return 1;
        if (codePoint <= 0x7FF) return 2;
        if (codePoint <= 0xFFFF) return 3;
        return 4;
    }

    static String normalizeCountryCode(String raw) {
        if (raw == null) {
            return "";
        }
        String trimmed = raw.trim().toUpperCase(Locale.ROOT);
        if (trimmed.length() != 2) {
            return "";
        }
        char first = trimmed.charAt(0);
        char second = trimmed.charAt(1);
        if (first >= 'A' && first <= 'Z' && second >= 'A' && second <= 'Z') {
            return trimmed;
        }
        return "";
    }

    static List<Place> normalizePlaces(List<RawAddress> rawAddresses, int maxResults) {
        if (rawAddresses == null || rawAddresses.isEmpty() || maxResults <= 0) {
            return Collections.emptyList();
        }
        int limit = Math.min(maxResults, MAX_RESULTS);
        List<Place> places = new ArrayList<>(Math.min(rawAddresses.size(), limit));
        for (RawAddress raw : rawAddresses) {
            if (places.size() >= limit) {
                break;
            }
            if (raw == null || !raw.hasLatitude || !raw.hasLongitude || !validCoordinates(raw.latitude, raw.longitude)) {
                continue;
            }
            String street = buildStreet(raw.subThoroughfare, raw.thoroughfare);
            String city = sanitizeField(raw.locality, MAX_FIELD_BYTES);
            String region = sanitizeField(raw.adminArea, MAX_FIELD_BYTES);
            String postalCode = sanitizeField(raw.postalCode, MAX_FIELD_BYTES);
            String country = sanitizeField(raw.countryName, MAX_FIELD_BYTES);
            String countryCode = normalizeCountryCode(raw.countryCode);
            String label = buildLabel(raw, street, city, region, postalCode, country);
            places.add(new Place(raw.latitude, raw.longitude, label, street, city, region, postalCode, country, countryCode));
        }
        return Collections.unmodifiableList(places);
    }

    private static String buildStreet(String subThoroughfare, String thoroughfare) {
        String sub = sanitizeField(subThoroughfare, MAX_FIELD_BYTES);
        String road = sanitizeField(thoroughfare, MAX_FIELD_BYTES);
        if (sub.isEmpty()) return road;
        if (road.isEmpty()) return sub;
        if (road.equals(sub) || road.startsWith(sub + " ")) return road;
        return sanitizeField(sub + " " + road, MAX_FIELD_BYTES);
    }

    private static String buildLabel(RawAddress raw, String street, String city, String region, String postalCode, String country) {
        String line = sanitizeField(raw.addressLine, MAX_FIELD_BYTES);
        if (!line.isEmpty()) return line;
        String feature = sanitizeField(raw.featureName, MAX_FIELD_BYTES);
        if (!feature.isEmpty()) return feature;
        StringBuilder joined = new StringBuilder();
        for (String part : new String[]{street, city, region, postalCode, country}) {
            if (!part.isEmpty()) {
                if (joined.length() > 0) joined.append(", ");
                joined.append(part);
            }
        }
        String composite = sanitizeField(joined.toString(), MAX_FIELD_BYTES);
        if (!composite.isEmpty()) return composite;
        return String.format(Locale.ROOT, "%.5f, %.5f", raw.latitude, raw.longitude);
    }

    /**
     * Main-thread coordinator enforcing single active lookup, single settlement,
     * deadline timeout, late-callback suppression, and pause/owner-loss/dispose
     * cancellation.
     */
    static final class Controller {
        private static final class ActiveLookup {
            final long token;
            final Object owner;
            final Request request;
            final Consumer<Outcome> settle;
            Runnable timeoutTask;
            volatile boolean settled;

            ActiveLookup(long token, Object owner, Request request, Consumer<Outcome> settle) {
                this.token = token;
                this.owner = owner;
                this.request = request;
                this.settle = settle;
            }
        }

        private final Scheduler scheduler;
        private final Provider provider;
        private long generation;
        private ActiveLookup active;
        private boolean disposed;

        Controller(Scheduler scheduler, Provider provider) {
            this.scheduler = scheduler;
            this.provider = provider;
        }

        Map<String, String> capabilities() {
            return GeocodingPolicy.capabilities(provider.isPresent());
        }

        Map<String, List<String>> supportedOperations() {
            return GeocodingPolicy.supportedOperations(provider.isPresent());
        }

        boolean isActive() {
            return active != null;
        }

        void start(Request request, Object owner, Consumer<Outcome> settle) {
            if (settle == null) {
                return;
            }
            if (disposed) {
                settle.accept(Outcome.cancelled(MSG_CANCELLED));
                return;
            }
            if (request == null) {
                settle.accept(Outcome.failed(MSG_INVALID_REQUEST));
                return;
            }
            if (!provider.isPresent()) {
                settle.accept(Outcome.unsupported(MSG_UNAVAILABLE));
                return;
            }
            if (active != null) {
                settle.accept(Outcome.failed(MSG_BUSY));
                return;
            }
            long token = ++generation;
            ActiveLookup lookup = new ActiveLookup(token, owner, request, settle);
            lookup.timeoutTask = () -> onTimeout(token);
            active = lookup;
            scheduler.postDelayed(lookup.timeoutTask, request.timeoutMillis);
            try {
                provider.geocode(request, new Callback() {
                    @Override public boolean isActive() {
                        return !lookup.settled;
                    }

                    @Override public void onResults(List<RawAddress> addresses) {
                        scheduler.post(() -> onProviderResults(token, addresses));
                    }

                    @Override public void onError(String detail) {
                        scheduler.post(() -> onProviderError(token));
                    }
                });
            } catch (RuntimeException error) {
                settleActive(token, Outcome.failed(MSG_FAILED));
            }
        }

        void pause() {
            cancelActive();
        }

        void ownerLost(Object owner) {
            if (active == null) {
                return;
            }
            if (owner == null || active.owner == owner) {
                cancelActive();
            }
        }

        void dispose() {
            disposed = true;
            cancelActive();
        }

        private void cancelActive() {
            if (active == null) {
                return;
            }
            settleActive(active.token, Outcome.cancelled(MSG_CANCELLED));
        }

        private void onProviderResults(long token, List<RawAddress> addresses) {
            if (disposed || active == null || active.token != token || active.settled) {
                return;
            }
            List<Place> places = normalizePlaces(addresses, active.request.maxResults);
            settleActive(token, Outcome.completed(places));
        }

        private void onProviderError(long token) {
            if (disposed || active == null || active.token != token || active.settled) {
                return;
            }
            settleActive(token, Outcome.failed(MSG_FAILED));
        }

        private void onTimeout(long token) {
            if (disposed || active == null || active.token != token || active.settled) {
                return;
            }
            settleActive(token, Outcome.failed(MSG_TIMED_OUT));
        }

        private void settleActive(long token, Outcome outcome) {
            if (active == null || active.token != token || active.settled) {
                return;
            }
            ActiveLookup current = active;
            current.settled = true;
            active = null;
            if (current.timeoutTask != null) {
                scheduler.removeCallbacks(current.timeoutTask);
            }
            current.settle.accept(outcome);
        }
    }
}
