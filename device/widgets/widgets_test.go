package widgets

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSnapshotBoundsAndRoutes(t *testing.T) {
	valid := Snapshot{Title: "Recent notes", Text: "Updated by the app", Route: "/notes?filter=recent", Items: []Item{{ID: "note:1", Title: "Shopping", Subtitle: "Milk\nBread"}}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Snapshot){
		"empty title":         func(s *Snapshot) { s.Title = "" },
		"large unicode title": func(s *Snapshot) { s.Title = strings.Repeat("é", 101) },
		"invalid UTF-8":       func(s *Snapshot) { s.Text = string([]byte{0xff}) },
		"control":             func(s *Snapshot) { s.Title = "Notes\n" },
		"too many":            func(s *Snapshot) { s.Items = make([]Item, MaxItems+1) },
		"duplicate id":        func(s *Snapshot) { s.Items = append(s.Items, s.Items[0]) },
		"invalid id":          func(s *Snapshot) { s.Items[0].ID = "note/1" },
		"absolute route":      func(s *Snapshot) { s.Route = "https://example.com/notes" },
		"authority":           func(s *Snapshot) { s.Route = "//example.com/notes" },
		"fragment":            func(s *Snapshot) { s.Route = "/notes#fragment" },
		"traversal":           func(s *Snapshot) { s.Route = "/notes/%2e%2e/private" },
		"encoded authority":   func(s *Snapshot) { s.Route = "/%2fexample.com" },
		"encoded control":     func(s *Snapshot) { s.Route = "/notes%0aother" },
		"encoded backslash":   func(s *Snapshot) { s.Route = "/notes%5cother" },
		"query control":       func(s *Snapshot) { s.Route = "/notes?q=%0a" },
		"encoded slash":       func(s *Snapshot) { s.Route = "/notes%2fother" },
		"encoded question":    func(s *Snapshot) { s.Route = "/notes%3fother" },
		"white space":         func(s *Snapshot) { s.Route = "/notes?name=two words" },
		"large route":         func(s *Snapshot) { s.Route = "/" + strings.Repeat("x", 2048) },
		"escaped JSON size": func(s *Snapshot) {
			s.Text = strings.Repeat("<", 2048)
			s.Items = []Item{{ID: "one", Title: strings.Repeat("<", 200), Subtitle: strings.Repeat("<", 512)}, {ID: "two", Title: strings.Repeat("<", 200), Subtitle: strings.Repeat("<", 512)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := valid
			snapshot.Items = append([]Item(nil), valid.Items...)
			mutate(&snapshot)
			if err := snapshot.Validate(); err == nil {
				t.Fatal("accepted invalid snapshot")
			}
		})
	}
}

func TestRequestsAndObservedStates(t *testing.T) {
	snapshot := &Snapshot{Title: "Notes", Route: "/notes"}
	for _, operation := range []string{Clear, Status} {
		if err := (Request{Operation: operation}).Validate(); err != nil {
			t.Fatal(err)
		}
		if err := (Request{Operation: operation, Snapshot: snapshot}).Validate(); err == nil {
			t.Fatal("accepted content on read/clear")
		}
	}
	if err := (Request{Operation: Publish}).Validate(); err == nil {
		t.Fatal("accepted missing snapshot")
	}
	if err := (Request{Operation: "refresh"}).Validate(); err == nil {
		t.Fatal("accepted unknown operation")
	}
	request := Request{Operation: Publish, Snapshot: snapshot}
	if err := request.Accept(State{Published: true}); err != nil {
		t.Fatal(err)
	}
	if err := request.Accept(State{}); err == nil {
		t.Fatal("publish reported no snapshot")
	}
	if err := (Request{Operation: Clear}).Accept(State{Published: true}); err == nil {
		t.Fatal("clear reported stored snapshot")
	}
	for _, published := range []bool{false, true} {
		if err := (Request{Operation: Status}).Accept(State{Published: published}); err != nil {
			t.Fatal(err)
		}
	}
	encoded, err := json.Marshal(State{})
	if err != nil || string(encoded) != `{"published":false}` {
		t.Fatalf("false state omitted: %s %v", encoded, err)
	}
	plainJSON, err := json.Marshal(Snapshot{Title: "Notes", Route: "/notes"})
	if err != nil || strings.Contains(string(plainJSON), `"actions"`) {
		t.Fatalf("plain snapshot emitted actions field: %s %v", plainJSON, err)
	}
}

func TestSnapshotActionsValidation(t *testing.T) {
	valid := Snapshot{
		Title: "Recent notes",
		Text:  "Updated by the app",
		Route: "/notes",
		Actions: []Action{
			{ID: "new-note", Label: "New note", Route: "/notes/new"},
			{ID: "open:inbox", Label: "Inbox", Route: "/inbox?filter=unread"},
			{ID: "search_1", Label: "Search", Route: "/notes?view=search"},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid 3-action snapshot rejected: %v", err)
	}
	for count := 0; count <= MaxActions; count++ {
		s := valid
		s.Actions = append([]Action(nil), valid.Actions[:count]...)
		if err := s.Validate(); err != nil {
			t.Fatalf("%d actions rejected: %v", count, err)
		}
	}
	// Action IDs and Item IDs occupy separate namespaces.
	sameIDAsItem := valid
	sameIDAsItem.Items = []Item{{ID: "new-note", Title: "Shopping"}}
	if err := sameIDAsItem.Validate(); err != nil {
		t.Fatalf("item and action sharing ID rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Snapshot){
		"too many actions": func(s *Snapshot) {
			s.Actions = append(s.Actions, Action{ID: "fourth", Label: "Fourth", Route: "/fourth"})
		},
		"empty action id":     func(s *Snapshot) { s.Actions[0].ID = "" },
		"large action id":     func(s *Snapshot) { s.Actions[0].ID = strings.Repeat("a", 65) },
		"invalid action id":   func(s *Snapshot) { s.Actions[0].ID = "bad/id" },
		"duplicate action id": func(s *Snapshot) { s.Actions[1].ID = s.Actions[0].ID },
		"empty label":         func(s *Snapshot) { s.Actions[0].Label = "" },
		"blank label":         func(s *Snapshot) { s.Actions[0].Label = "   " },
		"large unicode label": func(s *Snapshot) { s.Actions[0].Label = strings.Repeat("é", 33) },
		"control in label":    func(s *Snapshot) { s.Actions[0].Label = "New\nNote" },
		"invalid UTF-8 label": func(s *Snapshot) { s.Actions[0].Label = string([]byte{0xff}) },
		"empty route":         func(s *Snapshot) { s.Actions[0].Route = "" },
		"https route":         func(s *Snapshot) { s.Actions[0].Route = "https://example.com/notes" },
		"javascript route":    func(s *Snapshot) { s.Actions[0].Route = "javascript:alert(1)" },
		"scheme route":        func(s *Snapshot) { s.Actions[0].Route = "notes-demo:/notes" },
		"authority route":     func(s *Snapshot) { s.Actions[0].Route = "//example.com/notes" },
		"fragment route":      func(s *Snapshot) { s.Actions[0].Route = "/notes#section" },
		"dotdot route":        func(s *Snapshot) { s.Actions[0].Route = "/notes/../private" },
		"encoded traversal":   func(s *Snapshot) { s.Actions[0].Route = "/notes/%2e%2e/private" },
		"encoded slash":       func(s *Snapshot) { s.Actions[0].Route = "/notes%2fprivate" },
		"backslash route":     func(s *Snapshot) { s.Actions[0].Route = `/notes\private` },
		"whitespace route":    func(s *Snapshot) { s.Actions[0].Route = "/notes?q=two words" },
		"large route":         func(s *Snapshot) { s.Actions[0].Route = "/" + strings.Repeat("x", 2048) },
		"actions push JSON over 16 KiB": func(s *Snapshot) {
			s.Text = strings.Repeat("<", 2048)
			s.Items = []Item{{ID: "one", Title: strings.Repeat("<", 200), Subtitle: strings.Repeat("<", 512)}}
			s.Actions = []Action{
				{ID: "a1", Label: strings.Repeat("<", 64), Route: "/" + strings.Repeat("a", 2047)},
				{ID: "a2", Label: strings.Repeat("<", 64), Route: "/" + strings.Repeat("b", 2047)},
				{ID: "a3", Label: strings.Repeat("<", 64), Route: "/" + strings.Repeat("c", 2047)},
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			snapshot := valid
			snapshot.Actions = append([]Action(nil), valid.Actions...)
			mutate(&snapshot)
			if err := snapshot.Validate(); err == nil {
				t.Fatal("accepted invalid snapshot action")
			}
		})
	}
}

func TestWidgetKindAccessoryAndActionStyle(t *testing.T) {
	p := 0.75
	req := Request{
		Operation: Publish,
		Kind:      "tasks",
		Snapshot: &Snapshot{
			Title: "Tasks",
			Route: "/tasks",
			Actions: []Action{
				{ID: "add", Label: "New", Route: "/tasks/new", Icon: "add", Style: "primary"},
				{ID: "clear", Label: "Clear", Route: "/tasks/clear", Icon: "check", Style: "destructive"},
			},
			Accessory: &Accessory{Inline: "3 due", Label: "Tasks", Value: "3", Progress: &p, Icon: "check"},
		},
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("valid extended widget rejected: %v", err)
	}
	if err := req.Accept(State{Published: true, Kind: "tasks"}); err != nil {
		t.Fatalf("valid kind state rejected: %v", err)
	}
	if err := req.Accept(State{Published: true}); err == nil {
		t.Fatal("accepted missing kind state for named widget slot")
	}
	if err := req.Accept(State{Published: true, Kind: "other"}); err == nil {
		t.Fatal("accepted mismatched kind state")
	}
	if err := (Request{Operation: Publish, Snapshot: req.Snapshot}).Accept(State{Published: true, Kind: "tasks"}); err == nil {
		t.Fatal("accepted named kind state for default widget slot")
	}
	tooHigh := 1.2
	neg := -0.1
	for name, bad := range map[string]Request{
		"bad kind":        {Operation: Status, Kind: "bad/kind"},
		"bad action icon": {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Actions: []Action{{ID: "a", Label: "A", Route: "/", Icon: "nope"}}}},
		"bad style":       {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Actions: []Action{{ID: "a", Label: "A", Route: "/", Style: "ghost"}}}},
		"empty accessory": {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Accessory: &Accessory{}}},
		"bad acc icon":    {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Accessory: &Accessory{Icon: "nope"}}},
		"high progress":   {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Accessory: &Accessory{Progress: &tooHigh}}},
		"neg progress":    {Operation: Publish, Snapshot: &Snapshot{Title: "T", Route: "/", Accessory: &Accessory{Progress: &neg}}},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("%s: accepted invalid request", name)
		}
	}
}
