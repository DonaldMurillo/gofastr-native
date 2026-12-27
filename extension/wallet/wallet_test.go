package wallet_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/wallet"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func validConfig() wallet.Config {
	return wallet.Config{
		Environment: wallet.EnvironmentTest, MerchantName: "Acme Coffee Roasters", Gateway: "example-psp",
		GatewayParameters: map[string]string{"gatewayMerchantId": "merchant_secret_123"},
	}
}

func mustDefinition(t *testing.T, cfg wallet.Config) extension.Definition {
	t.Helper()
	def, err := wallet.Definition(cfg)
	mustErrf(t, err, "wallet.Definition failed")
	return def
}

func validCanPay() wallet.Request {
	return wallet.Request{Operation: wallet.CanPay, Networks: []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard}}
}

func validPay() wallet.Request {
	return wallet.Request{
		Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex},
		CountryCode: "US", CurrencyCode: "USD", AmountMinor: 1299,
		LineItems: []wallet.LineItem{{Label: "Espresso Beans", AmountMinor: 1499}, {Label: "Member Discount", AmountMinor: -200}},
	}
}

func walletServiceResult(id string, req wallet.Request) (nativeui.Result, error) {
	op, err := wallet.Service(req)
	if err != nil {
		return nativeui.Result{}, err
	}
	return nativeui.Result{Service: &nativeui.ServiceRequest{ID: id, Extension: op}}, nil
}

func boolPtr(v bool) *bool { return &v }

func TestLibraryContractAndLint(t *testing.T) {
	def := mustDefinition(t, validConfig())
	extensiontest.Check(t, def)
	if errs := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets)); len(errs) > 0 {
		t.Fatalf("unexpected static lint errors: %v", errs)
	}
	if def.Manifest.Name != wallet.Name || def.Manifest.Kind != extension.ServiceKind || def.Manifest.APIVersion() != extension.APIVersion ||
		def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrWallet" ||
		!def.Manifest.HasIOS() || def.Manifest.IOS.Factory != "GofastrWallet" || def.Manifest.HasWebView() || def.RequiresExplicitAction == nil {
		t.Fatalf("unexpected manifest/definition: %+v", def.Manifest)
	}
}

func TestConfigValidationAndRedaction(t *testing.T) {
	const gatewaySecret = "TOP_SECRET_CONFIG_GATEWAY_PARAM_XYZ"
	for _, env := range []wallet.Environment{wallet.EnvironmentTest, wallet.EnvironmentProduction} {
		c := validConfig()
		c.Environment = env
		if _, err := wallet.Definition(c); err != nil {
			t.Fatalf("valid %s config rejected: %v", env, err)
		}
	}
	for name, mutate := range map[string]func(*wallet.Config){
		"missing-env":      func(c *wallet.Config) { c.Environment = "" },
		"invalid-env":      func(c *wallet.Config) { c.Environment = "sandbox" },
		"empty-merchant":   func(c *wallet.Config) { c.MerchantName = "" },
		"blank-merchant":   func(c *wallet.Config) { c.MerchantName = "   " },
		"control-merchant": func(c *wallet.Config) { c.MerchantName = "Shop\nInc" },
		"long-merchant":    func(c *wallet.Config) { c.MerchantName = strings.Repeat("a", wallet.MaxMerchantNameBytes+1) },
		"empty-gateway":    func(c *wallet.Config) { c.Gateway = "" },
		"unsafe-gateway":   func(c *wallet.Config) { c.Gateway = "bad gateway!" },
		"long-gateway":     func(c *wallet.Config) { c.Gateway = strings.Repeat("g", wallet.MaxGatewayBytes+1) },
		"too-many-gw-params": func(c *wallet.Config) {
			c.GatewayParameters = map[string]string{}
			for i := 0; i <= wallet.MaxGatewayParameters; i++ {
				c.GatewayParameters[fmt.Sprintf("k%d", i)] = "v"
			}
		},
		"unsafe-gw-key": func(c *wallet.Config) { c.GatewayParameters = map[string]string{"bad key": gatewaySecret} },
		"long-gw-key": func(c *wallet.Config) {
			c.GatewayParameters = map[string]string{strings.Repeat("k", wallet.MaxGatewayParamKeyBytes+1): gatewaySecret}
		},
		"empty-gw-val":   func(c *wallet.Config) { c.GatewayParameters = map[string]string{"k": ""} },
		"control-gw-val": func(c *wallet.Config) { c.GatewayParameters = map[string]string{"k": gatewaySecret + "\nb"} },
		"long-gw-val": func(c *wallet.Config) {
			c.GatewayParameters = map[string]string{"k": gatewaySecret + strings.Repeat("v", wallet.MaxGatewayParamValueBytes)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := validConfig()
			mutate(&c)
			if _, err := wallet.Definition(c); err == nil || strings.Contains(err.Error(), gatewaySecret) {
				t.Fatalf("case %s err=%v", name, err)
			}
		})
	}
	cfg := validConfig()
	cfg.GatewayParameters = map[string]string{"merchantSecret": gatewaySecret}
	if redacted := cfg.Redacted(); redacted.GatewayParameters["merchantSecret"] != "[REDACTED]" || cfg.GatewayParameters["merchantSecret"] != gatewaySecret {
		t.Fatalf("redaction mismatch: %+v", redacted.GatewayParameters)
	}
	for _, formatted := range []string{fmt.Sprint(cfg), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg)} {
		mustErrIf(t, strings.Contains(formatted, gatewaySecret), "formatted Config leaked gateway secret: %s", formatted)
	}
}

