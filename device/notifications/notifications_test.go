package notifications

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRepeatIsOptionalAndOnlyValidForSchedules(t *testing.T) {
	request := Request{Operation: Schedule, Identifier: "notes:1", Title: "Reminder", Route: "/notes/1", Date: "2028-02-29", Time: "09:00"}
	for _, repeat := range []Repeat{"", RepeatEvery24Hours, RepeatEvery7Days} {
		request.Repeat = repeat
		if err := request.Validate(); err != nil {
			t.Fatalf("repeat %q: %v", repeat, err)
		}
		data, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if repeat == "" && strings.Contains(string(data), `"repeat"`) {
			t.Fatalf("one-shot request includes repeat: %s", data)
		}
		if strings.Contains(string(data), `"actions"`) {
			t.Fatalf("plain request includes actions: %s", data)
		}
		var decoded Request
		if err := json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(decoded, request) {
			t.Fatalf("request round trip: %+v, %v", decoded, err)
		}
	}
	request.Repeat = Repeat("every-minute")
	if request.Validate() == nil {
		t.Fatal("accepted unsupported interval")
	}
	for _, operation := range []string{Cancel, Status} {
		if err := (Request{Operation: operation, Identifier: request.Identifier, Repeat: RepeatEvery24Hours}).Validate(); err == nil {
			t.Fatalf("%s accepted repeat", operation)
		}
	}
}

