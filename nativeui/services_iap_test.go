package nativeui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func iapHello(renderer string, ops ...string) *Hello {
	return &Hello{
		Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: renderer,
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityIAP: SupportAvailable},
		Operations:   map[Capability][]string{CapabilityIAP: ops},
	}
}

func TestIAPServiceValidation(t *testing.T) {
	req := ServiceRequest{ID: "store", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.product"}}
	if err := req.Validate(); err != nil || req.capability() != CapabilityIAP || !knownCapability(CapabilityIAP) {
		t.Fatalf("IAP request or capability not recognized: %v", err)
	}
	if cloned := cloneService(&req); cloned.IAP == nil || cloned.IAP == req.IAP || cloned.IAP.ProductID != req.IAP.ProductID {
		t.Fatal("IAP operation was not independently cloned")
	}
	pending := ServiceResult{Status: EffectCompleted, IAP: &iap.Result{PurchaseState: iap.Pending}}
	if err := req.accept(pending); err != nil {
		t.Fatal(err)
	}
	if err := req.accept(ServiceResult{Status: EffectUnsupported, Message: "Requires native iOS."}); err != nil {
		t.Fatal(err)
	}
	if req.accept(ServiceResult{Status: EffectCompleted}) == nil || req.accept(ServiceResult{Status: EffectCancelled, IAP: pending.IAP}) == nil {
		t.Fatal("accepted missing or unsolicited IAP content")
	}
	other := ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: "plain"}}
	if other.accept(pending) == nil {
		t.Fatal("unrelated service accepted IAP content")
	}
	req.Clipboard = other.Clipboard
	if req.Validate() == nil {
		t.Fatal("accepted a mixed request")
	}
}

