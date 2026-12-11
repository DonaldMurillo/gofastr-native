package gallery

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestDocumentScanDemoFollowsNegotiatedSupport(t *testing.T) {
	const path = "/device/document-scan"
	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := app.Render(t.Context(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy.Actions) != 0 || !strings.Contains(legacy.Text, "native Android") {
		t.Fatalf("legacy render unexpectedly exposed scan action: %+v", legacy)
	}

	streamOnly := connectOperations(t, app, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityFiles: {nativeui.FileStreamOperation},
	})
	opened := streamOnly.send(nativeui.Command{Kind: "open", Route: path})
	if opened.Error != nil || len(opened.Screen.Actions) != 0 {
		t.Fatalf("stream-only renderer exposed scan action: %+v", opened)
	}

	calls := &recorder{}
	counted, err := newApp(calls.record)
	if err != nil {
		t.Fatal(err)
	}
	scanner := connectOperations(t, counted, "android", everything(), map[nativeui.Capability][]string{
		nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDocumentScanOperation},
	})
	opened = scanner.send(nativeui.Command{Kind: "open", Route: path})
	if opened.Error != nil || len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "scan" {
		t.Fatalf("scanner renderer did not expose scan action: %+v", opened)
	}

	const multiPagePDF = "%PDF-1.4\n% page 1\n% page 2\n%%EOF\n"
	dir := t.TempDir()
	command := nativeui.Command{Kind: "action", Instance: opened.Instance, Revision: 1, RequestID: "scan-1", Action: "scan"}
	if reply := scanner.send(command); reply.Error != nil || reply.FileID != "" {
		t.Fatalf("scan action failed or bypassed admission: %+v", reply)
	}
	command.Kind = "complete"
	task := scanner.send(command)
	if task.Error != nil || task.FileID == "" || task.Response == nil || task.Response.Files == nil || task.Response.Files.DocumentScan == nil {
		t.Fatalf("expected admitted document scan: %+v", task)
	}
	if got := task.Response.Files.DocumentScan; got.MaxPages != 4 || got.MaxBytes != files.MaxScanBytes {
		t.Fatalf("unexpected scan limits: %+v", got)
	}
	if err := filebridge.BeginImport(task.FileID, dir, "scan.pdf", "application/pdf"); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.WriteImport(task.FileID, []byte(multiPagePDF)); err != nil {
		t.Fatal(err)
	}
	if err := filebridge.FinishImport(task.FileID); err != nil {
		t.Fatal(err)
	}
	settled := scanner.send(nativeui.Command{
		Kind: "file-result", Instance: opened.Instance, Revision: 1, RequestID: "scan-done", FileID: task.FileID,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted},
	})
	want := fmt.Sprintf("Scanned PDF received, %d bytes.", len(multiPagePDF))
	if settled.Error != nil || settled.Response == nil || settled.Response.Announcement != want || settled.Response.Saved != nil {
		t.Fatalf("scan completion = %+v, want %q", settled, want)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 || !errors.Is(filebridge.Check(task.FileID), filebridge.ErrUnavailable) {
		t.Fatalf("scanned transfer survived completion: %v, %v", entries, err)
	}
	if !slices.Contains(calls.actions(), path+" scan-result") {
		t.Fatalf("scan continuation not recorded: %v", calls.actions())
	}

	for _, tc := range []struct {
		name         string
		status       nativeui.EffectStatus
		announcement string
	}{
		{"cancelled", nativeui.EffectCancelled, "Scan cancelled"},
		{"unsupported", nativeui.EffectUnsupported, "No camera app is available for scanning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			localCalls := &recorder{}
			localApp, _ := newApp(localCalls.record)
			s := connectOperations(t, localApp, "android", everything(), map[nativeui.Capability][]string{
				nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDocumentScanOperation},
			})
			screen := s.send(nativeui.Command{Kind: "open", Route: path})
			cmd := nativeui.Command{Kind: "action", Instance: screen.Instance, Revision: 1, RequestID: "req", Action: "scan"}
			s.send(cmd)
			cmd.Kind = "complete"
			issued := s.send(cmd)
			reply := s.send(nativeui.Command{
				Kind: "file-result", Instance: screen.Instance, Revision: 1, RequestID: "res", FileID: issued.FileID,
				FileResult: &nativeui.FileResult{Status: tc.status},
			})
			if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != tc.announcement {
				t.Fatalf("%s reply = %+v, want %q", tc.name, reply, tc.announcement)
			}
			if slices.Contains(localCalls.actions(), path+" scan-result") {
				t.Fatalf("continuation ran for %s", tc.name)
			}
		})
	}
}
