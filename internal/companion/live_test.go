package companion

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// TestLiveActions drives the window model against real devices. It runs
// only with GOFASTR_LIVE_DEVICE set to a device ID and GOFASTR_LIVE_APP to
// an app ID with a build in the history: it uninstalls that app, installs
// its latest build, launches it and reads its log.
func TestLiveActions(t *testing.T) {
	id, appID := os.Getenv("GOFASTR_LIVE_DEVICE"), os.Getenv("GOFASTR_LIVE_APP")
	if id == "" || appID == "" {
		t.Skip("set GOFASTR_LIVE_DEVICE and GOFASTR_LIVE_APP to run against a real device")
	}
	history, err := buildhistory.DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	w := New(t.Context(), devicekit.Tools{}, history)
	w.Refresh()
	w.wait()
	w.selectDevice(id)
	w.wait()
	w.setTab(AppsTab)
	pick := func() bool {
		v := w.View()
		for row := 0; row < v.Table.Count; row++ {
			if v.Table.Cell(row, 1) == appID {
				v.Table.Select(row)
				return true
			}
		}
		return false
	}
	press := func(label string) string {
		t.Helper()
		b := button(t, w.View(), label)
		if b.Disabled {
			t.Fatalf("%s is disabled; detail:\n%s", label, w.View().Detail.Text)
		}
		b.Press()
		w.wait()
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.failed {
			t.Fatalf("%s: %s", label, w.message)
		}
		t.Logf("%s: %s", label, w.message)
		return w.message
	}
	if !pick() {
		t.Fatalf("%s is not installed on %s: %s", appID, id, w.View().Status)
	}
	t.Log(strings.ReplaceAll(w.View().Detail.Text, "\r\n", " | "))

	button(t, w.View(), "Uninstall…").Press()
	w.mu.Lock()
	pending := *w.confirm
	w.confirm = nil
	w.mu.Unlock()
	w.uninstall(pending.device, pending.app)
	w.wait()
	if pick() {
		t.Fatalf("still listed after uninstall: %s", w.View().Status)
	}
	t.Log("after uninstall: " + w.View().Status)

	// Install the latest build through the Builds tab, since the app is
	// gone from the Apps tab.
	w.setTab(BuildsTab)
	v := w.View()
	for row := 0; row < v.Table.Count; row++ {
		r := w.builds[row]
		if ok, _ := Compatible(r, w.selected(), time.Now()); ok && r.ID == appID {
			v.Table.Select(row)
			break
		}
	}
	press("Install on " + w.selected().Name)
	w.setTab(AppsTab)
	if !pick() {
		t.Fatalf("not listed after install: %s", w.View().Status)
	}
	press("Launch")
	if d := w.selected(); !(d.Platform == devicekit.IOS && d.Kind == devicekit.Physical) {
		time.Sleep(3 * time.Second)
		press("Log")
		v := w.View()
		t.Logf("log tab: %s, %d lines", v.Status, v.Table.Count)
	}
}

func (w *Window) selected() devicekit.Device {
	w.mu.Lock()
	defer w.mu.Unlock()
	d, _ := w.findDevice(w.device)
	return d
}
