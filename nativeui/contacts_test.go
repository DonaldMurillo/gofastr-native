package nativeui

import (
	"context"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/links"
)

func TestContactsRuntimeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		multiple bool
		status   EffectStatus
		count    int
		valid    bool
	}{
		{"completed", false, EffectCompleted, 1, true}, {"cancelled", false, EffectCancelled, 0, true},
		{"multiple", true, EffectCompleted, 2, true}, {"single", false, EffectCompleted, 2, false},
		{"missing", false, EffectCompleted, 0, false}, {"cancelled-payload", false, EffectCancelled, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := &ServiceRequest{ID: "device", Contacts: &contacts.Request{Multiple: tc.multiple}}
			calls := 0
			runtime, command := serviceFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) { calls++; return Result{}, nil }, nil)
			shown := admitService(t, runtime, command)
			result := &ServiceResult{Status: tc.status}
			if tc.count > 0 {
				result.Contacts = &contacts.Selection{}
				for i := 0; i < tc.count; i++ {
					result.Contacts.Contacts = append(result.Contacts.Contacts, contacts.Contact{ID: "opaque", GivenName: "Ada"})
				}
			}
			command.Kind = "service-result"
			command.RequestID = "observed"
			command.ServiceID = shown.ServiceID
			command.ServiceResult = result
			reply := serviceCommand(t, context.Background(), runtime, command)
			if (reply.Error == nil) != tc.valid {
				t.Fatalf("unexpected result: %+v", reply.Error)
			}
			if tc.valid && calls != 1 {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
	other := ServiceRequest{ID: "other", Clipboard: nil}
	if other.accept(ServiceResult{Status: EffectCompleted, Contacts: &contacts.Selection{}}) == nil {
		t.Fatal("unrequested payload accepted")
	}
}

