package wallet_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/wallet"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func validConfig() wallet.Config {
	return wallet.Config{
		Environment:  wallet.EnvironmentTest,
		MerchantName: "Acme Coffee Roasters",
		Gateway:      "example-psp",
		GatewayParameters: map[string]string{
			"gatewayMerchantId": "merchant_secret_123",
		},
	}
}

func mustDefinition(t *testing.T, cfg wallet.Config) extension.Definition {
	t.Helper()
	def, err := wallet.Definition(cfg)
	if err != nil {
		t.Fatalf("wallet.Definition failed: %v", err)
	}
	return def
}

func validCanPay() wallet.Request {
	return wallet.Request{
		Operation: wallet.CanPay,
		Networks:  []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard},
	}
}

func validPay() wallet.Request {
	return wallet.Request{
		Operation:    wallet.Pay,
		Networks:     []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex},
		CountryCode:  "US",
		CurrencyCode: "USD",
		AmountMinor:  1299,
		LineItems: []wallet.LineItem{
			{Label: "Espresso Beans", AmountMinor: 1499},
			{Label: "Member Discount", AmountMinor: -200},
		},
	}
}

func boolPtr(v bool) *bool { return &v }

func TestLibraryContractAndLint(t *testing.T) {
	def := mustDefinition(t, validConfig())
	extensiontest.Check(t, def)

	problems := extensionlint.Static(def.Manifest, def.Assets)
	if errs := extensionlint.Errors(problems); len(errs) > 0 {
		t.Fatalf("unexpected static lint errors: %v", errs)
	}
	if def.Manifest.Name != wallet.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.APIVersion() != extension.APIVersion {
		t.Fatalf("unexpected manifest: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrWallet" {
		t.Fatalf("unexpected android manifest: %+v", def.Manifest.Android)
	}
	if !def.Manifest.HasIOS() || def.Manifest.IOS.Factory != "GofastrWallet" || def.Manifest.HasWebView() {
		t.Fatalf("expected native wallet adapters only: %+v", def.Manifest)
	}
	if def.RequiresExplicitAction == nil {
		t.Fatal("wallet definition must declare RequiresExplicitAction")
	}
}

func TestConfigValidationAndRedaction(t *testing.T) {
	const gatewaySecret = "TOP_SECRET_CONFIG_GATEWAY_PARAM_XYZ"

	if _, err := wallet.Definition(validConfig()); err != nil {
		t.Fatalf("valid test config rejected: %v", err)
	}
	prod := validConfig()
	prod.Environment = wallet.EnvironmentProduction
	if _, err := wallet.Definition(prod); err != nil {
		t.Fatalf("valid production config rejected: %v", err)
	}

	cases := map[string]func() wallet.Config{
		"missing-env":      func() wallet.Config { c := validConfig(); c.Environment = ""; return c },
		"invalid-env":      func() wallet.Config { c := validConfig(); c.Environment = "sandbox"; return c },
		"empty-merchant":   func() wallet.Config { c := validConfig(); c.MerchantName = ""; return c },
		"blank-merchant":   func() wallet.Config { c := validConfig(); c.MerchantName = "   "; return c },
		"control-merchant": func() wallet.Config { c := validConfig(); c.MerchantName = "Shop\nInc"; return c },
		"long-merchant": func() wallet.Config {
			c := validConfig()
			c.MerchantName = strings.Repeat("a", wallet.MaxMerchantNameBytes+1)
			return c
		},
		"empty-gateway":  func() wallet.Config { c := validConfig(); c.Gateway = ""; return c },
		"unsafe-gateway": func() wallet.Config { c := validConfig(); c.Gateway = "bad gateway!"; return c },
		"long-gateway": func() wallet.Config {
			c := validConfig()
			c.Gateway = strings.Repeat("g", wallet.MaxGatewayBytes+1)
			return c
		},
		"too-many-gw-params": func() wallet.Config {
			c := validConfig()
			c.GatewayParameters = map[string]string{}
			for i := 0; i <= wallet.MaxGatewayParameters; i++ {
				c.GatewayParameters[fmt.Sprintf("k%d", i)] = "v"
			}
			return c
		},
		"unsafe-gw-key": func() wallet.Config {
			c := validConfig()
			c.GatewayParameters = map[string]string{"bad key": gatewaySecret}
			return c
		},
		"long-gw-key": func() wallet.Config {
			c := validConfig()
			c.GatewayParameters = map[string]string{strings.Repeat("k", wallet.MaxGatewayParamKeyBytes+1): gatewaySecret}
			return c
		},
		"empty-gw-val": func() wallet.Config { c := validConfig(); c.GatewayParameters = map[string]string{"k": ""}; return c },
		"control-gw-val": func() wallet.Config {
			c := validConfig()
			c.GatewayParameters = map[string]string{"k": gatewaySecret + "\nb"}
			return c
		},
		"long-gw-val": func() wallet.Config {
			c := validConfig()
			c.GatewayParameters = map[string]string{"k": gatewaySecret + strings.Repeat("v", wallet.MaxGatewayParamValueBytes)}
			return c
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := wallet.Definition(build())
			if err == nil {
				t.Fatalf("case %s accepted invalid config", name)
			}
			if strings.Contains(err.Error(), gatewaySecret) {
				t.Fatalf("config validation error leaked gateway secret: %q", err.Error())
			}
		})
	}

	cfg := validConfig()
	cfg.GatewayParameters = map[string]string{"merchantSecret": gatewaySecret}
	redacted := cfg.Redacted()
	if redacted.GatewayParameters["merchantSecret"] != "[REDACTED]" {
		t.Fatalf("gateway param not redacted: %+v", redacted.GatewayParameters)
	}
	if cfg.GatewayParameters["merchantSecret"] != gatewaySecret {
		t.Fatal("Redacted mutated original Config")
	}
	for _, formatted := range []string{
		fmt.Sprint(cfg),
		fmt.Sprintf("%v", cfg),
		fmt.Sprintf("%+v", cfg),
		fmt.Sprintf("%#v", cfg),
	} {
		if strings.Contains(formatted, gatewaySecret) {
			t.Fatalf("formatted Config leaked gateway secret: %s", formatted)
		}
	}
}

func TestISO4217CurrencyFormattingAndISO3166Countries(t *testing.T) {
	// Minor unit exponents
	for code, want := range map[string]int{
		"JPY": 0, "KRW": 0, "VND": 0, "CLP": 0, "ISK": 0,
		"USD": 2, "EUR": 2, "GBP": 2, "CAD": 2, "AUD": 2, "CHF": 2,
		"KWD": 3, "BHD": 3, "JOD": 3, "OMR": 3, "TND": 3, "IQD": 3, "LYD": 3,
	} {
		got, ok := wallet.CurrencyMinorUnits(code)
		if !ok || got != want {
			t.Fatalf("CurrencyMinorUnits(%q) = (%d, %t), want (%d, true)", code, got, ok, want)
		}
	}
	for _, bad := range []string{"", "ZZZ", "XXX", "XTS", "XAU", "usd", "US", "USDT"} {
		if exp, ok := wallet.CurrencyMinorUnits(bad); ok {
			t.Fatalf("CurrencyMinorUnits(%q) unexpectedly accepted with exp=%d", bad, exp)
		}
		if _, err := wallet.FormatMinorAmount(100, bad); err == nil {
			t.Fatalf("FormatMinorAmount accepted invalid currency %q", bad)
		}
	}

	// Deterministic minor-units-to-decimal formatting
	formatCases := []struct {
		amount   int64
		currency string
		want     string
	}{
		{1299, "USD", "12.99"},
		{5, "USD", "0.05"},
		{100, "EUR", "1.00"},
		{-200, "USD", "-2.00"},
		{500, "JPY", "500"},
		{0, "JPY", "0"},
		{-150, "KRW", "-150"},
		{1500, "KWD", "1.500"},
		{5, "BHD", "0.005"},
		{50, "BHD", "0.050"},
		{-1234, "OMR", "-1.234"},
		{wallet.MaxAmountMinor, "USD", "999999999.99"},
	}
	for _, tc := range formatCases {
		got, err := wallet.FormatMinorAmount(tc.amount, tc.currency)
		if err != nil {
			t.Fatalf("FormatMinorAmount(%d, %q) failed: %v", tc.amount, tc.currency, err)
		}
		if got != tc.want {
			t.Fatalf("FormatMinorAmount(%d, %q) = %q, want %q", tc.amount, tc.currency, got, tc.want)
		}
	}
	if _, err := wallet.FormatMinorAmount(wallet.MaxAmountMinor+1, "USD"); err == nil {
		t.Fatal("FormatMinorAmount accepted overflow amount")
	}
	if _, err := wallet.FormatMinorAmount(-wallet.MaxAmountMinor-1, "USD"); err == nil {
		t.Fatal("FormatMinorAmount accepted negative overflow amount")
	}

	// Country codes
	for _, good := range []string{"US", "GB", "JP", "KW", "BH", "DE", "CA", "AU"} {
		if !wallet.ValidCountryCode(good) {
			t.Fatalf("ValidCountryCode(%q) = false, want true", good)
		}
	}
	for _, bad := range []string{"", "ZZ", "XX", "AA", "UK", "EU", "us", "USA", "U1"} {
		if wallet.ValidCountryCode(bad) {
			t.Fatalf("ValidCountryCode(%q) = true, want false", bad)
		}
	}
}

func TestRequestValidation(t *testing.T) {
	// Valid can-pay
	op, err := wallet.Service(validCanPay())
	if err != nil {
		t.Fatalf("valid can-pay failed: %v", err)
	}
	if op.Name != wallet.Name {
		t.Fatalf("op.Name = %q, want %q", op.Name, wallet.Name)
	}

	// Valid pay defaults timeoutMillis to 60000
	payReq := validPay()
	if payReq.EffectiveTimeoutMillis() != wallet.DefaultTimeoutMillis {
		t.Fatalf("EffectiveTimeoutMillis = %d, want %d", payReq.EffectiveTimeoutMillis(), wallet.DefaultTimeoutMillis)
	}
	op, err = wallet.Service(payReq)
	if err != nil {
		t.Fatalf("valid pay failed: %v", err)
	}
	var decoded wallet.Request
	if err := extension.Decode(op.Payload, &decoded); err != nil {
		t.Fatalf("decode normalized payload: %v", err)
	}
	if decoded.TimeoutMillis != wallet.DefaultTimeoutMillis {
		t.Fatalf("encoded TimeoutMillis = %d, want %d", decoded.TimeoutMillis, wallet.DefaultTimeoutMillis)
	}

	// Valid JPY (0), KWD (3), BHD (3), and max-bound pay without line items
	for _, req := range []wallet.Request{
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "JP", CurrencyCode: "JPY", AmountMinor: 500},
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "KW", CurrencyCode: "KWD", AmountMinor: 1500},
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "BH", CurrencyCode: "BHD", AmountMinor: 2500},
		{
			Operation:     wallet.Pay,
			Networks:      []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex, wallet.NetworkDiscover, wallet.NetworkJCB, wallet.NetworkInterac},
			CountryCode:   "US",
			CurrencyCode:  "USD",
			AmountMinor:   wallet.MaxAmountMinor,
			TimeoutMillis: wallet.MaxTimeoutMillis,
		},
	} {
		if _, err := wallet.Service(req); err != nil {
			t.Fatalf("valid request %v rejected: %v", req, err)
		}
	}

	cases := map[string]func() wallet.Request{
		"unknown-operation": func() wallet.Request { r := validCanPay(); r.Operation = "refund"; return r },
		"empty-networks":    func() wallet.Request { r := validCanPay(); r.Networks = nil; return r },
		"unknown-network":   func() wallet.Request { r := validCanPay(); r.Networks = []wallet.Network{"diners"}; return r },
		"duplicate-network": func() wallet.Request {
			r := validCanPay()
			r.Networks = []wallet.Network{wallet.NetworkVisa, wallet.NetworkVisa}
			return r
		},
		"too-many-networks": func() wallet.Request {
			r := validCanPay()
			r.Networks = []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex, wallet.NetworkDiscover, wallet.NetworkJCB, wallet.NetworkInterac, wallet.NetworkVisa}
			return r
		},
		"can-pay-with-amount":   func() wallet.Request { r := validCanPay(); r.AmountMinor = 100; return r },
		"can-pay-with-country":  func() wallet.Request { r := validCanPay(); r.CountryCode = "US"; return r },
		"can-pay-with-currency": func() wallet.Request { r := validCanPay(); r.CurrencyCode = "USD"; return r },
		"can-pay-with-timeout":  func() wallet.Request { r := validCanPay(); r.TimeoutMillis = 5000; return r },
		"lower-country":         func() wallet.Request { r := validPay(); r.CountryCode = "us"; return r },
		"long-country":          func() wallet.Request { r := validPay(); r.CountryCode = "USA"; return r },
		"digit-country":         func() wallet.Request { r := validPay(); r.CountryCode = "U1"; return r },
		"invalid-country-ZZ":    func() wallet.Request { r := validPay(); r.CountryCode = "ZZ"; return r },
		"lower-currency":        func() wallet.Request { r := validPay(); r.CurrencyCode = "usd"; return r },
		"short-currency":        func() wallet.Request { r := validPay(); r.CurrencyCode = "US"; return r },
		"long-currency":         func() wallet.Request { r := validPay(); r.CurrencyCode = "USDT"; return r },
		"invalid-currency-ZZZ":  func() wallet.Request { r := validPay(); r.CurrencyCode = "ZZZ"; return r },
		"invalid-currency-XXX":  func() wallet.Request { r := validPay(); r.CurrencyCode = "XXX"; return r },
		"zero-amount":           func() wallet.Request { r := validPay(); r.AmountMinor = 0; return r },
		"negative-amount":       func() wallet.Request { r := validPay(); r.AmountMinor = -100; return r },
		"overflow-amount": func() wallet.Request {
			r := validPay()
			r.AmountMinor = wallet.MaxAmountMinor + 1
			r.LineItems = nil
			return r
		},
		"too-many-items": func() wallet.Request {
			r := validPay()
			r.AmountMinor = int64(wallet.MaxLineItems+1) * 100
			r.LineItems = make([]wallet.LineItem, wallet.MaxLineItems+1)
			for i := range r.LineItems {
				r.LineItems[i] = wallet.LineItem{Label: "Item", AmountMinor: 100}
			}
			return r
		},
		"empty-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "  ", AmountMinor: r.AmountMinor}}
			return r
		},
		"control-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "A\tB", AmountMinor: r.AmountMinor}}
			return r
		},
		"long-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: strings.Repeat("x", wallet.MaxLineItemLabelBytes+1), AmountMinor: r.AmountMinor}}
			return r
		},
		"zero-item-amount": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "Item", AmountMinor: r.AmountMinor}, {Label: "Tax", AmountMinor: 0}}
			return r
		},
		"overflow-item-pos": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "Huge", AmountMinor: wallet.MaxAmountMinor + 1}}
			return r
		},
		"overflow-item-neg": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "Huge", AmountMinor: -wallet.MaxAmountMinor - 1}}
			return r
		},
		"line-item-sum-mismatch": func() wallet.Request {
			r := validPay()
			r.AmountMinor = 1299
			r.LineItems = []wallet.LineItem{{Label: "Item", AmountMinor: 1200}}
			return r
		},
		"negative-timeout": func() wallet.Request { r := validPay(); r.TimeoutMillis = -1; return r },
		"overflow-timeout": func() wallet.Request { r := validPay(); r.TimeoutMillis = wallet.MaxTimeoutMillis + 1; return r },
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := wallet.Service(build()); err == nil {
				t.Fatalf("case %s accepted invalid request", name)
			}
		})
	}
}

