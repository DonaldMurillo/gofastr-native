package nativeui

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
)

func speechTestFixture(t *testing.T, definition *ServiceRequest, handler ServiceRespond, hello Hello) (*Runtime, Command) {
	t.Helper()
	app, err := New("/editor", Route{
		Path: "/editor",
		Screen: func(context.Context, Request) (Screen, error) {
			return Screen{
				Title:   "Speech",
				Actions: []Action{{ID: "start", Label: "Start"}},
				Form:    &Form{Fields: []Field{{Key: "body", Kind: "multiline", Label: "Body", Value: "saved"}}},
			}, nil
		},
		Actions: map[string]Handle{
			"start": func(context.Context, Request) (Result, error) { return Result{Service: definition}, nil },
		},
		Services: map[string]ServiceRespond{"device": handler},
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewRuntime(app, RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	reply := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	opened := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: reply.Connection, Route: "/editor"})
	if opened.Error != nil {
		t.Fatal(opened.Error)
	}
	return runtime, Command{
		Connection: reply.Connection,
		Instance:   opened.Instance,
		Revision:   1,
		Values:     map[string]string{"body": "saved"},
	}
}

func TestDesktopTextToSpeechAdmissionAndOutcomes(t *testing.T) {
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			for _, status := range []EffectStatus{EffectCompleted, EffectCancelled, EffectUnsupported, EffectFailed} {
				t.Run(string(status), func(t *testing.T) {
					var calls atomic.Int32
					definition := &ServiceRequest{ID: "device", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello Windows", Language: "en-US"}}
					hello := Hello{
						Minimum:  1,
						Maximum:  1,
						Renderer: renderer,
						Capabilities: map[Capability]Support{
							CapabilityNavigation:   SupportAvailable,
							CapabilityEditor:       SupportAvailable,
							CapabilityTextToSpeech: SupportAvailable,
						},
						Operations: map[Capability][]string{
							CapabilityTextToSpeech: {string(speech.Speak)},
						},
					}
					runtime, command := speechTestFixture(t, definition, func(_ context.Context, request Request, outcome ServiceResult) (Result, error) {
						calls.Add(1)
						if request.Values["body"] != "newer draft" || outcome.Status != status || outcome.Transcript != "" {
							t.Errorf("unexpected continuation input: values=%v outcome=%+v", request.Values, outcome)
						}
						return Result{Announcement: string(outcome.Status)}, nil
					}, hello)

					shown := admitService(t, runtime, command)
					if shown.ServiceID == "" || shown.Response == nil || shown.Response.Service == nil || shown.Response.Service.Speech == nil {
						t.Fatalf("speech request was not admitted: %+v", shown)
					}

					// Synthesis must reject any transcript on completion.
					bad := command
					bad.Kind, bad.RequestID, bad.ServiceID, bad.Revision = "service-result", "bad-transcript", shown.ServiceID, 2
					bad.Values = map[string]string{"body": "newer draft"}
					bad.ServiceResult = &ServiceResult{Status: EffectCompleted, Transcript: "unexpected"}
					if reply := serviceCommand(t, context.Background(), runtime, bad); reply.Error == nil || reply.Error.Code != "validation" || calls.Load() != 0 {
						t.Fatalf("transcript on synthesis was not rejected: %+v", reply)
					}

					command.Kind, command.RequestID, command.ServiceID, command.Revision = "service-result", "settled", shown.ServiceID, 2
					command.Values = map[string]string{"body": "newer draft"}
					command.ServiceResult = &ServiceResult{Status: status}
					reply := serviceCommand(t, context.Background(), runtime, command)
					if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != string(status) || calls.Load() != 1 {
						t.Fatalf("unexpected settlement reply: %+v (calls=%d)", reply, calls.Load())
					}
				})
			}
		})
	}
}

