// Package usb registers a bounded compiled service extension for foreground
// USB and serial accessory discovery and bulk I/O.
//
// Register Definition with nativeui.NewWithExtensions and invoke operations
// through Service and nativeui.ServiceRequest.Extension. Raw USB serial
// numbers and OS device paths never cross the Go boundary; attached devices
// and open sessions use opaque process-scoped identifiers.
package usb

import (
	"embed"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

//go:embed gofastr-native.extension.json GofastrUSB.java USBPolicy.java
var assets embed.FS

// Name is the versioned extension identity and capability name.
const Name = "gofastr.usb/v1"

// Operation identifies a bounded foreground USB accessory action.
type Operation string

const (
	Discover Operation = "discover"
	Open     Operation = "open"
	Write    Operation = "write"
	Read     Operation = "read"
	Close    Operation = "close"
)

// Bounded policy limits enforced on both Go and native sides.
const (
	MaxFilters           = 8
	MaxDevices           = 16
	MaxTransferBytes     = 4096
	MaxTimeoutMillis     = 5000
	DefaultTimeoutMillis = 2000
	MaxSessions          = 4
	MaxProductNameBytes  = 128
	MaxInterfaceIndex    = 255
	MaxPacketSize        = 65535
)

var (
	deviceIDPattern  = regexp.MustCompile(`^usb-[0-9a-f]{32}$`)
	sessionIDPattern = regexp.MustCompile(`^usbs-[0-9a-f]{32}$`)
)

// Filter matches attached USB devices by vendor ID, product ID, and/or USB
// device class. At least one selector must be non-zero.
type Filter struct {
	VendorID    uint16 `json:"vendorID,omitempty"`
	ProductID   uint16 `json:"productID,omitempty"`
	DeviceClass uint8  `json:"deviceClass,omitempty"`
}

// Validate checks that at least one selector is set.
func (f Filter) Validate() error {
	if f.VendorID == 0 && f.ProductID == 0 && f.DeviceClass == 0 {
		return errors.New("usb: filter requires at least one non-zero selector")
	}
	return nil
}

// Matches reports whether the device descriptors satisfy all non-zero
// selectors in f.
func (f Filter) Matches(vendorID, productID uint16, deviceClass uint8) bool {
	if f.VendorID == 0 && f.ProductID == 0 && f.DeviceClass == 0 {
		return false
	}
	if f.VendorID != 0 && f.VendorID != vendorID {
		return false
	}
	if f.ProductID != 0 && f.ProductID != productID {
		return false
	}
	if f.DeviceClass != 0 && f.DeviceClass != deviceClass {
		return false
	}
	return true
}

// Request describes one bounded foreground USB operation.
type Request struct {
	Operation      Operation `json:"operation"`
	Filters        []Filter  `json:"filters,omitempty"`
	DeviceID       string    `json:"deviceID,omitempty"`
	SessionID      string    `json:"sessionID,omitempty"`
	InterfaceIndex int       `json:"interfaceIndex,omitempty"`
	Data           []byte    `json:"data,omitempty"`
	MaxBytes       int       `json:"maxBytes,omitempty"`
	TimeoutMillis  int       `json:"timeoutMillis,omitempty"`
}

// Device describes an attached USB device matching a discovery filter. ID is
// opaque and scoped to the current app process. Raw USB serial numbers and OS
// device paths are never exposed.
type Device struct {
	ID             string `json:"id"`
	VendorID       uint16 `json:"vendorID"`
	ProductID      uint16 `json:"productID"`
	DeviceClass    uint8  `json:"deviceClass"`
	InterfaceCount int    `json:"interfaceCount"`
	HasPermission  bool   `json:"hasPermission"`
	ProductName    string `json:"productName,omitempty"`
}

// Result holds the validated outcome of a completed USB service operation.
type Result struct {
	Operation        Operation `json:"operation"`
	Devices          []Device  `json:"devices,omitzero"`
	SessionID        string    `json:"sessionID,omitempty"`
	MaxPacketSizeIn  int       `json:"maxPacketSizeIn,omitempty"`
	MaxPacketSizeOut int       `json:"maxPacketSizeOut,omitempty"`
	BytesTransferred int       `json:"bytesTransferred,omitempty"`
	Data             []byte    `json:"data,omitzero"`
	Closed           bool      `json:"closed,omitempty"`
}

// Validate checks operation-specific required fields, forbidden fields, and bounds.
func (r Request) Validate() error {
	switch r.Operation {
	case Discover:
		if r.DeviceID != "" || r.SessionID != "" || r.InterfaceIndex != 0 || r.Data != nil || r.MaxBytes != 0 || r.TimeoutMillis != 0 {
			return errors.New("usb: discover accepts only filters")
		}
		if len(r.Filters) < 1 || len(r.Filters) > MaxFilters {
			return errors.New("usb: discover requires 1 to 8 filters")
		}
		for i, f := range r.Filters {
			if err := f.Validate(); err != nil {
				return err
			}
			if slices.Contains(r.Filters[:i], f) {
				return errors.New("usb: duplicate discovery filter")
			}
		}
		return nil

	case Open:
		if r.Filters != nil || r.SessionID != "" || r.Data != nil || r.MaxBytes != 0 {
			return errors.New("usb: open accepts only deviceID, interfaceIndex, and timeoutMillis")
		}
		if !deviceIDPattern.MatchString(r.DeviceID) {
			return errors.New("usb: invalid device identifier")
		}
		if r.InterfaceIndex < 0 || r.InterfaceIndex > MaxInterfaceIndex {
			return errors.New("usb: invalid interface index")
		}
		if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("usb: invalid timeout")
		}
		return nil

	case Write:
		if r.Filters != nil || r.DeviceID != "" || r.InterfaceIndex != 0 || r.MaxBytes != 0 {
			return errors.New("usb: write accepts only sessionID, data, and timeoutMillis")
		}
		if !sessionIDPattern.MatchString(r.SessionID) {
			return errors.New("usb: invalid session identifier")
		}
		if len(r.Data) < 1 || len(r.Data) > MaxTransferBytes {
			return errors.New("usb: write data must be 1 to 4096 bytes")
		}
		if r.TimeoutMillis < 1 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("usb: write timeout must be 1 to 5000 ms")
		}
		return nil

	case Read:
		if r.Filters != nil || r.DeviceID != "" || r.InterfaceIndex != 0 || r.Data != nil {
			return errors.New("usb: read accepts only sessionID, maxBytes, and timeoutMillis")
		}
		if !sessionIDPattern.MatchString(r.SessionID) {
			return errors.New("usb: invalid session identifier")
		}
		if r.MaxBytes < 1 || r.MaxBytes > MaxTransferBytes {
			return errors.New("usb: read maxBytes must be 1 to 4096")
		}
		if r.TimeoutMillis < 1 || r.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("usb: read timeout must be 1 to 5000 ms")
		}
		return nil

	case Close:
		if r.Filters != nil || r.DeviceID != "" || r.InterfaceIndex != 0 || r.Data != nil || r.MaxBytes != 0 || r.TimeoutMillis != 0 {
			return errors.New("usb: close accepts only sessionID")
		}
		if !sessionIDPattern.MatchString(r.SessionID) {
			return errors.New("usb: invalid session identifier")
		}
		return nil

	default:
		return errors.New("usb: unknown operation")
	}
}

