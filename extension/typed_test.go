package extension_test

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

type scanRequest struct {
	Prompt string `json:"prompt"`
	Retry  bool   `json:"retry,omitempty"`
}

func (request scanRequest) Validate() error {
	if request.Prompt == "" {
		return errors.New("scan: prompt is required")
	}
	return nil
}

type scanResult struct {
	Code string `json:"code"`
}

// Validate has a pointer receiver to check that both receiver kinds work.
func (result *scanResult) Validate() error {
	if result.Code == "" {
		return errors.New("scan: code is required")
	}
	return nil
}

const scanManifest = `{"name":"example.scan/v1","api":2,"kind":"service","capabilities":["example.scan/v1"],"android":{"factory":"com.example.scan.ScanFactory","sources":["ScanFactory.kt"]}}`

func scanAssets(manifest string) fstest.MapFS {
	return fstest.MapFS{extension.ManifestName: {Data: []byte(manifest)}, "ScanFactory.kt": {Data: []byte("class ScanFactory\n")}}
}

func TestTypedServiceRoundTripAndRegistration(t *testing.T) {
	service := extension.MustTypedService[scanRequest, scanResult](scanAssets(scanManifest))
	service.ExplicitAction = func(request scanRequest) bool { return !request.Retry }
	service.Accept = func(request scanRequest, result scanResult) error {
		if request.Retry && result.Code == "stale" {
			return errors.New("scan: stale retry")
		}
		return nil
	}
	if service.Name() != "example.scan/v1" {
		t.Fatalf("Name = %q", service.Name())
	}
	operation, err := service.Operation(scanRequest{Prompt: "Scan the label"})
	if err != nil {
		t.Fatal(err)
	}
	if operation.Name != "example.scan/v1" || operation.Payload != `{"prompt":"Scan the label"}` {
		t.Fatalf("operation = %+v", operation)
	}
	if _, err := service.Operation(scanRequest{}); err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Fatalf("Operation accepted an invalid request: %v", err)
	}
	registry, err := extension.New(service.Definition())
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateService(*operation); err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "example.scan/v1", Payload: `{"prompt":"x","extra":1}`}); err == nil {
		t.Fatal("ValidateService accepted an unknown field")
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "example.scan/v1", Payload: `{"prompt":""}`}); err == nil {
		t.Fatal("ValidateService skipped Validate")
	}
	if err := registry.AcceptService(*operation, `{"code":"A1"}`); err != nil {
		t.Fatal(err)
	}
	if err := registry.AcceptService(*operation, `{"code":""}`); err == nil {
		t.Fatal("AcceptService skipped the pointer-receiver Validate")
	}
	retry, _ := service.Operation(scanRequest{Prompt: "again", Retry: true})
	if err := registry.AcceptService(*retry, `{"code":"stale"}`); err == nil {
		t.Fatal("AcceptService skipped the Accept hook")
	}
	if !registry.RequiresExplicitAction(*operation) || registry.RequiresExplicitAction(*retry) {
		t.Fatal("RequiresExplicitAction does not follow the typed hook")
	}
	result, err := service.DecodeResult(`{"code":"B2"}`)
	if err != nil || result.Code != "B2" {
		t.Fatalf("DecodeResult = %+v, %v", result, err)
	}
	if _, err := service.DecodeResult(`{"code":"B2"} {}`); err == nil {
		t.Fatal("DecodeResult accepted trailing JSON")
	}
	if _, err := service.DecodeRequest(extension.ServiceOperation{Name: "example.other/v1", Payload: operation.Payload}); err == nil {
		t.Fatal("DecodeRequest accepted another extension's operation")
	}
	big := scanRequest{Prompt: strings.Repeat("x", extension.MaxPayload)}
	if _, err := service.Operation(big); err == nil {
		t.Fatal("Operation accepted an oversized payload")
	}
}

func TestTypedServiceRejectsWrongManifests(t *testing.T) {
	for name, assets := range map[string]fstest.MapFS{
		"missing manifest":   {},
		"component manifest": scanAssets(strings.Replace(scanManifest, `"service"`, `"component"`, 1)),
		"replacement only":   scanAssets(strings.Replace(scanManifest, `"capabilities":["example.scan/v1"]`, `"capabilities":["scanner/v1"],"replaces":["scanner/v1"]`, 1)),
		"invalid manifest":   scanAssets(`{"name":"bad"}`),
	} {
		if _, err := extension.NewTypedService[scanRequest, scanResult](assets); err == nil {
			t.Errorf("%s: NewTypedService succeeded", name)
		}
	}
	if _, err := extension.NewTypedService[scanRequest, scanResult](nil); err == nil {
		t.Error("NewTypedService accepted nil assets")
	}
	defer func() {
		if recover() == nil {
			t.Error("MustTypedService did not panic")
		}
	}()
	extension.MustTypedService[scanRequest, scanResult](fstest.MapFS{})
}

type badgeProps struct {
	Count int    `json:"count"`
	Label string `json:"label,omitempty"`
}

func (props badgeProps) Validate() error {
	if props.Count < 0 {
		return errors.New("badge: count must not be negative")
	}
	return nil
}

func TestTypedComponentBuildsAndValidatesSnapshots(t *testing.T) {
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"Badge","sources":["Badge.swift"]}}`
	badge := extension.MustTypedComponent[badgeProps](fstest.MapFS{extension.ManifestName: {Data: []byte(manifest)}, "Badge.swift": {Data: []byte("enum Badge {}\n")}})
	destinations := map[string]string{"open": "/inbox"}
	component, err := badge.Component("badge", badgeProps{Count: 3}, destinations)
	if err != nil {
		t.Fatal(err)
	}
	destinations["open"] = "/changed"
	if component.Name != "example.badge/v1" || component.Payload != `{"count":3}` || component.Destinations["open"] != "/inbox" {
		t.Fatalf("component = %+v", component)
	}
	if _, err := badge.Component("badge", badgeProps{Count: -1}, nil); err == nil {
		t.Fatal("Component accepted invalid props")
	}
	registry, err := extension.New(badge.Definition())
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateComponent(component); err != nil {
		t.Fatal(err)
	}
	component.Payload = `{"count":-2}`
	if err := registry.ValidateComponent(component); err == nil {
		t.Fatal("ValidateComponent skipped Validate")
	}
	component.Payload = `{"count":1,"unknown":true}`
	if err := registry.ValidateComponent(component); err == nil {
		t.Fatal("ValidateComponent accepted an unknown field")
	}
	props, err := badge.DecodeProps(extension.Component{ID: "b", Name: "example.badge/v1", Payload: `{"count":2,"label":"New"}`})
	if err != nil || props.Count != 2 || props.Label != "New" {
		t.Fatalf("DecodeProps = %+v, %v", props, err)
	}
	if _, err := extension.NewTypedComponent[badgeProps](scanAssets(scanManifest)); err == nil {
		t.Fatal("NewTypedComponent accepted a service manifest")
	}
}
