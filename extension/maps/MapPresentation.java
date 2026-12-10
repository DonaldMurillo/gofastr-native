package dev.gofastr.maps;

import java.lang.ref.WeakReference;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.function.Consumer;

/** Reconciles a validated Go snapshot with a retained map view. Main thread only. */
final class MapPresentation {
    static final class Pin {
        final String id, title, subtitle;
        final double latitude, longitude;
        final boolean opensDetail;

        Pin(String id, String title, String subtitle, double latitude, double longitude, boolean opensDetail) {
            this.id = id;
            this.title = title;
            this.subtitle = subtitle;
            this.latitude = latitude;
            this.longitude = longitude;
            this.opensDetail = opensDetail;
        }
    }

    static final class Route {
        final String id;
        final MapViewport.Polyline line;

        Route(String id, MapViewport.Polyline line) {
            this.id = id;
            this.line = line;
        }

        boolean sameAs(Route other) {
            return other != null && id.equals(other.id) && line.sameAs(other.line);
        }
    }

    interface Surface {
        void camera(MapViewport.Region region);
        void pin(Pin pin, Runnable select);
        void removePin(String id);
        void route(Route route);
        void selection(Pin pin, Runnable open);
        void active(boolean active);
        void locationButton(Runnable request);
        void disposeSurface();
    }

    interface Position {
        boolean allowedByBuild();
        boolean granted();
        void request(Runnable done);
        void tracking(boolean track);
    }

    private final Surface surface;
    private final Position position;
    private Map<String, Pin> pins = new LinkedHashMap<>();
    private MapViewport.Region camera;
    private Route route;
    private String selected;
    private Consumer<String> emit;
    private long pinGeneration, selectionGeneration, locationGeneration;
    private boolean active, disposed, wantsLocation, requesting;

    MapPresentation(Surface surface, Position position) {
        this.surface = surface;
        this.position = position;
    }

    void update(MapViewport.Region region, Collection<Pin> incoming, Route nextRoute, boolean location, Consumer<String> emit) {
        if (disposed) return;
        Map<String, Pin> next = new LinkedHashMap<>();
        for (Pin pin : incoming) next.put(pin.id, pin);
        for (String id : pins.keySet()) {
            if (!next.containsKey(id)) surface.removePin(id);
        }
        pins = next;
        if (!pins.containsKey(selected)) selected = null;
        this.emit = emit;
        wantsLocation = location;

        MapViewport.Region nextCamera = region == null ? MapViewport.enclose(incoming) : region;
        if (!nextCamera.sameAs(camera)) {
            camera = nextCamera;
            surface.camera(camera);
        }
        if (route == null ? nextRoute != null : !route.sameAs(nextRoute)) {
            route = nextRoute;
            surface.route(route);
        }
        bindPins();
        syncLocation();
    }

    private void bindPins() {
        long generation = ++pinGeneration;
        for (Pin pin : pins.values()) {
            surface.pin(pin, () -> {
                if (!active || generation != pinGeneration) return;
                selected = pin.id;
                bindSelection();
            });
        }
        bindSelection();
    }

    private void bindSelection() {
        long generation = ++selectionGeneration;
        Pin pin = pins.get(selected);
        Runnable open = active && pin != null && pin.opensDetail ? () -> {
            if (active && generation == selectionGeneration) emit.accept("pin." + pin.id);
        } : null;
        surface.selection(pin, open);
    }

    void resume() {
        if (disposed || active) return;
        active = true;
        surface.active(true);
        bindPins();
        syncLocation();
    }

    void suspend() {
        if (!active) return;
        active = false;
        ++pinGeneration;
        ++selectionGeneration;
        surface.active(false);
        syncLocation();
    }

    void dispose() {
        if (disposed) return;
        suspend();
        disposed = true;
        emit = null;
        pins.clear();
        route = null;
        surface.disposeSurface();
    }

    private void syncLocation() {
        long generation = ++locationGeneration;
        boolean enabled = active && wantsLocation && position.allowedByBuild();
        boolean granted = enabled && position.granted();
        position.tracking(granted);
        surface.locationButton(enabled && !granted && !requesting ? () -> {
            if (generation == locationGeneration) requestLocation();
        } : null);
    }

    private void requestLocation() {
        if (!active || !wantsLocation || !position.allowedByBuild() || requesting) return;
        requesting = true;
        syncLocation();
        // The activity may be recreated during the system prompt.
        WeakReference<MapPresentation> reference = new WeakReference<>(this);
        position.request(() -> {
            MapPresentation current = reference.get();
            if (current != null && !current.disposed) {
                current.requesting = false;
                current.syncLocation();
            }
        });
    }
}
