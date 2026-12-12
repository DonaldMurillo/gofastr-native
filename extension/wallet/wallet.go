// Package wallet provides a compiled device service extension (gofastr.wallet/v1)
// for bounded wallet payment flows with typed readiness, cancellation,
// completion, and sensitive-result handling.
//
// UIKit uses PassKit with a merchant ID and name configured in the app bundle.
// Android hosts supply Google Pay via GofastrWallet.installProvider.
// WebView hosts settle wallet requests as unsupported.
//
// Apple Pay completes only after the host's processor approves authorization.
// Google Pay returns a token for the application's backend to authorize.
// Neither result confirms capture.
package wallet

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Name is the compiled service extension identity and capability.
const Name = "gofastr.wallet/v1"

// Bounds enforced on every wallet configuration, request, and payment result.
const (
	// MaxAmountMinor caps monetary amounts in integer minor units (e.g., cents)
	// to prevent integer overflow. Floating-point amounts are never accepted.
	MaxAmountMinor int64 = 999_999_999_99

	MaxMerchantNameBytes      = 128
	MaxNetworks               = 6
	MaxLineItems              = 16
	MaxLineItemLabelBytes     = 96
	MaxGatewayBytes           = 64
	MaxGatewayParameters      = 8
	MaxGatewayParamKeyBytes   = 64
	MaxGatewayParamValueBytes = 256

	MinTimeoutMillis     = 1
	DefaultTimeoutMillis = 60_000
	MaxTimeoutMillis     = 120_000

	// MaxTokenJSONBytes bounds the opaque payment token JSON returned by the
	// wallet provider (32 KiB).
	MaxTokenJSONBytes = 32768
)

// Operation identifies a wallet service operation.
type Operation string

const (
	// CanPay checks wallet readiness without displaying UI or prompting.
	CanPay Operation = "can-pay"
	// Pay presents the explicit foreground wallet payment sheet.
	Pay Operation = "pay"
)

// Environment distinguishes sandbox/test wallet flows from live production.
// It is fixed once at registration time via Config so runtime requests cannot
// switch between test and production wallets.
type Environment string

const (
	EnvironmentTest       Environment = "test"
	EnvironmentProduction Environment = "production"
)

// Provider identifies the wallet provider reporting readiness or a payment token.
type Provider string

const (
	ProviderGooglePay Provider = "google-pay"
	ProviderApplePay  Provider = "apple-pay"
	ProviderNone      Provider = "none"
)

// Network identifies a supported payment card network.
type Network string

const (
	NetworkVisa       Network = "visa"
	NetworkMastercard Network = "mastercard"
	NetworkAmex       Network = "amex"
	NetworkDiscover   Network = "discover"
	NetworkJCB        Network = "jcb"
	NetworkInterac    Network = "interac"
)

var allowedNetworks = []Network{
	NetworkVisa,
	NetworkMastercard,
	NetworkAmex,
	NetworkDiscover,
	NetworkJCB,
	NetworkInterac,
}

var last4Pattern = regexp.MustCompile(`^[0-9]{4}$`)

// Config fixes the wallet environment, merchant display name, and payment
// gateway parameters at application registration time. Runtime requests cannot
// carry or override these fields.
type Config struct {
	Environment       Environment
	MerchantName      string
	Gateway           string
	GatewayParameters map[string]string
}

