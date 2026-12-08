package devicekit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ParseSimulators reads `xcrun simctl list devices --json` and returns
// the iOS simulators. Watch, TV and Vision simulators are left out.
func ParseSimulators(content []byte) ([]Device, error) {
	if len(content) > maxReport {
		return nil, errors.New("simctl report exceeds 8 MiB")
	}
	var report struct {
		Devices map[string][]struct {
			UDID      string `json:"udid"`
			Name      string `json:"name"`
			State     string `json:"state"`
			Available bool   `json:"isAvailable"`
			Type      string `json:"deviceTypeIdentifier"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(content, &report); err != nil {
		return nil, fmt.Errorf("simctl report: %w", err)
	}
	if report.Devices == nil {
		return nil, errors.New("simctl report has no devices")
	}
	var devices []Device
	for runtimeID, list := range report.Devices {
		platform, version, ok := simRuntime(runtimeID)
		if !ok || platform != "iOS" {
			continue
		}
		for _, s := range list {
			devices = append(devices, Device{
				Platform:  IOS,
				Kind:      Simulator,
				ID:        s.UDID,
				UDID:      s.UDID,
				Name:      s.Name,
				Type:      simType(s.Type),
				Model:     s.Name,
				OSVersion: version,
				State:     s.State,
				Available: s.Available,
			})
		}
	}
	sortByID(devices)
	return devices, nil
}

// simRuntime splits com.apple.CoreSimulator.SimRuntime.iOS-26-5 into
// "iOS" and "26.5".
func simRuntime(id string) (platform, version string, ok bool) {
	const prefix = "com.apple.CoreSimulator.SimRuntime."
	rest, found := strings.CutPrefix(id, prefix)
	if !found {
		return "", "", false
	}
	platform, numbers, found := strings.Cut(rest, "-")
	if !found {
		return platform, "", true
	}
	return platform, strings.ReplaceAll(numbers, "-", "."), true
}

func simType(id string) string {
	name := id[strings.LastIndex(id, ".")+1:]
	switch {
	case strings.HasPrefix(name, "iPad"):
		return "iPad"
	case strings.HasPrefix(name, "iPhone"):
		return "iPhone"
	}
	return ""
}

// ParseSimulatorApps reads `xcrun simctl listapps <udid>` after plutil has
// converted it to JSON, and returns the User apps (not the system ones).
func ParseSimulatorApps(content []byte) ([]App, error) {
	if len(content) > maxReport {
		return nil, errors.New("simctl app report exceeds 8 MiB")
	}
	var report map[string]struct {
		ID          string `json:"CFBundleIdentifier"`
		Name        string `json:"CFBundleName"`
		DisplayName string `json:"CFBundleDisplayName"`
		Version     string `json:"CFBundleShortVersionString"`
		Build       string `json:"CFBundleVersion"`
		Type        string `json:"ApplicationType"`
		Path        string `json:"Path"`
		Executable  string `json:"CFBundleExecutable"`
	}
	if err := json.Unmarshal(content, &report); err != nil {
		return nil, fmt.Errorf("simctl app report: %w", err)
	}
	var apps []App
	for key, a := range report {
		if a.Type != "User" {
			continue
		}
		apps = append(apps, App{ID: first(a.ID, key), Name: first(a.DisplayName, a.Name), Version: a.Version, Build: a.Build, Path: a.Path, Executable: a.Executable})
	}
	return apps, nil
}

// Simulators lists the iOS simulators simctl knows, booted or not.
func (t Tools) Simulators(ctx context.Context) ([]Device, error) {
	if err := t.xcrun(); err != nil {
		return nil, err
	}
	content, err := t.run(ctx, "xcrun", "simctl", "list", "devices", "--json")
	if err != nil {
		return nil, fmt.Errorf("list simulators: %w", err)
	}
	return ParseSimulators(content)
}

// simulatorApps runs simctl listapps, which prints an old-style property
// list, and converts it with plutil.
func (t Tools) simulatorApps(ctx context.Context, udid string) ([]App, error) {
	listing, err := t.run(ctx, "xcrun", "simctl", "listapps", udid)
	if err != nil {
		return nil, fmt.Errorf("list apps on simulator %s: %w", udid, err)
	}
	dir, err := os.MkdirTemp("", "devicekit-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "apps.plist")
	if err := os.WriteFile(path, listing, 0o600); err != nil {
		return nil, err
	}
	content, err := t.run(ctx, "plutil", "-convert", "json", "-o", "-", path)
	if err != nil {
		return nil, fmt.Errorf("read the app list of simulator %s: %w", udid, err)
	}
	return ParseSimulatorApps(content)
}
