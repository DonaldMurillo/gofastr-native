package dev.gofastr.maps;

import java.util.ArrayList;
import java.util.Collection;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

public final class MapPresentationTest {
    private static final class Marker {
        MapPresentation.Pin pin;
        Runnable select;
    }

    private static final class ViewDouble implements MapPresentation.Surface {
        final Map<String, Marker> markers = new LinkedHashMap<>();
        MapViewport.Region region;
        MapPresentation.Pin selected;
        Runnable open, location;
        boolean active;
        int cameras, disposed;

        public void camera(MapViewport.Region region) { this.region = region; cameras++; }
        public void pin(MapPresentation.Pin pin, Runnable select) {
            Marker marker = markers.computeIfAbsent(pin.id, ignored -> new Marker());
            marker.pin = pin;
            marker.select = select;
        }
        public void removePin(String id) { markers.remove(id); }
        public void selection(MapPresentation.Pin pin, Runnable open) { selected = pin; this.open = open; }
        public void active(boolean active) { this.active = active; }
        public void locationButton(Runnable request) { location = request; }
        public void disposeSurface() { markers.clear(); open = null; disposed++; }
    }

    private static final class LocationDouble implements MapPresentation.Position {
        boolean enabled, granted, tracking;
        Runnable reply;
        int requests;

        public boolean allowedByBuild() { return enabled; }
        public boolean granted() { return granted; }
        public void request(Runnable done) { requests++; reply = done; }
        public void tracking(boolean track) { tracking = track; }

        void finish(boolean grant) {
            granted = grant;
            Runnable done = reply;
            reply = null;
            done.run();
        }
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static void pinsAndRegion() {
        ViewDouble view = new ViewDouble();
        MapPresentation map = new MapPresentation(view, new LocationDouble());
        List<String> events = new ArrayList<>();
        MapViewport.Region first = MapViewport.Region.degrees(37.78, -122.42, .08, .08);
        MapViewport.Region second = MapViewport.Region.degrees(38, -122, .2, .2);
        MapPresentation.Pin hall = new MapPresentation.Pin("hall", "City Hall", "", 37.778, -122.42, true);
        MapPresentation.Pin pier = new MapPresentation.Pin("pier", "Pier", "", 37.798, -122.409, false);
        map.update(first, List.of(hall, pier), false, key -> events.add("before:" + key));
        check(view.region == first && view.markers.size() == 2 && !view.active, "mount staged the snapshot");
        map.resume();
        Marker retained = view.markers.get("hall");
        retained.select.run();
        check(view.selected == hall && events.isEmpty(), "selection navigated instead of opening the callout");
        Runnable staleOpen = view.open;
        staleOpen.run();
        check(events.equals(List.of("before:pin.hall")), "current pin did not emit its opaque event");
        Runnable stalePin = view.markers.get("pier").select;

        MapPresentation.Pin moved = new MapPresentation.Pin("hall", "New City Hall", "Moved", 37.9, -122.1, true);
        MapPresentation.Pin park = new MapPresentation.Pin("park", "Park", "", 37.81, -122.21, false);
        map.update(second, List.of(park, moved), false, key -> events.add("after:" + key));
        check(view.region == second && view.cameras == 2, "updated region was ignored");
        check(view.markers.size() == 2 && !view.markers.containsKey("pier") &&
                view.markers.get("hall") == retained && retained.pin == moved, "keyed pin changes were lost");
        stalePin.run();
        staleOpen.run();
        check(view.selected == moved && events.size() == 1, "old snapshot callback survived an update");
        view.open.run();
        check(events.equals(List.of("before:pin.hall", "after:pin.hall")), "updated selection used the wrong emitter");
        view.markers.get("park").select.run();
        check(view.selected == park && view.open == null, "informational pin offered navigation");

        map.update(second, List.of(moved), false, events::add);
        check(view.selected == null && view.cameras == 2, "removed selection or retained camera was wrong");
        retained.select.run();
        Runnable beforePause = view.open;
        map.suspend();
        beforePause.run();
        map.resume();
        beforePause.run();
        check(events.size() == 2, "previous activation survived a suspend/resume");
        Runnable beforeDispose = view.open;
        map.dispose();
        map.dispose();
        beforeDispose.run();
        check(view.disposed == 1 && view.markers.isEmpty() && !view.active && events.size() == 2, "view or callback survived disposal");
    }

