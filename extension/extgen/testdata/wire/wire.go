// Package wire is a fixture for the extgen tests: it is parsed, never built.
package wire

import (
	"encoding/json"
	"time"
)

// Operation names one service request. It has no constants, so it stays a
// plain string.
type Operation string

// Mode is a string enum.
type Mode string

const (
	ModeFast Mode = "fast"
	ModeSafe Mode = "safe"
)

// Priority is an integer enum.
type Priority int

const (
	PriorityLow Priority = iota
	PriorityHigh
)

// Tags is a named slice.
type Tags []string

// Request is a typed service payload.
//
//gofastr:extgen
type Request struct {
	Operation     Operation          `json:"operation"`
	Networks      []string           `json:"networks"`
	CountryCode   string             `json:"countryCode,omitempty"`
	AmountMinor   int64              `json:"amountMinor"`
	Retries       int32              `json:"retries"`
	Scale         float32            `json:"scale"`
	Ratio         float64            `json:"ratio,omitempty"`
	Count         int                `json:"count"`
	Enabled       bool               `json:"enabled"`
	Limit         *int               `json:"limit"`
	LineItems     []LineItem         `json:"lineItems,omitempty"`
	Labels        map[string]string  `json:"labels"`
	Groups        map[string][]int64 `json:"groups,omitempty"`
	Matrix        [][]float64        `json:"matrix"`
	Maybe         []*LineItem        `json:"maybe"`
	Tags          Tags               `json:"tags"`
	Default       string             `json:"default"`
	Class         bool               `json:"class,omitempty"`
	ID            string             `json:"id"`
	TokenJSON     string             `json:"tokenJSON"`
	HTTPStatus    int                `json:"status"`
	NoTag         string
	Ignored       string `json:"-"`
	unexported    string
	At            time.Time       `json:"-"`
	Callback      func()          `json:"-"`
	TimeoutMillis int             `json:"timeoutMillis,omitzero"`
	Mode          Mode            `json:"mode"`
	Fallback      *Mode           `json:"fallback,omitempty"`
	Priority      Priority        `json:"priority"`
	Blob          []byte          `json:"blob"`
	Thumbnail     []byte          `json:"thumbnail,omitempty"`
	Size          uint64          `json:"size"`
	Small         uint32          `json:"small"`
	Plain         uint            `json:"plain"`
	Extra         json.RawMessage `json:"extra"`
	Note          json.RawMessage `json:"note,omitempty"`
}

// LineItem is reached from Request.
type LineItem struct {
	Label       string `json:"label"`
	AmountMinor int64  `json:"amountMinor"`
}

// Result is the typed service result.
//
//gofastr:extgen
type Result struct {
	Operation Operation      `json:"operation"`
	Ready     *bool          `json:"ready,omitempty"`
	Payment   *PaymentResult `json:"payment,omitempty"`
}

// PaymentResult is reached from Result.
type PaymentResult struct {
	Provider string `json:"provider"`
	Last4    string `json:"last4,omitempty"`
}

// Config is exported but not marked, so it is left out.
type Config struct {
	Hook func()
}