func TestISO4217CurrencyFormattingAndISO3166Countries(t *testing.T) {
	for code, want := range map[string]int{
		"JPY": 0, "KRW": 0, "VND": 0, "CLP": 0, "ISK": 0,
		"USD": 2, "EUR": 2, "GBP": 2, "CAD": 2, "AUD": 2, "CHF": 2,
		"KWD": 3, "BHD": 3, "JOD": 3, "OMR": 3, "TND": 3, "IQD": 3, "LYD": 3,
	} {
		if got, ok := wallet.CurrencyMinorUnits(code); !ok || got != want {
			t.Fatalf("CurrencyMinorUnits(%q) = (%d, %t), want (%d, true)", code, got, ok, want)
		}
	}
	for _, bad := range []string{"", "ZZZ", "XXX", "XTS", "XAU", "usd", "US", "USDT"} {
		if _, ok := wallet.CurrencyMinorUnits(bad); ok {
			t.Fatalf("CurrencyMinorUnits(%q) accepted", bad)
		}
		if _, err := wallet.FormatMinorAmount(100, bad); err == nil {
			t.Fatalf("FormatMinorAmount accepted %q", bad)
		}
	}
	for _, tc := range []struct {
		amount   int64
		currency string
		want     string
	}{
		{1299, "USD", "12.99"}, {5, "USD", "0.05"}, {100, "EUR", "1.00"}, {-200, "USD", "-2.00"},
		{500, "JPY", "500"}, {0, "JPY", "0"}, {-150, "KRW", "-150"},
		{1500, "KWD", "1.500"}, {5, "BHD", "0.005"}, {50, "BHD", "0.050"}, {-1234, "OMR", "-1.234"},
		{wallet.MaxAmountMinor, "USD", "999999999.99"},
	} {
		if got, err := wallet.FormatMinorAmount(tc.amount, tc.currency); err != nil || got != tc.want {
			t.Fatalf("FormatMinorAmount(%d, %q) = (%q, %v), want %q", tc.amount, tc.currency, got, err, tc.want)
		}
	}
	for _, ov := range []int64{wallet.MaxAmountMinor + 1, -wallet.MaxAmountMinor - 1} {
		if _, err := wallet.FormatMinorAmount(ov, "USD"); err == nil {
			t.Fatalf("overflow %d accepted", ov)
		}
	}
	for _, good := range []string{"US", "GB", "JP", "KW", "BH", "DE", "CA", "AU"} {
		mustErrIf(t, !wallet.ValidCountryCode(good), "ValidCountryCode(%q) = false", good)
	}
	for _, bad := range []string{"", "ZZ", "XX", "AA", "UK", "EU", "us", "USA", "U1"} {
		mustErrIf(t, wallet.ValidCountryCode(bad), "ValidCountryCode(%q) = true", bad)
	}
}

func TestRequestValidation(t *testing.T) {
	if op, err := wallet.Service(validCanPay()); err != nil || op.Name != wallet.Name {
		t.Fatalf("valid can-pay: op=%+v err=%v", op, err)
	}
	payReq := validPay()
	if payReq.EffectiveTimeoutMillis() != wallet.DefaultTimeoutMillis {
		t.Fatalf("EffectiveTimeoutMillis = %d", payReq.EffectiveTimeoutMillis())
	}
	op, err := wallet.Service(payReq)
	mustErrf(t, err, "valid pay failed")
	var decoded wallet.Request
	if err := extension.Decode(op.Payload, &decoded); err != nil || decoded.TimeoutMillis != wallet.DefaultTimeoutMillis {
		t.Fatalf("decode normalized payload: %+v err=%v", decoded, err)
	}
	for _, req := range []wallet.Request{
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "JP", CurrencyCode: "JPY", AmountMinor: 500},
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "KW", CurrencyCode: "KWD", AmountMinor: 1500},
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa}, CountryCode: "BH", CurrencyCode: "BHD", AmountMinor: 2500},
		{Operation: wallet.Pay, Networks: []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex, wallet.NetworkDiscover, wallet.NetworkJCB, wallet.NetworkInterac}, CountryCode: "US", CurrencyCode: "USD", AmountMinor: wallet.MaxAmountMinor, TimeoutMillis: wallet.MaxTimeoutMillis},
	} {
		if _, err := wallet.Service(req); err != nil {
			t.Fatalf("valid request %v rejected: %v", req, err)
		}
	}
	for name, build := range map[string]func() wallet.Request{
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
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := wallet.Service(build()); err == nil {
				t.Fatalf("case %s accepted invalid request", name)
			}
		})
	}
}

