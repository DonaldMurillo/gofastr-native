package webview_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/router"
)

func rendererCommand(t *testing.T, renderer *webview.Renderer, ctx context.Context, command nativeui.Command) nativeui.Reply {
	t.Helper()
	command.Version = nativeui.ProtocolVersion
	encoded, err := json.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, webview.ActionPath, strings.NewReader(string(encoded)))
	request.Header.Set("X-GoFastr-Mobile-Protocol", "1")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	renderer.Actions().ServeHTTP(response, request)
	var reply nativeui.Reply
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != http.StatusOK || reply.Version != nativeui.ProtocolVersion {
		t.Fatalf("command %s: %d %s: %v", command.Kind, response.Code, response.Body.String(), err)
	}
	if response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("service/live outcome must not be cached")
	}
	return reply
}

func rendererHello(t *testing.T, renderer *webview.Renderer) nativeui.Reply {
	t.Helper()
	return rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview", Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityClipboard: nativeui.SupportFallback, nativeui.CapabilityLive: nativeui.SupportAvailable,
		},
	}})
}

func TestWebViewRefusesRequiredSpeech(t *testing.T) {
	for _, speechRequest := range []speech.Request{
		{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice},
		{Operation: speech.Recognize, Policy: speech.RequireOnDevice},
	} {
		t.Run(string(speechRequest.Operation), func(t *testing.T) {
			app, err := nativeui.New("/editor", nativeui.Route{
				Path: "/editor",
				Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					return nativeui.Screen{Title: "Speech", Actions: []nativeui.Action{{ID: "start", Label: "Start"}},
						Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text"}}}}, nil
				},
				Actions: map[string]nativeui.Handle{"start": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", Speech: &speechRequest}}, nil
				}},
				Services: map[string]nativeui.ServiceRespond{"device": func(context.Context, nativeui.Request, nativeui.ServiceResult) (nativeui.Result, error) {
					t.Fatal("unexpected speech continuation")
					return nativeui.Result{}, nil
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			renderer, err := webview.New(app, mobileui.IOS)
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, webview.ActionPath, strings.NewReader(`{"route":"/editor","action":"start"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			renderer.Actions().ServeHTTP(response, request)
			var reply nativeui.Reply
			body := response.Body.String()
			if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != http.StatusUnprocessableEntity ||
				reply.Error == nil || reply.Error.Code != "unsupported" || strings.Contains(body, `"service"`) ||
				strings.Contains(body, `"speech"`) || strings.Contains(body, "private") {
				t.Fatalf("expected a refusal without speech data, got %d %s", response.Code, body)
			}

			send := func(command nativeui.Command) nativeui.Reply {
				return rendererCommand(t, renderer, t.Context(), command)
			}
			hello := nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "android",
				Capabilities: map[nativeui.Capability]nativeui.Support{
					nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
					nativeui.CapabilitySpeechPolicy: nativeui.SupportAvailable, nativeui.CapabilityTextToSpeech: nativeui.SupportAvailable,
					nativeui.CapabilitySpeechRecognition: nativeui.SupportAvailable,
				}}
			if got := send(nativeui.Command{Kind: "hello", Hello: &hello}); got.Error == nil || got.Error.Code != "unsupported" || got.Connection != "" {
				t.Fatalf("WebView negotiated a native speech connection: %+v", got)
			}
			hello.Renderer = "webview"
			connection := send(nativeui.Command{Kind: "hello", Hello: &hello}).Connection
			opened := send(nativeui.Command{Kind: "open", Connection: connection, Route: "/editor"})
			command := nativeui.Command{Kind: "action", Connection: connection, Instance: opened.Instance, RequestID: "once", Action: "start", Revision: 1}
			if got := send(command); got.Error != nil || got.ServiceID != "" || got.Response == nil || got.Response.Service != nil {
				t.Fatalf("speech exposed before admission: %+v", got)
			}
			command.Kind = "complete"
			if got := send(command); got.Error == nil || got.Error.Code != "unsupported" || got.ServiceID != "" || got.Response == nil || got.Response.Service != nil {
				t.Fatalf("expected unsupported without speech: %+v", got)
			}
		})
	}
}

func TestDeviceServiceResultThroughWebViewHTTPBoundary(t *testing.T) {
	for _, outcome := range []nativeui.EffectStatus{nativeui.EffectCompleted, nativeui.EffectCancelled, nativeui.EffectDenied, nativeui.EffectUnsupported, nativeui.EffectFailed} {
		t.Run(string(outcome), func(t *testing.T) {
			var calls int
			var received nativeui.Request
			app, err := nativeui.New("/items", nativeui.Route{Path: "/items", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Edit", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "Saved"}}},
					Actions: []nativeui.Action{{ID: "copy", Label: "Copy"}}}, nil
			}, Actions: map[string]nativeui.Handle{"copy": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy-result", Clipboard: &sharing.Clipboard{Text: "Private text"}}}, nil
			}}, Services: map[string]nativeui.ServiceRespond{"copy-result": func(_ context.Context, request nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				calls++
				received = request
				if result.Status != outcome || result.File != nil {
					t.Fatalf("wrong observed service outcome: %+v", result)
				}
				return nativeui.Result{Announcement: "Observed " + string(result.Status)}, nil
			}}})
			if err != nil {
				t.Fatal(err)
			}
			renderer, err := webview.New(app, mobileui.IOS)
			if err != nil {
				t.Fatal(err)
			}
			send := func(command nativeui.Command) nativeui.Reply {
				return rendererCommand(t, renderer, context.Background(), command)
			}
			hello := rendererHello(t, renderer)
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items"})
			command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "copy-once", Action: "copy", Revision: 1, Values: map[string]string{"title": "Before copy"}}
			if reply := send(command); reply.Error != nil || reply.ServiceID != "" {
				t.Fatalf("service issued before observed completion: %+v", reply)
			}
			command.Kind = "complete"
			admitted := send(command)
			if admitted.Error != nil || admitted.ServiceID == "" || admitted.ServiceID == "copy-result" || admitted.Response == nil || admitted.Response.Service == nil {
				t.Fatalf("service was not admitted with opaque identity: %+v", admitted)
			}
			command.Kind, command.RequestID, command.ServiceID = "service-result", "foreign", "not-issued"
			command.ServiceResult = &nativeui.ServiceResult{Status: outcome}
			if reply := send(command); reply.Error == nil || calls != 0 {
				t.Fatalf("foreign service identity reached the continuation: %+v", reply)
			}
			command.RequestID, command.ServiceID = "settle-once", admitted.ServiceID
			command.Values, command.Revision = map[string]string{"title": "Latest editor value"}, 2
			if reply := send(command); reply.Error != nil || calls != 1 || received.Values["title"] != "Latest editor value" {
				t.Fatalf("service did not settle with latest fields: %+v, calls %d, input %+v", reply, calls, received)
			}
			command.Kind = "complete"
			for range 2 {
				reply := send(command)
				if reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Observed "+string(outcome) || calls != 1 {
					t.Fatalf("completion replayed or lost service settlement: %+v, calls %d", reply, calls)
				}
			}
		})
	}
}

func TestLiveScannerThroughWebViewHTTPBoundary(t *testing.T) {
	const resultID = "scanned"
	var calls int
	var queried bool
	var received nativeui.ServiceResult
	app, err := nativeui.New("/", nativeui.Route{Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				queried = true
				for _, mode := range []string{scanner.ModeLive, scanner.ModeImage, scanner.ModePhoto} {
					want := nativeui.SupportAvailable
					if mode == scanner.ModePhoto {
						want = nativeui.SupportUnavailable
					}
					if got := contract.OperationSupport(nativeui.CapabilityScanner, mode); got != want {
						t.Fatalf("%s scanner support = %s, want %s", mode, got, want)
					}
				}
			}
			return nativeui.Screen{Title: "Scanner", Text: "Scan a barcode.", Actions: []nativeui.Action{{ID: "scan", Label: "Scan live"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: resultID, Scan: &scanner.Request{
				Title: "Scan live", Mode: scanner.ModeLive, Symbologies: []scanner.Symbology{scanner.QR},
			}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{resultID: func(_ context.Context, request nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			calls++
			received = result
			if request.Service == nil || request.Service.Scan == nil || request.Service.Scan.Mode != scanner.ModeLive {
				t.Fatalf("continuation lost the admitted scanner request: %+v", request.Service)
			}
			return nativeui.Result{Announcement: "Scanned"}, nil
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		return rendererCommand(t, renderer, context.Background(), command)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityScanner: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{nativeui.CapabilityScanner: {scanner.ModeImage, scanner.ModeLive}},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || !queried {
		t.Fatalf("screen did not receive the negotiated scanner modes: %+v", opened)
	}
	command := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "start-scan", Action: "scan", Revision: 1}
	if reply := send(command); reply.Error != nil || reply.ServiceID != "" {
		t.Fatalf("scanner issued before action completion: %+v", reply)
	}
	command.Kind = "complete"
	issued := send(command)
	if issued.Error != nil || issued.ServiceID == "" || issued.ServiceID == resultID || issued.Response == nil ||
		issued.Response.Service == nil || issued.Response.Service.Scan == nil || issued.Response.Service.Scan.Mode != scanner.ModeLive {
		t.Fatalf("live scanner was not admitted: %+v", issued)
	}
	command.Kind, command.RequestID, command.ServiceID = "service-result", "scan-result", issued.ServiceID
	command.ServiceResult = &nativeui.ServiceResult{Status: nativeui.EffectCompleted, Scan: &scanner.Result{Value: "bad", Symbology: scanner.EAN13}}
	if reply := send(command); reply.Error == nil || reply.Error.Code != "validation" || calls != 0 {
		t.Fatalf("unrequested format reached the scanner continuation: %+v, calls %d", reply, calls)
	}
	command.ServiceResult.Scan = &scanner.Result{Value: "scan value", Symbology: scanner.QR}
	if reply := send(command); reply.Error != nil || calls != 1 || received.Status != nativeui.EffectCompleted ||
		received.Scan == nil || *received.Scan != *command.ServiceResult.Scan || received.File != nil {
		t.Fatalf("live scan result was not accepted: %+v, calls %d, result %+v", reply, calls, received)
	}
	command.RequestID = "second-scan-result"
	if reply := send(command); reply.Error == nil || calls != 1 {
		t.Fatalf("a second result reached the scanner continuation: %+v, calls %d", reply, calls)
	}
	command.Kind, command.RequestID = "complete", "scan-result"
	if reply := send(command); reply.Error != nil || reply.Response == nil || reply.Response.Announcement != "Scanned" || calls != 1 {
		t.Fatalf("completion lost or replayed the scanner result: %+v, calls %d", reply, calls)
	}
}

func TestLiveWatchDoesNotHoldUpHTTPLeave(t *testing.T) {
	started := make(chan struct{}, 1)
	app, err := nativeui.New("/items", nativeui.Route{Path: "/items", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Live items", Live: &nativeui.Live{Version: "epoch:1"}, List: &nativeui.List{Header: "Items", SearchKey: "q"}}, nil
	}, Watch: func(ctx context.Context, request nativeui.Request, version string) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	hello := rendererHello(t, renderer)
	opened := rendererCommand(t, renderer, context.Background(), nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/items?q=current"})
	if opened.Error != nil || opened.DataVersion != "epoch:1" {
		t.Fatalf("live snapshot missing: %+v", opened)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finished := make(chan nativeui.Reply, 1)
	go func() {
		finished <- rendererCommand(t, renderer, ctx, nativeui.Command{Kind: "watch", Connection: hello.Connection, Instance: opened.Instance, DataVersion: opened.DataVersion, Values: map[string]string{"q": "current"}})
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("watch did not start")
	}
	left := make(chan nativeui.Reply, 1)
	go func() {
		left <- rendererCommand(t, renderer, ctx, nativeui.Command{Kind: "leave", Connection: hello.Connection, Instance: opened.Instance, Values: map[string]string{"q": "current"}})
	}()
	select {
	case reply := <-left:
		if reply.Error != nil {
			t.Fatal(reply.Error)
		}
	case <-ctx.Done():
		t.Fatal("long poll held up the leave command")
	}
	select {
	case reply := <-finished:
		if reply.Error == nil || reply.Changed {
			t.Fatalf("obsolete watch was not cancelled: %+v", reply)
		}
	case <-ctx.Done():
		t.Fatal("watch did not retire after leave")
	}
}

func TestServiceLiveAssetsAndBoundedAudioSSR(t *testing.T) {
	fixture := newFixture(t, mobileui.IOS)
	for name, markers := range map[string][]string{
		"gfm-webview-foreground": {"claim(candidate)", "release(candidate)"},
		"gfm-webview-services":   {"gofastrServices", "capabilities", "perform", "data-gfw-audio-record", "data-gfw-service-complete"},
		"gfm-webview-live":       {"data-gfw-live-retry", "data-gfw-live-cancel", "AbortController", "data-gfw-collection-content"},
	} {
		status, _, source := fixture.request(t, "GET", "/__gofastr/runtime/"+name+".js", "", "text/javascript", "")
		if status != http.StatusOK {
			t.Fatalf("%s asset unavailable: %d", name, status)
		}
		for _, marker := range markers {
			if !strings.Contains(source, marker) {
				t.Fatalf("%s missing %q", name, marker)
			}
		}
	}
	recording := fixtures.WAV(8000, 2)
	app, err := nativeui.New("/audio", nativeui.Route{Path: "/audio", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Audio", Text: "Private recording", Attachments: []nativeui.Attachment{{ID: "audio-1", Name: "recording.wav", MediaType: "audio/wav", Size: len(recording.Data), Destination: "/audio",
			Audio: &audio.Document{File: recording, DurationMillis: 1000}}}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New()
	renderer.UIHost().Mount(routes)
	response := httptest.NewRecorder()
	routes.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/audio", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `data-gfw-audio-pending="audio-1"`) || strings.Contains(response.Body.String(), "data:audio") {
		t.Fatalf("audio SSR must declare explicit, locally hydrated playback: %d %s", response.Code, response.Body.String())
	}
}

func TestIOSWebViewNegotiatedServicesThroughHTTPBoundary(t *testing.T) {
	var queried bool
	var settled []string
	services := map[string]*nativeui.ServiceRequest{
		"open-browser": {ID: "open-browser", Browser: &browser.Request{URL: "https://example.com", ReaderMode: true}},
		"cal-status":   {ID: "cal-status", Calendar: &calendar.Request{Operation: calendar.Status}},
		"loc-status":   {ID: "loc-status", Location: &location.Request{Operation: location.Status}},
		"net-status":   {ID: "net-status", Network: &network.Request{Operation: network.Status}},
		"dev-info":     {ID: "dev-info", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}},
	}
	results := map[string]*nativeui.ServiceResult{
		"open-browser": {Status: nativeui.EffectCompleted},
		"cal-status":   {Status: nativeui.EffectCompleted, Calendar: &calendar.Result{Authorization: "full"}},
		"loc-status":   {Status: nativeui.EffectCompleted, Location: &location.Result{Permission: location.WhenInUse, ServicesEnabled: true, Precise: true}},
		"net-status":   {Status: nativeui.EffectCompleted, Network: &network.Result{Connected: true, Transport: "wifi", ValidationUnknown: true}},
		"dev-info":     {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Info: &deviceinfo.Info{Platform: "ios", Manufacturer: "Apple", Model: "iPhone", OSVersion: "18.0", Locale: "en-US", AppVersion: "1.0"}}},
	}
	actions := make(map[string]nativeui.Handle, len(services))
	continuations := make(map[string]nativeui.ServiceRespond, len(services))
	screenActions := make([]nativeui.Action, 0, len(services))
	for id, req := range services {
		id, req := id, req
		screenActions = append(screenActions, nativeui.Action{ID: id, Label: id})
		actions[id] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: req}, nil
		}
		continuations[id] = func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			if result.Status != nativeui.EffectCompleted {
				t.Fatalf("%s settled with unexpected status %s", id, result.Status)
			}
			settled = append(settled, id)
			return nativeui.Result{Announcement: "ok:" + id}, nil
		}
	}
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				queried = true
				for cap, op := range map[nativeui.Capability]string{
					nativeui.CapabilityBrowser:    "open",
					nativeui.CapabilityCalendar:   string(calendar.Edit),
					nativeui.CapabilityLocation:   string(location.Current),
					nativeui.CapabilityNetwork:    network.Status,
					nativeui.CapabilityDeviceInfo: string(deviceinfo.ReadBattery),
				} {
					if got := contract.OperationSupport(cap, op); got != nativeui.SupportAvailable {
						t.Fatalf("%s/%s support = %s, want available", cap, op, got)
					}
				}
				if got := contract.OperationSupport(nativeui.CapabilityNetwork, network.Observe); got != nativeui.SupportUnavailable {
					t.Fatalf("network observe support = %s, want unavailable", got)
				}
				if got := contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale)); got != nativeui.SupportUnavailable {
					t.Fatalf("deviceinfo locale support = %s, want unavailable", got)
				}
				if got := contract.Capabilities[nativeui.CapabilityIAP]; got != nativeui.SupportUnavailable {
					t.Fatalf("iap capability = %s, want unavailable", got)
				}
			}
			return nativeui.Screen{Title: "iOS WebView Services", Text: "Test iOS WebView services.", Actions: screenActions}, nil
		},
		Actions:  actions,
		Services: continuations,
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		return rendererCommand(t, renderer, context.Background(), command)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			nativeui.CapabilityBrowser:    nativeui.SupportAvailable,
			nativeui.CapabilityCalendar:   nativeui.SupportAvailable,
			nativeui.CapabilityLocation:   nativeui.SupportAvailable,
			nativeui.CapabilityNetwork:    nativeui.SupportAvailable,
			nativeui.CapabilityDeviceInfo: nativeui.SupportAvailable,
			nativeui.CapabilityIAP:        nativeui.SupportUnavailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityBrowser:    {"open"},
			nativeui.CapabilityCalendar:   {string(calendar.Status), string(calendar.Add), string(calendar.Read), string(calendar.Edit), string(calendar.Calendars), string(calendar.Update), string(calendar.Delete)},
			nativeui.CapabilityLocation:   {string(location.Status), string(location.Authorize), string(location.Current), string(location.Track)},
			nativeui.CapabilityNetwork:    {network.Status},
			nativeui.CapabilityDeviceInfo: {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery)},
		},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || !queried {
		t.Fatalf("screen did not receive negotiated iOS WebView operations: %+v", opened)
	}
	for _, id := range []string{"open-browser", "cal-status", "loc-status", "net-status", "dev-info"} {
		act := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-" + id, Action: id, Revision: 1}
		if reply := send(act); reply.Error != nil {
			t.Fatalf("action %s: %+v", id, reply.Error)
		}
		act.Kind = "complete"
		admitted := send(act)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("admit %s: %+v", id, admitted)
		}
		settle := nativeui.Command{
			Kind:          "service-result",
			Connection:    hello.Connection,
			Instance:      opened.Instance,
			RequestID:     "res-" + id,
			ServiceID:     admitted.ServiceID,
			Revision:      1,
			ServiceResult: results[id],
		}
		if reply := send(settle); reply.Error != nil {
			t.Fatalf("settle %s: %+v", id, reply.Error)
		}
		settle.Kind = "complete"
		done := send(settle)
		if done.Error != nil || done.Response == nil || done.Response.Announcement != "ok:"+id {
			t.Fatalf("complete %s: %+v", id, done)
		}
	}
	if len(settled) != len(services) {
		t.Fatalf("settled %d services, want %d: %v", len(settled), len(services), settled)
	}
}

func TestAndroidWebViewNegotiatedServicesThroughHTTPBoundary(t *testing.T) {
	var queried bool
	var settled []string
	services := map[string]*nativeui.ServiceRequest{
		"dev-locale":   {ID: "dev-locale", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}},
		"dev-thermal":  {ID: "dev-thermal", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadThermal}},
		"clip-read":    {ID: "clip-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}},
		"clip-write":   {ID: "clip-write", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: "copied"}},
		"share-text":   {ID: "share-text", Share: &sharing.Request{Title: "Note", Text: "body"}},
		"open-url":     {ID: "open-url", OpenURL: &links.Open{URL: "https://example.com/docs"}},
		"open-browser": {ID: "open-browser", Browser: &browser.Request{URL: "https://example.com/read", DismissLabel: "done"}},
		"app-settings": {ID: "app-settings", AppSettings: &settings.Request{Operation: settings.OpenApp}},
	}
	results := map[string]*nativeui.ServiceResult{
		"dev-locale":   {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Locale: &deviceinfo.Locale{LanguageTag: "en-US", TimeZone: "America/New_York"}}},
		"dev-thermal":  {Status: nativeui.EffectCompleted, DeviceInfo: &deviceinfo.Result{Thermal: &deviceinfo.Thermal{Pressure: deviceinfo.ThermalNone}}},
		"clip-read":    {Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: "from clipboard"}},
		"clip-write":   {Status: nativeui.EffectCompleted},
		"share-text":   {Status: nativeui.EffectCompleted},
		"open-url":     {Status: nativeui.EffectCompleted},
		"open-browser": {Status: nativeui.EffectCompleted},
		"app-settings": {Status: nativeui.EffectCompleted, AppSettings: &settings.Result{HandedOff: true}},
	}
	actions := make(map[string]nativeui.Handle, len(services))
	continuations := make(map[string]nativeui.ServiceRespond, len(services))
	screenActions := make([]nativeui.Action, 0, len(services))
	for id, req := range services {
		id, req := id, req
		screenActions = append(screenActions, nativeui.Action{ID: id, Label: id})
		actions[id] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: req}, nil
		}
		continuations[id] = func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			if result.Status != nativeui.EffectCompleted {
				t.Fatalf("%s settled with unexpected status %s", id, result.Status)
			}
			settled = append(settled, id)
			return nativeui.Result{Announcement: "ok:" + id}, nil
		}
	}
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); ok {
				queried = true
				for cap, op := range map[nativeui.Capability]string{
					nativeui.CapabilityDeviceInfo:  string(deviceinfo.ReadLocale),
					nativeui.CapabilityClipboard:   sharing.ClipboardRead,
					nativeui.CapabilitySharing:     sharing.ShareText,
					nativeui.CapabilityOpenURL:     links.OpenOperation,
					nativeui.CapabilityBrowser:     "open",
					nativeui.CapabilityAppSettings: settings.OpenApp,
				} {
					if got := contract.OperationSupport(cap, op); got != nativeui.SupportAvailable {
						t.Fatalf("%s/%s support = %s, want available", cap, op, got)
					}
				}
				if got := contract.OperationSupport(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadThermal)); got != nativeui.SupportAvailable {
					t.Fatalf("deviceinfo thermal support = %s, want available", got)
				}
				if got := contract.OperationSupport(nativeui.CapabilityDeviceInfo, deviceinfo.ObserveThermal); got != nativeui.SupportUnavailable {
					t.Fatalf("deviceinfo observe-thermal support = %s, want unavailable", got)
				}
				if got := contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles); got != nativeui.SupportUnavailable {
					t.Fatalf("sharing files support = %s, want unavailable", got)
				}
				if got := contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardReadImage); got != nativeui.SupportUnavailable {
					t.Fatalf("clipboard read-image support = %s, want unavailable", got)
				}
				if got := contract.Capabilities[nativeui.CapabilityIAP]; got != nativeui.SupportUnavailable {
					t.Fatalf("iap capability = %s, want unavailable", got)
				}
			}
			return nativeui.Screen{Title: "Android WebView Services", Text: "Test Android WebView services.", Actions: screenActions}, nil
		},
		Actions:  actions,
		Services: continuations,
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.Android)
	if err != nil {
		t.Fatal(err)
	}
	send := func(command nativeui.Command) nativeui.Reply {
		return rendererCommand(t, renderer, context.Background(), command)
	}
	hello := send(nativeui.Command{Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "webview",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:  nativeui.SupportAvailable,
			nativeui.CapabilityEditor:      nativeui.SupportAvailable,
			nativeui.CapabilityDeviceInfo:  nativeui.SupportAvailable,
			nativeui.CapabilityClipboard:   nativeui.SupportAvailable,
			nativeui.CapabilitySharing:     nativeui.SupportAvailable,
			nativeui.CapabilityOpenURL:     nativeui.SupportAvailable,
			nativeui.CapabilityBrowser:     nativeui.SupportAvailable,
			nativeui.CapabilityAppSettings: nativeui.SupportAvailable,
			nativeui.CapabilityIAP:         nativeui.SupportUnavailable,
		},
		Operations: map[nativeui.Capability][]string{
			nativeui.CapabilityDeviceInfo:  {string(deviceinfo.ReadInfo), string(deviceinfo.ReadBattery), string(deviceinfo.ReadLocale), string(deviceinfo.ReadThermal)},
			nativeui.CapabilityClipboard:   {sharing.ClipboardRead, sharing.ClipboardWrite},
			nativeui.CapabilitySharing:     {sharing.ShareText},
			nativeui.CapabilityOpenURL:     {links.OpenOperation},
			nativeui.CapabilityBrowser:     {"open"},
			nativeui.CapabilityAppSettings: {settings.OpenApp},
		},
	}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	opened := send(nativeui.Command{Kind: "open", Connection: hello.Connection, Route: "/"})
	if opened.Error != nil || !queried {
		t.Fatalf("screen did not receive negotiated Android WebView operations: %+v", opened)
	}
	for _, id := range []string{"dev-locale", "dev-thermal", "clip-read", "clip-write", "share-text", "open-url", "open-browser", "app-settings"} {
		act := nativeui.Command{Kind: "action", Connection: hello.Connection, Instance: opened.Instance, RequestID: "act-" + id, Action: id, Revision: 1}
		if reply := send(act); reply.Error != nil {
			t.Fatalf("action %s: %+v", id, reply.Error)
		}
		act.Kind = "complete"
		admitted := send(act)
		if admitted.Error != nil || admitted.ServiceID == "" {
			t.Fatalf("admit %s: %+v", id, admitted)
		}
		settle := nativeui.Command{
			Kind:          "service-result",
			Connection:    hello.Connection,
			Instance:      opened.Instance,
			RequestID:     "res-" + id,
			ServiceID:     admitted.ServiceID,
			Revision:      1,
			ServiceResult: results[id],
		}
		if reply := send(settle); reply.Error != nil {
			t.Fatalf("settle %s: %+v", id, reply.Error)
		}
		settle.Kind = "complete"
		done := send(settle)
		if done.Error != nil || done.Response == nil || done.Response.Announcement != "ok:"+id {
			t.Fatalf("complete %s: %+v", id, done)
		}
	}
	if len(settled) != len(services) {
		t.Fatalf("settled %d services, want %d: %v", len(settled), len(services), settled)
	}
}
