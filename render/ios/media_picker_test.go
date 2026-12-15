package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

func TestMediaPickSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrMediaPicker.swift": {
			"configuration.selection = .ordered",
			"configuration.selectionLimit = request.maxItems",
			"configuration.preferredAssetRepresentationMode = .current",
			"O_RDONLY | O_NOFOLLOW | O_NONBLOCK",
			"info.st_mode & S_IFMT == S_IFREG",
			"precondition(!Thread.isMainThread)",
			"guard let url, !Thread.isMainThread else",
			"loadFileRepresentation",
			"static func contractSupportsMediaPick(",
			"sniffISOFTYP",
			"isWebMHeader",
			"parseWebPDimensions",
			"isHEIFPhotoHeader",
			"normalizePhoto",
			"CGImageSourceCreateThumbnailAtIndex",
			"kCGImageSourceCreateThumbnailWithTransform: true",
			"stream.importValidatedDescriptorWithPrefix",
			"stream.importValidatedMemoryData",
			"stream.finishMultiImport()",
		},
		"GofastrNative.swift": {
			`"photos/v1": backend.fileStreams != nil ? "available" : "unavailable"`,
			`if backend.fileStreams != nil { operations["photos/v1"] = ["pick-media"] }`,
			"var supportsMediaPick: Bool { mediaPickEnabled && backend.fileStreams != nil }",
			"MobileMediaPickerPolicy.contractSupportsMediaPick(",
			"if files.isMediaPick && !host.supportsMediaPick",
			"mediaPickSupported: host.supportsMediaPick",
		},
		"GofastrForeground.swift": {
			"protocol MobileStreamForegroundTask: MobileForegroundTask",
			"if let mediaPick = model.mediaPick",
			"MobileMediaPickTask(",
		},
		"GofastrComponents.swift": {
			`nativeui: media pick requires streamed files`,
			`removeOperations(["pick-media"], for: "photos/v1")`,
		},
	}, "%s lost a media-picker contract")

	pickerSrc := readSource(t, Sources, "GofastrMediaPicker.swift")
	for _, forbidden := range []string{"PHPhotoLibrary", "loadObject(", "Data(contentsOf:", "UIImageWriteToSavedPhotosAlbum"} {
		if strings.Contains(pickerSrc, forbidden) {
			t.Errorf("GofastrMediaPicker.swift must not use forbidden API %s", forbidden)
		}
	}
}

func TestMediaPickUIKitSimulatorZeroWarnings(t *testing.T) {
	requireSwift(t)
	// Strict -warnings-as-errors typecheck on Foundation media-picker sources (macOS SDK).
	macDir := t.TempDir()
	macArgs := []string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-typecheck", "-warnings-as-errors",
		"-module-cache-path", sharedSwiftModuleCache(t, "macosx", macDir)}
	macArgs = append(macArgs, swiftSources(t, macDir, Sources,
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrMediaPicker.swift",
	)...)
	requireXcrun(t, "iOS media-picker Foundation sources failed macOS -warnings-as-errors typecheck", macArgs...)

	// Full UIKit renderer typecheck under iOS Simulator SDK with zero warnings in touched/new files.
	fullDir := t.TempDir()
	fullArgs := uikitSimulatorArguments(t, fullDir, "-parse-as-library", "-typecheck")
	fullArgs = append(fullArgs, swiftDirectorySources(t, fullDir, Sources)...)
	output, err := exec.CommandContext(t.Context(), "xcrun", fullArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("UIKit renderer with media picker failed simulator typecheck: %v\n%s", err, output)
	}
	watched := []string{
		"GofastrMediaPicker.swift",
		"GofastrFiles.swift",
		"GofastrFileStreams.swift",
		"GofastrFileController.swift",
		"GofastrForeground.swift",
		"GofastrNative.swift",
		"GofastrComponents.swift",
	}
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, file := range watched {
			if strings.Contains(line, file) {
				t.Fatalf("unexpected Swift warning in %s:\n%s", file, line)
			}
		}
	}
}

