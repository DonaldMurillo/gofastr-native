package ios

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	extphotos "github.com/DonaldMurillo/gofastr-native/extension/photos"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

func TestMediaPickSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrMediaPicker.swift": {
			"configuration.selection = .ordered", "configuration.selectionLimit = request.maxItems",
			"configuration.preferredAssetRepresentationMode = .current", "O_RDONLY | O_NOFOLLOW | O_NONBLOCK",
			"info.st_mode & S_IFMT == S_IFREG", "precondition(!Thread.isMainThread)",
			"guard let url, !Thread.isMainThread else", "loadFileRepresentation",
			"static func contractSupportsMediaPick(", "sniffISOFTYP", "isWebMHeader", "parseWebPDimensions",
			"isHEIFPhotoHeader", "normalizePhoto", "CGImageSourceCreateThumbnailAtIndex",
			"kCGImageSourceCreateThumbnailWithTransform: true", "stream.importValidatedDescriptorWithPrefix",
			"stream.importValidatedMemoryData", "stream.finishMultiImport()",
		},
		"GofastrNative.swift": {
			`"photos/v1": backend.fileStreams != nil ? "available" : "unavailable"`,
			`if backend.fileStreams != nil { operations["photos/v1"] = ["pick-media"] }`,
			"var supportsMediaPick: Bool { mediaPickEnabled && backend.fileStreams != nil }",
			"MobileMediaPickerPolicy.contractSupportsMediaPick(",
			"if files.isMediaPick && !host.supportsMediaPick", "mediaPickSupported: host.supportsMediaPick",
		},
		"GofastrForeground.swift": {
			"protocol MobileStreamForegroundTask: MobileForegroundTask", "if let mediaPick = model.mediaPick", "MobileMediaPickTask(",
		},
		"GofastrComponents.swift": {`nativeui: media pick requires streamed files`, `removeOperations(["pick-media"], for: "photos/v1")`},
	}, "%s lost a media-picker contract")
	forbidTokens(t, readSource(t, Sources, "GofastrMediaPicker.swift"), "GofastrMediaPicker.swift must not use forbidden API",
		"PHPhotoLibrary", "loadObject(", "Data(contentsOf:", "UIImageWriteToSavedPhotosAlbum")
}

//gofastr:no-ci
func TestMediaPickUIKitSimulatorZeroWarnings(t *testing.T) {
	checkStrictFoundation(t, "macosx", "iOS media-picker Foundation sources failed macOS -warnings-as-errors typecheck",
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrMediaPicker.swift")
	checkSimZeroWarnings(t, "UIKit renderer with media picker failed simulator typecheck", nil,
		"GofastrMediaPicker.swift", "GofastrFiles.swift", "GofastrFileStreams.swift",
		"GofastrFileController.swift", "GofastrForeground.swift", "GofastrNative.swift", "GofastrComponents.swift")
}

//gofastr:no-ci
func TestMediaPickSwiftPolicyAndNegotiation(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	outDir := filepath.Join(dir, "artifacts")
	must(t, os.MkdirAll(outDir, 0o700))
	compileRunChecks(t, dir, "media-picker-policy-checks",
		"import Foundation\nimport CoreGraphics\nimport ImageIO\nimport UniformTypeIdentifiers\n"+draftDTOs(t)+mediaPickerPolicyChecks,
		"media picker policy checks do not compile", "media picker policy or negotiation regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{outDir})
	normJPEG := mustVal(os.ReadFile(filepath.Join(outDir, "normalized.jpg")))(t)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(normJPEG))
	if err != nil || cfg.Width != 48 || cfg.Height != 64 {
		t.Fatalf("normalized JPEG dimensions = %dx%d err=%v, want 48x64 (rotated and capped)", cfg.Width, cfg.Height, err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(normJPEG)); err != nil {
		t.Fatalf("normalized JPEG failed full Go decode: %v", err)
	}
}

//gofastr:no-ci
func TestMediaPickUIKitCatalystEndToEnd(t *testing.T) {
	ctx := t.Context()
	scratchRoot := t.TempDir()
	var mu sync.Mutex
	var receivedBatches [][]photos.MediaItem
	var receivedBytes [][][]byte
	var activeTransferIDs, rawWireMessages []string
	var writeChunks int

	mixedReq := &photos.MediaPickRequest{Title: "Choose photos and videos", Kinds: []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo}, MaxItems: 5, MaxItemBytes: 256 << 10, MaxTotalBytes: 512 << 10, MaxImageDimension: 128}
	noDimCapReq := &photos.MediaPickRequest{Title: "Photos without dim cap", Kinds: []photos.MediaKind{photos.MediaPhoto}, MaxItems: 2, MaxItemBytes: 256 << 10, MaxTotalBytes: 512 << 10}
	tightTotalReq := &photos.MediaPickRequest{Title: "Tight total budget", Kinds: []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo}, MaxItems: 4, MaxItemBytes: 80 << 10, MaxTotalBytes: 90 << 10}
	videoOnlyReq := &photos.MediaPickRequest{Title: "Videos only", Kinds: []photos.MediaKind{photos.MediaVideo}, MaxItems: 2, MaxItemBytes: 256 << 10, MaxTotalBytes: 512 << 10}
	unexpected := func(msg string) nativeui.FileRespond {
		return func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			t.Error(msg)
			return nativeui.Result{}, nil
		}
	}
	rt := newTestRuntime(t, "/media", nativeui.Route{
		Path: "/media",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Media", Text: "Pick photos and videos", Actions: []nativeui.Action{
				{ID: "pick-mixed", Label: "Pick mixed"}, {ID: "pick-nodim", Label: "Pick no dim cap"},
				{ID: "pick-tight", Label: "Pick tight"}, {ID: "pick-video", Label: "Pick video"},
			}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick-mixed": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "mixed", MediaPick: mixedReq}}, nil
			},
			"pick-nodim": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "nodim", MediaPick: noDimCapReq}}, nil
			},
			"pick-tight": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "tight", MediaPick: tightTotalReq}}, nil
			},
			"pick-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "video", MediaPick: videoOnlyReq}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"mixed": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				if res.Media == nil {
					t.Error("mixed continuation missing Media")
					return nativeui.Result{}, nil
				}
				var blobs [][]byte
				var items []photos.MediaItem
				for _, item := range res.Media.Items {
					rc, err := item.Handle.Open()
					if err != nil {
						t.Errorf("open settled handle %s: %v", item.Name, err)
						continue
					}
					data, err := io.ReadAll(rc)
					rc.Close()
					if err != nil {
						t.Errorf("read settled handle %s: %v", item.Name, err)
						continue
					}
					item.Handle.Close()
					blobs, items = append(blobs, data), append(items, item)
				}
				mu.Lock()
				receivedBatches, receivedBytes = append(receivedBatches, items), append(receivedBytes, blobs)
				mu.Unlock()
				return nativeui.Result{Announcement: "Imported mixed batch"}, nil
			},
			"nodim": unexpected("nodim continuation should not run on invalid photo"),
			"tight": unexpected("tight continuation should not run on over-budget batch"),
			"video": unexpected("video continuation should not run on rejected container"),
		},
	}, nativeui.Route{
		Path: "/protected",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Protected", Text: "Protected media", Protection: &nativeui.ScreenProtection{LockRoute: "/media"}, Actions: []nativeui.Action{{ID: "pick-video", Label: "Pick video"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "video", MediaPick: videoOnlyReq}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{"video": unexpected("protected continuation should not run after privacy lock")},
	})

	mp4Fixture := make([]byte, 40<<10)
	binary.BigEndian.PutUint32(mp4Fixture[0:4], 24)
	copy(mp4Fixture[4:8], "ftyp")
	copy(mp4Fixture[8:12], "isom")
	copy(mp4Fixture[16:20], "isom")
	copy(mp4Fixture[20:24], "mp42")
	for i := 24; i < len(mp4Fixture); i++ {
		mp4Fixture[i] = byte(i % 251)
	}
	fixtureDir := t.TempDir()
	mp4Path := filepath.Join(fixtureDir, "clip.mp4")
	writeFile(t, mp4Path, mp4Fixture)

	handler := func(line string) (string, error) {
		if resp, ok, err := handleIOSFileBindStream(line, scratchRoot, "{}",
			func(id string) { mu.Lock(); activeTransferIDs = append(activeTransferIDs, id); mu.Unlock() },
			func() { mu.Lock(); writeChunks++; mu.Unlock() }); ok {
			return resp, err
		}
		raw, legacy := strings.CutPrefix(line, "LEGACY:")
		if !legacy {
			raw = line
		}
		mu.Lock()
		rawWireMessages = append(rawWireMessages, raw)
		mu.Unlock()
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
			return "", err
		}
		if legacy && cmd.Kind == "hello" && cmd.Hello != nil && slices.Contains(cmd.Hello.Operations[nativeui.CapabilityPhotos], photos.PickMedia) {
			out, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation "pick-media" for capability "photos/v1"`}})
			return string(out), nil
		}
		out, err := json.Marshal(rt.Handle(ctx, cmd))
		return string(out), err
	}

	runUIKitCatalystCommandChecks(t, mediaPickerCatalystHarness, handler, mp4Path, scratchRoot)
	mu.Lock()
	defer mu.Unlock()
	if len(receivedBatches) != 1 {
		t.Fatalf("expected 1 settled mixed batch, got %d", len(receivedBatches))
	}
	batch := receivedBatches[0]
	if len(batch) != 5 {
		t.Fatalf("expected 5 ordered media items, got %d: %+v", len(batch), batch)
	}
	if batch[0].Kind != photos.MediaPhoto || batch[0].Name != "vacation.jpg" || batch[0].MediaType != "image/jpeg" || batch[0].Width > 128 || batch[0].Height > 128 {
		t.Fatalf("item 0 mismatch: %+v", batch[0])
	}
	if batch[1].Kind != photos.MediaPhoto || batch[1].Name != "IMG_1001.jpg" || batch[1].MediaType != "image/jpeg" || batch[1].Width < 1 || batch[1].Height < 1 {
		t.Fatalf("item 1 (HEIC->JPEG) mismatch: %+v", batch[1])
	}
	if batch[2].Kind != photos.MediaVideo || batch[2].Name != "clip.mp4" || batch[2].MediaType != "video/mp4" || batch[2].Size != int64(len(mp4Fixture)) || batch[2].Width != 1920 || batch[2].Height != 1080 || batch[2].DurationMillis != 4200 || !bytes.Equal(receivedBytes[0][2], mp4Fixture) {
		t.Fatalf("item 2 (MP4) mismatch: %+v", batch[2])
	}
	if batch[3].Kind != photos.MediaVideo || batch[3].Name != "reel.mov" || batch[3].MediaType != "video/quicktime" || batch[3].DurationMillis != 1500 {
		t.Fatalf("item 3 (QuickTime) mismatch: %+v", batch[3])
	}
	if batch[4].Kind != photos.MediaVideo || batch[4].Name != "sample.webm" || batch[4].MediaType != "video/webm" {
		t.Fatalf("item 4 (WebM) mismatch: %+v", batch[4])
	}
	if writeChunks < 5 {
		t.Fatalf("expected multi-chunk writes, got %d", writeChunks)
	}
	for _, id := range activeTransferIDs {
		if iosfilebind.Check(id) == nil {
			t.Fatalf("leaked active filebridge transfer %q", id)
		}
	}
	if entries := mustVal(os.ReadDir(scratchRoot))(t); len(entries) != 0 {
		t.Fatalf("leftover scratch files after settlement/cancellation: %d", len(entries))
	}
	for _, msg := range rawWireMessages {
		if strings.Contains(msg, `"file-result"`) && (strings.Contains(msg, fixtureDir) || strings.Contains(msg, scratchRoot) || strings.Contains(msg, "file://") || strings.Contains(msg, "/var/") || strings.Contains(msg, "/tmp/")) {
			t.Fatalf("OS path leaked onto wire in file-result: %s", msg)
		}
	}
	for idx := 0; idx <= 1; idx++ {
		img := mustVal(jpeg.Decode(bytes.NewReader(receivedBytes[0][idx])))(t)
		if img.Bounds().Dx() != batch[idx].Width || img.Bounds().Dy() != batch[idx].Height {
			t.Fatalf("settled photo %d bounds %v != reported %dx%d", idx, img.Bounds(), batch[idx].Width, batch[idx].Height)
		}
		if bytes.Contains(receivedBytes[0][idx], []byte("SecretCamera")) || bytes.Contains(receivedBytes[0][idx], []byte("PrivateGPSComment")) {
			t.Fatalf("settled photo %d leaked stripped metadata", idx)
		}
	}
	_ = image.Pt(1, 1)
}

//gofastr:no-ci
func TestAudioRouteSelectSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := writeJSON(t, dir, "requests.json", map[string]any{
		"explicit": nativeui.ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}},
		"default":  nativeui.ServiceRequest{ID: "route-default", AudioRoute: &audio.RouteSelectionRequest{}},
	})
	resultWithRoutePath, resultNoRoutePath := filepath.Join(dir, "result-with-route.json"), filepath.Join(dir, "result-no-route.json")
	runFoundationChecks(t, "audio-route-select-checks", "", audioRouteSelectChecks,
		"audio route selection checks do not compile", "audio route selection validation, hello downgrade, or settlement regression",
		nil, fixturePath, resultWithRoutePath, resultNoRoutePath)
	for _, tc := range []struct {
		name, path string
		wantRoute  bool
	}{{"with-route", resultWithRoutePath, true}, {"without-route", resultNoRoutePath, false}} {
		t.Run(tc.name, func(t *testing.T) {
			encoded := mustVal(os.ReadFile(tc.path))(t)
			var result nativeui.ServiceResult
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatalf("Swift result did not decode into nativeui.ServiceResult: %v (%s)", err, encoded)
			}
			if result.Status != nativeui.EffectCompleted || result.AudioRoute == nil || !result.AudioRoute.HandedOff {
				t.Fatalf("Swift audioRoute result = %+v, want completed with HandedOff=true", result)
			}
			if err := (audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}).Accept(*result.AudioRoute); err != nil {
				t.Fatalf("Go audio.RouteSelectionRequest.Accept rejected Swift result: %v (%s)", err, encoded)
			}
			if result.Permission != "" || result.Identifier != "" || result.File != nil || result.DurationMillis != 0 || result.Transcript != "" {
				t.Fatalf("Swift audioRoute result carried unexpected extra fields: %+v", result)
			}
			if tc.wantRoute {
				if result.AudioRoute.Route == nil || !result.AudioRoute.Route.BluetoothActive || !result.AudioRoute.Route.HasExternalOutput {
					t.Fatalf("expected coarse Bluetooth route snapshot, got %+v", result.AudioRoute.Route)
				}
			} else if result.AudioRoute.Route != nil {
				t.Fatalf("expected nil route snapshot, got %+v", result.AudioRoute.Route)
			}
		})
	}
}

//gofastr:no-ci
func TestAudioRouteSelectUIKitWiringAndSimulatorCompile(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrAudio.swift": {
			"import AVKit", "AVRoutePickerView", "AVRoutePickerViewDelegate", "UIAdaptivePresentationControllerDelegate",
			"final class MobileAudioRoutePickerController", "routePickerViewDidEndPresentingRoutes", "presentationControllerDidDismiss",
			"AVAudioSession.routeChangeNotification", "UIApplication.didEnterBackgroundNotification", "prioritizesVideoDevices = false",
			`"Audio output"`, `"native.audio.route.cancel"`, `"native.audio.route.done"`, `"native.audio.route.status"`,
			`"native.audio.route.picker"`, `"Choose audio output"`, "sheetPresentationController?.detents = [.medium()]",
			"protocol MobileAudioRoutePickerPresenter", "GofastrAudioRoutePickerPresenter", "GofastrAudioRouteSnapshot",
			"precondition(Thread.isMainThread)", "AVAudioSession.sharedInstance()",
		},
		"GofastrServiceRunner.swift": {
			"static var microphoneRecordingAvailable: Bool", `"audio/v1": "available"`,
			`"audio/v1": microphoneRecordingAvailable ? "available" : "unavailable"`, "request.audioRoute != nil",
			"if let audioRoute = request.audioRoute", "performAudioRoute(audioRoute, token: token)",
			"guard Self.microphoneRecordingAvailable else", "if let audioRouteCoordinator { audioRouteCoordinator.cancel(); return }",
		},
		"GofastrNative.swift": {
			`operations["audio/v1"] = ["select-route"]`,
			`if GofastrServiceRunner.microphoneRecordingAvailable { operations["audio/v1"]?.insert("record", at: 0) }`,
			"private(set) var supportsAudioRouteSelection = false", "var privacyShielded = false",
			"allowAudioRouteSelection: host.supportsAudioRouteSelection",
			"if !preservePermissionPrompts { host.foreground.suspendAudioRoute() }", "host.foreground.cancelAudioRoute(for: self)",
		},
		"GofastrForeground.swift": {"allowAudioRouteSelection: Bool = true", "func suspendAudioRoute()", "func cancelAudioRoute(for source: UIViewController)"},
		"GofastrServices.swift":   {"var audioRoute: MobileAudioRouteSelectionRequest? = nil", "var audioRoute: MobileAudioRouteSelectionResult? = nil", `if let audioRoute { value["audioRoute"] = audioRoute.wire }`},
		"GofastrComponents.swift": {`if let audioOps = operations["audio/v1"], audioOps == ["select-route"]`, `removeOperations(["select-route"], for: "audio/v1")`},
	}, "%s lost audio route selection UIKit guard")

	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, afterCaps, found := strings.Cut(runner, "public static func capabilities()")
	capsBlock, _, closed := strings.Cut(afterCaps, "public func perform(")
	if !found || !closed || strings.Contains(capsBlock, `"audio/v1": "available"`) {
		t.Fatal("WebView-shared capabilities() must exist and not advertise audio/v1 unconditionally")
	}
	if routeDispatch, missingGuard := strings.Index(runner, "if let audioRoute = request.audioRoute"), strings.Index(runner, "The service has no available foreground presenter."); routeDispatch < 0 || missingGuard < 0 || routeDispatch >= missingGuard {
		t.Fatal("audio route dispatch must run before the generic missing-presenter failed guard")
	}
	audioSource := readSource(t, Sources, "GofastrAudio.swift")
	forbidTokens(t, audioSource, "GofastrAudio.swift must not contain",
		"NSLog(", "print(", "os_log(", "Logger(", ".portName", ".uid",
		"sendActions(for: .touchUpInside)", "alpha = 0.01", "accessibilityElementsHidden = true")
	snapshotStart, snapshotEnd := strings.Index(audioSource, "enum GofastrAudioRouteSnapshot"), strings.Index(audioSource, "final class MobileAudioRecorderController")
	if snapshotStart < 0 || snapshotEnd <= snapshotStart {
		t.Fatal("could not locate audio route selection UIKit block in GofastrAudio.swift")
	}
	forbidTokens(t, audioSource[snapshotStart:snapshotEnd], "audio route selection UIKit code must not activate or reconfigure AVAudioSession",
		"setCategory(", "setMode(", "setActive(")
	checkSimZeroWarnings(t, "iOS Simulator SDK typecheck failed", []string{"-module-name", "GofastrAudioRouteChecks"},
		"GofastrAudio.swift", "GofastrServiceRunner.swift", "GofastrServices.swift",
		"GofastrNative.swift", "GofastrComponents.swift", "GofastrForeground.swift")
}

//gofastr:no-ci
func TestAudioRouteSelectUIKitCatalystEndToEnd(t *testing.T) {
	ctx := context.Background()
	var continuations int
	var observedOutcome nativeui.ServiceResult
	rt := newTestRuntime(t, "/player", nativeui.Route{
		Path: "/player",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Player",
				Actions: []nativeui.Action{{ID: "output", Label: "Audio output"}, {ID: "record", Label: "Record"}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "notes", Label: "Notes", Kind: "multiline", Value: "saved"}}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"output": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "route", AudioRoute: &audio.RouteSelectionRequest{Mode: audio.RouteSelectionSystemPicker}}}, nil
			},
			"record": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "rec", Audio: &audio.Request{Title: "Voice note"}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"route": func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				continuations++
				observedOutcome = outcome
				if req.Values["notes"] != "newer draft" {
					t.Errorf("continuation notes = %q, want %q", req.Values["notes"], "newer draft")
				}
				return nativeui.Result{Announcement: "Audio output picker opened."}, nil
			},
			"rec": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Recorded."}, nil
			},
		},
	})
	runUIKitCatalystCommandChecks(t, audioRouteCatalystChecks, func(line string) (string, error) { return rt.CommandJSON(ctx, line) })
	if continuations != 1 {
		t.Fatalf("continuations = %d, want 1", continuations)
	}
	if observedOutcome.Status != nativeui.EffectCompleted || observedOutcome.AudioRoute == nil || !observedOutcome.AudioRoute.HandedOff ||
		observedOutcome.AudioRoute.Route == nil || !observedOutcome.AudioRoute.Route.BluetoothActive || !observedOutcome.AudioRoute.Route.HasExternalOutput {
		t.Fatalf("unexpected end-to-end outcome: %+v", observedOutcome)
	}
}

func photoTestSources(t *testing.T) fstest.MapFS {
	t.Helper()
	library := fstest.MapFS{}
	for _, entry := range mustVal(Sources.ReadDir("."))(t) {
		library[entry.Name()] = &fstest.MapFile{Data: mustVal(Sources.ReadFile(entry.Name()))(t)}
	}
	definition := extphotos.Definition()
	for _, name := range definition.Manifest.IOS.Sources {
		library[name] = &fstest.MapFile{Data: mustVal(definition.Assets.ReadFile(name))(t)}
	}
	return library
}

//gofastr:no-ci
func TestPhotosWireAndImageProcessing(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := filepath.Join(dir, "normalized.jpg")
	compileRunChecks(t, dir, "photo-checks", photoChecks, "photo checks do not compile",
		"photo wire, original read, JPEG, orientation, metadata, or cancellation regression",
		swiftSources(t, dir, photoTestSources(t), "GofastrFiles.swift", "GofastrPhotos.swift"), []string{fixturePath})
	fixture := mustVal(os.ReadFile(fixturePath))(t)
	decoded, err := jpeg.Decode(bytes.NewReader(fixture))
	if err != nil || decoded.Bounds().Dx() != 72 || decoded.Bounds().Dy() != 36 || len(fixture) > 100_000 {
		t.Fatalf("Swift JPEG must fully decode within the Go handoff bounds: %v", err)
	}
}

//gofastr:no-ci
func TestPhotosUIKitTypechecks(t *testing.T) {
	dir := t.TempDir()
	args := append(uikitSimulatorArguments(t, dir, "-parse-as-library", "-typecheck", "-module-name", "GofastrPhotoChecks"), swiftDirectorySources(t, dir, photoTestSources(t))...)
	requireXcrun(t, "the photo adapter must compile without Go bindings", args...)
}

func TestPhotosAcquisitionContract(t *testing.T) {
	read := func(name string) string {
		return strings.ReplaceAll(readSource(t, photoTestSources(t), name), "\r\n", "\n")
	}
	controller := read("GofastrPhotoController.swift")
	requireTokens(t, controller, "missing photo acquisition boundary",
		"PHPickerViewController(configuration:", "configuration.filter = .images", "configuration.selectionLimit = 1",
		"loadFileRepresentation(forTypeIdentifier:", "MobilePhotoAccess.readOriginal(url, work: work)",
		"UIImagePickerController.isSourceTypeAvailable(.camera)", "NSCameraUsageDescription",
		"#if targetEnvironment(simulator)\n        return false\n        #else",
		"AVCaptureDevice.authorizationStatus(for: .video)", "AVCaptureDevice.requestAccess(for: .video)",
		"case .denied, .restricted:", "status: .unsupported", "status: .cancelled", "status: .failed",
		"state.receive()", "guard state.report() else { return }", "guard state.phase == .reading else { return }",
		"self.state.phase == .preparing", "work.cancel()", "progress?.cancel()", "provider = nil", "controller = nil",
		"MobileForegroundDismissal.dismiss(controller)", "focus.restore(source)", "queue.async", "DispatchQueue.main.async")
	forbidTokens(t, controller, "photo controller must not bypass bounded acquisition/settlement",
		"loadObject(", "UIImageWriteToSavedPhotosAlbum", "PHPhotoLibrary", "requestAccess(for: .audio)", "Data(contentsOf:", `send("file-result"`)
	requireTokens(t, read("GofastrForeground.swift"), "photos must reuse the existing foreground factory",
		"private var active: MobileForegroundTask?", "if let operation = model.operation", "MobileFileExtensions.make(", "present(MobileFileTask(", "active = task")
	native := read("GofastrNative.swift")
	start, connect, end := strings.Index(native, "private var advertisedCapabilities"), strings.Index(native, "func connect(completion:"), strings.Index(native, "func open(")
	if start < 0 || connect <= start || end <= connect {
		t.Fatal("missing hello boundary")
	}
	capabilities, hello := native[start:connect], native[connect:end]
	requireTokens(t, capabilities, "missing photo capability discovery", "MobileFileExtensions.capabilities()")
	const readCapabilities = "let capabilities = advertisedCapabilities"
	requireTokens(t, hello, "missing main-thread photo capability negotiation", readCapabilities, "guard Thread.isMainThread else", "DispatchQueue.main.async")
	if strings.Contains(native[start:end], "requestAccess") || strings.Contains(native[start:end], "MobilePhotoPlatform") ||
		strings.Index(hello, "guard Thread.isMainThread") > strings.Index(hello, readCapabilities) {
		t.Error("hello must check hardware/purpose on main without requesting permission")
	}
}

func TestCaptureUIKitPrivacyAndLifecycle(t *testing.T) {
	assets := capture.Definition().Assets
	component := readSource(t, assets, "GofastrCapture.swift")
	requireTokens(t, component, "capture lost a privacy or lifecycle guard",
		`#selector(background(_:)), name: UIScene.didEnterBackgroundNotification`,
		`func background(_ note: Notification) {
        if note.object as? UIWindowScene === surface.window?.windowScene { run?.stop(.interrupted) }`,
		`if surface.window == nil { run.stop(.interrupted) }`,
		`NotificationCenter.default.removeObserver(self)
        run?.stop(.interrupted)`,
		`let scene = surface.window?.windowScene, scene.activationState == .foregroundActive,
              bridge.pending(session.id) else { return }`,
		`run.authorize()`,
		`guard scene?.activationState == .foregroundActive, authorizing else { return }`,
		`if self.request.config.audio == true && self.capabilities.audio {
                self.permission(.audio)`,
		`guard request.config.location == true && capabilities.location else { start(); return }`,
		`let video = bridge != nil && hasPurpose("NSCameraUsageDescription", bundle)`,
		`back: video && camera(.back) != nil, front: video && camera(.front) != nil`,
		`var awaitingSystemPermission: Bool { lifecycle.phase == .authorizing }`,
	)

	requireTokens(t, readSource(t, assets, "GofastrCaptureRecorder.swift"), "recorder lost a capture or cleanup guard",
		`if firstPTS == nil {
            guard bridge.pending(request.id) else { requestEnd(.requested); return }
            do {
                try startWriter(sample, at: pts)`,
		`} else if IOSCaptureLimits.reached(elapsed: now - readyAt, written: bytes) {
            requestEnd(.limit)`,
		`self.videoOutput.setSampleBufferDelegate(nil, queue: nil)
            self.audioOutput.setSampleBufferDelegate(nil, queue: nil)
            if self.captureSession.isRunning { self.captureSession.stopRunning() }`,
		`let keep = self.writer?.status == .completed && bytes > 0 && bytes <= IOSCaptureLimits.bytes`,
		`Self.queue.asyncAfter(deadline: .now() + IOSCaptureLimits.finishTimeout) { [weak self] in
                self?.finalize(keep: false, outcome: .storage)`,
		`if !keep {
            if writer?.status == .writing { writer?.cancelWriting() }
            if let file { try? FileManager.default.removeItem(at: file) }`,
	)
	requireTokens(t, readSource(t, assets, "GofastrCaptureState.swift"), "capture limits changed",
		`static let duration: TimeInterval = 10 * 60`,
		`static let bytes: Int64 = 256 * 1024 * 1024`,
	)
}

