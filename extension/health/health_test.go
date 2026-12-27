package health_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/health"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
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

func TestExtensionContract(t *testing.T) {
	def := health.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Static(def.Manifest, def.Assets); len(problems) != 0 {
		t.Fatalf("extensionlint.Static reported problems: %v", problems)
	}
	if def.Manifest.Name != health.Name || def.Manifest.Android == nil || len(def.Manifest.Android.Permissions) != 8 {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestAllOperationsValid(t *testing.T) {
	registry, err := extension.New(health.Definition())
	mustErr(t, err)
	scopes := []health.Scope{
		{Type: health.Steps, Access: health.AccessRead}, {Type: health.Steps, Access: health.AccessWrite},
		{Type: health.HeartRate, Access: health.AccessRead}, {Type: health.Weight, Access: health.AccessWrite}, {Type: health.Sleep, Access: health.AccessRead},
	}
	for _, opKind := range []health.Operation{health.Status, health.Authorize} {
		op, err := health.Service(health.Request{Operation: opKind, Scopes: scopes})
		mustErrIf(t, err != nil || registry.ValidateService(*op) != nil, "%s Service/Validate: %v", opKind, err)
		resJSON, _ := json.Marshal(health.Result{Operation: opKind, Permissions: []health.PermissionStatus{
			{Type: health.Steps, Access: health.AccessRead, State: health.PermissionGranted},
			{Type: health.Steps, Access: health.AccessWrite, State: health.PermissionDenied},
			{Type: health.HeartRate, Access: health.AccessRead, State: health.PermissionGranted},
			{Type: health.Weight, Access: health.AccessWrite, State: health.PermissionUnavailable},
			{Type: health.Sleep, Access: health.AccessRead, State: health.PermissionDenied},
		}})
		mustErrf(t, registry.AcceptService(*op, string(resJSON)), "%s AcceptService", opKind)
		if decoded, err := health.DecodeResult(string(resJSON)); err != nil || decoded.Operation != opKind || len(decoded.Permissions) != 5 {
			t.Fatalf("%s DecodeResult: %+v, err=%v", opKind, decoded, err)
		}
	}
	readCases := []struct {
		recordType health.RecordType
		unit       health.Unit
		value      float64
		start, end string
	}{
		{health.Steps, health.UnitCount, 5420, "2026-04-01T08:00:00Z", "2026-04-01T09:00:00Z"},
		{health.HeartRate, health.UnitBPM, 72, "2026-04-01T08:15:00Z", "2026-04-01T08:15:00Z"},
		{health.Weight, health.UnitKilograms, 71.4, "2026-04-01T07:30:00Z", "2026-04-01T07:30:00Z"},
		{health.Sleep, health.UnitMinutes, 465, "2026-03-31T23:00:00Z", "2026-04-01T06:45:00Z"},
	}
	for _, tc := range readCases {
		readReq := health.Request{Operation: health.Read, Type: tc.recordType, StartTime: "2026-03-31T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 16}
		op, err := health.Service(readReq)
		if err != nil {
			t.Fatalf("read %s Service: %v", tc.recordType, err)
		}
		resJSON, _ := json.Marshal(health.Result{Operation: health.Read, Records: []health.Record{{ID: "550e8400-e29b-41d4-a716-446655440000", Type: tc.recordType, StartTime: tc.start, EndTime: tc.end, Value: tc.value, Unit: tc.unit}}})
		if err := registry.AcceptService(*op, string(resJSON)); err != nil {
			t.Fatalf("read %s AcceptService: %v", tc.recordType, err)
		}
		if d, err := health.DecodeResultFor(readReq, string(resJSON)); err != nil || len(d.Records) != 1 || d.Records[0].Value != tc.value {
			t.Fatalf("read %s DecodeResultFor: %+v err=%v", tc.recordType, d, err)
		}
		writeReq := health.Request{Operation: health.Write, Record: &health.Record{Type: tc.recordType, StartTime: tc.start, EndTime: tc.end, Value: tc.value, Unit: tc.unit}}
		wOp, err := health.Service(writeReq)
		if err != nil {
			t.Fatalf("write %s Service: %v", tc.recordType, err)
		}
		wJSON := `{"operation":"write","recordId":"hc-record-1234","written":true}`
		if err := registry.AcceptService(*wOp, wJSON); err != nil {
			t.Fatalf("write %s AcceptService: %v", tc.recordType, err)
		}
		if d, err := health.DecodeResultFor(writeReq, wJSON); err != nil || !d.Written || d.RecordID != "hc-record-1234" {
			t.Fatalf("write %s DecodeResultFor: %+v err=%v", tc.recordType, d, err)
		}
	}
}

func TestRequestValidationRejectsInvalidInputs(t *testing.T) {
	allScopes := []health.Scope{
		{Type: health.Steps, Access: health.AccessRead}, {Type: health.Steps, Access: health.AccessWrite},
		{Type: health.HeartRate, Access: health.AccessRead}, {Type: health.HeartRate, Access: health.AccessWrite},
		{Type: health.Weight, Access: health.AccessRead}, {Type: health.Weight, Access: health.AccessWrite},
		{Type: health.Sleep, Access: health.AccessRead}, {Type: health.Sleep, Access: health.AccessWrite},
	}
	if _, err := health.Service(health.Request{Operation: health.Status, Scopes: allScopes}); err != nil {
		t.Fatalf("8 valid distinct scopes rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		req  health.Request
	}{
		{"unknown operation", health.Request{Operation: "delete"}},
		{"status empty scopes", health.Request{Operation: health.Status}},
		{"status duplicate scope", health.Request{Operation: health.Status, Scopes: []health.Scope{{Type: health.Steps, Access: health.AccessRead}, {Type: health.Steps, Access: health.AccessRead}}}},
		{"status too many scopes", health.Request{Operation: health.Status, Scopes: append(append([]health.Scope(nil), allScopes...), health.Scope{Type: health.Steps, Access: health.AccessRead})}},
		{"status unknown type", health.Request{Operation: health.Status, Scopes: []health.Scope{{Type: "glucose", Access: health.AccessRead}}}},
		{"status unknown access", health.Request{Operation: health.Status, Scopes: []health.Scope{{Type: health.Steps, Access: "admin"}}}},
		{"status forbidden type field", health.Request{Operation: health.Status, Scopes: allScopes[:1], Type: health.Steps}},
		{"authorize forbidden maxRecords", health.Request{Operation: health.Authorize, Scopes: allScopes[:1], MaxRecords: 10}},
		{"read with scopes", health.Request{Operation: health.Read, Scopes: allScopes[:1], Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 10}},
		{"read unknown type", health.Request{Operation: health.Read, Type: "calories", StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 10}},
		{"read invalid start", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "yesterday", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 10}},
		{"read end equals start", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-01T00:00:00Z", MaxRecords: 10}},
		{"read end before start", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-02T00:00:00Z", EndTime: "2026-04-01T00:00:00Z", MaxRecords: 10}},
		{"read window over 31 days", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-03-01T00:00:00Z", EndTime: "2026-04-01T00:00:01Z", MaxRecords: 10}},
		{"read maxRecords zero", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z"}},
		{"read maxRecords over 64", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 65}},
		{"write missing record", health.Request{Operation: health.Write}},
		{"write forbidden type", health.Request{Operation: health.Write, Type: health.Steps, Record: &health.Record{Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z", Value: 100, Unit: health.UnitCount}}},
		{"write caller-supplied id", health.Request{Operation: health.Write, Record: &health.Record{ID: "client-1", Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z", Value: 100, Unit: health.UnitCount}}},
		{"write NaN", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: math.NaN(), Unit: health.UnitKilograms}}},
		{"write +Inf", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: math.Inf(1), Unit: health.UnitKilograms}}},
		{"write -Inf", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: math.Inf(-1), Unit: health.UnitKilograms}}},
		{"write negative", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: -5, Unit: health.UnitKilograms}}},
		{"write zero steps", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z", Value: 0, Unit: health.UnitCount}}},
		{"write fractional steps", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z", Value: 12.5, Unit: health.UnitCount}}},
		{"write steps equal timestamps", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 50, Unit: health.UnitCount}}},
		{"write steps over bound", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Steps, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z", Value: 1_000_001, Unit: health.UnitCount}}},
		{"write heart-rate over bound", health.Request{Operation: health.Write, Record: &health.Record{Type: health.HeartRate, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 301, Unit: health.UnitBPM}}},
		{"write fractional heart-rate", health.Request{Operation: health.Write, Record: &health.Record{Type: health.HeartRate, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 72.5, Unit: health.UnitBPM}}},
		{"write weight interval", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:01:00Z", Value: 72.5, Unit: health.UnitKilograms}}},
		{"write weight over bound", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 1001, Unit: health.UnitKilograms}}},
		{"write sleep duration mismatch", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Sleep, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-01T01:00:00Z", Value: 480, Unit: health.UnitMinutes}}},
		{"write unit mismatch", health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 70, Unit: health.UnitBPM}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := health.Service(tc.req); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
	registry, err := extension.New(health.Definition())
	mustErr(t, err)
	for _, raw := range []string{
		`{"operation":"status","scopes":[{"type":"steps","access":"read"}],"extra":true}`,
		`{"operation":"status","scopes":[{"type":"steps","access":"read"}]} {}`,
		`{"operation":"read","type":"steps","startTime":"2026-04-01T00:00:00Z","endTime":"2026-04-02T00:00:00Z","maxRecords":5,"unknown":1}`,
	} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: health.Name, Payload: raw}); err == nil {
			t.Fatalf("invalid raw payload accepted: %s", raw)
		}
	}
}

func TestHeartRateReadWindow(t *testing.T) {
	req := health.Request{Operation: health.Read, Type: health.HeartRate, MaxRecords: 1, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z"}
	for _, tc := range []struct {
		stamp string
		valid bool
	}{
		{"2026-04-01T07:59:59Z", false}, {"2026-04-01T09:00:00Z", false}, {"2026-04-01T09:00:01Z", false},
		{"2026-04-01T10:00:00+02:00", true}, {"2026-04-01T08:59:59.999999999Z", true},
	} {
		t.Run(tc.stamp, func(t *testing.T) {
			raw := fmt.Sprintf(`{"operation":"read","records":[{"id":"sample","type":"heart-rate","startTime":%q,"endTime":%q,"value":72,"unit":"bpm"}]}`, tc.stamp, tc.stamp)
			if _, err := health.DecodeResultFor(req, raw); (err == nil) != tc.valid {
				t.Errorf("DecodeResultFor error = %v, valid sample = %t", err, tc.valid)
			}
		})
	}
	if _, err := health.DecodeResultFor(req, `{"operation":"read","records":[{"id":"interval","type":"heart-rate","startTime":"2026-04-01T08:59:00Z","endTime":"2026-04-01T09:01:00Z","value":72,"unit":"bpm"}]}`); err == nil {
		t.Error("accepted the interval that contains the samples")
	}
}

func TestResultValidationRejectsInvalidOutputs(t *testing.T) {
	registry, err := extension.New(health.Definition())
	mustErr(t, err)
	statusOp, _ := health.Service(health.Request{Operation: health.Status, Scopes: []health.Scope{{Type: health.Steps, Access: health.AccessRead}, {Type: health.Weight, Access: health.AccessWrite}}})
	readOp, _ := health.Service(health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 2})
	writeOp, _ := health.Service(health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T07:00:00Z", EndTime: "2026-04-01T07:00:00Z", Value: 72.5, Unit: health.UnitKilograms}})
	checkBad := func(op extension.ServiceOperation, raws ...string) {
		t.Helper()
		for _, raw := range raws {
			if err := registry.AcceptService(op, raw); err == nil {
				t.Fatalf("invalid result accepted: %s", raw)
			}
		}
	}
	checkBad(*statusOp, `{"operation":"authorize","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"steps","access":"read","state":"granted"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"sleep","access":"read","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"maybe"},{"type":"weight","access":"write","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}],"extra":1}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}],"written":true}`,
	)
	checkBad(*readOp,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"},{"id":"r2","type":"steps","startTime":"2026-04-01T02:00:00Z","endTime":"2026-04-01T03:00:00Z","value":20,"unit":"count"},{"id":"r3","type":"steps","startTime":"2026-04-01T03:00:00Z","endTime":"2026-04-01T04:00:00Z","value":30,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"weight","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T01:00:00Z","value":70,"unit":"kg"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"bpm"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":-1,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10.5,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"/data/user/0/app/db","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"java.lang.SecurityException: denied","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"..","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"`+strings.Repeat("a", health.MaxOpaqueIDBytes+1)+`","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
	)
	checkBad(*writeOp, `{"operation":"write","recordId":"hc-1","written":false}`, `{"operation":"write","recordId":"","written":true}`,
		`{"operation":"write","recordId":"C:\\Windows\\System32","written":true}`,
		`{"operation":"write","recordId":"hc-1","written":true,"extra":"x"}`,
	)
}

func TestNativeUIServiceExtensionAdmission(t *testing.T) {
	var observed []nativeui.ServiceResult
	handleReq := func(req health.Request, commit bool) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := health.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "health", Commit: commit, Extension: op}}, nil
		}
	}
	route := nativeui.Route{
		Path: "/health",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Health", Text: "Scoped health checks", Actions: []nativeui.Action{
				{ID: "status", Label: "Check status"}, {ID: "authorize", Label: "Authorize"}, {ID: "read", Label: "Read steps"}, {ID: "write", Label: "Write weight"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status":    handleReq(health.Request{Operation: health.Status, Scopes: []health.Scope{{Type: health.Steps, Access: health.AccessRead}}}, false),
			"authorize": handleReq(health.Request{Operation: health.Authorize, Scopes: []health.Scope{{Type: health.Steps, Access: health.AccessRead}}}, false),
			"read":      handleReq(health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 4}, false),
			"write":     handleReq(health.Request{Operation: health.Write, Record: &health.Record{Type: health.Weight, StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T08:00:00Z", Value: 70.2, Unit: health.UnitKilograms}}, true),
		},
		Services: map[string]nativeui.ServiceRespond{"health": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
			observed = append(observed, res)
			if res.Status == nativeui.EffectCompleted {
				decoded, err := health.DecodeResult(res.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Announcement: fmt.Sprintf("ok:%s", decoded.Operation)}, nil
			}
			return nativeui.Result{Announcement: string(res.Status)}, nil
		}},
	}
	plain, err := nativeui.New("/health", route)
	mustErr(t, err)
	if _, err := plain.Dispatch(context.Background(), "/health", "status", nil); err == nil {
		t.Fatal("unregistered health extension was dispatched")
	}
	app, err := nativeui.NewWithExtensions("/health", []extension.Definition{health.Definition()}, route)
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/health", "android", health.Name)
	issued := session.Action("status", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "", "status not issued: %+v", issued)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"}],"bogus":1}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("unknown field admitted: %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"status","permissions":[{"type":"steps","access":"read","state":"denied"}]}`}); r.Error != nil || r.Response.Announcement != "ok:status" {
		t.Fatalf("status settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("authorize", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"authorize","permissions":[{"type":"steps","access":"read","state":"granted"}]}`}); r.Error != nil || r.Response.Announcement != "ok:authorize" {
		t.Fatalf("authorize settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("read", nil), nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Health Connect read permission is required."}); r.Error != nil || r.Response.Announcement != "denied" {
		t.Fatalf("denied settlement failed: %+v", r)
	}
	issued = session.Action("read", nil)
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"read","records":[{"id":"/etc/passwd","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":50,"unit":"count"}]}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("path-like record ID admitted: %+v", r)
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"read","records":[{"id":"step-rec-1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":1200,"unit":"count"}]}`}); r.Error != nil || r.Response.Announcement != "ok:read" {
		t.Fatalf("read settlement failed: %+v", r)
	}
	if r := session.ServiceResult(session.Action("write", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"write","recordId":"wt-rec-99","written":true}`}); r.Error != nil || r.Response.Announcement != "ok:write" {
		t.Fatalf("write settlement failed: %+v", r)
	}
	mustErrIf(t, len(observed) != 5, "observed %d settlements, want 5", len(observed))
}

