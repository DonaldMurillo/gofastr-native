package nativeui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
)

func TestStreamShareNegotiationAndRendererStripping(t *testing.T) {
	// Invalid sharing operation is rejected during protocol negotiation.
	if _, err := Negotiate(Hello{
		Minimum: 1, Maximum: 1, Renderer: "win32",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable,
		},
		Operations: map[Capability][]string{CapabilitySharing: {sharing.ShareText, "bogus"}},
	}); err == nil {
		t.Fatal("accepted unknown sharing operation")
	}

	// Legacy renderers that advertise only text/files or omit operations still negotiate cleanly.
	for _, ops := range []map[Capability][]string{
		nil,
		{CapabilitySharing: {sharing.ShareText}},
		{CapabilitySharing: {sharing.ShareText, sharing.ShareFiles}},
	} {
		contract, err := Negotiate(Hello{
			Minimum: 1, Maximum: 1, Renderer: "appkit",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable,
			},
			Operations: ops,
		})
		if err != nil {
			t.Fatalf("legacy sharing hello failed for %v: %v", ops, err)
		}
		if contract.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles) != SupportUnavailable {
			t.Fatalf("legacy renderer unexpectedly got stream-files: %+v", contract.Operations)
		}
	}

	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Home", Text: "Ready"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	for _, renderer := range []string{"win32", "gpu", "appkit", "uikit", "android", "gtk", "webview", "tui"} {
		reply := serviceCommand(t, ctx, rt, Command{
			Kind: "hello",
			Hello: &Hello{
				Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable,
				},
				Operations: map[Capability][]string{
					CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
				},
			},
		})
		if reply.Error != nil || reply.Contract == nil {
			t.Fatalf("hello for %s failed: %+v", renderer, reply)
		}
		wantSupport := SupportUnavailable
		if renderer == "android" || renderer == "win32" || renderer == "gpu" {
			wantSupport = SupportAvailable
		}
		if got := reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles); got != wantSupport {
			t.Fatalf("%s stream-files support = %s, want %s", renderer, got, wantSupport)
		}
		if reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareText) != SupportAvailable ||
			reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareFiles) != SupportAvailable {
			t.Fatalf("%s lost text/files operations: %v", renderer, reply.Contract.Operations[CapabilitySharing])
		}
	}
}

func importStreamHandleOnSession(t *testing.T, rt *Runtime, conn, inst, reqPrefix, name, mediaType string, data []byte) {
	t.Helper()
	ctx := t.Context()
	if reply := serviceCommand(t, ctx, rt, Command{
		Kind: "action", Connection: conn, Instance: inst, RequestID: reqPrefix + "-act", Action: "pick",
	}); reply.Error != nil {
		t.Fatalf("pick action: %+v", reply.Error)
	}
	issued := serviceCommand(t, ctx, rt, Command{
		Kind: "complete", Connection: conn, Instance: inst, RequestID: reqPrefix + "-act",
	})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("pick complete: %+v", issued)
	}
	t.Cleanup(func() { filebridge.Release(issued.FileID) })
	if err := filebridge.BeginImport(issued.FileID, t.TempDir(), name, mediaType); err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(data); offset += filebridge.ChunkSize {
		end := min(offset+filebridge.ChunkSize, len(data))
		if err := filebridge.WriteImport(issued.FileID, data[offset:end]); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	res := serviceCommand(t, ctx, rt, Command{
		Kind: "file-result", Connection: conn, Instance: inst, RequestID: reqPrefix + "-res",
		FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted},
	})
	if res.Error != nil {
		t.Fatalf("pick file-result: %+v", res.Error)
	}
	if settled := serviceCommand(t, ctx, rt, Command{
		Kind: "complete", Connection: conn, Instance: inst, RequestID: reqPrefix + "-res",
	}); settled.Error != nil {
		t.Fatalf("pick settle: %+v", settled.Error)
	}
}

