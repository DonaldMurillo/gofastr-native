package windows

// printOwnerCurrent reports whether the print dialog may still open for the
// window or sheet that asked to print. owner and target were captured when
// the request started. current is the dialog owner now, and registered is
// the window now registered for owner.
func printOwnerCurrent[W comparable](owner, current uintptr, target, registered W, closing, targetClosing bool) bool {
	var none W
	return target != none && !closing && !targetClosing && current == owner && registered == target
}