func TestDesktopSpeechCannotRestartFromCancellation(t *testing.T) {
	for _, renderer := range []string{"win32", "gpu"} {
		t.Run(renderer, func(t *testing.T) {
			definition := &ServiceRequest{ID: "device", Speech: &speech.Request{Operation: speech.Speak, Text: "Hello"}}
			runtime, command := speechTestFixture(t, definition, func(_ context.Context, _ Request, outcome ServiceResult) (Result, error) {
				if outcome.Status != EffectCancelled {
					t.Errorf("continuation got %q, want cancelled", outcome.Status)
				}
				return Result{Service: definition}, nil
			}, Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
				Capabilities: map[Capability]Support{
					CapabilityNavigation:   SupportAvailable,
					CapabilityEditor:       SupportAvailable,
					CapabilityTextToSpeech: SupportAvailable,
				},
				Operations: map[Capability][]string{CapabilityTextToSpeech: {string(speech.Speak)}},
			})
			shown := admitService(t, runtime, command)
			command.Kind, command.RequestID, command.ServiceID = "service-result", "cancelled", shown.ServiceID
			command.ServiceResult = &ServiceResult{Status: EffectCancelled}
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind, command.ServiceID, command.ServiceResult = "complete", "", nil
			reply := serviceCommand(t, t.Context(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "invalid_request" || reply.ServiceID != "" ||
				reply.Response == nil || reply.Response.Service != nil {
				t.Fatalf("cancellation continuation must not admit playback: %+v", reply)
			}
			// The refusal must release the cancelled task so a new action can speak.
			command.Kind, command.RequestID, command.Action = "action", "speak-again", "start"
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || reply.ServiceID == "" || reply.ServiceID == shown.ServiceID {
				t.Fatalf("new explicit action was not admitted: %+v", reply)
			}
		})
	}
}

func speechHello(renderer string) Hello {
	return Hello{Minimum: 1, Maximum: 1, Renderer: renderer,
		Capabilities: map[Capability]Support{CapabilityNavigation: SupportAvailable, CapabilityEditor: SupportAvailable,
			CapabilityTextToSpeech: SupportAvailable, CapabilitySpeechRecognition: SupportAvailable, CapabilitySpeechPolicy: SupportAvailable},
		Operations: map[Capability][]string{CapabilityTextToSpeech: {"speak"}, CapabilitySpeechRecognition: {"recognize"}},
	}
}

func checkSpeechAdmission(t *testing.T, runtime *Runtime, command Command, withhold bool) Reply {
	t.Helper()
	command.Kind, command.RequestID, command.Action = "action", "start", "start"
	for range 2 {
		reply := serviceCommand(t, t.Context(), runtime, command)
		if reply.Error != nil || reply.ServiceID != "" || reply.Response == nil {
			t.Fatalf("before admission: %+v", reply)
		}
		if withhold && reply.Response.Service != nil {
			t.Fatal("speech request exposed before admission")
		}
	}
	command.Kind = "complete"
	return serviceCommand(t, t.Context(), runtime, command)
}

func checkSpeechRefusal(t *testing.T, reply Reply) {
	t.Helper()
	if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" || reply.Response == nil || reply.Response.Service != nil {
		t.Fatalf("expected unsupported without a speech request: %+v", reply)
	}
}

func TestSpeechPolicyAdmission(t *testing.T) {
	for _, renderer := range []string{"android", "uikit"} {
		for _, request := range []speech.Request{{Operation: speech.Speak, Text: "Hello"}, {Operation: speech.Recognize}} {
			for _, policy := range []speech.Policy{"", speech.Default, speech.PreferOnDevice, speech.RequireOnDevice} {
				t.Run(renderer+"/"+string(request.Operation)+"/"+string(policy), func(t *testing.T) {
					request.Policy = policy
					want := ServiceResult{Status: EffectCompleted}
					if request.Operation == speech.Recognize {
						want.Transcript = "hello"
					}
					if policy == speech.RequireOnDevice {
						want = ServiceResult{Status: EffectUnsupported}
					}
					hello := speechHello(renderer)
					if renderer == "android" {
						hello.Operations = nil
					}
					var got ServiceResult
					runtime, command := speechTestFixture(t, &ServiceRequest{ID: "device", Speech: &request}, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
						got = result
						return Result{}, nil
					}, hello)
					shown := checkSpeechAdmission(t, runtime, command, policy == speech.RequireOnDevice || renderer == "uikit")
					if renderer == "uikit" && policy == "" {
						checkSpeechRefusal(t, shown)
						return
					}
					if shown.Error != nil || shown.ServiceID == "" || shown.Response == nil || shown.Response.Service == nil ||
						shown.Response.Service.Speech == nil || *shown.Response.Service.Speech != request {
						t.Fatalf("admission: %+v", shown)
					}
					command.Kind, command.RequestID, command.ServiceID, command.ServiceResult = "service-result", "answer", shown.ServiceID, &want
					if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("settlement: %+v, %+v", reply, got)
					}
				})
			}
		}
	}
}

