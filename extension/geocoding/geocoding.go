// Package geocoding provides a compiled forward and reverse geocoding service
// extension backed by platform geocoding APIs.
package geocoding

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Name is the compiled service capability identity.
const Name = "gofastr.geocoding/v1"

// Request and result bounds enforced by Go and native adapters.
const (
	MaxQueryBytes        = 256
	MaxResults           = 10
	DefaultMaxResults    = 5
	MaxReverseResults    = 5
	DefaultReverseResult = 3
	MaxFieldBytes        = 128
	MaxTimeoutMillis     = 15000
	DefaultTimeoutMillis = 8000
)

// Operation identifies a geocoding lookup direction.
type Operation string

const (
	Forward Operation = "forward"
	Reverse Operation = "reverse"
)

// Bounds defines an optional geographic bounding box for forward lookups.
// South and North must lie in [-90, 90] with South <= North. West and East
// must lie in [-180, 180].
type Bounds struct {
	South float64 `json:"south"`
	West  float64 `json:"west"`
	North float64 `json:"north"`
	East  float64 `json:"east"`
}

// UnmarshalJSON requires all four coordinates and rejects unknown fields.
func (bounds *Bounds) UnmarshalJSON(data []byte) error {
	var raw struct {
		South *float64 `json:"south"`
		West  *float64 `json:"west"`
		North *float64 `json:"north"`
		East  *float64 `json:"east"`
	}
	if err := extension.Decode(string(data), &raw); err != nil {
		return err
	}
	if raw.South == nil || raw.West == nil || raw.North == nil || raw.East == nil {
		return errors.New("geocoding: bounds require south, west, north, and east")
	}
	*bounds = Bounds{
		South: *raw.South,
		West:  *raw.West,
		North: *raw.North,
		East:  *raw.East,
	}
	return nil
}

// Validate checks that all bounds coordinates are finite and within range.
func (bounds Bounds) Validate() error {
	if !validCoordinates(bounds.South, bounds.West) || !validCoordinates(bounds.North, bounds.East) || bounds.South > bounds.North {
		return errors.New("geocoding: invalid bounding box")
	}
	return nil
}

// Request describes one bounded forward or reverse geocoding lookup.
type Request struct {
	Operation     Operation `json:"operation"`
	Query         string    `json:"query,omitempty"`
	Bounds        *Bounds   `json:"bounds,omitempty"`
	Latitude      *float64  `json:"latitude,omitempty"`
	Longitude     *float64  `json:"longitude,omitempty"`
	MaxResults    int       `json:"maxResults,omitempty"`
	TimeoutMillis int       `json:"timeoutMillis,omitempty"`
}

// ForwardRequest builds a forward geocoding request for query.
func ForwardRequest(query string) Request {
	return Request{
		Operation: Forward,
		Query:     query,
	}
}

// ReverseRequest builds a reverse geocoding request for finite coordinates.
func ReverseRequest(latitude, longitude float64) Request {
	lat, lng := latitude, longitude
	return Request{
		Operation: Reverse,
		Latitude:  &lat,
		Longitude: &lng,
	}
}

// EffectiveMaxResults returns the active place cap for the request.
func (request Request) EffectiveMaxResults() int {
	if request.MaxResults > 0 {
		return request.MaxResults
	}
	if request.Operation == Reverse {
		return DefaultReverseResult
	}
	return DefaultMaxResults
}

// EffectiveTimeoutMillis returns the active timeout in milliseconds.
func (request Request) EffectiveTimeoutMillis() int {
	if request.TimeoutMillis > 0 {
		return request.TimeoutMillis
	}
	return DefaultTimeoutMillis
}

