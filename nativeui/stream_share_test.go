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

func streamShareHello(renderer string, shareOps []string, extraCaps ...Capability) *Hello {
	caps := map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
		CapabilityFiles: SupportAvailable, CapabilitySharing: SupportAvailable,
	}
	for _, c := range extraCaps {
		caps[c] = SupportAvailable
	}
	return &Hello{
		Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: caps,
		Operations: map[Capability][]string{CapabilityFiles: {FileStreamOperation}, CapabilitySharing: shareOps},
	}
}

func importStreamHandleOnSession(t *testing.T, rt *Runtime, conn, inst, reqPrefix, name, mediaType string, data []byte) {
	t.Helper()
	ctx := t.Context()
	if r := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn, Instance: inst, RequestID: reqPrefix + "-act", Action: "pick"}); r.Error != nil {
		t.Fatalf("pick action: %+v", r.Error)
	}
	issued := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn, Instance: inst, RequestID: reqPrefix + "-act"})
	if issued.Error != nil || issued.FileID == "" {
		t.Fatalf("pick complete: %+v", issued)
	}
	t.Cleanup(func() { filebridge.Release(issued.FileID) })
	if err := filebridge.BeginImport(issued.FileID, t.TempDir(), name, mediaType); err != nil {
		t.Fatal(err)
	}
	for off := 0; off < len(data); off += filebridge.ChunkSize {
		if err := filebridge.WriteImport(issued.FileID, data[off:min(off+filebridge.ChunkSize, len(data))]); err != nil {
			t.Fatal(err)
		}
	}
	if err := filebridge.FinishImport(issued.FileID); err != nil {
		t.Fatal(err)
	}
	if r := serviceCommand(t, ctx, rt, Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: reqPrefix + "-res", FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}}); r.Error != nil {
		t.Fatalf("pick file-result: %+v", r.Error)
	}
	if r := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn, Instance: inst, RequestID: reqPrefix + "-res"}); r.Error != nil {
		t.Fatalf("pick settle: %+v", r.Error)
	}
}

