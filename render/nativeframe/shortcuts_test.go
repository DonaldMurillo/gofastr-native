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
	// A read-only refresh advances the session serial and preserves the displayed key.
	c.serial++
	c.at(rows.Level).serial = c.serial
	if got := c.ShortcutAction(rows, 'S', false); got != "count" {
		t.Fatalf("shortcut on the refreshed pane = %q", got)
	}
	c.at(rows.Level).screen.Requires = []nativeui.Requirement{{Capability: nativeui.CapabilityFiles}}
	if got := c.ShortcutAction(rows, 'S', false); got != "" {
		t.Fatalf("shortcut invoked blocked action %q", got)
	}
}

func TestShortcutActionRequiresTheActivePane(t *testing.T) {
	for _, name := range []string{"asking", "behind sheet", "busy", "closed"} {
		t.Run(name, func(t *testing.T) {
			_, c, _ := started(t)
			c.OpenTab(2)
			pane := c.Frame(false).Panes[0]
			if c.ShortcutAction(pane, 'S', false) != "count" || c.ShortcutAction(pane, 'S', true) != "sheet" {
				t.Fatal("plain and shifted chords must resolve to different actions")
			}
			switch name {
			case "asking":
				c.asking = true
			case "behind sheet":
				c.Action(pane.Level, "sheet")
				sheet := c.Frame(false).Sheet
				if sheet == nil || c.ShortcutAction(sheet.Pane, 'S', false) != "done" {
					t.Fatal("the active sheet should own its shortcut")
				}
			case "busy":
				c.busy = true
			case "closed":
				c.at(pane.Level).closed = true
			}
			if got := c.ShortcutAction(pane, 'S', false); got != "" {
				t.Fatalf("blocked shortcut resolved to %q", got)
			}
		})
	}
}
