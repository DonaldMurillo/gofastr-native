package bluetoothle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

const (
	heartRate      = "0000180d-0000-1000-8000-00805f9b34fb"
	battery        = "0000180f-0000-1000-8000-00805f9b34fb"
	heartRateValue = "00002a37-0000-1000-8000-00805f9b34fb"
	batteryLevel   = "00002a19-0000-1000-8000-00805f9b34fb"
	validDeviceID  = "ble-0123456789abcdef0123456789abcdef"
	validSessionID = "bles-0123456789abcdef0123456789abcdef"
)

func TestScanBounds(t *testing.T) {
	valid := Request{Operation: Scan, ServiceUUIDs: []string{heartRate, battery}, DurationMillis: MaxScanMillis, MaxResults: MaxDevices}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"no filter", func(r *Request) { r.ServiceUUIDs = nil }},
		{"duplicate filter", func(r *Request) { r.ServiceUUIDs = []string{heartRate, heartRate} }},
		{"short UUID", func(r *Request) { r.ServiceUUIDs = []string{"180d"} }},
		{"uppercase UUID", func(r *Request) { r.ServiceUUIDs = []string{"0000180D-0000-1000-8000-00805f9b34fb"} }},
		{"filter limit", func(r *Request) { r.ServiceUUIDs = make([]string, MaxServiceUUIDs+1) }},
		{"missing duration", func(r *Request) { r.DurationMillis = 0 }},
		{"excess duration", func(r *Request) { r.DurationMillis++ }},
		{"missing result limit", func(r *Request) { r.MaxResults = 0 }},
		{"excess result limit", func(r *Request) { r.MaxResults++ }},
		{"other operation", func(r *Request) { r.Operation = Connect }},
		{"unknown operation", func(r *Request) { r.Operation = "bond" }},
		{"unexpected device ID", func(r *Request) { r.DeviceID = validDeviceID }},
		{"unexpected session ID", func(r *Request) { r.SessionID = validSessionID }},
		{"unexpected timeout", func(r *Request) { r.TimeoutMillis = 500 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := valid
			test.change(&request)
			if err := request.Validate(); err == nil {
				t.Fatal("accepted invalid scan")
			}
		})
	}
}

func TestScanResultMatchesRequest(t *testing.T) {
	request := Request{Operation: Scan, ServiceUUIDs: []string{heartRate}, DurationMillis: 500, MaxResults: 2}
	first := Device{ID: validDeviceID, ServiceUUIDs: []string{heartRate}, RSSI: -127}
	second := Device{ID: "ble-0123456789abcdef0123456789abcde0", ServiceUUIDs: []string{heartRate}, RSSI: 126}
	third := Device{ID: "ble-0123456789abcdef0123456789abcde1", ServiceUUIDs: []string{heartRate}, RSSI: -61}
	valid := []Device{first, second}
	for _, devices := range [][]Device{{}, valid} {
		if err := request.Accept(Result{Devices: devices}); err != nil {
			t.Fatal(err)
		}
	}
	for _, devices := range [][]Device{
		nil, {first, first}, {first, second, third},
		{{ID: "00:11:22:aa:bb:cc", ServiceUUIDs: first.ServiceUUIDs, RSSI: -61}},
		{{ID: first.ID, ServiceUUIDs: []string{battery}}},
		{{ID: first.ID, ServiceUUIDs: []string{heartRate, heartRate}}},
		{{ID: first.ID, ServiceUUIDs: first.ServiceUUIDs, RSSI: -128}},
		{{ID: first.ID}},
	} {
		if err := request.Accept(Result{Devices: devices}); err == nil {
			t.Errorf("accepted invalid result %+v", devices)
		}
	}
	if err := request.Accept(Result{Devices: []Device{first}, SessionID: validSessionID}); err == nil {
		t.Error("accepted GATT session ID in scan result")
	}
	request.ServiceUUIDs = append(slices.Clone(request.ServiceUUIDs), battery)
	if err := request.Accept(Result{Devices: []Device{{ID: first.ID, ServiceUUIDs: []string{heartRate, heartRate}}}}); err == nil {
		t.Error("accepted a repeated advertised UUID within the filter count")
	}
}

