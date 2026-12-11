package nativeui

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

const (
	bleTestHeartRate      = "0000180d-0000-1000-8000-00805f9b34fb"
	bleTestBattery        = "0000180f-0000-1000-8000-00805f9b34fb"
	bleTestCharacteristic = "00002a37-0000-1000-8000-00805f9b34fb"
	bleTestDeviceID       = "ble-0123456789abcdef0123456789abcdef"
	bleTestSessionID      = "bles-0123456789abcdef0123456789abcdef"
)

func allBluetoothLEOperations() []string {
	return []string{
		bluetoothle.Scan,
		bluetoothle.Connect,
		bluetoothle.Disconnect,
		bluetoothle.Read,
		bluetoothle.Write,
		bluetoothle.ReadNotifications,
	}
}

func bluetoothLEHello(renderer string, operations ...string) *Hello {
	hello := serviceHello(renderer)
	if len(operations) == 0 {
		hello.Capabilities[CapabilityBluetoothLE] = SupportUnavailable
		return hello
	}
	hello.Capabilities[CapabilityBluetoothLE] = SupportAvailable
	if slices.Contains(operations, bluetoothle.Connect) {
		hello.Capabilities[CapabilityBluetoothLEGATT] = SupportAvailable
	}
	hello.Operations = map[Capability][]string{CapabilityBluetoothLE: operations}
	return hello
}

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
		contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Connect) != SupportUnavailable ||
		contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Disconnect) != SupportUnavailable ||
		contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Read) != SupportUnavailable ||
		contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Write) != SupportUnavailable ||
		contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.ReadNotifications) != SupportUnavailable {
		t.Fatalf("scan-only contract: %+v %v", contract, err)
	}
	hello.Operations = map[Capability][]string{CapabilityBluetoothLE: allBluetoothLEOperations()}
	contract, err = Negotiate(hello)
	if err != nil || contract.OperationSupport(CapabilityBluetoothLE, bluetoothle.Scan) != SupportAvailable {
		t.Fatalf("unmarked BLE hello lost scan: %+v %v", contract, err)
	}
	for _, op := range allBluetoothLEOperations()[1:] {
		if contract.OperationSupport(CapabilityBluetoothLE, op) != SupportUnavailable {
			t.Errorf("unmarked BLE hello enabled %q", op)
		}
	}
	// Use the wire name so this test also exercises the old negotiator.
	hello.Capabilities["bluetooth-le-gatt/v1"] = SupportAvailable
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatalf("full BLE contract: %v", err)
	}
	for _, op := range allBluetoothLEOperations() {
		if contract.OperationSupport(CapabilityBluetoothLE, op) != SupportAvailable {
			t.Fatalf("operation %q was not available in contract: %+v", op, contract)
		}
	}
}

func TestBluetoothLEServiceContent(t *testing.T) {
	request := ServiceRequest{ID: "scan", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Scan, ServiceUUIDs: []string{bleTestHeartRate},
		DurationMillis: 500, MaxResults: 1,
	}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityBluetoothLE {
		t.Fatalf("Bluetooth LE request: %v", err)
	}
	committing := request
	committing.Commit = true
	if committing.Validate() == nil {
		t.Fatal("accepted committing Bluetooth LE service request")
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
	disconnect := ServiceRequest{ID: "disc", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Disconnect, SessionID: bleTestSessionID,
	}}
	if err := disconnect.accept(ServiceResult{Status: EffectCompleted}); err != nil {
		t.Fatalf("disconnect should accept empty nil result: %v", err)
	}
	if err := disconnect.accept(ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{}}); err != nil {
		t.Fatalf("disconnect should accept empty result struct: %v", err)
	}
	if disconnect.accept(ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{SessionID: bleTestSessionID}}) == nil {
		t.Fatal("disconnect accepted unexpected payload")
	}
	write := ServiceRequest{ID: "wr", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Write, SessionID: bleTestSessionID,
		ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic,
		Data: []byte{1, 2}, TimeoutMillis: 1000,
	}}
	if err := write.accept(ServiceResult{Status: EffectCompleted}); err != nil {
		t.Fatalf("write should accept empty nil result: %v", err)
	}
	if write.accept(ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{Data: []byte{1}}}) == nil {
		t.Fatal("write accepted unexpected data payload")
	}
}