func TestGooglePayRequestPrices(t *testing.T) {
	for _, tc := range []struct {
		name, currency string
		amount         int64
		lineItems      []wallet.LineItem
		valid          bool
	}{
		{"retired ANG", "ANG", 1500, nil, false},
		{"retired BGN", "BGN", 1500, nil, false},
		{"whole yen", "JPY", 501, nil, true},
		{"dollars and cents", "USD", 1501, nil, true},
		{"exact three-decimal currency", "KWD", 1510, nil, true},
		{"inexact total", "KWD", 1501, nil, false},
		{"exact line items", "KWD", 1500, []wallet.LineItem{{Label: "Item", AmountMinor: 1510}, {Label: "Discount", AmountMinor: -10}}, true},
		{"inexact line items", "KWD", 1500, []wallet.LineItem{{Label: "Item", AmountMinor: 1501}, {Label: "Discount", AmountMinor: -1}}, false},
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
	mustErr(t, err)
	for name, payload := range map[string]string{
		"float-amount":       `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":12.34}`,
		"unknown-field":      `{"operation":"can-pay","networks":["visa"],"extra":true}`,
		"smuggled-env":       `{"operation":"can-pay","environment":"production","networks":["visa"]}`,
		"smuggled-merchant":  `{"operation":"pay","networks":["visa"],"merchantName":"Evil","countryCode":"US","currencyCode":"USD","amountMinor":100}`,
		"smuggled-gateway":   `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":100,"gateway":"evil-psp"}`,
		"smuggled-gw-params": `{"operation":"pay","networks":["visa"],"countryCode":"US","currencyCode":"USD","amountMinor":100,"gatewayParameters":{"a":"b"}}`,
		"trailing-json":      `{"operation":"can-pay","networks":["visa"]}{}`,
		"wrong-name":         `{"operation":"can-pay","networks":["visa"]}`,
	} {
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
	const secretToken, secretDigits = "SECRET_WALLET_TOKEN_987654321", "4242"
	canPayReq, payReq := validCanPay(), validPay()
	for _, raw := range []string{
		`{"operation":"can-pay","ready":true,"provider":"google-pay"}`, `{"operation":"can-pay","ready":true,"provider":"apple-pay"}`,
		`{"operation":"can-pay","ready":false,"provider":"none"}`, `{"operation":"can-pay","ready":false,"provider":"google-pay"}`,
	} {
		if res, err := wallet.DecodeResult(&nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: raw}); err != nil || canPayReq.Accept(res) != nil {
			t.Fatalf("can-pay %s failed: %v", raw, err)
		}
	}
	validToken := fmt.Sprintf(`{"protocolVersion":"ECv2","signature":"%s","signedMessage":"{\"tag\":\"ok\"}"}`, secretToken)
	rawPayResult, err := json.Marshal(wallet.Result{
		Operation: wallet.Pay,
		Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa, Last4: secretDigits},
	})
	mustErr(t, err)
	decoded, err := wallet.DecodeResult(&nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: string(rawPayResult)})
	mustErrIf(t, err != nil || payReq.Accept(decoded) != nil || decoded.Payment.TokenJSON != validToken || decoded.Payment.Last4 != secretDigits,
		"valid pay decode/accept failed: %v", err)
	prefix, suffix := `{"d":"`, `"}`
	maxToken := prefix + strings.Repeat("a", wallet.MaxTokenJSONBytes-len(prefix)-len(suffix)) + suffix
	mustErrf(t, payReq.Accept(wallet.Result{Operation: wallet.Pay, Payment: &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: maxToken, Network: wallet.NetworkMastercard}}), "exact 32 KiB token rejected")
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
		mustErrIf(t, err == nil, "expected error, got nil")
		for _, needle := range []string{secretToken, secretDigits} {
			if strings.Contains(err.Error(), needle) {
				t.Fatalf("sensitive value %q leaked in error %q", needle, err.Error())
			}
		}
	}
	payRes := func(tok string, net wallet.Network, last4 string) wallet.Result {
		return wallet.Result{Operation: wallet.Pay, Payment: &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: tok, Network: net, Last4: last4}}
	}
	badPayResults := map[string]wallet.Result{
		"empty-token":            payRes("", wallet.NetworkVisa, secretDigits),
		"non-json-token":         payRes("not-json-"+secretToken, wallet.NetworkVisa, secretDigits),
		"array-token":            payRes(`["`+secretToken+`"]`, wallet.NetworkVisa, ""),
		"trailing-json-token":    payRes(`{"a":"`+secretToken+`"}{"b":2}`, wallet.NetworkVisa, ""),
		"nul-token":              payRes("{\"a\":\""+secretToken+"\x00\"}", wallet.NetworkVisa, ""),
		"oversized-token":        payRes(oversizedToken, wallet.NetworkVisa, ""),
		"oversized-secret-token": payRes(oversizedWithSecret, wallet.NetworkVisa, ""),
		"unallowed-network":      payRes(validToken, wallet.NetworkJCB, secretDigits),
		"unknown-network":        payRes(validToken, "bogus", ""),
		"provider-none":          {Operation: wallet.Pay, Payment: &wallet.PaymentResult{Provider: wallet.ProviderNone, TokenJSON: validToken, Network: wallet.NetworkVisa}},
		"last4-short":            payRes(validToken, wallet.NetworkVisa, "424"),
		"last4-long":             payRes(validToken, wallet.NetworkVisa, "42421"),
		"last4-alpha":            payRes(validToken, wallet.NetworkVisa, "42a2"),
		"pay-with-ready":         {Operation: wallet.Pay, Ready: boolPtr(true), Payment: &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: validToken, Network: wallet.NetworkVisa}},
		"pay-missing-payment":    {Operation: wallet.Pay},
		"op-mismatch":            {Operation: wallet.CanPay, Ready: boolPtr(true), Provider: wallet.ProviderGooglePay},
	}
	for name, bad := range badPayResults {
		t.Run(name, func(t *testing.T) { assertNoLeak(t, payReq.Accept(bad)) })
	}
	assertNoLeak(t, badPayResults["unknown-network"].Validate())
	op, err := wallet.Service(payReq)
	mustErr(t, err)
	reg, err := extension.New(mustDefinition(t, validConfig()))
	mustErr(t, err)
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
	const secretToken, secretDigits = "TOP_SECRET_PAYMENT_TOKEN_12345", "9876"
	res := wallet.Result{
		Operation: wallet.Pay,
		Payment:   &wallet.PaymentResult{Provider: wallet.ProviderGooglePay, TokenJSON: `{"signature":"` + secretToken + `"}`, Network: wallet.NetworkVisa, Last4: secretDigits},
	}
	if redacted := res.Redacted(); redacted.Payment.TokenJSON != "[REDACTED]" || redacted.Payment.Last4 != "****" || !strings.Contains(res.Payment.TokenJSON, secretToken) || res.Payment.Last4 != secretDigits {
		t.Fatalf("redaction mismatch: %+v", redacted.Payment)
	}
	for _, formatted := range []string{fmt.Sprint(res), fmt.Sprintf("%v", res), fmt.Sprintf("%+v", res), fmt.Sprintf("%#v", res), fmt.Sprint(*res.Payment), fmt.Sprintf("%#v", *res.Payment)} {
		mustErrIf(t, strings.Contains(formatted, secretToken) || strings.Contains(formatted, secretDigits), "formatted output leaked sensitive data: %s", formatted)
	}
}

