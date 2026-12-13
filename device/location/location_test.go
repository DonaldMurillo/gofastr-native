package location

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	for _, request := range []Request{{Operation: Status}, {Operation: Authorize, Reason: "Show nearby places"}, {Operation: Current}, {Operation: Current, Accuracy: Coarse, TimeoutMillis: 60000}, {Operation: Track, MaxSamples: 100, DurationMillis: 120000, DistanceFilterMeters: 5}} {
		if err := request.Validate(); err != nil {
			t.Fatalf("%+v: %v", request, err)
		}
	}
	for _, request := range []Request{{}, {Operation: Status, Reason: "prompt"}, {Operation: Authorize, Accuracy: Best}, {Operation: Current, TimeoutMillis: -1}, {Operation: Current, TimeoutMillis: 60001}, {Operation: Current, MaxSamples: 1}, {Operation: Current, DurationMillis: 1000}, {Operation: Current, DistanceFilterMeters: 1}, {Operation: Current, Accuracy: "invalid"}, {Operation: Current, Reason: "bad\nreason"}, {Operation: Track, MaxSamples: 1}, {Operation: Track, MaxSamples: 101, DurationMillis: 1000}, {Operation: Track, MaxSamples: 1, DurationMillis: 120001}, {Operation: Track, MaxSamples: 1, DurationMillis: 1000, TimeoutMillis: 1}, {Operation: Track, MaxSamples: 1, DurationMillis: 1000, DistanceFilterMeters: math.NaN()}} {
		if request.Validate() == nil {
			t.Fatalf("accepted %+v", request)
		}
	}
}

