// Package audio validates bounded foreground recordings and local playback data.
package audio

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	MaxSeconds        = 60
	MaxBytes          = files.MaxBytes
	DefaultMaxSeconds = MaxSeconds
	DefaultMaxBytes   = MaxBytes

	// Record identifies foreground voice-note recording support under audio/v1.
	Record = "record"
	// ObserveRoute identifies foreground media route observation under audio/v1.
	// Native Android supports it on API 33 and later. Subscribe through
	// nativeui.AppEvents.
	ObserveRoute = "observe-route"
	// ObserveInterruptions identifies foreground media audio focus request and
	// interruption reporting under audio/v1. On Android this acquires
	// AUDIOFOCUS_GAIN while subscribed in the foreground (stopping other apps'
	// media playback); subscribe through nativeui.AppEvents only during active
	// playback.
	ObserveInterruptions = "observe-interruptions"
	// SelectRoute identifies explicit foreground OS audio output route selection
	// under audio/v1. Native Android (API 34+ via MediaRouter2.showSystemOutputSwitcher)
	// and native iOS UIKit (via AVKit.AVRoutePickerView) support it.
	SelectRoute = "select-route"

	// MaxRouteOutputs bounds the number of distinct output categories in one Route.
	MaxRouteOutputs = 10
)

// OutputKind names a coarse, privacy-safe audio output route category without
// hardware addresses or user-assigned device names.
type OutputKind string

const (
	OutputSpeaker         OutputKind = "speaker"
	OutputEarpiece        OutputKind = "earpiece"
	OutputWiredHeadset    OutputKind = "wired-headset"
	OutputWiredHeadphones OutputKind = "wired-headphones"
	OutputBluetoothA2DP   OutputKind = "bluetooth-a2dp"
	OutputBluetoothSCO    OutputKind = "bluetooth-sco"
	OutputBluetoothLE     OutputKind = "bluetooth-le"
	OutputUSB             OutputKind = "usb"
	OutputHDMI            OutputKind = "hdmi"
	OutputOther           OutputKind = "other"
)

// Valid reports whether kind is a recognized audio output route category.
func (kind OutputKind) Valid() bool {
	switch kind {
	case OutputSpeaker, OutputEarpiece, OutputWiredHeadset, OutputWiredHeadphones,
		OutputBluetoothA2DP, OutputBluetoothSCO, OutputBluetoothLE,
		OutputUSB, OutputHDMI, OutputOther:
		return true
	default:
		return false
	}
}

// IsBluetooth reports whether kind is a Bluetooth audio output route.
func (kind OutputKind) IsBluetooth() bool {
	switch kind {
	case OutputBluetoothA2DP, OutputBluetoothSCO, OutputBluetoothLE:
		return true
	default:
		return false
	}
}

// IsExternal reports whether kind is an external audio output route.
func (kind OutputKind) IsExternal() bool {
	switch kind {
	case OutputWiredHeadset, OutputWiredHeadphones,
		OutputBluetoothA2DP, OutputBluetoothSCO, OutputBluetoothLE,
		OutputUSB, OutputHDMI:
		return true
	default:
		return false
	}
}

// Route describes the output categories selected for foreground media playback.
type Route struct {
	Outputs           []OutputKind `json:"outputs"`
	BluetoothActive   bool         `json:"bluetoothActive"`
	HasExternalOutput bool         `json:"hasExternalOutput"`
}

// Validate checks output kinds, bounds, uniqueness, and summary flags.
func (route Route) Validate() error {
	if len(route.Outputs) > MaxRouteOutputs {
		return errors.New("audio: too many route outputs")
	}
	seen := make(map[OutputKind]bool, len(route.Outputs))
	var bluetooth, external bool
	for _, output := range route.Outputs {
		if !output.Valid() {
			return errors.New("audio: unknown output kind")
		}
		if seen[output] {
			return errors.New("audio: duplicate output kind")
		}
		seen[output] = true
		if output.IsBluetooth() {
			bluetooth = true
		}
		if output.IsExternal() {
			external = true
		}
	}
	if route.BluetoothActive != bluetooth || route.HasExternalOutput != external {
		return errors.New("audio: route flags do not match outputs")
	}
	return nil
}

// Clone returns a copy of route with an independent Outputs slice.
func (route Route) Clone() Route {
	route.Outputs = slices.Clone(route.Outputs)
	return route
}

