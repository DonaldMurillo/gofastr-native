package windows

import "testing"

func TestPrintOwnerCurrent(t *testing.T) {
	type owner struct{ name string }
	sheet, other := &owner{"sheet"}, &owner{"other"}
	for _, test := range []struct {
		name                   string
		current                uintptr
		target, registered     *owner
		closing, targetClosing bool
		want                   bool
	}{
		{name: "owner unchanged", current: 7, target: sheet, registered: sheet, want: true},
		{name: "no target window", current: 7},
		{name: "window closing", current: 7, target: sheet, registered: sheet, closing: true},
		{name: "target closing", current: 7, target: sheet, registered: sheet, targetClosing: true},
		{name: "another dialog owner", current: 8, target: sheet, registered: sheet},
		{name: "owner destroyed", current: 7, target: sheet},
		{name: "handle reused", current: 7, target: sheet, registered: other},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := printOwnerCurrent(7, test.current, test.target, test.registered, test.closing, test.targetClosing); got != test.want {
				t.Fatalf("printOwnerCurrent = %t, want %t", got, test.want)
			}
		})
	}
}
