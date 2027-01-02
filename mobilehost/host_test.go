package mobilehost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/ar"
	"github.com/DonaldMurillo/gofastr-native/device/bluetoothle"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/securestore"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	appui "github.com/DonaldMurillo/gofastr/core-ui/app"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/core/middleware"
	"github.com/DonaldMurillo/gofastr/core/schema"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/DonaldMurillo/gofastr/framework/uihost"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func testHost(t *testing.T, routes func(app *framework.App)) *Host {
	t.Helper()
	return testHostWithOrigin(t, "", routes)
}

func testHostWithOrigin(t *testing.T, origin string, routes func(app *framework.App)) *Host {
	t.Helper()
	t.Cleanup(func() { owner.SetExtractor(nil) })
	data, err := localapp.Open(t.TempDir())
	mustErr(t, err)
	t.Cleanup(func() { data.Close() })
	app := framework.NewApp(framework.WithoutDefaultMiddleware())
	routes(app)
	app.Mount(uihost.New(appui.NewApp("test")))
	h, err := New(app, Config{Data: data, Origin: origin})
	mustErr(t, err)
	mustErr(t, h.Start())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = h.Stop(ctx)
	})
	return h
}

func TestCookiesStayInTheJar(t *testing.T) {
	h := testHost(t, func(app *framework.App) {
		app.Router().Get("/set", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "v1", Path: "/", Secure: true, HttpOnly: true})
		}))
		app.Router().Get("/echo", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("s")
			if err != nil {
				_, _ = io.WriteString(w, "none")
				return
			}
			_, _ = io.WriteString(w, c.Value)
		}))
	})
	r, err := h.Do(context.Background(), &Request{URL: DefaultOrigin + "/set"})
	mustErr(t, err)
	if got := r.Header.Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("Set-Cookie leaked to the WebView: %v", got)
	}
	r, err = h.Do(context.Background(), &Request{URL: DefaultOrigin + "/echo"})
	mustErr(t, err)
	mustErrIf(t, string(r.Body) != "v1", "jar did not replay the Secure cookie: got %q", r.Body)
}

func TestForwardedProtoIsTheHosts(t *testing.T) {
	h := testHost(t, func(app *framework.App) {
		app.Router().Get("/proto", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, strings.Join(r.Header.Values("X-Forwarded-Proto"), ","))
		}))
	})
	r, err := h.Do(context.Background(), &Request{URL: DefaultOrigin + "/proto", Header: http.Header{"X-Forwarded-Proto": {"http"}}})
	mustErr(t, err)
	mustErrIf(t, string(r.Body) != "https", "X-Forwarded-Proto = %q, want exactly https", r.Body)
}

func TestOpenStreams(t *testing.T) {
	release := make(chan struct{})
	h := testHost(t, func(app *framework.App) {
		app.Router().Get("/events", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: one\n\n")
			w.(http.Flusher).Flush()
			<-release
			_, _ = io.WriteString(w, "data: two\n\n")
		}))
	})
	s, err := h.Open(context.Background(), &Request{URL: DefaultOrigin + "/events"})
	mustErr(t, err)
	defer s.Close()
	if s.Status != 200 || s.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream head = %d %q", s.Status, s.Header.Get("Content-Type"))
	}
	first, err := s.Read(0)
	mustErrIf(t, err != nil || string(first) != "data: one\n\n", "first chunk = %q, %v (want it before the handler finishes)", first, err)
	close(release)
	var rest []byte
	for {
		b, err := s.Read(0)
		rest = append(rest, b...)
		if errors.Is(err, io.EOF) {
			break
		}
		mustErr(t, err)
	}
	mustErrIf(t, string(rest) != "data: two\n\n", "rest = %q", rest)
}

func TestParseHeaderLinesDropsControlBytes(t *testing.T) {
	h := ParseHeaderLines("Accept: text/html\r\nX-Bad: a\x00b\nnocolon\nX-Ok:  v \n")
	mustErrIf(t, h.Get("Accept") != "text/html" || h.Get("X-Ok") != "v", "parsed %v", h)
	if _, ok := h["X-Bad"]; ok {
		t.Fatalf("a value with a NUL byte survived: %v", h)
	}
	if got := FormatHeaderLines(h); got != "Accept: text/html\nX-Ok: v\n" {
		t.Fatalf("format = %q", got)
	}
}

func TestStartNeedsAUIHost(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	data, err := localapp.Open(t.TempDir())
	mustErr(t, err)
	t.Cleanup(func() { data.Close() })
	h, err := New(framework.NewApp(framework.WithoutDefaultMiddleware()), Config{Data: data})
	mustErr(t, err)
	if err := h.Start(); err == nil || !strings.Contains(err.Error(), "uihost.UIHost") {
		t.Fatalf("Start without a UI host = %v, want the uihost refusal", err)
	}
}

func TestNewNeedsData(t *testing.T) {
	if _, err := New(framework.NewApp(), Config{}); err == nil {
		t.Fatal("New with no Data succeeded")
	}
}

func TestAppSeesHTTPS(t *testing.T) {
	h := testHost(t, func(app *framework.App) {
		app.Router().Get("/scheme", middleware.SecurityHeaders(middleware.SecurityHeadersConfig{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "%t", handler.IsHTTPS(r))
		})))
	})
	r, err := h.Do(context.Background(), &Request{URL: DefaultOrigin + "/scheme", Header: http.Header{"X-Forwarded-Proto": {"http"}}})
	mustErr(t, err)
	mustErrIf(t, string(r.Body) != "true", "handler.IsHTTPS = %s, want true", r.Body)
	if got := r.Header.Get("Strict-Transport-Security"); got == "" {
		t.Fatal("no Strict-Transport-Security: SecurityHeaders read the request as plaintext")
	}
}

const testSnapshotDocument = "01234567-89ab-cdef-0123-456789abcdef"

func snapshotCompletion() (nativeui.Command, nativeui.Reply) {
	return nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", RequestID: "read"}, nativeui.Reply{
		Version: nativeui.ProtocolVersion, RequestID: "read", ServiceID: "snapshot-admission",
		Response: &nativeui.Response{Result: nativeui.Result{Service: &nativeui.ServiceRequest{ID: "snapshot", Network: &network.Request{Operation: network.Status}}}}}
}

