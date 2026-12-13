package macos

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind"
)

func TestFileStreamChecksCopyLengthAndCommitState(t *testing.T) {
	source, err := Sources.ReadFile("GofastrMacFileStreams.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ name, body string }{
		{"cancel only while copying a live stream and honor claim checks", "guard state == .copying, !released, claimed || !onlyIfClaimed else { return false }"},
		{"enter commit before rename", "state = .committing\n            }\n            guard rename(temporary, destination.path) == 0"},
		{"use the actual cancellation state at settlement", "let outcome = stream.isCancelled ? .cancelled : outcome"},
		{"reject a larger source before forwarding the chunk", "guard data.count <= remaining else { throw MacFileAccess.Failure.invalid }\n                try bridge.writeImport"},
		{"require the original size before finishing the import", "guard remaining == 0 else { throw MacFileAccess.Failure.invalid }\n        }\n        try check()\n        try bridge.finishImport"},
		{"finish multi-import only after every file copies", "try check()\n        try finishMultiImport(id)"},
		{"watch owner loss after copy until settlement", "final class MacFileSettlement"},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(string(source), check.body) {
				t.Fatal("missing AppKit stream guard")
			}
		})
	}
	filesSource, err := Sources.ReadFile("GofastrMacFiles.swift")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(filesSource), "picker.allowsMultipleSelection = multiple") {
		t.Fatal("missing AppKit multi-selection panel guard")
	}
}