func TestMediaPickSwiftPolicyAndNegotiation(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	outDir := filepath.Join(directory, "artifacts")
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, directory, "media-picker-policy-checks",
		"import Foundation\nimport CoreGraphics\nimport ImageIO\nimport UniformTypeIdentifiers\n"+draftDTOs(t)+mediaPickerPolicyChecks,
		"media picker policy checks do not compile",
		"media picker policy or negotiation regression",
		sources, []string{outDir})

	// Verify normalized JPEG emitted by Swift decodes cleanly in Go.
	normJPEG, err := os.ReadFile(filepath.Join(outDir, "normalized.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(normJPEG))
	if err != nil || cfg.Width != 48 || cfg.Height != 64 {
		t.Fatalf("normalized JPEG dimensions = %dx%d err=%v, want 48x64 (rotated and capped)", cfg.Width, cfg.Height, err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(normJPEG)); err != nil {
		t.Fatalf("normalized JPEG failed full Go decode: %v", err)
	}
}

func TestMediaPickUIKitCatalystEndToEnd(t *testing.T) {
	ctx := t.Context()
	scratchRoot := t.TempDir()
	var mu sync.Mutex
	var receivedBatches [][]photos.MediaItem
	var receivedBytes [][][]byte
	var activeTransferIDs []string

	mixedReq := &photos.MediaPickRequest{
		Title:             "Choose photos and videos",
		Kinds:             []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems:          5,
		MaxItemBytes:      256 << 10,
		MaxTotalBytes:     512 << 10,
		MaxImageDimension: 128,
	}
	noDimCapReq := &photos.MediaPickRequest{
		Title:             "Photos without dim cap",
		Kinds:             []photos.MediaKind{photos.MediaPhoto},
		MaxItems:          2,
		MaxItemBytes:      256 << 10,
		MaxTotalBytes:     512 << 10,
		MaxImageDimension: 0,
	}
	tightTotalReq := &photos.MediaPickRequest{
		Title:         "Tight total budget",
		Kinds:         []photos.MediaKind{photos.MediaPhoto, photos.MediaVideo},
		MaxItems:      4,
		MaxItemBytes:  80 << 10,
		MaxTotalBytes: 90 << 10,
	}
	videoOnlyReq := &photos.MediaPickRequest{
		Title:         "Videos only",
		Kinds:         []photos.MediaKind{photos.MediaVideo},
		MaxItems:      2,
		MaxItemBytes:  256 << 10,
		MaxTotalBytes: 512 << 10,
	}

	app, err := nativeui.New("/media", nativeui.Route{
		Path: "/media",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Media",
				Text:  "Pick photos and videos",
				Actions: []nativeui.Action{
					{ID: "pick-mixed", Label: "Pick mixed"},
					{ID: "pick-nodim", Label: "Pick no dim cap"},
					{ID: "pick-tight", Label: "Pick tight"},
					{ID: "pick-video", Label: "Pick video"},
				},
			}, nil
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
					blobs = append(blobs, data)
					items = append(items, item)
				}
				mu.Lock()
				receivedBatches = append(receivedBatches, items)
				receivedBytes = append(receivedBytes, blobs)
				mu.Unlock()
				return nativeui.Result{Announcement: "Imported mixed batch"}, nil
			},
			"nodim": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("nodim continuation should not run on invalid photo")
				return nativeui.Result{}, nil
			},
			"tight": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("tight continuation should not run on over-budget batch")
				return nativeui.Result{}, nil
			},
			"video": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("video continuation should not run on rejected container")
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/protected",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:      "Protected",
				Text:       "Protected media",
				Protection: &nativeui.ScreenProtection{LockRoute: "/media"},
				Actions:    []nativeui.Action{{ID: "pick-video", Label: "Pick video"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick-video": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "video", MediaPick: videoOnlyReq}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"video": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("protected continuation should not run after privacy lock")
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Build a multi-chunk MP4 fixture (> 32 KiB) so streaming writes multiple chunks.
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
	if err := os.WriteFile(mp4Path, mp4Fixture, 0o600); err != nil {
		t.Fatal(err)
	}

	var writeChunks int
	var rawWireMessages []string

	handler := func(line string) (string, error) {
		if strings.HasPrefix(line, "STREAM:") {
			var req struct {
				Op        string `json:"op"`
				ID        string `json:"id"`
				Dir       string `json:"dir"`
				Name      string `json:"name"`
				MediaType string `json:"mediaType"`
				Data      string `json:"data"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "STREAM:")), &req); err != nil {
				return "", err
			}
			var callErr error
			switch req.Op {
			case "beginImport":
				mu.Lock()
				activeTransferIDs = append(activeTransferIDs, req.ID)
				mu.Unlock()
				callErr = iosfilebind.BeginImport(req.ID, scratchRoot, req.Name, req.MediaType)
			case "writeImport":
				raw, err := base64.StdEncoding.DecodeString(req.Data)
				if err != nil {
					callErr = err
				} else {
					mu.Lock()
					writeChunks++
					mu.Unlock()
					callErr = iosfilebind.WriteImport(req.ID, raw)
				}
			case "finishImport":
				callErr = iosfilebind.FinishImport(req.ID)
			case "finishMultiImport":
				callErr = iosfilebind.FinishMultiImport(req.ID)
			case "check":
				callErr = iosfilebind.Check(req.ID)
			case "cancel":
				iosfilebind.Cancel(req.ID)
			case "release":
				iosfilebind.Release(req.ID)
			}
			if callErr != nil {
				out, _ := json.Marshal(map[string]string{"error": callErr.Error()})
				return string(out), nil
			}
			return "{}", nil
		}

		legacy := false
		raw := line
		if strings.HasPrefix(line, "LEGACY:") {
			legacy = true
			raw = strings.TrimPrefix(line, "LEGACY:")
		}
		mu.Lock()
		rawWireMessages = append(rawWireMessages, raw)
		mu.Unlock()

		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
			return "", err
		}
		if legacy && cmd.Kind == "hello" && cmd.Hello != nil {
			for _, op := range cmd.Hello.Operations[nativeui.CapabilityPhotos] {
				if op == photos.PickMedia {
					out, _ := json.Marshal(nativeui.Reply{
						Version: nativeui.ProtocolVersion,
						Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation "pick-media" for capability "photos/v1"`},
					})
					return string(out), nil
				}
			}
		}
		reply := rt.Handle(ctx, cmd)
		out, err := json.Marshal(reply)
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
	if batch[2].Kind != photos.MediaVideo || batch[2].Name != "clip.mp4" || batch[2].MediaType != "video/mp4" || batch[2].Size != int64(len(mp4Fixture)) || batch[2].Width != 1920 || batch[2].Height != 1080 || batch[2].DurationMillis != 4200 {
		t.Fatalf("item 2 (MP4) mismatch: %+v", batch[2])
	}
	if !bytes.Equal(receivedBytes[0][2], mp4Fixture) {
		t.Fatal("streamed MP4 bytes did not match fixture")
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
	// Verify every transferred filebridge ticket was cleaned up / settled.
	for _, id := range activeTransferIDs {
		if iosfilebind.Check(id) == nil {
			t.Fatalf("leaked active filebridge transfer %q", id)
		}
	}
	// Verify zero leftover scratch files exist in scratchRoot.
	entries, err := os.ReadDir(scratchRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("leftover scratch files after settlement/cancellation: %d", len(entries))
	}
	// Verify zero OS paths or file:// URLs crossed the wire in any file-result command.
	for _, msg := range rawWireMessages {
		if strings.Contains(msg, `"file-result"`) {
			if strings.Contains(msg, fixtureDir) || strings.Contains(msg, scratchRoot) || strings.Contains(msg, "file://") || strings.Contains(msg, "/var/") || strings.Contains(msg, "/tmp/") {
				t.Fatalf("OS path leaked onto wire in file-result: %s", msg)
			}
		}
	}
	// Verify settled JPEG outputs decode cleanly in Go.
	for idx := 0; idx <= 1; idx++ {
		img, err := jpeg.Decode(bytes.NewReader(receivedBytes[0][idx]))
		if err != nil {
			t.Fatalf("settled photo %d failed Go JPEG decode: %v", idx, err)
		}
		if img.Bounds().Dx() != batch[idx].Width || img.Bounds().Dy() != batch[idx].Height {
			t.Fatalf("settled photo %d bounds %v != reported %dx%d", idx, img.Bounds(), batch[idx].Width, batch[idx].Height)
		}
		// Verify no GPS / camera make/model ASCII strings leaked into JPEG bytes.
		if bytes.Contains(receivedBytes[0][idx], []byte("SecretCamera")) || bytes.Contains(receivedBytes[0][idx], []byte("PrivateGPSComment")) {
			t.Fatalf("settled photo %d leaked stripped metadata", idx)
		}
	}
	// Ensure image package is referenced for compilation consistency.
	_ = image.Pt(1, 1)
}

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
        GofastrIOSFileStreams(
            chunkSize: chunkSize,
            beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil else { throw MobileFileAccess.Failure.invalid }
                    openFile = (name, mediaType, Data())
                }
            },
            writeImport: { [self] id, data in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard var current = openFile else { throw MobileFileAccess.Failure.invalid }
                    guard !data.isEmpty, data.count <= chunkSize else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile = current
                    writeCalls += 1
                    maxObservedChunk = max(maxObservedChunk, data.count)
                }
            },
            finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishedFiles.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    openFile = nil
                }
            },
            finishMultiImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil, !finishedFiles.isEmpty else { throw MobileFileAccess.Failure.invalid }
                    multiFinished = true
                }
            },
            readExport: { _ in Data() },
            check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
            },
            cancel: { [self] id in lock.withLock { cancelledIDs.append(id); openFile = nil } },
            release: { [self] id in lock.withLock { releasedIDs.append(id); openFile = nil } }
        )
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
    var body: [UInt8] = [
        0x42, 0x86, 0x81, 0x01,
        0x42, 0xF7, 0x81, 0x01,
        0x42, 0xF2, 0x81, 0x04,
        0x42, 0xF3, 0x81, 0x08,
        0x42, 0x82, UInt8(0x80 | docType.utf8.count),
    ]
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
    let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                        space: cs, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    ctx.setFillColor(CGColor(srgbRed: 0.2, green: 0.6, blue: 0.9, alpha: 1.0))
    ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
    let img = ctx.makeImage()!
    let dest = CGImageDestinationCreateWithURL(url as CFURL, utType as CFString, 1, nil)!
    var props: [CFString: Any] = [:]
    if includeMetadata {
        props[kCGImagePropertyOrientation] = orientation
        props[kCGImagePropertyGPSDictionary] = [
            kCGImagePropertyGPSLatitude: 37.7749,
            kCGImagePropertyGPSLongitude: 122.4194,
            kCGImagePropertyGPSLatitudeRef: "N",
            kCGImagePropertyGPSLongitudeRef: "W"
        ]
        props[kCGImagePropertyTIFFDictionary] = [
            kCGImagePropertyTIFFMake: "SecretCamera",
            kCGImagePropertyTIFFModel: "ModelX"
        ]
        props[kCGImagePropertyExifDictionary] = [
            kCGImagePropertyExifUserComment: "PrivateGPSComment"
        ]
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

        // Report supported video metadata independently of invalid fields.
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

        // 1. MobileHelloNegotiation selective downgrade for photos/v1 pick-media.
        do {
            // 1a. Pick-media only: downgrading strips photos/v1 ops AND sets photos/v1 unavailable, preserving files/v1.
            for msg in [
                #"nativeui: invalid operation "pick-media" for capability "photos/v1""#,
                #"nativeui: invalid operation for capability "photos/v1""#,
                #"nativeui: invalid operations for capability "photos/v1""#,
                "nativeui: media pick requires streamed files",
            ] {
                let initial = MobileHelloNegotiation(
                    capabilities: ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "photos/v1": "available"],
                    operations: ["files/v1": ["stream", "multi-import", "bookmarks"], "photos/v1": ["pick-media"]]
                )
                let downgraded = initial.retry(protocolError: msg)
                precondition(downgraded != nil, "expected downgrade for \(msg)")
                precondition(downgraded!.operations["photos/v1"] == nil, "pick-media-only ops should be removed")
                precondition(downgraded!.capabilities["photos/v1"] == "unavailable", "pick-media-only cap should become unavailable")
                precondition(downgraded!.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "files/v1 must stay intact")
            }

            // 1b. Combined library+save+pick-media: downgrading strips ONLY pick-media and preserves library+save & available.
            let combined = MobileHelloNegotiation(
                capabilities: ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "photos/v1": "available"],
                operations: ["files/v1": ["stream", "multi-import", "bookmarks"], "photos/v1": ["library", "save", "pick-media"]]
            )
            let combinedNext = combined.retry(protocolError: #"nativeui: invalid operation "pick-media" for capability "photos/v1""#)!
            precondition(combinedNext.operations["photos/v1"] == ["library", "save"])
            precondition(combinedNext.capabilities["photos/v1"] == "available")
            precondition(combinedNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"])

            // 1c. Pre-operations legacy runtime ("nativeui: invalid command"):
            let legacyOnly = MobileHelloNegotiation(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]]
            ).retry(transportError: "nativeui: invalid command")!
            precondition(!legacyOnly.includeOperations && legacyOnly.capabilities["photos/v1"] == "unavailable")

            let legacyWithLib = MobileHelloNegotiation(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["library", "pick-media"], "files/v1": ["stream"]]
            ).retry(transportError: "nativeui: invalid command")!
            precondition(!legacyWithLib.includeOperations && legacyWithLib.capabilities["photos/v1"] == "available")

            // 1d. contractSupportsMediaPick gating.
            precondition(MobileMediaPickerPolicy.contractSupportsMediaPick(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]],
                advertised: true
            ))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["library"], "files/v1": ["stream"]],
                advertised: true
            ))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["multi-import"]],
                advertised: true
            ))
            precondition(!MobileMediaPickerPolicy.contractSupportsMediaPick(
                capabilities: ["photos/v1": "available", "files/v1": "available"],
                operations: ["photos/v1": ["pick-media"], "files/v1": ["stream"]],
                advertised: false
            ))
        }

        // 2. ISO-BMFF ftyp & EBML WebM 1:1 parity with device/photos/media.go.
        do {
            for brand in ["isom", "iso2", "mp41", "mp42", "avc1", "M4V ", "m4v ", "3gp4", "dash", "msnv"] {
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp(brand, ["isom", "mp42"])) == "video/mp4", "accept MP4 \(brand)")
            }
            // Zero-slot compat skipping.
            var zeroCompat = ftyp("isom", ["isom", "mp42"])
            zeroCompat[16] = 0; zeroCompat[17] = 0; zeroCompat[18] = 0; zeroCompat[19] = 0
            precondition(MobileMediaPickerPolicy.sniffMediaType(zeroCompat) == "video/mp4")

            precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("qt  ", ["qt  "])) == "video/quicktime")
            precondition(MobileMediaPickerPolicy.sniffMediaType(ebmlHeader(docType: "webm")) == "video/webm")

            let webm8ByteVint: [UInt8] = [
                0x1A, 0x45, 0xDF, 0xA3,
                0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x0B,
                0x42, 0x86, 0x81, 0x01,
                0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D,
            ]
            precondition(MobileMediaPickerPolicy.sniffMediaType(webm8ByteVint) == "video/webm")

            // Rejected major & compat brands.
            for bad in ["heic", "heix", "hevc", "hevx", "heim", "heis", "hevm", "hevs",
                        "mif1", "msf1", "miaf", "avif", "avis",
                        "M4A ", "m4a ", "M4B ", "m4b ", "M4P ", "m4p ", "f4a ", "f4b ", "F4A ", "F4B ",
                        "jp2 ", "jpx ", "jpm ", "jxl "] {
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp(bad, ["isom"])) == nil, "reject major \(bad)")
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("isom", [bad])) == nil, "reject compat \(bad)")
                precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("qt  ", [bad])) == nil, "reject qt compat \(bad)")
            }
            precondition(MobileMediaPickerPolicy.sniffMediaType(ftyp("XXXX", ["isom"])) == nil)
            // Truncated ftyp box.
            var truncFtyp = ftyp("isom", ["mp42"])
            truncFtyp[3] = 32
            precondition(MobileMediaPickerPolicy.sniffMediaType(truncFtyp) == nil)
            // Unaligned ftyp box.
            var unalignedFtyp = ftyp("isom", ["mp42"])
            unalignedFtyp[3] = 18
            precondition(MobileMediaPickerPolicy.sniffMediaType(unalignedFtyp) == nil)
            // Non-WebM EBML / Matroska / stubs.
            precondition(MobileMediaPickerPolicy.sniffMediaType(ebmlHeader(docType: "matroska")) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3]) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D]) == nil)
            precondition(MobileMediaPickerPolicy.sniffMediaType([0x1A, 0x45, 0xDF, 0xA3, 0x84, 0x42, 0x86, 0x81, 0x01]) == nil)

            // HEIF detection distinguishes HEIC/HEIF photos from M4A/AVIF/MP4.
            precondition(MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("heic", ["mif1", "heic"])))
            precondition(MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("mif1", ["heic"])))
            precondition(!MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("M4A ", ["isom"])))
            precondition(!MobileMediaPickerPolicy.isHEIFPhotoHeader(ftyp("isom", ["mp42"])))
        }

        // 3. Request validation & wire serialization.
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

            // Unsuccessful MobileFileResult never includes media payload on wire.
            let sampleResult = MobileMediaPickResult(items: [MobileMediaItem(kind: "photo", name: "a.jpg", mediaType: "image/jpeg", size: 10, width: 10, height: 10)])
            for status: MobileFileStatus in [.cancelled, .denied, .unsupported, .failed] {
                let wire = MobileFileResult(status: status, media: sampleResult).wire
                precondition(wire["media"] == nil, "status \(status) must omit media")
            }
            let okWire = MobileFileResult(status: .completed, media: sampleResult).wire
            precondition(okWire["media"] != nil)

            // Filename sanitization strips paths and fixes HEIC extension.
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("IMG_0042.HEIC", kind: "photo", mediaType: "image/jpeg", index: 0) == "IMG_0042.jpg")
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("../secret/a.jpg", kind: "photo", mediaType: "image/jpeg", index: 0) == "photo-1.jpg")
            precondition(MobileMediaPickerPolicy.sanitizeDisplayName("/tmp/clip.mp4", kind: "video", mediaType: "video/mp4", index: 1) == "video-2.mp4")
        }

        // 4. Photo normalization (rotation + maxImageDimension cap + EXIF/GPS stripping + HEIC->JPEG) and unconditional validation.
        do {
            let workDir = outDir.appendingPathComponent("work", isDirectory: true)
            try FileManager.default.createDirectory(at: workDir, withIntermediateDirectories: true)

            // 4a. 128x96 JPEG with orientation=6 (.right -> becomes 96x128), capped at 64 -> 48x64, metadata stripped.
            let jpgURL = workDir.appendingPathComponent("rotated.jpg")
            writeTestImage(to: jpgURL, utType: UTType.jpeg.identifier, width: 128, height: 96, orientation: 6, includeMetadata: true)

            let mock = MediaMockBridge(chunkSize: 512)
            let stream = MobileFileStream(mock.bridge, id: "t-photo", directory: workDir.path)
            let req = MobileMediaPick(title: "Photos", kinds: ["photo"], maxItems: 4, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20, maxImageDimension: 64)
            let item = try runOffMain {
                try MobileMediaPickerPolicy.processMediaFile(at: jpgURL, suggestedName: "rotated.jpg", index: 0, request: req, stream: stream, remainingTotalBytes: req.maxTotalBytes)
            }
            precondition(item.kind == "photo" && item.mediaType == "image/jpeg" && item.name == "rotated.jpg")
            precondition(item.width == 48 && item.height == 64, "got \(item.width)x\(item.height)")
            precondition(mock.finishedFiles.count == 1)
            let emittedJPEG = mock.finishedFiles[0].data
            assertNoPrivateMetadata(in: emittedJPEG, context: "normalized JPEG")
            try emittedJPEG.write(to: outDir.appendingPathComponent("normalized.jpg"))

            // 4b. HEIC -> normalized JPEG with EXIF/GPS stripped and IMG_0042.HEIC -> IMG_0042.jpg.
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

                // HEIC must be rejected on video-only request!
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

            // 4c. PNG stays PNG and strips metadata.
            let pngURL = workDir.appendingPathComponent("icon.png")
            writeTestImage(to: pngURL, utType: UTType.png.identifier, width: 32, height: 24, orientation: 1, includeMetadata: true)
            let pngMock = MediaMockBridge(chunkSize: 512)
            let pngStream = MobileFileStream(pngMock.bridge, id: "t-png", directory: workDir.path)
            let pngItem = try runOffMain {
                try MobileMediaPickerPolicy.processMediaFile(at: pngURL, suggestedName: "icon.png", index: 0, request: req, stream: pngStream, remainingTotalBytes: req.maxTotalBytes)
            }
            precondition(pngItem.mediaType == "image/png" && pngItem.name == "icon.png" && pngItem.width == 32 && pngItem.height == 24)
            assertNoPrivateMetadata(in: pngMock.finishedFiles[0].data, context: "PNG")

            // 4d. Unconditional photo validation with maxImageDimension == 0.
            let noDimReq = MobileMediaPick(title: "No dim cap", kinds: ["photo"], maxItems: 2, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20, maxImageDimension: 0)
            let badFixtures: [(String, [UInt8])] = [
                ("trunc.jpg", [0xFF, 0xD8, 0xFF]),
                ("bad.png", [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0, 0, 0, 0, 0x42, 0x41, 0x44, 0x21]),
                ("chunkless.webp", Array("RIFF".utf8) + [4, 0, 0, 0] + Array("WEBP".utf8)),
                ("huge.webp", vp8xWebP(width: 16385, height: 16)),
                ("text.jpg", Array("not an image".utf8)),
            ]
            for (fname, bytes) in badFixtures {
                let u = workDir.appendingPathComponent(fname)
                try Data(bytes).write(to: u)
                let m = MediaMockBridge(chunkSize: 512)
                let s = MobileFileStream(m.bridge, id: "bad-\(fname)", directory: workDir.path)
                var threw = false
                do {
                    _ = try runOffMain {
                        try MobileMediaPickerPolicy.processMediaFile(at: u, suggestedName: fname, index: 0, request: noDimReq, stream: s, remainingTotalBytes: noDimReq.maxTotalBytes)
                    }
                } catch { threw = true }
                precondition(threw && m.finishedFiles.isEmpty, "must reject invalid photo \(fname) even when maxImageDimension == 0")
            }

            // 4e. Valid WebP within bounds streams directly; symlink rejected.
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
                _ = try runOffMain {
                    try MobileMediaPickerPolicy.processMediaFile(at: linkURL, suggestedName: "link.webp", index: 0, request: noDimReq, stream: linkStream, remainingTotalBytes: noDimReq.maxTotalBytes)
                }
            } catch { linkThrew = true }
            precondition(linkThrew && linkMock.finishedFiles.isEmpty, "symlink must be rejected via O_NOFOLLOW")

            // 4f. Multi-chunk video streaming enforces chunkSize cap without loading whole buffer.
            var mp4 = ftyp("isom", ["isom", "mp42"])
            mp4.append(contentsOf: [UInt8](repeating: 0x5A, count: 4096))
            let mp4URL = workDir.appendingPathComponent("clip.mp4")
            try Data(mp4).write(to: mp4URL)
            let vidMock = MediaMockBridge(chunkSize: 512)
            let vidStream = MobileFileStream(vidMock.bridge, id: "t-vid", directory: workDir.path)
            let mixed = MobileMediaPick(title: "Mixed", kinds: ["photo", "video"], maxItems: 2, maxItemBytes: 1 << 20, maxTotalBytes: 2 << 20)
            let vidItem = try runOffMain {
                try MobileMediaPickerPolicy.processMediaFile(
                    at: mp4URL, suggestedName: "clip.mp4", index: 0, request: mixed, stream: vidStream, remainingTotalBytes: mixed.maxTotalBytes,
                    videoMetadataProber: { _ in MobileMediaVideoMetadata(width: 1280, height: 720, durationMillis: 3100) }
                )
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

    func presentMediaPicker(
        request: MobileMediaPick,
        from source: UIViewController,
        onSelect: @escaping ([MobileMediaPickerItem]) -> Void,
        onCancel: @escaping () -> Void
    ) -> UIViewController? {
        presentCalls += 1
        lastRequest = request
        let vc = UIViewController()
        vc.view.backgroundColor = .systemBackground
        source.present(vc, animated: false, completion: nil)
        DispatchQueue.main.async {
            self.nextAction?(request, onSelect, onCancel)
        }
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

    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(MediaCatalystAppDelegate.self))
    }

    static func expect(_ cond: Bool, _ msg: String) {
        guard cond else {
            FileHandle.standardError.write(Data(("FAIL: " + msg + "\n").utf8))
            exit(EXIT_FAILURE)
        }
    }

    static func wait(_ msg: @autoclosure () -> String, _ ready: () -> Bool) {
        let deadline = Date().addingTimeInterval(15)
        while !ready() && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        expect(ready(), msg())
    }

    static func exchange(_ line: String) throws -> String {
        pipeLock.lock()
        defer { pipeLock.unlock() }
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
        guard let reply = readLine() else {
            throw NSError(domain: "MediaPipe", code: 1)
        }
        return reply
    }

    static func makePipeStreams() -> GofastrIOSFileStreams {
        func sendStream(_ payload: [String: Any]) throws {
            let data = try JSONSerialization.data(withJSONObject: payload)
            let reply = try exchange("STREAM:" + String(decoding: data, as: UTF8.self))
            let obj = (try? JSONSerialization.jsonObject(with: Data(reply.utf8))) as? [String: Any]
            if let err = obj?["error"] as? String {
                throw NSError(domain: "StreamBridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err])
            }
        }
        return GofastrIOSFileStreams(
            chunkSize: 16 << 10,
            beginImport: { id, dir, name, mediaType in
                try sendStream(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
            },
            writeImport: { id, data in
                try sendStream(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            },
            finishImport: { id in
                try sendStream(["op": "finishImport", "id": id])
            },
            finishMultiImport: { id in
                try sendStream(["op": "finishMultiImport", "id": id])
            },
            readExport: { _ in Data() },
            check: { id in
                try sendStream(["op": "check", "id": id])
            },
            cancel: { id in
                try? sendStream(["op": "cancel", "id": id])
            },
            release: { id in
                try? sendStream(["op": "release", "id": id])
            }
        )
    }

    static func makeHost(presenter: StubMediaPickerPresenter, legacy: Bool = false) -> MobileHost {
        let streams = makePipeStreams()
        let foreground = MobileForegroundCoordinator()
        foreground.mediaPickerPresenter = presenter
        foreground.mediaVideoMetadataProber = { url in
            let name = url.lastPathComponent.lowercased()
            if name.hasSuffix(".mp4") {
                return MobileMediaVideoMetadata(width: 1920, height: 1080, durationMillis: 4200)
            }
            if name.hasSuffix(".mov") {
                return MobileMediaVideoMetadata(width: 0, height: 0, durationMillis: 1500)
            }
            return nil
        }
        let backend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/media" },
            render: { _, _ in "{}" },
            dispatch: { _, _, _ in "{}" },
            command: { raw in try exchange(legacy ? "LEGACY:" + raw : raw) },
            fileStreams: streams
        )
        let host = MobileHost(backend, foreground: foreground)
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.error == nil {
                connected = true
            }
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

    /// Creates a temporary file provider item whose temp file is DELETED IMMEDIATELY
    /// when loadFileRepresentation's completion handler returns (matching iOS PHPicker).
    static func ephemeralItem(
        typeID: String,
        suggestedName: String,
        filename: String,
        bytes: Data,
        delaySeconds: TimeInterval = 0
    ) -> MobileMediaPickerItem {
        MobileMediaPickerItem(
            registeredTypeIdentifiers: [typeID],
            suggestedName: suggestedName,
            conformsToTypeIdentifier: { requested in
                guard let a = UTType(typeID), let b = UTType(requested) else { return false }
                return a.conforms(to: b)
            },
            loadFileRepresentation: { _, completion in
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
                    // Immediately delete temp file as soon as completion returns!
                    try? FileManager.default.removeItem(at: tempDir)
                }
                return progress
            }
        )
    }

    static func makeImageData(utType: String, width: Int, height: Int) -> Data {
        let cs = CGColorSpace(name: CGColorSpace.sRGB)!
        let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                            space: cs, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        ctx.setFillColor(CGColor(srgbRed: 0.8, green: 0.3, blue: 0.2, alpha: 1.0))
        ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        let img = ctx.makeImage()!
        let buf = NSMutableData()
        let dest = CGImageDestinationCreateWithData(buf, utType as CFString, 1, nil)!
        let props: [CFString: Any] = [
            kCGImagePropertyGPSDictionary: [kCGImagePropertyGPSLatitude: 37.7, kCGImagePropertyGPSLongitude: 122.4],
            kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFMake: "SecretCamera"],
            kCGImagePropertyExifDictionary: [kCGImagePropertyExifUserComment: "PrivateGPSComment"],
        ]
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
        let body: [UInt8] = [
            0x42, 0x86, 0x81, 0x01,
            0x42, 0x82, 0x84, 0x77, 0x65, 0x62, 0x6D,
        ]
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

        // Scenario 1: Ordered mixed 5-item batch (JPEG + HEIC->JPEG + multi-chunk MP4 + MOV + WebM).
        let jpgData = makeImageData(utType: UTType.jpeg.identifier, width: 200, height: 100)
        let heicSupported = ((CGImageDestinationCopyTypeIdentifiers() as? [String]) ?? []).contains("public.heic")
        let secondPhotoType = heicSupported ? "public.heic" : UTType.jpeg.identifier
        let secondPhotoData = makeImageData(utType: secondPhotoType, width: 90, height: 60)
        let movData = makeFTYP("qt  ", ["qt  "])
        let webmData = makeWebM()

        var step1Completed = false
        presenter.nextAction = { req, onSelect, _ in
            expect(req.maxItems == 5 && req.allowsPhoto && req.allowsVideo, "mixed request received")
            onSelect([
                ephemeralItem(typeID: UTType.jpeg.identifier, suggestedName: "vacation.jpg", filename: "vacation.jpg", bytes: jpgData),
                ephemeralItem(typeID: secondPhotoType, suggestedName: "IMG_1001.HEIC", filename: "IMG_1001.HEIC", bytes: secondPhotoData),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "clip.mp4", filename: "clip.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.quickTimeMovie.identifier, suggestedName: "reel.mov", filename: "reel.mov", bytes: movData),
                ephemeralItem(typeID: UTType.movie.identifier, suggestedName: "sample.webm", filename: "sample.webm", bytes: webmData),
            ])
            step1Completed = true
        }
        runAction(screen, id: "pick-mixed", host: host) { step1Completed }
        wait("mixed announcement settled") { screen.view.accessibilityElements != nil || !host.foreground.isActive }

        // Scenario 2: Unconditional photo header validation with MaxImageDimension == 0 rejects truncated JPEG.
        var step2Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([
                ephemeralItem(typeID: UTType.jpeg.identifier, suggestedName: "trunc.jpg", filename: "trunc.jpg", bytes: Data([0xFF, 0xD8, 0xFF])),
            ])
            step2Done = true
        }
        runAction(screen, id: "pick-nodim", host: host) { step2Done }

        // Scenario 3: Combined MaxTotalBytes exceeded on 2nd item rolls back 1st staged item cleanly.
        var step3Done = false
        var mp4ChunkA = makeFTYP("isom", ["isom", "mp42"])
        mp4ChunkA.append(Data(repeating: 0x11, count: 55 * 1024))
        var mp4ChunkB = makeFTYP("isom", ["isom", "mp42"])
        mp4ChunkB.append(Data(repeating: 0x22, count: 55 * 1024))
        presenter.nextAction = { _, onSelect, _ in
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "a.mp4", filename: "a.mp4", bytes: mp4ChunkA),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "b.mp4", filename: "b.mp4", bytes: mp4ChunkB),
            ])
            step3Done = true
        }
        runAction(screen, id: "pick-tight", host: host) { step3Done }

        // Scenario 4: > MaxItems rejected immediately.
        var step4Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "1.mp4", filename: "1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "2.mp4", filename: "2.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "3.mp4", filename: "3.mp4", bytes: mp4Bytes),
            ])
            step4Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step4Done }

        // Scenario 5: Invalid container (ftypheic masquerading as video) on video-only request rejected.
        var step5Done = false
        presenter.nextAction = { _, onSelect, _ in
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "fake.mp4", filename: "fake.mp4", bytes: makeFTYP("heic", ["mif1", "heic"])),
            ])
            step5Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step5Done }

        // Scenario 6: User cancel settles cleanly.
        var step6Done = false
        presenter.nextAction = { _, _, onCancel in
            onCancel()
            step6Done = true
        }
        runAction(screen, id: "pick-video", host: host) { step6Done }

        // Scenario 7: Scene backgrounding (suspendFileStreams) mid-load cancels & cleans up staged scratch.
        var step7Started = false
        presenter.nextAction = { _, onSelect, _ in
            step7Started = true
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow1.mp4", filename: "slow1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow2.mp4", filename: "slow2.mp4", bytes: mp4Bytes, delaySeconds: 0.4),
            ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) {
                host.foreground.suspendFileStreams()
            }
        }
        runAction(screen, id: "pick-video", host: host) { step7Started }

        // Scenario 8: Owner loss cancels active task cleanly.
        var step8Started = false
        presenter.nextAction = { _, onSelect, _ in
            step8Started = true
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "slow.mp4", filename: "slow.mp4", bytes: mp4Bytes, delaySeconds: 0.4),
            ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) {
                host.foreground.cancelFileStream(ownedBy: screen)
            }
        }
        runAction(screen, id: "pick-video", host: host) { step8Started }
        screen.closeSession()

        // Scenario 8b: Privacy lock mid-load revokes protected screen and discards staged scratch.
        let protectedScreen = openScreen(host: host, window: window, route: "/protected")
        var step8bStarted = false
        var lockCompleted = false
        presenter.nextAction = { _, onSelect, _ in
            step8bStarted = true
            onSelect([
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "secret1.mp4", filename: "secret1.mp4", bytes: mp4Bytes),
                ephemeralItem(typeID: UTType.mpeg4Movie.identifier, suggestedName: "secret2.mp4", filename: "secret2.mp4", bytes: mp4Bytes, delaySeconds: 0.4),
            ])
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) {
                protectedScreen.retireProtectedScreen()
                host.command(["kind": "lock"]) { _ in lockCompleted = true }
            }
        }
        protectedScreen.perform("pick-video")
        wait("privacy lock retired media pick") { step8bStarted && lockCompleted && !host.foreground.isActive }
        host.closeAppEvents()

        // Scenario 9: Legacy Go runtime downgrades pick-media cleanly and gates runtime execution.
        let legacyPresenter = StubMediaPickerPresenter()
        let legacyHost = makeHost(presenter: legacyPresenter, legacy: true)
        expect(!legacyHost.supportsMediaPick, "legacy host must downgrade pick-media")
        let legacyScreen = openScreen(host: legacyHost, window: window)
        var legacyStatus: MobileFileStatus?
        let req = MobileFiles(id: "m", mediaPick: MobileMediaPick(title: "Pick", kinds: ["photo"], maxItems: 1, maxItemBytes: 1024, maxTotalBytes: 1024))
        _ = legacyHost.foreground.show(req, identifier: "legacy-id", from: legacyScreen, fileStreams: legacyHost.backend.fileStreams,
                                       bookmarkStore: legacyHost.bookmarkStore, bookmarksSupported: legacyHost.supportsBookmarks,
                                       mediaPickSupported: legacyHost.supportsMediaPick) { res, _ in
            legacyStatus = res.status
        }
        expect(legacyStatus == .unsupported, "unnegotiated pick-media must settle unsupported")
        expect(legacyPresenter.presentCalls == 0, "unnegotiated pick-media must never present picker")
        legacyScreen.closeSession()
        legacyHost.closeAppEvents()
    }
}
`
