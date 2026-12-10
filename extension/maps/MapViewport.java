package dev.gofastr.maps;

import java.util.ArrayList;
import java.util.Arrays;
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

    interface Segment {
        void draw(float x0, float y0, float x1, float y1);
    }

    static final class Polyline {
        private final double[] x, y;

        Polyline(double[] x, double[] y) {
            this.x = x;
            this.y = y;
        }

        boolean sameAs(Polyline other) {
            return Arrays.equals(x, other.x) && Arrays.equals(y, other.y);
        }

        void drawSegments(double left, double top, double world, int width, int height, int padding, Segment draw) {
            for (int i = 1; i < x.length; i++) {
                double y0 = y[i - 1] * world - top;
                double y1 = y[i] * world - top;
                if (Math.max(y0, y1) < -padding || Math.min(y0, y1) > height + padding) continue;
                double x0 = x[i - 1] * world - left;
                // Take the shortest horizontal arc and draw the same wrapped copies as the tiles.
                double x1 = x0 + deltaX(x[i], x[i - 1]) * world;
                double first = Math.ceil((-padding - Math.max(x0, x1)) / world);
                double last = Math.floor((width + padding - Math.min(x0, x1)) / world);
                for (double copy = first; copy <= last; copy++) {
                    double shift = copy * world;
                    clipSegment(x0 + shift, y0, x1 + shift, y1, width, height, padding, draw);
                }
            }
        }

        private static void clipSegment(double x0, double y0, double x1, double y1,
                int width, int height, int padding, Segment draw) {
            // Clip in doubles before passing pixel coordinates to Canvas at high zoom.
            double start = 0, end = 1;
            double dx = x1 - x0, dy = y1 - y0;
            if (dx != 0) {
                double left = (-padding - x0) / dx, right = (width + padding - x0) / dx;
                start = Math.max(start, Math.min(left, right));
                end = Math.min(end, Math.max(left, right));
            }
            if (dy != 0) {
                double top = (-padding - y0) / dy, bottom = (height + padding - y0) / dy;
                start = Math.max(start, Math.min(top, bottom));
                end = Math.min(end, Math.max(top, bottom));
            }
            if (start <= end) {
                draw.draw((float)(x0 + dx * start), (float)(y0 + dy * start),
                        (float)(x0 + dx * end), (float)(y0 + dy * end));
            }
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
