package devicekit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// maxReport bounds a devicectl or simctl report read into memory.
const maxReport = 8 << 20

// coreDevice is one entry of `devicectl list devices --json-output`.
// Xcode 27 added the properties block and marked the three *Properties
// blocks deprecated; it still fills both, and only the old deviceProperties
// carries ddiServicesAvailable. Each field is read from properties first.
type coreDevice struct {
	Identifier string `json:"identifier"`
	Properties struct {
		Connection struct {
			Pairing   string `json:"pairingState"`
			State     string `json:"state"`
			Transport string `json:"transportType"`
		} `json:"connection"`
		Hardware coreHardware `json:"hardware"`
		Software struct {
			OSVersion struct {
				String string `json:"stringValue"`
			} `json:"osVersionNumber"`
		} `json:"software"`
		State struct {
			Name          string          `json:"name"`
			DeveloperMode json.RawMessage `json:"developerModeStatus"`
		} `json:"state"`
	} `json:"properties"`
	OldConnection struct {
		Pairing   string `json:"pairingState"`
		Tunnel    string `json:"tunnelState"`
		Transport string `json:"transportType"`
	} `json:"connectionProperties"`
	OldDevice struct {
		Name          string `json:"name"`
		DeveloperMode string `json:"developerModeStatus"`
		DDI           bool   `json:"ddiServicesAvailable"`
		OSVersion     string `json:"osVersionNumber"`
	} `json:"deviceProperties"`
	OldHardware coreHardware `json:"hardwareProperties"`
}

type coreHardware struct {
	UDID          string `json:"udid"`
	Platform      string `json:"platform"`
	Reality       string `json:"reality"`
	Type          string `json:"deviceType"`
	MarketingName string `json:"marketingName"`
	ProductType   string `json:"productType"`
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// enumName reads a devicectl enum, which Xcode 27's properties block
// encodes as an object with one key ({"enabled": {...}}) and the older
// blocks as a string.
func enumName(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) == nil && len(object) == 1 {
		for key := range object {
			return key
		}
	}
	return ""
}

func transport(s string) Transport {
	switch s {
	case "wired":
		return USB
	case "localNetwork":
		return Network
	}
	return ""
}

func (c coreDevice) device() Device {
	p := c.Properties
	hw := p.Hardware
	old := c.OldHardware
	d := Device{
		Platform:      IOS,
		ID:            c.Identifier,
		UDID:          first(hw.UDID, old.UDID),
		Name:          first(p.State.Name, c.OldDevice.Name),
		Type:          first(hw.Type, old.Type),
		Model:         first(hw.MarketingName, old.MarketingName, hw.ProductType, old.ProductType),
		OSVersion:     first(p.Software.OSVersion.String, c.OldDevice.OSVersion),
		Transport:     transport(first(p.Connection.Transport, c.OldConnection.Transport)),
		State:         first(p.Connection.State, c.OldConnection.Tunnel),
		Paired:        first(p.Connection.Pairing, c.OldConnection.Pairing) == "paired",
		DeveloperMode: first(enumName(p.State.DeveloperMode), c.OldDevice.DeveloperMode),
		DDI:           c.OldDevice.DDI,
		Available:     true,
	}
	if platform := first(hw.Platform, old.Platform); platform != "" && platform != "iOS" {
		// visionOS, watchOS, tvOS and macOS devices keep their own name.
		d.Platform = Platform(strings.ToLower(platform))
	}
	// An unknown reality leaves Kind empty, so callers that require
	// Physical fail closed.
	switch first(hw.Reality, old.Reality) {
	case "physical":
		d.Kind = Physical
	case "simulated":
		d.Kind = Simulator
		d.UDID = first(d.UDID, d.ID)
	}
	return d
}

