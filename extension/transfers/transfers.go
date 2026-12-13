// Package transfers provides a compiled service extension for resumable
// in-process file downloads and uploads with durable checkpoints, progress
// reporting, SHA-256 verification, cancellation, and crash-recovery cleanup.
//
// Apps explicitly select Definition with nativeui.NewWithExtensions and build
// typed service operations with Service. The Android and UIKit adapters store
// staged partial copies and verified files exclusively inside an app-private
// directory and never expose raw OS paths or request headers in results.
package transfers

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

//go:embed gofastr-native.extension.json GofastrTransfers.java TransferPolicy.java GofastrTransfers.swift
var assets embed.FS

// Name is the versioned extension identity and capability name.
const Name = "gofastr.transfers/v1"

// Transfer limits enforced by Go policy and the native adapters.
const (
	MaxActiveTransfers   = 8
	MaxBytes             = int64(64 << 20) // 64 MiB
	MaxHeaders           = 8
	MaxURLLength         = 2048
	MaxLocalPathLength   = 256
	MaxHeaderNameLength  = 64
	MaxHeaderValueLength = 1024
	MaxErrorLength       = 256
	MaxCleanedPartFiles  = 1024
)

// Operation identifies one action handled by the transfers service extension.
type Operation string

const (
	Enqueue Operation = "enqueue"
	Status  Operation = "status"
	Pause   Operation = "pause"
	Resume  Operation = "resume"
	Cancel  Operation = "cancel"
	Cleanup Operation = "cleanup"
)

// SupportedOperations lists the operation names advertised by the adapter.
var SupportedOperations = []string{
	string(Enqueue),
	string(Status),
	string(Pause),
	string(Resume),
	string(Cancel),
	string(Cleanup),
}

// Direction selects whether a transfer downloads to or uploads from app-private storage.
type Direction string

const (
	Download Direction = "download"
	Upload   Direction = "upload"
)

// State reports the lifecycle state of a tracked transfer.
type State string

const (
	StateQueued    State = "queued"
	StateRunning   State = "running"
	StatePaused    State = "paused"
	StateCompleted State = "completed"
	StateCancelled State = "cancelled"
	StateFailed    State = "failed"
)