// Validate checks every field and bound of cfg. Errors are fixed, non-sensitive
// messages that never echo gateway parameter values.
func (cfg Config) Validate() error {
	if !validEnvironment(cfg.Environment) {
		return errors.New("wallet: environment must be test or production")
	}
	if len(cfg.MerchantName) == 0 || strings.TrimSpace(cfg.MerchantName) == "" || !uitext.Plain(cfg.MerchantName, MaxMerchantNameBytes) {
		return errors.New("wallet: invalid merchant name")
	}
	if len(cfg.Gateway) == 0 || !uitext.Token(cfg.Gateway, MaxGatewayBytes) {
		return errors.New("wallet: invalid gateway")
	}
	if len(cfg.GatewayParameters) > MaxGatewayParameters {
		return errors.New("wallet: too many gateway parameters")
	}
	for k, v := range cfg.GatewayParameters {
		if len(k) == 0 || !uitext.Token(k, MaxGatewayParamKeyBytes) {
			return errors.New("wallet: invalid gateway parameter key")
		}
		if len(v) == 0 || !uitext.Plain(v, MaxGatewayParamValueBytes) {
			return errors.New("wallet: invalid gateway parameter value")
		}
	}
	return nil
}

// Redacted returns a copy of cfg with gateway parameter values masked.
func (cfg Config) Redacted() Config {
	out := cfg.clone()
	for k := range out.GatewayParameters {
		out.GatewayParameters[k] = "[REDACTED]"
	}
	return out
}

// String formats cfg without exposing gateway parameter values.
func (cfg Config) String() string {
	return fmt.Sprintf("wallet.Config{environment:%q merchant:%q gateway:%q params:%d}",
		cfg.Environment, cfg.MerchantName, cfg.Gateway, len(cfg.GatewayParameters))
}

// GoString formats cfg without exposing gateway parameter values.
func (cfg Config) GoString() string {
	return cfg.String()
}

func (cfg Config) clone() Config {
	out := cfg
	if cfg.GatewayParameters != nil {
		out.GatewayParameters = maps.Clone(cfg.GatewayParameters)
	}
	return out
}

// LineItem describes one display line on the wallet payment sheet.
// AmountMinor uses integer minor units and must be non-zero within
// [-MaxAmountMinor, MaxAmountMinor] (negative values permit discounts).
// When LineItems are present on a Pay request, their AmountMinor values must
// sum to the request's AmountMinor. Each price must fit Google Pay's format
// without rounding.
type LineItem struct {
	Label       string `json:"label"`
	AmountMinor int64  `json:"amountMinor"`
}

// Request is the typed payload for a gofastr.wallet/v1 service operation.
// Environment, merchant, and gateway configuration are fixed at registration
// time via Config and are never sent in runtime requests.
type Request struct {
	Operation     Operation  `json:"operation"`
	Networks      []Network  `json:"networks"`
	CountryCode   string     `json:"countryCode,omitempty"`
	CurrencyCode  string     `json:"currencyCode,omitempty"`
	AmountMinor   int64      `json:"amountMinor,omitempty"`
	LineItems     []LineItem `json:"lineItems,omitempty"`
	TimeoutMillis int        `json:"timeoutMillis,omitempty"`
}

// PaymentResult reports processor approval for Apple Pay or a sensitive
// Google Pay token for backend authorization. Never authorize an approved
// payment again. Consult the processor for capture and settlement status.
// Last4 is card data and applications should not persist it.
type PaymentResult struct {
	Provider            Provider `json:"provider"`
	ProcessorAuthorized bool     `json:"processorAuthorized,omitempty"`
	TokenJSON           string   `json:"tokenJSON,omitempty"`
	Network             Network  `json:"network"`
	Last4               string   `json:"last4,omitempty"`
}

// Result is the typed payload decoded from nativeui.ServiceResult.Extension
// when a wallet operation completes.
type Result struct {
	Operation Operation      `json:"operation"`
	Ready     *bool          `json:"ready,omitempty"`
	Provider  Provider       `json:"provider,omitempty"`
	Payment   *PaymentResult `json:"payment,omitempty"`
}

//go:embed gofastr-native.extension.json GofastrWallet.java WalletPolicy.java GofastrWallet.swift
var assets embed.FS

