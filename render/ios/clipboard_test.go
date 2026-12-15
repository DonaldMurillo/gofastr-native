package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func clipboardPNGBytes(t *testing.T, width, height int, comment string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	if comment == "" {
		return raw
	}
	payload := append([]byte("Comment\x00"), []byte(comment)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(payload)))
	chunk.WriteString("tEXt")
	chunk.Write(payload)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))
	out := make([]byte, 0, len(raw)+chunk.Len())
	out = append(out, raw[:len(raw)-12]...)
	out = append(out, chunk.Bytes()...)
	out = append(out, raw[len(raw)-12:]...)
	return out
}

func clipboardSyntheticIHDRPNG(width, height uint32, idat []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	writeChunk := func(kind string, body []byte) {
		_ = binary.Write(&out, binary.BigEndian, uint32(len(body)))
		start := out.Len()
		out.WriteString(kind)
		out.Write(body)
		_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(out.Bytes()[start:]))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // 8-bit depth
	ihdr[9] = 6 // RGBA
	writeChunk("IHDR", ihdr)
	if idat != nil {
		writeChunk("IDAT", idat)
	}
	writeChunk("IEND", nil)
	return out.Bytes()
}

func TestClipboardImageSwiftContractsAndSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`operations["clipboard/v1"] = ["write", "read-image", "write-image", "read-files", "write-files"]`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`retry(`,
		},
		"GofastrServiceRunner.swift": {
			`private let admittedAction: Bool`,
			`private lazy var clipboardAdapter = MobileClipboardAdapter(`,
			`performClipboard(clipboard, token: token)`,
			`UIPasteboard.general.types.contains(type)`,
			`UIPasteboard.general.data(forPasteboardType: type)`,
			`UIPasteboard.general.items = [[type: data]]`,
			`UIPasteboard.general.numberOfItems`,
			`UIPasteboard.general.types(forItemSet:`,
			`UIPasteboard.general.data(forPasteboardType: type, inItemSet:`,
			`UIPasteboard.general.setItems(`,
			`scene.activationState == .foregroundActive`,
		},
		"GofastrClipboard.swift": {
			`protocol MobilePasteboard: AnyObject`,
			`enum MobileClipboardFiles`,
			`UTType.png.identifier`,
			`static let maxBytes = 1 << 20`,
			`static let maxDimension = 2048`,
			`static let maxFiles = 4`,
			`static let maxTotalBytes = 1 << 20`,
			`CGImageSourceCreateWithData`,
		},
		"GofastrComponents.swift": {
			`removeOperations(["read-files", "write-files"], for: "clipboard/v1")`,
			`removeOperations(["read-image", "write-image"], for: "clipboard/v1")`,
		},
	}, "%s lost UIKit clipboard contract")

	clipboardSource := readSource(t, Sources, "GofastrClipboard.swift")
	for _, forbidden := range []string{"NSLog(", "print(", "os_log(", "Logger(", "UIPasteboard"} {
		if strings.Contains(clipboardSource, forbidden) {
			t.Fatalf("GofastrClipboard.swift must remain Foundation-only and log-free, found %q", forbidden)
		}
	}
	runnerSource := readSource(t, Sources, "GofastrServiceRunner.swift")
	for _, forbidden := range []string{"UIPasteboard.general.image", "UIPasteboard.general.images", "UIPasteboard.general.string\n"} {
		if strings.Contains(runnerSource, forbidden) {
			t.Fatalf("GofastrServiceRunner.swift must not use %q", forbidden)
		}
	}
}

