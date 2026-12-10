package nativeui

import (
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
