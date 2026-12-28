package files

import "time"

// Freeze makes the room believe its process was stopped for d, as a phone
// does to an app in the background.
func (r *Room) Freeze(d time.Duration) {
	r.do(func() { r.lastTick = r.lastTick.Add(-d) })
}

// SafeName is the name a received file gets.
func SafeName(name string) string { return safeName(name) }