func TestConnectValidationAndResults(t *testing.T) {
	valid := Request{Operation: Connect, DeviceID: validDeviceID, ServiceUUIDs: []string{heartRate}, TimeoutMillis: MaxTimeoutMillis}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	noFilter := Request{Operation: Connect, DeviceID: validDeviceID}
	if err := noFilter.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"missing device ID", func(r *Request) { r.DeviceID = "" }},
		{"raw MAC address", func(r *Request) { r.DeviceID = "AA:BB:CC:DD:EE:FF" }},
		{"session ID as device ID", func(r *Request) { r.DeviceID = validSessionID }},
		{"negative timeout", func(r *Request) { r.TimeoutMillis = -1 }},
		{"excess timeout", func(r *Request) { r.TimeoutMillis = MaxTimeoutMillis + 1 }},
		{"too many service UUIDs", func(r *Request) { r.ServiceUUIDs = makeUUIDs(MaxServiceUUIDs + 1) }},
		{"duplicate service UUID", func(r *Request) { r.ServiceUUIDs = []string{heartRate, heartRate} }},
		{"uppercase service UUID", func(r *Request) { r.ServiceUUIDs = []string{"0000180D-0000-1000-8000-00805f9b34fb"} }},
		{"unexpected session ID", func(r *Request) { r.SessionID = validSessionID }},
		{"unexpected duration", func(r *Request) { r.DurationMillis = 100 }},
		{"unexpected data", func(r *Request) { r.Data = []byte{1} }},
	} {
		t.Run("request/"+test.name, func(t *testing.T) {
			req := valid
			test.change(&req)
			if err := req.Validate(); err == nil {
				t.Fatal("accepted invalid connect request")
			}
		})
	}

	good := Result{
		SessionID: validSessionID,
		Services:  []Service{{UUID: heartRate, CharacteristicUUIDs: []string{heartRateValue}}},
	}
	if err := valid.Accept(good); err != nil {
		t.Fatal(err)
	}
	if err := valid.Accept(Result{SessionID: validSessionID, Services: []Service{}}); err != nil {
		t.Fatal(err)
	}
	if err := valid.Accept(Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate, CharacteristicUUIDs: []string{}}}}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		result Result
	}{
		{"missing session ID", Result{Services: good.Services}},
		{"raw MAC as session ID", Result{SessionID: "AA:BB:CC:DD:EE:FF", Services: good.Services}},
		{"device ID as session ID", Result{SessionID: validDeviceID, Services: good.Services}},
		{"nil services", Result{SessionID: validSessionID}},
		{"service outside filter", Result{SessionID: validSessionID, Services: []Service{{UUID: battery, CharacteristicUUIDs: []string{batteryLevel}}}}},
		{"duplicate service", Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate, CharacteristicUUIDs: []string{}}, {UUID: heartRate, CharacteristicUUIDs: []string{}}}}},
		{"nil characteristics", Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate}}}},
		{"duplicate characteristic", Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate, CharacteristicUUIDs: []string{heartRateValue, heartRateValue}}}}},
		{"uppercase characteristic", Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate, CharacteristicUUIDs: []string{"00002A37-0000-1000-8000-00805f9b34fb"}}}}},
		{"too many characteristics", Result{SessionID: validSessionID, Services: []Service{{UUID: heartRate, CharacteristicUUIDs: makeUUIDs(MaxCharacteristics + 1)}}}},
		{"unexpected data", Result{SessionID: validSessionID, Services: good.Services, Data: []byte{1}}},
		{"unexpected devices", Result{SessionID: validSessionID, Services: good.Services, Devices: []Device{}}},
	} {
		t.Run("result/"+test.name, func(t *testing.T) {
			if err := valid.Accept(test.result); err == nil {
				t.Fatal("accepted invalid connect result")
			}
		})
	}
	tooManyServices := make([]Service, MaxServices+1)
	for i, uuid := range makeUUIDs(MaxServices + 1) {
		tooManyServices[i] = Service{UUID: uuid, CharacteristicUUIDs: []string{}}
	}
	if err := noFilter.Accept(Result{SessionID: validSessionID, Services: tooManyServices}); err == nil {
		t.Fatal("accepted connect result exceeding MaxServices")
	}
}