func TestCaptureUIKitRendererWiring(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "host lost capture permission or capability wiring",
		`forName: UIApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompts: true)`,
		`forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend()`,
		`public func suspend() {
        suspend(preservePermissionPrompts: false)`,
		`retainedScreens.forEach { $0.suspendReads(preservePermissionPrompts: preservePermissionPrompts) }`,
		`if preservePermissionPrompts { componentViews?.suspendForPermissionPrompts() }
        else { componentViews?.dispose() }`,
		`var operations = MobileComponentExtensions.operations()`,
		`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
		`send(["kind": "hello", "hello": helloPayload()])`,
	)
	if strings.Count(native, "suspend(preservePermissionPrompts: true)") != 1 {
		t.Error("only willResignActive should suspend while retaining permission prompts")
	}
	requireTokens(t, readSource(t, Sources, "GofastrComponentExtensions.swift"), "suspend must dispose components outside permission prompts",
		`func suspendForPermissionPrompts() {
        active = false
        reconciler.dispose(where: { !$0.awaitingSystemPermission })`,
	)
}

//gofastr:no-ci
func TestDeviceSnapshotsAndSpeechSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	requests := []nativeui.ServiceRequest{
		{ID: "path", Network: &network.Request{Operation: network.Status}},
		{ID: "info", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
		{ID: "battery", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}},
		{ID: "dictate", Speech: &speech.Request{Operation: speech.Recognize, Language: "en-US", Policy: speech.Default}},
		{ID: "speak", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello", Policy: speech.Default}},
	}
	input, output := writeJSON(t, dir, "requests.json", requests), filepath.Join(dir, "results.json")
	compileRunChecks(t, dir, "device-speech-checks", deviceSpeechChecks, "device and speech checks do not compile",
		"snapshot or speech wire, authorization, cancellation, or lifecycle regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{input, output})
	data := mustVal(os.ReadFile(output))(t)
	var results []nativeui.ServiceResult
	must(t, json.Unmarshal(data, &results))
	if len(results) != len(requests) {
		t.Fatalf("expected %d results: %s", len(requests), data)
	}
	for _, result := range results {
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("expected completed result: %s", data)
		}
	}
	if got := results[0].Network; got == nil || !got.ValidationUnknown || got.Validated || !got.Connected || !got.Metered {
		t.Fatalf("incorrect path: %s", data)
	}
	must(t, requests[0].Network.Accept(*results[0].Network))
	for i := 1; i <= 2; i++ {
		if results[i].DeviceInfo == nil {
			t.Fatalf("missing snapshot: %s", data)
		}
		must(t, requests[i].DeviceInfo.Accept(*results[i].DeviceInfo))
	}
	if battery := results[2].DeviceInfo.Battery; battery.LevelKnown || battery.Level != 0 || battery.PowerSource != deviceinfo.UnknownSource || battery.State != deviceinfo.UnknownState || !battery.PowerSave {
		t.Fatalf("unknown battery fields were lost: %s", data)
	}
	for i := 3; i <= 4; i++ {
		must(t, requests[i].Speech.Accept(results[i].Transcript))
	}
}

//gofastr:no-ci
func TestSpeechPolicyUIKit(t *testing.T) {
	var snapshots []nativeui.ServiceResult
	runUIKitCatalystCommandChecks(t, speechPolicyUIKitChecks, func(line string) (string, error) {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			return "", err
		}
		snapshots = append(snapshots, result)
		return "ok", nil
	})
	if len(snapshots) != 2 {
		t.Fatalf("missing snapshots: %+v", snapshots)
	}
	for index, op := range []speech.Operation{speech.RecognitionStatus, speech.SynthesisStatus} {
		result := snapshots[index]
		if err := (speech.Request{Operation: op, Language: "fr-CA"}).AcceptCapabilities(result.SpeechCapabilities); err != nil || result.Status != nativeui.EffectCompleted || result.SpeechCapabilities.Configured != (op == speech.SynthesisStatus) {
			t.Fatalf("%s: %+v %+v %v", op, result, result.SpeechCapabilities, err)
		}
	}
}

//gofastr:no-ci
func TestScannerSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "scanner-checks", scannerChecks, "scanner wire checks do not compile", "scanner validation regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), nil)
}

func TestScannerImageAcquisitionContract(t *testing.T) {
	scanner := readSource(t, Sources, "GofastrScanner.swift")
	requireTokens(t, scanner, "missing picker privacy or bounded file acquisition",
		"var configuration = PHPickerConfiguration()", "configuration.filter = .images", "configuration.selectionLimit = 1",
		"private static let maximumBytes = 16 * 1024 * 1024", "let size = file.fileSize,",
		"size > 0, size <= maximumBytes else { throw MobileServiceFailure.invalid }",
		"guard self.picker === picker else { return }", "guard state.finish() else { return }")
}

func compactSwift(source string) string { return strings.Join(strings.Fields(source), "") }

func scanARBranch(t *testing.T, source, start, end string) string {
	t.Helper()
	start, end = compactSwift(start), compactSwift(end)
	_, after, found := strings.Cut(source, start)
	if !found {
		t.Fatalf("missing %q", start)
	}
	body, _, closed := strings.Cut(after, end)
	if !closed {
		t.Fatalf("missing %q after %q", end, start)
	}
	return start + body
}

func requireCompact(t *testing.T, source, message string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if !strings.Contains(source, compactSwift(token)) {
			t.Errorf("%s: %s", message, token)
		}
	}
}

func scanARGate(message string) *regexp.Regexp {
	return regexp.MustCompile(`(?:guardcanPresentelse|if!canPresent)\{finish\(token,MobileServiceResult\(status:"cancelled",message:Self\.` + message + `\)\)return\}`)
}

func TestUIKitScanARAdmissionSourceContract(t *testing.T) {
	runner := compactSwift(readSource(t, Sources, "GofastrServiceRunner.swift"))
	requireCompact(t, runner, "GofastrServiceRunner.swift lost the scan/AR admission gate",
		"private var canPresent: Bool { admittedAction && isForegroundActive() }",
		`static let scanRequiresAction = "Barcode scanning requires a user action."`,
		`static let arRequiresAction = "AR placement requires a user action."`,
		"self.init(presenter: presenter, openRoute: openRoute, nativeServices: false, admittedAction: false)")

	scan := scanARBranch(t, runner, "else if let scan = request.scan {", "else if let signIn = request.authentication {")
	gate := scanARGate("scanRequiresAction").FindStringIndex(scan)
	if gate == nil || gate[0] != len(compactSwift("else if let scan = request.scan {")) {
		t.Fatal("the scan branch must start with the admission gate")
	}
	for _, ui := range []string{"MobileImageScanner(", "MobileScannerController(", "presenter.present("} {
		if strings.Index(scan, ui) < gate[1] {
			t.Fatalf("%s runs before the scan admission gate", ui)
		}
	}

	arBranch := scanARBranch(t, runner, "private func performAR(", "private func performPasskeys(")
	check, arGate := strings.Index(arBranch, compactSwift("if request.operation == .check {")), -1
	if found := scanARGate("arRequiresAction").FindStringIndex(arBranch); found != nil {
		arGate = found[0]
	}
	placement, present := strings.Index(arBranch, "MobileARPlacementController(window:window)"), strings.Index(arBranch, "presenter.present(placement")
	if check < 0 || arGate < 0 || placement < 0 || present < 0 || !(check < arGate && arGate < placement && placement < present) {
		t.Fatal("AR check must run without admission, and the gate must precede the placement screen")
	}

	native := compactSwift(readSource(t, Sources, "GofastrNative.swift"))
	requireCompact(t, native, "GofastrNative.swift lost the admitted-action wiring for scan and AR",
		`foregroundID: String? = nil, actionGeneration: Int,`,
		`let admittedAction = foregroundID == nil && actionGeneration == self.host.foregroundGeneration`,
		"admittedAction: Bool = false, actionGeneration: Int? = nil) {",
		"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier, actionGeneration: actionGeneration,",
		"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: presentationID, actionGeneration: actionGeneration,",
		"self.apply(response, actionGeneration: actionGeneration)\n",
		"let admittedClipboard = service.clipboard?.requiresForegroundAdmission == true && clipboardGeneration != nil")
	if n := strings.Count(native, compactSwift("admittedAction: admittedAction, actionGeneration: actionGeneration)")); n != 1 {
		t.Fatalf("only the action's own reply may pass admittedAction to apply, found %d", n)
	}
	requireCompact(t, compactSwift(readSource(t, Sources, "GofastrForeground.swift")), "GofastrForeground.swift lost the admitted-action wiring for scan and AR",
		"admittedAction: Bool = false,", "admittedAction: admittedAction, isForegroundActive: isForegroundActive,")

	show := scanARBranch(t, native, "host.foreground.show(service,", "allowAudioRouteSelection:")
	argument, closure, found := strings.Cut(strings.TrimPrefix(show, compactSwift("host.foreground.show(service, identifier: serviceID, from: self,")), ",isForegroundActive:{")
	if !found || !strings.HasPrefix(argument, "admittedAction:") {
		t.Fatalf("show(service, ...) lost its admittedAction or isForegroundActive argument: %s", show)
	}
	if value := strings.TrimPrefix(argument, "admittedAction:"); value != "admittedAction||admittedClipboard" && value != "admittedClipboard||admittedAction" {
		t.Fatalf("show(service, ...) must pass admittedAction || admittedClipboard, not %s", value)
	}
	guardPrefix := compactSwift("[weak self] in guard let self, let actionGeneration else { return false } return")
	expression, closed := strings.CutSuffix(closure, "},")
	if !strings.HasPrefix(expression, guardPrefix) || !closed {
		t.Fatalf("the isForegroundActive closure must refuse without the action's generation: %s", closure)
	}
	navigation := compactSwift("(self.navigationController == nil || self.navigationController?.topViewController === self)")
	terms := map[string]bool{}
	for term := range strings.SplitSeq(strings.TrimPrefix(expression, guardPrefix), "&&") {
		if strings.Contains(term, "||") && term != navigation {
			t.Fatalf("the isForegroundActive closure must be a conjunction, found %s", term)
		}
		terms[term] = true
	}
	for _, term := range []string{
		"self.host.active", "!self.host.privacyShielded", "!self.hasUncertainEditor",
		"self.host.foregroundGeneration == actionGeneration", "self.liveVisible", "!self.privacyRevoked",
		"self.viewIfLoaded?.window != nil", navigation, "UIApplication.shared.applicationState == .active",
	} {
		if !terms[compactSwift(term)] {
			t.Errorf("the isForegroundActive closure lost %s", term)
		}
	}
}

const scanARRequiresAction = "cancelled: AR placement requires a user action."

//gofastr:ci-uikit
func TestUIKitScanARAdmissionGate(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	var results []string
	place := &nativeui.ServiceRequest{ID: "place", AR: &ar.Request{Operation: ar.Place}}
	route := nativeui.Route{
		Path: "/place",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Place", Text: "Place an anchor", Actions: []nativeui.Action{{ID: "place", Label: "Place"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"place": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: place}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"place": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			results = append(results, string(result.Status)+": "+result.Message)
			if len(results)%2 == 1 {
				return nativeui.Result{Service: place}, nil
			}
			return nativeui.Result{}, nil
		}},
	}
	cmd := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
	})
	runUIKitCatalystCommandChecks(t, scanARAdmissionCatalystChecks, cmd)
	if len(results) != 6 {
		t.Fatalf("AR service results = %q, want three actions and three continuations", results)
	}
	if first := results[0]; !strings.HasPrefix(first, "unsupported: ") && first != scanARRequiresAction {
		t.Errorf("the foreground action reply settled %q", first)
	}
	for i, result := range results[1:] {
		if result != scanARRequiresAction {
			t.Errorf("result %d settled %q, want %q", i+1, result, scanARRequiresAction)
		}
	}
}

//gofastr:no-ci
func TestARServiceSwiftContract(t *testing.T) {
	requireSwift(t)
	wire := writeJSON(t, t.TempDir(), "ar-requests.json", []nativeui.ServiceRequest{
		{ID: "check", AR: &ar.Request{Operation: ar.Check}},
		{ID: "place", AR: &ar.Request{Operation: ar.Place}},
	})
	runFoundationChecks(t, "ar-service", "", arServiceChecks, "compile AR service", "run AR wire and lifecycle checks", nil, wire)
}

func TestARServiceSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`operations["ar/v1"] = ["check"]`,
			`if MobileARWorld.capabilities.placementUnavailable == nil { operations["ar/v1"]?.append("place") }`,
			"host.foreground.suspendAR(preservePermissionPrompt: preservePermissionPrompts)",
		},
		"GofastrServiceRunner.swift": {
			`"ar/v1": "available"`, "if !nativeServices, request.speech != nil || request.openURL != nil || request.ar != nil",
			"if let ar = request.ar { performAR(ar, token: token); return }",
			"let placement = MobileARPlacementController(window: window)",
			"if let ar = controller as? MobileARPlacementController { ar.cancel(); return }",
		},
		"GofastrForeground.swift": {"runner.cancel()"},
		"GofastrARService.swift": {
			"#if targetEnvironment(simulator)", "ARWorldTrackingConfiguration.isSupported", `"NSCameraUsageDescription"`,
			`placement.begin(authorization)`, "configuration.planeDetection = [.horizontal, .vertical]",
			"allowing: .existingPlaneGeometry", "placement.expectAnchor(anchor.identifier)",
			"sceneView.session.add(anchor: anchor)", "placement.observedAnchor(id, position:",
			"sessionWasInterrupted", "self.sceneView?.session === session else { return }",
		},
	}, "%s is missing AR wiring")
	service := readSource(t, Sources, "GofastrARService.swift")
	const prompt = "AVCaptureDevice.requestAccess(for: .video)"
	if strings.Count(service, prompt) != 1 || strings.Index(service, prompt) < strings.Index(service, "override func viewDidAppear(") {
		t.Fatal("camera permission must originate in the visible placement controller")
	}
	requireTokens(t, readSource(t, os.DirFS("../../extension/arkit"), "GofastrAR.swift"), "scene component lost its independent implementation",
		`static let name = "gofastr.arkit/v1"`, "MobileARWorld.surface(in: arView", "makeFixtureScene()")
}

func TestARServicePrivacyAndSettlement(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrServiceRunner.swift": {
			`if let ar = controller as? MobileARPlacementController {
            ar.suspend(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            cancel()
        }`,
			`if request.operation == .check {
            finish(token, MobileServiceResult(status: "completed", ar: MobileARResult(availability: capabilities.availability)))
            return
        }`,
			`if let unavailable = capabilities.placementUnavailable {
            finish(token, MobileServiceResult(status: "unsupported", message: unavailable))
            return
        }`,
			`guard let presenter, let window = presenter.viewIfLoaded?.window,
              presenter.presentedViewController == nil else {
            finish(token, MobileServiceResult(status: "cancelled", message: "The AR screen is no longer visible."))
            return
        }`,
		},
		"GofastrARPlacement.swift": {
			`guard position.count == 3, position.allSatisfy(\.isFinite) else { return nil }`,
			`var placementUnavailable: String? {
        if !worldTracking { return "This device does not support ARKit world tracking." }
        if cameraPurpose?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty != false {
            return "This app has no camera purpose text for AR."
        }
        return nil
    }`,
			`guard phase == .idle else { return }
        guard isActive() else { cancel(); return }
        phase = .authorizing`,
			`private func authorized(_ granted: Bool) {
        guard phase == .authorizing else { return }`,
			`guard phase == .authorized, isActive() else { return }
        phase = .tracking
        start()`,
			`if preservePermissionPrompt, phase == .authorizing || phase == .authorized { return }
        cancel()`,
			`guard isTracking, anchorID == id, anchor == nil else { return false }`,
			`func removedAnchor(_ id: UUID) {
        guard isTracking, anchorID == id else { return }
        fail("ARKit lost the selected anchor.")`,
			`func fail(_ message: String, cameraDenied: Bool = false) {
        guard isTracking else { return }`,
			`guard phase != .ended else { return }
        phase = .ended`,
			`stop()
        report(result)`,
		},
		"GofastrARService.swift": {
			`private lazy var placement = MobileARPlacement(
        isActive: { [weak self] in self?.active == true },
        start: { [weak self] in self?.startTracking() },
        stop: { [weak self] in self?.stopTracking() },
        report: report
    )`,
			`private var active: Bool {
        guard let window = sourceWindow, viewIfLoaded?.window === window else { return false }
        return window.windowScene?.activationState == .foregroundActive ||
            (window.windowScene == nil && UIApplication.shared.applicationState == .active)
    }`,
			`let resume = scene == nil ? UIApplication.didBecomeActiveNotification : UIScene.didActivateNotification`,
			`let inactive = scene == nil ? UIApplication.willResignActiveNotification : UIScene.willDeactivateNotification`,
			`let background = scene == nil ? UIApplication.didEnterBackgroundNotification : UIScene.didEnterBackgroundNotification`,
			`observers.append(center.addObserver(forName: resume, object: scene, queue: .main) { [weak self] _ in
            self?.placement.resume()
        })`,
			`observers.append(center.addObserver(forName: inactive, object: scene, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompt: true)
        })`,
			`observers.append(center.addObserver(forName: background, object: scene, queue: .main) { [weak self] _ in
            self?.cancel()
        })`,
			`observers.append(center.addObserver(forName: UIScene.didDisconnectNotification, object: scene, queue: .main) { [weak self] _ in
                self?.cancel()
            })`,
			`override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        cancel()
    }`,
			`@objc private func done() {
        guard active else { cancel(); return }
        placement.complete()`,
			`private func stopTracking() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers.removeAll()
        guard let sceneView else { return }
        self.sceneView = nil
        sceneView.delegate = nil
        sceneView.session.pause()
        sceneView.scene = SCNScene()
        sceneView.removeFromSuperview()`,
			`private func place(at point: CGPoint, in sceneView: ARSCNView) {
        guard placement.canPlace, active else { return }`,
		},
		"GofastrForeground.swift": {
			`guard model.ar?.operation == .place, !reported else { return }
        if started {
            runner.suspendAR(preservePermissionPrompt: preservePermissionPrompt)
        } else {
            reported = true
            respond(MobileServiceResult(status: "cancelled"))
        }`,
		},
	}, "%s lost an AR privacy or settlement guard")
}

//gofastr:no-ci
func TestARKitUIKitOptimizedCompiles(t *testing.T) {
	compileExtUIKitLib(t, "GofastrARKitChecks", "../../extension/arkit/GofastrAR.swift",
		"import UIKit\nfunc installARKitCatalog() {\n precondition(GofastrARComponent.name == \"gofastr.arkit/v1\")\n MobileComponentExtensions.install([GofastrARComponent.self])\n}\n",
		"libARKit.dylib", "ARKit-enabled UIKit library must compile and link")
}

//gofastr:no-ci
func TestARKitFoundationDecode(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	args := append(swiftSources(t, dir, Sources, rendererSourceFiles...), copyExtSwift(t, dir, "../../extension/arkit/GofastrAR.swift"))
	compileRunChecks(t, dir, "arkit-checks", "import Foundation\n"+draftDTOs(t)+arkitFoundationChecks,
		"ARKit wire executable must compile", "ARKit payload regression", args, nil)
}

const audioRouteSelectChecks = `
final class FakeAudioRoutePresenter: MobileAudioRoutePickerPresenter {
    var outcome: MobileAudioRoutePickerOutcome
    var deferCompletion: Bool
    var duplicateCallback: Bool
    private(set) var presentCalls = 0
    private(set) var cancelCalls = 0
    private var pending: ((MobileAudioRoutePickerOutcome) -> Void)?
    init(outcome: MobileAudioRoutePickerOutcome = .handedOff(nil), deferCompletion: Bool = false, duplicateCallback: Bool = false
    ) {
        self.outcome = outcome
        self.deferCompletion = deferCompletion
        self.duplicateCallback = duplicateCallback
    }
    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void) {
        presentCalls += 1
        if deferCompletion {
            pending = completion
            return
        }
        completion(outcome)
        if duplicateCallback { completion(.cancelled("late duplicate")) }
    }
    func finishDeferred(_ override: MobileAudioRoutePickerOutcome? = nil) {
        let cb = pending
        pending = nil
        cb?(override ?? outcome)
    }
    func cancel() { cancelCalls += 1 }
}
struct AudioRouteFixtures: Decodable {
    let explicit: MobileServiceRequest
    let ` + "`default`" + `: MobileServiceRequest
}
@main
enum AudioRouteSelectChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let fixtures = try decoder.decode(AudioRouteFixtures.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixtures.explicit.validate()
        try fixtures.` + "`default`" + `.validate()
        let explicitReq = fixtures.explicit.audioRoute!
        precondition(explicitReq.effectiveMode == "system-picker")
        precondition(fixtures.` + "`default`" + `.audioRoute!.effectiveMode == "system-picker")
        for validJSON in [#"{"id":"r","audioRoute":{}}"#, #"{"id":"r","audioRoute":{"mode":""}}"#, #"{"id":"r","audioRoute":{"mode":null}}"#, #"{"id":"r","audioRoute":{"mode":"system-picker"}}"#
        ] {
            let decoded = try decoder.decode(MobileServiceRequest.self, from: Data(validJSON.utf8))
            try decoded.validate()
            precondition(decoded.audioRoute?.effectiveMode == "system-picker")
        }
        for badMode in ["bluetooth", "airplay", "speaker", "SYSTEM-PICKER", "system-picker "] {
            let wire = Data("{\"id\":\"route\",\"audioRoute\":{\"mode\":\"\(badMode)\"}}".utf8)
            do {
                try decoder.decode(MobileServiceRequest.self, from: wire).validate()
                preconditionFailure("accepted invalid audioRoute mode: \(badMode)")
            } catch MobileServiceFailure.unsupported {}
        }
        for badWire in [#"{"id":"route","audioRoute":{"mode":"system-picker","deviceName":"AirPods"}}"#, #"{"id":"route","audioRoute":{"uid":"00:11:22:33:44:55"}}"#, #"{"id":"route","audioRoute":{"mode":123}}"#,
            #"{"id":"route","audioRoute":[]}"#, #"{"id":"route","audioRoute":"system-picker"}"#
        ] {
            do {
                let req = try decoder.decode(MobileServiceRequest.self, from: Data(badWire.utf8))
                try req.validate()
                preconditionFailure("accepted malformed audioRoute wire: \(badWire)")
            } catch {}
        }
        for badService in [#"{"id":"route","commit":true,"audioRoute":{"mode":"system-picker"}}"#,
            #"{"id":"two","audioRoute":{"mode":"system-picker"},"audio":{"title":"Voice"}}"#, #"{"id":"two","audioRoute":{"mode":"system-picker"},"clipboard":{"text":"x"}}"#
        ] {
            do {
                try decoder.decode(MobileServiceRequest.self, from: Data(badService.utf8)).validate()
                preconditionFailure("accepted invalid combined/committing service: \(badService)")
            } catch MobileServiceFailure.invalid {}
        }
        precondition(MobileAudioRoute.snapshot(outputs: []) == nil)
        let speakerOnly = MobileAudioRoute.snapshot(outputs: [.speaker, .speaker])!
        precondition(speakerOnly.outputs == [.speaker])
        precondition(!speakerOnly.bluetoothActive && !speakerOnly.hasExternalOutput)
        let allOutputs = MobileAudioRoute.snapshot(outputs: [.other, .hdmi, .usb, .bluetoothLE, .bluetoothSCO, .bluetoothA2DP, .wiredHeadphones, .wiredHeadset, .earpiece, .speaker, .speaker, .bluetoothA2DP
        ])!
        precondition(allOutputs.outputs.count == MobileAudioRoute.maxOutputs)
        precondition(allOutputs.outputs == [.speaker, .earpiece, .wiredHeadset, .wiredHeadphones, .bluetoothA2DP, .bluetoothSCO, .bluetoothLE, .usb, .hdmi, .other])
        precondition(allOutputs.bluetoothActive && allOutputs.hasExternalOutput)
        let usbOnly = MobileAudioRoute.snapshot(outputs: [.usb])!
        precondition(!usbOnly.bluetoothActive && usbOnly.hasExternalOutput)
        let otherOnly = MobileAudioRoute.snapshot(outputs: [.other])!
        precondition(!otherOnly.bluetoothActive && !otherOnly.hasExternalOutput)
        let btRoute = MobileAudioRoute.snapshot(outputs: [.bluetoothA2DP, .speaker, .bluetoothA2DP])!
        precondition(btRoute.outputs == [.speaker, .bluetoothA2DP])
        let activePresenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute), duplicateCallback: true)
        var completedResults: [MobileServiceResult] = []
        MobileAudioRouteCoordinator().perform(explicitReq, nativeServices: true, allowRouteSelection: true, admittedAction: true, isForegroundActive: true, presenter: activePresenter
        ) { completedResults.append($0) }
        precondition(activePresenter.presentCalls == 1)
        precondition(completedResults.count == 1, "expected strict single settlement")
        let completed = completedResults[0]
        precondition(completed.status == "completed")
        precondition(completed.audioRoute?.handedOff == true)
        precondition(completed.audioRoute?.route == btRoute)
        precondition(completed.permission == nil && completed.identifier == nil)
        try Data(completed.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        let noRoutePresenter = FakeAudioRoutePresenter(outcome: .handedOff(nil))
        var noRouteResults: [MobileServiceResult] = []
        MobileAudioRouteCoordinator().perform(explicitReq, nativeServices: true, allowRouteSelection: true, admittedAction: true, isForegroundActive: true, presenter: noRoutePresenter
        ) { noRouteResults.append($0) }
        precondition(noRouteResults.count == 1 && noRouteResults[0].status == "completed")
        let noRouteWire = noRouteResults[0].wire["audioRoute"] as? [String: Any]
        precondition(noRouteWire?["handedOff"] as? Bool == true && noRouteWire?["route"] == nil)
        try Data(noRouteResults[0].json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))
        func checkGuarded(request: MobileAudioRouteSelectionRequest = explicitReq, nativeServices: Bool = true, allowRouteSelection: Bool = true,
            admittedAction: Bool = true, isForegroundActive: Bool = true, wantStatus: String
        ) {
            let presenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute))
            var results: [MobileServiceResult] = []
            MobileAudioRouteCoordinator().perform(request, nativeServices: nativeServices, allowRouteSelection: allowRouteSelection,
                admittedAction: admittedAction, isForegroundActive: isForegroundActive, presenter: presenter
            ) { results.append($0) }
            precondition(presenter.presentCalls == 0, "guarded call must not invoke presenter")
            precondition(results.count == 1 && results[0].status == wantStatus)
            precondition(results[0].wire["audioRoute"] == nil)
        }
        checkGuarded(admittedAction: false, wantStatus: "cancelled")
        checkGuarded(isForegroundActive: false, wantStatus: "cancelled")
        checkGuarded(allowRouteSelection: false, wantStatus: "unsupported")
        checkGuarded(nativeServices: false, wantStatus: "unsupported")
        checkGuarded(request: MobileAudioRouteSelectionRequest(mode: "bluetooth"), wantStatus: "unsupported")
        for (outcome, wantStatus) in [(MobileAudioRoutePickerOutcome.unsupported("No route button."), "unsupported"),
            (MobileAudioRoutePickerOutcome.cancelled("Dismissed."), "cancelled"), (MobileAudioRoutePickerOutcome.failed("Failed."), "failed")
        ] {
            let presenter = FakeAudioRoutePresenter(outcome: outcome)
            var results: [MobileServiceResult] = []
            MobileAudioRouteCoordinator().perform(explicitReq, nativeServices: true, allowRouteSelection: true, admittedAction: true, isForegroundActive: true, presenter: presenter
            ) { results.append($0) }
            precondition(presenter.presentCalls == 1)
            precondition(results.count == 1 && results[0].status == wantStatus)
            precondition(results[0].wire["audioRoute"] == nil)
        }
        let asyncPresenter = FakeAudioRoutePresenter(outcome: .handedOff(btRoute), deferCompletion: true)
        let coordinator = MobileAudioRouteCoordinator()
        var asyncResults: [MobileServiceResult] = []
        coordinator.perform(explicitReq, nativeServices: true, allowRouteSelection: true, admittedAction: true, isForegroundActive: true, presenter: asyncPresenter
        ) { asyncResults.append($0) }
        precondition(asyncResults.isEmpty)
        coordinator.cancel()
        coordinator.cancel()
        asyncPresenter.finishDeferred()
        precondition(asyncPresenter.cancelCalls == 1)
        precondition(asyncResults.count == 1 && asyncResults[0].status == "cancelled")
        precondition(asyncResults[0].wire["audioRoute"] == nil)
        for status in ["cancelled", "unsupported", "failed", "denied"] {
            let res = MobileServiceResult(status: status, audioRoute: MobileAudioRouteSelectionResult(handedOff: true, route: btRoute))
            precondition(res.wire["audioRoute"] == nil)
        }
        let withMic = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "audio/v1": "available", "network/v1": "available"
            ], operations: ["audio/v1": ["record", "select-route"], "network/v1": ["status"]])
        let downgradedWithMic = withMic.retry(transportError: nil, protocolError: #"nativeui: invalid operation "select-route" for capability "audio/v1""#
        )!
        precondition(downgradedWithMic.capabilities["audio/v1"] == "available")
        precondition(downgradedWithMic.operations["audio/v1"] == ["record"])
        precondition(downgradedWithMic.operations["network/v1"] == ["status"])
        precondition(downgradedWithMic.includeOperations)
        precondition(downgradedWithMic.retry(transportError: nil, protocolError: #"nativeui: invalid operation "select-route" for capability "audio/v1""#
        ) == nil)
        let legacyWithMic = withMic.retry(transportError: "nativeui: invalid command", protocolError: nil)!
        precondition(!legacyWithMic.includeOperations)
        precondition(legacyWithMic.capabilities["audio/v1"] == "available")
        precondition(legacyWithMic.helloPayload()["operations"] == nil)
        let withoutMic = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "audio/v1": "available", "network/v1": "available"
            ], operations: ["audio/v1": ["select-route"], "network/v1": ["status"]])
        let downgradedWithoutMic = withoutMic.retry(transportError: nil, protocolError: #"nativeui: invalid operation for capability "audio/v1""#
        )!
        precondition(downgradedWithoutMic.capabilities["audio/v1"] == "unavailable")
        precondition(downgradedWithoutMic.operations["audio/v1"] == nil)
        precondition(downgradedWithoutMic.operations["network/v1"] == ["status"])
        precondition(downgradedWithoutMic.includeOperations)
        precondition(downgradedWithoutMic.retry(transportError: nil, protocolError: #"nativeui: invalid operation for capability "audio/v1""#
        ) == nil)
        let legacyWithoutMic = withoutMic.retry(transportError: "nativeui: invalid command", protocolError: nil)!
        precondition(!legacyWithoutMic.includeOperations)
        precondition(legacyWithoutMic.capabilities["audio/v1"] == "unavailable")
        precondition(legacyWithoutMic.helloPayload()["operations"] == nil)
    }
}
`

const mediaPickerPolicyChecks = `
private final class MediaMockBridge {
    struct ImportedFile: Equatable {
        let name: String
        let mediaType: String
        let data: Data
    }
    private let lock = NSLock()
    let chunkSize: Int
    var openFile: (name: String, mediaType: String, data: Data)?
    var finishedFiles: [ImportedFile] = []
    var multiFinished = false
    var cancelledIDs: [String] = []
    var releasedIDs: [String] = []
    var writeCalls = 0
    var maxObservedChunk = 0
    init(chunkSize: Int = 1024) { self.chunkSize = chunkSize }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: chunkSize, beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil else { throw MobileFileAccess.Failure.invalid }
                    openFile = (name, mediaType, Data())
                }
            }, writeImport: { [self] id, data in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard var current = openFile else { throw MobileFileAccess.Failure.invalid }
                    guard !data.isEmpty, data.count <= chunkSize else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile = current
                    writeCalls += 1
                    maxObservedChunk = max(maxObservedChunk, data.count)
                }
            }, finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishedFiles.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    openFile = nil
                }
            }, finishMultiImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil, !finishedFiles.isEmpty else { throw MobileFileAccess.Failure.invalid }
                    multiFinished = true
                }
            }, readExport: { _ in Data() }, check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
            }, cancel: { [self] id in lock.withLock { cancelledIDs.append(id); openFile = nil } }, release: { [self] id in lock.withLock { releasedIDs.append(id); openFile = nil } })
    }
}
private final class BgBox<T>: @unchecked Sendable {
    var result: Result<T, Error>?
}
private func runOffMain<T>(_ body: @escaping () throws -> T) throws -> T {
    let sem = DispatchSemaphore(value: 0)
    let box = BgBox<T>()
    DispatchQueue.global(qos: .userInitiated).async {
        box.result = Result { try body() }
        sem.signal()
    }
    sem.wait()
    return try box.result!.get()
}
private func ftyp(_ major: String, _ compat: [String]) -> [UInt8] {
    let size = 16 + 4 * compat.count
    var buf = [UInt8](repeating: 0, count: size)
    buf[0] = UInt8((size >> 24) & 0xFF)
    buf[1] = UInt8((size >> 16) & 0xFF)
    buf[2] = UInt8((size >> 8) & 0xFF)
    buf[3] = UInt8(size & 0xFF)
    buf.replaceSubrange(4..<8, with: Array("ftyp".utf8))
    buf.replaceSubrange(8..<12, with: Array(major.utf8))
    for (i, brand) in compat.enumerated() {
        buf.replaceSubrange((16 + 4 * i)..<(20 + 4 * i), with: Array(brand.utf8))
    }
    return buf
}
private func ebmlHeader(docType: String) -> [UInt8] {
    var body: [UInt8] = [0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01, 0x42, 0xF2, 0x81, 0x04, 0x42, 0xF3, 0x81, 0x08, 0x42, 0x82, UInt8(0x80 | docType.utf8.count), ]
    body.append(contentsOf: docType.utf8)
    body.append(contentsOf: [0x42, 0x87, 0x81, 0x04, 0x42, 0x85, 0x81, 0x02])
    var out: [UInt8] = [0x1A, 0x45, 0xDF, 0xA3, UInt8(0x80 | body.count)]
    out.append(contentsOf: body)
    return out
}
private func vp8xWebP(width: Int, height: Int) -> [UInt8] {
    var b = [UInt8](repeating: 0, count: 30)
    b.replaceSubrange(0..<4, with: Array("RIFF".utf8))
    b[4] = 22
    b.replaceSubrange(8..<12, with: Array("WEBP".utf8))
    b.replaceSubrange(12..<16, with: Array("VP8X".utf8))
    b[16] = 10
    let wm1 = width - 1
    let hm1 = height - 1
    b[24] = UInt8(wm1 & 0xFF)
    b[25] = UInt8((wm1 >> 8) & 0xFF)
    b[26] = UInt8((wm1 >> 16) & 0xFF)
    b[27] = UInt8(hm1 & 0xFF)
    b[28] = UInt8((hm1 >> 8) & 0xFF)
    b[29] = UInt8((hm1 >> 16) & 0xFF)
    return b
}
private func writeTestImage(to url: URL, utType: String, width: Int, height: Int, orientation: Int = 1, includeMetadata: Bool = true) {
    let cs = CGColorSpace(name: CGColorSpace.sRGB)!
    let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0, space: cs, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    ctx.setFillColor(CGColor(srgbRed: 0.2, green: 0.6, blue: 0.9, alpha: 1.0))
    ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
    let img = ctx.makeImage()!
    let dest = CGImageDestinationCreateWithURL(url as CFURL, utType as CFString, 1, nil)!
    var props: [CFString: Any] = [:]
    if includeMetadata {
        props[kCGImagePropertyOrientation] = orientation
        props[kCGImagePropertyGPSDictionary] = [kCGImagePropertyGPSLatitude: 37.7749, kCGImagePropertyGPSLongitude: 122.4194, kCGImagePropertyGPSLatitudeRef: "N", kCGImagePropertyGPSLongitudeRef: "W"]
        props[kCGImagePropertyTIFFDictionary] = [kCGImagePropertyTIFFMake: "SecretCamera", kCGImagePropertyTIFFModel: "ModelX"]
        props[kCGImagePropertyExifDictionary] = [kCGImagePropertyExifUserComment: "PrivateGPSComment"]
    }
    CGImageDestinationAddImage(dest, img, props as CFDictionary)
    precondition(CGImageDestinationFinalize(dest), "failed to write test image \(utType)")
}
private func assertNoPrivateMetadata(in data: Data, context: String) {
    let src = CGImageSourceCreateWithData(data as CFData, nil)!
    let props = (CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any]) ?? [:]
    precondition(props[kCGImagePropertyGPSDictionary] == nil, "\(context): GPS dictionary leaked")
    let tiff = props[kCGImagePropertyTIFFDictionary] as? [CFString: Any]
    precondition(tiff?[kCGImagePropertyTIFFMake] == nil && tiff?[kCGImagePropertyTIFFModel] == nil, "\(context): TIFF camera metadata leaked")
    let exif = props[kCGImagePropertyExifDictionary] as? [CFString: Any]
    precondition(exif?[kCGImagePropertyExifUserComment] == nil, "\(context): EXIF UserComment leaked")
    precondition(props[kCGImagePropertyIPTCDictionary] == nil, "\(context): IPTC leaked")
}
@main
enum MediaPickerPolicyChecks {
    static func main() throws {
        let outDir = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
        do {
            let size = CGSize(width: -1920, height: 1080)
            let dimensionsOnly = MobileMediaVideoMetadata(width: 1920, height: 1080, durationMillis: 0)
            let durationOnly = MobileMediaVideoMetadata(width: 0, height: 0, durationMillis: 1200)
            let maxSeconds = Double(MobileMediaPick.maxDurationMillis) / 1_000
            precondition(MobileMediaVideoMetadata.bounded(durationSeconds: maxSeconds, transformedSize: size) ==
                MobileMediaVideoMetadata(width: 1920, height: 1080, durationMillis: MobileMediaPick.maxDurationMillis))
            for seconds: Double in [maxSeconds + 1, Double(Int64.max), .greatestFiniteMagnitude, .infinity, .nan] {
                precondition(MobileMediaVideoMetadata.bounded(durationSeconds: seconds, transformedSize: size) == dimensionsOnly)
            }
            for dimension: CGFloat in [CGFloat(MobileMediaPick.maxMediaDimension + 1), CGFloat(Int.max), .infinity, .nan] {
                precondition(MobileMediaVideoMetadata.bounded(durationSeconds: 1.2, transformedSize: CGSize(width: dimension, height: 1080)) == durationOnly)
                precondition(MobileMediaVideoMetadata.bounded(durationSeconds: 1.2, transformedSize: CGSize(width: 1920, height: dimension)) == durationOnly)
            }
            precondition(MobileMediaVideoMetadata.bounded(durationSeconds: .nan, transformedSize: .zero) == nil)
        }
        do {
            for msg in [#"nativeui: invalid operation "pick-media" for capability "photos/v1""#, #"nativeui: invalid operation for capability "photos/v1""#, #"nativeui: invalid operations for capability "photos/v1""#,
                "nativeui: media pick requires streamed files", ] {
                let initial = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "photos/v1": "available"],
                    operations: ["files/v1": ["stream", "multi-import", "bookmarks"], "photos/v1": ["pick-media"]])
                let downgraded = initial.retry(protocolError: msg)
                precondition(downgraded != nil, "expected downgrade for \(msg)")
                precondition(downgraded!.operations["photos/v1"] == nil, "pick-media-only ops should be removed")
                precondition(downgraded!.capabilities["photos/v1"] == "unavailable", "pick-media-only cap should become unavailable")
                precondition(downgraded!.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "files/v1 must stay intact")
            }
            let combined = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "photos/v1": "available"],
                operations: ["files/v1": ["stream", "multi-import", "bookmarks"], "photos/v1": ["library", "save", "pick-media"]])
            let combinedNext = combined.retry(protocolError: #"nativeui: invalid operation "pick-media" for capability "photos/v1""#)!
            precondition(combinedNext.operations["photos/v1"] == ["library", "save"])
            precondition(combinedNext.capabilities["photos/v1"] == "available")
            precondition(combinedNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"])
            let legacyOnly = MobileHelloNegotiation(capabilities: ["photos/v1": "available", "files/v1": "available"], operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]]
            ).retry(transportError: "nativeui: invalid command")!
            precondition(!legacyOnly.includeOperations && legacyOnly.capabilities["photos/v1"] == "unavailable")
            let legacyWithLib = MobileHelloNegotiation(capabilities: ["photos/v1": "available", "files/v1": "available"], operations: ["photos/v1": ["library", "pick-media"], "files/v1": ["stream"]]
            ).retry(transportError: "nativeui: invalid command")!
            precondition(!legacyWithLib.includeOperations && legacyWithLib.capabilities["photos/v1"] == "available")
            precondition(MobileMediaPickerPolicy.contractSupportsMediaPick(capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]], advertised: true))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["library"], "files/v1": ["stream"]], advertised: true))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["multi-import"]], advertised: true))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]], advertised: false))
        }
        do {
            for brand in ["isom", "iso2", "mp41", "mp42", "avc1", "M4V ", "m4v ", "3gp4", "dash", "msnv"] {
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp(brand, ["isom", "mp42"])) == "video/mp4", "accept MP4 \(brand)")
            }
            var zeroCompat = ftyp("isom", ["isom", "mp42"])
            zeroCompat[16] = 0; zeroCompat[17] = 0; zeroCompat[18] = 0; zeroCompat[19] = 0
            precondition(MobileMediaPickerPolicy.sniffMediaType(zeroCompat) == "video/mp4")
            precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("qt  ", ["qt  "])) == "video/quicktime")
            precondition(MobileMediaPickerPolicy.sniffMediaType(ebmlHeader(docType: "webm")) == "video/webm")
            let webm8ByteVint: [UInt8] = [0x1A, 0x45, 0xDF, 0xA3, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D, ]
            precondition(MobileMediaPickerPolicy.sniffMediaType(webm8ByteVint) == "video/webm")
            for bad in ["heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs", "mif1", "msf1", "miaf", "avif", "avis",
                        "M4A ", "m4a ", "M4B ", "m4b ", "M4P ", "m4p ", "f4a ", "f4b ", "F4A ", "F4B ", "jp2 ", "jpx ", "jpm ", "jxl "] {
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp(bad, ["isom"])) == nil, "reject major \(bad)")
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("isom", [bad])) == nil, "reject compat \(bad)")
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("qt  ", [bad])) == nil, "reject qt compat \(bad)")
            }
            precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("XXXX", ["isom"])) == nil)
            var truncFtyp = ftyp("isom", ["mp42"])
            truncFtyp[3] = 32
            precondition(MobileMediaPickerPolicy.sniffMediaType(truncFtyp) == nil)
            var unalignedFtyp = ftyp("isom", ["mp42"])
            unalignedFtyp[3] = 18
            precondition(MobileMediaPickerPolicy.sniffMediaType(unalignedFtyp) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType(ebmlHeader(docType: "matroska")) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3]) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D]) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3, 0x84, 0x42, 0x86, 0x81, 0x01]) == nil)
            precondition(MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("heic", ["mif1", "heic"])))
            precondition(MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("mif1", ["heic"])))
            precondition(!MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("M4A ", ["isom"])))
            precondition(!MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("isom", ["mp42"])))
        }
        do {
            let validReq = MobileMediaPick(title: "Pick", kinds: ["photo", "video"], maxItems: 10, maxItemBytes: 1024, maxTotalBytes: 2048, maxImageDimension: 2048)
            precondition(validReq.isValid)
            let badVideoDim = MobileMediaPick(title: "Pick", kinds: ["video"], maxItems: 2, maxItemBytes: 1024, maxTotalBytes: 2048, maxImageDimension: 512)
            precondition(!badVideoDim.isValid)
            let badDupKind = MobileMediaPick(title: "Pick", kinds: ["photo", "photo"], maxItems: 2, maxItemBytes: 1024, maxTotalBytes: 2048)
            precondition(!badDupKind.isValid)
            let badTotal = MobileMediaPick(title: "Pick", kinds: ["photo"], maxItems: 2, maxItemBytes: 2048, maxTotalBytes: 1024)
            precondition(!badTotal.isValid)
            let badCount = MobileMediaPick(title: "Pick", kinds: ["photo"], maxItems: 11, maxItemBytes: 1024, maxTotalBytes: 2048)
            precondition(!badCount.isValid)
            let sampleResult = MobileMediaPickResult(items: [MobileMediaItem(kind: "photo", name: "a.jpg", mediaType: "image/jpeg", size: 10, width: 10, height: 10)])
            for status: MobileFileStatus in [.cancelled, .denied, .unsupported, .failed] {
                let wire = MobileFileResult(status: status, media: sampleResult).wire
                precondition(wire["media"] == nil, "status \(status) must omit media")
            }
            let okWire = MobileFileResult(status: .completed, media: sampleResult).wire
            precondition(okWire["media"] != nil)
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("IMG_0042.HEIC", kind: "photo", mediaType: "image/jpeg", index: 0) == "IMG_0042.jpg")
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("../secret/a.jpg", kind: "photo", mediaType: "image/jpeg", index: 0) == "photo-1.jpg")
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("/tmp/clip.mp4", kind: "video", mediaType: "video/mp4", index: 1) == "video-2.mp4")
        }
        do {
            let workDir = outDir.appendingPathComponent("work", isDirectory: true)
            try FileManager.default.createDirectory(at: workDir, withIntermediateDirectories: true)
            let jpgURL = workDir.appendingPathComponent("rotated.jpg")
            writeTestImage(to: jpgURL, utType: UTType.jpeg.identifier, width: 128, height: 96, orientation: 6, includeMetadata: true)
            let mock = MediaMockBridge(chunkSize: 512)
            let stream = MobileFileStream(mock.bridge, id: "t-photo", directory: workDir.path)
            let req = MobileMediaPick(title: "Photos", kinds: ["photo"], maxItems: 4, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20, maxImageDimension: 64)
            let item = try runOffMain { try MobileMediaPickerPolicy.processMediaFile(at: jpgURL, suggestedName: "rotated.jpg", index: 0, request: req, stream: stream, remainingTotalBytes: req.maxTotalBytes) }
            precondition(item.kind == "photo" && item.mediaType == "image/jpeg" && item.name == "rotated.jpg")
            precondition(item.width == 48 && item.height == 64, "got \(item.width)x\(item.height)")
            precondition(mock.finishedFiles.count == 1)
            let emittedJPEG = mock.finishedFiles[0].data
            assertNoPrivateMetadata(in: emittedJPEG, context: "normalized JPEG")
            try emittedJPEG.write(to: outDir.appendingPathComponent("normalized.jpg"))
            let heicURL = workDir.appendingPathComponent("IMG_0042.HEIC")
            if let supported = CGImageDestinationCopyTypeIdentifiers() as? [String], supported.contains("public.heic") {
                writeTestImage(to: heicURL, utType: "public.heic", width: 80, height: 60, orientation: 1, includeMetadata: true)
                let heicBytes = try Data(contentsOf: heicURL)
                precondition(MobileMediaPickerPolicy.isHEIFPhotoHeader(Array(heicBytes.prefix(64))), "HEIC fixture must have HEIF ftyp")
                precondition(MobileMediaPickerPolicy.sniffMediaType(Array(heicBytes.prefix(64))) == nil, "HEIC must not sniff as wire-valid video/photo")
                let heicMock = MediaMockBridge(chunkSize: 512)
                let heicStream = MobileFileStream(heicMock.bridge, id: "t-heic", directory: workDir.path)
                let heicItem = try runOffMain {
                    try MobileMediaPickerPolicy.processMediaFile(at: heicURL, suggestedName: "IMG_0042.HEIC", index: 0, request: req, stream: heicStream, remainingTotalBytes: req.maxTotalBytes)
                }
                precondition(heicItem.kind == "photo" && heicItem.mediaType == "image/jpeg" && heicItem.name == "IMG_0042.jpg")
                precondition(heicItem.width == 64 && heicItem.height == 48)
                assertNoPrivateMetadata(in: heicMock.finishedFiles[0].data, context: "HEIC->JPEG")
                let videoReq = MobileMediaPick(title: "Videos", kinds: ["video"], maxItems: 2, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20)
                let vidMock = MediaMockBridge(chunkSize: 512)
                let vidStream = MobileFileStream(vidMock.bridge, id: "t-heic-vid", directory: workDir.path)
                var rejected = false
                do {
                    _ = try runOffMain {
                        try MobileMediaPickerPolicy.processMediaFile(at: heicURL, suggestedName: "IMG_0042.HEIC", index: 0, request: videoReq, stream: vidStream, remainingTotalBytes: videoReq.maxTotalBytes)
                    }
                } catch { rejected = true }
                precondition(rejected && vidMock.finishedFiles.isEmpty, "HEIC must fail on video-only request")
            }
            let pngURL = workDir.appendingPathComponent("icon.png")
            writeTestImage(to: pngURL, utType: UTType.png.identifier, width: 32, height: 24, orientation: 1, includeMetadata: true)
            let pngMock = MediaMockBridge(chunkSize: 512)
            let pngStream = MobileFileStream(pngMock.bridge, id: "t-png", directory: workDir.path)
            let pngItem = try runOffMain { try MobileMediaPickerPolicy.processMediaFile(at: pngURL, suggestedName: "icon.png", index: 0, request: req, stream: pngStream, remainingTotalBytes: req.maxTotalBytes) }
            precondition(pngItem.mediaType == "image/png" && pngItem.name == "icon.png" && pngItem.width == 32 && pngItem.height == 24)
            assertNoPrivateMetadata(in: pngMock.finishedFiles[0].data, context: "PNG")
            let noDimReq = MobileMediaPick(title: "No dim cap", kinds: ["photo"], maxItems: 2, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20, maxImageDimension: 0)
            let badFixtures: [(String, [UInt8])] = [("trunc.jpg", [0xFF, 0xD8, 0xFF]),
                ("bad.png", [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0, 0x42, 0x41, 0x44, 0x21]), ("chunkless.webp", Array("RIFF".utf8) + [4, 0, 0, 0] + Array("WEBP".utf8)),
                ("huge.webp", vp8xWebP(width: 16385, height: 16)), ("text.jpg", Array("not an image".utf8)), ]
            for (fname, bytes) in badFixtures {
                let u = workDir.appendingPathComponent(fname)
                try Data(bytes).write(to: u)
                let m = MediaMockBridge(chunkSize: 512)
                let s = MobileFileStream(m.bridge, id: "bad-\(fname)", directory: workDir.path)
                var threw = false
                do {
                    _ = try runOffMain { try MobileMediaPickerPolicy.processMediaFile(at: u, suggestedName: fname, index: 0, request: noDimReq, stream: s, remainingTotalBytes: noDimReq.maxTotalBytes) }
                } catch { threw = true }
                precondition(threw && m.finishedFiles.isEmpty, "must reject invalid photo \(fname) even when maxImageDimension == 0")
            }
            let webpURL = workDir.appendingPathComponent("ok.webp")
            try Data(vp8xWebP(width: 256, height: 128)).write(to: webpURL)
            let webpMock = MediaMockBridge(chunkSize: 16)
            let webpStream = MobileFileStream(webpMock.bridge, id: "t-webp", directory: workDir.path)
            let webpItem = try runOffMain {
                try MobileMediaPickerPolicy.processMediaFile(at: webpURL, suggestedName: "ok.webp", index: 0, request: noDimReq, stream: webpStream, remainingTotalBytes: noDimReq.maxTotalBytes)
            }
            precondition(webpItem.mediaType == "image/webp" && webpItem.width == 256 && webpItem.height == 128 && webpMock.finishedFiles[0].data.count == 30)
            let linkURL = workDir.appendingPathComponent("link.webp")
            try FileManager.default.createSymbolicLink(at: linkURL, withDestinationURL: webpURL)
            let linkMock = MediaMockBridge(chunkSize: 16)
            let linkStream = MobileFileStream(linkMock.bridge, id: "t-link", directory: workDir.path)
            var linkThrew = false
            do {
                _ = try runOffMain { try MobileMediaPickerPolicy.processMediaFile(at: linkURL, suggestedName: "link.webp", index: 0, request: noDimReq, stream: linkStream, remainingTotalBytes: noDimReq.maxTotalBytes) }
            } catch { linkThrew = true }
            precondition(linkThrew && linkMock.finishedFiles.isEmpty, "symlink must be rejected via O_NOFOLLOW")
            var mp4 = ftyp("isom", ["isom", "mp42"])
            mp4.append(contentsOf: [UInt8](repeating: 0x5A, count: 4096))
            let mp4URL = workDir.appendingPathComponent("clip.mp4")
            try Data(mp4).write(to: mp4URL)
            let vidMock = MediaMockBridge(chunkSize: 512)
            let vidStream = MobileFileStream(vidMock.bridge, id: "t-vid", directory: workDir.path)
            let mixed = MobileMediaPick(title: "Mixed", kinds: ["photo", "video"], maxItems: 2, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20)
            let vidItem = try runOffMain {
                try MobileMediaPickerPolicy.processMediaFile(at: mp4URL, suggestedName: "clip.mp4", index: 0, request: mixed, stream: vidStream, remainingTotalBytes: mixed.maxTotalBytes,
                    videoMetadataProber: { _ in MobileMediaVideoMetadata(width: 1280, height: 720, durationMillis: 3100) })
            }
            precondition(vidItem.kind == "video" && vidItem.mediaType == "video/mp4" && vidItem.size == Int64(mp4.count))
            precondition(vidItem.width == 1280 && vidItem.height == 720 && vidItem.durationMillis == 3100)
            precondition(vidMock.writeCalls >= 8 && vidMock.maxObservedChunk <= 512)
            precondition(vidMock.finishedFiles[0].data == Data(mp4))
        }
    }
}
`

const mediaPickerCatalystHarness = `
import UIKit
import CoreGraphics
import ImageIO
import UniformTypeIdentifiers
final class StubMediaPickerPresenter: MobileMediaPickerPresenting {
    var nextAction: ((MobileMediaPick, @escaping ([MobileMediaPickerItem]) -> Void, @escaping () -> Void) -> Void)?
    private(set) var presentCalls = 0
    private(set) var lastRequest: MobileMediaPick?
    func presentMediaPicker(request: MobileMediaPick, from source: UIViewController, onSelect: @escaping ([MobileMediaPickerItem]) -> Void, onCancel: @escaping () -> Void
    ) -> UIViewController? {
        presentCalls += 1
        lastRequest = request
        let vc = UIViewController()
        vc.view.backgroundColor = .systemBackground
        source.present(vc, animated: false, completion: nil)
        DispatchQueue.main.async { self.nextAction?(request, onSelect, onCancel) }
        return vc
    }
}
private final class MediaCatalystSceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    private static var ran = false
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        guard let windowScene = scene as? UIWindowScene else { return }
        let w = UIWindow(windowScene: windowScene)
        w.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window = w
        if !Self.ran {
            Self.ran = true
            RunLoop.main.perform {
                MediaCatalystRunner.run(window: w)
                exit(EXIT_SUCCESS)
            }
        }
    }
}
private final class MediaCatalystAppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: "Default", sessionRole: session.role)
        config.delegateClass = MediaCatalystSceneDelegate.self
        return config
    }
}
@main
enum MediaCatalystRunner {
    private static let pipeLock = NSLock()
    private static let providerQueue = DispatchQueue(label: "test.media.provider", qos: .userInitiated)
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(MediaCatalystAppDelegate.self)) }
    static func expect(_ cond: Bool, _ msg: String) {
        guard cond else {
            FileHandle.standardError.write(Data(("FAIL: " + msg + "\n").utf8))
            exit(EXIT_FAILURE)
        }
    }
    static func wait(_ msg: @autoclosure () -> String, _ ready: () -> Bool) {
        let deadline = Date().addingTimeInterval(15)
        while !ready() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        expect(ready(), msg())
    }
    static func exchange(_ line: String) throws -> String {
        pipeLock.lock()
        defer { pipeLock.unlock() }
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
        guard let reply = readLine() else { throw NSError(domain: "MediaPipe", code: 1) }
        return reply
    }
    static func makePipeStreams() -> GofastrIOSFileStreams {
        func sendStream(_ payload: [String: Any]) throws {
            let data = try JSONSerialization.data(withJSONObject: payload)
            let reply = try exchange("STREAM:" + String(decoding: data, as: UTF8.self))
            let obj = (try? JSONSerialization.jsonObject(with: Data(reply.utf8))) as? [String: Any]
            if let err = obj?["error"] as? String { throw NSError(domain: "StreamBridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
        }
        return GofastrIOSFileStreams(chunkSize: 16 << 10, beginImport: { id, dir, name, mediaType in
                try sendStream(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
            }, writeImport: { id, data in
                try sendStream(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            }, finishImport: { id in
                try sendStream(["op": "finishImport", "id": id])
            }, finishMultiImport: { id in
                try sendStream(["op": "finishMultiImport", "id": id])
            }, readExport: { _ in Data() }, check: { id in
                try sendStream(["op": "check", "id": id])
            }, cancel: { id in
                try? sendStream(["op": "cancel", "id": id])
            }, release: { id in try? sendStream(["op": "release", "id": id]) })
    }
    static func makeHost(presenter: StubMediaPickerPresenter, legacy: Bool = false) -> MobileHost {
        let streams = makePipeStreams()
        let foreground = MobileForegroundCoordinator()
        foreground.mediaPickerPresenter = presenter
        foreground.mediaVideoMetadataProber = { url in
            let name = url.lastPathComponent.lowercased()
            if name.hasSuffix(".mp4") { return MobileMediaVideoMetadata(width: 1920, height: 1080, durationMillis: 4200) }
            if name.hasSuffix(".mov") { return MobileMediaVideoMetadata(width: 0, height: 0, durationMillis: 1500) }
            return nil
        }
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/media" },
            render: { _, _ in "{}" }, dispatch: { _, _, _ in "{}" }, command: { raw in try exchange(legacy ? "LEGACY:" + raw : raw) }, fileStreams: streams)
        let host = MobileHost(backend, foreground: foreground)
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.error == nil { connected = true }
        }
        wait("host connected (legacy=\(legacy))") { connected }
        return host
    }
    static func openScreen(host: MobileHost, window: UIWindow, route: String = "/media") -> NativeScreenController {
        var opened: MobileReply?
        host.open(route) { opened = try? $0.get() }
        wait("opened \(route)") { opened != nil }
        let reply = opened!
        expect(reply.error == nil && reply.screen != nil, "open \(route) succeeded")
        let screen = NativeScreenController(reply.screen!, host: host, reply: reply)
        let nav = UINavigationController(rootViewController: screen)
        window.rootViewController = nav
        window.makeKeyAndVisible()
        screen.loadViewIfNeeded()
        return screen
    }
    static func ephemeralItem(typeID: String, suggestedName: String, filename: String, bytes: Data, delaySeconds: TimeInterval = 0
    ) -> MobileMediaPickerItem {
        MobileMediaPickerItem(registeredTypeIdentifiers: [typeID], suggestedName: suggestedName, conformsToTypeIdentifier: { requested in
                guard let a = UTType(typeID), let b = UTType(requested) else { return false }
                return a.conforms(to: b)
            }, loadFileRepresentation: { _, completion in
                let progress = Progress(totalUnitCount: 1)
                providerQueue.asyncAfter(deadline: .now() + delaySeconds) {
                    if progress.isCancelled {
                        completion(nil, CocoaError(.userCancelled))
                        return
                    }
                    let tempDir = FileManager.default.temporaryDirectory.appendingPathComponent("ephemeral-\(UUID().uuidString)", isDirectory: true)
                    try? FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
                    let fileURL = tempDir.appendingPathComponent(filename)
                    try? bytes.write(to: fileURL)
                    completion(fileURL, nil)
                    try? FileManager.default.removeItem(at: tempDir)
                }
                return progress
            })
    }
    static func makeImageData(utType: String, width: Int, height: Int) -> Data {
        let cs = CGColorSpace(name: CGColorSpace.sRGB)!
        let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0, space: cs, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        ctx.setFillColor(CGColor(srgbRed: 0.8, green: 0.3, blue: 0.2, alpha: 1.0))
        ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        let img = ctx.makeImage()!
        let buf = NSMutableData()
        let dest = CGImageDestinationCreateWithData(buf, utType as CFString, 1, nil)!
        let props: [CFString: Any] = [kCGImagePropertyGPSDictionary: [kCGImagePropertyGPSLatitude: 37.7, kCGImagePropertyGPSLongitude: 122.4],
            kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFMake: "SecretCamera"], kCGImagePropertyExifDictionary: [kCGImagePropertyExifUserComment: "PrivateGPSComment"], ]
        CGImageDestinationAddImage(dest, img, props as CFDictionary)
        expect(CGImageDestinationFinalize(dest), "encoded \(utType)")
        return buf as Data
    }
    static func makeFTYP(_ major: String, _ compat: [String]) -> Data {
        let size = 16 + 4 * compat.count
        var buf = [UInt8](repeating: 0, count: size)
        buf[3] = UInt8(size)
        buf.replaceSubrange(4..<8, with: Array("ftyp".utf8))
        buf.replaceSubrange(8..<12, with: Array(major.utf8))
        for (i, b) in compat.enumerated() {
            buf.replaceSubrange((16 + 4 * i)..<(20 + 4 * i), with: Array(b.utf8))
        }
        return Data(buf)
    }
    static func makeWebM() -> Data {
        let body: [UInt8] = [0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D, ]
        var out: [UInt8] = [0x1A, 0x45, 0xDF, 0xA3, UInt8(0x80 | body.count)]
        out.append(contentsOf: body)
        return Data(out)
    }
    static func runAction(_ screen: NativeScreenController, id: String, host: MobileHost, settled: () -> Bool) {
        screen.perform(id)
        wait("action \(id) settled (cb=\(settled()), active=\(host.foreground.isActive), navBlocked=\(screen.navigationBlocked), presented=\(screen.presentedViewController != nil))") {
            settled() && !host.foreground.isActive && !screen.navigationBlocked
        }
    }
    static func run(window: UIWindow) {
        let mp4URL = URL(fileURLWithPath: CommandLine.arguments[1])
        let mp4Bytes = (try? Data(contentsOf: mp4URL)) ?? Data()
        expect(mp4Bytes.count > 32 * 1024, "loaded multi-chunk MP4 fixture")
        let presenter = StubMediaPickerPresenter()
        let host = makeHost(presenter: presenter)
        expect(host.supportsMediaPick, "modern host negotiates pick-media")
        let screen = openScreen(host: host, window: window)
        let jpgData = makeImageData(utType: UTType.jpeg.identifier, width: 200, height: 100)
        let heicSupported = ((CGImageDestinationCopyTypeIdentifiers() as? [String]) ?? []).contains("public.heic")
        let secondPhotoType = heicSupported ? "public.heic" : UTType.jpeg.identifier
        let secondPhotoData = makeImageData(utType: secondPhotoType, width: 90, height: 60)
        let movData = makeFTYP("qt  ", ["qt  "])
        let webmData = makeWebM()
        var step1Completed = false
        presenter.nextAction = { req, onSelect, _ in
            expect(req.maxItems == 5 && req.allowsPhoto && req.allowsVideo, "mixed request received")
            onSelect([ephemeralItem(typeID: UTType.jpeg.identifier, suggestedName: "vacation.jpg", filename: "vacation.jpg", bytes: jpgData),
                ephemeralItem(typeID: secondPhotoType, suggestedName: "IMG_1001.HEIC", filename: "IMG_1001.HEIC", bytes: secondPhotoData),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "clip.mp4", filename: "clip.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.quickTimeMovie.identifier, suggestedName: "reel.mov", filename: "reel.mov", bytes: movData),
                ephemeralItem(typeID: UTType.movie.identifier, suggestedName: "sample.webm", filename: "sample.webm", bytes: webmData), ])
            step1Completed = true
        }
        runAction(screen, id: "pick-mixed", host: host) { step1Completed }
        wait("mixed announcement settled") { screen.view.accessibilityElements != nil || !host.foreground.isActive }
        var step2Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([ephemeralItem(typeID: UTType.jpeg.identifier, suggestedName: "trunc.jpg", filename: "trunc.jpg", bytes: Data([0xFF, 0xD8, 0xFF])), ])
            step2Done = true
        }
        runAction(screen, id: "pick-nodim", host: host) { step2Done }
        var step3Done = false
        var mp4ChunkA = makeFTYP("isom", ["isom", "mp42"])
        mp4ChunkA.append(Data(repeating: 0x11, count: 55 * 1024))
        var mp4ChunkB = makeFTYP("isom", ["isom", "mp42"])
        mp4ChunkB.append(Data(repeating: 0x22, count: 55 * 1024))
        presenter.nextAction = { _, onSelect, _ in
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "a.mp4", filename: "a.mp4", bytes: mp4ChunkA),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "b.mp4", filename: "b.mp4", bytes: mp4ChunkB), ])
            step3Done = true
        }
        runAction(screen, id: "pick-tight", host: host) { step3Done }
        var step4Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "1.mp4", filename: "1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "2.mp4", filename: "2.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "3.mp4", filename: "3.mp4", bytes: mp4Bytes), ])
            step4Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step4Done }
        var step5Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "fake.mp4", filename: "fake.mp4", bytes: makeFTYP("heic", ["mif1", "heic"])), ])
            step5Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step5Done }
        var step6Done = false
        presenter.nextAction = { _, _, onCancel in
            onCancel()
            step6Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step6Done }
        var step7Started = false
        presenter.nextAction = { _, onSelect, _ in
            step7Started = true
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow1.mp4", filename: "slow1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow2.mp4", filename: "slow2.mp4", bytes: mp4Bytes, delaySeconds: 0.4), ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { host.foreground.suspendFileStreams() }
        }
        runAction(screen, id: "pick-video", host: host) { step7Started }
        var step8Started = false
        presenter.nextAction = { _, onSelect, _ in
            step8Started = true
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow.mp4", filename: "slow.mp4", bytes: mp4Bytes, delaySeconds: 0.4), ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { host.foreground.cancelFileStream(ownedBy: screen) }
        }
        runAction(screen, id: "pick-video", host: host) { step8Started }
        screen.closeSession()
        let protectedScreen = openScreen(host: host, window: window, route: "/protected")
        var step8bStarted = false
        var lockCompleted = false
        presenter.nextAction = { _, onSelect, _ in
            step8bStarted = true
            onSelect([ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "secret1.mp4", filename: "secret1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "secret2.mp4", filename: "secret2.mp4", bytes: mp4Bytes, delaySeconds: 0.4), ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) {
                protectedScreen.retireProtectedScreen()
                host.command(["kind": "lock"]) { _ in lockCompleted = true }
            }
        }
        protectedScreen.perform("pick-video")
        wait("privacy lock retired media pick") { step8bStarted && lockCompleted && !host.foreground.isActive }
        host.closeAppEvents()
        let legacyPresenter = StubMediaPickerPresenter()
        let legacyHost = makeHost(presenter: legacyPresenter, legacy: true)
        expect(!legacyHost.supportsMediaPick, "legacy host must downgrade pick-media")
        let legacyScreen = openScreen(host: legacyHost, window: window)
        var legacyStatus: MobileFileStatus?
        let req = MobileFiles(id: "m", mediaPick: MobileMediaPick(title: "Pick", kinds: ["photo"], maxItems: 1, maxItemBytes: 1024, maxTotalBytes: 1024))
        _ = legacyHost.foreground.show(req, identifier: "legacy-id", from: legacyScreen, fileStreams: legacyHost.backend.fileStreams,
                                       bookmarkStore: legacyHost.bookmarkStore, bookmarksSupported: legacyHost.supportsBookmarks, mediaPickSupported: legacyHost.supportsMediaPick) { res, _ in legacyStatus = res.status }
        expect(legacyStatus == .unsupported, "unnegotiated pick-media must settle unsupported")
        expect(legacyPresenter.presentCalls == 0, "unnegotiated pick-media must never present picker")
        legacyScreen.closeSession()
        legacyHost.closeAppEvents()
    }
}
`

const audioRouteCatalystChecks = `
import UIKit
import AVFoundation
import AVKit
final class StubAsyncRoutePresenter: MobileAudioRoutePickerPresenter {
    var pending: ((MobileAudioRoutePickerOutcome) -> Void)?
    private(set) var presentCalls = 0
    private(set) var cancelCalls = 0
    func presentRoutePicker(completion: @escaping (MobileAudioRoutePickerOutcome) -> Void) {
        presentCalls += 1
        pending = completion
    }
    func cancel() { cancelCalls += 1 }
}
final class AudioRouteCatalystApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = AudioRouteCatalystScene.self
        return configuration
    }
}
final class AudioRouteCatalystScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let win = UIWindow(windowScene: scene as! UIWindowScene)
        window = win
        RunLoop.main.perform {
            do {
                try AudioRouteCatalystChecks.run(window: win)
                exit(EXIT_SUCCESS)
            } catch {
                FileHandle.standardError.write(Data("AudioRouteCatalystChecks error: \(error)\n".utf8))
                exit(EXIT_FAILURE)
            }
        }
    }
}
@main
enum AudioRouteCatalystChecks {
    static func sendGo(_ payload: [String: Any]) throws -> [String: Any] {
        let data = try JSONSerialization.data(withJSONObject: payload)
        FileHandle.standardOutput.write(data)
        FileHandle.standardOutput.write(Data("\n".utf8))
        guard let line = readLine() else { preconditionFailure("EOF from Go runtime") }
        return try JSONSerialization.jsonObject(with: Data(line.utf8)) as! [String: Any]
    }
    static func runRunner(_ runner: GofastrServiceRunner, requestJSON: String) -> [String: Any] {
        var replyJSON: String?
        runner.perform(requestJSON: requestJSON) { replyJSON = $0 }
        let deadline = Date().addingTimeInterval(10)
        while replyJSON == nil && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(replyJSON != nil, "runner did not settle")
        return try! JSONSerialization.jsonObject(with: Data(replyJSON!.utf8)) as! [String: Any]
    }
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(AudioRouteCatalystApp.self)) }
    static func run(window: UIWindow) throws {
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .builtInSpeaker) == .speaker)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .builtInReceiver) == .earpiece)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .headphones, hasWiredHeadsetMic: false) == .wiredHeadphones)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .headphones, hasWiredHeadsetMic: true) == .wiredHeadset)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothA2DP) == .bluetoothA2DP)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothHFP) == .bluetoothSCO)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .bluetoothLE) == .bluetoothLE)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .usbAudio) == .usb)
        precondition(GofastrAudioRouteSnapshot.outputKind(for: .HDMI) == .hdmi)
        for otherPort: AVAudioSession.Port in [.airPlay, .carAudio, .lineOut, .displayPort, .thunderbolt, .fireWire, .PCI, .AVB, .virtual, AVAudioSession.Port(rawValue: "UnknownFuturePort")] {
            precondition(GofastrAudioRouteSnapshot.outputKind(for: otherPort) == .other)
        }
        precondition(GofastrAudioRouteSnapshot.snapshot(outputPorts: []) == nil)
        let wiredHeadsetSnap = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.headphones, .headphones], inputPorts: [.headsetMic])!
        precondition(wiredHeadsetSnap.outputs == [.wiredHeadset] && !wiredHeadsetSnap.bluetoothActive && wiredHeadsetSnap.hasExternalOutput)
        let mixedSnap = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.airPlay, .bluetoothA2DP, .builtInSpeaker, .bluetoothA2DP])!
        precondition(mixedSnap.outputs == [.speaker, .bluetoothA2DP, .other] && mixedSnap.bluetoothActive && mixedSnap.hasExternalOutput)
        _ = GofastrAudioRouteSnapshot.currentRoute()
        precondition(!GofastrServiceRunner.microphoneRecordingAvailable)
        precondition(GofastrServiceRunner.capabilities()["audio/v1"] == "unavailable")
        precondition(GofastrServiceRunner.nativeCapabilities()["audio/v1"] == "available")
        func waitUntil(timeout: TimeInterval = 5, _ condition: () -> Bool) -> Bool {
            let deadline = Date().addingTimeInterval(timeout)
            while !condition() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
            return condition()
        }
        let detachedVC = UIViewController()
        _ = detachedVC.view
        var detachedOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: detachedVC, isForegroundActive: { true }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { detachedOutcome = $0 }
        if case .cancelled = detachedOutcome {} else { preconditionFailure("detached presenter should cancel: \(String(describing: detachedOutcome))") }
        precondition(detachedVC.presentedViewController == nil)
        let vc = UIViewController()
        window.rootViewController = vc
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window.isHidden = false
        window.layoutIfNeeded()
        _ = vc.view
        var inactiveOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { false }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { inactiveOutcome = $0 }
        if case .cancelled = inactiveOutcome {} else { preconditionFailure("inactive presenter should cancel") }
        precondition(vc.presentedViewController == nil)
        if window.windowScene?.activationState != .foregroundActive {
            var inactiveSceneOutcome: MobileAudioRoutePickerOutcome?
            GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: true, animated: false)
                .presentRoutePicker { inactiveSceneOutcome = $0 }
            if case .cancelled = inactiveSceneOutcome {} else { preconditionFailure("inactive windowScene should cancel") }
            precondition(vc.presentedViewController == nil)
        }
        let blockingModal = UIViewController()
        vc.present(blockingModal, animated: false)
        precondition(waitUntil { vc.presentedViewController === blockingModal }, "blocking modal did not present")
        var blockedOutcome: MobileAudioRoutePickerOutcome?
        GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false, animated: false)
            .presentRoutePicker { blockedOutcome = $0 }
        if case .cancelled = blockedOutcome {} else { preconditionFailure("modal-blocked presenter should cancel") }
        precondition(vc.presentedViewController === blockingModal)
        blockingModal.dismiss(animated: false)
        precondition(waitUntil { vc.presentedViewController == nil }, "blocking modal did not dismiss")
        let speakerRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.builtInSpeaker])!
        let stubPickerRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.bluetoothA2DP])!
        let wiredRoute = GofastrAudioRouteSnapshot.snapshot(outputPorts: [.headphones])!
        var currentStubRoute: MobileAudioRoute? = speakerRoute
        var routeReads = 0
        var doneOutcomes: [MobileAudioRoutePickerOutcome] = []
        let donePicker = AVRoutePickerView(frame: .zero)
        let donePresenter = GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false,
            makeRoutePickerView: { donePicker }, readCurrentRoute: { routeReads += 1; return currentStubRoute }, animated: false)
        donePresenter.presentRoutePicker { doneOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Audio output sheet did not present")
        guard let doneNav = vc.presentedViewController as? UINavigationController, let doneSheet = doneNav.viewControllers.first as? MobileAudioRoutePickerController else {
            preconditionFailure("expected UINavigationController wrapping MobileAudioRoutePickerController")
        }
        precondition(doneOutcomes.isEmpty, "sheet must wait for user interaction before settling")
        precondition(doneSheet.title == "Audio output")
        precondition(doneSheet.navigationItem.leftBarButtonItem?.title == "Cancel")
        precondition(doneSheet.navigationItem.leftBarButtonItem?.accessibilityIdentifier == "native.audio.route.cancel")
        precondition(doneSheet.navigationItem.rightBarButtonItem?.title == "Done")
        precondition(doneSheet.navigationItem.rightBarButtonItem?.accessibilityIdentifier == "native.audio.route.done")
        precondition(doneSheet.statusLabel.accessibilityIdentifier == "native.audio.route.status")
        precondition(doneSheet.statusLabel.text == "Current output: speaker")
        precondition(doneSheet.instructionLabel.text == "Tap the route button to choose an audio output device, then tap Done.")
        precondition(doneSheet.routePickerView === donePicker)
        precondition(donePicker.alpha == 1.0 && !donePicker.isHidden && donePicker.isUserInteractionEnabled)
        precondition(!donePicker.accessibilityElementsHidden)
        precondition(donePicker.accessibilityIdentifier == "native.audio.route.picker")
        precondition(donePicker.accessibilityLabel == "Choose audio output")
        precondition(!donePicker.prioritizesVideoDevices)
        precondition(donePicker.delegate === doneSheet)
        precondition(doneNav.presentationController?.delegate === doneSheet)
        doneSheet.view.frame = CGRect(x: 0, y: 0, width: 390, height: 420)
        doneSheet.view.setNeedsLayout()
        doneSheet.view.layoutIfNeeded()
        precondition(donePicker.frame.width >= 44 && donePicker.frame.height >= 44, "route picker touch target must be >= 44x44 pt, got \(donePicker.frame)")
        NotificationCenter.default.post(name: UIApplication.willResignActiveNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)
        currentStubRoute = stubPickerRoute
        NotificationCenter.default.post(name: AVAudioSession.routeChangeNotification, object: nil)
        precondition(waitUntil { doneSheet.statusLabel.text == "Current output: bluetooth-a2dp" }, "status label did not update on routeChangeNotification")
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)
        currentStubRoute = wiredRoute
        doneSheet.routePickerViewDidEndPresentingRoutes(donePicker)
        precondition(doneSheet.statusLabel.text == "Current output: wired-headphones")
        precondition(doneOutcomes.isEmpty && vc.presentedViewController === doneNav)
        let readsBeforeDone = routeReads
        doneSheet.completeSelection()
        doneSheet.completeSelection()
        doneSheet.cancelSelection()
        donePresenter.cancel()
        precondition(waitUntil { doneOutcomes.count == 1 && vc.presentedViewController == nil }, "Done did not dismiss and settle once")
        precondition(doneOutcomes == [.handedOff(wiredRoute)] && routeReads == readsBeforeDone + 1)
        precondition(donePicker.delegate == nil && doneNav.presentationController?.delegate == nil)
        var cancelOutcomes: [MobileAudioRoutePickerOutcome] = []
        let cancelPicker = AVRoutePickerView(frame: .zero)
        let cancelPresenter = GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false,
            makeRoutePickerView: { cancelPicker }, readCurrentRoute: { speakerRoute }, animated: false)
        cancelPresenter.presentRoutePicker { cancelOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Cancel test sheet did not present")
        let cancelNav = vc.presentedViewController as! UINavigationController
        let cancelSheet = cancelNav.viewControllers.first as! MobileAudioRoutePickerController
        cancelSheet.cancelSelection()
        cancelSheet.completeSelection()
        precondition(waitUntil { cancelOutcomes.count == 1 && vc.presentedViewController == nil }, "Cancel did not dismiss and settle once")
        precondition(cancelOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(cancelPicker.delegate == nil)
        var swipeOutcomes: [MobileAudioRoutePickerOutcome] = []
        let swipePicker = AVRoutePickerView(frame: .zero)
        let swipePresenter = GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false,
            makeRoutePickerView: { swipePicker }, readCurrentRoute: { speakerRoute }, animated: false)
        swipePresenter.presentRoutePicker { swipeOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Swipe test sheet did not present")
        let swipeNav = vc.presentedViewController as! UINavigationController
        let swipeSheet = swipeNav.viewControllers.first as! MobileAudioRoutePickerController
        let swipePresentationController = swipeNav.presentationController!
        swipeNav.dismiss(animated: false)
        precondition(waitUntil { vc.presentedViewController == nil }, "Swipe test sheet did not dismiss")
        swipeSheet.presentationControllerDidDismiss(swipePresentationController)
        swipeSheet.presentationControllerDidDismiss(swipePresentationController)
        swipePresenter.cancel()
        precondition(swipeOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(swipePicker.delegate == nil)
        var bgReads = 0
        var bgOutcomes: [MobileAudioRoutePickerOutcome] = []
        let bgPicker = AVRoutePickerView(frame: .zero)
        let bgPresenter = GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false,
            makeRoutePickerView: { bgPicker }, readCurrentRoute: { bgReads += 1; return speakerRoute }, animated: false)
        bgPresenter.presentRoutePicker { bgOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Background test sheet did not present")
        let bgReadsBeforeNotification = bgReads
        NotificationCenter.default.post(name: UIApplication.didEnterBackgroundNotification, object: nil)
        precondition(waitUntil { bgOutcomes.count == 1 && vc.presentedViewController == nil }, "Backgrounding did not dismiss and settle once")
        precondition(bgOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(bgPicker.delegate == nil)
        NotificationCenter.default.post(name: AVAudioSession.routeChangeNotification, object: nil)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(bgReads == bgReadsBeforeNotification, "routeChangeNotification observer leaked after dismissal")
        var lockOutcomes: [MobileAudioRoutePickerOutcome] = []
        let lockPicker = AVRoutePickerView(frame: .zero)
        let lockPresenter = GofastrAudioRoutePickerPresenter(presenter: vc, isForegroundActive: { true }, requireForegroundActiveScene: false,
            makeRoutePickerView: { lockPicker }, readCurrentRoute: { speakerRoute }, animated: false)
        lockPresenter.presentRoutePicker { lockOutcomes.append($0) }
        precondition(waitUntil { vc.presentedViewController != nil }, "Privacy-lock test sheet did not present")
        lockPresenter.cancel()
        lockPresenter.cancel()
        precondition(waitUntil { lockOutcomes.count == 1 && vc.presentedViewController == nil }, "External cancel() did not dismiss and settle once")
        precondition(lockOutcomes == [.cancelled("Audio route selection was cancelled.")])
        precondition(lockPicker.delegate == nil)
        let webViewRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: false, admittedAction: true, isForegroundActive: { true })
        let webViewReply = runRunner(webViewRunner, requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#)
        precondition(webViewReply["status"] as? String == "unsupported" && webViewReply["audioRoute"] == nil)
        let downgradedRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: true, isForegroundActive: { true }, allowAudioRouteSelection: false)
        let downgradedReply = runRunner(downgradedRunner, requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#)
        precondition(downgradedReply["status"] as? String == "unsupported" && downgradedReply["audioRoute"] == nil)
        let recordRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: true, isForegroundActive: { true })
        let recordReply = runRunner(recordRunner, requestJSON: #"{"id":"rec","audio":{"title":"Voice note"}}"#)
        precondition(recordReply["status"] as? String == "unsupported")
        let asyncPresenter = StubAsyncRoutePresenter()
        let slotRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: true, isForegroundActive: { true }, audioRoutePickerPresenterFactory: { _ in asyncPresenter })
        var firstOutcomes: [String] = []
        slotRunner.perform(requestJSON: #"{"id":"route","audioRoute":{"mode":"system-picker"}}"#) { firstOutcomes.append($0) }
        let waitPresent = Date().addingTimeInterval(5)
        while asyncPresenter.presentCalls == 0 && Date() < waitPresent { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(asyncPresenter.presentCalls == 1)
        let busyReply = runRunner(slotRunner, requestJSON: #"{"id":"route-2","audioRoute":{"mode":"system-picker"}}"#)
        precondition(busyReply["status"] as? String == "failed")
        slotRunner.cancel()
        let waitCancel = Date().addingTimeInterval(5)
        while firstOutcomes.isEmpty && Date() < waitCancel { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        asyncPresenter.pending?(.handedOff(stubPickerRoute))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(asyncPresenter.cancelCalls == 1)
        precondition(firstOutcomes.count == 1)
        let cancelledObj = try JSONSerialization.jsonObject(with: Data(firstOutcomes[0].utf8)) as! [String: Any]
        precondition(cancelledObj["status"] as? String == "cancelled" && cancelledObj["audioRoute"] == nil)
        let hello = try sendGo(["version": 1, "kind": "hello", "hello": ["minimum": 1, "maximum": 1, "renderer": "uikit", "capabilities": [
                    "navigation/v1": "available", "editor/v1": "available", "audio/v1": "available"], "operations": ["audio/v1": ["select-route"]]]])
        let connection = hello["connection"] as! String
        let contract = hello["contract"] as! [String: Any]
        let acceptedOps = (contract["operations"] as! [String: [String]])["audio/v1"]!
        precondition(acceptedOps == ["select-route"])
        let opened = try sendGo(["version": 1, "kind": "open", "connection": connection, "route": "/player"])
        let instance = opened["instance"] as! String
        _ = try sendGo(["version": 1, "kind": "action", "connection": connection, "instance": instance, "revision": 1, "requestId": "rec-1", "action": "record", "values": ["notes": "draft"]])
        let recComplete = try sendGo(["version": 1, "kind": "complete", "connection": connection, "instance": instance, "revision": 1, "requestId": "rec-1", "values": ["notes": "draft"]])
        precondition((recComplete["error"] as? [String: Any])?["code"] as? String == "unsupported")
        _ = try sendGo(["version": 1, "kind": "action", "connection": connection, "instance": instance, "revision": 1, "requestId": "route-1", "action": "output", "values": ["notes": "draft"]])
        let routeComplete = try sendGo(["version": 1, "kind": "complete", "connection": connection, "instance": instance, "revision": 1, "requestId": "route-1", "values": ["notes": "draft"]])
        let serviceID = routeComplete["serviceId"] as! String
        let response = routeComplete["response"] as! [String: Any]
        let serviceObj = response["service"] as! [String: Any]
        let serviceJSON = String(decoding: try JSONSerialization.data(withJSONObject: serviceObj), as: UTF8.self)
        var e2eRoute = speakerRoute
        let e2eRunner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true,
            admittedAction: true, isForegroundActive: { true }, allowAudioRouteSelection: true, audioRoutePickerPresenterFactory: { hostPresenter in
                GofastrAudioRoutePickerPresenter(presenter: hostPresenter, isForegroundActive: { true }, requireForegroundActiveScene: false, readCurrentRoute: { e2eRoute }, animated: false)
            })
        var runnerReplyJSON: String?
        e2eRunner.perform(requestJSON: serviceJSON) { runnerReplyJSON = $0 }
        precondition(waitUntil { vc.presentedViewController != nil }, "E2E Audio output sheet did not present")
        let e2eNav = vc.presentedViewController as! UINavigationController
        let e2eSheet = e2eNav.viewControllers.first as! MobileAudioRoutePickerController
        e2eRoute = stubPickerRoute
        e2eSheet.completeSelection()
        precondition(waitUntil { runnerReplyJSON != nil && vc.presentedViewController == nil }, "E2E Audio output sheet did not settle")
        let runnerResult = try JSONSerialization.jsonObject(with: Data(runnerReplyJSON!.utf8)) as! [String: Any]
        precondition(runnerResult["status"] as? String == "completed")
        let settled = try sendGo(["version": 1, "kind": "service-result", "connection": connection, "instance": instance,
            "revision": 2, "requestId": "route-done", "serviceId": serviceID, "values": ["notes": "newer draft"], "serviceResult": runnerResult])
        precondition(settled["error"] == nil)
        let done = try sendGo(["version": 1, "kind": "complete", "connection": connection, "instance": instance, "revision": 2, "requestId": "route-done", "values": ["notes": "newer draft"]])
        precondition(done["error"] == nil)
        let doneResponse = done["response"] as! [String: Any]
        precondition(doneResponse["announcement"] as? String == "Audio output picker opened.")
        let doneEditor = done["editor"] as! [String: Any]
        precondition(doneEditor["dirty"] as? Bool == true)
        precondition((doneEditor["values"] as? [String: String])?["notes"] == "newer draft")
    }
}
`

const photoChecks = `
import Foundation
import CoreGraphics
import ImageIO
import UniformTypeIdentifiers
private final class PhotoBackgroundResult<Value> {
    var result: Result<Value, Error>?
}
@main
enum PhotoChecks {
    static func background<Value>(_ body: @escaping () throws -> Value) throws -> Value {
        let semaphore = DispatchSemaphore(value: 0)
        let result = PhotoBackgroundResult<Value>()
        DispatchQueue.global(qos: .userInitiated).async {
            result.result = Result(catching: body)
            semaphore.signal()
        }
        semaphore.wait()
        return try result.result!.get()
    }
    static func expectFailure(_ status: MobileFileStatus, _ body: () throws -> Void) {
        do { try body(); preconditionFailure("unexpected photo success") }
        catch { precondition(MobilePhotoAccess.status(for: error) == status, "unexpected photo error: \(error)") }
    }
    static func fixture(noise: Bool = false) -> CGImage {
        let width = noise ? 960 : 96
        let height = noise ? 640 : 48
        let context = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
                                space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        if noise {
            let pixels = context.data!.assumingMemoryBound(to: UInt8.self)
            var seed: UInt32 = 42
            for index in 0..<(width * height) {
                for channel in 0..<3 {
                    seed = seed &* 1664525 &+ 1013904223
                    pixels[index * 4 + channel] = UInt8(seed >> 24)
                }
                pixels[index * 4 + 3] = 255
            }
        } else {
            let colors: [[CGFloat]] = [[1, 0, 0, 1], [0, 1, 0, 1], [0, 0, 1, 1], [1, 1, 0, 1]]
            for index in 0..<4 {
                context.setFillColor(CGColor(colorSpace: CGColorSpace(name: CGColorSpace.sRGB)!, components: colors[index])!)
                context.fill(CGRect(x: (index % 2) * width / 2, y: (index / 2) * height / 2, width: width / 2, height: height / 2))
            }
        }
        return context.makeImage()!
    }
    static func encoded(_ image: CGImage, orientation: CGImagePropertyOrientation = .up) -> Data {
        let bytes = NSMutableData()
        let destination = CGImageDestinationCreateWithData(bytes, UTType.tiff.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(destination, image, [kCGImagePropertyOrientation: orientation.rawValue,
            kCGImagePropertyGPSDictionary: [kCGImagePropertyGPSLatitude: 37.4, kCGImagePropertyGPSLongitude: 122.1], kCGImagePropertyExifDictionary: [kCGImagePropertyExifUserComment: "private original comment"],
            kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFMake: "private original device"]
        ] as CFDictionary)
        precondition(CGImageDestinationFinalize(destination))
        return bytes as Data
    }
    static func corners(_ image: CGImage) -> [Int] {
        let context = CGContext(data: nil, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: image.width * 4,
                                space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
        context.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
        let bytes = context.data!.assumingMemoryBound(to: UInt8.self)
        return [(1, 1), (3, 1), (1, 3), (3, 3)].map { horizontal, vertical in
            let offset = ((vertical * image.height / 4) * image.width + horizontal * image.width / 4) * 4
            return (bytes[offset] > 127 ? 4 : 0) + (bytes[offset + 1] > 127 ? 2 : 0) + (bytes[offset + 2] > 127 ? 1 : 0)
        }
    }
    static func inspect(_ file: MobileFilePayload, photo: MobilePhoto) -> CGImage {
        precondition(file.mediaType == "image/jpeg" && ["jpg", "jpeg"].contains((file.name as NSString).pathExtension))
        let bytes = Data(base64Encoded: file.data)!
        precondition(bytes.count <= photo.maxBytes && bytes.prefix(2) == Data([255, 216]) && bytes.suffix(2) == Data([255, 217]))
        let source = CGImageSourceCreateWithData(bytes as CFData, nil)!
        precondition(CGImageSourceGetType(source) as String? == UTType.jpeg.identifier)
        let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, nil)! as NSDictionary
        precondition(properties[kCGImagePropertyGPSDictionary] == nil)
        let exif = properties[kCGImagePropertyExifDictionary] as? NSDictionary
        precondition(exif?[kCGImagePropertyExifUserComment] == nil)
        let tiff = properties[kCGImagePropertyTIFFDictionary] as? NSDictionary
        precondition(tiff?[kCGImagePropertyTIFFMake] == nil)
        precondition((properties[kCGImagePropertyOrientation] as? Int ?? 1) == 1)
        let image = CGImageSourceCreateImageAtIndex(source, 0, nil)!
        precondition(image.width > 0 && image.height > 0 && max(image.width, image.height) <= photo.maxDimension)
        return image
    }
    static func main() throws {
        let decoder = JSONDecoder()
        let photoJSON = #"{"id":"declared-continuation","photo":{"title":"Choose photo","source":"library","maxBytes":1048576,"maxDimension":2048}}"#
        let request = try decoder.decode(MobileFiles.self, from: Data(photoJSON.utf8))
        precondition(request.isValid && request.pick == nil && request.export == nil && request.photo?.source == .library)
        for oldJSON in [#"{"id":"old","pick":{"title":"Import","maxBytes":0}}"#, #"{"id":"old","export":{"name":"a.txt","mediaType":"text/plain","data":""}}"#] {
            let old = try decoder.decode(MobileFiles.self, from: Data(oldJSON.utf8))
            precondition(old.isValid && old.photo == nil)
        }
        for fields in [#""pick":{"title":"Import","maxBytes":1}"#, #""export":{"name":"x","mediaType":"text/plain","data":""}"#, #""pick":{"title":"Import","maxBytes":1},"export":{"name":"x","mediaType":"text/plain","data":""}"#] {
            let multiple = photoJSON.dropLast() + "," + fields + "}"
            let decoded = try decoder.decode(MobileFiles.self, from: Data(multiple.utf8))
            precondition(!decoded.isValid)
        }
        for invalidJSON in [#"{"id":"empty"}"#, photoJSON.replacingOccurrences(of: "1048576", with: "0"), photoJSON.replacingOccurrences(of: "1048576", with: "1048577"), photoJSON.replacingOccurrences(of: "2048", with: "0"), photoJSON.replacingOccurrences(of: "2048", with: "2049")] {
            let decoded = try decoder.decode(MobileFiles.self, from: Data(invalidJSON.utf8))
            precondition(!decoded.isValid)
        }
        for invalidJSON in [photoJSON.replacingOccurrences(of: "library", with: "unknown"), photoJSON.replacingOccurrences(of: "1048576", with: "1.5"), photoJSON.replacingOccurrences(of: #","maxDimension":2048"#, with: "")] {
            precondition(invalidJSON != photoJSON)
            precondition((try? decoder.decode(MobileFiles.self, from: Data(invalidJSON.utf8))) == nil)
        }
        let photo = MobilePhoto(title: "Choose", source: .library, maxBytes: 100_000, maxDimension: 72)
        let original = encoded(fixture())
        let originalSource = CGImageSourceCreateWithData(original as CFData, nil)!
        let originalProperties = CGImageSourceCopyPropertiesAtIndex(originalSource, 0, nil)! as NSDictionary
        precondition(originalProperties[kCGImagePropertyGPSDictionary] != nil && originalProperties[kCGImagePropertyExifDictionary] != nil)
        let file = try background { try MobilePhotoAccess.jpeg(original, photo: photo, work: MobilePhotoWork()) }
        let decoded = inspect(file, photo: photo)
        precondition(decoded.width == 72 && decoded.height == 36)
        try Data(base64Encoded: file.data)!.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
        let jpeg = Data(base64Encoded: file.data)!
        let reencoded = try background { try MobilePhotoAccess.jpeg(jpeg, photo: photo, work: MobilePhotoWork()) }
        _ = inspect(reencoded, photo: photo)
        expectFailure(.failed) { _ = try background { try MobilePhotoAccess.jpeg(Data(jpeg.prefix(jpeg.count / 2)), photo: photo, work: MobilePhotoWork()) } }
        let wire = MobileFileResult(status: .completed, file: file).wire
        precondition(Set((wire["file"] as! [String: String]).keys) == Set(["name", "mediaType", "data"]))
        for status: MobileFileStatus in [.cancelled, .denied, .unsupported, .failed] {
            precondition(MobileFileResult(status: status, file: file).wire["file"] == nil)
        }
        for orientation in [CGImagePropertyOrientation.up, .upMirrored, .down, .downMirrored, .leftMirrored, .right, .rightMirrored, .left] {
            let image = fixture()
            let bytes = encoded(image, orientation: orientation)
            let camera = MobilePhoto(title: "Capture", source: .camera, maxBytes: 100_000, maxDimension: 72)
            let library = try background { try MobilePhotoAccess.jpeg(bytes, photo: photo, work: MobilePhotoWork()) }
            let capture = try background { try MobilePhotoAccess.jpeg(image, orientation: orientation, photo: camera, work: MobilePhotoWork()) }
            let expected = inspect(library, photo: photo)
            let actual = inspect(capture, photo: camera)
            let rotated = [.left, .leftMirrored, .right, .rightMirrored].contains(orientation)
            precondition(expected.width == (rotated ? 36 : 72) && expected.height == (rotated ? 72 : 36))
            precondition(actual.width == expected.width && actual.height == expected.height && corners(actual) == corners(expected), "orientation \(orientation.rawValue)")
        }
        let small = MobilePhoto(title: "Small", source: .library, maxBytes: 1200, maxDimension: 512)
        let noisy = encoded(fixture(noise: true))
        let reduced = try background { try MobilePhotoAccess.jpeg(noisy, photo: small, work: MobilePhotoWork()) }
        _ = inspect(reduced, photo: small)
        let minimal = MobilePhoto(title: "Tiny", source: .library, maxBytes: 4096, maxDimension: 1)
        let onePixel = try background { try MobilePhotoAccess.jpeg(original, photo: minimal, work: MobilePhotoWork()) }
        let pixel = inspect(onePixel, photo: minimal)
        precondition(pixel.width == 1 && pixel.height == 1)
        let impossible = MobilePhoto(title: "Impossible", source: .camera, maxBytes: 1, maxDimension: 72)
        expectFailure(.failed) { _ = try background { try MobilePhotoAccess.jpeg(original, photo: impossible, work: MobilePhotoWork()) } }
        for bad in [Data(), Data("not an image".utf8), Data([255, 216, 255, 217]), Data(repeating: 0, count: MobilePhotoAccess.maximumOriginalBytes + 1)] {
            expectFailure(.failed) { _ = try background { try MobilePhotoAccess.jpeg(bad, photo: photo, work: MobilePhotoWork()) } }
        }
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("photo-check-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let url = directory.appendingPathComponent("original.tiff")
        try original.write(to: url)
        let read = try background { try MobilePhotoAccess.readOriginal(url, work: MobilePhotoWork()) }
        precondition(read == original)
        let link = directory.appendingPathComponent("symlink.tiff")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: url)
        expectFailure(.unsupported) { _ = try background { try MobilePhotoAccess.readOriginal(link, work: MobilePhotoWork()) } }
        expectFailure(.unsupported) { _ = try background { try MobilePhotoAccess.readOriginal(directory, work: MobilePhotoWork()) } }
        expectFailure(.failed) { _ = try background { try MobilePhotoAccess.readOriginal(URL(string: "https://example.invalid/image.jpg")!, work: MobilePhotoWork()) } }
        let handle = try FileHandle(forWritingTo: url)
        try handle.truncate(atOffset: UInt64(MobilePhotoAccess.maximumOriginalBytes))
        try handle.close()
        let largest = try background { try MobilePhotoAccess.readOriginal(url, work: MobilePhotoWork()) }
        precondition(largest.count == MobilePhotoAccess.maximumOriginalBytes)
        let oversized = try FileHandle(forWritingTo: url)
        try oversized.truncate(atOffset: UInt64(MobilePhotoAccess.maximumOriginalBytes + 1))
        try oversized.close()
        expectFailure(.failed) { _ = try background { try MobilePhotoAccess.readOriginal(url, work: MobilePhotoWork()) } }
        try Data().write(to: url)
        expectFailure(.failed) { _ = try background { try MobilePhotoAccess.readOriginal(url, work: MobilePhotoWork()) } }
        let work = MobilePhotoWork()
        try work.check()
        work.cancel()
        work.cancel()
        expectFailure(.cancelled) { try work.check() }
        expectFailure(.cancelled) { _ = try background { try MobilePhotoAccess.jpeg(original, photo: photo, work: work) } }
        expectFailure(.cancelled) { _ = try background { try MobilePhotoAccess.readOriginal(url, work: work) } }
        precondition(MobilePhotoAccess.status(for: NSError(domain: NSCocoaErrorDomain, code: CocoaError.fileReadNoPermission.rawValue)) == .denied)
        precondition(MobilePhotoAccess.status(for: NSError(domain: "provider", code: 1, userInfo: [NSUnderlyingErrorKey: CocoaError(.userCancelled)])) == .cancelled)
        precondition(MobilePhotoAccess.status(for: URLError(.cancelled)) == .cancelled)
        for events in [["select", "complete", "dismiss", "cancel"], ["select", "dismiss", "complete", "cancel"], ["cancel", "select", "dismiss", "complete"], ["finish", "select", "complete", "dismiss"]] {
            var state = MobileFileTaskState()
            precondition(state.present())
            var submissions = 0
            for event in events {
                switch event {
                case "select": _ = state.receive()
                case "cancel": if state.receive() && state.report() { submissions += 1 }
                case "dismiss": if state.report() { submissions += 1 }
                case "complete": if state.phase == .reading && state.report() { submissions += 1 }
                case "finish": state.finish()
                default: preconditionFailure()
                }
            }
            precondition(submissions == (events.first == "finish" ? 0 : 1))
        }
    }
}
`

const speechPolicyUIKitChecks = `
import UIKit
import Speech
@main enum Checks {
    static func main() throws {
        let provider = GofastrSpeechProvider()
        for local in [false, true] {
            let buffer = GofastrSpeechProvider.recognitionRequest(onDevice: local)
            precondition(buffer.requiresOnDeviceRecognition == local)
        }
        let unavailable = MobileSpeechRequest(operation: .speak, text: "private", language: "fr-CA", policy: .requireOnDevice)
        precondition(!provider.supportsOnDevice(unavailable))
        for local in [true, false] {
            do {
                try provider.start(unavailable, onDevice: local) { _ in preconditionFailure() }
                preconditionFailure("sent text without a verified local voice")
            } catch MobileServiceFailure.unsupported {}
        }
        let presenter = UIViewController()
        let runner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, admittedAction: true)
        for operation in ["recognition-status", "synthesis-status"] {
            var result: String?
            let json = #"{"id":"check","speech":{"operation":"\#(operation)","language":"fr-CA"}}"#
            runner.perform(requestJSON: json) { result = $0 }
            let end = Date().addingTimeInterval(10)
            while result == nil && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
            precondition(presenter.presentedViewController == nil)
            FileHandle.standardOutput.write(Data((result! + "\n").utf8))
            _ = readLine()
        }
    }
}
`

const deviceSpeechChecks = `
import Foundation
final class SpeechProvider: MobileSpeechProviding {
    var mic = MobileSpeechAuthorization.undetermined
    var speech = MobileSpeechAuthorization.undetermined
    var requests: [MobileSpeechPermission] = []
    var pending: ((MobileSpeechAuthorization) -> Void)?
    var event: ((MobileSpeechEvent) -> Void)?
    var startCount = 0
    var localAvailable = false
    var routes: [Bool] = []
    var probes = 0
    var endCount = 0
    var stopCount = 0
    func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization { permission == .microphone ? mic : speech }
    func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void) {
        requests.append(permission)
        pending = completion
    }
    func answer(_ authorization: MobileSpeechAuthorization) {
        if requests.last == .microphone { mic = authorization }
        else { speech = authorization }
        let callback = pending
        pending = nil
        callback?(authorization)
    }
    func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool { probes += 1; return localAvailable }
    func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws {
        routes.append(onDevice)
        startCount += 1
        self.event = event
    }
    func endInput() { endCount += 1 }
    func stop() {
        stopCount += 1
        event?(.cancelled) // Some providers call back synchronously while stopping.
    }
}
final class Operation {
    let provider = SpeechProvider()
    var active = true
    var result: MobileServiceResult?
    var count = 0
    lazy var session = MobileSpeechSession(request, provider: provider, isActive: { [weak self] in self?.active == true }, update: { _ in }, completion: { [weak self] result in
            guard let self else { preconditionFailure("lost operation") }
            precondition(self.provider.stopCount == 1, "settled before releasing provider")
            self.result = result
            self.count += 1
        })
    let request: MobileSpeechRequest
    init(_ request: MobileSpeechRequest) { self.request = request }
    func expect(_ status: String) {
        precondition(count == 1 && result?.status == status && session.phase == .finished)
        if status != "completed" { precondition(result?.wire["transcript"] == nil) }
    }
}
@main struct Checks {
    static func main() throws {
        let decoder = JSONDecoder()
        let requests = try decoder.decode([MobileServiceRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for request in requests { try request.validate() }
        let roundTrip = try decoder.decode([MobileServiceRequest].self, from: JSONEncoder().encode(requests))
        precondition(roundTrip[0].network?.operation == "status" && roundTrip[4].speech?.text == "Hello")
        for invalid in [#"{"id":"bad","network":{"operation":"subscribe"}}"#, #"{"id":"bad","speech":{"operation":"speak","text":" "}}"#, #"{"id":"bad","speech":{"operation":"speak","text":"hi\u0000"}}"#,
            #"{"id":"bad","speech":{"operation":"recognize","language":"en_US"}}"#, #"{"id":"bad","speech":{"operation":"recognize","text":"extra"}}"#,
            #"{"id":"bad","speech":{"operation":"recognize"},"deviceInfo":{"operation":"battery"}}"#
        ] {
            let request = try decoder.decode(MobileServiceRequest.self, from: Data(invalid.utf8))
            precondition((try? request.validate()) == nil)
        }
        let disconnected = MobileNetworkResult(connected: false, transport: "wifi", expensive: true)
        precondition(disconnected.transport == "none" && !disconnected.metered && !disconnected.validationUnknown)
        let charged = MobileDeviceInfoResult.Battery(fraction: 0.417, state: .charging, powerSave: false)
        precondition(charged.levelKnown && charged.level == 42 && charged.powerSource == "unknown")
        let unplugged = MobileDeviceInfoResult.Battery(fraction: 0, state: .discharging, powerSave: true)
        precondition(unplugged.levelKnown && unplugged.level == 0 && unplugged.powerSource == "none")
        let info = MobileDeviceInfoResult.Info(model: "iPhone", osVersion: "16.0", locale: "en-US", appVersion: "1.0")
        let invalidLocale = MobileDeviceInfoResult.Info(model: "iPhone", osVersion: "16.0", locale: "invalid_locale", appVersion: "1.0")
        precondition(invalidLocale.locale == "und")
        let dictate = roundTrip[3].speech!
        let speak = roundTrip[4].speech!
        for original in [dictate, speak] {
            for policy: MobileSpeechRequest.Policy? in [nil, .default, .preferOnDevice, .requireOnDevice] {
                for local in [false, true] {
                    var request = original
                    request.policy = policy
                    let operation = Operation(try decoder.decode(MobileSpeechRequest.self, from: JSONEncoder().encode(request)))
                    operation.provider.localAvailable = local
                    if policy == nil {
                        do {
                            try operation.request.validate()
                            preconditionFailure("UIKit speech requires an explicit policy")
                        } catch MobileServiceFailure.unsupported {}
                        operation.session.begin()
                        operation.expect("unsupported")
                        precondition(operation.provider.requests.isEmpty && operation.provider.routes.isEmpty)
                        precondition(operation.provider.probes == 0)
                        continue
                    }
                    try operation.request.validate()
                    operation.provider.mic = .granted
                    operation.provider.speech = .granted
                    operation.session.begin()
                    let optedIn = policy == .requireOnDevice || policy == .preferOnDevice
                    precondition(operation.provider.probes == (optedIn ? 1 : 0))
                    if policy == .requireOnDevice && !local {
                        operation.expect("unsupported")
                        precondition(operation.provider.routes.isEmpty)
                    } else {
                        precondition(operation.provider.routes == [optedIn && local])
                        operation.provider.event?(.unsupported)
                        operation.expect("unsupported")
                        precondition(operation.provider.routes.count == 1)
                    }
                }
            }
        }
        let probed = Operation(dictate)
        for (mic, recognition, expected) in [(nil, nil, "unavailable"), ("mic", " ", "unavailable"), (nil, "recognize", "unavailable"), ("mic", "recognize", "available")] {
            let caps = MobileSpeechCapabilities(microphonePurpose: mic, recognitionPurpose: recognition).facts
            precondition(caps["text-to-speech/v1"] == "available" && caps["speech-recognition/v1"] == expected)
        }
        precondition(probed.provider.requests.isEmpty && probed.provider.startCount == 0)
        let deniedMic = Operation(dictate)
        deniedMic.session.begin()
        precondition(deniedMic.provider.requests == [.microphone])
        deniedMic.provider.answer(.denied)
        deniedMic.expect("denied")
        precondition(deniedMic.provider.startCount == 0 && deniedMic.provider.requests == [.microphone])
        let deniedSpeech = Operation(dictate)
        deniedSpeech.provider.mic = .granted
        deniedSpeech.session.begin()
        precondition(deniedSpeech.provider.requests == [.speech])
        deniedSpeech.provider.answer(.denied)
        deniedSpeech.expect("denied")
        precondition(deniedSpeech.provider.startCount == 0)
        let previouslyDenied = Operation(dictate)
        previouslyDenied.provider.speech = .denied
        previouslyDenied.session.begin()
        previouslyDenied.expect("denied")
        precondition(previouslyDenied.provider.requests.isEmpty)
        for background in [false, true] {
            let pending = Operation(dictate)
            pending.session.begin()
            if background { pending.session.background() } else { pending.session.cancel() }
            pending.provider.answer(.granted)
            pending.session.resumeAuthorization()
            pending.expect("cancelled")
            precondition(pending.provider.requests == [.microphone] && pending.provider.startCount == 0)
        }
        let recognized = Operation(dictate)
        recognized.session.begin()
        recognized.active = false
        recognized.session.deactivate() // The microphone prompt made the scene inactive.
        recognized.provider.answer(.granted)
        precondition(recognized.count == 0 && recognized.provider.requests == [.microphone])
        recognized.active = true
        recognized.session.resumeAuthorization()
        recognized.session.resumeAuthorization()
        precondition(recognized.provider.requests == [.microphone, .speech])
        recognized.provider.answer(.granted)
        precondition(recognized.provider.startCount == 1 && recognized.session.phase == .listening)
        recognized.provider.event?(.partial("Hello"))
        precondition(recognized.count == 0)
        recognized.session.endInput()
        recognized.session.endInput()
        precondition(recognized.provider.endCount == 1 && recognized.session.phase == .processing)
        recognized.provider.event?(.recognized("Hello from UIKit"))
        recognized.provider.event?(.failed)
        recognized.expect("completed")
        for background in [false, true] {
            let running = Operation(dictate)
            running.provider.mic = .granted
            running.provider.speech = .granted
            running.session.begin()
            precondition(running.provider.startCount == 1 && running.provider.requests.isEmpty)
            if background { running.session.endInput(); running.session.background() }
            else { running.session.cancel() }
            running.provider.event?(.recognized("late"))
            running.expect("cancelled")
        }
        let synthesis = Operation(speak)
        synthesis.session.begin()
        precondition(synthesis.provider.startCount == 1 && synthesis.provider.requests.isEmpty)
        synthesis.provider.event?(.spoke)
        synthesis.expect("completed")
        precondition(synthesis.result?.transcript == nil)
        let backgrounded = Operation(speak)
        backgrounded.session.begin()
        backgrounded.session.deactivate()
        backgrounded.session.background()
        backgrounded.provider.event?(.spoke)
        backgrounded.expect("cancelled")
        let results: [MobileServiceResult] = [.init(status: "completed", network: .init(connected: true, transport: "wifi", expensive: true)),
            .init(status: "completed", deviceInfo: .init(info: info)), .init(status: "completed", deviceInfo: .init(battery: .init(fraction: -1, state: .unknown, powerSave: true))), recognized.result!, synthesis.result!]
        try JSONSerialization.data(withJSONObject: results.map(\.wire)).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
    }
}
`

const scannerChecks = `
import Foundation
#if canImport(Vision)
import CoreImage
import ImageIO
import UniformTypeIdentifiers
#endif
@main struct Checks {
    static func main() throws {
        let decoder = JSONDecoder()
        let request = try decoder.decode(MobileServiceRequest.self, from: Data(#"{"id":"scan","scan":{"title":"Scan","symbologies":["qr"]}}"#.utf8))
        try request.validate()
        precondition(request.scan?.selected == ["qr"])
        func unexpectedCameraProbe() -> Bool { preconditionFailure("Camera discovery must be skipped when live scanning is disabled or simulated") }
        let configured = MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: true)
        let imageOnly = MobileScanRequest.operations(cameraPurpose: "  ", cameraPresent: unexpectedCameraProbe())
        precondition(configured == [.live, .image])
        precondition(imageOnly == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: false) == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: nil, cameraPresent: unexpectedCameraProbe()) == [.image])
        precondition(MobileScanRequest.operations(cameraPurpose: "Scan barcodes", cameraPresent: unexpectedCameraProbe(), liveFixture: true) == configured)
        precondition(request.scan?.selectedMode(in: configured) == .live)
        precondition(request.scan?.selectedMode(in: imageOnly) == .image)
        let live = MobileScanRequest(title: "Scan live", symbologies: nil, mode: .live)
        precondition(live.selectedMode(in: imageOnly) == nil)
        let photo = MobileScanRequest(title: "Take photo", symbologies: nil, mode: .photo)
        precondition(photo.selectedMode(in: configured) == nil)
        let image = try decoder.decode(MobileScanRequest.self, from: Data(#"{"title":"Scan image","mode":"image","symbologies":["qr"]}"#.utf8))
        precondition(image.selectedMode(in: configured) == .image)
        var picker = MobileImageScanState()
        precondition(picker.receive(count: 0) == .cancelled)
        precondition(picker.finish())
        precondition(picker.receive(count: 1) == .ignore && !picker.finish())
        var loading = MobileImageScanState()
        precondition(loading.receive(count: 1) == .load)
        precondition(loading.receive(count: 1) == .ignore)
        precondition(loading.receive(count: 0) == .cancelled)
        precondition(loading.finish() && !loading.finish())
        var multiple = MobileImageScanState()
        precondition(multiple.receive(count: 2) == .invalid && multiple.finish())
        try MobileScanRequest(title: "Scan", symbologies: []).validate()
        for wire in [#"{"title":""}"#, #"{"title":"Scan","symbologies":["qr","qr"]}"#, #"{"title":"Scan","symbologies":["unknown"]}"#, #"{"title":"Scan","mode":"other"}"#] {
            do { try decoder.decode(MobileScanRequest.self, from: Data(wire.utf8)).validate(); preconditionFailure("accepted invalid scan") }
            catch {}
        }
        let result = MobileScanResult(value: "fixture", symbology: "qr")
        precondition(MobileServiceResult(status: "completed", scan: result).wire["scan"] != nil)
        precondition(MobileServiceResult(status: "cancelled", scan: result).wire["scan"] == nil)
        precondition(image.accept(String(repeating: "x", count: 4097), symbology: "qr") == nil)
        #if canImport(Vision)
        try verifyImage(image)
        #endif
    }
    #if canImport(Vision)
    static func verifyImage(_ request: MobileScanRequest) throws {
        let generated = CIFilter(name: "CIQRCodeGenerator")!
        generated.setValue(Data("selected image".utf8), forKey: "inputMessage")
        let symbol = generated.outputImage!
        let border = CIImage(color: .white).cropped(to: symbol.extent.insetBy(dx: -4, dy: -4))
        let raster = symbol.composited(over: border).transformed(by: CGAffineTransform(scaleX: 12, y: 12))
        let cg = CIContext(options: [.useSoftwareRenderer: true]).createCGImage(raster, from: raster.extent)!
        let png = NSMutableData()
        let destination = CGImageDestinationCreateWithData(png as CFMutableData, UTType.png.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(destination, cg, nil)
        precondition(CGImageDestinationFinalize(destination))
        let file = URL(fileURLWithPath: NSTemporaryDirectory()).appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: file) }
        try (png as Data).write(to: file)
        let bytes = try MobileScanImage.read(file)
        let found = try MobileScanImage.decode(bytes, request: request)
        precondition(found?.value == "selected image" && found?.symbology == "qr")
        let ean = MobileScanRequest(title: "EAN", symbologies: ["ean13"], mode: .image)
        let excluded = try MobileScanImage.decode(bytes, request: ean)
        precondition(excluded == nil)
        do {
            _ = try MobileScanImage.decode(Data("broken".utf8), request: request)
            preconditionFailure("Accepted malformed image")
        } catch {}
        let handle = try FileHandle(forWritingTo: file)
        try handle.truncate(atOffset: 16 * 1024 * 1024 + 1)
        try handle.close()
        do {
            _ = try MobileScanImage.read(file)
            preconditionFailure("Accepted oversized image")
        } catch {}
    }
    #endif
}
`

const scanARAdmissionCatalystChecks = `
import UIKit
final class ScanARAdmissionApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = ScanARAdmissionScene.self
        return configuration
    }
}
final class ScanARAdmissionScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let win = UIWindow(windowScene: scene as! UIWindowScene)
        window = win
        RunLoop.main.perform {
            ScanARAdmissionChecks.run(window: win)
            exit(EXIT_SUCCESS)
        }
    }
}
@main
enum ScanARAdmissionChecks {
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(ScanARAdmissionApp.self)) }
    static func runRunner(_ runner: GofastrServiceRunner, _ requestJSON: String) -> [String: Any] {
        var replyJSON: String?
        runner.perform(requestJSON: requestJSON) { replyJSON = $0 }
        let deadline = Date().addingTimeInterval(10)
        while replyJSON == nil && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(replyJSON != nil, "runner did not settle: \(requestJSON)")
        return try! JSONSerialization.jsonObject(with: Data(replyJSON!.utf8)) as! [String: Any]
    }
    static func run(window: UIWindow) {
        let vc = UIViewController()
        window.rootViewController = vc
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window.isHidden = false
        window.layoutIfNeeded()
        _ = vc.view
        let scans = [#"{"id":"scan","scan":{"title":"Scan","mode":"image"}}"#, #"{"id":"scan","scan":{"title":"Scan","mode":"live"}}"#, #"{"id":"scan","scan":{"title":"Scan"}}"#, ]
        let place = #"{"id":"place","ar":{"operation":"place"}}"#
        let check = #"{"id":"check","ar":{"operation":"check"}}"#
        var foregroundReads = 0
        for (admitted, foreground) in [(false, true), (false, false), (true, false)] {
            let runner = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: admitted, isForegroundActive: {
                foregroundReads += 1
                return foreground
            })
            for scan in scans {
                let reply = runRunner(runner, scan)
                precondition(reply["status"] as? String == "cancelled", "scan admitted=\(admitted) foreground=\(foreground): \(reply)")
                precondition(reply["message"] as? String == "Barcode scanning requires a user action.", "\(reply)")
                precondition(reply["scan"] == nil)
                precondition(vc.presentedViewController == nil, "a scan presented UI without an admitted action")
            }
            let refused = runRunner(runner, place)
            precondition(refused["status"] as? String == "cancelled", "AR admitted=\(admitted) foreground=\(foreground): \(refused)")
            precondition(refused["message"] as? String == "AR placement requires a user action.", "\(refused)")
            precondition(refused["ar"] == nil)
            precondition(vc.presentedViewController == nil, "AR placement presented UI without an admitted action")
            let checked = runRunner(runner, check)
            precondition(checked["status"] as? String == "completed", "\(checked)")
            precondition((checked["ar"] as? [String: Any])?["availability"] != nil, "\(checked)")
        }
        precondition(foregroundReads > 0, "the gate did not read the foreground state")
        let admitted = GofastrServiceRunner(presenter: vc, openRoute: { _ in false }, nativeServices: true, admittedAction: true, isForegroundActive: { true })
        let placed = runRunner(admitted, place)
        precondition(placed["status"] as? String == "unsupported", "\(placed)")
        precondition(placed["message"] as? String != "AR placement requires a user action.")
        let live = runRunner(admitted, scans[1])
        precondition(live["message"] as? String != "Barcode scanning requires a user action.", "\(live)")
        precondition(vc.presentedViewController == nil)
        let web = GofastrServiceRunner(presenter: vc, openRoute: { _ in false })
        let webScan = runRunner(web, scans[0])
        precondition(webScan["status"] as? String == "cancelled", "\(webScan)")
        precondition(vc.presentedViewController == nil)
        runScreen(window: window)
    }
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(10)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }
    static func runScreen(window: UIWindow) {
        let pipe = NSLock()
        var results: [String] = []
        let wire = DispatchQueue(label: "scan-ar.service-wire")
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/place" }, render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in preconditionFailure() }, command: { outgoing in
                try pipe.withLock {
                    if let fields = try? JSONSerialization.jsonObject(with: Data(outgoing.utf8)) as? [String: Any], fields["kind"] as? String == "service-result", let result = fields["serviceResult"] as? [String: Any] {
                        results.append("\(result["status"] as? String ?? ""): \(result["message"] as? String ?? "")")
                    }
                    FileHandle.standardOutput.write(Data((outgoing + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    return reply
                }
            }), foreground: MobileForegroundCoordinator(serviceWireQueue: wire))
        func settled() -> [String] { pipe.withLock { results } }
        let negotiation = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available", "ar/v1": "available"], operations: ["ar/v1": ["check", "place"]])
        var connected = false
        host.connect(negotiation) { connected = (try? $0.get().connection) != nil }
        wait("The runtime did not negotiate ar/v1") { connected }
        var opened: MobileReply?
        host.command(["kind": "open", "route": "/place"]) { opened = try? $0.get() }
        wait("The runtime did not open the screen") { opened != nil }
        precondition(opened?.error == nil && opened?.screen != nil, "The runtime refused the screen")
        let controller = NativeScreenController(opened!.screen!, host: host, reply: opened!)
        window.rootViewController = controller
        window.isHidden = false
        window.layoutIfNeeded()
        controller.loadViewIfNeeded()
        controller.viewDidAppear(false)
        precondition(controller.view.window === window, "The screen is not in the window")
        let gate = "cancelled: AR placement requires a user action."
        let applicationActive = UIApplication.shared.applicationState == .active
        func place() {
            wait("The screen is still busy") { !controller.navigationBlocked }
            controller.perform("place")
            precondition(controller.navigationBlocked, "The place action was not dispatched")
        }
        place()
        wait("The foreground placement did not settle: \(settled())") { settled().count == 2 && !controller.navigationBlocked }
        if applicationActive { precondition(settled()[0].hasPrefix("unsupported: "), "An admitted foreground placement stopped at the gate: \(settled())") } else {
            FileHandle.standardError.write(Data("The application is not active; the admitted placement settles at the gate.\n".utf8))
            precondition(settled()[0] == gate, "\(settled())")
        }
        precondition(settled()[1] == gate, "A continuation reply opened AR placement: \(settled())")
        wire.suspend()
        place()
        wait("The placement reply was not shown") { host.foreground.isActive }
        host.active = false
        wire.resume()
        wait("The backgrounded placement did not settle: \(settled())") { settled().count >= 3 }
        host.active = true
        wait("The backgrounded continuation did not settle: \(settled())") { settled().count == 4 && !controller.navigationBlocked }
        precondition(settled()[2] == gate, "AR placement opened after the app left the foreground: \(settled())")
        precondition(settled()[3] == gate, "\(settled())")
        wire.suspend()
        place()
        host.privacyShielded = true
        wait("The shielded placement reply was not shown") { host.foreground.isActive }
        host.privacyShielded = false
        wire.resume()
        wait("The shielded placement did not settle: \(settled())") { settled().count == 6 && !controller.navigationBlocked }
        precondition(settled()[4] == gate, "A reply that arrived without admission opened AR placement: \(settled())")
        precondition(settled()[5] == gate, "\(settled())")
        precondition(controller.presentedViewController == nil, "AR placement presented UI")
    }
}
`

const arServiceChecks = `
final class PlacementFixture {
    var active = true
    var permission: ((Bool) -> Void)?
    var events: [String] = []
    var results: [MobileServiceResult] = []
    lazy var placement: MobileARPlacement = MobileARPlacement(isActive: { [unowned self] in self.active }, start: { [unowned self] in self.events.append("start") }, stop: { [unowned self] in self.events.append("stop") },
        report: { [unowned self] result in
            precondition(self.events.last == "stop")
            precondition(!self.placement.isTracking)
            self.events.append(result.status)
            self.results.append(result)
        })
    func begin(_ authorization: MobileARPlacement.Authorization = .prompt) {
        placement.begin(authorization) { self.permission = $0 }
    }
}
@main struct Checks {
    static func main() throws {
        let requests = try JSONDecoder().decode([MobileServiceRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        for request in requests { try request.validate() }
        precondition(requests[0].ar?.operation == .check && requests[1].ar?.operation == .place)
        for json in [#"{"id":"ar","ar":{"operation":"wrong"}}"#, #"{"id":"ar","ar":{"operation":"check"},"clipboard":{"text":"text"}}"#
        ] {
            do {
                try JSONDecoder().decode(MobileServiceRequest.self, from: Data(json.utf8)).validate()
                preconditionFailure("Accepted invalid AR request")
            } catch {}
        }
        let unavailable = MobileARCapabilities(worldTracking: false, cameraPurpose: "Place one anchor.")
        let unconfigured = MobileARCapabilities(worldTracking: true, cameraPurpose: " \n")
        let ready = MobileARCapabilities(worldTracking: true, cameraPurpose: "Place one anchor.")
        precondition(unavailable.availability == .unsupported && unavailable.placementUnavailable != nil)
        precondition(unconfigured.availability == .ready && unconfigured.placementUnavailable != nil)
        precondition(ready.availability == .ready && ready.placementUnavailable == nil)
        let check = MobileServiceResult(status: "completed", ar: MobileARResult(availability: unavailable.availability))
        let decoded = try JSONDecoder().decode(MobileServiceResult.self, from: Data(check.json.utf8))
        precondition(decoded.ar?.availability == .unsupported && decoded.ar?.position == nil)
        precondition(MobileServiceResult(status: "cancelled", ar: check.ar).wire["ar"] == nil)
        let id = UUID()
        let selected = PlacementFixture()
        selected.begin()
        precondition(selected.permission != nil && selected.events.isEmpty)
        selected.active = false
        selected.placement.suspend(preservePermissionPrompt: true)
        selected.permission?(true)
        precondition(selected.events.isEmpty)
        selected.active = true
        selected.placement.resume()
        selected.placement.resume()
        precondition(selected.events == ["start"])
        precondition(selected.placement.expectAnchor(id))
        precondition(!selected.placement.expectAnchor(UUID()))
        selected.placement.complete()
        precondition(!selected.placement.observedAnchor(UUID(), position: [1, 2, 3]))
        precondition(selected.results.isEmpty)
        precondition(selected.placement.observedAnchor(id, position: [1, -2, 3]))
        precondition(!selected.placement.observedAnchor(id, position: [1, 2, 3]))
        selected.placement.complete()
        selected.placement.cancel()
        precondition(selected.events == ["start", "stop", "completed"])
        let placed = try JSONDecoder().decode(MobileServiceResult.self, from: Data(selected.results[0].json.utf8))
        precondition(placed.ar?.position == [1, -2, 3] && placed.ar?.availability == nil)
        let denied = PlacementFixture()
        denied.begin()
        denied.permission?(false)
        denied.permission?(true)
        precondition(denied.events == ["stop", "denied"] && denied.results[0].ar == nil)
        let hidden = PlacementFixture()
        hidden.active = false
        hidden.begin()
        precondition(hidden.permission == nil && hidden.events == ["stop", "cancelled"])
        let pending = PlacementFixture()
        pending.begin()
        pending.placement.suspend(preservePermissionPrompt: false)
        pending.permission?(true)
        pending.placement.resume()
        precondition(pending.events == ["stop", "cancelled"] && pending.results[0].ar == nil)
        for end in ["interruption", "dismissal", "deactivation", "error", "unauthorized", "removed", "invalid"] {
            let running = PlacementFixture()
            running.begin(.granted)
            precondition(running.permission == nil && running.placement.expectAnchor(id))
            switch end {
            case "interruption": running.placement.cancel("Interrupted.")
            case "dismissal":
                precondition(running.placement.observedAnchor(id, position: [1, 2, 3]))
                running.placement.cancel()
            case "deactivation": running.placement.suspend(preservePermissionPrompt: true)
            case "error": running.placement.fail("Failed.")
            case "unauthorized": running.placement.fail("Camera access is off.", cameraDenied: true)
            case "removed": running.placement.removedAnchor(id)
            default: precondition(!running.placement.observedAnchor(id, position: [1, 2, .infinity]))
            }
            precondition(!running.placement.observedAnchor(id, position: [1, 2, 3]))
            running.placement.complete()
            let status = end == "unauthorized" ? "denied" : ["error", "removed", "invalid"].contains(end) ? "failed" : "cancelled"
            precondition(running.events == ["start", "stop", status] && running.results[0].ar == nil)
        }
    }
}
`

const arkitFoundationChecks = `
@main struct ARKitChecks {
 static func main() throws {
 let value = try GofastrARPayload.decode(##"{"planes":["horizontal","vertical"],"showsPlanes":true,"coaching":true,"lightEstimation":false,"objects":[{"id":"cube","title":"Cube","shape":"box","size":0.2,"color":"#1A2b3C","position":{"x":0,"y":-0.5,"z":-50},"destination":"/x"},{"id":"ball","title":"Ball","shape":"sphere","size":2,"color":"#ffffff"}]}"##)
 precondition(value.objects?.count == 2 && value.objects?[0].navigable == true && value.objects?[1].navigable == false && value.objects?[1].position == nil)
 precondition(GofastrARPayload.rgb("#1A2b3C")! == (0x1a / 255.0, 0x2b / 255.0, 0x3c / 255.0))
 for color in ["#12345", "#+12345", "123456", "#12345g", "#１２３４５６"] { precondition(GofastrARPayload.rgb(color) == nil, color) }
 let none = try GofastrARPayload.decode(##"{"showsPlanes":false,"coaching":false,"lightEstimation":true}"##)
 precondition(none.objects == nil && none.planes == nil)
 for payload in ["", "{}", ##"{"planes":["horizontal","horizontal"],"showsPlanes":false,"coaching":false,"lightEstimation":false}"##,
  ##"{"planes":["diagonal"],"showsPlanes":false,"coaching":false,"lightEstimation":false}"##, ##"{"showsPlanes":true,"coaching":false,"lightEstimation":false}"##,
  ##"{"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"A","shape":"box","size":0.1,"color":"#000000"}]}"##,
  ##"{"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"A","shape":"torus","size":0.1,"color":"#000000","position":{"x":0,"y":0,"z":0}}]}"##,
  ##"{"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"A","shape":"box","size":3,"color":"#000000","position":{"x":0,"y":0,"z":0}}]}"##,
  ##"{"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"A","shape":"box","size":0.1,"color":"#000000","position":{"x":51,"y":0,"z":0}}]}"##,
  ##"{"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"","shape":"box","size":0.1,"color":"#000000","position":{"x":0,"y":0,"z":0}}]}"##,
  ##"{"planes":["horizontal"],"showsPlanes":false,"coaching":false,"lightEstimation":false,"objects":[{"id":"a","title":"A","shape":"box","size":0.1,"color":"#000000"},{"id":"a","title":"B","shape":"box","size":0.1,"color":"#000000"}]}"##] {
 do { _ = try GofastrARPayload.decode(payload); preconditionFailure("invalid payload accepted: \(payload)") } catch {}
 }
 precondition(GofastrARStatus.message(tracking: "Limited", surfaces: 3, detectsPlanes: true, unplaced: "Ball", navigable: true) == "Limited")
 precondition(GofastrARStatus.message(tracking: nil, surfaces: 0, detectsPlanes: true, unplaced: "Ball", navigable: true) == "Move the device slowly to find a surface.")
 precondition(GofastrARStatus.message(tracking: nil, surfaces: 1, detectsPlanes: true, unplaced: "Ball", navigable: false) == "Tap a surface to place Ball.")
 precondition(GofastrARStatus.message(tracking: nil, surfaces: 1, detectsPlanes: true, unplaced: nil, navigable: true) == "Tap an object to open it.")
 precondition(GofastrARStatus.message(tracking: nil, surfaces: 2, detectsPlanes: true, unplaced: nil, navigable: false) == "Found 2 surfaces.")
 precondition(GofastrARStatus.message(tracking: nil, surfaces: 0, detectsPlanes: false, unplaced: nil, navigable: false) == "Tracking.")
 }
}
`

func TestVideoPlayerWiring(t *testing.T) {
	forbidTokens(t, readSource(t, Sources, "GofastrServiceRunner.swift"), "video/v1 must not be exposed via WebView service runner", "video/v1")
	requireTokenMap(t, map[string][]string{
		"GofastrVideo.swift": {
			"import AVFoundation",
			"import AVKit",
			"AVPlayerViewController",
			"AVPlayerViewControllerDelegate",
			"allowsPictureInPicturePlayback = false",
			"updatesNowPlayingInfoCenter = false",
			"canStartPictureInPictureAutomaticallyFromInline = false",
			"AVAudioSession.interruptionNotification",
			"AVAudioSession.routeChangeNotification",
			"AVAudioSession.mediaServicesWereResetNotification",
			"static func resolveLocalFile(",
			"static func validateStreamURL(",
			"func shouldPreservePlayback(forPresenting",
		},
		"GofastrNative.swift": {
			`"video/v1": "available"`,
			`operations["video/v1"] = ["play-local", "play-stream", "seek"]`,
			"var video: MobileVideoPlayer?",
			"private var videoPlayerView: MobileVideoPlayerView?",
			"screen.suspendVideoForModal()",
			"suspendVideoForScene()",
			"disposeVideoForScene()",
			"resumeVideoForActiveScene()",
			"UIScene.didActivateNotification",
			"videoPlayerView?.shouldPreservePlayback(forPresenting:",
			"videoPlayerView?.pause()",
			"videoPlayerView?.resume()",
			"videoPlayerView?.suspend()",
			"videoPlayerView?.dispose()",
			"makePaddedVideoContainer()",
			"setForegroundPlayCheck",
			"|| screen.video != nil",
		},
		"GofastrComponents.swift": {
			`"video/v1"`,
			`"picture-in-picture"`,
		},
	}, "%s is missing video/v1 wiring")
	disappear := swiftMethodBody(t, readSource(t, Sources, "GofastrNative.swift"), "override func viewWillDisappear(")
	if strings.Contains(disappear, "videoPlayerView?.dispose()") || !strings.Contains(disappear, "videoPlayerView?.suspend()") {
		t.Fatal("viewWillDisappear must suspend video, not dispose it: a cancelled swipe back returns to the same player")
	}
}

//gofastr:ci-uikit
func TestVideoPlayerSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	localPlayer := video.Player{
		LocalPath:             "clips/intro.mp4",
		Title:                 "Intro clip",
		InitialPositionMillis: 1500,
		Muted:                 true,
		Loop:                  false,
		AutoPlay:              true,
		PosterLabel:           "Opening frame",
	}
	streamPlayer := video.Player{
		StreamURL:             "https://media.example.com:8443/live/stream.m3u8?token=abc",
		Title:                 "Live stream",
		InitialPositionMillis: 0,
		Muted:                 false,
		Loop:                  true,
		AutoPlay:              false,
	}
	eventsOut := filepath.Join(dir, "events.json")
	runFoundationChecks(t, "video-checks", "", videoFoundationChecks, "video contract checks do not compile", "video contract check regression", nil,
		writeJSON(t, dir, "local.json", localPlayer),
		writeJSON(t, dir, "stream.json", streamPlayer),
		eventsOut,
	)
	raw, err := os.ReadFile(eventsOut)
	must(t, err)
	var events []video.PlaybackEvent
	must(t, json.Unmarshal(raw, &events))
	if len(events) < 6 {
		t.Fatalf("expected >= 6 playback events, got %d", len(events))
	}
	for i, ev := range events {
		if err := ev.Validate(); err != nil {
			t.Fatalf("event[%d] invalid (%+v): %v", i, ev, err)
		}
		if ev.PictureInPicture {
			t.Fatalf("event[%d] unexpectedly reported pictureInPicture=true: %+v", i, ev)
		}
	}
}

//gofastr:ci-uikit
func TestVideoPlayerUIKitRuntime(t *testing.T) {
	runUIKitCatalystChecks(t, videoUIKitCatalystChecks)
}

const videoFoundationChecks = `
final class FakeVideoBackend: MobileVideoPlayerBackend {
    var loads: [(url: URL, isStream: Bool, muted: Bool, token: Int)] = []
    var playCount = 0
    var pauseCount = 0
    var seeks: [Int64] = []
    var mutedHistory: [Bool] = []
    var teardownCount = 0
    var position: Int64 = 0
    var onPause: (() -> Void)?

    func load(url: URL, isStream: Bool, muted: Bool, token: Int) {
        loads.append((url, isStream, muted, token))
    }
    func play() { playCount += 1 }
    func pause() {
        pauseCount += 1
        onPause?()
    }
    func seek(toMillis millis: Int64) { seeks.append(millis); position = millis }
    func setMuted(_ muted: Bool) { mutedHistory.append(muted) }
    func currentPositionMillis() -> Int64 { position }
    func teardown() { teardownCount += 1 }
}

final class FakeVideoAudioSession: MobileVideoAudioSessionControlling {
    var activateCount = 0
    var deactivateCount = 0
    var allowActivation = true

    func activatePlaybackSession() -> Bool {
        guard allowActivation else { return false }
        activateCount += 1
        return true
    }
    func deactivatePlaybackSession() { deactivateCount += 1 }
}

@main
enum VideoFoundationChecks {
    static func main() throws {
        let localPlayer = try JSONDecoder().decode(MobileVideoPlayer.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let streamPlayer = try JSONDecoder().decode(MobileVideoPlayer.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[2])))
        let eventsOut = URL(fileURLWithPath: CommandLine.arguments[3])

        precondition(localPlayer.localPath == "clips/intro.mp4" && localPlayer.initialPositionMillis == 1500 && localPlayer.muted == true && localPlayer.autoPlay == true && localPlayer.posterLabel == "Opening frame")
        precondition(streamPlayer.streamUrl == "https://media.example.com:8443/live/stream.m3u8?token=abc" && streamPlayer.loop == true && (streamPlayer.muted ?? false) == false)

        for good in ["clip.mp4", "clips/intro.MP4", "sub/dir/movie.m4v", "a/b/c.webm"] {
            precondition(MobileVideoValidation.validLocalPathSyntax(good), "expected valid local path: \(good)")
        }
        for bad in ["", "/clip.mp4", "clip.mp4/", "a//b.mp4", "../a.mp4", "a/../b.mp4", "./a.mp4", "a/./b.mp4", "a\\b.mp4", "a:b.mp4", "a?b.mp4", "a#b.mp4", "clip.avi", ".mp4", "clips/.mp4", " clip.mp4", "clip.mp4 ", "a/\u{0000}b.mp4", "a/b\n.mp4"] {
            precondition(!MobileVideoValidation.validLocalPathSyntax(bad), "expected invalid local path: \(bad)")
        }

        for good in ["https://media.example.com/a.mp4", "https://media.example.com:8443/a.mp4?k=v#t", "https://127.0.0.1/clip.mp4", "https://[::1]:8443/clip.mp4", "https://localhost/clip.mp4"] {
            precondition(MobileVideoValidation.validateStreamURL(good) != nil, "expected valid stream URL: \(good)")
        }
        for bad in ["", "http://media.example.com/a.mp4", "HTTPS://media.example.com/a.mp4", "file:///a.mp4", "content://media/1", "javascript:alert(1)", "data:video/mp4;base64,AA==", "https://user:pass@media.example.com/a.mp4", "https://user@media.example.com/a.mp4", "https://media.example.com:/a.mp4", "https://media.example.com:0/a.mp4", "https://media.example.com:70000/a.mp4", "https://media.example.com\\a.mp4", "https://media.example.com/a b.mp4", "https://sub.example.123/a.mp4", "https://-bad.example.com/a.mp4"] {
            precondition(MobileVideoValidation.validateStreamURL(bad) == nil, "expected invalid stream URL: \(bad)")
        }

        let fm = FileManager.default
        let root = fm.temporaryDirectory.appendingPathComponent("gofastr-video-test-\(UUID().uuidString)", isDirectory: true)
        let appDir = root.appendingPathComponent("app", isDirectory: true)
        let outsideDir = root.appendingPathComponent("outside", isDirectory: true)
        defer { try? fm.removeItem(at: root) }
        try fm.createDirectory(at: appDir.appendingPathComponent("clips", isDirectory: true), withIntermediateDirectories: true)
        try fm.createDirectory(at: outsideDir, withIntermediateDirectories: true)

        let insideFile = appDir.appendingPathComponent("clips/intro.mp4")
        let insideSecond = appDir.appendingPathComponent("clips/second.mp4")
        let outsideFile = outsideDir.appendingPathComponent("secret.mp4")
        try Data("mp4-1".utf8).write(to: insideFile)
        try Data("mp4-2".utf8).write(to: insideSecond)
        try Data("secret".utf8).write(to: outsideFile)

        let escapeLink = appDir.appendingPathComponent("clips/escape.mp4")
        try fm.createSymbolicLink(at: escapeLink, withDestinationURL: outsideFile)
        let escapeDirLink = appDir.appendingPathComponent("escapedir")
        try fm.createSymbolicLink(at: escapeDirLink, withDestinationURL: outsideDir)
        let danglingLink = appDir.appendingPathComponent("clips/dangling.mp4")
        try fm.createSymbolicLink(at: danglingLink, withDestinationURL: outsideDir.appendingPathComponent("missing.mp4"))
        let insideLink = appDir.appendingPathComponent("clips/alias.mp4")
        try fm.createSymbolicLink(at: insideLink, withDestinationURL: insideFile)
        let dirAsFile = appDir.appendingPathComponent("clips/folder.mp4")
        try fm.createDirectory(at: dirAsFile, withIntermediateDirectories: true)

        if case .success(let resolved) = MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/intro.mp4") {
            precondition(resolved.path.hasSuffix("/clips/intro.mp4"))
        } else {
            preconditionFailure("expected inside local file to resolve")
        }
        if case .success = MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/alias.mp4") {} else {
            preconditionFailure("expected in-sandbox symlink to resolve")
        }
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/escape.mp4") == .failure(.unsupported))
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "escapedir/secret.mp4") == .failure(.unsupported))
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "escapedir/nonexistent.mp4") == .failure(.unsupported))
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/dangling.mp4") == .failure(.unsupported))
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/missing.mp4") == .failure(.unavailable))
        precondition(MobileVideoValidation.resolveLocalFile(appDataDirectory: appDir, localPath: "clips/folder.mp4") == .failure(.unavailable))

        precondition(MobileVideoValidation.clampPosition(-50, durationMillis: 1000) == 0)
        precondition(MobileVideoValidation.clampPosition(1500, durationMillis: 1000) == 1000)
        precondition(MobileVideoValidation.clampPosition(500, durationMillis: 0) == 500)
        precondition(MobileVideoValidation.clampPosition(Int64(Int32.max) + 99, durationMillis: 0) == Int64(Int32.max))

        precondition(MobileVideoValidation.mapErrorCode(domain: NSURLErrorDomain, code: NSURLErrorNotConnectedToInternet, isStream: true) == .network)
        precondition(MobileVideoValidation.mapErrorCode(domain: NSURLErrorDomain, code: NSURLErrorTimedOut, isStream: false) == .unavailable)
        precondition(MobileVideoValidation.mapErrorCode(domain: "AVFoundationErrorDomain", code: -11821, isStream: true) == .decode)
        precondition(MobileVideoValidation.mapErrorCode(domain: "AVFoundationErrorDomain", code: -11828, isStream: false) == .unsupported)
        precondition(MobileVideoValidation.mapErrorCode(domain: "AVFoundationErrorDomain", code: -11819, isStream: false) == .unavailable)
        precondition(MobileVideoValidation.mapErrorCode(domain: NSCocoaErrorDomain, code: 260, isStream: false) == .unavailable)

        let backend = FakeVideoBackend()
        let audio = FakeVideoAudioSession()
        let controller = MobileVideoPlaybackController(appDataDirectory: appDir, backend: backend, audioSession: audio)
        var recordedEvents: [MobileVideoPlaybackEvent] = []
        controller.onStateChange = { event, _ in recordedEvents.append(event) }

        controller.update(localPlayer)
        precondition(controller.state == .loading && backend.loads.count == 1 && !backend.loads[0].isStream && audio.activateCount == 0)
        precondition(controller.accessibilityLabel == "Opening frame")
        let token1 = backend.loads[0].token

        // Prepare while offscreen must not start autoPlay or take audio session.
        controller.handlePrepared(token: token1, durationMillis: 10_000)
        precondition(controller.state == .ready && controller.positionMillis == 1500 && backend.seeks == [1500] && backend.playCount == 0 && audio.activateCount == 0)

        // Offscreen suspend before first reveal preserves one-shot autoPlay; becoming visible triggers it.
        controller.suspend()
        precondition(controller.state == .ready && backend.playCount == 0)
        controller.resume()
        precondition(controller.state == .playing && backend.playCount == 1 && audio.activateCount == 1 && controller.hasActiveAudioSession)

        // Interruption while a new autoPlay source is still loading must cancel pending autoplay so delayed prepare stays .ready.
        let interruptBackend = FakeVideoBackend()
        let interruptAudio = FakeVideoAudioSession()
        let interruptController = MobileVideoPlaybackController(appDataDirectory: appDir, backend: interruptBackend, audioSession: interruptAudio)
        interruptController.resume()
        interruptController.update(localPlayer)
        precondition(interruptController.state == .loading && interruptBackend.loads.count == 1)
        let interruptToken = interruptBackend.loads[0].token
        interruptController.handleAudioInterruptionBegan()
        interruptController.handlePrepared(token: interruptToken, durationMillis: 8_000)
        precondition(interruptController.state == .ready && interruptBackend.playCount == 0 && interruptAudio.activateCount == 0)
        let readyPauseBefore = interruptBackend.pauseCount
        interruptController.pause()
        precondition(interruptController.state == .ready && interruptBackend.pauseCount == readyPauseBefore + 1)
        interruptController.dispose()

        // User unmutes manually; same-source refresh with unchanged model mute preserves user choice.
        controller.handleExternalMuteChange(token: token1, muted: false)
        precondition(!controller.muted)
        controller.update(localPlayer)
        precondition(!controller.muted && backend.loads.count == 1)

        // Changing model mute applies new setting without reloading.
        let unmutedModel = MobileVideoPlayer(localPath: "clips/intro.mp4", title: "Intro clip", initialPositionMillis: 1500, muted: false, loop: true, autoPlay: true, posterLabel: "Opening frame")
        controller.update(unmutedModel)
        precondition(!controller.muted && controller.loop && backend.loads.count == 1)
        let remutedModel = MobileVideoPlayer(localPath: "clips/intro.mp4", title: "Intro clip", initialPositionMillis: 1500, muted: true, loop: true, autoPlay: true, posterLabel: "Opening frame")
        controller.update(remutedModel)
        precondition(controller.muted && backend.loads.count == 1)

        // Loop replays on end when visible and playing, including when AVPlayer pauses at item end before DidPlayToEndTime fires.
        controller.handlePlaybackEnded(token: token1)
        precondition(controller.state == .playing && backend.playCount == 2 && backend.seeks.last == 0)
        controller.handleExternalPlayStateChange(token: token1, playing: false, positionMillis: 10_000)
        precondition(controller.state == .paused && !controller.hasActiveAudioSession)
        controller.handlePlaybackEnded(token: token1)
        precondition(controller.state == .playing && backend.playCount == 3 && backend.seeks.last == 0)

        // Explicit pause with synchronous KVO callback must NOT be mistaken for an external pause or restarted by queued completion.
        backend.position = 4200
        backend.onPause = { [weak controller] in
            controller?.handleExternalPlayStateChange(token: token1, playing: false, positionMillis: 4200)
        }
        controller.pause()
        backend.onPause = nil
        precondition(controller.state == .paused && controller.positionMillis == 4200 && !controller.hasActiveAudioSession)
        controller.handlePlaybackEnded(token: token1)
        precondition(controller.state == .paused && backend.playCount == 3)

        // Play again, then audio interruption & route loss pause cleanly.
        controller.play()
        precondition(controller.state == .playing && controller.hasActiveAudioSession)
        controller.handleAudioInterruptionBegan()
        precondition(controller.state == .paused && !controller.hasActiveAudioSession)
        controller.play()
        controller.handleAudioRouteUnavailable()
        precondition(controller.state == .paused && !controller.hasActiveAudioSession)

        // Suspend blocks offscreen external play attempts.
        controller.suspend()
        let pauseBefore = backend.pauseCount
        controller.handleExternalPlayStateChange(token: token1, playing: true, positionMillis: 4500)
        precondition(controller.state == .paused && backend.pauseCount == pauseBefore + 1 && !controller.hasActiveAudioSession)

        // Modal obstruction pauses and blocks behind-modal play, then allows user play after dismissal without re-calling resume.
        controller.resume()
        var modalPresented = false
        controller.canPlayInForeground = { !modalPresented }
        controller.play()
        precondition(controller.state == .playing && controller.hasActiveAudioSession)
        modalPresented = true
        controller.pause()
        precondition(controller.state == .paused && !controller.hasActiveAudioSession && controller.visible)
        let modalPauseBefore = backend.pauseCount
        controller.handleExternalPlayStateChange(token: token1, playing: true, positionMillis: 4600)
        precondition(controller.state == .paused && backend.pauseCount == modalPauseBefore + 1)
        modalPresented = false
        precondition(controller.state == .paused)
        controller.handleExternalPlayStateChange(token: token1, playing: true, positionMillis: 4700)
        precondition(controller.state == .playing && controller.hasActiveAudioSession)
        controller.canPlayInForeground = nil

        // Non-looping end transitions to ended even when AVPlayer reports paused before DidPlayToEndTime.
        let nonLooping = MobileVideoPlayer(localPath: "clips/intro.mp4", title: "Intro clip", muted: true, loop: false)
        controller.update(nonLooping)
        controller.handleExternalPlayStateChange(token: token1, playing: false, positionMillis: 10_000)
        precondition(controller.state == .paused)
        controller.handlePlaybackEnded(token: token1)
        precondition(controller.state == .ended && controller.positionMillis == 10_000 && !controller.hasActiveAudioSession)

        // Seek out of ended transitions to paused and clamps.
        let clamped = controller.seek(toMillis: 5000)
        precondition(clamped == 5000 && controller.state == .paused)

        // Source swap fences stale callbacks from token1.
        controller.update(streamPlayer)
        precondition(controller.state == .loading && backend.loads.count == 2 && backend.loads[1].isStream)
        let token2 = backend.loads[1].token
        precondition(token2 > token1)
        controller.handlePrepared(token: token1, durationMillis: 99_000)
        precondition(controller.state == .loading && controller.durationMillis == 0)
        controller.handlePlaybackError(token: token1, domain: NSURLErrorDomain, code: NSURLErrorTimedOut)
        precondition(controller.state == .loading)

        // Current-token error transitions to safe error state and tears down backend.
        controller.handlePlaybackError(token: token2, domain: NSURLErrorDomain, code: NSURLErrorNotConnectedToInternet)
        precondition(controller.state == .error && controller.errorCode == .network && !controller.statusMessage.contains("media.example.com"))

        // Invalid config produces safe unsupported error.
        controller.update(MobileVideoPlayer(localPath: "clips/escape.mp4"))
        precondition(controller.state == .error && controller.errorCode == .unsupported && !controller.statusMessage.contains("escape.mp4"))

        // Disposal is idempotent and fences late callbacks.
        let teardownBefore = backend.teardownCount
        controller.dispose()
        controller.dispose()
        precondition(controller.disposed && controller.state == .idle && backend.teardownCount == teardownBefore + 1)
        controller.handlePrepared(token: token2, durationMillis: 5000)
        precondition(controller.state == .idle)

        let encoded = try JSONEncoder().encode(recordedEvents)
        try encoded.write(to: eventsOut)

        // Legacy and selective hello downgrade checks for video/v1.
        var legacy = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "video/v1": "available"],
            operations: ["video/v1": ["play-local", "play-stream", "seek"]]
        )
        precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacy.capabilities["video/v1"] == nil && legacy.operations.isEmpty)

        var oldCap = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "video/v1": "available"],
            operations: ["video/v1": ["play-local", "play-stream", "seek"]]
        )
        precondition(oldCap.downgradeForErrorMessage(#"nativeui: invalid capability "video/v1""#))
        precondition(oldCap.capabilities["video/v1"] == nil && oldCap.operations["video/v1"] == nil)

        var oldOps = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "video/v1": "available"],
            operations: ["video/v1": ["play-local", "play-stream", "seek"]]
        )
        precondition(oldOps.downgradeForErrorMessage(#"nativeui: invalid operation "seek" for capability "video/v1""#))
        precondition(oldOps.capabilities["video/v1"] == nil && oldOps.operations["video/v1"] == nil)

        var pipOnly = MobileHelloNegotiation(
            capabilities: ["navigation/v1": "available", "video/v1": "available"],
            operations: ["video/v1": ["play-local", "play-stream", "seek", "picture-in-picture"]]
        )
        precondition(pipOnly.downgradeForErrorMessage(#"nativeui: invalid operation "picture-in-picture" for capability "video/v1""#))
        precondition(pipOnly.capabilities["video/v1"] == "available" && pipOnly.operations["video/v1"] == ["play-local", "play-stream", "seek"])
    }
}
`

const videoUIKitCatalystChecks = `
import UIKit
import AVFoundation
import AVKit

final class PoppingNavigationController: UINavigationController {
    var reportsPopped = false
    override var viewControllers: [UIViewController] {
        get { reportsPopped ? [] : super.viewControllers }
        set { super.viewControllers = newValue }
    }
}

final class StubCatalystVideoBackend: MobileVideoPlayerBackend {
    var position: Int64 = 0
    func load(url: URL, isStream: Bool, muted: Bool, token: Int) {}
    func play() {}
    func pause() {}
    func seek(toMillis millis: Int64) { position = millis }
    func setMuted(_ muted: Bool) {}
    func currentPositionMillis() -> Int64 { position }
    func teardown() {}
}

final class VideoCatalystApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = VideoCatalystScene.self
        return configuration
    }
}