func TestPlayBillingContract(t *testing.T) {
	hello := Hello{Minimum: ProtocolVersion, Maximum: ProtocolVersion, Renderer: "android", Capabilities: map[Capability]Support{
		CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable, CapabilityIAP: SupportUnavailable,
	}}
	if c, err := Negotiate(hello); err != nil || c.OperationSupport(CapabilityIAP, string(iap.Products)) != SupportUnavailable {
		t.Fatalf("missing provider: %+v (%v)", c, err)
	}
	c, err := Negotiate(*iapHello("android", "products", "purchase", "entitlements", "updates", "subscriptionStatus", "finish"))
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []iap.Operation{iap.Products, iap.Purchase, iap.Entitlements, iap.Updates, iap.SubscriptionStatus, iap.Finish} {
		if c.OperationSupport(CapabilityIAP, string(op)) != SupportAvailable {
			t.Errorf("operation %s unavailable", op)
		}
	}
	if c.OperationSupport(CapabilityIAP, string(iap.Sync)) != SupportUnavailable {
		t.Errorf("unsupported operation %s advertised", iap.Sync)
	}
	if legacy, err := Negotiate(*iapHello("android", "products", "purchase", "entitlements", "subscriptionStatus", "finish")); err != nil ||
		legacy.OperationSupport(CapabilityIAP, string(iap.Updates)) != SupportUnavailable {
		t.Fatalf("legacy android negotiation: %+v (%v)", legacy, err)
	}
	id, subID, consID := "play_"+strings.Repeat("a", 64), "play_"+strings.Repeat("b", 64), "play_"+strings.Repeat("c", 64)
	product, subProduct, consProduct := "demo.unlock", "demo.monthly", "demo.coins"
	tx := `{"id":"` + id + `","originalId":"` + id + `","productId":"demo.unlock","type":"nonConsumable","purchasedAt":1}`
	subTx := `{"id":"` + subID + `","originalId":"` + subID + `","productId":"demo.monthly","type":"autoRenewable","purchasedAt":2}`
	consTx := `{"id":"` + consID + `","originalId":"` + consID + `","productId":"demo.coins","type":"consumable","purchasedAt":3}`
	for _, tt := range []struct {
		req   iap.Request
		wire  string
		valid bool
	}{
		{iap.Request{Operation: iap.Products, ProductIDs: []string{product, consProduct, subProduct}}, `{"status":"completed","iap":{"products":[{"id":"demo.unlock","type":"nonConsumable","displayName":"Unlock","displayPrice":"$1.69"},{"id":"demo.coins","type":"consumable","displayName":"Coins","displayPrice":"$0.99"},{"id":"demo.monthly","type":"autoRenewable","displayName":"Monthly","displayPrice":"$4.99"}]}}`, true},
		{iap.Request{Operation: iap.Products, ProductIDs: []string{product}}, `{"status":"unsupported"}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"pending"}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: consProduct}, `{"status":"completed","iap":{"purchaseState":"pending"}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: subProduct}, `{"status":"completed","iap":{"purchaseState":"pending"}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"cancelled"}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + tx + `}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: consProduct}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + consTx + `}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: subProduct}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + subTx + `}}`, true},
		{iap.Request{Operation: iap.Purchase, ProductID: "demo.other"}, `{"status":"completed","iap":{"purchaseState":"purchased","transaction":` + tx + `}}`, false},
		{iap.Request{Operation: iap.Purchase, ProductID: product}, `{"status":"completed","iap":{"purchaseState":"pending","transaction":` + tx + `}}`, false},
		{iap.Request{Operation: iap.Entitlements}, `{"status":"completed","iap":{"transactions":[` + tx + `,` + subTx + `]}}`, true},
		{iap.Request{Operation: iap.Entitlements}, `{"status":"completed","iap":{"transactions":[` + consTx + `]}}`, false},
		{iap.Request{Operation: iap.Entitlements}, `{"status":"completed","iap":{"transactions":[` + tx + `,` + tx + `]}}`, false},
		{iap.Request{Operation: iap.Updates}, `{"status":"completed","iap":{"transactions":[` + tx + `,` + consTx + `,` + subTx + `]}}`, true},
		{iap.Request{Operation: iap.Updates}, `{"status":"completed","iap":{"transactions":[` + consTx + `,` + consTx + `]}}`, false},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":true,"transaction":` + subTx + `}]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":false,"transaction":` + subTx + `}]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[]}}`, true},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":true,"transaction":` + tx + `}]}}`, false},
		{iap.Request{Operation: iap.SubscriptionStatus, ProductID: subProduct}, `{"status":"completed","iap":{"subscriptions":[{"state":"subscribed","autoRenews":true,"transaction":` + consTx + `}]}}`, false},
		{iap.Request{Operation: iap.Finish, TransactionID: id}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: consID}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: subID}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: "18446744073709551615"}, `{"status":"completed","iap":{}}`, true},
		{iap.Request{Operation: iap.Finish, TransactionID: "play_" + strings.Repeat("A", 64)}, `{"status":"completed","iap":{}}`, false},
	} {
		req := ServiceRequest{ID: "store", IAP: &tt.req}
		var res ServiceResult
		if err := json.Unmarshal([]byte(tt.wire), &res); err != nil {
			t.Fatal(err)
		}
		err := req.Validate()
		if err == nil {
			err = req.accept(res)
		}
		if (err == nil) != tt.valid {
			t.Errorf("%+v with %s: valid=%t, got %v", tt.req, tt.wire, tt.valid, err)
		}
	}
}

