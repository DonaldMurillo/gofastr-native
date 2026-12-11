package offlinemaps_test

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
	"github.com/DonaldMurillo/gofastr-native/extension/offlinemaps"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

const (
	validPackID  = "mappack-0123456789abcdef0123456789abcdef"
	validPackID2 = "mappack-fedcba9876543210fedcba9876543210"
	validURL     = "https://tiles.example.com/v1/{z}/{x}/{y}.png"
)

func sampleBounds() offlinemaps.Bounds {
	return offlinemaps.Bounds{
		South: 37.75,
		West:  -122.45,
		North: 37.80,
		East:  -122.40,
	}
}

func sampleDownload() offlinemaps.Request {
	b := sampleBounds()
	return offlinemaps.Request{
		Operation:    offlinemaps.Download,
		Name:         "San Francisco Downtown",
		TileTemplate: validURL,
		Attribution:  "© OpenStreetMap contributors",
		Bounds:       &b,
		MinZoom:      10,
		MaxZoom:      12,
		MaxBytes:     4 << 20,
	}
}

func samplePack(t *testing.T, id string, req offlinemaps.Request, bytesStored int64) offlinemaps.Pack {
	t.Helper()
	count, err := offlinemaps.TileCount(*req.Bounds, req.MinZoom, req.MaxZoom)
	if err != nil {
		t.Fatalf("TileCount: %v", err)
	}
	return offlinemaps.Pack{
		ID:              id,
		Name:            req.Name,
		Attribution:     req.Attribution,
		Bounds:          *req.Bounds,
		MinZoom:         req.MinZoom,
		MaxZoom:         req.MaxZoom,
		TileCount:       count,
		BytesStored:     bytesStored,
		Complete:        true,
		CreatedAtMillis: 1_700_000_000_000,
	}
}