func TestMacFileBindMultiImportEndToEnd(t *testing.T) {
	runCommand := func(t *testing.T, rt *nativeui.Runtime, cmd nativeui.Command) nativeui.Reply {
		t.Helper()
		cmd.Version = nativeui.ProtocolVersion
		raw, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		replyRaw, err := rt.CommandJSON(context.Background(), string(raw))
		if err != nil {
			t.Fatal(err)
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(replyRaw), &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}

	openMultiFixture := func(t *testing.T, pick files.MultiPick, respond nativeui.FileRespond) (*nativeui.Runtime, string, string, string) {
		t.Helper()
		app, err := nativeui.New("/edit", nativeui.Route{
			Path: "/edit",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if contract, ok := nativeui.RendererContract(ctx); !ok ||
					contract.Renderer != "appkit" ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable {
					t.Error("appkit contract did not advertise multi-import")
				}
				return nativeui.Screen{
					Title:   "Editor",
					Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
					Actions: []nativeui.Action{{ID: "import", Label: "Import"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", MultiPick: &pick}}, nil
				},
			},
			Files: map[string]nativeui.FileRespond{"import": respond},
		})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := runCommand(t, rt, nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
			Minimum: 1, Maximum: 1, Renderer: "appkit",
			Capabilities: map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
				nativeui.CapabilityDrafts:     nativeui.SupportAvailable,
				nativeui.CapabilityFiles:      nativeui.SupportAvailable,
			},
			Operations: map[nativeui.Capability][]string{
				nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation},
			},
		}})
		if hello.Error != nil || hello.Connection == "" {
			t.Fatalf("appkit hello failed: %+v", hello)
		}
		opened := runCommand(t, rt, nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/edit"})
		if opened.Error != nil || opened.Instance == "" {
			t.Fatalf("open failed: %+v", opened)
		}
		action := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-1", Action: "import", Values: map[string]string{"body": "unsaved draft"}}
		if reply := runCommand(t, rt, action); reply.Error != nil {
			t.Fatalf("action failed: %+v", reply)
		}
		action.Kind = "complete"
		issued := runCommand(t, rt, action)
		if issued.Error != nil || issued.FileID == "" {
			t.Fatalf("multi-import admission failed: %+v", issued)
		}
		t.Cleanup(func() { macfilebind.Release(issued.FileID) })
		return rt, hello.Connection, opened.Instance, issued.FileID
	}

	t.Run("ordered import survives source removal and cleans scratch", func(t *testing.T) {
		input, scratch := t.TempDir(), t.TempDir()
		names := []string{"second.txt", "first.txt", "empty.txt"}
		bodies := []string{"two-bytes", "one", ""}
		paths := make([]string, len(names))
		for i, name := range names {
			paths[i] = filepath.Join(input, name)
			if err := os.WriteFile(paths[i], []byte(bodies[i]), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var handles []*files.Handle
		var draft string
		defer func() {
			for _, h := range handles {
				h.Close()
			}
		}()
		pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 16, MaxTotalBytes: 12}
		rt, conn, inst, id := openMultiFixture(t, pick, func(_ context.Context, req nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
			handles = slices.Clone(res.Handles)
			draft = req.Values["body"]
			return nativeui.Result{Announcement: "Imported 3 files"}, nil
		})
		for i, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := macfilebind.BeginImport(id, scratch, names[i], "text/plain"); err != nil {
				t.Fatal(err)
			}
			if len(data) > 0 {
				if err := macfilebind.WriteImport(id, data); err != nil {
					t.Fatal(err)
				}
			}
			if err := macfilebind.FinishImport(id); err != nil {
				t.Fatal(err)
			}
		}
		if err := macfilebind.FinishMultiImport(id); err != nil {
			t.Fatal(err)
		}
		res := runCommand(t, rt, nativeui.Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-1",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
			Values: map[string]string{"body": "unsaved draft"},
		})
		if res.Error != nil {
			t.Fatalf("file-result failed: %+v", res)
		}
		macfilebind.Release(id) // safe after SettleMultiImport
		if draft != "unsaved draft" || len(handles) != len(names) {
			t.Fatalf("draft %q, handles %d", draft, len(handles))
		}
		for _, path := range paths {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		for i, handle := range handles {
			info := handle.Info()
			if info.Name != names[i] || info.Size != int64(len(bodies[i])) {
				t.Fatalf("handle %d metadata = %+v", i, info)
			}
			r, err := handle.Open()
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			r.Close()
			if err != nil || string(got) != bodies[i] {
				t.Fatalf("handle %d bytes = %q, want %q: %v", i, got, bodies[i], err)
			}
			handle.Close()
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived handle Close: %v, %v", entries, err)
		}
	})

	t.Run("rejected later file and limits clean up earlier snapshots", func(t *testing.T) {
		for _, mode := range []string{"over-count", "per-file", "total-bytes", "bad-extension"} {
			t.Run(mode, func(t *testing.T) {
				scratch := t.TempDir()
				pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
				_, _, _, id := openMultiFixture(t, pick, func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
					t.Error("rejected multi-import invoked continuation")
					return nativeui.Result{}, nil
				})
				if err := macfilebind.BeginImport(id, scratch, "first.txt", "text/plain"); err != nil {
					t.Fatal(err)
				}
				if err := macfilebind.WriteImport(id, []byte("1234")); err != nil {
					t.Fatal(err)
				}
				if err := macfilebind.FinishImport(id); err != nil {
					t.Fatal(err)
				}
				switch mode {
				case "over-count":
					if err := macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"); err != nil {
						t.Fatal(err)
					}
					if err := macfilebind.FinishImport(id); err != nil {
						t.Fatal(err)
					}
					if err := macfilebind.BeginImport(id, scratch, "third.txt", "text/plain"); err == nil {
						t.Fatal("over-count file was accepted")
					}
				case "per-file":
					if err := macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"); err != nil {
						t.Fatal(err)
					}
					if err := macfilebind.WriteImport(id, []byte("12345")); err == nil {
						t.Fatal("oversized per-file write was accepted")
					}
				case "total-bytes":
					if err := macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"); err != nil {
						t.Fatal(err)
					}
					if err := macfilebind.WriteImport(id, []byte("123")); err == nil {
						t.Fatal("combined total overflow was accepted")
					}
				case "bad-extension":
					if err := macfilebind.BeginImport(id, scratch, "second.bin", "application/octet-stream"); err == nil {
						t.Fatal("disallowed extension was accepted")
					}
				}
				if err := macfilebind.FinishMultiImport(id); err == nil {
					t.Fatal("failed multi-import finished")
				}
				macfilebind.Release(id)
				if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
					t.Fatalf("scratch files survived release: %v, %v", entries, err)
				}
			})
		}
	})

	t.Run("revocation after copy before settlement cancels without invoking continuation", func(t *testing.T) {
		scratch := t.TempDir()
		pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8}
		var calls int
		rt, conn, inst, id := openMultiFixture(t, pick, func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			calls++
			return nativeui.Result{}, nil
		})
		for _, name := range []string{"first.txt", "second.txt"} {
			if err := macfilebind.BeginImport(id, scratch, name, "text/plain"); err != nil {
				t.Fatal(err)
			}
			if err := macfilebind.WriteImport(id, []byte("ok")); err != nil {
				t.Fatal(err)
			}
			if err := macfilebind.FinishImport(id); err != nil {
				t.Fatal(err)
			}
		}
		if err := macfilebind.FinishMultiImport(id); err != nil {
			t.Fatal(err)
		}
		macfilebind.Release(id)
		if macfilebind.Check(id) == nil {
			t.Fatal("released transfer still passed Check")
		}
		res := runCommand(t, rt, nativeui.Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-revoked",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
		})
		if res.Error != nil || res.Response == nil || res.Response.Announcement != "File task cancelled" || calls != 0 {
			t.Fatalf("revoked multi-import did not settle as cancelled: %+v, calls %d", res, calls)
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived revocation: %v, %v", entries, err)
		}
	})

	t.Run("finishing multi-import while a file is still open fails and rejects settlement", func(t *testing.T) {
		scratch := t.TempDir()
		pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 16}
		var calls int
		rt, conn, inst, id := openMultiFixture(t, pick, func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			calls++
			return nativeui.Result{}, nil
		})
		if err := macfilebind.BeginImport(id, scratch, "a.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := macfilebind.WriteImport(id, []byte("first")); err != nil {
			t.Fatal(err)
		}
		if err := macfilebind.FinishImport(id); err != nil {
			t.Fatal(err)
		}
		if err := macfilebind.BeginImport(id, scratch, "b.txt", "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := macfilebind.WriteImport(id, []byte("part")); err != nil {
			t.Fatal(err)
		}
		if err := macfilebind.FinishMultiImport(id); err == nil {
			t.Fatal("FinishMultiImport succeeded before FinishImport on second file")
		}
		res := runCommand(t, rt, nativeui.Command{
			Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-unfinished",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
		})
		if res.Error == nil || res.Error.Code != "validation" || calls != 0 {
			t.Fatalf("unfinished multi-import settled: %+v, calls %d", res, calls)
		}
		macfilebind.Release(id)
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived unfinished release: %v, %v", entries, err)
		}
	})
}