func TestStreamShareAdmissionOwnershipAndSettlement(t *testing.T) {
	const largeSize = files.MaxBytes + 256*1024 // 1.25 MiB
	largePayload := bytes.Repeat([]byte{0x42, 0x7f, 0x00, 0x99}, largeSize/4)

	for _, renderer := range []string{"android", "win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			ctx := t.Context()
			var imported *files.Handle
			var shareTargets []sharing.StreamFile
			var outcomes []ServiceResult
			var chainNext bool
			var commitFlag bool

			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{
						Title: "Share",
						Actions: []Action{
							{ID: "pick", Label: "Pick"},
							{ID: "share", Label: "Share"},
						},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Draft", Value: "initial"}}},
					}, nil
				},
				Actions: map[string]Handle{
					"pick": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{
							ID:         "pick",
							StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20},
						}}, nil
					},
					"share": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{
							ID:     "share",
							Commit: commitFlag,
							Share: &sharing.Request{
								Title:       "Large export",
								Text:        "See attached",
								StreamFiles: shareTargets,
							},
						}}, nil
					},
				},
				Files: map[string]FileRespond{
					"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
						imported = result.Handle
						return Result{Announcement: "Imported"}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"share": func(_ context.Context, req Request, outcome ServiceResult) (Result, error) {
						outcomes = append(outcomes, outcome)
						if req.Service == nil || req.Service.Share == nil || len(req.Service.Share.StreamFiles) == 0 {
							t.Errorf("continuation missing wire stream metadata: %+v", req.Service)
						}
						if req.Service.Share.StreamFiles[0].Handle != nil {
							t.Errorf("continuation must not retain live handle pointer")
						}
						if chainNext {
							return Result{Service: &ServiceRequest{
								ID:    "share",
								Share: &sharing.Request{StreamFiles: shareTargets},
							}}, nil
						}
						return Result{Announcement: "Share settled"}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}

			connect := func(ops []string) (string, string) {
				hello := serviceCommand(t, ctx, rt, Command{
					Kind: "hello",
					Hello: &Hello{
						Minimum: 1, Maximum: 1, Renderer: renderer,
						Capabilities: map[Capability]Support{
							CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
							CapabilityFiles: SupportAvailable, CapabilitySharing: SupportAvailable,
						},
						Operations: map[Capability][]string{
							CapabilityFiles:   {FileStreamOperation},
							CapabilitySharing: ops,
						},
					},
				})
				if hello.Error != nil {
					t.Fatalf("hello: %+v", hello.Error)
				}
				opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
				if opened.Error != nil {
					t.Fatalf("open: %+v", opened.Error)
				}
				return hello.Connection, opened.Instance
			}

			conn1, inst1 := connect([]string{sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles})
			importStreamHandleOnSession(t, rt, conn1, inst1, "s1", "archive.bin", "application/octet-stream", largePayload)
			if imported == nil {
				t.Fatal("missing imported handle")
			}
			h1 := imported
			t.Cleanup(func() { h1.Close() })

			// 1. Unknown handle created directly outside Runtime is refused before admission.
			externalTransfer := filebridge.ClaimImport("ext-direct", 64, func(string, string) error { return nil })
			t.Cleanup(func() { filebridge.Release("ext-direct") })
			if err := filebridge.BeginImport("ext-direct", t.TempDir(), "ext.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			_ = filebridge.WriteImport("ext-direct", []byte("outside"))
			_ = filebridge.FinishImport("ext-direct")
			extHandle := externalTransfer.TakeImport()
			filebridge.Release("ext-direct")
			t.Cleanup(func() { extHandle.Close() })

			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(extHandle)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "ext", Action: "share", Revision: 1, Values: map[string]string{"body": "draft"}})
			if reply := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn1, Instance: inst1, RequestID: "ext", Revision: 1, Values: map[string]string{"body": "draft"}}); reply.Error == nil || reply.Error.Code != "validation" || reply.ServiceID != "" {
				t.Fatalf("external handle was not refused: %+v", reply)
			}

			// 2. Handle owned by another session/connection is refused before admission.
			conn2, inst2 := connect([]string{sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles})
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(h1)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn2, Instance: inst2, RequestID: "foreign", Action: "share", Revision: 1, Values: map[string]string{"body": "draft"}})
			if reply := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn2, Instance: inst2, RequestID: "foreign", Revision: 1, Values: map[string]string{"body": "draft"}}); reply.Error == nil || reply.Error.Code != "validation" || reply.ServiceID != "" {
				t.Fatalf("foreign session handle was not refused: %+v", reply)
			}

			// 3. Renderer without ShareStreamFiles advertised refuses with unsupported.
			connLegacy, instLegacy := connect([]string{sharing.ShareText, sharing.ShareFiles})
			importStreamHandleOnSession(t, rt, connLegacy, instLegacy, "leg", "leg.bin", "application/octet-stream", []byte("abc"))
			hLegacy := imported
			t.Cleanup(func() { hLegacy.Close() })
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(hLegacy)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: connLegacy, Instance: instLegacy, RequestID: "leg-share", Action: "share", Revision: 1, Values: map[string]string{"body": "draft"}})
			if reply := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: connLegacy, Instance: instLegacy, RequestID: "leg-share", Revision: 1, Values: map[string]string{"body": "draft"}}); reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("renderer without stream-files was not refused: %+v", reply)
			}

			// 4. Commit: true is rejected at action dispatch.
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(h1)}
			commitFlag = true
			if reply := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "commit", Action: "share", Revision: 1, Values: map[string]string{"body": "draft"}}); reply.Error == nil {
				t.Fatalf("committing streamed share was accepted: %+v", reply)
			}
			commitFlag = false

			// 5. Valid > 1 MiB snapshot handle: withheld on action, admitted on complete, streamed once, settled once.
			actCmd := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "ok-share", Action: "share", Revision: 2, Values: map[string]string{"body": "live draft"}}
			for range 2 {
				actReply := serviceCommand(t, ctx, rt, actCmd)
				if actReply.Error != nil || actReply.ServiceID != "" || actReply.Response == nil || actReply.Response.Service != nil {
					t.Fatalf("action exposed unadmitted streamed share: %+v", actReply)
				}
			}
			actCmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, actCmd)
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil ||
				admitted.Response.Service == nil || admitted.Response.Service.Share == nil ||
				len(admitted.Response.Service.Share.StreamFiles) != 1 {
				t.Fatalf("valid streamed share not admitted: %+v", admitted)
			}
			wireJSON, err := json.Marshal(admitted)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(wireJSON), "gofastr") || admitted.Response.Service.Share.StreamFiles[0].Handle != nil {
				t.Fatalf("wire reply leaked handle or path: %s", wireJSON)
			}

			// Take from sharebridge once and verify > 1 MiB payload fidelity.
			opCtx, claimed, ok := sharebridge.Take(admitted.ServiceID)
			if !ok || opCtx == nil || len(claimed.StreamFiles) != 1 {
				t.Fatalf("sharebridge.Take failed for %s", admitted.ServiceID)
			}
			if _, _, again := sharebridge.Take(admitted.ServiceID); again {
				t.Fatal("sharebridge.Take succeeded twice")
			}
			reader, err := claimed.StreamFiles[0].Handle.Open()
			if err != nil {
				t.Fatal(err)
			}
			gotBytes, err := io.ReadAll(reader)
			reader.Close()
			if err != nil || !bytes.Equal(gotBytes, largePayload) {
				t.Fatalf("streamed bytes mismatch: len=%d err=%v", len(gotBytes), err)
			}

			// Settle once and verify replay rejection + live draft preservation + bridge release.
			resCmd := Command{
				Kind: "service-result", Connection: conn1, Instance: inst1, RequestID: "ok-res",
				ServiceID: admitted.ServiceID, Revision: 3, Values: map[string]string{"body": "newer draft"},
				ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Files handed to the share chooser."},
			}
			for range 2 {
				if reply := serviceCommand(t, ctx, rt, resCmd); reply.Error != nil {
					t.Fatalf("service-result: %+v", reply.Error)
				}
			}
			if opCtx.Err() == nil || sharebridge.Check(admitted.ServiceID) == nil {
				t.Fatal("sharebridge claim survived service-result settlement")
			}
			resCmd.Kind = "complete"
			settled := serviceCommand(t, ctx, rt, resCmd)
			if settled.Error != nil || len(outcomes) != 1 || settled.Editor == nil || settled.Editor.Values["body"] != "newer draft" {
				t.Fatalf("settlement failed: %+v outcomes=%d", settled, len(outcomes))
			}
			// Replaying original action complete must NOT re-admit the settled share.
			actCmd.Revision, actCmd.Values = 3, map[string]string{"body": "newer draft"}
			if replay := serviceCommand(t, ctx, rt, actCmd); replay.ServiceID != "" || replay.Response.Service != nil {
				t.Fatalf("settled streamed share was re-admitted: %+v", replay)
			}

			// 6. Chaining streamed share from continuation is rejected.
			chainNext = true
			chainAct := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "chain", Action: "share", Revision: 4, Values: map[string]string{"body": "newer draft"}}
			serviceCommand(t, ctx, rt, chainAct)
			chainAct.Kind = "complete"
			chainAdmitted := serviceCommand(t, ctx, rt, chainAct)
			if chainAdmitted.Error != nil || chainAdmitted.ServiceID == "" {
				t.Fatalf("chain setup admission failed: %+v", chainAdmitted)
			}
			chainRes := Command{
				Kind: "service-result", Connection: conn1, Instance: inst1, RequestID: "chain-res",
				ServiceID: chainAdmitted.ServiceID, Revision: 4, Values: map[string]string{"body": "newer draft"},
				ServiceResult: &ServiceResult{Status: EffectCompleted},
			}
			if reply := serviceCommand(t, ctx, rt, chainRes); reply.Error == nil {
				t.Fatalf("chained streamed share from continuation was accepted: %+v", reply)
			}
			chainRes.Kind = "complete"
			_ = serviceCommand(t, ctx, rt, chainRes)
			chainNext = false

			// 7. File-drop record is refused before admission.
			dropRev := uint64(4)
			rt.mu.Lock()
			sess := rt.sessions[inst1]
			rt.mu.Unlock()
			dropReply := Reply{Response: &Response{}}
			sess.mu.Lock()
			rt.presentService(ctx, sess, &runtimeAction{
				sourceAction: "share",
				dropRevision: &dropRev,
				response: Response{Service: &ServiceRequest{
					ID:    "share",
					Share: &sharing.Request{StreamFiles: shareTargets},
				}},
			}, Command{Kind: "complete", Connection: conn1, Instance: inst1, Revision: 4}, &dropReply)
			sess.mu.Unlock()
			if dropReply.Error == nil || dropReply.Error.Code != "invalid_request" || dropReply.ServiceID != "" {
				t.Fatalf("file-drop streamed share was not refused: %+v", dropReply)
			}

			// 8. Revoking/closing handle between action and complete refuses admission.
			revAct := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "rev", Action: "share", Revision: 5, Values: map[string]string{"body": "newer draft"}}
			if reply := serviceCommand(t, ctx, rt, revAct); reply.Error != nil {
				t.Fatalf("rev action: %+v", reply.Error)
			}
			if err := h1.Close(); err != nil {
				t.Fatal(err)
			}
			revAct.Kind = "complete"
			if reply := serviceCommand(t, ctx, rt, revAct); reply.Error == nil || reply.Error.Code != "validation" || reply.ServiceID != "" {
				t.Fatalf("revoked handle was admitted: %+v", reply)
			}
		})
	}
}

