package offlinemaps_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/offlinemaps"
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

const (
	validPackID  = "mappack-0123456789abcdef0123456789abcdef"
	validPackID2 = "mappack-fedcba9876543210fedcba9876543210"
	validURL     = "https://tiles.example.com/v1/{z}/{x}/{y}.png"
)

func sampleBounds() offlinemaps.Bounds {
	return offlinemaps.Bounds{South: 37.75, West: -122.45, North: 37.80, East: -122.40}
}

func sampleDownload() offlinemaps.Request {
	b := sampleBounds()
	return offlinemaps.Request{
		Operation: offlinemaps.Download, Name: "San Francisco Downtown", TileTemplate: validURL,
		Attribution: "© OpenStreetMap contributors", Bounds: &b, MinZoom: 10, MaxZoom: 12, MaxBytes: 4 << 20,
	}
}

func samplePack(t *testing.T, id string, req offlinemaps.Request, bytesStored int64) offlinemaps.Pack {
	t.Helper()
	count, err := offlinemaps.TileCount(*req.Bounds, req.MinZoom, req.MaxZoom)
	mustErrf(t, err, "TileCount")
	return offlinemaps.Pack{
		ID: id, Name: req.Name, Attribution: req.Attribution, Bounds: *req.Bounds,
		MinZoom: req.MinZoom, MaxZoom: req.MaxZoom, TileCount: count, BytesStored: bytesStored,
		Complete: true, CreatedAtMillis: 1_700_000_000_000,
	}
}

func TestLibraryContract(t *testing.T) {
	def := offlinemaps.Definition()
	extensiontest.Check(t, def)
	if problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(problems) > 0 {
		t.Fatalf("extensionlint.Static errors: %v", problems)
	}
	if def.Manifest.Name != offlinemaps.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.API != 2 ||
		def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrOfflineMaps" {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
}