func TestGooglePayRequestPrices(t *testing.T) {
	for _, tc := range []struct {
		name      string
		currency  string
		amount    int64
		lineItems []wallet.LineItem
		valid     bool
	}{
		{name: "retired ANG", currency: "ANG", amount: 1500},
		{name: "retired BGN", currency: "BGN", amount: 1500},
		{name: "whole yen", currency: "JPY", amount: 501, valid: true},
		{name: "dollars and cents", currency: "USD", amount: 1501, valid: true},
		{name: "exact three-decimal currency", currency: "KWD", amount: 1510, valid: true},
		{name: "inexact total", currency: "KWD", amount: 1501},
		{
			name: "exact line items", currency: "KWD", amount: 1500, valid: true,
			lineItems: []wallet.LineItem{{Label: "Item", AmountMinor: 1510}, {Label: "Discount", AmountMinor: -10}},
		},
		{
			name: "inexact line items", currency: "KWD", amount: 1500,
			lineItems: []wallet.LineItem{{Label: "Item", AmountMinor: 1501}, {Label: "Discount", AmountMinor: -1}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := validPay()
			req.CurrencyCode, req.AmountMinor, req.LineItems = tc.currency, tc.amount, tc.lineItems
			if _, err := wallet.Service(req); (err == nil) != tc.valid {
				t.Fatalf("Service(%s %d) returned %v, want valid=%t", tc.currency, tc.amount, err, tc.valid)
			}
		})
	}
}

