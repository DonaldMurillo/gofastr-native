package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

func testFileExtension() extension.Definition {
	manifest := extension.Manifest{Name: "example.document/v1", API: extension.APIVersion, Capabilities: []string{"example.document/v1"}, IOS: extension.IOS{Factory: "ExampleDocument", Sources: []string{"Adapter.swift"}}, WebView: extension.WebView{Script: "adapter.js"}}
	content, _ := json.Marshal(manifest)
	return extension.Definition{
		Manifest: manifest,
		Assets:   fstest.MapFS{extension.ManifestName: {Data: content}, "Adapter.swift": {Data: []byte("import UIKit")}, "adapter.js": {Data: []byte("(() => {})();")}},
		Validate: func(op extension.FileOperation) (string, error) {
			var req struct {
				Title string `json:"title"`
			}
			if err := extension.Decode(op.Payload, &req); err != nil {
				return "", err
			}
			if req.Title == "" {
				return "", errors.New("title required")
			}
			return "example.document/v1", nil
		},
		Accept: func(_ extension.FileOperation, doc files.Document) error {
			if doc.MediaType != "text/plain" {
				return errors.New("text required")
			}
			return nil
		},
	}
}

func TestIndependentExtensionThroughCommandBoundary(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "unknown"}[unknown], func(t *testing.T) {
			var writes atomic.Int32
			op := &extension.FileOperation{Name: "example.document/v1", Payload: `{"title":"Import document"}`}
			route := Route{
				Path: "/documents",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Documents", Text: "Import", Actions: []Action{{ID: "import", Label: "Import"}}, Requires: []Requirement{{Capability: "example.document/v1"}}}, nil
				},
				Actions: map[string]Handle{"import": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "attach", Commit: true, Extension: op}}, nil
				}},
				Files: map[string]FileRespond{"attach": func(context.Context, Request, FileResult) (Result, error) {
					writes.Add(1)
					if unknown {
						return Result{}, errors.New("storage outcome unknown")
					}
					return Result{Announcement: "Attached"}, nil
				}},
			}
			app, err := NewWithExtensions("/documents", []extension.Definition{testFileExtension()}, route)
			if err != nil {
				t.Fatal(err)
			}
			rt, _ := NewRuntime(app, RuntimeOptions{})
			hello := Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, "example.document/v1": SupportAvailable}}
			if _, err := Negotiate(hello); err == nil {
				t.Fatal("standalone negotiation accepted unregistered capability")
			}
			conn := presentationCommand(t, rt, Command{Kind: "hello", Hello: &hello})
			opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/documents"})
			if conn.Error != nil || opened.Error != nil {
				t.Fatalf("open: %v %v", conn.Error, opened.Error)
			}
			shown := runFileAction(t, rt, conn.Connection, opened.Instance, "import-1", "import")
			if shown.Error != nil || shown.FileID == "" {
				t.Fatalf("extension not issued: %+v", shown)
			}
			op.Payload = `{"title":"Mutated after issuance"}`
			if shown.Response.Files.Extension.Payload != `{"title":"Import document"}` {
				t.Fatal("request was not frozen")
			}
			finish := Command{Kind: "file-result", Connection: conn.Connection, Instance: opened.Instance, RequestID: "result-1", FileID: shown.FileID, FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "image.jpg", MediaType: "image/jpeg", Data: []byte("no")}}}
			assertAudioErrCode(t, presentationCommand(t, rt, finish), "validation", "invalid extension result")
			finish.FileResult.File = &files.Document{Name: "document.txt", MediaType: "text/plain", Data: []byte("content")}
			presentationCommand(t, rt, finish)
			finish.Kind = "complete"
			settled := presentationCommand(t, rt, finish)
			if unknown && (settled.Error == nil || settled.Error.Code != "unknown") {
				t.Fatalf("unknown outcome lost: %+v", settled)
			}
			if !unknown && (settled.Error != nil || settled.Response.Announcement != "Attached") {
				t.Fatalf("completion lost: %+v", settled)
			}
			finish.Kind = "file-result"
			presentationCommand(t, rt, finish)
			if writes.Load() != 1 {
				t.Fatal("extension continuation replayed")
			}
			plain, _ := New("/documents", route)
			if _, err := plain.Dispatch(context.Background(), "/documents", "import", nil); err == nil {
				t.Fatal("unregistered extension issued")
			}
		})
	}
}