func TestAndroidSnapshotCommandRequiresMatchingCompletion(t *testing.T) {
	type exchange struct {
		in       BridgeRequest
		header   http.Header
		response FetchResponse
		reply    nativeui.Reply
	}
	for _, test := range []struct {
		name   string
		change func(*exchange)
	}{
		{name: "admitted completion"},
		{"non POST", func(e *exchange) { e.in.Method = http.MethodGet }},
		{"navigation", func(e *exchange) { e.in.Navigate = true }},
		{"wrong request URL", func(e *exchange) { e.in.URL = DefaultOrigin + "/other" }},
		{"wrong response URL", func(e *exchange) { e.response.URL = DefaultOrigin + "/other" }},
		{"redirected response", func(e *exchange) { e.response.Redirected = true }},
		{"non 200 status", func(e *exchange) { e.response.Status = http.StatusAccepted }},
		{"missing protocol header", func(e *exchange) { e.header.Del("X-GoFastr-Mobile-Protocol") }},
		{"mismatched request ID", func(e *exchange) { e.reply.RequestID = "other" }},
		{"reply error", func(e *exchange) { e.reply.Error = &nativeui.ActionError{Code: "validation"} }},
		{"invalid service", func(e *exchange) { e.reply.Response.Service.ID = "" }},
		{"refused iap", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "iap", IAP: &iap.Request{Operation: iap.Entitlements}}
		}},
		{"refused ar", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "ar", AR: &ar.Request{Operation: ar.Check}}
		}},
		{"refused speech", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "speech", Speech: &speech.Request{Operation: speech.Recognize}}
		}},
		{"refused bluetooth-le", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "ble", BluetoothLE: &bluetoothle.Request{Operation: bluetoothle.Scan, ServiceUUIDs: []string{"180d"}}}
		}},
		{"refused secure-storage", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "secure", SecureStorage: &securestore.Request{Operation: securestore.Get, Key: "token"}}
		}},
		{"clipboard image read", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "clip", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}}
		}},
		{"file share", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{
				Text: "notes", Files: []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("hello")}},
			}}
		}},
		{"names only", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{}}
		}},
		{"multiple contacts", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Multiple: true, Fields: []contacts.Field{contacts.Phone}}}
		}},
		{"email contact", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Email}}}
		}},
		{"extra contact field", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "pick", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone, contacts.Organization}}}
		}},
		{"repeating reminder", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "reminder", Notification: &notifications.Request{Operation: "repeat", Identifier: "note"}}
		}},
		{"external reminder route", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "reminder", Notification: &notifications.Request{
				Operation: notifications.Schedule, Identifier: "note", Title: "Saved note",
				Date: "2050-11-05", Time: "08:15", Route: "//outside.invalid",
			}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const actionURL = DefaultOrigin + webview.ActionPath
			command, reply := snapshotCompletion()
			e := exchange{
				in:       BridgeRequest{Method: http.MethodPost, URL: actionURL, AndroidSnapshotDocument: testSnapshotDocument},
				header:   http.Header{"X-Gofastr-Mobile-Protocol": {"1"}},
				response: FetchResponse{URL: actionURL, Response: Response{Status: http.StatusOK}},
				reply:    reply,
			}
			if test.change != nil {
				test.change(&e)
			}
			e.response.Body = mustJSON(e.reply)
			got := androidSnapshotCommand(e.in, e.header, mustJSON(command), &e.response)
			if test.change == nil {
				want := bridgeSnapshot{Document: testSnapshotDocument, ServiceID: reply.ServiceID, Operation: "network-status"}
				mustErrIf(t, got == nil || *got != want, "valid completion did not admit the snapshot: %+v", got)
			} else if got != nil {
				t.Fatalf("invalid completion admitted a snapshot: %+v", got)
			}
		})
	}
}

func TestAndroidSnapshotBridgeRequiresDefaultOrigin(t *testing.T) {
	origin, err := url.Parse(DefaultOrigin)
	mustErr(t, err)
	origin.Host = strings.ToUpper(origin.Host)
	command, completion := snapshotCompletion()
	host := testHostWithOrigin(t, origin.String(), func(app *framework.App) {
		app.Router().Post(webview.ActionPath, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(mustJSON(completion))
		}))
	})
	request := BridgeRequest{
		Method: http.MethodPost, URL: DefaultOrigin + webview.ActionPath,
		Headers: [][2]string{{"X-GoFastr-Mobile-Protocol", "1"}},
		Body:    base64.StdEncoding.EncodeToString(mustJSON(command)), AndroidSnapshotDocument: testSnapshotDocument,
	}
	wire := host.Bridge(string(mustJSON(request)))
	var reply BridgeReply
	if err := json.Unmarshal([]byte(wire), &reply); err != nil || reply.Status != http.StatusOK || reply.Error != "" || reply.AndroidSnapshot != nil {
		t.Fatalf("unexpected bridge reply for configured origin: %s (%v)", wire, err)
	}
}