func TestBluetoothLEPerOperationSupportEnforcement(t *testing.T) {
	requests := map[string]*bluetoothle.Request{
		bluetoothle.Scan: {
			Operation: bluetoothle.Scan, ServiceUUIDs: []string{bleTestHeartRate},
			DurationMillis: 500, MaxResults: 1,
		},
		bluetoothle.Connect: {
			Operation: bluetoothle.Connect, DeviceID: bleTestDeviceID,
			ServiceUUIDs: []string{bleTestHeartRate}, TimeoutMillis: 1000,
		},
		bluetoothle.Disconnect: {
			Operation: bluetoothle.Disconnect, SessionID: bleTestSessionID,
		},
		bluetoothle.Read: {
			Operation: bluetoothle.Read, SessionID: bleTestSessionID,
			ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic, TimeoutMillis: 1000,
		},
		bluetoothle.Write: {
			Operation: bluetoothle.Write, SessionID: bleTestSessionID,
			ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic,
			Data: []byte{0x42}, TimeoutMillis: 1000,
		},
		bluetoothle.ReadNotifications: {
			Operation: bluetoothle.ReadNotifications, SessionID: bleTestSessionID,
			ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic,
			DurationMillis: 500, MaxNotifications: 4,
		},
	}

	// An older Android renderer advertising only "scan" admits scan and refuses GATT operations.
	for op, bleReq := range requests {
		t.Run("scan-only/"+op, func(t *testing.T) {
			runtime, command := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", BluetoothLE: bleReq},
				func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
				nil, bluetoothLEHello("android", bluetoothle.Scan))
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, t.Context(), runtime, command)
			if op == bluetoothle.Scan {
				if reply.Error != nil || reply.ServiceID == "" {
					t.Fatalf("scan-only renderer refused scan: %+v", reply)
				}
			} else {
				if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
					t.Fatalf("scan-only renderer did not refuse %s as unsupported: %+v", op, reply)
				}
			}
		})
	}

	// Non-Android renderer refuses even if it advertises bluetooth-le/v1.
	t.Run("non-android", func(t *testing.T) {
		runtime, command := serviceFixtureWithHello(t, &ServiceRequest{ID: "device", BluetoothLE: requests[bluetoothle.Connect]},
			func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
			nil, bluetoothLEHello("webview", allBluetoothLEOperations()...))
		command.Kind, command.RequestID, command.Action = "action", "start", "start"
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		reply := serviceCommand(t, t.Context(), runtime, command)
		if reply.Error == nil || reply.Error.Code != "unsupported" {
			t.Fatalf("non-Android renderer admitted BLE connect: %+v", reply)
		}
	})
}

func TestBluetoothLEExplicitNonCommittingActionAndNoContinuationChaining(t *testing.T) {
	connectReq := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Connect, DeviceID: bleTestDeviceID, TimeoutMillis: 1000,
	}}
	// Committing screen action is refused.
	app, err := New("/ble", Route{
		Path: "/ble",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title:   "BLE",
				Text:    "Accessory",
				Actions: []Action{{ID: "commit-connect", Label: "Connect", Commit: true}, {ID: "clear-connect", Label: "Clear"}},
			}, nil
		},
		Actions: map[string]Handle{
			"commit-connect": func(context.Context, Request) (Result, error) { return Result{Service: connectReq}, nil },
			"clear-connect": func(context.Context, Request) (Result, error) {
				return Result{Service: connectReq, ClearDraft: true}, nil
			},
		},
		Services: map[string]ServiceRespond{"device": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(t.Context(), "/ble", "commit-connect", nil); err == nil {
		t.Fatal("committing action admitted Bluetooth LE request")
	}
	if _, err := app.Dispatch(t.Context(), "/ble", "clear-connect", nil); err == nil {
		t.Fatal("draft-clearing action admitted Bluetooth LE request")
	}

	// Continuation attempting to chain another Bluetooth LE request is refused.
	readReq := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Read, SessionID: bleTestSessionID,
		ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic, TimeoutMillis: 1000,
	}}
	runtime, command := serviceFixtureWithHello(t, connectReq, func(context.Context, Request, ServiceResult) (Result, error) {
		return Result{Service: readReq}, nil
	}, nil, bluetoothLEHello("android", allBluetoothLEOperations()...))
	shown := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "chained", shown.ServiceID
	command.ServiceResult = &ServiceResult{
		Status: EffectCompleted,
		BluetoothLE: &bluetoothle.Result{
			SessionID: bleTestSessionID,
			Services:  []bluetoothle.Service{{UUID: bleTestHeartRate, CharacteristicUUIDs: []string{bleTestCharacteristic}}},
		},
	}
	if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil {
		t.Fatalf("continuation chained another Bluetooth LE service request: %+v", reply)
	}
}

