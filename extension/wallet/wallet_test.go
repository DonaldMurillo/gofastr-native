package wallet_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/wallet"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/nativeuitest"
)

func validCanPay() wallet.Request {
	return wallet.Request{
		Operation:   wallet.CanPay,
		Environment: wallet.EnvironmentTest,
		Networks:    []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard},
	}
}

func validPay() wallet.Request {
	return wallet.Request{
		Operation:    wallet.Pay,
		Environment:  wallet.EnvironmentTest,
		Networks:     []wallet.Network{wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex},
		MerchantName: "Acme Coffee Roasters",
		CountryCode:  "US",
		CurrencyCode: "USD",
		AmountMinor:  1299,
		Gateway:      "example-psp",
		GatewayParameters: map[string]string{
			"gatewayMerchantId": "merchant_secret_123",
		},
		LineItems: []wallet.LineItem{
			{Label: "Espresso Beans", AmountMinor: 1499},
			{Label: "Member Discount", AmountMinor: -200},
		},
	}
}

func boolPtr(v bool) *bool { return &v }

func TestLibraryContractAndLint(t *testing.T) {
	def := wallet.Definition()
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

	// Production environment and max boundaries
	prodReq := validPay()
	prodReq.Environment = wallet.EnvironmentProduction
	prodReq.AmountMinor = wallet.MaxAmountMinor
	prodReq.TimeoutMillis = wallet.MaxTimeoutMillis
	prodReq.Networks = []wallet.Network{
		wallet.NetworkVisa, wallet.NetworkMastercard, wallet.NetworkAmex,
		wallet.NetworkDiscover, wallet.NetworkJCB, wallet.NetworkInterac,
	}
	if _, err := wallet.Service(prodReq); err != nil {
		t.Fatalf("max-bound production pay rejected: %v", err)
	}

	cases := map[string]func() wallet.Request{
		"unknown-operation": func() wallet.Request { r := validCanPay(); r.Operation = "refund"; return r },
		"missing-env":       func() wallet.Request { r := validCanPay(); r.Environment = ""; return r },
		"invalid-env":       func() wallet.Request { r := validPay(); r.Environment = "sandbox"; return r },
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
		"can-pay-with-amount":  func() wallet.Request { r := validCanPay(); r.AmountMinor = 100; return r },
		"can-pay-with-gateway": func() wallet.Request { r := validCanPay(); r.Gateway = "psp"; return r },
		"can-pay-with-timeout": func() wallet.Request { r := validCanPay(); r.TimeoutMillis = 5000; return r },
		"can-pay-with-merchant": func() wallet.Request {
			r := validCanPay()
			r.MerchantName = "Shop"
			return r
		},
		"empty-merchant":   func() wallet.Request { r := validPay(); r.MerchantName = ""; return r },
		"blank-merchant":   func() wallet.Request { r := validPay(); r.MerchantName = "   "; return r },
		"control-merchant": func() wallet.Request { r := validPay(); r.MerchantName = "Shop\nInc"; return r },
		"long-merchant": func() wallet.Request {
			r := validPay()
			r.MerchantName = strings.Repeat("a", wallet.MaxMerchantNameBytes+1)
			return r
		},
		"lower-country":   func() wallet.Request { r := validPay(); r.CountryCode = "us"; return r },
		"long-country":    func() wallet.Request { r := validPay(); r.CountryCode = "USA"; return r },
		"digit-country":   func() wallet.Request { r := validPay(); r.CountryCode = "U1"; return r },
		"lower-currency":  func() wallet.Request { r := validPay(); r.CurrencyCode = "usd"; return r },
		"short-currency":  func() wallet.Request { r := validPay(); r.CurrencyCode = "US"; return r },
		"long-currency":   func() wallet.Request { r := validPay(); r.CurrencyCode = "USDT"; return r },
		"zero-amount":     func() wallet.Request { r := validPay(); r.AmountMinor = 0; return r },
		"negative-amount": func() wallet.Request { r := validPay(); r.AmountMinor = -100; return r },
		"overflow-amount": func() wallet.Request { r := validPay(); r.AmountMinor = wallet.MaxAmountMinor + 1; return r },
		"empty-gateway":   func() wallet.Request { r := validPay(); r.Gateway = ""; return r },
		"unsafe-gateway":  func() wallet.Request { r := validPay(); r.Gateway = "bad gateway!"; return r },
		"long-gateway": func() wallet.Request {
			r := validPay()
			r.Gateway = strings.Repeat("g", wallet.MaxGatewayBytes+1)
			return r
		},
		"too-many-gw-params": func() wallet.Request {
			r := validPay()
			r.GatewayParameters = map[string]string{}
			for i := 0; i <= wallet.MaxGatewayParameters; i++ {
				r.GatewayParameters[fmt.Sprintf("k%d", i)] = "v"
			}
			return r
		},
		"unsafe-gw-key": func() wallet.Request {
			r := validPay()
			r.GatewayParameters = map[string]string{"bad key": "v"}
			return r
		},
		"long-gw-key": func() wallet.Request {
			r := validPay()
			r.GatewayParameters = map[string]string{strings.Repeat("k", wallet.MaxGatewayParamKeyBytes+1): "v"}
			return r
		},
		"empty-gw-val":   func() wallet.Request { r := validPay(); r.GatewayParameters = map[string]string{"k": ""}; return r },
		"control-gw-val": func() wallet.Request { r := validPay(); r.GatewayParameters = map[string]string{"k": "a\nb"}; return r },
		"long-gw-val": func() wallet.Request {
			r := validPay()
			r.GatewayParameters = map[string]string{"k": strings.Repeat("v", wallet.MaxGatewayParamValueBytes+1)}
			return r
		},
		"too-many-items": func() wallet.Request {
			r := validPay()
			r.LineItems = make([]wallet.LineItem, wallet.MaxLineItems+1)
			for i := range r.LineItems {
				r.LineItems[i] = wallet.LineItem{Label: "Item", AmountMinor: 100}
			}
			return r
		},
		"empty-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "  ", AmountMinor: 100}}
			return r
		},
		"control-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "A\tB", AmountMinor: 100}}
			return r
		},
		"long-item-label": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: strings.Repeat("x", wallet.MaxLineItemLabelBytes+1), AmountMinor: 100}}
			return r
		},
		"zero-item-amount": func() wallet.Request {
			r := validPay()
			r.LineItems = []wallet.LineItem{{Label: "Tax", AmountMinor: 0}}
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

func TestRawPayloadRejectsFloatAndUnknownFields(t *testing.T) {
	reg, err := extension.New(wallet.Definition())
	if err != nil {
		t.Fatal(err)
	}
	badPayloads := map[string]string{
		"float-amount":  `{"operation":"pay","environment":"test","networks":["visa"],"merchantName":"Shop","countryCode":"US","currencyCode":"USD","amountMinor":12.34,"gateway":"psp"}`,
		"unknown-field": `{"operation":"can-pay","environment":"test","networks":["visa"],"extra":true}`,
		"trailing-json": `{"operation":"can-pay","environment":"test","networks":["visa"]}{}`,
		"wrong-name":    `{"operation":"can-pay","environment":"test","networks":["visa"]}`,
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
		secretToken   = "SECRET_WALLET_TOKEN_987654321"
		secretDigits  = "4242"
		gatewaySecret = "GW_SECRET_TOKEN_XYZ"
	)

	canPayReq := validCanPay()
	payReq := validPay()
	payReq.GatewayParameters["secret"] = gatewaySecret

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
			Provider:  wallet.ProviderApplePay,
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

	// Invalid results must be rejected and MUST NEVER leak secretToken, secretDigits, or gatewaySecret.
	oversizedToken := prefix + strings.Repeat("a", wallet.MaxTokenJSONBytes-len(prefix)-len(suffix)+1) + suffix
	oversizedWithSecret := `{"s":"` + secretToken + strings.Repeat("z", wallet.MaxTokenJSONBytes) + `"}`

	assertNoLeak := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		msg := err.Error()
		for _, needle := range []string{secretToken, secretDigits, gatewaySecret} {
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

	// Bad raw JSON strings containing secret token must not leak through ParseResult/AcceptService
	op, err := wallet.Service(payReq)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := extension.New(wallet.Definition())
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

	// Invalid request with gateway secret must not leak gateway secret in error
	badReq := payReq
	badReq.GatewayParameters = map[string]string{"bad key": gatewaySecret}
	_, err = wallet.Service(badReq)
	assertNoLeak(t, err)
}

func TestRedactionAndFormatting(t *testing.T) {
	const (
		secretToken   = "TOP_SECRET_PAYMENT_TOKEN_12345"
		secretDigits  = "9876"
		gatewaySecret = "TOP_SECRET_GATEWAY_PARAM_ABCDE"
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
	// Original must remain untouched.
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

	req := validPay()
	req.GatewayParameters = map[string]string{"merchantSecret": gatewaySecret}
	redactedReq := req.Redacted()
	if redactedReq.GatewayParameters["merchantSecret"] != "[REDACTED]" {
		t.Fatalf("gateway param not redacted: %+v", redactedReq.GatewayParameters)
	}
	for _, formatted := range []string{
		fmt.Sprint(req),
		fmt.Sprintf("%#v", req),
	} {
		if strings.Contains(formatted, gatewaySecret) {
			t.Fatalf("formatted request leaked gateway secret: %s", formatted)
		}
	}
}

func TestEndToEndNativeUIAdmission(t *testing.T) {
	const secretToken = "E2E_SECRET_PAYMENT_TOKEN"
	var (
		lastStatus nativeui.EffectStatus
		lastResult wallet.Result
	)

	app, err := nativeui.NewWithExtensions("/", []extension.Definition{wallet.Definition()}, nativeui.Route{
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

	// Renderer with gofastr.wallet/v1 available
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

	// 5. Renderer without gofastr.wallet/v1 still settles unsupported cleanly if reported
	noWallet := nativeuitest.Open(t, app, "/", "android")
	issuedNoWallet := noWallet.Action("pay", nil)
	if issuedNoWallet.Error != nil {
		// Runtime may either refuse unsupported service at action time or let renderer settle unsupported.
		t.Logf("runtime refused wallet action without capability: %+v", issuedNoWallet.Error)
	} else {
		doneUnsupported := noWallet.ServiceResult(issuedNoWallet, nativeui.ServiceResult{
			Status:  nativeui.EffectUnsupported,
			Message: "Google Pay is unavailable on this device.",
		})
		if doneUnsupported.Error != nil || lastStatus != nativeui.EffectUnsupported {
			t.Fatalf("unsupported settlement failed: %+v", doneUnsupported)
		}
	}
}