func TestClipboardImageSwiftExecutableFixtures(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)

	validPNG := clipboardPNGBytes(t, 2, 2, "uikit-swift-canary-bytes")
	boundaryPNG := clipboardPNGBytes(t, sharing.MaxImageDimension, 1, "")
	trailingPNG := append(append([]byte(nil), validPNG...), []byte("trailing-padding")...)

	var jpegBuf bytes.Buffer
	if err := jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	validJPEG := jpegBuf.Bytes()

	// Oversized (> 1 MiB) PNG-prefixed bytes.
	oversizedPNG := make([]byte, sharing.MaxImageBytes+16)
	copy(oversizedPNG, validPNG)

	// Valid IHDR + CRC32 but width = 2049 (> 2048).
	tooWidePNG := clipboardSyntheticIHDRPNG(2049, 1, []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})
	// Valid IHDR + CRC32 but width = 0.
	zeroDimPNG := clipboardSyntheticIHDRPNG(0, 1, []byte{0x78, 0x9c})
	// Valid signature/IHDR/CRC32/IEND but corrupt compressed IDAT bytes.
	corruptIDATPNG := clipboardSyntheticIHDRPNG(2, 2, []byte{0x01, 0x02, 0x03, 0x04})
	// Bad CRC32 on valid PNG.
	badCRCPNG := append([]byte(nil), validPNG...)
	badCRCPNG[len(badCRCPNG)-1] ^= 0xFF
	// Truncated PNG (missing IEND).
	truncatedPNG := append([]byte(nil), validPNG[:len(validPNG)-12]...)

	fixture := map[string]any{
		"validPNG":       base64.StdEncoding.EncodeToString(validPNG),
		"boundaryPNG":    base64.StdEncoding.EncodeToString(boundaryPNG),
		"trailingPNG":    base64.StdEncoding.EncodeToString(trailingPNG),
		"validJPEG":      base64.StdEncoding.EncodeToString(validJPEG),
		"oversizedPNG":   base64.StdEncoding.EncodeToString(oversizedPNG),
		"tooWidePNG":     base64.StdEncoding.EncodeToString(tooWidePNG),
		"zeroDimPNG":     base64.StdEncoding.EncodeToString(zeroDimPNG),
		"corruptIDATPNG": base64.StdEncoding.EncodeToString(corruptIDATPNG),
		"badCRCPNG":      base64.StdEncoding.EncodeToString(badCRCPNG),
		"truncatedPNG":   base64.StdEncoding.EncodeToString(truncatedPNG),
		"readRequest":    nativeui.ServiceRequest{ID: "clip-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}},
		"writeRequest": nativeui.ServiceRequest{ID: "clip-write", Clipboard: &sharing.Clipboard{
			Operation: sharing.ClipboardWriteImage,
			Image:     &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: validPNG},
		}},
	}
	fixturePath := filepath.Join(directory, "clipboard-fixtures.json")
	encoded, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixturePath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	readResultPath := filepath.Join(directory, "swift-read-result.json")
	writeResultPath := filepath.Join(directory, "swift-write-result.json")

	compileRunChecks(t, directory, "clipboard-checks", "import Foundation\n"+draftDTOs(t)+clipboardChecks,
		"clipboard Foundation checks do not compile", "UIKit clipboard image or hello downgrade regression",
		append([]string{"-O"}, sources...), []string{fixturePath, readResultPath, writeResultPath})

	readRaw, err := os.ReadFile(readResultPath)
	if err != nil {
		t.Fatal(err)
	}
	var readResult nativeui.ServiceResult
	if err := json.Unmarshal(readRaw, &readResult); err != nil {
		t.Fatalf("Swift read-image result failed Go JSON unmarshal: %v\n%s", err, readRaw)
	}
	if readResult.Status != nativeui.EffectCompleted || readResult.Clipboard == nil || readResult.Clipboard.Image == nil {
		t.Fatalf("unexpected Swift read-image result: %+v", readResult)
	}
	if err := (sharing.Clipboard{Operation: sharing.ClipboardReadImage}).Accept(*readResult.Clipboard); err != nil {
		t.Fatalf("Swift read-image result failed Go sharing.Clipboard.Accept: %v", err)
	}
	if !bytes.Equal(readResult.Clipboard.Image.Data, validPNG) {
		t.Fatalf("Swift read-image bytes did not match exact PNG fixture")
	}

	writeRaw, err := os.ReadFile(writeResultPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(writeRaw, []byte("uikit-swift-canary-bytes")) || bytes.Contains(writeRaw, []byte("clipboard")) {
		t.Fatalf("Swift write-image result echoed clipboard or image payload: %s", writeRaw)
	}
	var writeResult nativeui.ServiceResult
	if err := json.Unmarshal(writeRaw, &writeResult); err != nil {
		t.Fatalf("Swift write-image result failed Go JSON unmarshal: %v\n%s", err, writeRaw)
	}
	if writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected Swift write-image result: %+v", writeResult)
	}
}

