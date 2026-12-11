package geocoding_test

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/geocoding"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func TestDefinitionContractAndManifest(t *testing.T) {
	def := geocoding.Definition()
	extensiontest.Check(t, def)

	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) != 0 {
		t.Fatalf("static lint errors: %v", problems)
	}
	if def.Manifest.Name != geocoding.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion {
		t.Fatalf("unexpected manifest header: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil {
		t.Fatal("missing Android adapter declaration")
	}
	if def.Manifest.Android.Factory != "GofastrGeocoding" {
		t.Fatalf("unexpected Android factory: %q", def.Manifest.Android.Factory)
	}
	if !slices.Contains(def.Manifest.Android.Permissions, "android.permission.INTERNET") {
		t.Fatalf("missing INTERNET permission: %v", def.Manifest.Android.Permissions)
	}
	for _, perm := range def.Manifest.Android.Permissions {
		if strings.Contains(perm, "LOCATION") {
			t.Fatalf("geocoding must not declare location permissions: %v", def.Manifest.Android.Permissions)
		}
	}
}

func TestRequestValidationAndEncoding(t *testing.T) {
	t.Run("forward defaults and trim", func(t *testing.T) {
		op, err := geocoding.Service(geocoding.Request{
			Operation: geocoding.Forward,
			Query:     "  City Hall, San Francisco  ",
		})
		if err != nil {
			t.Fatal(err)
		}
		if op.Name != geocoding.Name {
			t.Fatalf("unexpected op name: %q", op.Name)
		}
		var wire geocoding.Request
		if err := json.Unmarshal([]byte(op.Payload), &wire); err != nil {
			t.Fatal(err)
		}
		if wire.Query != "City Hall, San Francisco" || wire.MaxResults != geocoding.DefaultMaxResults || wire.TimeoutMillis != geocoding.DefaultTimeoutMillis {
			t.Fatalf("unexpected normalized payload: %+v", wire)
		}
		if err := geocoding.Definition().ValidateService(*op); err != nil {
			t.Fatalf("ValidateService rejected Service output: %v", err)
		}
	})

	t.Run("forward with bounds including antimeridian", func(t *testing.T) {
		req := geocoding.ForwardRequest("Suva, Fiji")
		req.Bounds = &geocoding.Bounds{South: -19.0, West: 177.0, North: -17.0, East: -179.0}
		req.MaxResults = geocoding.MaxResults
		req.TimeoutMillis = geocoding.MaxTimeoutMillis
		op, err := geocoding.Service(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := geocoding.Definition().ValidateService(*op); err != nil {
			t.Fatalf("ValidateService rejected antimeridian bounds: %v", err)
		}
	})

	t.Run("reverse with zero and boundary coordinates", func(t *testing.T) {
		for _, pair := range [][2]float64{
			{0, 0},
			{-90, -180},
			{90, 180},
			{37.7793, -122.4193},
		} {
			req := geocoding.ReverseRequest(pair[0], pair[1])
			op, err := geocoding.Service(req)
			if err != nil {
				t.Fatalf("coords %v: %v", pair, err)
			}
			var wire geocoding.Request
			if err := json.Unmarshal([]byte(op.Payload), &wire); err != nil {
				t.Fatal(err)
			}
			if wire.MaxResults != geocoding.DefaultReverseResult || wire.TimeoutMillis != geocoding.DefaultTimeoutMillis {
				t.Fatalf("unexpected reverse defaults: %+v", wire)
			}
			if err := geocoding.Definition().ValidateService(*op); err != nil {
				t.Fatalf("ValidateService rejected %v: %v", pair, err)
			}
		}
	})

	zero := 0.0
	nan := math.NaN()
	posInf := math.Inf(1)
	negInf := math.Inf(-1)
	overLat := 90.0001
	underLat := -90.0001
	overLng := 180.0001
	underLng := -180.0001

	invalidRequests := []struct {
		name string
		req  geocoding.Request
	}{
		{"empty operation", geocoding.Request{Query: "Seattle"}},
		{"unknown operation", geocoding.Request{Operation: "nearby", Query: "Seattle"}},
		{"forward empty query", geocoding.ForwardRequest("")},
		{"forward blank query", geocoding.ForwardRequest("   ")},
		{"forward control char newline", geocoding.ForwardRequest("Seattle\nWA")},
		{"forward control char tab", geocoding.ForwardRequest("Seattle\tWA")},
		{"forward control char nul", geocoding.ForwardRequest("Seattle\x00WA")},
		{"forward invalid utf8", geocoding.ForwardRequest("Seattle\xff")},
		{"forward oversized query", geocoding.ForwardRequest(strings.Repeat("a", geocoding.MaxQueryBytes+1))},
		{"forward with latitude", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", Latitude: &zero}},
		{"forward with longitude", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", Longitude: &zero}},
		{"forward negative maxResults", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", MaxResults: -1}},
		{"forward oversized maxResults", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", MaxResults: geocoding.MaxResults + 1}},
		{"forward negative timeout", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", TimeoutMillis: -1}},
		{"forward oversized timeout", geocoding.Request{Operation: geocoding.Forward, Query: "Seattle", TimeoutMillis: geocoding.MaxTimeoutMillis + 1}},
		{"forward bounds south > north", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 38, West: -123, North: 37, East: -122}}},
		{"forward bounds NaN", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: nan, West: -123, North: 38, East: -122}}},
		{"forward bounds +Inf", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: posInf, North: 38, East: -122}}},
		{"forward bounds -Inf", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: -123, North: negInf, East: -122}}},
		{"forward bounds lat out of range", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: -91, West: -123, North: 38, East: -122}}},
		{"forward bounds north > 90", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: -123, North: 90.1, East: -122}}},
		{"forward bounds lng out of range", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: -181, North: 38, East: -122}}},
		{"forward bounds east > 180", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: -123, North: 38, East: 180.1}}},
		{"forward bounds east < -180", geocoding.Request{Operation: geocoding.Forward, Query: "SF", Bounds: &geocoding.Bounds{South: 37, West: -123, North: 38, East: -180.1}}},
		{"reverse missing coords", geocoding.Request{Operation: geocoding.Reverse}},
		{"reverse missing lng", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero}},
		{"reverse missing lat", geocoding.Request{Operation: geocoding.Reverse, Longitude: &zero}},
		{"reverse NaN lat", geocoding.Request{Operation: geocoding.Reverse, Latitude: &nan, Longitude: &zero}},
		{"reverse +Inf lng", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &posInf}},
		{"reverse -Inf lat", geocoding.Request{Operation: geocoding.Reverse, Latitude: &negInf, Longitude: &zero}},
		{"reverse lat > 90", geocoding.Request{Operation: geocoding.Reverse, Latitude: &overLat, Longitude: &zero}},
		{"reverse lat < -90", geocoding.Request{Operation: geocoding.Reverse, Latitude: &underLat, Longitude: &zero}},
		{"reverse lng > 180", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &overLng}},
		{"reverse lng < -180", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &underLng}},
		{"reverse with query", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, Query: "Seattle"}},
		{"reverse with bounds", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, Bounds: &geocoding.Bounds{South: 0, West: 0, North: 1, East: 1}}},
		{"reverse maxResults > 5", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, MaxResults: geocoding.MaxReverseResults + 1}},
		{"reverse negative maxResults", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, MaxResults: -1}},
		{"reverse oversized timeout", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, TimeoutMillis: geocoding.MaxTimeoutMillis + 1}},
	}
	for _, tc := range invalidRequests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("expected validation error for %+v", tc.req)
			}
			if _, err := geocoding.Service(tc.req); err == nil {
				t.Fatalf("expected Service error for %+v", tc.req)
			}
		})
	}
}