func TestAndroidSnapshotAdmissionThroughGoBridge(t *testing.T) {
	const document = testSnapshotDocument
	phone := nativeui.ServiceRequest{ID: "snapshot", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}}
	selection := &contacts.Selection{Contacts: []contacts.Contact{{
		ID: "opaque", GivenName: "Ada", Phones: []contacts.Labeled{{Label: "Mobile", Value: "5550100"}},
	}}}
	schedule := &notifications.Request{
		Operation: notifications.Schedule, Identifier: "note", Title: "Saved note", Body: "Read before the meeting",
		Date: "2050-11-05", Time: "08:15", Route: "/?reminder=note",
	}
	for _, test := range []struct {
		operation string
		service   nativeui.ServiceRequest
		result    nativeui.ServiceResult
	}{
		{"network-status", nativeui.ServiceRequest{ID: "snapshot", Network: &network.Request{Operation: network.Status}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", Validated: true}}},
		{"device-info", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "android", APILevel: 34, Locale: "en-US"}}}},
		{"battery", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Battery: &deviceinfo.Battery{State: deviceinfo.Charging, PowerSource: deviceinfo.USB}}}},
		{"locale", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}}}},
		{"thermal", nativeui.ServiceRequest{ID: "snapshot", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Thermal: &deviceinfo.Thermal{Pressure: deviceinfo.ThermalModerate}}}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Contacts: selection}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectDenied}},
		{"contact-phone", phone, nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "authorized"}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectDenied, Identifier: "note", Permission: "denied"}},
		{"reminder-schedule", nativeui.ServiceRequest{ID: "snapshot", Notification: schedule},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"reminder-status", nativeui.ServiceRequest{ID: "snapshot", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "note"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "denied"}},
		{"reminder-cancel", nativeui.ServiceRequest{ID: "snapshot", Notification: &notifications.Request{Operation: notifications.Cancel, Identifier: "note"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note"}},
		{"clipboard-read", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "copied text"}}},
		{"clipboard-read", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"clipboard-write", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "hello"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"clipboard-write", nativeui.ServiceRequest{ID: "snapshot", Clipboard: &sharing.Clipboard{Text: ""}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"share-text", nativeui.ServiceRequest{ID: "snapshot", Share: &sharing.Request{Title: "Note", Text: "Share body"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"share-text", nativeui.ServiceRequest{ID: "snapshot", Share: &sharing.Request{Text: "Share body"}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"open-url", nativeui.ServiceRequest{ID: "snapshot", OpenURL: &links.Open{URL: "https://example.com/docs"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"open-url", nativeui.ServiceRequest{ID: "snapshot", OpenURL: &links.Open{URL: "https://example.com/docs"}},
			nativeui.ServiceResult{Status: nativeui.EffectUnsupported}},
		{"browser-open", nativeui.ServiceRequest{ID: "snapshot", Browser: &browser.Request{URL: "https://example.com/read", DismissLabel: "done"}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted}},
		{"browser-open", nativeui.ServiceRequest{ID: "snapshot", Browser: &browser.Request{URL: "https://example.com/read"}},
			nativeui.ServiceResult{Status: nativeui.EffectCancelled}},
		{"app-settings-open", nativeui.ServiceRequest{ID: "snapshot", AppSettings: &settings.Request{Operation: settings.OpenApp}},
			nativeui.ServiceResult{Status: nativeui.EffectCompleted, AppSettings: &settings.Result{HandedOff: true}}},
		{"app-settings-open", nativeui.ServiceRequest{ID: "snapshot", AppSettings: &settings.Request{Operation: settings.OpenApp}},
			nativeui.ServiceResult{Status: nativeui.EffectUnsupported}},
	} {
		t.Run(test.operation+"/"+string(test.result.Status), func(t *testing.T) {
			var settled int
			screens, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Device service", Text: "Request a device service.", Actions: []nativeui.Action{{ID: "read", Label: "Run service"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &test.service}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"snapshot": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
					settled++
					mustErrLogIf(t, string(mustJSON(result)) != string(mustJSON(test.result)), "snapshot = %+v, want %+v", result, test.result)
					return nativeui.Result{}, nil
				}},
			})
			mustErr(t, err)
			renderer, err := webview.New(screens, mobileui.Android)
			mustErr(t, err)
			host := testHost(t, func(app *framework.App) { app.Router().Post(webview.ActionPath, renderer.Actions()) })
			proof := document
			send := func(command nativeui.Command) (nativeui.Reply, *bridgeSnapshot) {
				t.Helper()
				command.Version = nativeui.ProtocolVersion
				request := BridgeRequest{
					Method:  http.MethodPost,
					URL:     DefaultOrigin + webview.ActionPath,
					Headers: [][2]string{{"Content-Type", "application/json"}, {"X-GoFastr-Mobile-Protocol", "1"}},
					Body:    base64.StdEncoding.EncodeToString(mustJSON(command)), AndroidSnapshotDocument: proof,
				}
				wire := host.Bridge(string(mustJSON(request)))
				var encoded BridgeReply
				if err := json.Unmarshal([]byte(wire), &encoded); err != nil || encoded.Status != http.StatusOK {
					t.Fatalf("bridge %s: %s (%v)", command.Kind, wire, err)
				}
				data, err := base64.StdEncoding.DecodeString(encoded.Body)
				mustErr(t, err)
				var reply nativeui.Reply
				if err := json.Unmarshal(data, &reply); err != nil || reply.Error != nil {
					t.Fatalf("command %s: %s (%v)", command.Kind, data, err)
				}
				return reply, encoded.AndroidSnapshot
			}
			hello, _ := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
					nativeui.CapabilityEditor:        nativeui.SupportAvailable,
					nativeui.CapabilityNetwork:       nativeui.SupportAvailable,
					nativeui.CapabilityDeviceInfo:    nativeui.SupportAvailable,
					nativeui.CapabilityContacts:      nativeui.SupportAvailable,
					nativeui.CapabilityNotifications: nativeui.SupportAvailable,
					nativeui.CapabilityClipboard:     nativeui.SupportAvailable,
					nativeui.CapabilitySharing:       nativeui.SupportAvailable,
					nativeui.CapabilityOpenURL:       nativeui.SupportAvailable,
					nativeui.CapabilityBrowser:       nativeui.SupportAvailable,
					nativeui.CapabilityAppSettings:   nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{
					nativeui.CapabilityNetwork:       {network.Status},
					nativeui.CapabilityDeviceInfo:    {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), string(deviceinfo.ReadThermal)},
					nativeui.CapabilityContacts:      {"single-phone"},
					nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel},
					nativeui.CapabilityClipboard:     {sharing.ClipboardRead, sharing.ClipboardWrite},
					nativeui.CapabilitySharing:       {sharing.ShareText},
					nativeui.CapabilityOpenURL:       {links.OpenOperation},
					nativeui.CapabilityBrowser:       {"open"},
					nativeui.CapabilityAppSettings:   {settings.OpenApp},
				},
			}})
			if hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Status) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, "battery") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadThermal)) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveThermal) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityContacts, "single-phone") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityContacts, "session") != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.Schedule) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityNotifications, "repeat") != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardWrite) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardReadImage) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareText) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles) != nativeui.SupportUnavailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityOpenURL, links.OpenOperation) != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityBrowser, "open") != nativeui.SupportAvailable ||
				hello.Contract.OperationSupport(nativeui.CapabilityAppSettings, settings.OpenApp) != nativeui.SupportAvailable {
				t.Fatalf("unexpected operation contract: %+v", hello.Contract)
			}
			opened, _ := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Action: "read", RequestID: "read"}
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("action admitted a native read before completion: %+v", snapshot)
			}
			command.Kind = "complete"
			proof = ""
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("unbound document received a native admission: %+v", snapshot)
			}
			proof = document
			admitted, snapshot := send(command)
			mustErrIf(t, snapshot == nil || snapshot.Document != document || snapshot.ServiceID != admitted.ServiceID || snapshot.ServiceID == test.service.ID || snapshot.Operation != test.operation,
				"unexpected admission: %+v, %+v", admitted, snapshot)
			mustErrIf(t, string(mustJSON(snapshot.Notification)) != string(mustJSON(test.service.Notification)) ||
				string(mustJSON(snapshot.Clipboard)) != string(mustJSON(test.service.Clipboard)) || string(mustJSON(snapshot.Share)) != string(mustJSON(test.service.Share)) ||
				string(mustJSON(snapshot.OpenURL)) != string(mustJSON(test.service.OpenURL)) || string(mustJSON(snapshot.Browser)) != string(mustJSON(test.service.Browser)) ||
				string(mustJSON(snapshot.AppSettings)) != string(mustJSON(test.service.AppSettings)),
				"native request changed in transit: %+v", snapshot)
			command.Kind, command.RequestID, command.ServiceID = "service-result", "observed", admitted.ServiceID
			command.ServiceResult = &test.result
			if _, retired := send(command); retired == nil || retired.ServiceID != admitted.ServiceID || retired.Operation != "" ||
				retired.Notification != nil || retired.Clipboard != nil || retired.Share != nil ||
				retired.OpenURL != nil || retired.Browser != nil || retired.AppSettings != nil || settled != 1 {
				t.Fatalf("unexpected settlement: %+v, called %d times", retired, settled)
			}
			if _, retired := send(command); retired == nil || settled != 1 {
				t.Fatalf("duplicate result settled again: %+v, called %d times", retired, settled)
			}
			command.Kind = "complete"
			if _, snapshot := send(command); snapshot != nil || settled != 1 {
				t.Fatalf("completion reopened a snapshot: %+v, called %d times", snapshot, settled)
			}
			command.RequestID = "read"
			if _, snapshot := send(command); snapshot != nil {
				t.Fatalf("completed identity was admitted again: %+v", snapshot)
			}
		})
	}
}

