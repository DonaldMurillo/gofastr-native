package audio

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
)

func wav() files.Document {
	return fixtures.WAV(8000, 2)
}

func mp4Box(kind string, body []byte) []byte {
	data := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	copy(data[4:], kind)
	copy(data[8:], body)
	return data
}

func TestAudioBoundsAndUntrustedContent(t *testing.T) {
	request, document := Request{Title: "Record"}, wav()
	if err := request.Accept(document, 1000); err != nil {
		t.Fatal(err)
	}
	if err := (Document{File: document, DurationMillis: 60000}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, duration := range []int{-1, 0, 60001} {
		if request.Accept(document, duration) == nil {
			t.Fatalf("accepted duration %d", duration)
		}
	}
	if (Request{Title: "Record", MaxSeconds: 1}).Accept(document, 1001) == nil {
		t.Fatal("request duration bound ignored")
	}
	if (Request{Title: "Record", MaxBytes: 45}).Accept(document, 1000) == nil {
		t.Fatal("request size bound ignored")
	}
	for _, request := range []Request{{}, {Title: "Record", MaxSeconds: -1}, {Title: "Record", MaxSeconds: 61}, {Title: "Record", MaxBytes: MaxBytes + 1}} {
		if request.Validate() == nil {
			t.Fatalf("invalid request: %+v", request)
		}
	}
	for _, mediaType := range []string{"audio/mpeg", "audio/mp4", "audio/webm", "audio/ogg", "audio/aac", "audio/wav; codecs=opus"} {
		forged := document
		forged.MediaType = mediaType
		if request.Accept(forged, 1000) == nil {
			t.Fatalf("trusted MIME %s without signature", mediaType)
		}
	}
	for length := 0; length < len(document.Data); length++ {
		truncated := document
		truncated.Data = document.Data[:length]
		if request.Accept(truncated, 1000) == nil {
			t.Fatalf("accepted truncated WAV %d", length)
		}
	}
}

func TestAcceptedAudioContainers(t *testing.T) {
	m4a := append(mp4Box("ftyp", []byte("M4A \x00\x00\x00\x00isom")), mp4Box("moov", []byte("mp4a"))...)
	m4a = append(m4a, mp4Box("mdat", []byte{1})...)
	page := func(body []byte, flags byte) []byte {
		data := make([]byte, 28+len(body))
		copy(data, "OggS")
		data[5], data[26], data[27] = flags, 1, byte(len(body))
		copy(data[28:], body)
		return data
	}
	header := append([]byte("OpusHead"), 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	ogg := append(page(header, 2), page([]byte{0xf8, 0xff, 0xfe}, 4)...)
	webm := append([]byte{0x1a, 0x45, 0xdf, 0xa3}, []byte("webm....OpusHead................")...)
	webm = append(webm, 0x18, 0x53, 0x80, 0x67)
	for mediaType, data := range map[string][]byte{"audio/mp4": m4a, "audio/ogg; codecs=opus": ogg, "audio/webm; codecs=opus": webm, "audio/aac": {0xff, 0xf1, 0x50, 0x80, 0x01, 0x1f, 0xfc, 1}} {
		if err := (Request{Title: "Record"}).Accept(files.Document{Name: "untrusted.bin", MediaType: mediaType, Data: data}, 1000); err != nil {
			t.Fatalf("%s: %v", mediaType, err)
		}
	}
}

func TestAndroidM4AExtendedSizeMediaBox(t *testing.T) {
	header := append(mp4Box("ftyp", []byte("mp42\x00\x00\x00\x00isommp42")), mp4Box("moov", []byte("mp4a"))...)
	media := make([]byte, 20)
	binary.BigEndian.PutUint32(media, 1)
	copy(media[4:], "mdat")
	binary.BigEndian.PutUint64(media[8:], 20)
	copy(media[16:], []byte{1, 2, 3, 4})
	content := append(append([]byte(nil), header...), media...)
	request := Request{Title: "Android recording"}
	document := files.Document{Name: "Recording.m4a", MediaType: "audio/mp4", Data: content}
	if err := request.Accept(document, 1000); err != nil {
		t.Fatal(err)
	}
	for length := 0; length < len(content); length++ {
		document.Data = content[:length]
		if request.Accept(document, 1000) == nil {
			t.Fatalf("accepted truncated extended box at %d", length)
		}
	}
	for _, size := range []uint64{0, 8, 15, 21, ^uint64(0)} {
		binary.BigEndian.PutUint64(media[8:], size)
		document.Data = append(append([]byte(nil), header...), media...)
		if request.Accept(document, 1000) == nil {
			t.Fatalf("accepted invalid extended size %d", size)
		}
	}
}

func TestRouteValidation(t *testing.T) {
	valid := []Route{
		{},
		{Outputs: []OutputKind{OutputSpeaker}},
		{Outputs: []OutputKind{OutputSpeaker, OutputEarpiece, OutputOther}},
		{Outputs: []OutputKind{OutputSpeaker, OutputWiredHeadset}, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputWiredHeadphones}, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputUSB}, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputHDMI}, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputSpeaker, OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputBluetoothSCO}, BluetoothActive: true, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputBluetoothLE}, BluetoothActive: true, HasExternalOutput: true},
		{
			Outputs: []OutputKind{
				OutputSpeaker, OutputEarpiece, OutputWiredHeadset, OutputWiredHeadphones,
				OutputBluetoothA2DP, OutputBluetoothSCO, OutputBluetoothLE,
				OutputUSB, OutputHDMI, OutputOther,
			},
			BluetoothActive:   true,
			HasExternalOutput: true,
		},
	}
	for _, route := range valid {
		if err := route.Validate(); err != nil {
			t.Fatalf("valid route %+v rejected: %v", route, err)
		}
		cloned := route.Clone()
		if !route.Equal(cloned) {
			t.Fatalf("cloned route %+v != %+v", cloned, route)
		}
		if len(cloned.Outputs) > 0 {
			cloned.Outputs[0] = OutputOther
			if route.Outputs[0] != OutputOther && route.Equal(cloned) {
				t.Fatal("Clone aliased Outputs slice")
			}
		}
	}

	oversized := make([]OutputKind, MaxRouteOutputs+1)
	for i := range oversized {
		oversized[i] = OutputSpeaker
	}
	invalid := []Route{
		{Outputs: []OutputKind{""}},
		{Outputs: []OutputKind{"airpods-pro"}},
		{Outputs: []OutputKind{"00:11:22:33:44:55"}},
		{Outputs: []OutputKind{OutputSpeaker, OutputSpeaker}},
		{Outputs: oversized},
		{Outputs: []OutputKind{OutputSpeaker}, BluetoothActive: true},
		{Outputs: []OutputKind{OutputSpeaker}, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputWiredHeadphones}, HasExternalOutput: false},
		{Outputs: []OutputKind{OutputWiredHeadphones}, BluetoothActive: true, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputBluetoothA2DP}, BluetoothActive: false, HasExternalOutput: true},
		{Outputs: []OutputKind{OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: false},
	}
	for _, route := range invalid {
		if route.Validate() == nil {
			t.Fatalf("accepted invalid route %+v", route)
		}
	}
}

