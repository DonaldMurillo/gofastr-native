package companion

import (
	"fmt"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// Labels and details the screens show for devices and builds.

func deviceDetail(d devicekit.Device) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\r\n%s, %s\r\n\r\n", d.Name, kindLabel(d), osLabel(d))
	fmt.Fprintf(&b, "State: %s\r\n", stateLabel(d))
	if d.Model != "" {
		fmt.Fprintf(&b, "Model: %s\r\n", d.Model)
	}
	fmt.Fprintf(&b, "ID: %s\r\n", d.ID)
	if d.UDID != "" && d.UDID != d.ID {
		fmt.Fprintf(&b, "UDID: %s\r\n", d.UDID)
	}
	if d.Platform == devicekit.IOS && d.Kind == devicekit.Physical {
		fmt.Fprintf(&b, "Paired: %s · Developer Mode: %s · Developer services mounted: %s\r\n",
			yesNo(d.Paired), dash(d.DeveloperMode), yesNo(d.DDI))
	}
	return b.String()
}

func buildDetail(r buildhistory.Record, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\r\n%s\r\n", buildLabel(r), r.ID)
	fmt.Fprintf(&b, "Built %s by gofastr-native %s for %s, %s profile\r\n", r.Time.Local().Format("Mon 2 Jan 2006 15:04"), r.Command, platformLabel(r.Platform), dash(r.Profile))
	if r.Device != "" {
		fmt.Fprintf(&b, "Device: %s\r\n", r.Device)
	}
	fmt.Fprintf(&b, "\r\n%s\r\n", r.Artifact)
	if r.App != "" && r.App != r.Artifact {
		fmt.Fprintf(&b, "%s\r\n", r.App)
	}
	if r.SHA256 != "" {
		fmt.Fprintf(&b, "SHA-256 %s, %s\r\n", r.SHA256, size(r.Bytes))
	}
	if s := r.Signing; s != nil {
		fmt.Fprintf(&b, "\r\nSigned with %s (%s), team %s\r\n", dash(s.ProfileName), dash(s.ProfileKind), dash(s.Team))
		if !s.Expiry.IsZero() {
			word := "expires"
			if now.After(s.Expiry) {
				word = "expired"
			}
			fmt.Fprintf(&b, "Profile %s %s\r\n", word, s.Expiry.Local().Format("2 Jan 2006"))
		}
		if len(s.Devices) > 0 {
			fmt.Fprintf(&b, "Profile lists %s\r\n", count(len(s.Devices), "device"))
		}
	}
	return b.String()
}

func kindLabel(d devicekit.Device) string {
	switch {
	case d.Kind == devicekit.Simulator:
		return "Simulator"
	case d.Kind == devicekit.Emulator:
		return "Emulator"
	}
	kind := dash(d.Type)
	if d.Platform == devicekit.Android {
		kind = "Android phone"
	}
	switch d.Transport {
	case devicekit.USB:
		kind += " · USB"
	case devicekit.Network:
		kind += " · Wi-Fi"
	}
	return kind
}

func osLabel(d devicekit.Device) string {
	name := "iOS"
	if d.Platform == devicekit.Android {
		name = "Android"
	}
	if d.OSVersion == "" {
		return name
	}
	return name + " " + d.OSVersion
}

// stateLabel says whether apps can be installed now, and if not, what the
// person can do.
func stateLabel(d devicekit.Device) string {
	switch {
	case d.Platform == devicekit.IOS && d.Kind == devicekit.Physical:
		switch {
		case !d.Paired:
			return "Not paired: trust this Mac on the phone"
		case d.DeveloperMode != "enabled":
			return "Developer Mode off"
		case d.Transport == "":
			return "Not reachable"
		}
		return "Ready"
	case d.Kind == devicekit.Simulator:
		switch {
		case !d.Available:
			return "Runtime not installed"
		case d.State == "Booted":
			// Started, it takes installs like a ready phone does.
			return "Ready"
		case d.State == "Shutdown":
			return "Shut down"
		}
		return dash(d.State)
	}
	switch {
	case d.State == "device":
		return "Ready"
	case d.State == "unauthorized":
		return "Allow USB debugging on the phone"
	case d.State == "offline":
		return "Offline"
	}
	return dash(d.State)
}

func platformLabel(p string) string {
	switch p {
	case "ios-sim":
		return "iOS Simulator"
	case "ios-device":
		return "iPhone"
	case "android-emu":
		return "Android Emulator"
	case "android-device":
		return "Android phone"
	case "macos":
		return "Mac"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	}
	return dash(p)
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func dash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func nameOr(name, id string) string {
	if name != "" {
		return name
	}
	return id
}
