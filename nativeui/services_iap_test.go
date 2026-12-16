package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestIAPServiceValidation(t *testing.T) {
	request := ServiceRequest{ID: "store", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.product"}}
	if err := request.Validate(); err != nil || request.capability() != CapabilityIAP || !knownCapability(CapabilityIAP) {
		t.Fatalf("IAP request or capability not recognized: %v", err)
	}
	if cloned := cloneService(&request); cloned.IAP == nil || cloned.IAP == request.IAP || cloned.IAP.ProductID != request.IAP.ProductID {
		t.Fatal("IAP operation was not independently cloned")
	}
	pending := ServiceResult{Status: EffectCompleted, IAP: &iap.Result{PurchaseState: iap.Pending}}
	if err := request.accept(pending); err != nil {
		t.Fatal(err)
	}
	if err := request.accept(ServiceResult{Status: EffectUnsupported, Message: "Requires native iOS."}); err != nil {
		t.Fatal(err)
	}
	if request.accept(ServiceResult{Status: EffectCompleted}) == nil || request.accept(ServiceResult{Status: EffectCancelled, IAP: pending.IAP}) == nil {
		t.Fatal("accepted missing or unsolicited IAP content")
	}
	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "plain"}}
	if other.accept(pending) == nil {
		t.Fatal("unrelated service accepted IAP content")
	}
	request.Clipboard = other.Clipboard
	if request.Validate() == nil {
		t.Fatal("accepted a mixed request")
	}
}

func TestPlayBillingContract(t *testing.T) {
	hello := Hello{Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityIAP: SupportUnavailable,
	}}
	contract, err := Negotiate(hello)
	if err != nil || contract.OperationSupport(CapabilityIAP, string(iap.Products)) != SupportUnavailable {
		t.Fatalf("missing provider: %+v (%v)", contract, err)
	}
	hello.Capabilities[CapabilityIAP] = SupportAvailable
	hello.Operations = map[Capability][]string{CapabilityIAP: {"products", "purchase", "entitlements", "subscriptionStatus", "finish"}}
	contract, err = Negotiate(hello)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []iap.Operation{iap.Products, iap.Purchase, iap.Entitlements, iap.SubscriptionStatus, iap.Finish} {
		if contract.OperationSupport(CapabilityIAP, string(operation)) != SupportAvailable {
			t.Errorf("operation %s unavailable", operation)
		}
	}
	for _, operation := range []iap.Operation{iap.Updates, iap.Sync} {
		if contract.OperationSupport(CapabilityIAP, string(operation)) != SupportUnavailable {
			t.Errorf("unsupported operation %s advertised", operation)
		}
	}

	id := "play_" + strings.Repeat("a", 64)
	subID := "play_" + strings.Repeat("b", 64)
	product := "demo.unlock"
	subProduct := "demo.monthly"
	transaction := `{"id":"` + id + `","originalId":"` + id + `","productId":"demo.unlock","type":"nonConsumable","purchasedAt":1}`
	subTransaction := `{"id":"` + subID + `","originalId":"` + subID + `","productId":"demo.monthly","type":"autoRenewable","purchasedAt":2}`
	for _, tt := range []struct {
		request iap.Request
		wire    string
		valid   bool
	}{
		{iap.Request{Operation: iap.Products, ProductIDs: []string{product, subProduct}}, `{"status":"completed","iap":{"products":[{"id":"demo.unlock","type":"nonConsumable","displayName":"Unlock","displayPrice":"$1.69"},{"id":"demo.monthly","type":"autoRenewable","displayName":"Monthly","displayPrice":"$4.99"}]}}`, true},
		{iap.Request{Operation: iap.Products, ProductIDs: []string{product}}, `{"status":"unsupported"}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"pending"}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: subProduct}, `{"status":"completed","iap":{"purchaseState":"pending"}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"cancelled"}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + transaction + `}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: subProduct}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + subTransaction + `}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: "demo.other"}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + transaction + `}}`, false},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"pending","transaction":` + transaction + `}}`, false},
		{iap.Request{Operation: iap.Entitlements}, `{"status":"completed","iap":{"transactions":[` + transaction + `,` + subTransaction + `]}}`, true},
		{iap.Request{Operation: iap.Entitlements}, `{"status":"completed","iap":{"transactions":[` + transaction + `,` + transaction + `]}}`, false},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":true,"transaction":` + subTransaction + `}]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":false,"transaction":` + subTransaction + `}]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":true,"transaction":` + transaction + `}]}}`, false},
		{iap.Request{Operation: iap.Finish, TransactionID: id}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: subID}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: "18446744073709551615"}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: "play_" + strings.Repeat("A", 64)}, `{"status":"completed","iap":{}}`, false},
	} {
		request := ServiceRequest{ID: "store", IAP: &tt.request}
		var result ServiceResult
		if err := json.Unmarshal([]byte(tt.wire), &result); err != nil {
			t.Fatal(err)
		}
		err := request.Validate()
		if err == nil {
			err = request.accept(result)
		}
		if (err == nil) != tt.valid {
			t.Errorf("%+v with %s: valid=%t, got %v", tt.request, tt.wire, tt.valid, err)
		}
	}
}

