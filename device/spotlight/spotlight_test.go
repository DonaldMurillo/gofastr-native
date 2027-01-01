package spotlight

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSpotlightValidationAndAccept(t *testing.T) {
	req := Request{
		Operation: Publish,
		Domain:    "tasks",
		Items: []Item{
			{ID: "task-1", Title: "Buy milk", Subtitle: "Groceries", Keywords: []string{"shopping", "dairy"}, Route: "/tasks/1"},
			{ID: "task-2", Title: "Ship v1", Route: "/tasks/2"},
		},
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if err := req.Accept(State{Published: true, Domain: "tasks", Count: 2}); err != nil {
		t.Fatalf("valid accept rejected: %v", err)
	}
	for _, bad := range []State{
		{Published: true, Domain: "other", Count: 2},
		{Published: true, Domain: "tasks", Count: 1},
		{Published: false, Domain: "tasks", Count: 2},
		{Published: false, Domain: "tasks", Count: 0},
	} {
		if err := req.Accept(bad); err == nil {
			t.Fatalf("accepted invalid state %+v", bad)
		}
	}
	for _, op := range []string{Clear, Status} {
		if err := (Request{Operation: op, Domain: "tasks"}).Validate(); err != nil {
			t.Fatalf("%s rejected: %v", op, err)
		}
		if err := (Request{Operation: op, Items: req.Items}).Validate(); err == nil {
			t.Fatalf("%s accepted items", op)
		}
	}
	if err := (Request{Operation: Clear, Domain: "tasks"}).Accept(State{Domain: "tasks"}); err != nil {
		t.Fatalf("clear accept failed: %v", err)
	}
	encoded, err := json.Marshal(State{})
	if err != nil || string(encoded) != `{"published":false,"count":0}` {
		t.Fatalf("zero state JSON = %s, err=%v", encoded, err)
	}
	for name, mutate := range map[string]func(*Request){
		"bad domain":    func(r *Request) { r.Domain = "bad/domain" },
		"unknown op":    func(r *Request) { r.Operation = "reindex" },
		"empty items":   func(r *Request) { r.Items = nil },
		"too many":      func(r *Request) { r.Items = make([]Item, MaxItems+1) },
		"dup id":        func(r *Request) { r.Items[1].ID = r.Items[0].ID },
		"blank title":   func(r *Request) { r.Items[0].Title = " " },
		"long subtitle": func(r *Request) { r.Items[0].Subtitle = strings.Repeat("x", 257) },
		"too many kw":   func(r *Request) { r.Items[0].Keywords = make([]string, MaxKeywords+1) },
		"blank kw":      func(r *Request) { r.Items[0].Keywords = []string{"  "} },
		"bad route":     func(r *Request) { r.Items[0].Route = "https://example.com" },
	} {
		t.Run(name, func(t *testing.T) {
			cp := Request{Operation: req.Operation, Domain: req.Domain, Items: append([]Item(nil), req.Items...)}
			mutate(&cp)
			if err := cp.Validate(); err == nil {
				t.Fatal("accepted invalid spotlight request")
			}
		})
	}
}
