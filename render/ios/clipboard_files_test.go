package ios

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestClipboardFilesSwiftExecutableFixtures(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)

	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	pngBytes := clipboardPNGBytes(t, 2, 2, "uikit-file-canary-bytes")
	batchDocs := []files.Document{
		{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("héllo from UIKit\nline 2")},
		{Name: "report.pdf", MediaType: "application/pdf", Data: append([]byte("%PDF-1.7\n"), binary...)},
		{Name: "chart.png", MediaType: "image/png", Data: pngBytes},
		{Name: "data.json", MediaType: "application/json", Data: []byte(`{"ok":true,"n":4}`)},
	}
	batchWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: batchDocs}
	if err := batchWrite.Validate(); err != nil {
		t.Fatalf("batch write failed Go validation: %v", err)
	}

	extraDocs := []files.Document{
		{Name: "table.csv", MediaType: "text/csv", Data: []byte("a,b\n1,2\n")},
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte{0xFF, 0xD8, 0xFF, 0xD9}},
		{Name: "blob.bin", MediaType: "application/octet-stream", Data: []byte{0x00, 0x01, 0x02, 0xFF}},
		{Name: "custom.acme", MediaType: "application/vnd.example+json", Data: []byte(`{"custom":1}`)},
	}
	extraWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: extraDocs}
	if err := extraWrite.Validate(); err != nil {
		t.Fatalf("extra write failed Go validation: %v", err)
	}

	quotedDocs := []files.Document{
		{Name: "quoted.txt", MediaType: `text/plain; note="a;b"`, Data: []byte("quoted semicolon value")},
	}
	quotedWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: quotedDocs}
	if err := quotedWrite.Validate(); err != nil {
		t.Fatalf("quoted mediaType write failed Go validation: %v", err)
	}

	quarter := bytes.Repeat([]byte("A"), sharing.MaxBytes/sharing.MaxFiles)
	exactMaxDocs := []files.Document{
		{Name: "part-1.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-2.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-3.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-4.bin", MediaType: "application/octet-stream", Data: quarter},
	}
	exactMaxWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: exactMaxDocs}
	if err := exactMaxWrite.Validate(); err != nil {
		t.Fatalf("exact 1 MiB write failed Go validation: %v", err)
	}

	unicodeBlankNames := []string{"\u00A0", "\u2003", "\u3000"}
	for _, blank := range unicodeBlankNames {
		bad := sharing.Clipboard{
			Operation: sharing.ClipboardWriteFiles,
			Files:     []files.Document{{Name: blank, MediaType: "text/plain", Data: []byte("x")}},
		}
		if bad.Validate() == nil {
			t.Fatalf("Go unexpectedly accepted Unicode-whitespace-only filename %q", blank)
		}
	}

	fixture := map[string]any{
		"readRequest":     nativeui.ServiceRequest{ID: "clip-read-files", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}},
		"batchWrite":      nativeui.ServiceRequest{ID: "clip-write-batch", Clipboard: &batchWrite},
		"extraWrite":      nativeui.ServiceRequest{ID: "clip-write-extra", Clipboard: &extraWrite},
		"quotedWrite":     nativeui.ServiceRequest{ID: "clip-write-quoted", Clipboard: &quotedWrite},
		"exactMaxWrite":   nativeui.ServiceRequest{ID: "clip-write-max", Clipboard: &exactMaxWrite},
		"oversizedSingle": base64.StdEncoding.EncodeToString(make([]byte, sharing.MaxBytes+1)),
		"halfMax":         base64.StdEncoding.EncodeToString(make([]byte, sharing.MaxBytes/2)),
		"halfMaxPlusOne":  base64.StdEncoding.EncodeToString(make([]byte, sharing.MaxBytes/2+1)),
		"pngBase64":       base64.StdEncoding.EncodeToString(pngBytes),
	}
	fixturePath := filepath.Join(directory, "clipboard-files-fixtures.json")
	encoded, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixturePath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	writeOutPath := filepath.Join(directory, "write-out.json")
	batchReadOutPath := filepath.Join(directory, "batch-read-out.json")
	extraReadOutPath := filepath.Join(directory, "extra-read-out.json")
	quotedReadOutPath := filepath.Join(directory, "quoted-read-out.json")
	synthesizedReadOutPath := filepath.Join(directory, "synthesized-read-out.json")
	sanitizedReadOutPath := filepath.Join(directory, "sanitized-read-out.json")

	compileRunChecks(t, directory, "clipboard-files-checks", "import Foundation\n"+draftDTOs(t)+clipboardFilesChecks,
		"clipboard files Foundation checks do not compile", "UIKit clipboard files regression",
		append([]string{"-O"}, sources...),
		[]string{fixturePath, writeOutPath, batchReadOutPath, extraReadOutPath, quotedReadOutPath, synthesizedReadOutPath, sanitizedReadOutPath})

	// 1. Verify write-files result omits payload and filenames.
	writeRaw, err := os.ReadFile(writeOutPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"uikit-file-canary-bytes", "résumé.txt", "report.pdf", "clipboard"} {
		if bytes.Contains(writeRaw, []byte(secret)) {
			t.Fatalf("Swift write-files result leaked %q: %s", secret, writeRaw)
		}
	}
	var writeResult nativeui.ServiceResult
	if err := json.Unmarshal(writeRaw, &writeResult); err != nil {
		t.Fatalf("Swift write-files result failed Go JSON unmarshal: %v\n%s", err, writeRaw)
	}
	if writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected Swift write-files result: %+v", writeResult)
	}

	verifyRead := func(path string, want []files.Document) []files.Document {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var result nativeui.ServiceResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("Swift read-files result (%s) failed Go JSON unmarshal: %v\n%s", filepath.Base(path), err, raw)
		}
		if result.Status != nativeui.EffectCompleted || result.Clipboard == nil || len(result.Clipboard.Files) == 0 {
			t.Fatalf("unexpected Swift read-files result (%s): %+v", filepath.Base(path), result)
		}
		if err := (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*result.Clipboard); err != nil {
			t.Fatalf("Swift read-files result (%s) rejected by Go sharing.Clipboard.Accept: %v", filepath.Base(path), err)
		}
		if want != nil && !reflect.DeepEqual(result.Clipboard.Files, want) {
			t.Fatalf("Swift read-files documents (%s) differed:\ngot:  %+v\nwant: %+v", filepath.Base(path), result.Clipboard.Files, want)
		}
		return result.Clipboard.Files
	}

	// 2. Verify 4-file primary batch exact round-trip.
	verifyRead(batchReadOutPath, batchDocs)

	// 3. Verify CSV/JPEG/octet-stream/custom-MIME batch exact round-trip.
	verifyRead(extraReadOutPath, extraDocs)

	// 4. Verify RFC 2045 quoted mediaType normalizes to base MIME type.
	verifyRead(quotedReadOutPath, []files.Document{
		{Name: "quoted.txt", MediaType: "text/plain", Data: []byte("quoted semicolon value")},
	})

	// 5. Verify synthesized default filenames when pasteboard items lack filenames.
	verifyRead(synthesizedReadOutPath, []files.Document{
		{Name: "clipboard-1.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.7\nsynth")},
		{Name: "clipboard-2.png", MediaType: "image/png", Data: pngBytes},
		{Name: "clipboard-3.bin", MediaType: "application/octet-stream", Data: []byte{0xDE, 0xAD, 0xBE, 0xEF}},
	})

	// 6. Verify sanitized filenames (traversal, control chars, colons, Unicode whitespace-only, >200 UTF-8 bytes).
	sanitized := verifyRead(sanitizedReadOutPath, nil)
	if len(sanitized) != 4 {
		t.Fatalf("expected 4 sanitized documents, got %d", len(sanitized))
	}
	if sanitized[0].Name != "my_file.txt" {
		t.Fatalf("sanitized traversal/colon/control name = %q, want %q", sanitized[0].Name, "my_file.txt")
	}
	if sanitized[1].Name != "clipboard-2.txt" {
		t.Fatalf("sanitized Unicode-whitespace-only name = %q, want %q", sanitized[1].Name, "clipboard-2.txt")
	}
	if sanitized[2].Name != "clipboard-3.pdf" {
		t.Fatalf("sanitized dot-dot name = %q, want %q", sanitized[2].Name, "clipboard-3.pdf")
	}
	if len(sanitized[3].Name) > 200 || !strings.HasSuffix(sanitized[3].Name, ".txt") {
		t.Fatalf("sanitized over-200-byte UTF-8 name = %q (len=%d), want <=200 bytes ending in .txt", sanitized[3].Name, len(sanitized[3].Name))
	}
}

