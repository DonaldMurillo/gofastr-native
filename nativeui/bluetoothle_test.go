package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestBluetoothLECapability(t *testing.T) {
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityBluetoothLE: SupportUnavailable,
	}}
	contract, err := Negotiate(hello)
	if err != nil || contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Scan) != SupportUnavailable {
		t.Fatalf("unavailable scan: %+v %v", contract, err)
	}
	hello.Capabilities[CapabilityBluetoothLE] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityBluetoothLE: {bluetoothle.Scan}}
	contract, err = Negotiate(hello)
	if err != nil || contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Scan) != SupportAvailable ||
		contract.OperationSupport(CapabilityBluetoothLE, "connect") != SupportUnavailable {
		t.Fatalf("scan-only contract: %+v %v", contract, err)
	}
}

func TestBluetoothLEServiceContent(t *testing.T) {
	request := ServiceRequest{ID: "scan", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Scan, ServiceUUIDs: []string{"0000180d-0000-1000-8000-00805f9b34fb"},
		DurationMillis: 500, MaxResults: 1,
	}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityBluetoothLE {
		t.Fatalf("Bluetooth LE request: %v", err)
	}
	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "text"}}
	combined := request
	combined.Clipboard = other.Clipboard
	if combined.Validate() == nil {
		t.Fatal("accepted two operations")
	}
	empty := &bluetoothle.Result{Devices: []bluetoothle.Device{}}
	if request.accept(ServiceResult{Status: EffectCompleted}) == nil ||
		request.accept(ServiceResult{Status: EffectCancelled, BluetoothLE: empty}) == nil ||
		other.accept(ServiceResult{Status: EffectCompleted, BluetoothLE: empty}) == nil {
		t.Fatal("accepted missing, unsuccessful, or unrelated scan content")
	}
}

func TestBluetoothLEContinuationRejectsInvalidObservations(t *testing.T) {
	const requested = "0000180d-0000-1000-8000-00805f9b34fb"
	const other = "0000180f-0000-1000-8000-00805f9b34fb"
	request := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Scan, ServiceUUIDs: []string{requested}, DurationMillis: 500, MaxResults: 1,
	}}
	calls := 0
	runtime, command := serviceFixtureForRenderer(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
		calls++
		return Result{}, nil
	}, nil, "android")
	shown := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
	valid := bluetoothle.Device{ID: "ble-0123456789abcdef0123456789abcdef", ServiceUUIDs: []string{requested}, RSSI: -60}
	another := valid
	another.ID = "ble-0123456789abcdef0123456789abcde0"
	for _, tc := range []struct {
		name    string
		devices []bluetoothle.Device
	}{
		{"raw address", []bluetoothle.Device{{ID: "02:00:00:00:00:01", ServiceUUIDs: valid.ServiceUUIDs, RSSI: -60}}},
		{"unrequested service", []bluetoothle.Device{{ID: valid.ID, ServiceUUIDs: []string{other}, RSSI: -60}}},
		{"too many devices", []bluetoothle.Device{valid, another}},
	} {
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{Devices: tc.devices}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil || calls != 0 {
			t.Fatalf("%s reached the scan continuation: %+v", tc.name, reply)
		}
	}
	command.ServiceResult = &ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{Devices: []bluetoothle.Device{valid}}}
	if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
		t.Fatalf("valid scan observation did not reach the continuation: %+v", reply)
	}
}
