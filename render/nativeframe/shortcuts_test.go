package nativeframe

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestShortcutActionUsesCurrentAvailableScreen(t *testing.T) {
	_, c, _ := started(t)
	notes := c.Frame(false).Panes[0]
	if got := c.ShortcutAction(notes, 'S', false); got != "share" {
		t.Fatalf("notes shortcut = %q", got)
	}
	c.OpenTab(2)
	rows := c.Frame(false).Panes[0]
	if got := c.ShortcutAction(notes, 'S', false); got != "" {
		t.Fatalf("shortcut from the previous screen invoked %q", got)
	}
	if got := c.ShortcutAction(rows, 'S', false); got != "count" {
		t.Fatalf("rows shortcut = %q", got)
	}
	c.at(rows.Level).screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityFiles}}
	if got := c.ShortcutAction(rows, 'S', false); got != "" {
		t.Fatalf("shortcut invoked blocked action %q", got)
	}
}
