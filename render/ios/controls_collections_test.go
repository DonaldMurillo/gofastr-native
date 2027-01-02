package ios

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func uikitHello(t *testing.T, rt *nativeui.Runtime, caps ...nativeui.Capability) nativeui.Reply {
	t.Helper()
	capMap := make(map[nativeui.Capability]nativeui.Support, len(caps))
	for _, c := range caps {
		capMap[c] = nativeui.SupportAvailable
	}
	reply := rt.Handle(t.Context(), nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "hello",
		Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: capMap},
	})
	if reply.Error != nil || reply.Connection == "" {
		t.Fatalf("uikit hello failed: %+v", reply)
	}
	return reply
}

//gofastr:ci-uikit
func TestFormAndProgressControlsSwiftContracts(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	ctx := context.Background()
	app := mustVal(gallery.New())(t)
	drafts := mustVal(behavior.NewFileDraftStore(t.TempDir()))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: drafts}))(t)
	send := func(cmd nativeui.Command) nativeui.Reply {
		cmd.Version = nativeui.ProtocolVersion
		return rt.Handle(ctx, cmd)
	}
	advertised := nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityNumberField: nativeui.SupportAvailable,
			nativeui.CapabilitySecureTextField: nativeui.SupportAvailable, nativeui.CapabilitySlider: nativeui.SupportAvailable,
			nativeui.CapabilityProgress: nativeui.SupportAvailable, nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
		},
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &advertised})
	if hello.Error != nil || hello.Connection == "" {
		t.Fatalf("uikit hello failed: %+v", hello)
	}
	openRoute := func(route string) nativeui.Reply {
		t.Helper()
		reply := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: route})
		if reply.Error != nil || reply.Screen == nil {
			t.Fatalf("open %s failed: %+v", route, reply)
		}
		return reply
	}
	numberReply, secureReply, sliderReply, progressInitial := openRoute("/gallery/number"), openRoute("/gallery/secure-text"), openRoute("/gallery/slider"), openRoute("/gallery/progress")
	advance := send(nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: progressInitial.Instance, Revision: progressInitial.Revision, RequestID: "advance-1", Action: "advance"})
	if advance.Error != nil {
		t.Fatalf("advance progress failed: %+v", advance)
	}
	if completed := send(nativeui.Command{Kind: "complete", Connection: hello.Connection, Instance: progressInitial.Instance, Revision: progressInitial.Revision, RequestID: "advance-1"}); completed.Error != nil {
		t.Fatalf("complete advance failed: %+v", completed)
	}
	progressAdvanced := openRoute("/gallery/progress")
	progressRender := mustVal(app.RenderJSON(ctx, "/gallery/progress", "{}"))(t)
	if requirements := progressAdvanced.Screen.Requires; len(requirements) != 1 || requirements[0].Capability != nativeui.CapabilityProgress {
		t.Fatalf("progress route requirements = %+v, want only progress/v1", requirements)
	}
	retry := advertised
	retry.Capabilities = maps.Clone(advertised.Capabilities)
	delete(retry.Capabilities, nativeui.CapabilityProgress)
	downgradedHello := send(nativeui.Command{Kind: "hello", Hello: &retry})
	if downgradedHello.Error != nil || downgradedHello.Connection == "" {
		t.Fatalf("uikit hello retry failed: %+v", downgradedHello)
	}
	if refused := send(nativeui.Command{Kind: "open", Connection: downgradedHello.Connection, Route: "/gallery/progress"}); refused.Error == nil || refused.Error.Code != "unsupported" || refused.Instance != "" {
		t.Fatalf("Go admitted progress after hello downgrade: %+v", refused)
	}

	var submittedTokens []string
	customRT := newTestRuntime(t, "/secure", nativeui.Route{
		Path: "/secure",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Credentials", Actions: []nativeui.Action{{ID: "submit", Label: "Submit", Primary: true, Commit: true}},
				Form: &nativeui.Form{Fields: []nativeui.Field{
					{Key: "token", Label: "Token", Kind: nativeui.FieldSecureText, Required: true},
					{Key: "readonly", Label: "Read-only token", Kind: nativeui.FieldSecureText, ReadOnly: true},
					{Key: "disabled", Label: "Disabled token", Kind: nativeui.FieldSecureText, Disabled: true},
					{Key: "note", Label: "Note", Kind: "text", Value: "Initial", Required: true},
				}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"submit": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				submittedTokens = append(submittedTokens, request.Values["token"])
				return nativeui.Result{}, errors.New("commit acknowledgement lost")
			},
		},
	})
	customHello := uikitHello(t, customRT, nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityDrafts, nativeui.CapabilitySecureTextField, nativeui.CapabilityAnnouncement)
	customSecure := customRT.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: customHello.Connection, Route: "/secure"})
	if customSecure.Error != nil || customSecure.Screen == nil {
		t.Fatalf("custom secure open failed: %+v", customSecure)
	}
	secureAction := nativeui.Command{
		Version: nativeui.ProtocolVersion, Kind: "action", Connection: customHello.Connection,
		Instance: customSecure.Instance, Revision: customSecure.Revision,
		RequestID: "validate", Action: "submit", Values: map[string]string{"token": "e\u0301", "note": ""},
	}
	validation := customRT.Handle(ctx, secureAction)
	if validation.Error == nil || validation.Error.Code != "validation" || validation.Response != nil || len(submittedTokens) != 0 {
		t.Fatalf("pre-admission validation = %+v, handler calls = %d", validation, len(submittedTokens))
	}
	rejectedComplete := customRT.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", Connection: customHello.Connection, Instance: customSecure.Instance, Revision: customSecure.Revision, RequestID: secureAction.RequestID})
	if rejectedComplete.Error == nil || rejectedComplete.Error.Code != "pending" || rejectedComplete.Response != nil {
		t.Fatalf("completion of unadmitted action = %+v", rejectedComplete)
	}
	secureAction.RequestID, secureAction.Values["note"] = "uncertain", "Initial"
	unknownAction := customRT.Handle(ctx, secureAction)
	if unknownAction.Error == nil || unknownAction.Error.Code != "unknown" || unknownAction.Response == nil || len(submittedTokens) != 1 || submittedTokens[0] != "e\u0301" {
		t.Fatalf("admitted unknown action = %+v, handler calls = %d", unknownAction, len(submittedTokens))
	}
	unknownComplete := customRT.Handle(ctx, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", Connection: customHello.Connection, Instance: customSecure.Instance, Revision: customSecure.Revision, RequestID: secureAction.RequestID})
	if unknownComplete.Error == nil || unknownComplete.Error.Code != "unknown" || unknownComplete.Response == nil || unknownComplete.Editor == nil || !unknownComplete.Editor.Unknown || len(submittedTokens) != 1 {
		t.Fatalf("admitted unknown completion = %+v, handler calls = %d", unknownComplete, len(submittedTokens))
	}

	fixturePath := writeJSON(t, t.TempDir(), "form-controls-fixtures.json", map[string]any{
		"number": numberReply, "secure": secureReply, "customSecure": customSecure, "slider": sliderReply,
		"progressInitial": progressInitial, "progressAdvanced": progressAdvanced, "progressRender": progressRender,
		"hello": hello, "downgradedHello": downgradedHello, "helloWithoutDrafts": customHello,
		"validation": validation, "rejectedComplete": rejectedComplete,
		"unknownAction": unknownAction, "unknownComplete": unknownComplete, "successfulAction": advance,
	})
	runFoundationChecks(t, "form-controls-checks", "", formControlsChecks,
		"form and progress control Foundation checks do not compile",
		"form, secure-text, slider, progress, or hello-downgrade contract regression", nil, fixturePath)
}

//gofastr:no-ci
func TestFormAndProgressUIKitControlsCompileAndTypecheck(t *testing.T) {
	directory := t.TempDir()
	arguments := append(uikitSimulatorArguments(t, directory,
		"-O", "-parse-as-library", "-emit-library", "-module-name", "GofastrFormControlsChecks",
		"-emit-module", "-emit-module-path", filepath.Join(directory, "GofastrFormControlsChecks.swiftmodule")),
		swiftDirectorySources(t, directory, Sources)...)
	harness := filepath.Join(directory, "FormControlsUIKitHarness.swift")
	writeFile(t, harness, []byte(formControlsUIKitHarness))
	arguments = append(arguments, harness, "-o", filepath.Join(directory, "libGofastrFormControlsChecks.dylib"))
	requireXcrun(t, "UIKit form and progress controls do not compile/link for iOS simulator", arguments...)
}

func TestFormAndProgressUIKitSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"number-field/v1": "available"`, `"secure-text-field/v1": "available"`, `"slider/v1": "available"`, `"progress/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`retry(transportError: error.localizedDescription)`, `retry(protocolError: reply.error?.message)`,
			`reply.acceptedCapabilities(negotiation)`, `routeCapabilities = capabilities`,
			`guard capabilities != nil || duringStartup`, `MobileResponse.routeScreen(from: encoded, capabilities: capabilities)`,
			`guard let target = host.routeScreen(route, duringStartup: starting)`,
			`if let route = pending?.routeIfSupported(by: host.routeCapabilities)`, `_ = openLocalRoute(route)`,
			`var progress: MobileProgress?`, `retainedScreens.forEach { $0.remaskSecureFields() }`,
			`clearSecureFields()`, `remaskSecureFields()`, `clearAcceptedSecureFields(secureSnapshot)`,
			`for field in fields where !field.isSecureText`, `let canonical = number.wireValue(locale: locale)`,
			`secureStore.stripSecure(from:`, `let secureSnapshot = secureStore.snapshotForAction()`,
			`let submissionValues = secureStore.actionValues(merging: submitted, snapshot: secureSnapshot)`,
			`send("action", extra: ["requestId": request, "action": action, "values": submissionValues], numbers: numbers)`,
			`if reply.acceptsSecureSubmission`,
			`secureSnapshot: secureSnapshot, numbers: settlementNumbers, fileGeneration: fileGeneration)`,
			`if let secureSnapshot, reply.acceptsSecureSubmission`,
			`MobileNumberTextField(field`, `MobileSecureTextControl(field)`, `MobileSliderControl(field)`, `MobileProgressView()`,
			`slider.configure(field, enabled: field.disabled != true && !modalOrBusy)`,
			`else if self.screen.progress != nil { self.refreshProgress() }`,
			`progressView?.update(model.progress, animated: true)`,
		},
		"GofastrFormControls.swift": {
			`final class MobileNumberTextField: UITextField`,
			`case .decimalPad: keyboardType = .decimalPad`, `case .numberPad: keyboardType = .numberPad`,
			`case .numbersAndPunctuation: keyboardType = .numbersAndPunctuation`,
			`final class MobileSecureInputField: UITextField`,
			`isSecureTextEntry = true`, `autocorrectionType = .no`, `autocapitalizationType = .none`,
			`spellCheckingType = .no`, `smartQuotesType = .no`, `smartDashesType = .no`, `smartInsertDeleteType = .no`,
			`override var accessibilityValue: String?`, `override var accessibilityHint: String?`,
			`UIResponderStandardEditActions.copy(_:)`, `UIResponderStandardEditActions.cut(_:)`,
			`final class MobileSecureTextControl: UIStackView`,
			`"\(showTitle) \(field.label)"`, `"\(hideTitle) \(field.label)"`, `func remask()`, `func clearSecret()`,
			`final class MobileSteppedSlider: UISlider`,
			`override func accessibilityIncrement()`, `override func accessibilityDecrement()`,
			`final class MobileSliderControl: UIStackView`, `final class MobileProgressView: UIStackView`,
			`UIProgressView(progressViewStyle: .default)`, `"native.progress"`,
		},
	}, "%s lost form/progress control contract")
}

//gofastr:ci-uikit
func TestUIKitSecureSettlementAndNegotiatedPreflight(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, secureSettlementPreflightChecks)
}

//gofastr:no-ci
func TestUIKitCommittedSubmissionTargets(t *testing.T) {
	for _, mode := range []string{"targets", "view-failed", "view-replace", "legacy", "paste"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, nil, mode)
		})
	}
}

type settlementDraftStore struct {
	behavior.DraftStore
	failNextPut bool
}

func (s *settlementDraftStore) Put(ctx context.Context, key string, snapshot behavior.Snapshot) error {
	if s.failNextPut {
		s.failNextPut = false
		return errors.New("storage unavailable")
	}
	return s.DraftStore.Put(ctx, key, snapshot)
}

//gofastr:no-ci
func TestUIKitRetainedDraftAfterCommittingService(t *testing.T) {
	for _, outcome := range []string{"retained", "unsaved_changes", "draft"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			checkRetainedDraftAfterService(t, outcome)
		})
	}
}

func checkRetainedDraftAfterService(t *testing.T, outcome string) {
	store := &settlementDraftStore{DraftStore: mustVal(behavior.NewFileDraftStore(t.TempDir()))(t)}
	writes, failed, blocked := 0, 0, 0
	route := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Item", Actions: []nativeui.Action{{ID: "start", Label: "Start"}},
				Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "First"}}, Draft: &nativeui.Draft{Key: "item"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"start": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "check", Commit: true, DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"check": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
			writes++
			store.failNextPut = outcome == "draft"
			kind := "push"
			if outcome == "unsaved_changes" {
				kind = "replace"
			}
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: kind, Route: "/controls"}}, nil
		}},
	}
	var source string
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{Drafts: store}, func(cmd nativeui.Command, reply nativeui.Reply) {
		if cmd.Kind == "open" && source != "" {
			if outcome != "retained" || cmd.Retaining != source || cmd.Instance != "" || reply.Error == nil || reply.Error.Code != "conflict" || reply.Instance != "" {
				t.Error("a push must not claim the source draft")
			}
			return
		}
		if cmd.Kind == "complete" && reply.Error != nil && reply.Error.Code == outcome {
			if !reply.Committed || reply.Response == nil || reply.Response.Navigation != nil || reply.Editor == nil || !reply.Editor.Dirty || reply.Editor.Values["title"] != "Unsent" {
				t.Errorf("lost write or draft on %s: %+v", outcome, reply)
			}
			blocked++
			return
		}
		if reply.Error != nil {
			t.Errorf("%s: %v", cmd.Kind, reply.Error)
		}
		if cmd.Kind == "open" {
			source = reply.Instance
		}
		if cmd.Kind == "ack" && cmd.Instance == source && cmd.Receipt != nil && cmd.Receipt.Status == nativeui.EffectFailed {
			failed++
		}
	})
	runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "retained", outcome)
	if draft, found, err := store.Load(t.Context(), "item"); err != nil || !found || draft.Current["title"] != "Next" || writes != 1 || failed+blocked != 1 || (failed == 1) != (outcome == "retained") {
		t.Fatalf("retained draft = %+v, found = %t, error = %v, writes = %d, failed receipts = %d, blocked = %d", draft, found, err, writes, failed, blocked)
	}
}

//gofastr:no-ci
func TestUIKitSuspensionBeforeStreamActionReply(t *testing.T) {
	route := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Import", Actions: []nativeui.Action{{ID: "pick", Label: "Pick"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"pick": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			t.Error("cancelled picker invoked the import")
			return nativeui.Result{}, nil
		}},
	}
	var commands []string
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
		if command.FileResult != nil {
			commands = append(commands, string(command.FileResult.Status))
		} else if command.Kind == "action" || command.Kind == "complete" {
			commands = append(commands, command.Kind)
		}
	})
	runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "stream")
	settlement := []string{"action", "complete", "cancelled", "complete"}
	if !slices.Equal(commands, slices.Concat(settlement, settlement)) {
		t.Fatalf("stream settlement after suspension = %v", commands)
	}
}

//gofastr:ci-uikit
func TestUIKitLiveReadsResumeAfterADialog(t *testing.T) {
	t.Parallel()
	route := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			view := nativeui.Text("One")
			return nativeui.Screen{Title: "Notes", View: &view, Live: &nativeui.Live{Version: "one"}}, nil
		},
		Watch: func(context.Context, nativeui.Request, string) (string, error) { return "one", nil },
	}
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
	})
	runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "dialog")
}

//gofastr:ci-uikit
func TestUIKitRefusedActionShowsFieldErrors(t *testing.T) {
	t.Parallel()
	refuse := func(message string, fields map[string]string) error {
		return &nativeui.ActionError{Code: "validation", Message: message, Fields: fields}
	}
	action := func(err error) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, err }
	}
	const past = "Choose a time in the future."
	mixed := refuse("Check the to-do.", map[string]string{"remind_time": past, "note": "Write less.", "list_state": "The list is closed."})
	form := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			fields := []nativeui.Field{{Key: "title", Label: "To-do", Kind: "text"}, {Key: "note", Label: "Note", Kind: "multiline"}}
			for _, key := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
				fields = append(fields, nativeui.Field{Key: key, Label: key, Kind: "multiline"})
			}
			fields = append(fields, nativeui.Field{Key: "remind_date", Label: "Reminder date", Kind: "date"}, nativeui.Field{Key: "remind_time", Label: "Reminder time", Kind: "time"})
			return nativeui.Screen{Title: "Add To-do", Form: &nativeui.Form{Fields: fields},
				Actions: []nativeui.Action{{ID: "past", Label: "Past"}, {ID: "mixed", Label: "Mixed"}, {ID: "plain", Label: "Plain"}, {ID: "ask", Label: "Ask"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"past": action(refuse(past, map[string]string{"remind_time": past})), "mixed": action(mixed), "plain": action(refuse("Can't reach the server.", nil)),
			"ask": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{ID: "ask", Kind: nativeui.PresentationSheet, Title: "Add it?", Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Yes"}}}}, nil
			},
		},
		Presentations: map[string]nativeui.Respond{"ask": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
			return nativeui.Result{}, mixed
		}},
	}
	list := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "To-dos", List: &nativeui.List{Rows: []nativeui.Row{{ID: "one", Title: "One", Destination: "/controls"}}, Filters: []nativeui.Field{{Key: "due_by", Label: "Due", Kind: "date"}}}, Actions: []nativeui.Action{{ID: "archive", Label: "Archive"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"archive": action(refuse("Check the filters.", map[string]string{"due_by": "Choose a date."}))},
	}
	for name, route := range map[string]nativeui.Route{"form": form, "list": list} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(nativeui.Command, nativeui.Reply) {})
			answer := func(payload string) (string, error) {
				data, err := command(payload)
				var sent, reply map[string]any
				if err != nil || json.Unmarshal([]byte(payload), &sent) != nil || sent["kind"] != "respond" {
					return data, err
				}
				if err := json.Unmarshal([]byte(data), &reply); err != nil {
					return "", err
				}
				delete(reply, "response")
				changed, err := json.Marshal(reply)
				return string(changed), err
			}
			runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, answer, "refused-"+name)
		})
	}
}

//gofastr:ci-uikit
func TestUIKitFormAndProgressRuntime(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	t.Run("number draft", func(t *testing.T) {
		t.Parallel()
		var submitted []string
		var saved string
		route := nativeui.Route{
			Path: "/controls",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Amount",
					Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "amount", Label: "Amount", Kind: "number", Value: saved, Number: &nativeui.NumberRange{Max: 5}}}, Draft: &nativeui.Draft{Key: "amount"}},
					Actions: []nativeui.Action{{ID: "preview", Label: "Preview"}, {ID: "link", Label: "Open link"}, {ID: "save", Label: "Save", Commit: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"preview": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					submitted = append(submitted, request.Values["amount"])
					return nativeui.Result{}, nil
				},
				"link": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "link", OpenURL: &links.Open{URL: "https://example.org/"}}}, nil
				},
				"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					saved = request.Values["amount"]
					submitted = append(submitted, saved)
					return nativeui.Result{Saved: &nativeui.SavedState{Route: "/controls", Values: map[string]string{"amount": saved}}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				"link": func(_ context.Context, request nativeui.Request, _ nativeui.ServiceResult) (nativeui.Result, error) {
					submitted = append(submitted, request.Values["amount"])
					return nativeui.Result{Announcement: "Link opened"}, nil
				},
			},
		}
		store := mustVal(behavior.NewFileDraftStore(t.TempDir()))(t)
		var previewSnapshots []string
		var previewRequestID string
		command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{Drafts: store}, func(command nativeui.Command, reply nativeui.Reply) {
			if command.Kind == "action" && command.Action == "preview" {
				previewRequestID = command.RequestID
			}
			if reply.Editor != nil && previewRequestID != "" && command.RequestID == previewRequestID {
				previewSnapshots = append(previewSnapshots, reply.Editor.Values["amount"])
			}
		})
		runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "number", "-AppleLocale", "fr_FR")
		if !slices.Equal(previewSnapshots, []string{"1,5", "1,5"}) {
			t.Fatalf("preview action and complete drafts = %q", previewSnapshots)
		}
		if !slices.Equal(submitted, []string{"1.5", "1.5", "1.5"}) {
			t.Fatalf("preview, service and save submissions = %q", submitted)
		}
		if draft, found, err := store.Load(t.Context(), "amount"); err != nil || found {
			t.Fatalf("the commit left a draft: found = %t, draft = %+v, error = %v", found, draft, err)
		}
	})
	t.Run("busy progress reopen", func(t *testing.T) {
		t.Parallel()
		route := nativeui.Route{
			Path: "/controls",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Copy", Progress: &nativeui.Progress{Label: "Copy", Value: 1, Max: 4}, Live: &nativeui.Live{Version: "one"}}, nil
			},
			Watch: func(context.Context, nativeui.Request, string) (string, error) { return "two", nil },
		}
		var commands []string
		command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{MaxSessions: 1}, func(command nativeui.Command, reply nativeui.Reply) {
			switch {
			case command.Kind == "watch" && reply.Changed:
				commands = append(commands, "changed")
			case command.Kind == "open" && reply.Error != nil && reply.Error.Code == "busy":
				commands = append(commands, "busy")
			}
		})
		runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "progress")
		if !slices.Equal(commands, []string{"changed", "busy", "busy"}) {
			t.Fatalf("live reads and failed reopens = %q", commands)
		}
	})
	t.Run("theme and controls", func(t *testing.T) {
		t.Parallel()
		runUIKitCatalystChecks(t, formControlsUIKitHarness+"\n"+formControlsThemeMain)
	})
	t.Run("startup loading and components first", func(t *testing.T) {
		t.Parallel()
		runUIKitCatalystChecks(t, formControlsUIKitHarness+"\n"+startupLoadingAndFormComponentsChecks)
	})
}