// Validate checks operation-specific fields, coordinates, and limits.
func (request Request) Validate() error {
	if request.TimeoutMillis < 0 || request.TimeoutMillis > MaxTimeoutMillis {
		return errors.New("geocoding: invalid timeoutMillis")
	}
	switch request.Operation {
	case Forward:
		if request.Latitude != nil || request.Longitude != nil {
			return errors.New("geocoding: forward lookup cannot include coordinates")
		}
		if !validText(request.Query, MaxQueryBytes, true) {
			return errors.New("geocoding: invalid forward query")
		}
		if request.Bounds != nil {
			if err := request.Bounds.Validate(); err != nil {
				return err
			}
		}
		if request.MaxResults < 0 || request.MaxResults > MaxResults {
			return errors.New("geocoding: invalid forward maxResults")
		}
		return nil
	case Reverse:
		if request.Query != "" || request.Bounds != nil {
			return errors.New("geocoding: reverse lookup cannot include query or bounds")
		}
		if request.Latitude == nil || request.Longitude == nil || !validCoordinates(*request.Latitude, *request.Longitude) {
			return errors.New("geocoding: invalid reverse coordinates")
		}
		if request.MaxResults < 0 || request.MaxResults > MaxReverseResults {
			return errors.New("geocoding: invalid reverse maxResults")
		}
		return nil
	default:
		return errors.New("geocoding: unknown operation")
	}
}

// Place is one bounded geocoding match.
type Place struct {
	Latitude    float64 `json:"latitude"`
	Longitude   float64 `json:"longitude"`
	Label       string  `json:"label"`
	Street      string  `json:"street,omitempty"`
	City        string  `json:"city,omitempty"`
	Region      string  `json:"region,omitempty"`
	PostalCode  string  `json:"postalCode,omitempty"`
	Country     string  `json:"country,omitempty"`
	CountryCode string  `json:"countryCode,omitempty"`
}

// UnmarshalJSON requires latitude, longitude, and label and rejects unknown or
// explicit null fields.
func (place *Place) UnmarshalJSON(data []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for _, value := range keys {
		if isJSONNull(value) {
			return errors.New("geocoding: place fields cannot be null")
		}
	}
	var raw struct {
		Latitude    *float64 `json:"latitude"`
		Longitude   *float64 `json:"longitude"`
		Label       *string  `json:"label"`
		Street      string   `json:"street,omitempty"`
		City        string   `json:"city,omitempty"`
		Region      string   `json:"region,omitempty"`
		PostalCode  string   `json:"postalCode,omitempty"`
		Country     string   `json:"country,omitempty"`
		CountryCode string   `json:"countryCode,omitempty"`
	}
	if err := extension.DecodeResult(string(data), &raw); err != nil {
		return err
	}
	if raw.Latitude == nil || raw.Longitude == nil || raw.Label == nil {
		return errors.New("geocoding: place requires latitude, longitude, and label")
	}
	*place = Place{
		Latitude:    *raw.Latitude,
		Longitude:   *raw.Longitude,
		Label:       *raw.Label,
		Street:      raw.Street,
		City:        raw.City,
		Region:      raw.Region,
		PostalCode:  raw.PostalCode,
		Country:     raw.Country,
		CountryCode: raw.CountryCode,
	}
	return nil
}

// Validate checks coordinates, text bounds, control characters, and country code.
func (place Place) Validate() error {
	if !validCoordinates(place.Latitude, place.Longitude) {
		return errors.New("geocoding: invalid place coordinates")
	}
	if !validText(place.Label, MaxFieldBytes, true) {
		return errors.New("geocoding: invalid place label")
	}
	for _, optional := range []string{place.Street, place.City, place.Region, place.PostalCode, place.Country} {
		if !validText(optional, MaxFieldBytes, false) {
			return errors.New("geocoding: invalid place field")
		}
	}
	if !validCountryCode(place.CountryCode) {
		return errors.New("geocoding: invalid country code")
	}
	return nil
}

// Result carries the bounded places returned by a completed lookup.
// A completed lookup may contain zero places.
type Result struct {
	Places []Place `json:"places"`
}

//go:embed gofastr-native.extension.json GofastrGeocoding.java GeocodingPolicy.java
var assets embed.FS

