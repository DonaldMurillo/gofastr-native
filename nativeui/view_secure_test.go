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

const (
	viewSecureSample = "hunter2-view-secret"
	viewOrdinaryAsk  = "Ada Lovelace"
)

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
	presentation := &Presentation{ID: "confirm", Kind: PresentationConfirmation, Title: "Continue?", Choices: []PresentationChoice{{ID: "yes", Label: "Yes"}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}}
	app, err := New("/login", Route{
		Path: "/login", Screen: screen,
		Actions: map[string]Handle{
			"login": func(_ context.Context, req Request) (Result, error) {
				if req.Values["value"] != viewSecureSample || req.Values["form"] != "sign-in" {
					t.Error("the login action did not receive the secure input")
				}
				return Result{Presentation: presentation}, nil
			},
			"typing": func(_ context.Context, req Request) (Result, error) {
				if req.Values["value"] != viewSecureSample {
					t.Error("the change action did not receive the secure input")
				}
				return Result{}, nil
			},
			"vol": func(context.Context, Request) (Result, error) { return Result{}, nil },
			"rename": func(_ context.Context, req Request) (Result, error) {
				if req.Values["value"] == viewOrdinaryAsk {
					return Result{Presentation: presentation}, nil
				}
				return Result{}, nil
			},
		},
		Presentations: map[string]Respond{"confirm": func(_ context.Context, req Request, _ PresentationResult) (Result, error) {
			respond(req)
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
	send := func(cmd Command) Reply {
		t.Helper()
		cmd.Version = ProtocolVersion
		encoded, err := json.Marshal(cmd)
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
			t.Fatalf("a %s reply contained the secure input", cmd.Kind)
		}
		return reply
	}
	caps := map[Capability]Support{CapabilityView: SupportAvailable, CapabilityViewPatch: SupportAvailable, CapabilityPresentation: SupportAvailable, CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable}
	hello := send(Command{Kind: "hello", Hello: &Hello{Minimum: 1, Maximum: 1, Renderer: "android", Capabilities: caps}})
	if hello.Error != nil {
		t.Fatalf("hello: %+v", hello.Error)
	}
	opened := send(Command{Kind: "open", Connection: hello.Connection, Route: "/login"})
	if opened.Error != nil {
		t.Fatalf("open: %+v", opened.Error)
	}
	return rt, send, Command{Connection: hello.Connection, Instance: opened.Instance, Revision: 1}
}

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
			for iter := v.MapRange(); iter.Next(); {
				if found := findString(iter.Key(), needle, path+"[key]", seen); found != "" {
					return found
				}
				k := iter.Key().Kind().String()
				if iter.Key().Kind() == reflect.String {
					k = iter.Key().String()
				}
				if found := findString(iter.Value(), needle, path+"["+k+"]", seen); found != "" {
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

func TestSecureViewTextInputIsNotKeptInReceipts(t *testing.T) {
	var events []TraceEvent
	responded := false
	rt, send, base := viewSecureFixture(t, func(event TraceEvent) { events = append(events, event) }, func(req Request) {
		responded = true
		if _, kept := req.Values["value"]; kept {
			t.Error("the presentation response received the secure input from the earlier action")
		}
	})
	retained := func(stage string) {
		t.Helper()
		if path := findString(reflect.ValueOf(rt), viewSecureSample, "runtime", map[uintptr]bool{}); path != "" {
			t.Fatalf("after %s the runtime kept the secure input at %s", stage, path)
		}
	}
	mustSend := func(cmd Command, label string) Reply {
		t.Helper()
		r := send(cmd)
		if r.Error != nil {
			t.Fatalf("%s: %+v", label, r.Error)
		}
		return r
	}

	change := base
	change.Kind, change.RequestID, change.Action, change.Values = "action", "change", "typing", map[string]string{"form": "sign-in", "value": viewSecureSample}
	mustSend(change, "change")
	change.Kind = "complete"
	mustSend(change, "complete change")
	retained("a change action")

	login := base
	login.Kind, login.RequestID, login.Action, login.Values = "action", "login", "login", map[string]string{"form": "sign-in", "value": viewSecureSample}
	mustSend(login, "login")
	retained("a submit action")
	session := rt.sessions[base.Instance]
	if rec := session.actions["login"]; rec == nil || rec.values["form"] != "sign-in" || rec.inputValues["form"] != "sign-in" {
		t.Fatal("the receipt lost the ordinary action values")
	}
	mustSend(login, "retry")
	other := login
	other.Values = map[string]string{"form": "sign-in", "value": "other example"}
	assertAudioErrCode(t, send(other), "conflict", "different secure input retry")

	login.Kind = "complete"
	presented := mustSend(login, "present")
	if presented.PresentationID == "" {
		t.Fatalf("presentation was not admitted: %+v", presented)
	}
	resp := base
	resp.Kind, resp.RequestID, resp.PresentationID, resp.Choice, resp.Values = "respond", "respond", presented.PresentationID, "yes", map[string]string{"value": viewSecureSample}
	mustSend(resp, "respond")
	if !responded {
		t.Fatal("presentation response handler did not run")
	}
	resp.Kind = "complete"
	mustSend(resp, "complete respond")
	retained("a presentation response")

	for _, tc := range []struct{ id, action, val string }{{"slider", "vol", "3"}, {"rename", "rename", "Ada"}} {
		cmd := base
		cmd.Kind, cmd.RequestID, cmd.Action, cmd.Values = "action", tc.id, tc.action, map[string]string{"value": tc.val}
		mustSend(cmd, tc.id)
		if rec := session.actions[tc.id]; rec == nil || rec.values["value"] != tc.val || rec.inputValues["value"] != tc.val {
			t.Fatalf("%s value dropped from receipt", tc.id)
		}
		if tc.id == "slider" {
			cmd.Kind = "complete"
			mustSend(cmd, "complete slider")
		}
	}
	for name, data := range map[string]any{"trace events": events, "Inspect": rt.Inspect()} {
		if encoded, err := json.Marshal(data); err != nil || strings.Contains(string(encoded), viewSecureSample) {
			t.Fatalf("%s leaked secure input or failed marshal: %v", name, err)
		}
	}
	if len(events) == 0 {
		t.Fatal("the trace observer did not run")
	}
}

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
		rec := rt.sessions[base.Instance].actions["login"]
		if rec == nil || rec.actionValues == ([sha256.Size]byte{}) || rec.actionValues == plain {
			t.Fatal("receipt hash missing or unkeyed SHA-256")
		}
		hashes = append(hashes, rec.actionValues)
	}
	if hashes[0] == hashes[1] {
		t.Fatal("two runtimes share a retry hash key")
	}
}

func TestRespondAfterOrdinaryViewActionKeepsValue(t *testing.T) {
	var got []map[string]string
	rt, send, base := viewSecureFixture(t, nil, func(req Request) { got = append(got, req.Values) })
	for i, repeat := range []map[string]string{nil, {"value": viewOrdinaryAsk}} {
		id := strconv.Itoa(i)
		rename := base
		rename.Kind, rename.RequestID, rename.Action, rename.Values = "action", "rename-"+id, "rename", map[string]string{"value": viewOrdinaryAsk}
		if r := send(rename); r.Error != nil {
			t.Fatalf("rename: %+v", r.Error)
		}
		if rec := rt.sessions[base.Instance].actions[rename.RequestID]; rec == nil || rec.inputValues["value"] != viewOrdinaryAsk {
			t.Fatal("an ordinary text input's value was dropped from its receipt")
		}
		rename.Kind = "complete"
		presented := send(rename)
		if presented.Error != nil || presented.PresentationID == "" {
			t.Fatalf("presentation was not admitted: %+v", presented)
		}
		resp := base
		resp.Kind, resp.RequestID, resp.PresentationID, resp.Choice, resp.Values = "respond", "respond-"+id, presented.PresentationID, "yes", repeat
		if r := send(resp); r.Error != nil || len(got) != i+1 || got[i]["value"] != viewOrdinaryAsk {
			t.Fatalf("respond %d: reply=%+v got=%v", i, r, got)
		}
		resp.Kind = "complete"
		if r := send(resp); r.Error != nil {
			t.Fatalf("complete respond: %+v", r.Error)
		}
	}
}

func TestViewPatchCarriesEachTextInputAndOverlayField(t *testing.T) {
	input := TextInputNode("Password", "", "", "login", nil).WithID("password")
	overlay := OverlayNode(true, "sheet", "", TextNode("Hello", nil)).WithID("sheet")
	for name, change := range map[string]func(input, overlay *View){
		"secure":        func(in, _ *View) { in.Secure = true },
		"value":         func(in, _ *View) { in.Value = "Ada" },
		"placeholder":   func(in, _ *View) { in.Placeholder = "Hint" },
		"keyboard":      func(in, _ *View) { in.Keyboard = "email" },
		"maxLength":     func(in, _ *View) { in.MaxLength = 12 },
		"changeAction":  func(in, _ *View) { in.ChangeAction = "login" },
		"dismissAction": func(_, ov *View) { ov.DismissAction = "login" },
		"backdropHex":   func(_, ov *View) { ov.BackdropHex = "#00000080" },
	} {
		t.Run(name, func(t *testing.T) {
			before, after := VStack(8, input, overlay).WithID("root"), VStack(8, input, overlay).WithID("root")
			change(&after.Children[0], &after.Children[1])
			patch, ok := DiffView(&before, &after)
			if !ok || patch == nil || len(patch.Ops) != 1 {
				t.Fatalf("DiffView sent %+v", patch)
			}
			if applied, err := ApplyViewPatch(&before, patch); err != nil || !reflect.DeepEqual(*applied, after) {
				t.Fatalf("ApplyViewPatch = %+v (%v), want %+v", applied, err, after)
			}
		})
	}
}