func formControlsRuntimeCommand(t *testing.T, route nativeui.Route, options nativeui.RuntimeOptions,
	observed func(nativeui.Command, nativeui.Reply)) func(string) (string, error) {
	t.Helper()
	app := mustVal(nativeui.New(route.Path, route))(t)
	rt := mustVal(nativeui.NewRuntime(app, options))(t)
	return func(payload string) (string, error) {
		data, err := rt.CommandJSON(t.Context(), payload)
		if err != nil {
			return "", err
		}
		var command nativeui.Command
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(data), &reply); err != nil {
			return "", err
		}
		observed(command, reply)
		return data, nil
	}
}

//gofastr:ci-uikit
func TestSectionedListAndReorderSwiftContracts(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	var mu sync.Mutex
	reversed, movedBudget := false, false
	rows := []nativeui.Row{
		{ID: "plan", Title: "Plan the route", Destination: "/steps/plan"},
		{ID: "pack", Title: "Pack supplies", Destination: "/steps/pack"},
		{ID: "meet", Title: "Arrange a meeting place", Destination: "/steps/meet"},
		{ID: "archived", Title: "Archived step", Disabled: true},
	}
	app := mustVal(nativeui.New("/sections",
		nativeui.Route{
			Path: "/sections",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				defer mu.Unlock()
				todo := nativeui.ListSection{ID: "todo", Header: "To do", Rows: []nativeui.Row{{ID: "agenda", Title: "Send agenda", Destination: "/steps/plan"}}}
				empty := nativeui.ListSection{ID: "empty", Header: "Empty bucket"}
				done := nativeui.ListSection{ID: "done", Header: "Done", Rows: []nativeui.Row{{ID: "venue", Title: "Book venue", Destination: "/steps/pack"}, {ID: "locked", Title: "Locked task", Disabled: true}}}
				budget := nativeui.Row{ID: "budget", Title: "Review budget", Destination: "/steps/meet"}
				if movedBudget {
					done.Rows = append(done.Rows, budget)
				} else {
					budget.TrailingActions = []nativeui.RowAction{{ID: "mark-done", Label: "Mark done"}}
					todo.Rows = append([]nativeui.Row{budget}, todo.Rows...)
				}
				sections := []nativeui.ListSection{todo, empty, done}
				if reversed {
					sections = []nativeui.ListSection{done, empty, todo}
				}
				return nativeui.Screen{Title: "Sectioned list", List: &nativeui.List{
					Header: "Tasks by status", Footer: "Grouped by Go", Empty: "No tasks", Sections: sections,
					Selection: &nativeui.Selection{Key: "selected", Selected: []string{"budget"}, Maximum: 2},
				}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"mark-done": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					defer mu.Unlock()
					movedBudget = true
					return nativeui.Result{Announcement: "Review budget moved to Done."}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/sections-empty",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Empty sections", List: &nativeui.List{
					Header: "Group summary", Footer: "Footer text", Empty: "No grouped rows",
					Sections: []nativeui.ListSection{{ID: "first", Header: "First"}, {ID: "second", Header: "Second", Rows: []nativeui.Row{}}},
				}}, nil
			},
		},
		nativeui.Route{
			Path: "/reorder",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				mu.Lock()
				defer mu.Unlock()
				return nativeui.Screen{Title: "Reorder steps", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityListReorder}}, List: &nativeui.List{ReorderAction: "move", Rows: slices.Clone(rows)}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"move": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					defer mu.Unlock()
					list := nativeui.List{ReorderAction: "move", Rows: rows}
					id, neighbor, offset := req.Values["row"], req.Values["moveBefore"], -1
					if neighbor == "" {
						neighbor, offset = req.Values["moveAfter"], 1
					}
					if neighbor == "" || list.MoveNeighbor(id, offset) != neighbor {
						return nativeui.Result{}, &nativeui.ActionError{Code: "conflict", Message: "The order changed."}
					}
					from := slices.IndexFunc(rows, func(r nativeui.Row) bool { return r.ID == id })
					to := from + offset
					rows[from], rows[to] = rows[to], rows[from]
					return nativeui.Result{Announcement: "Moved " + rows[to].Title + "."}, nil
				},
			},
		},
		nativeui.Route{
			Path: "/reorder-single",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Single row", List: &nativeui.List{ReorderAction: "move", Rows: []nativeui.Row{{ID: "only", Title: "Only row", Destination: "/steps/plan"}}}}, nil
			},
			Actions: map[string]nativeui.Handle{"move": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }},
		},
		nativeui.Route{Path: "/steps/{id}", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Step " + req.Params["id"], Text: "Details"}, nil
		}},
	))(t)

	sectionedWire := mustVal(app.RenderJSON(t.Context(), "/sections", "{}"))(t)
	emptySectionsWire := mustVal(app.RenderJSON(t.Context(), "/sections-empty", "{}"))(t)
	reorderWire := mustVal(app.RenderJSON(t.Context(), "/reorder", "{}"))(t)
	singleReorderWire := mustVal(app.RenderJSON(t.Context(), "/reorder-single", "{}"))(t)
	requireTokens(t, sectionedWire, "sectioned wire missing", `"sections":[`, `"id":"todo"`, `"header":"To do"`, `"id":"empty"`, `"rows":null`, `"selection":{"key":"selected"`, `"trailingActions":[`, `"disabled":true`, `"capability":"sectioned-list/v1"`)
	requireTokens(t, reorderWire, "reorder wire missing", `"reorderAction":"move"`, `"rows":[`, `"id":"plan"`, `"id":"archived"`, `"disabled":true`, `"capability":"list-reorder/v1"`)

	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	hello := uikitHello(t, rt, nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder)
	if opened := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/sections"}); opened.Error != nil || opened.Screen == nil || len(opened.Screen.List.Sections) != 3 {
		t.Fatalf("uikit open /sections failed: %+v", opened)
	}
	openedReorder := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/reorder"})
	if openedReorder.Error != nil || openedReorder.Screen == nil || openedReorder.Screen.List.ReorderAction != "move" {
		t.Fatalf("uikit open /reorder failed: %+v", openedReorder)
	}
	if moveAction := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "action", Connection: hello.Connection, Instance: openedReorder.Instance, RequestID: "uikit-move-1", Action: "move", Values: map[string]string{"row": "pack", "moveBefore": "plan"}}); moveAction.Error != nil {
		t.Fatalf("uikit move action failed: %+v", moveAction.Error)
	}
	if completed := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "complete", Connection: hello.Connection, Instance: openedReorder.Instance, RequestID: "uikit-move-1"}); completed.Error != nil || completed.Response == nil || completed.Response.Announcement != "Moved Pack supplies." {
		t.Fatalf("uikit move complete failed: %+v", completed)
	}
	reorderedWire := mustVal(app.RenderJSON(t.Context(), "/reorder", "{}"))(t)
	mu.Lock()
	reversed, movedBudget = true, true
	mu.Unlock()
	sectionedUpdatedWire := mustVal(app.RenderJSON(t.Context(), "/sections", "{}"))(t)

	downgradedHello := uikitHello(t, rt, nativeui.CapabilityNavigation, nativeui.CapabilityEditor)
	for _, route := range []string{"/sections", "/reorder"} {
		if refused := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: downgradedHello.Connection, Route: route}); refused.Error == nil || refused.Error.Code != "unsupported" {
			t.Fatalf("downgraded uikit unexpectedly opened %s: %+v", route, refused)
		}
	}
	fixturePath := writeJSON(t, t.TempDir(), "list-sections-reorder.json", map[string]string{
		"sectioned": sectionedWire, "sectionedUpdated": sectionedUpdatedWire, "emptySections": emptySectionsWire,
		"reorder": reorderWire, "reordered": reorderedWire, "singleReorder": singleReorderWire,
	})
	runFoundationChecks(t, "list-sections-reorder-checks", "", listSectionsReorderChecks,
		"sectioned list and reorder checks do not compile", "sectioned list, reorder, or hello downgrade regression", nil, fixturePath)
}

func TestSectionedListAndReorderUIKitContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"sectioned-list/v1": "available"`, `"list-reorder/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`retry(transportError: error.localizedDescription)`, `retry(protocolError: reply.error?.message)`,
			`reply.acceptedCapabilities(negotiation)`, `routeCapabilities = capabilities`,
			`guard let target = host.routeScreen(route, duringStartup: starting) else { return false }`,
			`let inactive = !host.active || privacyLockPending || UIApplication.shared.applicationState != .active`,
			`if starting || inactive { pendingStartupRoute = MobilePendingRoute(route: route, screen: target) }`,
			`pendingStartupRoute = MobilePendingRoute(route: route, screen: target)`,
			`if let route = pending?.routeIfSupported(by: host.routeCapabilities)`,
			`func numberOfSections(in tableView: UITableView) -> Int`,
			`func tableView(_ tableView: UITableView, viewForHeaderInSection section: Int) -> UIView?`,
			`let title = group.header, !title.isEmpty else { return nil }`,
			`UIListContentConfiguration.groupedHeader()`, `config.textProperties.transform = .none`,
			`config.textProperties.adjustsFontForContentSizeCategory = true`, `header.accessibilityTraits.insert(.header)`,
			`"native.section.\(group.id)"`, `"native.reorder-mode"`, `UIAccessibilityCustomAction(name: move.label)`,
			`func tableView(_ tableView: UITableView, canEditRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, editingStyleForRowAt indexPath: IndexPath) -> UITableViewCell.EditingStyle`,
			`func tableView(_ tableView: UITableView, shouldIndentWhileEditingRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, canMoveRowAt indexPath: IndexPath) -> Bool`,
			`func tableView(_ tableView: UITableView, targetIndexPathForMoveFromRowAt sourceIndexPath: IndexPath, toProposedIndexPath proposedDestinationIndexPath: IndexPath) -> IndexPath`,
			`func tableView(_ tableView: UITableView, moveRowAt sourceIndexPath: IndexPath, to destinationIndexPath: IndexPath)`,
			`reorderGuard.validateMove(`, `reorderGuard.validateDrag(`, `restorePendingFocusRow()`, `selection.reconcile(list.orderedRows)`,
		},
		"GofastrFieldControl.swift": {
			`let moves: [MobileListReorderMove]`, `var invokeMove: ((MobileListReorderMove) -> Void)?`,
			`"native.reorder.\(move.direction.rawValue).\(row.id)"`,
		},
	}, "%s lost sectioned list or reorder UIKit contract")
}

//gofastr:ci-uikit
func TestUIKitReorderKeepsBackOnPushedList(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, reorderBackChecks)
}

func renderFixtureJSON(t *testing.T, screen nativeui.Screen) string {
	t.Helper()
	app := mustVal(nativeui.New("/items",
		nativeui.Route{
			Path:    "/items",
			Screen:  func(context.Context, nativeui.Request) (nativeui.Screen, error) { return screen, nil },
			Actions: map[string]nativeui.Handle{"save": func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, nil }},
		},
		nativeui.Route{Path: "/items/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Detail", Text: "Item detail"}, nil
		}},
	))(t)
	return mustVal(app.RenderJSON(t.Context(), "/items", "{}"))(t)
}

func assertJSONKeys(t *testing.T, obj map[string]any, required ...string) {
	t.Helper()
	for _, key := range required {
		if _, ok := obj[key]; !ok {
			t.Fatalf("missing exact case-sensitive JSON key %q in %v", key, obj)
		}
	}
}

//gofastr:ci-uikit
func TestUIKitTableGridRichTextWireKeysAndRuntimeAdmission(t *testing.T) {
	t.Parallel()
	tableWire := renderFixtureJSON(t, nativeui.Screen{
		Title: "Stock", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
		Table: &nativeui.Table{
			Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}, {ID: "count", Label: "Count", Sort: nativeui.TableSortInteger}, {ID: "unit", Label: "Unit"}},
			Rows: []nativeui.TableRow{
				{ID: "first", Cells: []string{"box", "10", "pieces"}, Destination: "/items/first"},
				{ID: "second", Cells: []string{"Tape", "-1", "rolls"}, Destination: "/items/second"},
				{ID: "third", Cells: []string{"box", "02", "pieces"}},
				{ID: "fourth", Cells: []string{"tape", "2", "rolls"}, Disabled: true},
			},
			Empty: "Nothing in stock.", Order: nativeui.TableOrder{Column: "count", Descending: true},
			Selection: &nativeui.Selection{Key: "stock", Selected: []string{"first"}, Maximum: 1},
		},
	})
	gridWire := renderFixtureJSON(t, nativeui.Screen{
		Title: "Tiles", Actions: []nativeui.Action{{ID: "save", Label: "Save"}},
		List: &nativeui.List{
			Grid: &nativeui.GridLayout{Columns: 4}, Header: "Inventory", Footer: "Tap a tile", Empty: "No tiles.",
			Selection: &nativeui.Selection{Key: "picked", Selected: []string{"alpha"}, Maximum: 2},
			Rows: []nativeui.Row{
				{ID: "alpha", Title: "Alpha", Subtitle: "First item", Metadata: "NEW", Icon: nativeui.IconFile, Destination: "/items/alpha"},
				{ID: "beta", Title: "Beta", Subtitle: "Second item", Destination: "/items/beta"},
				{ID: "gamma", Title: "Gamma", Subtitle: "Third item"},
				{ID: "locked", Title: "Locked", Subtitle: "Unavailable", Disabled: true},
			},
		},
	})
	richTextWire := renderFixtureJSON(t, nativeui.Screen{
		Title: "Hours", Actions: []nativeui.Action{{ID: "save", Label: "Switch"}},
		RichText: nativeui.RichText{{Text: "🎉 "}, {Text: "Saturday", Bold: true}, {Text: "\n{\\rtf1 <b>literal</b>}\n"}, {Text: "Café", Bold: true}},
	})

	decodeScreen := func(wire string) map[string]any {
		var env map[string]any
		must(t, json.Unmarshal([]byte(wire), &env))
		return env["screen"].(map[string]any)
	}
	tableScreen := decodeScreen(tableWire)
	assertJSONKeys(t, tableScreen, "route", "title", "table", "requires")
	tableObj := tableScreen["table"].(map[string]any)
	assertJSONKeys(t, tableObj, "columns", "rows", "empty", "order", "selection")
	assertJSONKeys(t, tableObj["columns"].([]any)[0].(map[string]any), "id", "label", "sort")
	assertJSONKeys(t, tableObj["rows"].([]any)[0].(map[string]any), "id", "cells", "destination")
	assertJSONKeys(t, tableObj["rows"].([]any)[3].(map[string]any), "id", "cells", "disabled")
	assertJSONKeys(t, tableObj["order"].(map[string]any), "column", "descending")
	assertJSONKeys(t, tableObj["selection"].(map[string]any), "key", "selected", "maximum")

	gridScreen := decodeScreen(gridWire)
	assertJSONKeys(t, gridScreen, "route", "title", "list", "requires")
	listObj := gridScreen["list"].(map[string]any)
	assertJSONKeys(t, listObj, "grid", "header", "footer", "empty", "selection", "rows")
	assertJSONKeys(t, listObj["grid"].(map[string]any), "columns")
	assertJSONKeys(t, listObj["rows"].([]any)[0].(map[string]any), "id", "title", "subtitle", "metadata", "icon", "destination")
	assertJSONKeys(t, listObj["rows"].([]any)[3].(map[string]any), "id", "title", "subtitle", "disabled")

	richScreen := decodeScreen(richTextWire)
	assertJSONKeys(t, richScreen, "route", "title", "richText", "requires")
	spans := richScreen["richText"].([]any)
	assertJSONKeys(t, spans[0].(map[string]any), "text")
	assertJSONKeys(t, spans[1].(map[string]any), "text", "bold")

	rt := newTestRuntime(t, "/table",
		nativeui.Route{Path: "/table", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Table", Table: &nativeui.Table{Columns: []nativeui.TableColumn{{ID: "name", Label: "Name", Sort: nativeui.TableSortText}}, Rows: []nativeui.TableRow{{ID: "r1", Cells: []string{"A"}}}}}, nil
		}},
		nativeui.Route{Path: "/grid", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Grid", List: &nativeui.List{Grid: &nativeui.GridLayout{Columns: 3}, Rows: []nativeui.Row{{ID: "t1", Title: "Tile", Destination: "/table"}}}}, nil
		}},
		nativeui.Route{Path: "/rich", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Rich", RichText: nativeui.RichText{{Text: "Hello", Bold: true}}}, nil
		}},
	)
	hello := uikitHello(t, rt, nativeui.CapabilityNavigation, nativeui.CapabilityEditor, nativeui.CapabilityTable, nativeui.CapabilityGrid, nativeui.CapabilityRichText)
	for _, route := range []string{"/table", "/grid", "/rich"} {
		if opened := rt.Handle(t.Context(), nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "open", Connection: hello.Connection, Route: route}); opened.Error != nil || opened.Screen == nil {
			t.Fatalf("uikit open %s failed: %+v", route, opened.Error)
		}
	}

	requireSwift(t)
	dir := t.TempDir()
	tablePath, gridPath, richPath := filepath.Join(dir, "table.json"), filepath.Join(dir, "grid.json"), filepath.Join(dir, "richtext.json")
	for path, content := range map[string]string{tablePath: tableWire, gridPath: gridWire, richPath: richTextWire} {
		writeFile(t, path, []byte(content))
	}
	runFoundationChecks(t, "table-grid-richtext-checks", "", tableGridRichTextSwiftChecks,
		"table/grid/rich-text Swift checks do not compile", "table/grid/rich-text Swift contract regression",
		nil, tablePath, gridPath, richPath)
}

func TestUIKitTableGridRichTextContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"table/v1": "available"`, `"grid/v1": "available"`, `"rich-text/v1": "available"`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`retry(transportError: error.localizedDescription)`, `retry(protocolError: reply.error?.message)`,
			`reply.acceptedCapabilities(negotiation)`, `routeCapabilities = capabilities`,
			`if let grid = list.grid { buildGrid(list, grid: grid) }`,
			`else if let tableModel = screen.table { buildTable(tableModel) }`,
			`else if let richText = screen.richText, !richText.isEmpty { buildRichText(richText) }`,
			`if let definition = screen.table?.selection { values[definition.key] = tableState.wire }`,
			`self.tableState.reconcile(with: freshTable)`, `collectionGrid?.setBusy(value)`, `sortableTable?.setBusy(value)`,
			`else if self.screen.table != nil { self.refreshTable() }`, `else if self.screen.richText != nil { self.refreshRichText() }`,
		},
		"GofastrTableGridRichText.swift": {
			`final class MobileSortableTableView`, `scrollAnchor()`, `restoreScroll(`,
			`"native.table.header.\(column.id)"`, `"native.table.row.\(row.id)"`, `"native.table.select.\(row.id)"`, `"native.table.empty"`,
			`final class MobileCollectionGridView`, `UICollectionViewCompositionalLayout`,
			`MobileGridLayoutMetrics.columnCount(`, `"native.grid.tile.\(row.id)"`, `"native.select.\(row.id)"`, `"native.list-empty"`,
			`final class MobileRichTextView`, `NSMutableAttributedString`, `dataDetectorTypes = []`,
			`isEditable = false`, `isSelectable = true`, `adjustsFontForContentSizeCategory = true`,
			`preferredContentSizeCategory`, `.traitBold`, `"native.rich-text"`, `MobileRichTextLinkGuard.open(url)`,
		},
	}, "%s lost table/grid/rich-text UIKit contract")
}

//gofastr:ci-uikit
func TestUIKitGridDisposalAndRefreshOwnership(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, gridDisposalRefreshChecks)
}

//gofastr:no-ci
func TestPresentationWireAndSelectionState(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	compileRunChecks(t, directory, "presentation-checks", presentationChecks,
		"presentation model checks do not compile", "presentation wire or local selection regression",
		swiftSources(t, directory, Sources, "GofastrPresentation.swift"), nil)
}

const formControlsUIKitHarness = `
import UIKit
func exerciseUIKitFormAndProgressControls(window: UIWindow? = nil) throws {
    let decoder = JSONDecoder()
    let numberField = try decoder.decode(MobileField.self, from: Data(#"{"key":"offset","label":"Offset (mm)","value":"-1.5","kind":"number","number":{"min":-10.5,"max":10.5}}"#.utf8))
    let numberControl = MobileNumberTextField(numberField)
    precondition(numberControl.keyboardType == .numbersAndPunctuation)
    numberControl.configure(numberField, enabled: true)
    numberControl.text = "-1,5"
    precondition(numberControl.wireValue(locale: Locale(identifier: "fr_FR")) == "-1.5")
    precondition(numberControl.text == "-1,5")
    let secureField = try decoder.decode(MobileField.self, from: Data(#"{"key":"sample","label":"Sample text","value":"","kind":"secure-text","required":true}"#.utf8))
    let secureControl = MobileSecureTextControl(secureField)
    precondition(secureControl.isMasked)
    precondition(secureControl.inputField.isSecureTextEntry)
    precondition(secureControl.inputField.accessibilityValue == nil)
    precondition(secureControl.inputField.accessibilityHint == nil)
    secureControl.remask()
    secureControl.clearSecret()
    let sliderField = try decoder.decode(MobileField.self, from: Data(#"{"key":"gain","label":"Gain (dB)","value":"0","kind":"slider","slider":{"min":-12,"max":12,"step":3}}"#.utf8))
    let sliderControl = MobileSliderControl(sliderField)
    precondition(sliderControl.value == "0")
    sliderControl.step(by: 1)
    precondition(sliderControl.value == "3")
    sliderControl.configure(sliderField, enabled: false)
    sliderControl.step(by: 1)
    precondition(sliderControl.value == "3")
    let progressView = MobileProgressView()
    progressView.update(MobileProgress(label: "Files copied", value: 2, max: 4), animated: false)
    precondition(progressView.accessibilityLabel == "Files copied")
    precondition(progressView.accessibilityValue == "50%, 2 of 4")
    progressView.update(MobileProgress(label: "Files copied", value: 4, max: 4), animated: false)
    precondition(progressView.accessibilityValue == "100%, 4 of 4")
    progressView.update(nil, animated: false)
    precondition(progressView.isHidden && progressView.accessibilityValue == nil)
    func rgb(_ color: UIColor) -> (CGFloat, CGFloat, CGFloat) {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 1
        precondition(color.getRed(&r, green: &g, blue: &b, alpha: &a), "expected RGB color")
        return (r, g, b)
    }
    func approx(_ lhs: (CGFloat, CGFloat, CGFloat), _ rhs: (CGFloat, CGFloat, CGFloat), tol: CGFloat = 0.015) -> Bool { abs(lhs.0 - rhs.0) <= tol && abs(lhs.1 - rhs.1) <= tol && abs(lhs.2 - rhs.2) <= tol }
    let darkTheme = MobileScreenTheme(appearance: "dark", background: MobileViewFill(solidHex: "#0B0E14", gradient: nil), accentHex: "#6366F1", fullBleed: false, sheetStyle: nil)
    let darkChrome = MobileFormChrome(theme: darkTheme)
    precondition(darkChrome.interfaceStyle == .dark && darkChrome.keyboardAppearance == .dark)
    precondition(darkChrome.accentColor != nil)
    let inferredDarkNil = MobileFormChrome(theme: MobileScreenTheme(appearance: nil, background: MobileViewFill(solidHex: "#0B0E14", gradient: nil), accentHex: nil, fullBleed: false, sheetStyle: nil))
    precondition(inferredDarkNil.interfaceStyle == .dark && inferredDarkNil.keyboardAppearance == .dark, "dark solidHex with nil appearance must infer .dark interfaceStyle and keyboardAppearance")
    let inferredDarkEmpty = MobileFormChrome(theme: MobileScreenTheme(appearance: "", background: MobileViewFill(solidHex: "#0B0E14", gradient: nil), accentHex: nil, fullBleed: false, sheetStyle: nil))
    precondition(inferredDarkEmpty.interfaceStyle == .dark && inferredDarkEmpty.keyboardAppearance == .dark, "dark solidHex with empty appearance must infer .dark interfaceStyle and keyboardAppearance")
    let lightTheme = MobileScreenTheme(appearance: "", background: MobileViewFill(solidHex: "#FFFFFF", gradient: nil), accentHex: "#0066CC", fullBleed: false, sheetStyle: nil)
    let lightChrome = MobileFormChrome(theme: lightTheme)
    precondition(lightChrome.interfaceStyle == .light && lightChrome.keyboardAppearance == .light, "light solidHex with empty appearance must infer .light interfaceStyle and keyboardAppearance")
    let darkCanvas = rgb(MobileViewTreeHost.color(hex: "#0B0E14"))
    let darkSurface = rgb(darkChrome.surface)
    let darkBorder = rgb(darkChrome.border)
    precondition(!approx(darkSurface, darkCanvas) && !approx(darkBorder, darkCanvas) && !approx(darkSurface, darkBorder), "dark surface and border must differ from canvas and each other")
    precondition(MobileFormChrome.cornerRadius == 12, "form cornerRadius must be 12pt")
    precondition(approx(darkSurface, (31.0 / 255.0, 33.0 / 255.0, 39.0 / 255.0)), "dark surface delta (+8%)")
    precondition(approx(darkBorder, (50.0 / 255.0, 53.0 / 255.0, 58.0 / 255.0)), "dark border delta (+16%)")
    let lightCanvas = rgb(MobileViewTreeHost.color(hex: "#FFFFFF"))
    let lightSurface = rgb(lightChrome.surface)
    let lightBorder = rgb(lightChrome.border)
    precondition(!approx(lightSurface, lightCanvas) && !approx(lightBorder, lightCanvas) && !approx(lightSurface, lightBorder), "light surface and border must differ from canvas and each other")
    precondition(!approx(darkSurface, lightSurface) && !approx(darkBorder, lightBorder), "dark and light surfaces/borders must differ")
    precondition(approx(lightSurface, (247.0 / 255.0, 247.0 / 255.0, 247.0 / 255.0)), "light surface delta (-3%)")
    precondition(approx(lightBorder, (209.0 / 255.0, 209.0 / 255.0, 209.0 / 255.0)), "light border delta (-18%)")
    let nilChrome = MobileFormChrome(theme: nil)
    precondition(nilChrome.interfaceStyle == .unspecified && nilChrome.keyboardAppearance == .default)
    precondition(nilChrome.accentColor == nil)
    precondition(nilChrome.surface == .secondarySystemBackground && nilChrome.border == .separator)
    let multiline = MobileMultilineTextView(placeholder: "Add details", documentField: false)
    precondition(multiline.placeholder == "Add details", "init must populate placeholder property")
    precondition(!multiline.placeholderLabel.isHidden, "empty multiline must show placeholderLabel")
    precondition(multiline.accessibilityHint == "Add details", "empty multiline must expose placeholder as accessibilityHint")
    multiline.applyChrome(darkChrome, documentField: false)
    precondition(multiline.layer.borderWidth == MobileFormChrome.borderWidth)
    precondition(multiline.layer.cornerRadius == MobileFormChrome.cornerRadius)
    precondition(multiline.textContainerInset == UIEdgeInsets(top: 11, left: 11, bottom: 11, right: 11))
    multiline.text = "Hello"
    precondition(multiline.placeholderLabel.isHidden, "non-empty multiline must hide placeholderLabel")
    precondition(multiline.accessibilityHint == nil, "non-empty multiline must clear placeholder accessibilityHint")
    multiline.text = ""
    precondition(!multiline.placeholderLabel.isHidden, "clearing multiline must show placeholderLabel again")
    precondition(multiline.accessibilityHint == "Add details")
    let docMultiline = MobileMultilineTextView(placeholder: "Write", documentField: true)
    docMultiline.applyChrome(darkChrome, documentField: true)
    precondition(docMultiline.layer.borderWidth == 0 && docMultiline.backgroundColor == .clear)
    let selectField = try decoder.decode(MobileField.self, from: Data(#"{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]}"#.utf8))
    let selectControl = MobileTypedControl(selectField)
    selectControl.applyChrome(darkChrome)
    precondition(selectControl.value == "eng" && selectControl.select.isEnabled)
    precondition(selectControl.select.configuration?.cornerStyle == .fixed, "select button must use .fixed cornerStyle so iOS 26 does not render a capsule pill")
    precondition(selectControl.select.configuration?.background.cornerRadius == MobileFormChrome.cornerRadius, "standalone select must use 12pt cornerRadius")
    selectControl.setInteractionEnabled(false)
    precondition(!selectControl.select.isEnabled, "setInteractionEnabled(false) must disable select button")
    selectControl.setInteractionEnabled(true)
    precondition(selectControl.select.isEnabled, "setInteractionEnabled(true) must re-enable select button")
    let comboboxField = try decoder.decode(MobileField.self, from: Data(#"{"key":"project","label":"Project","placeholder":"Choose project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha Launch"},{"value":"beta","label":"Beta Migration"},{"value":"old","label":"Old Archive","disabled":true}]}"#.utf8))
    let comboboxControl = MobileTypedControl(comboboxField, groupedRow: true)
    comboboxControl.applyChrome(darkChrome)
    precondition(comboboxControl.value == "alpha")
    precondition(comboboxControl.select.configuration?.cornerStyle == .fixed)
    precondition(comboboxControl.select.accessibilityIdentifier == "native.field.project")
    var comboboxChanges = 0
    comboboxControl.changed = { comboboxChanges += 1 }
    let picker = comboboxControl.makeComboboxPicker()
    picker.loadViewIfNeeded()
    precondition(picker.filteredOptions.count == 3 && picker.emptyLabel.isHidden)
    precondition(picker.navigationItem.leftBarButtonItem?.accessibilityIdentifier == "native.combobox.clear")
    picker.applyFilter("MIGRA")
    precondition(picker.filteredOptions.count == 1 && picker.filteredOptions[0].value == "beta")
    precondition(picker.emptyLabel.isHidden)
    picker.applyFilter("old")
    precondition(picker.filteredOptions.count == 1 && picker.filteredOptions[0].disabled == true)
    let disabledCell = picker.tableView(picker.tableView, cellForRowAt: IndexPath(row: 0, section: 0))
    precondition(disabledCell.accessibilityTraits.contains(.notEnabled), "disabled combobox option cell must include .notEnabled trait")
    picker.selectOption(at: 0)
    precondition(comboboxControl.value == "alpha" && comboboxChanges == 0, "disabled combobox option must not be selectable")
    picker.applyFilter("nomatch-xyz")
    precondition(picker.filteredOptions.isEmpty && !picker.emptyLabel.isHidden, "empty search results must show empty state")
    picker.applyFilter("beta")
    let enabledCell = picker.tableView(picker.tableView, cellForRowAt: IndexPath(row: 0, section: 0))
    precondition(!enabledCell.accessibilityTraits.contains(.notEnabled), "enabled combobox option cell must not include .notEnabled trait")
    picker.selectOption(at: 0)
    precondition(comboboxControl.value == "beta" && comboboxChanges == 1, "selecting filtered combobox option must update value and fire changed")
    let pickerAfterSelect = comboboxControl.makeComboboxPicker()
    pickerAfterSelect.loadViewIfNeeded()
    pickerAfterSelect.clearSelection()
    precondition(comboboxControl.value.isEmpty && comboboxChanges == 2, "clearing optional combobox must reset value to empty")
    let requiredComboField = try decoder.decode(MobileField.self, from: Data(#"{"key":"owner","label":"Owner","value":"alice","kind":"combobox","required":true,"options":[{"value":"alice","label":"Alice"},{"value":"bob","label":"Bob"}]}"#.utf8))
    let requiredCombo = MobileTypedControl(requiredComboField, groupedRow: true)
    precondition(requiredCombo.select.accessibilityLabel == "Owner (required)", "required combobox must include (required) in accessibilityLabel")
    let requiredPicker = requiredCombo.makeComboboxPicker()
    requiredPicker.loadViewIfNeeded()
    precondition(requiredPicker.navigationItem.leftBarButtonItem == nil, "required combobox must not show Clear button")
    requiredPicker.clearSelection()
    precondition(requiredCombo.value == "alice", "required combobox must ignore clearSelection")
    let groupedHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/issue" }, render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in #"{"version":1}"# }))
    let groupedFormReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"issue","screen":{"route":"/issue","title":"New Issue","theme":{"appearance":"dark","background":{"solidHex":"#0B0E14"},"accentHex":"#6366F1"},"form":{"fields":[{"key":"title","label":"Title","value":"","kind":"text"},{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]},{"key":"project","label":"Project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha"}]},{"key":"urgent","label":"Urgent","value":"false","kind":"toggle"}]}}}"##.utf8))
    let groupedVC = NativeScreenController(groupedFormReply.screen!, host: groupedHost, reply: groupedFormReply)
    groupedVC.loadViewIfNeeded()
    func collectViews<T: UIView>(_ type: T.Type, in root: UIView) -> [T] {
        var found: [T] = []
        if let match = root as? T { found.append(match) }
        for child in root.subviews { found.append(contentsOf: collectViews(type, in: child)) }
        return found
    }
    let cards = collectViews(MobileGroupedCardView.self, in: groupedVC.view)
    precondition(cards.count == 1, "consecutive select/combobox/toggle fields must group into one inset-grouped card, got \(cards.count)")
    precondition(cards[0].layer.cornerRadius == MobileFormChrome.cornerRadius)
    let allViews = collectViews(UIView.self, in: groupedVC.view)
    for id in ["native.field.title", "native.field.team", "native.field.project", "native.field.urgent"] {
        precondition(allViews.contains(where: { $0.accessibilityIdentifier == id }), "missing accessibility id \(id)")
    }
    let titleFieldLabels = collectViews(UILabel.self, in: groupedVC.view).filter { $0.text == "Title".localizedUppercase }
    precondition(titleFieldLabels.contains(where: { $0.accessibilityLabel == "Title" }), "non-compact form field label must preserve natural-case accessibilityLabel for VoiceOver")
    let cardSubviews = cards[0].stack.arrangedSubviews
    let errorIds = ["native.field.team.error", "native.field.project.error", "native.field.urgent.error"]
    for errId in errorIds {
        guard let errIdx = cardSubviews.firstIndex(where: { $0.accessibilityIdentifier == errId }), errIdx > 0 else { preconditionFailure("missing error label \(errId) in grouped card") }
        let rowBefore = cardSubviews[errIdx - 1]
        let controlId = errId.replacingOccurrences(of: ".error", with: "")
        precondition(collectViews(UIView.self, in: rowBefore).contains(where: { $0.accessibilityIdentifier == controlId }), "error label \(errId) must immediately follow its row containing \(controlId)")
        if errId == "native.field.urgent.error" {
            guard let rowStack = rowBefore as? UIStackView, rowStack.arrangedSubviews.count == 2 else { preconditionFailure("toggle grouped row must be a 2-element stack (label then control)") }
            precondition((rowStack.arrangedSubviews[0] as? UILabel)?.text == "Urgent", "grouped toggle row must place label before control")
            precondition(collectViews(UIView.self, in: rowStack.arrangedSubviews[1]).contains(where: { $0.accessibilityIdentifier == "native.field.urgent" }), "grouped toggle row must place control after label")
        }
    }
    let docFormReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"doc-1","screen":{"route":"/doc","title":"Note","form":{"style":"document","fields":[{"key":"title","label":"Title","value":"Hello","kind":"text","style":"title"},{"key":"team","label":"Team","value":"eng","kind":"select","options":[{"value":"eng","label":"Engineering"}]},{"key":"project","label":"Project","value":"alpha","kind":"combobox","options":[{"value":"alpha","label":"Alpha"}]},{"key":"due","label":"Due","value":"2026-12-20","kind":"date"},{"key":"pinned","label":"Pinned","value":"true","kind":"toggle"}]}}}"##.utf8))
    let docVC = NativeScreenController(docFormReply.screen!, host: groupedHost, reply: docFormReply)
    docVC.loadViewIfNeeded()
    let docCards = collectViews(MobileGroupedCardView.self, in: docVC.view)
    precondition(docCards.isEmpty, "document-style forms must stay ungrouped, got \(docCards.count) cards")
    var checkpointCalls = 0
    let checkpointHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/issue" }, render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in #"{"version":1}"# }, command: { payload in
            if payload.contains(#""kind":"hello""#) { return #"{"version":1,"connection":"c1","contract":{"capabilities":{"navigation/v1":"available","editor/v1":"available"}}}"# }
            if payload.contains(#""kind":"checkpoint""#) { checkpointCalls += 1 }
            return #"{"version":1,"revision":1,"editor":{"baseline":{"title":""},"values":{"title":"Edited"},"dirty":true,"pending":false,"unknown":false,"restored":false,"draftStored":false,"canLeave":false,"canNavigate":false}}"#
        }))
    let noDraftReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"no-draft","screen":{"route":"/issue","title":"Quick","form":{"fields":[{"key":"title","label":"Title","value":"","kind":"text"}]}}}"##.utf8))
    let noDraftVC = NativeScreenController(noDraftReply.screen!, host: checkpointHost, reply: noDraftReply)
    noDraftVC.loadViewIfNeeded()
    if let tf = collectViews(UITextField.self, in: noDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.field.title" }) {
        tf.text = "Edited"
        tf.sendActions(for: .editingChanged)
    }
    var noDraftDone = false
    noDraftVC.checkpointForBackground { _ in noDraftDone = true }
    let noDraftDeadline = Date().addingTimeInterval(2.0)
    while !noDraftDone && Date() < noDraftDeadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(noDraftDone && checkpointCalls == 1, "no-draft checkpoint must complete via command backend")
    let noDraftStatus = collectViews(UILabel.self, in: noDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(!noDraftStatus.contains("Draft recovery is unavailable"), "form with draft == nil must not show draft recovery unavailable notice, got: \(noDraftStatus)")
    let withDraftReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"with-draft","screen":{"route":"/issue","title":"Drafted","form":{"draft":{"key":"d1","changed":"Unsaved draft","restored":"Restored","backLabel":"Back","title":"Unsaved changes","message":"Keep draft?","keepEditing":"Keep editing","keepDraft":"Keep","discard":"Discard"},"fields":[{"key":"title","label":"Title","value":"","kind":"text"}]}}}"##.utf8))
    let withDraftVC = NativeScreenController(withDraftReply.screen!, host: checkpointHost, reply: withDraftReply)
    withDraftVC.loadViewIfNeeded()
    if let tf = collectViews(UITextField.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.field.title" }) {
        tf.text = "Edited"
        tf.sendActions(for: .editingChanged)
    }
    let pendingDraftStatus = collectViews(UILabel.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(pendingDraftStatus.contains("checkpointing"), "form with draft != nil must show checkpointing status while dirty")
    var withDraftDone = false
    withDraftVC.checkpointForBackground { _ in withDraftDone = true }
    let withDraftDeadline = Date().addingTimeInterval(2.0)
    while !withDraftDone && Date() < withDraftDeadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(withDraftDone && checkpointCalls == 2, "with-draft checkpoint must complete via command backend")
    let withDraftStatus = collectViews(UILabel.self, in: withDraftVC.view).first(where: { $0.accessibilityIdentifier == "native.status" })?.text ?? ""
    precondition(withDraftStatus == "Draft recovery is unavailable. Save before leaving.", "form with draft != nil and draftStored == false must show draft recovery notice, got: \(withDraftStatus)")
    let composerModel = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","placeholder":"Write a message"}"#.utf8))
    let composerBar = MobileComposerBar(composerModel)
    let defaultTint = composerBar.tintColor
    composerBar.applyTheme(darkTheme)
    precondition(approx(rgb(composerBar.tintColor), rgb(MobileViewTreeHost.color(hex: "#6366F1"))), "composerBar must adopt theme accent tintColor")
    composerBar.applyTheme(nil)
    precondition(!approx(rgb(composerBar.tintColor), rgb(MobileViewTreeHost.color(hex: "#6366F1"))), "composerBar.applyTheme(nil) must reset tintColor")
    if let defaultTint { precondition(approx(rgb(composerBar.tintColor), rgb(defaultTint)), "composerBar.applyTheme(nil) must restore inherited/default tintColor") }
    if let window {
        let noopHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/home" }, render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in #"{"version":1}"# }))
        let unthemedReply = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"instance":"home","screen":{"route":"/home","title":"Home","text":"Hello"}}"#.utf8))
        let modalReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"sheet","screen":{"route":"/sheet","title":"Sheet","text":"Modal","theme":{"appearance":"dark","background":{"solidHex":"#0B0E14"},"accentHex":"#FF00FF"}}}"##.utf8))
        let hostTint = UIColor(red: 0.05, green: 0.5, blue: 0.25, alpha: 1.0)
        window.tintColor = hostTint
        let rootVC = NativeScreenController(unthemedReply.screen!, host: noopHost, reply: unthemedReply)
        let nav = UINavigationController(rootViewController: rootVC)
        nav.overrideUserInterfaceStyle = .dark
        window.rootViewController = nav
        window.makeKeyAndVisible()
        rootVC.loadViewIfNeeded()
        rootVC.viewWillAppear(false)
        rootVC.viewDidAppear(false)
        precondition(nav.overrideUserInterfaceStyle == .dark, "unthemed screen must not clobber host app's pre-existing navigationController.overrideUserInterfaceStyle")
        // Alerts and menus take their look from the window.
        window.overrideUserInterfaceStyle = .light
        rootVC.applyTheme()
        precondition(window.overrideUserInterfaceStyle == .light, "unthemed screen must not clobber the window style of the host app")
        let darkReply = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"instance":"dark","screen":{"route":"/dark","title":"Dark","text":"Night","theme":{"appearance":"dark","background":{"solidHex":"#0B0E14"}}}}"##.utf8))
        let darkVC = NativeScreenController(darkReply.screen!, host: noopHost, reply: darkReply)
        nav.setViewControllers([darkVC], animated: false)
        window.layoutIfNeeded()
        darkVC.applyTheme()
        precondition(window.overrideUserInterfaceStyle == .dark, "a dark screen must make the window dark")
        nav.setViewControllers([rootVC], animated: false)
        window.layoutIfNeeded()
        rootVC.applyTheme()
        precondition(window.overrideUserInterfaceStyle == .light, "an unthemed screen must give the window its own style back")
        window.overrideUserInterfaceStyle = .unspecified
        window.tintColor = hostTint
        let modalVC = NativeScreenController(modalReply.screen!, host: noopHost, reply: modalReply)
        let modalNav = UINavigationController(rootViewController: modalVC)
        nav.present(modalNav, animated: false)
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        modalVC.loadViewIfNeeded()
        modalVC.viewWillAppear(false)
        modalVC.viewDidAppear(false)
        precondition(modalVC.presentingViewController != nil || modalVC.navigationController?.presentingViewController != nil, "modal sheet must be presented modally")
        precondition(modalVC.overrideUserInterfaceStyle == .dark, "modal controller itself must adopt dark theme")
        precondition(approx(rgb(modalVC.view.tintColor), rgb(MobileViewTreeHost.color(hex: "#FF00FF"))), "modal controller view must adopt modal accent tint")
        precondition(!approx(rgb(window.tintColor), rgb(MobileViewTreeHost.color(hex: "#FF00FF"))), "modal sheet themed screen must NOT clobber window.tintColor")
        precondition(approx(rgb(window.tintColor), rgb(hostTint)), "modal sheet must leave window.tintColor unchanged")
    }
}
`

const formControlsChecks = `
struct FormControlFixtures: Decodable {
    let number: MobileReply
    let secure: MobileReply
    let customSecure: MobileReply
    let slider: MobileReply
    let progressInitial: MobileReply
    let progressAdvanced: MobileReply
    let progressRender: String
    let hello: MobileReply
    let downgradedHello: MobileReply
    let helloWithoutDrafts: MobileReply
    let validation: MobileReply
    let rejectedComplete: MobileReply
    let unknownAction: MobileReply
    let unknownComplete: MobileReply
    let successfulAction: MobileReply
}
@main
enum FormControlsChecks {
    static func main() throws {
        let path = CommandLine.arguments[1]
        let data = try Data(contentsOf: URL(fileURLWithPath: path))
        let decoder = JSONDecoder()
        let fixtures = try decoder.decode(FormControlFixtures.self, from: data)
        let numberScreen = fixtures.number.screen!
        precondition(numberScreen.route == "/gallery/number")
        let numberFields = numberScreen.form!.fields
        precondition(numberFields.count == 2)
        let offsetField = numberFields[0]
        precondition(offsetField.key == "offset" && offsetField.kind == "number")
        precondition(offsetField.number == MobileNumberRange(min: -10.5, max: 10.5))
        precondition(offsetField.number?.keyboardStyle == .numbersAndPunctuation, "negative ranges must allow entering minus")
        let refNumberField = numberFields[1]
        precondition(refNumberField.disabled == true && refNumberField.value == "0")
        precondition(refNumberField.number == MobileNumberRange(min: 0, max: 0))
        precondition(refNumberField.number?.keyboardStyle == .numberPad)
        let decRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":100}"#.utf8))
        precondition(decRange.keyboardStyle == .decimalPad)
        let french = Locale(identifier: "fr_FR")
        let english = Locale(identifier: "en_US")
        precondition(MobileNumberRange.wireValue("1,5", locale: french) == "1.5")
        precondition(MobileNumberRange.wireValue("-1,5", locale: french) == "-1.5")
        precondition(MobileNumberRange.wireValue("1.5", locale: french) == "1.5")
        precondition(MobileNumberRange.wireValue("1,5", locale: english) == "1,5")
        precondition(MobileNumberRange.wireValue("1.234,5", locale: french) == "1.234,5")
        precondition(MobileNumberRange.wireValue("1,", locale: french) == "1,")
        precondition(MobileNumberRange.wireValue("1,5,9", locale: french) == "1,5,9")
        precondition(MobileNumberRange.wireValue("1,50", locale: french) == "1.50")
        precondition(MobileNumberRange.wireValue("1,5\n", locale: french) == "1,5\n")
        let fracStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":10,"step":0.5}"#.utf8))
        precondition(fracStepRange.keyboardStyle == .decimalPad)
        let intStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":0,"max":100,"step":1}"#.utf8))
        precondition(intStepRange.keyboardStyle == .numberPad)
        let negIntStepRange = try decoder.decode(MobileNumberRange.self, from: Data(#"{"min":-5,"max":5,"step":1}"#.utf8))
        precondition(negIntStepRange.keyboardStyle == .numbersAndPunctuation)
        let secureScreen = fixtures.secure.screen!
        precondition(secureScreen.route == "/gallery/secure-text")
        let secureFields = secureScreen.form!.fields
        precondition(secureFields.count == 2)
        precondition(secureFields[0].isSecureText && secureFields[0].required == true && secureFields[0].value.isEmpty)
        precondition(fixtures.secure.editor?.baseline["sample"] == nil, "Go baseline omits secure fields")
        let customFields = fixtures.customSecure.screen!.form!.fields
        precondition(customFields[0].isSecureText && customFields[0].readOnly != true && customFields[0].disabled != true)
        precondition(customFields[1].isSecureText && customFields[1].isReadOnly)
        precondition(customFields[2].isSecureText && customFields[2].disabled == true)
        var secureStore = MobileSecureFieldStore()
        secureStore.register(fields: customFields)
        precondition(secureStore.isMasked(for: "token") && secureStore.value(for: "token").isEmpty)
        secureStore.setValue("blue kite", for: "token")
        secureStore.setValue("should-not-write", for: "readonly")
        secureStore.setValue("should-not-write", for: "disabled")
        precondition(secureStore.value(for: "token") == "blue kite")
        precondition(secureStore.value(for: "readonly").isEmpty, "read-only secure field refuses edits")
        precondition(secureStore.value(for: "disabled").isEmpty, "disabled secure field refuses edits")
        let draftCandidate = ["token": "blue kite", "readonly": "x", "disabled": "y", "note": "Keep me"]
        let filteredDraft = secureStore.stripSecure(from: draftCandidate)
        precondition(filteredDraft == ["note": "Keep me"], "secure fields must never enter drafts or checkpoints")
        precondition(secureStore.toggleMask(for: "token") == false)
        precondition(secureStore.isMasked(for: "token") == false)
        precondition(secureStore.toggleMask(for: "readonly") == true, "read-only secure field cannot reveal")
        precondition(secureStore.toggleMask(for: "disabled") == true, "disabled secure field cannot reveal")
        secureStore.remaskAll()
        precondition(secureStore.isMasked(for: "token") == true)
        precondition(secureStore.value(for: "token") == "blue kite", "re-mask preserves volatile value while screen stays active")
        _ = secureStore.toggleMask(for: "token")
        let snapshot = secureStore.snapshotForAction()
        let submitted = secureStore.actionValues(merging: ["note": "Updated", "token": "stale"], snapshot: snapshot)
        precondition(submitted == ["note": "Updated", "token": "blue kite"])
        let cleared = secureStore.clearAccepted(snapshot)
        precondition(cleared == ["token"])
        precondition(secureStore.value(for: "token").isEmpty && secureStore.isMasked(for: "token"))
        secureStore.setValue("first secret", for: "token")
        let firstSnapshot = secureStore.snapshotForAction()
        secureStore.setValue("second secret", for: "token")
        precondition(secureStore.clearAccepted(firstSnapshot).isEmpty)
        precondition(secureStore.value(for: "token") == "second secret")
        let precomposed = "\u{00E9}"
        let decomposed = "e\u{0301}"
        precondition(precomposed == decomposed && !precomposed.utf8.elementsEqual(decomposed.utf8))
        secureStore.setValue(precomposed, for: "token")
        let older = secureStore.snapshotForAction()
        secureStore.setValue(decomposed, for: "token")
        let current = secureStore.snapshotForAction()
        let submittedBytes = secureStore.actionValues(merging: [:], snapshot: current)["token"]!.utf8
        precondition(submittedBytes.elementsEqual(decomposed.utf8), "the action must receive the precise bytes last entered")
        precondition(secureStore.clearAccepted(older).isEmpty, "accepting older bytes must preserve the newer edit")
        var mismatched = current
        mismatched["token"]?.value = precomposed
        precondition(secureStore.clearAccepted(mismatched).isEmpty, "matching revisions must still compare bytes")
        for reply in [fixtures.validation, fixtures.rejectedComplete] where reply.acceptsSecureSubmission {
            _ = secureStore.clearAccepted(current)
        }
        precondition(secureStore.value(for: "token").utf8.elementsEqual(decomposed.utf8), "validation rejection must preserve the entered secret")
        for reply in [fixtures.unknownAction, fixtures.unknownComplete] {
            precondition(reply.acceptsSecureSubmission, "an admitted unknown outcome consumes the submitted secret")
            var unchanged = secureStore
            _ = unchanged.toggleMask(for: "token")
            precondition(unchanged.clearAccepted(current) == ["token"])
            precondition(unchanged.value(for: "token").isEmpty && unchanged.isMasked(for: "token"))
            precondition(unchanged.clearAccepted(current).isEmpty, "completion must tolerate prior clearing")
            var edited = secureStore
            edited.setValue(precomposed, for: "token")
            precondition(edited.clearAccepted(current).isEmpty)
            precondition(edited.value(for: "token").utf8.elementsEqual(precomposed.utf8))
        }
        let unconfirmed = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"error":{"code":"unknown","message":"Unconfirmed"}}"#.utf8))
        precondition(!unconfirmed.acceptsSecureSubmission)
        precondition(fixtures.successfulAction.acceptsSecureSubmission)
        _ = secureStore.toggleMask(for: "token")
        secureStore.clearAll()
        precondition(secureStore.value(for: "token").isEmpty && secureStore.isMasked(for: "token"))
        let sliderScreen = fixtures.slider.screen!
        precondition(sliderScreen.route == "/gallery/slider")
        let sliderFields = sliderScreen.form!.fields
        precondition(sliderFields.count == 2)
        let gainField = sliderFields[0]
        let gainRange = gainField.slider!
        precondition(gainField.kind == "slider" && gainField.value == "0")
        precondition(gainRange == MobileSliderRange(min: -12, max: 12, step: 3))
        precondition(sliderFields[1].disabled == true && sliderFields[1].value == "0")
        precondition(gainRange.snap(-100.0) == -12 && gainRange.format(gainRange.snap(-100.0)) == "-12")
        precondition(gainRange.snap(-10.6) == -12)
        precondition(gainRange.snap(-10.4) == -9)
        precondition(gainRange.snap(-0.0) == 0 && gainRange.format(gainRange.snap(-0.0)) == "0")
        precondition(gainRange.snap(1.4) == 0)
        precondition(gainRange.snap(1.6) == 3)
        precondition(gainRange.snap(12.0) == 12)
        precondition(gainRange.snap(99.0) == 12)
        precondition(gainRange.snap(.nan) == -12)
        precondition(gainRange.parse("-9") == -9)
        precondition(gainRange.parse("2") == 3)
        precondition(gainRange.parse("bad", fallback: 6) == 6)
        precondition(gainRange.incremented(from: 0) == 3)
        precondition(gainRange.incremented(from: 12) == 12)
        precondition(gainRange.decremented(from: 0) == -3)
        precondition(gainRange.decremented(from: -12) == -12)
        let wideRange = MobileSliderRange(min: -32768, max: 32767, step: 65535)
        precondition(wideRange.snap(-32768) == -32768)
        precondition(wideRange.snap(32767) == 32767)
        precondition(wideRange.incremented(from: -32768) == 32767)
        precondition(wideRange.decremented(from: 32767) == -32768)
        let initialProgress = fixtures.progressInitial.screen!.progress!
        let advancedProgress = fixtures.progressAdvanced.screen!.progress!
        precondition(initialProgress == MobileProgress(label: "Files copied", value: 0, max: 4))
        precondition(initialProgress.clampedFraction == 0.0 && initialProgress.percentage == 0)
        precondition(advancedProgress == MobileProgress(label: "Files copied", value: 1, max: 4))
        precondition(advancedProgress.clampedFraction == 0.25 && advancedProgress.percentage == 25)
        precondition(advancedProgress.accessibilityValueText == "25%, 1 of 4")
        let belowZero = MobileProgress(label: "Copy", value: -5, max: 4)
        precondition(belowZero.clampedValue == 0 && belowZero.clampedFraction == 0.0)
        let aboveMax = MobileProgress(label: "Copy", value: 9, max: 4)
        precondition(aboveMax.clampedValue == 4 && aboveMax.clampedFraction == 1.0 && aboveMax.percentage == 100)
        let extraFlag = try decoder.decode(MobileProgress.self, from: Data(#"{"label":"Copy","value":2,"max":4,"indeterminate":true}"#.utf8))
        precondition(extraFlag.accessibilityValueText == "50%, 2 of 4", "an extra wire key must not activate a spinner")
        let baseCaps = ["navigation/v1": "available", "editor/v1": "available", "drafts/v1": "available",
            "number-field/v1": "available", "secure-text-field/v1": "available", "slider/v1": "available", "progress/v1": "available", "lifecycle/v1": "available"]
        var negotiation = MobileHelloNegotiation(capabilities: baseCaps, operations: ["network/v1": ["status"]])
        precondition(negotiation.helloPayload()["operations"] != nil)
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender, capabilities: fixtures.hello.acceptedCapabilities(negotiation)!) != nil)
        precondition(fixtures.helloWithoutDrafts.acceptedCapabilities(negotiation)?["drafts/v1"] == "unavailable")
        for rejected in ["number-field/v1", "secure-text-field/v1", "slider/v1", "progress/v1", "lifecycle/v1"] {
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "should downgrade \(rejected)")
            precondition(negotiation.capabilities[rejected] == nil)
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"\(rejected)\""), "must not repeat downgrade for \(rejected)")
        }
        precondition(negotiation.capabilities["navigation/v1"] == "available" && negotiation.capabilities["editor/v1"] == "available")
        precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"navigation/v1\""), "must never downgrade required capabilities")
        var progressDowngrade = MobileHelloNegotiation(capabilities: baseCaps, operations: [:])
        precondition(progressDowngrade.downgradeForErrorMessage("nativeui: invalid capability \"progress/v1\""))
        let accepted = fixtures.downgradedHello.acceptedCapabilities(progressDowngrade)!
        precondition(accepted["slider/v1"] == "available", "unrelated capabilities survive the retry")
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender, capabilities: accepted) == nil, "preflight must refuse the route that Go refuses after hello drops progress/v1")
        let legacyHello = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"connection":"legacy"}"#.utf8))
        let legacyAccepted = legacyHello.acceptedCapabilities(progressDowngrade)!
        precondition(MobileResponse.routeScreen(from: fixtures.progressRender, capabilities: legacyAccepted) == nil)
        var legacyCommand = MobileHelloNegotiation(capabilities: baseCaps, operations: ["network/v1": ["status"]])
        precondition(legacyCommand.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacyCommand.helloPayload()["operations"] == nil)
        for dropped in MobileHelloNegotiation.downgradableCapabilities {
            precondition(legacyCommand.capabilities[dropped] == nil)
        }
        precondition(!legacyCommand.downgrade(commandError: "nativeui: invalid command"), "invalid command fallback runs at most once")
        let comboOpts = [MobileOption(value: "proj-alpha", label: "Alpha Roadmap", disabled: nil),
            MobileOption(value: "proj-beta", label: "Beta Launch", disabled: nil), MobileOption(value: "ops-infra", label: "Infrastructure", disabled: true), ]
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "").count == 3)
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "  ").count == 3)
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "ROAD").map(\.value) == ["proj-alpha"])
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "OPS-INFRA").map(\.value) == ["ops-infra"])
        precondition(MobileComboboxFilter.filter(options: comboOpts, query: "missing").isEmpty)
    }
}
`

const secureSettlementPreflightChecks = `
import UIKit
private final class FormBackend {
    enum Outcome: CaseIterable {
        case rejected, unknown, edited, lostReply
    }
    let outcome: Outcome
    private let lock = NSLock()
    private let actionReply = DispatchSemaphore(value: 0)
    private var submitted: String?
    private var completed = false
    init(_ outcome: Outcome) { self.outcome = outcome }
    var token: String? { lock.withLock { submitted } }
    var readOutcome: Bool { lock.withLock { completed } }
    func finishAction() { actionReply.signal() }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "action":
            lock.withLock { submitted = (request["values"] as? [String: String])?["token"] }
            precondition(actionReply.wait(timeout: .now() + 5) == .success)
            if outcome == .rejected { return #"{"version":1,"error":{"code":"validation","message":"Choose an allowed value."}}"# }
            if outcome == .lostReply { throw URLError(.networkConnectionLost) }
            return #"{"version":1,"response":{"version":1},"error":{"code":"unknown","message":"The outcome is unconfirmed."}}"#
        case "complete":
            lock.withLock { completed = true }
            return #"{"version":1,"response":{"version":1},"error":{"code":"unknown","message":"The outcome is unconfirmed."}}"#
        default:
            return #"{"version":1}"#
        }
    }
}
private final class ProgressBackend {
    private let lock = NSLock()
    private var watching: [String] = []
    private var opened = 0
    private var closed = false
    let failsOpen: Bool
    let deliverOldWatch = DispatchSemaphore(value: 0)
    let deliverNewInstance = DispatchSemaphore(value: 0)
    var watchedInstances: [String] { lock.withLock { watching } }
    init(failsOpen: Bool = false) { self.failsOpen = failsOpen }
    var openAttempts: Int { lock.withLock { opened } }
    var isOpening: Bool { openAttempts > 0 }
    var retiredOldInstance: Bool { lock.withLock { closed } }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "watch":
            let instance = request["instance"] as! String
            let first = lock.withLock {
                watching.append(instance)
                return watching.count == 1
            }
            if failsOpen { return #"{"version":1,"changed":true,"dataVersion":"stale"}"# }
            if first {
                precondition(deliverOldWatch.wait(timeout: .now() + 10) == .success)
                return #"{"version":1,"changed":true,"dataVersion":"stale"}"#
            }
            throw URLError(.networkConnectionLost)
        case "action", "complete":
            return #"{"version":1,"revision":0,"response":{"version":1}}"#
        case "open":
            lock.withLock { opened += 1 }
            if failsOpen { return #"{"version":1,"error":{"code":"busy","message":"Too many open screens."}}"# }
            precondition(deliverNewInstance.wait(timeout: .now() + 10) == .success)
            return #"{"version":1,"instance":"new","screen":{"route":"/progress","title":"New progress","progress":{"label":"Copy","value":2,"max":4},"live":{"version":"two"}}}"#
        case "close":
            lock.withLock { closed = request["instance"] as? String == "old" }
            fallthrough
        default:
            return #"{"version":1}"#
        }
    }
}
private final class NumberBackend {
    private let lock = NSLock()
    private var stored: [String: String] = [:]
    func amount(for command: String) -> String? { lock.withLock { stored[command] } }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as! String
        let amount = (request["values"] as? [String: String])?["amount"]
        lock.withLock { stored[kind] = amount }
        if kind == "complete" || kind == "action" && amount == "1.5" { return #"{"version":1,"revision":0,"response":{"version":1}}"# }
        return #"{"version":1,"error":{"code":"validation","message":"Enter a decimal number."}}"#
    }
}
@main
enum FormSettlementChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }
    static func secureControl(in view: UIView) -> MobileSecureTextControl? {
        if let match = view as? MobileSecureTextControl { return match }
        return view.subviews.lazy.compactMap { secureControl(in: $0) }.first
    }
    static func enter(_ value: String, in control: MobileSecureTextControl) {
        control.inputField.text = value
        let action = control.inputField.actions(forTarget: control, forControlEvent: .editingChanged)!.first!
        _ = control.perform(NSSelectorFromString(action))
    }
    static func numberControl(in view: UIView) -> MobileNumberTextField? {
        if let match = view as? MobileNumberTextField { return match }
        return view.subviews.lazy.compactMap { numberControl(in: $0) }.first
    }
    static func checkNumberDraft() throws {
        let wire = NumberBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/number" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"number","screen":{"route":"/number","title":"Amount",
             "form":{"fields":[{"key":"amount","label":"Amount","kind":"number","value":"","number":{"min":0,"max":5}}]},
             "actions":[{"id":"save","label":"Save","primary":true,"commit":true},{"id":"preview","label":"Preview"}]}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        let control = numberControl(in: controller.view)!
        control.text = "1,5"
        controller.checkpointForBackground { _ in }
        wait("Checkpoint did not keep the entered decimal separator") { wire.amount(for: "checkpoint") == "1,5" }
        control.text = "1.234,5"
        controller.perform("save")
        wait("Malformed text did not reach Go unchanged") { wire.amount(for: "action") == "1.234,5" }
        wait("The rejected action did not return to editing") { !controller.navigationBlocked }
        control.text = "1,5"
        controller.perform("preview", numberLocale: Locale(identifier: "fr_FR"))
        wait("The preview did not settle") { wire.amount(for: "complete") != nil }
        precondition(wire.amount(for: "action") == "1.5", "The handler must receive the canonical value")
        precondition(wire.amount(for: "complete") == "1,5", "A non-committing preview must settle with the raw draft")
    }
    static func checkProgressWatchReplacement() throws {
        let wire = ProgressBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/progress" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"old","screen":{"route":"/progress","title":"Old progress",
             "progress":{"label":"Copy","value":1,"max":4},"live":{"version":"one"},
             "actions":[{"id":"advance","label":"Advance","primary":true}]}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("Original watch did not start") { wire.watchedInstances == ["old"] }
        controller.perform("advance")
        wait("Action did not open replacement progress") { wire.isOpening }
        controller.startProgressWatch(applicationActive: true)
        wire.deliverNewInstance.signal()
        wait("The replacement was not installed") { wire.retiredOldInstance && controller.title == "New progress" }
        controller.startProgressWatch(applicationActive: true)
        wire.deliverOldWatch.signal()
        wait("A late old watch prevented watching the replacement") { wire.watchedInstances.count >= 2 }
        precondition(wire.watchedInstances == ["old", "new"], "A watch restarted on the retiring instance")
    }
    static func checkFailedProgressWatch() throws {
        let wire = ProgressBackend(failsOpen: true)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/progress" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: wire.command))
        let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"old","screen":{"route":"/progress","title":"Progress",
             "progress":{"label":"Copy","value":1,"max":4},"live":{"version":"one"}}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        func findStatus(in view: UIView) -> UILabel? {
            if let label = view as? UILabel, label.accessibilityIdentifier == "native.status" { return label }
            return view.subviews.lazy.compactMap { findStatus(in: $0) }.first
        }
        let status = findStatus(in: controller.view)!
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("The failed progress refresh was not reported") { status.text == "Progress could not be refreshed." }
        controller.startProgressWatch(applicationActive: true)
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        precondition(wire.openAttempts == 1 && wire.watchedInstances == ["old"], "A failed reopen must pause the old watch")
    }
    static func main() throws {
        try checkNumberDraft()
        try checkProgressWatchReplacement()
        try checkFailedProgressWatch()
        for outcome in FormBackend.Outcome.allCases {
            let wire = FormBackend(outcome)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/editor" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: wire.command))
            let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"editor","screen":{"route":"/editor","title":"Editor",
                "form":{"fields":[{"key":"token","label":"Token","kind":"secure-text","value":""}]},
                "actions":[{"id":"save","label":"Save","primary":true,"commit":true}]}}
                """#.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            controller.loadViewIfNeeded()
            let control = secureControl(in: controller.view)!
            let secret = "e\u{0301}"
            enter(secret, in: control)
            controller.perform("save")
            wait("Action did not reach the backend") { wire.token != nil }
            precondition(wire.token?.utf8.elementsEqual(secret.utf8) == true, "Action did not send the entered bytes")
            let laterEdit = "\u{00E9}"
            if outcome == .edited { enter(laterEdit, in: control) }
            wire.finishAction()
            if outcome == .rejected {
                wait("A rejected action did not return to editing") { !controller.navigationBlocked }
                precondition(control.inputField.text?.utf8.elementsEqual(secret.utf8) == true)
                precondition(!wire.readOutcome)
            } else {
                wait("An admitted unknown outcome did not settle") { wire.readOutcome && controller.hasUncertainEditor }
                let expected = outcome == .edited ? laterEdit : ""
                precondition(control.inputField.text?.utf8.elementsEqual(expected.utf8) == true, "Settlement must clear the submitted revision and keep later edits")
            }
        }
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" }, render: { route, _ in
                if route == "/draft" { return #"{"version":1,"screen":{"route":"/draft","title":"Draft","requires":[{"capability":"drafts/v1"}]}}"# }
                return #"{"version":1,"screen":{"route":"/progress","title":"Progress","requires":[{"capability":"progress/v1"}]}}"#
            }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                let hello = request["hello"] as! [String: Any]
                let capabilities = hello["capabilities"] as! [String: String]
                if capabilities["progress/v1"] != nil { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"progress/v1\""}}"# }
                precondition(capabilities["drafts/v1"] == "available")
                return #"{"version":1,"connection":"accepted","contract":{"capabilities":{"navigation/v1":"available","editor/v1":"available","drafts/v1":"unavailable"}}}"#
            }))
        precondition(host.routeScreen("/progress", duringStartup: true) != nil)
        precondition(host.routeScreen("/draft", duringStartup: true) != nil)
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.connection == "accepted" { connected = true }
        }
        wait("Legacy hello did not settle") { connected }
        precondition(host.routeScreen("/progress") == nil)
        precondition(host.routeScreen("/draft") == nil)
    }
}
`

const formControlsThemeMain = `
final class ThemeControlsApplication: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = ThemeControlsScene.self
        return configuration
    }
}
final class ThemeControlsScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let window = UIWindow(windowScene: scene as! UIWindowScene)
        self.window = window
        RunLoop.main.perform {
            do {
                try exerciseUIKitFormAndProgressControls(window: window)
                exit(EXIT_SUCCESS)
            } catch {
                FileHandle.standardError.write(Data(("\(error)\n").utf8))
                exit(EXIT_FAILURE)
            }
        }
    }
}
@main
enum FormControlsThemeMain {
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(ThemeControlsApplication.self)) }
}
`

const formControlsRuntimeChecks = `
import UIKit
final class StreamApplication: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = StreamScene.self
        return configuration
    }
}
final class StreamScene: UIResponder, UIWindowSceneDelegate {
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        RunLoop.main.perform {
            FormControlsRuntimeChecks.run(window: UIWindow(windowScene: scene as! UIWindowScene))
            exit(EXIT_SUCCESS)
        }
    }
}
@main
enum FormControlsRuntimeChecks {
    static func expect(_ condition: Bool, _ message: String) {
        guard condition else {
            FileHandle.standardError.write(Data((message + "\n").utf8))
            exit(EXIT_FAILURE)
        }
    }
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        expect(ready(), message)
    }
    static func control<T: UIView>(in view: UIView, matching predicate: @escaping (T) -> Bool = { _ in true }) -> T? {
        if let match = view as? T, predicate(match) { return match }
        return view.subviews.lazy.compactMap { control(in: $0, matching: predicate) }.first
    }
    static func send(_ fields: [String: Any], to host: MobileHost) -> MobileReply {
        var reply: MobileReply?
        host.command(fields) { reply = try! $0.get() }
        wait("The runtime did not reply to \(fields["kind"] ?? "")") { reply != nil }
        return reply!
    }
    static func open(_ host: MobileHost) -> NativeScreenController {
        let reply = send(["kind": "open", "route": "/controls"], to: host)
        expect(reply.error == nil, "The runtime refused the screen")
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        return controller
    }
    static func checkNumber(_ host: MobileHost) {
        expect(Locale.current.decimalSeparator == ",", "The test requires a comma-decimal locale")
        let controller = open(host)
        let field: MobileNumberTextField = control(in: controller.view)!
        field.text = "1,5"
        var checkpointed = false
        controller.checkpointForBackground { checkpointed = $0 }
        wait("The runtime did not checkpoint the draft") { checkpointed }
        var settled = false
        host.navigationChanged = { settled = true }
        controller.perform("preview")
        wait("The preview did not complete") { settled }
        expect(field.text == "1,5", "Preview changed the control text")
        let reopened = open(host)
        let restored: MobileNumberTextField = control(in: reopened.view)!
        expect(restored.text == "1,5", "Preview rewrote the stored draft as \(restored.text ?? "")")
        checkServiceReplay(host, field: restored)
        let editing = open(host)
        let editingField: MobileNumberTextField = control(in: editing.view)!
        editingField.text = "1.234,5"
        editing.perform("save")
        wait("Malformed text did not return to editing") { !editing.navigationBlocked }
        let invalid = open(host)
        let invalidField: MobileNumberTextField = control(in: invalid.view)!
        expect(invalidField.text == "1.234,5", "Validation changed the draft")
        invalidField.text = "1,5"
        settled = false
        invalid.perform("save")
        wait("The save did not complete") { settled }
        expect(invalidField.text == "1.5", "The confirmed save did not update the buffer")
        let afterSave: MobileNumberTextField = control(in: open(host).view)!
        expect(afterSave.text == "1.5", "Reopening did not show the saved value")
    }
    static func checkServiceReplay(_ host: MobileHost, field: MobileNumberTextField) {
        let opened = send(["kind": "open", "route": "/controls"], to: host)
        let instance = opened.instance!
        var action: [String: Any] = ["kind": "action", "instance": instance, "requestId": "link", "action": "link", "revision": 1, "values": ["amount": field.wireValue()], "draftNumbers": ["amount": field.text!], ]
        expect(send(action, to: host).error == nil, "The runtime refused the link action")
        action["kind"] = "complete"
        let admitted = send(action, to: host)
        expect(admitted.error == nil && admitted.serviceId != nil, "The service was not admitted")
        var result: [String: Any] = ["kind": "service-result", "instance": instance, "requestId": "link-result", "revision": 2,
            "serviceId": admitted.serviceId!, "serviceResult": MobileServiceResult(status: "completed").wire, "values": ["amount": field.wireValue()], "draftNumbers": ["amount": field.text!], ]
        expect(send(result, to: host).response?.announcement == "Link opened", "The service did not complete")
        expect(send(result, to: host).response?.announcement == "Link opened", "The exact replay lost the service outcome")
        result.removeValue(forKey: "draftNumbers")
        let conflict = send(result, to: host)
        let completed = send(["kind": "complete", "instance": instance, "requestId": "link-result", "revision": 2], to: host)
        expect(completed.editor?.values["amount"] == "1,5", "The service replay rewrote the entered draft")
        expect(conflict.error?.code == "conflict", "The service replay accepted changed draft input")
        expect(send(["kind": "close", "instance": instance], to: host).error == nil, "The settled editor did not close")
        let restored: MobileNumberTextField = control(in: open(host).view)!
        expect(restored.text == "1,5", "The reopened field lost the entered draft after a service replay")
    }
    static func checkProgress(_ host: MobileHost, busyReplies: () -> Int) {
        let controller = open(host)
        let status = control(in: controller.view) { (label: UILabel) in label.accessibilityIdentifier == "native.status" }!
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("A busy progress reopen did not pause live reads") { status.text == "Progress could not be refreshed." }
        controller.startProgressWatch(applicationActive: true)
        controller.viewWillDisappear(false)
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        wait("Reactivation did not retry the failed open") { busyReplies() == 2 }
        expect(controller.title == "Copy", "The displayed progress screen was lost")
    }
    static func checkStream(_ host: MobileHost, window: UIWindow) {
        let controller = open(host)
        window.addSubview(controller.view)
        defer { controller.view.removeFromSuperview() }
        expect(controller.view.window === window, "The picker source must be attached")
        controller.perform("pick")
        expect(controller.navigationBlocked, "The action was not dispatched")
        host.active = false
        host.active = true
        wait("The stale stream did not settle") { !controller.navigationBlocked }
        expect(controller.presentedViewController == nil && !host.foreground.isActive, "The picker remained active")
    }
    static func checkDialog(_ host: MobileHost, window: UIWindow, watches: () -> Int) {
        let controller = open(host)
        window.rootViewController = controller
        window.makeKeyAndVisible()
        wait("The app did not become active, state \(UIApplication.shared.applicationState.rawValue)") { UIApplication.shared.applicationState == .active }
        controller.viewDidAppear(false)
        wait("A live screen must read") { watches() > 1 }
        controller.present(UIViewController(), animated: false)
        wait("The dialog did not open") { controller.presentedViewController != nil }
        RunLoop.main.run(until: Date().addingTimeInterval(1))
        let during = watches()
        RunLoop.main.run(until: Date().addingTimeInterval(1))
        expect(watches() == during, "Live reads must wait for the dialog")
        controller.dismiss(animated: false)
        wait("Live reads must go on after the dialog closes") { watches() > during + 1 }
    }
    static func status(_ controller: UIViewController) -> String? {
        (control(in: controller.view) { (label: UILabel) in label.accessibilityIdentifier == "native.status" })?.text
    }
    static func refuse(_ action: String, on controller: NativeScreenController, status expected: String, spoken: String?) {
        var heard: [String] = []
        controller.announceFailure = { heard.append($0) }
        controller.perform(action)
        expect(controller.navigationBlocked, "\(action) was not dispatched")
        wait("\(action) did not settle") { !controller.navigationBlocked }
        expect(status(controller) == expected, "The status after \(action) is \(status(controller) ?? "missing")")
        expect(heard == (spoken.map { [$0] } ?? []), "VoiceOver heard \(heard) after \(action)")
    }
    static func show(_ controller: NativeScreenController, in window: UIWindow) {
        window.rootViewController = UINavigationController(rootViewController: controller)
        window.makeKeyAndVisible()
        wait("The app did not become active") { UIApplication.shared.applicationState == .active }
        window.layoutIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.02))
    }
    static func checkTargets(_ window: UIWindow, kind: String, retaining: Bool?) {
        let lock = NSLock()
        var writes: [String] = []
        var receipts: [String] = []
        var opens = 0
        let succeeds = kind == "replace" && retaining == true
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let command = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                switch command["kind"] as? String {
                case "hello":
                    let flag = retaining.map { #""retainingOpen":\#($0),"# } ?? ""
                    return #"{"version":1,\#(flag)"connection":"c","contract":{"capabilities":{"navigation/v1":"available"},"operations":{"navigation/v1":["deferred-open","replace"]}}}"#
                case "action":
                    let values = command["values"] as! [String: String]
                    let target = values["row"] ?? values["_gfw_composer_edit"] ?? ""
                    lock.withLock { writes.append((command["action"] as! String) + ":" + target + ":" + (values["text"] ?? "")) }
                case "complete":
                    let id = command["requestId"] as! String
                    return #"{"version":1,"revision":0,"committed":true,"effectIds":{"navigation":"\#(id)"},"response":{"version":1,"navigation":{"kind":"\#(kind)","route":"/result"}}}"#
                case "open":
                    expect(command["instance"] as? String == (kind == "replace" ? "source" : nil), "Incorrect replacement source")
                    let retained = kind != "replace" && retaining == true
                    expect(command["retaining"] as? String == (retained ? "source" : nil), "Incorrect retained source for \(kind)")
                    lock.withLock { opens += 1 }
                    if succeeds { return #"{"version":1,"instance":"result","screen":{"route":"/result","title":"Result"}}"# }
                    return #"{"version":1,"error":{"code":"offline","message":"Offline."}}"#
                case "ack":
                    lock.withLock { receipts.append((command["receipt"] as! [String: String])["status"]!) }
                default: break
                }
                return #"{"version":1}"#
            }))
        let hello = MobileHelloNegotiation(capabilities: ["navigation/v1":"available"], operations: ["navigation/v1":["deferred-open", "replace"]])
        var connected = false
        host.connect(hello) { connected = (try? $0.get().connection) == "c" }
        wait("The host did not connect") { connected }
        let reply = try! JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"source","screen":{"route":"/items","title":"Items","actions":[{"id":"pin","label":"Pin","commit":true}],
            "list":{"rows":[{"id":"a","title":"A","destination":"","trailingActions":[{"id":"archive","label":"Archive"}]},
                            {"id":"b","title":"B","destination":"","trailingActions":[{"id":"archive","label":"Archive"}]}]},
            "composer":{"action":"send","valueKey":"text","multiline":\#(kind != "push")}}}
            """#.utf8))
        let source = NativeScreenController(reply.screen!, host: host, reply: reply)
        let nav = UINavigationController(rootViewController: UIViewController())
        window.rootViewController = nav
        window.makeKeyAndVisible()
        wait("The app did not become active") { UIApplication.shared.applicationState == .active }
        nav.pushViewController(source, animated: false)
        window.layoutIfNeeded()
        let bar: MobileComposerBar = control(in: source.view)!
        let send: UIButton = control(in: bar) { $0.accessibilityIdentifier == "native.composer.send" }!
        func acknowledge(_ count: Int) {
            wait("Missing \(kind) receipt for write \(count)") { lock.withLock { receipts.count == count } }
            if kind == "replace" && count < 5 {
                expect(lock.withLock { receipts.last == "cancelled" && opens == 0 }, "Replacement requested over an unrelated draft at write \(count)")
                expect(source.presentedViewController == nil, "A blocked replacement presented a destination")
            } else if succeeds {
                expect(lock.withLock { receipts.last == "completed" && opens == 1 }, "A completed composer submission did not replace")
                expect(nav.topViewController?.title == "Result" && nav.viewControllers.count == 2, "The replacement lost the parent")
            } else {
                expect(lock.withLock { receipts.last == "failed" }, "Incorrect failure receipt")
                wait("Missing \(kind) failure for write \(count)") { source.presentedViewController?.isBeingPresented == false }
                expect(source.presentedViewController?.title == "Saved, but couldn’t open", "Lost the write receipt")
                source.dismiss(animated: false)
                wait("The alert did not close") { source.presentedViewController == nil }
                source.leaveSavedSourceIfClean()
            }
            if count < 5 {
                expect(nav.topViewController === source && bar.currentSerializedText == "Draft", "Acknowledging \(kind) lost the draft")
            }
        }
        func blocked(_ action: String, _ target: [String: String]) {
            var repeated: Bool?
            source.perform(action, extraValues: target) { repeated = $0 }
            expect(repeated == false, "Repeated \(action) for \(target) after \(kind)")
        }
        bar.insertFromResult(MobileComposerInsert(text: "Draft", tokenLabel: nil, tint: nil))
        source.perform("pin")
        acknowledge(1)
        bar.clearText()
        bar.insertFromResult(MobileComposerInsert(text: "Draft", tokenLabel: nil, tint: nil))
        blocked("pin", [:])
        source.perform("archive", extraValues: ["row":"a"])
        acknowledge(2)
        blocked("archive", ["row":"a"])
        source.perform("archive", extraValues: ["row":"b"])
        acknowledge(3)
        blocked("archive", ["row":"a"])
        let edit = #"{"action":"send","valueKey":"text","multiline":\#(kind != "push"),"edit":{"id":"a","content":[{"text":"Draft"}]}}"#
        bar.update(try! JSONDecoder().decode(MobileComposer.self, from: Data(edit.utf8)))
        send.sendActions(for: .touchUpInside)
        acknowledge(4)
        expect(bar.editID == nil, "The submitted edit is still active")
        blocked("send", ["text":"Draft", "_gfw_composer_edit":"a"])
        send.sendActions(for: .touchUpInside)
        acknowledge(5)
        expect(bar.currentSerializedText.isEmpty && nav.topViewController !== source, "A clean source did not leave")
        expect(lock.withLock { writes } == ["pin::","archive:a:","archive:b:","send:a:Draft","send::Draft"], "Wrong write targets")
    }
    static func checkViewInput(_ window: UIWindow, failed: Bool) {
        let lock = NSLock()
        let release = DispatchSemaphore(value: 0)
        var opening = false
        var actions: [String] = [], receipts: [String] = [], closed: [String] = []
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let command = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                let first = lock.withLock { actions.count == 1 }
                switch command["kind"] as? String {
                case "action":
                    let value = (command["values"] as? [String: String])?["value"] ?? ""
                    lock.withLock { actions.append((command["action"] as! String) + ":" + value) }
                case "complete":
                    let kind = first && failed ? "push" : "replace"
                    let id = command["requestId"] as! String
                    return #"{"version":1,"revision":0,"committed":true,"effectIds":{"navigation":"\#(id)"},"response":{"version":1,"navigation":{"kind":"\#(kind)","route":"/result"}}}"#
                case "open":
                    if first {
                        lock.withLock { opening = true }
                        expect(release.wait(timeout: .now() + 5) == .success, "Destination was not released")
                        if failed { return #"{"version":1,"error":{"code":"offline","message":"Offline."}}"# }
                    }
                    return #"{"version":1,"instance":"\#(first ? "stale" : "result")","screen":{"route":"/result","title":"Result"}}"#
                case "ack":
                    lock.withLock { receipts.append((command["receipt"] as! [String: String])["status"]!) }
                case "close":
                    lock.withLock { closed.append(command["instance"] as! String) }
                default: break
                }
                return #"{"version":1}"#
            }))
        let reply = try! JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"source","screen":{"route":"/items","title":"Items","actions":[{"id":"pin","label":"Pin","commit":true}],
             "view":{"kind":"stack","children":[
               {"kind":"button","id":"pin-btn","label":"Pin","action":"pin"},
               {"kind":"text-input","id":"note","label":"Note","action":"send","changeAction":"draft"}
             ]}}}
            """#.utf8))
        let source = NativeScreenController(reply.screen!, host: host, reply: reply)
        let nav = UINavigationController(rootViewController: UIViewController())
        window.rootViewController = nav
        window.makeKeyAndVisible()
        wait("The app did not become active") { UIApplication.shared.applicationState == .active }
        nav.pushViewController(source, animated: false)
        let pinButton: UIButton = control(in: source.view) { $0.accessibilityIdentifier == "pin-btn" }!
        let input: MobileViewTextInput = control(in: source.view)!
        pinButton.sendActions(for: .primaryActionTriggered)
        wait("The destination did not start opening") { lock.withLock { opening } }
        input.field!.text = "Another note"
        input.field!.sendActions(for: .editingChanged)
        input.sendChange()
        release.signal()
        wait("The first navigation did not settle") { lock.withLock { !receipts.isEmpty } }
        if failed {
            wait("Missing saved alert") { source.presentedViewController?.isBeingPresented == false }
            expect(source.presentedViewController?.title == "Saved, but couldn’t open", "Lost the write confirmation")
            source.dismiss(animated: false)
            wait("Alert dismissal did not finish") { source.presentedViewController == nil }
            source.leaveSavedSourceIfClean()
        }
        expect(nav.topViewController === source && input.field?.text == "Another note" && input.dirty,
               "A discarded change lost its input after \(failed ? "acknowledgement" : "replacement")")
        wait("The unused screen was not retired") { lock.withLock { closed == (failed ? [] : ["stale"]) } }
        expect(lock.withLock { receipts == [failed ? "failed" : "cancelled"] && actions == ["pin:"] }, "Replayed a queued action")
        var repeated: Bool?
        source.perform("pin") { repeated = $0 }
        expect(repeated == false, "Typing in the view unlocked a saved toolbar action")
        input.submit()
        wait("The retained field could not submit") { lock.withLock { receipts.last == "completed" } }
        expect(!input.dirty && nav.topViewController?.title == "Result", "A submitted view field blocked replacement")
        expect(lock.withLock { actions == ["pin:", "send:Another note"] }, "Submitted a different value")
        if !failed { checkComposerHeaderInput(window) }
    }
    static func checkComposerHeaderInput(_ window: UIWindow) {
        let lock = NSLock()
        let release = DispatchSemaphore(value: 0)
        var actionStarted = false
        var receipts: [String] = []
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let command = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                switch command["kind"] as? String {
                case "action":
                    lock.withLock { actionStarted = true }
                    expect(release.wait(timeout: .now() + 5) == .success, "Header action was not released")
                case "complete":
                    let id = command["requestId"] as! String
                    return #"{"version":1,"revision":0,"committed":true,"effectIds":{"navigation":"\#(id)"},"response":{"version":1,"navigation":{"kind":"replace","route":"/result"}}}"#
                case "ack":
                    lock.withLock { receipts.append((command["receipt"] as! [String: String])["status"]!) }
                default: break
                }
                return #"{"version":1}"#
            }))
        let reply = try! JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"source","screen":{"route":"/chat","title":"Chat","text":"Chat",
             "actions":[{"id":"archive","label":"Archive","commit":true}],
             "composer":{"action":"send","multiline":true,"header":{"kind":"text-input","id":"hdr-note","label":"Header","action":"hdr_send","changeAction":"hdr_draft"}}}}
            """#.utf8))
        let source = NativeScreenController(reply.screen!, host: host, reply: reply)
        show(source, in: window)
        let nav = source.navigationController!
        let headerInput: MobileViewTextInput = control(in: source.view)!
        source.perform("archive")
        wait("Archive action did not start") { lock.withLock { actionStarted } }
        headerInput.field!.text = "Header note"
        headerInput.field!.sendActions(for: .editingChanged)
        headerInput.sendChange()
        release.signal()
        wait("Header replacement did not settle") { lock.withLock { !receipts.isEmpty } }
        expect(lock.withLock { receipts == ["cancelled"] } && nav.topViewController === source && headerInput.dirty && headerInput.field?.text == "Header note",
               "Busy composer header dropped unsent text on replace")

        // Pressing Return on a changeAction-only input must not mark already-sent text dirty.
        let changeOnly = MobileViewTextInput(multiline: false)
        let changeNode = try! JSONDecoder().decode(MobileViewNode.self, from: Data(#"{"kind":"text-input","id":"co","label":"Note","changeAction":"draft"}"#.utf8))
        changeOnly.configure(changeNode, label: "Note")
        var changedValues: [String] = []
        changeOnly.onChange = { changedValues.append($0) }
        changeOnly.field!.text = "abc"
        changeOnly.field!.sendActions(for: .editingChanged)
        changeOnly.sendChange()
        expect(!changeOnly.dirty && changedValues == ["abc"], "Change-only input did not send")
        changeOnly.submit()
        expect(!changeOnly.dirty && changedValues == ["abc"], "Return on change-only input marked sent text dirty")
    }
    static func checkLegacyWithoutDraft(_ window: UIWindow) {
        let model = try! JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/new","title":"Create","actions":[{"id":"save","label":"Save","commit":true}],
             "form":{"fields":[{"key":"name","kind":"text","label":"Name","value":"First"}]}}
            """#.utf8))
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in
                #"{"version":1,"navigation":{"kind":"replace","route":"/item"},"screen":{"route":"/item","title":"Item"}}"#
            }))
        let source = NativeScreenController(model, host: host)
        show(source, in: window)
        let nav = source.navigationController!
        let name: UITextField = control(in: source.view) { $0.accessibilityIdentifier == "native.field.name" }!
        name.text = "Saved name"
        name.sendActions(for: .editingChanged)
        var accepted: Bool?
        source.perform("save") { accepted = $0 }
        wait("Legacy draftless save did not settle") { accepted != nil }
        expect(accepted == true && nav.topViewController?.title == "Item" && nav.viewControllers.count == 1,
               "Legacy form without draft could not replace after saving")
    }
    static func checkLegacy(_ window: UIWindow, kind: String, interruption: String) {
        let key = "draft-" + UUID().uuidString
        defer { UserDefaults.standard.removeObject(forKey: key) }
        let model = try! JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/new","title":"Create","actions":[{"id":"save","label":"Save","commit":true}],
             "form":{"fields":[{"key":"name","kind":"text","label":"Name","value":"First"}],
             "draft":{"key":"\#(key)","changed":"Changed","restored":"Restored","backLabel":"Leave","title":"Keep?",
             "message":"Keep changes?","keepEditing":"Edit","keepDraft":"Keep","discard":"Discard"}}}
            """#.utf8))
        let release = DispatchSemaphore(value: 0)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in
                expect(release.wait(timeout: .now() + 5) == .success, "Dispatch was not released")
                return #"{"version":1,"clearDraft":true,"navigation":{"kind":"\#(kind)","route":"/private"},"screen":{"route":"/private","title":"Private","protection":{"lockRoute":"/lock"}}}"#
            }))
        let source = NativeScreenController(model, host: host)
        show(source, in: window)
        let nav = source.navigationController!
        let name: UITextField = control(in: source.view) { $0.accessibilityIdentifier == "native.field.name" }!
        func type(_ value: String) { name.text = value; name.sendActions(for: .editingChanged) }
        type("Sent")
        var accepted: Bool?
        source.perform("save") { accepted = $0 }
        switch interruption {
        case "resumed", "suspended":
            host.active = false
            host.foregroundGeneration += 1
            host.active = interruption == "resumed"
        case "covered": nav.pushViewController(UIViewController(), animated: false)
        case "newer": type("Unsent")
        case "shielded": host.privacyShielded = true
        default: break
        }
        release.signal()
        wait("Dispatch did not settle") { accepted != nil }
        expect(accepted == true, "Lost the confirmed legacy write")
        if interruption == "none" {
            if kind == "sheet" {
                wait("A current sheet did not open") { source.presentedViewController?.isBeingPresented == false }
                expect((source.presentedViewController as? UINavigationController)?.topViewController?.title == "Private", "Missing sheet")
                source.dismiss(animated: false)
            } else {
                expect(nav.topViewController?.title == "Private" && nav.viewControllers.count == (kind == "push" ? 2 : 1), "Missing current \(kind)")
            }
            return
        }
        expect(nav.viewControllers.first === source && nav.viewControllers.count == (interruption == "covered" ? 2 : 1)
               && source.presentedViewController == nil, "Legacy \(kind) exposed a destination after \(interruption)")
        if interruption == "newer" {
            expect(name.text == "Unsent" && (UserDefaults.standard.dictionary(forKey: key)?["name"] as? String) == "Unsent",
                   "A legacy success cleared a newer draft")
            return
        }
        host.active = true
        host.privacyShielded = false
        if interruption == "covered" { nav.popViewController(animated: false) }
        var repeated: Bool?
        source.perform("save") { repeated = $0 }
        expect(repeated == false, "A stale legacy \(kind) unlocked its confirmed write")
    }
    static func checkInterruptedPaste(_ window: UIWindow) {
        let lock = NSLock()
        var serviceStatuses: [String] = []
        var providerReads = 0
        let releaseFirst = DispatchSemaphore(value: 0)
        var firstActionStarted = false
        var actionRequestIDs: Set<String> = []
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                let req = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                switch req["kind"] as? String {
                case "action":
                    let id = req["requestId"] as! String
                    lock.withLock { actionRequestIDs.insert(id) }
                    if req["action"] as? String == "paste" {
                        lock.withLock { firstActionStarted = true }
                        expect(releaseFirst.wait(timeout: .now() + 10) == .success, "Paste action was not released")
                    }
                    return #"{"version":1,"revision":0,"response":{"version":1}}"#
                case "complete":
                    let id = req["requestId"] as! String
                    if lock.withLock({ actionRequestIDs.remove(id) != nil }) {
                        return #"{"version":1,"revision":0,"serviceId":"svc-\#(id)","response":{"version":1,"service":{"id":"composer_paste_image","clipboard":{"operation":"read-files"}}}}"#
                    }
                    return #"{"version":1,"revision":0,"response":{"version":1}}"#
                case "service-result":
                    let status = (req["serviceResult"] as? [String: Any])?["status"] as? String ?? ""
                    lock.withLock { serviceStatuses.append(status) }
                    return #"{"version":1,"revision":0,"response":{"version":1}}"#
                default:
                    return #"{"version":1,"revision":0,"response":{"version":1}}"#
                }
            }))
        let reply = try! JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"chat-paste","screen":{"route":"/chat","title":"Chat","text":"Chat",
             "actions":[{"id":"other","label":"Other"}],
             "composer":{"action":"send","multiline":true,"imagePaste":{"action":"paste"}}}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        show(controller, in: window)
        wait("Controller did not become ready for paste") { controller.canAcceptComposerImagePaste }
        let bar: MobileComposerBar = control(in: controller.view)!
        let input: ComposerTextView = control(in: bar) { $0.accessibilityIdentifier == "native.composer.input" }!
        let pngData = UIGraphicsImageRenderer(size: CGSize(width: 16, height: 16)).pngData { $0.fill(CGRect(x: 0, y: 0, width: 16, height: 16)) }
        let guardedProvider = NSItemProvider()
        guardedProvider.registerDataRepresentation(forTypeIdentifier: MobileComposerImagePaste.imageType, visibility: .all) { done in
            lock.withLock { providerReads += 1 }
            done(pngData, nil)
            return nil
        }
        input.paste(itemProviders: [guardedProvider])
        wait("Paste action did not start") { lock.withLock { firstActionStarted } }
        host.active = false
        host.foreground.backgroundClipboard()
        controller.suspendReads()
        releaseFirst.signal()
        wait("Interrupted paste did not cancel") { lock.withLock { serviceStatuses.count == 1 } }
        expect(lock.withLock { serviceStatuses == ["cancelled"] && providerReads == 0 }, "Interrupted paste consumed provider")
        host.active = true
        controller.perform("other")
        wait("Unrelated action did not settle") { lock.withLock { serviceStatuses.count == 2 } }
        expect(lock.withLock { serviceStatuses == ["cancelled", "cancelled"] && providerReads == 0 }, "Interrupted paste leaked provider")
    }
    static func checkRetainedDraft(_ host: MobileHost, window: UIWindow) {
        let controller = open(host)
        show(controller, in: window)
        let blocked = CommandLine.arguments[2] != "retained"
        let title: UITextField = control(in: controller.view) { $0.accessibilityIdentifier == "native.field.title" }!
        if blocked {
            title.text = "Unsent"
            title.sendActions(for: .editingChanged)
        }
        controller.perform("start")
        if blocked {
            wait("The service did not settle") { !controller.navigationBlocked }
            expect(status(controller)?.hasPrefix("Action saved. ") == true, "Lost the commit when navigation was blocked")
            expect(title.text == "Unsent" && controller.navigationItem.leftBarButtonItem != nil, "Lost the dirty editor")
        } else {
            wait("The conflicting editor was not refused") { controller.presentedViewController?.isBeingPresented == false }
            expect(controller.presentedViewController?.title == "Saved, but couldn’t open", "Missing continuation commit")
            controller.dismiss(animated: false)
            wait("The alert did not close") { controller.presentedViewController == nil && !controller.navigationBlocked }
        }
        var repeated: Bool?
        controller.perform("start") { repeated = $0 }
        expect(repeated == false, "An unchanged submission could repeat the write")
        title.text = "Next"
        title.sendActions(for: .editingChanged)
        var stored: Bool?
        controller.checkpointForBackground { stored = $0 }
        wait("The retained checkpoint did not settle") { stored != nil }
        expect(stored == true, "The source lost its draft after the conflict")
    }
    static func checkRefusedForm(_ host: MobileHost, window: UIWindow) {
        let past = "Choose a time in the future."
        let controller = open(host)
        show(controller, in: window)
        let title: UITextField = control(in: controller.view) { $0.accessibilityIdentifier == "native.field.title" }!
        title.text = "Past check"
        title.sendActions(for: .editingChanged)
        expect(title.becomeFirstResponder(), "The title did not take the focus")
        let scroll: UIScrollView = control(in: controller.view) { !($0 is UITextView) }!
        func visible(_ identifier: String) -> Bool {
            let found: UIView? = control(in: controller.view) { $0.accessibilityIdentifier == identifier }
            guard let found, !found.isHidden else { return false }
            return scroll.bounds.inset(by: scroll.adjustedContentInset).insetBy(dx: 0, dy: -0.5).contains(found.convert(found.bounds, to: scroll))
        }
        expect(!visible("native.field.remind_time.set"), "The time field must start out of view")
        refuse("past", on: controller, status: past, spoken: past)
        wait("The refused time and its error are not in view") { visible("native.field.remind_time.set") && visible("native.field.remind_time.error") }
        expect(title.text == "Past check" && title.isFirstResponder, "The refusal changed the text or the focus")
        let all = "Check the to-do.\nNote: Write less.\nReminder time: \(past)\nThe list is closed."
        refuse("mixed", on: controller, status: "Check the to-do.\nThe list is closed.", spoken: all)
        wait("The first field with an error is not in view") { visible("native.field.note") && visible("native.field.note.error") }
        expect(!visible("native.status"), "The message at the form's end must start out of view")
        refuse("plain", on: controller, status: "Can't reach the server.", spoken: "Can't reach the server.")
        wait("The message of a failure without a field is not in view") { visible("native.status") }
        controller.perform("ask")
        wait("The sheet did not open") { controller.presentedViewController?.isBeingPresented == false }
        let table: UITableView = control(in: controller.presentedViewController!.view)!
        table.delegate!.tableView!(table, didSelectRowAt: IndexPath(row: 0, section: 0))
        func answer() -> String? { table.dataSource!.tableView?(table, titleForFooterInSection: 0) ?? nil }
        wait("The refused sheet does not name the fields") { answer() == all }
    }
    static func checkRefusedList(_ host: MobileHost, window: UIWindow) {
        let controller = open(host)
        show(controller, in: window)
        let all = "Check the filters.\nDue: Choose a date."
        refuse("archive", on: controller, status: all, spoken: nil)
        wait("No alert explains the refusal") { controller.presentedViewController is UIAlertController }
        expect((controller.presentedViewController as! UIAlertController).message == all, "The alert shows another text")
    }
    static func main() {
        if ["stream", "dialog", "refused-form", "refused-list", "retained", "targets", "view-failed", "view-replace", "legacy", "paste"].contains(CommandLine.arguments[1]) {
            UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(StreamApplication.self))
        } else { run() }
    }
    static func run(window: UIWindow? = nil) {
        let pipe = NSLock()
        var failedOpens = 0
        var watches = 0
        let mode = CommandLine.arguments[1]
        if mode.hasPrefix("view-"), let window {
            UIView.setAnimationsEnabled(false)
            checkViewInput(window, failed: mode == "view-failed")
            return
        }
        if mode == "paste", let window {
            UIView.setAnimationsEnabled(false)
            checkInterruptedPaste(window)
            return
        }
        if mode == "legacy", let window {
            UIView.setAnimationsEnabled(false)
            for kind in ["replace", "push", "sheet"] {
                for interruption in ["resumed", "suspended", "shielded", "covered", "newer", "none"] {
                    checkLegacy(window, kind: kind, interruption: interruption)
                }
            }
            checkLegacyWithoutDraft(window)
            return
        }
        if mode == "targets", let window {
            UIView.setAnimationsEnabled(false)
            for kind in ["push", "sheet", "replace"] {
                checkTargets(window, kind: kind, retaining: kind == "sheet" ? false : nil)
                checkTargets(window, kind: kind, retaining: true)
            }
            return
        }
        let dialog = mode == "dialog"
        let refused = mode.hasPrefix("refused-")
        var dropActionReply = false
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/controls" }, render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                try pipe.withLock {
                    if wire.contains("\"watch\"") { watches += 1 }
                    FileHandle.standardOutput.write(Data((wire + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    if dropActionReply, let fields = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as? [String: Any], fields["kind"] as? String == "action" { throw URLError(.networkConnectionLost) }
                    if (try? JSONDecoder().decode(MobileReply.self, from: Data(reply.utf8)))?.error?.code == "busy" { failedOpens += 1 }
                    return reply
                }
            }))
        let capabilities = refused ? ["navigation/v1", "editor/v1", "presentation/v1"] : dialog ? ["view/v1", "navigation/v1", "editor/v1", "live/v1"] : window == nil ? ["number-field/v1", "navigation/v1", "editor/v1", "drafts/v1", "progress/v1", "live/v1", "open-url/v1"]
                                         : ["navigation/v1", "editor/v1", "files/v1"]
        var negotiation = MobileHelloNegotiation(capabilities: Dictionary(uniqueKeysWithValues: capabilities.map { ($0, "available") }), operations: window == nil || dialog || refused ? [:] : ["files/v1": ["stream"]])
        if mode == "retained" {
            negotiation = MobileHelloNegotiation(capabilities: ["navigation/v1":"available", "editor/v1":"available", "drafts/v1":"available", "deviceinfo/v1":"available"],
                                                operations: ["navigation/v1":["deferred-open", "replace"], "deviceinfo/v1":["info"]])
        }
        var connected = false
        host.connect(negotiation) { connected = (try? $0.get().connection) != nil }
        wait("The runtime did not negotiate capabilities") { connected }
        if CommandLine.arguments[1] == "number" { checkNumber(host) }
        else if let window, mode == "retained" { checkRetainedDraft(host, window: window) }
        else if let window, mode == "refused-form" { checkRefusedForm(host, window: window) }
        else if let window, refused { checkRefusedList(host, window: window) }
        else if let window, dialog { checkDialog(host, window: window) { pipe.withLock { watches } } }
        else if let window {
            checkStream(host, window: window)
            pipe.withLock { dropActionReply = true }
            checkStream(host, window: window)
        }
        else { checkProgress(host) { pipe.withLock { failedOpens } } }
    }
}
`

const listSectionsReorderChecks = `
@main
enum ListSectionsReorderChecks {
    struct Fixture: Decodable {
        let sectioned: String
        let sectionedUpdated: String
        let emptySections: String
        let reorder: String
        let reordered: String
        let singleReorder: String
    }
    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(Fixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let baseCaps: [String: String] = ["navigation/v1": "available", "editor/v1": "available", "lifecycle/v1": "available", "sectioned-list/v1": "available", "list-reorder/v1": "available", "network/v1": "available"]
        let baseOps: [String: [String]] = ["network/v1": ["status"]]
        var onlyReorderRejected = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(onlyReorderRejected.availableCapabilities.contains("sectioned-list/v1"))
        precondition(onlyReorderRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlyReorderRejected.downgradeForErrorMessage(#"nativeui: invalid capability "list-reorder/v1""#))
        precondition(!onlyReorderRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlyReorderRejected.availableCapabilities.contains("sectioned-list/v1"), "selective downgrade must keep accepted capabilities")
        precondition(onlyReorderRejected.availableCapabilities.contains("lifecycle/v1"))
        precondition(onlyReorderRejected.helloPayload()["operations"] != nil)
        precondition(!onlyReorderRejected.downgradeForErrorMessage(#"nativeui: invalid capability "list-reorder/v1""#), "same capability cannot downgrade twice")
        var onlySectionsRejected = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(onlySectionsRejected.downgradeForErrorMessage(#"nativeui: invalid capability "sectioned-list/v1""#))
        precondition(!onlySectionsRejected.availableCapabilities.contains("sectioned-list/v1"))
        precondition(onlySectionsRejected.availableCapabilities.contains("list-reorder/v1"))
        precondition(onlySectionsRejected.availableCapabilities.contains("lifecycle/v1"))
        var multiStep = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(multiStep.downgradeForErrorMessage(#"nativeui: invalid capability "sectioned-list/v1""#))
        precondition(multiStep.downgradeForErrorMessage(#"nativeui: invalid capability "list-reorder/v1""#))
        precondition(multiStep.downgradeForErrorMessage(#"nativeui: invalid capability "lifecycle/v1""#))
        precondition(!multiStep.availableCapabilities.contains("sectioned-list/v1"))
        precondition(!multiStep.availableCapabilities.contains("list-reorder/v1"))
        precondition(!multiStep.availableCapabilities.contains("lifecycle/v1"))
        precondition(multiStep.availableCapabilities.contains("navigation/v1"))
        precondition(!multiStep.downgradeForErrorMessage(#"nativeui: invalid capability "navigation/v1""#), "core capabilities must never be stripped")
        precondition(!multiStep.downgradeForErrorMessage(#"nativeui: invalid capability "unknown/v1""#))
        var legacyCommand = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        precondition(legacyCommand.downgrade(commandError: "nativeui: invalid command"))
        precondition(legacyCommand.helloPayload()["operations"] == nil)
        precondition(!legacyCommand.availableCapabilities.contains("lifecycle/v1"))
        precondition(!legacyCommand.availableCapabilities.contains("sectioned-list/v1"))
        precondition(!legacyCommand.availableCapabilities.contains("list-reorder/v1"))
        precondition(legacyCommand.availableCapabilities.contains("navigation/v1"))
        precondition(!legacyCommand.downgrade(commandError: "nativeui: invalid command"), "invalid command downgrade must not loop")
        let alternating: [[String: Any]] = (0..<10000).map { index in ["id": "row-\(index)", "title": "Row \(index)", "destination": "", "disabled": index.isMultiple(of: 2)] }
        let alternatingList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: ["rows": alternating, "reorderAction": "move", ]))
        precondition(!alternatingList.hasMovableRows)
        precondition(alternatingList.rows.indices.allSatisfy { !alternatingList.canMoveRow(at: $0) })
        let headerlessList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: ["sections": [
                ["id": "missing-header", "rows": [alternating[0]]], ["id": "null-header", "header": NSNull(), "rows": [alternating[1]]], ], ]))
        precondition(headerlessList.displaySectionCount == 2)
        for index in 0..<2 {
            precondition(headerlessList.visibleSection(at: index)?.header == nil)
            precondition(headerlessList.numberOfRows(inSection: index) == 1)
            precondition(headerlessList.row(section: index, row: 0)?.id == "row-\(index)")
        }
        var manySections: [[String: Any]] = [["id": "empty", "rows": []]]
        for (index, row) in alternating.enumerated() {
            manySections.append(["id": "section-\(index)", "header": "Section \(index)", "rows": [row]])
        }
        let largeSectionedList = try decoder.decode(MobileList.self, from: JSONSerialization.data(withJSONObject: ["sections": manySections, ]))
        precondition(largeSectionedList.displaySectionCount == alternating.count)
        let layoutStart = ProcessInfo.processInfo.systemUptime
        for index in alternating.indices {
            precondition(largeSectionedList.numberOfRows(inSection: index) == 1)
            precondition(largeSectionedList.visibleSection(at: index)?.id == "section-\(index)")
            precondition(largeSectionedList.row(section: index, row: 0)?.id == "row-\(index)")
        }
        let layoutDuration = ProcessInfo.processInfo.systemUptime - layoutStart
        if layoutDuration >= 3 { fatalError("10,000 section layout queries took \(layoutDuration) seconds with a 3-second limit") }
        let sectionedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.sectioned.utf8))
        let sectionedList = sectionedResp.screen!.list!
        precondition(sectionedList.isSectioned && !sectionedList.isEmpty)
        precondition(sectionedList.rows.isEmpty, "sectioned list raw rows:null must decode as empty array")
        precondition(sectionedList.sections?.count == 3)
        precondition(sectionedList.visibleSections.map(\.id) == ["todo", "done"], "empty section header must be omitted")
        precondition(sectionedList.visibleSections.map(\.header) == ["To do", "Done"])
        precondition(sectionedList.displaySectionCount == 2)
        precondition(sectionedList.numberOfRows(inSection: 0) == 2)
        precondition(sectionedList.numberOfRows(inSection: 1) == 2)
        precondition(sectionedList.numberOfRows(inSection: 2) == 0)
        precondition(sectionedList.visibleSection(at: 0)?.header == "To do")
        precondition(sectionedList.visibleSection(at: 1)?.header == "Done")
        precondition(sectionedList.visibleSection(at: 2) == nil)
        precondition(sectionedList.row(section: 0, row: 0)?.id == "budget")
        precondition(sectionedList.row(section: 0, row: 1)?.id == "agenda")
        precondition(sectionedList.row(section: 1, row: 0)?.id == "venue")
        precondition(sectionedList.row(section: 1, row: 1)?.id == "locked")
        precondition(sectionedList.row(section: 1, row: 1)?.disabled == true)
        precondition(sectionedList.row(id: "venue")?.destination == "/steps/pack")
        precondition(sectionedList.row(id: "budget")?.trailingActions?.first?.id == "mark-done")
        let locVenue = sectionedList.location(ofRowID: "venue")!
        precondition(locVenue.section == 1 && locVenue.row == 0)
        precondition(!sectionedList.supportsReorder && !sectionedList.hasMovableRows)
        var selection = MobileListSelectionState(sectionedList.selection)
        precondition(selection.selected == ["budget"])
        precondition(!selection.toggle(sectionedList.row(id: "locked")!, maximum: 2), "disabled row in section must not select")
        precondition(selection.toggle(sectionedList.row(id: "venue")!, maximum: 2))
        precondition(selection.wire == #"["budget","venue"]"#)
        precondition(!selection.toggle(sectionedList.row(id: "agenda")!, maximum: 2), "selection maximum must apply across sections")
        let updatedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.sectionedUpdated.utf8))
        let updatedList = updatedResp.screen!.list!
        precondition(updatedList.visibleSections.map(\.id) == ["done", "todo"])
        selection.reconcile(updatedList.orderedRows)
        precondition(selection.wire == #"["budget","venue"]"#, "selection must survive section reorder and cross-section row move")
        let movedLoc = updatedList.location(ofRowID: "budget")!
        precondition(movedLoc.section == 0 && movedLoc.row == 2, "scroll anchor location must follow moved row into new section")
        let emptySecResp = try decoder.decode(MobileResponse.self, from: Data(fixture.emptySections.utf8))
        let emptySecList = emptySecResp.screen!.list!
        precondition(emptySecList.isSectioned && emptySecList.isEmpty)
        precondition(emptySecList.visibleSections.isEmpty)
        precondition(emptySecList.displaySectionCount == 1)
        precondition(emptySecList.numberOfRows(inSection: 0) == 1)
        precondition(emptySecList.visibleSection(at: 0) == nil)
        precondition(emptySecList.row(section: 0, row: 0) == nil)
        precondition(emptySecList.empty == "No grouped rows")
        precondition(MobileResponse.routeScreen(from: fixture.sectioned, capabilities: ["sectioned-list/v1": "available"]) != nil)
        precondition(MobileResponse.routeScreen(from: fixture.sectioned, capabilities: [:]) == nil)
        precondition(MobileResponse.routeScreen(from: fixture.reorder, capabilities: ["list-reorder/v1": "available"]) != nil)
        precondition(MobileResponse.routeScreen(from: fixture.reorder, capabilities: [:]) == nil)
        let legacy = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"connection":"legacy"}"#.utf8))
        let offered = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        for (capability, wire) in [("sectioned-list/v1", fixture.sectioned), ("list-reorder/v1", fixture.reorder)] {
            guard let screen = MobileResponse.routeScreen(from: wire, capabilities: nil) else { preconditionFailure("Expected an eligible cold link for \(capability)") }
            let route = screen.route + "?source=cold"
            let pending = MobilePendingRoute(route: route, screen: screen)
            precondition(pending.routeIfSupported(by: nil) == nil)
            var downgraded = offered
            precondition(downgraded.downgradeForErrorMessage(#"nativeui: invalid capability "\#(capability)""#))
            precondition(pending.routeIfSupported(by: legacy.acceptedCapabilities(downgraded)) == nil)
            precondition(pending.routeIfSupported(by: legacy.acceptedCapabilities(offered)) == route)
            for support in ["unavailable", "fallback", "available"] {
                let payload = #"{"version":1,"connection":"modern","contract":{"capabilities":{"\#(capability)":"\#(support)"}}}"#
                let reply = try decoder.decode(MobileReply.self, from: Data(payload.utf8))
                let expectedRoute = support == "available" ? route : nil
                precondition(pending.routeIfSupported(by: reply.acceptedCapabilities(offered)) == expectedRoute)
            }
        }
        let optionalWire = #"{"version":1,"screen":{"title":"Preview","route":"/preview","requires":[{"capability":"pdf-preview/v1","allowFallback":true}]}}"#
        let optionalScreen = MobileResponse.routeScreen(from: optionalWire, capabilities: nil)!
        let optionalRoute = MobilePendingRoute(route: optionalScreen.route, screen: optionalScreen)
        precondition(optionalRoute.routeIfSupported(by: ["pdf-preview/v1": "fallback"]) == "/preview")
        precondition(optionalRoute.routeIfSupported(by: [:]) == nil)
        let reorderResp = try decoder.decode(MobileResponse.self, from: Data(fixture.reorder.utf8))
        let reorderList = reorderResp.screen!.list!
        precondition(!reorderList.isSectioned && !reorderList.isEmpty)
        precondition(reorderList.reorderAction == "move")
        precondition(reorderList.supportsReorder && reorderList.hasMovableRows)
        precondition(reorderList.displaySectionCount == 1 && reorderList.numberOfRows(inSection: 0) == 4)
        precondition(reorderList.move(rowID: "plan", offset: -1) == nil, "top row cannot move up")
        let planDown = reorderList.move(rowID: "plan", offset: 1)!
        precondition(planDown.action == "move" && planDown.direction == .down && planDown.label == "Move down")
        precondition(planDown.extraValues == ["row": "plan", "moveAfter": "pack"])
        let packUp = reorderList.move(rowID: "pack", offset: -1)!
        precondition(packUp.action == "move" && packUp.direction == .up && packUp.label == "Move up")
        precondition(packUp.extraValues == ["row": "pack", "moveBefore": "plan"])
        let packDown = reorderList.move(rowID: "pack", offset: 1)!
        precondition(packDown.extraValues == ["row": "pack", "moveAfter": "meet"])
        precondition(reorderList.availableMoves(forRowID: "pack").map(\.label) == ["Move up", "Move down"])
        let meetUp = reorderList.move(rowID: "meet", offset: -1)!
        precondition(meetUp.extraValues == ["row": "meet", "moveBefore": "pack"])
        precondition(reorderList.move(rowID: "meet", offset: 1) == nil, "cannot move down across disabled row")
        precondition(reorderList.availableMoves(forRowID: "meet").map(\.label) == ["Move up"])
        precondition(reorderList.move(rowID: "archived", offset: -1) == nil, "disabled row cannot move up")
        precondition(reorderList.move(rowID: "archived", offset: 1) == nil, "disabled row cannot move down")
        precondition(reorderList.availableMoves(forRowID: "archived").isEmpty)
        precondition(reorderList.canMoveRow(at: 0) && reorderList.canMoveRow(at: 1) && reorderList.canMoveRow(at: 2))
        precondition(!reorderList.canMoveRow(at: 3), "disabled row must not show drag handle")
        precondition(!reorderList.canMoveRow(at: 0, section: 1), "non-zero section must not move")
        let dragAdjacentDown = reorderList.targetRowForDrag(from: 0, sourceSection: 0, toProposedRow: 1, proposedSection: 0)
        precondition(dragAdjacentDown.section == 0 && dragAdjacentDown.row == 1)
        let dragMultiRowClamped = reorderList.targetRowForDrag(from: 0, sourceSection: 0, toProposedRow: 2, proposedSection: 0)
        precondition(dragMultiRowClamped.section == 0 && dragMultiRowClamped.row == 1, "drag must clamp to single adjacent step")
        let dragIntoDisabled = reorderList.targetRowForDrag(from: 2, sourceSection: 0, toProposedRow: 3, proposedSection: 0)
        precondition(dragIntoDisabled.section == 0 && dragIntoDisabled.row == 2, "drag must not cross disabled row")
        let dragFromDisabled = reorderList.targetRowForDrag(from: 3, sourceSection: 0, toProposedRow: 2, proposedSection: 0)
        precondition(dragFromDisabled.section == 0 && dragFromDisabled.row == 3)
        let dragCrossSection = reorderList.targetRowForDrag(from: 1, sourceSection: 0, toProposedRow: 0, proposedSection: 1)
        precondition(dragCrossSection.section == 0 && dragCrossSection.row == 1)
        precondition(reorderList.dragMove(from: 1, sourceSection: 0, to: 0, destinationSection: 0) == packUp)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 1, destinationSection: 0) == planDown)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 0, destinationSection: 0) == nil)
        precondition(reorderList.dragMove(from: 0, sourceSection: 0, to: 2, destinationSection: 0) == nil, "non-adjacent drag must be rejected")
        precondition(reorderList.dragMove(from: 2, sourceSection: 0, to: 3, destinationSection: 0) == nil, "drag into disabled must be rejected")
        precondition(reorderList.dragMove(from: 3, sourceSection: 0, to: 2, destinationSection: 0) == nil, "drag from disabled must be rejected")
        precondition(reorderList.dragMove(from: 1, sourceSection: 0, to: 0, destinationSection: 1) == nil, "cross-section drag must be rejected")
        let singleResp = try decoder.decode(MobileResponse.self, from: Data(fixture.singleReorder.utf8))
        precondition(!singleResp.screen!.list!.supportsReorder && !singleResp.screen!.list!.hasMovableRows)
        for malformed in [#"{"reorderAction":"move","rows":[]}"#, #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":"","disabled":true}]}"#,
            #"{"reorderAction":"","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}]}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"selection":{"key":"sel"}}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"paging":{"key":"page"}}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"searchKey":"q"}"#,
            #"{"reorderAction":"move","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}],"filters":[{"key":"tag","label":"Tag","value":"","kind":"text"}]}"#,
            #"{"reorderAction":"move","rows":null,"sections":[{"id":"s1","header":"S1","rows":[{"id":"a","title":"A","destination":""},{"id":"b","title":"B","destination":""}]}]}"#
        ] {
            let decoded = try decoder.decode(MobileList.self, from: Data(malformed.utf8))
            precondition(!decoded.hasMovableRows, "guard failed for \(malformed)")
        }
        let activeGuard = MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: false, capabilityNegotiated: true)
        precondition(activeGuard.validateMove(reorderList, rowID: "pack", offset: -1) == packUp)
        precondition(activeGuard.validateDrag(reorderList, from: 1, sourceSection: 0, to: 0, destinationSection: 0) == packUp)
        for blocked in [MobileListReorderGuard(navigationBlocked: true, listLoading: false, modalActive: false, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: true, modalActive: false, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: true, capabilityNegotiated: true),
            MobileListReorderGuard(navigationBlocked: false, listLoading: false, modalActive: false, capabilityNegotiated: false)
        ] {
            precondition(!blocked.allowsInteraction)
            precondition(blocked.validateMove(reorderList, rowID: "pack", offset: -1) == nil)
            precondition(blocked.validateDrag(reorderList, from: 1, sourceSection: 0, to: 0, destinationSection: 0) == nil)
        }
        var displayedIDs = reorderList.orderedRows.map(\.id)
        precondition(displayedIDs == ["plan", "pack", "meet", "archived"])
        displayedIDs.swapAt(0, 1)
        precondition(displayedIDs == ["pack", "plan", "meet", "archived"])
        displayedIDs = reorderList.orderedRows.map(\.id)
        precondition(displayedIDs == ["plan", "pack", "meet", "archived"], "rollback must restore authoritative Go order")
        let reorderedResp = try decoder.decode(MobileResponse.self, from: Data(fixture.reordered.utf8))
        let reorderedList = reorderedResp.screen!.list!
        precondition(reorderedList.orderedRows.map(\.id) == ["pack", "plan", "meet", "archived"])
        let focusLocation = reorderedList.location(ofRowID: "pack")!
        precondition(focusLocation.section == 0 && focusLocation.row == 0)
        precondition(reorderedList.availableMoves(forRowID: "pack").map(\.label) == ["Move down"])
        precondition(reorderedList.availableMoves(forRowID: "plan").map(\.label) == ["Move up", "Move down"])
    }
}
`

const reorderBackChecks = `
import UIKit
@main
enum ReorderNavigationChecks {
    static func main() throws {
        let parent = UIViewController()
        parent.title = "Previous screen"
        let navigation = UINavigationController(rootViewController: parent)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/" }, render: { _, _ in preconditionFailure("Unexpected render") },
            dispatch: { _, _, _ in preconditionFailure("Unexpected dispatch") }))
        let screen = try JSONDecoder().decode(MobileScreen.self, from: Data(#"""
            {"route":"/steps","title":"Steps","list":{"reorderAction":"move","rows":[
                {"id":"a","title":"First","destination":"/a"},
                {"id":"b","title":"Second","destination":"/b"}
            ]}}
            """#.utf8))
        let controller = NativeScreenController(screen, host: host)
        navigation.pushViewController(controller, animated: false)
        controller.loadViewIfNeeded()
        precondition(navigation.viewControllers.first === parent && navigation.topViewController === controller)
        func check(_ label: String) {
            let item = controller.navigationItem
            precondition(item.leftItemsSupplementBackButton && !item.hidesBackButton, "Reorder must preserve system Back")
            precondition(item.leftBarButtonItems?.first(where: { $0.accessibilityIdentifier == "native.reorder-mode" })?.title == label)
        }
        check("Reorder")
        controller.setReorderMode(true, animated: false)
        check("Done")
        controller.setReorderMode(false, animated: false)
        check("Reorder")
    }
}
`

const tableGridRichTextSwiftChecks = `
@main
enum TableGridRichTextChecks {
    static func main() throws {
        let args = CommandLine.arguments
        precondition(args.count == 4, "expected table, grid, and rich-text JSON fixture paths")
        let decoder = JSONDecoder()
        do {
            var negotiation = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available",
                    "lifecycle/v1": "available", "table/v1": "available", "grid/v1": "available", "rich-text/v1": "available", ], operations: ["network/v1": ["status"]])
            precondition(negotiation.availableCapabilities.contains("table/v1"))
            precondition(negotiation.availableCapabilities.contains("grid/v1"))
            precondition(negotiation.availableCapabilities.contains("rich-text/v1"))
            precondition(negotiation.helloPayload()["operations"] != nil)
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"table/v1\""))
            precondition(negotiation.capabilities["table/v1"] == nil)
            precondition(negotiation.capabilities["grid/v1"] == "available")
            precondition(negotiation.capabilities["rich-text/v1"] == "available")
            precondition(negotiation.capabilities["lifecycle/v1"] == "available")
            precondition(negotiation.helloPayload()["operations"] != nil)
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"table/v1\""))
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"grid/v1\""))
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"rich-text/v1\""))
            precondition(negotiation.downgradeForErrorMessage("nativeui: invalid capability \"lifecycle/v1\""))
            precondition(negotiation.capabilities["grid/v1"] == nil)
            precondition(negotiation.capabilities["rich-text/v1"] == nil)
            precondition(negotiation.capabilities["lifecycle/v1"] == nil)
            precondition(negotiation.capabilities["navigation/v1"] == "available")
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"navigation/v1\""))
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid capability \"unknown/v1\""))
            precondition(!negotiation.downgradeForErrorMessage("nativeui: invalid command"))
            precondition(negotiation.capabilities["navigation/v1"] == "available")
            var legacy = MobileHelloNegotiation(capabilities: ["navigation/v1": "available", "editor/v1": "available",
                    "lifecycle/v1": "available", "table/v1": "available", "grid/v1": "available", "rich-text/v1": "available", ], operations: ["network/v1": ["status"]])
            precondition(legacy.downgrade(commandError: "nativeui: invalid command"))
            precondition(legacy.helloPayload()["operations"] == nil)
            precondition(legacy.capabilities["table/v1"] == nil)
            precondition(legacy.capabilities["grid/v1"] == nil)
            precondition(legacy.capabilities["rich-text/v1"] == nil)
            precondition(legacy.capabilities["lifecycle/v1"] == nil)
            precondition(legacy.capabilities["navigation/v1"] == "available")
            precondition(!legacy.downgrade(commandError: "nativeui: invalid command"), "must not retry invalid command twice")
        }
        do {
            let tableData = try Data(contentsOf: URL(fileURLWithPath: args[1]))
            let response = try decoder.decode(MobileResponse.self, from: tableData)
            guard let table = response.screen?.table else { preconditionFailure("missing table") }
            precondition(table.columns.count == 3 && table.rows.count == 4)
            precondition(table.empty == "Nothing in stock.")
            precondition(table.order?.activeColumn == "count" && table.order?.isDescending == true)
            precondition(table.selection?.key == "stock" && table.selection?.maximum == 1)
            precondition(table.canSort("name") && table.canSort("count") && !table.canSort("unit"))
            var state = MobileTableState(table)
            precondition(state.order == MobileTableOrder(column: "count", descending: true))
            precondition(state.selectedID == "first" && state.wire == #"["first"]"#)
            precondition(table.orderedRows(state.order).map(\.id) == ["first", "third", "fourth", "second"])
            precondition(table.orderedRows(MobileTableOrder()).map(\.id) == ["first", "second", "third", "fourth"])
            precondition(!state.toggleSort(columnID: "name", in: table, busy: true))
            precondition(!state.selectRow(id: "second", in: table, busy: true))
            precondition(!state.toggleRowSelection(id: "second", in: table, busy: true))
            precondition(state.activationDestination(forRowID: "first", in: table, busy: true) == nil)
            precondition(state.toggleSort(columnID: "count", in: table))
            precondition(state.order.activeColumn == "count" && !state.order.isDescending)
            precondition(table.orderedRows(state.order).map(\.id) == ["second", "third", "fourth", "first"])
            let countAscHeader = state.headerDisplay(for: table.columns[1])
            precondition(countAscHeader.title == "↑ Count")
            precondition(countAscHeader.accessibilityLabel == "Count, sorted ascending")
            precondition(countAscHeader.accessibilityValue == "Sorted ascending")
            precondition(state.toggleSort(columnID: "name", in: table))
            precondition(state.order.activeColumn == "name" && !state.order.isDescending)
            precondition(table.orderedRows(state.order).map(\.id) == ["second", "first", "third", "fourth"])
            precondition(state.toggleSort(columnID: "name", in: table))
            precondition(state.order.activeColumn == "name" && state.order.isDescending)
            precondition(table.orderedRows(state.order).map(\.id) == ["fourth", "first", "third", "second"])
            let nameDescHeader = state.headerDisplay(for: table.columns[0])
            precondition(nameDescHeader.title == "↓ Name")
            precondition(nameDescHeader.accessibilityLabel == "Name, sorted descending")
            precondition(!state.toggleSort(columnID: "unit", in: table))
            let unitHeader = state.headerDisplay(for: table.columns[2])
            precondition(unitHeader.title == "Unit" && unitHeader.accessibilityValue == nil)
            precondition(state.rowAccessibilityLabel(for: table.rows[0], columns: table.columns) == "Name: box, Count: 10, Unit: pieces")
            precondition(!state.selectRow(id: "fourth", in: table))
            precondition(!state.toggleRowSelection(id: "fourth", in: table))
            precondition(state.activationDestination(forRowID: "fourth", in: table) == nil)
            precondition(state.activationDestination(forRowID: "third", in: table) == nil, "row without destination returns nil")
            precondition(state.activationDestination(forRowID: "second", in: table) == "/items/second")
            precondition(state.toggleRowSelection(id: "second", in: table))
            precondition(state.selectedID == "second" && state.wire == #"["second"]"#)
            precondition(state.toggleRowSelection(id: "second", in: table))
            precondition(state.selectedID == nil && state.wire == "[]")
            precondition(state.selectRow(id: "second", in: table))
            let refreshedSame = try decoder.decode(MobileTable.self, from: Data(#"""
            {"columns":[{"id":"name","label":"Name","sort":"text"},{"id":"count","label":"Count","sort":"integer"}],"rows":[{"id":"second","cells":["Tape","99"]},{"id":"first","cells":["box","10"]}],"selection":{"key":"stock"}}
            """#.utf8))
            state.reconcile(with: refreshedSame)
            precondition(state.order.activeColumn == "name" && state.order.isDescending, "sort order preserved across refresh/Back")
            precondition(state.selectedID == "second", "selected enabled row preserved across refresh/Back")
            let refreshedDisabledAndUnsortable = try decoder.decode(MobileTable.self, from: Data(#"""
            {"columns":[{"id":"name","label":"Name"},{"id":"count","label":"Count","sort":"integer"}],"rows":[{"id":"second","cells":["Tape","99"],"disabled":true}],"order":{"column":"count"},"selection":{"key":"stock"}}
            """#.utf8))
            state.reconcile(with: refreshedDisabledAndUnsortable)
            precondition(state.order.activeColumn == "count" && !state.order.isDescending, "falls back when previous sort column is no longer sortable")
            precondition(state.selectedID == nil && state.wire == "[]", "clears selection when row becomes disabled")
        }
        do {
            let gridData = try Data(contentsOf: URL(fileURLWithPath: args[2]))
            let response = try decoder.decode(MobileResponse.self, from: gridData)
            guard let list = response.screen?.list, let grid = list.grid else { preconditionFailure("missing grid") }
            precondition(grid.columns == 4 && list.rows.count == 4)
            precondition(list.header == "Inventory" && list.footer == "Tap a tile" && list.empty == "No tiles.")
            precondition(list.rows[0].metadata == "NEW" && list.rows[0].icon == "file")
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 0, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: -40, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 160, declaredColumns: 4) == 1)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 390, declaredColumns: 4) == 2)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 834, declaredColumns: 4) == 4)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 6) == 6)
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 10) == 6, "clamped to contract maximum 6")
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 1400, declaredColumns: 0) == 1, "clamped to minimum 1")
            precondition(MobileGridLayoutMetrics.columnCount(availableWidth: 834, declaredColumns: 6, isAccessibilityCategory: true) == 2, "accessibility sizes cap columns for legibility")
            precondition(MobileGridState.tile(at: -1, in: list.rows) == nil)
            precondition(MobileGridState.tile(at: 4, in: list.rows) == nil)
            precondition(MobileGridState.tile(at: 0, in: list.rows)?.id == "alpha")
            precondition(MobileGridState.tile(id: "missing", in: list.rows) == nil)
            let alpha = list.rows[0]
            let beta = list.rows[1]
            let gamma = list.rows[2]
            let locked = list.rows[3]
            precondition(MobileGridState.activationDestination(for: alpha, busy: false, loading: false) == "/items/alpha")
            precondition(MobileGridState.activationDestination(for: alpha, busy: true, loading: false) == nil)
            precondition(MobileGridState.activationDestination(for: alpha, busy: false, loading: true) == nil)
            precondition(MobileGridState.activationDestination(for: gamma, busy: false, loading: false) == nil)
            precondition(MobileGridState.activationDestination(for: locked, busy: false, loading: false) == nil)
            precondition(MobileGridState.canToggleSelection(beta, selection: list.selection, busy: false, loading: false))
            precondition(!MobileGridState.canToggleSelection(beta, selection: list.selection, busy: true, loading: false))
            precondition(!MobileGridState.canToggleSelection(locked, selection: list.selection, busy: false, loading: false))
            precondition(!MobileGridState.canToggleSelection(beta, selection: nil, busy: false, loading: false))
            var selection = MobileListSelectionState(list.selection)
            precondition(selection.wire == #"["alpha"]"#)
            precondition(!selection.toggle(locked, maximum: 2))
            precondition(selection.toggle(beta, maximum: 2))
            precondition(selection.wire == #"["alpha","beta"]"#)
            precondition(!selection.toggle(gamma, maximum: 2), "SelectionMax=2 blocks third tile")
            let reflowed = try decoder.decode([MobileRow].self, from: Data(#"""
            [{"id":"gamma","title":"Gamma","destination":""},{"id":"beta","title":"Beta","destination":"/items/beta","disabled":true},{"id":"alpha","title":"Alpha","destination":"/items/alpha"}]
            """#.utf8))
            selection.reconcile(reflowed)
            precondition(selection.wire == #"["alpha"]"#, "disabled tile pruned, surviving enabled tile preserved after reflow")
            precondition(selection.toggle(gamma, maximum: 2))
            precondition(selection.wire == #"["alpha","gamma"]"#)
            precondition(MobileGridState.tileAccessibilityLabel(alpha) == "Alpha, NEW, First item")
            precondition(MobileGridState.tileAccessibilityValue(selected: true, selectable: true, disabled: false) == "Selected")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: true, disabled: false) == "Not selected")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: true, disabled: true) == "Disabled")
            precondition(MobileGridState.tileAccessibilityValue(selected: false, selectable: false, disabled: false) == nil)
        }
        do {
            let richData = try Data(contentsOf: URL(fileURLWithPath: args[3]))
            let response = try decoder.decode(MobileResponse.self, from: richData)
            guard let spans = response.screen?.richText else { preconditionFailure("missing richText") }
            precondition(spans.count == 4)
            let doc = MobileRichTextDocument(spans)
            precondition(doc.plainText == "🎉 Saturday\n{\\rtf1 <b>literal</b>}\nCafé")
            precondition(doc.runs.count == 4)
            precondition(doc.runs[0] == MobileRichTextRun(location: 0, length: 3, bold: false))
            precondition(doc.runs[1] == MobileRichTextRun(location: 3, length: 8, bold: true))
            precondition(doc.runs[2].bold == false && doc.runs[2].location == 11)
            let nsPlain = doc.plainText as NSString
            precondition(nsPlain.substring(with: doc.runs[1].nsRange) == "Saturday")
            precondition(nsPlain.substring(with: doc.runs[3].nsRange) == "Café" && doc.runs[3].bold)
            let oversized = Array(repeating: MobileTextSpan(text: "x", bold: true), count: 70)
            precondition(MobileRichTextDocument(oversized).spans.count == 64)
            var opened: [String] = []
            for allowed in ["https://example.com/docs", "http://example.org:8080/path?q=1"] {
                let ok = MobileRichTextLinkGuard.open(URL(string: allowed)!) { url in
                    opened.append(url.absoluteString)
                    return true
                }
                precondition(ok, "expected valid web URL to be allowed: \(allowed)")
            }
            precondition(opened == ["https://example.com/docs", "http://example.org:8080/path?q=1"])
            opened.removeAll()
            for blocked in ["javascript:alert(1)", "file:///etc/passwd", "tel:+15551234567", "sms:+15551234567", "mailto:user@example.com", "data:text/html,<script>alert(1)</script>", "ftp://example.com/file",
                "myapp://internal/route", "https://user:pass@example.com/secret", "about:blank", ] {
                if let url = URL(string: blocked) {
                    let ok = MobileRichTextLinkGuard.open(url) { target in
                        opened.append(target.absoluteString)
                        return true
                    }
                    precondition(!ok, "dangerous or non-web URL must be rejected: \(blocked)")
                }
            }
            precondition(opened.isEmpty, "rejected schemes must never invoke opener")
        }
    }
}
`

const gridDisposalRefreshChecks = `
import UIKit
private final class ReadBackend {
    private let lock = NSLock()
    private(set) var release = DispatchSemaphore(value: 0)
    private var started = false
    private var closed: [String] = []
    var isReading: Bool { lock.withLock { started } }
    var retired: [String] { lock.withLock { closed } }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "open":
            if request["route"] as? String == "/item/128" { return #"{"version":1,"instance":"row","screen":{"route":"/item/128","title":"Last row","text":"Details"}}"# }
            lock.withLock { started = true }
            precondition(release.wait(timeout: .now() + 10) == .success)
            return #"{"version":1,"instance":"refresh","screen":{"route":"/list","title":"New content","text":"Details"}}"#
        case "close":
            lock.withLock { closed.append(request["instance"] as! String) }
        default:
            preconditionFailure("Unexpected command")
        }
        return #"{"version":1}"#
    }
}
@main
enum GridOwnershipChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }
    static func main() throws {
        let parent = UIViewController()
        parent.loadViewIfNeeded()
        parent.view.frame = CGRect(x: 0, y: 0, width: 500, height: 500)
        weak var mounted: MobileCollectionGridView?
        autoreleasepool {
            let grid = MobileCollectionGridView(columns: 3)
            grid.frame = parent.view.bounds
            parent.view.addSubview(grid)
            grid.layoutIfNeeded()
            mounted = grid
        }
        precondition(mounted != nil, "Grid must be mounted before removal")
        autoreleasepool { mounted?.removeFromSuperview() }
        wait("Removed grid retained its layout owner") { mounted == nil }
        func listReply(_ layout: [String: Any], rows: Int) throws -> MobileReply {
            var list = layout
            list["rows"] = (0..<rows).map { index in ["id": "item-\(index)", "title": "Item \(index)", "destination": "/item/\(index)"] }
            return try JSONDecoder().decode(MobileReply.self, from: JSONSerialization.data(withJSONObject: ["version": 1, "instance": "list-source", "screen": ["route": "/list", "title": "Items", "list": list], ]))
        }
        let gridReply = try listReply(["grid": ["columns": 3], "selection": ["key": "selected", "selected": ["item-0"]], ], rows: 3)
        let flatReply = try listReply([:], rows: 129)
        let listBackend = ReadBackend()
        let listHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/list" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
            command: listBackend.command))
        let listController = NativeScreenController(gridReply.screen!, host: listHost, reply: gridReply)
        let navigation = UINavigationController(rootViewController: listController)
        func selectionButton() -> UIBarButtonItem? {
            listController.navigationItem.leftBarButtonItems?.first { $0.accessibilityIdentifier == "native.selection-mode" }
        }
        listController.loadViewIfNeeded()
        precondition(listController.view.subviews.contains { $0 is MobileCollectionGridView })
        precondition(selectionButton()?.title == "Done", "The preselected grid must start in selection mode")
        listController.applyRefreshedList(flatReply.screen!, list: flatReply.screen!.list!, values: [:])
        let table = listController.view.subviews.compactMap { $0 as? UITableView }.first!
        precondition(table.numberOfRows(inSection: 0) == 129, "Grid-to-list refresh must display all 129 rows")
        precondition(selectionButton() == nil, "The refreshed list has no selection control")
        table.delegate?.tableView?(table, didSelectRowAt: IndexPath(row: 128, section: 0))
        wait("A flat row tap must push its destination after grid selection disappears") { (navigation.topViewController as? NativeScreenController)?.route == "/item/128" }
        navigation.popViewController(animated: false)
        precondition(!listController.view.subviews.contains { $0 is MobileCollectionGridView })
        listController.applyRefreshedList(gridReply.screen!, list: gridReply.screen!.list!, values: [:])
        precondition(table.superview == nil, "List-to-grid refresh must unmount the old table")
        precondition(listController.view.subviews.contains { $0 is MobileCollectionGridView })
        precondition(selectionButton()?.title == "Done", "The restored grid must use its own initial selection")
        var listReplyDelivered = false
        precondition(listController.openReadOnlyRefresh(keeping: \.list) { _ in listReplyDelivered = true })
        wait("List refresh was not sent") { listBackend.isReading }
        listBackend.release.signal()
        wait("Different content from a grid refresh was not closed") { listBackend.retired.contains("refresh") }
        precondition(listReplyDelivered && listController.view.subviews.contains { $0 is MobileCollectionGridView })
        for late in [false, true] {
            let backend = ReadBackend()
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/list" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
            let reply = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"source","screen":{"route":"/list","title":"Rich",
                 "richText":[{"text":"Original"}]}}
                """#.utf8))
            var controller: NativeScreenController? = NativeScreenController(reply.screen!, host: host, reply: reply)
            var delivered = false
            precondition(controller!.openReadOnlyRefresh(keeping: \.richText) { _ in delivered = true })
            wait("Refresh request was not sent") { backend.isReading }
            if late {
                controller!.closeSession()
                controller = nil
            }
            backend.release.signal()
            wait("Unused screen instance was not closed") { backend.retired.contains("refresh") }
            precondition(delivered != late)
        }
    }
}
`

const presentationChecks = `
import Foundation
@main
enum PresentationChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let alertJSON = #"{"id":"app-continuation","kind":"alert","title":"Confirm","choices":[{"id":"approve","label":"Continue","disabled":false},{"id":"cancel","label":"Cancel","role":"cancel","disabled":false},{"id":"delete","label":"Delete","role":"destructive","disabled":true}],"dismissible":false,"commit":false}"#
        let alert = try decoder.decode(MobilePresentation.self, from: Data(alertJSON.utf8))
        precondition(alert.id == "app-continuation")
        precondition(alert.message == nil && alert.selection == nil)
        precondition(!alert.dismissible && !alert.commit)
        precondition(alert.choices[0].role == nil)
        precondition(alert.choices[1].role == "cancel")
        precondition(alert.choices[2].role == "destructive" && alert.choices[2].disabled)
        precondition(MobilePresentationSelectionState(nil).selected.isEmpty)
        for kind in ["alert", "confirmation", "menu", "dialog", "sheet"] {
            let changed = alertJSON.replacingOccurrences(of: #""kind":"alert""#, with: "\"kind\":\"\(kind)\"")
            let decoded = try decoder.decode(MobilePresentation.self, from: Data(changed.utf8))
            precondition(decoded.kind == kind)
        }
        let multipleJSON = #"{"options":[{"id":"first","label":"First","detail":"A detail","disabled":false},{"id":"second","label":"Second","disabled":false},{"id":"locked","label":"Locked","disabled":true}],"selected":["second"],"multiple":true,"min":1,"max":1}"#
        let multiple = try decoder.decode(MobilePresentationSelection.self, from: Data(multipleJSON.utf8))
        var state = MobilePresentationSelectionState(multiple)
        precondition(state.selected == ["second"])
        state.toggle(multiple.options[0])
        precondition(state.selected == ["first", "second"], "Go, not UIKit, must enforce min/max")
        state.toggle(multiple.options[2])
        precondition(state.selected == ["first", "second"], "disabled options cannot change")
        state.toggle(multiple.options[1])
        state.toggle(multiple.options[0])
        precondition(state.selected.isEmpty, "Go must also validate results below min")
        let singleJSON = multipleJSON.replacingOccurrences(of: #""multiple":true"#, with: #""multiple":false"#)
        let single = try decoder.decode(MobilePresentationSelection.self, from: Data(singleJSON.utf8))
        state = MobilePresentationSelectionState(single)
        state.toggle(single.options[0])
        precondition(state.selected == ["first"])
        state.toggle(single.options[0])
        precondition(state.selected.isEmpty)
        let emptyJSON = multipleJSON.replacingOccurrences(of: #""selected":["second"]"#, with: #""selected":null"#)
        let empty = try decoder.decode(MobilePresentationSelection.self, from: Data(emptyJSON.utf8))
        precondition(MobilePresentationSelectionState(empty).selected.isEmpty)
        let lockedJSON = multipleJSON.replacingOccurrences(of: #""selected":["second"]"#, with: #""selected":["locked"]"#)
        let locked = try decoder.decode(MobilePresentationSelection.self, from: Data(lockedJSON.utf8))
        state = MobilePresentationSelectionState(locked)
        state.toggle(locked.options[2])
        precondition(state.selected == ["locked"], "preserve the Go-authored disabled state")
        let missingFlag = alertJSON.replacingOccurrences(of: #","commit":false"#, with: "")
        precondition((try? decoder.decode(MobilePresentation.self, from: Data(missingFlag.utf8))) == nil)
    }
}
`

const startupLoadingAndFormComponentsChecks = `
import Foundation
import UIKit

final class TestFlushComponentView: MobileComponentExtensionView {
    static var events: [String] = []
    static var flushResult = true
    static var onSecondFlushEdit: (() -> Void)?
    static var instances: [String: TestFlushComponentView] = [:]
    let view = UIView()
    let id: String
    var dirty = true
    var hasPendingFlush: Bool { dirty }
    init(_ id: String) {
        self.id = id
        view.accessibilityIdentifier = "test.flush.\(id)"
        Self.instances[id] = self
    }
    func update(payload: String, emit: @escaping (String) -> Void) throws {}
    func flush(completion: @escaping (Bool) -> Void) {
        Self.events.append("flush:" + id)
        let result = Self.flushResult
        if result { dirty = false }
        if id == "second", let edit = Self.onSecondFlushEdit {
            Self.onSecondFlushEdit = nil
            edit()
        }
        DispatchQueue.main.async { completion(result) }
    }
    func dispose() {}
}

struct TestFlushComponentFactory: MobileComponentExtensionFactory {
    static let name = "test.flush/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        let obj = (try? JSONSerialization.jsonObject(with: Data(payload.utf8))) as? [String: Any] ?? [:]
        return TestFlushComponentView((obj["id"] as? String) ?? "main")
    }
}

final class StartupCheckApplication: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = StartupCheckScene.self
        return configuration
    }
}

final class StartupCheckScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let windowScene = scene as! UIWindowScene
        RunLoop.main.perform {
            do {
                try StartupLoadingAndFormComponentsChecks.run(in: windowScene)
                exit(EXIT_SUCCESS)
            } catch {
                fputs("FAIL: \(error)\n", stderr)
                exit(EXIT_FAILURE)
            }
        }
    }
}

@main
enum StartupLoadingAndFormComponentsChecks {
    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(StartupCheckApplication.self))
    }
    static func check(_ condition: Bool, _ message: String) {
        if !condition {
            fputs("FAIL: \(message)\n", stderr)
            exit(1)
        }
    }
    static func pump(_ seconds: TimeInterval) {
        RunLoop.main.run(until: Date().addingTimeInterval(seconds))
    }
    static func waitUntil(_ timeout: TimeInterval, _ predicate: () -> Bool) {
        let deadline = Date().addingTimeInterval(timeout)
        while !predicate() && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.02))
        }
        check(predicate(), "timed out waiting for condition")
    }
    static func run(in windowScene: UIWindowScene) throws {
        // 1. Keep the startup loading screen on screen until tab restoration finishes.
        let rootRoute = "/startup-test-\(UUID().uuidString)"
        let storageKey = "gofastr.native.navigation.v1." + rootRoute
        let themeKey = "gofastr.native.launch-theme.v1." + rootRoute
        UserDefaults.standard.removeObject(forKey: storageKey)
        UserDefaults.standard.removeObject(forKey: themeKey)
        defer {
            UserDefaults.standard.removeObject(forKey: storageKey)
            UserDefaults.standard.removeObject(forKey: themeKey)
        }
        let savedNav = MobileNavigationMetadata(version: 1, activeTab: "work", stacks: ["home": [rootRoute], "work": ["/work", "/work/ENG-1"]])
        UserDefaults.standard.set(try JSONEncoder().encode(savedNav), forKey: storageKey)

        let releaseRestore = DispatchSemaphore(value: 0)
        let releaseReset = DispatchSemaphore(value: 0)
        var resetting = false
        let lock = NSLock()
        var restoreStarted = false
        var closed: [String] = []
        let tabsJSON = #"""
        [{"id":"home","label":"Home","route":"\#(rootRoute)"},{"id":"work","label":"Work","route":"/work"}]
        """#
        let themeJSON = #"""
        {"appearance":"dark","background":{"solidHex":"#0B0D14"},"accentHex":"#6366F1"}
        """#
        func screenJSON(_ route: String, title: String) -> String {
            #"{"route":"\#(route)","title":"\#(title)","theme":\#(themeJSON),"tabs":\#(tabsJSON),"activeTab":"home","text":"\#(title)"}"#
        }
        let backend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { rootRoute },
            render: { route, _ in
                switch route {
                case rootRoute: return #"{"version":1,"screen":\#(screenJSON(rootRoute, title: "Home"))}"#
                case "/work": return #"{"version":1,"screen":\#(screenJSON("/work", title: "Work"))}"#
                case "/work/ENG-1": return #"{"version":1,"screen":\#(screenJSON("/work/ENG-1", title: "ENG-1"))}"#
                default: return #"{"version":1,"screen":\#(screenJSON(route, title: route))}"#
                }
            },
            dispatch: { _, _, _ in #"{"version":1}"# },
            command: { raw in
                let obj = (try? JSONSerialization.jsonObject(with: Data(raw.utf8))) as? [String: Any] ?? [:]
                let kind = obj["kind"] as? String ?? ""
                switch kind {
                case "hello":
                    return #"{"version":1,"connection":"c1","capabilities":{"navigation/v1":"available","editor/v1":"available","lifecycle/v1":"available"}}"#
                case "open":
                    let route = obj["route"] as? String ?? rootRoute
                    lock.lock(); let fresh = resetting; lock.unlock()
                    if fresh {
                        if route == rootRoute { _ = releaseReset.wait(timeout: .now() + 5) }
                        return #"{"version":1,"instance":"new-\#(route)","screen":\#(screenJSON(route, title: "Fresh"))}"#
                    }
                    if route == "/work" {
                        lock.lock(); restoreStarted = true; lock.unlock()
                        _ = releaseRestore.wait(timeout: .now() + 5)
                    }
                    let title = route == "/work/ENG-1" ? "ENG-1" : (route == "/work" ? "Work" : "Home")
                    return #"{"version":1,"instance":"i-\#(route)","screen":\#(screenJSON(route, title: title))}"#
                case "complete":
                    lock.lock(); resetting = true; lock.unlock()
                    return #"{"version":1,"revision":0,"effectIds":{"navigation":"switch"},"response":{"version":1,"navigation":{"kind":"reset-tabs"}}}"#
                case "close":
                    if let inst = obj["instance"] as? String {
                        lock.lock(); closed.append(inst); lock.unlock()
                    }
                    return #"{"version":1}"#
                default:
                    return #"{"version":1}"#
                }
            }
        )

        let renderer = GofastrNativeRenderer(backend: backend)
        renderer.start()
        check(!renderer.openAppIntentRoute("//example.org"), "shortcut accepted an external destination")
        check(renderer.openAppIntentRoute("/work/ENG-1"), "cold shortcut refused before scene connection")
        check(!renderer.openAppIntentRoute(rootRoute), "a second shortcut replaced the pending destination")
        let window = renderer.makeWindow(scene: windowScene)
        check((window.rootViewController as? UINavigationController)?.topViewController?.view.accessibilityIdentifier == "native.launch",
              "initial root must be the launch loading screen")
        waitUntil(5.0) { lock.lock(); defer { lock.unlock() }; return restoreStarted }
        pump(0.05)
        check(!(window.rootViewController is MobileTabController), "tab controller must not appear while restoring")
        check((window.rootViewController as? UINavigationController)?.topViewController?.view.accessibilityIdentifier == "native.launch",
              "launch screen must stay visible during tab restoration")
        releaseRestore.signal()
        waitUntil(5.0) { window.rootViewController is MobileTabController }
        let tabs = window.rootViewController as! MobileTabController
        check(tabs.selectedIndex == 1, "restored tab must already be selected when tabs appear, got \(tabs.selectedIndex)")
        let activeRoutes = (tabs.activeNavigation?.viewControllers.compactMap { ($0 as? NativeScreenController)?.route }) ?? []
        check(activeRoutes == ["/work", "/work/ENG-1"], "restored stack = \(activeRoutes)")
        check(UserDefaults.standard.data(forKey: themeKey) != nil, "launch theme must be persisted for next cold start")
        (tabs.activeNavigation?.topViewController as? NativeScreenController)?.perform("switch")
        waitUntil(5.0) { window.rootViewController !== tabs }
        check((window.rootViewController as? UINavigationController)?.topViewController?.view.accessibilityIdentifier == "native.launch",
              "the previous workspace must disappear before the new root responds")
        tabs.persist()
        check(tabs.retainedScreens.isEmpty && UserDefaults.standard.data(forKey: storageKey) == nil, "old stacks must be retired")
        releaseReset.signal()
        waitUntil(5.0) { window.rootViewController is MobileTabController }
        let freshTabs = window.rootViewController as! MobileTabController
        check(freshTabs.selectedIndex == 0 && freshTabs.retainedScreens.map(\.route) == [rootRoute, "/work"], "reset restored stale history")
        waitUntil(5.0) { lock.lock(); defer { lock.unlock() }; return Set(closed).isSuperset(of: ["i-" + rootRoute, "i-/work", "i-/work/ENG-1"]) }
        renderer.stop()
        check(!renderer.openAppIntentRoute(rootRoute), "stopped renderer accepted a shortcut")

        // 2. Form.ComponentsFirst places components ahead of grouped fields, and commit actions flush first.
        MobileComponentExtensions.install([TestFlushComponentFactory.self])
        TestFlushComponentView.events = []
        TestFlushComponentView.flushResult = true
        let formBackend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/new" },
            render: { _, _ in #"{"version":1}"# },
            dispatch: { _, action, _ in
                TestFlushComponentView.events.append("dispatch:" + action)
                return #"{"version":1,"announcement":"Created"}"#
            }
        )
        let formHost = MobileHost(formBackend)
        let decoder = JSONDecoder()
        let screenData = Data(#"""
        {
          "route": "/new",
          "title": "New Task",
          "actions": [{"id": "create", "label": "Create", "primary": true, "commit": true}],
          "form": {
            "componentsFirst": true,
            "fields": [
              {"key": "status", "label": "Status", "value": "todo", "kind": "select", "options": [{"value": "todo", "label": "To do"}]}
            ]
          },
          "components": [
            {"id": "editor", "name": "test.flush/v1", "payload": "{}"}
          ]
        }
        """#.utf8)
        let formScreen = try decoder.decode(MobileScreen.self, from: screenData)
        let controller = NativeScreenController(formScreen, host: formHost)
        let formWindow = UIWindow(windowScene: windowScene)
        formWindow.rootViewController = UINavigationController(rootViewController: controller)
        formWindow.makeKeyAndVisible()
        controller.loadViewIfNeeded()
        controller.view.layoutIfNeeded()

        func findStack(_ view: UIView) -> UIStackView? {
            if let stack = view as? UIStackView, stack.arrangedSubviews.contains(where: { $0 is MobileComponentViews }) {
                return stack
            }
            for child in view.subviews {
                if let found = findStack(child) { return found }
            }
            return nil
        }
        let stack = findStack(controller.view)
        check(stack != nil, "missing form content stack")
        let compIndex = stack?.arrangedSubviews.firstIndex { $0 is MobileComponentViews } ?? -1
        let cardIndex = stack?.arrangedSubviews.firstIndex { $0 is MobileGroupedCardView } ?? -1
        check(compIndex >= 0 && cardIndex > compIndex, "componentsFirst must place components (\(compIndex)) before grouped fields (\(cardIndex))")

        var doneOK: Bool?
        controller.perform("create") { doneOK = $0 }
        waitUntil(3.0) { doneOK != nil }
        check(doneOK == true, "commit action must succeed after flush")
        check(TestFlushComponentView.events == ["flush:main", "dispatch:create"], "expected flush before dispatch, got \(TestFlushComponentView.events)")

        TestFlushComponentView.events = []
        TestFlushComponentView.flushResult = false
        var failOK: Bool?
        controller.perform("create") { failOK = $0 }
        waitUntil(3.0) { failOK != nil }
        check(failOK == false, "commit action must abort when flush fails")
        check(TestFlushComponentView.events == ["flush:main"], "dispatch must not run after failed flush, got \(TestFlushComponentView.events)")

        // 3. Multi-editor convergence flush revisits an earlier editor mutated during a later editor's flush.
        TestFlushComponentView.events = []
        TestFlushComponentView.flushResult = true
        let multiHost = MobileComponentViews(compact: false)
        let multiData = Data(#"""
        [
          {"id": "first", "name": "test.flush/v1", "payload": "{\"id\":\"first\"}"},
          {"id": "second", "name": "test.flush/v1", "payload": "{\"id\":\"second\"}"}
        ]
        """#.utf8)
        let multiModels = try decoder.decode([MobileComponent].self, from: multiData)
        multiHost.reconcile(multiModels)
        TestFlushComponentView.onSecondFlushEdit = {
            TestFlushComponentView.instances["first"]?.dirty = true
        }
        var multiOK: Bool?
        multiHost.flush { multiOK = $0 }
        waitUntil(3.0) { multiOK != nil }
        check(multiOK == true && TestFlushComponentView.events == ["flush:first", "flush:second", "flush:first"],
              "multi-editor convergence flush must revisit dirty earlier editor, got \(TestFlushComponentView.events)")
        // Directly exercise flushAll convergence with a slotted screen too.
        let slotScreenData = Data(#"""
        {
          "route": "/slotted",
          "title": "Slotted",
          "actions": [{"id": "create", "label": "Create", "primary": true, "commit": true}],
          "view": {"kind": "slot", "componentId": "slot-ed"},
          "components": [
            {"id": "slot-ed", "name": "test.flush/v1", "payload": "{\"id\":\"slotted\"}"}
          ]
        }
        """#.utf8)
        TestFlushComponentView.events = []
        TestFlushComponentView.flushResult = true
        let slotController = NativeScreenController(try decoder.decode(MobileScreen.self, from: slotScreenData), host: formHost)
        formWindow.rootViewController = UINavigationController(rootViewController: slotController)
        slotController.loadViewIfNeeded()
        slotController.view.layoutIfNeeded()
        var slotOK: Bool?
        slotController.perform("create") { slotOK = $0 }
        waitUntil(3.0) { slotOK != nil }
        check(slotOK == true && TestFlushComponentView.events == ["flush:slotted", "dispatch:create"],
              "slotted editor must flush before commit, got \(TestFlushComponentView.events)")
    }
}
`