const testIOSOrigin = "gofastr://app"

func iosCalendarCompletion() (nativeui.Command, nativeui.Reply) {
	return nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "complete", RequestID: "cal"}, nativeui.Reply{
		Version: nativeui.ProtocolVersion, RequestID: "cal", ServiceID: "ios-admission-1",
		Response: &nativeui.Response{Result: nativeui.Result{Service: &nativeui.ServiceRequest{ID: "cal", Calendar: &calendar.Request{Operation: calendar.Status}}}}}
}

func TestIOSServiceCommandRequiresMatchingCompletion(t *testing.T) {
	type exchange struct {
		in       BridgeRequest
		header   http.Header
		response FetchResponse
		reply    nativeui.Reply
	}
	for _, test := range []struct {
		name   string
		change func(*exchange)
	}{
		{name: "admitted completion"},
		{"non POST", func(e *exchange) { e.in.Method = http.MethodGet }},
		{"navigation", func(e *exchange) { e.in.Navigate = true }},
		{"wrong request URL", func(e *exchange) { e.in.URL = testIOSOrigin + "/other" }},
		{"wrong response URL", func(e *exchange) { e.response.URL = testIOSOrigin + "/other" }},
		{"redirected response", func(e *exchange) { e.response.Redirected = true }},
		{"non 200 status", func(e *exchange) { e.response.Status = http.StatusAccepted }},
		{"missing protocol header", func(e *exchange) { e.header.Del("X-GoFastr-Mobile-Protocol") }},
		{"mismatched request ID", func(e *exchange) { e.reply.RequestID = "other" }},
		{"missing service ID", func(e *exchange) { e.reply.ServiceID = "" }},
		{"reply error", func(e *exchange) { e.reply.Error = &nativeui.ActionError{Code: "validation"} }},
		{"invalid service", func(e *exchange) { e.reply.Response.Service.ID = "" }},
		{"iap not bridged", func(e *exchange) {
			e.reply.Response.Service = &nativeui.ServiceRequest{ID: "iap", IAP: &iap.Request{Operation: iap.Purchase, ProductID: "pro"}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			const actionURL = testIOSOrigin + webview.ActionPath
			command, reply := iosCalendarCompletion()
			e := exchange{
				in:       BridgeRequest{Method: http.MethodPost, URL: actionURL},
				header:   http.Header{"X-Gofastr-Mobile-Protocol": {"1"}},
				response: FetchResponse{URL: actionURL, Response: Response{Status: http.StatusOK}},
				reply:    reply,
			}
			if test.change != nil {
				test.change(&e)
			}
			e.response.Body = mustJSON(e.reply)
			got := iosServiceCommand(testIOSOrigin, e.in, e.header, mustJSON(command), &e.response)
			if test.change == nil {
				mustErrIf(t, got == nil || got.ServiceID != reply.ServiceID || got.Service == nil || got.Service.Calendar == nil || got.Service.Calendar.Operation != calendar.Status,
					"valid completion did not admit iOS service: %+v", got)
			} else if got != nil {
				t.Fatalf("invalid completion admitted iOS service: %+v", got)
			}
		})
	}
}

func TestIOSServiceAdmissionThroughGoBridge(t *testing.T) {
	for _, test := range []struct {
		name    string
		service nativeui.ServiceRequest
		result  nativeui.ServiceResult
	}{
		{
			name:    "browser",
			service: nativeui.ServiceRequest{ID: "svc", Browser: &browser.Request{URL: "https://example.com", ReaderMode: true}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted},
		},
		{
			name:    "calendar-status",
			service: nativeui.ServiceRequest{ID: "svc", Calendar: &calendar.Request{Operation: calendar.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Calendar: &calendar.Result{Authorization: "full"}},
		},
		{
			name:    "location-status",
			service: nativeui.ServiceRequest{ID: "svc", Location: &location.Request{Operation: location.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true}},
		},
		{
			name:    "network-status",
			service: nativeui.ServiceRequest{ID: "svc", Network: &network.Request{Operation: network.Status}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi"}},
		},
		{
			name:    "deviceinfo-info",
			service: nativeui.ServiceRequest{ID: "svc", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "ios", Locale: "en-US"}}},
		},
		{
			name:    "clipboard-write",
			service: nativeui.ServiceRequest{ID: "svc", Clipboard: &sharing.Clipboard{Text: "hello"}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted},
		},
		{
			name:    "contacts-phone",
			service: nativeui.ServiceRequest{ID: "svc", Contacts: &contacts.Request{Fields: []contacts.Field{contacts.Phone}}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCancelled},
		},
		{
			name:    "notification-status",
			service: nativeui.ServiceRequest{ID: "svc", Notification: &notifications.Request{Operation: notifications.Status, Identifier: "note"}},
			result:  nativeui.ServiceResult{Status: nativeui.EffectCompleted, Identifier: "note", Permission: "authorized"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var settled int
			screens, err := nativeui.New("/", nativeui.Route{
				Path: "/",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "iOS service", Text: "Run service.", Actions: []nativeui.Action{{ID: "run", Label: "Run"}}}, nil
				},
				Actions: map[string]nativeui.Handle{"run": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &test.service}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"svc": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
					settled++
					mustErrLogIf(t, string(mustJSON(result)) != string(mustJSON(test.result)), "service result = %+v, want %+v", result, test.result)
					return nativeui.Result{}, nil
				}},
			})
			mustErr(t, err)
			renderer, err := webview.New(screens, mobileui.IOS)
			mustErr(t, err)
			host := testHostWithOrigin(t, testIOSOrigin, func(app *framework.App) { app.Router().Post(webview.ActionPath, renderer.Actions()) })
			send := func(command nativeui.Command) (nativeui.Reply, *bridgeIOSService) {
				t.Helper()
				command.Version = nativeui.ProtocolVersion
				request := BridgeRequest{
					Method:  http.MethodPost,
					URL:     testIOSOrigin + webview.ActionPath,
					Headers: [][2]string{{"Content-Type", "application/json"}, {"X-GoFastr-Mobile-Protocol", "1"}},
					Body:    base64.StdEncoding.EncodeToString(mustJSON(command)),
				}
				wire := host.Bridge(string(mustJSON(request)))
				var encoded BridgeReply
				if err := json.Unmarshal([]byte(wire), &encoded); err != nil || encoded.Status != http.StatusOK {
					t.Fatalf("bridge %s: %s (%v)", command.Kind, wire, err)
				}
				mustErrIf(t, encoded.AndroidSnapshot != nil, "iOS origin emitted androidSnapshot: %+v", encoded.AndroidSnapshot)
				data, err := base64.StdEncoding.DecodeString(encoded.Body)
				mustErr(t, err)
				var reply nativeui.Reply
				if err := json.Unmarshal(data, &reply); err != nil || reply.Error != nil {
					t.Fatalf("command %s: %s (%v)", command.Kind, data, err)
				}
				return reply, encoded.IOSService
			}
			hello, _ := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: "webview",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation:    nativeui.SupportAvailable,
					nativeui.CapabilityEditor:        nativeui.SupportAvailable,
					nativeui.CapabilityBrowser:       nativeui.SupportAvailable,
					nativeui.CapabilityCalendar:      nativeui.SupportAvailable,
					nativeui.CapabilityLocation:      nativeui.SupportAvailable,
					nativeui.CapabilityNetwork:       nativeui.SupportAvailable,
					nativeui.CapabilityDeviceInfo:    nativeui.SupportAvailable,
					nativeui.CapabilityClipboard:     nativeui.SupportAvailable,
					nativeui.CapabilityContacts:      nativeui.SupportAvailable,
					nativeui.CapabilityNotifications: nativeui.SupportAvailable,
				},
				Operations: map[nativeui.Capability][]string{
					nativeui.CapabilityBrowser:       {"open"},
					nativeui.CapabilityCalendar:      {string(calendar.Status)},
					nativeui.CapabilityLocation:      {string(location.Status)},
					nativeui.CapabilityNetwork:       {network.Status},
					nativeui.CapabilityDeviceInfo:    {string(deviceinfo.ReadInfo)},
					nativeui.CapabilityClipboard:     {"write"},
					nativeui.CapabilityContacts:      {"single-phone"},
					nativeui.CapabilityNotifications: {notifications.Status},
				},
			}})
			opened, _ := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
			cmd := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, Action: "run", RequestID: "run-1"}
			if _, admitted := send(cmd); admitted != nil {
				t.Fatalf("action admitted iOS service before complete: %+v", admitted)
			}
			cmd.Kind = "complete"
			reply, admitted := send(cmd)
			mustErrIf(t, admitted == nil || admitted.ServiceID != reply.ServiceID || admitted.ServiceID == test.service.ID || admitted.Service == nil,
				"unexpected iOS admission: reply=%+v admitted=%+v", reply, admitted)
			if string(mustJSON(admitted.Service)) != string(mustJSON(test.service)) {
				t.Fatalf("admitted service mismatch:\ngot:  %s\nwant: %s", mustJSON(admitted.Service), mustJSON(test.service))
			}
			cmd.Kind, cmd.RequestID, cmd.ServiceID = "service-result", "settle-1", reply.ServiceID
			cmd.ServiceResult = &test.result
			if _, retired := send(cmd); retired == nil || retired.ServiceID != reply.ServiceID || retired.Service != nil || settled != 1 {
				t.Fatalf("unexpected iOS retirement: %+v, settled=%d", retired, settled)
			}
		})
	}
}