func TestRequiredSpeechNeedsAndroidCapability(t *testing.T) {
	for _, request := range []speech.Request{
		{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice},
		{Operation: speech.Recognize, Policy: speech.RequireOnDevice},
	} {
		t.Run(string(request.Operation), func(t *testing.T) {
			hello := speechHello("android")
			hello.Operations = nil
			definition := &ServiceRequest{ID: "device", Speech: &request}
			hello.Capabilities[definition.capability()] = SupportUnavailable
			runtime, command := speechTestFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Fatal("unexpected continuation")
				return Result{}, nil
			}, hello)
			checkSpeechRefusal(t, checkSpeechAdmission(t, runtime, command, true))
		})
	}
}

func TestSpeechRefusesUnawareProviders(t *testing.T) {
	for _, renderer := range []string{"android", "uikit", "gpu", "win32", "webview"} {
		requests := []speech.Request{{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice}, {Operation: speech.Recognize, Policy: speech.RequireOnDevice}, {Operation: speech.RecognitionStatus}, {Operation: speech.SynthesisStatus}}
		if renderer == "uikit" {
			requests = append(requests, speech.Request{Operation: speech.Speak, Text: "Hello"}, speech.Request{Operation: speech.Recognize})
		}
		for _, request := range requests {
			t.Run(renderer+"/"+string(request.Operation)+"/"+string(request.Policy), func(t *testing.T) {
				hello := speechHello(renderer)
				if renderer == "android" || renderer == "uikit" {
					delete(hello.Capabilities, CapabilitySpeechPolicy)
				}
				runtime, command := speechTestFixture(t, &ServiceRequest{ID: "device", Speech: &request}, func(context.Context, Request, ServiceResult) (Result, error) {
					t.Error("unexpected continuation")
					return Result{}, nil
				}, hello)
				checkSpeechRefusal(t, checkSpeechAdmission(t, runtime, command, request.Policy == speech.RequireOnDevice))
			})
		}
	}
}