// Equal reports whether route and other have identical outputs and flags.
func (route Route) Equal(other Route) bool {
	return route.BluetoothActive == other.BluetoothActive &&
		route.HasExternalOutput == other.HasExternalOutput &&
		slices.Equal(route.Outputs, other.Outputs)
}

// RouteSelectionMode names the foreground audio route selection mode.
type RouteSelectionMode string

const (
	// RouteSelectionSystemPicker hands off to the operating system's media output
	// switcher so the user can choose an audio output route directly.
	RouteSelectionSystemPicker RouteSelectionMode = "system-picker"
)

// RouteSelectionRequest asks the host to open the operating system's foreground
// media output route switcher. An empty Mode defaults to
// RouteSelectionSystemPicker. It never carries hardware addresses, device IDs,
// USB serial numbers, or user-assigned device names.
type RouteSelectionRequest struct {
	Mode RouteSelectionMode `json:"mode,omitempty"`
}

// EffectiveMode returns the normalized route selection mode.
func (request RouteSelectionRequest) EffectiveMode() RouteSelectionMode {
	if request.Mode == "" {
		return RouteSelectionSystemPicker
	}
	return request.Mode
}

// Validate checks that the route selection request uses a supported mode.
func (request RouteSelectionRequest) Validate() error {
	switch request.EffectiveMode() {
	case RouteSelectionSystemPicker:
		return nil
	default:
		return errors.New("audio: invalid route selection mode")
	}
}

// UnmarshalJSON rejects null, unknown fields, and trailing data.
func (request *RouteSelectionRequest) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audio: null route selection request")
	}
	var wire struct {
		Mode RouteSelectionMode `json:"mode,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return errors.New("audio: invalid route selection request JSON")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("audio: invalid route selection request JSON")
	}
	*request = RouteSelectionRequest{Mode: wire.Mode}
	return nil
}

// RouteSelectionResult reports the observed handoff outcome for a completed
// foreground route selection request.
//
// HandedOff being true confirms only that the operating system accepted the
// request to show its system output switcher. It never proves that the user
// changed the active audio output route. Route, when present, is a coarse,
// privacy-safe snapshot of the selected media outputs taken at handoff time
// without requesting audio focus or exposing hardware addresses or device names.
type RouteSelectionResult struct {
	HandedOff bool   `json:"handedOff"`
	Route     *Route `json:"route,omitempty"`
}

// Validate checks handoff confirmation and any optional coarse route snapshot.
func (result RouteSelectionResult) Validate() error {
	if !result.HandedOff {
		return errors.New("audio: completed route selection requires handoff confirmation")
	}
	if result.Route != nil {
		if err := result.Route.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Clone returns a copy of result with an independent Route snapshot.
func (result RouteSelectionResult) Clone() RouteSelectionResult {
	if result.Route != nil {
		cloned := result.Route.Clone()
		result.Route = &cloned
	}
	return result
}

// UnmarshalJSON rejects null, unknown fields (including inside route), and trailing data.
func (result *RouteSelectionResult) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return errors.New("audio: null route selection result")
	}
	var wire struct {
		HandedOff bool   `json:"handedOff"`
		Route     *Route `json:"route,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return errors.New("audio: invalid route selection result JSON")
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("audio: invalid route selection result JSON")
	}
	*result = RouteSelectionResult{
		HandedOff: wire.HandedOff,
		Route:     wire.Route,
	}
	return nil
}

// Accept checks a completed route selection result against the request.
// Non-completed outcomes must not carry a RouteSelectionResult payload;
// nativeui enforces that separately on ServiceResult.
func (request RouteSelectionRequest) Accept(result RouteSelectionResult) error {
	if err := request.Validate(); err != nil {
		return err
	}
	return result.Validate()
}

// InterruptionKind classifies an audio focus transition.
type InterruptionKind string

const (
	InterruptionBegan  InterruptionKind = "began"
	InterruptionEnded  InterruptionKind = "ended"
	InterruptionDuck   InterruptionKind = "duck"
	InterruptionUnduck InterruptionKind = "unduck"
)

// InterruptionReason identifies why an audio focus transition occurred.
type InterruptionReason string

const (
	InterruptionReasonLoss      InterruptionReason = "loss"
	InterruptionReasonTransient InterruptionReason = "transient"
	InterruptionReasonDuck      InterruptionReason = "duck"
	InterruptionReasonRegained  InterruptionReason = "regained"
	InterruptionReasonUnknown   InterruptionReason = "unknown"
)