// Definition validates cfg once at registration time and returns the compiled
// service extension definition and authoritative Go request/result policy.
func Definition(cfg Config) (extension.Definition, error) {
	if err := cfg.Validate(); err != nil {
		return extension.Definition{}, err
	}
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		return extension.Definition{}, err
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		return extension.Definition{}, err
	}
	return extension.Definition{
		Manifest:               manifest,
		Assets:                 assets,
		ValidateService:        validateService,
		AcceptService:          acceptService,
		RequiresExplicitAction: requiresExplicitAction,
	}, nil
}

// Service validates req and encodes it as an extension.ServiceOperation for
// nativeui.ServiceRequest.Extension. For Pay requests with TimeoutMillis == 0,
// TimeoutMillis defaults to DefaultTimeoutMillis (60000).
func Service(req Request) (*extension.ServiceOperation, error) {
	normalized := req.clone()
	if normalized.Operation == Pay && normalized.TimeoutMillis == 0 {
		normalized.TimeoutMillis = DefaultTimeoutMillis
	}
	if err := normalized.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return nil, errors.New("wallet: failed to encode request")
	}
	if len(payload) > extension.MaxPayload {
		return nil, errors.New("wallet: request exceeds payload limit")
	}
	op := extension.ServiceOperation{Name: Name, Payload: string(payload)}
	if err := validateService(op); err != nil {
		return nil, err
	}
	return &op, nil
}

// ParseResult strictly decodes and structurally validates the raw JSON from
// nativeui.ServiceResult.Extension. Returned errors are fixed, non-sensitive
// messages that never include raw token JSON or card digits.
func ParseResult(raw string) (Result, error) {
	var res Result
	if err := extension.DecodeResult(raw, &res); err != nil {
		return Result{}, errors.New("wallet: invalid result payload")
	}
	if err := res.Validate(); err != nil {
		return Result{}, err
	}
	return res, nil
}

// DecodeResult decodes a completed nativeui.ServiceResult produced by this
// extension. Non-completed outcomes and malformed payloads return fixed,
// non-sensitive errors that never include raw token JSON or card digits.
func DecodeResult(res *nativeui.ServiceResult) (Result, error) {
	if res == nil {
		return Result{}, errors.New("wallet: missing service result")
	}
	if res.Status != nativeui.EffectCompleted {
		return Result{}, errors.New("wallet: service did not complete")
	}
	return ParseResult(res.Extension)
}

// Validate checks every field and bound of req.
func (req Request) Validate() error {
	if err := validateNetworks(req.Networks); err != nil {
		return err
	}
	switch req.Operation {
	case CanPay:
		if req.CountryCode != "" || req.CurrencyCode != "" ||
			req.AmountMinor != 0 || len(req.LineItems) > 0 || req.TimeoutMillis != 0 {
			return errors.New("wallet: can-pay request must not include payment fields")
		}
		return nil
	case Pay:
		if !ValidCountryCode(req.CountryCode) {
			return errors.New("wallet: invalid country code")
		}
		exponent, ok := CurrencyMinorUnits(req.CurrencyCode)
		if !ok {
			return errors.New("wallet: invalid currency code")
		}
		if req.AmountMinor <= 0 || req.AmountMinor > MaxAmountMinor {
			return errors.New("wallet: amountMinor must be positive and within bounds")
		}
		// Google Pay allows whole numbers or two fractional digits.
		if exponent == 3 && req.AmountMinor%10 != 0 {
			return errors.New("wallet: amountMinor cannot be represented as a Google Pay price")
		}
		if len(req.LineItems) > MaxLineItems {
			return errors.New("wallet: too many line items")
		}
		if len(req.LineItems) > 0 {
			var sum int64
			for _, item := range req.LineItems {
				if len(item.Label) == 0 || strings.TrimSpace(item.Label) == "" || !uitext.Plain(item.Label, MaxLineItemLabelBytes) {
					return errors.New("wallet: invalid line item label")
				}
				if item.AmountMinor == 0 || item.AmountMinor < -MaxAmountMinor || item.AmountMinor > MaxAmountMinor {
					return errors.New("wallet: invalid line item amount")
				}
				if exponent == 3 && item.AmountMinor%10 != 0 {
					return errors.New("wallet: line item amount cannot be represented as a Google Pay price")
				}
				sum += item.AmountMinor
			}
			if sum != req.AmountMinor {
				return errors.New("wallet: line items must sum to amountMinor")
			}
		}
		if req.TimeoutMillis < 0 || req.TimeoutMillis > MaxTimeoutMillis {
			return errors.New("wallet: invalid timeout")
		}
		return nil
	default:
		return errors.New("wallet: unknown operation")
	}
}

