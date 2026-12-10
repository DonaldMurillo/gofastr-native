package dev.gofastr.maps;

import java.util.ArrayList;
import java.util.Collection;
import java.util.Collections;
import java.util.List;

/** Normalized Web Mercator geometry used by the XYZ renderer. */
final class MapViewport {
    private static final double MAX_LATITUDE = 85.0511287798066;
    private static final double MIN_SPAN = 0.005;

    static final class Region {
        final double x, y, spanX, spanY;

        Region(double x, double y, double spanX, double spanY) {
            this.x = x;
            this.y = y;
            this.spanX = spanX;
            this.spanY = spanY;
        }

        static Region degrees(double lat, double lon, double latDelta, double lonDelta) {
            double y = northing(lat);
            double north = northing(lat + latDelta / 2);
            double south = northing(lat - latDelta / 2);
            double span = 2 * Math.max(y - north, south - y);
            return new Region(easting(lon), y, lonDelta / 360, Math.min(1, span));
        }

        boolean sameAs(Region other) {
            return other != null && x == other.x && y == other.y && spanX == other.spanX && spanY == other.spanY;
        }
    }

    static Region enclose(Collection<MapPresentation.Pin> pins) {
        List<Double> longitudes = new ArrayList<>();
        double north = 1, south = 0;
        for (MapPresentation.Pin pin : pins) {
            longitudes.add(wrap(easting(pin.longitude)));
            double y = northing(pin.latitude);
            north = Math.min(north, y);
            south = Math.max(south, y);
        }
        Collections.sort(longitudes);
        double gap = -1, west = longitudes.get(0);
        for (int i = 0; i < longitudes.size(); i++) {
            double left = longitudes.get(i);
            double right = i + 1 < longitudes.size() ? longitudes.get(i + 1) : longitudes.get(0) + 1;
            if (right - left > gap) {
                gap = right - left;
                west = right;
            }
        }
        double span = 1 - gap;
        return new Region(wrap(west + span / 2), (north + south) / 2,
                Math.max(span, MIN_SPAN / 360), Math.max(south - north, MIN_SPAN / 360));
    }

    static int fit(Region region, int width, int height, int margin, int tilePixels, int maxZoom) {
        // A collapsed axis does not constrain the fit.
        double across = region.spanX == 0 ? Double.POSITIVE_INFINITY
                : Math.max(1, width - 2 * margin) / (region.spanX * tilePixels);
        double down = region.spanY == 0 ? Double.POSITIVE_INFINITY
                : Math.max(1, height - 2 * margin) / (region.spanY * tilePixels);
        return Math.max(0, Math.min(maxZoom, (int)Math.floor(Math.log(Math.min(across, down)) / Math.log(2))));
    }

    static double easting(double longitude) { return (longitude + 180) / 360; }

    static double northing(double latitude) {
        double sin = Math.sin(Math.toRadians(Math.max(-MAX_LATITUDE, Math.min(MAX_LATITUDE, latitude))));
        return clamp(0.5 - Math.log((1 + sin) / (1 - sin)) / (4 * Math.PI));
    }

    static double wrap(double value) { return value - Math.floor(value); }
    static double clamp(double value) { return Math.min(1, Math.max(0, value)); }
    static double deltaX(double point, double center) { return wrap(point - center + 0.5) - 0.5; }
}
