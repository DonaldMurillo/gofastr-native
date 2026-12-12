// Package health provides the compiled scoped health data service extension
// (gofastr.health/v1) with per-type authorization, Android Health Connect
// and read-only iOS HealthKit adapters.
//
// Register Definition with nativeui.NewWithExtensions, build typed requests
// with Service, and decode completed ServiceResult.Extension payloads with
// DecodeResult. Capability discovery never prompts for health permissions;
// applications request access explicitly with Authorize. HealthKit hides
// read grants, so Status and Authorize report PermissionUnavailable on iOS
// even when Read can return records.
package health

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

//go:embed gofastr-native.extension.json GofastrHealth.java HealthConnectPolicy.java GofastrHealth.swift
var assets embed.FS

// Name is the versioned service extension identity and capability key.
const Name = "gofastr.health/v1"

// Bounds enforced by both Go validation and the native adapter.
const (
	MaxScopes          = 8
	MaxRecords         = 64
	MaxReadWindow      = 31 * 24 * time.Hour
	MaxOpaqueIDBytes   = 128
	MaxTimestampBytes  = 64
	MaxStepsValue      = 1_000_000.0
	MaxHeartRateBPM    = 300.0
	MaxWeightKilograms = 1000.0
	MaxSleepMinutes    = 31.0 * 24.0 * 60.0
)

// RecordType identifies one bounded health data type.
type RecordType string

const (
	Steps     RecordType = "steps"
	HeartRate RecordType = "heart-rate"
	Weight    RecordType = "weight"
	Sleep     RecordType = "sleep"
)

// Unit identifies the canonical measurement unit for a RecordType.
type Unit string

const (
	UnitCount     Unit = "count"
	UnitBPM       Unit = "bpm"
	UnitKilograms Unit = "kg"
	UnitMinutes   Unit = "min"
)

// Valid reports whether t is a supported health record type.
func (t RecordType) Valid() bool {
	_, ok := canonicalUnits[t]
	return ok
}

// Unit returns the canonical measurement unit for t, or empty if unknown.
func (t RecordType) Unit() Unit {
	return canonicalUnits[t]
}

var canonicalUnits = map[RecordType]Unit{
	Steps:     UnitCount,
	HeartRate: UnitBPM,
	Weight:    UnitKilograms,
	Sleep:     UnitMinutes,
}

// Access identifies read or write access for one health record type.
type Access string

const (
	AccessRead  Access = "read"
	AccessWrite Access = "write"
)

// Valid reports whether a is read or write.
func (a Access) Valid() bool {
	return a == AccessRead || a == AccessWrite
}

// PermissionState reports the authorization state of one scope.
type PermissionState string

const (
	PermissionGranted     PermissionState = "granted"
	PermissionDenied      PermissionState = "denied"
	PermissionUnavailable PermissionState = "unavailable"
)

// Valid reports whether s is a supported permission state.
func (s PermissionState) Valid() bool {
	return s == PermissionGranted || s == PermissionDenied || s == PermissionUnavailable
}

// Operation selects one health service action.
type Operation string

const (
	Status    Operation = "status"
	Authorize Operation = "authorize"
	Read      Operation = "read"
	Write     Operation = "write"
)

// Valid reports whether o is a supported health service operation.
func (o Operation) Valid() bool {
	return o == Status || o == Authorize || o == Read || o == Write
}

// Scope identifies one (RecordType, Access) permission pair.
type Scope struct {
	Type   RecordType `json:"type"`
	Access Access     `json:"access"`
}

// Validate checks that s names a supported record type and access mode.
func (s Scope) Validate() error {
	if !s.Type.Valid() {
		return fmt.Errorf("health: unsupported record type %q", s.Type)
	}
	if !s.Access.Valid() {
		return fmt.Errorf("health: unsupported access mode %q", s.Access)
	}
	return nil
}

// PermissionStatus reports the observed state for one requested Scope.
type PermissionStatus struct {
	Type   RecordType      `json:"type"`
	Access Access          `json:"access"`
	State  PermissionState `json:"state"`
}