// Interruption describes a foreground audio focus change. On duck and unduck,
// the subscriber is responsible for adjusting its playback.
type Interruption struct {
	Kind         InterruptionKind   `json:"kind"`
	Reason       InterruptionReason `json:"reason"`
	ShouldResume bool               `json:"shouldResume"`
}

// Validate checks interruption kind, reason, and resume flag consistency.
func (interruption Interruption) Validate() error {
	switch interruption.Kind {
	case InterruptionBegan:
		if interruption.ShouldResume {
			return errors.New("audio: shouldResume is only valid when an interruption ends")
		}
		switch interruption.Reason {
		case InterruptionReasonLoss, InterruptionReasonTransient, InterruptionReasonUnknown:
			return nil
		default:
			return errors.New("audio: invalid reason for began interruption")
		}
	case InterruptionEnded:
		switch interruption.Reason {
		case InterruptionReasonRegained:
			return nil
		case InterruptionReasonUnknown:
			if interruption.ShouldResume {
				return errors.New("audio: shouldResume requires a regained interruption")
			}
			return nil
		default:
			return errors.New("audio: invalid reason for ended interruption")
		}
	case InterruptionDuck:
		if interruption.ShouldResume {
			return errors.New("audio: shouldResume is only valid when an interruption ends")
		}
		switch interruption.Reason {
		case InterruptionReasonDuck, InterruptionReasonUnknown:
			return nil
		default:
			return errors.New("audio: invalid reason for duck interruption")
		}
	case InterruptionUnduck:
		if interruption.ShouldResume {
			return errors.New("audio: shouldResume is only valid when an interruption ends")
		}
		switch interruption.Reason {
		case InterruptionReasonRegained, InterruptionReasonUnknown:
			return nil
		default:
			return errors.New("audio: invalid reason for unduck interruption")
		}
	default:
		return errors.New("audio: unknown interruption kind")
	}
}

// Request asks for a foreground recording; zero limits use 60 seconds/1 MiB.
type Request struct {
	Title      string `json:"title"`
	MaxSeconds int    `json:"maxSeconds"`
	MaxBytes   int    `json:"maxBytes"`
}

// Document carries private bounded bytes for explicit play/pause/seek controls.
type Document struct {
	File           files.Document `json:"file"`
	DurationMillis int            `json:"durationMillis"`
}

// Validate checks policy before a host may request microphone permission.
func (request Request) Validate() error {
	if request.Title == "" || !uitext.Plain(request.Title, 200) || request.MaxSeconds < 0 || request.MaxSeconds > MaxSeconds || request.MaxBytes < 0 || request.MaxBytes > MaxBytes {
		return errors.New("audio: invalid title or recording limits")
	}
	return nil
}

// Accept verifies reported duration, content bounds, media type and container.
// Signature validation is not full decoding; platform players must fail safely.
func (request Request) Accept(document files.Document, durationMillis int) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if err := document.Validate(); err != nil {
		return err
	}
	seconds, maximum := request.MaxSeconds, request.MaxBytes
	if seconds == 0 {
		seconds = DefaultMaxSeconds
	}
	if maximum == 0 {
		maximum = DefaultMaxBytes
	}
	if durationMillis < 1 || durationMillis > seconds*1000 || len(document.Data) == 0 || len(document.Data) > maximum {
		return errors.New("audio: recording exceeds its duration or byte limits, or is empty")
	}
	mediaType, parameters, err := mime.ParseMediaType(document.MediaType)
	if err != nil {
		return errors.New("audio: invalid media type")
	}
	if codec := parameters["codecs"]; codec != "" {
		compatible := (mediaType == "audio/webm" || mediaType == "audio/ogg" || mediaType == "application/ogg") && codec == "opus" || (mediaType == "audio/mp4" || mediaType == "audio/x-m4a" || mediaType == "audio/aac") && codec == "mp4a.40.2"
		if !compatible {
			return errors.New("audio: unsupported codec for this media type")
		}
	}
	valid := false
	switch mediaType {
	case "audio/aac":
		valid = validADTS(document.Data)
	case "audio/mp4", "audio/x-m4a":
		valid = validM4A(document.Data)
	case "audio/webm":
		valid = len(document.Data) > 32 && bytes.HasPrefix(document.Data, []byte{0x1a, 0x45, 0xdf, 0xa3}) && bytes.Contains(document.Data, []byte("webm")) && bytes.Contains(document.Data, []byte("OpusHead")) && bytes.Contains(document.Data, []byte{0x18, 0x53, 0x80, 0x67})
	case "audio/ogg", "application/ogg":
		valid = validOgg(document.Data)
	case "audio/wav", "audio/wave", "audio/x-wav":
		valid = validWAV(document.Data)
	}
	if !valid {
		return errors.New("audio: unsupported or malformed audio content")
	}
	return nil
}