func TestDisconnectValidationAndResults(t *testing.T) {
	valid := Request{Operation: Disconnect, SessionID: validSessionID}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"missing session ID", func(r *Request) { r.SessionID = "" }},
		{"device ID instead of session ID", func(r *Request) { r.SessionID = validDeviceID }},
		{"unexpected timeout", func(r *Request) { r.TimeoutMillis = 500 }},
		{"unexpected service UUID", func(r *Request) { r.ServiceUUID = heartRate }},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := valid
			test.change(&req)
			if err := req.Validate(); err == nil {
				t.Fatal("accepted invalid disconnect request")
			}
		})
	}
	if err := valid.Accept(Result{}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Result{
		{SessionID: validSessionID},
		{Data: []byte{}},
		{Devices: []Device{}},
		{Services: []Service{}},
		{Notifications: []Notification{}},
	} {
		if err := valid.Accept(bad); err == nil {
			t.Errorf("accepted unexpected disconnect payload %+v", bad)
		}
	}
}

func TestReadAndWriteValidationAndResults(t *testing.T) {
	readReq := Request{
		Operation:          Read,
		SessionID:          validSessionID,
		ServiceUUID:        battery,
		CharacteristicUUID: batteryLevel,
		TimeoutMillis:      5000,
	}
	if err := readReq.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"bad session ID", func(r *Request) { r.SessionID = "bad" }},
		{"bad service UUID", func(r *Request) { r.ServiceUUID = "180f" }},
		{"bad characteristic UUID", func(r *Request) { r.CharacteristicUUID = "2a19" }},
		{"negative timeout", func(r *Request) { r.TimeoutMillis = -1 }},
		{"excess timeout", func(r *Request) { r.TimeoutMillis = MaxTimeoutMillis + 1 }},
		{"unexpected data", func(r *Request) { r.Data = []byte{1} }},
		{"unexpected withoutResponse", func(r *Request) { r.WithoutResponse = true }},
	} {
		t.Run("read/"+test.name, func(t *testing.T) {
			req := readReq
			test.change(&req)
			if err := req.Validate(); err == nil {
				t.Fatal("accepted invalid read request")
			}
		})
	}
	for _, okResult := range []Result{
		{Data: []byte{}},
		{Data: []byte{95}},
		{Data: make([]byte, MaxValueBytes)},
	} {
		if err := readReq.Accept(okResult); err != nil {
			t.Fatalf("rejected valid read result (len=%d): %v", len(okResult.Data), err)
		}
	}
	for _, badResult := range []Result{
		{},
		{Data: make([]byte, MaxValueBytes+1)},
		{Data: []byte{1}, SessionID: validSessionID},
		{Data: []byte{1}, Notifications: []Notification{}},
	} {
		if err := readReq.Accept(badResult); err == nil {
			t.Errorf("accepted invalid read result %+v", badResult)
		}
	}

	writeReq := Request{
		Operation:          Write,
		SessionID:          validSessionID,
		ServiceUUID:        heartRate,
		CharacteristicUUID: heartRateValue,
		Data:               []byte{0x01, 0x02},
		WithoutResponse:    true,
		TimeoutMillis:      MaxTimeoutMillis,
	}
	if err := writeReq.Validate(); err != nil {
		t.Fatal(err)
	}
	writeReq.WithoutResponse = false
	writeReq.Data = make([]byte, MaxValueBytes)
	if err := writeReq.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"empty data", func(r *Request) { r.Data = nil }},
		{"zero-length data", func(r *Request) { r.Data = []byte{} }},
		{"oversized data", func(r *Request) { r.Data = make([]byte, MaxValueBytes+1) }},
		{"excess timeout", func(r *Request) { r.TimeoutMillis = MaxTimeoutMillis + 1 }},
		{"unexpected duration", func(r *Request) { r.DurationMillis = 100 }},
	} {
		t.Run("write/"+test.name, func(t *testing.T) {
			req := writeReq
			test.change(&req)
			if err := req.Validate(); err == nil {
				t.Fatal("accepted invalid write request")
			}
		})
	}
	if err := writeReq.Accept(Result{}); err != nil {
		t.Fatal(err)
	}
	if err := writeReq.Accept(Result{Data: []byte{1}}); err == nil {
		t.Fatal("accepted data in write result")
	}
}