// Validate checks that a decoded result obeys operation-specific fields and bounds.
func (res Result) Validate() error {
	switch res.Operation {
	case Discover:
		if res.SessionID != "" || res.MaxPacketSizeIn != 0 || res.MaxPacketSizeOut != 0 || res.BytesTransferred != 0 || res.Data != nil || res.Closed {
			return errors.New("usb: unexpected fields in discover result")
		}
		if res.Devices == nil || len(res.Devices) > MaxDevices {
			return errors.New("usb: missing or oversized device list")
		}
		seen := make(map[string]bool, len(res.Devices))
		for _, dev := range res.Devices {
			if !deviceIDPattern.MatchString(dev.ID) || seen[dev.ID] {
				return errors.New("usb: invalid or duplicate device identifier")
			}
			if dev.InterfaceCount < 0 || dev.InterfaceCount > MaxInterfaceIndex {
				return errors.New("usb: invalid interface count")
			}
			if !uitext.Plain(dev.ProductName, MaxProductNameBytes) {
				return errors.New("usb: invalid product name")
			}
			seen[dev.ID] = true
		}
		return nil

	case Open:
		if res.Devices != nil || res.BytesTransferred != 0 || res.Data != nil || res.Closed {
			return errors.New("usb: unexpected fields in open result")
		}
		if !sessionIDPattern.MatchString(res.SessionID) {
			return errors.New("usb: invalid session identifier")
		}
		if res.MaxPacketSizeIn < 1 || res.MaxPacketSizeIn > MaxPacketSize || res.MaxPacketSizeOut < 1 || res.MaxPacketSizeOut > MaxPacketSize {
			return errors.New("usb: invalid endpoint packet size")
		}
		return nil

	case Write:
		if res.Devices != nil || res.SessionID != "" || res.MaxPacketSizeIn != 0 || res.MaxPacketSizeOut != 0 || res.Data != nil || res.Closed {
			return errors.New("usb: unexpected fields in write result")
		}
		if res.BytesTransferred < 1 || res.BytesTransferred > MaxTransferBytes {
			return errors.New("usb: invalid bytes transferred")
		}
		return nil

	case Read:
		if res.Devices != nil || res.SessionID != "" || res.MaxPacketSizeIn != 0 || res.MaxPacketSizeOut != 0 || res.BytesTransferred != 0 || res.Closed {
			return errors.New("usb: unexpected fields in read result")
		}
		if res.Data == nil || len(res.Data) > MaxTransferBytes {
			return errors.New("usb: missing or oversized read data")
		}
		return nil

	case Close:
		if res.Devices != nil || res.SessionID != "" || res.MaxPacketSizeIn != 0 || res.MaxPacketSizeOut != 0 || res.BytesTransferred != 0 || res.Data != nil {
			return errors.New("usb: unexpected fields in close result")
		}
		if !res.Closed {
			return errors.New("usb: close result must confirm closed")
		}
		return nil

	default:
		return errors.New("usb: unknown result operation")
	}
}