func TestContactDraftAppendRequiresCompletedPickAndWritableField(t *testing.T) {
	picked := &ServiceResult{Status: EffectCompleted, Contacts: &contacts.Selection{Contacts: []contacts.Contact{{ID: "1", GivenName: "Ada"}}}}
	for _, test := range []struct {
		name    string
		outcome *ServiceResult
		result  Result
	}{
		{"cancelled", &ServiceResult{Status: EffectCancelled}, Result{DraftAppend: &DraftAppend{Field: "body", Text: "Ada"}}},
		{"missing field", picked, Result{DraftAppend: &DraftAppend{Field: "other", Text: "Ada"}}},
		{"invalid text", picked, Result{DraftAppend: &DraftAppend{Field: "body", Text: "Ada\x00"}}},
		{"clear draft", picked, Result{DraftAppend: &DraftAppend{Field: "body", Text: "Ada"}, ClearDraft: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime, command := serviceFixture(t, &ServiceRequest{ID: "device", Contacts: &contacts.Request{}},
				func(context.Context, Request, ServiceResult) (Result, error) { return test.result, nil }, nil)
			shown := admitService(t, runtime, command)
			command.Kind, command.RequestID = "service-result", "picked"
			command.ServiceID, command.ServiceResult = shown.ServiceID, test.outcome
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil {
				t.Fatal("invalid draft append admitted")
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error == nil || reply.Editor.Values["body"] != "draft" || !reply.Editor.Dirty {
				t.Fatalf("invalid append changed the draft: %+v", reply)
			}
		})
	}
}

func TestContactsMultiFieldAndExplicitActionAdmission(t *testing.T) {
	t.Run("multi-field and multi-contact round-trip", func(t *testing.T) {
		definition := &ServiceRequest{
			ID: "device",
			Contacts: &contacts.Request{
				Multiple: true,
				Fields:   []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization},
			},
		}
		var received *contacts.Selection
		runtime, command := serviceFixtureForRenderer(t, definition, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
			received = outcome.Contacts
			return Result{Announcement: "selected"}, nil
		}, nil, "android")
		shown := admitService(t, runtime, command)
		command.Kind = "service-result"
		command.RequestID = "multi"
		command.ServiceID = shown.ServiceID
		command.ServiceResult = &ServiceResult{
			Status: EffectCompleted,
			Contacts: &contacts.Selection{
				Contacts: []contacts.Contact{
					{
						ID:           "contact-1",
						GivenName:    "Ada",
						FamilyName:   "Lovelace",
						Organization: "Analytical Engines",
						Phones:       []contacts.Labeled{{Label: "Mobile", Value: "+1-555-0100"}},
						Emails:       []contacts.Labeled{{Label: "Work", Value: "ada@example.invalid"}},
						Postal:       []string{"10 Downing\nLondon"},
					},
					{
						ID:         "contact-2",
						GivenName:  "Grace",
						FamilyName: "Hopper",
						Phones:     []contacts.Labeled{{Label: "Work", Value: "+1-555-0101"}},
					},
				},
			},
		}
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatalf("multi-field contacts failed: %+v", reply.Error)
		}
		if received == nil || len(received.Contacts) != 2 || received.Contacts[0].Organization != "Analytical Engines" {
			t.Fatalf("unexpected received contacts: %+v", received)
		}
	})

	t.Run("refused from service continuation", func(t *testing.T) {
		first := &ServiceRequest{ID: "device", OpenURL: &links.Open{URL: "https://example.org/"}}
		next := &ServiceRequest{ID: "device", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}}
		runtime, command := serviceFixtureForRenderer(t, first, func(context.Context, Request, ServiceResult) (Result, error) {
			return Result{Service: next}, nil
		}, nil, "android")
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", shown.ServiceID
		command.ServiceResult = &ServiceResult{Status: EffectCompleted}
		if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
			t.Fatal(reply.Error)
		}
		command.Kind = "complete"
		reply := serviceCommand(t, context.Background(), runtime, command)
		if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" || reply.Response.Service != nil {
			t.Fatalf("continuation issued contacts service: %+v", reply)
		}
	})

	t.Run("refused from file drop", func(t *testing.T) {
		app, err := New("/drop", Route{
			Path: "/drop",
			Screen: func(context.Context, Request) (Screen, error) {
				return Screen{
					Title:          "Drop",
					Text:           "Drop a file",
					FileDropAction: "import",
					Actions:        []Action{{ID: "import", Label: "Import"}},
				}, nil
			},
			Actions: map[string]Handle{
				"import": func(context.Context, Request) (Result, error) {
					return Result{Service: &ServiceRequest{ID: "contacts", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}}}, nil
				},
			},
			Services: map[string]ServiceRespond{
				"contacts": func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("file drop invoked contacts continuation")
					return Result{}, nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		runtime, err := NewRuntime(app, RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hello := serviceHello("android")
		hello.Capabilities[CapabilityFiles] = SupportAvailable
		hello.Operations = map[Capability][]string{CapabilityFiles: {FileStreamOperation, FileDropOperation}}
		connection := connectServiceFixture(t, runtime, hello)
		opened := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: connection, Route: "/drop"})
		if opened.Error != nil {
			t.Fatal(opened.Error)
		}
		drop := serviceCommand(t, context.Background(), runtime, Command{
			Kind:       "action",
			Action:     "import",
			FileDrop:   true,
			Connection: connection,
			Instance:   opened.Instance,
			Revision:   opened.Revision,
			RequestID:  "drop-1",
		})
		if drop.Error == nil || drop.Error.Code != "validation" || drop.ServiceID != "" || (drop.Response != nil && drop.Response.Service != nil) {
			t.Fatalf("file drop issued contacts service: %+v", drop)
		}
		settled := serviceCommand(t, context.Background(), runtime, Command{
			Kind:       "complete",
			Connection: connection,
			Instance:   opened.Instance,
			Revision:   opened.Revision,
			RequestID:  "drop-1",
		})
		if settled.Error == nil || settled.ServiceID != "" || (settled.Response != nil && settled.Response.Service != nil) {
			t.Fatalf("file drop completion issued contacts service: %+v", settled)
		}
	})
}
