package windows

import "testing"

func TestPreviewEscape(t *testing.T) {
	for _, test := range []struct {
		name             string
		sheet            bool
		kind             int
		repeated         bool
		handled, dismiss bool
	}{
		{"preview in sheet", true, mediaText, false, true, true},
		{"held Escape in preview", true, mediaText, true, true, false},
		{"preview outside sheet", false, mediaText, false, false, false},
		{"card in sheet", true, mediaFile, false, false, false},
		{"image in sheet", true, mediaImage, false, false, false},
		{"ordinary control in sheet", true, -1, false, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			handled, dismiss := previewEscape(test.sheet, test.kind, test.repeated)
			if handled != test.handled || dismiss != test.dismiss {
				t.Fatalf("handled = %t, dismiss = %t, want %t, %t", handled, dismiss, test.handled, test.dismiss)
			}
		})
	}
}