func TestRawPayloadRejectsFloatConfigSmugglingAndUnknownFields(t *testing.T) {
	reg, err := extension.New(mustDefinition(t, validConfig()))
	if err != nil {
		t.Fatal(err)
	}
	badPayloads := map[string]string{
		"float-amount":       `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":12.34}`,
		"unknown-field":      `{"operation":"can-pay","networks":["visa"],"extra":true}`,
		"smuggled-env":       `{"operation":"can-pay","environment":"production","networks":["visa"]}`,
		"smuggled-merchant":  `{"operation":"pay","networks":["visa"],"merchantName":"Evil","countryCode":"US","currencyCode":"USD","amountMinor":100}`,
		"smuggled-gateway":   `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":100,"gateway":"evil-psp"}`,
		"smuggled-gw-params": `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":100,"gatewayParameters":{"a":"b"}}`,
		"trailing-json":      `{"operation":"can-pay","networks":["visa"]}{}`,
		"wrong-name":         `{"operation":"can-pay","networks":["visa"]}`,
	}
	for name, payload := range badPayloads {
		op := extension.ServiceOperation{Name: wallet.Name, Payload: payload}
		if name == "wrong-name" {
			op.Name = "gofastr.other/v1"
		}
		if err := reg.ValidateService(op); err == nil {
			t.Fatalf("%s unexpectedly accepted", name)
		}
	}
}