func TestAndroidHealthConnectPolicyJVM(t *testing.T) {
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
	compile := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "HealthConnectPolicy.java", filepath.Join("testdata", "HealthConnectPolicyTest.java"))
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile HealthConnectPolicy and fixture: %v\n%s", err, output)
	}
	run := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest")...)
	output, err := run.CombinedOutput()
	mustErrIf(t, err != nil, "run HealthConnectPolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
	for _, name := range []string{"write-pause", "sample-window", "weight-write", "heart-rate-write"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest", name)...)
			if output, err := run.CombinedOutput(); err != nil {
				t.Fatalf("run HealthConnectPolicyTest: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectRecordMappingsJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	source, err := os.ReadFile("GofastrHealth.java")
	mustErr(t, err)
	const first = "private static HealthConnectManager manager("
	_, methods, found := strings.Cut(string(source), first)
	mustErrIf(t, !found, "Health Connect read dispatch methods missing")
	methods, _, found = strings.Cut(methods, "static void writeRecord(")
	mustErrIf(t, !found, "Health Connect record conversion method boundary missing")
	fixture, err := os.ReadFile(filepath.Join("testdata", "HealthConnectRecordMappingsTest.java"))
	mustErr(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "HealthConnectRecordMappingsTest.java")
	program := strings.Replace(string(fixture), "/* adapter methods */", first+methods, 1)
	mustErr(t, os.WriteFile(path, []byte(program), 0600))
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", dir, "HealthConnectPolicy.java", path).CombinedOutput(); err != nil {
		t.Fatalf("compile Health Connect record mappings: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest")...).CombinedOutput(); err != nil {
		t.Fatalf("run Health Connect record mappings: %v\n%s", err, output)
	}
	for _, name := range []string{"later-page", "end-of-results", "page-limit", "continuation-error"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest", name)...).CombinedOutput(); err != nil {
				t.Fatalf("run Health Connect read dispatch: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 34)
	pre.CompileExtras(t.Context(), t, []string{"-nowarn"}, "HealthConnectPolicy.java", "GofastrHealth.java")
	t.Logf("GofastrHealth.java + HealthConnectPolicy.java compiled against Android SDK API %d", pre.API)
}

func TestIOSHealthManifest(t *testing.T) {
	t.Parallel()
	def := health.Definition()
	ios := def.Manifest.IOS
	mustErrIf(t, ios.Factory != "GofastrHealth" || !slices.Equal(ios.Sources, []string{"GofastrHealth.swift"}), "unexpected health adapter: %+v", ios)
	source, err := def.Assets.ReadFile(ios.Sources[0])
	mustErrIf(t, err != nil || len(source) == 0, "embedded HealthKit adapter: %d bytes, %v", len(source), err)
}

func healthSwiftSources(t *testing.T, dir string, host []string) []string {
	t.Helper()
	var paths []string
	copySource := func(assets fs.ReadFileFS, name string) {
		data, err := assets.ReadFile(name)
		mustErr(t, err)
		path := filepath.Join(dir, name)
		mustErr(t, os.WriteFile(path, data, 0600))
		paths = append(paths, path)
	}
	for _, name := range host {
		copySource(renderios.Sources, name)
	}
	def := health.Definition()
	for _, name := range def.Manifest.IOS.Sources {
		copySource(def.Assets, name)
	}
	return paths
}

func TestIOSHealthCompilesWithUIKit(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("HealthKit compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("iOS SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	extras := healthSwiftSources(t, dir, nil)
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile HealthKit adapter with UIKit")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile HealthKit adapter with UIKit: %v", err)
	}
}

func TestIOSHealthPolicy(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	executable := filepath.Join(dir, "HealthPolicy")
	args := []string{"-parse-as-library", "-o", executable}
	args = append(args, healthSwiftSources(t, dir, []string{"GofastrServiceExtensions.swift"})...)
	args = append(args, filepath.Join("testdata", "HealthPolicy.swift"))
	if output, err := exec.Command(swiftc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile HealthKit policy: %v\n%s", err, output)
	}
	output, err := exec.Command(executable).CombinedOutput()
	mustErrIf(t, err != nil, "run HealthKit policy: %v\n%s", err, output)
	samples := strings.Split(strings.TrimSpace(string(output)), "\n")
	mustErrIf(t, len(samples) != 2, "expected heart rate and sleep results, got %s", output)
	check := func(raw string, kind health.RecordType, start, end string, value float64) {
		t.Helper()
		req := health.Request{Operation: health.Read, Type: kind, MaxRecords: 1, StartTime: start, EndTime: end}
		result, err := health.DecodeResultFor(req, raw)
		mustErrIf(t, err != nil || len(result.Records) != 1 || result.Records[0].Value != value, "Swift %s sample: %+v, %v", kind, result, err)
	}
	check(samples[0], health.HeartRate, "2026-01-01T00:00:00.100Z", "2026-01-01T00:00:01.100Z", 71.5)
	check(samples[1], health.Sleep, "2026-01-01T07:45:00.100Z", "2026-01-01T08:00:00.100Z", 15)
}

func TestIOSHealthAdmittedActionGate(t *testing.T) {
	t.Parallel()
	data, err := health.Definition().Assets.ReadFile("GofastrHealth.swift")
	mustErr(t, err)
	source := string(data)
	body := func(header string) string {
		t.Helper()
		re := regexp.MustCompile(`(?s)` + header + `[^{]*\{\n(.*?)\n    \}\n`)
		matches := re.FindAllStringSubmatch(source, -1)
		mustErrIf(t, len(matches) != 1, "want one function matching %q, found %d", header, len(matches))
		return matches[0][1]
	}
	direct := body(`static func perform\(payload: String, presenter: UIViewController\?, respond:`)
	mustErrIf(t, strings.TrimSpace(direct) != "perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)",
		"perform without a context must forward as not admitted:\n%s", direct)
	withContext := body(`static func perform\(payload: String, presenter: UIViewController\?, context: MobileServiceExtensionContext,\s+respond:`)
	at := -1
	for _, part := range []string{
		"case .permissions(let operation, let scopes):",
		`guard operation == "authorize", !types.isEmpty else { pending.finish(result); return }`,
		"guard context.canPresent,\n                  presenter?.viewIfLoaded?.window?.windowScene?.activationState == .foregroundActive else {\n                pending.finish(.cancelled)",
		"store.requestAuthorization(",
		"case .read(let read):",
	} {
		if n := strings.Count(withContext, part); n != 1 {
			t.Fatalf("authorize gate: want %q once, found %d", part, n)
		}
		i := strings.Index(withContext, part)
		mustErrIf(t, i < at, "authorize gate: %q is out of order", part)
		at = i
	}
	for call, want := range map[string]int{"requestAuthorization(": 1, "context.canPresent": 1, "context.admittedAction": 0} {
		if n := strings.Count(source, call); n != want {
			t.Fatalf("want %d %s, found %d", want, call, n)
		}
	}
}
