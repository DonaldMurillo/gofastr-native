package nativeui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const viewSecureSample = "hunter2-view-secret"

// viewOrdinaryAsk is a value of the ordinary "rename" input that makes its
// action ask for confirmation.
const viewOrdinaryAsk = "Ada Lovelace"

// viewSecureFixture opens a screen whose view holds a secure text input
// (submit "login", change "typing") beside an ordinary slider ("vol") and
// an ordinary text input ("rename").
func viewSecureFixture(t *testing.T, observer Observer, respond func(Request)) (*Runtime, func(Command) Reply, Command) {
	t.Helper()
	ctx := context.Background()
	screen := func(context.Context, Request) (Screen, error) {
		root := VStack(8,
			TextInputNode("Password", "", "", "login", map[string]string{"form": "sign-in"}).WithID("password").AsSecure(),
			SliderNode("Volume", 1, 0, 10, 1, "vol", nil).WithID("volume"),
			TextInputNode("Name", "", "", "rename", nil).WithID("name"),
		)
		root.Children[0].ChangeAction = "typing"
		return Screen{Title: "Sign in", View: &root}, nil
	}
	presentation := &Presentation{ID: "confirm", Kind: PresentationConfirmation, Title: "Continue?",
		Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}
	app, err := New("/login", Route{Path: "/login", Screen: screen,
		Actions: map[string]Handle{
			"login": func(_ context.Context, request Request) (Result, error) {
				if request.Values["value"] != viewSecureSample || request.Values["form"] != "sign-in" {
					t.Error("the login action did not receive the secure input")
				}
				return Result{Presentation: presentation}, nil
			},
			"typing": func(_ context.Context, request Request) (Result, error) {
				if request.Values["value"] != viewSecureSample {
					t.Error("the change action did not receive the secure input")
				}
				return Result{}, nil
			},
			"vol": func(context.Context, Request) (Result, error) { return Result{}, nil },
			"rename": func(_ context.Context, request Request) (Result, error) {
				if request.Values["value"] == viewOrdinaryAsk {
					return Result{Presentation: presentation}, nil
				}
				return Result{}, nil
			},
		},
		Presentations: map[string]Respond{"confirm": func(_ context.Context, request Request, _ PresentationResult) (Result, error) {
			respond(request)
			return Result{}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime(app, RuntimeOptions{Observer: observer})
	if err != nil {
		t.Fatal(err)
	}
	send := func(command Command) Reply {
		t.Helper()
		command.Version = ProtocolVersion
		encoded, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := rt.CommandJSON(ctx, string(encoded))
		if err != nil {
			t.Fatal(err)
		}
		var reply Reply
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, viewSecureSample) {
			t.Fatalf("a %s reply contained the secure input", command.Kind)
		}
		return reply
	}
	capabilities := map[Capability]Support{CapabilityView: SupportAvailable, CapabilityViewPatch: SupportAvailable,
		CapabilityPresentation: SupportAvailable, CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}
	hello := send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: capabilities}})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/login"})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}
	return rt, send, Command{Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
}

// findString walks v, including unexported fields, maps and pointers, and
// reports the path of the first string that contains needle.
func findString(v reflect.Value, needle, path string, seen map[uintptr]bool) string {
	switch v.Kind() {
	case reflect.String:
		if strings.Contains(v.String(), needle) {
			return path
		}
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return ""
		}
		if v.Kind() != reflect.Slice {
			if seen[v.Pointer()] {
				return ""
			}
			seen[v.Pointer()] = true
		}
		switch v.Kind() {
		case reflect.Pointer:
			return findString(v.Elem(), needle, path, seen)
		case reflect.Map:
			iter := v.MapRange()
			for iter.Next() {
				if found := findString(iter.Key(), needle, path+"[key]", seen); found != "" {
					return found
				}
				if found := findString(iter.Value(), needle, path+"["+keyName(iter.Key())+"]", seen); found != "" {
					return found
				}
			}
		default:
			if v.Type().Elem().Kind() == reflect.Uint8 {
				if strings.Contains(string(v.Bytes()), needle) {
					return path
				}
				return ""
			}
			for i := range v.Len() {
				if found := findString(v.Index(i), needle, path+"[]", seen); found != "" {
					return found
				}
			}
		}
	case reflect.Array:
		for i := range v.Len() {
			if found := findString(v.Index(i), needle, path+"[]", seen); found != "" {
				return found
			}
		}
	case reflect.Interface:
		if !v.IsNil() {
			return findString(v.Elem(), needle, path, seen)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if found := findString(v.Field(i), needle, path+"."+v.Type().Field(i).Name, seen); found != "" {
				return found
			}
		}
	}
	return ""
}

func keyName(key reflect.Value) string {
	if key.Kind() == reflect.String {
		return key.String()
	}
	return key.Kind().String()
}