func TestPayRefusedFromContinuationAndFileDrop(t *testing.T) {
	def := mustDefinition(t, validConfig())
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{def}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Checkout", Text: "Wallet action test.", FileDropAction: "drop-pay",
				Actions: []nativeui.Action{
					{ID: "can-pay-then-pay", Label: "Check then pay"}, {ID: "can-pay-then-can-pay", Label: "Check twice"},
					{ID: "drop-pay", Label: "Drop invoice"}, {ID: "pick-pay", Label: "Pick invoice"}, {ID: "pay", Label: "Pay now"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"can-pay-then-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("chain-pay", validCanPay())
			},
			"can-pay-then-can-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("chain-can-pay", validCanPay())
			},
			"drop-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("wallet", validPay())
			},
			"pick-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick-file", Pick: &files.Pick{Title: "Invoice", MaxBytes: 1024}}}, nil
			},
			"pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("wallet", validPay())
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick-file": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				return walletServiceResult("wallet", validPay())
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"chain-pay": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return walletServiceResult("wallet", validPay())
			},
			"chain-can-pay": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return walletServiceResult("wallet", validCanPay())
			},
			"wallet": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: "Done"}, nil
			},
		},
	})
	mustErr(t, err)
	canPayOK := nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`}
	session := nativeuitest.Open(t, app, "/", "android", wallet.Name)
	issuedCanPay := session.Action("can-pay-then-pay", nil)
	mustErrIf(t, issuedCanPay.Error != nil || issuedCanPay.ServiceID == "", "initial can-pay failed: %+v", issuedCanPay)
	chainedPay := session.ServiceResult(issuedCanPay, canPayOK)
	mustErrIf(t, chainedPay.Error == nil || chainedPay.Error.Code != "invalid_request" || chainedPay.ServiceID != "" || (chainedPay.Response != nil && chainedPay.Response.Service != nil),
		"continuation returning wallet.Pay must fail with invalid_request, got: %+v", chainedPay)
	issuedCanPay2 := session.Action("can-pay-then-can-pay", nil)
	chainedCanPay := session.ServiceResult(issuedCanPay2, canPayOK)
	mustErrIf(t, chainedCanPay.Error != nil || chainedCanPay.ServiceID == "" || session.ServiceResult(chainedCanPay, canPayOK).Error != nil,
		"chained can-pay failed: %+v", chainedCanPay)
	explicitPay := session.Action("pay", nil)
	mustErrIf(t, explicitPay.Error != nil || explicitPay.ServiceID == "" || session.ServiceResult(explicitPay, nativeui.ServiceResult{Status: nativeui.EffectCancelled}).Error != nil,
		"explicit pay action failed: %+v", explicitPay)
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	conn := rt.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "android",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityFiles: nativeui.SupportAvailable, nativeui.Capability(wallet.Name): nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileDropOperation}},
	}})
	opened := rt.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: conn.Connection, Route: "/"})
	if conn.Error != nil || opened.Error != nil {
		t.Fatalf("hello/open failed: %+v %+v", conn.Error, opened.Error)
	}
	dropAction := nativeui.Command{Version: 1, Kind: "action", Connection: conn.Connection, Instance: opened.Instance, RequestID: "drop-req-1", Action: "drop-pay", FileDrop: true, Revision: 1}
	if directDrop := rt.Handle(context.Background(), dropAction); directDrop.Error == nil || directDrop.ServiceID != "" {
		t.Fatalf("direct file-drop returning wallet.Pay must be refused, got: %+v", directDrop)
	}
	pickAction := nativeui.Command{Version: 1, Kind: "action", Connection: conn.Connection, Instance: opened.Instance, RequestID: "pick-req-1", Action: "pick-pay", Revision: 1}
	if r := rt.Handle(context.Background(), pickAction); r.Error != nil {
		t.Fatalf("pick action failed: %+v", r.Error)
	}
	pickAction.Kind = "complete"
	issuedFile := rt.Handle(context.Background(), pickAction)
	mustErrIf(t, issuedFile.Error != nil || issuedFile.FileID == "", "pick complete failed: %+v", issuedFile)
	fileReply := nativeui.Command{
		Version: 1, Kind: "file-result", Connection: conn.Connection, Instance: opened.Instance, RequestID: "pick-file-result-1",
		FileID: issuedFile.FileID, Revision: 1,
		FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted, File: &files.Document{Name: "invoice.txt", MediaType: "text/plain", Data: []byte("12.99")}},
	}
	if r := rt.Handle(context.Background(), fileReply); r.Error != nil {
		t.Fatalf("file-result failed: %+v", r.Error)
	}
	fileReply.Kind = "complete"
	if fc := rt.Handle(context.Background(), fileReply); fc.Error == nil || fc.Error.Code != "invalid_request" || fc.ServiceID != "" || (fc.Response != nil && fc.Response.Service != nil) {
		t.Fatalf("file continuation returning wallet.Pay must fail with invalid_request, got: %+v", fc)
	}
}

func TestEndToEndNativeUIAdmission(t *testing.T) {
	const secretToken = "E2E_SECRET_PAYMENT_TOKEN"
	var lastStatus nativeui.EffectStatus
	var lastResult wallet.Result
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{mustDefinition(t, validConfig())}, nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Checkout", Text: "Choose a wallet operation.", Actions: []nativeui.Action{{ID: "can-pay", Label: "Check wallet"}, {ID: "pay", Label: "Pay with wallet"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"can-pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("wallet", validCanPay())
			},
			"pay": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return walletServiceResult("wallet", validPay())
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
	mustErr(t, err)
	session := nativeuitest.Open(t, app, "/", "android", wallet.Name)
	issued := session.Action("can-pay", nil)
	mustErrIf(t, issued.Error != nil || issued.Response == nil || issued.Response.Service == nil || issued.Response.Service.Extension == nil, "can-pay action failed: %+v", issued)
	done := session.ServiceResult(issued, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"can-pay","ready":true,"provider":"google-pay"}`})
	mustErrIf(t, done.Error != nil || lastStatus != nativeui.EffectCompleted || !lastResult.IsReady() || lastResult.Provider != wallet.ProviderGooglePay,
		"can-pay settlement failed: %+v", done)
	issuedPay := session.Action("pay", nil)
	mustErrIf(t, issuedPay.Error != nil || issuedPay.ServiceID == "", "pay action failed: %+v", issuedPay)
	rejTok := session.ServiceResult(issuedPay, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"not-json-` + secretToken + `","network":"visa"}}`})
	mustErrIf(t, rejTok.Error == nil || rejTok.Error.Code != "validation" || strings.Contains(rejTok.Error.Message, secretToken), "invalid token response: %+v", rejTok)
	if rejNet := session.ServiceResult(issuedPay, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"{\"tok\":1}","network":"jcb"}}`}); rejNet.Error == nil || rejNet.Error.Code != "validation" {
		t.Fatalf("disallowed network accepted: %+v", rejNet)
	}
	validRaw := `{"operation":"pay","payment":{"provider":"google-pay","tokenJSON":"{\"protocolVersion\":\"ECv2\",\"signature\":\"` + secretToken + `\"}","network":"visa","last4":"4242"}}`
	if donePay := session.ServiceResult(issuedPay, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Extension: validRaw}); donePay.Error != nil || lastStatus != nativeui.EffectCompleted || lastResult.Payment == nil || lastResult.Payment.Network != wallet.NetworkVisa || lastResult.Payment.Last4 != "4242" {
		t.Fatalf("valid pay failed: %+v %v", donePay, lastResult)
	}
	if doneCancel := session.ServiceResult(session.Action("pay", nil), nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Wallet payment cancelled."}); doneCancel.Error != nil || lastStatus != nativeui.EffectCancelled {
		t.Fatalf("cancel settlement failed: %+v", doneCancel)
	}
	noWallet := nativeuitest.Open(t, app, "/", "uikit")
	if issuedNoWallet := noWallet.Action("pay", nil); issuedNoWallet.Error == nil {
		if doneUnsupported := noWallet.ServiceResult(issuedNoWallet, nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Wallet payments are unavailable on this platform."}); doneUnsupported.Error != nil || lastStatus != nativeui.EffectUnsupported {
			t.Fatalf("unsupported settlement failed: %+v", doneUnsupported)
		}
	}
}

func TestAndroidWalletPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-d", classes,
		"WalletPolicy.java", filepath.Join("testdata", "WalletPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile WalletPolicy and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.WalletPolicyTest").CombinedOutput()
	mustErrIf(t, err != nil, "run WalletPolicyTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGofastrWalletAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	servicesBytes, err := renderandroid.Sources.ReadFile("Services.java")
	mustErr(t, err)
	services := string(servicesBytes)
	for _, want := range []string{
		`boolean admitted = admittedAction && foreground && !disposed;`,
		`activeExtension.perform(host, payload, admitted, owner, completion);`,
		`if(ext!=null)ext.onPause();`,
		`if(ext!=null)ext.onStop();`,
		`if(ext!=null)ext.ownerLost(owner);`,
		`if(ext!=null)ext.dispose();`,
	} {
		mustErrIf(t, !strings.Contains(services, want), "Services.java missing required extension wiring %q", want)
	}
	dispatchStart := `            else if(request.has("extension")) {`
	dispatchEnd := `            else if(request.has("scan")) {`
	startIdx := strings.Index(services, dispatchStart)
	endIdx := strings.Index(services, dispatchEnd)
	mustErrIf(t, startIdx < 0 || endIdx <= startIdx, "could not locate extension dispatch block in Services.java")
	dispatch := services[startIdx:endIdx]
	adapterTestBytes, err := os.ReadFile(filepath.Join("testdata", "GofastrWalletAdapterTest.java"))
	mustErr(t, err)
	adapterTest := strings.Replace(string(adapterTestBytes), "            // PRODUCTION_EXTENSION_DISPATCH\n", dispatch, 1)
	dir := t.TempDir()
	stubs := map[string]string{
		"android/os/Bundle.java": `package android.os;
public class Bundle {}`,
		"android/content/Intent.java": `package android.content;
public class Intent {}`,
		"android/net/Uri.java": `package android.net;
public class Uri {}`,
		"android/view/View.java": `package android.view;
public class View {}`,
		"android/widget/TextView.java": `package android.widget;
import android.view.View;
public class TextView extends View {}`,
		"android/app/Application.java": `package android.app;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public class Application {
    public interface ActivityLifecycleCallbacks {
        void onActivityCreated(Activity activity, Bundle savedInstanceState);
        void onActivityStarted(Activity activity);
        void onActivityResumed(Activity activity);
        void onActivityPaused(Activity activity);
        void onActivityStopped(Activity activity);
        void onActivitySaveInstanceState(Activity activity, Bundle outState);
        void onActivityDestroyed(Activity activity);
    }
    private final List<ActivityLifecycleCallbacks> callbacks = new ArrayList<>();
    public void registerActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.add(cb); }
    public void unregisterActivityLifecycleCallbacks(ActivityLifecycleCallbacks cb) { callbacks.remove(cb); }
    public int registeredCount() { return callbacks.size(); }
    public void dispatchPaused(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityPaused(a); }
    public void dispatchStopped(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityStopped(a); }
    public void dispatchDestroyed(Activity a) { for (ActivityLifecycleCallbacks cb : new ArrayList<>(callbacks)) cb.onActivityDestroyed(a); }
}`,
		"android/app/Activity.java": `package android.app;
public class Activity {
    private final Application app;
    public boolean finishing;
    public boolean destroyed;
    public Activity(Application app) { this.app = app; }
    public Application getApplication() { return app; }
    public boolean isFinishing() { return finishing; }
    public boolean isDestroyed() { return destroyed; }
}`,
		"org/json/JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
		"org/json/JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.List;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public Object opt(int index) { return index >= 0 && index < items.size() ? items.get(index) : null; }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONObject.encodeValue(items.get(i)));
        }
        return sb.append(']').toString();
    }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(String source) throws JSONException {
        if (source == null) throw new JSONException("null");
        Parser p = new Parser(source);
        p.skipWs();
        Map<String, Object> parsed = p.readObject();
        p.skipWs();
        if (!p.atEnd()) throw new JSONException("trailing content");
        fields.putAll(parsed);
    }
    public JSONObject put(String key, Object value) throws JSONException {
        if (key == null) throw new JSONException("null key");
        fields.put(key, value);
        return this;
    }
    public JSONObject put(String key, boolean value) throws JSONException { return put(key, Boolean.valueOf(value)); }
    public JSONObject put(String key, long value) throws JSONException { return put(key, Long.valueOf(value)); }
    public boolean has(String key) { return fields.containsKey(key); }
    public boolean isNull(String key) { return !fields.containsKey(key) || fields.get(key) == null; }
    public Object opt(String key) { return fields.get(key); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) {
        Object v = fields.get(key);
        return v instanceof String ? (String) v : fallback;
    }
    public JSONObject optJSONObject(String key) {
        Object v = fields.get(key);
        return v instanceof JSONObject ? (JSONObject) v : null;
    }
    public JSONObject getJSONObject(String key) throws JSONException {
        Object v = fields.get(key);
        if (!(v instanceof JSONObject)) throw new JSONException("not an object: " + key);
        return (JSONObject) v;
    }
    public Iterator<String> keys() { return fields.keySet().iterator(); }
    public int length() { return fields.size(); }
    @Override public String toString() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : fields.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(e.getKey())).append(':').append(encodeValue(e.getValue()));
        }
        return sb.append('}').toString();
    }
    static String encodeValue(Object v) {
        if (v == null) return "null";
        if (v instanceof String) return quote((String) v);
        return v.toString();
    }
    static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') sb.append('\\').append(c);
            else if (c == '\n') sb.append("\\n");
            else if (c == '\r') sb.append("\\r");
            else if (c == '\t') sb.append("\\t");
            else sb.append(c);
        }
        return sb.append('"').toString();
    }
    private static final class Parser {
        final String s;
        int pos;
        Parser(String s) { this.s = s; }
        boolean atEnd() { return pos == s.length(); }
        void skipWs() { while (pos < s.length() && " \t\n\r".indexOf(s.charAt(pos)) >= 0) pos++; }
        Map<String, Object> readObject() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '{') throw new JSONException("expected {");
            pos++;
            Map<String, Object> out = new LinkedHashMap<>();
            skipWs();
            if (pos < s.length() && s.charAt(pos) == '}') { pos++; return out; }
            while (true) {
                skipWs();
                String key = readString();
                skipWs();
                if (pos >= s.length() || s.charAt(pos) != ':') throw new JSONException("expected :");
                pos++;
                skipWs();
                out.put(key, readValue());
                skipWs();
                if (pos >= s.length()) throw new JSONException("unterminated object");
                char c = s.charAt(pos++);
                if (c == '}') return out;
                if (c != ',') throw new JSONException("expected , or }");
            }
        }
        JSONArray readArray() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '[') throw new JSONException("expected [");
            pos++;
            JSONArray out = new JSONArray();
            skipWs();
            if (pos < s.length() && s.charAt(pos) == ']') { pos++; return out; }
            while (true) {
                skipWs();
                out.put(readValue());
                skipWs();
                if (pos >= s.length()) throw new JSONException("unterminated array");
                char c = s.charAt(pos++);
                if (c == ']') return out;
                if (c != ',') throw new JSONException("expected , or ]");
            }
        }
        Object readValue() throws JSONException {
            if (pos >= s.length()) throw new JSONException("unexpected eof");
            char c = s.charAt(pos);
            if (c == '{') { JSONObject o = new JSONObject(); o.fields.putAll(readObject()); return o; }
            if (c == '[') return readArray();
            if (c == '"') return readString();
            if (s.startsWith("true", pos)) { pos += 4; return Boolean.TRUE; }
            if (s.startsWith("false", pos)) { pos += 5; return Boolean.FALSE; }
            if (s.startsWith("null", pos)) { pos += 4; return null; }
            int start = pos;
            if (c == '-') pos++;
            while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
            if (pos < s.length() && s.charAt(pos) == '.') {
                pos++;
                while (pos < s.length() && Character.isDigit(s.charAt(pos))) pos++;
                return Double.valueOf(s.substring(start, pos));
            }
            return Long.valueOf(s.substring(start, pos));
        }
        String readString() throws JSONException {
            if (pos >= s.length() || s.charAt(pos) != '"') throw new JSONException("expected string");
            pos++;
            StringBuilder sb = new StringBuilder();
            while (pos < s.length()) {
                char c = s.charAt(pos++);
                if (c == '"') return sb.toString();
                if (c == '\\') {
                    if (pos >= s.length()) throw new JSONException("bad escape");
                    char e = s.charAt(pos++);
                    if (e == 'n') sb.append('\n');
                    else if (e == 'r') sb.append('\r');
                    else if (e == 't') sb.append('\t');
                    else sb.append(e);
                } else {
                    sb.append(c);
                }
            }
            throw new JSONException("unterminated string");
        }
    }
}`,
		"dev/gofastr/nativeui/JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONException;
import org.json.JSONObject;
final class JSON {
    static JSONObject object(Object... fields) {
        JSONObject out = new JSONObject();
        try {
            for (int i = 0; i < fields.length; i += 2) {
                out.put((String) fields[i], fields[i + 1]);
            }
        } catch (JSONException e) {
            throw new RuntimeException(e);
        }
        return out;
    }
}`,
		"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import org.json.JSONException;