func TestInterruptionValidation(t *testing.T) {
	valid := []Interruption{
		{Kind: InterruptionBegan, Reason: InterruptionReasonLoss},
		{Kind: InterruptionBegan, Reason: InterruptionReasonTransient},
		{Kind: InterruptionBegan, Reason: InterruptionReasonUnknown},
		{Kind: InterruptionEnded, Reason: InterruptionReasonRegained, ShouldResume: false},
		{Kind: InterruptionEnded, Reason: InterruptionReasonRegained, ShouldResume: true},
		{Kind: InterruptionEnded, Reason: InterruptionReasonUnknown},
		{Kind: InterruptionDuck, Reason: InterruptionReasonDuck},
		{Kind: InterruptionDuck, Reason: InterruptionReasonUnknown},
		{Kind: InterruptionUnduck, Reason: InterruptionReasonRegained},
		{Kind: InterruptionUnduck, Reason: InterruptionReasonUnknown},
	}
	for _, event := range valid {
		if err := event.Validate(); err != nil {
			t.Fatalf("valid interruption %+v rejected: %v", event, err)
		}
	}

	invalid := []Interruption{
		{},
		{Kind: "pause", Reason: InterruptionReasonLoss},
		{Kind: InterruptionBegan, Reason: ""},
		{Kind: InterruptionBegan, Reason: "phone-call"},
		{Kind: InterruptionBegan, Reason: InterruptionReasonRegained},
		{Kind: InterruptionBegan, Reason: InterruptionReasonDuck},
		{Kind: InterruptionBegan, Reason: InterruptionReasonTransient, ShouldResume: true},
		{Kind: InterruptionEnded, Reason: InterruptionReasonLoss},
		{Kind: InterruptionEnded, Reason: InterruptionReasonTransient},
		{Kind: InterruptionEnded, Reason: InterruptionReasonDuck},
		{Kind: InterruptionEnded, Reason: InterruptionReasonUnknown, ShouldResume: true},
		{Kind: InterruptionDuck, Reason: InterruptionReasonLoss},
		{Kind: InterruptionDuck, Reason: InterruptionReasonRegained},
		{Kind: InterruptionDuck, Reason: InterruptionReasonDuck, ShouldResume: true},
		{Kind: InterruptionUnduck, Reason: InterruptionReasonDuck},
		{Kind: InterruptionUnduck, Reason: InterruptionReasonLoss},
		{Kind: InterruptionUnduck, Reason: InterruptionReasonRegained, ShouldResume: true},
	}
	for _, event := range invalid {
		if event.Validate() == nil {
			t.Fatalf("accepted invalid interruption %+v", event)
		}
	}
}

