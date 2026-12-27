package geocoding_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/geocoding"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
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

func TestDefinitionContractAndManifest(t *testing.T) {
	def := geocoding.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) != 0 {
		t.Fatalf("static lint errors: %v", problems)
	}
	if def.Manifest.Name != geocoding.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != extension.APIVersion ||
		def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrGeocoding" || !slices.Contains(def.Manifest.Android.Permissions, "android.permission.INTERNET") {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
	for _, perm := range def.Manifest.Android.Permissions {
		if strings.Contains(perm, "LOCATION") {
			t.Fatalf("geocoding must not declare location permissions: %v", def.Manifest.Android.Permissions)
		}
	}
}

func TestRequestValidationAndEncoding(t *testing.T) {
	t.Run("forward defaults and trim", func(t *testing.T) {
		op, err := geocoding.Service(geocoding.Request{Operation: geocoding.Forward, Query: "  City Hall, San Francisco  "})
		mustErrIf(t, err != nil || op.Name != geocoding.Name, "Service: op=%+v err=%v", op, err)
		var wire geocoding.Request
		if err := json.Unmarshal([]byte(op.Payload), &wire); err != nil || wire.Query != "City Hall, San Francisco" || wire.MaxResults != geocoding.DefaultMaxResults || wire.TimeoutMillis != geocoding.DefaultTimeoutMillis {
			t.Fatalf("unexpected normalized payload: %+v err=%v", wire, err)
		}
		mustErrf(t, geocoding.Definition().ValidateService(*op), "ValidateService rejected Service output")
	})
	t.Run("forward with bounds including antimeridian", func(t *testing.T) {
		req := geocoding.ForwardRequest("Suva, Fiji")
		req.Bounds = &geocoding.Bounds{South: -19.0, West: 177.0, North: -17.0, East: -179.0}
		req.MaxResults, req.TimeoutMillis = geocoding.MaxResults, geocoding.MaxTimeoutMillis
		op, err := geocoding.Service(req)
		mustErrIf(t, err != nil || geocoding.Definition().ValidateService(*op) != nil, "antimeridian bounds failed: %v", err)
	})
	t.Run("reverse with zero and boundary coordinates", func(t *testing.T) {
		for _, pair := range [][2]float64{{0, 0}, {-90, -180}, {90, 180}, {37.7793, -122.4193}} {
			op, err := geocoding.Service(geocoding.ReverseRequest(pair[0], pair[1]))
			mustErrf(t, err, "coords %v", pair)
			var wire geocoding.Request
			if err := json.Unmarshal([]byte(op.Payload), &wire); err != nil || wire.MaxResults != geocoding.DefaultReverseResult || wire.TimeoutMillis != geocoding.DefaultTimeoutMillis {
				t.Fatalf("unexpected reverse defaults: %+v err=%v", wire, err)
			}
			mustErrf(t, geocoding.Definition().ValidateService(*op), "ValidateService rejected %v", pair)
		}
	})
	zero, nan, posInf, negInf := 0.0, math.NaN(), math.Inf(1), math.Inf(-1)
	overLat, underLat, overLng, underLng := 90.0001, -90.0001, 180.0001, -180.0001
	for _, tc := range []struct {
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
		{"reverse with bounds", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, Bounds: &geocoding.Bounds{North: 1, East: 1}}},
		{"reverse maxResults > 5", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, MaxResults: geocoding.MaxReverseResults + 1}},
		{"reverse negative maxResults", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, MaxResults: -1}},
		{"reverse oversized timeout", geocoding.Request{Operation: geocoding.Reverse, Latitude: &zero, Longitude: &zero, TimeoutMillis: geocoding.MaxTimeoutMillis + 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.req.Validate() == nil {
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
	for _, payload := range []string{
		`{}`, `{"operation":"forward","query":"SF","unknown":true}`, `{"operation":"forward","query":"SF","latitude":0}`,
		`{"operation":"forward","query":"SF","longitude":0}`, `{"operation":"forward","query":"SF","latitude":null}`,
		`{"operation":"forward","query":"SF","bounds":null}`, `{"operation":"forward","query":"SF","bounds":{"south":37,"west":-123,"north":38}}`,
		`{"operation":"forward","query":"SF","bounds":{"south":37,"west":-123,"north":38,"east":-122,"extra":1}}`,
		`{"operation":"forward","query":"SF","maxResults":null}`, `{"operation":"reverse","latitude":37.7,"longitude":-122.4,"query":""}`,
		`{"operation":"reverse","latitude":37.7,"longitude":-122.4,"bounds":null}`, `{"operation":"reverse","latitude":37.7,"longitude":-122.4,"extra":"bad"}`,
		`{"operation":"forward","query":"SF"} {}`,
	} {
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
		mustErrIf(t, err != nil || len(res.Places) != 0 || forwardReq.Accept(res) != nil || reverseReq.Accept(res) != nil, "empty result failed: %+v %v", res, err)
	})
	t.Run("full valid place is decoded and accepted", func(t *testing.T) {
		res, err := geocoding.DecodeResult(`{"places":[{"latitude":37.7793,"longitude":-122.4193,"label":"City Hall, San Francisco","street":"1 Dr Carlton B Goodlett Pl","city":"San Francisco","region":"California","postalCode":"94102","country":"United States","countryCode":"US"}]}`)
		mustErrIf(t, err != nil || len(res.Places) != 1 || res.Places[0].CountryCode != "US" || res.Places[0].City != "San Francisco" || forwardReq.Accept(res) != nil || reverseReq.Accept(res) != nil,
			"valid place failed: %+v %v", res, err)
	})
	t.Run("rejects invalid results", func(t *testing.T) {
		oversized := strings.Repeat("x", geocoding.MaxFieldBytes+1)
		for _, raw := range []string{
			`{}`, `{"places":null}`, `{"places":[null]}`, `{"places":[],"extra":1}`, `{"places":[]} {}`,
			`{"places":[{"latitude":37.7,"longitude":-122.4}]}`, `{"places":[{"latitude":37.7,"label":"Missing lng"}]}`,
			`{"places":[{"longitude":-122.4,"label":"Missing lat"}]}`, `{"places":[{"latitude":91,"longitude":0,"label":"Bad lat"}]}`,
			`{"places":[{"latitude":0,"longitude":-181,"label":"Bad lng"}]}`, `{"places":[{"latitude":0,"longitude":0,"label":""}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"   "}]}`, `{"places":[{"latitude":0,"longitude":0,"label":"Bad\nLabel"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"` + oversized + `"}]}`, `{"places":[{"latitude":0,"longitude":0,"label":"OK","street":"` + oversized + `"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","city":"Bad\tCity"}]}`, `{"places":[{"latitude":0,"longitude":0,"label":"OK","region":"   "}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"us"}]}`, `{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"USA"}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","countryCode":"U1"}]}`, `{"places":[{"latitude":0,"longitude":0,"label":"OK","street":null}]}`,
			`{"places":[{"latitude":0,"longitude":0,"label":"OK","unknown":"field"}]}`,
		} {
			if _, err := geocoding.DecodeResult(raw); err == nil {
				t.Fatalf("DecodeResult accepted invalid payload: %s", raw)
			}
		}
	})
	t.Run("accept rejects NaN Inf and exceeding maxResults", func(t *testing.T) {
		vp := geocoding.Place{Latitude: 37.7793, Longitude: -122.4193, Label: "City Hall"}
		for _, bad := range []struct {
			req geocoding.Request
			res geocoding.Result
		}{
			{forwardReq, geocoding.Result{Places: []geocoding.Place{vp, vp, vp}}},
			{reverseReq, geocoding.Result{Places: []geocoding.Place{vp, vp, vp, vp}}},
			{forwardReq, geocoding.Result{Places: []geocoding.Place{{Latitude: math.NaN(), Label: "NaN"}}}},
			{forwardReq, geocoding.Result{Places: []geocoding.Place{{Longitude: math.Inf(-1), Label: "Inf"}}}},
			{forwardReq, geocoding.Result{}},
		} {
			mustErrIf(t, bad.req.Accept(bad.res) == nil, "Accept admitted invalid result %+v", bad.res)
		}
	})
}

func TestNativeUIExtensionAdmission(t *testing.T) {
	var observed []nativeui.ServiceResult
	var decoded []geocoding.Result
	fwd := geocoding.ForwardRequest("City Hall, San Francisco")
	fwd.MaxResults = 2
	handleReq := func(req geocoding.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := geocoding.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "lookup", Extension: op}}, nil
		}
	}
	route := nativeui.Route{
		Path: "/geocode",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Geocode", Text: "Lookup places", Actions: []nativeui.Action{{ID: "forward", Label: "Forward"}, {ID: "reverse", Label: "Reverse"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"forward": handleReq(fwd), "reverse": handleReq(geocoding.ReverseRequest(37.7793, -122.4193))},
		Services: map[string]nativeui.ServiceRespond{"lookup": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			observed = append(observed, result)
			if result.Status == nativeui.EffectCompleted {
				parsed, err := geocoding.DecodeResult(result.Extension)
				if err != nil {
					return nativeui.Result{}, err
				}
				decoded = append(decoded, parsed)
			}
			return nativeui.Result{Announcement: string(result.Status)}, nil
		}},
	}
	plain, err := nativeui.New("/geocode", route)
	mustErr(t, err)
	if _, err := plain.Dispatch(context.Background(), "/geocode", "forward", nil); err == nil {
		t.Fatal("unregistered app admitted geocoding service operation")
	}
	app, err := nativeui.NewWithExtensions("/geocode", []extension.Definition{geocoding.Definition()}, route)
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/geocode", "android", geocoding.Name)
	issued := session.Action("forward", nil)
	mustErrIf(t, issued.Error != nil || issued.ServiceID == "" || issued.Response.Service == nil || issued.Response.Service.Extension == nil,
		"forward action did not issue service request: %+v", issued)
	for _, bad := range []nativeui.ServiceResult{
		{Status: nativeui.EffectCompleted},
		{Status: nativeui.EffectCompleted, Extension: `{}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":95,"longitude":0,"label":"Bad"}]}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":1,"longitude":2,"label":"A","countryCode":"usa"}]}`},
		{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":1,"longitude":2,"label":"A"},{"latitude":1,"longitude":2,"label":"B"},{"latitude":1,"longitude":2,"label":"C"}]}`},
		{Status: nativeui.EffectCancelled, Extension: `{"places":[]}`},
	} {
		if r := session.ServiceResult(issued, bad); r.Error == nil || r.Error.Code != "validation" {
			t.Fatalf("invalid service result %+v admitted: %+v", bad, r)
		}
	}
	if r := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"places":[{"latitude":37.7793,"longitude":-122.4193,"label":"City Hall","city":"San Francisco","countryCode":"US"}]}`}); r.Error != nil || r.Response.Announcement != "completed" || len(decoded) != 1 || len(decoded[0].Places) != 1 || decoded[0].Places[0].Label != "City Hall" {
		t.Fatalf("valid forward result failed: %+v %+v", r, decoded)
	}
	if r := session.ServiceResult(session.Action("reverse", nil), nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"places":[]}`}); r.Error != nil || r.Response.Announcement != "completed" || len(decoded) != 2 || len(decoded[1].Places) != 0 {
		t.Fatalf("empty reverse result failed: %+v %+v", r, decoded)
	}
	if r := session.ServiceResult(session.Action("reverse", nil), nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Geocoding is unavailable on this device."}); r.Error != nil || r.Response.Announcement != "unsupported" || len(observed) != 3 || observed[2].Status != nativeui.EffectUnsupported {
		t.Fatalf("unsupported outcome failed: %+v %+v", r, observed)
	}
}