// EffectiveTimeoutMillis returns the bounded timeout for a Pay request,
// resolving 0 to DefaultTimeoutMillis.
func (req Request) EffectiveTimeoutMillis() int {
	if req.Operation != Pay {
		return 0
	}
	if req.TimeoutMillis == 0 {
		return DefaultTimeoutMillis
	}
	return req.TimeoutMillis
}

// Accept validates that res is a valid completed result matching req,
// including operation identity and allowed card network enforcement.
// Returned errors never include raw token JSON or card digits.
func (req Request) Accept(res Result) error {
	if err := req.Validate(); err != nil {
		return err
	}
	if err := res.Validate(); err != nil {
		return err
	}
	if res.Operation != req.Operation {
		return errors.New("wallet: result operation does not match request")
	}
	if req.Operation == Pay {
		if !slices.Contains(req.Networks, res.Payment.Network) {
			return errors.New("wallet: payment network not allowed")
		}
	}
	return nil
}

// Validate checks structural and field bounds on res without consulting a
// specific request. Errors never include raw token JSON or card digits.
func (res Result) Validate() error {
	switch res.Operation {
	case CanPay:
		if res.Payment != nil {
			return errors.New("wallet: readiness result must not include payment payload")
		}
		if res.Ready == nil {
			return errors.New("wallet: readiness result missing ready flag")
		}
		if *res.Ready {
			if !validActiveProvider(res.Provider) {
				return errors.New("wallet: invalid wallet provider")
			}
		} else {
			if !validReadinessProvider(res.Provider) {
				return errors.New("wallet: invalid wallet provider")
			}
		}
		return nil
	case Pay:
		if res.Ready != nil || res.Provider != "" {
			return errors.New("wallet: payment result must not include readiness fields")
		}
		if res.Payment == nil {
			return errors.New("wallet: missing payment result")
		}
		if !validActiveProvider(res.Payment.Provider) {
			return errors.New("wallet: invalid payment provider")
		}
		if res.Payment.Provider == ProviderApplePay {
			if !res.Payment.ProcessorAuthorized || res.Payment.TokenJSON != "" || res.Payment.Last4 != "" {
				return errors.New("wallet: invalid Apple Pay authorization")
			}
		} else if res.Payment.ProcessorAuthorized || !validJSONObject(res.Payment.TokenJSON) {
			return errors.New("wallet: invalid payment token")
		}
		if !validNetwork(res.Payment.Network) {
			return errors.New("wallet: invalid payment network")
		}
		if res.Payment.Last4 != "" && !last4Pattern.MatchString(res.Payment.Last4) {
			return errors.New("wallet: invalid card last4")
		}
		return nil
	default:
		return errors.New("wallet: unknown result operation")
	}
}

// IsReady reports whether a can-pay result indicated wallet readiness.
func (res Result) IsReady() bool {
	return res.Ready != nil && *res.Ready
}

// Redacted returns a copy of p with sensitive TokenJSON and Last4 masked.
func (p PaymentResult) Redacted() PaymentResult {
	out := p
	if out.TokenJSON != "" {
		out.TokenJSON = "[REDACTED]"
	}
	if out.Last4 != "" {
		out.Last4 = "****"
	}
	return out
}

