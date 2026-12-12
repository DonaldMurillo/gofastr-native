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
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{extension.ManifestName: &fstest.MapFile{Data: content}, "Adapter.swift": &fstest.MapFile{Data: []byte("import UIKit")}, "adapter.js": &fstest.MapFile{Data: []byte("(() => {})();")}},
		Validate: func(operation extension.FileOperation) (string, error) {
			var request struct {
				Title string `json:"title"`
			}
			if err := extension.Decode(operation.Payload, &request); err != nil {
				return "", err
			}
			if request.Title == "" {
				return "", errors.New("title required")
			}
			return "example.document/v1", nil
		}, Accept: func(_ extension.FileOperation, document files.Document) error {
			if document.MediaType != "text/plain" {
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
			operation := &extension.FileOperation{Name: "example.document/v1", Payload: `{"title":"Import document"}`}
			route := Route{Path: "/documents", Screen: func(context.Context, Request) (Screen, error) {
				return Screen{Title: "Documents", Text: "Import", Actions: []Action{{ID: "import", Label: "Import"}}, Requires: []Requirement{{Capability: "example.document/v1"}}}, nil
			},
				Actions: map[string]Handle{"import": func(context.Context, Request) (Result, error) {
					return Result{Files: &FileRequest{ID: "attach", Commit: true, Extension: operation}}, nil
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
			runtime, _ := NewRuntime(app, RuntimeOptions{})
			hello := Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, "example.document/v1": SupportAvailable}}
			if _, err := Negotiate(hello); err == nil {
				t.Fatal("standalone negotiation accepted unregistered capability")
			}
			connected := presentationCommand(t, runtime, Command{Kind: "hello", Hello: &hello})
			if connected.Error != nil {
				t.Fatal(connected.Error)
			}
			opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/documents"})
			if opened.Error != nil {
				t.Fatal(opened.Error)
			}
			start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "import-1", Action: "import"}
			presentationCommand(t, runtime, start)
			start.Kind = "complete"
			shown := presentationCommand(t, runtime, start)
			if shown.Error != nil || shown.FileID == "" {
				t.Fatalf("extension not issued: %+v", shown)
			}
			operation.Payload = `{"title":"Mutated after issuance"}`
			if shown.Response.Files.Extension.Payload != `{"title":"Import document"}` {
				t.Fatal("request was not frozen")
			}
			finish := Command{Kind: "file-result", Connection: connected.Connection, Instance: opened.Instance, RequestID: "result-1", FileID: shown.FileID, FileResult: &FileResult{Status: EffectCompleted, File: &files.Document{Name: "image.jpg", MediaType: "image/jpeg", Data: []byte("no")}}}
			if reply := presentationCommand(t, runtime, finish); reply.Error == nil || reply.Error.Code != "validation" {
				t.Fatal("invalid extension result admitted")
			}
			finish.FileResult.File = &files.Document{Name: "document.txt", MediaType: "text/plain", Data: []byte("content")}
			presentationCommand(t, runtime, finish)
			finish.Kind = "complete"
			settled := presentationCommand(t, runtime, finish)
			if unknown && (settled.Error == nil || settled.Error.Code != "unknown") {
				t.Fatalf("unknown outcome lost: %+v", settled)
			}
			if !unknown && (settled.Error != nil || settled.Response.Announcement != "Attached") {
				t.Fatalf("completion lost: %+v", settled)
			}
			finish.Kind = "file-result"
			presentationCommand(t, runtime, finish)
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
	type reading struct {
		Steps int `json:"steps"`
	}
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{extension.ManifestName: &fstest.MapFile{Data: content}, "StepsFactory.java": &fstest.MapFile{Data: []byte("package com.example.steps;")}, "steps.js": &fstest.MapFile{Data: []byte("(() => {})();")}},
		ValidateService: func(operation extension.ServiceOperation) error {
			var request struct {
				Days int `json:"days"`
			}
			if err := extension.Decode(operation.Payload, &request); err != nil {
				return err
			}
			if request.Days < 1 || request.Days > 7 {
				return errors.New("days must be 1 to 7")
			}
			return nil
		},
		AcceptService: func(_ extension.ServiceOperation, result string) error {
			var value reading
			if err := extension.DecodeResult(result, &value); err != nil {
				return err
			}
			if value.Steps < 0 {
				return errors.New("negative steps")
			}
			return nil
		},
	}
}