func TestTileCount(t *testing.T) {
	world := offlinemaps.Bounds{South: -offlinemaps.MaxLatitude, West: -180, North: offlinemaps.MaxLatitude, East: 180}
	for _, tc := range []struct {
		name             string
		bounds           offlinemaps.Bounds
		minZ, maxZ, want int
		wantErr          bool
	}{
		{"world-z0", world, 0, 0, 1, false},
		{"world-z0-to-z2", world, 0, 2, 1 + 4 + 16, false},
		{"world-z0-to-z4", world, 0, 4, 1 + 4 + 16 + 64 + 256, false},
		{"world-z5-exceeds-512", world, 5, 5, 0, true},
		{"world-z0-to-z18-exceeds-512", world, 0, 18, 0, true},
		{"single-point-z18", offlinemaps.Bounds{South: 37.7793, West: -122.4193, North: 37.7793, East: -122.4193}, 18, 18, 1, false},
		{"single-point-z0-to-z18", offlinemaps.Bounds{}, 0, 18, 19, false},
		{"sf-z10-to-z12", sampleBounds(), 10, 12, 6, false},
		{"exact-512-limit", offlinemaps.Bounds{South: 0.001, West: -180, North: 85.0511, East: 180}, 5, 5, 512, false},
		{"544-exceeds-512", offlinemaps.Bounds{South: 0, West: -180, North: 85.0511, East: 180}, 5, 5, 0, true},
		{"negative-min-zoom", world, -1, 0, 0, true},
		{"inverted-zoom", world, 3, 2, 0, true},
		{"zoom-above-max", world, 18, 19, 0, true},
		{"nan-south", offlinemaps.Bounds{South: math.NaN(), North: 1, East: 1}, 0, 0, 0, true},
		{"inf-east", offlinemaps.Bounds{North: 1, East: math.Inf(1)}, 0, 0, 0, true},
		{"neg-inf-west", offlinemaps.Bounds{West: math.Inf(-1), North: 1, East: 1}, 0, 0, 0, true},
		{"inverted-lat", offlinemaps.Bounds{South: 10, North: 5, East: 1}, 0, 0, 0, true},
		{"inverted-lon", offlinemaps.Bounds{West: 10, North: 1, East: 5}, 0, 0, 0, true},
		{"lat-above-mercator", offlinemaps.Bounds{North: 85.0512, East: 1}, 0, 0, 0, true},
		{"lat-below-mercator", offlinemaps.Bounds{South: -85.0512, East: 1}, 0, 0, 0, true},
		{"lon-below-180", offlinemaps.Bounds{West: -180.1, North: 1, East: 1}, 0, 0, 0, true},
		{"lon-above-180", offlinemaps.Bounds{North: 1, East: 180.1}, 0, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := offlinemaps.TileCount(tc.bounds, tc.minZ, tc.maxZ)
			if tc.wantErr {
				mustErrIf(t, err == nil, "TileCount = %d, want error", got)
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("TileCount = (%d, %v), want %d", got, err, tc.want)
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	registry, err := extension.New(offlinemaps.Definition())
	mustErr(t, err)
	alt := sampleDownload()
	alt.TileTemplate, alt.MinZoom, alt.MaxZoom, alt.AllowMetered = "https://tiles.example.com/tiles/{z}/{x}/{y}@2x.webp?api_key=pub123", 0, 0, true
	for i, req := range []offlinemaps.Request{
		sampleDownload(), alt, {Operation: offlinemaps.List},
		{Operation: offlinemaps.Status, PackID: validPackID}, {Operation: offlinemaps.Delete, PackID: validPackID}, {Operation: offlinemaps.Clear},
	} {
		op, err := offlinemaps.Service(req)
		if err != nil || registry.ValidateService(*op) != nil {
			t.Fatalf("valid request %d (%s) failed: %v", i, req.Operation, err)
		}
	}
	for _, tc := range []struct{ name, url string }{
		{"empty", ""}, {"http-scheme", "http://tiles.example.com/{z}/{x}/{y}.png"},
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
	} {
		t.Run("template/"+tc.name, func(t *testing.T) {
			req := sampleDownload()
			req.TileTemplate = tc.url
			if _, err := offlinemaps.Service(req); err == nil {
				t.Fatalf("accepted invalid tileTemplate %q", tc.url)
			}
		})
	}

	for name, mutate := range map[string]func(*offlinemaps.Request){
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
			r.Bounds, r.MinZoom, r.MaxZoom = &b, 5, 6
		},
		"zero-max-bytes":      func(r *offlinemaps.Request) { r.MaxBytes = 0 },
		"oversized-max-bytes": func(r *offlinemaps.Request) { r.MaxBytes = offlinemaps.MaxPackBytes + 1 },
		"forbidden-pack-id":   func(r *offlinemaps.Request) { r.PackID = validPackID },
	} {
		t.Run("download/"+name, func(t *testing.T) {
			req := sampleDownload()
			mutate(&req)
			if _, err := offlinemaps.Service(req); err == nil {
				t.Fatalf("accepted invalid download request (%s)", name)
			}
		})
	}

	for _, tc := range []struct{ name, payload string }{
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
	} {
		t.Run("wire/"+tc.name, func(t *testing.T) {
			if err := registry.ValidateService(extension.ServiceOperation{Name: offlinemaps.Name, Payload: tc.payload}); err == nil {
				t.Fatalf("ValidateService accepted invalid payload: %s", tc.payload)
			}
		})
	}
}

func TestResultDecodingAndAccept(t *testing.T) {
	registry, err := extension.New(offlinemaps.Definition())
	mustErr(t, err)
	dlReq := sampleDownload()
	dlOp, err := offlinemaps.Service(dlReq)
	mustErr(t, err)
	pack1, pack2 := samplePack(t, validPackID, dlReq, 4096), samplePack(t, validPackID2, dlReq, 8192)
	mustJSON := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		mustErr(t, err)
		return string(b)
	}
	for _, tc := range []struct {
		name string
		req  offlinemaps.Request
		raw  string
	}{
		{"download", dlReq, mustJSON(map[string]any{"operation": "download", "pack": pack1})},
		{"list-nonempty", offlinemaps.Request{Operation: offlinemaps.List}, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1, pack2}, "totalBytesStored": int64(4096 + 8192)})},
		{"list-empty", offlinemaps.Request{Operation: offlinemaps.List}, `{"operation":"list","packs":[],"totalBytesStored":0}`},
		{"status-found", offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID}, mustJSON(map[string]any{"operation": "status", "packId": validPackID, "found": true, "pack": pack1})},
		{"status-missing", offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID}, `{"operation":"status","packId":"` + validPackID + `","found":false}`},
		{"delete-true", offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID}, `{"operation":"delete","packId":"` + validPackID + `","deleted":true}`},
		{"delete-false", offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID}, `{"operation":"delete","packId":"` + validPackID + `","deleted":false}`},
		{"clear", offlinemaps.Request{Operation: offlinemaps.Clear}, `{"operation":"clear","deletedCount":2,"sweptTempCount":1}`},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			op, err := offlinemaps.Service(tc.req)
			mustErr(t, err)
			if err := registry.AcceptService(*op, tc.raw); err != nil {
				t.Fatalf("AcceptService rejected valid %s: %v", tc.name, err)
			}
			res, err := offlinemaps.DecodeResult(tc.raw)
			if err != nil || tc.req.Accept(res) != nil {
				t.Fatalf("DecodeResult/Accept(%s): %v", tc.name, err)
			}
		})
	}
	modPack := func(fn func(*offlinemaps.Pack)) offlinemaps.Pack { p := pack1; fn(&p); return p }
	packFor := func(fn func(*offlinemaps.Request)) offlinemaps.Pack {
		r := dlReq
		fn(&r)
		return samplePack(t, validPackID, r, 4096)
	}
	overBudgetPack := modPack(func(p *offlinemaps.Pack) { p.BytesStored = dlReq.MaxBytes + 1 })
	incompletePack := modPack(func(p *offlinemaps.Pack) { p.Complete = false })
	wrongTileCountPack := modPack(func(p *offlinemaps.Pack) { p.TileCount++ })
	wrongNamePack := modPack(func(p *offlinemaps.Pack) { p.Name = "Other Region" })
	traversalPack := modPack(func(p *offlinemaps.Pack) { p.ID = "../../shared_prefs" })
	wrongRegionPack := packFor(func(r *offlinemaps.Request) {
		b := offlinemaps.Bounds{South: -offlinemaps.MaxLatitude, West: -180, North: offlinemaps.MaxLatitude, East: 180}
		r.Bounds, r.MinZoom, r.MaxZoom = &b, 0, 1
	})
	wrongBoundsOnlyPack := packFor(func(r *offlinemaps.Request) {
		b := offlinemaps.Bounds{South: 35.0, West: -120.0, North: 35.05, East: -119.95}
		r.Bounds = &b
	})
	wrongMinZoomPack := packFor(func(r *offlinemaps.Request) { r.MinZoom = 11 })
	wrongMaxZoomPack := packFor(func(r *offlinemaps.Request) { r.MaxZoom = 11 })
	mustErrIf(t, traversalPack.Validate() == nil, "Pack.Validate accepted traversal ID")
	for _, p := range []offlinemaps.Pack{wrongRegionPack, wrongBoundsOnlyPack, wrongMinZoomPack, wrongMaxZoomPack} {
		mustErrIf(t, dlReq.Accept(offlinemaps.Result{Operation: offlinemaps.Download, Pack: &p}) == nil, "Request.Accept accepted mismatched pack %+v", p)
	}
	ninePacks := make([]offlinemaps.Pack, offlinemaps.MaxPacks+1)
	for i := range ninePacks {
		ninePacks[i] = samplePack(t, fmt.Sprintf("mappack-%032x", i+1), dlReq, 1024)
	}
	listOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.List})
	statusOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Status, PackID: validPackID})
	deleteOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Delete, PackID: validPackID})
	clearOp, _ := offlinemaps.Service(offlinemaps.Request{Operation: offlinemaps.Clear})
	for _, tc := range []struct {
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
		{"list-too-many-packs", *listOp, mustJSON(map[string]any{"operation": "list", "packs": ninePacks, "totalBytesStored": int64(len(ninePacks) * 1024)})},
		{"list-duplicate-id", *listOp, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1, pack1}, "totalBytesStored": int64(8192)})},
		{"list-wrong-total", *listOp, mustJSON(map[string]any{"operation": "list", "packs": []offlinemaps.Pack{pack1}, "totalBytesStored": int64(9999)})},
		{"status-wrong-pack-id", *statusOp, `{"operation":"status","packId":"` + validPackID2 + `","found":false}`},
		{"status-found-without-pack", *statusOp, `{"operation":"status","packId":"` + validPackID + `","found":true}`},
		{"status-missing-with-pack", *statusOp, mustJSON(map[string]any{"operation": "status", "packId": validPackID, "found": false, "pack": pack1})},
		{"delete-wrong-pack-id", *deleteOp, `{"operation":"delete","packId":"` + validPackID2 + `","deleted":true}`},
		{"clear-excessive-deleted", *clearOp, `{"operation":"clear","deletedCount":9,"sweptTempCount":0}`},
		{"clear-negative-swept", *clearOp, `{"operation":"clear","deletedCount":0,"sweptTempCount":-1}`},
		{"trailing-json", *clearOp, `{"operation":"clear","deletedCount":0,"sweptTempCount":0}extra`},
	} {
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
	mustErr(t, err)
	var lastStatus nativeui.EffectStatus
	var lastPackID string
	var lastCleared int
	handleReq := func(req offlinemaps.Request) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			op, err := offlinemaps.Service(req)
			if err != nil {
				return nativeui.Result{}, err
			}
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "offline", Extension: op}}, nil
		}
	}
	app, err := nativeui.NewWithExtensions("/maps", []extension.Definition{offlinemaps.Definition()}, nativeui.Route{
		Path: "/maps",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Offline Maps", Text: "Manage downloaded map regions.", Actions: []nativeui.Action{{ID: "download", Label: "Download pack"}, {ID: "clear", Label: "Clear packs"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"download": handleReq(dlReq), "clear": handleReq(offlinemaps.Request{Operation: offlinemaps.Clear})},
		Services: map[string]nativeui.ServiceRespond{"offline": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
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
		}},
	})
	mustErrf(t, err, "NewWithExtensions")
	session := nativeuitest.Open(t, app, "/maps", "android", offlinemaps.Name)
	issued := session.Action("download", nil)
	mustErrIf(t, issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil,
		"expected offline maps service request, got %+v", issued)
	if done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: string(dlResultBytes)}); done.Error != nil || lastStatus != nativeui.EffectCompleted || lastPackID != validPackID {
		t.Fatalf("download failed: reply=%+v status=%q packID=%q", done, lastStatus, lastPackID)
	}
	issuedClear := session.Action("clear", nil)
	if r := session.ServiceResult(issuedClear, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"clear","deletedCount":1,"sweptTempCount":0,"dir":"/data/private"}`}); r.Error == nil || r.Error.Code != "validation" {
		t.Fatalf("expected validation error for forged result, got %+v", r)
	}
	if r := session.ServiceResult(issuedClear, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"clear","deletedCount":1,"sweptTempCount":2}`}); r.Error != nil || lastCleared != 1 {
		t.Fatalf("clear settlement failed: reply=%+v deletedCount=%d", r, lastCleared)
	}
	if r := session.ServiceResult(session.Action("download", nil), nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: "Offline map download requires an unmetered network."}); r.Error != nil || lastStatus != nativeui.EffectDenied {
		t.Fatalf("denied settlement failed: reply=%+v status=%q", r, lastStatus)
	}
}

