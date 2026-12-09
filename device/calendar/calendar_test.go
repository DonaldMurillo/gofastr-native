package calendar

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContract(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	event := Event{Title: "Lunch", Start: now, End: now.Add(time.Hour)}
	add := Request{Operation: Add, Event: &event}
	read := Request{Operation: Read, From: now, To: now.Add(24 * time.Hour)}
	for _, request := range []Request{{Operation: Status}, add, read} {
		if err := request.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	returned := event
	returned.Identifier = "event-1"
	for _, pair := range []struct {
		request Request
		result  Result
	}{
		{Request{Operation: Status}, Result{Authorization: "writeOnly"}},
		{add, Result{Identifier: "event-1"}},
		{read, Result{}},
		{read, Result{Events: []Event{returned}}},
		{read, Result{Events: []Event{returned, returned}}},
	} {
		if err := pair.request.Accept(pair.result); err != nil {
			t.Fatal(err)
		}
	}
	invalid := []Request{{}, {Operation: Add}, {Operation: Status, Event: &event}, {Operation: Read, From: now, To: now}, {Operation: Read, From: now, To: now.Add(367 * 24 * time.Hour)}, {Operation: Read, From: now, To: now.Add(time.Hour), Limit: 101}, {Operation: Read, From: now, To: now.Add(time.Hour), Limit: -1}, {Operation: Add, Event: &event, Limit: 1}}
	for _, request := range invalid {
		if request.Validate() == nil {
			t.Fatalf("accepted %#v", request)
		}
	}
	for _, change := range []func(*Event){
		func(e *Event) { e.Title = "" }, func(e *Event) { e.Title = strings.Repeat("x", 201) },
		func(e *Event) { e.Title = "a\nb" }, func(e *Event) { e.Location = strings.Repeat("x", 201) },
		func(e *Event) { e.Notes = strings.Repeat("x", 2001) }, func(e *Event) { e.End = now.Add(-time.Hour) },
		func(e *Event) { e.Identifier = "unexpected" }, func(e *Event) { e.Start = time.Time{} },
	} {
		bad := event
		change(&bad)
		if (Request{Operation: Add, Event: &bad}).Validate() == nil {
			t.Fatalf("accepted %#v", bad)
		}
	}
	for _, pair := range []struct {
		request Request
		result  Result
	}{
		{Request{Operation: Status}, Result{}}, {Request{Operation: Status}, Result{Authorization: "full", Events: []Event{}}},
		{add, Result{}}, {add, Result{Identifier: "id", Authorization: "full"}},
		{read, Result{Authorization: "full"}}, {read, Result{Events: []Event{event}}},
		{Request{Operation: Read, From: now, To: now.Add(time.Hour), Limit: 1}, Result{Events: []Event{returned, returned}}},
		{Request{Operation: Read, From: now.Add(2 * time.Hour), To: now.Add(3 * time.Hour)}, Result{Events: []Event{returned}}},
	} {
		if pair.request.Accept(pair.result) == nil {
			t.Fatalf("accepted %#v", pair.result)
		}
	}
}

func TestEditContract(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	edit := Request{Operation: Edit, Event: &Event{Title: "Lunch", Start: now, End: now.Add(time.Hour)}}
	if err := edit.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []EditorOutcome{"", EditorClosed, EditorSaved, EditorDeleted} {
		if err := edit.Accept(Result{EditorOutcome: outcome}); err != nil {
			t.Fatal(err)
		}
	}
	for _, result := range []Result{{EditorOutcome: "guessed"}, {Identifier: "event-1"}, {Authorization: "full"}, {Events: []Event{}}} {
		if edit.Accept(result) == nil {
			t.Fatalf("accepted %#v", result)
		}
	}
	offset := time.FixedZone("UTC-5", -5*3600)
	day := time.Date(2026, 3, 8, 0, 0, 0, 0, offset)
	for _, event := range []Event{
		{Title: "Day", AllDay: true, Start: day, End: day.AddDate(0, 0, 1)},
		{Title: "Days", AllDay: true, Start: time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)},
	} {
		if err := (Request{Operation: Edit, Event: &event}).Validate(); err != nil {
			t.Fatal(event, err)
		}
	}
	for _, event := range []Event{
		{Title: "Noon", AllDay: true, Start: day.Add(12 * time.Hour), End: day.AddDate(0, 0, 1)},
		{Title: "Empty", AllDay: true, Start: day, End: day},
		{Title: "Late end", AllDay: true, Start: day, End: day.Add(25 * time.Hour)},
	} {
		if (Request{Operation: Edit, Event: &event}).Validate() == nil {
			t.Fatalf("accepted %#v", event)
		}
	}
	for _, request := range []Request{{Operation: Edit}, {Operation: Edit, Event: edit.Event, Limit: 1}, {Operation: Edit, Event: &Event{Identifier: "x", Title: "a", Start: now, End: now}}} {
		if request.Validate() == nil {
			t.Fatalf("accepted %#v", request)
		}
	}
}