// ParseCoreDevices reads the report `xcrun devicectl list devices
// --json-output` writes, from Xcode 15 through 27. It returns every
// entry, simulators included (Xcode 27 lists them), sorted by ID.
func ParseCoreDevices(content []byte) ([]Device, error) {
	if len(content) > maxReport {
		return nil, errors.New("devicectl report exceeds 8 MiB")
	}
	var report struct {
		Info struct {
			Outcome string `json:"outcome"`
		} `json:"info"`
		Result *struct {
			Devices []coreDevice `json:"devices"`
		} `json:"result"`
	}
	if err := json.Unmarshal(content, &report); err != nil {
		return nil, fmt.Errorf("devicectl report: %w", err)
	}
	if report.Info.Outcome != "success" || report.Result == nil {
		return nil, errors.New("devicectl did not return a successful device report")
	}
	devices := make([]Device, 0, len(report.Result.Devices))
	for _, c := range report.Result.Devices {
		devices = append(devices, c.device())
	}
	sortByID(devices)
	return devices, nil
}

func sortByID(devices []Device) {
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
}

// ParseCoreDeviceApps reads the report `xcrun devicectl device info apps
// --json-output` writes. Apps devicectl marks as not built by a developer
// are left out.
func ParseCoreDeviceApps(content []byte) ([]App, error) {
	if len(content) > maxReport {
		return nil, errors.New("devicectl report exceeds 8 MiB")
	}
	var report struct {
		Info struct {
			Outcome string `json:"outcome"`
		} `json:"info"`
		Result *struct {
			Apps []struct {
				ID        string `json:"bundleIdentifier"`
				Name      string `json:"name"`
				Version   string `json:"version"`
				Build     string `json:"bundleVersion"`
				URL       string `json:"url"`
				Developer *bool  `json:"builtByDeveloper"`
			} `json:"apps"`
		} `json:"result"`
	}
	if err := json.Unmarshal(content, &report); err != nil {
		return nil, fmt.Errorf("devicectl app report: %w", err)
	}
	if report.Info.Outcome != "success" || report.Result == nil {
		return nil, errors.New("devicectl did not return a successful app report")
	}
	var apps []App
	for _, a := range report.Result.Apps {
		if a.ID == "" || (a.Developer != nil && !*a.Developer) {
			continue
		}
		apps = append(apps, App{ID: a.ID, Name: a.Name, Version: a.Version, Build: a.Build, Path: filePath(a.URL)})
	}
	return apps, nil
}

// filePath turns a file:// URL into a path, without a trailing slash.
func filePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" {
		return raw
	}
	return strings.TrimSuffix(u.Path, "/")
}

// AppleDevices lists the physical Apple devices devicectl knows: connected,
// or paired before and now out of reach (State says which). Simulators
// come from Simulators instead, which reports their boot state.
func (t Tools) AppleDevices(ctx context.Context) ([]Device, error) {
	if err := t.xcrun(); err != nil {
		return nil, err
	}
	content, err := t.readJSONOutput(ctx, maxReport, "xcrun", "devicectl", "list", "devices", "--quiet", "--timeout", "15")
	if err != nil {
		return nil, fmt.Errorf("list Apple devices: %w", err)
	}
	all, err := ParseCoreDevices(content)
	if err != nil {
		return nil, err
	}
	var devices []Device
	for _, d := range all {
		if d.Kind == Physical {
			devices = append(devices, d)
		}
	}
	return devices, nil
}

// appleDeviceApps reads the developer apps on an iPhone. While devicectl
// opens the tunnel to a phone that was idle, it can fail or report success
// with no apps (seen with Xcode 27.2 over Wi-Fi), so an error or an empty
// list is read once more.
func (t Tools) appleDeviceApps(ctx context.Context, id string) ([]App, error) {
	var apps []App
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return apps, err
			case <-time.After(t.retryDelay()):
			}
		}
		var content []byte
		content, err = t.readJSONOutput(ctx, maxReport, "xcrun", "devicectl", "device", "info", "apps", "--device", id, "--quiet", "--timeout", "30")
		if err != nil {
			err = fmt.Errorf("list apps on %s: %w", id, err)
			continue
		}
		apps, err = ParseCoreDeviceApps(content)
		if err == nil && len(apps) > 0 {
			return apps, nil
		}
	}
	return apps, err
}

func (t Tools) retryDelay() time.Duration {
	if t.Exec != nil {
		return 0
	}
	return 2 * time.Second
}