import org.json.JSONObject;
final class GofastrActivity {
    static void put(JSONObject target, String key, Object value) {
        try { target.put(key, value); } catch (JSONException e) { throw new RuntimeException(e); }
    }
}`,
		"dev/gofastr/nativeui/GofastrWalletAdapterTest.java": adapterTest,
	}
	var sources []string
	for rel, content := range stubs {
		dest := filepath.Join(dir, "src", filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(dest), 0o700))
		mustErr(t, os.WriteFile(dest, []byte(content), 0o600))
		sources = append(sources, dest)
	}
	for _, name := range []string{"Extensions.java", "ExtensionHost.java"} {
		content, err := renderandroid.Sources.ReadFile(name)
		mustErr(t, err)
		dest := filepath.Join(dir, "src", "dev", "gofastr", "nativeui", name)
		mustErr(t, os.WriteFile(dest, content, 0o600))
		sources = append(sources, dest)
	}
	sources = append(sources, "WalletPolicy.java", "GofastrWallet.java")
	classes := filepath.Join(dir, "classes")
	mustErr(t, os.MkdirAll(classes, 0o700))
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile unmodified GofastrWallet.java and adapter JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.GofastrWalletAdapterTest")...).CombinedOutput()
	mustErrIf(t, err != nil, "run GofastrWalletAdapterTest: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidWalletSDKCompilation(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 0)
	pre.CompileExtras(t.Context(), t, []string{"-nowarn"}, "WalletPolicy.java", "GofastrWallet.java")
}

func TestIOSWalletAssetsAndCodes(t *testing.T) {
	t.Parallel()
	def := mustDefinition(t, validConfig())
	if !slices.Equal(def.Manifest.IOS.Sources, []string{"GofastrWallet.swift"}) {
		t.Fatalf("unexpected iOS sources: %v", def.Manifest.IOS.Sources)
	}
	source, err := def.Assets.ReadFile("GofastrWallet.swift")
	mustErr(t, err)
	disk, err := os.ReadFile("GofastrWallet.swift")
	mustErrIf(t, err != nil || !bytes.Equal(source, disk), "embedded wallet adapter differs from source: %v", err)
	tables := regexp.MustCompile(`(?s)([023]: )?codes\("""(.*?)"""`).FindAllSubmatch(source, -1)
	mustErrIf(t, len(tables) != 4, "expected country and three currency tables, got %d", len(tables))
	codes := map[string]int{}
	for _, table := range tables {
		exp := -1
		if len(table[1]) > 0 {
			exp = int(table[1][0] - '0')
		}
		for _, code := range strings.Fields(string(table[2])) {
			if _, exists := codes[code]; exists {
				t.Fatalf("duplicate Swift code %q", code)
			}
			codes[code] = exp
		}
	}
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, a := range letters {
		for _, b := range letters {
			country := string([]rune{a, b})
			if exp, ok := codes[country]; ok != wallet.ValidCountryCode(country) || ok && exp != -1 {
				t.Errorf("country mismatch for %s", country)
			}
			for _, c := range letters {
				currency := country + string(c)
				want, valid := wallet.CurrencyMinorUnits(currency)
				if exp, ok := codes[currency]; ok != valid || exp != want {
					t.Errorf("currency mismatch for %s", currency)
				}
			}
		}
	}
}

var invalidWalletTokens = []string{
	`{"data":"opaque",}`, `{"data":[{"a":1}, ]}`,
	`{"x":/*comment*/1}`, `//comment` + "\n{}", "junk{}", "{}junk", "{}{}",
	"\uFEFF{}", "{}\u00a0", `{"x":01}`, `{"x":1.}`, `{"x":NaN}`,
}

