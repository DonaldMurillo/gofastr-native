package nativeui

import (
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
