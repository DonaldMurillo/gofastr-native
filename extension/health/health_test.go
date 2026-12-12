package health_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/health"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func TestExtensionContract(t *testing.T) {
	def := health.Definition()
	extensiontest.Check(t, def)
	problems := extensionlint.Static(def.Manifest, def.Assets)
	if len(problems) != 0 {
		t.Fatalf("extensionlint.Static reported problems: %v", problems)
	}
	if def.Manifest.Name != health.Name {
		t.Fatalf("manifest name = %q, want %q", def.Manifest.Name, health.Name)
	}
	if def.Manifest.Android == nil || len(def.Manifest.Android.Permissions) != 8 {
		t.Fatalf("expected 8 scoped Android Health Connect permissions, got %+v", def.Manifest.Android)
	}
}

func TestAllOperationsValid(t *testing.T) {
	registry, err := extension.New(health.Definition())
	if err != nil {
		t.Fatal(err)
	}

	scopes := []health.Scope{
		{Type: health.Steps, Access: health.AccessRead},
		{Type: health.Steps, Access: health.AccessWrite},
		{Type: health.HeartRate, Access: health.AccessRead},
		{Type: health.Weight, Access: health.AccessWrite},
		{Type: health.Sleep, Access: health.AccessRead},
	}

	for _, opKind := range []health.Operation{health.Status, health.Authorize} {
		req := health.Request{Operation: opKind, Scopes: scopes}
		op, err := health.Service(req)
		if err != nil {
			t.Fatalf("%s Service: %v", opKind, err)
		}
		if err := registry.ValidateService(*op); err != nil {
			t.Fatalf("%s ValidateService: %v", opKind, err)
		}
		resJSON, _ := json.Marshal(health.Result{
			Operation: opKind,
			Permissions: []health.PermissionStatus{
				{Type: health.Steps, Access: health.AccessRead, State: health.PermissionGranted},
				{Type: health.Steps, Access: health.AccessWrite, State: health.PermissionDenied},
				{Type: health.HeartRate, Access: health.AccessRead, State: health.PermissionGranted},
				{Type: health.Weight, Access: health.AccessWrite, State: health.PermissionUnavailable},
				{Type: health.Sleep, Access: health.AccessRead, State: health.PermissionDenied},
			},
		})
		if err := registry.AcceptService(*op, string(resJSON)); err != nil {
			t.Fatalf("%s AcceptService: %v", opKind, err)
		}
		decoded, err := health.DecodeResult(string(resJSON))
		if err != nil || decoded.Operation != opKind || len(decoded.Permissions) != 5 {
			t.Fatalf("%s DecodeResult: %+v, err=%v", opKind, decoded, err)
		}
	}

	readCases := []struct {
		recordType health.RecordType
		unit       health.Unit
		value      float64
		start      string
		end        string
	}{
		{health.Steps, health.UnitCount, 5420, "2026-04-01T08:00:00Z", "2026-04-01T09:00:00Z"},
		{health.HeartRate, health.UnitBPM, 72, "2026-04-01T08:15:00Z", "2026-04-01T08:15:00Z"},
		{health.Weight, health.UnitKilograms, 71.4, "2026-04-01T07:30:00Z", "2026-04-01T07:30:00Z"},
		{health.Sleep, health.UnitMinutes, 465, "2026-03-31T23:00:00Z", "2026-04-01T06:45:00Z"},
	}
	for _, tc := range readCases {
		req := health.Request{
			Operation:  health.Read,
			Type:       tc.recordType,
			StartTime:  "2026-03-31T00:00:00Z",
			EndTime:    "2026-04-02T00:00:00Z",
			MaxRecords: 16,
		}
		op, err := health.Service(req)
		if err != nil {
			t.Fatalf("read %s Service: %v", tc.recordType, err)
		}
		resJSON, _ := json.Marshal(health.Result{
			Operation: health.Read,
			Records: []health.Record{{
				ID:        "550e8400-e29b-41d4-a716-446655440000",
				Type:      tc.recordType,
				StartTime: tc.start,
				EndTime:   tc.end,
				Value:     tc.value,
				Unit:      tc.unit,
			}},
		})
		if err := registry.AcceptService(*op, string(resJSON)); err != nil {
			t.Fatalf("read %s AcceptService: %v", tc.recordType, err)
		}
		decoded, err := health.DecodeResultFor(req, string(resJSON))
		if err != nil || len(decoded.Records) != 1 || decoded.Records[0].Value != tc.value {
			t.Fatalf("read %s DecodeResultFor: %+v err=%v", tc.recordType, decoded, err)
		}
	}

	for _, tc := range readCases {
		req := health.Request{
			Operation: health.Write,
			Record: &health.Record{
				Type:      tc.recordType,
				StartTime: tc.start,
				EndTime:   tc.end,
				Value:     tc.value,
				Unit:      tc.unit,
			},
		}
		op, err := health.Service(req)
		if err != nil {
			t.Fatalf("write %s Service: %v", tc.recordType, err)
		}
		resJSON := `{"operation":"write","recordId":"hc-record-1234","written":true}`
		if err := registry.AcceptService(*op, resJSON); err != nil {
			t.Fatalf("write %s AcceptService: %v", tc.recordType, err)
		}
		decoded, err := health.DecodeResultFor(req, resJSON)
		if err != nil || !decoded.Written || decoded.RecordID != "hc-record-1234" {
			t.Fatalf("write %s DecodeResultFor: %+v err=%v", tc.recordType, decoded, err)
		}
	}
}