final class VideoCatalystScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let win = UIWindow(windowScene: scene as! UIWindowScene)
        window = win
        RunLoop.main.perform {
            do {
                try VideoCatalystChecks.run(window: win)
                exit(EXIT_SUCCESS)
            } catch {
                FileHandle.standardError.write(Data("VideoCatalystChecks error: \(error)\n".utf8))
                exit(EXIT_FAILURE)
            }
        }
    }
}

@main
enum VideoCatalystChecks {
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(VideoCatalystApp.self)) }

    static func run(window: UIWindow) throws {
        let fm = FileManager.default
        let appDir = fm.temporaryDirectory.appendingPathComponent("gofastr-uikit-video-\(UUID().uuidString)", isDirectory: true)
        defer { try? fm.removeItem(at: appDir) }
        try fm.createDirectory(at: appDir.appendingPathComponent("clips", isDirectory: true), withIntermediateDirectories: true)
        try Data("stub".utf8).write(to: appDir.appendingPathComponent("clips/demo.mp4"))

        let backend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/" },
            render: { _, _ in #"{"version":1}"# },
            dispatch: { _, _, _ in #"{"version":1}"# },
            command: { _ in #"{"version":1}"# }
        )

        // 1. Real MobileAVPlayerBackend + AVPlayerViewController configuration, containment, accessibility, and teardown.
        let realHost = MobileHost(backend, appDataDirectory: appDir)
        realHost.active = true
        let screenJSON = #"{"route":"/watch","title":"Watch","video":{"localPath":"clips/demo.mp4","title":"Demo clip","posterLabel":"Opening scene","muted":true}}"#
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(screenJSON.utf8))
        let realController = NativeScreenController(screen, host: realHost)
        let realNav = UINavigationController(rootViewController: realController)
        window.rootViewController = realNav
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        realController.loadViewIfNeeded()

        guard let realVideoView = realController.videoPlayer else {
            preconditionFailure("expected MobileVideoPlayerView to be mounted on video-only screen")
        }
        precondition(!realVideoView.isHidden)
        precondition(realVideoView.accessibilityIdentifier == "native.video.root")
        precondition(realVideoView.titleLabel.accessibilityIdentifier == "native.video.title" && realVideoView.titleLabel.text == "Demo clip" && !realVideoView.titleLabel.isHidden)
        precondition(realVideoView.playerContainer.accessibilityIdentifier == "native.video.surface" && realVideoView.playerContainer.accessibilityLabel == "Opening scene")
        precondition(realVideoView.statusLabel.accessibilityIdentifier == "native.video.status" && realVideoView.statusLabel.isHidden)

        let avvc = realVideoView.playerViewController
        precondition(avvc.parent === realController, "AVPlayerViewController must be attached as child VC")
        precondition(avvc.showsPlaybackControls)
        precondition(!avvc.allowsPictureInPicturePlayback)
        precondition(!avvc.updatesNowPlayingInfoCenter)
        if #available(iOS 14.2, *) {
            precondition(!avvc.canStartPictureInPictureAutomaticallyFromInline)
        }
        precondition(avvc.videoGravity == .resizeAspect)
        precondition(realVideoView.shouldPreservePlayback(forPresenting: avvc))
        precondition(!realVideoView.shouldPreservePlayback(forPresenting: UIViewController()))

        // Missing file renders safe error banner and hides broken surface.
        realVideoView.update(MobileVideoPlayer(localPath: "clips/missing.mp4", title: "Missing"))
        precondition(realVideoView.playbackController.state == .error && realVideoView.playbackController.errorCode == .unavailable)
        precondition(realVideoView.playerContainer.isHidden && !realVideoView.statusLabel.isHidden && !(realVideoView.statusLabel.text ?? "").contains("missing.mp4"))

        // Close session disposes video player and detaches AVPlayerViewController cleanly.
        realController.closeSession()
        precondition(realController.videoPlayer == nil)
        precondition(realVideoView.playbackController.disposed)
        precondition(avvc.parent == nil && avvc.player == nil)

        // 2. Deterministic UIKit lifecycle checks (modal pause/dismiss, fullscreen across viewWillDisappear, suspend/resume).
        let host = MobileHost(backend, appDataDirectory: appDir)
        host.active = true
        host.makeVideoBackend = { StubCatalystVideoBackend() }

        let controller = NativeScreenController(screen, host: host)
        let nav = PoppingNavigationController(rootViewController: controller)
        window.rootViewController = nav
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        controller.loadViewIfNeeded()
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        window.layoutIfNeeded()

        guard let videoView = controller.videoPlayer else {
            preconditionFailure("expected MobileVideoPlayerView on deterministic lifecycle screen")
        }
        precondition(controller.view.window != nil && videoView.playbackController.visible)

        let tok = videoView.playbackController.generation
        videoView.playbackController.handlePrepared(token: tok, durationMillis: 5000)
        videoView.playbackController.play()
        precondition(videoView.playbackController.state == .playing)

        let sheet = UIViewController()
        sheet.modalPresentationStyle = .pageSheet
        controller.present(sheet, animated: false)
        precondition(videoView.playbackController.state == .paused && videoView.playbackController.visible)
        videoView.playbackController.handleExternalPlayStateChange(token: tok, playing: true, positionMillis: 100)
        precondition(videoView.playbackController.state == .paused, "must not resume while modal is presented")

        sheet.dismiss(animated: false)
        let deadline = Date().addingTimeInterval(2)
        while controller.presentedViewController != nil && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        precondition(controller.presentedViewController == nil)
        precondition(videoView.playbackController.state == .paused && videoView.playbackController.visible)
        videoView.playbackController.handleExternalPlayStateChange(token: tok, playing: true, positionMillis: 200)
        precondition(videoView.playbackController.state == .playing, "user play after modal dismissal must succeed")

        // Fullscreen playback remains playable after viewWillDisappear clears liveVisible, but still pauses on backgrounding.
        videoView.setFullScreenPresentation(true)
        controller.viewWillDisappear(false)
        precondition(videoView.playbackController.visible && videoView.playbackController.state == .playing)
        videoView.playbackController.pause()
        precondition(videoView.playbackController.state == .paused)
        videoView.playbackController.handleExternalPlayStateChange(token: tok, playing: true, positionMillis: 300)
        precondition(videoView.playbackController.state == .playing, "fullscreen pause -> Play must succeed")
        host.active = false
        controller.suspendReads()
        precondition(!videoView.playbackController.visible && videoView.playbackController.state == .paused)
        videoView.playbackController.handleExternalPlayStateChange(token: tok, playing: true, positionMillis: 350)
        precondition(videoView.playbackController.state == .paused, "backgrounded fullscreen must not resume")
        host.active = true
        controller.resumeVisibleReads()
        precondition(videoView.playbackController.visible)
        videoView.setFullScreenPresentation(false)
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)

        nav.reportsPopped = true
        controller.viewWillDisappear(true)
        nav.reportsPopped = false
        precondition(!videoView.playbackController.disposed && !videoView.playbackController.visible)
        controller.viewWillAppear(true)
        controller.viewDidAppear(true)
        precondition(controller.videoPlayer === videoView && videoView.playbackController.visible, "a cancelled swipe back must keep the player")

        controller.suspendReads()
        precondition(!videoView.playbackController.visible && videoView.playbackController.state == .paused)

        controller.resumeVisibleReads()
        precondition(videoView.playbackController.visible)
        controller.closeSession()

        // 3. Mixed-content layouts: grid, sortable table, and view tree must all mount and attach AVPlayerViewController.
        let mixedScreens: [(String, String)] = [
            ("grid", #"{"route":"/grid","title":"Grid","list":{"grid":{"columns":2},"rows":[{"id":"r1","title":"One","destination":"/one"}]},"video":{"localPath":"clips/demo.mp4","title":"Grid clip"}}"#),
            ("table", #"{"route":"/table","title":"Table","table":{"columns":[{"id":"name","label":"Name"}],"rows":[{"id":"r1","cells":["Alpha"]}]},"video":{"localPath":"clips/demo.mp4","title":"Table clip"}}"#),
            ("view", #"{"route":"/view","title":"View","view":{"kind":"text","text":"Hello"},"video":{"localPath":"clips/demo.mp4","title":"View clip"}}"#),
        ]
        for (name, json) in mixedScreens {
            let mixed = try JSONDecoder().decode(MobileScreen.self, from: Data(json.utf8))
            let vc = NativeScreenController(mixed, host: realHost)
            vc.loadViewIfNeeded()
            guard let mounted = vc.videoPlayer else {
                preconditionFailure("expected MobileVideoPlayerView on mixed \(name) layout")
            }
            precondition(!mounted.isHidden && mounted.playerViewController.parent === vc, "missing child VC on mixed \(name) layout")
            vc.closeSession()
            precondition(vc.videoPlayer == nil && mounted.playbackController.disposed && mounted.playerViewController.parent == nil)
        }

        // 4. In-place list -> grid layout refresh on an already-visible screen must activate replacement and survive header reattach.
        let gridRefreshResponse = #"{"version":1,"screen":{"route":"/items","title":"Items","list":{"grid":{"columns":2},"rows":[{"id":"r1","title":"One","destination":"/one"}]},"video":{"localPath":"clips/demo.mp4","title":"Grid clip","muted":true}}}"#
        let switchBackend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/items" },
            render: { _, _ in gridRefreshResponse },
            dispatch: { _, _, _ in #"{"version":1}"# },
            command: nil
        )
        let switchHost = MobileHost(switchBackend, appDataDirectory: appDir)
        switchHost.active = true
        switchHost.makeVideoBackend = { StubCatalystVideoBackend() }
        let listJSON = #"{"route":"/items","title":"Items","list":{"refreshable":true,"rows":[{"id":"r1","title":"One","destination":"/one"}]},"video":{"localPath":"clips/demo.mp4","title":"List clip","muted":true}}"#
        let listScreen = try JSONDecoder().decode(MobileScreen.self, from: Data(listJSON.utf8))
        let listVC = NativeScreenController(listScreen, host: switchHost)
        let listNav = UINavigationController(rootViewController: listVC)
        window.rootViewController = listNav
        window.makeKeyAndVisible()
        window.layoutIfNeeded()
        listVC.loadViewIfNeeded()
        listVC.viewWillAppear(false)
        listVC.viewDidAppear(false)
        window.layoutIfNeeded()
        let firstPlayer = listVC.videoPlayer
        precondition(firstPlayer != nil && firstPlayer?.playbackController.visible == true)
        switchHost.mutationRevision += 1
        listVC.resumeVisibleReads()
        let switchDeadline = Date().addingTimeInterval(2)
        while (listVC.videoPlayer === firstPlayer || listVC.videoPlayer == nil) && Date() < switchDeadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        window.layoutIfNeeded()
        guard let replacement = listVC.videoPlayer, replacement !== firstPlayer else {
            preconditionFailure("expected replacement video player after list -> grid layout change")
        }
        precondition(firstPlayer?.playbackController.disposed == true)
        precondition(replacement.playbackController.visible, "replacement video player must be resumed on visible screen")

        // Temporary header detach/reattach (as during grid reload) suspends then restores visibility without autoplay.
        let rTok = replacement.playbackController.generation
        replacement.playbackController.handlePrepared(token: rTok, durationMillis: 4000)
        replacement.playbackController.play()
        precondition(replacement.playbackController.state == .playing)
        guard let parentStack = replacement.superview as? UIStackView else {
            preconditionFailure("expected grid video view inside header UIStackView")
        }
        precondition(replacement.window != nil, "expected grid header video attached to window after layout")
        replacement.removeFromSuperview()
        precondition(!replacement.playbackController.visible && replacement.playbackController.state == .paused)
        parentStack.addArrangedSubview(replacement)
        precondition(replacement.playbackController.visible && replacement.playbackController.state == .paused, "reattached header video must restore visibility while staying paused")
        replacement.playbackController.handleExternalPlayStateChange(token: rTok, playing: true, positionMillis: 500)
        precondition(replacement.playbackController.state == .playing, "user play after grid header reattach must succeed")
        listVC.closeSession()

        // 5. Protected screen retirement also clears and disposes video.
        let protectedJSON = #"{"route":"/secret","title":"Secret","protection":{"lockRoute":"/lock"},"video":{"streamUrl":"https://media.example.com/private.mp4","title":"Private clip"}}"#
        let protectedScreen = try JSONDecoder().decode(MobileScreen.self, from: Data(protectedJSON.utf8))
        let protectedController = NativeScreenController(protectedScreen, host: realHost)
        protectedController.loadViewIfNeeded()
        guard let protectedVideo = protectedController.videoPlayer else {
            preconditionFailure("expected protected video player")
        }
        precondition(protectedVideo.playerViewController.parent === protectedController)
        protectedController.retireProtectedScreen()
        precondition(protectedController.videoPlayer == nil && protectedVideo.playbackController.disposed && protectedVideo.playerViewController.parent == nil)
    }
}
`
