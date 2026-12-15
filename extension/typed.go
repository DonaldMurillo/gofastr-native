package extension

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
)

// Validator is implemented by request, result and props types that check
// their own values. The typed helpers call Validate after decoding and before
// encoding.
type Validator interface {
	Validate() error
}

// validate calls value's Validate method, on the value or its address.
func validate[T any](value *T) error {
	if validator, ok := any(*value).(Validator); ok {
		return validator.Validate()
	}
	if validator, ok := any(value).(Validator); ok {
		return validator.Validate()
	}
	return nil
}

// manifestFrom reads and validates the manifest embedded in assets.
func manifestFrom(assets fs.ReadFileFS, kind Kind) (Manifest, error) {
	if assets == nil {
		return Manifest{}, errors.New("extension: typed helper needs the library's embedded assets")
	}
	content, err := assets.ReadFile(ManifestName)
	if err != nil {
		return Manifest{}, fmt.Errorf("extension: read %s: %w", ManifestName, err)
	}
	manifest, err := ParseManifest(content)
	if err != nil {
		return Manifest{}, err
	}
	if manifest.Kind != kind {
		return Manifest{}, fmt.Errorf("extension: %s is a %s extension, not %s", manifest.Name, manifest.EffectiveKind(), kind)
	}
	return manifest, nil
}

// TypedService joins a service extension's manifest to Go request and result
// types. It builds the Definition that nativeui.NewWithExtensions registers,
// encodes requests into ServiceOperation values and strictly decodes results,
// so a library does not repeat JSON and bounds handling.
//
// Req and Res are ordinary JSON structs. When either implements Validator,
// its Validate method runs whenever a value is encoded or decoded.
//
//	//go:embed gofastr-native.extension.json Badge.swift Badge.kt
//	var assets embed.FS
//
//	var Service = extension.MustTypedService[Request, Result](assets)
//
//	func Definition() extension.Definition { return Service.Definition() }
//
// Set the optional hooks before calling Definition.
type TypedService[Req, Res any] struct {
	manifest Manifest
	assets   fs.ReadFileFS
	// Accept checks a decoded result against the request that produced it.
	Accept func(Req, Res) error
	// ExplicitAction reports whether a request must come from a direct user
	// action on the screen, as Definition.RequiresExplicitAction.
	ExplicitAction func(Req) bool
}

// NewTypedService reads the service manifest from the library's embedded
// assets. The manifest must declare kind "service" and list its own name as a
// capability.
func NewTypedService[Req, Res any](assets fs.ReadFileFS) (*TypedService[Req, Res], error) {
	manifest, err := manifestFrom(assets, ServiceKind)
	if err != nil {
		return nil, err
	}
	if !manifest.OffersService() {
		return nil, fmt.Errorf("extension: %s must list its own name as a capability to take typed requests", manifest.Name)
	}
	return &TypedService[Req, Res]{manifest: manifest, assets: assets}, nil
}

// MustTypedService is NewTypedService for package-level variables. It panics
// when the embedded manifest is invalid, which a library's own tests catch.
func MustTypedService[Req, Res any](assets fs.ReadFileFS) *TypedService[Req, Res] {
	service, err := NewTypedService[Req, Res](assets)
	if err != nil {
		panic(err)
	}
	return service
}

// Name is the versioned extension identity from the manifest.
func (service *TypedService[Req, Res]) Name() string { return service.manifest.Name }

// Definition returns the compiled extension definition with the typed
// validators installed.
func (service *TypedService[Req, Res]) Definition() Definition {
	definition := Definition{
		Manifest: cloneManifest(service.manifest),
		Assets:   service.assets,
		ValidateService: func(operation ServiceOperation) error {
			_, err := service.DecodeRequest(operation)
			return err
		},
		AcceptService: func(operation ServiceOperation, result string) error {
			request, err := service.DecodeRequest(operation)
			if err != nil {
				return err
			}
			decoded, err := service.DecodeResult(result)
			if err != nil {
				return err
			}
			if service.Accept != nil {
				return service.Accept(request, decoded)
			}
			return nil
		},
	}
	if explicit := service.ExplicitAction; explicit != nil {
		definition.RequiresExplicitAction = func(operation ServiceOperation) bool {
			request, err := service.DecodeRequest(operation)
			return err == nil && explicit(request)
		}
	}
	return definition
}