func TestResultValidationAndNonSensitiveErrors(t *testing.T) {
	const (
		secretToken  = "SECRET_WALLET_TOKEN_987654321"
		secretDigits = "4242"
	)

	canPayReq := validCanPay()
	payReq := validPay()

	// Valid can-pay results
	for _, raw := range []string{
		`{"operation":"can-pay","ready":true,"provider":"google-pay"}`,
		`{"operation":"can-pay","ready":true,"provider":"apple-pay"}`,
		`{"operation":"can-pay","ready":false,"provider":"none"}`,
		`{"operation":"can-pay","ready":false,"provider":"google-pay"}`,
	} {
		res, err := wallet.DecodeResult(&nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: raw})
		if err != nil {
			t.Fatalf("DecodeResult(%s) failed: %v", raw, err)
		}
		if err := canPayReq.Accept(res); err != nil {
			t.Fatalf("Accept(%s) failed: %v", raw, err)
		}
	}

	// Valid pay result with and without last4
	validToken := fmt.Sprintf(`{"protocolVersion":"ECv2","signature":"%s","signedMessage":"{\"tag\":\"ok\"}"}`, secretToken)
	payResultObj := wallet.Result{
		Operation: wallet.Pay,
		Payment: &wallet.PaymentResult{
			Provider:  wallet.ProviderGooglePay,
			TokenJSON: validToken,
			Network:   wallet.NetworkVisa,
			Last4:     secretDigits,
		},
	}
	rawPayResult, err := json.Marshal(payResultObj)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := wallet.DecodeResult(&nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: string(rawPayResult)})
	if err != nil {
		t.Fatalf("valid pay DecodeResult failed: %v", err)
	}
	if err := payReq.Accept(decoded); err != nil {
		t.Fatalf("valid pay Accept failed: %v", err)
	}
	if decoded.Payment.TokenJSON != validToken || decoded.Payment.Last4 != secretDigits {
		t.Fatal("decoded pay result mismatch")
	}

	// Valid pay result at exact 32 KiB token boundary without last4
	prefix := `{"d":"`
	suffix := `"}`
	maxToken := prefix + strings.Repeat("a", wallet.MaxTokenJSONBytes-len(prefix)-len(suffix)) + suffix
	if len(maxToken) != wallet.MaxTokenJSONBytes {
		t.Fatalf("maxToken len = %d", len(maxToken))
	}
	maxRes := wallet.Result{
		Operation: wallet.Pay,
		Payment: &wallet.PaymentResult{
			Provider:  wallet.ProviderGooglePay,
			TokenJSON: maxToken,
			Network:   wallet.NetworkMastercard,
		},
	}
	if err := payReq.Accept(maxRes); err != nil {
		t.Fatalf("exact 32 KiB token rejected: %v", err)
	}

	// Non-completed ServiceResult rejected
	if _, err := wallet.DecodeResult(nil); err == nil {
		t.Fatal("nil ServiceResult accepted")
	}
	for _, status := range []nativeui.EffectStatus{nativeui.EffectCancelled, nativeui.EffectDenied, nativeui.EffectUnsupported, nativeui.EffectFailed} {
		if _, err := wallet.DecodeResult(&nativeui.ServiceResult{Status: status, Extension: string(rawPayResult)}); err == nil {
			t.Fatalf("non-completed status %q accepted", status)
		}
	}

	oversizedToken := prefix + strings.Repeat("a", wallet.MaxTokenJSONBytes-len(prefix)-len(suffix)+1) + suffix
	oversizedWithSecret := `{"s":"` + secretToken + strings.Repeat("z", wallet.MaxTokenJSONBytes) + `"}`

	assertNoLeak := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		msg := err.Error()
		for _, needle := range []string{secretToken, secretDigits} {
			if strings.Contains(msg, needle) {
				t.Fatalf("sensitive value %q leaked in error %q", needle, msg)
			}
		}
	}

	badPayResults := map[string]wallet.Result{
		"empty-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: "", Network: wallet.NetworkVisa, Last4: secretDigits},
		},
		"non-json-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: "not-json-" + secretToken, Network: wallet.NetworkVisa, Last4: secretDigits},
		},
		"array-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: `["` + secretToken + `"]`, Network: wallet.NetworkVisa},
		},
		"trailing-json-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: `{"a":"` + secretToken + `"}{"b":2}`, Network: wallet.NetworkVisa},
		},
		"nul-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: "{\"a\":\"" + secretToken + "\x00\"}", Network: wallet.NetworkVisa},
		},
		"oversized-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: oversizedToken, Network: wallet.NetworkVisa},
		},
		"oversized-secret-token": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: oversizedWithSecret, Network: wallet.NetworkVisa},
		},
		"unallowed-network": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkJCB, Last4: secretDigits},
		},
		"unknown-network": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: "bogus"},
		},
		"provider-none": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderNone, TokenJSON: validToken, Network: wallet.NetworkVisa},
		},
		"last4-short": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa, Last4: "424"},
		},
		"last4-long": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa, Last4: "42421"},
		},
		"last4-alpha": {
			Operation: wallet.Pay,
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa, Last4: "42a2"},
		},
		"pay-with-ready": {
			Operation: wallet.Pay,
			Ready:     boolPtr(true),
			Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa},
		},
		"pay-missing-payment": {
			Operation: wallet.Pay,
		},
		"op-mismatch": {
			Operation: wallet.CanPay,
			Ready:     boolPtr(true),
			Provider:  wallet.ProviderGooglePay,
		},
	}
	for name, bad := range badPayResults {
		t.Run(name, func(t *testing.T) {
			assertNoLeak(t, payReq.Accept(bad))
		})
	}
	// Result.Validate directly rejects unknown network too.
	assertNoLeak(t, badPayResults["unknown-network"].Validate())

	op, err := wallet.Service(payReq)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := extension.New(mustDefinition(t, validConfig()))
	if err != nil {
		t.Fatal(err)
	}
	for name, badRaw := range map[string]string{
		"malformed-json":     `{"operation":"pay","payment":{"tokenJSON":"` + secretToken,
		"unknown-field":      `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"{\"a\":1}","network":"visa"},"` + secretToken + `":1}`,
		"trailing-result":    string(rawPayResult) + `{"x":"` + secretToken + `"}`,
		"canpay-missing":     `{"operation":"can-pay","provider":"google-pay"}`,
		"canpay-ready-none":  `{"operation":"can-pay","ready":true,"provider":"none"}`,
		"canpay-has-payment": `{"operation":"can-pay","ready":true,"provider":"google-pay","payment":{"provider":"google-pay","tokenJSON":"{\"t\":\"` + secretToken + `\"}","network":"visa"}}`,
	} {
		t.Run("raw-"+name, func(t *testing.T) {
			_, err := wallet.ParseResult(badRaw)
			assertNoLeak(t, err)
			assertNoLeak(t, reg.AcceptService(*op, badRaw))
		})
	}
}

