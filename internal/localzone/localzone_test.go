package localzone

import (
	"archive/zip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

//gofastr:test-reads nativeui/

func TestResolvePrefersTheMostPreciseZone(t *testing.T) {
	summer := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	winter := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	rules := zoneRules(t, "America/New_York")
	for _, test := range []struct {
		label, name    string
		rules          []byte
		offset         int
		summer, winter string
	}{
		{"device rules under a name Go does not know", "Device/Zone", rules, -18000, "08:00", "07:00"},
		{"unreadable rules", "America/New_York", []byte("not a zone"), 0, "08:00", "07:00"},
		{"name only", "America/New_York", nil, 0, "08:00", "07:00"},
		{"unknown name", "GMT+05:30", nil, 19800, "17:30", "17:30"},
		{"nothing known", "", nil, 0, "12:00", "12:00"},
	} {
		zone := resolve(test.name, test.rules, test.offset)
		if got := summer.In(zone).Format("15:04"); got != test.summer {
			t.Errorf("%s: summer noon UTC is %s, want %s", test.label, got, test.summer)
		}
		if got := winter.In(zone).Format("15:04"); got != test.winter {
			t.Errorf("%s: winter noon UTC is %s, want %s", test.label, got, test.winter)
		}
		if test.name != "" && zone.String() != test.name {
			t.Errorf("%s: zone is called %q, want %q", test.label, zone, test.name)
		}
	}
}

// Every app imports nativeui, so that import is what sets the zone.
func TestPhoneAppsSetTheirZone(t *testing.T) {
	for _, system := range []string{"ios", "android"} {
		list := exec.Command("go", "list", "-deps", "../../nativeui")
		list.Env = append(os.Environ(), "GOOS="+system, "GOARCH=arm64", "CGO_ENABLED=1")
		out, err := list.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", system, err, out)
		}
		if !strings.Contains(string(out), "gofastr-native/internal/localzone\n") {
			t.Errorf("nativeui does not set the time zone on %s", system)
		}
	}
}

func zoneRules(t *testing.T, name string) []byte {
	t.Helper()
	archive, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		t.Skip("NOT RUN: Go's zoneinfo.zip is missing")
	}
	defer archive.Close()
	file, err := archive.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
