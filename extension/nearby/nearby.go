// Package nearby provides a compiled bounded local-network peer discovery and
// advertisement service extension backed by DNS-SD / mDNS: Android NsdManager
// and, on iOS, NetServiceBrowser and NetService. Peers on either platform
// find each other because both speak the same protocol.
//
// On iOS the app's Info.plist needs NSLocalNetworkUsageDescription and must
// list every service type in NSBonjourServices (for "_gofastr._tcp." the
// entry is "_gofastr._tcp"). Without them the capability reports
// unavailable, and a request for an undeclared type settles as unsupported.
// An iOS advertisement ends on stop-advertise, a newer advertisement, or the
// app leaving the foreground; Android also ends it when the initiating screen
// goes away.
//
// Register Definition with nativeui.NewWithExtensions and issue operations
// through Service and nativeui.ServiceRequest.Extension. Completed outcomes
// are decoded with DecodeResult.
package nearby

import (
	"embed"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Name is the versioned compiled service capability identity.
const Name = "gofastr.nearby/v1"

// Bounds enforced for nearby discovery and advertisement requests and results.
const (
	DefaultDurationMillis  = 5000
	MaxDurationMillis      = 15000
	DefaultMaxPeers        = 16
	MaxPeers               = 32
	MaxNameBytes           = 63
	MaxAttributes          = 8
	MaxAttributeKeyBytes   = 32
	MaxAttributeValueBytes = 64
	MinAdvertisePort       = 1
	MaxPort                = 65535
)

// Operation identifies one bounded nearby service action.
type Operation string

const (
	// Discover runs a bounded foreground local-network DNS-SD discovery scan.
	Discover Operation = "discover"
	// Advertise registers a bounded foreground local-network DNS-SD announcement.
	Advertise Operation = "advertise"
	// StopAdvertise stops an active foreground advertisement by ID or clears any active one.
	StopAdvertise Operation = "stop-advertise"
)

var (
	serviceTypePattern    = regexp.MustCompile(`^_[a-z0-9][a-z0-9-]{0,14}\._(tcp|udp)\.$`)
	peerIDPattern         = regexp.MustCompile(`^peer-[0-9a-f]{32}$`)
	registrationIDPattern = regexp.MustCompile(`^adv-[0-9a-f]{32}$`)
)

//go:embed gofastr-native.extension.json GofastrNearby.java NearbyPolicy.java GofastrNearby.swift
var assets embed.FS

// Request describes one foreground nearby operation.
type Request struct {
	Operation      Operation         `json:"operation"`
	ServiceType    string            `json:"serviceType,omitempty"`
	DurationMillis int               `json:"durationMillis,omitempty"`
	MaxPeers       int               `json:"maxPeers,omitempty"`
	Name           string            `json:"name,omitempty"`
	Port           int               `json:"port,omitempty"`
	Attributes     map[string]string `json:"attributes,omitempty"`
	RegistrationID string            `json:"registrationId,omitempty"`
}

// Peer is one resolved local-network DNS-SD service instance.
// ID is opaque and process-scoped; it never exposes a raw MAC address or OS hostname.
type Peer struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	ServiceType string            `json:"serviceType"`
	Port        int               `json:"port"`
	Attributes  map[string]string `json:"attributes,omitempty"`
}

// Result is the validated outcome returned for a completed nearby operation.
type Result struct {
	Operation      Operation `json:"operation"`
	Peers          []Peer    `json:"peers,omitempty"`
	RegistrationID string    `json:"registrationId,omitempty"`
	Name           string    `json:"name,omitempty"`
	Stopped        bool      `json:"stopped,omitempty"`
}

// Definition returns the compiled extension manifest, the embedded Android
// Java and iOS Swift adapter sources, and authoritative Go request/result
// validators.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:        manifest,
		Assets:          assets,
		ValidateService: validateService,
		AcceptService:   acceptService,
	}
}

// Service applies defaults for Discover (DefaultDurationMillis and
// DefaultMaxPeers when zero), validates req, and builds the typed operation
// for nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	normalized := req
	if normalized.Operation == Discover {
		if normalized.DurationMillis == 0 {
			normalized.DurationMillis = DefaultDurationMillis
		}
		if normalized.MaxPeers == 0 {
			normalized.MaxPeers = DefaultMaxPeers
		}
	}
	if normalized.Attributes != nil {
		normalized.Attributes = maps.Clone(normalized.Attributes)
	}
	if err := normalized.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return nil, errors.New("nearby: request cannot be encoded")
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("nearby: request exceeds payload bound")
	}
	op := &extension.ServiceOperation{Name: Name, Payload: string(payload)}
	if err := validateService(*op); err != nil {
		return nil, err
	}
	return op, nil
}

