// Package bluetoothle describes explicit foreground Bluetooth LE discovery and
// bounded GATT operations.
package bluetoothle

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
)

const (
	Scan              = "scan"
	Connect           = "connect"
	Disconnect        = "disconnect"
	Read              = "read"
	Write             = "write"
	ReadNotifications = "read-notifications"

	MaxServiceUUIDs       = 8
	MaxScanMillis         = 15000
	MaxDevices            = 32
	DefaultTimeoutMillis  = 15000
	MaxTimeoutMillis      = 15000
	MaxServices           = 16
	MaxCharacteristics    = 32
	MaxValueBytes         = 512
	MaxNotificationMillis = 15000
	MaxNotifications      = 32
)

var (
	serviceUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	deviceID    = regexp.MustCompile(`^ble-[0-9a-f]{32}$`)
	sessionID   = regexp.MustCompile(`^bles-[0-9a-f]{32}$`)
)

// Request describes one bounded foreground Bluetooth LE operation. Use full
// lowercase UUIDs, including the Bluetooth base UUID for 16-bit services and
// characteristics.
//
// Scan finds advertisements listing any of ServiceUUIDs until DurationMillis
// elapses or MaxResults devices are found.
//
// Connect opens a bounded foreground GATT session to an opaque DeviceID from an
// earlier scan, optionally filtering discovered services by ServiceUUIDs.
//
// Disconnect closes an active opaque SessionID and releases OS GATT resources.
//
// Read and Write transfer a single bounded characteristic value of at most
// MaxValueBytes bytes on an active SessionID.
//
// ReadNotifications enables notifications or indications on one characteristic
// for up to DurationMillis milliseconds or MaxNotifications events, then
// disables them before returning.
type Request struct {
	Operation          string   `json:"operation"`
	ServiceUUIDs       []string `json:"serviceUUIDs,omitempty"`
	DurationMillis     int      `json:"durationMillis,omitempty"`
	MaxResults         int      `json:"maxResults,omitempty"`
	DeviceID           string   `json:"deviceID,omitempty"`
	SessionID          string   `json:"sessionID,omitempty"`
	ServiceUUID        string   `json:"serviceUUID,omitempty"`
	CharacteristicUUID string   `json:"characteristicUUID,omitempty"`
	Data               []byte   `json:"data,omitempty"`
	WithoutResponse    bool     `json:"withoutResponse,omitempty"`
	TimeoutMillis      int      `json:"timeoutMillis,omitempty"`
	MaxNotifications   int      `json:"maxNotifications,omitempty"`
}

// Device is a matching advertisement. ID is opaque and local to this app
// process. It may change if the peripheral rotates its advertised address.
// ServiceUUIDs contains only requested UUIDs present in the advertisement.
type Device struct {
	ID           string   `json:"id"`
	ServiceUUIDs []string `json:"serviceUUIDs"`
	RSSI         int      `json:"rssi"` // Signal strength in dBm.
}

// Service describes one discovered GATT service and its characteristic UUIDs.
type Service struct {
	UUID                string   `json:"uuid"`
	CharacteristicUUIDs []string `json:"characteristicUUIDs"`
}

// Notification is one characteristic value update collected during a bounded
// ReadNotifications window.
type Notification struct {
	Data           []byte `json:"data"`
	TimestampNanos int64  `json:"timestampNanos"`
}

// Result contains the typed payload for one completed Bluetooth LE operation.
// Scan populates Devices; Connect populates SessionID and Services; Read
// populates Data; ReadNotifications populates Notifications; Disconnect and
// Write carry no extra payload.
type Result struct {
	Devices       []Device       `json:"devices,omitempty"`
	SessionID     string         `json:"sessionID,omitempty"`
	Services      []Service      `json:"services,omitempty"`
	Data          []byte         `json:"data,omitempty"`
	Notifications []Notification `json:"notifications,omitempty"`
}

// MarshalJSON omits nil slices while preserving explicit empty slices and
// zero-byte values across JSON round-trips.
func (r Result) MarshalJSON() ([]byte, error) {
	var wire struct {
		Devices       *[]Device       `json:"devices,omitempty"`
		SessionID     string          `json:"sessionID,omitempty"`
		Services      *[]Service      `json:"services,omitempty"`
		Data          *[]byte         `json:"data,omitempty"`
		Notifications *[]Notification `json:"notifications,omitempty"`
	}
	if r.Devices != nil {
		wire.Devices = &r.Devices
	}
	wire.SessionID = r.SessionID
	if r.Services != nil {
		wire.Services = &r.Services
	}
	if r.Data != nil {
		wire.Data = &r.Data
	}
	if r.Notifications != nil {
		wire.Notifications = &r.Notifications
	}
	return json.Marshal(wire)
}