// Accept checks that res is valid and matches the original request's operation,
// filters, and transfer bounds.
func (r Request) Accept(res Result) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if err := res.Validate(); err != nil {
		return err
	}
	if res.Operation != r.Operation {
		return errors.New("usb: result operation does not match request")
	}
	switch r.Operation {
	case Discover:
		for _, dev := range res.Devices {
			matched := false
			for _, f := range r.Filters {
				if f.Matches(dev.VendorID, dev.ProductID, dev.DeviceClass) {
					matched = true
					break
				}
			}
			if !matched {
				return errors.New("usb: discovered device does not match requested filters")
			}
		}
	case Write:
		if res.BytesTransferred > len(r.Data) {
			return errors.New("usb: bytes transferred exceeds write payload")
		}
	case Read:
		if len(res.Data) > r.MaxBytes {
			return errors.New("usb: read data exceeds requested maxBytes")
		}
	}
	return nil
}

// Service validates req, applies the default timeout (2000 ms) when omitted on
// open, write, or read requests, and encodes it as a ServiceOperation for
// nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	switch req.Operation {
	case Open, Write, Read:
		if req.TimeoutMillis == 0 {
			req.TimeoutMillis = DefaultTimeoutMillis
		}
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("usb: encoded request exceeds payload limit")
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

// DecodeResult strictly decodes and validates the JSON string carried by
// nativeui.ServiceResult.Extension after a completed USB operation.
func DecodeResult(raw string) (Result, error) {
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return Result{}, errors.New("usb: malformed service result")
	}
	if err := res.Validate(); err != nil {
		return Result{}, err
	}
	return res, nil
}

func decodeRequest(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, errors.New("usb: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return Request{}, errors.New("usb: malformed service request")
	}
	if err := req.Validate(); err != nil {
		return Request{}, err
	}
	return req, nil
}

// Definition supplies the embedded Android adapter and authoritative Go request
// and result validators. Applications explicitly select this definition with
// nativeui.NewWithExtensions.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest: manifest,
		Assets:   assets,
		ValidateService: func(operation extension.ServiceOperation) error {
			_, err := decodeRequest(operation)
			return err
		},
		AcceptService: func(operation extension.ServiceOperation, result string) error {
			req, err := decodeRequest(operation)
			if err != nil {
				return err
			}
			res, err := DecodeResult(result)
			if err != nil {
				return err
			}
			return req.Accept(res)
		},
	}
}