// Record represents one bounded health measurement or interval.
type Record struct {
	ID        string     `json:"id,omitempty"`
	Type      RecordType `json:"type"`
	StartTime string     `json:"startTime"`
	EndTime   string     `json:"endTime"`
	Value     float64    `json:"value"`
	Unit      Unit       `json:"unit"`
}

// Request is a typed health service request for Status, Authorize, Read, or Write.
type Request struct {
	Operation  Operation  `json:"operation"`
	Scopes     []Scope    `json:"scopes,omitempty"`
	Type       RecordType `json:"type,omitempty"`
	StartTime  string     `json:"startTime,omitempty"`
	EndTime    string     `json:"endTime,omitempty"`
	MaxRecords int        `json:"maxRecords,omitempty"`
	Record     *Record    `json:"record,omitempty"`
}

// Result is a typed health service outcome decoded from ServiceResult.Extension.
type Result struct {
	Operation   Operation          `json:"operation"`
	Permissions []PermissionStatus `json:"permissions,omitempty"`
	Records     []Record           `json:"records,omitempty"`
	RecordID    string             `json:"recordId,omitempty"`
	Written     bool               `json:"written,omitempty"`
}

// Validate enforces per-operation required and forbidden fields and value bounds.
func (req Request) Validate() error {
	switch req.Operation {
	case Status, Authorize:
		if req.Type != "" || req.StartTime != "" || req.EndTime != "" || req.MaxRecords != 0 || req.Record != nil {
			return fmt.Errorf("health: %s request accepts only scopes", req.Operation)
		}
		return validateScopes(req.Scopes)
	case Read:
		if len(req.Scopes) != 0 || req.Record != nil {
			return errors.New("health: read request forbids scopes and record")
		}
		if !req.Type.Valid() {
			return fmt.Errorf("health: unsupported record type %q", req.Type)
		}
		start, end, err := parseWindow(req.StartTime, req.EndTime, true)
		if err != nil {
			return err
		}
		if end.Sub(start) > MaxReadWindow {
			return errors.New("health: read time window exceeds 31 days")
		}
		if req.MaxRecords < 1 || req.MaxRecords > MaxRecords {
			return fmt.Errorf("health: maxRecords must be between 1 and %d", MaxRecords)
		}
		return nil
	case Write:
		if len(req.Scopes) != 0 || req.Type != "" || req.StartTime != "" || req.EndTime != "" || req.MaxRecords != 0 {
			return errors.New("health: write request accepts only record")
		}
		if req.Record == nil {
			return errors.New("health: write request requires record")
		}
		return validateRecord(*req.Record, true)
	default:
		return fmt.Errorf("health: unsupported operation %q", req.Operation)
	}
}

// Validate checks structural invariants and bounds on a decoded Result.
func (res Result) Validate() error {
	switch res.Operation {
	case Status, Authorize:
		if len(res.Records) != 0 || res.RecordID != "" || res.Written {
			return fmt.Errorf("health: %s result may contain only permissions", res.Operation)
		}
		if len(res.Permissions) == 0 || len(res.Permissions) > MaxScopes {
			return fmt.Errorf("health: permissions count must be between 1 and %d", MaxScopes)
		}
		seen := make(map[Scope]bool, len(res.Permissions))
		for _, status := range res.Permissions {
			scope := Scope{Type: status.Type, Access: status.Access}
			if err := scope.Validate(); err != nil {
				return err
			}
			if !status.State.Valid() {
				return fmt.Errorf("health: unsupported permission state %q", status.State)
			}
			if seen[scope] {
				return fmt.Errorf("health: duplicate permission status for %s/%s", scope.Type, scope.Access)
			}
			seen[scope] = true
		}
		return nil
	case Read:
		if len(res.Permissions) != 0 || res.RecordID != "" || res.Written {
			return errors.New("health: read result may contain only records")
		}
		if len(res.Records) > MaxRecords {
			return fmt.Errorf("health: read result exceeds %d records", MaxRecords)
		}
		for i, rec := range res.Records {
			if err := validateRecord(rec, false); err != nil {
				return fmt.Errorf("health: record %d: %w", i, err)
			}
		}
		return nil
	case Write:
		if len(res.Permissions) != 0 || len(res.Records) != 0 {
			return errors.New("health: write result may not contain permissions or records")
		}
		if !res.Written {
			return errors.New("health: write result must confirm written=true")
		}
		if !validOpaqueID(res.RecordID) {
			return errors.New("health: write result requires a valid opaque recordId")
		}
		return nil
	default:
		return fmt.Errorf("health: unsupported result operation %q", res.Operation)
	}
}

