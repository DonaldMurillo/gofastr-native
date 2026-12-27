package usb_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/usb"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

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
	if def.Manifest.Name != usb.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion || def.Manifest.HasIOS() || def.Manifest.HasWebView() ||
		def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrUSB" || len(def.Manifest.Android.Permissions) != 0 {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestRequestValidationAndDefaults(t *testing.T) {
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
			if err := json.Unmarshal([]byte(op.Payload), &decoded); err != nil || decoded.TimeoutMillis != usb.DefaultTimeoutMillis {
				t.Fatalf("timeout = %d (err=%v), want %d", decoded.TimeoutMillis, err, usb.DefaultTimeoutMillis)
			}
		})
	}
	reg, err := extension.New(usb.Definition())
	mustErr(t, err)
	for i, req := range []usb.Request{
		{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403}, {VendorID: 0x10C4, ProductID: 0xEA60}, {DeviceClass: 2}}},
		{Operation: usb.Open, DeviceID: validDeviceID, TimeoutMillis: 1500},
		{Operation: usb.Open, DeviceID: validDeviceID, InterfaceIndex: usb.MaxInterfaceIndex, TimeoutMillis: usb.MaxTimeoutMillis},
		{Operation: usb.Write, SessionID: validSessionID, Data: bytes.Repeat([]byte("A"), usb.MaxTransferBytes), TimeoutMillis: usb.MaxTimeoutMillis},
		{Operation: usb.Read, SessionID: validSessionID, MaxBytes: usb.MaxTransferBytes, TimeoutMillis: 1},
		{Operation: usb.Close, SessionID: validSessionID},
	} {
		op, err := usb.Service(req)
		mustErrIf(t, err != nil || reg.ValidateService(*op) != nil, "valid[%d] failed: %v", i, err)
	}
	mustErrf(t, reg.ValidateService(extension.ServiceOperation{Name: usb.Name, Payload: fmt.Sprintf(`{"operation":"open","deviceID":%q}`, validDeviceID)}), "open with omitted wire timeout failed")
	nineFilters := make([]usb.Filter, 9)
	for i := range nineFilters {
		nineFilters[i] = usb.Filter{VendorID: uint16(i + 1)}
	}
	for _, tc := range []struct {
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
		{"read zero maxBytes", usb.Request{Operation: usb.Read, SessionID: validSessionID, TimeoutMillis: 100}},
		{"read oversized maxBytes", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: usb.MaxTransferBytes + 1, TimeoutMillis: 100}},
		{"read negative timeout", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: -1}},
		{"read oversized timeout", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: usb.MaxTimeoutMillis + 1}},
		{"read with data", usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: 100, Data: []byte{1}}},
		{"close invalid sessionID", usb.Request{Operation: usb.Close, SessionID: "usbs-short"}},
		{"close with timeout", usb.Request{Operation: usb.Close, SessionID: validSessionID, TimeoutMillis: 100}},
		{"close with deviceID", usb.Request{Operation: usb.Close, SessionID: validSessionID, DeviceID: validDeviceID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := usb.Service(tc.req); err == nil {
				t.Fatalf("Service accepted invalid request %s", tc.name)
			}
		})
	}
	for _, payload := range []string{
		`{"operation":"discover","filters":[{"vendorID":1}],"unknown":true}`,
		`{"operation":"discover","filters":[{"vendorID":1,"serial":"ABC"}]}`,
		`{"operation":"discover","filters":[{"vendorID":1}]} {}`,
		fmt.Sprintf(`{"operation":"write","sessionID":%q,"data":"AQ==","timeoutMillis":0}`, validSessionID),
		fmt.Sprintf(`{"operation":"read","sessionID":%q,"maxBytes":16,"timeoutMillis":0}`, validSessionID),
		fmt.Sprintf(`{"operation":"close","sessionID":%q,"filters":[]}`, validSessionID),
		fmt.Sprintf(`{"operation":"open","deviceID":%q,"data":""}`, validDeviceID),
	} {
		err := reg.ValidateService(extension.ServiceOperation{Name: usb.Name, Payload: payload})
		mustErrIf(t, err == nil || strings.Contains(err.Error(), "ABC") || strings.Contains(err.Error(), "/dev/"), "payload %s: err=%v", payload, err)
	}
}