func TestValidateServiceRejectsRawWireViolations(t *testing.T) {
	def := geocoding.Definition()
	invalidPayloads := []string{
		`{}`,
		`{"operation":"forward","query":"SF","unknown":true}`,
		`{"operation":"forward","query":"SF","latitude":0}`,
		`{"operation":"forward","query":"SF","longitude":0}`,
		`{"operation":"forward","query":"SF","latitude":null}`,
		`{"operation":"forward","query":"SF","bounds":null}`,
		`{"operation":"forward","query":"SF","bounds":{"south":37,"west":-123,"north":38}}`,
		`{"operation":"forward","query":"SF","bounds":{"south":37,"west":-123,"north":38,"east":-122,"extra":1}}`,
		`{"operation":"forward","query":"SF","maxResults":null}`,
		`{"operation":"reverse","latitude":37.7,"longitude":-122.4,"query":""}`,
		`{"operation":"reverse","latitude":37.7,"longitude":-122.4,"bounds":null}`,
		`{"operation":"reverse","latitude":37.7,"longitude":-122.4,"extra":"bad"}`,
		`{"operation":"forward","query":"SF"} {}`,
	}
	for _, payload := range invalidPayloads {
		if err := def.ValidateService(extension.ServiceOperation{Name: geocoding.Name, Payload: payload}); err == nil {
			t.Fatalf("ValidateService accepted invalid payload: %s", payload)
		}
	}
	if err := def.ValidateService(extension.ServiceOperation{Name: "other.ext/v1", Payload: `{"operation":"forward","query":"SF"}`}); err == nil {
		t.Fatal("ValidateService accepted mismatched extension name")
	}
}