func TestStreamShareNegotiationAndRendererStripping(t *testing.T) {
	baseCaps := map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilitySharing: SupportAvailable}
	if _, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: baseCaps, Operations: map[Capability][]string{CapabilitySharing: {sharing.ShareText, "bogus"}}}); err == nil {
		t.Fatal("accepted unknown sharing operation")
	}
	for _, ops := range []map[Capability][]string{nil, {CapabilitySharing: {sharing.ShareText}}, {CapabilitySharing: {sharing.ShareText, sharing.ShareFiles}}} {
		c, err := Negotiate(Hello{Minimum: 1, Maximum: 1, Renderer: "appkit", Capabilities: baseCaps, Operations: ops})
		if err != nil || c.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles) != SupportUnavailable {
			t.Fatalf("legacy sharing hello bad for %v: err=%v contract=%+v", ops, err, c)
		}
	}
	app, err := New("/", Route{Path: "/", Screen: func(context.Context, Request) (Screen, error) { return Screen{Title: "Home", Text: "Ready"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, renderer := range []string{"win32", "gpu", "appkit", "uikit", "android", "gtk", "webview", "tui"} {
		reply := serviceCommand(t, t.Context(), rt, Command{Kind: "hello", Hello: &Hello{
			Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: baseCaps,
			Operations: map[Capability][]string{CapabilitySharing: {sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles}},
		}})
		want := SupportUnavailable
		if renderer == "android" || renderer == "win32" || renderer == "gpu" {
			want = SupportAvailable
		}
		if reply.Error != nil || reply.Contract == nil || reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareStreamFiles) != want ||
			reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareText) != SupportAvailable ||
			reply.Contract.OperationSupport(CapabilitySharing, sharing.ShareFiles) != SupportAvailable {
			t.Fatalf("%s negotiation mismatch: %+v", renderer, reply)
		}
	}
}

func TestStreamShareAdmissionOwnershipAndSettlement(t *testing.T) {
	const largeSize = files.MaxBytes + 256*1024
	largePayload := bytes.Repeat([]byte{0x42, 0x7f, 0x00, 0x99}, largeSize/4)
	allShareOps := []string{sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles}

	for _, renderer := range []string{"android", "win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			ctx := t.Context()
			var imported *files.Handle
			var shareTargets []sharing.StreamFile
			var outcomes []ServiceResult
			var chainNext, commitFlag bool

			app, err := New("/", Route{
				Path: "/",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Share", Actions: []Action{{ID: "pick", Label: "Pick"}, {ID: "share", Label: "Share"}},
						Form: &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Draft", Value: "initial"}}}}, nil
				},
				Actions: map[string]Handle{
					"pick": func(context.Context, Request) (Result, error) {
						return Result{Files: &FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20}}}, nil
					},
					"share": func(context.Context, Request) (Result, error) {
						return Result{Service: &ServiceRequest{ID: "share", Commit: commitFlag, Share: &sharing.Request{Title: "Large export", Text: "See attached", StreamFiles: shareTargets}}}, nil
					},
				},
				Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, r FileResult) (Result, error) {
					imported = r.Handle
					return Result{Announcement: "Imported"}, nil
				}},
				Services: map[string]ServiceRespond{"share": func(_ context.Context, req Request, out ServiceResult) (Result, error) {
					outcomes = append(outcomes, out)
					if req.Service == nil || req.Service.Share == nil || len(req.Service.Share.StreamFiles) == 0 || req.Service.Share.StreamFiles[0].Handle != nil {
						t.Errorf("bad continuation metadata: %+v", req.Service)
					}
					if chainNext {
						return Result{Service: &ServiceRequest{ID: "share", Share: &sharing.Request{StreamFiles: shareTargets}}}, nil
					}
					return Result{Announcement: "Share settled"}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			rt, err := NewRuntime(app, RuntimeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			connect := func(ops []string) (string, string) {
				h := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: streamShareHello(renderer, ops)})
				o := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: h.Connection, Route: "/"})
				if h.Error != nil || o.Error != nil {
					t.Fatalf("connect failed: %+v / %+v", h, o)
				}
				return h.Connection, o.Instance
			}

			conn1, inst1 := connect(allShareOps)
			importStreamHandleOnSession(t, rt, conn1, inst1, "s1", "archive.bin", "application/octet-stream", largePayload)
			h1 := imported
			if h1 == nil {
				t.Fatal("missing imported handle")
			}
			t.Cleanup(func() { h1.Close() })

			// 1. External handle refused.
			extXfer := filebridge.ClaimImport("ext-direct", 64, func(string, string) error { return nil })
			t.Cleanup(func() { filebridge.Release("ext-direct") })
			if err := filebridge.BeginImport("ext-direct", t.TempDir(), "ext.txt", "text/plain"); err != nil {
				t.Fatal(err)
			}
			_ = filebridge.WriteImport("ext-direct", []byte("outside"))
			_ = filebridge.FinishImport("ext-direct")
			extHandle := extXfer.TakeImport()
			filebridge.Release("ext-direct")
			t.Cleanup(func() { extHandle.Close() })

			draft := map[string]string{"body": "draft"}
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(extHandle)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "ext", Action: "share", Revision: 1, Values: draft})
			assertRefusedCode(t, serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn1, Instance: inst1, RequestID: "ext", Revision: 1, Values: draft}), "validation", "external handle")

			// 2. Foreign session handle refused.
			conn2, inst2 := connect(allShareOps)
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(h1)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn2, Instance: inst2, RequestID: "foreign", Action: "share", Revision: 1, Values: draft})
			assertRefusedCode(t, serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: conn2, Instance: inst2, RequestID: "foreign", Revision: 1, Values: draft}), "validation", "foreign handle")

			// 3. Renderer without ShareStreamFiles refused.
			connLeg, instLeg := connect([]string{sharing.ShareText, sharing.ShareFiles})
			importStreamHandleOnSession(t, rt, connLeg, instLeg, "leg", "leg.bin", "application/octet-stream", []byte("abc"))
			hLeg := imported
			t.Cleanup(func() { hLeg.Close() })
			shareTargets = []sharing.StreamFile{sharing.StreamFileFromHandle(hLeg)}
			serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: connLeg, Instance: instLeg, RequestID: "leg-share", Action: "share", Revision: 1, Values: draft})
			assertRefusedCode(t, serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: connLeg, Instance: instLeg, RequestID: "leg-share", Revision: 1, Values: draft}), "unsupported", "legacy renderer")

			// 4. Commit: true rejected.
			shareTargets, commitFlag = []sharing.StreamFile{sharing.StreamFileFromHandle(h1)}, true
			if r := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "commit", Action: "share", Revision: 1, Values: draft}); r.Error == nil {
				t.Fatalf("committing streamed share accepted: %+v", r)
			}
			commitFlag = false

			// 5. Valid > 1 MiB snapshot handle admitted, streamed once, settled once.
			actCmd := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "ok-share", Action: "share", Revision: 2, Values: map[string]string{"body": "live draft"}}
			for range 2 {
				if r := serviceCommand(t, ctx, rt, actCmd); r.Error != nil || r.ServiceID != "" || r.Response == nil || r.Response.Service != nil {
					t.Fatalf("action exposed unadmitted share: %+v", r)
				}
			}
			actCmd.Kind = "complete"
			admitted := serviceCommand(t, ctx, rt, actCmd)
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response.Service == nil || len(admitted.Response.Service.Share.StreamFiles) != 1 {
				t.Fatalf("valid share not admitted: %+v", admitted)
			}
			wireJSON, _ := json.Marshal(admitted)
			if strings.Contains(string(wireJSON), "gofastr") || admitted.Response.Service.Share.StreamFiles[0].Handle != nil {
				t.Fatalf("wire leaked handle/path: %s", wireJSON)
			}
			opCtx, claimed, ok := sharebridge.Take(admitted.ServiceID)
			if !ok || opCtx == nil || len(claimed.StreamFiles) != 1 {
				t.Fatalf("sharebridge.Take failed")
			}
			if _, _, again := sharebridge.Take(admitted.ServiceID); again {
				t.Fatal("sharebridge.Take succeeded twice")
			}
			rd, err := claimed.StreamFiles[0].Handle.Open()
			if err != nil {
				t.Fatal(err)
			}
			gotBytes, err := io.ReadAll(rd)
			rd.Close()
			if err != nil || !bytes.Equal(gotBytes, largePayload) {
				t.Fatalf("streamed bytes mismatch: len=%d err=%v", len(gotBytes), err)
			}

			resCmd := Command{Kind: "service-result", Connection: conn1, Instance: inst1, RequestID: "ok-res", ServiceID: admitted.ServiceID, Revision: 3, Values: map[string]string{"body": "newer draft"}, ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Files handed to the share chooser."}}
			for range 2 {
				if r := serviceCommand(t, ctx, rt, resCmd); r.Error != nil {
					t.Fatal(r.Error)
				}
			}
			if opCtx.Err() == nil || sharebridge.Check(admitted.ServiceID) == nil {
				t.Fatal("sharebridge claim survived settlement")
			}
			resCmd.Kind = "complete"
			if r := serviceCommand(t, ctx, rt, resCmd); r.Error != nil || len(outcomes) != 1 || r.Editor == nil || r.Editor.Values["body"] != "newer draft" {
				t.Fatalf("settlement failed: %+v outcomes=%d", r, len(outcomes))
			}
			actCmd.Revision, actCmd.Values = 3, map[string]string{"body": "newer draft"}
			if r := serviceCommand(t, ctx, rt, actCmd); r.ServiceID != "" || r.Response.Service != nil {
				t.Fatalf("settled share re-admitted: %+v", r)
			}

			// 6. Chaining from continuation rejected.
			chainNext = true
			chainAct := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "chain", Action: "share", Revision: 4, Values: actCmd.Values}
			serviceCommand(t, ctx, rt, chainAct)
			chainAct.Kind = "complete"
			chainAdmitted := serviceCommand(t, ctx, rt, chainAct)
			chainRes := Command{Kind: "service-result", Connection: conn1, Instance: inst1, RequestID: "chain-res", ServiceID: chainAdmitted.ServiceID, Revision: 4, Values: actCmd.Values, ServiceResult: &ServiceResult{Status: EffectCompleted}}
			if r := serviceCommand(t, ctx, rt, chainRes); r.Error == nil {
				t.Fatalf("chained streamed share accepted: %+v", r)
			}
			chainRes.Kind = "complete"
			_ = serviceCommand(t, ctx, rt, chainRes)
			chainNext = false

			// 7. File-drop record refused.
			assertPresentServiceRefusesDrop(t, rt, inst1, "share", &ServiceRequest{ID: "share", Share: &sharing.Request{StreamFiles: shareTargets}})

			// 8. Closed handle between action and complete refused.
			revAct := Command{Kind: "action", Connection: conn1, Instance: inst1, RequestID: "rev", Action: "share", Revision: 5, Values: actCmd.Values}
			if r := serviceCommand(t, ctx, rt, revAct); r.Error != nil {
				t.Fatal(r.Error)
			}
			if err := h1.Close(); err != nil {
				t.Fatal(err)
			}
			revAct.Kind = "complete"
			assertRefusedCode(t, serviceCommand(t, ctx, rt, revAct), "validation", "revoked handle")
		})
	}
}