// String formats p without exposing raw TokenJSON or card digits.
func (p PaymentResult) String() string {
	r := p.Redacted()
	return fmt.Sprintf("wallet.PaymentResult{provider:%q network:%q token:%q last4:%q}", r.Provider, r.Network, r.TokenJSON, r.Last4)
}

// GoString formats p without exposing raw TokenJSON or card digits.
func (p PaymentResult) GoString() string {
	return p.String()
}

// Redacted returns a copy of res with any sensitive payment token and card
// digits masked.
func (res Result) Redacted() Result {
	out := Result{
		Operation: res.Operation,
		Provider:  res.Provider,
	}
	if res.Ready != nil {
		v := *res.Ready
		out.Ready = &v
	}
	if res.Payment != nil {
		redacted := res.Payment.Redacted()
		out.Payment = &redacted
	}
	return out
}

// String formats res without exposing sensitive payment token JSON or card digits.
func (res Result) String() string {
	r := res.Redacted()
	if r.Operation == CanPay {
		return fmt.Sprintf("wallet.Result{operation:%q ready:%t provider:%q}", r.Operation, r.IsReady(), r.Provider)
	}
	if r.Payment != nil {
		return fmt.Sprintf("wallet.Result{operation:%q payment:%s}", r.Operation, r.Payment.String())
	}
	return fmt.Sprintf("wallet.Result{operation:%q}", r.Operation)
}

// GoString formats res without exposing sensitive payment token JSON or card digits.
func (res Result) GoString() string {
	return res.String()
}

// Redacted returns a copy of req.
func (req Request) Redacted() Request {
	return req.clone()
}

// String formats req safely for logs and debugging.
func (req Request) String() string {
	return fmt.Sprintf("wallet.Request{operation:%q networks:%v amountMinor:%d currency:%q country:%q lineItems:%d}",
		req.Operation, req.Networks, req.AmountMinor, req.CurrencyCode, req.CountryCode, len(req.LineItems))
}

// GoString formats req safely for logs and debugging.
func (req Request) GoString() string {
	return req.String()
}

func (req Request) clone() Request {
	out := req
	if req.Networks != nil {
		out.Networks = slices.Clone(req.Networks)
	}
	if req.LineItems != nil {
		out.LineItems = slices.Clone(req.LineItems)
	}
	return out
}

func decodeRequest(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, errors.New("wallet: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return Request{}, errors.New("wallet: invalid request payload")
	}
	if err := req.Validate(); err != nil {
		return Request{}, err
	}
	return req, nil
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
	res, err := ParseResult(raw)
	if err != nil {
		return err
	}
	return req.Accept(res)
}

func requiresExplicitAction(operation extension.ServiceOperation) bool {
	req, err := decodeRequest(operation)
	if err != nil {
		return true
	}
	return req.Operation == Pay
}

func validEnvironment(env Environment) bool {
	return env == EnvironmentTest || env == EnvironmentProduction
}

func validNetwork(network Network) bool {
	return slices.Contains(allowedNetworks, network)
}

func validateNetworks(networks []Network) error {
	if len(networks) == 0 || len(networks) > MaxNetworks {
		return errors.New("wallet: networks must contain 1 to 6 supported networks")
	}
	for i, n := range networks {
		if !validNetwork(n) || slices.Contains(networks[:i], n) {
			return errors.New("wallet: unknown or duplicate network")
		}
	}
	return nil
}

func validActiveProvider(p Provider) bool {
	return p == ProviderGooglePay || p == ProviderApplePay
}

func validReadinessProvider(p Provider) bool {
	return p == ProviderGooglePay || p == ProviderApplePay || p == ProviderNone
}

func validJSONObject(raw string) bool {
	if len(raw) == 0 || len(raw) > MaxTokenJSONBytes || !utf8.ValidString(raw) || strings.ContainsRune(raw, '\x00') {
		return false
	}
	trimmed := strings.TrimLeft(raw, " \t\r\n")
	return strings.HasPrefix(trimmed, "{") && json.Valid([]byte(raw))
}
