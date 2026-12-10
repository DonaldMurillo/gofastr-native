package bluetoothle

import (
	"slices"
	"testing"
)

const (
	heartRate = "0000180d-0000-1000-8000-00805f9b34fb"
	battery   = "0000180f-0000-1000-8000-00805f9b34fb"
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
		{"other operation", func(r *Request) { r.Operation = "connect" }},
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
	first := Device{ID: "ble-0123456789abcdef0123456789abcdef", ServiceUUIDs: []string{heartRate}, RSSI: -127}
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
	request.ServiceUUIDs = append(slices.Clone(request.ServiceUUIDs), battery)
	if err := request.Accept(Result{Devices: []Device{{ID: first.ID, ServiceUUIDs: []string{heartRate, heartRate}}}}); err == nil {
		t.Error("accepted a repeated advertised UUID within the filter count")
	}
}
