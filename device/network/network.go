// Package network defines observations of the active network.
package network

import "errors"

const Status = "status"

// Observe identifies network change subscription support in renderer contracts.
// Use nativeui.AppEvents to subscribe. A one-shot Request uses Status.
const Observe = "observe"

type Request struct {
	Operation string `json:"operation"`
}

type Result struct {
	Connected bool   `json:"connected"`
	Transport string `json:"transport"`
	Metered   bool   `json:"metered"`
	Validated bool   `json:"validated"`
	// ValidationUnknown distinguishes an unobservable internet validation
	// status from a provider reporting that a usable path was not validated.
	ValidationUnknown bool `json:"validationUnknown,omitempty"`
}

func (request Request) Validate() error {
	if request.Operation != Status {
		return errors.New("network: only status is supported")
	}
	return nil
}

func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	switch result.Transport {
	case "wifi", "cellular", "ethernet", "vpn", "other", "none":
	default:
		return errors.New("network: unknown transport")
	}
	if result.Connected == (result.Transport == "none") ||
		!result.Connected && (result.Metered || result.Validated || result.ValidationUnknown) ||
		result.Validated && result.ValidationUnknown {
		return errors.New("network: inconsistent connection status")
	}
	return nil
}
