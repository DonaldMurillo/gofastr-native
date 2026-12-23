// Package localzone sets time.Local to the device's time zone on iOS and
// Android. Go leaves it at UTC there. Importing the package is enough. It runs
// once, before main or any bound function, because a later write to time.Local
// would race with code that formats times.
package localzone

import "time"

// resolve picks the most precise zone the device could describe. Zone rules
// come first, then Go's own copy of the named zone, then the current offset,
// which is an hour off for dates on the other side of a clock change.
func resolve(name string, rules []byte, offset int) *time.Location {
	if name != "" && len(rules) > 0 {
		if zone, err := time.LoadLocationFromTZData(name, rules); err == nil {
			return zone
		}
	}
	if name != "" {
		if zone, err := time.LoadLocation(name); err == nil {
			return zone
		}
	}
	return time.FixedZone(name, offset)
}