func TestServiceExtensionThroughCommandBoundary(t *testing.T) {
	var observed []ServiceResult
	route := Route{Path: "/steps", Screen: func(context.Context, Request) (Screen, error) {
		return Screen{Title: "Steps", Text: "Count", Actions: []Action{{ID: "count", Label: "Count"}}}, nil
	},
		Actions: map[string]Handle{"count": func(_ context.Context, request Request) (Result, error) {
			payload := `{"days":3}`
			if request.Values["days"] != "" {
				payload = `{"days":` + request.Values["days"] + `}`
			}
			return Result{Service: &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: payload}}}, nil
		}},
		Services: map[string]ServiceRespond{"steps": func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
			observed = append(observed, result)
			return Result{Announcement: string(result.Status)}, nil
		}},
	}
	app, err := NewWithExtensions("/steps", []extension.Definition{testServiceExtension()}, route)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Dispatch(context.Background(), "/steps", "count", map[string]string{"days": "30"}); err == nil {
		t.Fatal("service request outside the library policy was issued")
	}
	plain, _ := New("/steps", route)
	if _, err := plain.Dispatch(context.Background(), "/steps", "count", nil); err == nil {
		t.Fatal("unregistered service extension issued")
	}
	runtime, _ := NewRuntime(app, RuntimeOptions{})
	hello := Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, "example.steps/v1": SupportAvailable}}
	connected := presentationCommand(t, runtime, Command{Kind: "hello", Hello: &hello})
	if connected.Error != nil {
		t.Fatal(connected.Error)
	}
	opened := presentationCommand(t, runtime, Command{Kind: "open", Connection: connected.Connection, Route: "/steps"})
	start := Command{Kind: "action", Connection: connected.Connection, Instance: opened.Instance, RequestID: "count-1", Action: "count"}
	presentationCommand(t, runtime, start)
	start.Kind = "complete"
	shown := presentationCommand(t, runtime, start)
	if shown.Error != nil || shown.ServiceID == "" || shown.Response.Service.Extension == nil || shown.Response.Service.Extension.Payload != `{"days":3}` {
		t.Fatalf("service extension not issued: %+v", shown)
	}
	finish := Command{Kind: "service-result", Connection: connected.Connection, Instance: opened.Instance, RequestID: "result-1", ServiceID: shown.ServiceID}
	for _, invalid := range []ServiceResult{
		{Status: EffectCompleted},
		{Status: EffectCompleted, Extension: `{"steps":-1}`},
		{Status: EffectCompleted, Extension: `{"steps":1,"extra":true}`},
		{Status: EffectCancelled, Extension: `{"steps":1}`},
	} {
		finish.ServiceResult = &invalid
		if reply := presentationCommand(t, runtime, finish); reply.Error == nil || reply.Error.Code != "validation" {
			t.Fatalf("invalid result %+v admitted: %+v", invalid, reply)
		}
	}
	finish.ServiceResult = &ServiceResult{Status: EffectCompleted, Extension: `{"steps":4210}`}
	presentationCommand(t, runtime, finish)
	finish.Kind = "complete"
	settled := presentationCommand(t, runtime, finish)
	if settled.Error != nil || settled.Response.Announcement != "completed" || len(observed) != 1 || observed[0].Extension != `{"steps":4210}` {
		t.Fatalf("service result lost: %+v %+v", settled, observed)
	}
}