func TestLibraryContract(t *testing.T) {
	def := offlinemaps.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) > 0 {
		t.Fatalf("extensionlint.Static errors: %v", problems)
	}
	if def.Manifest.Name != offlinemaps.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != 2 {
		t.Fatalf("unexpected manifest metadata: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrOfflineMaps" {
		t.Fatalf("unexpected Android manifest: %+v", def.Manifest.Android)
	}
}

func TestTileCount(t *testing.T) {
	world := offlinemaps.Bounds{South: -offlinemaps.MaxLatitude, West: -180, North: offlinemaps.MaxLatitude, East: 180}
	cases := []struct {
		name    string
		bounds  offlinemaps.Bounds
		minZ    int
		maxZ    int
		want    int
		wantErr bool
	}{
		{"world-z0", world, 0, 0, 1, false},
		{"world-z0-to-z2", world, 0, 2, 1 + 4 + 16, false},
		{"world-z0-to-z4", world, 0, 4, 1 + 4 + 16 + 64 + 256, false},
		{"world-z5-exceeds-512", world, 5, 5, 0, true},
		{"world-z0-to-z18-exceeds-512", world, 0, 18, 0, true},
		{"single-point-z18", offlinemaps.Bounds{South: 37.7793, West: -122.4193, North: 37.7793, East: -122.4193}, 18, 18, 1, false},
		{"single-point-z0-to-z18", offlinemaps.Bounds{South: 0, West: 0, North: 0, East: 0}, 0, 18, 19, false},
		{"sf-z10-to-z12", sampleBounds(), 10, 12, 6, false},
		{"exact-512-limit", offlinemaps.Bounds{South: 0.001, West: -180, North: 85.0511, East: 180}, 5, 5, 512, false},
		{"544-exceeds-512", offlinemaps.Bounds{South: 0, West: -180, North: 85.0511, East: 180}, 5, 5, 0, true},
		{"negative-min-zoom", world, -1, 0, 0, true},
		{"inverted-zoom", world, 3, 2, 0, true},
		{"zoom-above-max", world, 18, 19, 0, true},
		{"nan-south", offlinemaps.Bounds{South: math.NaN(), West: 0, North: 1, East: 1}, 0, 0, 0, true},
		{"inf-east", offlinemaps.Bounds{South: 0, West: 0, North: 1, East: math.Inf(1)}, 0, 0, 0, true},
		{"neg-inf-west", offlinemaps.Bounds{South: 0, West: math.Inf(-1), North: 1, East: 1}, 0, 0, 0, true},
		{"inverted-lat", offlinemaps.Bounds{South: 10, West: 0, North: 5, East: 1}, 0, 0, 0, true},
		{"inverted-lon", offlinemaps.Bounds{South: 0, West: 10, North: 1, East: 5}, 0, 0, 0, true},
		{"lat-above-mercator", offlinemaps.Bounds{South: 0, West: 0, North: 85.0512, East: 1}, 0, 0, 0, true},
		{"lat-below-mercator", offlinemaps.Bounds{South: -85.0512, West: 0, North: 0, East: 1}, 0, 0, 0, true},
		{"lon-below-180", offlinemaps.Bounds{South: 0, West: -180.1, North: 1, East: 1}, 0, 0, 0, true},
		{"lon-above-180", offlinemaps.Bounds{South: 0, West: 0, North: 1, East: 180.1}, 0, 0, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := offlinemaps.TileCount(tc.bounds, tc.minZ, tc.maxZ)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("TileCount(%+v, %d, %d) = %d, want error", tc.bounds, tc.minZ, tc.maxZ, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("TileCount(%+v, %d, %d) unexpected error: %v", tc.bounds, tc.minZ, tc.maxZ, err)
			}
			if got != tc.want {
				t.Fatalf("TileCount(%+v, %d, %d) = %d, want %d", tc.bounds, tc.minZ, tc.maxZ, got, tc.want)
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	registry, err := extension.New(offlinemaps.Definition())
	if err != nil {
		t.Fatal(err)
	}

	validRequests := []offlinemaps.Request{
		sampleDownload(),
		func() offlinemaps.Request {
			r := sampleDownload()
			r.TileTemplate = "https://tiles.example.com/tiles/{z}/{x}/{y}@2x.webp?api_key=pub123"
			r.MinZoom = 0
			r.MaxZoom = 0
			r.AllowMetered = true
			return r
		}(),
		{Operation: offlinemaps.List},
		{Operation: offlinemaps.Status, PackID: validPackID},
		{Operation: offlinemaps.Delete, PackID: validPackID},
		{Operation: offlinemaps.Clear},
	}
	for i, req := range validRequests {
		op, err := offlinemaps.Service(req)
		if err != nil {
			t.Fatalf("valid request %d (%s): Service failed: %v", i, req.Operation, err)
		}
		if err := registry.ValidateService(*op); err != nil {
			t.Fatalf("valid request %d (%s): ValidateService failed: %v", i, req.Operation, err)
		}
	}

	invalidTemplates := []struct {
		name string
		url  string
	}{
		{"empty", ""},
		{"http-scheme", "http://tiles.example.com/{z}/{x}/{y}.png"},
		{"userinfo-pass", "https://user:secret@tiles.example.com/{z}/{x}/{y}.png"},
		{"userinfo-only", "https://user@tiles.example.com/{z}/{x}/{y}.png"},
		{"backslash", `https://tiles.example.com/{z}\{x}\{y}.png`},
		{"control-char", "https://tiles.example.com/{z}/{x}/{y}.png\n"},
		{"space", "https://tiles.example.com/{z}/{x}/{y} .png"},
		{"fragment", "https://tiles.example.com/{z}/{x}/{y}.png#frag"},
		{"missing-y", "https://tiles.example.com/{z}/{x}.png"},
		{"duplicate-z", "https://tiles.example.com/{z}/{z}/{x}/{y}.png"},
		{"unsupported-placeholder", "https://tiles.example.com/{z}/{x}/{y}/{s}.png"},
		{"subdomain-placeholder", "https://{s}.tiles.example.com/{z}/{x}/{y}.png"},
		{"host-placeholder", "https://{z}.example.com/{x}/{y}.png"},
		{"query-placeholder", "https://tiles.example.com/{z}/{x}/{y}.png?k={key}"},
		{"unclosed-brace", "https://tiles.example.com/{z}/{x}/{y}/{bad.png"},
		{"dot-dot-segment", "https://tiles.example.com/../{z}/{x}/{y}.png"},
		{"dot-segment", "https://tiles.example.com/./{z}/{x}/{y}.png"},
		{"too-long", "https://tiles.example.com/" + strings.Repeat("a", 490) + "/{z}/{x}/{y}.png"},
	}
	for _, tc := range invalidTemplates {
		t.Run("template/"+tc.name, func(t *testing.T) {
			req := sampleDownload()
			req.TileTemplate = tc.url
			if _, err := offlinemaps.Service(req); err == nil {
				t.Fatalf("accepted invalid tileTemplate %q", tc.url)
			}
		})
	}

	invalidDownloads := map[string]func(*offlinemaps.Request){
		"empty-name":          func(r *offlinemaps.Request) { r.Name = "" },
		"blank-name":          func(r *offlinemaps.Request) { r.Name = "   " },
		"long-name":           func(r *offlinemaps.Request) { r.Name = strings.Repeat("a", offlinemaps.MaxNameBytes+1) },
		"control-name":        func(r *offlinemaps.Request) { r.Name = "City\x00Pack" },
		"empty-attribution":   func(r *offlinemaps.Request) { r.Attribution = "" },
		"blank-attribution":   func(r *offlinemaps.Request) { r.Attribution = "\t" },
		"long-attribution":    func(r *offlinemaps.Request) { r.Attribution = strings.Repeat("c", offlinemaps.MaxAttributionBytes+1) },
		"control-attribution": func(r *offlinemaps.Request) { r.Attribution = "Credit\nLine" },
		"missing-bounds":      func(r *offlinemaps.Request) { r.Bounds = nil },
		"too-many-tiles": func(r *offlinemaps.Request) {
			b := offlinemaps.Bounds{South: -80, West: -180, North: 80, East: 180}
			r.Bounds = &b
			r.MinZoom = 5
			r.MaxZoom = 6
		},
		"zero-max-bytes":      func(r *offlinemaps.Request) { r.MaxBytes = 0 },
		"oversized-max-bytes": func(r *offlinemaps.Request) { r.MaxBytes = offlinemaps.MaxPackBytes + 1 },
		"forbidden-pack-id":   func(r *offlinemaps.Request) { r.PackID = validPackID },
	}
	for name, mutate := range invalidDownloads {
		t.Run("download/"+name, func(t *testing.T) {
			req := sampleDownload()
			mutate(&req)
			if _, err := offlinemaps.Service(req); err == nil {
				t.Fatalf("accepted invalid download request (%s)", name)
			}
		})
	}

	rawInvalidPayloads := []struct {
		name    string
		payload string
	}{
		{"unknown-field", `{"operation":"list","extra":true}`},
		{"list-with-packId", `{"operation":"list","packId":"` + validPackID + `"}`},
		{"list-with-allowMetered", `{"operation":"list","allowMetered":false}`},
		{"clear-with-name", `{"operation":"clear","name":"x"}`},
		{"status-missing-packId", `{"operation":"status"}`},
		{"status-bad-packId-uppercase", `{"operation":"status","packId":"mappack-0123456789ABCDEF0123456789abcdef"}`},
		{"status-bad-packId-traversal", `{"operation":"status","packId":"../etc/passwd"}`},
		{"delete-with-extra", `{"operation":"delete","packId":"` + validPackID + `","maxBytes":1024}`},
		{"download-missing-bounds-coord", `{"operation":"download","name":"A","tileTemplate":"` + validURL + `","attribution":"© A","bounds":{"south":0,"west":0,"north":1},"minZoom":0,"maxZoom":0,"maxBytes":1024}`},
		{"download-bounds-unknown-field", `{"operation":"download","name":"A","tileTemplate":"` + validURL + `","attribution":"© A","bounds":{"south":0,"west":0,"north":1,"east":1,"path":"/data/x"},"minZoom":0,"maxZoom":0,"maxBytes":1024}`},
		{"download-missing-minZoom", `{"operation":"download","name":"A","tileTemplate":"` + validURL + `","attribution":"© A","bounds":{"south":0,"west":0,"north":1,"east":1},"maxZoom":0,"maxBytes":1024}`},
		{"unknown-operation", `{"operation":"export"}`},
		{"trailing-json", `{"operation":"list"}{}`},
	}
	for _, tc := range rawInvalidPayloads {
		t.Run("wire/"+tc.name, func(t *testing.T) {
			if err := registry.ValidateService(extension.ServiceOperation{Name: offlinemaps.Name, Payload: tc.payload}); err == nil {
				t.Fatalf("ValidateService accepted invalid payload: %s", tc.payload)
			}
		})
	}
}

func TestResultDecodingAndAccept(t *testing.T) {
	registry, err := extension.New(offlinemaps.Definition())
	if err != nil {
		t.Fatal(err)
	}

	dlReq := sampleDownload()
	dlOp, err := offlinemaps.Service(dlReq)
	if err != nil {
		t.Fatal(err)
	}
	pack1 := samplePack(t, validPackID, dlReq, 4096)
	pack2 := samplePack(t, validPackID2, dlReq, 8192)

	mustJSON := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Valid results for all 5 operations.
	validCases := []struct {
		name string
		req  offlinemaps.Request
		raw  string
	}{
		{
			"download",
			dlReq,
			mustJSON(map[string]any{"operation": "download", "pack": pack1}),
		},
		{
			"list-nonempty",
			offlinemaps.Request{Operation: offlinemaps.List},
			mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1, pack2}, "totalBytesStored": int64(4096 + 8192)}),
		},
		{
			"list-empty",
			offlinemaps.Request{Operation: offlinemaps.List},
			`{"operation":"list","packs":[],"totalBytesStored":0}`,
		},
		{
			"status-found",
			offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID},
			mustJSON(map[string]any{"operation": "status", "packId": validPackID, "found": true, "pack": pack1}),
		},
		{
			"status-missing",
			offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID},
			`{"operation":"status","packId":"` + validPackID + `","found":false}`,
		},
		{
			"delete-true",
			offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID},
			`{"operation":"delete","packId":"` + validPackID + `","deleted":true}`,
		},
		{
			"delete-false",
			offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID},
			`{"operation":"delete","packId":"` + validPackID + `","deleted":false}`,
		},
		{
			"clear",
			offlinemaps.Request{Operation: offlinemaps.Clear},
			`{"operation":"clear","deletedCount":2,"sweptTempCount":1}`,
		},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			op, err := offlinemaps.Service(tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if err := registry.AcceptService(*op, tc.raw); err != nil {
				t.Fatalf("AcceptService rejected valid %s result: %v", tc.name, err)
			}
			res, err := offlinemaps.DecodeResult(tc.raw)
			if err != nil {
				t.Fatalf("DecodeResult(%s): %v", tc.name, err)
			}
			if err := tc.req.Accept(res); err != nil {
				t.Fatalf("Request.Accept(%s): %v", tc.name, err)
			}
		})
	}

	// Reject malformed, mismatched, and over-limit results.
	overBudgetPack := pack1
	overBudgetPack.BytesStored = dlReq.MaxBytes + 1

	incompletePack := pack1
	incompletePack.Complete = false

	wrongTileCountPack := pack1
	wrongTileCountPack.TileCount = pack1.TileCount + 1

	wrongNamePack := pack1
	wrongNamePack.Name = "Other Region"

	traversalPack := pack1
	traversalPack.ID = "../../shared_prefs"

	worldReq := dlReq
	worldBounds := offlinemaps.Bounds{South: -offlinemaps.MaxLatitude, West: -180, North: offlinemaps.MaxLatitude, East: 180}
	worldReq.Bounds = &worldBounds
	worldReq.MinZoom = 0
	worldReq.MaxZoom = 1
	wrongRegionPack := samplePack(t, validPackID, worldReq, 4096)

	shiftedReq := dlReq
	shiftedBounds := offlinemaps.Bounds{South: 35.0, West: -120.0, North: 35.05, East: -119.95}
	shiftedReq.Bounds = &shiftedBounds
	wrongBoundsOnlyPack := samplePack(t, validPackID, shiftedReq, 4096)

	wrongMinZoomReq := dlReq
	wrongMinZoomReq.MinZoom = 11
	wrongMinZoomPack := samplePack(t, validPackID, wrongMinZoomReq, 4096)

	wrongMaxZoomReq := dlReq
	wrongMaxZoomReq.MaxZoom = 11
	wrongMaxZoomPack := samplePack(t, validPackID, wrongMaxZoomReq, 4096)

	if err := traversalPack.Validate(); err == nil {
		t.Fatalf("Pack.Validate accepted traversal ID %q", traversalPack.ID)
	}
	if err := dlReq.Accept(offlinemaps.Result{Operation: offlinemaps.Download, Pack: &wrongRegionPack}); err == nil {
		t.Fatalf("Request.Accept accepted whole-world pack for local request")
	}
	if err := dlReq.Accept(offlinemaps.Result{Operation: offlinemaps.Download, Pack: &wrongBoundsOnlyPack}); err == nil {
		t.Fatalf("Request.Accept accepted mismatched bounds pack")
	}
	if err := dlReq.Accept(offlinemaps.Result{Operation: offlinemaps.Download, Pack: &wrongMinZoomPack}); err == nil {
		t.Fatalf("Request.Accept accepted mismatched minZoom pack")
	}
	if err := dlReq.Accept(offlinemaps.Result{Operation: offlinemaps.Download, Pack: &wrongMaxZoomPack}); err == nil {
		t.Fatalf("Request.Accept accepted mismatched maxZoom pack")
	}

	ninePacks := make([]offlinemaps.Pack, offlinemaps.MaxPacks+1)
	var nineBytes int64
	for i := range ninePacks {
		ninePacks[i] = samplePack(t, fmt.Sprintf("mappack-%032x", i+1), dlReq, 1024)
		nineBytes += 1024
	}

	listOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.List})
	statusOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID})
	deleteOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID})
	clearOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Clear})

	invalidResults := []struct {
		name string
		op   extension.ServiceOperation
		raw  string
	}{
		{"unknown-field", *listOp, `{"operation":"list","packs":[],"totalBytesStored":0,"path":"/data/user/0/app"}`},
		{"mismatched-op", *dlOp, `{"operation":"list","packs":[],"totalBytesStored":0}`},
		{"download-over-budget", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": overBudgetPack})},
		{"download-incomplete", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": incompletePack})},
		{"download-wrong-tile-count", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongTileCountPack})},
		{"download-wrong-name", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongNamePack})},
		{"download-wrong-region", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongRegionPack})},
		{"download-wrong-bounds", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongBoundsOnlyPack})},
		{"download-wrong-min-zoom", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongMinZoomPack})},
		{"download-wrong-max-zoom", *dlOp, mustJSON(map[string]any{"operation": "download", "pack": wrongMaxZoomPack})},
		{"download-bounds-unknown-field", *dlOp, `{"operation":"download","pack":{"id":"` + validPackID + `","name":"San Francisco Downtown","attribution":"© OpenStreetMap contributors","bounds":{"south":37.75,"west":-122.45,"north":37.8,"east":-122.4,"path":"/data/x"},"minZoom":10,"maxZoom":12,"tileCount":6,"bytesStored":4096,"complete":true,"createdAtMillis":1700000000000}}`},
		{"list-traversal-pack-id", *listOp, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{traversalPack}, "totalBytesStored": int64(4096)})},
		{"list-too-many-packs", *listOp, mustJSON(map[string]any{"operation": "list", "packs": ninePacks, "totalBytesStored": nineBytes})},
		{"list-duplicate-id", *listOp, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1, pack1}, "totalBytesStored": int64(8192)})},
		{"list-wrong-total", *listOp, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1}, "totalBytesStored": int64(9999)})},
		{"status-wrong-pack-id", *statusOp, `{"operation":"status","packId":"` + validPackID2 + `","found":false}`},
		{"status-found-without-pack", *statusOp, `{"operation":"status","packId":"` + validPackID + `","found":true}`},
		{"status-missing-with-pack", *statusOp, mustJSON(map[string]any{"operation": "status", "packId": validPackID, "found": false, "pack": pack1})},
		{"delete-wrong-pack-id", *deleteOp, `{"operation":"delete","packId":"` + validPackID2 + `","deleted":true}`},
		{"clear-excessive-deleted", *clearOp, `{"operation":"clear","deletedCount":9,"sweptTempCount":0}`},
		{"clear-negative-swept", *clearOp, `{"operation":"clear","deletedCount":0,"sweptTempCount":-1}`},
		{"trailing-json", *clearOp, `{"operation":"clear","deletedCount":0,"sweptTempCount":0}extra`},
	}
	for _, tc := range invalidResults {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := registry.AcceptService(tc.op, tc.raw); err == nil {
				t.Fatalf("AcceptService accepted invalid result %s: %s", tc.name, tc.raw)
			}
		})
	}
}