func TestRedactionAndFormatting(t *testing.T) {
	const (
		secretToken  = "TOP_SECRET_PAYMENT_TOKEN_12345"
		secretDigits = "9876"
	)
	res := wallet.Result{
		Operation: wallet.Pay,
		Payment: &wallet.PaymentResult{
			Provider:  wallet.ProviderGooglePay,
			TokenJSON: `{"signature":"` + secretToken + `"}`,
			Network:   wallet.NetworkVisa,
			Last4:     secretDigits,
		},
	}

	redacted := res.Redacted()
	if redacted.Payment.TokenJSON != "[REDACTED]" || redacted.Payment.Last4 != "****" {
		t.Fatalf("unexpected redacted payment: %+v", redacted.Payment)
	}
	if !strings.Contains(res.Payment.TokenJSON, secretToken) || res.Payment.Last4 != secretDigits {
		t.Fatal("Redacted mutated original Result")
	}

	for _, formatted := range []string{
		fmt.Sprint(res),
		fmt.Sprintf("%v", res),
		fmt.Sprintf("%+v", res),
		fmt.Sprintf("%#v", res),
		fmt.Sprint(*res.Payment),
		fmt.Sprintf("%#v", *res.Payment),
	} {
		if strings.Contains(formatted, secretToken) || strings.Contains(formatted, secretDigits) {
			t.Fatalf("formatted output leaked sensitive data: %s", formatted)
		}
	}
}