// A real AppKit window owns the progress sheet. Fixture chooser answers and
// binary callbacks make cancellation and ownership changes deterministic.
const streamFileChecks = `
func checkFileStreams(in dir: URL, helloFile: URL) throws {
    let log = FileWireLog()
    let destination = dir.appendingPathComponent("Stream.bin")
    let previous = Data("keep the existing export".utf8)
    let bytes = Data((0..<((2 << 20) + 17)).map { UInt8(truncatingIfNeeded: $0) })
    let chunkSize = 32 << 10
    let interrupted = DispatchSemaphore(value: 0)
    var positions: [String: Int] = [:]
    var imported = Data()
    let streams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-open-"), "import starts on a worker with the admitted ID")
            expect(directory == dir.path && name == "Stream.bin" && mediaType == MacFileAccess.mediaType(of: destination),
                "the bridge receives the app directory and leaf metadata")
            imported = Data()
        },
        writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "import uses bounded binary chunks off the UI thread")
            imported.append(data)
            if id == "opaque-open-2" {
                log.record(["kind": "blocked", "id": id])
                expect(interrupted.wait(timeout: .now() + 5) == .success, "owner loss cancels the import worker")
            }
            if imported.count == data.count && (id == "opaque-open-4" || id == "opaque-open-5") {
                let source = try FileHandle(forWritingTo: destination)
                defer { try? source.close() }
                if id == "opaque-open-4" {
                    try source.truncate(atOffset: UInt64(chunkSize))
                } else {
                    try source.seekToEnd()
                    try source.write(contentsOf: Data([42]))
                }
            }
        },
        finishImport: { id in
            log.record(["kind": "finishedImport", "id": id])
            expect(id == "opaque-open-1" && imported == bytes, "the imported snapshot matches every exported byte")
        },
        readExport: { id in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-save-"), "export opens on a worker with the admitted ID")
            let offset = positions[id, default: 0]
            if offset != 0 && id != "opaque-save-1" && id != "opaque-save-after-commit" {
                if id == "opaque-save-2" {
                    log.record(["kind": "blocked", "id": id])
                    expect(interrupted.wait(timeout: .now() + 5) == .success, "Cancel unblocks the export source")
                }
                throw CocoaError(.fileReadUnknown)
            }
            let end = min(bytes.count, offset + chunkSize)
            positions[id] = end
            return bytes.subdata(in: offset..<end)
        },
        check: { _ in },
        cancel: { id in log.record(["kind": "cancel", "id": id]); interrupted.signal() },
        release: { id in log.record(["kind": "release", "id": id]) }
    )
    let root = #"{"route":"/","title":"Streams","actions":[{"id":"save","label":"Save As","primary":true},{"id":"sheet","label":"Choose","icon":"file"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let draft = #"{"baseline":{"body":""},"values":{"body":"unsaved"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let sheet = #"{"route":"/sheet","title":"Stream Owner","actions":[{"id":"open","label":"Open","primary":true}]}"#
    let pick = #"{"id":"pick-definition","streamPick":{"title":"Open Large File","extensions":[".bin"],"maxBytes":3145728}}"#
    let save = #"{"id":"save-definition","streamExport":{"name":"Stream.bin","mediaType":"application/octet-stream"}}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: String) -> String { #"{"version":1,"# + fields + "}" }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let operations = hello?["operations"] as? [String: [String]]
            try Data(raw.utf8).write(to: helloFile)
            expect(operations?["files/v1"] == ["stream", "drop", "bookmarks"], "the binary bridge enables stream, drop, and bookmarks negotiation")
            return reply(#""connection":"stream-fixture""#)
        case "open":
            if input["route"] as? String == "/sheet" { return reply(#""instance":"owner","screen":"# + sheet) }
            return reply(#""instance":"root","screen":"# + root + #","editor":"# + draft)
        case "complete":
            let request = input["requestId"] as? String
            let actions = log.matching("action")
            if let action = actions.first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#) }
                let number = actions.filter { $0["action"] as? String == action }.count
                return reply(#""fileId":"opaque-\#(action)-\#(number)","response":{"version":1,"files":"# + (action == "open" ? pick : save) + "}")
            }
            let result = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = result["fileId"] as! String
            if id == "opaque-open-1" { return reply(#""response":{"version":1,"navigation":{"kind":"dismiss"}}"#) }
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id) settled"}"#)
        case "file-result":
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    }, fileStreams: streams)

    var answer: MacFilePanel.Selection?
    var chooser: NSSavePanel?
    var owner: NSWindow?
    let panel = MacFilePanel { panel, window, callback in
        chooser = panel
        owner = window
        answer = callback
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Stream Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func click(_ label: String) {
        let item = host.toolbar!.items.first { $0.label == label }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + label)
    }
    func contains(_ view: NSView, _ text: String) -> Bool {
        if let label = view as? NSTextField, label.stringValue == text { return true }
        return view.subviews.contains { contains($0, text) }
    }
    func button(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { button(in: $0) }.first
    }
    func select(_ response: NSApplication.ModalResponse) {
        awaitUI("chooser supplied a callback") { answer != nil }
        let callback = answer!
        answer = nil
        callback(response, response == .OK ? destination : nil)
        callback(.OK, destination)
    }
    func outcome(_ id: String, _ status: String, _ instance: String) {
        let results = log.matching("file-result").filter { $0["fileId"] as? String == id }
        expect(results.count == 1 && results[0]["instance"] as? String == instance &&
            results[0]["fileResult"] as? [String: String] == ["status": status], "one path-free result for " + id)
    }
    func saveAs(_ number: Int) {
        click("Save As")
        awaitUI("Save As is admitted") { answer != nil }
        expect(owner === host && chooser?.nameFieldStringValue == "Stream.bin", "Save As belongs to the root window")
        select(.OK)
        if number == 2 {
            awaitUI("the partial export waits in its owner's copy sheet") {
                host.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-save-2" }
            }
            expect(!renderer.windowShouldClose(host) && renderer.shouldTerminate() == .terminateCancel,
                "the active copy keeps the owner busy")
            button(in: host.attachedSheet!.contentView!)!.performClick(nil)
        }
        awaitUI("Save As finishes its copy and settlement") { contains(host.contentView!, "opaque-save-\(number) settled") }
        expect(host.attachedSheet == nil, "the copy sheet has ended")
    }
    func open() -> NSWindow {
        click("Choose")
        awaitUI("the app sheet is open") { host.attachedSheet?.title == "Stream Owner" }
        let sheet = host.attachedSheet!
        (sheet.contentViewController as! MacSheetController).onAction?("open")
        awaitUI("Open is admitted") { answer != nil }
        let picker = chooser as! NSOpenPanel
        expect(owner === sheet && picker.canChooseFiles && !picker.canChooseDirectories &&
            !picker.allowsMultipleSelection && !picker.allowedContentTypes.isEmpty, "Open is single-file and belongs to its app sheet")
        return sheet
    }
    awaitUI("the root can export") { host.toolbar?.items.contains { $0.label == "Save As" } == true }
    try previous.write(to: destination)
    saveAs(1)
    expect(try Data(contentsOf: destination) == bytes, "Save As atomically replaces the old file with the full stream")
    outcome("opaque-save-1", "completed", "root")
    expect(log.matching("file-result")[0]["values"] as? [String: String] == ["body": "unsaved"], "export retains the draft")
    _ = open()
    select(.OK)
    awaitUI("a streamed import can apply continuation navigation") { host.attachedSheet == nil }
    outcome("opaque-open-1", "completed", "owner")

    try previous.write(to: destination)
    saveAs(2)
    outcome("opaque-save-2", "cancelled", "root")
    expect(try Data(contentsOf: destination) == previous, "cancelling an export leaves the previous file intact")
    saveAs(3)
    outcome("opaque-save-3", "failed", "root")
    expect(try Data(contentsOf: destination) == previous, "a source failure leaves the previous file intact")
    expect(try !FileManager.default.contentsOfDirectory(atPath: dir.path).contains { $0.hasPrefix(".gofastr-export-") },
        "no temporary export survives success, failure or cancellation")

    try bytes.write(to: destination)
    let lost = open()
    select(.OK)
    awaitUI("the nested copy sheet belongs to the app sheet") {
        lost.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-open-2" }
    }
    host.endSheet(lost)
    awaitUI("ending the owner cancels and releases the transfer") {
        log.matching("release").contains { $0["id"] as? String == "opaque-open-2" } && log.matching("close").count == 2
    }
    outcome("opaque-open-2", "cancelled", "owner")
    let remaining = open()
    select(.cancel)
    awaitUI("chooser cancellation settles on its live owner") {
        contains(remaining.contentView!, "opaque-open-3 settled")
    }
    outcome("opaque-open-3", "cancelled", "owner")
    expect(log.matching("blocked").count == 2, "a cancelled chooser never starts copying")
    host.endSheet(remaining)

    for number in [4, 5] {
        try bytes.write(to: destination)
        let changing = open()
        select(.OK)
        let id = "opaque-open-\(number)"
        awaitUI("a changed source fails and releases its admission") {
            contains(changing.contentView!, id + " settled") &&
                log.matching("release").contains { $0["id"] as? String == id }
        }
        outcome(id, "failed", "owner")
        expect(!log.matching("finishedImport").contains { $0["id"] as? String == id },
            "a changed source never finishes the import")
        expect(imported.count <= bytes.count, "the import forwards no bytes beyond the original size")
        host.endSheet(changing)
    }

    try previous.write(to: destination)
    let id = "opaque-save-after-commit"
    let stream = MacFileStream(streams, id: id, directory: dir.path)
    let settle = DispatchSemaphore(value: 0)
    var lateOutcome: MacFileOutcome?
    let task = MacFileStreamTask(stream: stream, picker: NSSavePanel(), owner: host,
                                 worker: DispatchQueue(label: "test.file.commit"), title: "Export") { url in
        let result = try stream.write(to: url)
        log.record(["kind": "committed", "id": id])
        expect(settle.wait(timeout: .now() + 5) == .success, "the fixture clicks Cancel before settlement")
        return result
    } done: { outcome in
        stream.discard()
        lateOutcome = outcome
    }
    task.selected(.OK, destination)
    awaitUI("the rename succeeds while the copy sheet is still open") {
        host.attachedSheet != nil && log.matching("committed").contains { $0["id"] as? String == id }
    }
    button(in: host.attachedSheet!.contentView!)!.performClick(nil)
    settle.signal()
    awaitUI("the committed export reports its result") { lateOutcome != nil }
    expect(lateOutcome == .saved && !stream.isCancelled, "Cancel after commit reports the completed export")
    expect(try Data(contentsOf: destination) == bytes, "Cancel after commit leaves the replaced bytes in place")
    expect(!log.matching("cancel").contains { $0["id"] as? String == id } &&
        log.matching("release").contains { $0["id"] as? String == id }, "the completed transfer is released without cancellation")
}

func checkMultiFileImports(in dir: URL) throws {
    if case .multiPick(let decoded) = try fileDefinition(#"{"id":"multi","multiPick":{"title":"Choose Files","extensions":[".txt"],"maxFiles":32,"maxBytes":4,"maxTotalBytes":128}}"#) {
        let suffixes = try decoded.suffixes()
        expect(decoded.maxFiles == 32 && decoded.maxBytes == 4 && decoded.maxTotalBytes == 128 &&
            suffixes == [".txt"], "valid multiPick decodes and validates")
    } else {
        expect(false, "valid multiPick did not decode")
    }
    for invalid in [
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":0,"maxBytes":4,"maxTotalBytes":8}}"#,
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":33,"maxBytes":4,"maxTotalBytes":8}}"#,
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":2,"maxBytes":0,"maxTotalBytes":8}}"#,
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":2,"maxBytes":4,"maxTotalBytes":0}}"#,
    ] {
        if case .multiPick(let bad) = try fileDefinition(invalid) {
            checkFileError(.failed) { _ = try bad.suffixes() }
        } else {
            expect(false, "invalid bounds multiPick should decode before suffix check")
        }
    }
    if case .invalid = try fileDefinition(#"{"id":"bad","multiPick":{"title":"Choose","maxFiles":2,"maxBytes":4,"maxTotalBytes":8},"streamPick":{"title":"One","maxBytes":4}}"#) {} else {
        expect(false, "ambiguous multiPick + streamPick must be rejected")
    }

    let workDir = dir.appendingPathComponent("multi-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: workDir, withIntermediateDirectories: false)
    let second = workDir.appendingPathComponent("second.txt")
    let first = workDir.appendingPathComponent("first.txt")
    let fourA = workDir.appendingPathComponent("fourA.txt")
    let fourB = workDir.appendingPathComponent("fourB.txt")
    let empty = workDir.appendingPathComponent("empty.txt")
    let oversized = workDir.appendingPathComponent("oversized.txt")
    let wrongExt = workDir.appendingPathComponent("other.bin")
    let missing = workDir.appendingPathComponent("missing.txt")
    let subDir = workDir.appendingPathComponent("folder.txt")
    let symlink = workDir.appendingPathComponent("link.txt")
    let fifo = workDir.appendingPathComponent("pipe.txt")
    try Data("abc".utf8).write(to: second)
    try Data("wxyz".utf8).write(to: first)
    try Data("1234".utf8).write(to: fourA)
    try Data("5678".utf8).write(to: fourB)
    try Data().write(to: empty)
    try Data("12345".utf8).write(to: oversized)
    try Data("12".utf8).write(to: wrongExt)
    try FileManager.default.createDirectory(at: subDir, withIntermediateDirectories: false)
    try FileManager.default.createSymbolicLink(at: symlink, withDestinationURL: first)
    expect(mkfifo(fifo.path, 0o600) == 0, "create multi-import FIFO fixture")

    let log = FileWireLog()
    let stateLock = NSLock()
    var activeSnapshots: [String: [(name: String, data: Data)]] = [:]
    var currentFile: [String: (name: String, data: Data)] = [:]
    var completedBatches: [String: [(name: String, data: Data)]] = [:]
    var cancelledIDs: Set<String> = []
    var blockOnWriteID: String?
    var blockOnSettleID: String?
    let writeBlocked = DispatchSemaphore(value: 0)
    let releaseSettle = DispatchSemaphore(value: 0)
    let chunkSize = 32 << 10

    let streams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread && directory == workDir.path, "multi-import starts on a worker with app directory")
            expect(mediaType == "text/plain", "multi-import sends validated media type")
            stateLock.withLock {
                currentFile[id] = (name: name, data: Data())
            }
            log.record(["kind": "beginImport", "id": id, "name": name])
        },
        writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "multi-import chunks are bounded off main thread")
            let shouldBlock: Bool = stateLock.withLock {
                var entry = currentFile[id]!
                entry.data.append(data)
                currentFile[id] = entry
                return blockOnWriteID == id && (activeSnapshots[id]?.count ?? 0) == 1
            }
            if shouldBlock {
                log.record(["kind": "blocked", "id": id])
                expect(writeBlocked.wait(timeout: .now() + 5) == .success, "cancel unblocks multi-import worker")
            }
        },
        finishImport: { id in
            stateLock.withLock {
                let entry = currentFile.removeValue(forKey: id)!
                activeSnapshots[id, default: []].append(entry)
            }
            log.record(["kind": "finishImport", "id": id])
        },
        finishMultiImport: { id in
            stateLock.withLock {
                let batch = activeSnapshots[id] ?? []
                completedBatches[id] = batch
            }
            log.record(["kind": "finishMultiImport", "id": id])
        },
        readExport: { _ in Data() },
        check: { id in
            let stopped = stateLock.withLock { cancelledIDs.contains(id) }
            if stopped { throw CocoaError(.userCancelled) }
        },
        cancel: { id in
            let shouldSignal = stateLock.withLock {
                _ = cancelledIDs.insert(id)
                return blockOnWriteID == id
            }
            log.record(["kind": "cancel", "id": id])
            if shouldSignal { writeBlocked.signal() }
        },
        release: { id in
            stateLock.withLock {
                _ = cancelledIDs.insert(id)
                currentFile.removeValue(forKey: id)
                activeSnapshots.removeValue(forKey: id)
            }
            log.record(["kind": "release", "id": id])
        }
    )

    let root = #"{"route":"/","title":"Multi Root","actions":[{"id":"sheet","label":"Open Sheet","primary":true}]}"#
    let sheet = #"{"route":"/edit","title":"Multi Owner","actions":[{"id":"import","label":"Import Files","primary":true}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":"baseline"}]}}"#
    let draft = #"{"baseline":{"body":"baseline"},"values":{"body":"unsaved draft"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let multiPick = #"{"id":"multi-definition","multiPick":{"title":"Choose Files","extensions":[".txt"],"maxFiles":2,"maxBytes":4,"maxTotalBytes":7}}"#
    var sheetCounter = 0

    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        func reply(_ fields: String) -> String { #"{"version":1,"# + fields + "}" }
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let operations = hello?["operations"] as? [String: [String]]
            expect(operations?["files/v1"] == ["stream", "drop", "bookmarks", "multi-import", "folder-import"], "hello advertises multi-import and folder-import alongside stream, drop, and bookmarks")
            return reply(#""connection":"multi-fixture""#)
        case "open":
            if input["route"] as? String == "/edit" {
                sheetCounter += 1
                return reply(#""instance":"sheet-\#(sheetCounter)","screen":"# + sheet + #","editor":"# + draft)
            }
            return reply(#""instance":"root","screen":"# + root)
        case "render-media":
            return reply(#""screen":"# + sheet)
        case "complete":
            let request = input["requestId"] as? String
            let actions = log.matching("action")
            if let action = actions.first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/edit"}}"#) }
                let number = actions.filter { $0["action"] as? String == "import" }.count
                return reply(#""fileId":"opaque-multi-\#(number)","response":{"version":1,"files":"# + multiPick + "}")
            }
            let result = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = result["fileId"] as! String
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id) settled"}"#)
        case "file-result":
            let id = input["fileId"] as? String ?? ""
            expect(!raw.contains(".txt") && !raw.contains(workDir.path), "file-result leaks no paths or filenames")
            let shouldBlockSettle = stateLock.withLock { blockOnSettleID == id }
            if shouldBlockSettle {
                log.record(["kind": "settling", "id": id])
                expect(releaseSettle.wait(timeout: .now() + 5) == .success, "fixture unblocked settling file-result")
                return reply(#""error":{"code":"expired","message":"The window closed before the file import finished."}"#)
            }
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    }, fileStreams: streams)

    var answer: MacFilePanel.MultiSelection?
    var chooser: NSSavePanel?
    var owner: NSWindow?
    let panel = MacFilePanel(presentMultiple: { panel, window, callback in
        chooser = panel
        owner = window
        answer = callback
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel)
    renderer.start(directory: workDir.path, title: "Multi Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        writeBlocked.signal()
        releaseSettle.signal()
        if let attached = host.attachedSheet { host.endSheet(attached) }
        host.orderOut(nil)
        renderer.stop()
    }

    func findTextView(in view: NSView) -> NSTextView? {
        if let text = view as? NSTextView, text.isEditable { return text }
        return view.subviews.lazy.compactMap { findTextView(in: $0) }.first
    }
    func contains(_ view: NSView, _ text: String) -> Bool {
        if let label = view as? NSTextField, label.stringValue == text { return true }
        return view.subviews.contains { contains($0, text) }
    }
    func cancelButton(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { cancelButton(in: $0) }.first
    }
    func openSheet() -> (NSWindow, NSTextView) {
        let item = host.toolbar!.items.first { $0.label == "Open Sheet" }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "open Multi Owner sheet")
        awaitUI("Multi Owner sheet opened") { host.attachedSheet?.title == "Multi Owner" }
        let sheetWindow = host.attachedSheet!
        let body = findTextView(in: sheetWindow.contentView!)!
        expect(body.string == "unsaved draft", "sheet restored unsaved draft")
        expect(sheetWindow.makeFirstResponder(body), "focus multiline body editor")
        body.setSelectedRange(NSRange(location: 2, length: 5))
        return (sheetWindow, body)
    }
    var importSeq = 0
    var expectedMediaRefreshes = 0
    func triggerImport(on sheetWindow: NSWindow) -> String {
        importSeq += 1
        answer = nil
        chooser = nil
        owner = nil
        (sheetWindow.contentViewController as! MacSheetController).onAction?("import")
        awaitUI("multi-file Open panel admitted (\(importSeq))") { answer != nil }
        let picker = chooser as! NSOpenPanel
        expect(owner === sheetWindow && picker.title == "Choose Files" &&
            picker.canChooseFiles && !picker.canChooseDirectories &&
            picker.allowsMultipleSelection && !picker.resolvesAliases &&
            picker.allowedContentTypes.count == 1, "Open panel configured for multi-file .txt selection on owning sheet")
        // Model a dismissed modal panel returning focus to the window itself.
        sheetWindow.makeFirstResponder(sheetWindow)
        return "opaque-multi-\(importSeq)"
    }
    func awaitSettled(on sheetWindow: NSWindow, id: String, reloads: Bool = false, _ message: String) {
        if reloads { expectedMediaRefreshes += 1 }
        let targetMedia = expectedMediaRefreshes
        awaitUI(message) {
            contains(sheetWindow.contentView!, id + " settled") &&
                sheetWindow.attachedSheet == nil &&
                log.matching("render-media").count >= targetMedia
        }
    }
    func assertDraftAndFocus(on sheetWindow: NSWindow, body: NSTextView, _ context: String) {
        expect(host.attachedSheet === sheetWindow, "sheet stayed open: " + context)
        expect(body.string == "unsaved draft", "unsaved draft text kept: " + context)
        expect(sheetWindow.firstResponder === body, "focus restored to body editor: " + context)
        expect(body.selectedRange() == NSRange(location: 2, length: 5), "selection range kept: " + context)
    }
    func assertResult(_ id: String, status: String) {
        let results = log.matching("file-result").filter { $0["fileId"] as? String == id }
        expect(results.count == 1 && results[0]["fileResult"] as? [String: String] == ["status": status],
            "exact status \(status) for \(id)")
        expect(results[0]["values"] as? [String: String] == ["body": "unsaved draft"], "draft values submitted for " + id)
    }

    awaitUI("root toolbar ready") { host.toolbar?.items.contains { $0.label == "Open Sheet" } == true }
    let (sheetWindow, body) = openSheet()

    // 1. Dismissed Open starts no copy and preserves draft & focus.
    let cancelOpenID = triggerImport(on: sheetWindow)
    answer?(.cancel, [])
    awaitSettled(on: sheetWindow, id: cancelOpenID, "dismissed Open settled")
    assertResult(cancelOpenID, status: "cancelled")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == cancelOpenID }, "dismissed Open starts no copy")
    expect(log.matching("release").contains { $0["id"] as? String == cancelOpenID }, "dismissed Open releases transfer")
    assertDraftAndFocus(on: sheetWindow, body: body, "dismissed Open")

    // 2. Over-count selection rejected whole without starting a copy.
    let overCountID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, first, empty])
    awaitSettled(on: sheetWindow, id: overCountID, "over-count selection settled")
    assertResult(overCountID, status: "failed")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == overCountID }, "over-count selection starts no copy")
    expect(log.matching("release").contains { $0["id"] as? String == overCountID }, "over-count selection releases transfer")
    assertDraftAndFocus(on: sheetWindow, body: body, "over-count")

    // 3. Empty selection rejected whole without starting a copy.
    let emptySelID = triggerImport(on: sheetWindow)
    answer?(.OK, [])
    awaitSettled(on: sheetWindow, id: emptySelID, "empty selection settled")
    assertResult(emptySelID, status: "failed")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == emptySelID }, "empty selection starts no copy")
    assertDraftAndFocus(on: sheetWindow, body: body, "empty selection")

    // 4. Failed later file cleans up earlier snapshot and preserves draft & focus.
    let missingID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, missing])
    awaitSettled(on: sheetWindow, id: missingID, "missing later file settled")
    assertResult(missingID, status: "failed")
    expect(log.matching("finishImport").contains { $0["id"] as? String == missingID }, "first file copied before missing second")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == missingID }, "missing second file never finishes multi-import")
    expect(log.matching("release").contains { $0["id"] as? String == missingID }, "missing second file releases earlier snapshot")
    expect(stateLock.withLock { activeSnapshots[missingID] == nil }, "earlier snapshot cleaned up")
    assertDraftAndFocus(on: sheetWindow, body: body, "missing later file")

    // 5. Oversized per-file rejected whole.
    let perFileID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, oversized])
    awaitSettled(on: sheetWindow, id: perFileID, "oversized per-file settled")
    assertResult(perFileID, status: "failed")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == perFileID }, "oversized per-file never finishes")
    expect(log.matching("release").contains { $0["id"] as? String == perFileID }, "oversized per-file releases")

    // 6. Oversized combined total rejected whole.
    let totalID = triggerImport(on: sheetWindow)
    answer?(.OK, [fourA, fourB])
    awaitSettled(on: sheetWindow, id: totalID, "oversized combined total settled")
    assertResult(totalID, status: "failed")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == totalID }, "combined overflow never finishes")
    expect(log.matching("release").contains { $0["id"] as? String == totalID }, "combined overflow releases")

    // 7. Non-regular files (directory, symlink, FIFO) and disallowed extension rejected whole.
    for (label, badURL) in [("directory", subDir), ("symlink", symlink), ("fifo", fifo), ("wrong extension", wrongExt)] {
        let badID = triggerImport(on: sheetWindow)
        answer?(.OK, [second, badURL])
        awaitSettled(on: sheetWindow, id: badID, "\(label) settled")
        assertResult(badID, status: "unsupported")
        expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == badID }, label + " never finishes")
        expect(log.matching("release").contains { $0["id"] as? String == badID }, label + " releases earlier snapshots")
    }

    // 8. Ordered multi-file import succeeds and preserves picker order, exact bytes, draft and focus.
    let okID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, first])
    awaitSettled(on: sheetWindow, id: okID, reloads: true, "ordered multi-import settled")
    assertResult(okID, status: "completed")
    expect(log.matching("finishMultiImport").contains { $0["id"] as? String == okID }, "completed multi-import calls finishMultiImport")
    let batch = stateLock.withLock { completedBatches[okID] }
    expect(batch?.map(\.name) == ["second.txt", "first.txt"] &&
        batch?.map(\.data) == [Data("abc".utf8), Data("wxyz".utf8)], "snapshots preserve exact picker order and bytes")
    assertDraftAndFocus(on: sheetWindow, body: body, "completed multi-import")

    // 8b. Empty file alongside full-size file fits within exact combined budget.
    let emptyFitID = triggerImport(on: sheetWindow)
    answer?(.OK, [fourA, empty])
    awaitSettled(on: sheetWindow, id: emptyFitID, reloads: true, "empty file batch settled")
    assertResult(emptyFitID, status: "completed")
    let emptyBatch = stateLock.withLock { completedBatches[emptyFitID] }
    expect(emptyBatch?.map(\.name) == ["fourA.txt", "empty.txt"] &&
        emptyBatch?.map(\.data) == [Data("1234".utf8), Data()], "empty file in batch copies cleanly")
    assertDraftAndFocus(on: sheetWindow, body: body, "empty file batch")

    // 9. Copy cancellation during file 2 stops worker, discards file 1, and preserves draft & focus.
    let cancelCopyID = triggerImport(on: sheetWindow)
    stateLock.withLock { blockOnWriteID = cancelCopyID }
    answer?(.OK, [second, first])
    awaitUI("copy sheet shown while file 2 waits") {
        sheetWindow.attachedSheet?.title == "Importing Files…" &&
            log.matching("blocked").contains { $0["id"] as? String == cancelCopyID }
    }
    cancelButton(in: sheetWindow.attachedSheet!.contentView!)!.performClick(nil)
    awaitSettled(on: sheetWindow, id: cancelCopyID, "cancelled copy settled")
    stateLock.withLock { blockOnWriteID = nil }
    assertResult(cancelCopyID, status: "cancelled")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == cancelCopyID }, "cancelled copy never calls finishMultiImport")
    expect(log.matching("cancel").contains { $0["id"] as? String == cancelCopyID } &&
        log.matching("release").contains { $0["id"] as? String == cancelCopyID }, "cancelled copy cancels and releases")
    assertDraftAndFocus(on: sheetWindow, body: body, "cancelled copy")

    func closed(_ instance: String) -> Bool {
        log.matching("close").contains { $0["instance"] as? String == instance }
    }

    host.endSheet(sheetWindow)
    awaitUI("first sheet closed") { host.attachedSheet == nil && closed("sheet-1") }

    // 10. Owner sheet closed DURING Open.
    let (lostOpenSheet, _) = openSheet()
    let lostOpenID = triggerImport(on: lostOpenSheet)
    host.endSheet(lostOpenSheet)
    awaitUI("owner loss during Open releases immediately") {
        log.matching("release").contains { $0["id"] as? String == lostOpenID } &&
            log.matching("file-result").contains { $0["fileId"] as? String == lostOpenID } &&
            closed("sheet-2")
    }
    expect(!log.matching("beginImport").contains { $0["id"] as? String == lostOpenID }, "owner loss during Open starts no copy")
    assertResult(lostOpenID, status: "cancelled")
    awaitUI("lostOpenSheet retired") { host.attachedSheet == nil }

    // 11. Owner sheet closed DURING copy (blocked on file 2).
    let (lostCopySheet, _) = openSheet()
    let lostCopyID = triggerImport(on: lostCopySheet)
    stateLock.withLock { blockOnWriteID = lostCopyID }
    answer?(.OK, [second, first])
    awaitUI("copy sheet active on lostCopySheet") {
        lostCopySheet.attachedSheet != nil &&
            log.matching("blocked").contains { $0["id"] as? String == lostCopyID }
    }
    host.endSheet(lostCopySheet)
    awaitUI("owner loss during copy cancels and releases") {
        log.matching("release").contains { $0["id"] as? String == lostCopyID } &&
            log.matching("file-result").contains { $0["fileId"] as? String == lostCopyID } &&
            closed("sheet-3")
    }
    stateLock.withLock { blockOnWriteID = nil }
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == lostCopyID }, "owner loss during copy never finishes")
    assertResult(lostCopyID, status: "cancelled")
    awaitUI("lostCopySheet retired") { host.attachedSheet == nil }

    // 12. Owner sheet closed AFTER copy finishes, BEFORE settlement.
    let (lostSettleSheet, _) = openSheet()
    let lostSettleID = triggerImport(on: lostSettleSheet)
    stateLock.withLock { blockOnSettleID = lostSettleID }
    answer?(.OK, [second, first])
    awaitUI("completed multi-import reached file-result and is awaiting settlement") {
        log.matching("finishMultiImport").contains { $0["id"] as? String == lostSettleID } &&
            log.matching("settling").contains { $0["id"] as? String == lostSettleID }
    }
    expect(!log.matching("release").contains { $0["id"] as? String == lostSettleID },
        "transfer stays active until settlement or owner loss")
    host.endSheet(lostSettleSheet)
    awaitUI("owner loss after copy immediately revokes transfer before file-result returns") {
        log.matching("release").contains { $0["id"] as? String == lostSettleID }
    }
    releaseSettle.signal()
    awaitUI("lostSettleSheet retired after expired settlement") {
        host.attachedSheet == nil && closed("sheet-4")
    }
    stateLock.withLock { blockOnSettleID = nil }
}
`