func TestDecodeResultAndAcceptValidation(t *testing.T) {
	forwardReq := geocoding.ForwardRequest("City Hall")
	forwardReq.MaxResults = 2
	reverseReq := geocoding.ReverseRequest(37.7793, -122.4193)

	t.Run("empty results are accepted", func(t *testing.T) {
		res, err := geocoding.DecodeResult(`{"places":[]}`)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Places) != 0 {
			t.Fatalf("expected 0 places, got %d", len(res.Places))
		}
		if err := forwardReq.Accept(res); err != nil {
			t.Fatalf("forward Accept rejected empty result: %v", err)
		}
		if err := reverseReq.Accept(res); err != nil {
			t.Fatalf("reverse Accept rejected empty result: %v", err)
		}
	})

	t.Run("full valid place is decoded and accepted", func(t *testing.T) {
		raw := `{"places":[{"latitude":37.7793,"longitude":-122.4193,"label":"City Hall, San Francisco","street":"1 Dr Carlton B Goodlett Pl","city":"San Francisco","region":"California","postalCode":"94102","country":"United States","countryCode":"US"}]}`
		res, err := geocoding.DecodeResult(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Places) != 1 || res.Places[0].CountryCode != "US" || res.Places[0].City != "San Francisco" {
			t.Fatalf("unexpected decoded place: %+v", res)
		}
		if err := forwardReq.Accept(res); err != nil {
			t.Fatal(err)
		}
		if err := reverseReq.Accept(res); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rejects invalid results", func(t *testing.T) {
		oversized := strings.Repeat("x", geocoding.MaxFieldBytes+1)
		invalidJSONs := []string{
			`{}`,
			`{"places":null}`,
			`{"places":[null]}`,
			`{"places":[],"extra":1}`,
			`{"places":[]} {}`,
			`{"places":[{"latitude":37.7,"longitude":-122.4}]}`,
			`{"places":[{"latitude":37.7,"label":"Missing lng"}]}`,
			`{"places":[{"longitude":-122.4,"label":"Missing lat"}]}`,
			`{"places":[{"latitude":91,"longitude":0,"label":"Bad lat"}]}`,
			`{"places":[{"latitude":0,"longitude":-181,"label":"Bad lng"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":""}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"   "}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"Bad\nLabel"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"` + oversized + `"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","street":"` + oversized + `"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","city":"Bad\tCity"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","region":"   "}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"us"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"USA"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"U1"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","street":null}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","unknown":"field"}]}`,
		}
		for _, raw := range invalidJSONs {
			if _, err := geocoding.DecodeResult(raw); err == nil {
				t.Fatalf("DecodeResult accepted invalid payload: %s", raw)
			}
		}
	})

	t.Run("accept rejects NaN Inf and exceeding maxResults", func(t *testing.T) {
		validPlace := geocoding.Place{Latitude: 37.7793, Longitude: -122.4193, Label: "City Hall"}
		if err := forwardReq.Accept(geocoding.Result{Places: []geocoding.Place{validPlace, validPlace, validPlace}}); err == nil {
			t.Fatal("forward Accept admitted 3 places when maxResults=2")
		}
		if err := reverseReq.Accept(geocoding.Result{Places: []geocoding.Place{validPlace, validPlace, validPlace, validPlace}}); err == nil {
			t.Fatal("reverse Accept admitted 4 places when default reverse maxResults=3")
		}
		if err := forwardReq.Accept(geocoding.Result{Places: []geocoding.Place{{Latitude: math.NaN(), Longitude: 0, Label: "NaN"}}}); err == nil {
			t.Fatal("Accept admitted NaN latitude")
		}
		if err := forwardReq.Accept(geocoding.Result{Places: []geocoding.Place{{Latitude: 0, Longitude: math.Inf(-1), Label: "Inf"}}}); err == nil {
			t.Fatal("Accept admitted Inf longitude")
		}
		if err := forwardReq.Accept(geocoding.Result{}); err == nil {
			t.Fatal("Accept admitted nil places slice")
		}
	})
}