func TestAccept(t *testing.T) {
	fix := Fix{Latitude: 37.3349, Longitude: -122.009, HorizontalAccuracyMeters: 5, VerticalAccuracyMeters: -1, SpeedMetersPerSecond: -1, CourseDegrees: -1, TimestampMillis: 1}
	result := Result{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}}
	for _, request := range []Request{{Operation: Current}, {Operation: Track, MaxSamples: 5, DurationMillis: 1000}} {
		if err := request.Accept(result); err != nil {
			t.Fatal(err)
		}
		empty := result
		empty.Fixes = nil
		if request.Accept(empty) == nil {
			t.Fatal("accepted no fixes")
		}
	}
	for _, permission := range []Permission{NotDetermined, Denied, Restricted, WhenInUse, Always} {
		if err := (Request{Operation: Status}).Accept(Result{Permission: permission}); err != nil {
			t.Fatal(err)
		}
	}
	if (Request{Operation: Status}).Accept(result) == nil {
		t.Fatal("status accepted fixes")
	}
	if (Request{Operation: Authorize}).Accept(result) == nil {
		t.Fatal("authorize accepted fixes")
	}
	for _, mutate := range []func(*Result){
		func(r *Result) { r.Permission = "unknown" }, func(r *Result) { r.Permission = Denied }, func(r *Result) { r.ServicesEnabled = false },
		func(r *Result) { r.Fixes = append(r.Fixes, fix) }, func(r *Result) { r.Fixes[0].Latitude = 91 }, func(r *Result) { r.Fixes[0].Longitude = -181 },
		func(r *Result) { r.Fixes[0].HorizontalAccuracyMeters = -1 }, func(r *Result) { r.Fixes[0].AltitudeMeters = math.Inf(1) },
		func(r *Result) { r.Fixes[0].VerticalAccuracyMeters = -2 }, func(r *Result) { r.Fixes[0].SpeedMetersPerSecond = -2 }, func(r *Result) { r.Fixes[0].CourseDegrees = 360 },
	} {
		bad := result
		bad.Fixes = []Fix{fix}
		mutate(&bad)
		if (Request{Operation: Current}).Accept(bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestRequiredWireFlags(t *testing.T) {
	encoded, err := json.Marshal(Result{Permission: NotDetermined})
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{`"servicesEnabled":false`, `"precise":false`} {
		if !strings.Contains(string(encoded), flag) {
			t.Fatalf("missing %s: %s", flag, encoded)
		}
	}
}

func TestGeofenceValidationAndBounds(t *testing.T) {
	valid := Geofence{
		ID:               "office_1.west-wing",
		Latitude:         37.3349,
		Longitude:        -122.009,
		RadiusMeters:     100,
		ExpirationMillis: MinGeofenceExpiration,
		NotifyOnEntry:    true,
		NotifyOnExit:     false,
	}
	for _, g := range []Geofence{
		valid,
		{ID: "a", Latitude: -90, Longitude: -180, RadiusMeters: MinGeofenceRadiusMeters, ExpirationMillis: 0, NotifyOnExit: true},
		{ID: strings.Repeat("Z", 64), Latitude: 90, Longitude: 180, RadiusMeters: MaxGeofenceRadiusMeters, ExpirationMillis: MaxGeofenceExpiration, NotifyOnEntry: true, NotifyOnExit: true},
	} {
		if err := g.Validate(); err != nil {
			t.Fatalf("rejected valid geofence %+v: %v", g, err)
		}
	}
	for _, mutate := range []func(*Geofence){
		func(g *Geofence) { g.ID = "" },
		func(g *Geofence) { g.ID = "-bad" },
		func(g *Geofence) { g.ID = ".bad" },
		func(g *Geofence) { g.ID = "_bad" },
		func(g *Geofence) { g.ID = "bad id" },
		func(g *Geofence) { g.ID = "bad/id" },
		func(g *Geofence) { g.ID = strings.Repeat("a", 65) },
		func(g *Geofence) { g.Latitude = -90.001 },
		func(g *Geofence) { g.Latitude = 90.001 },
		func(g *Geofence) { g.Latitude = math.NaN() },
		func(g *Geofence) { g.Latitude = math.Inf(1) },
		func(g *Geofence) { g.Longitude = -180.001 },
		func(g *Geofence) { g.Longitude = 180.001 },
		func(g *Geofence) { g.Longitude = math.NaN() },
		func(g *Geofence) { g.Longitude = math.Inf(-1) },
		func(g *Geofence) { g.RadiusMeters = 49.999 },
		func(g *Geofence) { g.RadiusMeters = 50000.001 },
		func(g *Geofence) { g.RadiusMeters = math.NaN() },
		func(g *Geofence) { g.RadiusMeters = math.Inf(1) },
		func(g *Geofence) { g.ExpirationMillis = -1 },
		func(g *Geofence) { g.ExpirationMillis = MinGeofenceExpiration - 1 },
		func(g *Geofence) { g.ExpirationMillis = MaxGeofenceExpiration + 1 },
		func(g *Geofence) { g.NotifyOnEntry, g.NotifyOnExit = false, false },
	} {
		bad := valid
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid geofence %+v", bad)
		}
	}

	for _, event := range []GeofenceEvent{
		{GeofenceID: "home", Transition: GeofenceEnter, TimestampMillis: 1},
		{GeofenceID: "office.1", Transition: GeofenceExit, TimestampMillis: 1700000000000},
	} {
		if err := event.Validate(); err != nil {
			t.Fatalf("rejected valid geofence event %+v: %v", event, err)
		}
	}
	for _, bad := range []GeofenceEvent{
		{GeofenceID: "", Transition: GeofenceEnter, TimestampMillis: 1},
		{GeofenceID: "-bad", Transition: GeofenceEnter, TimestampMillis: 1},
		{GeofenceID: "home", Transition: "dwell", TimestampMillis: 1},
		{GeofenceID: "home", Transition: "", TimestampMillis: 1},
		{GeofenceID: "home", Transition: GeofenceEnter, TimestampMillis: 0},
		{GeofenceID: "home", Transition: GeofenceExit, TimestampMillis: -5},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid geofence event %+v", bad)
		}
	}
}