func TestAndroidGeocodingPolicy(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "GeocodingPolicy.java", filepath.Join("testdata", "GeocodingPolicyTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile geocoding policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GeocodingPolicyTest").CombinedOutput()
	mustErrIf(t, err != nil, "run geocoding policy tests: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGeocodingSanitizesGoWhitespace(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	args := []string{"-cp", "", "dev.gofastr.nativeui.GeocodingPolicyTest", "whitespace"}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if unicode.IsSpace(r) {
			args = append(args, strconv.FormatInt(int64(r), 16))
		}
	}
	if !slices.Contains(args, "a0") || !slices.Contains(args, "202f") {
		t.Fatalf("expected no-break spaces in Go's space set, got %v", args[4:])
	}
	classes := t.TempDir()
	args[1] = classes
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "GeocodingPolicy.java", filepath.Join("testdata", "GeocodingPolicyTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile geocoding policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, args...).CombinedOutput()
	mustErrIf(t, err != nil, "run whitespace checks: %v\n%s", err, output)
	for _, field := range []string{"\u00a0", "\u2007\u202f"} {
		place := geocoding.Place{Latitude: 1, Longitude: 2, Label: "Place", City: field}
		mustErrIf(t, place.Validate() == nil, "Go accepted a city made only of %q; the Java sanitizer must drop it", field)
	}
}

func TestAndroidGofastrGeocodingAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	work := t.TempDir()
	stubs := filepath.Join(work, "stubs")
	classes := filepath.Join(work, "classes")
	writeStub := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(stubs, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustErr(t, os.WriteFile(full, []byte(content), 0o600))
		return full
	}
	stubFiles := []string{
		writeStub("android/os/Build.java", `package android.os;
public final class Build {
    public static final class VERSION { public static int SDK_INT = 33; }
}
`),
		writeStub("android/os/Bundle.java", `package android.os;
public class Bundle {}
`),
		writeStub("android/content/Context.java", `package android.content;
public class Context {
    public Context getApplicationContext() { return this; }
}
`),
		writeStub("android/app/Application.java", `package android.app;
import android.content.Context;
import android.os.Bundle;
import java.util.*;
public class Application extends Context {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity a, Bundle b);
        void onActivityStarted(Activity a);
        void onActivityResumed(Activity a);
        void onActivityPaused(Activity a);
        void onActivityStopped(Activity a);
        void onActivitySaveInstanceState(Activity a, Bundle b);
        void onActivityDestroyed(Activity a);
    }
    public final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.add(cb); }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.remove(cb); }
    public void dispatchPaused(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityPaused(a); }
    public void dispatchStopped(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityStopped(a); }
    public void dispatchDestroyed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityDestroyed(a); }
}
`),
		writeStub("android/app/Activity.java", `package android.app;
import android.content.Context;
public class Activity extends Context {
    private final Application app;
    public boolean finishing;
    public boolean destroyed;
    public Activity(Application app) { this.app = app; }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}
`),
		writeStub("android/location/Address.java", `package android.location;
import java.util.*;
public class Address {
    private boolean hasLat, hasLng;
    private double lat, lng;
    private final Map<Integer, String> lines = new LinkedHashMap<>();
    private String featureName, subThoroughfare, thoroughfare, locality, adminArea, postalCode, countryName, countryCode;
    public Address(Locale locale) {}
    public boolean hasLatitude() { return hasLat; }
    public boolean hasLongitude() { return hasLng; }
    public double getLatitude() { return lat; }
    public double getLongitude() { return lng; }
    public void setLatitude(double v) { hasLat = true; lat = v; }
    public void setLongitude(double v) { hasLng = true; lng = v; }
    public void setAddressLine(int index, String line) { lines.put(index, line); }
    public int getMaxAddressLineIndex() { return lines.isEmpty() ? -1 : Collections.max(lines.keySet()); }
    public String getAddressLine(int index) { return lines.get(index); }
    public String getFeatureName() { return featureName; }
    public String getSubThoroughfare() { return subThoroughfare; }
    public String getThoroughfare() { return thoroughfare; }
    public String getLocality() { return locality; }
    public String getAdminArea() { return adminArea; }
    public String getPostalCode() { return postalCode; }
    public String getCountryName() { return countryName; }
    public String getCountryCode() { return countryCode; }
}
`),
		writeStub("android/location/Geocoder.java", `package android.location;
import android.content.Context;
import java.io.IOException;
import java.util.*;
public class Geocoder {
    public interface GeocodeListener {
        void onGeocode(List<Address> addresses);
        default void onError(String errorMessage) {}
    }
    public static boolean present = true;
    public static int calls = 0;
    public static GeocodeListener lastListener;
    public static void reset() { calls = 0; lastListener = null; }
    public static boolean isPresent() { return present; }
    public Geocoder(Context ctx, Locale locale) {}
    public void getFromLocationName(String name, int maxResults, GeocodeListener listener) { calls++; lastListener = listener; }
    public void getFromLocationName(String name, int maxResults, double s, double w, double n, double e, GeocodeListener listener) { calls++; lastListener = listener; }
    public void getFromLocation(double lat, double lng, int maxResults, GeocodeListener listener) { calls++; lastListener = listener; }
    public List<Address> getFromLocationName(String name, int maxResults) throws IOException { calls++; return Collections.emptyList(); }
    public List<Address> getFromLocationName(String name, int maxResults, double s, double w, double n, double e) throws IOException { calls++; return Collections.emptyList(); }
    public List<Address> getFromLocation(double lat, double lng, int maxResults) throws IOException { calls++; return Collections.emptyList(); }
}
`),
		writeStub("org/json/JSONException.java", `package org.json;
public class JSONException extends Exception {
    public JSONException(String msg) { super(msg); }
}
`),
		writeStub("org/json/JSONObject.java", `package org.json;
import java.util.*;
public class JSONObject {
    public static final Object NULL = new Object();
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String key, Object value) throws JSONException { map.put(key, value); return this; }
    public boolean has(String key) { return map.containsKey(key); }
    public boolean isNull(String key) { return !map.containsKey(key) || map.get(key) == null || map.get(key) == NULL; }
    public Object opt(String key) { return map.get(key); }
    public Object get(String key) throws JSONException { if (!map.containsKey(key)) throw new JSONException("missing " + key); return map.get(key); }
    public String optString(String key) { Object v = map.get(key); return v instanceof String ? (String) v : ""; }
    public JSONObject getJSONObject(String key) throws JSONException { Object v = get(key); if (!(v instanceof JSONObject)) throw new JSONException("not object"); return (JSONObject) v; }
    public JSONArray getJSONArray(String key) throws JSONException { Object v = get(key); if (!(v instanceof JSONArray)) throw new JSONException("not array"); return (JSONArray) v; }
    public Iterator<String> keys() { return map.keySet().iterator(); }
}
`),
		writeStub("org/json/JSONArray.java", `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public JSONObject getJSONObject(int i) throws JSONException { Object v = items.get(i); if (!(v instanceof JSONObject)) throw new JSONException("not object"); return (JSONObject) v; }
}
`),
		writeStub("dev/gofastr/nativeui/ExtensionHost.java", `package dev.gofastr.nativeui;
import android.app.Activity;
public interface ExtensionHost {
    Activity activity();
    void post(Runnable work);
    void postDelayed(Runnable work, long delayMillis);
    void removeCallbacks(Runnable work);
    void execute(Runnable work);
}
`),
		writeStub("dev/gofastr/nativeui/Extensions.java", `package dev.gofastr.nativeui;
import java.util.*;
import java.util.function.Consumer;
import org.json.JSONObject;
public final class Extensions {
    public interface Factory {
        Map<String, String> capabilities(ExtensionHost host);
    }
    public interface ServiceFactory extends Factory {
        default Map<String, List<String>> supportedOperations(ExtensionHost host) { return Collections.emptyMap(); }
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
    }
}
`),
	}
	mustErr(t, os.MkdirAll(classes, 0o700))
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, stubFiles...)
	compileArgs = append(compileArgs, "GeocodingPolicy.java", "GofastrGeocoding.java", filepath.Join("testdata", "GofastrGeocodingAdapterTest.java"))
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrGeocoding adapter JVM fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"api33", "legacyForwardPause", "legacyReverseDestroy", "legacyBoundedForwardTimeout"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.GofastrGeocodingAdapterTest", scenario)...).CombinedOutput()
			mustErrIf(t, err != nil, "run GofastrGeocodingAdapterTest: %v\n%s", err, output)
			t.Logf("%s", strings.TrimSpace(string(output)))
		})
	}
}

func TestAndroidGeocodingCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 33)
	pre.CompileExtras(t.Context(), t, nil, "GeocodingPolicy.java", "GofastrGeocoding.java")
	t.Logf("compiled GofastrGeocoding.java and GeocodingPolicy.java against android-%d", pre.API)
}