type lifecycleBattery struct {
	init  func(*framework.App) error
	start func(context.Context) error
	stop  func(context.Context) error
}

func (*lifecycleBattery) Name() string { return "lifecycle-test" }

func (battery *lifecycleBattery) Init(app *framework.App) error {
	if battery.init != nil {
		return battery.init(app)
	}
	return nil
}

func (battery *lifecycleBattery) OnStart(ctx context.Context) error {
	if battery.start != nil {
		return battery.start(ctx)
	}
	return nil
}

func (battery *lifecycleBattery) OnStop(ctx context.Context) error {
	if battery.stop != nil {
		return battery.stop(ctx)
	}
	return nil
}

func lifecycleHost(t *testing.T, configure func(*framework.App), timeout time.Duration) (*framework.App, *localapp.Data, *Host) {
	t.Helper()
	return lifecycleHostMode(t, configure, timeout, true)
}

func lifecycleHostMode(t *testing.T, configure func(*framework.App), timeout time.Duration, serviceOnly bool) (*framework.App, *localapp.Data, *Host) {
	t.Helper()
	t.Cleanup(func() { owner.SetExtractor(nil) })
	data, err := localapp.Open(t.TempDir())
	mustErr(t, err)
	t.Cleanup(func() { _ = data.Close() })
	app := framework.NewApp(Options(data)...)
	app.OnStop(data.Close)
	configure(app)
	if !serviceOnly {
		app.Mount(uihost.New(appui.NewApp("lifecycle-test")))
	}
	host, err := New(app, Config{Data: data, ServiceOnly: serviceOnly, StartTimeout: timeout})
	mustErr(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = host.Stop(ctx)
	})
	return app, data, host
}