// Request is the typed payload sent to the transfers service extension.
type Request struct {
	Operation      Operation         `json:"operation"`
	TransferID     string            `json:"transferId,omitempty"`
	Direction      Direction         `json:"direction,omitempty"`
	URL            string            `json:"url,omitempty"`
	LocalPath      string            `json:"localPath,omitempty"`
	MaxBytes       int64             `json:"maxBytes,omitempty"`
	ExpectedSHA256 string            `json:"expectedSha256,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	AllowMetered   bool              `json:"allowMetered,omitempty"`
}

// Transfer summarizes one tracked transfer without exposing raw OS paths,
// request URLs, or request headers.
type Transfer struct {
	ID               string    `json:"id"`
	Direction        Direction `json:"direction"`
	LocalPath        string    `json:"localPath"`
	State            State     `json:"state"`
	BytesTransferred int64     `json:"bytesTransferred"`
	TotalBytes       int64     `json:"totalBytes"`
	Resumable        bool      `json:"resumable"`
	AllowMetered     bool      `json:"allowMetered,omitempty"`
	SHA256           string    `json:"sha256,omitempty"`
	Error            string    `json:"error,omitempty"`
}

// Result is the typed JSON object returned by the native adapter on completion.
type Result struct {
	Operation        Operation  `json:"operation"`
	Transfer         *Transfer  `json:"transfer,omitempty"`
	Transfers        []Transfer `json:"transfers,omitempty"`
	RemovedEntries   int        `json:"removedEntries,omitempty"`
	RemovedPartFiles int        `json:"removedPartFiles,omitempty"`
}

var (
	transferIDPattern = regexp.MustCompile(`^xfer-[0-9a-f]{32}$`)
	sha256Pattern     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	headerNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
)

// forbiddenHeaders lists framing, routing, credential-jar, and range headers
// that callers may not override.
var forbiddenHeaders = map[string]bool{
	"host":              true,
	"content-length":    true,
	"transfer-encoding": true,
	"connection":        true,
	"cookie":            true,
	"range":             true,
	"if-range":          true,
	"content-range":     true,
	"keep-alive":        true,
	"proxy-connection":  true,
	"te":                true,
	"trailer":           true,
	"upgrade":           true,
}

// Service builds a validated service operation for nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, fmt.Errorf("transfers: encoded payload exceeds %d bytes", extension.MaxPayload)
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

// DecodeResult strictly decodes a completed service result JSON object.
func DecodeResult(raw string) (Result, error) {
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return res, err
	}
	return res, res.validateShape()
}

// Validate checks that req satisfies all operation, security, and size bounds.
func (req Request) Validate() error {
	switch req.Operation {
	case Enqueue:
		if req.TransferID != "" {
			return errors.New("transfers: enqueue must not specify transferId")
		}
		if req.Direction != Download && req.Direction != Upload {
			return fmt.Errorf("transfers: invalid direction %q", req.Direction)
		}
		if err := validateURL(req.URL); err != nil {
			return err
		}
		if err := validateLocalPath(req.LocalPath); err != nil {
			return err
		}
		if req.MaxBytes < 1 || req.MaxBytes > MaxBytes {
			return fmt.Errorf("transfers: maxBytes must be between 1 and %d", MaxBytes)
		}
		if req.ExpectedSHA256 != "" && !sha256Pattern.MatchString(req.ExpectedSHA256) {
			return errors.New("transfers: expectedSha256 must be 64 lowercase hex characters")
		}
		if err := validateHeaders(req.Headers); err != nil {
			return err
		}
		return nil

	case Status:
		if req.TransferID != "" && !transferIDPattern.MatchString(req.TransferID) {
			return errors.New("transfers: invalid transferId")
		}
		return req.rejectEnqueueFields("status")

	case Pause, Resume, Cancel:
		if !transferIDPattern.MatchString(req.TransferID) {
			return fmt.Errorf("transfers: %s requires a valid transferId", req.Operation)
		}
		return req.rejectEnqueueFields(string(req.Operation))

	case Cleanup:
		if req.TransferID != "" {
			return errors.New("transfers: cleanup must not specify transferId")
		}
		return req.rejectEnqueueFields("cleanup")

	default:
		return fmt.Errorf("transfers: unsupported operation %q", req.Operation)
	}
}

func (req Request) rejectEnqueueFields(op string) error {
	if req.Direction != "" || req.URL != "" || req.LocalPath != "" || req.MaxBytes != 0 ||
		req.ExpectedSHA256 != "" || len(req.Headers) > 0 || req.AllowMetered {
		return fmt.Errorf("transfers: %s must not include enqueue fields", op)
	}
	return nil
}

// Accept verifies that result is a valid response for req.
func (req Request) Accept(result Result) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if err := result.validateShape(); err != nil {
		return err
	}
	if result.Operation != req.Operation {
		return fmt.Errorf("transfers: result operation %q does not match request %q", result.Operation, req.Operation)
	}

	switch req.Operation {
	case Enqueue:
		if result.Transfer == nil || len(result.Transfers) > 0 || result.RemovedEntries != 0 || result.RemovedPartFiles != 0 {
			return errors.New("transfers: enqueue result must contain only transfer metadata")
		}
		tr := result.Transfer
		if tr.Direction != req.Direction {
			return errors.New("transfers: enqueue result direction mismatch")
		}
		if tr.LocalPath != req.LocalPath {
			return errors.New("transfers: enqueue result localPath mismatch")
		}
		if tr.BytesTransferred > req.MaxBytes || tr.TotalBytes > req.MaxBytes {
			return errors.New("transfers: enqueue result exceeds requested maxBytes")
		}
		if req.ExpectedSHA256 != "" && tr.State == StateCompleted && tr.SHA256 != "" && tr.SHA256 != req.ExpectedSHA256 {
			return errors.New("transfers: completed transfer checksum mismatch")
		}
		return nil

	case Status:
		if result.RemovedEntries != 0 || result.RemovedPartFiles != 0 {
			return errors.New("transfers: status result must not include cleanup counts")
		}
		if req.TransferID != "" {
			if result.Transfer == nil || len(result.Transfers) > 0 {
				return errors.New("transfers: single status result must contain only transfer")
			}
			if result.Transfer.ID != req.TransferID {
				return errors.New("transfers: status result transferId mismatch")
			}
			return nil
		}
		if result.Transfer != nil {
			return errors.New("transfers: list status result must not set transfer")
		}
		return nil

	case Pause:
		if result.Transfer == nil || len(result.Transfers) > 0 || result.RemovedEntries != 0 || result.RemovedPartFiles != 0 {
			return errors.New("transfers: pause result must contain only transfer metadata")
		}
		if result.Transfer.ID != req.TransferID {
			return errors.New("transfers: pause result transferId mismatch")
		}
		if result.Transfer.State == StateQueued || result.Transfer.State == StateRunning {
			return errors.New("transfers: pause result must not remain queued or running")
		}
		return nil

	case Resume:
		if result.Transfer == nil || len(result.Transfers) > 0 || result.RemovedEntries != 0 || result.RemovedPartFiles != 0 {
			return errors.New("transfers: resume result must contain only transfer metadata")
		}
		if result.Transfer.ID != req.TransferID {
			return errors.New("transfers: resume result transferId mismatch")
		}
		if result.Transfer.State == StateCancelled {
			return errors.New("transfers: resume result must not be cancelled")
		}
		return nil

	case Cancel:
		if result.Transfer == nil || len(result.Transfers) > 0 || result.RemovedEntries != 0 || result.RemovedPartFiles != 0 {
			return errors.New("transfers: cancel result must contain only transfer metadata")
		}
		if result.Transfer.ID != req.TransferID {
			return errors.New("transfers: cancel result transferId mismatch")
		}
		if result.Transfer.State != StateCancelled || result.Transfer.Resumable {
			return errors.New("transfers: cancel result must be cancelled and non-resumable")
		}
		return nil

	case Cleanup:
		if result.Transfer != nil || len(result.Transfers) > 0 {
			return errors.New("transfers: cleanup result must not include transfer records")
		}
		if result.RemovedEntries < 0 || result.RemovedEntries > MaxActiveTransfers {
			return errors.New("transfers: cleanup removedEntries out of bounds")
		}
		if result.RemovedPartFiles < 0 || result.RemovedPartFiles > MaxCleanedPartFiles {
			return errors.New("transfers: cleanup removedPartFiles out of bounds")
		}
		return nil

	default:
		return fmt.Errorf("transfers: unsupported operation %q", req.Operation)
	}
}

func (res Result) validateShape() error {
	switch res.Operation {
	case Enqueue, Status, Pause, Resume, Cancel, Cleanup:
	default:
		return fmt.Errorf("transfers: invalid result operation %q", res.Operation)
	}
	if res.Transfer != nil {
		if err := res.Transfer.validate(); err != nil {
			return err
		}
	}
	if len(res.Transfers) > MaxActiveTransfers {
		return fmt.Errorf("transfers: result lists more than %d transfers", MaxActiveTransfers)
	}
	seen := make(map[string]bool, len(res.Transfers))
	for _, tr := range res.Transfers {
		if err := tr.validate(); err != nil {
			return err
		}
		if seen[tr.ID] {
			return errors.New("transfers: duplicate transfer id in result")
		}
		seen[tr.ID] = true
	}
	if res.RemovedEntries < 0 || res.RemovedPartFiles < 0 {
		return errors.New("transfers: cleanup counts must not be negative")
	}
	return nil
}

func (tr Transfer) validate() error {
	if !transferIDPattern.MatchString(tr.ID) {
		return errors.New("transfers: invalid transfer id")
	}
	if tr.Direction != Download && tr.Direction != Upload {
		return fmt.Errorf("transfers: invalid transfer direction %q", tr.Direction)
	}
	if err := validateLocalPath(tr.LocalPath); err != nil {
		return err
	}
	switch tr.State {
	case StateQueued, StateRunning, StatePaused, StateCompleted, StateCancelled, StateFailed:
	default:
		return fmt.Errorf("transfers: invalid transfer state %q", tr.State)
	}
	if tr.BytesTransferred < 0 || tr.BytesTransferred > MaxBytes {
		return errors.New("transfers: bytesTransferred out of bounds")
	}
	if tr.TotalBytes < 0 || tr.TotalBytes > MaxBytes {
		return errors.New("transfers: totalBytes out of bounds")
	}
	if tr.TotalBytes > 0 && tr.BytesTransferred > tr.TotalBytes {
		return errors.New("transfers: bytesTransferred exceeds totalBytes")
	}
	if (tr.State == StateCompleted || tr.State == StateCancelled || tr.State == StateFailed) && tr.Resumable {
		return errors.New("transfers: terminal transfer cannot be resumable")
	}
	if tr.SHA256 != "" && !sha256Pattern.MatchString(tr.SHA256) {
		return errors.New("transfers: invalid sha256 in result")
	}
	if tr.Error != "" {
		if tr.State != StateFailed {
			return errors.New("transfers: error message is only allowed for failed transfers")
		}
		if len(tr.Error) > MaxErrorLength || hasControlChars(tr.Error) {
			return errors.New("transfers: invalid error message")
		}
		if looksLikeOSPath(tr.Error) {
			return errors.New("transfers: error message must not expose raw OS paths")
		}
	}
	return nil
}

func validateURL(raw string) error {
	if len(raw) == 0 || len(raw) > MaxURLLength {
		return fmt.Errorf("transfers: url must be between 1 and %d bytes", MaxURLLength)
	}
	if strings.Contains(raw, "\\") || hasControlOrSpace(raw) {
		return errors.New("transfers: url contains forbidden characters")
	}
	if !strings.HasPrefix(raw, "https://") {
		return errors.New("transfers: url must use https://")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("transfers: invalid url")
	}
	if parsed.Scheme != "https" || parsed.Opaque != "" || parsed.User != nil || parsed.Host == "" || parsed.Hostname() == "" {
		return errors.New("transfers: url must be an absolute https:// URL without userinfo")
	}
	if strings.Contains(parsed.Host, "@") {
		return errors.New("transfers: url must not contain credentials")
	}
	if port := parsed.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("transfers: url has invalid port")
		}
	}
	return nil
}

func validateLocalPath(p string) error {
	if len(p) == 0 || len(p) > MaxLocalPathLength {
		return fmt.Errorf("transfers: localPath must be between 1 and %d bytes", MaxLocalPathLength)
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, ":") {
		return errors.New("transfers: localPath must be an app-private relative path")
	}
	if hasControlChars(p) {
		return errors.New("transfers: localPath contains control characters")
	}
	if !fs.ValidPath(p) || p == "." || path.Clean(p) != p {
		return errors.New("transfers: localPath must not traverse directories")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.TrimSpace(seg) != seg {
			return errors.New("transfers: localPath contains an invalid segment")
		}
	}
	return nil
}

func validateHeaders(headers map[string]string) error {
	if len(headers) > MaxHeaders {
		return fmt.Errorf("transfers: at most %d custom headers are allowed", MaxHeaders)
	}
	seen := make(map[string]bool, len(headers))
	for name, value := range headers {
		if len(name) == 0 || len(name) > MaxHeaderNameLength || !headerNamePattern.MatchString(name) {
			return fmt.Errorf("transfers: invalid header name %q", name)
		}
		lower := strings.ToLower(name)
		if forbiddenHeaders[lower] {
			return fmt.Errorf("transfers: header %q is forbidden", name)
		}
		if seen[lower] {
			return fmt.Errorf("transfers: duplicate header %q", name)
		}
		seen[lower] = true
		if len(value) == 0 || len(value) > MaxHeaderValueLength {
			return fmt.Errorf("transfers: invalid value length for header %q", name)
		}
		if hasControlChars(value) || strings.TrimSpace(value) == "" {
			return fmt.Errorf("transfers: header %q contains forbidden characters", name)
		}
	}
	return nil
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func hasControlOrSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func looksLikeOSPath(msg string) bool {
	lower := strings.ToLower(msg)
	for _, prefix := range []string{"/data/", "/storage/", "/sdcard/", "/var/", "/tmp/", "/users/", "/home/", "c:\\", "d:\\"} {
		if strings.Contains(lower, prefix) {
			return true
		}
	}
	return false
}

func decodeRequest(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, errors.New("transfers: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return req, err
	}
	return req, req.Validate()
}

// Definition returns the compiled extension definition with embedded native
// adapter sources and authoritative Go request/result validation callbacks.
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
			_, err := decodeRequest(operation)
			return err
		},
		AcceptService: func(operation extension.ServiceOperation, result string) error {
			req, err := decodeRequest(operation)
			if err != nil {
				return err
			}
			res, err := DecodeResult(result)
			if err != nil {
				return err
			}
			return req.Accept(res)
		},
	}
}