func TestClipboardFilesIOSSimulatorCompileNoWarnings(t *testing.T) {
	directory := t.TempDir()
	args := uikitSimulatorArguments(t, directory, "-O", "-emit-library", "-module-name", "GofastrNative", "-parse-as-library")
	args = append(args, swiftDirectorySources(t, directory, Sources)...)
	args = append(args, "-o", filepath.Join(directory, "libGofastrNative.dylib"))
	output, err := exec.Command("xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("iOS Simulator optimized library compile failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "GofastrClipboard.swift") && strings.Contains(string(output), "warning:") {
		t.Fatalf("GofastrClipboard.swift produced compiler warnings:\n%s", output)
	}
}

const clipboardFilesChecks = `
struct ClipboardFilesFixtureInput: Decodable {
    let readRequest: MobileServiceRequest
    let batchWrite: MobileServiceRequest
    let extraWrite: MobileServiceRequest
    let quotedWrite: MobileServiceRequest
    let exactMaxWrite: MobileServiceRequest
    let oversizedSingle: String
    let halfMax: String
    let halfMaxPlusOne: String
    let pngBase64: String
}

final class MultiItemMockPasteboard: MobilePasteboard {
    var pasteboardItems: [[String: Data]] = []
    var suggestedNames: [Int: String] = [:]
    var denyRead = false
    var itemCountCalls = 0
    var itemTypesCalls = 0
    var suggestedNameCalls = 0
    var itemDataReadCalls = 0
    var setItemsCalls = 0
    var setStringCalls = 0

    func hasType(_ type: String) -> Bool {
        pasteboardItems.first?[type] != nil
    }

    func data(forPasteboardType type: String) -> Data? {
        if denyRead { return nil }
        return pasteboardItems.first?[type]
    }

    func setData(_ data: Data, forPasteboardType type: String) {
        pasteboardItems = [[type: data]]
        suggestedNames = [:]
    }

    func setString(_ text: String) {
        setStringCalls += 1
        suggestedNames = [:]
        if text.isEmpty {
            pasteboardItems = []
        } else {
            pasteboardItems = [["public.utf8-plain-text": Data(text.utf8)]]
        }
    }

    var itemCount: Int {
        itemCountCalls += 1
        return pasteboardItems.count
    }

    func itemTypes(at index: Int) -> [String] {
        itemTypesCalls += 1
        guard index >= 0, index < pasteboardItems.count else { return [] }
        return Array(pasteboardItems[index].keys)
    }

    func itemSuggestedName(at index: Int) -> String? {
        suggestedNameCalls += 1
        return suggestedNames[index]
    }

    func data(forPasteboardType type: String, at index: Int) -> Data? {
        itemDataReadCalls += 1
        if denyRead { return nil }
        guard index >= 0, index < pasteboardItems.count else { return nil }
        return pasteboardItems[index][type]
    }

    func setItems(_ items: [[String: Data]]) {
        setItemsCalls += 1
        pasteboardItems = items
        suggestedNames = [:]
    }

    func resetCounts() {
        itemCountCalls = 0
        itemTypesCalls = 0
        suggestedNameCalls = 0
        itemDataReadCalls = 0
        setItemsCalls = 0
        setStringCalls = 0
    }
}

@main
enum ClipboardFilesChecks {
    static func main() throws {
        let fixture = try JSONDecoder().decode(
            ClipboardFilesFixtureInput.self,
            from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1]))
        )
        try fixture.readRequest.validate()
        try fixture.batchWrite.validate()
        try fixture.extraWrite.validate()
        try fixture.quotedWrite.validate()
        try fixture.exactMaxWrite.validate()

        let pngBytes = Data(base64Encoded: fixture.pngBase64)!

        // 1. Hello advertisement & selective legacy downgrade for read-files / write-files.
        let baseCaps = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "clipboard/v1": "available",
            "lifecycle/v1": "available",
            "notifications/v1": "available",
            "passkeys/v1": "available",
        ]
        let baseOps: [String: [String]] = [
            "clipboard/v1": ["write", "read-image", "write-image", "read-files", "write-files"],
            "notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"],
            "passkeys/v1": ["create", "sign-in"],
            "network/v1": ["status"],
        ]
        let initial = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)

        // Named read-files rejection strips ONLY read-files.
        let dropReadOnly = initial.retry(protocolError: #"nativeui: invalid operation "read-files" for capability "clipboard/v1""#)
        precondition(dropReadOnly?.operations["clipboard/v1"] == ["write", "read-image", "write-image", "write-files"])
        precondition(dropReadOnly?.operations["notifications/v1"] == baseOps["notifications/v1"])
        precondition(dropReadOnly?.operations["passkeys/v1"] == ["create", "sign-in"])

        // Named write-files rejection strips ONLY write-files.
        let dropWriteOnly = initial.retry(protocolError: #"nativeui: invalid operation "write-files" for capability "clipboard/v1""#)
        precondition(dropWriteOnly?.operations["clipboard/v1"] == ["write", "read-image", "write-image", "read-files"])

        // Staged generic clipboard/v1 error strips file ops first, keeping image ops.
        let stage1 = initial.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(stage1?.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        // Second generic clipboard/v1 error strips image ops, keeping write.
        let stage2 = stage1!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(stage2?.operations["clipboard/v1"] == ["write"])
        // Third generic clipboard/v1 error stops retrying.
        precondition(stage2!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#) == nil)

        // Composes cleanly with lifecycle/v1 and passkeys/v1 downgrades.
        let chained = initial
            .retry(protocolError: #"nativeui: invalid capability "passkeys/v1""#)!
            .retry(protocolError: #"nativeui: invalid capability "lifecycle/v1""#)!
            .retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)!
        precondition(chained.capabilities["passkeys/v1"] == nil)
        precondition(chained.capabilities["lifecycle/v1"] == nil)
        precondition(chained.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        precondition(chained.operations["network/v1"] == ["status"])

        // Legacy transport downgrade still strips operations & downgradable capabilities.
        let legacyTransport = initial.retry(transportError: "nativeui: invalid command")
        precondition(legacyTransport != nil && legacyTransport?.helloPayload()["operations"] == nil)

        // 2. Round-trip write-files -> read-files (4-file primary batch).
        let pasteboard = MultiItemMockPasteboard()
        var foreground = true
        let adapter = MobileClipboardAdapter(pasteboard: pasteboard, isForeground: { foreground })

        let batchWriteRes = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(batchWriteRes.status == "completed" && batchWriteRes.clipboard == nil && batchWriteRes.wire["clipboard"] == nil)
        precondition(pasteboard.setItemsCalls == 1 && pasteboard.pasteboardItems.count == 4)
        precondition(pasteboard.pasteboardItems[0]["public.utf8-plain-text"] != nil)
        precondition(pasteboard.pasteboardItems[1]["com.adobe.pdf"] != nil)
        precondition(pasteboard.pasteboardItems[2]["public.png"] != nil)
        precondition(pasteboard.pasteboardItems[3]["public.json"] != nil)
        for item in pasteboard.pasteboardItems {
            precondition(item["public.file-url"] == nil, "write-files must never write file URLs")
        }
        try Data(batchWriteRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))

        let batchReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(batchReadRes.status == "completed" && batchReadRes.clipboard?.files?.count == 4)
        try Data(batchReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        // 3. Round-trip CSV/JPEG/octet-stream/custom MIME batch.
        let extraWriteRes = adapter.perform(fixture.extraWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 4)
        precondition(pasteboard.pasteboardItems[0]["public.comma-separated-values-text"] != nil)
        precondition(pasteboard.pasteboardItems[1]["public.jpeg"] != nil)
        precondition(pasteboard.pasteboardItems[2]["public.data"] != nil)
        let extraReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraReadRes.status == "completed" && extraReadRes.clipboard?.files?.count == 4)
        try Data(extraReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))

        // 4. Round-trip RFC 2045 quoted mediaType parameter stripping.
        let quotedWriteRes = adapter.perform(fixture.quotedWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedWriteRes.status == "completed")
        let quotedReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedReadRes.status == "completed" && quotedReadRes.clipboard?.files?.first?.mediaType == "text/plain")
        try Data(quotedReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))

        // 5. Exact 1 MiB combined across 4 files succeeds.
        let exactMaxRes = adapter.perform(fixture.exactMaxWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRes.status == "completed")
        let exactMaxRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRead.status == "completed" && exactMaxRead.clipboard?.files?.count == 4)

        // 6. Synthesized default filenames when pasteboard items lack filenames (also checks public.png beats public.tiff).
        pasteboard.pasteboardItems = [
            ["com.adobe.pdf": Data("%PDF-1.7\nsynth".utf8)],
            ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00]), "public.png": pngBytes],
            ["public.data": Data([0xDE, 0xAD, 0xBE, 0xEF])],
        ]
        pasteboard.suggestedNames = [:]
        let synthRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(synthRes.status == "completed")
        try Data(synthRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[6]))

        // 7. Sanitized filenames (traversal, control chars, colons, Unicode whitespace-only, dot-dot, >200 UTF-8 bytes).
        let longStem = String(repeating: "é", count: 120) + ".txt" // 244 UTF-8 bytes
        pasteboard.pasteboardItems = [
            [
                "public.utf8-plain-text": Data("a".utf8),
                MobileClipboardFiles.filenameTypeIdentifier: Data("../../secret/dir/my:file\u{0007}.txt".utf8),
            ],
            [
                "public.utf8-plain-text": Data("b".utf8),
                MobileClipboardFiles.filenameTypeIdentifier: Data("\u{2003}\u{00A0}\u{3000}".utf8),
            ],
            [
                "com.adobe.pdf": Data("%PDF-1.7".utf8),
                MobileClipboardFiles.filenameTypeIdentifier: Data("..".utf8),
            ],
            [
                "public.utf8-plain-text": Data("d".utf8),
                MobileClipboardFiles.filenameTypeIdentifier: Data(longStem.utf8),
            ],
        ]
        pasteboard.suggestedNames = [:]
        let sanitizedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(sanitizedRes.status == "completed")
        try Data(sanitizedRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[7]))

        // 8. Suggested name from NSItemProvider allows reading a text file item cleanly.
        pasteboard.pasteboardItems = [["public.utf8-plain-text": Data("provider text".utf8)]]
        pasteboard.suggestedNames = [0: "from-files.txt"]
        let providerRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(providerRes.status == "completed")
        precondition(providerRes.clipboard?.files?.first?.name == "from-files.txt")
        precondition(providerRes.clipboard?.files?.first?.mediaType == "text/plain")

        // 9. Bounds & security rejection on write-files without mutating pasteboard.
        let sentinel: [[String: Data]] = [["public.utf8-plain-text": Data("sentinel".utf8)]]
        let validB64 = Data("hello".utf8).base64EncodedString()
        let invalidWriteBatches: [[MobileFileExport]] = [
            [], // 0 files
            Array(repeating: MobileFileExport(name: "f.txt", mediaType: "text/plain", data: validB64), count: 5), // >4 files
            [MobileFileExport(name: "huge.bin", mediaType: "application/octet-stream", data: fixture.oversizedSingle)], // >1 MiB single
            [
                MobileFileExport(name: "a.bin", mediaType: "application/octet-stream", data: fixture.halfMax),
                MobileFileExport(name: "b.bin", mediaType: "application/octet-stream", data: fixture.halfMaxPlusOne),
            ], // >1 MiB combined
            [MobileFileExport(name: "empty.txt", mediaType: "text/plain", data: "")], // empty data
            [MobileFileExport(name: "badb64.txt", mediaType: "text/plain", data: "not!base64")], // bad base64
            [MobileFileExport(name: "noncanon.txt", mediaType: "text/plain", data: validB64 + "\n")], // non-canonical base64
            [MobileFileExport(name: "", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "   ", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "\u{00A0}", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "\u{2003}", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "\u{3000}", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: ".", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "..", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "../escape.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "dir/file.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "dir\\file.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "C:file.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "bad\u{0000}nul.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "bad\nline.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: String(repeating: "x", count: 201), mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "invalid", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "/plain", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain;", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain; bad", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain; charset=utf-8; CHARSET=latin1", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain; note=\"unclosed", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain\n", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/" + String(repeating: "a", count: 124), data: validB64)],
        ]
        for badFiles in invalidWriteBatches {
            pasteboard.pasteboardItems = sentinel
            pasteboard.resetCounts()
            let req = MobileClipboardRequest(operation: "write-files", files: badFiles)
            let res = adapter.perform(req, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.setItemsCalls == 0 && pasteboard.pasteboardItems == sentinel)
            precondition(!res.json.contains("escape.txt") && !res.json.contains(validB64))
        }

        // 10. Non-file pasteboards return unsupported with ZERO data reads.
        let nonFileCases: [[[String: Data]]] = [
            [], // empty
            [["public.utf8-plain-text": Data("plain text only".utf8)]], // bare text
            [["public.url": Data("https://example.org".utf8)]], // web URL
            [["com.example.unregistered": Data("opaque".utf8)]], // unregistered UTI without metadata
        ]
        for items in nonFileCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [:]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "unsupported" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "non-file pasteboard must not read item data")
        }

        // 11. Forbidden file-URL / directory / symlink / alias / package / >4-item / mixed pasteboards fail with ZERO data reads and ZERO path leaks.
        let forbiddenCases: [[[String: Data]]] = [
            [["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8)]],
            [["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8), "com.adobe.pdf": Data("%PDF-1.7".utf8)]],
            [["public.symlink": Data("link".utf8)]],
            [["public.directory": Data("dir".utf8)]],
            [["public.folder": Data("folder".utf8)]],
            [["com.apple.alias-file": Data("alias".utf8)]],
            [["com.apple.package": Data("pkg".utf8)]],
            [["com.apple.bundle": Data("bundle".utf8)]],
            Array(repeating: ["com.adobe.pdf": Data("%PDF-1.7".utf8)], count: 5), // >4 files
            [["com.adobe.pdf": Data("%PDF-1.7".utf8)], ["public.utf8-plain-text": Data("mixed text".utf8)]], // mixed
            [["public.utf8-plain-text": Data("mixed text".utf8)], ["com.adobe.pdf": Data("%PDF-1.7".utf8)]], // mixed reversed
        ]
        for items in forbiddenCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [:]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "forbidden/oversized-count/mixed pasteboard must fail before reading item data")
            precondition(!res.json.contains("/private/var") && !res.json.contains("secret.pdf"))
        }

        // 12. Oversized or 0-byte read items fail with no payload.
        let oversizedRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes + 1)
        let halfRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes / 2)
        let halfPlusOneRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes / 2 + 1)
        for badItems in [
            [["com.adobe.pdf": Data()]], // 0-byte file
            [["com.adobe.pdf": oversizedRead]], // >1 MiB single
            [["com.adobe.pdf": halfRead], ["com.adobe.pdf": halfPlusOneRead]], // >1 MiB combined
        ] {
            pasteboard.pasteboardItems = badItems
            pasteboard.suggestedNames = [:]
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
        }

        // 13. Denied pasteboard read returns denied with no payload.
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7".utf8)]]
        pasteboard.denyRead = true
        let deniedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(deniedRes.status == "denied" && deniedRes.clipboard == nil && deniedRes.wire["clipboard"] == nil)
        pasteboard.denyRead = false

        // 14. Background, unadmitted, or mid-flight cancelled read-files & write-files refuse with ZERO pasteboard reads/writes.
        for (fg, admitted) in [(false, true), (true, false), (false, false)] {
            foreground = fg
            pasteboard.pasteboardItems = sentinel
            pasteboard.resetCounts()
            let r = adapter.perform(fixture.readRequest.clipboard!, admittedAction: admitted, allowImage: true, allowFiles: true)
            let w = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: admitted, allowImage: true, allowFiles: true)
            precondition(r.status == "cancelled" && r.clipboard == nil)
            precondition(w.status == "cancelled" && w.clipboard == nil)
            precondition(pasteboard.itemCountCalls == 0 && pasteboard.itemTypesCalls == 0 &&
                         pasteboard.itemDataReadCalls == 0 && pasteboard.setItemsCalls == 0)
            precondition(pasteboard.pasteboardItems == sentinel)
        }
        foreground = true

        // Mid-flight background loss during offMain write-files cancels without mutating pasteboard.
        pasteboard.pasteboardItems = sentinel
        pasteboard.resetCounts()
        var pendingWork: (() -> Void)?
        var asyncResult: MobileServiceResult?
        adapter.perform(
            fixture.batchWrite.clipboard!,
            admittedAction: true,
            allowImage: true,
            allowFiles: true,
            isActive: { true },
            offMain: { pendingWork = $0 },
            onMain: { $0() },
            completion: { asyncResult = $0 }
        )
        foreground = false
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && pasteboard.setItemsCalls == 0 && pasteboard.pasteboardItems == sentinel)
        foreground = true

        // Mid-flight inactive cancellation on read-files stays cancelled even after foreground resume.
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7".utf8)]]
        var active = true
        pendingWork = nil
        asyncResult = nil
        adapter.perform(
            fixture.readRequest.clipboard!,
            admittedAction: true,
            allowImage: true,
            allowFiles: true,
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

        // 15. WebView / non-native runner (allowFiles: false) refuses read-files & write-files as unsupported with ZERO pasteboard touches.
        pasteboard.pasteboardItems = sentinel
        pasteboard.resetCounts()
        let wvRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: false, allowImage: false, allowFiles: false)
        let wvWrite = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: false, allowImage: false, allowFiles: false)
        precondition(wvRead.status == "unsupported" && wvRead.clipboard == nil)
        precondition(wvWrite.status == "unsupported" && wvWrite.clipboard == nil)
        precondition(pasteboard.itemCountCalls == 0 && pasteboard.itemTypesCalls == 0 &&
                     pasteboard.itemDataReadCalls == 0 && pasteboard.setItemsCalls == 0)
        precondition(pasteboard.pasteboardItems == sentinel)
    }
}
`