func TestIOSWalletResultContract(t *testing.T) {
	t.Parallel()
	for _, token := range invalidWalletTokens {
		raw, err := json.Marshal(wallet.Result{Operation: wallet.Pay, Payment: &wallet.PaymentResult{
			Provider: wallet.ProviderGooglePay, Network: wallet.NetworkVisa, TokenJSON: token,
		}})
		mustErr(t, err)
		if _, err := wallet.ParseResult(string(raw)); err == nil {
			t.Errorf("accepted malformed token %q", token)
		}
	}
	approved := wallet.PaymentResult{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true}
	mustErr(t, validPay().Accept(wallet.Result{Operation: wallet.Pay, Payment: &approved}))
	for _, p := range []wallet.PaymentResult{
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, TokenJSON: "{}"},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, TokenJSON: "{}"},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, Last4: "1234"},
		{Provider: wallet.ProviderGooglePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, TokenJSON: "{}"},
	} {
		if err := validPay().Accept(wallet.Result{Operation: wallet.Pay, Payment: &p}); err == nil {
			t.Errorf("accepted ambiguous payment %v", p)
		}
	}
}

func TestIOSWalletSwiftPolicyAndCallbacks(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "wallet")
	registry, err := os.ReadFile("../../render/ios/GofastrServiceExtensions.swift")
	mustErr(t, err)
	source := strings.ReplaceAll(string(registry), "\r\n", "\n")
	source = strings.Replace(source, "#if canImport(UIKit)\nimport UIKit", "#if true", 1)
	factory := filepath.Join(dir, "ServiceExtensions.swift")
	mustErr(t, os.WriteFile(factory, []byte(source), 0600))
	if output, err := exec.Command(swiftc, "GofastrWallet.swift", factory,
		"testdata/WalletFixtures.swift", "testdata/main.swift", "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift wallet checks: %v\n%s", err, output)
	}
	cmd := exec.Command(binary)
	for _, req := range []wallet.Request{validCanPay(), validPay()} {
		op, err := wallet.Service(req)
		mustErr(t, err)
		cmd.Args = append(cmd.Args, op.Payload)
	}
	cmd.Args = append(cmd.Args, invalidWalletTokens...)
	output, err := cmd.CombinedOutput()
	mustErrIf(t, err != nil, "Swift wallet checks: %v\n%s", err, output)
	var replies []string
	if err := json.Unmarshal(output, &replies); err != nil || len(replies) != 2 {
		t.Fatalf("expected readiness and payment replies: %v", err)
	}
	for i, req := range []wallet.Request{validCanPay(), validPay()} {
		res, err := wallet.ParseResult(replies[i])
		if err != nil || req.Accept(res) != nil {
			t.Fatalf("invalid Swift %s reply", req.Operation)
		}
		mustErrIf(t, req.Operation == wallet.CanPay && (!res.IsReady() || res.Provider != wallet.ProviderApplePay), "expected Apple Pay readiness")
		mustErrIf(t, req.Operation == wallet.Pay && (res.Payment.Provider != wallet.ProviderApplePay || res.Payment.Network != wallet.NetworkVisa || !res.Payment.ProcessorAuthorized ||
			res.Payment.TokenJSON != "" || res.Payment.Last4 != "" || strings.Contains(replies[i], "tokenJSON")),
			"unexpected payment projection")
	}
}

func TestIOSWalletSDKCompilation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "WalletCatalog.swift")
	def := mustDefinition(t, validConfig())
	mustErr(t, os.WriteFile(catalog, []byte("func installWallet() { MobileServiceExtensions.install(["+
		def.Manifest.IOS.Factory+".self]) }\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile wallet with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile wallet with UIKit host: %v", err)
	}
}