func TestIAPPurchaseRequiresExplicitAction(t *testing.T) {
	ctx := context.Background()
	purchaseReq := &ServiceRequest{ID: "buy", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}}
	rt, conn, inst := openClipApp(t, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Store", Text: "Plans", Actions: []Action{{ID: "check", Label: "Check"}, {ID: "buy", Label: "Subscribe"}}}, nil
		},
		Actions: map[string]Handle{
			"check": func(context.Context, Request) (Result, error) {
				return Result{Service: &ServiceRequest{ID: "check", IAP: &iap.Request{Operation: iap.Entitlements}}}, nil
			},
			"buy": func(context.Context, Request) (Result, error) { return Result{Service: purchaseReq}, nil },
		},
		Services: map[string]ServiceRespond{
			"check": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Service: purchaseReq}, nil
			},
			"buy": func(context.Context, Request, ServiceResult) (Result, error) {
				return Result{Announcement: "Purchased."}, nil
			},
		},
	}, RuntimeOptions{}, iapHello("android", string(iap.Entitlements), string(iap.Purchase)))

	checkAdmitted := runFileAction(t, rt, conn, inst, "c1", "check")
	if checkAdmitted.Error != nil || checkAdmitted.ServiceID == "" {
		t.Fatalf("entitlements check not admitted: %+v", checkAdmitted)
	}
	assertRefusedCode(t, settleServiceCmd(t, rt, Command{Connection: conn, Instance: inst}, "r1", checkAdmitted.ServiceID, &ServiceResult{Status: EffectCompleted, IAP: &iap.Result{}}), "invalid_request", "chained iap.Purchase")

	session := rt.sessions[inst]
	rev := session.revision
	session.mu.Lock()
	dropReply := Reply{Version: ProtocolVersion, Response: &Response{Version: ProtocolVersion, Result: Result{Service: purchaseReq}}}
	rt.presentService(ctx, session, &runtimeAction{sourceAction: "buy", dropRevision: &rev, response: Response{Version: ProtocolVersion, Result: Result{Service: purchaseReq}}}, Command{Revision: session.revision}, &dropReply)
	session.mu.Unlock()
	if dropReply.Error == nil || dropReply.Error.Code != "invalid_request" || dropReply.ServiceID != "" {
		t.Fatalf("presentService did not refuse file-drop iap.Purchase: %+v", dropReply)
	}

	if buyAdmitted := runFileAction(t, rt, conn, inst, "b1", "buy"); buyAdmitted.Error != nil || buyAdmitted.ServiceID == "" || buyAdmitted.Response == nil || buyAdmitted.Response.Service == nil {
		t.Fatalf("direct explicit iap.Purchase action was not admitted: %+v", buyAdmitted)
	}
}

func TestIAPOversizeJWSIsDroppedNotFatal(t *testing.T) {
	oversize := strings.Repeat("x", iap.MaxJWSRepresentationBytes+1)
	var got iap.Result
	rt, conn, inst := openClipApp(t, Route{
		Path: "/",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{Title: "Store", Text: "Plans", Actions: []Action{{ID: "buy", Label: "Buy"}}}, nil
		},
		Actions: map[string]Handle{"buy": func(context.Context, Request) (Result, error) {
			return Result{Service: &ServiceRequest{ID: "buy", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "demo.unlock"}}}, nil
		}},
		Services: map[string]ServiceRespond{"buy": func(_ context.Context, _ Request, o ServiceResult) (Result, error) {
			got = *o.IAP
			return Result{Announcement: "Purchased."}, nil
		}},
	}, RuntimeOptions{}, iapHello("uikit", string(iap.Purchase)))
	admitted := runFileAction(t, rt, conn, inst, "b1", "buy")
	if admitted.Error != nil || admitted.ServiceID == "" {
		t.Fatalf("purchase not admitted: %+v", admitted)
	}
	tx := iap.Transaction{ID: "7", OriginalID: "7", ProductID: "demo.unlock", Type: iap.NonConsumable, PurchasedAt: 1, JWSRepresentation: oversize}
	if r := settleServiceCmd(t, rt, Command{Connection: conn, Instance: inst}, "r1", admitted.ServiceID, &ServiceResult{Status: EffectCompleted, IAP: &iap.Result{PurchaseState: iap.Purchased, Transaction: &tx}}); r.Error != nil {
		t.Fatalf("purchase with oversize JWS did not settle: %+v", r)
	}
	if got.Transaction == nil || got.Transaction.ID != "7" || got.Transaction.JWSRepresentation != "" {
		t.Fatalf("continuation did not receive purchase with JWS cleared: %+v", got.Transaction)
	}
}