func TestGeofenceRequestValidationAndAccept(t *testing.T) {
	fence := Geofence{
		ID:            "home",
		Latitude:      37.3349,
		Longitude:     -122.009,
		RadiusMeters:  150,
		NotifyOnEntry: true,
		NotifyOnExit:  true,
	}
	for _, req := range []Request{
		{Operation: RegisterGeofence, Geofence: &fence},
		{Operation: RemoveGeofence, GeofenceID: "home"},
		{Operation: ListGeofences},
	} {
		if !req.IsGeofence() {
			t.Fatalf("IsGeofence() = false for %+v", req)
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("rejected valid request %+v: %v", req, err)
		}
	}
	if (Request{Operation: ObserveGeofences}).IsGeofence() {
		t.Fatal("observe-geofences must not be treated as a one-shot request")
	}
	for _, bad := range []Request{
		{Operation: ObserveGeofences},
		{Operation: Status, Geofence: &fence},
		{Operation: Status, GeofenceID: "home"},
		{Operation: Authorize, Geofence: &fence},
		{Operation: Authorize, GeofenceID: "home"},
		{Operation: Current, Geofence: &fence},
		{Operation: Current, GeofenceID: "home"},
		{Operation: Track, MaxSamples: 1, DurationMillis: 1000, Geofence: &fence},
		{Operation: Track, MaxSamples: 1, DurationMillis: 1000, GeofenceID: "home"},
		{Operation: RegisterGeofence},
		{Operation: RegisterGeofence, Geofence: &fence, GeofenceID: "home"},
		{Operation: RegisterGeofence, Geofence: &fence, Accuracy: Best},
		{Operation: RegisterGeofence, Geofence: &fence, TimeoutMillis: 1000},
		{Operation: RegisterGeofence, Geofence: &fence, MaxSamples: 1},
		{Operation: RegisterGeofence, Geofence: &fence, DurationMillis: 1000},
		{Operation: RegisterGeofence, Geofence: &fence, DistanceFilterMeters: 1},
		{Operation: RegisterGeofence, Geofence: &fence, Reason: "arrival"},
		{Operation: RemoveGeofence},
		{Operation: RemoveGeofence, GeofenceID: "bad id"},
		{Operation: RemoveGeofence, GeofenceID: "home", Geofence: &fence},
		{Operation: RemoveGeofence, GeofenceID: "home", Reason: "cleanup"},
		{Operation: ListGeofences, Geofence: &fence},
		{Operation: ListGeofences, GeofenceID: "home"},
		{Operation: ListGeofences, Accuracy: Coarse},
	} {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid request %+v", bad)
		}
	}

	fix := Fix{Latitude: 37.3349, Longitude: -122.009, HorizontalAccuracyMeters: 5, VerticalAccuracyMeters: -1, SpeedMetersPerSecond: -1, CourseDegrees: -1, TimestampMillis: 1}
	regReq := Request{Operation: RegisterGeofence, Geofence: &fence}
	regRes := Result{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence}}
	if err := regReq.Accept(regRes); err != nil {
		t.Fatalf("register accept: %v", err)
	}
	for _, bad := range []Result{
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}, Geofences: []Geofence{fence}},
		{Permission: WhenInUse, ServicesEnabled: false, Precise: true, Geofences: []Geofence{fence}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: false, Geofences: []Geofence{fence}},
		{Permission: Denied, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence, fence}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{{ID: "other", Latitude: 1, Longitude: 2, RadiusMeters: 100, NotifyOnEntry: true}}},
	} {
		if regReq.Accept(bad) == nil {
			t.Fatalf("register accepted invalid result %+v", bad)
		}
	}

	remReq := Request{Operation: RemoveGeofence, GeofenceID: "home"}
	if err := remReq.Accept(Result{Permission: Denied}); err != nil {
		t.Fatalf("remove accept: %v", err)
	}
	for _, bad := range []Result{
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence}},
	} {
		if remReq.Accept(bad) == nil {
			t.Fatalf("remove accepted invalid result %+v", bad)
		}
	}

	listReq := Request{Operation: ListGeofences}
	if err := listReq.Accept(Result{Permission: NotDetermined}); err != nil {
		t.Fatalf("empty list accept: %v", err)
	}
	maxList := make([]Geofence, 0, MaxGeofences)
	for i := 0; i < MaxGeofences; i++ {
		g := fence
		g.ID = "zone-" + string(rune('a'+i))
		maxList = append(maxList, g)
	}
	if err := listReq.Accept(Result{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: maxList}); err != nil {
		t.Fatalf("max list accept: %v", err)
	}
	tooMany := append(append([]Geofence(nil), maxList...), Geofence{ID: "extra", Latitude: 0, Longitude: 0, RadiusMeters: 100, NotifyOnEntry: true})
	for _, bad := range []Result{
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: tooMany},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence, fence}},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Geofences: []Geofence{{ID: "bad id", Latitude: 0, Longitude: 0, RadiusMeters: 100, NotifyOnEntry: true}}},
	} {
		if listReq.Accept(bad) == nil {
			t.Fatalf("list accepted invalid result %+v", bad)
		}
	}

	// Non-geofence operations must reject geofences in results.
	if (Request{Operation: Status}).Accept(Result{Permission: WhenInUse, Geofences: []Geofence{fence}}) == nil {
		t.Fatal("status accepted geofences")
	}
	if (Request{Operation: Current}).Accept(Result{Permission: WhenInUse, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}, Geofences: []Geofence{fence}}) == nil {
		t.Fatal("current accepted geofences")
	}
}