// Validate applies the maximum recording bounds to a saved playback value.
func (document Document) Validate() error {
	return (Request{Title: "Playback"}).Accept(document.File, document.DurationMillis)
}

func validADTS(data []byte) bool {
	for len(data) > 0 {
		if len(data) < 7 || data[0] != 0xff || data[1]&0xf6 != 0xf0 || data[2]>>2&15 > 12 {
			return false
		}
		header := 7
		if data[1]&1 == 0 {
			header = 9
		}
		length := int(data[3]&3)<<11 | int(data[4])<<3 | int(data[5]>>5)
		if length <= header || length > len(data) {
			return false
		}
		data = data[length:]
	}
	return true
}

func validM4A(data []byte) bool {
	brand, codec, payload := false, false, false
	for len(data) >= 8 {
		length, header := uint64(binary.BigEndian.Uint32(data[:4])), 8
		if length == 1 {
			if len(data) < 16 {
				return false
			}
			length, header = binary.BigEndian.Uint64(data[8:16]), 16
		} else if length == 0 {
			length = uint64(len(data))
		}
		if length < uint64(header) || length > uint64(len(data)) {
			return false
		}
		kind, body := string(data[4:8]), data[header:int(length)]
		switch kind {
		case "ftyp":
			if len(body) < 8 || len(body)%4 != 0 {
				return false
			}
			for offset := 0; offset+4 <= len(body); offset += 4 {
				if offset == 4 {
					continue
				}
				switch string(body[offset : offset+4]) {
				case "M4A ", "mp42", "isom", "iso2":
					brand = true
				}
			}
		case "moov":
			codec = bytes.Contains(body, []byte("mp4a"))
		case "mdat":
			payload = len(body) > 0
		}
		data = data[length:]
	}
	return len(data) == 0 && brand && codec && payload
}

func validOgg(data []byte) bool {
	first, payload := true, false
	for len(data) > 0 {
		if len(data) < 27 || string(data[:4]) != "OggS" || data[4] != 0 {
			return false
		}
		segments := int(data[26])
		if len(data) < 27+segments {
			return false
		}
		size := 0
		for _, length := range data[27 : 27+segments] {
			size += int(length)
		}
		if size == 0 || len(data) < 27+segments+size {
			return false
		}
		body := data[27+segments : 27+segments+size]
		if first {
			if data[5]&2 == 0 || len(body) < 19 || !bytes.HasPrefix(body, []byte("OpusHead")) || body[8] != 1 || body[9] < 1 || body[9] > 2 {
				return false
			}
			first = false
		} else if !bytes.HasPrefix(body, []byte("OpusTags")) {
			payload = true
		}
		data = data[27+segments+size:]
	}
	return !first && payload
}

func validWAV(data []byte) bool {
	if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" || uint64(binary.LittleEndian.Uint32(data[4:8]))+8 != uint64(len(data)) {
		return false
	}
	format, payload, alignment := false, false, 0
	data = data[12:]
	for len(data) >= 8 {
		length := int(binary.LittleEndian.Uint32(data[4:8]))
		if length > len(data)-8 {
			return false
		}
		body := data[8 : 8+length]
		switch string(data[:4]) {
		case "fmt ":
			if length < 16 {
				return false
			}
			encoding, channels := binary.LittleEndian.Uint16(body[:2]), binary.LittleEndian.Uint16(body[2:4])
			bits := binary.LittleEndian.Uint16(body[14:16])
			alignment = int(binary.LittleEndian.Uint16(body[12:14]))
			format = (encoding == 1 || encoding == 3 && bits == 32) && channels >= 1 && channels <= 2 && binary.LittleEndian.Uint32(body[4:8]) > 0 && bits >= 8 && bits <= 32 && bits%8 == 0 && alignment == int(channels)*int(bits)/8
		case "data":
			payload = format && length > 0 && length%alignment == 0
		}
		padded := length + length%2
		if padded > len(data)-8 {
			return false
		}
		data = data[8+padded:]
	}
	return len(data) == 0 && format && payload
}