// Operation validates request and encodes it for
// nativeui.ServiceRequest.Extension.
func (service *TypedService[Req, Res]) Operation(request Req) (*ServiceOperation, error) {
	if err := validate(&request); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("extension: encode %s request: %w", service.manifest.Name, err)
	}
	if len(payload) > MaxPayload || !jsonObject(string(payload)) {
		return nil, fmt.Errorf("extension: %s request must encode as a JSON object of at most %d bytes", service.manifest.Name, MaxPayload)
	}
	return &ServiceOperation{Name: service.manifest.Name, Payload: string(payload)}, nil
}

// DecodeRequest strictly decodes and validates an operation's payload.
func (service *TypedService[Req, Res]) DecodeRequest(operation ServiceOperation) (Req, error) {
	var request Req
	if operation.Name != service.manifest.Name {
		return request, fmt.Errorf("extension: operation %q is not %s", operation.Name, service.manifest.Name)
	}
	if err := Decode(operation.Payload, &request); err != nil {
		return request, fmt.Errorf("extension: invalid %s request: %w", service.manifest.Name, err)
	}
	return request, validate(&request)
}

// DecodeResult strictly decodes and validates a completed result, such as
// nativeui.ServiceResult.Extension.
func (service *TypedService[Req, Res]) DecodeResult(result string) (Res, error) {
	var decoded Res
	if err := DecodeResult(result, &decoded); err != nil {
		return decoded, fmt.Errorf("extension: invalid %s result: %w", service.manifest.Name, err)
	}
	return decoded, validate(&decoded)
}

// TypedComponent joins a component extension's manifest to a Go props type.
// It builds Component snapshots and the Definition whose ValidateComponent
// strictly decodes and validates the props.
//
//	var Badge = extension.MustTypedComponent[Props](assets)
//
//	func Definition() extension.Definition { return Badge.Definition() }
//
//	component, err := Badge.Component("badge", Props{Count: 3}, nil)
type TypedComponent[Props any] struct {
	manifest Manifest
	assets   fs.ReadFileFS
}

// NewTypedComponent reads the component manifest from the library's
// embedded assets.
func NewTypedComponent[Props any](assets fs.ReadFileFS) (*TypedComponent[Props], error) {
	manifest, err := manifestFrom(assets, ComponentKind)
	if err != nil {
		return nil, err
	}
	return &TypedComponent[Props]{manifest: manifest, assets: assets}, nil
}

// MustTypedComponent is NewTypedComponent for package-level variables.
func MustTypedComponent[Props any](assets fs.ReadFileFS) *TypedComponent[Props] {
	component, err := NewTypedComponent[Props](assets)
	if err != nil {
		panic(err)
	}
	return component
}

// Name is the versioned extension identity from the manifest.
func (component *TypedComponent[Props]) Name() string { return component.manifest.Name }

// Definition returns the compiled extension definition with props
// validation installed.
func (component *TypedComponent[Props]) Definition() Definition {
	return Definition{
		Manifest: cloneManifest(component.manifest),
		Assets:   component.assets,
		ValidateComponent: func(snapshot Component) error {
			_, err := component.DecodeProps(snapshot)
			return err
		},
	}
}

// Component validates props and builds a keyed snapshot. destinations maps
// the event keys the native adapter emits to Go routes; it may be nil.
func (component *TypedComponent[Props]) Component(id string, props Props, destinations map[string]string) (Component, error) {
	if err := validate(&props); err != nil {
		return Component{}, err
	}
	payload, err := json.Marshal(props)
	if err != nil {
		return Component{}, fmt.Errorf("extension: encode %s props: %w", component.manifest.Name, err)
	}
	if len(payload) > MaxComponentPayload {
		return Component{}, fmt.Errorf("extension: %s props exceed %d bytes", component.manifest.Name, MaxComponentPayload)
	}
	return Component{ID: id, Name: component.manifest.Name, Payload: string(payload), Destinations: maps.Clone(destinations)}, nil
}

// DecodeProps strictly decodes and validates a snapshot's payload.
func (component *TypedComponent[Props]) DecodeProps(snapshot Component) (Props, error) {
	var props Props
	if snapshot.Name != component.manifest.Name {
		return props, fmt.Errorf("extension: component %q is not %s", snapshot.Name, component.manifest.Name)
	}
	if err := DecodeComponent(snapshot.Payload, &props); err != nil {
		return props, fmt.Errorf("extension: invalid %s props: %w", component.manifest.Name, err)
	}
	return props, validate(&props)
}

// cloneManifest copies the manifest's slices and maps so a Definition never
// shares them with the helper.
func cloneManifest(manifest Manifest) Manifest {
	content, err := json.Marshal(manifest)
	if err != nil {
		return manifest
	}
	var copied Manifest
	if json.Unmarshal(content, &copied) != nil {
		return manifest
	}
	return copied
}