func TestAndroidOfflineMapsPolicyJVM(t *testing.T) {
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
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes, "OfflineMapsPolicy.java", filepath.Join("testdata", "OfflineMapsPolicyTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile OfflineMapsPolicy.java and JVM fixture: %v\n%s", err, output)
	}
	vectors := []struct {
		bounds offlinemaps.Bounds
		minZ   int
		maxZ   int
	}{
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 0},
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 3},
		{offlinemaps.Bounds{South: 37.75, West: -122.45, North: 37.80, East: -122.40}, 10, 12},
		{offlinemaps.Bounds{South: 37.7793, West: -122.4193, North: 37.7793, East: -122.4193}, 0, 18},
		{offlinemaps.Bounds{South: -33.90, West: 151.15, North: -33.80, East: 151.25}, 9, 13},
		{offlinemaps.Bounds{South: 0.001, West: -180, North: 85.0511, East: 180}, 5, 5},
	}
	args := []string{"-cp", classes, "dev.gofastr.nativeui.OfflineMapsPolicyTest", t.TempDir()}
	for _, v := range vectors {
		count, err := offlinemaps.TileCount(v.bounds, v.minZ, v.maxZ)
		if err != nil {
			t.Fatalf("Go TileCount(%+v, %d, %d): %v", v.bounds, v.minZ, v.maxZ, err)
		}
		args = append(args, fmt.Sprintf("%.6f,%.6f,%.6f,%.6f,%d,%d,%d", v.bounds.South, v.bounds.West, v.bounds.North, v.bounds.East, v.minZ, v.maxZ, count))
	}
	output, err := exec.Command(java, args...).CombinedOutput()
	mustErrIf(t, err != nil, "run OfflineMapsPolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrOfflineMapsAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	dir := t.TempDir()
	stubsDir := filepath.Join(dir, "stubs")
	stubFiles := map[string]string{
		"android/os/Bundle.java": `package android.os;
public class Bundle {}
`,
		"android/system/ErrnoException.java": `package android.system;
public class ErrnoException extends Exception {}
`,
		"android/system/StructStat.java": `package android.system;
public class StructStat {
    public final int st_mode;
    StructStat(int mode) { st_mode = mode; }
}
`,
		"android/system/OsConstants.java": `package android.system;
public final class OsConstants {
    public static final int S_IFDIR = 0040000;
    public static boolean S_ISDIR(int mode) { return mode == S_IFDIR; }
}
`,
		"android/system/Os.java": `package android.system;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Path;
import java.nio.file.attribute.BasicFileAttributes;
public final class Os {
    public static StructStat lstat(String path) throws ErrnoException {
        try {
            BasicFileAttributes attributes = Files.readAttributes(
                    Path.of(path), BasicFileAttributes.class, LinkOption.NOFOLLOW_LINKS);
            return new StructStat(attributes.isDirectory() ? OsConstants.S_IFDIR : 0);
        } catch (IOException error) {
            throw new ErrnoException();
        }
    }
}
`,
		"android/content/Context.java": `package android.content;
import java.io.File;
public class Context {
    public static final String CONNECTIVITY_SERVICE = "connectivity";
    private final File filesDir;
    private final Object connectivity;
    public Context(File filesDir, Object connectivity) {
        this.filesDir = filesDir;
        this.connectivity = connectivity;
    }
    public Context getApplicationContext() { return this; }
    public File getFilesDir() { return filesDir; }
    public Object getSystemService(String name) {
        return CONNECTIVITY_SERVICE.equals(name) ? connectivity : null;
    }
}
`,
		"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity activity, Bundle savedInstanceState);
        void onActivityStarted(Activity activity);
        void onActivityResumed(Activity activity);
        void onActivityPaused(Activity activity);
        void onActivityStopped(Activity activity);
        void onActivitySaveInstanceState(Activity activity, Bundle outState);
        void onActivityDestroyed(Activity activity);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new CopyOnWriteArrayList<>();
    public int unregisterCount = 0;
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        callbacks.add(cb);
    }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) {
        if (callbacks.remove(cb)) {
            unregisterCount++;
        }
    }
    public void dispatchResumed(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityResumed(a);
    }
    public void dispatchPaused(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityPaused(a);
    }
    public void dispatchStopped(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityStopped(a);
    }
    public void dispatchDestroyed(Activity a) {
        for (ActivityLifecycleCallbacks cb : callbacks) cb.onActivityDestroyed(a);
    }
}
`,
		"android/app/Activity.java": `package android.app;