// DecodeResult strictly decodes and validates nativeui.ServiceResult.Extension
// from a completed nearby service outcome.
func DecodeResult(raw string) (Result, error) {
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return Result{}, errors.New("nearby: invalid result payload")
	}
	if err := res.Validate(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// Validate checks per-operation required fields, forbidden fields, service
// type syntax, port range, instance name bounds, and TXT attribute limits.
func (req Request) Validate() error {
	switch req.Operation {
	case Discover:
		if !validServiceType(req.ServiceType) {
			return errors.New("nearby: discover requires a valid DNS-SD service type")
		}
		if req.DurationMillis < 1 || req.DurationMillis > MaxDurationMillis {
			return errors.New("nearby: discover duration must be between 1 and 15000 ms")
		}
		if req.MaxPeers < 1 || req.MaxPeers > MaxPeers {
			return errors.New("nearby: discover maxPeers must be between 1 and 32")
		}
		if req.Name != "" || req.Port != 0 || req.Attributes != nil || req.RegistrationID != "" {
			return errors.New("nearby: discover accepts only serviceType, durationMillis, and maxPeers")
		}
		return nil
	case Advertise:
		if !validServiceType(req.ServiceType) {
			return errors.New("nearby: advertise requires a valid DNS-SD service type")
		}
		if !validName(req.Name) {
			return errors.New("nearby: advertise requires a plain UTF-8 name of 1 to 63 bytes")
		}
		if req.Port < MinAdvertisePort || req.Port > MaxPort {
			return errors.New("nearby: advertise port must be between 1 and 65535")
		}
		if err := validateAttributes(req.Attributes); err != nil {
			return err
		}
		if req.DurationMillis != 0 || req.MaxPeers != 0 || req.RegistrationID != "" {
			return errors.New("nearby: advertise accepts only serviceType, name, port, and attributes")
		}
		return nil
	case StopAdvertise:
		if req.RegistrationID != "" && !registrationIDPattern.MatchString(req.RegistrationID) {
			return errors.New("nearby: invalid registration identifier")
		}
		if req.ServiceType != "" || req.DurationMillis != 0 || req.MaxPeers != 0 || req.Name != "" || req.Port != 0 || req.Attributes != nil {
			return errors.New("nearby: stop-advertise accepts only an optional registrationId")
		}
		return nil
	default:
		return errors.New("nearby: unknown operation")
	}
}

// Validate checks standalone result bounds and per-operation invariants.
func (res Result) Validate() error {
	switch res.Operation {
	case Discover:
		if res.Peers == nil || len(res.Peers) > MaxPeers {
			return errors.New("nearby: discover result requires a peer list of at most 32 entries")
		}
		if res.RegistrationID != "" || res.Name != "" || res.Stopped {
			return errors.New("nearby: discover result contains unexpected fields")
		}
		seen := make(map[string]bool, len(res.Peers))
		for _, peer := range res.Peers {
			if err := peer.validate(); err != nil {
				return err
			}
			if seen[peer.ID] {
				return errors.New("nearby: duplicate peer identifier")
			}
			seen[peer.ID] = true
		}
		return nil
	case Advertise:
		if res.Peers != nil || res.Stopped {
			return errors.New("nearby: advertise result contains unexpected fields")
		}
		if !registrationIDPattern.MatchString(res.RegistrationID) {
			return errors.New("nearby: advertise result requires an opaque registration identifier")
		}
		if !validName(res.Name) {
			return errors.New("nearby: advertise result requires a valid assigned name")
		}
		return nil
	case StopAdvertise:
		if res.Peers != nil || res.Name != "" {
			return errors.New("nearby: stop-advertise result contains unexpected fields")
		}
		if res.RegistrationID != "" && !registrationIDPattern.MatchString(res.RegistrationID) {
			return errors.New("nearby: invalid registration identifier in result")
		}
		return nil
	default:
		return errors.New("nearby: unknown result operation")
	}
}

// Accept checks that res matches the original request's operation, service
// type, peer cap, and registration identifier constraints.
func (req Request) Accept(res Result) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if err := res.Validate(); err != nil {
		return err
	}
	if res.Operation != req.Operation {
		return errors.New("nearby: result operation does not match request")
	}
	switch req.Operation {
	case Discover:
		if len(res.Peers) > req.MaxPeers {
			return errors.New("nearby: discovered peer count exceeds request limit")
		}
		for _, peer := range res.Peers {
			if peer.ServiceType != req.ServiceType {
				return errors.New("nearby: discovered peer service type does not match request")
			}
		}
	case StopAdvertise:
		if req.RegistrationID != "" && res.RegistrationID != "" && res.RegistrationID != req.RegistrationID {
			return errors.New("nearby: stopped registration identifier does not match request")
		}
	}
	return nil
}

func (peer Peer) validate() error {
	if !peerIDPattern.MatchString(peer.ID) {
		return errors.New("nearby: peer requires an opaque process-scoped identifier")
	}
	if !validName(peer.Name) {
		return errors.New("nearby: peer name is invalid")
	}
	if !validServiceType(peer.ServiceType) {
		return errors.New("nearby: peer service type is invalid")
	}
	if peer.Port < 0 || peer.Port > MaxPort {
		return errors.New("nearby: peer port must be between 0 and 65535")
	}
	return validateAttributes(peer.Attributes)
}

func validateService(op extension.ServiceOperation) error {
	if op.Name != Name {
		return errors.New("nearby: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(op.Payload, &req); err != nil {
		return errors.New("nearby: invalid request payload")
	}
	return req.Validate()
}

func acceptService(op extension.ServiceOperation, raw string) error {
	if op.Name != Name {
		return errors.New("nearby: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(op.Payload, &req); err != nil {
		return errors.New("nearby: invalid request payload")
	}
	res, err := DecodeResult(raw)
	if err != nil {
		return err
	}
	return req.Accept(res)
}

func validServiceType(value string) bool {
	return serviceTypePattern.MatchString(value)
}

func validName(value string) bool {
	return len(value) >= 1 && strings.TrimSpace(value) != "" && uitext.Plain(value, MaxNameBytes)
}

func validateAttributes(attrs map[string]string) error {
	if len(attrs) > MaxAttributes {
		return errors.New("nearby: at most 8 TXT attributes are allowed")
	}
	for k, v := range attrs {
		if !validAttributeKey(k) {
			return errors.New("nearby: invalid TXT attribute key")
		}
		if !uitext.Plain(v, MaxAttributeValueBytes) {
			return errors.New("nearby: invalid TXT attribute value")
		}
	}
	return nil
}

func validAttributeKey(key string) bool {
	if len(key) < 1 || len(key) > MaxAttributeKeyBytes {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c < 0x21 || c > 0x7E || c == '=' {
			return false
		}
	}
	return true
}