func TestRequestValidationRejectsInvalidInputs(t *testing.T) {
	allScopes := []health.Scope{
		{Type: health.Steps, Access: health.AccessRead},
		{Type: health.Steps, Access: health.AccessWrite},
		{Type: health.HeartRate, Access: health.AccessRead},
		{Type: health.HeartRate, Access: health.AccessWrite},
		{Type: health.Weight, Access: health.AccessRead},
		{Type: health.Weight, Access: health.AccessWrite},
		{Type: health.Sleep, Access: health.AccessRead},
		{Type: health.Sleep, Access: health.AccessWrite},
	}
	if _, err := health.Service(health.Request{Operation: health.Status, Scopes: allScopes}); err != nil {
		t.Fatalf("8 valid distinct scopes rejected: %v", err)
	}

	cases := []struct {
		name string
		req  health.Request
	}{
		{"unknown operation", health.Request{Operation: "delete"}},
		{"status empty scopes", health.Request{Operation: health.Status}},
		{"status duplicate scope", health.Request{Operation: health.Status, Scopes: []health.Scope{
			{Type: health.Steps, Access: health.AccessRead},
			{Type: health.Steps, Access: health.AccessRead},
		}}},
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
		{"read maxRecords zero", health.Request{Operation: health.Read, Type: health.Steps, StartTime: "2026-04-01T00:00:00Z", EndTime: "2026-04-02T00:00:00Z", MaxRecords: 0}},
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := health.Service(tc.req); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	registry, err := extension.New(health.Definition())
	if err != nil {
		t.Fatal(err)
	}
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
	req := health.Request{
		Operation: health.Read, Type: health.HeartRate, MaxRecords: 1,
		StartTime: "2026-04-01T08:00:00Z", EndTime: "2026-04-01T09:00:00Z",
	}
	for _, tc := range []struct {
		stamp string
		valid bool
	}{
		{"2026-04-01T07:59:59Z", false},
		{"2026-04-01T09:00:00Z", false},
		{"2026-04-01T09:00:01Z", false},
		{"2026-04-01T10:00:00+02:00", true},
		{"2026-04-01T08:59:59.999999999Z", true},
	} {
		t.Run(tc.stamp, func(t *testing.T) {
			raw := fmt.Sprintf(`{"operation":"read","records":[{"id":"sample","type":"heart-rate","startTime":%q,"endTime":%q,"value":72,"unit":"bpm"}]}`, tc.stamp, tc.stamp)
			if _, err := health.DecodeResultFor(req, raw); (err == nil) != tc.valid {
				t.Errorf("DecodeResultFor error = %v, valid sample = %t", err, tc.valid)
			}
		})
	}
	raw := `{"operation":"read","records":[{"id":"interval","type":"heart-rate","startTime":"2026-04-01T08:59:00Z","endTime":"2026-04-01T09:01:00Z","value":72,"unit":"bpm"}]}`
	if _, err := health.DecodeResultFor(req, raw); err == nil {
		t.Error("accepted the interval that contains the samples")
	}
}

func TestResultValidationRejectsInvalidOutputs(t *testing.T) {
	registry, err := extension.New(health.Definition())
	if err != nil {
		t.Fatal(err)
	}

	statusOp, _ := health.Service(health.Request{
		Operation: health.Status,
		Scopes: []health.Scope{
			{Type: health.Steps, Access: health.AccessRead},
			{Type: health.Weight, Access: health.AccessWrite},
		},
	})
	for _, raw := range []string{
		`{"operation":"authorize","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"steps","access":"read","state":"granted"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"sleep","access":"read","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"maybe"},{"type":"weight","access":"write","state":"denied"}]}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}],"extra":1}`,
		`{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"},{"type":"weight","access":"write","state":"denied"}],"written":true}`,
	} {
		if err := registry.AcceptService(*statusOp, raw); err == nil {
			t.Fatalf("invalid status result accepted: %s", raw)
		}
	}

	readOp, _ := health.Service(health.Request{
		Operation:  health.Read,
		Type:       health.Steps,
		StartTime:  "2026-04-01T00:00:00Z",
		EndTime:    "2026-04-02T00:00:00Z",
		MaxRecords: 2,
	})
	for _, raw := range []string{
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"},{"id":"r2","type":"steps","startTime":"2026-04-01T02:00:00Z","endTime":"2026-04-01T03:00:00Z","value":20,"unit":"count"},{"id":"r3","type":"steps","startTime":"2026-04-01T03:00:00Z","endTime":"2026-04-01T04:00:00Z","value":30,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"weight","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T01:00:00Z","value":70,"unit":"kg"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"bpm"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":-1,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"r1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10.5,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"/data/user/0/app/db","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"java.lang.SecurityException: denied","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"..","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
		`{"operation":"read","records":[{"id":"` + strings.Repeat("a", health.MaxOpaqueIDBytes+1) + `","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":10,"unit":"count"}]}`,
	} {
		if err := registry.AcceptService(*readOp, raw); err == nil {
			t.Fatalf("invalid read result accepted: %s", raw)
		}
	}

	writeOp, _ := health.Service(health.Request{
		Operation: health.Write,
		Record: &health.Record{
			Type:      health.Weight,
			StartTime: "2026-04-01T07:00:00Z",
			EndTime:   "2026-04-01T07:00:00Z",
			Value:     72.5,
			Unit:      health.UnitKilograms,
		},
	})
	for _, raw := range []string{
		`{"operation":"write","recordId":"hc-1","written":false}`,
		`{"operation":"write","recordId":"","written":true}`,
		`{"operation":"write","recordId":"C:\\Windows\\System32","written":true}`,
		`{"operation":"write","recordId":"hc-1","written":true,"extra":"x"}`,
	} {
		if err := registry.AcceptService(*writeOp, raw); err == nil {
			t.Fatalf("invalid write result accepted: %s", raw)
		}
	}
}

func TestNativeUIServiceExtensionAdmission(t *testing.T) {
	var observed []nativeui.ServiceResult
	route := nativeui.Route{
		Path: "/health",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Health",
				Text:  "Scoped health checks",
				Actions: []nativeui.Action{
					{ID: "status", Label: "Check status"},
					{ID: "authorize", Label: "Authorize"},
					{ID: "read", Label: "Read steps"},
					{ID: "write", Label: "Write weight"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"status": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := health.Service(health.Request{
					Operation: health.Status,
					Scopes:    []health.Scope{{Type: health.Steps, Access: health.AccessRead}},
				})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "health", Extension: op}}, nil
			},
			"authorize": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := health.Service(health.Request{
					Operation: health.Authorize,
					Scopes:    []health.Scope{{Type: health.Steps, Access: health.AccessRead}},
				})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "health", Extension: op}}, nil
			},
			"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := health.Service(health.Request{
					Operation:  health.Read,
					Type:       health.Steps,
					StartTime:  "2026-04-01T00:00:00Z",
					EndTime:    "2026-04-02T00:00:00Z",
					MaxRecords: 4,
				})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "health", Extension: op}}, nil
			},
			"write": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := health.Service(health.Request{
					Operation: health.Write,
					Record: &health.Record{
						Type:      health.Weight,
						StartTime: "2026-04-01T08:00:00Z",
						EndTime:   "2026-04-01T08:00:00Z",
						Value:     70.2,
						Unit:      health.UnitKilograms,
					},
				})
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "health", Commit: true, Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"health": func(_ context.Context, _ nativeui.Request, res nativeui.ServiceResult) (nativeui.Result, error) {
				observed = append(observed, res)
				if res.Status == nativeui.EffectCompleted {
					decoded, err := health.DecodeResult(res.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Announcement: fmt.Sprintf("ok:%s", decoded.Operation)}, nil
				}
				return nativeui.Result{Announcement: string(res.Status)}, nil
			},
		},
	}

	plain, err := nativeui.New("/health", route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Dispatch(context.Background(), "/health", "status", nil); err == nil {
		t.Fatal("unregistered health extension was dispatched")
	}

	app, err := nativeui.NewWithExtensions("/health", []extension.Definition{health.Definition()}, route)
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, "/health", "android", health.Name)

	// 1. Status completed
	issued := session.Action("status", nil)
	if issued.Error != nil || issued.ServiceID == "" {
		t.Fatalf("status not issued: %+v", issued)
	}
	if reply := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"status","permissions":[{"type":"steps","access":"read","state":"granted"}],"bogus":1}`,
	}); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("unknown field in status result admitted: %+v", reply)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"status","permissions":[{"type":"steps","access":"read","state":"denied"}]}`,
	})
	if done.Error != nil || done.Response.Announcement != "ok:status" {
		t.Fatalf("status settlement failed: %+v", done)
	}

	// 2. Authorize completed
	issued = session.Action("authorize", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"authorize","permissions":[{"type":"steps","access":"read","state":"granted"}]}`,
	})
	if done.Error != nil || done.Response.Announcement != "ok:authorize" {
		t.Fatalf("authorize settlement failed: %+v", done)
	}

	// 3. Read denied (non-completed outcome) and completed
	issued = session.Action("read", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:  nativeui.EffectDenied,
		Message: "Health Connect read permission is required.",
	})
	if done.Error != nil || done.Response.Announcement != "denied" {
		t.Fatalf("denied settlement failed: %+v", done)
	}

	issued = session.Action("read", nil)
	if reply := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"read","records":[{"id":"/etc/passwd","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":50,"unit":"count"}]}`,
	}); reply.Error == nil || reply.Error.Code != "validation" {
		t.Fatalf("path-like record ID admitted: %+v", reply)
	}
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"read","records":[{"id":"step-rec-1","type":"steps","startTime":"2026-04-01T01:00:00Z","endTime":"2026-04-01T02:00:00Z","value":1200,"unit":"count"}]}`,
	})
	if done.Error != nil || done.Response.Announcement != "ok:read" {
		t.Fatalf("read settlement failed: %+v", done)
	}

	// 4. Write completed
	issued = session.Action("write", nil)
	done = session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"write","recordId":"wt-rec-99","written":true}`,
	})
	if done.Error != nil || done.Response.Announcement != "ok:write" {
		t.Fatalf("write settlement failed: %+v", done)
	}
	if len(observed) != 5 {
		t.Fatalf("observed %d settlements, want 5", len(observed))
	}
}