func TestResultValidationAndAcceptService(t *testing.T) {
	reg, err := extension.New(usb.Definition())
	mustErr(t, err)
	mustOp := func(req usb.Request) extension.ServiceOperation {
		t.Helper()
		op, err := usb.Service(req)
		mustErr(t, err)
		return *op
	}
	discoverOp := mustOp(usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403, ProductID: 0x6001}}})
	openOp := mustOp(usb.Request{Operation: usb.Open, DeviceID: validDeviceID})
	writeOp := mustOp(usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte("hello"), TimeoutMillis: 1000})
	readOp := mustOp(usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 16, TimeoutMillis: 1000})
	closeOp := mustOp(usb.Request{Operation: usb.Close, SessionID: validSessionID})
	for _, tc := range []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"discover empty", discoverOp, `{"operation":"discover","devices":[]}`},
		{"discover match", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"FT232R USB UART"}]}`, validDeviceID)},
		{"open", openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64}`, validSessionID)},
		{"write full", writeOp, `{"operation":"write","bytesTransferred":5}`},
		{"write partial", writeOp, `{"operation":"write","bytesTransferred":2}`},
		{"read bytes", readOp, fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString([]byte("world")))},
		{"read empty", readOp, `{"operation":"read","data":""}`},
		{"close", closeOp, `{"operation":"close","closed":true}`},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			mustErrf(t, reg.AcceptService(tc.op, tc.raw), "AcceptService rejected valid result")
			if res, err := usb.DecodeResult(tc.raw); err != nil || res.Operation == "" {
				t.Fatalf("DecodeResult: %+v %v", res, err)
			}
		})
	}
	tooMany := make([]usb.Device, usb.MaxDevices+1)
	for i := range tooMany {
		tooMany[i] = usb.Device{ID: fmt.Sprintf("usb-%032x", i+1), VendorID: 0x0403, ProductID: 0x6001, InterfaceCount: 1}
	}
	tooManyJSON, _ := json.Marshal(usb.Result{Operation: usb.Discover, Devices: tooMany})
	for _, tc := range []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"discover unknown serialNumber field", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"serialNumber":"SN-SECRET"}]}`, validDeviceID)},
		{"discover unknown devicePath field", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"devicePath":"/dev/bus/usb/001/002"}]}`, validDeviceID)},
		{"discover missing devices", discoverOp, `{"operation":"discover"}`},
		{"discover too many devices", discoverOp, string(tooManyJSON)},
		{"discover duplicate id", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false},{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`, validDeviceID, validDeviceID)},
		{"discover raw path id", discoverOp, `{"operation":"discover","devices":[{"id":"/dev/bus/usb/001/002","vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`},
		{"discover unmatched filter", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":9999,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false}]}`, validDeviceID)},
		{"discover control char productName", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"bad\nname"}]}`, validDeviceID)},
		{"discover oversized productName", discoverOp, fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":%q}]}`, validDeviceID, strings.Repeat("x", usb.MaxProductNameBytes+1))},
		{"discover wrong operation", discoverOp, `{"operation":"close","closed":true}`},
		{"discover extra closed field", discoverOp, `{"operation":"discover","devices":[],"closed":true}`},
		{"open bad session id", openOp, `{"operation":"open","sessionID":"usb-0123456789abcdef0123456789abcdef","maxPacketSizeIn":64,"maxPacketSizeOut":64}`},
		{"open zero packet size", openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":0,"maxPacketSizeOut":64}`, validSessionID)},
		{"open oversized packet size", openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":65536}`, validSessionID)},
		{"open trailing json", openOp, fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64} {}`, validSessionID)},
		{"write zero transferred", writeOp, `{"operation":"write","bytesTransferred":0}`},
		{"write exceeds payload len", writeOp, `{"operation":"write","bytesTransferred":6}`},
		{"write missing field", writeOp, `{"operation":"write"}`},
		{"read missing data", readOp, `{"operation":"read"}`},
		{"read exceeds maxBytes", readOp, fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString(make([]byte, 17)))},
		{"close false", closeOp, `{"operation":"close","closed":false}`},
		{"close extra sessionID", closeOp, fmt.Sprintf(`{"operation":"close","closed":true,"sessionID":%q}`, validSessionID)},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := reg.AcceptService(tc.op, tc.raw)
			if err == nil || strings.Contains(err.Error(), "SN-SECRET") || strings.Contains(err.Error(), "/dev/bus/usb") {
				t.Fatalf("case %s: err=%v", tc.name, err)
			}
		})
	}
}

func TestEndToEndNativeUIServiceAdmission(t *testing.T) {
	var lastResult usb.Result
	var lastStatus nativeui.EffectStatus
	handleReq := func(req usb.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := usb.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "usb", Extension: op}}, nil
		}
	}
	route := nativeui.Route{
		Path: "/usb",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "USB Accessory", Text: "Manage attached USB accessories", Actions: []nativeui.Action{
				{ID: "discover", Label: "Discover"}, {ID: "open", Label: "Open"}, {ID: "write", Label: "Write"}, {ID: "read", Label: "Read"}, {ID: "close", Label: "Close"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"discover": handleReq(usb.Request{Operation: usb.Discover, Filters: []usb.Filter{{VendorID: 0x0403}}}),
			"open":     handleReq(usb.Request{Operation: usb.Open, DeviceID: validDeviceID}),
			"write":    handleReq(usb.Request{Operation: usb.Write, SessionID: validSessionID, Data: []byte("AT\r\n")}),
			"read":     handleReq(usb.Request{Operation: usb.Read, SessionID: validSessionID, MaxBytes: 32}),
			"close":    handleReq(usb.Request{Operation: usb.Close, SessionID: validSessionID}),
		},
		Services: map[string]nativeui.ServiceRespond{"usb": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			lastStatus = res.Status
			if res.Status == nativeui.EffectCompleted {
				decoded, err := usb.DecodeResult(res.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				lastResult = decoded
			}
			return nativeui.Result{Announcement: string(res.Status)}, nil
		}},
	}
	plainApp, err := nativeui.New("/usb", route)
	mustErr(t, err)
	if _, err := plainApp.Dispatch(context.Background(), "/usb", "discover", nil); err == nil {
		t.Fatal("app without usb.Definition() issued USB service operation")
	}
	app, err := nativeui.NewWithExtensions("/usb", []extension.Definition{usb.Definition()}, route)
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/usb", "android", usb.Name)
	issued := session.Action("discover", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "" || issued.Response.Service.Extension.Name != usb.Name, "discover not issued: %+v", issued)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"serialNumber":"RAW-SERIAL"}]}`, validDeviceID)}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("tampered discover result was not rejected: %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"discover","devices":[{"id":%q,"vendorID":1027,"productID":24577,"deviceClass":0,"interfaceCount":1,"hasPermission":false,"productName":"USB Serial"}]}`, validDeviceID)}); r.Error != nil || lastStatus != nativeui.EffectCompleted || len(lastResult.Devices) != 1 || lastResult.Devices[0].ID != validDeviceID {
		t.Fatalf("discover completion failed: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("open", nil), nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "USB device permission was denied."}); r.Error != nil || lastStatus != nativeui.EffectDenied {
		t.Fatalf("open denied failed: %+v %s", r, lastStatus)
	}
	if r := session.ServiceResult(session.Action("open", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"open","sessionID":%q,"maxPacketSizeIn":64,"maxPacketSizeOut":64}`, validSessionID)}); r.Error != nil || lastResult.SessionID != validSessionID || lastResult.MaxPacketSizeIn != 64 {
		t.Fatalf("open completed failed: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("write", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"write","bytesTransferred":4}`}); r.Error != nil || lastResult.BytesTransferred != 4 {
		t.Fatalf("write completed failed: %+v %+v", r, lastResult)
	}
	issued = session.Action("read", nil)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString(make([]byte, 33)))}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("oversized read was not rejected: %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: fmt.Sprintf(`{"operation":"read","data":%q}`, base64.StdEncoding.EncodeToString([]byte("OK\r\n")))}); r.Error != nil || string(lastResult.Data) != "OK\r\n" {
		t.Fatalf("read completed failed: %+v %+v", r, lastResult)
	}
	if r := session.ServiceResult(session.Action("close", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"close","closed":true}`}); r.Error != nil || !lastResult.Closed {
		t.Fatalf("close completed failed: %+v %+v", r, lastResult)
	}
}

func TestAndroidUSBAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	read := func(name string) string {
		t.Helper()
		data, err := renderandroid.Sources.ReadFile(name)
		mustErr(t, err)
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	section := func(source, start, end string) string {
		t.Helper()
		_, rest, ok := strings.Cut(source, start)
		mustErrIf(t, !ok, "missing Java section start %q", start)
		body, _, ok := strings.Cut(rest, end)
		mustErrIf(t, !ok, "missing Java section end %q", end)
		return start + body
	}
	services, activity := read("Services.java"), read("GofastrActivity.java")
	dispatch := section(services, `else if(request.has("extension")) {`, `else if(request.has("scan"))`)
	deferred := section(activity, "private void applyDeferred(Frame frame)", "    private void apply(Frame f,")
	admission := section(activity, "boolean admittedAction =", "\n")
	fixture, err := os.ReadFile(filepath.Join("testdata", "USBAdapterTest.java"))
	mustErr(t, err)
	fixtureSource := strings.NewReplacer(
		"// Extension service dispatch", "if (false) {} "+dispatch,
		"// Deferred activity dispatch", deferred,
		"// Activity action admission", admission,
	).Replace(string(fixture))
	platformImports := regexp.MustCompile(`(?m)^import (android\.|org\.json\.).*;\r?\n`)
	adapter, err := os.ReadFile("GofastrUSB.java")
	mustErr(t, err)
	dir := t.TempDir()
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir, "USBPolicy.java"}
	for _, source := range []struct{ name, content string }{
		{"GofastrUSB.java", string(adapter)},
		{"ExtensionHost.java", read("ExtensionHost.java")},
		{"Extensions.java", read("Extensions.java")},
		{"USBAdapterTest.java", fixtureSource},
	} {
		path := filepath.Join(dir, source.name)
		mustErr(t, os.WriteFile(path, []byte(platformImports.ReplaceAllString(source.content, "")), 0o600))
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile USB adapter fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"stalePermission", "deviceExtra", "verifiedGrant", "receiverProtection", "pendingIntentCleanup", "detachRebind", "grantWaitsForOwner", "pauseDuringOpen", "staleAdmission", "staleAdmissionWithGrant"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.USBAdapterTest", name)...).CombinedOutput(); err != nil {
				t.Fatalf("USB adapter fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidUSBPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "USBPolicy.java", filepath.Join("testdata", "USBPolicyTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile USBPolicy and JVM fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"policy", "pauseClosesSessions", "grantWaitsForResume", "cancelledWorker"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			args := javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.USBPolicyTest")
			if name != "policy" {
				args = append(args, name)
			}
			if output, err := exec.Command(java, args...).CombinedOutput(); err != nil {
				t.Fatalf("run USBPolicyTest: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidUSBCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform API 33+ android.jar unavailable")
	}
	source, err := os.ReadFile("GofastrUSB.java")
	mustErr(t, err)
	mustErrIf(t, strings.Contains(string(source), "getSerialNumber"), "GofastrUSB.java must never call UsbDevice.getSerialNumber()")
	mustErrIf(t, strings.Contains(string(source), "GofastrActivity"), "GofastrUSB.java must use ExtensionHost (adapter API 2), not GofastrActivity")
	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	mustErr(t, os.MkdirAll(rendererDir, 0o755))
	var sources []string
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		mustErr(t, err)
		dst := filepath.Join(rendererDir, name)
		mustErr(t, os.WriteFile(dst, content, 0o600))
		sources = append(sources, dst)
	}
	sources = append(sources, "USBPolicy.java", "GofastrUSB.java")
	classes := filepath.Join(dir, "classes")
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrUSB.java and USBPolicy.java against Android SDK: %v\n%s", err, output)
	}
	for _, classFile := range []string{"GofastrUSB.class", "USBPolicy.class"} {
		if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", classFile)); err != nil {
			t.Fatalf("missing compiled class %s: %v", classFile, err)
		}
	}
}

func findAndroidJar() string {
	var candidates []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(key); v != "" {
			candidates = append(candidates, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	bestAPI := 0
	bestJar := ""
	for _, root := range candidates {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < 33 || api <= bestAPI {
				continue
			}
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestAPI = api
				bestJar = jar
			}
		}
	}
	return bestJar
}
