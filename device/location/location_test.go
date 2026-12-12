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
