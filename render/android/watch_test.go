package android

import (
	"os"
	"strings"
	"testing"
)

// A watch sent while an open is pending names the instance that open replaces.
// Go refuses it, and the refusal's message used to stay on the screen.
func TestAndroidWatchWaitsForPendingOpen(t *testing.T) {
	raw, err := os.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(raw), "\r\n", "\n")
	_, watch, ok := strings.Cut(source, "private void watch(Frame f) {")
	if !ok {
		t.Fatal("watch is missing")
	}
	guard, _, ok := strings.Cut(watch, "return;")
	if !ok || !strings.Contains(guard, "navigationPending") {
		t.Fatal("watch must not start while an open is pending")
	}
	_, open, ok := strings.Cut(source, "private void open(String route")
	if !ok {
		t.Fatal("open is missing")
	}
	settled := strings.Index(open, "navigationPending=false;")
	failed := strings.Index(open, "watch(current); return;")
	shown := strings.Index(open, "show(f);")
	if settled < 0 || failed < settled || shown < settled {
		t.Fatal("open must clear navigationPending before it resumes the watch")
	}
}