func TestRouteSelectionValidationAndJSON(t *testing.T) {
	if SelectRoute != "select-route" {
		t.Fatalf("SelectRoute = %q, want select-route", SelectRoute)
	}
	speaker := Route{Outputs: []OutputKind{OutputSpeaker}}
	bt := Route{Outputs: []OutputKind{OutputSpeaker, OutputBluetoothA2DP}, BluetoothActive: true, HasExternalOutput: true}

	for _, req := range []RouteSelectionRequest{
		{},
		{Mode: RouteSelectionSystemPicker},
	} {
		if req.EffectiveMode() != RouteSelectionSystemPicker {
			t.Fatalf("EffectiveMode(%+v) = %q, want %q", req, req.EffectiveMode(), RouteSelectionSystemPicker)
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("valid route selection request %+v rejected: %v", req, err)
		}
		for _, res := range []RouteSelectionResult{
			{HandedOff: true},
			{HandedOff: true, Route: &speaker},
			{HandedOff: true, Route: &bt},
		} {
			if err := req.Accept(res); err != nil {
				t.Fatalf("valid route selection result %+v rejected: %v", res, err)
			}
			cloned := res.Clone()
			if cloned.Route != nil {
				cloned.Route.Outputs[0] = OutputOther
				if res.Route.Outputs[0] == OutputOther {
					t.Fatal("Clone aliased Route.Outputs")
				}
			}
		}
	}

	for _, req := range []RouteSelectionRequest{
		{Mode: "bluetooth"},
		{Mode: "speaker"},
		{Mode: "airpods-pro"},
	} {
		if req.Validate() == nil {
			t.Fatalf("accepted invalid route selection request %+v", req)
		}
		if req.Accept(RouteSelectionResult{HandedOff: true}) == nil {
			t.Fatalf("invalid request %+v accepted result", req)
		}
	}

	invalidResults := []RouteSelectionResult{
		{},
		{HandedOff: false, Route: &speaker},
		{HandedOff: true, Route: &Route{Outputs: []OutputKind{"00:11:22:33:44:55"}}},
		{HandedOff: true, Route: &Route{Outputs: []OutputKind{"Living Room Speaker"}}},
		{HandedOff: true, Route: &Route{Outputs: []OutputKind{OutputSpeaker, OutputSpeaker}}},
		{HandedOff: true, Route: &Route{Outputs: []OutputKind{OutputBluetoothA2DP}, BluetoothActive: false, HasExternalOutput: true}},
		{HandedOff: true, Route: &Route{Outputs: []OutputKind{OutputSpeaker}, HasExternalOutput: true}},
	}
	for _, res := range invalidResults {
		if res.Validate() == nil {
			t.Fatalf("accepted invalid route selection result %+v", res)
		}
		if (RouteSelectionRequest{}).Accept(res) == nil {
			t.Fatalf("accepted invalid route selection result %+v via Accept", res)
		}
	}

	// Valid JSON round-trip.
	var decodedReq RouteSelectionRequest
	if err := json.Unmarshal([]byte(`{}`), &decodedReq); err != nil || decodedReq.EffectiveMode() != RouteSelectionSystemPicker {
		t.Fatalf("unmarshal empty request: %+v, %v", decodedReq, err)
	}
	if err := json.Unmarshal([]byte(`{"mode":"system-picker"}`), &decodedReq); err != nil || decodedReq.Mode != RouteSelectionSystemPicker {
		t.Fatalf("unmarshal explicit request: %+v, %v", decodedReq, err)
	}
	var decodedRes RouteSelectionResult
	if err := json.Unmarshal([]byte(`{"handedOff":true,"route":{"outputs":["bluetooth-a2dp"],"bluetoothActive":true,"hasExternalOutput":true}}`), &decodedRes); err != nil {
		t.Fatalf("unmarshal valid result: %v", err)
	}
	if err := decodedReq.Accept(decodedRes); err != nil {
		t.Fatalf("accept decoded result: %v", err)
	}

	// Strict UnmarshalJSON rejects null, unknown/sensitive fields, wrong types, and trailing JSON.
	for _, raw := range []string{
		`null`,
		`{"mode":"system-picker","deviceName":"AirPods"}`,
		`{"address":"00:11:22:33:44:55"}`,
		`{"serial":"USB123"}`,
		`{"mode":123}`,
		`{}{}`,
	} {
		var req RouteSelectionRequest
		if err := json.Unmarshal([]byte(raw), &req); err == nil {
			t.Errorf("accepted malformed route selection request JSON %s", raw)
		}
	}
	for _, raw := range []string{
		`null`,
		`{"handedOff":true,"deviceName":"AirPods"}`,
		`{"handedOff":true,"address":"00:11:22:33:44:55"}`,
		`{"handedOff":true,"selectedRoute":"speaker"}`,
		`{"handedOff":true,"route":{"outputs":["speaker"],"bluetoothActive":false,"hasExternalOutput":false,"deviceName":"My Phone"}}`,
		`{"handedOff":true,"route":{"outputs":["speaker"],"bluetoothActive":false,"hasExternalOutput":false,"macAddress":"aa:bb:cc:dd:ee:ff"}}`,
		`{"handedOff":"yes"}`,
		`{"handedOff":true}{}`,
	} {
		var res RouteSelectionResult
		if err := json.Unmarshal([]byte(raw), &res); err == nil {
			t.Errorf("accepted malformed route selection result JSON %s", raw)
		}
	}
}