func TestStreamShareRevokedOnPrivacyLockAndClose(t *testing.T) {
	ctx := t.Context()
	var imported *files.Handle
	app, err := New("/locked",
		Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Locked", Text: "Authenticate"}, nil
		}},
		Route{
			Path: "/vault",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Vault", Text: "Secret files", Protection: &ScreenProtection{LockRoute: "/locked"}, Actions: []Action{{ID: "pick", Label: "Pick"}, {ID: "share", Label: "Share"}}}, nil
			},
			Actions: map[string]Handle{
				"pick": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Pick", MaxBytes: 4 << 20}}}, nil
				},
				"share": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "share", Share: &sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported)}}}}, nil
				},
			},
			Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, r FileResult) (Result, error) {
				imported = r.Handle
				return Result{}, nil
			}},
			Services: map[string]ServiceRespond{"share": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	allOps := []string{sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles}

	for _, renderer := range []string{"android", "win32"} {
		t.Run(renderer, func(t *testing.T) {
			hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: streamShareHello(renderer, allOps, CapabilityPrivacy)})
			admitVaultShare := func(tag, file string) (string, string, context.Context) {
				o := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/vault"})
				if o.Error != nil {
					t.Fatalf("open vault: %+v", o.Error)
				}
				importStreamHandleOnSession(t, rt, hello.Connection, o.Instance, tag+"-"+renderer, file, "application/pdf", []byte("%PDF-1.4\n"+tag))
				h := imported
				t.Cleanup(func() { h.Close() })
				act := Command{Kind: "action", Connection: hello.Connection, Instance: o.Instance, RequestID: tag, Action: "share"}
				serviceCommand(t, ctx, rt, act)
				act.Kind = "complete"
				adm := serviceCommand(t, ctx, rt, act)
				opCtx, _, ok := sharebridge.Take(adm.ServiceID)
				if adm.Error != nil || adm.ServiceID == "" || !ok {
					t.Fatalf("%s admit/take failed: %+v ok=%v", tag, adm, ok)
				}
				return o.Instance, adm.ServiceID, opCtx
			}

			inst1, sid1, opCtx1 := admitVaultShare("v1", "secret.pdf")
			if r := serviceCommand(t, ctx, rt, Command{Kind: "lock", Connection: hello.Connection}); r.Error != nil || opCtx1.Err() == nil {
				t.Fatalf("lock failed to cancel: %+v", r)
			}
			if late := serviceCommand(t, ctx, rt, Command{Kind: "service-result", Connection: hello.Connection, Instance: inst1, RequestID: "late", ServiceID: sid1, ServiceResult: &ServiceResult{Status: EffectCompleted}}); late.Error == nil || late.Error.Code != "expired" {
				t.Fatalf("late result = %+v, want expired", late)
			}

			inst2, _, opCtx2 := admitVaultShare("v2", "secret2.pdf")
			if r := serviceCommand(t, ctx, rt, Command{Kind: "close", Connection: hello.Connection, Instance: inst2}); r.Error != nil || opCtx2.Err() == nil {
				t.Fatalf("close failed to cancel: %+v", r)
			}

			_, _, opCtx3 := admitVaultShare("v3", "secret3.pdf")
			if r := serviceCommand(t, ctx, rt, Command{Kind: "disconnect", Connection: hello.Connection}); r.Error != nil || opCtx3.Err() == nil {
				t.Fatalf("disconnect failed to cancel: %+v", r)
			}
			if !slices.Contains(hello.Contract.Operations[CapabilitySharing], sharing.ShareStreamFiles) {
				t.Fatalf("%s contract missing stream-files", renderer)
			}
		})
	}
}