// TestClipboardImageUIKitRendererLifecycle runs the full UIKit source on macOS
// with a controlled command backend and pasteboard. Mac Catalyst provides UIKit
// without a simulator or a system pasteboard permission prompt.
func TestClipboardImageUIKitRendererLifecycle(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftDirectorySources(t, directory, Sources)
	fixture, err := json.Marshal(map[string]nativeui.ServiceRequest{
		"read": {ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}},
		"write": {ID: "write", Clipboard: &sharing.Clipboard{
			Operation: sharing.ClipboardWriteImage,
			Image:     &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: clipboardPNGBytes(t, 2, 2, "")},
		}},
		"readFiles": {ID: "read-files", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}},
		"writeFiles": {ID: "write-files", Clipboard: &sharing.Clipboard{
			Operation: sharing.ClipboardWriteFiles,
			Files: []files.Document{
				{Name: "summary.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.7\nlifecycle")},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(directory, "requests.json")
	if err := os.WriteFile(fixturePath, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	contents := filepath.Join(directory, "ClipboardChecks.app", "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700); err != nil {
		t.Fatal(err)
	}
	const info = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.gofastr.clipboard-checks</string>
<key>CFBundleExecutable</key><string>ClipboardChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	sdkOutput, err := exec.Command("xcrun", "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		t.Fatalf("find Mac Catalyst SDK: %v", err)
	}
	sdk := strings.TrimSpace(string(sdkOutput))
	executable := filepath.Join(contents, "MacOS", "ClipboardChecks")
	args := []string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-sdk", sdk,
		"-target", simulatorArchitecture() + "-apple-ios16.0-macabi",
		"-F", filepath.Join(sdk, "System", "iOSSupport", "System", "Library", "Frameworks"),
		"-module-cache-path", sharedSwiftModuleCache(t, "maccatalyst", directory)}
	args = append(args, sources...)
	args = append(args, filepath.Join("testdata", "clipboard_renderer.swift"), "-o", executable)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile UIKit clipboard lifecycle check: %v\n%s", err, output)
	}
	run, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	if output, err := exec.CommandContext(run, executable, fixturePath).CombinedOutput(); err != nil {
		t.Fatalf("UIKit clipboard lifecycle regression: %v\n%s", err, output)
	}
}