func TestStreamShareRevokedOnPrivacyLockAndClose(t *testing.T) {
	ctx := t.Context()
	var imported *files.Handle
	app, err := New("/locked",
		Route{
			Path: "/locked",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Locked", Text: "Authenticate"}, nil
			},
		},
		Route{
			Path: "/vault",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:      "Vault",
					Text:       "Secret files",
					Protection: &ScreenProtection{LockRoute: "/locked"},
					Actions: []Action{
						{ID: "pick", Label: "Pick"},
						{ID: "share", Label: "Share"},
					},
				}, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{
						ID:         "pick",
						StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20},
					}}, nil
				},
				"share": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{
						ID:    "share",
						Share: &sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported)}},
					}}, nil
				},
			},
			Files: map[string]FileRespond{
				"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					imported = result.Handle
					return Result{}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"share": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	for _, renderer := range []string{"android", "win32"} {
		t.Run(renderer, func(t *testing.T) {
			hello := serviceCommand(t, ctx, rt, Command{
				Kind: "hello",
				Hello: &Hello{
					Minimum: 1, Maximum: 1, Renderer: renderer,
					Capabilities: map[Capability]Support{
						CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
						CapabilityPrivacy: SupportAvailable, CapabilityFiles: SupportAvailable,
						CapabilitySharing: SupportAvailable,
					},
					Operations: map[Capability][]string{
						CapabilityFiles:   {FileStreamOperation},
						CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
					},
				},
			})
			opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/vault"})
			if opened.Error != nil {
				t.Fatalf("open vault: %+v", opened.Error)
			}
			importStreamHandleOnSession(t, rt, hello.Connection, opened.Instance, "v1-"+renderer, "secret.pdf", "application/pdf", []byte("%PDF-1.4\nsecret"))
			h1 := imported
			t.Cleanup(func() { h1.Close() })

			act := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "s1", Action: "share"}
			serviceCommand(t, ctx, rt, act)
			act.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, act)
			if admitted.Error != nil || admitted.ServiceID == "" {
				t.Fatalf("vault share not admitted: %+v", admitted)
			}
			opCtx, _, ok := sharebridge.Take(admitted.ServiceID)
			if !ok {
				t.Fatal("sharebridge.Take failed")
			}

			// Lock the connection -> bridge context must cancel immediately and late service-result expires.
			if lock := serviceCommand(t, ctx, rt, Command{Kind: "lock", Connection: hello.Connection}); lock.Error != nil {
				t.Fatalf("lock: %+v", lock.Error)
			}
			if opCtx.Err() == nil {
				t.Fatal("privacy lock did not cancel active streamed share context")
			}
			late := serviceCommand(t, ctx, rt, Command{
				Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: "late",
				ServiceID: admitted.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted},
			})
			if late.Error == nil || late.Error.Code != "expired" {
				t.Fatalf("late result after privacy lock: %+v", late)
			}

			// Also verify close cancels active streamed share on a normal screen.
			opened2 := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/vault"})
			importStreamHandleOnSession(t, rt, hello.Connection, opened2.Instance, "v2-"+renderer, "secret2.pdf", "application/pdf", []byte("%PDF-1.4\n2"))
			h2 := imported
			t.Cleanup(func() { h2.Close() })
			act2 := Command{Kind: "action", Connection: hello.Connection, Instance: opened2.Instance, RequestID: "s2", Action: "share"}
			serviceCommand(t, ctx, rt, act2)
			act2.Kind = "complete"
			admitted2 := serviceCommand(t, ctx, rt, act2)
			if admitted2.Error != nil || admitted2.ServiceID == "" {
				t.Fatalf("second vault share not admitted: %+v", admitted2)
			}
			opCtx2, _, ok := sharebridge.Take(admitted2.ServiceID)
			if !ok {
				t.Fatal("second sharebridge.Take failed")
			}
			if closed := serviceCommand(t, ctx, rt, Command{Kind: "close", Connection: hello.Connection, Instance: opened2.Instance}); closed.Error != nil {
				t.Fatalf("close: %+v", closed.Error)
			}
			if opCtx2.Err() == nil {
				t.Fatal("session close did not cancel active streamed share context")
			}

			// Also verify disconnect cancels active streamed share.
			opened3 := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/vault"})
			importStreamHandleOnSession(t, rt, hello.Connection, opened3.Instance, "v3-"+renderer, "secret3.pdf", "application/pdf", []byte("%PDF-1.4\n3"))
			h3 := imported
			t.Cleanup(func() { h3.Close() })
			act3 := Command{Kind: "action", Connection: hello.Connection, Instance: opened3.Instance, RequestID: "s3", Action: "share"}
			serviceCommand(t, ctx, rt, act3)
			act3.Kind = "complete"
			admitted3 := serviceCommand(t, ctx, rt, act3)
			if admitted3.Error != nil || admitted3.ServiceID == "" {
				t.Fatalf("third vault share not admitted: %+v", admitted3)
			}
			opCtx3, _, ok := sharebridge.Take(admitted3.ServiceID)
			if !ok {
				t.Fatal("third sharebridge.Take failed")
			}
			if disc := serviceCommand(t, ctx, rt, Command{Kind: "disconnect", Connection: hello.Connection}); disc.Error != nil {
				t.Fatalf("disconnect: %+v", disc.Error)
			}
			if opCtx3.Err() == nil {
				t.Fatal("disconnect did not cancel active streamed share context")
			}

			// Verify CapabilitySharing operations still include ShareStreamFiles on renderer.
			if !slices.Contains(hello.Contract.Operations[CapabilitySharing], sharing.ShareStreamFiles) {
				t.Fatalf("%s contract missing stream-files: %v", renderer, hello.Contract.Operations[CapabilitySharing])
			}
		})
	}
}