func testServiceExtension() extension.Definition {
	manifest := extension.Manifest{Name: "example.steps/v1", API: extension.APIVersion, Kind: extension.ServiceKind, Capabilities: []string{"example.steps/v1"}, Android: &extension.Android{Factory: "com.example.steps.StepsFactory", Sources: []string{"StepsFactory.java"}}, WebView: extension.WebView{Script: "steps.js"}}
	content, _ := json.Marshal(manifest)
	return extension.Definition{
		Manifest: manifest,
		Assets:   fstest.MapFS{extension.ManifestName: {Data: content}, "StepsFactory.java": {Data: []byte("package com.example.steps;")}, "steps.js": {Data: []byte("(() => {})();")}},
		ValidateService: func(op extension.ServiceOperation) error {
			var req struct {
				Days int `json:"days"`
			}
			if err := extension.Decode(op.Payload, &req); err != nil {
				return err
			}
			if req.Days < 1 || req.Days > 7 {
				return errors.New("days must be 1 to 7")
			}
			return nil
		},
		AcceptService: func(_ extension.ServiceOperation, result string) error {
			var v struct {
				Steps int `json:"steps"`
			}
			if err := extension.DecodeResult(result, &v); err != nil {
				return err
			}
			if v.Steps < 0 {
				return errors.New("negative steps")
			}
			return nil
		},
	}
}

func TestServiceExtensionThroughCommandBoundary(t *testing.T) {
	var observed []ServiceResult
	route := Route{
		Path: "/steps",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Steps", Text: "Count", Actions: []Action{{ID: "count", Label: "Count"}}}, nil
		},
		Actions: map[string]Handle{"count": func(_ context.Context, req Request) (Result, error) {
			payload := `{"days":3}`
			if req.Values["days"] != "" {
				payload = `{"days":` + req.Values["days"] + `}`
			}
			return Result{Service: &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: payload}}}, nil
		}},
		Services: map[string]ServiceRespond{"steps": func(_ context.Context, _ Request, r ServiceResult) (Result, error) {
			observed = append(observed, r)
			return Result{Announcement: string(r.Status)}, nil
		}},
	}
	app, err := NewWithExtensions("/steps", []extension.Definition{testServiceExtension()}, route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(context.Background(), "/steps", "count", map[string]string{"days": "30"}); err == nil {
		t.Fatal("service request outside library policy was issued")
	}
	plain, _ := New("/steps", route)
	if _, err := plain.Dispatch(context.Background(), "/steps", "count", nil); err == nil {
		t.Fatal("unregistered service extension issued")
	}
	rt, _ := NewRuntime(app, RuntimeOptions{})
	conn := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, "example.steps/v1": SupportAvailable}}})
	if conn.Error != nil {
		t.Fatal(conn.Error)
	}
	opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/steps"})
	shown := runFileAction(t, rt, conn.Connection, opened.Instance, "count-1", "count")
	if shown.Error != nil || shown.ServiceID == "" || shown.Response.Service.Extension == nil || shown.Response.Service.Extension.Payload != `{"days":3}` {
		t.Fatalf("service extension not issued: %+v", shown)
	}
	finish := Command{Kind: "service-result", Connection: conn.Connection, Instance: opened.Instance, RequestID: "result-1", ServiceID: shown.ServiceID}
	for _, invalid := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectCompleted, Extension: `{"steps":-1}`}, {Status: EffectCompleted, Extension: `{"steps":1,"extra":true}`}, {Status: EffectCancelled, Extension: `{"steps":1}`}} {
		finish.ServiceResult = &invalid
		reply := presentationCommand(t, rt, finish)
		assertAudioErrCode(t, reply, "validation", "invalid service result")
		if strings.Contains(reply.Error.Message, "negative steps") || strings.Contains(reply.Error.Message, "extra") {
			t.Fatal("service leaked validator details")
		}
	}
	finish.ServiceResult = &ServiceResult{Status: EffectCompleted, Extension: `{"steps":4210}`}
	presentationCommand(t, rt, finish)
	finish.Kind = "complete"
	if settled := presentationCommand(t, rt, finish); settled.Error != nil || settled.Response.Announcement != "completed" || len(observed) != 1 || observed[0].Extension != `{"steps":4210}` {
		t.Fatalf("service result lost: %+v %+v", settled, observed)
	}
}