func TestNativeUIExtensionAdmission(t *testing.T) {
	var observed []nativeui.ServiceResult
	var decoded []geocoding.Result

	route := nativeui.Route{
		Path: "/geocode",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Geocode",
				Text:  "Lookup places",
				Actions: []nativeui.Action{
					{ID: "forward", Label: "Forward"},
					{ID: "reverse", Label: "Reverse"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"forward": func(_ context.Context, _ nativeui.Request) (nativeui.Result, error) {
				req := geocoding.ForwardRequest("City Hall, San Francisco")
				req.MaxResults = 2
				op, err := geocoding.Service(req)
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "lookup", Extension: op}}, nil
			},
			"reverse": func(_ context.Context, _ nativeui.Request) (nativeui.Result, error) {
				op, err := geocoding.Service(geocoding.ReverseRequest(37.7793, -122.4193))
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "lookup", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"lookup": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				observed = append(observed, result)
				if result.Status == nativeui.EffectCompleted {
					parsed, err := geocoding.DecodeResult(result.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					decoded = append(decoded, parsed)
				}
				return nativeui.Result{Announcement: string(result.Status)}, nil
			},
		},
	}

	plain, err := nativeui.New("/geocode", route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.Dispatch(context.Background(), "/geocode", "forward", nil); err == nil {
		t.Fatal("unregistered app admitted geocoding service operation")
	}

	app, err := nativeui.NewWithExtensions("/geocode", []extension.Definition{geocoding.Definition()}, route)
	if err != nil {
		t.Fatal(err)
	}

	session := nativeuitest.Open(t, app, "/geocode", "android", geocoding.Name)
	issued := session.Action("forward", nil)
	if issued.Error != nil || issued.ServiceID == "" || issued.Response.Service == nil || issued.Response.Service.Extension == nil {
		t.Fatalf("forward action did not issue service request: %+v", issued)
	}

	// Reject malformed and out-of-policy results before reaching the continuation.
	for _, bad := range []nativeui.ServiceResult{
		{Status: nativeui.EffectCompleted},
		{Status: nativeui.EffectCompleted, Extension: `{}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":95,"longitude":0,"label":"Bad"}]}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":1,"longitude":2,"label":"A","countryCode":"usa"}]}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":1,"longitude":2,"label":"A"},{"latitude":1,"longitude":2,"label":"B"},{"latitude":1,"longitude":2,"label":"C"}]}`},
		{Status: nativeui.EffectCancelled, Extension: `{"places":[]}`},
	} {
		reply := session.ServiceResult(issued, bad)
		if reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("invalid service result %+v admitted: %+v", bad, reply)
		}
	}

	// Accept valid forward result.
	validPayload := `{"places":[{"latitude":37.7793,"longitude":-122.4193,"label":"City Hall","city":"San Francisco","countryCode":"US"}]}`
	settled := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: validPayload})
	if settled.Error != nil || settled.Response.Announcement != "completed" {
		t.Fatalf("valid forward result failed: %+v", settled)
	}
	if len(decoded) != 1 || len(decoded[0].Places) != 1 || decoded[0].Places[0].Label != "City Hall" {
		t.Fatalf("unexpected decoded results: %+v", decoded)
	}

	// Accept zero-place reverse result.
	revIssued := session.Action("reverse", nil)
	if revIssued.Error != nil || revIssued.ServiceID == "" {
		t.Fatalf("reverse action failed: %+v", revIssued)
	}
	revSettled := session.ServiceResult(revIssued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"places":[]}`})
	if revSettled.Error != nil || revSettled.Response.Announcement != "completed" {
		t.Fatalf("empty reverse result failed: %+v", revSettled)
	}
	if len(decoded) != 2 || len(decoded[1].Places) != 0 {
		t.Fatalf("expected empty reverse result, got %+v", decoded)
	}

	// Accept unsupported outcome.
	unsupIssued := session.Action("reverse", nil)
	unsupSettled := session.ServiceResult(unsupIssued, nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Geocoding is unavailable on this device."})
	if unsupSettled.Error != nil || unsupSettled.Response.Announcement != "unsupported" {
		t.Fatalf("unsupported outcome failed: %+v", unsupSettled)
	}
	if len(observed) != 3 || observed[2].Status != nativeui.EffectUnsupported {
		t.Fatalf("unexpected observed outcomes: %+v", observed)
	}
}