// Service validates req and wraps it into an extension.ServiceOperation.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("health: encoded request exceeds payload limit")
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

// DecodeResult strictly decodes and validates a ServiceResult.Extension payload.
func DecodeResult(raw string) (Result, error) {
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return Result{}, err
	}
	if err := res.Validate(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// DecodeResultFor decodes raw and verifies that it matches the originating req.
func DecodeResultFor(req Request, raw string) (Result, error) {
	if err := req.Validate(); err != nil {
		return Result{}, err
	}
	res, err := DecodeResult(raw)
	if err != nil {
		return Result{}, err
	}
	if res.Operation != req.Operation {
		return Result{}, fmt.Errorf("health: result operation %q does not match request operation %q", res.Operation, req.Operation)
	}
	switch req.Operation {
	case Status, Authorize:
		if len(res.Permissions) != len(req.Scopes) {
			return Result{}, fmt.Errorf("health: expected %d permission statuses, got %d", len(req.Scopes), len(res.Permissions))
		}
		wanted := make(map[Scope]bool, len(req.Scopes))
		for _, scope := range req.Scopes {
			wanted[scope] = true
		}
		for _, status := range res.Permissions {
			scope := Scope{Type: status.Type, Access: status.Access}
			if !wanted[scope] {
				return Result{}, fmt.Errorf("health: unexpected permission status for %s/%s", scope.Type, scope.Access)
			}
		}
	case Read:
		if len(res.Records) > req.MaxRecords {
			return Result{}, fmt.Errorf("health: returned %d records, exceeding requested maxRecords %d", len(res.Records), req.MaxRecords)
		}
		windowStart, windowEnd, _ := parseWindow(req.StartTime, req.EndTime, true)
		for i, rec := range res.Records {
			if rec.Type != req.Type {
				return Result{}, fmt.Errorf("health: record %d type %q does not match requested type %q", i, rec.Type, req.Type)
			}
			if req.Type == HeartRate {
				start, end, _ := parseWindow(rec.StartTime, rec.EndTime, false)
				if !start.Equal(end) || start.Before(windowStart) || !start.Before(windowEnd) {
					return Result{}, fmt.Errorf("health: record %d must be a heart-rate sample within the requested window", i)
				}
			}
		}
	case Write:
		// Already verified Written == true and valid opaque RecordID in res.Validate().
	}
	return res, nil
}

// Definition returns the compiled health service extension definition for
// nativeui.NewWithExtensions.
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

func decodeRequest(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, fmt.Errorf("health: unexpected service operation %q", operation.Name)
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return Request{}, err
	}
	return req, req.Validate()
}

func validateService(operation extension.ServiceOperation) error {
	_, err := decodeRequest(operation)
	return err
}

func acceptService(operation extension.ServiceOperation, raw string) error {
	req, err := decodeRequest(operation)
	if err != nil {
		return err
	}
	_, err = DecodeResultFor(req, raw)
	return err
}

func validateScopes(scopes []Scope) error {
	if len(scopes) == 0 || len(scopes) > MaxScopes {
		return fmt.Errorf("health: scopes count must be between 1 and %d", MaxScopes)
	}
	seen := make(map[Scope]bool, len(scopes))
	for _, scope := range scopes {
		if err := scope.Validate(); err != nil {
			return err
		}
		if seen[scope] {
			return fmt.Errorf("health: duplicate scope %s/%s", scope.Type, scope.Access)
		}
		seen[scope] = true
	}
	return nil
}