func TestCoreCapabilitiesNeedReplaces(t *testing.T) {
	def := testFileExtension()
	def.Manifest.Capabilities = []string{"example.document/v1", "scanner/v1"}
	if CheckCoreCapabilities(def.Manifest) == nil {
		t.Fatal("a file extension served scanner/v1")
	}
	def.Manifest.Capabilities = []string{"example.document/v1", "photos/v1"}
	if err := CheckCoreCapabilities(def.Manifest); err == nil || !strings.Contains(err.Error(), "replaces") {
		t.Fatalf("photos/v1 without replaces: %v", err)
	}
	def.Manifest.Replaces = []string{"photos/v1"}
	if err := CheckCoreCapabilities(def.Manifest); err != nil {
		t.Fatal(err)
	}
}

func TestServicePayloadsAndReplacesAreStrict(t *testing.T) {
	def := testServiceExtension()
	def.Manifest.Capabilities = append(def.Manifest.Capabilities, "other.lib/v1")
	def.Manifest.Replaces = []string{"other.lib/v1"}
	if err := CheckCoreCapabilities(def.Manifest); err == nil || !strings.Contains(err.Error(), "not a core capability") {
		t.Fatalf("replaces of a non-core capability: %v", err)
	}
	reg, err := extension.New(testServiceExtension())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{`[1,2]`, `1`, `null`} {
		if reg.ValidateService(extension.ServiceOperation{Name: "example.steps/v1", Payload: payload}) == nil {
			t.Errorf("payload %s accepted", payload)
		}
	}
	if reg.AcceptService(extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":1}`}, `[1]`) == nil {
		t.Error("array result accepted")
	}
}

func TestServiceExtensionRequiresExplicitAction(t *testing.T) {
	fileDef := testFileExtension()
	fileDef.RequiresExplicitAction = func(extension.ServiceOperation) bool { return true }
	if _, err := extension.New(fileDef); err == nil {
		t.Fatal("file extension with RequiresExplicitAction was accepted")
	}
	def := testServiceExtension()
	def.RequiresExplicitAction = func(op extension.ServiceOperation) bool { return strings.Contains(op.Payload, `"days":7`) }
	svc := &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":7}`}}
	app, err := NewWithExtensions("/", []extension.Definition{def}, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Steps", Text: "Count steps.", Actions: []Action{{ID: "go", Label: "Go"}}}, nil
		},
		Actions:  map[string]Handle{"go": func(context.Context, Request) (Result, error) { return Result{Service: svc}, nil }},
		Services: map[string]ServiceRespond{"steps": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil }},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, "example.steps/v1": SupportAvailable}}})
	opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
	if conn.Error != nil || opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open failed: %+v %+v", conn, opened)
	}
	rt.mu.Lock()
	session := rt.sessions[opened.Instance]
	rt.mu.Unlock()
	rev := uint64(1)
	for name, rec := range map[string]*runtimeAction{
		"continuation": {sourceAction: "go", resolves: "prev-service", response: Response{Version: 1, Service: svc}},
		"file-drop":    {sourceAction: "go", dropRevision: &rev, response: Response{Version: 1, Service: svc}},
	} {
		t.Run(name, func(t *testing.T) {
			reply := Reply{Response: &Response{Version: 1}}
			session.mu.Lock()
			rt.presentService(context.Background(), session, rec, Command{Revision: 1}, &reply)
			session.mu.Unlock()
			assertRefusedCode(t, reply, "invalid_request", name)
		})
	}
}