// Validate checks the operation arguments, UUID syntax, and bounds.
func (r Request) Validate() error {
	switch r.Operation {
	case Scan:
		if r.DeviceID != "" || r.SessionID != "" || r.ServiceUUID != "" || r.CharacteristicUUID != "" ||
			len(r.Data) != 0 || r.WithoutResponse || r.TimeoutMillis != 0 || r.MaxNotifications != 0 {
			return errors.New("bluetoothle: unexpected arguments for scan")
		}
		if r.DurationMillis < 1 || r.DurationMillis > MaxScanMillis || r.MaxResults < 1 || r.MaxResults > MaxDevices {
			return errors.New("bluetoothle: invalid scan duration or result limit")
		}
		if len(r.ServiceUUIDs) == 0 || len(r.ServiceUUIDs) > MaxServiceUUIDs {
			return errors.New("bluetoothle: scan requires 1 to 8 service UUIDs")
		}
		if err := validateUniqueUUIDs(r.ServiceUUIDs); err != nil {
			return errors.New("bluetoothle: scan requires unique, full lowercase service UUIDs")
		}
		return nil

	case Connect:
		if r.DurationMillis != 0 || r.MaxResults != 0 || r.SessionID != "" || r.ServiceUUID != "" ||
			r.CharacteristicUUID != "" || len(r.Data) != 0 || r.WithoutResponse || r.MaxNotifications != 0 {
			return errors.New("bluetoothle: unexpected arguments for connect")
		}
		if !deviceID.MatchString(r.DeviceID) {
			return errors.New("bluetoothle: connect requires an opaque device ID")
		}
		if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("bluetoothle: invalid connect timeout")
		}
		if len(r.ServiceUUIDs) > MaxServiceUUIDs {
			return errors.New("bluetoothle: connect accepts at most 8 service UUID filters")
		}
		if err := validateUniqueUUIDs(r.ServiceUUIDs); err != nil {
			return errors.New("bluetoothle: connect requires unique, full lowercase service UUIDs")
		}
		return nil

	case Disconnect:
		if len(r.ServiceUUIDs) != 0 || r.DurationMillis != 0 || r.MaxResults != 0 || r.DeviceID != "" ||
			r.ServiceUUID != "" || r.CharacteristicUUID != "" || len(r.Data) != 0 || r.WithoutResponse ||
			r.TimeoutMillis != 0 || r.MaxNotifications != 0 {
			return errors.New("bluetoothle: unexpected arguments for disconnect")
		}
		if !sessionID.MatchString(r.SessionID) {
			return errors.New("bluetoothle: disconnect requires an opaque session ID")
		}
		return nil

	case Read:
		if len(r.ServiceUUIDs) != 0 || r.DurationMillis != 0 || r.MaxResults != 0 || r.DeviceID != "" ||
			len(r.Data) != 0 || r.WithoutResponse || r.MaxNotifications != 0 {
			return errors.New("bluetoothle: unexpected arguments for read")
		}
		if !sessionID.MatchString(r.SessionID) || !serviceUUID.MatchString(r.ServiceUUID) || !serviceUUID.MatchString(r.CharacteristicUUID) {
			return errors.New("bluetoothle: read requires a session ID and full lowercase service and characteristic UUIDs")
		}
		if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("bluetoothle: invalid read timeout")
		}
		return nil

	case Write:
		if len(r.ServiceUUIDs) != 0 || r.DurationMillis != 0 || r.MaxResults != 0 || r.DeviceID != "" || r.MaxNotifications != 0 {
			return errors.New("bluetoothle: unexpected arguments for write")
		}
		if !sessionID.MatchString(r.SessionID) || !serviceUUID.MatchString(r.ServiceUUID) || !serviceUUID.MatchString(r.CharacteristicUUID) {
			return errors.New("bluetoothle: write requires a session ID and full lowercase service and characteristic UUIDs")
		}
		if len(r.Data) == 0 || len(r.Data) > MaxValueBytes {
			return errors.New("bluetoothle: write requires 1 to 512 bytes of data")
		}
		if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("bluetoothle: invalid write timeout")
		}
		return nil

	case ReadNotifications:
		if len(r.ServiceUUIDs) != 0 || r.MaxResults != 0 || r.DeviceID != "" || len(r.Data) != 0 ||
			r.WithoutResponse || r.TimeoutMillis != 0 {
			return errors.New("bluetoothle: unexpected arguments for read-notifications")
		}
		if !sessionID.MatchString(r.SessionID) || !serviceUUID.MatchString(r.ServiceUUID) || !serviceUUID.MatchString(r.CharacteristicUUID) {
			return errors.New("bluetoothle: read-notifications requires a session ID and full lowercase service and characteristic UUIDs")
		}
		if r.DurationMillis < 1 || r.DurationMillis > MaxNotificationMillis || r.MaxNotifications < 1 || r.MaxNotifications > MaxNotifications {
			return errors.New("bluetoothle: invalid notification window or limit")
		}
		return nil

	default:
		return errors.New("bluetoothle: unknown operation")
	}
}