func TestServiceOnlyRunsCompleteLifecycleWithoutUI(t *testing.T) {
	var initialized, started, stopped, seeded atomic.Int32
	app, data, host := lifecycleHost(t, func(app *framework.App) {
		app.Entity("early_items", framework.EntityConfig{Fields: []schema.Field{{Name: "title", Type: schema.String}}})
		app.WithSeed(func(ctx context.Context) error {
			seeded.Add(1)
			_, err := app.DB.ExecContext(ctx, "INSERT INTO early_items (id, title) VALUES ('seed', 'ready')")
			return err
		})
		app.RegisterBattery(&lifecycleBattery{
			init: func(app *framework.App) error {
				initialized.Add(1)
				app.Entity("late_items", framework.EntityConfig{Fields: []schema.Field{{Name: "title", Type: schema.String}}})
				return nil
			},
			start: func(ctx context.Context) error {
				started.Add(1)
				_, err := app.DB.ExecContext(ctx, "INSERT INTO late_items (id, title) VALUES ('start', 'ready')")
				return err
			},
			stop: func(ctx context.Context) error {
				stopped.Add(1)
				return app.DB.PingContext(ctx)
			},
		})
		app.Router().Get("/identity", http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			user, ok := handler.GetUser(request.Context())
			if !ok {
				response.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = response.Write([]byte(user.(*localapp.User).GetID()))
		}))
	}, 0)
	mustErr(t, host.Start())
	mustErrIf(t, len(app.Mountables()) != 0, "service-only startup mounted a presentation")
	response := httptest.NewRecorder()
	host.identityMiddleware(app.Router()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/identity", nil))
	if response.Code != http.StatusOK || response.Body.String() != data.User.GetID() {
		t.Fatalf("installation identity = %d %s", response.Code, response.Body.String())
	}
	for _, route := range []string{"/", "/notes", bridgeScriptPath} {
		response := httptest.NewRecorder()
		app.Router().ServeHTTP(response, httptest.NewRequest(http.MethodGet, route, nil))
		mustErrIf(t, response.Code != http.StatusNotFound, "unused UI route %s = %d", route, response.Code)
	}
	if initialized.Load() != 1 || started.Load() != 1 || seeded.Load() != 1 {
		t.Fatalf("startup counts: init=%d start=%d seed=%d", initialized.Load(), started.Load(), seeded.Load())
	}
	for range 2 {
		mustErr(t, host.Stop(context.Background()))
	}
	if stopped.Load() != 1 {
		t.Fatalf("battery stopped %d times", stopped.Load())
	}
	if err := data.DB.Ping(); err == nil {
		t.Fatal("data survived the app's stop hook")
	}
	if err := host.Start(); err == nil {
		t.Fatal("a stopped host restarted its one-shot App")
	}
}

func requireNoServiceTransport(t *testing.T, host *Host) {
	t.Helper()
	mustErrIf(t, host.ln != nil || host.client != nil || host.jar != nil, "service-only host constructed a listener, HTTP client or cookie jar")
}

func TestServiceOnlyHasNoTransport(t *testing.T) {
	var wrapped atomic.Int32
	app, _, host := lifecycleHost(t, func(app *framework.App) {
		app.WrapServer(func(next http.Handler) http.Handler {
			wrapped.Add(1)
			return next
		})
	}, 0)
	t.Run("construction", func(t *testing.T) { requireNoServiceTransport(t, host) })
	assertUnavailable := func(t *testing.T) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		for _, request := range []*Request{nil, {URL: DefaultOrigin + "/"}} {
			if response, err := host.Do(ctx, request); response != nil || !errors.Is(err, ErrServiceOnly) {
				t.Errorf("Do = %+v, %v; want ErrServiceOnly", response, err)
			}
			if stream, err := host.Open(ctx, request); stream != nil || !errors.Is(err, ErrServiceOnly) {
				if stream != nil {
					_ = stream.Close()
				}
				t.Errorf("Open = %+v, %v; want ErrServiceOnly", stream, err)
			}
		}
	}
	t.Run("before-start", assertUnavailable)
	mustErr(t, host.Start())
	select {
	case <-app.ServicesReady():
	default:
		t.Fatal("Start returned before ServicesReady")
	}
	mustErrIf(t, wrapped.Load() != 0, "service-only startup composed the HTTP server handler")
	t.Run("running", assertUnavailable)
	mustErr(t, host.Stop(context.Background()))
	t.Run("after-stop", assertUnavailable)
	requireNoServiceTransport(t, host)
}

func TestServiceOnlyStopDuringBoot(t *testing.T) {
	for _, phase := range []string{"seed", "start"} {
		t.Run(phase, func(t *testing.T) {
			entered := make(chan struct{})
			finished := make(chan struct{})
			var stopped atomic.Int32
			app, data, host := lifecycleHost(t, func(app *framework.App) {
				block := func(ctx context.Context) error {
					close(entered)
					defer close(finished)
					<-ctx.Done()
					return ctx.Err()
				}
				if phase == "seed" {
					app.WithSeed(block)
				} else {
					app.OnStart(block)
				}
				app.OnStop(func() error { stopped.Add(1); return nil })
			}, 0)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			startDone := make(chan error, 1)
			go func() { startDone <- host.Start() }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("boot hook did not start")
			}
			if err := host.Stop(ctx); err != nil {
				t.Fatalf("Stop during %s = %v", phase, err)
			}
			select {
			case err := <-startDone:
				if err == nil {
					t.Fatal("Start reported readiness after boot was stopped")
				}
			case <-ctx.Done():
				t.Fatal("Stop left Start waiting")
			}
			select {
			case <-finished:
			default:
				t.Fatal("Stop left the boot hook running")
			}
			select {
			case <-host.done:
			default:
				t.Fatal("Stop left the app run goroutine running")
			}
			select {
			case <-app.ServicesReady():
				t.Fatal("stopped boot published readiness")
			default:
			}
			if stopped.Load() != 1 || data.DB.Ping() == nil {
				t.Fatalf("boot teardown: stops=%d, database must be closed", stopped.Load())
			}
			requireNoServiceTransport(t, host)
		})
	}
}

func TestServiceOnlyConcurrentStartStop(t *testing.T) {
	entered := make(chan struct{})
	failure := errors.New("stop hook failed")
	var stopped atomic.Int32
	_, _, host := lifecycleHost(t, func(app *framework.App) {
		app.OnStart(func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		})
		app.OnStop(func() error { stopped.Add(1); return failure })
	}, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	startDone := make(chan error, 1)
	go func() { startDone <- host.Start() }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("boot hook did not start")
	}
	if err := host.Start(); err == nil {
		t.Fatal("concurrent Start admitted a second run")
	}
	stops := make(chan error, 8)
	for range cap(stops) {
		go func() { stops <- host.Stop(ctx) }()
	}
	var first error
	for range cap(stops) {
		select {
		case err := <-stops:
			if !errors.Is(err, failure) {
				t.Fatalf("concurrent Stop lost teardown error: %v", err)
			}
			if first == nil {
				first = err
			} else if err != first {
				t.Fatalf("concurrent Stops returned different results: %v, %v", first, err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent Stop leaked a caller")
		}
	}
	select {
	case err := <-startDone:
		if err == nil {
			t.Fatal("stopped boot reported success")
		}
	case <-ctx.Done():
		t.Fatal("concurrent Stop left Start running")
	}
	if stopped.Load() != 1 {
		t.Fatalf("concurrent Stop ran teardown %d times", stopped.Load())
	}
	requireNoServiceTransport(t, host)
}

func TestServiceOnlyRejectsReadyHooksDuringBoot(t *testing.T) {
	var stopped atomic.Int32
	_, data, host := lifecycleHost(t, func(app *framework.App) {
		app.OnStart(func(context.Context) error {
			app.OnReady(func(string) {})
			return nil
		})
		app.OnStop(func() error { stopped.Add(1); return nil })
	}, 0)
	if err := host.Start(); err == nil || !strings.Contains(err.Error(), "OnReady") {
		t.Fatalf("listener-dependent startup = %v; want OnReady refusal", err)
	}
	for range 2 {
		if err := host.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "OnReady") {
			t.Fatalf("Stop lost startup failure: %v", err)
		}
	}
	if stopped.Load() != 1 || data.DB.Ping() == nil {
		t.Fatalf("startup rollback: stops=%d, database must be closed", stopped.Load())
	}
}

