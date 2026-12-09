// Package companion holds the devices companion's screens: the phones,
// simulators and emulators this computer reaches, the apps installed on
// them, and the builds gofastr-native recorded. Each action runs only when
// the person asks for it. cmd/gofastr-devices shows the screens in the GPU
// window, and cmd/gofastr-devices/devicesnative binds them for the native
// desktop renderers.
package companion

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// Source is what the screens need from the platform tools.
// devicekit.Tools is the real one.
type Source interface {
	List(ctx context.Context) ([]devicekit.Device, []error)
	Apps(ctx context.Context, d devicekit.Device) ([]devicekit.App, error)
	Launch(ctx context.Context, d devicekit.Device, appID string) error
	Install(ctx context.Context, d devicekit.Device, path string) error
	Uninstall(ctx context.Context, d devicekit.Device, appID string) error
	Logs(ctx context.Context, d devicekit.Device, a devicekit.App) (string, error)
}

const (
	// actionTimeout bounds one launch, install, uninstall or log read.
	actionTimeout = 5 * time.Minute
	listTimeout   = time.Minute
)

type appList struct {
	apps   []devicekit.App
	err    error
	loaded time.Time
	// tried is when a watch last read the apps, whether or not the read
	// worked, so a failing read waits its turn like one that works.
	tried time.Time
}

// builtFor names the platform a build is for, in a reason it cannot
// install: "built for the iOS Simulator".
func builtFor(platform string) string {
	switch platform {
	case "ios-sim", "android-emu", "macos":
		return "built for the " + platformLabel(platform)
	case "ios-device", "android-device":
		return "built for an " + platformLabel(platform)
	case "":
		return "built for another platform"
	}
	return "built for " + platformLabel(platform)
}

// Compatible reports whether build r can be installed on d now, and if not,
// why.
func Compatible(r buildhistory.Record, d devicekit.Device, now time.Time) (bool, string) {
	path := r.Installable()
	switch {
	case d.Platform == devicekit.IOS && d.Kind == devicekit.Physical:
		if r.Platform != "ios-device" {
			return false, builtFor(r.Platform) + ", not an iPhone"
		}
		if s := r.Signing; s != nil {
			switch {
			case s.ProfileKind == "app-store":
				return false, "signed for the App Store, which installs only through TestFlight or the store"
			case !s.Expiry.IsZero() && now.After(s.Expiry):
				return false, "its provisioning profile expired on " + s.Expiry.Local().Format("2 Jan 2006")
			case !s.Covers(d.UDID):
				return false, "its provisioning profile does not list this iPhone"
			}
		}
	case d.Kind == devicekit.Simulator:
		if r.Platform != "ios-sim" {
			return false, builtFor(r.Platform) + ", not the simulator"
		}
	case d.Platform == devicekit.Android:
		if !strings.HasPrefix(r.Platform, "android") {
			return false, builtFor(r.Platform) + ", not Android"
		}
		if path == "" {
			return false, "an App Bundle, which installs only through Google Play"
		}
	default:
		return false, "no install for this device"
	}
	if path == "" {
		return false, "no installable app was recorded"
	}
	current, err := r.Current()
	switch {
	case errors.Is(err, os.ErrNotExist):
		return false, "the build is no longer at " + path
	case err != nil:
		return false, err.Error()
	case !current:
		return false, "a later build replaced it at " + path
	}
	return true, ""
}

func appName(a devicekit.App) string {
	if a.Name != "" {
		return a.Name
	}
	return a.ID
}

func buildLabel(r buildhistory.Record) string {
	name := r.Name
	if name == "" {
		name = r.ID
	}
	if r.Version != "" {
		name += " " + r.Version
	}
	if r.Build != 0 {
		name += fmt.Sprintf(" (%d)", r.Build)
	}
	return name
}

func buildKey(r buildhistory.Record) string {
	return r.Time.Format(time.RFC3339Nano) + " " + r.ID + " " + r.Platform
}

func oneLine(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 300 {
		s = s[:297] + "…"
	}
	return s
}

// matched counts a searched list: "3 of 90 builds" while a search hides
// some rows, "90 builds" otherwise.
func matched(shown, total int, query, noun string) string {
	if query == "" || shown == total {
		return count(total, noun)
	}
	return fmt.Sprintf("%d of %s", shown, count(total, noun))
}

// count writes n with a noun in the singular or plural.
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