func TestCoreCapabilitiesNeedReplaces(t *testing.T) {
	definition := testFileExtension()
	definition.Manifest.Capabilities = []string{"example.document/v1", "scanner/v1"}
	if err := CheckCoreCapabilities(definition.Manifest); err == nil {
		t.Fatal("a file extension served scanner/v1")
	}
	definition.Manifest.Capabilities = []string{"example.document/v1", "photos/v1"}
	if err := CheckCoreCapabilities(definition.Manifest); err == nil || !strings.Contains(err.Error(), "replaces") {
		t.Fatalf("photos/v1 without replaces: %v", err)
	}
	definition.Manifest.Replaces = []string{"photos/v1"}
	if err := CheckCoreCapabilities(definition.Manifest); err != nil {
		t.Fatal(err)
	}
}

func TestServicePayloadsAndReplacesAreStrict(t *testing.T) {
	definition := testServiceExtension()
	definition.Manifest.Capabilities = append(definition.Manifest.Capabilities, "other.lib/v1")
	definition.Manifest.Replaces = []string{"other.lib/v1"}
	if err := CheckCoreCapabilities(definition.Manifest); err == nil || !strings.Contains(err.Error(), "not a core capability") {
		t.Fatalf("replaces of a non-core capability: %v", err)
	}
	registry, err := extension.New(testServiceExtension())
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{`[1,2]`, `1`, `null`} {
		if err := registry.ValidateService(extension.ServiceOperation{Name: "example.steps/v1", Payload: payload}); err == nil {
			t.Errorf("payload %s accepted", payload)
		}
	}
	if err := registry.AcceptService(extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":1}`}, `[1]`); err == nil {
		t.Error("array result accepted")
	}
}

func TestServiceExtensionRequiresExplicitAction(t *testing.T) {
	// Non-service extensions must not declare RequiresExplicitAction.
	fileDef := testFileExtension()
	fileDef.RequiresExplicitAction = func(extension.ServiceOperation) bool { return true }
	if _, err := extension.New(fileDef); err == nil {
		t.Fatal("file extension with RequiresExplicitAction was accepted")
	}

	def := testServiceExtension()
	def.RequiresExplicitAction = func(op extension.ServiceOperation) bool {
		return strings.Contains(op.Payload, `"days":7`)
	}
	app, err := NewWithExtensions("/", []extension.Definition{def}, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Steps", Text: "Count steps.", Actions: []Action{{ID: "go", Label: "Go"}}}, nil
		},
		Actions: map[string]Handle{
			"go": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":7}`}}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"steps": func(context.Context, Request, ServiceResult) (Result, error) { return Result{}, nil },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	conn := presentationCommand(t, rt, Command{Kind: "hello", Hello: &Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
			"example.steps/v1":   SupportAvailable,
		},
	}})
	if conn.Error != nil {
		t.Fatalf("hello failed: %+v", conn.Error)
	}
	opened := presentationCommand(t, rt, Command{Kind: "open", Connection: conn.Connection, Route: "/"})
	if opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open failed: %+v", opened)
	}
	rt.mu.Lock()
	session := rt.sessions[opened.Instance]
	rt.mu.Unlock()

	rev := uint64(1)
	for name, record := range map[string]*runtimeAction{
		"continuation": {
			sourceAction: "go",
			resolves:     "prev-service",
			response:     Response{Version: 1, Service: &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":7}`}}},
		},
		"file-drop": {
			sourceAction: "go",
			dropRevision: &rev,
			response:     Response{Version: 1, Service: &ServiceRequest{ID: "steps", Extension: &extension.ServiceOperation{Name: "example.steps/v1", Payload: `{"days":7}`}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			reply := Reply{Response: &Response{Version: 1}}
			session.mu.Lock()
			rt.presentService(context.Background(), session, record, Command{Revision: 1}, &reply)
			session.mu.Unlock()
			if reply.Error == nil || reply.Error.Code != "invalid_request" {
				t.Fatalf("%s: expected invalid_request, got %+v", name, reply)
			}
			if reply.ServiceID != "" {
				t.Fatalf("%s: refused operation emitted ServiceID %q", name, reply.ServiceID)
			}
		})
	}
}