// Accept checks the result against the original request filters and limits.
func (r Request) Accept(result Result) error {
	if err := r.Validate(); err != nil {
		return err
	}
	switch r.Operation {
	case Scan:
		if result.SessionID != "" || result.Services != nil || result.Data != nil || result.Notifications != nil {
			return errors.New("bluetoothle: unexpected GATT content in scan result")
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

	case Connect:
		if result.Devices != nil || result.Data != nil || result.Notifications != nil {
			return errors.New("bluetoothle: unexpected content in connect result")
		}
		if !sessionID.MatchString(result.SessionID) {
			return errors.New("bluetoothle: connect result requires an opaque session ID")
		}
		if result.Services == nil || len(result.Services) > MaxServices {
			return errors.New("bluetoothle: missing or oversized service list")
		}
		if len(r.ServiceUUIDs) > 0 && len(result.Services) > len(r.ServiceUUIDs) {
			return errors.New("bluetoothle: discovered services exceed filter")
		}
		seen := make(map[string]bool, len(result.Services))
		for _, svc := range result.Services {
			if !serviceUUID.MatchString(svc.UUID) || seen[svc.UUID] {
				return errors.New("bluetoothle: invalid or duplicate discovered service UUID")
			}
			if len(r.ServiceUUIDs) > 0 && !slices.Contains(r.ServiceUUIDs, svc.UUID) {
				return errors.New("bluetoothle: discovered service outside requested filter")
			}
			if svc.CharacteristicUUIDs == nil || len(svc.CharacteristicUUIDs) > MaxCharacteristics {
				return errors.New("bluetoothle: missing or oversized characteristic list")
			}
			if err := validateUniqueUUIDs(svc.CharacteristicUUIDs); err != nil {
				return errors.New("bluetoothle: invalid or duplicate characteristic UUID")
			}
			seen[svc.UUID] = true
		}
		return nil

	case Disconnect, Write:
		if result.Devices != nil || result.SessionID != "" || result.Services != nil || result.Data != nil || result.Notifications != nil {
			return errors.New("bluetoothle: unexpected payload for " + r.Operation)
		}
		return nil

	case Read:
		if result.Devices != nil || result.SessionID != "" || result.Services != nil || result.Notifications != nil {
			return errors.New("bluetoothle: unexpected content in read result")
		}
		if result.Data == nil || len(result.Data) > MaxValueBytes {
			return errors.New("bluetoothle: missing or oversized characteristic value")
		}
		return nil

	case ReadNotifications:
		if result.Devices != nil || result.SessionID != "" || result.Services != nil || result.Data != nil {
			return errors.New("bluetoothle: unexpected content in notification result")
		}
		if result.Notifications == nil || len(result.Notifications) > r.MaxNotifications {
			return errors.New("bluetoothle: missing or oversized notification list")
		}
		for _, item := range result.Notifications {
			if item.Data == nil || len(item.Data) > MaxValueBytes || item.TimestampNanos < 0 {
				return errors.New("bluetoothle: invalid notification entry")
			}
		}
		return nil

	default:
		return errors.New("bluetoothle: unknown operation")
	}
}

func validateUniqueUUIDs(uuids []string) error {
	for i, uuid := range uuids {
		if !serviceUUID.MatchString(uuid) || slices.Contains(uuids[:i], uuid) {
			return errors.New("bluetoothle: invalid or duplicate UUID")
		}
	}
	return nil
}
