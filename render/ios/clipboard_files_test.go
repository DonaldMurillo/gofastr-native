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

	customDocs := []files.Document{
		{Name: "payload.gofastr", MediaType: "application/x-custom-gofastr", Data: []byte("custom-gofastr-bytes")},
	}
	customWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: customDocs}
	if err := customWrite.Validate(); err != nil {
		t.Fatalf("custom MIME write failed Go validation: %v", err)
	}

	rtfDocs := []files.Document{
		{Name: "doc.rtf", MediaType: "text/rtf", Data: []byte(`{\rtf1 doc}`)},
	}
	rtfWrite := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: rtfDocs}
	if err := rtfWrite.Validate(); err != nil {
		t.Fatalf("RTF write failed Go validation: %v", err)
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
		"customWrite":     nativeui.ServiceRequest{ID: "clip-write-custom", Clipboard: &customWrite},
		"rtfWrite":        nativeui.ServiceRequest{ID: "clip-write-rtf", Clipboard: &rtfWrite},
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
	customReadOutPath := filepath.Join(directory, "custom-read-out.json")
	rtfReadOutPath := filepath.Join(directory, "rtf-read-out.json")
	synthesizedReadOutPath := filepath.Join(directory, "synthesized-read-out.json")
	sanitizedReadOutPath := filepath.Join(directory, "sanitized-read-out.json")

	compileRunChecks(t, directory, "clipboard-files-checks", "import Foundation\n"+draftDTOs(t)+clipboardFilesChecks,
		"clipboard files Foundation checks do not compile", "UIKit clipboard files regression",
		append([]string{"-O"}, sources...),
		[]string{fixturePath, writeOutPath, batchReadOutPath, extraReadOutPath, quotedReadOutPath, customReadOutPath, rtfReadOutPath, synthesizedReadOutPath, sanitizedReadOutPath})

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

	// 4b. Verify unregistered custom MIME type writes public.data (no dynamic UTI) and round-trips cleanly.
	verifyRead(customReadOutPath, customDocs)

	// 4c. Verify text/rtf round-trips cleanly even when UIKit synthesizes com.apple.rtfd alongside public.rtf.
	verifyRead(rtfReadOutPath, rtfDocs)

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
    let customWrite: MobileServiceRequest
    let rtfWrite: MobileServiceRequest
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

    func itemSuggestedNames() -> [String?] {
        suggestedNameCalls += 1
        return (0..<pasteboardItems.count).map { suggestedNames[$0] }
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
        try fixture.customWrite.validate()
        try fixture.rtfWrite.validate()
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

        pasteboard.resetCounts()
        let batchReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(batchReadRes.status == "completed" && batchReadRes.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0, "explicit filename metadata must not access itemProviders")
        try Data(batchReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))

        // 3. Round-trip CSV/JPEG/octet-stream/custom MIME batch (custom MIME falls back to public.data, never dyn.*).
        let extraWriteRes = adapter.perform(fixture.extraWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 4)
        precondition(pasteboard.pasteboardItems[0]["public.comma-separated-values-text"] != nil)
        precondition(pasteboard.pasteboardItems[1]["public.jpeg"] != nil)
        precondition(pasteboard.pasteboardItems[2]["public.data"] != nil)
        precondition(pasteboard.pasteboardItems[3]["public.data"] != nil, "unregistered MIME type must fall back to public.data")
        precondition(pasteboard.pasteboardItems[3][MobileClipboardFiles.mediaTypeIdentifier] == Data("application/vnd.example+json".utf8))
        precondition(!pasteboard.pasteboardItems[3].keys.contains(where: { $0.hasPrefix("dyn.") }), "write-files must not emit dynamic UTIs")
        pasteboard.resetCounts()
        let extraReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraReadRes.status == "completed" && extraReadRes.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(extraReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))

        // 4. Round-trip RFC 2045 quoted mediaType parameter stripping.
        let quotedWriteRes = adapter.perform(fixture.quotedWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedWriteRes.status == "completed")
        pasteboard.resetCounts()
        let quotedReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedReadRes.status == "completed" && quotedReadRes.clipboard?.files?.first?.mediaType == "text/plain")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(quotedReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))

        // 4b. Unregistered custom MIME type (application/x-custom-gofastr) writes public.data + dev.gofastr.clipboard.media-type (no dynamic UTI).
        let customWriteRes = adapter.perform(fixture.customWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(customWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 1)
        precondition(pasteboard.pasteboardItems[0]["public.data"] == Data("custom-gofastr-bytes".utf8))
        precondition(pasteboard.pasteboardItems[0][MobileClipboardFiles.mediaTypeIdentifier] == Data("application/x-custom-gofastr".utf8))
        precondition(pasteboard.pasteboardItems[0][MobileClipboardFiles.filenameTypeIdentifier] == Data("payload.gofastr".utf8))
        precondition(!pasteboard.pasteboardItems[0].keys.contains(where: { $0.hasPrefix("dyn.") }), "custom MIME must not write dynamic UTI")
        pasteboard.resetCounts()
        let customReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(customReadRes.status == "completed" && customReadRes.clipboard?.files?.count == 1)
        precondition(customReadRes.clipboard?.files?.first?.mediaType == "application/x-custom-gofastr")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(customReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[6]))

        // 4c. text/rtf write-files -> read-files round-trips cleanly even when UIKit synthesizes com.apple.rtfd into types(forItemSet:).
        let rtfWriteRes = adapter.perform(fixture.rtfWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 1)
        precondition(pasteboard.pasteboardItems[0]["public.rtf"] == Data("{\\rtf1 doc}".utf8))
        precondition(pasteboard.pasteboardItems[0]["com.apple.rtfd"] == nil, "write-files must not emit com.apple.rtfd")
        precondition(MobileClipboardFiles.isForbiddenTypeIdentifier("com.apple.rtfd"), "standalone com.apple.rtfd remains a forbidden package")
        for flatTextType in [
            "public.utf8-plain-text", "public.plain-text", "public.text",
            "public.utf16-plain-text", "public.utf16-external-plain-text",
            "com.apple.traditional-mac-plain-text", "public.rtf",
            "com.apple.flat-rtfd", "public.html", "com.apple.webarchive", "public.xhtml",
        ] {
            precondition(!MobileClipboardFiles.isForbiddenTypeIdentifier(flatTextType), "flat text UTI must not be shadowed by isForbiddenTypeIdentifier: \(flatTextType)")
        }
        precondition(
            MobileClipboardFiles.classifyItem(types: [
                "com.apple.rtfd",
                "public.rtf",
                MobileClipboardFiles.filenameTypeIdentifier,
                MobileClipboardFiles.mediaTypeIdentifier,
            ]) == .file(typeIdentifier: "public.rtf", hasFilenameType: true, hasURLNameType: false, hasMediaType: true),
            "com.apple.rtfd must never be chosen over public.rtf"
        )
        precondition(
            MobileClipboardFiles.classifyItem(types: [
                "com.apple.rtfd",
                "com.apple.flat-rtfd",
                MobileClipboardFiles.filenameTypeIdentifier,
            ]) == .file(typeIdentifier: "com.apple.flat-rtfd", hasFilenameType: true, hasURLNameType: false, hasMediaType: false),
            "com.apple.rtfd must never be chosen in the fallback payload loop"
        )
        // Simulate UIKit/PasteboardServices synthesizing com.apple.rtfd alongside public.rtf.
        pasteboard.pasteboardItems[0]["com.apple.rtfd"] = Data("synthesized-rtfd".utf8)
        pasteboard.resetCounts()
        let rtfReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfReadRes.status == "completed" && rtfReadRes.clipboard?.files?.count == 1)
        precondition(rtfReadRes.clipboard?.files?.first?.name == "doc.rtf" && rtfReadRes.clipboard?.files?.first?.mediaType == "text/rtf")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(rtfReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[7]))

        // 5. Exact 1 MiB combined across 4 files succeeds.
        let exactMaxRes = adapter.perform(fixture.exactMaxWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRes.status == "completed")
        pasteboard.resetCounts()
        let exactMaxRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRead.status == "completed" && exactMaxRead.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0)

        // 6. Synthesized default filenames when pasteboard items lack filenames (also checks public.png beats public.tiff, and itemProviders fetched once).
        pasteboard.pasteboardItems = [
            ["com.adobe.pdf": Data("%PDF-1.7\nsynth".utf8)],
            ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00]), "public.png": pngBytes],
            ["public.data": Data([0xDE, 0xAD, 0xBE, 0xEF])],
        ]
        pasteboard.suggestedNames = [:]
        pasteboard.resetCounts()
        let synthRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(synthRes.status == "completed")
        precondition(pasteboard.suggestedNameCalls == 1, "itemProviders must be read at most once per read-files call")
        try Data(synthRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[8]))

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
        pasteboard.resetCounts()
        let sanitizedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(sanitizedRes.status == "completed")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(sanitizedRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[9]))

        // 8. Valid external file items without dev.gofastr.clipboard.filename read suggestedName cleanly after pre-inspection, at most once per read-files.
        pasteboard.pasteboardItems = [
            ["com.adobe.pdf": Data("%PDF-1.7\nprovider".utf8)],
            ["public.png": pngBytes],
            ["public.data": Data([0xCA, 0xFE])],
        ]
        pasteboard.suggestedNames = [0: "from-files.pdf", 1: "diagram.png"]
        pasteboard.resetCounts()
        let providerRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(providerRes.status == "completed")
        precondition(providerRes.clipboard?.files?.count == 3)
        precondition(providerRes.clipboard?.files?[0].name == "from-files.pdf" && providerRes.clipboard?.files?[0].mediaType == "application/pdf")
        precondition(providerRes.clipboard?.files?[1].name == "diagram.png" && providerRes.clipboard?.files?[1].mediaType == "image/png")
        precondition(providerRes.clipboard?.files?[2].name == "clipboard-3.bin" && providerRes.clipboard?.files?[2].mediaType == "application/octet-stream")
        precondition(pasteboard.suggestedNameCalls == 1, "external file batch must read itemProviders at most once per read-files")

        // Bare plain text without dev.gofastr.clipboard.* metadata returns unsupported without ever querying itemProviders, even if a suggestedName exists.
        pasteboard.pasteboardItems = [["public.utf8-plain-text": Data("provider text".utf8)]]
        pasteboard.suggestedNames = [0: "from-files.txt"]
        pasteboard.resetCounts()
        let bareTextWithSuggested = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(bareTextWithSuggested.status == "unsupported" && bareTextWithSuggested.clipboard == nil)
        precondition(pasteboard.itemDataReadCalls == 0 && pasteboard.suggestedNameCalls == 0)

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

        // 10. Non-file pasteboards (including Safari web links & Safari/Mail rich text) return unsupported with ZERO data or itemProviders reads.
        let nonFileCases: [[[String: Data]]] = [
            [], // empty
            [["public.utf8-plain-text": Data("plain text only".utf8)]], // bare text
            [["public.url": Data("https://example.org".utf8)]], // web URL
            [[
                "public.url": Data("https://example.org".utf8),
                "public.url-name": Data("Example Domain".utf8),
                "public.utf8-plain-text": Data("https://example.org".utf8),
            ]], // Safari / iOS copied web link
            [[
                "com.apple.webarchive": Data("<webarchive/>".utf8),
                "public.rtf": Data("{\\rtf1 formatted}".utf8),
                "public.utf8-plain-text": Data("formatted".utf8),
            ]], // Safari / Mail copied rich text (webarchive + rtf + plain text)
            [[
                "com.apple.webarchive": Data("<webarchive/>".utf8),
                "public.html": Data("<p>formatted</p>".utf8),
                "public.rtf": Data("{\\rtf1 formatted}".utf8),
                "public.utf8-plain-text": Data("formatted".utf8),
                "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // Safari / Mail / Notes copied rich text with UIKit-synthesized com.apple.rtfd
            [[
                "public.rtf": Data("{\\rtf1 formatted}".utf8),
                "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // bare RTF with UIKit-synthesized com.apple.rtfd
            [[
                "com.apple.flat-rtfd": Data("flat-rtfd".utf8),
                "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // bare flat-RTFD with companion com.apple.rtfd
            [[
                "public.xhtml": Data("<html/>".utf8),
                "public.utf8-plain-text": Data("formatted".utf8),
            ]], // Safari / Mail copied XHTML selection
            [["com.example.unregistered": Data("opaque".utf8)]], // unregistered UTI without metadata
        ]
        for items in nonFileCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [0: "should-not-read.txt"]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "unsupported" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "non-file pasteboard must not read item data")
            precondition(pasteboard.suggestedNameCalls == 0, "non-file pasteboard must not access itemProviders")
        }

        // 11. Forbidden file-URL / directory / symlink / alias / package / >4-item / mixed pasteboards fail with ZERO data or itemProviders reads and ZERO path leaks.
        let forbiddenCases: [[[String: Data]]] = [
            [["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8)]],
            [["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8), "com.adobe.pdf": Data("%PDF-1.7".utf8)]],
            [["public.symlink": Data("link".utf8)]],
            [["public.directory": Data("dir".utf8)]],
            [["public.folder": Data("folder".utf8)]],
            [["com.apple.alias-file": Data("alias".utf8)]],
            [["com.apple.package": Data("pkg".utf8)]],
            [["com.apple.package": Data("pkg".utf8), "public.utf8-plain-text": Data("name".utf8)]],
            [["com.apple.bundle": Data("bundle".utf8)]],
            [["com.apple.application-bundle": Data("app".utf8)]],
            [["com.apple.application-bundle": Data("app".utf8), "public.rtf": Data("{\\rtf1 x}".utf8)]],
            [["com.apple.rtfd": Data("standalone-rtfd-pkg".utf8)]],
            [[
                "com.apple.rtfd": Data("standalone-rtfd-pkg".utf8),
                MobileClipboardFiles.filenameTypeIdentifier: Data("doc.rtfd".utf8),
            ]],
            [[
                "public.file-url": Data("file:///private/var/mobile/doc.rtfd".utf8),
                "com.apple.rtfd": Data("rtfd-pkg".utf8),
                "public.rtf": Data("{\\rtf1 doc}".utf8),
            ]],
            Array(repeating: ["com.adobe.pdf": Data("%PDF-1.7".utf8)], count: 5), // >4 files
            [["com.adobe.pdf": Data("%PDF-1.7".utf8)], ["public.utf8-plain-text": Data("mixed text".utf8)]], // mixed
            [["public.utf8-plain-text": Data("mixed text".utf8)], ["com.adobe.pdf": Data("%PDF-1.7".utf8)]], // mixed reversed
            [
                ["com.adobe.pdf": Data("%PDF-1.7".utf8)],
                [
                    "public.url": Data("https://example.org".utf8),
                    "public.url-name": Data("Example Domain".utf8),
                    "public.utf8-plain-text": Data("https://example.org".utf8),
                ],
            ], // mixed with Safari web link
            [
                ["com.adobe.pdf": Data("%PDF-1.7".utf8)],
                ["com.apple.webarchive": Data("<webarchive/>".utf8), "public.utf8-plain-text": Data("hi".utf8)],
            ], // mixed with Safari rich text
        ]
        for items in forbiddenCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [0: "should-not-read.pdf"]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "forbidden/oversized-count/mixed pasteboard must fail before reading item data")
            precondition(pasteboard.suggestedNameCalls == 0, "forbidden/oversized-count/mixed pasteboard must fail before accessing itemProviders")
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
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            if badItems.count == 1 {
                precondition(pasteboard.suggestedNameCalls == 0, "single invalid payload must fail before accessing itemProviders")
            }
        }

        // 13. Denied pasteboard read returns denied with no payload and zero itemProviders reads.
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7".utf8)]]
        pasteboard.denyRead = true
        pasteboard.resetCounts()
        let deniedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(deniedRes.status == "denied" && deniedRes.clipboard == nil && deniedRes.wire["clipboard"] == nil)
        precondition(pasteboard.suggestedNameCalls == 0)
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
                         pasteboard.suggestedNameCalls == 0 && pasteboard.itemDataReadCalls == 0 &&
                         pasteboard.setItemsCalls == 0)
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
                     pasteboard.suggestedNameCalls == 0 && pasteboard.itemDataReadCalls == 0 &&
                     pasteboard.setItemsCalls == 0)
        precondition(pasteboard.pasteboardItems == sentinel)
    }
}
`