func TestStreamShareNonFormScreenRefreshPreservesHandleOwnership(t *testing.T) {
	ctx := t.Context()
	var imported []*files.Handle
	liveVersion := "v1"
	pickAction := func(context.Context, Request) (Result, error) {
		return Result{Files: &FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Import snapshot", MaxBytes: 4 << 20}}}, nil
	}
	app, err := New("/",
		Route{
			Path: "/",
			Screen: func(context.Context, Request) (Screen, error) {
				actions := []Action{{ID: "pick", Label: "Import"}}
				if len(imported) >= 2 {
					actions = append(actions, Action{ID: "share-all", Label: "Share all"})
				}
				return Screen{Title: "Snapshots", Text: "Non-form screen", Actions: actions, Live: &Live{Version: liveVersion}}, nil
			},
			Watch: func(context.Context, Request, string) (string, error) { return liveVersion, nil },
			Actions: map[string]Handle{
				"pick": pickAction,
				"share-all": func(context.Context, Request) (Result, error) {
					targets := make([]sharing.StreamFile, len(imported))
					for i, h := range imported {
						targets[i] = sharing.StreamFileFromHandle(h)
					}
					return Result{Service: &ServiceRequest{ID: "share-all", Share: &sharing.Request{Title: "All snapshots", StreamFiles: targets}}}, nil
				},
			},
			Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, r FileResult) (Result, error) {
				imported = append(imported, r.Handle)
				liveVersion = "v" + string(rune('1'+len(imported)))
				return Result{Presentation: &Presentation{ID: "imported", Kind: PresentationDialog, Title: "Imported", Message: "Snapshot imported", Dismissible: true, Choices: []PresentationChoice{{ID: "ok", Label: "OK"}}}}, nil
			}},
			Presentations: map[string]Respond{"imported": func(context.Context, Request, PresentationResult) (Result, error) { return Result{}, nil }},
			Services: map[string]ServiceRespond{"share-all": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Shared"}, nil
			}},
		},
		Route{Path: "/locked", Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Locked", Text: "Authenticate"}, nil
		}},
		Route{
			Path: "/protected",
			Screen: func(context.Context, Request) (Screen, error) {
				actions := []Action{{ID: "pick", Label: "Import"}}
				if len(imported) > 0 {
					actions = append(actions, Action{ID: "share-all", Label: "Share all"})
				}
				return Screen{Title: "Protected Snapshots", Text: "Protected non-form screen", Protection: &ScreenProtection{LockRoute: "/locked"}, Actions: actions}, nil
			},
			Actions: map[string]Handle{
				"pick": pickAction,
				"share-all": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "share-all", Share: &sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(imported[len(imported)-1])}}}}, nil
				},
			},
			Files: map[string]FileRespond{"pick": func(_ context.Context, _ Request, r FileResult) (Result, error) {
				imported = append(imported, r.Handle)
				return Result{}, nil
			}},
			Services: map[string]ServiceRespond{"share-all": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, ctx, rt, Command{Kind: "hello", Hello: streamShareHello("android", []string{sharing.ShareText, sharing.ShareFiles, sharing.ShareStreamFiles}, CapabilityPrivacy, CapabilityPresentation)})
	opened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if hello.Error != nil || opened.Error != nil || len(opened.Screen.Actions) != 1 || opened.Screen.Actions[0].ID != "pick" {
		t.Fatalf("open mismatch: %+v", opened)
	}

	importAndDismiss := func(prefix, name string, payload []byte) {
		t.Helper()
		serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-act", Action: "pick"})
		issued := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-act"})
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
		serviceCommand(t, ctx, rt, Command{Kind: "file-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-res", FileID: issued.FileID, FileResult: &FileResult{Status: EffectCompleted}})
		settled := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-res"})
		if settled.Error != nil || settled.PresentationID == "" {
			t.Fatalf("%s missing presentation: %+v", prefix, settled)
		}
		serviceCommand(t, ctx, rt, Command{Kind: "respond", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-dlg", PresentationID: settled.PresentationID, Choice: "ok"})
		if r := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: prefix + "-dlg"}); r.Error != nil {
			t.Fatal(r.Error)
		}
	}

	firstBytes, secondBytes := []byte("first-snapshot-bytes"), []byte("second-snapshot-bytes")
	importAndDismiss("imp1", "first.bin", firstBytes)
	importAndDismiss("imp2", "second.bin", secondBytes)
	for _, h := range imported {
		t.Cleanup(func() { h.Close() })
	}

	refreshed := serviceCommand(t, ctx, rt, Command{Kind: "render-screen", Connection: hello.Connection, Instance: opened.Instance})
	if refreshed.Error != nil || refreshed.DataVersion != "v3" || len(refreshed.Screen.Actions) != 2 || refreshed.Screen.Actions[1].ID != "share-all" {
		t.Fatalf("render-screen bad: %+v", refreshed)
	}
	shareCmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both", Action: "share-all"}
	if r := serviceCommand(t, ctx, rt, shareCmd); r.Error != nil {
		t.Fatal(r.Error)
	}
	shareCmd.Kind = "complete"
	admitted := serviceCommand(t, ctx, rt, shareCmd)
	_, claimed, ok := sharebridge.Take(admitted.ServiceID)
	if admitted.Error != nil || admitted.ServiceID == "" || !ok || len(claimed.StreamFiles) != 2 {
		t.Fatalf("share-all admit/take failed: %+v ok=%v", admitted, ok)
	}
	for i, want := range [][]byte{firstBytes, secondBytes} {
		rd, err := claimed.StreamFiles[i].Handle.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rd)
		rd.Close()
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("claimed[%d] = %q err=%v, want %q", i, got, err, want)
		}
	}
	serviceCommand(t, ctx, rt, Command{Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both-res", ServiceID: admitted.ServiceID, ServiceResult: &ServiceResult{Status: EffectCompleted, Message: "Share sheet handed off. Android does not confirm delivery."}})
	if r := serviceCommand(t, ctx, rt, Command{Kind: "complete", Connection: hello.Connection, Instance: opened.Instance, RequestID: "share-both-res"}); r.Error != nil {
		t.Fatal(r.Error)
	}

	if r := serviceCommand(t, ctx, rt, Command{Kind: "close", Connection: hello.Connection, Instance: opened.Instance}); r.Error != nil {
		t.Fatal(r.Error)
	}
	reopened := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	reopenShare := Command{Kind: "action", Connection: hello.Connection, Instance: reopened.Instance, RequestID: "after-close", Action: "share-all"}
	_ = serviceCommand(t, ctx, rt, reopenShare)
	reopenShare.Kind = "complete"
	assertRefusedCode(t, serviceCommand(t, ctx, rt, reopenShare), "validation", "reopened after close")

	prot := serviceCommand(t, ctx, rt, Command{Kind: "open", Connection: hello.Connection, Route: "/protected"})
	importStreamHandleOnSession(t, rt, hello.Connection, prot.Instance, "prot-imp", "vault.bin", "application/octet-stream", []byte("vault"))
	t.Cleanup(func() { imported[len(imported)-1].Close() })
	if r := serviceCommand(t, ctx, rt, Command{Kind: "render-screen", Connection: hello.Connection, Instance: prot.Instance}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if r := serviceCommand(t, ctx, rt, Command{Kind: "lock", Connection: hello.Connection}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if r := serviceCommand(t, ctx, rt, Command{Kind: "action", Connection: hello.Connection, Instance: prot.Instance, RequestID: "after-lock", Action: "share-all"}); r.Error == nil || r.Error.Code != "expired" {
		t.Fatalf("protected action after lock = %+v, want expired", r)
	}
}
