package dev.gofastr.nativeui;

import java.util.ArrayList;
import java.util.List;

/**
 * Rules for a drop at a place among items, edge scrolling and the reading
 * place. They are plain arithmetic, shared by the finger path and the
 * TalkBack actions, and run on the JVM without Android.
 */
final class DragBoard {
    /** How close to an edge, in dp, a held drag starts to scroll. */
    static final float EDGE_ZONE_DP = 64f;
    /** The scroll speed at the edge itself, in dp per second. */
    static final float EDGE_SPEED_DP = 900f;
    /** How near the top, in dp, a reader is when earlier content loads. */
    static final float EARLIER_THRESHOLD_DP = 160f;

    private DragBoard() {}

    /** A place among the items of a positional drop target. */
    static final class Slot {
        /** The index the node takes among the other items. */
        final int index;
        /** The IDs of the items on either side; empty when there is none. */
        final String before;
        final String after;
        /** The node is an item of this target and is at this place already. */
        final boolean same;

        Slot(int index, String before, String after, boolean same) {
            this.index = index;
            this.before = before;
            this.after = after;
            this.same = same;
        }
    }

    /**
     * The index a point takes among item spans along one axis: before the
     * first item whose middle lies past it. reversed is a right-to-left row.
     */
    static int indexAt(float[] starts, float[] ends, float position, boolean reversed) {
        int count = Math.min(starts.length, ends.length);
        for (int i = 0; i < count; i++) {
            float middle = (starts[i] + ends[i]) * 0.5f;
            if (reversed ? position > middle : position < middle) return i;
        }
        return count;
    }

    /**
     * The slot at index among itemIds without dragId. A negative or too
     * large index is the end.
     */
    static Slot slot(List<String> itemIds, String dragId, int index) {
        List<String> others = new ArrayList<>();
        int own = -1;
        for (int i = 0; i < itemIds.size(); i++) {
            String id = itemIds.get(i);
            if (id != null && id.equals(dragId)) {
                own = i;
            } else {
                others.add(id == null ? "" : id);
            }
        }
        int at = index < 0 || index > others.size() ? others.size() : index;
        String before = at < others.size() ? others.get(at) : "";
        String after = at > 0 ? others.get(at - 1) : "";
        return new Slot(at, before, after, own == at);
    }

    /**
     * Scroll speed for a pointer dist inside an edge zone: zero outside it,
     * faster nearer the edge, full speed at and past the edge.
     */
    static float edgeSpeed(float dist, float zone, float maxSpeed) {
        if (!(zone > 0f) || dist >= zone) return 0f;
        float depth = 1f - Math.max(0f, dist) / zone;
        return Math.max(maxSpeed * depth * depth, maxSpeed / 15f);
    }

    /**
     * Signed scroll velocity along one axis for a pointer at position in an
     * area visible from lo to hi: negative toward lo, positive toward hi. A
     * pointer more than a zone outside the area does not drive it.
     */
    static float edgeVelocity(float position, float lo, float hi, float zoneLimit, float maxSpeed) {
        if (hi <= lo || position < lo - zoneLimit || position > hi + zoneLimit) return 0f;
        float zone = Math.min(zoneLimit, (hi - lo) / 3f);
        float back = edgeSpeed(position - lo, zone, maxSpeed);
        float forward = edgeSpeed(hi - position, zone, maxSpeed);
        return forward > back ? forward : -back;
    }

    /**
     * How far to scroll so an item at itemTop (relative to the visible top)
     * lands at the top or, for "center", in the middle of the viewport.
     */
    static int revealDelta(String position, int itemTop, int itemHeight, int viewportHeight) {
        if ("center".equals(position)) {
            return itemTop - (viewportHeight - itemHeight) / 2;
        }
        return itemTop;
    }

    /**
     * Which item anchors the reading place: the topmost one that starts
     * inside the viewport, and of several starting together the shortest,
     * since a container's own top does not move when rows are added inside
     * it. Without one, the lowest item that reaches into the viewport from
     * above. tops are relative to the viewport's top. -1 when none fits.
     */
    static int anchorIndex(int[] tops, int[] heights, int viewportHeight) {
        int best = -1;
        int fallback = -1;
        for (int i = 0; i < tops.length && i < heights.length; i++) {
            if (heights[i] <= 0 || tops[i] >= viewportHeight || tops[i] + heights[i] <= 0) continue;
            if (tops[i] >= -1) {
                if (best < 0 || tops[i] < tops[best] - 1 || (Math.abs(tops[i] - tops[best]) <= 1 && heights[i] < heights[best])) best = i;
            } else if (fallback < 0 || tops[i] > tops[fallback] || (tops[i] == tops[fallback] && heights[i] < heights[fallback])) {
                fallback = i;
            }
        }
        return best >= 0 ? best : fallback;
    }

    /** The identity of a ScrollTo request; a refresh with the same key moves nothing. */
    static String scrollKey(String id, String position, boolean highlight, String token) {
        if (id == null || id.isEmpty()) return "";
        return id + "\n" + (position == null ? "" : position) + "\n" + highlight + "\n" + (token == null ? "" : token);
    }
}