// Definition returns the compiled geocoding service extension and its Go validators.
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
		Manifest: manifest,
		Assets:   assets,
		ValidateService: func(operation extension.ServiceOperation) error {
			if operation.Name != Name {
				return errors.New("geocoding: unexpected extension name")
			}
			_, err := decodeRequest(operation.Payload)
			return err
		},
		AcceptService: func(operation extension.ServiceOperation, raw string) error {
			if operation.Name != Name {
				return errors.New("geocoding: unexpected extension name")
			}
			req, err := decodeRequest(operation.Payload)
			if err != nil {
				return err
			}
			res, err := DecodeResult(raw)
			if err != nil {
				return err
			}
			return req.Accept(res)
		},
	}
}

// Service validates and encodes a typed geocoding request as a service operation.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	normalized := Request{
		Operation:     req.Operation,
		MaxResults:    req.EffectiveMaxResults(),
		TimeoutMillis: req.EffectiveTimeoutMillis(),
	}
	if req.Operation == Forward {
		normalized.Query = strings.TrimSpace(req.Query)
		if req.Bounds != nil {
			bounds := *req.Bounds
			normalized.Bounds = &bounds
		}
	} else {
		lat, lng := *req.Latitude, *req.Longitude
		normalized.Latitude = &lat
		normalized.Longitude = &lng
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("geocoding: payload exceeds extension limit")
	}
	return &extension.ServiceOperation{
		Name:    Name,
		Payload: string(payload),
	}, nil
}

// DecodeResult strictly decodes and validates a completed geocoding result payload.
func DecodeResult(raw string) (Result, error) {
	var result Result
	if err := extension.DecodeResult(raw, &result); err != nil {
		return Result{}, err
	}
	if result.Places == nil {
		return Result{}, errors.New("geocoding: missing places list")
	}
	if len(result.Places) > MaxResults {
		return Result{}, errors.New("geocoding: too many places")
	}
	for _, place := range result.Places {
		if err := place.Validate(); err != nil {
			return Result{}, err
		}
	}
	return result, nil
}

// Accept checks that result satisfies the request's bounds and place schema.
func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if result.Places == nil {
		return errors.New("geocoding: missing places list")
	}
	if len(result.Places) > request.EffectiveMaxResults() {
		return errors.New("geocoding: result exceeds maxResults")
	}
	for _, place := range result.Places {
		if err := place.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func decodeRequest(payload string) (Request, error) {
	var request Request
	if err := extension.Decode(payload, &request); err != nil {
		return Request{}, err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload), &keys); err != nil {
		return Request{}, err
	}
	for _, value := range keys {
		if isJSONNull(value) {
			return Request{}, errors.New("geocoding: request fields cannot be null")
		}
	}
	switch request.Operation {
	case Forward:
		if _, hasLat := keys["latitude"]; hasLat {
			return Request{}, errors.New("geocoding: forward lookup cannot include latitude")
		}
		if _, hasLng := keys["longitude"]; hasLng {
			return Request{}, errors.New("geocoding: forward lookup cannot include longitude")
		}
	case Reverse:
		if _, hasQuery := keys["query"]; hasQuery {
			return Request{}, errors.New("geocoding: reverse lookup cannot include query")
		}
		if _, hasBounds := keys["bounds"]; hasBounds {
			return Request{}, errors.New("geocoding: reverse lookup cannot include bounds")
		}
	}
	if err := request.Validate(); err != nil {
		return Request{}, err
	}
	return request, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validCoordinates(latitude, longitude float64) bool {
	return finite(latitude) && finite(longitude) && latitude >= -90 && latitude <= 90 && longitude >= -180 && longitude <= 180
}

func validText(value string, maxBytes int, required bool) bool {
	if value == "" {
		return !required
	}
	if !utf8.ValidString(value) || len(value) > maxBytes {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return strings.TrimSpace(value) != ""
}

func validCountryCode(code string) bool {
	if code == "" {
		return true
	}
	if len(code) != 2 {
		return false
	}
	return code[0] >= 'A' && code[0] <= 'Z' && code[1] >= 'A' && code[1] <= 'Z'
}