func TestSpeechCapabilitiesWithoutConfiguration(t *testing.T) {
	request := &ServiceRequest{ID: "device", Speech: &speech.Request{Operation: speech.RecognitionStatus, Language: "en-US"}}
	caps := &speech.Capabilities{Provider: "system", ProviderAvailable: true, Microphone: speech.Undetermined, Recognition: speech.Denied, Language: speech.Available, OnDevice: speech.Unknown, SupportedLanguages: []string{"en-US"}}
	for _, renderer := range []string{"android", "uikit"} {
		hello := speechHello(renderer)
		delete(hello.Capabilities, CapabilitySpeechRecognition)
		delete(hello.Operations, CapabilitySpeechRecognition)
		var got *speech.Capabilities
		runtime, command := speechTestFixture(t, request, func(_ context.Context, _ Request, result ServiceResult) (Result, error) {
			got = result.SpeechCapabilities
			return Result{}, nil
		}, hello)
		shown := admitService(t, runtime, command)
		command.Kind, command.RequestID, command.ServiceID = "service-result", "status", shown.ServiceID
		command.ServiceResult = &ServiceResult{Status: EffectCompleted, SpeechCapabilities: caps}
		if reply := serviceCommand(t, t.Context(), runtime, command); reply.Error != nil || !reflect.DeepEqual(got, caps) {
			t.Fatalf("status: %+v, %+v", reply, got)
		}
	}
	for _, bad := range []ServiceResult{{Status: EffectCompleted}, {Status: EffectFailed, SpeechCapabilities: caps}, {Status: EffectCompleted, SpeechCapabilities: caps, Transcript: "text"}} {
		if request.accept(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	legacy := speech.Request{Operation: speech.Recognize}
	if data, err := json.Marshal(legacy); err != nil || string(data) != `{"operation":"recognize"}` {
		t.Fatalf("default changed: %s %v", data, err)
	}
	if (ServiceRequest{Speech: &legacy}).accept(ServiceResult{Status: EffectCompleted, Transcript: "hi", SpeechCapabilities: caps}) == nil {
		t.Fatal("unrelated capabilities accepted")
	}
}

func TestDesktopSpeechRefusesRecognizeAndUnadvertisedRenderers(t *testing.T) {
	baseCaps := func() map[Capability]Support {
		return map[Capability]Support{
			CapabilityNavigation: SupportAvailable,
			CapabilityEditor:     SupportAvailable,
		}
	}
	for _, tc := range []struct {
		name     string
		renderer string
		caps     map[Capability]Support
		ops      map[Capability][]string
		speech   *speech.Request
	}{
		{
			name:     "win32 without capability",
			renderer: "win32",
			caps:     baseCaps(),
			speech:   &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
		{
			name:     "gpu without operation",
			renderer: "gpu",
			caps: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityTextToSpeech: SupportAvailable,
			},
			speech: &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
		{
			name:     "win32 fallback capability refused",
			renderer: "win32",
			caps: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityTextToSpeech: SupportFallback,
			},
			ops:    map[Capability][]string{CapabilityTextToSpeech: {string(speech.Speak)}},
			speech: &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
		{
			name:     "win32 recognize refused even if advertised",
			renderer: "win32",
			caps: map[Capability]Support{
				CapabilityNavigation:        SupportAvailable,
				CapabilityEditor:            SupportAvailable,
				CapabilityTextToSpeech:      SupportAvailable,
				CapabilitySpeechRecognition: SupportAvailable,
			},
			ops: map[Capability][]string{
				CapabilityTextToSpeech:      {string(speech.Speak)},
				CapabilitySpeechRecognition: {string(speech.Recognize)},
			},
			speech: &speech.Request{Operation: speech.Recognize},
		},
		{
			name:     "gpu recognize refused",
			renderer: "gpu",
			caps: map[Capability]Support{
				CapabilityNavigation:        SupportAvailable,
				CapabilityEditor:            SupportAvailable,
				CapabilityTextToSpeech:      SupportAvailable,
				CapabilitySpeechRecognition: SupportAvailable,
			},
			ops: map[Capability][]string{
				CapabilityTextToSpeech:      {string(speech.Speak)},
				CapabilitySpeechRecognition: {string(speech.Recognize)},
			},
			speech: &speech.Request{Operation: speech.Recognize},
		},
		{
			name:     "appkit speak refused",
			renderer: "appkit",
			caps: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityTextToSpeech: SupportAvailable,
			},
			ops:    map[Capability][]string{CapabilityTextToSpeech: {string(speech.Speak)}},
			speech: &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
		{
			name:     "gtk speak refused",
			renderer: "gtk",
			caps: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityTextToSpeech: SupportAvailable,
			},
			ops:    map[Capability][]string{CapabilityTextToSpeech: {string(speech.Speak)}},
			speech: &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
		{
			name:     "webview speak refused",
			renderer: "webview",
			caps: map[Capability]Support{
				CapabilityNavigation:   SupportAvailable,
				CapabilityEditor:       SupportAvailable,
				CapabilityTextToSpeech: SupportAvailable,
			},
			ops:    map[Capability][]string{CapabilityTextToSpeech: {string(speech.Speak)}},
			speech: &speech.Request{Operation: speech.Speak, Text: "Hello"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := &ServiceRequest{ID: "device", Speech: tc.speech}
			runtime, command := speechTestFixture(t, definition, func(context.Context, Request, ServiceResult) (Result, error) {
				t.Error("refused speech request invoked continuation")
				return Result{}, nil
			}, Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: tc.caps, Operations: tc.ops})
			command.Kind, command.RequestID, command.Action = "action", "start", "start"
			if reply := serviceCommand(t, context.Background(), runtime, command); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			command.Kind = "complete"
			reply := serviceCommand(t, context.Background(), runtime, command)
			if reply.Error == nil || reply.Error.Code != "unsupported" || reply.ServiceID != "" {
				t.Fatalf("expected unsupported refusal, got %+v", reply)
			}
		})
	}
}

func TestDispatchJSONRefusesRequiredOnDeviceSpeech(t *testing.T) {
	for _, tc := range []struct {
		name   string
		speech *speech.Request
	}{
		{
			name:   "speak",
			speech: &speech.Request{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice},
		},
		{
			name:   "recognize",
			speech: &speech.Request{Operation: speech.Recognize, Language: "en-US", Policy: speech.RequireOnDevice},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := &ServiceRequest{ID: "device", Speech: tc.speech}
			app, err := New("/editor", Route{
				Path: "/editor",
				Screen: func(context.Context, Request) (Screen, error) {
					return Screen{Title: "Editor", Text: "Speech", Actions: []Action{{ID: "start", Label: "Start"}}}, nil
				},
				Actions: map[string]Handle{
					"start": func(context.Context, Request) (Result, error) {
						return Result{Service: definition}, nil
					},
				},
				Services: map[string]ServiceRespond{
					"device": func(context.Context, Request, ServiceResult) (Result, error) {
						return Result{}, nil
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}

			payload, err := app.DispatchJSON(context.Background(), "/editor", "start", "{}")
			var actionErr *ActionError
			if !errors.As(err, &actionErr) || actionErr.Code != "unsupported" {
				t.Fatalf("expected typed unsupported error, got payload=%q err=%v", payload, err)
			}
			if payload != "" {
				t.Fatalf("expected empty payload on refusal, got %q", payload)
			}

			// Negotiated Runtime admission on mobile still delivers the speech request on complete.
			for _, renderer := range []string{"android", "uikit"} {
				runtime, err := NewRuntime(app, RuntimeOptions{})
				if err != nil {
					t.Fatal(err)
				}
				hello := speechHello(renderer)
				session := serviceCommand(t, context.Background(), runtime, Command{Kind: "hello", Hello: &hello})
				if session.Error != nil {
					t.Fatal(session.Error)
				}
				opened := serviceCommand(t, context.Background(), runtime, Command{Kind: "open", Connection: session.Connection, Route: "/editor"})
				if opened.Error != nil {
					t.Fatal(opened.Error)
				}
				cmd := Command{Kind: "action", Connection: session.Connection, Instance: opened.Instance, RequestID: "start", Action: "start"}
				actionReply := serviceCommand(t, context.Background(), runtime, cmd)
				if actionReply.Error != nil || actionReply.Response == nil || actionReply.Response.Service != nil {
					t.Fatalf("%s: expected service withheld on initial action, got %+v", renderer, actionReply)
				}
				cmd.Kind = "complete"
				admitted := serviceCommand(t, context.Background(), runtime, cmd)
				if admitted.Error != nil || admitted.ServiceID == "" || admitted.Response == nil || admitted.Response.Service == nil || admitted.Response.Service.Speech == nil {
					t.Fatalf("%s: expected admitted speech on complete, got %+v", renderer, admitted)
				}
				if admitted.Response.Service.Speech.Policy != speech.RequireOnDevice || admitted.Response.Service.Speech.Operation != tc.speech.Operation {
					t.Fatalf("%s: unexpected admitted speech %+v", renderer, admitted.Response.Service.Speech)
				}
			}
		})
	}
}
