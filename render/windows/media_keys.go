package windows

const (
	mediaFile = iota
	mediaImage
	mediaLabel
	mediaText
	mediaPDFButton
)

// previewEscape lets a read-only multiline preview dismiss its sheet even
// when the edit control wants the key. Other controls use dialog handling.
func previewEscape(ownedSheet bool, kind int, repeated bool) (handled, dismiss bool) {
	handled = ownedSheet && kind == mediaText
	return handled, handled && !repeated
}
