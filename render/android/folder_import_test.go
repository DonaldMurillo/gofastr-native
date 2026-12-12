package android_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/android"
	"github.com/DonaldMurillo/gofastr-native/render/android/streambind"
)

func TestFolderImportProtocol(t *testing.T) {
	activity, err := android.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	folder, err := android.Sources.ReadFile("FolderImport.java")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(activity), "if (services.supportsFolderImport()) fileOps.add(FolderImport.OPERATION);") ||
		!strings.Contains(string(folder), `OPERATION = "`+nativeui.FileFolderImportOperation+`"`) {
		t.Fatal("missing Android folder-import declaration")
	}

	for _, scenario := range []string{"completed", "cancelled", "unsafe", "over-budget"} {
		t.Run(scenario, func(t *testing.T) {
			pick := &files.FolderPick{Title: "Choose", Extensions: []string{".txt"}, Recursive: true,
				MaxFiles: 2, MaxBytes: 3, MaxTotalBytes: 5}
			var handles []*files.Handle
			calls := 0
			app, err := nativeui.New("/files", nativeui.Route{
				Path: "/files",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Files", Text: "Import", Actions: []nativeui.Action{{ID: "pick", Label: "Choose"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", FolderPick: pick}}, nil
				}},
				Files: map[string]nativeui.FileRespond{"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
					calls++
					handles = result.Handles
					return nativeui.Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			send := func(cmd nativeui.Command) nativeui.Reply {
				t.Helper()
				cmd.Version = nativeui.ProtocolVersion
				data, err := json.Marshal(cmd)
				if err != nil {
					t.Fatal(err)
				}
				raw, err := runtime.CommandJSON(t.Context(), string(data))
				if err != nil {
					t.Fatal(err)
				}
				var reply nativeui.Reply
				if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Error != nil {
					t.Fatalf("%s: %v, reply %s", cmd.Kind, err, raw)
				}
				return reply
			}
			hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable,
					nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityFiles: nativeui.SupportAvailable},
				Operations: map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileFolderImportOperation}},
			}})
			open := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/files"})
			action := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: open.Instance, RequestID: "ask", Action: "pick"}
			send(action)
			action.Kind = "complete"
			reply := send(action)
			id := reply.FileID
			defer streambind.Release(id)
			if id == "" || reply.Response == nil || reply.Response.Files == nil || !reflect.DeepEqual(reply.Response.Files.FolderPick, pick) {
				t.Fatalf("folder request lost on wire: %+v", reply)
			}

			dir := t.TempDir()
			begin := func(name string) error { return streambind.BeginImport(id, dir, name, "text/plain") }
			write := func(data string) error { return streambind.WriteImport(id, []byte(data), len(data)) }
			if begin("a.txt") != nil || write("one") != nil || streambind.FinishImport(id) != nil {
				t.Fatal("first snapshot failed")
			}
			status := nativeui.EffectFailed
			if scenario == "unsafe" {
				if begin("sub/../b.txt") == nil {
					t.Fatal("unsafe relative name accepted")
				}
			} else {
				if err := begin("sub/b.txt"); err != nil {
					t.Fatal(err)
				}
				if scenario == "over-budget" {
					if write("two") == nil {
						t.Fatal("combined limit exceeded")
					}
				} else if err := write("ok"); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "completed":
				if streambind.FinishImport(id) != nil || streambind.FinishMultiImport(id) != nil {
					t.Fatal("folder finalization failed")
				}
				status = nativeui.EffectCompleted
			case "cancelled":
				status = nativeui.EffectCancelled
			}
			if status != nativeui.EffectCompleted {
				streambind.Cancel(id)
				streambind.Release(id)
			}
			send(nativeui.Command{Kind: "file-result", Connection: hello.Connection, Instance: open.Instance,
				RequestID: "receipt", FileID: id, FileResult: &nativeui.FileResult{Status: status}})
			if status == nativeui.EffectCompleted {
				if calls != 1 || len(handles) != 2 || handles[0].Info().Name != "a.txt" || handles[1].Info().Name != "sub/b.txt" {
					t.Fatalf("wrong folder handles: %v", handles)
				}
				reader, err := handles[1].Open()
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(reader)
				reader.Close()
				for _, h := range handles {
					h.Close()
				}
				if err != nil || string(data) != "ok" {
					t.Fatalf("snapshot = %q, %v", data, err)
				}
			} else if calls != 0 || streambind.FinishMultiImport(id) == nil {
				t.Fatal("discarded folder remained accessible")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Fatalf("scratch files after settlement: %v, %v", entries, err)
			}
		})
	}
}