func TestActionsAreBoundedAndOnlyValidForSchedules(t *testing.T) {
	base := Request{Operation: Schedule, Identifier: "notes:1", Title: "Reminder", Route: "/notes/1", Date: "2028-02-29", Time: "09:00"}
	allActions := []Action{
		{ID: "open", Label: "Open", Route: "/notes/1"},
		{ID: "snooze_15", Label: "Snooze 15m", Route: "/notes/1?action=snooze"},
		{ID: "done.now:1", Label: "Mark done", Route: "/notes/1/complete"},
	}
	for count := 1; count <= MaxActions; count++ {
		request := base
		request.Actions = allActions[:count]
		if err := request.Validate(); err != nil {
			t.Fatalf("%d actions rejected: %v", count, err)
		}
		data, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Request
		if err := json.Unmarshal(data, &decoded); err != nil || !reflect.DeepEqual(decoded, request) {
			t.Fatalf("%d actions round trip: %+v, %v", count, decoded, err)
		}
	}

	for _, operation := range []string{Cancel, Status} {
		if err := (Request{Operation: operation, Identifier: base.Identifier, Actions: allActions[:1]}).Validate(); err == nil {
			t.Fatalf("%s accepted actions", operation)
		}
	}

	for _, tc := range []struct {
		name    string
		actions []Action
	}{
		{"too many actions", append(append([]Action{}, allActions...), Action{ID: "extra", Label: "Extra", Route: "/notes/1"})},
		{"empty id", []Action{{ID: "", Label: "Open", Route: "/notes/1"}}},
		{"invalid id token", []Action{{ID: "bad/id", Label: "Open", Route: "/notes/1"}}},
		{"id with space", []Action{{ID: "bad id", Label: "Open", Route: "/notes/1"}}},
		{"id over 64 bytes", []Action{{ID: strings.Repeat("a", 65), Label: "Open", Route: "/notes/1"}}},
		{"duplicate id", []Action{{ID: "open", Label: "Open", Route: "/notes/1"}, {ID: "open", Label: "Again", Route: "/notes/2"}}},
		{"empty label", []Action{{ID: "open", Label: "", Route: "/notes/1"}}},
		{"whitespace label", []Action{{ID: "open", Label: "   ", Route: "/notes/1"}}},
		{"control char label", []Action{{ID: "open", Label: "Open\nnow", Route: "/notes/1"}}},
		{"label over 48 bytes", []Action{{ID: "open", Label: strings.Repeat("x", 49), Route: "/notes/1"}}},
		{"invalid utf8 label", []Action{{ID: "open", Label: "\xff", Route: "/notes/1"}}},
		{"empty route", []Action{{ID: "open", Label: "Open", Route: ""}}},
		{"relative route", []Action{{ID: "open", Label: "Open", Route: "notes/1"}}},
		{"absolute route", []Action{{ID: "open", Label: "Open", Route: "https://example.com/notes/1"}}},
		{"scheme-relative route", []Action{{ID: "open", Label: "Open", Route: "//example.com/notes/1"}}},
		{"fragment route", []Action{{ID: "open", Label: "Open", Route: "/notes/1#top"}}},
		{"backslash route", []Action{{ID: "open", Label: "Open", Route: `/notes\1`}}},
		{"route over 4096 bytes", []Action{{ID: "open", Label: "Open", Route: "/" + strings.Repeat("a", 4096)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := base
			invalid.Actions = tc.actions
			if invalid.Validate() == nil {
				t.Fatalf("invalid actions accepted: %+v", tc.actions)
			}
		})
	}
}

func TestRequestShapeAndDeviceLocalCalendar(t *testing.T) {
	valid := Request{Operation: Schedule, Identifier: "notes:owned.note-1", Title: "Reminder", Body: "Body\nline", Route: "/notes/1", Date: "2028-02-29", Time: "23:59"}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{Cancel, Status} {
		if err := (Request{Operation: operation, Identifier: valid.Identifier}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, mutate := range []func(*Request){
		func(value *Request) { value.Operation = "permission" },
		func(value *Request) { value.Identifier = "../other" },
		func(value *Request) { value.Identifier = strings.Repeat("x", 129) },
		func(value *Request) { value.Date = "2027-02-29" },
		func(value *Request) { value.Date = "2028-2-29" },
		func(value *Request) { value.Time = "24:00" },
		func(value *Request) { value.Time = "9:00" },
		func(value *Request) { value.Route = "https://example.com" },
		func(value *Request) { value.Route = "//example.com" },
		func(value *Request) { value.Title = "bad\x00title" },
	} {
		invalid := valid
		mutate(&invalid)
		if invalid.Validate() == nil {
			t.Fatalf("invalid reminder accepted: %+v", invalid)
		}
	}
	valid.Date = "2000-01-01"
	if err := valid.Validate(); err != nil {
		t.Fatal("Go must not apply its own timezone/past-time policy", err)
	}
}

func TestNotificationReplyInputAndBadge(t *testing.T) {
	input := &ReplyInput{Placeholder: strings.Repeat("\u00e9", 24), MaxBytes: MaxReplyBytes}
	request := Request{Operation: Schedule, Identifier: "messages:42", Title: "Message", Date: "2030-03-01", Time: "15:30", Route: "/messages",
		Actions: []Action{{ID: "reply", Label: "Reply", Route: "/messages/42", Reply: input}}}
	for _, count := range []int{0, 1, MaxBadgeCount, -1, MaxBadgeCount + 1} {
		request.BadgeCount = &count
		if err := request.Validate(); (err == nil) != (count >= 0 && count <= MaxBadgeCount) {
			t.Fatalf("count %d: %v", count, err)
		}
		if count == 0 {
			data, err := json.Marshal(request)
			var decoded Request
			if err != nil || json.Unmarshal(data, &decoded) != nil || !reflect.DeepEqual(decoded, request) {
				t.Fatalf("lost explicit zero or input: %s", data)
			}
		}
	}
	request.BadgeCount = nil
	for _, operation := range []string{Status, Cancel} {
		if (Request{Operation: operation, Identifier: request.Identifier, BadgeCount: new(int)}).Validate() == nil {
			t.Fatalf("%s accepted badge", operation)
		}
	}
	for _, invalid := range []ReplyInput{
		{}, {Placeholder: "\u00a0"}, {Placeholder: "bad\n"}, {Placeholder: "\xff"},
		{Placeholder: strings.Repeat("\u00e9", 25)}, {Placeholder: "Reply", MaxBytes: -1}, {Placeholder: "Reply", MaxBytes: MaxReplyBytes + 1},
	} {
		request.Actions[0].Reply = &invalid
		if request.Validate() == nil {
			t.Fatal("accepted invalid input")
		}
	}
	request.Actions[0].Reply = &ReplyInput{Placeholder: "Reply"}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestNotificationReplyBoundsAndRedaction(t *testing.T) {
	valid := Reply{Identifier: "messages:1", ActionID: "reply", Route: "/messages/1", Text: strings.Repeat("\U0001f642", MaxReplyBytes/4)}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Reply){
		func(r *Reply) { r.Identifier = "bad/id" },
		func(r *Reply) { r.ActionID = " " },
		func(r *Reply) { r.Route = "//outside" },
		func(r *Reply) { r.Route = "/%2Foutside" },
		func(r *Reply) { r.Route = "/%2e%2e/messages" },
		func(r *Reply) { r.Route = "/messages?key=%00" },
		func(r *Reply) { r.Route = "/a\n" },
		func(r *Reply) { r.Route = "/\xff" },
		func(r *Reply) { r.Text = "" },
		func(r *Reply) { r.Text = "  " },
		func(r *Reply) { r.Text = "private\x00" },
		func(r *Reply) { r.Text = "private\xff" },
		func(r *Reply) { r.Text += "x" },
	} {
		reply := valid
		mutate(&reply)
		if err := reply.Validate(); err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "\U0001f642") {
			t.Fatal("accepted or disclosed invalid reply")
		}
	}
}