    private static void location() {
        ViewDouble view = new ViewDouble();
        LocationDouble location = new LocationDouble();
        MapPresentation map = new MapPresentation(view, location);
        MapViewport.Region region = MapViewport.Region.degrees(0, 0, 1, 1);
        map.update(region, List.of(), true, key -> {});
        map.resume();
        check(view.location == null && location.requests == 0 && !location.tracking, "build without location exposed permission");
        location.enabled = true;
        map.update(region, List.of(), false, key -> {});
        check(view.location == null, "screen without location exposed permission");

        map.update(region, List.of(), true, key -> {});
        check(view.location != null && location.requests == 0, "map prompted without a user action");
        Runnable request = view.location;
        request.run();
        request.run();
        check(location.requests == 1 && view.location == null, "location requested twice");
        location.finish(false);
        check(!location.tracking && view.active && view.location != null, "denial interrupted the map or started tracking");
        view.location.run();
        map.suspend();
        location.finish(true);
        check(!location.tracking, "background permission reply started tracking");
        map.resume();
        check(location.tracking && location.requests == 2, "resume ignored existing grant or prompted again");
        map.update(region, List.of(), false, key -> {});
        check(!location.tracking, "location opt-out kept tracking");

        location.granted = false;
        map.update(region, List.of(), true, key -> {});
        Runnable staleRequest = view.location;
        map.suspend();
        staleRequest.run();
        check(location.requests == 2, "a suspended map requested location");
        map.resume();
        view.location.run();
        map.dispose();
        location.finish(true);
        check(!location.tracking && view.location == null && view.disposed == 1, "permission reply restarted a disposed view");
        map.resume();
        check(!location.tracking && !view.active && view.location == null, "resume restarted a disposed view");
    }

    private static void projection() {
        Collection<MapPresentation.Pin> pins = List.of(
                new MapPresentation.Pin("east", "", "", 10, 179.8, false),
                new MapPresentation.Pin("west", "", "", 10, -179.9, false));
        MapViewport.Region fit = MapViewport.enclose(pins);
        check(fit.spanX < .001 && Math.abs(MapViewport.deltaX(0, fit.x)) < .001, "dateline fit crossed the whole world");
        check(MapViewport.northing(90) >= 0 && MapViewport.northing(-90) <= 1, "poles exceeded the Mercator projection");
        int zoom = MapViewport.fit(fit, 400, 360, 32, 256, 20);
        check(zoom > 5 && zoom <= 20, "pin fit used implausible zoom");

        MapViewport.Region neighborhood = MapViewport.Region.degrees(37.78, -122.42, .08, .08);
        check(MapViewport.fit(neighborhood, 400, 360, 32, 256, 20) == 12,
                "small map region did not retain its fractional spans");
        MapViewport.Region single = MapViewport.enclose(List.of(pins.iterator().next()));
        check(MapViewport.fit(single, 400, 360, 32, 256, 20) == 16,
                "single pin did not fit its minimum span");
        check(MapViewport.fit(single, 400, 360, 32, 256, 10) == 10,
                "pin fit exceeded the provider's maximum zoom");
        MapViewport.Region wide = MapViewport.Region.degrees(0, 0, 120, 180);
        check(MapViewport.fit(wide, 100, 100, 32, 256, 20) == 0,
                "viewport smaller than a tile used negative zoom");
        MapViewport.Region pole = MapViewport.Region.degrees(90, 0, .08, .08);
        check(MapViewport.fit(pole, 400, 360, 32, 256, 20) == 12,
                "a zero vertical span should leave the horizontal fit in control");
    }

    public static void main(String[] args) {
        pinsAndRegion();
        location();
        projection();
        System.out.println("Map pin events, screen updates, location grants and denial, and teardown passed");
    }
}