func TestWritableCalendarOperations(t *testing.T) {
	start := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	event := &Event{Title: "Review", Start: start, End: start.Add(time.Hour)}
	destination := Destination{Identifier: "work", Title: "Work"}
	for _, test := range []struct {
		request Request
		result  Result
	}{
		{Request{Operation: Calendars}, Result{Calendars: []Destination{destination}}},
		{Request{Operation: Add, CalendarIdentifier: destination.Identifier, Event: event}, Result{Identifier: "new"}},
		{Request{Operation: Edit, CalendarIdentifier: destination.Identifier, Event: event}, Result{EditorOutcome: EditorSaved}},
		{Request{Operation: Update, Identifier: "old", CalendarIdentifier: destination.Identifier, Event: event}, Result{Identifier: "moved"}},
		{Request{Operation: Delete, Identifier: "old"}, Result{}},
	} {
		if err := test.request.Accept(test.result); err != nil {
			t.Errorf("%s: %v", test.request.Operation, err)
		}
	}

	for _, request := range []Request{
		{Operation: Status, Identifier: "old"},
		{Operation: Calendars, CalendarIdentifier: destination.Identifier},
		{Operation: Update, Event: event},
		{Operation: Update, Identifier: "old"},
		{Operation: Add, CalendarIdentifier: " ", Event: event},
		{Operation: Delete, Identifier: "old", Event: event},
		{Operation: Delete, Identifier: "old", CalendarIdentifier: destination.Identifier},
	} {
		if err := request.Validate(); err == nil {
			t.Errorf("accepted %+v", request)
		}
	}

	for _, result := range []Result{
		{Calendars: []Destination{destination, destination}},
		{Calendars: []Destination{{Identifier: "", Title: "Work"}}},
		{Calendars: []Destination{{Identifier: "work", Title: " "}}},
		{Events: []Event{}},
	} {
		if err := (Request{Operation: Calendars}).Accept(result); err == nil {
			t.Errorf("accepted %+v", result)
		}
	}
}

func TestCalendarUpdateRejectsInvalidEventFields(t *testing.T) {
	noon := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name  string
		event Event
	}{
		{"all-day event with a non-midnight start", Event{
			Title: "Day", Start: noon, End: noon.Add(12 * time.Hour), AllDay: true,
		}},
		{"result-only canModify on input", Event{
			Title: "Meeting", Start: noon, End: noon.Add(time.Hour), CanModify: true,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := Request{Operation: Update, Identifier: "event-1", Event: &test.event}
			if err := request.Validate(); err == nil {
				t.Fatal("accepted invalid update event")
			}
		})
	}
}

func TestCalendarRejectsUnexpectedAndInvalidResults(t *testing.T) {
	start := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	destinations := make([]Destination, MaxLimit+1)
	for i := range destinations {
		destinations[i] = Destination{Identifier: strconv.Itoa(i), Title: "Calendar"}
	}
	list := Request{Operation: Calendars}
	if err := list.Accept(Result{Calendars: destinations[:MaxLimit]}); err != nil {
		t.Fatalf("rejected the maximum allowed destinations: %v", err)
	}
	for _, test := range []struct {
		name    string
		request Request
		result  Result
	}{
		{"identifier on delete", Request{Operation: Delete, Identifier: "event-1"}, Result{Identifier: "event-1"}},
		{"editor outcome on update", Request{
			Operation: Update, Identifier: "event-1", Event: &Event{Title: "Meeting", Start: start, End: end},
		}, Result{Identifier: "event-1", EditorOutcome: EditorSaved}},
		{"destinations on read", Request{Operation: Read, From: start, To: end}, Result{Calendars: []Destination{}}},
		{"too many destinations", list, Result{Calendars: destinations}},
		{"destination title with a control character", list, Result{Calendars: []Destination{{Identifier: "work", Title: "Work\nCalendar"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.request.Validate(); err != nil {
				t.Fatalf("invalid test request: %v", err)
			}
			if err := test.request.Accept(test.result); err == nil {
				t.Fatal("accepted invalid calendar result")
			}
		})
	}
}