func TestSecureViewTextInputIsNotKeptInReceipts(t *testing.T) {
	var events []TraceEvent
	responded := false
	rt, send, base := viewSecureFixture(t, func(event TraceEvent) { events = append(events, event) }, func(request Request) {
		responded = true
		if _, kept := request.Values["value"]; kept {
			t.Error("the presentation response received the secure input from the earlier action")
		}
	})
	retained := func(stage string) {
		t.Helper()
		if path := findString(reflect.ValueOf(rt), viewSecureSample, "runtime", map[uintptr]bool{}); path != "" {
			t.Fatalf("after %s the runtime kept the secure input at %s", stage, path)
		}
	}

	change := base
	change.Kind, change.RequestID, change.Action = "action", "change", "typing"
	change.Values = map[string]string{"form": "sign-in", "value": viewSecureSample}
	if reply := send(change); reply.Error != nil {
		t.Fatalf("change action: %+v", reply.Error)
	}
	change.Kind = "complete"
	if reply := send(change); reply.Error != nil {
		t.Fatalf("complete change: %+v", reply.Error)
	}
	retained("a change action")

	login := base
	login.Kind, login.RequestID, login.Action = "action", "login", "login"
	login.Values = map[string]string{"form": "sign-in", "value": viewSecureSample}
	if reply := send(login); reply.Error != nil {
		t.Fatalf("login: %+v", reply.Error)
	}
	retained("a submit action")
	session := rt.sessions[base.Instance]
	if record := session.actions["login"]; record == nil || record.values["form"] != "sign-in" || record.inputValues["form"] != "sign-in" {
		t.Fatal("the receipt lost the ordinary action values")
	}
	// A retry is still matched against the whole submission.
	if reply := send(login); reply.Error != nil {
		t.Fatalf("retry: %+v", reply.Error)
	}
	other := login
	other.Values = map[string]string{"form": "sign-in", "value": "other example"}
	if reply := send(other); reply.Error == nil || reply.Error.Code != "conflict" {
		t.Fatalf("a different secure input reused the request identity: %+v", reply)
	}

	// A renderer that repeats the action's values in a continuation must
	// not leave them in the continuation receipt either.
	login.Kind = "complete"
	presented := send(login)
	if presented.Error != nil || presented.PresentationID == "" {
		t.Fatalf("presentation was not admitted: %+v", presented)
	}
	respond := base
	respond.Kind, respond.RequestID, respond.PresentationID, respond.Choice = "respond", "respond", presented.PresentationID, "yes"
	respond.Values = map[string]string{"value": viewSecureSample}
	if reply := send(respond); reply.Error != nil || !responded {
		t.Fatalf("respond: %+v", reply)
	}
	respond.Kind = "complete"
	if reply := send(respond); reply.Error != nil {
		t.Fatalf("complete respond: %+v", reply.Error)
	}
	retained("a presentation response")

	// An ordinary control's value is still kept for replay.
	slider := base
	slider.Kind, slider.RequestID, slider.Action = "action", "slider", "vol"
	slider.Values = map[string]string{"value": "3"}
	if reply := send(slider); reply.Error != nil {
		t.Fatalf("slider: %+v", reply.Error)
	}
	if record := session.actions["slider"]; record == nil || record.values["value"] != "3" || record.inputValues["value"] != "3" {
		t.Fatal("an ordinary control's value was dropped from its receipt")
	}
	slider.Kind = "complete"
	if reply := send(slider); reply.Error != nil {
		t.Fatalf("complete slider: %+v", reply.Error)
	}
	rename := base
	rename.Kind, rename.RequestID, rename.Action = "action", "rename", "rename"
	rename.Values = map[string]string{"value": "Ada"}
	if reply := send(rename); reply.Error != nil {
		t.Fatalf("rename: %+v", reply.Error)
	}
	if record := session.actions["rename"]; record == nil || record.values["value"] != "Ada" || record.inputValues["value"] != "Ada" {
		t.Fatal("an ordinary text input's value was dropped from its receipt")
	}

	for name, data := range map[string]any{"trace events": events, "Inspect": rt.Inspect()} {
		encoded, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), viewSecureSample) {
			t.Fatalf("%s contained the secure input", name)
		}
	}
	if len(events) == 0 {
		t.Fatal("the trace observer did not run")
	}
}

