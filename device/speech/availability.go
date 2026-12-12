package speech

import (
	"errors"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type Permission string
type Availability string

var providerTag = regexp.MustCompile(`^[A-Za-z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)

const (
	NotRequired  Permission   = "notRequired"
	Undetermined Permission   = "undetermined"
	NotGranted   Permission   = "notGranted"
	Denied       Permission   = "denied"
	Granted      Permission   = "granted"
	Available    Availability = "available"
	Unavailable  Availability = "unavailable"
	Unknown      Availability = "unknown"
)

type Capabilities struct {
	Provider                   string       `json:"provider"`
	Configured                 bool         `json:"configured"`
	Microphone                 Permission   `json:"microphone"`
	Recognition                Permission   `json:"recognition"`
	ProviderAvailable          bool         `json:"providerAvailable"`
	Language                   Availability `json:"language"`
	OnDevice                   Availability `json:"onDevice"`
	SupportedLanguages         []string     `json:"supportedLanguages,omitempty"`
	InstalledOnDeviceLanguages []string     `json:"installedOnDeviceLanguages,omitempty"`
}

func (request Request) AcceptCapabilities(result *Capabilities) error {
	if request.IsStatus() != (result != nil) {
		return errors.New("speech: expected capabilities only for status")
	}
	if result == nil {
		return nil
	}
	if !uitext.Plain(result.Provider, 128) || strings.TrimSpace(result.Provider) == "" {
		return errors.New("speech: invalid provider")
	}
	for _, permission := range []Permission{result.Microphone, result.Recognition} {
		switch permission {
		case NotRequired, Undetermined, NotGranted, Denied, Granted:
		default:
			return errors.New("speech: invalid permission")
		}
	}
	if request.Operation == SynthesisStatus && (result.Microphone != NotRequired || result.Recognition != NotRequired) ||
		request.Operation == RecognitionStatus && result.Microphone == NotRequired {
		return errors.New("speech: unrelated permissions")
	}
	for _, state := range []Availability{result.Language, result.OnDevice} {
		if state != Available && state != Unavailable && state != Unknown {
			return errors.New("speech: invalid availability")
		}
	}
	if result.OnDevice == Available && (!result.ProviderAvailable || result.Language == Unavailable) {
		return errors.New("speech: inconsistent on-device support")
	}
	for _, tags := range [][]string{result.SupportedLanguages, result.InstalledOnDeviceLanguages} {
		if len(tags) > 512 {
			return errors.New("speech: too many languages")
		}
		seen := make(map[string]bool, len(tags))
		for _, tag := range tags {
			key := strings.ToLower(tag)
			if len(tag) > 64 || seen[key] || !providerTag.MatchString(tag) {
				return errors.New("speech: invalid or duplicate language")
			}
			seen[key] = true
		}
	}
	return nil
}