func TestBluetoothLEContinuationRejectsInvalidObservations(t *testing.T) {
	request := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
		Operation: bluetoothle.Scan, ServiceUUIDs: []string{bleTestHeartRate}, DurationMillis: 500, MaxResults: 1,
	}}
	calls := 0
	runtime, command := serviceFixtureWithHello(t, request, func(context.Context, Request, ServiceResult) (Result, error) {
		calls++
		return Result{}, nil
	}, nil, bluetoothLEHello("android", bluetoothle.Scan))
	shown := admitService(t, runtime, command)
	command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
	valid := bluetoothle.Device{ID: bleTestDeviceID, ServiceUUIDs: []string{bleTestHeartRate}, RSSI: -60}
	another := valid
	another.ID = "ble-0123456789abcdef0123456789abcde0"
	for _, tc := range []struct {
		name    string
		devices []bluetoothle.Device
	}{
		{"raw address", []bluetoothle.Device{{ID: "02:00:00:00:00:01", ServiceUUIDs: valid.ServiceUUIDs, RSSI: -60}}},
		{"unrequested service", []bluetoothle.Device{{ID: valid.ID, ServiceUUIDs: []string{bleTestBattery}, RSSI: -60}}},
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

func TestBluetoothLEGattContinuationValidation(t *testing.T) {
	t.Run("connect", func(t *testing.T) {
		req := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
			Operation: bluetoothle.Connect, DeviceID: bleTestDeviceID, ServiceUUIDs: []string{bleTestHeartRate}, TimeoutMillis: 1000,
		}}
		calls := 0
		runtime, command := serviceFixtureWithHello(t, req, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
			calls++
			if outcome.BluetoothLE == nil || outcome.BluetoothLE.SessionID != bleTestSessionID {
				t.Errorf("unexpected connect outcome: %+v", outcome)
			}
			return Result{}, nil
		}, nil, bluetoothLEHello("android", allBluetoothLEOperations()...))
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "conn-1", shown.ServiceID
		for _, bad := range []*bluetoothle.Result{
			{SessionID: "AA:BB:CC:DD:EE:FF", Services: []bluetoothle.Service{}},
			{SessionID: bleTestSessionID, Services: []bluetoothle.Service{{UUID: bleTestBattery, CharacteristicUUIDs: []string{}}}},
		} {
			command.ServiceResult = &ServiceResult{Status: EffectCompleted, BluetoothLE: bad}
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil || calls != 0 {
				t.Fatalf("invalid connect result reached continuation: %+v", reply)
			}
		}
		command.ServiceResult = &ServiceResult{
			Status: EffectCompleted,
			BluetoothLE: &bluetoothle.Result{
				SessionID: bleTestSessionID,
				Services:  []bluetoothle.Service{{UUID: bleTestHeartRate, CharacteristicUUIDs: []string{bleTestCharacteristic}}},
			},
		}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || calls != 1 {
			t.Fatalf("valid connect result failed: %+v", reply)
		}
	})

	t.Run("read-empty-and-oversized", func(t *testing.T) {
		req := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
			Operation: bluetoothle.Read, SessionID: bleTestSessionID,
			ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic, TimeoutMillis: 1000,
		}}
		var got []byte
		runtime, command := serviceFixtureWithHello(t, req, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
			got = outcome.BluetoothLE.Data
			return Result{}, nil
		}, nil, bluetoothLEHello("android", allBluetoothLEOperations()...))
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "read-1", shown.ServiceID
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{Data: make([]byte, bluetoothle.MaxValueBytes+1)}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil {
			t.Fatalf("oversized read reached continuation: %+v", reply)
		}
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, BluetoothLE: &bluetoothle.Result{Data: []byte{}}}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || got == nil || len(got) != 0 {
			t.Fatalf("zero-byte read failed: reply=%+v got=%#v", reply, got)
		}
	})

	t.Run("read-notifications", func(t *testing.T) {
		req := &ServiceRequest{ID: "device", BluetoothLE: &bluetoothle.Request{
			Operation: bluetoothle.ReadNotifications, SessionID: bleTestSessionID,
			ServiceUUID: bleTestHeartRate, CharacteristicUUID: bleTestCharacteristic,
			DurationMillis: 1000, MaxNotifications: 2,
		}}
		var got []bluetoothle.Notification
		runtime, command := serviceFixtureWithHello(t, req, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
			got = outcome.BluetoothLE.Notifications
			return Result{}, nil
		}, nil, bluetoothLEHello("android", allBluetoothLEOperations()...))
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "notif-1", shown.ServiceID
		command.ServiceResult = &ServiceResult{
			Status: EffectCompleted,
			BluetoothLE: &bluetoothle.Result{Notifications: []bluetoothle.Notification{
				{Data: []byte{1}, TimestampNanos: 1},
				{Data: []byte{2}, TimestampNanos: 2},
				{Data: []byte{3}, TimestampNanos: 3},
			}},
		}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil {
			t.Fatalf("oversized notifications list reached continuation: %+v", reply)
		}
		command.ServiceResult = &ServiceResult{
			Status: EffectCompleted,
			BluetoothLE: &bluetoothle.Result{Notifications: []bluetoothle.Notification{
				{Data: []byte{0x10, 0x48}, TimestampNanos: 100},
			}},
		}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || len(got) != 1 || !bytes.Equal(got[0].Data, []byte{0x10, 0x48}) {
			t.Fatalf("valid notification failed: reply=%+v got=%+v", reply, got)
		}
	})
}
