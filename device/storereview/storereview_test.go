package storereview

import (
	"encoding/json"
	"testing"
)

func TestRequestValidate(t *testing.T) {
	if err := (Request{Operation: RequestReview}).Validate(); err != nil {
		t.Fatalf("valid request failed: %v", err)
	}
	for _, operation := range []string{"", "open", "prompt", "REQUEST", "request "} {
		if err := (Request{Operation: operation}).Validate(); err == nil {
			t.Errorf("accepted invalid operation %q", operation)
		}
	}
}

func TestRequestAccept(t *testing.T) {
	valid := Request{Operation: RequestReview}
	if err := valid.Accept(Result{HandedOff: true}); err != nil {
		t.Fatalf("handed-off result rejected: %v", err)
	}
	if err := valid.Accept(Result{HandedOff: false}); err == nil {
		t.Fatal("accepted completed result without handoff confirmation")
	}
	if err := (Request{Operation: "other"}).Accept(Result{HandedOff: true}); err == nil {
		t.Fatal("accepted result for invalid request")
	}
}

func TestWireEncoding(t *testing.T) {
	encoded, err := json.Marshal(Request{Operation: RequestReview})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"operation":"request"}` {
		t.Fatalf("request wire JSON = %s", encoded)
	}
	encoded, err = json.Marshal(Result{HandedOff: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"handedOff":true}` {
		t.Fatalf("result wire JSON = %s", encoded)
	}
}
