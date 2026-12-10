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
        MapPresentation.Route route;
        Runnable open, location;
        boolean active;
        int cameras, routes, disposed;

        public void camera(MapViewport.Region region) { this.region = region; cameras++; }
        public void pin(MapPresentation.Pin pin, Runnable select) {
            Marker marker = markers.computeIfAbsent(pin.id, ignored -> new Marker());
            marker.pin = pin;
            marker.select = select;
        }
        public void removePin(String id) { markers.remove(id); }
        public void route(MapPresentation.Route route) { this.route = route; routes++; }
        public void selection(MapPresentation.Pin pin, Runnable open) { selected = pin; this.open = open; }
        public void active(boolean active) { this.active = active; }
        public void locationButton(Runnable request) { location = request; }
        public void disposeSurface() { markers.clear(); route = null; open = null; disposed++; }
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
        map.update(first, List.of(hall, pier), null, false, key -> events.add("before:" + key));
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
        map.update(second, List.of(park, moved), null, false, key -> events.add("after:" + key));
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

        map.update(second, List.of(moved), null, false, events::add);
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

    private static void routeUpdates() {
        ViewDouble view = new ViewDouble();
        MapPresentation map = new MapPresentation(view, new LocationDouble());
        List<String> events = new ArrayList<>();
        MapPresentation.Pin pin = new MapPresentation.Pin("trail", "Trailhead", "", 10, 179.8, true);
        List<MapPresentation.Pin> pins = List.of(pin);
        MapPresentation.Route original = new MapPresentation.Route("trail", line(10, 179.8, 10, -179.9));
        map.update(null, pins, original, false, events::add);
        map.resume();
        Marker marker = view.markers.get("trail");
        marker.select.run();
        check(view.route == original && view.routes == 1 && view.region.sameAs(MapViewport.enclose(pins)),
                "mount did not draw the route with the pin camera");

        MapPresentation.Route same = new MapPresentation.Route("trail", line(10, 179.8, 10, -179.9));
        map.update(null, pins, same, false, events::add);
        check(view.route == original && view.routes == 1, "unchanged route redrew");
        MapPresentation.Route edited = new MapPresentation.Route("trail", line(10, 179.8, 11, -179.9));
        map.update(null, pins, edited, false, events::add);
        check(view.route == edited && view.routes == 2, "latitude-only change was ignored");
        MapPresentation.Route rerouted = new MapPresentation.Route("trail", line(10, 179.8, 11, -178));
        map.update(null, pins, rerouted, false, events::add);
        check(view.route == rerouted && view.routes == 3, "longitude-only change was ignored");
        MapPresentation.Route replacement = new MapPresentation.Route("replacement", rerouted.line);
        map.update(null, pins, replacement, false, events::add);
        check(view.route == replacement && view.routes == 4, "route ID change was ignored");

        map.update(null, pins, null, false, events::add);
        check(view.route == null && view.routes == 5, "omitted route remained drawn");
        check(view.cameras == 1 && view.markers.get("trail") == marker && view.selected == pin,
                "route updates reset the camera or pin selection");
        view.open.run();
        check(events.equals(List.of("pin.trail")), "route interfered with the pin event");
        map.update(null, pins, original, false, events::add);
        map.dispose();
        check(view.route == null && view.disposed == 1, "route survived disposal");
    }

    private static void location() {
        ViewDouble view = new ViewDouble();
        LocationDouble location = new LocationDouble();
        MapPresentation map = new MapPresentation(view, location);
        MapViewport.Region region = MapViewport.Region.degrees(0, 0, 1, 1);
        map.update(region, List.of(), null, true, key -> {});
        map.resume();
        check(view.location == null && location.requests == 0 && !location.tracking, "build without location exposed permission");
        location.enabled = true;
        map.update(region, List.of(), null, false, key -> {});
        check(view.location == null, "screen without location exposed permission");

        map.update(region, List.of(), null, true, key -> {});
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
        map.update(region, List.of(), null, false, key -> {});
        check(!location.tracking, "location opt-out kept tracking");

        location.granted = false;
        map.update(region, List.of(), null, true, key -> {});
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

    private static MapViewport.Polyline line(double lat0, double lon0, double lat1, double lon1) {
        return new MapViewport.Polyline(
                new double[]{MapViewport.easting(lon0), MapViewport.easting(lon1)},
                new double[]{MapViewport.northing(lat0), MapViewport.northing(lat1)});
    }

    private static List<float[]> segments(MapViewport.Polyline line, double left, double top, double world, int width) {
        List<float[]> result = new ArrayList<>();
        line.drawSegments(left, top, world, width, 100, 4, (x0, y0, x1, y1) -> result.add(new float[]{x0, y0, x1, y1}));
        return result;
    }

    private static void segment(float[] actual, float... expected) {
        for (int i = 0; i < expected.length; i++) {
            check(Math.abs(actual[i] - expected[i]) < .001, "unexpected segment coordinate " + i + ": " + actual[i]);
        }
    }

    private static void routeProjection() {
        MapViewport.Polyline dateline = line(0, 179, 0, -179);
        List<float[]> atDateline = segments(dateline, 3500, 1750, 3600, 200);
        check(atDateline.size() == 1, "dateline route was split");
        segment(atDateline.get(0), 90, 50, 110, 50);
        List<float[]> reverse = segments(line(0, -179, 0, 179), -100, 1750, 3600, 200);
        check(reverse.size() == 1, "reverse dateline route was split");
        segment(reverse.get(0), 110, 50, 90, 50);
        check(segments(dateline, 1700, 1750, 3600, 200).isEmpty(), "dateline route crossed Greenwich");

        List<float[]> copies = segments(dateline, -12, 130, 360, 384);
        check(copies.size() == 2, "wide viewport lost a wrapped copy");
        segment(copies.get(0), 11, 50, 13, 50);
        segment(copies.get(1), 371, 50, 373, 50);

        List<float[]> polar = segments(line(90, -1, 86, 1), 1700, -10, 3600, 200);
        check(polar.size() == 1, "polar route was lost");
        segment(polar.get(0), 90, 10, 110, 10);

        double world = 256 * (double)(1 << 22);
        List<float[]> zoomed = segments(line(0, -45, 0, 45), world / 2 - 100, world / 2 - 50, world, 200);
        check(zoomed.size() == 1, "route with both endpoints offscreen was lost");
        segment(zoomed.get(0), -4, 50, 204, 50);
        List<float[]> vertical = segments(line(45, 0, -45, 0), world / 2 - 100, world / 2 - 50, world, 200);
        check(vertical.size() == 1, "vertical route with both endpoints offscreen was lost");
        segment(vertical.get(0), 100, -4, 100, 104);
    }

    public static void main(String[] args) {
        pinsAndRegion();
        routeUpdates();
        location();
        projection();
        routeProjection();
        System.out.println("Map pin events, route updates and projection, location grants and denial, and teardown passed");
    }
}
