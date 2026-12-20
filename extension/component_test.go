package extension_test

import (
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func componentDefinition() extension.Definition {
	manifest := extension.Manifest{Name: "example.text/v1", API: extension.APIVersion, Kind: extension.ComponentKind, Capabilities: []string{"example.text/v1"}, IOS: extension.IOS{Factory: "ExampleTextComponent", Sources: []string{"Text.swift"}}, WebView: extension.WebView{Script: "text.js"}}
	encoded, _ := json.Marshal(manifest)
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{
		extension.ManifestName: {Data: encoded}, "Text.swift": {Data: []byte("import UIKit")}, "text.js": {Data: []byte("/* compiled test fixture */")},
	}, ValidateComponent: func(component extension.Component) error {
		var payload struct {
			Text string `json:"text"`
		}
		return extension.DecodeComponent(component.Payload, &payload)
	}}
}

func TestRenderingRegistrationAndBounds(t *testing.T) {
	definition := componentDefinition()
	registry, err := extension.New(definition)
	if err != nil {
		t.Fatal(err)
	}
	valid := extension.Component{
		ID:           "message",
		Name:         definition.Manifest.Name,
		Payload:      `{"text":"Hello"}`,
		Destinations: map[string]string{"detail": "/detail"},
		Actions:      map[string]string{"leave": "leave_call"},
	}
	if err := registry.ValidateComponent(valid); err != nil {
		t.Fatal(err)
	}
	exactActions := make(map[string]string, 200)
	for i := range 200 {
		exactActions["act."+strings.Repeat("a", i%5+1)+"_"+string(rune('a'+(i/26)%26))+string(rune('a'+i%26))] = "run"
	}
	// Ensure exact 200 distinct keys.
	exactActions = make(map[string]string, 200)
	for i := range 200 {
		exactActions[strings.Join([]string{"act", string(rune('0' + i/100)), string(rune('0' + (i/10)%10)), string(rune('0' + i%10))}, ".")] = "run"
	}
	atLimit := valid
	atLimit.Destinations = nil
	atLimit.Actions = exactActions
	if err := registry.ValidateComponent(atLimit); err != nil {
		t.Fatalf("200 actions rejected: %v", err)
	}
	tooManyActions := make(map[string]string, 201)
	for k, v := range exactActions {
		tooManyActions[k] = v
	}
	tooManyActions["act.extra"] = "run"
	for _, change := range []func(*extension.Component){
		func(component *extension.Component) { component.ID = "../bad" },
		func(component *extension.Component) { component.Name = "missing/v1" },
		func(component *extension.Component) { component.Payload = `{"text":"ok","html":"<script>"}` },
		func(component *extension.Component) { component.Payload += ` {}` },
		func(component *extension.Component) {
			component.Payload = strings.Repeat("x", extension.MaxComponentPayload+1)
		},
		func(component *extension.Component) { component.Destinations = map[string]string{"../bad": "/detail"} },
		func(component *extension.Component) { component.Actions = map[string]string{"../bad": "leave_call"} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": ""} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": "../bad"} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": "bad action"} },
		func(component *extension.Component) {
			component.Actions = map[string]string{"leave": strings.Repeat("a", 129)}
		},
		func(component *extension.Component) { component.Actions = map[string]string{"detail": "leave_call"} },
		func(component *extension.Component) { component.Actions = tooManyActions },
	} {
		candidate := valid
		change(&candidate)
		if err := registry.ValidateComponent(candidate); err == nil {
			t.Fatal("invalid rendering component accepted")
		}
	}
	if _, err := registry.Validate(extension.FileOperation{Name: valid.Name, Payload: valid.Payload}); err == nil {
		t.Fatal("component dispatched as file acquisition")
	}
	definition.ValidateComponent = nil
	if _, err := extension.New(definition); err == nil {
		t.Fatal("component without validator accepted")
	}
}

func TestRenderingManifestRequiresDistinctCapabilityAndKind(t *testing.T) {
	for _, change := range []func(*extension.Manifest){
		func(manifest *extension.Manifest) { manifest.Kind = "unknown" },
		func(manifest *extension.Manifest) { manifest.Capabilities = []string{"files/v1"} },
		func(manifest *extension.Manifest) { manifest.Capabilities = append(manifest.Capabilities, "other/v1") },
	} {
		manifest := componentDefinition().Manifest
		change(&manifest)
		if err := manifest.Validate(); err == nil {
			t.Fatal("invalid rendering manifest accepted")
		}
	}
}
