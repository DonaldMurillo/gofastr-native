package iap

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPlayPurchaseTransactionValidation(t *testing.T) {
	id := "play_" + strings.Repeat("a", 64)
	valid := Transaction{ID: id, OriginalID: id, ProductID: "demo.unlock", Type: NonConsumable, PurchasedAt: 1}
	request := Request{Operation: Purchase, ProductID: valid.ProductID}
	result := func(transaction Transaction) Result {
		return Result{PurchaseState: Purchased, Transaction: &transaction}
	}
	if err := request.Accept(result(valid)); err != nil {
		t.Fatalf("valid Play purchase rejected: %v", err)
	}
	sub := Transaction{ID: id, OriginalID: id, ProductID: "demo.monthly", Type: AutoRenewable, PurchasedAt: 1}
	if err := (Request{Operation: Purchase, ProductID: sub.ProductID}).Accept(result(sub)); err != nil {
		t.Fatalf("valid Play subscription purchase rejected: %v", err)
	}
	if err := (Request{Operation: Entitlements}).Accept(Result{Transactions: []Transaction{valid, {ID: "play_" + strings.Repeat("b", 64), OriginalID: "play_" + strings.Repeat("b", 64), ProductID: sub.ProductID, Type: AutoRenewable, PurchasedAt: 2}}}); err != nil {
		t.Fatalf("valid Play mixed entitlements rejected: %v", err)
	}
	subStatus := Request{Operation: SubscriptionStatus, ProductID: sub.ProductID}
	if err := subStatus.Accept(Result{Subscriptions: []Subscription{{State: Subscribed, AutoRenews: true, Transaction: sub}}}); err != nil {
		t.Fatalf("valid Play subscriptionStatus (autoRenews=true) rejected: %v", err)
	}
	if err := subStatus.Accept(Result{Subscriptions: []Subscription{{State: Subscribed, AutoRenews: false, Transaction: sub}}}); err != nil {
		t.Fatalf("valid Play subscriptionStatus (autoRenews=false) rejected: %v", err)
	}
	if err := subStatus.Accept(Result{}); err != nil {
		t.Fatalf("empty Play subscriptionStatus rejected: %v", err)
	}
	if err := subStatus.Accept(Result{Subscriptions: []Subscription{{State: Subscribed, AutoRenews: true, Transaction: valid}}}); err == nil {
		t.Fatal("accepted non-consumable Play transaction in subscriptionStatus")
	}
	setID := func(id string) func(*Transaction) {
		return func(tx *Transaction) {
			tx.ID, tx.OriginalID = id, id
		}
	}
	for _, test := range []struct {
		name   string
		change func(*Transaction)
	}{
		{"original ID mismatch", func(tx *Transaction) { tx.OriginalID = "play_" + strings.Repeat("b", 64) }},
		{"consumable", func(tx *Transaction) { tx.Type = Consumable }},
		{"non-renewing", func(tx *Transaction) { tx.Type = NonRenewing }},
		{"expiresAt set", func(tx *Transaction) { tx.Type = AutoRenewable; tx.ExpiresAt = 2 }},
		{"revokedAt set", func(tx *Transaction) { tx.Type = AutoRenewable; tx.RevokedAt = 2 }},
		{"upgraded", func(tx *Transaction) { tx.Type = AutoRenewable; tx.IsUpgraded = true }},
		{"short digest", setID(id[:len(id)-1])},
		{"long digest", setID(id + "a")},
		{"nonhex digest", setID(id[:len(id)-1] + "x")},
		{"jws representation set", func(tx *Transaction) { tx.JWSRepresentation = "a.b.c" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			transaction := valid
			test.change(&transaction)
			if err := request.Accept(result(transaction)); err == nil {
				t.Fatal("accepted an invalid Play transaction")
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	for _, r := range []Request{
		{Operation: Products, ProductIDs: []string{"demo.unlock", "DEMO_123"}},
		{Operation: Purchase, ProductID: "demo.unlock"},
		{Operation: SubscriptionStatus, ProductID: "demo.monthly"},
		{Operation: Finish, TransactionID: "0"},
		{Operation: Finish, TransactionID: "18446744073709551615"},
		{Operation: Sync}, {Operation: Entitlements}, {Operation: Updates},
	} {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	for _, r := range []Request{
		{}, {Operation: "restore"},
		{Operation: Products}, {Operation: Products, ProductIDs: []string{"a", "a"}},
		{Operation: Products, ProductIDs: []string{"a", "a/"}},
		{Operation: Products, ProductIDs: make([]string, MaxProductIDs+1)},
		{Operation: Purchase, ProductID: strings.Repeat("a", 101)},
		{Operation: Purchase, ProductID: "é"},
		{Operation: Purchase, ProductID: "a", TransactionID: "1"},
		{Operation: Finish, TransactionID: "01"},
		{Operation: Finish},
		{Operation: Finish, TransactionID: "18446744073709551616"},
		{Operation: Entitlements, ProductIDs: []string{"a"}},
	} {
		if err := r.Validate(); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
}

func TestTypedResultValidation(t *testing.T) {
	transaction := Transaction{ID: "18446744073709551615", OriginalID: "1", ProductID: "demo.unlock",
		Type: NonConsumable, PurchasedAt: 1700000000000}
	purchase := Request{Operation: Purchase, ProductID: transaction.ProductID}
	success := Result{PurchaseState: Purchased, Transaction: &transaction}
	raw, err := json.Marshal(success)
	if err != nil || !strings.Contains(string(raw), `"id":"18446744073709551615"`) {
		t.Fatalf("transaction ID is not lossless: %s (%v)", raw, err)
	}
	var decoded Result
	if err := json.Unmarshal(raw, &decoded); err != nil || purchase.Accept(decoded) != nil || *decoded.Transaction != transaction {
		t.Fatalf("round trip: %+v (%v)", decoded, err)
	}
	if err := purchase.Accept(Result{PurchaseState: Pending}); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []Result{{}, {PurchaseState: Purchased}, {PurchaseState: Pending, Transaction: &transaction},
		{PurchaseState: Purchased, Transaction: &transaction, Transactions: []Transaction{transaction}}} {
		if err := purchase.Accept(outcome); err == nil {
			t.Errorf("accepted contradictory purchase outcome %+v", outcome)
		}
	}
	if err := (Request{Operation: Purchase, ProductID: "other"}).Accept(success); err == nil {
		t.Fatal("accepted transaction for the wrong product")
	}
	catalog := Request{Operation: Products, ProductIDs: []string{"demo.unlock", "demo.missing"}}
	product := Product{ID: "demo.unlock", Type: NonConsumable, DisplayName: "Unlock", DisplayPrice: "$0.99"}
	if err := catalog.Accept(Result{Products: []Product{product}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Accept(Result{Products: []Product{product, product}}); err == nil {
		t.Fatal("accepted duplicate products")
	}
	transaction.RevokedAt = transaction.PurchasedAt
	observed := Result{Transactions: []Transaction{transaction}}
	if (Request{Operation: Updates}).Accept(observed) != nil || (Request{Operation: Entitlements}).Accept(observed) == nil {
		t.Fatal("a revocation is an update, not an entitlement")
	}
	transaction.Type = AutoRenewable
	transaction.ID, transaction.OriginalID = "0", "0"
	status := Request{Operation: SubscriptionStatus, ProductID: "demo.monthly"}
	if err := status.Accept(Result{Subscriptions: []Subscription{{State: GracePeriod, AutoRenews: true, Transaction: transaction}}}); err != nil {
		t.Fatal(err)
	}
	if err := (Request{Operation: Updates}).Accept(Result{Transactions: []Transaction{transaction}}); err != nil {
		t.Fatal(err)
	}
}

func TestJWSRepresentationRoundTripAndValidation(t *testing.T) {
	jws := "eyJhbGciOiJFUzI1NiJ9.eyJ0cmFuc2FjdGlvbklkIjoiMSJ9.c2lnbmF0dXJl"
	tx := Transaction{
		ID:                "42",
		OriginalID:        "42",
		ProductID:         "demo.unlock",
		Type:              NonConsumable,
		PurchasedAt:       1700000000000,
		JWSRepresentation: jws,
	}
	purchase := Request{Operation: Purchase, ProductID: tx.ProductID}
	raw, err := json.Marshal(Result{PurchaseState: Purchased, Transaction: &tx})
	if err != nil {
		t.Fatalf("marshal with jws: %v", err)
	}
	if !strings.Contains(string(raw), `"jwsRepresentation":"`+jws+`"`) {
		t.Fatalf("missing jwsRepresentation in JSON: %s", raw)
	}
	var decoded Result
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal with jws: %v", err)
	}
	if err := purchase.Accept(decoded); err != nil {
		t.Fatalf("valid jws rejected: %v", err)
	}
	if decoded.Transaction == nil || *decoded.Transaction != tx {
		t.Fatalf("jws round-trip mismatch: got %+v want %+v", decoded.Transaction, tx)
	}

	// Empty JWSRepresentation is omitted on wire and accepted.
	withoutJWS := tx
	withoutJWS.JWSRepresentation = ""
	rawEmpty, err := json.Marshal(withoutJWS)
	if err != nil {
		t.Fatalf("marshal without jws: %v", err)
	}
	if strings.Contains(string(rawEmpty), "jwsRepresentation") {
		t.Fatalf("empty jwsRepresentation should be omitted: %s", rawEmpty)
	}

	// Boundary length: exactly MaxJWSRepresentationBytes is accepted across operations.
	atLimit := tx
	atLimit.JWSRepresentation = strings.Repeat("x", MaxJWSRepresentationBytes)
	if err := purchase.Accept(Result{PurchaseState: Purchased, Transaction: &atLimit}); err != nil {
		t.Fatalf("jws at max length rejected: %v", err)
	}
	if err := (Request{Operation: Entitlements}).Accept(Result{Transactions: []Transaction{atLimit}}); err != nil {
		t.Fatalf("entitlements jws at max length rejected: %v", err)
	}
	if err := (Request{Operation: Updates}).Accept(Result{Transactions: []Transaction{atLimit}}); err != nil {
		t.Fatalf("updates jws at max length rejected: %v", err)
	}
	subAtLimit := atLimit
	subAtLimit.ProductID = "demo.monthly"
	subAtLimit.Type = AutoRenewable
	if err := (Request{Operation: SubscriptionStatus, ProductID: subAtLimit.ProductID}).Accept(Result{
		Subscriptions: []Subscription{{State: Subscribed, AutoRenews: true, Transaction: subAtLimit}},
	}); err != nil {
		t.Fatalf("subscriptionStatus jws at max length rejected: %v", err)
	}

	// Oversized JWSRepresentation (> MaxJWSRepresentationBytes) is rejected.
	overLimit := tx
	overLimit.JWSRepresentation = strings.Repeat("x", MaxJWSRepresentationBytes+1)
	if err := purchase.Accept(Result{PurchaseState: Purchased, Transaction: &overLimit}); err == nil {
		t.Fatal("accepted purchase with oversized jwsRepresentation")
	}
	if err := (Request{Operation: Entitlements}).Accept(Result{Transactions: []Transaction{overLimit}}); err == nil {
		t.Fatal("accepted entitlement with oversized jwsRepresentation")
	}
	if err := (Request{Operation: Updates}).Accept(Result{Transactions: []Transaction{overLimit}}); err == nil {
		t.Fatal("accepted update with oversized jwsRepresentation")
	}
	subOverLimit := overLimit
	subOverLimit.ProductID = "demo.monthly"
	subOverLimit.Type = AutoRenewable
	if err := (Request{Operation: SubscriptionStatus, ProductID: subOverLimit.ProductID}).Accept(Result{
		Subscriptions: []Subscription{{State: Subscribed, AutoRenews: true, Transaction: subOverLimit}},
	}); err == nil {
		t.Fatal("accepted subscriptionStatus with oversized jwsRepresentation")
	}
}

func TestDropOversizeJWSKeepsTransactions(t *testing.T) {
	oversize := strings.Repeat("x", MaxJWSRepresentationBytes+1)
	atLimit := strings.Repeat("y", MaxJWSRepresentationBytes)
	tx := func(id, jws string) Transaction {
		return Transaction{ID: id, OriginalID: id, ProductID: "demo.unlock", Type: NonConsumable, PurchasedAt: 1, JWSRepresentation: jws}
	}
	sub := func(id, jws string) Subscription {
		transaction := tx(id, jws)
		transaction.ProductID, transaction.Type = "demo.monthly", AutoRenewable
		return Subscription{State: Subscribed, AutoRenews: true, Transaction: transaction}
	}

	purchase := Request{Operation: Purchase, ProductID: "demo.unlock"}
	bought := tx("1", oversize)
	result := Result{PurchaseState: Purchased, Transaction: &bought}
	if n := result.DropOversizeJWS(); n != 1 || bought.JWSRepresentation != "" || bought.ID != "1" {
		t.Fatalf("purchase: dropped %d, transaction %+v", n, bought)
	}
	if err := purchase.Accept(result); err != nil {
		t.Fatalf("purchase rejected after dropping oversize JWS: %v", err)
	}

	for _, op := range []Operation{Entitlements, Updates} {
		list := Result{Transactions: []Transaction{tx("2", "a.b.c"), tx("3", oversize), tx("4", atLimit)}}
		if n := list.DropOversizeJWS(); n != 1 {
			t.Fatalf("%s: dropped %d, want 1", op, n)
		}
		if len(list.Transactions) != 3 || list.Transactions[0].JWSRepresentation != "a.b.c" ||
			list.Transactions[1].JWSRepresentation != "" || list.Transactions[2].JWSRepresentation != atLimit {
			t.Fatalf("%s: wrong transactions after drop: %d kept", op, len(list.Transactions))
		}
		if err := (Request{Operation: op}).Accept(list); err != nil {
			t.Fatalf("%s rejected after dropping oversize JWS: %v", op, err)
		}
	}

	status := Result{Subscriptions: []Subscription{sub("5", oversize), sub("6", "a.b.c")}}
	if n := status.DropOversizeJWS(); n != 1 || status.Subscriptions[0].Transaction.JWSRepresentation != "" ||
		status.Subscriptions[1].Transaction.JWSRepresentation != "a.b.c" {
		t.Fatalf("subscriptionStatus: dropped %d, %+v", n, status.Subscriptions)
	}
	if err := (Request{Operation: SubscriptionStatus, ProductID: "demo.monthly"}).Accept(status); err != nil {
		t.Fatalf("subscriptionStatus rejected after dropping oversize JWS: %v", err)
	}

	// Play transactions never carry a JWS, so an oversize one is left for Accept to reject.
	playID := "play_" + strings.Repeat("a", 64)
	play := Result{Transactions: []Transaction{{ID: playID, OriginalID: playID, ProductID: "demo.unlock", Type: NonConsumable, PurchasedAt: 1, JWSRepresentation: oversize}}}
	if n := play.DropOversizeJWS(); n != 0 || play.Transactions[0].JWSRepresentation != oversize {
		t.Fatalf("play transaction JWS changed: dropped %d", n)
	}
	if (Request{Operation: Entitlements}).Accept(play) == nil {
		t.Fatal("accepted a Play transaction carrying a JWS")
	}
	var none *Result
	if none.DropOversizeJWS() != 0 {
		t.Fatal("nil result dropped a JWS")
	}
}