func TestIAPPurchaseRequiresExplicitAction(t *testing.T) {
	ctx := context.Background()
	purchaseReq := &ServiceRequest{ID: "buy", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}}
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title: "Store",
				Text:  "Plans",
				Actions: []Action{
					{ID: "check", Label: "Check"},
					{ID: "buy", Label: "Subscribe"},
				},
			}, nil
		},
		Actions: map[string]Handle{
			"check": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "check", IAP: &iap.Request{Operation: iap.Entitlements}}}, nil
			},
			"buy": func(context.Context, Request) (Result, error) {
				return Result{Service: purchaseReq}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"check": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Service: purchaseReq}, nil
			},
			"buy": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Purchased."}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, ctx, runtime, Command{
		Kind: "hello",
		Hello: &Hello{
			Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "android",
			Capabilities: map[Capability]Support{
				CapabilityNavigation: SupportAvailable,
				CapabilityEditor:     SupportAvailable,
				CapabilityIAP:        SupportAvailable,
			},
			Operations: map[Capability][]string{
				CapabilityIAP: {string(iap.Entitlements), string(iap.Purchase)},
			},
		},
	})
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || opened.Instance == "" {
		t.Fatalf("open failed: %+v", opened)
	}

	// 1. Continuation returning iap.Purchase must be refused with invalid_request.
	checkCmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "c1", Action: "check", Revision: 1}
	serviceCommand(t, ctx, runtime, checkCmd)
	checkCmd.Kind = "complete"
	checkAdmitted := serviceCommand(t, ctx, runtime, checkCmd)
	if checkAdmitted.Error != nil || checkAdmitted.ServiceID == "" {
		t.Fatalf("entitlements check not admitted: %+v", checkAdmitted)
	}
	settle := Command{
		Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "r1", ServiceID: checkAdmitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{Status: EffectCompleted, IAP: &iap.Result{}},
	}
	if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
		t.Fatalf("entitlements service-result failed: %+v", reply)
	}
	settle.Kind = "complete"
	chained := serviceCommand(t, ctx, runtime, settle)
	if chained.Error == nil || chained.Error.Code != "invalid_request" || chained.ServiceID != "" {
		t.Fatalf("continuation returning iap.Purchase must fail with invalid_request, got %+v", chained)
	}

	// 2. Defense-in-depth: presentService refuses dropRevision != nil for iap.Purchase.
	session := runtime.sessions[opened.Instance]
	rev := session.revision
	session.mu.Lock()
	dropReply := Reply{Version: ProtocolVersion, Response: &Response{Version: ProtocolVersion, Result: Result{Service: purchaseReq}}}
	runtime.presentService(ctx, session, &runtimeAction{
		sourceAction: "buy",
		dropRevision: &rev,
		response:     Response{Version: ProtocolVersion, Result: Result{Service: purchaseReq}},
	}, Command{Revision: session.revision}, &dropReply)
	session.mu.Unlock()
	if dropReply.Error == nil || dropReply.Error.Code != "invalid_request" || dropReply.ServiceID != "" {
		t.Fatalf("presentService did not refuse file-drop iap.Purchase: %+v", dropReply)
	}

	// 3. Direct explicit screen action is admitted normally.
	buyCmd := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "b1", Action: "buy", Revision: 1}
	serviceCommand(t, ctx, runtime, buyCmd)
	buyCmd.Kind = "complete"
	buyAdmitted := serviceCommand(t, ctx, runtime, buyCmd)
	if buyAdmitted.Error != nil || buyAdmitted.ServiceID == "" || buyAdmitted.Response == nil || buyAdmitted.Response.Service == nil {
		t.Fatalf("direct explicit iap.Purchase action was not admitted: %+v", buyAdmitted)
	}
}

func TestIAPOversizeJWSIsDroppedNotFatal(t *testing.T) {
	ctx := context.Background()
	oversize := strings.Repeat("x", iap.MaxJWSRepresentationBytes+1)
	var got iap.Result
	app, err := New("/", Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Store", Text: "Plans", Actions: []Action{{ID: "buy", Label: "Buy"}}}, nil
		},
		Actions: map[string]Handle{
			"buy": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "buy", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.unlock"}}}, nil
			},
		},
		Services: map[string]ServiceRespond{
			"buy": func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				got = *outcome.IAP
				return Result{Announcement: "Purchased."}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello := serviceCommand(t, ctx, runtime, Command{
		Kind: "hello",
		Hello: &Hello{
			Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "uikit",
			Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityIAP: SupportAvailable},
			Operations:   map[Capability][]string{CapabilityIAP: {string(iap.Purchase)}},
		},
	})
	opened := serviceCommand(t, ctx, runtime, Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil {
		t.Fatalf("open failed: %+v", opened)
	}
	buy := Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "b1", Action: "buy", Revision: 1}
	serviceCommand(t, ctx, runtime, buy)
	buy.Kind = "complete"
	admitted := serviceCommand(t, ctx, runtime, buy)
	if admitted.Error != nil || admitted.ServiceID == "" {
		t.Fatalf("purchase not admitted: %+v", admitted)
	}
	transaction := iap.Transaction{ID: "7", OriginalID: "7", ProductID: "demo.unlock", Type: iap.NonConsumable, PurchasedAt: 1, JWSRepresentation: oversize}
	settle := Command{
		Kind: "service-result", Connection: hello.Connection, Instance: opened.Instance,
		RequestID: "r1", ServiceID: admitted.ServiceID, Revision: 1,
		ServiceResult: &ServiceResult{Status: EffectCompleted, IAP: &iap.Result{PurchaseState: iap.Purchased, Transaction: &transaction}},
	}
	if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
		t.Fatalf("purchase with oversize JWS was rejected: %+v", reply.Error)
	}
	settle.Kind = "complete"
	if reply := serviceCommand(t, ctx, runtime, settle); reply.Error != nil {
		t.Fatalf("purchase with oversize JWS did not settle: %+v", reply.Error)
	}
	if got.Transaction == nil || got.Transaction.ID != "7" || got.Transaction.JWSRepresentation != "" {
		t.Fatalf("continuation did not receive the purchase with its JWS cleared: %+v", got.Transaction)
	}
}