func TestServiceOnlyStopWaitsForTeardown(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	failure := errors.New("teardown failed")
	_, _, host := lifecycleHost(t, func(app *framework.App) {
		app.OnStop(func() error {
			close(entered)
			<-release
			return failure
		})
	}, 0)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	mustErr(t, host.Start())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stopDone := make(chan error, 1)
	go func() { stopDone <- host.Stop(ctx) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("teardown did not start")
	}
	select {
	case <-host.done:
	case <-ctx.Done():
		t.Fatal("app run did not return while teardown was pending")
	}
	select {
	case err := <-stopDone:
		t.Fatalf("Stop returned before teardown finished: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-stopDone:
		if !errors.Is(err, failure) {
			t.Fatalf("Stop lost teardown failure: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Stop did not join teardown")
	}
	requireNoServiceTransport(t, host)
}

func TestStopWaitsForDatabaseConnectionsTheAppDoesNotJoin(t *testing.T) {
	_, data, host := lifecycleHost(t, func(*framework.App) {}, 0)
	mustErr(t, host.Start())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := data.DB.Conn(ctx)
	mustErr(t, err)
	stopDone := make(chan error, 1)
	go func() { stopDone <- host.Stop(ctx) }()
	select {
	case <-host.done:
	case <-ctx.Done():
		t.Fatal("app run did not return")
	}
	for data.DB.Ping() == nil {
		select {
		case <-ctx.Done():
			t.Fatal("stop hooks did not close the database")
		case <-time.After(time.Millisecond):
		}
	}
	select {
	case err := <-stopDone:
		t.Fatalf("Stop returned while a connection was in use: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	var one int
	if err := conn.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("held connection closed under its query: %d, %v", one, err)
	}
	mustErr(t, conn.Close())
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Stop did not return after the connection closed")
	}
	if open := data.DB.Stats().OpenConnections; open != 0 {
		t.Fatalf("Stop left %d database connections open", open)
	}
}

func TestStopReportsADatabaseConnectionThatOutlivesItsContext(t *testing.T) {
	_, data, host := lifecycleHost(t, func(*framework.App) {}, 0)
	mustErr(t, host.Start())
	conn, err := data.DB.Conn(context.Background())
	mustErr(t, err)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := host.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "database connections still in use") {
		t.Fatalf("Stop did not report the held connection: %v", err)
	}
}

func TestStartupFailureDrainsAndStopIsRepeatable(t *testing.T) {
	failure := errors.New("startup failed")
	for _, phase := range []string{"early-validation", "http-validation", "migration", "seed", "init", "start"} {
		t.Run(phase, func(t *testing.T) {
			var stopped atomic.Int32
			_, data, host := lifecycleHostMode(t, func(app *framework.App) {
				app.OnStop(func() error { stopped.Add(1); return nil })
				switch phase {
				case "early-validation":
					app.OnReady(func(string) {})
				case "http-validation":
					app.Config.RequestTimeout = time.Minute
					app.Config.HTTPServerTimeouts.WriteTimeout = new(time.Second)
				case "migration":
					app.Entity("broken", framework.EntityConfig{Fields: []schema.Field{{Name: "title", Type: schema.String}}})
					_ = app.DB.Close()
				case "seed":
					app.WithSeed(func(context.Context) error { return failure })
				case "init":
					app.RegisterBattery(&lifecycleBattery{init: func(*framework.App) error { return failure }})
				case "start":
					app.OnStart(func(context.Context) error { return failure })
				}
			}, 0, phase != "http-validation")
			if err := host.Start(); err == nil {
				t.Fatal("startup failure was hidden")
			} else if phase != "migration" && phase != "early-validation" && phase != "http-validation" && !errors.Is(err, failure) {
				t.Fatalf("lost startup cause: %v", err)
			}
			if stopped.Load() != 1 {
				t.Fatalf("failed startup ran %d stop hooks", stopped.Load())
			}
			if err := data.DB.Ping(); err == nil {
				t.Fatal("failed startup leaked the database")
			}
			for range 2 {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				err := host.Stop(ctx)
				cancel()
				mustErrIf(t, errors.Is(err, context.DeadlineExceeded), "Stop after failed Start consumed the completion: %v", err)
			}
			mustErrIf(t, stopped.Load() != 1, "failed startup teardown was replayed")
		})
	}
}

func TestStartupTimeoutCancelsAndJoinsWorkers(t *testing.T) {
	workerStarted := make(chan struct{})
	workerDone := make(chan struct{})
	_, data, host := lifecycleHost(t, func(app *framework.App) {
		app.OnStart(func(ctx context.Context) error {
			close(workerStarted)
			defer close(workerDone)
			<-ctx.Done()
			return ctx.Err()
		})
	}, 100*time.Millisecond)
	if err := host.Start(); err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("startup timeout = %v", err)
	}
	select {
	case <-host.done:
	default:
		t.Fatal("startup returned before the app run finished")
	}
	select {
	case <-workerStarted:
		select {
		case <-workerDone:
		default:
			t.Fatal("startup returned before its worker was cancelled")
		}
	default:
	}
	if err := data.DB.Ping(); err == nil {
		t.Fatal("startup timeout leaked the database")
	}
}

func TestServiceOnlyPreservesForeignAuthenticator(t *testing.T) {
	app, _, host := lifecycleHost(t, func(app *framework.App) {
		owner.SetExtractor(func(context.Context) (any, bool) { return "authenticated", true })
		app.Router().Get("/identity", http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if _, ok := handler.GetUser(request.Context()); ok {
				response.WriteHeader(http.StatusForbidden)
				return
			}
			response.WriteHeader(http.StatusNoContent)
		}))
	}, 0)
	mustErr(t, host.Start())
	response := httptest.NewRecorder()
	host.identityMiddleware(app.Router()).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/identity", nil))
	mustErrIf(t, response.Code != http.StatusNoContent, "local identity replaced the authenticator: %d", response.Code)
}