func TestReadNotificationsValidationAndResults(t *testing.T) {
	req := Request{
		Operation:          ReadNotifications,
		SessionID:          validSessionID,
		ServiceUUID:        heartRate,
		CharacteristicUUID: heartRateValue,
		DurationMillis:     MaxNotificationMillis,
		MaxNotifications:   MaxNotifications,
	}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*Request)
	}{
		{"missing duration", func(r *Request) { r.DurationMillis = 0 }},
		{"excess duration", func(r *Request) { r.DurationMillis = MaxNotificationMillis + 1 }},
		{"missing maxNotifications", func(r *Request) { r.MaxNotifications = 0 }},
		{"excess maxNotifications", func(r *Request) { r.MaxNotifications = MaxNotifications + 1 }},
		{"unexpected timeout", func(r *Request) { r.TimeoutMillis = 100 }},
		{"unexpected data", func(r *Request) { r.Data = []byte{1} }},
		{"unexpected withoutResponse", func(r *Request) { r.WithoutResponse = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			copyReq := req
			test.change(&copyReq)
			if err := copyReq.Validate(); err == nil {
				t.Fatal("accepted invalid read-notifications request")
			}
		})
	}
	bounded := req
	bounded.MaxNotifications = 2
	for _, okResult := range []Result{
		{Notifications: []Notification{}},
		{Notifications: []Notification{{Data: []byte{}, TimestampNanos: 0}, {Data: make([]byte, MaxValueBytes), TimestampNanos: 12345}}},
	} {
		if err := bounded.Accept(okResult); err != nil {
			t.Fatalf("rejected valid notifications result: %v", err)
		}
	}
	for _, badResult := range []Result{
		{},
		{Notifications: []Notification{{Data: nil, TimestampNanos: 1}}},
		{Notifications: []Notification{{Data: make([]byte, MaxValueBytes+1), TimestampNanos: 1}}},
		{Notifications: []Notification{{Data: []byte{1}, TimestampNanos: -1}}},
		{Notifications: []Notification{{Data: []byte{1}, TimestampNanos: 1}, {Data: []byte{2}, TimestampNanos: 2}, {Data: []byte{3}, TimestampNanos: 3}}},
		{Notifications: []Notification{}, Data: []byte{}},
	} {
		if err := bounded.Accept(badResult); err == nil {
			t.Errorf("accepted invalid notifications result %+v", badResult)
		}
	}
}

func TestResultJSONRoundTripPreservesEmptySlicesAndOmitsNil(t *testing.T) {
	cases := []struct {
		name  string
		value Result
		want  string
		check func(Result) bool
	}{
		{
			name:  "empty scan",
			value: Result{Devices: []Device{}},
			want:  `{"devices":[]}`,
			check: func(r Result) bool {
				return r.Devices != nil && len(r.Devices) == 0 && r.Data == nil && r.Services == nil && r.Notifications == nil
			},
		},
		{
			name:  "empty read value",
			value: Result{Data: []byte{}},
			want:  `{"data":""}`,
			check: func(r Result) bool { return r.Data != nil && len(r.Data) == 0 && r.Devices == nil },
		},
		{
			name:  "nonempty read value",
			value: Result{Data: []byte{0x01, 0x02}},
			want:  `{"data":"AQI="}`,
			check: func(r Result) bool { return bytes.Equal(r.Data, []byte{0x01, 0x02}) },
		},
		{
			name:  "empty notifications",
			value: Result{Notifications: []Notification{}},
			want:  `{"notifications":[]}`,
			check: func(r Result) bool { return r.Notifications != nil && len(r.Notifications) == 0 },
		},
		{
			name:  "connect with empty services",
			value: Result{SessionID: validSessionID, Services: []Service{}},
			want:  `{"sessionID":"` + validSessionID + `","services":[]}`,
			check: func(r Result) bool { return r.SessionID == validSessionID && r.Services != nil && len(r.Services) == 0 },
		},
		{
			name:  "empty disconnect or write",
			value: Result{},
			want:  `{}`,
			check: func(r Result) bool {
				return r.Devices == nil && r.SessionID == "" && r.Services == nil && r.Data == nil && r.Notifications == nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != tc.want {
				t.Fatalf("json = %s, want %s", raw, tc.want)
			}
			var decoded Result
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if !tc.check(decoded) {
				t.Fatalf("decoded result did not match: %+v", decoded)
			}
		})
	}
}

func makeUUIDs(n int) []string {
	out := make([]string, n)
	for i := range n {
		out[i] = fmt.Sprintf("0000%04x-0000-1000-8000-00805f9b34fb", 0x1800+i)
	}
	return out
}