func parseTimestamp(raw string) (time.Time, error) {
	if len(raw) == 0 || len(raw) > MaxTimestampBytes || !strings.Contains(raw, "T") {
		return time.Time{}, errors.New("health: timestamp must be RFC3339")
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || t.IsZero() || t.Unix() < 0 {
		return time.Time{}, errors.New("health: invalid RFC3339 timestamp")
	}
	return t, nil
}

func parseWindow(startRaw, endRaw string, strictEnd bool) (time.Time, time.Time, error) {
	start, err := parseTimestamp(startRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("health: startTime: %w", err)
	}
	end, err := parseTimestamp(endRaw)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("health: endTime: %w", err)
	}
	if strictEnd {
		if !end.After(start) {
			return time.Time{}, time.Time{}, errors.New("health: endTime must be after startTime")
		}
	} else if end.Before(start) {
		return time.Time{}, time.Time{}, errors.New("health: endTime must not be before startTime")
	}
	return start, end, nil
}

func validateRecord(rec Record, forWrite bool) error {
	if forWrite {
		if rec.ID != "" {
			return errors.New("health: write record must not supply an id")
		}
	} else if !validOpaqueID(rec.ID) {
		return errors.New("health: record requires a valid opaque id")
	}
	if !rec.Type.Valid() {
		return fmt.Errorf("health: unsupported record type %q", rec.Type)
	}
	if rec.Unit != rec.Type.Unit() {
		return fmt.Errorf("health: unit %q does not match canonical unit %q for %s", rec.Unit, rec.Type.Unit(), rec.Type)
	}
	strictEnd := forWrite && (rec.Type == Steps || rec.Type == Sleep)
	start, end, err := parseWindow(rec.StartTime, rec.EndTime, strictEnd)
	if err != nil {
		return err
	}
	if end.Sub(start) > MaxReadWindow {
		return errors.New("health: record time span exceeds 31 days")
	}
	if math.IsNaN(rec.Value) || math.IsInf(rec.Value, 0) {
		return errors.New("health: value must be finite")
	}
	if rec.Value < 0 {
		return errors.New("health: value must be non-negative")
	}
	switch rec.Type {
	case Steps:
		if math.Trunc(rec.Value) != rec.Value {
			return errors.New("health: steps value must be an integer count")
		}
		if forWrite && rec.Value < 1 {
			return errors.New("health: steps write value must be at least 1")
		}
		if rec.Value > MaxStepsValue {
			return errors.New("health: steps value exceeds bound")
		}
	case HeartRate:
		if forWrite && (rec.Value < 1 || math.Trunc(rec.Value) != rec.Value) {
			return errors.New("health: heart-rate write value must be a whole number of bpm of at least 1")
		}
		if rec.Value > MaxHeartRateBPM {
			return errors.New("health: heart-rate value exceeds bound")
		}
	case Weight:
		if forWrite && !start.Equal(end) {
			return errors.New("health: weight write requires equal start and end times")
		}
		if forWrite && rec.Value <= 0 {
			return errors.New("health: weight write value must be positive")
		}
		if rec.Value > MaxWeightKilograms {
			return errors.New("health: weight value exceeds bound")
		}
	case Sleep:
		if forWrite && rec.Value <= 0 {
			return errors.New("health: sleep write value must be positive")
		}
		if rec.Value > MaxSleepMinutes {
			return errors.New("health: sleep value exceeds bound")
		}
		if forWrite {
			durationMinutes := end.Sub(start).Minutes()
			if math.Abs(rec.Value-durationMinutes) > 1.0 {
				return errors.New("health: sleep write value must match startTime..endTime duration in minutes")
			}
		}
	}
	return nil
}

// validOpaqueID permits only bounded, path-free, single-token opaque IDs so
// raw OS paths, stack traces, or exception text cannot cross into Go state.
func validOpaqueID(id string) bool {
	if len(id) == 0 || len(id) > MaxOpaqueIDBytes || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}
