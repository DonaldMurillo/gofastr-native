package usb_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/usb"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validDeviceID  = "usb-0123456789abcdef0123456789abcdef"
	validDeviceID2 = "usb-fedcba9876543210fedcba9876543210"
	validSessionID = "usbs-0123456789abcdef0123456789abcdef"
)

func TestLibraryContract(t *testing.T) {
	def := usb.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Static(def.Manifest, def.Assets); len(problems) != 0 {
		t.Fatalf("unexpected static lint problems: %v", problems)
	}
	if def.Manifest.Name != usb.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion {
		t.Fatalf("unexpected manifest metadata: %+v", def.Manifest)
	}
	if def.Manifest.HasIOS() || def.Manifest.HasWebView() {
		t.Fatal("usb extension should declare only the Android adapter")
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrUSB" || len(def.Manifest.Android.Permissions) != 0 {
		t.Fatalf("unexpected Android manifest section: %+v", def.Manifest.Android)
	}
}

func TestRequestValidationAndDefaults(t *testing.T) {
	// Service() defaults omitted timeouts on open, write, and read to 2000ms.
	for _, tc := range []struct {
		name string
		req  usb.Request
	}{
		{"open default timeout", usb.Request{Operation: usb.Open, DeviceID: validDeviceID}},
		{"write default timeout", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte("ping")}},
		{"read default timeout", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 64}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op, err := usb.Service(tc.req)
			if err != nil {
				t.Fatalf("Service(%s): %v", tc.name, err)
			}
			var decoded usb.Request
			if err := json.Unmarshal([]byte(op.Payload), &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.TimeoutMillis != usb.DefaultTimeoutMillis {
				t.Fatalf("timeout = %d, want %d", decoded.TimeoutMillis, usb.DefaultTimeoutMillis)
			}
		})
	}

	// Valid requests for all 5 operations.
	validRequests := []usb.Request{
		{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403}, {VendorID: 0x10C4, ProductID: 0xEA60}, {DeviceClass: 2}}},
		{Operation: usb.Open, DeviceID: validDeviceID, InterfaceIndex: 0, TimeoutMillis: 1500},
		{Operation: usb.Open, DeviceID: validDeviceID, InterfaceIndex: usb.MaxInterfaceIndex, TimeoutMillis: usb.MaxTimeoutMillis},
		{Operation: usb.Write, SessionID: validSessionID, Data: bytes.Repeat([]byte("A"), usb.MaxTransferBytes), TimeoutMillis: usb.MaxTimeoutMillis},
		{Operation: usb.Read, SessionID: validSessionID, MaxBytes: usb.MaxTransferBytes, TimeoutMillis: 1},
		{Operation: usb.Close, SessionID: validSessionID},
	}
	reg, err := extension.New(usb.Definition())
	if err != nil {
		t.Fatal(err)
	}
	for i, req := range validRequests {
		op, err := usb.Service(req)
		if err != nil {
			t.Fatalf("valid[%d] Service: %v", i, err)
		}
		if err := reg.ValidateService(*op); err != nil {
			t.Fatalf("valid[%d] ValidateService: %v", i, err)
		}
	}

	// Open with omitted timeout on the wire is also accepted by ValidateService.
	if err := reg.ValidateService(extension.ServiceOperation{
		Name:    usb.Name,
		Payload: fmt.Sprintf(`{"operation":"open","deviceID":%q}`, validDeviceID),
	}); err != nil {
		t.Fatalf("open with omitted wire timeout failed: %v", err)
	}

	// Build 9 unique filters for bound check.
	nineFilters := make([]usb.Filter, 9)
	for i := range nineFilters {
		nineFilters[i] = usb.Filter{VendorID: uint16(i + 1)}
	}

	invalidRequests := []struct {
		name string
		req  usb.Request
	}{
		{"unknown operation", usb.Request{Operation: "reset"}},
		{"discover no filters", usb.Request{Operation: usb.Discover}},
		{"discover too many filters", usb.Request{Operation: usb.Discover, Filters: nineFilters}},
		{"discover empty filter", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{}}}},
		{"discover duplicate filter", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403}, {VendorID: 0x0403}}}},
		{"discover with deviceID", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, DeviceID: validDeviceID}},
		{"discover with sessionID", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, SessionID: validSessionID}},
		{"discover with interfaceIndex", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, InterfaceIndex: 1}},
		{"discover with data", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, Data: []byte{1}}},
		{"discover with maxBytes", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, MaxBytes: 1}},
		{"discover with timeout", usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 1}}, TimeoutMillis: 100}},
		{"open raw device path", usb.Request{Operation: usb.Open, DeviceID: "/dev/bus/usb/001/002"}},
		{"open uppercase deviceID", usb.Request{Operation: usb.Open, DeviceID: "usb-0123456789ABCDEF0123456789ABCDEF"}},
		{"open sessionID prefix", usb.Request{Operation: usb.Open, DeviceID: validSessionID}},
		{"open negative interface", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, InterfaceIndex: -1}},
		{"open oversized interface", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, InterfaceIndex: 256}},
		{"open negative timeout", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, TimeoutMillis: -1}},
		{"open oversized timeout", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, TimeoutMillis: usb.MaxTimeoutMillis + 1}},
		{"open with filters", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, Filters: []usb.Filter{{VendorID: 1}}}},
		{"open with sessionID", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, SessionID: validSessionID}},
		{"open with data", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, Data: []byte{1}}},
		{"open with maxBytes", usb.Request{Operation: usb.Open, DeviceID: validDeviceID, MaxBytes: 8}},
		{"write invalid sessionID", usb.Request{Operation: usb.Write, SessionID: validDeviceID, Data: []byte{1}, TimeoutMillis: 100}},
		{"write empty data", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte{}, TimeoutMillis: 100}},
		{"write oversized data", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: make([]byte, usb.MaxTransferBytes+1), TimeoutMillis: 100}},
		{"write negative timeout", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte{1}, TimeoutMillis: -1}},
		{"write oversized timeout", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte{1}, TimeoutMillis: usb.MaxTimeoutMillis + 1}},
		{"write with deviceID", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte{1}, TimeoutMillis: 100, DeviceID: validDeviceID}},
		{"write with maxBytes", usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte{1}, TimeoutMillis: 100, MaxBytes: 4}},
		{"read invalid sessionID", usb.Request{Operation: usb.Read, SessionID: "bad", MaxBytes: 16, TimeoutMillis: 100}},
		{"read zero maxBytes", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 0, TimeoutMillis: 100}},
		{"read oversized maxBytes", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: usb.MaxTransferBytes + 1, TimeoutMillis: 100}},
		{"read negative timeout", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: -1}},
		{"read oversized timeout", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: usb.MaxTimeoutMillis + 1}},
		{"read with data", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: 100, Data: []byte{1}}},
		{"close invalid sessionID", usb.Request{Operation: usb.Close, SessionID: "usbs-short"}},
		{"close with timeout", usb.Request{Operation: usb.Close, SessionID: validSessionID, TimeoutMillis: 100}},
		{"close with deviceID", usb.Request{Operation: usb.Close, SessionID: validSessionID, DeviceID: validDeviceID}},
	}
	for _, tc := range invalidRequests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := usb.Service(tc.req); err == nil {
				t.Fatalf("Service accepted invalid request %s", tc.name)
			}
		})
	}

	// Raw wire JSON checks: unknown fields, trailing JSON, zero wire timeout on write/read.
	invalidPayloads := []string{
		`{"operation":"discover","filters":[{"vendorID":1}],"unknown":true}`,
		`{"operation":"discover","filters":[{"vendorID":1,"serial":"ABC"}]}`,
		`{"operation":"discover","filters":[{"vendorID":1}]} {}`,
		fmt.Sprintf(`{"operation":"write","sessionID":%q,"data":"AQ==","timeoutMillis":0}`, validSessionID),
		fmt.Sprintf(`{"operation":"read","sessionID":%q,"maxBytes":16,"timeoutMillis":0}`, validSessionID),
		fmt.Sprintf(`{"operation":"close","sessionID":%q,"filters":[]}`, validSessionID),
		fmt.Sprintf(`{"operation":"open","deviceID":%q,"data":""}`, validDeviceID),
	}
	for _, payload := range invalidPayloads {
		err := reg.ValidateService(extension.ServiceOperation{Name: usb.Name, Payload: payload})
		if err == nil {
			t.Fatalf("ValidateService accepted invalid payload %s", payload)
		}
		if strings.Contains(err.Error(), "ABC") || strings.Contains(err.Error(), "/dev/") {
			t.Fatalf("error leaked input text: %v", err)
		}
	}
}

