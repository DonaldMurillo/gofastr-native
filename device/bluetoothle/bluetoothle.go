// Package bluetoothle describes an explicit foreground Bluetooth LE discovery scan.
package bluetoothle

import (
	"errors"
	"regexp"
	"slices"
)

const (
	Scan            = "scan"
	MaxServiceUUIDs = 8
	MaxScanMillis   = 15000
	MaxDevices      = 32
)

var (
	serviceUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	deviceID    = regexp.MustCompile(`^ble-[0-9a-f]{32}$`)
)

// Request scans for advertisements that list any of ServiceUUIDs. Use full
// lowercase UUIDs, including the Bluetooth base UUID for 16-bit services.
// Discovery ends when DurationMillis elapses or MaxResults devices are found.
type Request struct {
	Operation      string   `json:"operation"`
	ServiceUUIDs   []string `json:"serviceUUIDs"`
	DurationMillis int      `json:"durationMillis"`
	MaxResults     int      `json:"maxResults"`
}

// Device is a matching advertisement. ID is opaque and local to this app
// process. It may change if the peripheral rotates its advertised address.
// ServiceUUIDs contains only requested UUIDs present in the advertisement.
type Device struct {
	ID           string   `json:"id"`
	ServiceUUIDs []string `json:"serviceUUIDs"`
	RSSI         int      `json:"rssi"` // Signal strength in dBm.
}

// Result contains one observation per ID. A completed scan can find zero devices.
type Result struct {
	Devices []Device `json:"devices"`
}

// Validate checks the required scan filters and bounds.
func (r Request) Validate() error {
	if r.Operation != Scan {
		return errors.New("bluetoothle: unknown operation")
	}
	if r.DurationMillis < 1 || r.DurationMillis > MaxScanMillis || r.MaxResults < 1 || r.MaxResults > MaxDevices {
		return errors.New("bluetoothle: invalid scan duration or result limit")
	}
	if len(r.ServiceUUIDs) == 0 || len(r.ServiceUUIDs) > MaxServiceUUIDs {
		return errors.New("bluetoothle: scan requires 1 to 8 service UUIDs")
	}
	for i, uuid := range r.ServiceUUIDs {
		if !serviceUUID.MatchString(uuid) || slices.Contains(r.ServiceUUIDs[:i], uuid) {
			return errors.New("bluetoothle: scan requires unique, full lowercase service UUIDs")
		}
	}
	return nil
}

// Accept checks the result against the original scan filters and limits.
func (r Request) Accept(result Result) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if result.Devices == nil || len(result.Devices) > r.MaxResults {
		return errors.New("bluetoothle: missing or oversized device list")
	}
	seen := make(map[string]bool, len(result.Devices))
	for _, device := range result.Devices {
		if !deviceID.MatchString(device.ID) || seen[device.ID] || device.RSSI < -127 || device.RSSI > 126 {
			return errors.New("bluetoothle: invalid or duplicate device observation")
		}
		if len(device.ServiceUUIDs) == 0 || len(device.ServiceUUIDs) > len(r.ServiceUUIDs) {
			return errors.New("bluetoothle: invalid device service UUID count")
		}
		for i, uuid := range device.ServiceUUIDs {
			if !slices.Contains(r.ServiceUUIDs, uuid) || slices.Contains(device.ServiceUUIDs[:i], uuid) {
				return errors.New("bluetoothle: unexpected or duplicate advertised service UUID")
			}
		}
		seen[device.ID] = true
	}
	return nil
}