import android.content.Context;
import java.io.File;
public class Activity extends Context {
    private final Application application;
    public boolean finishing;
    public boolean destroyed;
    public boolean windowFocus;
    public Activity(Application application, File filesDir, Object connectivity) {
        super(filesDir, connectivity);
        this.application = application;
    }
    public Application getApplication() { return application; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
    public boolean hasWindowFocus() { return windowFocus; }
}
`,
		"android/net/Network.java": `package android.net;
public class Network {}
`,
		"android/net/NetworkCapabilities.java": `package android.net;
import java.util.HashSet;
import java.util.Set;
public class NetworkCapabilities {
    public static final int NET_CAPABILITY_INTERNET = 12;
    public static final int NET_CAPABILITY_NOT_METERED = 11;
    private final Set<Integer> caps = new HashSet<>();
    public void setCapability(int cap, boolean present) {
        if (present) caps.add(cap); else caps.remove(cap);
    }
    public boolean hasCapability(int cap) { return caps.contains(cap); }
}
`,
		"android/net/ConnectivityManager.java": `package android.net;
public class ConnectivityManager {
    public Network activeNetwork;
    public NetworkCapabilities capabilities;
    public boolean metered;
    public ConnectivityManager(Network activeNetwork, NetworkCapabilities capabilities, boolean metered) {
        this.activeNetwork = activeNetwork;
        this.capabilities = capabilities;
        this.metered = metered;
    }
    public Network getActiveNetwork() { return activeNetwork; }
    public NetworkCapabilities getNetworkCapabilities(Network network) {
        return network == activeNetwork ? capabilities : null;
    }
    public boolean isActiveNetworkMetered() { return metered; }
}
`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}
`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
}
`,
		"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String name, Object value) throws JSONException {
        if (name == null) throw new JSONException("null key");
        map.put(name, value);
        return this;
    }
    public JSONObject put(String name, boolean value) throws JSONException { return put(name, Boolean.valueOf(value)); }
    public JSONObject put(String name, int value) throws JSONException { return put(name, Integer.valueOf(value)); }
    public JSONObject put(String name, long value) throws JSONException { return put(name, Long.valueOf(value)); }
    public JSONObject put(String name, double value) throws JSONException { return put(name, Double.valueOf(value)); }
    public boolean has(String name) { return map.containsKey(name); }
    public Object remove(String name) { return map.remove(name); }
    public String optString(String name, String fallback) {
        Object v = map.get(name);
        return v == null ? fallback : String.valueOf(v);
    }
    public boolean optBoolean(String name, boolean fallback) {
        Object v = map.get(name);
        return v instanceof Boolean ? (Boolean) v : fallback;
    }
    public JSONObject optJSONObject(String name) {
        Object v = map.get(name);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public double getDouble(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).doubleValue();
        throw new JSONException("Value " + v + " at " + name + " cannot be converted to double");
    }
    public int getInt(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).intValue();
        throw new JSONException("Not an int: " + name);
    }
    public long getLong(String name) throws JSONException {
        Object v = map.get(name);
        if (v instanceof Number) return ((Number) v).longValue();
        throw new JSONException("Not a long: " + name);
    }
}
`,
		"dev/gofastr/nativeui/ExtensionHost.java": `package dev.gofastr.nativeui;
import android.app.Activity;
public interface ExtensionHost {
    Activity activity();
    void execute(Runnable work);
    void post(Runnable work);
}
`,
		"dev/gofastr/nativeui/Extensions.java": `package dev.gofastr.nativeui;
import java.util.List;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;
public final class Extensions {
    public interface ServiceFactory {
        Map<String, String> capabilities(ExtensionHost host);
        Map<String, List<String>> supportedOperations(ExtensionHost host);
        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, result);
        }
        default void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner,
                             Consumer<JSONObject> result) throws Exception {
            perform(host, request, admittedAction, result);
        }
    }
}
`,
	}
	sources := make([]string, 0, len(stubFiles)+3)
	for rel, content := range stubFiles {
		full := filepath.Join(stubsDir, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
		mustErr(t, os.WriteFile(full, []byte(content), 0o600))
		sources = append(sources, full)
	}
	sources = append(sources, "OfflineMapsPolicy.java", "GofastrOfflineMaps.java", filepath.Join("testdata", "GofastrOfflineMapsAdapterTest.java"))
	classes := filepath.Join(dir, "classes")
	mustErr(t, os.MkdirAll(classes, 0o755))
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrOfflineMaps.java and JVM adapter fixture: %v\n%s", err, output)
	}
	t.Run("adapter", func(t *testing.T) {
		t.Parallel()
		output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.GofastrOfflineMapsAdapterTest", filepath.Join(dir, "work"))...).CombinedOutput()
		mustErrIf(t, err != nil, "run GofastrOfflineMapsAdapterTest: %v\n%s", err, output)
		t.Logf("%s", strings.TrimSpace(string(output)))
	})
	t.Run("clear symlinks", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		packs := filepath.Join(base, "gofastr-offlinemaps")
		outside := filepath.Join(base, "outside")
		for _, dir := range []string{packs, outside} {
			mustErr(t, os.Mkdir(dir, 0o755))
		}
		tile := filepath.Join(outside, "tile.png")
		mustErr(t, os.WriteFile(tile, []byte("keep"), 0o600))
		links := []struct{ path, target string }{
			{filepath.Join(packs, "live.tmp"), outside},
			{filepath.Join(packs, "dangling.tmp"), filepath.Join(base, "missing")},
		}
		for _, link := range links {
			if err := os.Symlink(link.target, link.path); err != nil {
				t.Skipf("cannot create test symlink: %v", err)
			}
		}
		output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.GofastrOfflineMapsAdapterTest", "--clear-symlinks", base)...).CombinedOutput()
		mustErrLogIf(t, err != nil, "clear symlinks: %v\n%s", err, output)
		for _, link := range links {
			if _, err := os.Lstat(link.path); !os.IsNotExist(err) {
				t.Errorf("clear left %s: Lstat error = %v", filepath.Base(link.path), err)
			}
		}
		if got, err := os.ReadFile(tile); err != nil || string(got) != "keep" {
			t.Errorf("clear modified the live link target: tile = %q, error = %v", got, err)
		}
	})
}

func TestAndroidOfflineMapsCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 24)
	pre.CompileExtras(t.Context(), t, nil, "OfflineMapsPolicy.java", "GofastrOfflineMaps.java")
	t.Logf("compiled against android-%d", pre.API)
}