func TestNativeUIEndToEndAdmission(t *testing.T) {
	dlReq := sampleDownload()
	pack := samplePack(t, validPackID, dlReq, 16384)
	dlResultBytes, err := json.Marshal(map[string]any{"operation": "download", "pack": pack})
	if err != nil {
		t.Fatal(err)
	}

	var lastStatus nativeui.EffectStatus
	var lastPackID string
	var lastCleared int

	app, err := nativeui.NewWithExtensions("/maps", []extension.Definition{offlinemaps.Definition()},
		nativeui.Route{
			Path: "/maps",
			Screen: func(ctx context.Context, req nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Offline Maps",
					Text:  "Manage downloaded map regions.",
					Actions: []nativeui.Action{
						{ID: "download", Label: "Download pack"},
						{ID: "clear", Label: "Clear packs"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"download": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
					op, err := offlinemaps.Service(dlReq)
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "offline", Extension: op}}, nil
				},
				"clear": func(ctx context.Context, req nativeui.Request) (nativeui.Result, error) {
					op, err := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Clear})
					if err != nil {
						return nativeui.Result{}, err
					}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "offline", Extension: op}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				"offline": func(ctx context.Context, req nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
					lastStatus = result.Status
					if result.Status != nativeui.EffectCompleted {
						return nativeui.Result{Announcement: result.Message}, nil
					}
					decoded, err := offlinemaps.DecodeResult(result.Extension)
					if err != nil {
						return nativeui.Result{}, err
					}
					if decoded.Operation == offlinemaps.Download && decoded.Pack != nil {
						lastPackID = decoded.Pack.ID
					}
					if decoded.Operation == offlinemaps.Clear {
						lastCleared = decoded.DeletedCount
					}
					return nativeui.Result{Announcement: "done"}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatalf("NewWithExtensions: %v", err)
	}

	session := nativeuitest.Open(t, app, "/maps", "android", offlinemaps.Name)

	// Valid download settlement reaches continuation.
	issued := session.Action("download", nil)
	if issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil {
		t.Fatalf("expected offline maps service request, got %+v", issued)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: string(dlResultBytes),
	})
	if done.Error != nil {
		t.Fatalf("valid download result rejected: %+v", done.Error)
	}
	if lastStatus != nativeui.EffectCompleted || lastPackID != validPackID {
		t.Fatalf("continuation got status=%q packID=%q, want completed/%s", lastStatus, lastPackID, validPackID)
	}

	// Forged completed result with raw OS path is rejected before continuation;
	// the task remains pending until a valid result settles it.
	issuedClear := session.Action("clear", nil)
	rejected := session.ServiceResult(issuedClear, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"clear","deletedCount":1,"sweptTempCount":0,"dir":"/data/private"}`,
	})
	if rejected.Error == nil || rejected.Error.Code != "validation" {
		t.Fatalf("expected validation error for forged result, got %+v", rejected)
	}
	cleared := session.ServiceResult(issuedClear, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"clear","deletedCount":1,"sweptTempCount":2}`,
	})
	if cleared.Error != nil || lastCleared != 1 {
		t.Fatalf("clear settlement failed: reply=%+v deletedCount=%d", cleared, lastCleared)
	}

	// Denied outcome (e.g. metered network refusal) settles cleanly without failing validation.
	issuedDenied := session.Action("download", nil)
	denied := session.ServiceResult(issuedDenied, nativeui.ServiceResult{
		Status:  nativeui.EffectDenied,
		Message: "Offline map download requires an unmetered network.",
	})
	if denied.Error != nil {
		t.Fatalf("denied outcome returned error: %+v", denied.Error)
	}
	if lastStatus != nativeui.EffectDenied {
		t.Fatalf("expected EffectDenied in continuation, got %q", lastStatus)
	}
}