func TestPayRefusedFromContinuationAndFileDrop(t *testing.T) {
	def := mustDefinition(t, validConfig())
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{def}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:          "Checkout",
				Text:           "Wallet action test.",
				FileDropAction: "drop-pay",
				Actions: []nativeui.Action{
					{ID: "can-pay-then-pay", Label: "Check then pay"},
					{ID: "can-pay-then-can-pay", Label: "Check twice"},
					{ID: "drop-pay", Label: "Drop invoice"},
					{ID: "pick-pay", Label: "Pick invoice"},
					{ID: "pay", Label: "Pay now"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"can-pay-then-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validCanPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "chain-pay", Extension: op}}, nil
			},
			"can-pay-then-can-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validCanPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "chain-can-pay", Extension: op}}, nil
			},
			"drop-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
			"pick-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick-file", Pick: &files.Pick{Title: "Invoice", MaxBytes: 1024}}}, nil
			},
			"pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick-file": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				op, err := wallet.Service(validPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"chain-pay": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				op, err := wallet.Service(validPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
			"chain-can-pay": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				op, err := wallet.Service(validCanPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
			"wallet": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Done"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. ServiceRespond continuation returning wallet.Pay MUST be refused.
	session := nativeuitest.Open(t, app, "/", "android", wallet.Name)
	issuedCanPay := session.Action("can-pay-then-pay", nil)
	if issuedCanPay.Error != nil || issuedCanPay.ServiceID == "" {
		t.Fatalf("initial can-pay failed: %+v", issuedCanPay)
	}
	chainedPay := session.ServiceResult(issuedCanPay, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`,
	})
	if chainedPay.Error == nil || chainedPay.Error.Code != "invalid_request" {
		t.Fatalf("continuation returning wallet.Pay must fail with invalid_request, got: %+v", chainedPay)
	}
	if chainedPay.ServiceID != "" || (chainedPay.Response != nil && chainedPay.Response.Service != nil) {
		t.Fatalf("refused continuation must not emit a wallet service request: %+v", chainedPay)
	}

	// 2. ServiceRespond continuation returning wallet.CanPay is allowed (no-UI readiness).
	issuedCanPay2 := session.Action("can-pay-then-can-pay", nil)
	if issuedCanPay2.Error != nil || issuedCanPay2.ServiceID == "" {
		t.Fatalf("initial can-pay failed: %+v", issuedCanPay2)
	}
	chainedCanPay := session.ServiceResult(issuedCanPay2, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`,
	})
	if chainedCanPay.Error != nil || chainedCanPay.ServiceID == "" {
		t.Fatalf("continuation returning wallet.CanPay failed: %+v", chainedCanPay)
	}
	if settled := session.ServiceResult(chainedCanPay, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`,
	}); settled.Error != nil {
		t.Fatalf("chained can-pay settlement failed: %+v", settled)
	}

	// 3. Explicit screen action returning wallet.Pay succeeds.
	explicitPay := session.Action("pay", nil)
	if explicitPay.Error != nil || explicitPay.ServiceID == "" {
		t.Fatalf("explicit pay action failed: %+v", explicitPay)
	}
	if settled := session.ServiceResult(explicitPay, nativeui.ServiceResult{
		Status: nativeui.EffectCancelled,
	}); settled.Error != nil {
		t.Fatalf("explicit pay cancel failed: %+v", settled)
	}

	// 4. File-drop reply returning wallet.Pay MUST be refused.
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := &nativeui.Hello{
		Minimum:  1,
		Maximum:  1,
		Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
			nativeui.CapabilityEditor:        nativeui.SupportAvailable,
			nativeui.CapabilityFiles:         nativeui.SupportAvailable,
			nativeui.Capability(wallet.Name): nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDropOperation},
		},
	}
	conn := rt.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: hello})
	if conn.Error != nil {
		t.Fatalf("hello failed: %+v", conn.Error)
	}
	opened := rt.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: conn.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened.Error)
	}
	// 4a. File-drop action attempting to directly return wallet.Pay is refused.
	dropAction := nativeui.Command{
		Version:    1,
		Kind:       "action",
		Connection: conn.Connection,
		Instance:   opened.Instance,
		RequestID:  "drop-req-1",
		Action:     "drop-pay",
		FileDrop:   true,
		Revision:   1,
	}
	if directDrop := rt.Handle(context.Background(), dropAction); directDrop.Error == nil || directDrop.ServiceID != "" {
		t.Fatalf("direct file-drop returning wallet.Pay must be refused, got: %+v", directDrop)
	}

	// 4b. File-acquisition continuation (file-result) returning wallet.Pay MUST be refused.
	pickAction := nativeui.Command{
		Version:    1,
		Kind:       "action",
		Connection: conn.Connection,
		Instance:   opened.Instance,
		RequestID:  "pick-req-1",
		Action:     "pick-pay",
		Revision:   1,
	}
	if r := rt.Handle(context.Background(), pickAction); r.Error != nil {
		t.Fatalf("pick action phase failed: %+v", r.Error)
	}
	pickAction.Kind = "complete"
	issuedFile := rt.Handle(context.Background(), pickAction)
	if issuedFile.Error != nil || issuedFile.FileID == "" {
		t.Fatalf("pick complete failed: %+v", issuedFile)
	}
	fileReply := nativeui.Command{
		Version:    1,
		Kind:       "file-result",
		Connection: conn.Connection,
		Instance:   opened.Instance,
		RequestID:  "pick-file-result-1",
		FileID:     issuedFile.FileID,
		FileResult: &nativeui.FileResult{
			Status: nativeui.EffectCompleted,
			File:   &files.Document{Name: "invoice.txt", MediaType: "text/plain", Data: []byte("12.99")},
		},
		Revision: 1,
	}
	if r := rt.Handle(context.Background(), fileReply); r.Error != nil {
		t.Fatalf("file-result action phase failed: %+v", r.Error)
	}
	fileReply.Kind = "complete"
	fileCompleted := rt.Handle(context.Background(), fileReply)
	if fileCompleted.Error == nil || fileCompleted.Error.Code != "invalid_request" {
		t.Fatalf("file continuation returning wallet.Pay must fail with invalid_request, got: %+v", fileCompleted)
	}
	if fileCompleted.ServiceID != "" || (fileCompleted.Response != nil && fileCompleted.Response.Service != nil) {
		t.Fatalf("refused file continuation must not emit a wallet service request: %+v", fileCompleted)
	}
}

func TestEndToEndNativeUIAdmission(t *testing.T) {
	const secretToken = "E2E_SECRET_PAYMENT_TOKEN"
	var (
		lastStatus nativeui.EffectStatus
		lastResult wallet.Result
	)

	app, err := nativeui.NewWithExtensions("/", []extension.Definition{mustDefinition(t, validConfig())}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Checkout",
				Text:  "Choose a wallet operation.",
				Actions: []nativeui.Action{
					{ID: "can-pay", Label: "Check wallet"},
					{ID: "pay", Label: "Pay with wallet"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"can-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validCanPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
			"pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				op, err := wallet.Service(validPay())
				if err != nil {
					return nativeui.Result{}, err
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "wallet", Extension: op}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"wallet": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				lastStatus = result.Status
				if result.Status == nativeui.EffectCompleted {
					decoded, err := wallet.DecodeResult(&result)
					if err != nil {
						return nativeui.Result{}, err
					}
					lastResult = decoded
					return nativeui.Result{Announcement: "Wallet completed"}, nil
				}
				return nativeui.Result{Announcement: "Wallet " + string(result.Status)}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	session := nativeuitest.Open(t, app, "/", "android", wallet.Name)

	// 1. can-pay completes cleanly
	issued := session.Action("can-pay", nil)
	if issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil {
		t.Fatalf("can-pay action failed: %+v", issued)
	}
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`,
	})
	if done.Error != nil || lastStatus != nativeui.EffectCompleted || !lastResult.IsReady() || lastResult.Provider != wallet.ProviderGooglePay {
		t.Fatalf("can-pay settlement failed: reply=%+v status=%q result=%+v", done, lastStatus, lastResult)
	}

	// 2. pay rejects invalid token and disallowed network at runtime boundary before continuation
	issuedPay := session.Action("pay", nil)
	if issuedPay.Error != nil || issuedPay.ServiceID == "" {
		t.Fatalf("pay action failed: %+v", issuedPay)
	}
	rejectedToken := session.ServiceResult(issuedPay, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"not-json-` + secretToken + `","network":"visa"}}`,
	})
	if rejectedToken.Error == nil || rejectedToken.Error.Code != "validation" {
		t.Fatalf("invalid token accepted: %+v", rejectedToken)
	}
	if strings.Contains(rejectedToken.Error.Message, secretToken) {
		t.Fatalf("runtime validation error leaked token: %q", rejectedToken.Error.Message)
	}
	rejectedNetwork := session.ServiceResult(issuedPay, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"{\"tok\":1}","network":"jcb"}}`,
	})
	if rejectedNetwork.Error == nil || rejectedNetwork.Error.Code != "validation" {
		t.Fatalf("disallowed network accepted: %+v", rejectedNetwork)
	}

	// 3. pay completes cleanly with valid token
	validRaw := `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"{\"protocolVersion\":\"ECv2\",\"signature\":\"` + secretToken + `\"}","network":"visa","last4":"4242"}}`
	donePay := session.ServiceResult(issuedPay, nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Extension: validRaw,
	})
	if donePay.Error != nil || lastStatus != nativeui.EffectCompleted || lastResult.Payment == nil || lastResult.Payment.Network != wallet.NetworkVisa || lastResult.Payment.Last4 != "4242" {
		t.Fatalf("valid pay failed: reply=%+v result=%v", donePay, lastResult)
	}

	// 4. pay cancellation settles cleanly
	issuedCancel := session.Action("pay", nil)
	doneCancel := session.ServiceResult(issuedCancel, nativeui.ServiceResult{
		Status:  nativeui.EffectCancelled,
		Message: "Wallet payment cancelled.",
	})
	if doneCancel.Error != nil || lastStatus != nativeui.EffectCancelled {
		t.Fatalf("cancel settlement failed: reply=%+v status=%q", doneCancel, lastStatus)
	}

	// 5. Renderer without gofastr.wallet/v1 (e.g. WebView) settles unsupported cleanly
	noWallet := nativeuitest.Open(t, app, "/", "uikit")
	issuedNoWallet := noWallet.Action("pay", nil)
	if issuedNoWallet.Error != nil {
		t.Logf("runtime refused wallet action without capability: %+v", issuedNoWallet.Error)
	} else {
		doneUnsupported := noWallet.ServiceResult(issuedNoWallet, nativeui.ServiceResult{
			Status:  nativeui.EffectUnsupported,
			Message: "Wallet payments are unavailable on this platform.",
		})
		if doneUnsupported.Error != nil || lastStatus != nativeui.EffectUnsupported {
			t.Fatalf("unsupported settlement failed: %+v", doneUnsupported)
		}
	}
}