const clipboardChecks = `
struct ClipboardFixtureInput: Decodable {
    let validPNG: String
    let boundaryPNG: String
    let trailingPNG: String
    let validJPEG: String
    let oversizedPNG: String
    let tooWidePNG: String
    let zeroDimPNG: String
    let corruptIDATPNG: String
    let badCRCPNG: String
    let truncatedPNG: String
    let readRequest: MobileServiceRequest
    let writeRequest: MobileServiceRequest
}

final class MockPasteboard: MobilePasteboard {
    var items: [String: Data] = [:]
    var denyRead = false
    var stringValue: String?
    var hasTypeCalls = 0
    var readCalls = 0
    var writeDataCalls = 0
    var writeStringCalls = 0
    var lastWrittenType: String?
    var lastWrittenData: Data?

    func hasType(_ type: String) -> Bool {
        hasTypeCalls += 1
        return items[type] != nil
    }

    func data(forPasteboardType type: String) -> Data? {
        readCalls += 1
        if denyRead { return nil }
        return items[type]
    }

    func setData(_ data: Data, forPasteboardType type: String) {
        writeDataCalls += 1
        lastWrittenType = type
        lastWrittenData = data
        items = [type: data]
        stringValue = nil
    }

    func setString(_ text: String) {
        writeStringCalls += 1
        if text.isEmpty {
            items = [:]
            stringValue = nil
        } else {
            items = ["public.utf8-plain-text": Data(text.utf8)]
            stringValue = text
        }
    }

    var itemCount: Int { items.isEmpty ? 0 : 1 }
    func itemTypes(at index: Int) -> [String] { index == 0 ? Array(items.keys) : [] }
    func itemSuggestedNames() -> [String?] { [] }
    func data(forPasteboardType type: String, at index: Int) -> Data? {
        guard index == 0 else { return nil }
        return data(forPasteboardType: type)
    }
    func setItems(_ newItems: [[String: Data]]) {
        items = newItems.first ?? [:]
        stringValue = nil
    }

    func resetCounts() {
        hasTypeCalls = 0
        readCalls = 0
        writeDataCalls = 0
        writeStringCalls = 0
    }
}

@main
enum ClipboardChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(ClipboardFixtureInput.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixture.readRequest.validate()
        try fixture.writeRequest.validate()

        let validPNG = Data(base64Encoded: fixture.validPNG)!
        let boundaryPNG = Data(base64Encoded: fixture.boundaryPNG)!
        let trailingPNG = Data(base64Encoded: fixture.trailingPNG)!
        let validJPEG = Data(base64Encoded: fixture.validJPEG)!
        let oversizedPNG = Data(base64Encoded: fixture.oversizedPNG)!
        let tooWidePNG = Data(base64Encoded: fixture.tooWidePNG)!
        let zeroDimPNG = Data(base64Encoded: fixture.zeroDimPNG)!
        let corruptIDATPNG = Data(base64Encoded: fixture.corruptIDATPNG)!
        let badCRCPNG = Data(base64Encoded: fixture.badCRCPNG)!
        let truncatedPNG = Data(base64Encoded: fixture.truncatedPNG)!

        // 1. Hello advertisement & selective legacy downgrade of read-image/write-image.
        let baseCaps = ["navigation/v1": "available", "editor/v1": "available", "clipboard/v1": "available", "lifecycle/v1": "available"]
        let baseOps: [String: [String]] = [
            "clipboard/v1": ["write", "read-image", "write-image"],
            "network/v1": ["status"],
            "deviceinfo/v1": ["info", "battery"],
            "text-to-speech/v1": ["speak"],
            "ar/v1": ["check"],
        ]
        let initial = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        let downgradedOps = initial.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(downgradedOps != nil)
        precondition(downgradedOps?.operations["clipboard/v1"] == ["write"])
        precondition(downgradedOps?.operations["network/v1"] == ["status"])
        precondition(downgradedOps?.operations["deviceinfo/v1"] == ["info", "battery"])
        precondition(downgradedOps?.capabilities["lifecycle/v1"] == "available")
        // Once image operations are stripped, the same error stops retrying.
        precondition(downgradedOps!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#) == nil)

        // Selective downgrade also handles explicit operation names in legacy errors.
        let downgradedReadErr = initial.retry(protocolError: #"nativeui: unsupported operation "read-image""#)
        precondition(downgradedReadErr?.operations["clipboard/v1"] == ["write"])
        let downgradedWriteErr = initial.retry(protocolError: #"nativeui: unsupported operation "write-image""#)
        precondition(downgradedWriteErr?.operations["clipboard/v1"] == ["write"])

        // Chained legacy downgrade: lifecycle/v1 first, then clipboard image operations.
        let noLifecycle = initial.retry(protocolError: #"nativeui: invalid capability "lifecycle/v1""#)
        precondition(noLifecycle != nil && noLifecycle?.capabilities["lifecycle/v1"] == nil)
        precondition(noLifecycle?.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        let noLifecycleOrImg = noLifecycle!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(noLifecycleOrImg?.capabilities["lifecycle/v1"] == nil)
        precondition(noLifecycleOrImg?.operations["clipboard/v1"] == ["write"])

        // Pre-operations Go runtime rejection drops operations and lifecycle/v1.
        let legacyTransport = initial.retry(transportError: "nativeui: invalid command")
        precondition(legacyTransport != nil && legacyTransport?.helloPayload()["operations"] == nil && legacyTransport?.capabilities["lifecycle/v1"] == nil)
        precondition(legacyTransport!.retry(transportError: "nativeui: invalid command") == nil)

        // Unrelated protocol errors do not retry.
        precondition(initial.retry(protocolError: "nativeui: incompatible mobile protocol") == nil)

        // 2. Pasteboard adapter tests with decode instrumentation.
        let pasteboard = MockPasteboard()
        var foreground = true
        var decodeCalls = 0
        let adapter = MobileClipboardAdapter(
            pasteboard: pasteboard,
            isForeground: { foreground },
            decode: { data, width, height in
                decodeCalls += 1
                return MobileClipboardPNG.defaultDecode(data, width: width, height: height)
            }
        )

        // 2a. Valid PNG read-image returns exact bytes and mediaType.
        pasteboard.items = ["public.png": validPNG]
        pasteboard.resetCounts()
        decodeCalls = 0
        let validRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(validRead.status == "completed")
        precondition(validRead.clipboard?.image?.mediaType == "image/png")
        precondition(validRead.clipboard?.image?.data == fixture.validPNG)
        precondition(decodeCalls == 1 && pasteboard.readCalls == 1)
        try Data(validRead.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))

        // 2b. 2048x1 boundary PNG passes.
        pasteboard.items = ["public.png": boundaryPNG]
        decodeCalls = 0
        let boundaryRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(boundaryRead.status == "completed" && boundaryRead.clipboard?.image?.data == fixture.boundaryPNG && decodeCalls == 1)

        // 2c. Trailing bytes after IEND are trimmed on read-image; TIFF sibling is ignored in favor of public.png.
        pasteboard.items = ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00]), "public.png": trailingPNG]
        let trimmedRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(trimmedRead.status == "completed" && trimmedRead.clipboard?.image?.data == fixture.validPNG)

        // 2d. Non-PNG pasteboard items return unsupported with ZERO data reads and ZERO decoding.
        let nonPNGCases: [[String: Data]] = [
            [:], // empty
            ["public.utf8-plain-text": Data("hello".utf8)], // text-only
            ["public.jpeg": validJPEG], // JPEG-only
            ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00, 0x08, 0x00, 0x00, 0x00])], // TIFF-only
            ["public.heic": Data("fake-heic".utf8)], // HEIC-only
            ["public.file-url": Data("file:///tmp/photo.png".utf8)], // file-URL
            ["com.example.custom": validPNG], // custom UTI
        ]
        for items in nonPNGCases {
            pasteboard.items = items
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
            precondition(result.status == "unsupported" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(pasteboard.readCalls == 0 && decodeCalls == 0, "non-PNG pasteboard must not read data or decode")
        }

        // 2e. Oversized (> 1 MiB), >2048px IHDR, 0px IHDR, corrupt header, bad CRC, truncated PNG fail BEFORE decode.
        for badBytes in [oversizedPNG, tooWidePNG, zeroDimPNG, validJPEG, Data("not-a-png".utf8), Data(), badCRCPNG, truncatedPNG] {
            pasteboard.items = ["public.png": badBytes]
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
            precondition(result.status == "failed" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(result.message == "The clipboard image is invalid or exceeds the PNG limits.")
            precondition(decodeCalls == 0, "invalid/oversized/>2048px PNG must fail before ImageIO decode")
        }

        // 2f. Corrupt IDAT fails at ImageIO decode with fixed message.
        pasteboard.items = ["public.png": corruptIDATPNG]
        decodeCalls = 0
        let badIDAT = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(badIDAT.status == "failed" && badIDAT.clipboard == nil && decodeCalls == 1)
        precondition(badIDAT.message == "The clipboard image is invalid or exceeds the PNG limits.")

        // 2g. Denied pasteboard read (has public.png but data returns nil).
        pasteboard.items = ["public.png": validPNG]
        pasteboard.denyRead = true
        decodeCalls = 0
        let deniedRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(deniedRead.status == "denied" && deniedRead.clipboard == nil && decodeCalls == 0)
        pasteboard.denyRead = false

        // 2h. Background or unadmitted read-image returns cancelled WITHOUT touching pasteboard.
        pasteboard.items = ["public.png": validPNG]
        for (fg, admitted) in [(false, true), (true, false), (false, false)] {
            foreground = fg
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: admitted, allowImage: true)
            precondition(result.status == "cancelled" && result.clipboard == nil)
            precondition(pasteboard.hasTypeCalls == 0 && pasteboard.readCalls == 0 && decodeCalls == 0)
        }
        foreground = true

        // 2i. WebView / non-native runner (allowImage: false) refuses read-image and write-image without touching pasteboard.
        pasteboard.resetCounts()
        decodeCalls = 0
        let webviewRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: false, allowImage: false)
        let webviewWrite = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: false, allowImage: false)
        precondition(webviewRead.status == "unsupported" && webviewWrite.status == "unsupported")
        precondition(pasteboard.hasTypeCalls == 0 && pasteboard.readCalls == 0 && pasteboard.writeDataCalls == 0 && decodeCalls == 0)

        // 2j. Plain-text read is unsupported on UIKit.
        let textRead = adapter.perform(MobileClipboardRequest(operation: "read"), admittedAction: true, allowImage: true)
        precondition(textRead.status == "unsupported" && textRead.clipboard == nil)

        // 3. write-image tests.
        // 3a. Valid PNG writes ONLY public.png and returns no image payload.
        pasteboard.items = ["public.utf8-plain-text": Data("existing".utf8)]
        pasteboard.resetCounts()
        decodeCalls = 0
        let validWrite = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(validWrite.status == "completed" && validWrite.clipboard == nil && validWrite.wire["clipboard"] == nil)
        precondition(pasteboard.writeDataCalls == 1 && pasteboard.lastWrittenType == "public.png" && pasteboard.lastWrittenData == validPNG)
        precondition(Array(pasteboard.items.keys) == ["public.png"])
        precondition(!validWrite.json.contains(fixture.validPNG) && !validWrite.json.contains("uikit-swift-canary-bytes"))
        try Data(validWrite.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        // 3b. Invalid / oversized / >2048px / non-PNG / trailing-bytes / bad-base64 write-image fails WITHOUT mutating pasteboard or echoing bytes.
        let sentinel = Data("sentinel".utf8)
        let invalidWriteInputs: [MobileClipboardImage] = [
            MobileClipboardImage(mediaType: "image/jpeg", data: fixture.validPNG),
            MobileClipboardImage(mediaType: "image/png", data: "not valid base64!!!"),
            MobileClipboardImage(mediaType: "image/png", data: fixture.validPNG + "\n"),
            MobileClipboardImage(mediaType: "image/png", data: fixture.oversizedPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.tooWidePNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.zeroDimPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.validJPEG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.trailingPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.badCRCPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.truncatedPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.corruptIDATPNG),
        ]
        for badImage in invalidWriteInputs {
            pasteboard.items = ["public.utf8-plain-text": sentinel]
            pasteboard.resetCounts()
            let req = MobileClipboardRequest(operation: "write-image", text: "", image: badImage)
            let result = adapter.perform(req, admittedAction: true, allowImage: true)
            precondition(result.status == "failed" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(result.message == "The clipboard image is invalid or exceeds the PNG limits.")
            precondition(pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
            precondition(!result.json.contains("uikit-swift-canary-bytes"))
        }

        // 3c. Background or unadmitted write-image returns cancelled WITHOUT decoding or mutating pasteboard.
        for (fg, admitted) in [(false, true), (true, false)] {
            foreground = fg
            pasteboard.items = ["public.utf8-plain-text": sentinel]
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: admitted, allowImage: true)
            precondition(result.status == "cancelled" && result.clipboard == nil)
            precondition(decodeCalls == 0 && pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
        }
        foreground = true

        // 3d. Mid-flight foreground loss during async offMain write-image cancels WITHOUT mutating pasteboard.
        pasteboard.items = ["public.utf8-plain-text": sentinel]
        pasteboard.resetCounts()
        var pendingWork: (() -> Void)?
        var asyncResult: MobileServiceResult?
        adapter.perform(
            fixture.writeRequest.clipboard!,
            admittedAction: true,
            allowImage: true,
            isActive: { true },
            offMain: { pendingWork = $0 },
            onMain: { $0() },
            completion: { asyncResult = $0 }
        )
        foreground = false
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
        foreground = true

        // 3e. A read cancelled in the background stays cancelled after foreground resume.
        pasteboard.items = ["public.png": validPNG]
        var active = true
        pendingWork = nil
        asyncResult = nil
        adapter.perform(
            fixture.readRequest.clipboard!,
            admittedAction: true,
            allowImage: true,
            isActive: { active },
            offMain: { pendingWork = $0 },
            onMain: { $0() },
            completion: { asyncResult = $0 }
        )
        foreground = false
        active = false
        foreground = true
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && asyncResult?.clipboard == nil)

        // 4. Text write and clear continue working.
        pasteboard.resetCounts()
        let textWrite = adapter.perform(MobileClipboardRequest(operation: "write", text: "copied"), admittedAction: true, allowImage: true)
        precondition(textWrite.status == "completed" && pasteboard.stringValue == "copied")
        let textClear = adapter.perform(MobileClipboardRequest(operation: "", text: ""), admittedAction: true, allowImage: true)
        precondition(textClear.status == "completed" && pasteboard.stringValue == nil && pasteboard.items.isEmpty)
    }
}
`