func TestBackgroundLocationValidationAndAccept(t *testing.T) {
	fence := Geofence{
		ID:            "home",
		Latitude:      37.3349,
		Longitude:     -122.009,
		RadiusMeters:  150,
		NotifyOnEntry: true,
	}
	validReqs := []Request{
		{Operation: AuthorizeBackground},
		{Operation: AuthorizeBackground, Reason: "Record workout routes while the screen is off."},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: StartBackground, Accuracy: Best, IntervalMillis: 15000, DistanceFilterMeters: 25, Reason: "Recording route."},
		{Operation: StartBackground, Accuracy: Balanced, IntervalMillis: MaxBackgroundIntervalMillis, DistanceFilterMeters: MaxBackgroundDistanceFilterMeters},
		{Operation: StartBackground, Accuracy: Coarse, IntervalMillis: 30000, DistanceFilterMeters: 0},
		{Operation: StopBackground},
	}
	for _, req := range validReqs {
		if !req.IsBackground() {
			t.Fatalf("IsBackground() = false for %+v", req)
		}
		if req.IsGeofence() {
			t.Fatalf("IsGeofence() = true for %+v", req)
		}
		if err := req.Validate(); err != nil {
			t.Fatalf("rejected valid background request %+v: %v", req, err)
		}
	}
	if (Request{Operation: ObserveBackground}).IsBackground() {
		t.Fatal("observe-background must not be treated as a one-shot request")
	}

	invalidReqs := []Request{
		{Operation: ObserveBackground},
		{Operation: Status, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: Authorize, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: Current, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: Track, MaxSamples: 1, DurationMillis: 1000, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: RegisterGeofence, Geofence: &fence, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: RemoveGeofence, GeofenceID: "home", IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: ListGeofences, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: AuthorizeBackground, Accuracy: Best},
		{Operation: AuthorizeBackground, TimeoutMillis: 1000},
		{Operation: AuthorizeBackground, MaxSamples: 1},
		{Operation: AuthorizeBackground, DurationMillis: 1000},
		{Operation: AuthorizeBackground, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: AuthorizeBackground, DistanceFilterMeters: 1},
		{Operation: AuthorizeBackground, Geofence: &fence},
		{Operation: AuthorizeBackground, GeofenceID: "home"},
		{Operation: AuthorizeBackground, Reason: strings.Repeat("a", 201)},
		{Operation: AuthorizeBackground, Reason: "line1\nline2"},
		{Operation: StartBackground},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis - 1},
		{Operation: StartBackground, IntervalMillis: MaxBackgroundIntervalMillis + 1},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, Accuracy: "ultra"},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, DistanceFilterMeters: -1},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, DistanceFilterMeters: MaxBackgroundDistanceFilterMeters + 0.1},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, DistanceFilterMeters: math.NaN()},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, DistanceFilterMeters: math.Inf(1)},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, TimeoutMillis: 5000},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, MaxSamples: 1},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, DurationMillis: 5000},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, Geofence: &fence},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, GeofenceID: "home"},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, Reason: strings.Repeat("b", 201)},
		{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis, Reason: "bad\treason"},
		{Operation: StopBackground, Accuracy: Balanced},
		{Operation: StopBackground, TimeoutMillis: 1000},
		{Operation: StopBackground, MaxSamples: 1},
		{Operation: StopBackground, DurationMillis: 1000},
		{Operation: StopBackground, IntervalMillis: MinBackgroundIntervalMillis},
		{Operation: StopBackground, DistanceFilterMeters: 1},
		{Operation: StopBackground, Reason: "stop"},
		{Operation: StopBackground, Geofence: &fence},
		{Operation: StopBackground, GeofenceID: "home"},
	}
	for _, bad := range invalidReqs {
		if bad.Validate() == nil {
			t.Fatalf("accepted invalid background request %+v", bad)
		}
	}

	fix := Fix{Latitude: 37.3349, Longitude: -122.009, HorizontalAccuracyMeters: 5, VerticalAccuracyMeters: -1, SpeedMetersPerSecond: -1, CourseDegrees: -1, TimestampMillis: 1000}
	if err := fix.Validate(); err != nil {
		t.Fatalf("valid fix rejected: %v", err)
	}
	for _, badFix := range []Fix{
		{Latitude: math.NaN(), Longitude: 0, HorizontalAccuracyMeters: 1},
		{Latitude: 0, Longitude: math.Inf(1), HorizontalAccuracyMeters: 1},
		{Latitude: 90.1, Longitude: 0, HorizontalAccuracyMeters: 1},
		{Latitude: 0, Longitude: -180.1, HorizontalAccuracyMeters: 1},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: -1},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, VerticalAccuracyMeters: -2},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, SpeedMetersPerSecond: -2},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, CourseDegrees: -2},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, CourseDegrees: 360},
		{Latitude: 0, Longitude: 0, HorizontalAccuracyMeters: 1, TimestampMillis: -1},
	} {
		if badFix.Validate() == nil {
			t.Fatalf("accepted invalid fix %+v", badFix)
		}
	}

	authReq := Request{Operation: AuthorizeBackground}
	if err := authReq.Accept(Result{Permission: Always, ServicesEnabled: true, Precise: true}); err != nil {
		t.Fatalf("authorize-background accept: %v", err)
	}
	if err := authReq.Accept(Result{Permission: Always, ServicesEnabled: true, Precise: false}); err != nil {
		t.Fatalf("authorize-background coarse accept: %v", err)
	}
	for _, bad := range []Result{
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true},
		{Permission: Denied, ServicesEnabled: true, Precise: true},
		{Permission: Always, ServicesEnabled: false, Precise: true},
		{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true},
		{Permission: Always, ServicesEnabled: true, Precise: true, Fixes: []Fix{fix}},
		{Permission: Always, ServicesEnabled: true, Precise: true, Geofences: []Geofence{fence}},
	} {
		if authReq.Accept(bad) == nil {
			t.Fatalf("authorize-background accepted invalid result %+v", bad)
		}
	}

	startReq := Request{Operation: StartBackground, IntervalMillis: MinBackgroundIntervalMillis}
	if err := startReq.Accept(Result{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true}); err != nil {
		t.Fatalf("start-background accept: %v", err)
	}
	for _, bad := range []Result{
		{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: false},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, BackgroundActive: true},
		{Permission: Always, ServicesEnabled: false, Precise: true, BackgroundActive: true},
		{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true, Fixes: []Fix{fix}},
		{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true, Geofences: []Geofence{fence}},
	} {
		if startReq.Accept(bad) == nil {
			t.Fatalf("start-background accepted invalid result %+v", bad)
		}
	}

	stopReq := Request{Operation: StopBackground}
	for _, perm := range []Permission{NotDetermined, Denied, Restricted, WhenInUse, Always} {
		if err := stopReq.Accept(Result{Permission: perm}); err != nil {
			t.Fatalf("stop-background accept %s: %v", perm, err)
		}
	}
	for _, bad := range []Result{
		{Permission: Always, ServicesEnabled: true, BackgroundActive: true},
		{Permission: Always, ServicesEnabled: true, Fixes: []Fix{fix}},
		{Permission: Always, ServicesEnabled: true, Geofences: []Geofence{fence}},
	} {
		if stopReq.Accept(bad) == nil {
			t.Fatalf("stop-background accepted invalid result %+v", bad)
		}
	}

	// Status may report BackgroundActive only when ServicesEnabled && Permission == Always;
	// non-status non-start operations reject BackgroundActive.
	if err := (Request{Operation: Status}).Accept(Result{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true}); err != nil {
		t.Fatalf("status with backgroundActive rejected: %v", err)
	}
	if err := (Request{Operation: Status}).Accept(Result{Permission: Always, ServicesEnabled: true, Precise: false, BackgroundActive: true}); err != nil {
		t.Fatalf("status with coarse always and backgroundActive rejected: %v", err)
	}
	for _, badStatus := range []Result{
		{Permission: Always, ServicesEnabled: false, Precise: true, BackgroundActive: true},
		{Permission: WhenInUse, ServicesEnabled: true, Precise: true, BackgroundActive: true},
		{Permission: Denied, ServicesEnabled: true, Precise: false, BackgroundActive: true},
		{Permission: Restricted, ServicesEnabled: true, Precise: false, BackgroundActive: true},
		{Permission: NotDetermined, ServicesEnabled: true, Precise: false, BackgroundActive: true},
	} {
		if (Request{Operation: Status}).Accept(badStatus) == nil {
			t.Fatalf("status accepted invalid backgroundActive result %+v", badStatus)
		}
	}
	for _, req := range []Request{
		{Operation: Authorize},
		{Operation: Current},
		{Operation: Track, MaxSamples: 1, DurationMillis: 1000},
		{Operation: RegisterGeofence, Geofence: &fence},
		{Operation: RemoveGeofence, GeofenceID: "home"},
		{Operation: ListGeofences},
	} {
		res := Result{Permission: Always, ServicesEnabled: true, Precise: true, BackgroundActive: true}
		if req.Operation == Current || req.Operation == Track {
			res.Fixes = []Fix{fix}
		}
		if req.Operation == RegisterGeofence {
			res.Geofences = []Geofence{fence}
		}
		if req.Accept(res) == nil {
			t.Fatalf("%s accepted backgroundActive=true", req.Operation)
		}
	}

	// Strict JSON decoding rejects unknown fields and null operations.
	for _, raw := range []string{
		`{"operation":"start-background","intervalMillis":5000,"extra":1}`,
		`{"operation":null}`,
	} {
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		var req Request
		if err := dec.Decode(&req); err == nil && req.Validate() == nil {
			t.Fatalf("strict decode accepted %s", raw)
		}
	}
}
