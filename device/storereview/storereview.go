// Package storereview describes explicit requests to hand off an app review
// flow for the running application to the operating system or app store.
package storereview

import "errors"

// RequestReview is the operation advertised under store-review/v1.
const RequestReview = "request"

// Request asks the host to hand off a review request for the running
// application to the platform's store provider. It carries no target package
// name or external URL so the host always resolves the running app's own
// store listing or review flow.
type Request struct {
	Operation string `json:"operation"`
}

// Result reports the observed handoff outcome for a completed review request.
//
// HandedOff being true means only that the operating system or store provider
// accepted the handoff. It never proves that the OS displayed a review prompt
// (platform throttling or store policy may suppress prompts) or that the user
// wrote or submitted a review.
type Result struct {
	HandedOff bool `json:"handedOff"`
}

// Validate checks that the request names the supported review operation.
func (request Request) Validate() error {
	if request.Operation != RequestReview {
		return errors.New("storereview: only request is supported")
	}
	return nil
}

// Accept checks a completed store-review handoff result against the request.
// Non-completed outcomes must not carry a Result payload; nativeui enforces
// that separately on ServiceResult.
func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if !result.HandedOff {
		return errors.New("storereview: completed outcome requires handoff confirmation")
	}
	return nil
}
