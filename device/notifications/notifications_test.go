package notifications

import (
	"encoding/json"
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
		var decoded Request
		if err := json.Unmarshal(data, &decoded); err != nil || decoded != request {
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
