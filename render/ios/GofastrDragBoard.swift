import Foundation

/// Rules for a drop at a place among items, edge scrolling and the reading
/// place. They are plain arithmetic, shared by the finger path and the
/// VoiceOver actions, and need only Foundation.
enum MobileDragBoard {
    /// How close to an edge, in points, a held drag starts to scroll.
    static let edgeZone: Double = 64
    /// The scroll speed at the edge itself, in points per second.
    static let edgeSpeed: Double = 900
    /// How near the top, in points, a reader is when earlier content loads.
    static let earlierThreshold: Double = 160

    /// A place among the items of a positional drop target.
    struct Slot: Equatable {
        /// The index the node takes among the other items.
        let index: Int
        /// The IDs of the items on either side; empty when there is none.
        let before: String
        let after: String
        /// The node is an item of this target and is at this place already.
        let same: Bool
    }

    /// The index a point takes among item spans along one axis: before the
    /// first item whose middle lies past it. `reversed` is a right-to-left row.
    static func index(starts: [Double], ends: [Double], position: Double, reversed: Bool) -> Int {
        let count = min(starts.count, ends.count)
        for i in 0..<count {
            let middle = (starts[i] + ends[i]) / 2
            if reversed ? position > middle : position < middle { return i }
        }
        return count
    }

    /// The slot at `index` among `itemIDs` without `dragID`. A nil, negative
    /// or too large index is the end.
    static func slot(itemIDs: [String], dragID: String, index: Int?) -> Slot {
        var others: [String] = []
        var own = -1
        for (i, id) in itemIDs.enumerated() {
            if id == dragID {
                own = i
            } else {
                others.append(id)
            }
        }
        var at = others.count
        if let index, index >= 0, index <= others.count { at = index }
        let before = at < others.count ? others[at] : ""
        let after = at > 0 ? others[at - 1] : ""
        return Slot(index: at, before: before, after: after, same: own == at)
    }

    /// Scroll speed for a pointer `distance` inside an edge zone: zero
    /// outside it, faster nearer the edge, full speed at and past the edge.
    static func edgeSpeed(distance: Double, zone: Double, maxSpeed: Double) -> Double {
        guard zone > 0, distance < zone else { return 0 }
        let depth = 1 - max(0, distance) / zone
        return max(maxSpeed * depth * depth, maxSpeed / 15)
    }

    /// Signed scroll velocity along one axis for a pointer at `position` in
    /// an area visible from `low` to `high`: negative toward `low`, positive
    /// toward `high`. A pointer more than a zone outside the area does not
    /// drive it.
    static func edgeVelocity(position: Double, low: Double, high: Double, zoneLimit: Double, maxSpeed: Double) -> Double {
        guard high > low, position >= low - zoneLimit, position <= high + zoneLimit else { return 0 }
        let zone = min(zoneLimit, (high - low) / 3)
        let back = edgeSpeed(distance: position - low, zone: zone, maxSpeed: maxSpeed)
        let forward = edgeSpeed(distance: high - position, zone: zone, maxSpeed: maxSpeed)
        return forward > back ? forward : -back
    }

    /// How far to scroll so an item at `itemTop` (relative to the visible
    /// top) lands at the top or, for "center", in the middle of the viewport.
    static func revealDelta(position: String?, itemTop: Double, itemHeight: Double, viewportHeight: Double) -> Double {
        if position == "center" {
            return itemTop - (viewportHeight - itemHeight) / 2
        }
        return itemTop
    }

    /// Which item anchors the reading place: the topmost one that starts
    /// inside the viewport, and of several starting together the shortest,
    /// since a container's own top does not move when rows are added inside
    /// it. Without one, the lowest item that reaches into the viewport from
    /// above. `tops` are relative to the viewport's top.
    static func anchorIndex(tops: [Double], heights: [Double], viewportHeight: Double) -> Int? {
        var best: Int?
        var fallback: Int?
        for i in 0..<min(tops.count, heights.count) {
            if heights[i] <= 0 || tops[i] >= viewportHeight || tops[i] + heights[i] <= 0 { continue }
            if tops[i] >= -1 {
                if let current = best {
                    if tops[i] < tops[current] - 1 || (abs(tops[i] - tops[current]) <= 1 && heights[i] < heights[current]) { best = i }
                } else {
                    best = i
                }
            } else if let current = fallback {
                if tops[i] > tops[current] || (tops[i] == tops[current] && heights[i] < heights[current]) { fallback = i }
            } else {
                fallback = i
            }
        }
        return best ?? fallback
    }

    /// The items that kept their order between two lists of IDs: the longest
    /// run of surviving items whose places still rise. Added and removed items
    /// do not count, and an item that moved elsewhere is not among them.
    static func keptInOrder(before: [String], after: [String]) -> Set<String> {
        let places = Dictionary(after.enumerated().map { ($0.element, $0.offset) }, uniquingKeysWith: { first, _ in first })
        var seen = Set<String>()
        let items = before.filter { places[$0] != nil && seen.insert($0).inserted }
        var ends: [Int] = []
        var previous = [Int](repeating: -1, count: items.count)
        for i in items.indices {
            let place = places[items[i]]!
            var low = 0
            var high = ends.count
            while low < high {
                let middle = (low + high) / 2
                if places[items[ends[middle]]]! < place { low = middle + 1 } else { high = middle }
            }
            if low > 0 { previous[i] = ends[low - 1] }
            if low == ends.count { ends.append(i) } else { ends[low] = i }
        }
        var kept = Set<String>()
        var at = ends.last ?? -1
        while at >= 0 {
            kept.insert(items[at])
            at = previous[at]
        }
        return kept
    }

    /// The identity of a ScrollTo request; a refresh with the same key moves nothing.
    static func scrollKey(id: String?, position: String?, highlight: Bool?, token: String?) -> String {
        guard let id, !id.isEmpty else { return "" }
        return "\(id)\n\(position ?? "")\n\(highlight == true)\n\(token ?? "")"
    }
}