func TestResultValidationAndAcceptService(t *testing.T) {
	reg, err := extension.New(usb.Definition())
	if err != nil {
		t.Fatal(err)
	}

	discoverOp, err := usb.Service(usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403, ProductID: 0x6001}}})
	if err != nil {
		t.Fatal(err)
	}
	openOp, err := usb.Service(usb.Request{Operation: usb.Open, DeviceID: validDeviceID})
	if err != nil {
		t.Fatal(err)
	}
	writeOp, err := usb.Service(usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte("hello"), TimeoutMillis: 1000})
	if err != nil {
		t.Fatal(err)
	}
	readOp, err := usb.Service(usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: 1000})
	if err != nil {
		t.Fatal(err)
	}
	closeOp, err := usb.Service(usb.Request{Operation: usb.Close, SessionID: validSessionID})
	if err != nil {
		t.Fatal(err)
	}

	// Valid results for every operation.
	validCases := []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"discover empty", *discoverOp, `{"operation":"discover","devices":[]}`},
		{"discover match", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"FT232R USB UART"}]}`, validDeviceID)},
		{"open", *openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64}`, validSessionID)},
		{"write full", *writeOp, `{"operation":"write","bytesTransferred":5}`},
		{"write partial", *writeOp, `{"operation":"write","bytesTransferred":2}`},
		{"read bytes", *readOp, fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString([]byte("world")))},
		{"read empty", *readOp, `{"operation":"read","data":""}`},
		{"close", *closeOp, `{"operation":"close","closed":true}`},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := reg.AcceptService(tc.op, tc.raw); err != nil {
				t.Fatalf("AcceptService rejected valid result: %v", err)
			}
			res, err := usb.DecodeResult(tc.raw)
			if err != nil {
				t.Fatalf("DecodeResult rejected valid result: %v", err)
			}
			if res.Operation == "" {
				t.Fatal("decoded empty operation")
			}
		})
	}

	// Build 17 devices for oversized discover result.
	tooMany := make([]usb.Device, usb.MaxDevices+1)
	for i := range tooMany {
		tooMany[i] = usb.Device{
			ID:             fmt.Sprintf("usb-%032x", i+1),
			VendorID:       0x0403,
			ProductID:      0x6001,
			InterfaceCount: 1,
		}
	}
	tooManyJSON, _ := json.Marshal(usb.Result{Operation: usb.Discover, Devices: tooMany})

	invalidCases := []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"discover unknown serialNumber field", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"serialNumber":"SN-SECRET"}]}`, validDeviceID)},
		{"discover unknown devicePath field", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"devicePath":"/dev/bus/usb/001/002"}]}`, validDeviceID)},
		{"discover missing devices", *discoverOp, `{"operation":"discover"}`},
		{"discover too many devices", *discoverOp, string(tooManyJSON)},
		{"discover duplicate id", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false},{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`, validDeviceID, validDeviceID)},
		{"discover raw path id", *discoverOp, `{"operation":"discover","devices":[{"id":"/dev/bus/usb/001/002","vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`},
		{"discover unmatched filter", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":9999,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`, validDeviceID)},
		{"discover control char productName", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"bad\nname"}]}`, validDeviceID)},
		{"discover oversized productName", *discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":%q}]}`, validDeviceID, strings.Repeat("x", usb.MaxProductNameBytes+1))},
		{"discover wrong operation", *discoverOp, `{"operation":"close","closed":true}`},
		{"discover extra closed field", *discoverOp, `{"operation":"discover","devices":[],"closed":true}`},
		{"open bad session id", *openOp, `{"operation":"open","sessionID":"usb-0123456789abcdef0123456789abcdef","maxPacketSizeIn":64,"maxPacketSizeOut":64}`},
		{"open zero packet size", *openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":0,"maxPacketSizeOut":64}`, validSessionID)},
		{"open oversized packet size", *openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":65536}`, validSessionID)},
		{"open trailing json", *openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64} {}`, validSessionID)},
		{"write zero transferred", *writeOp, `{"operation":"write","bytesTransferred":0}`},
		{"write exceeds payload len", *writeOp, `{"operation":"write","bytesTransferred":6}`},
		{"write missing field", *writeOp, `{"operation":"write"}`},
		{"read missing data", *readOp, `{"operation":"read"}`},
		{"read exceeds maxBytes", *readOp, fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString(make([]byte, 17)))},
		{"close false", *closeOp, `{"operation":"close","closed":false}`},
		{"close extra sessionID", *closeOp, fmt.Sprintf(`{"operation":"close","closed":true,"sessionID":%q}`, validSessionID)},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := reg.AcceptService(tc.op, tc.raw)
			if err == nil {
				t.Fatalf("AcceptService accepted invalid case %s: %s", tc.name, tc.raw)
			}
			if strings.Contains(err.Error(), "SN-SECRET") || strings.Contains(err.Error(), "/dev/bus/usb") {
				t.Fatalf("error message leaked sensitive data: %v", err)
			}
		})
	}
}

func TestEndToEndNativeUIServiceAdmission(t *testing.T) {
	var lastResult usb.Result
	var lastStatus nativeui.EffectStatus

	route := nativeui.Route{
		Path: "/usb",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "USB Accessory",
				Text:  "Manage attached USB accessories",
				Actions: []nativeui.Action{
					{ID: "discover", Label: "Discover"},
					{ID: "open", Label: "Open"},
					{ID: "write", Label: "Write"},
					{ID: "read", Label: "Read"},
					{ID: "close", Label: "Close"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"discover": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := usb.Service(usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403}}})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
			},
			"open": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := usb.Service(usb.Request{Operation: usb.Open, DeviceID: validDeviceID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
			},
			"write": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := usb.Service(usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte("AT\r\n")})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
			},
			"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := usb.Service(usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 32})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
			},
			"close": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := usb.Service(usb.Request{Operation: usb.Close, SessionID: validSessionID})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"usb": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				lastStatus = res.Status
				if res.Status == nativeui.EffectCompleted {
					decoded, err := usb.DecodeResult(res.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					lastResult = decoded
				}
				return nativeui.Result{Announcement: string(res.Status)}, nil
			},
		},
	}

	// Unregistered app must reject issuing the USB service operation.
	plainApp, err := nativeui.New("/usb", route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plainApp.Dispatch(context.Background(), "/usb", "discover", nil); err == nil {
		t.Fatal("app without usb.Definition() issued USB service operation")
	}

	// Registered app admits valid flow and rejects tampered results.
	app, err := nativeui.NewWithExtensions("/usb", []extension.Definition{usb.Definition()}, route)
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, "/usb", "android", usb.Name)

	// 1. Discover
	issued := session.Action("discover", nil)
	if issued.Error != nil || issued.ServiceID == "" || issued.Response.Service.Extension.Name != usb.Name {
		t.Fatalf("discover not issued: %+v", issued)
	}
	// Tampered discover result containing raw serialNumber must fail validation.
	bad := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"serialNumber":"RAW-SERIAL"}]}`, validDeviceID),
	})
	if bad.Error == nil || bad.Error.Code != "validation" {
		t.Fatalf("tampered discover result was not rejected: %+v", bad)
	}
	// Valid discover result completes.
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"USB Serial"}]}`, validDeviceID),
	})
	if done.Error != nil || lastStatus != nativeui.EffectCompleted || len(lastResult.Devices) != 1 || lastResult.Devices[0].ID != validDeviceID {
		t.Fatalf("discover completion unexpected: reply=%+v status=%s result=%+v", done, lastStatus, lastResult)
	}

	// 2. Open denied outcome reaches continuation cleanly.
	issued = session.Action("open", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "USB device permission was denied."})
	if done.Error != nil || lastStatus != nativeui.EffectDenied {
		t.Fatalf("open denied unexpected: reply=%+v status=%s", done, lastStatus)
	}

	// 3. Open completed.
	issued = session.Action("open", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64}`, validSessionID),
	})
	if done.Error != nil || lastResult.SessionID != validSessionID || lastResult.MaxPacketSizeIn != 64 {
		t.Fatalf("open completed unexpected: reply=%+v result=%+v", done, lastResult)
	}

	// 4. Write completed.
	issued = session.Action("write", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"write","bytesTransferred":4}`,
	})
	if done.Error != nil || lastResult.BytesTransferred != 4 {
		t.Fatalf("write completed unexpected: reply=%+v result=%+v", done, lastResult)
	}

	// 5. Read oversized rejected, valid read completed.
	issued = session.Action("read", nil)
	bad = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString(make([]byte, 33))),
	})
	if bad.Error == nil || bad.Error.Code != "validation" {
		t.Fatalf("oversized read was not rejected: %+v", bad)
	}
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString([]byte("OK\r\n"))),
	})
	if done.Error != nil || string(lastResult.Data) != "OK\r\n" {
		t.Fatalf("read completed unexpected: reply=%+v result=%+v", done, lastResult)
	}

	// 6. Close completed.
	issued = session.Action("close", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"close","closed":true}`,
	})
	if done.Error != nil || !lastResult.Closed {
		t.Fatalf("close completed unexpected: reply=%+v result=%+v", done, lastResult)
	}
}
