package quickactions

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestQuickActionsValidationAndAccept(t *testing.T) {
	req := Request{
		Operation: Publish,
		Items: []Item{
			{ID: "new-note", Title: "New Note", Subtitle: "Start a draft", Icon: "compose", Route: "/notes/new"},
			{ID: "search", Title: "Search", Icon: "search", Route: "/notes?view=search"},
		},
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if err := req.Accept(State{Published: true, Count: 2}); err != nil {
		t.Fatalf("valid accept rejected: %v", err)
	}
	for _, bad := range []State{{Published: false, Count: 0}, {Published: true, Count: 1}, {Published: false, Count: 2}, {Published: true, Count: MaxItems + 1}} {
		if err := req.Accept(bad); err == nil {
			t.Fatalf("accepted invalid publish state %+v", bad)
		}
	}
	for _, op := range []string{Clear, Status} {
		r := Request{Operation: op}
		if err := r.Validate(); err != nil {
			t.Fatalf("%s rejected: %v", op, err)
		}
		if err := (Request{Operation: op, Items: req.Items}).Validate(); err == nil {
			t.Fatalf("%s accepted items", op)
		}
	}
	if err := (Request{Operation: Clear}).Accept(State{}); err != nil {
		t.Fatalf("clear accept failed: %v", err)
	}
	if err := (Request{Operation: Clear}).Accept(State{Published: true, Count: 1}); err == nil {
		t.Fatal("clear accepted non-empty state")
	}
	if err := (Request{Operation: Status}).Accept(State{Published: true, Count: 1}); err != nil {
		t.Fatalf("status accept failed: %v", err)
	}
	encoded, err := json.Marshal(State{})
	if err != nil || string(encoded) != `{"published":false,"count":0}` {
		t.Fatalf("zero state JSON = %s, err=%v", encoded, err)
	}
	for name, mutate := range map[string]func(*Request){
		"unknown op":    func(r *Request) { r.Operation = "reload" },
		"empty items":   func(r *Request) { r.Items = nil },
		"too many":      func(r *Request) { r.Items = make([]Item, MaxItems+1) },
		"duplicate id":  func(r *Request) { r.Items[1].ID = r.Items[0].ID },
		"invalid id":    func(r *Request) { r.Items[0].ID = "bad/id" },
		"blank title":   func(r *Request) { r.Items[0].Title = "   " },
		"long title":    func(r *Request) { r.Items[0].Title = strings.Repeat("a", 65) },
		"long subtitle": func(r *Request) { r.Items[0].Subtitle = strings.Repeat("a", 129) },
		"control title": func(r *Request) { r.Items[0].Title = "New\nNote" },
		"bad icon":      func(r *Request) { r.Items[0].Icon = "rocket" },
		"https route":   func(r *Request) { r.Items[0].Route = "https://example.com" },
		"dotdot route":  func(r *Request) { r.Items[0].Route = "/notes/../secret" },
	} {
		t.Run(name, func(t *testing.T) {
			copyReq := Request{Operation: req.Operation, Items: append([]Item(nil), req.Items...)}
			mutate(&copyReq)
			if err := copyReq.Validate(); err == nil {
				t.Fatal("accepted invalid quickactions request")
			}
		})
	}
}