func TestStopBeforeStartClosesComposition(t *testing.T) {
	_, data, host := lifecycleHost(t, func(*framework.App) {}, 0)
	mustErr(t, host.Stop(context.Background()))
	if err := data.DB.Ping(); err == nil {
		t.Fatal("abandoned composition leaked its database")
	}
	if err := host.Start(); err == nil {
		t.Fatal("Start admitted an already stopped app")
	}
}

func TestStopDrainsLongRequestWithOneShutdownOwner(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var stopped atomic.Int32
	_, _, host := lifecycleHostMode(t, func(app *framework.App) {
		app.OnStop(func() error { stopped.Add(1); return nil })
		app.Router().Get("/held", http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			close(entered)
			select {
			case <-release:
				response.WriteHeader(http.StatusNoContent)
			case <-request.Context().Done():
			}
		}))
	}, 0, false)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	mustErr(t, host.Start())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	requestDone := make(chan error, 1)
	go func() {
		response, err := host.Do(ctx, &Request{URL: DefaultOrigin + "/held"})
		if err == nil && response.Status != http.StatusNoContent {
			err = errors.New("held request did not complete normally")
		}
		requestDone <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("request did not reach the app")
	}
	stopDone := make(chan error, 3)
	go func() { stopDone <- host.Stop(ctx) }()
	select {
	case <-host.ln.closed:
	case <-ctx.Done():
		t.Fatal("shutdown did not close the listener")
	}
	for range 2 {
		go func() { stopDone <- host.Stop(ctx) }()
	}
	timer := time.NewTimer(5200 * time.Millisecond)
	defer timer.Stop()
	select {
	case err := <-stopDone:
		t.Fatalf("Stop returned before the request drained: %v", err)
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(release)
	mustErr(t, <-requestDone)
	for range 3 {
		mustErrf(t, <-stopDone, "Stop reported a follower timeout after the request drained")
	}
	if stopped.Load() != 1 {
		t.Fatalf("shutdown ran %d stop hooks", stopped.Load())
	}
	if err := host.Stop(ctx); err != nil {
		t.Fatalf("repeated Stop = %v", err)
	}
}

func TestStopCancelsOutstandingBridgeRequestsBeforeClosingStorage(t *testing.T) {
	entered := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	finishCleanup := sync.OnceFunc(func() { close(release) })
	defer finishCleanup()
	finished := make(chan struct{})
	_, _, host := lifecycleHostMode(t, func(app *framework.App) {
		app.Router().Get("/watch", http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			close(entered)
			<-request.Context().Done()
			close(canceled)
			<-release
			close(finished)
		}))
		app.OnStop(func() error {
			select {
			case <-finished:
				return nil
			default:
				return errors.New("bridge handler outlived request drain")
			}
		})
	}, 0, false)
	mustErr(t, host.Start())
	encoded, err := json.Marshal(BridgeRequest{ID: "held-watch", Method: http.MethodGet, URL: DefaultOrigin + "/watch"})
	mustErr(t, err)
	replyDone := make(chan string, 1)
	go func() { replyDone <- host.Bridge(string(encoded)) }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("bridge request did not reach the app")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- host.Stop(ctx) }()
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("shutdown did not cancel the handler")
	}
	select {
	case err := <-stopped:
		t.Fatalf("shutdown returned during handler cleanup: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	finishCleanup()
	mustErr(t, <-stopped)
	select {
	case encodedReply := <-replyDone:
		var reply BridgeReply
		if err := json.Unmarshal([]byte(encodedReply), &reply); err != nil || reply.ID != "held-watch" || !strings.Contains(reply.Error, "context canceled") {
			t.Fatalf("cancelled bridge reply = %+v, %v", reply, err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown left a bridge call waiting")
	}
}

func TestHandlerDrainHonorsCancellationAndRejectsLateWork(t *testing.T) {
	host := new(Host)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	tracked := host.trackHandlers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if err := host.OnStop(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("drain with a running handler = %v", err)
		}
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	tracked.ServeHTTP(httptest.NewRecorder(), req)
	mustErr(t, host.OnStop(ctx))
	late := httptest.NewRecorder()
	tracked.ServeHTTP(late, req)
	if late.Code != http.StatusServiceUnavailable || calls != 1 {
		t.Fatalf("after shutdown: status %d, handler calls %d", late.Code, calls)
	}
}

func TestBridgeTextBodyFastPathAndBinaryFallback(t *testing.T) {
	binPayload := []byte{0xff, 0x00, 0x80, 0xfe}
	host := testHost(t, func(app *framework.App) {
		app.Router().Post("/echo-json", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(raw)
		}))
		app.Router().Get("/binary", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(binPayload)
		}))
	})

	wire := host.Bridge(string(mustJSON(BridgeRequest{
		ID:             "req-json",
		Method:         http.MethodPost,
		URL:            DefaultOrigin + "/echo-json",
		Headers:        [][2]string{{"Content-Type", "application/json"}},
		TextBody:       `{"hello":"world"}`,
		AcceptTextBody: true,
	})))
	var reply BridgeReply
	mustErr(t, json.Unmarshal([]byte(wire), &reply))
	if reply.Status != http.StatusOK || reply.TextBody != `{"hello":"world"}` || reply.Body != "" {
		t.Fatalf("json textBody reply = %+v", reply)
	}

	navWire := host.Bridge(string(mustJSON(BridgeRequest{
		ID:             "req-nav",
		Method:         http.MethodPost,
		URL:            DefaultOrigin + "/echo-json",
		Headers:        [][2]string{{"Content-Type", "application/json"}},
		TextBody:       `{"nav":true}`,
		AcceptTextBody: true,
		Navigate:       true,
	})))
	var navReply BridgeReply
	mustErr(t, json.Unmarshal([]byte(navWire), &navReply))
	if navReply.TextBody != "" || navReply.Body != base64.StdEncoding.EncodeToString([]byte(`{"nav":true}`)) {
		t.Fatalf("navigate reply must use base64 body: %+v", navReply)
	}

	binWire := host.Bridge(string(mustJSON(BridgeRequest{
		ID:             "req-bin",
		Method:         http.MethodGet,
		URL:            DefaultOrigin + "/binary",
		AcceptTextBody: true,
	})))
	var binReply BridgeReply
	mustErr(t, json.Unmarshal([]byte(binWire), &binReply))
	if binReply.TextBody != "" || binReply.Body != base64.StdEncoding.EncodeToString(binPayload) {
		t.Fatalf("binary reply must fall back to base64 body: %+v", binReply)
	}
}