func TestStreamShareNonFormScreenRefreshPreservesHandleOwnership(t *testing.T) {
	ctx := t.Context()
	var imported []*files.Handle
	liveVersion := "v1"

	app, err := New("/",
		Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				actions := []Action{{ID: "pick", Label: "Import"}}
				if len(imported) >= 2 {
					actions = append(actions, Action{ID: "share-all", Label: "Share all"})
				}
				return Screen{
					Title:   "Snapshots",
					Text:    "Non-form screen",
					Actions: actions,
					Live:    &Live{Version: liveVersion},
				}, nil
			},
			Watch: func(context.Context, Request, string) (string, error) {
				return liveVersion, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{
						ID:         "pick",
						StreamPick: &files.StreamPick{Title: "Import snapshot", MaxBytes: 4 << 20},
					}}, nil
				},
				"share-all": func(context.Context, Request) (Result, error) {
					targets := make([]sharing.StreamFile, 0, len(imported))
					for _, handle := range imported {
						targets = append(targets, sharing.StreamFileFromHandle(handle))
					}
					return Result{Service: &ServiceRequest{
						ID:    "share-all",
						Share: &sharing.Request{Title: "All snapshots", StreamFiles: targets},
					}}, nil
				},
			},
			Files: map[string]FileRespond{
				"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					imported = append(imported, result.Handle)
					liveVersion = "v" + string(rune('1'+len(imported)))
					return Result{Presentation: &Presentation{
						ID:          "imported",
						Kind:        PresentationDialog,
						Title:       "Imported",
						Message:     "Snapshot imported",
						Dismissible: true,
						Choices:     []PresentationChoice{{ID: "ok", Label: "OK"}},
					}}, nil
				},
			},
			Presentations: map[string]Respond{
				"imported": func(context.Context, Request, PresentationResult) (Result, error) {
					return Result{}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"share-all": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{Announcement: "Shared"}, nil
				},
			},
		},
		Route{
			Path: "/locked",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Locked", Text: "Authenticate"}, nil
			},
		},
		Route{
			Path: "/protected",
			Screen: func(context.Context, Request) (Screen, error) {
				actions := []Action{{ID: "pick", Label: "Import"}}
				if len(imported) > 0 {
					actions = append(actions, Action{ID: "share-all", Label: "Share all"})
				}
				return Screen{
					Title:      "Protected Snapshots",
					Text:       "Protected non-form screen",
					Protection: &ScreenProtection{LockRoute: "/locked"},
					Actions:    actions,
				}, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{
						ID:         "pick",
						StreamPick: &files.StreamPick{Title: "Import snapshot", MaxBytes: 4 << 20},
					}}, nil
				},
				"share-all": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{
						ID:    "share-all",
						Share: &sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported[len(imported)-1])}},
					}}, nil
				},
			},
			Files: map[string]FileRespond{
				"pick": func(_ context.Context, _ Request, result FileResult) (Result, error) {
					imported = append(imported, result.Handle)
					return Result{}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"share-all": func(context.Context, Request, ServiceResult) (Result, error) {
					return Result{}, nil
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	hello := serviceCommand(t, ctx, rt, Command{
		Kind: "hello",
		Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
				CapabilityPrivacy: SupportAvailable, CapabilityFiles: SupportAvailable,
				CapabilitySharing: SupportAvailable, CapabilityPresentation: SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityFiles:   {FileStreamOperation},
				CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles},
			},
		},
	})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open: %+v", opened)
	}
	if len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "pick" {
		t.Fatalf("initial actions = %+v, want only pick", opened.Screen.Actions)
	}

	importAndDismiss := func(prefix, name string, payload []byte) {
		t.Helper()
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-act", Action: "pick",
		}); reply.Error != nil {
			t.Fatalf("%s pick action: %+v", prefix, reply.Error)
		}
		issued := serviceCommand(t, ctx, rt, Command{
			Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-act",
		})
		if issued.Error != nil || issued.FileID == "" {
			t.Fatalf("%s pick complete: %+v", prefix, issued)
		}
		t.Cleanup(func() { filebridge.Release(issued.FileID) })
		if err := filebridge.BeginImport(issued.FileID, t.TempDir(), name, "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.WriteImport(issued.FileID, payload); err != nil {
			t.Fatal(err)
		}
		if err := filebridge.FinishImport(issued.FileID); err != nil {
			t.Fatal(err)
		}
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-res",
			FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted},
		}); reply.Error != nil {
			t.Fatalf("%s file-result: %+v", prefix, reply.Error)
		}
		settled := serviceCommand(t, ctx, rt, Command{
			Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-res",
		})
		if settled.Error != nil || settled.PresentationID == "" {
			t.Fatalf("%s file settle missing presentation: %+v", prefix, settled)
		}
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "respond", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-dlg",
			PresentationID: settled.PresentationID, Choice: "ok",
		}); reply.Error != nil {
			t.Fatalf("%s respond: %+v", prefix, reply.Error)
		}
		if reply := serviceCommand(t, ctx, rt, Command{
			Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-dlg",
		}); reply.Error != nil {
			t.Fatalf("%s respond complete: %+v", prefix, reply.Error)
		}
	}

	firstBytes := []byte("first-snapshot-bytes")
	secondBytes := []byte("second-snapshot-bytes")
	importAndDismiss("imp1", "first.bin", firstBytes)
	importAndDismiss("imp2", "second.bin", secondBytes)
	for _, h := range imported {
		t.Cleanup(func() { h.Close() })
	}

	// Refresh the non-form screen in place via render-screen. This must update session.screen
	// (enabling "share-all" and updating DataVersion) without losing session handle ownership.
	refreshed := serviceCommand(t, ctx, rt, Command{
		Kind: "render-screen", Connection: hello.Connection, Instance: opened.Instance,
	})
	if refreshed.Error != nil || refreshed.Screen == nil {
		t.Fatalf("render-screen: %+v", refreshed)
	}
	if refreshed.DataVersion != "v3" {
		t.Fatalf("render-screen DataVersion = %q, want v3", refreshed.DataVersion)
	}
	if len(refreshed.Screen.Actions) != 2 || refreshed.Screen.Actions[1].ID != "share-all" {
		t.Fatalf("render-screen actions = %+v, want dynamic share-all action", refreshed.Screen.Actions)
	}

	// Invoke the dynamically added "share-all" action on the SAME instance.
	shareCmd := Command{
		Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both", Action: "share-all",
	}
	if reply := serviceCommand(t, ctx, rt, shareCmd); reply.Error != nil {
		t.Fatalf("share-all action after render-screen: %+v", reply.Error)
	}
	shareCmd.Kind = "complete"
	admitted := serviceCommand(t, ctx, rt, shareCmd)
	if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil ||
		admitted.Response.Service == nil || admitted.Response.Service.Share == nil ||
		len(admitted.Response.Service.Share.StreamFiles) != 2 {
		t.Fatalf("share-all not admitted with both handles after render-screen: %+v", admitted)
	}
	_, claimed, ok := sharebridge.Take(admitted.ServiceID)
	if !ok || len(claimed.StreamFiles) != 2 {
		t.Fatalf("sharebridge.Take failed: ok=%v files=%d", ok, len(claimed.StreamFiles))
	}
	for i, want := range [][]byte{firstBytes, secondBytes} {
		r, err := claimed.StreamFiles[i].Handle.Open()
		if err != nil {
			t.Fatalf("open claimed[%d]: %v", i, err)
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("claimed[%d] bytes = %q err=%v, want %q", i, got, err, want)
		}
	}
	if reply := serviceCommand(t, ctx, rt, Command{
		Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both-res",
		ServiceID: admitted.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Share sheet handed off. Android does not confirm delivery."},
	}); reply.Error != nil {
		t.Fatalf("share-all service-result: %+v", reply.Error)
	}
	if reply := serviceCommand(t, ctx, rt, Command{
		Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both-res",
	}); reply.Error != nil {
		t.Fatalf("share-all service-result complete: %+v", reply.Error)
	}

	// Closing the session still revokes handle ownership (reopening cannot share the closed instance's handles).
	if reply := serviceCommand(t, ctx, rt, Command{Kind: "close", Connection: hello.Connection, Instance: opened.Instance}); reply.Error != nil {
		t.Fatalf("close: %+v", reply.Error)
	}
	reopened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if reopened.Error != nil {
		t.Fatalf("reopen: %+v", reopened.Error)
	}
	reopenShare := Command{Kind: "action", Connection: hello.Connection, Instance: reopened.Instance, RequestID: "after-close", Action: "share-all"}
	_ = serviceCommand(t, ctx, rt, reopenShare)
	reopenShare.Kind = "complete"
	if reply := serviceCommand(t, ctx, rt, reopenShare); reply.Error == nil || reply.Error.Code != "validation" || reply.ServiceID != "" {
		t.Fatalf("closed session handles survived into reopened session: %+v", reply)
	}

	// Privacy lock still revokes a protected non-form screen even after render-screen refresh.
	prot := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/protected"})
	if prot.Error != nil {
		t.Fatalf("open protected: %+v", prot.Error)
	}
	importStreamHandleOnSession(t, rt, hello.Connection, prot.Instance, "prot-imp", "vault.bin", "application/octet-stream", []byte("vault"))
	t.Cleanup(func() { imported[len(imported)-1].Close() })
	if ref := serviceCommand(t, ctx, rt, Command{Kind: "render-screen", Connection: hello.Connection, Instance: prot.Instance}); ref.Error != nil {
		t.Fatalf("protected render-screen: %+v", ref.Error)
	}
	if lock := serviceCommand(t, ctx, rt, Command{Kind: "lock", Connection: hello.Connection}); lock.Error != nil {
		t.Fatalf("lock: %+v", lock.Error)
	}
	if lockedShare := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: hello.Connection, Instance: prot.Instance, RequestID: "after-lock", Action: "share-all"}); lockedShare.Error == nil || lockedShare.Error.Code != "expired" {
		t.Fatalf("protected screen action after lock = %+v, want expired", lockedShare)
	}
}