// TestSecureRetryHashIsKeyedPerRuntime checks that the hash a receipt keeps
// for a submission with secure input is keyed: it is not the plain SHA-256
// of the submission, which could be checked against guessed passwords, and
// two runtimes hash the same submission differently.
func TestSecureRetryHashIsKeyedPerRuntime(t *testing.T) {
	values := map[string]string{"form": "sign-in", "value": viewSecureSample}
	encoded, err := json.Marshal(struct{ Values, DraftNumbers map[string]string }{values, nil})
	if err != nil {
		t.Fatal(err)
	}
	plain := sha256.Sum256(encoded)
	var hashes [][sha256.Size]byte
	for range 2 {
		rt, send, base := viewSecureFixture(t, nil, func(Request) {})
		login := base
		login.Kind, login.RequestID, login.Action, login.Values = "action", "login", "login", values
		if reply := send(login); reply.Error != nil {
			t.Fatalf("login: %+v", reply.Error)
		}
		record := rt.sessions[base.Instance].actions["login"]
		if record == nil || record.actionValues == ([sha256.Size]byte{}) {
			t.Fatal("the receipt has no retry hash for a submission with secure input")
		}
		if record.actionValues == plain {
			t.Fatal("the retry hash is the unkeyed SHA-256 of the submission")
		}
		hashes = append(hashes, record.actionValues)
	}
	if hashes[0] == hashes[1] {
		t.Fatal("two runtimes share a retry hash key")
	}
}

// TestRespondAfterOrdinaryViewActionKeepsValue checks that a secure input on
// the screen drops "value" only from a secure input's actions: a presentation
// response after an ordinary text input's action still gets its value.
func TestRespondAfterOrdinaryViewActionKeepsValue(t *testing.T) {
	var got []map[string]string
	rt, send, base := viewSecureFixture(t, nil, func(request Request) { got = append(got, request.Values) })
	for i, repeat := range []map[string]string{nil, {"value": viewOrdinaryAsk}} {
		id := strconv.Itoa(i)
		rename := base
		rename.Kind, rename.RequestID, rename.Action = "action", "rename-"+id, "rename"
		rename.Values = map[string]string{"value": viewOrdinaryAsk}
		if reply := send(rename); reply.Error != nil {
			t.Fatalf("rename: %+v", reply.Error)
		}
		if record := rt.sessions[base.Instance].actions[rename.RequestID]; record == nil || record.inputValues["value"] != viewOrdinaryAsk {
			t.Fatal("an ordinary text input's value was dropped from its receipt")
		}
		rename.Kind = "complete"
		presented := send(rename)
		if presented.Error != nil || presented.PresentationID == "" {
			t.Fatalf("presentation was not admitted: %+v", presented)
		}
		respond := base
		respond.Kind, respond.RequestID, respond.PresentationID, respond.Choice = "respond", "respond-"+id, presented.PresentationID, "yes"
		respond.Values = repeat
		if reply := send(respond); reply.Error != nil {
			t.Fatalf("respond: %+v", reply.Error)
		}
		if len(got) != i+1 || got[i]["value"] != viewOrdinaryAsk {
			t.Fatalf("respond %d after an ordinary action got values %v, want value %q", i, got, viewOrdinaryAsk)
		}
		respond.Kind = "complete"
		if reply := send(respond); reply.Error != nil {
			t.Fatalf("complete respond: %+v", reply.Error)
		}
	}
}

// TestViewPatchCarriesEachTextInputAndOverlayField changes one set-value or
// set-open field at a time: DiffView must send it and ApplyViewPatch, which
// the desktop renderer uses, must apply it. A field that turns secure must
// not stay plain text on any renderer.
func TestViewPatchCarriesEachTextInputAndOverlayField(t *testing.T) {
	input := TextInputNode("Password", "", "", "login", nil).WithID("password")
	overlay := OverlayNode(true, "sheet", "", TextNode("Hello", nil)).WithID("sheet")
	for name, change := range map[string]func(input, overlay *View){
		"secure":        func(input, _ *View) { input.Secure = true },
		"value":         func(input, _ *View) { input.Value = "Ada" },
		"placeholder":   func(input, _ *View) { input.Placeholder = "Hint" },
		"keyboard":      func(input, _ *View) { input.Keyboard = "email" },
		"maxLength":     func(input, _ *View) { input.MaxLength = 12 },
		"changeAction":  func(input, _ *View) { input.ChangeAction = "login" },
		"dismissAction": func(_, overlay *View) { overlay.DismissAction = "login" },
		"backdropHex":   func(_, overlay *View) { overlay.BackdropHex = "#00000080" },
	} {
		t.Run(name, func(t *testing.T) {
			before := VStack(8, input, overlay).WithID("root")
			after := VStack(8, input, overlay).WithID("root")
			change(&after.Children[0], &after.Children[1])
			patch, ok := DiffView(&before, &after)
			if !ok || patch == nil || len(patch.Ops) != 1 {
				t.Fatalf("DiffView sent %+v", patch)
			}
			applied, err := ApplyViewPatch(&before, patch)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(*applied, after) {
				t.Fatalf("ApplyViewPatch = %+v, want %+v", *applied, after)
			}
		})
	}
}
