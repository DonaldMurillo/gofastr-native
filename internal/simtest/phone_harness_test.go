package simtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesbackup"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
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

var (
	sharedChromeOnce  sync.Once
	sharedChromeCtx   context.Context
	sharedChromeClose func()
	sharedChromeErr   error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedChromeClose != nil {
		sharedChromeClose()
	}
	owner.SetExtractor(nil)
	os.Exit(code)
}

func sharedPhoneBrowser(t *testing.T) context.Context {
	t.Helper()
	exe := phoneBrowser()
	if exe == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	sharedChromeOnce.Do(func() {
		allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(exe), chromedp.NoSandbox, chromedp.Headless,
			chromedp.ProxyServer("http://127.0.0.1:9"),
		)...)
		browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
		if err := chromedp.Do(browserCtx); err != nil {
			cancelBrowser()
			cancelAlloc()
			sharedChromeErr = err
			return
		}
		sharedChromeCtx = browserCtx
		sharedChromeClose = func() {
			cancelBrowser()
			cancelAlloc()
		}
	})
	if sharedChromeErr != nil {
		t.Fatalf("start shared Chromium: %v", sharedChromeErr)
	}
	return sharedChromeCtx
}

func screensHost(t *testing.T, platform mobileui.Platform) (*framework.App, string, *mobilehost.Host) {
	t.Helper()
	directory := t.TempDir()
	app, host, err := notesapp.BuildScreensWithPlatform(directory, origin, platform)
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	return app, directory, host
}

func keep[T any](action chromedp.Action[T], dst *T) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		value, err := action(ctx, tab)
		if err != nil {
			return err
		}
		*dst = value
		return nil
	})
}

func command[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := cdp.Call(ctx, tab, cmd, params)
		return err
	})
}

const origin = mobilehost.DefaultOrigin

const offOriginProbeURL = "https://off-origin.example/probe"

const offOriginProbeJS = `new Promise((done) => {
	let csp = "";
	document.addEventListener("securitypolicyviolation", (e) => { csp = e.blockedURI; });
	window.__gofastr_transport(new Request("` + offOriginProbeURL + `", {method: "POST", body: "x"}))
		.then(() => done("resolved"), (e) => setTimeout(() => done(csp ? "csp:" + csp : e.message), 100));
})`

const iPhoneUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148"

type stats struct {
	served, sse, blocked, bridged atomic.Int64
	mu                            sync.Mutex
	errs                          []string
	paths                         []string
	// shown holds a bridged native-form answer until the navigation the
	// sim starts for it arrives, the way a shell's loadDataWithBaseURL /
	// loadSimulatedRequest shows a document it already has.
	shown map[string]mobilehost.BridgeReply
}

func (s *stats) note(format string, a ...any) {
	s.mu.Lock()
	s.errs = append(s.errs, fmt.Sprintf(format, a...))
	s.mu.Unlock()
}

func serve(ctx context.Context, h *mobilehost.Host, st *stats, android bool, ev *fetch.EventRequestPaused) {
	if ev.Request.Method == http.MethodGet {
		st.mu.Lock()
		r, ok := st.shown[ev.Request.URL]
		delete(st.shown, ev.Request.URL)
		st.mu.Unlock()
		if ok {
			body, _ := base64.StdEncoding.DecodeString(r.Body)
			var entries []*fetch.HeaderEntry
			for _, kv := range r.Headers {
				entries = append(entries, &fetch.HeaderEntry{Name: kv[0], Value: kv[1]})
			}
			st.mu.Lock()
			st.paths = append(st.paths, fmt.Sprintf("SHOW %s -> %d", ev.Request.URL, r.Status))
			st.mu.Unlock()
			_, _ = chromedp.Call(ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
				RequestID: ev.RequestID, ResponseCode: int64(r.Status), ResponseHeaders: entries, Body: body})
			return
		}
	}
	u, err := url.Parse(ev.Request.URL + ev.Request.URLFragment)
	if err != nil || !strings.HasPrefix(ev.Request.URL, origin+"/") && ev.Request.URL != origin {
		st.blocked.Add(1)
		st.note("blocked off-origin request %s", ev.Request.URL)
		failRequest(ctx, ev.RequestID, network.ErrorReasonBlockedByClient)
		return
	}
	if u.Path == "/__gofastr/sse" {
		st.sse.Add(1)
		failRequest(ctx, ev.RequestID, network.ErrorReasonAborted)
		return
	}
	hdr := http.Header{}
	for k, v := range ev.Request.Headers {
		hdr.Set(k, fmt.Sprint(v))
	}
	var body []byte
	for _, e := range ev.Request.PostDataEntries {
		body = append(body, e.Bytes...)
	}
	if android {
		body = nil
	}
	if ev.Request.HasPostData && len(ev.Request.PostDataEntries) == 0 {
		st.note("post data omitted by CDP on %s", u.Path)
	}
	rctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := h.Do(rctx, &mobilehost.Request{Method: ev.Request.Method, URL: ev.Request.URL, Header: hdr, Body: body})
	if err != nil {
		st.note("host error on %s %s: %v", ev.Request.Method, u.Path, err)
		failRequest(ctx, ev.RequestID, network.ErrorReasonFailed)
		return
	}
	st.served.Add(1)
	st.mu.Lock()
	st.paths = append(st.paths, fmt.Sprintf("%s %s -> %d", ev.Request.Method, u.RequestURI(), resp.Status))
	st.mu.Unlock()
	var entries []*fetch.HeaderEntry
	for k, vs := range resp.Header {
		for _, v := range vs {
			entries = append(entries, &fetch.HeaderEntry{Name: k, Value: v})
		}
	}
	if _, err := chromedp.Call(ctx, fetch.FulfillRequest, fetch.FulfillRequestParams{
		RequestID: ev.RequestID, ResponseCode: int64(resp.Status), ResponseHeaders: entries, Body: resp.Body}); err != nil && !retiredInterception(err) {
		st.note("fulfill %s: %v", u.Path, err)
	}
}

func failRequest(ctx context.Context, id fetch.RequestID, reason network.ErrorReason) {
	_, _ = chromedp.Call(ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: id, ErrorReason: reason})
}

func retiredInterception(err error) bool {
	var protocol *cdproto.Error
	return errors.As(err, &protocol) && protocol.Code == -32602 && protocol.Message == "Invalid InterceptionId."
}

func TestRetiredInterceptionDoesNotHideOtherProtocolFailures(t *testing.T) {
	t.Parallel()
	mustErrIf(t, !retiredInterception(fmt.Errorf("response: %w", &cdproto.Error{Code: -32602, Message: "Invalid InterceptionId."})),
		"cancelled navigation was treated as a bridge failure")
	for _, err := range []error{errors.New("Invalid InterceptionId."), &cdproto.Error{Code: -32000, Message: "Invalid InterceptionId."}, &cdproto.Error{Code: -32602, Message: "Invalid response headers"}} {
		mustErrIf(t, retiredInterception(err), "genuine bridge failure was hidden: %v", err)
	}
}

func shotsDir(t *testing.T) string {
	if d := os.Getenv("SIM_SHOTS"); d != "" {
		mustErr(t, os.MkdirAll(d, 0o700))
		return d
	}
	return t.TempDir()
}

const deliverPortJS = `(() => {
  const ch = new MessageChannel();
  window.__simPort = ch.port2;
  ch.port2.onmessage = (e) => window.__simNativePost(e.data);
  window.dispatchEvent(new MessageEvent('message', { data: 'gofastr-mobile-bridge', ports: [ch.port1] }));
})()`

func relay(ctx context.Context, h *mobilehost.Host, st *stats, payload string, contextID cdpruntime.ExecutionContextID) {
	st.bridged.Add(1)
	out := h.Bridge(payload)
	var r mobilehost.BridgeReply
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		st.note("bridge reply: %v", err)
		return
	}
	st.mu.Lock()
	st.paths = append(st.paths, fmt.Sprintf("BRIDGE %s -> %d %s", r.URL, r.Status, r.Error))
	st.mu.Unlock()
	if r.Navigate && r.Error == "" {
		st.mu.Lock()
		st.shown[r.URL] = r
		st.mu.Unlock()
		if _, err := chromedp.Call(ctx, page.Navigate, page.NavigateParams{URL: r.URL}); err != nil {
			st.note("show %s: %v", r.URL, err)
		}
		out = string(mustJSON(mobilehost.BridgeReply{ID: r.ID, Navigate: true}))
	}
	if err := replyToBridge(ctx, chromedp.FromContext(ctx).Target, contextID, out); err != nil {
		st.note("reply %s: %v", r.ID, err)
	}
}

func replyToBridge(ctx context.Context, tab *chromedp.Target, contextID cdpruntime.ExecutionContextID, out string) error {
	q, _ := json.Marshal(out)
	result, err := cdp.Call(ctx, tab, cdpruntime.Evaluate, cdpruntime.EvaluateParams{
		Expression: "window.__simPort && window.__simPort.postMessage(" + string(q) + ")", ContextID: contextID})
	if retiredBridgeContext(err) {
		return nil
	}
	if err == nil && result.ExceptionDetails != nil {
		return &chromedp.ExceptionError{ExceptionDetails: result.ExceptionDetails}
	}
	return err
}

func retiredBridgeContext(err error) bool {
	var protocol *cdproto.Error
	return errors.As(err, &protocol) && protocol.Code == -32000 &&
		(protocol.Message == "Cannot find context with specified id" || protocol.Message == "Inspected target navigated or closed")
}

func TestBridgeReplyStaysInSendingDocument(t *testing.T) {
	t.Parallel()
	_, _, host := screensHost(t, mobileui.IOS)
	ctx, _ := mobileScreensBrowser(t, host, false)
	contexts := make(chan cdpruntime.ExecutionContextID, 1)
	mustErr(t, chromedp.Listen(ctx, func(event any) {
		if event, ok := event.(*cdpruntime.EventBindingCalled); ok && event.Name == "__simReplyContext" {
			contexts <- event.ExecutionContextID
		}
	}))
	check := deviceBrowserCheck(t, ctx)
	check(command(cdpruntime.AddBinding, cdpruntime.AddBindingParams{Name: "__simReplyContext"}), chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
		chromedp.Evaluate[chromedp.Void](`window.__simReplyContext('ready'); window.__simPort = { postMessage(value) { window.__reply = value; } }`))
	var sender cdpruntime.ExecutionContextID
	select {
	case sender = <-contexts:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		return replyToBridge(ctx, tab, sender, "current")
	}), chromedp.Poll[chromedp.Void](`window.__reply === 'current'`),
		chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
		chromedp.Evaluate[chromedp.Void](`window.__simPort = { postMessage(value) { window.__reply = value; } }`),
		chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			return replyToBridge(ctx, tab, sender, "obsolete")
		}))
	var leaked bool
	check(keep(chromedp.Evaluate[bool](`window.__reply !== undefined`), &leaked))
	mustErrIf(t, leaked, "reply for a destroyed document reached its successor")
}

func TestRetiredBridgeContextDoesNotHideOtherFailures(t *testing.T) {
	t.Parallel()
	for _, message := range []string{"Cannot find context with specified id", "Inspected target navigated or closed"} {
		mustErrIf(t, !retiredBridgeContext(fmt.Errorf("reply: %w", &cdproto.Error{Code: -32000, Message: message})), "destroyed context was treated as a bridge failure: %s", message)
	}
	for _, err := range []error{nil, errors.New("Inspected target navigated or closed"),
		&cdproto.Error{Code: -32602, Message: "Cannot find context with specified id"},
		&cdproto.Error{Code: -32000, Message: "Invalid remote object id"}} {
		mustErrIf(t, retiredBridgeContext(err), "genuine bridge failure was hidden: %v", err)
	}
}

func waitForPath(want string, timeout time.Duration) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		deadline := time.Now().Add(timeout)
		var last string
		for time.Now().Before(deadline) {
			if loc, err := chromedp.Location()(ctx, tab); err == nil {
				last = loc
				if u, perr := url.Parse(loc); perr == nil && u.Path == want {
					return nil
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		return fmt.Errorf("page never reached %s (last %s)", want, last)
	})
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestPhoneWebView(t *testing.T) {
	t.Parallel()
	t.Run("ios", func(t *testing.T) { t.Parallel(); runPhone(t, false) })
	t.Run("android", func(t *testing.T) { t.Parallel(); runPhone(t, true) })
}

func runPhone(t *testing.T, android bool) {
	browserCtx := sharedPhoneBrowser(t)
	platform := mobileui.IOS
	if android {
		platform = mobileui.Android
	}
	app, h, err := notesapp.BuildWithPlatform(t.TempDir(), origin, platform)
	mustErr(t, err)
	app.Router().Post("/sim/echo", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseMultipartForm(1 << 20); err != nil && err != http.ErrNotMultipart {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		got := r.FormValue("title")
		if f, fh, err := r.FormFile("attachment"); err == nil {
			b := make([]byte, 64)
			n, _ := f.Read(b)
			got += "|" + fh.Filename + ":" + string(b[:n])
			f.Close()
		}
		http.Redirect(w, r, "/sim/echoed?got="+url.QueryEscape(got), http.StatusSeeOther)
	}))
	app.Router().Get("/sim/echoed", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, "echoed:"+r.URL.Query().Get("got"))
	}))
	mustErr(t, h.Start())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = h.Stop(ctx)
	}()
	st := &stats{shown: map[string]mobilehost.BridgeReply{}}
	// The listener runs in the tab's message loop, so anything that sends
	// a command moves to its own goroutine. It is added before the first
	// command so it sees the first paused request.
	var ctx context.Context
	ctx, cancel := chromedp.NewContext(browserCtx, chromedp.WithNewBrowserContext(), chromedp.WithListener(func(ev any) {
		switch e := ev.(type) {
		case *fetch.EventRequestPaused:
			go serve(ctx, h, st, android, e)
		case *cdpruntime.EventBindingCalled:
			if e.Name == "__simNativePost" {
				go relay(ctx, h, st, e.Payload, e.ExecutionContextID)
			}
		case *page.EventLoadEventFired:
			go func() {
				if _, err := chromedp.Call(ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{Expression: deliverPortJS}); err != nil {
					st.note("deliver port: %v", err)
				}
			}()
		case *cdpruntime.EventExceptionThrown:
			st.note("page exception: %s", (&chromedp.ExceptionError{ExceptionDetails: e.ExceptionDetails}).Error())
		case *cdpruntime.EventConsoleAPICalled:
			if e.Type == cdpruntime.ConsoleAPICalledTypeError {
				var parts []string
				for _, a := range e.Args {
					parts = append(parts, string(a.Value)+a.Description)
				}
				st.note("console.error: %s", strings.Join(parts, " "))
			}
		}
	}))
	defer cancel()
	ctx, cancelT := context.WithTimeout(ctx, 90*time.Second)
	defer cancelT()
	dir := shotsDir(t)
	mode := map[bool]string{false: "ios", true: "android"}[android]
	shot := func(name string) chromedp.Action[chromedp.Void] {
		return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			buf, err := chromedp.CaptureScreenshot()(ctx, tab)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, mode+"-"+name+".png"), buf, 0o600)
		})
	}
	fill := func(selector, value string) chromedp.Action[chromedp.Void] {
		return chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
		  const field = document.querySelector(%s);
		  field.value = %s;
		  field.dispatchEvent(new Event('input', { bubbles: true }));
		})()`, mustJSON(selector), mustJSON(value)))
	}
	// A native POST form with a file: the shape WebKit drops the body of
	// and Android drops every body of. Built with DOM methods: the page's
	// CSP requires Trusted Types, so a raw innerHTML string throws.
	const nativeFormJS = `(() => {
	  const f = document.createElement('form');
	  f.method = 'post'; f.action = '/sim/echo'; f.enctype = 'multipart/form-data';
	  const title = document.createElement('input');
	  title.name = 'title'; title.value = 'from a native form';
	  const attachment = document.createElement('input');
	  attachment.type = 'file'; attachment.name = 'attachment';
	  const dt = new DataTransfer();
	  dt.items.add(new File(['file bytes'], 'a.txt', { type: 'text/plain' }));
	  attachment.files = dt.files;
	  f.append(title, attachment);
	  document.body.appendChild(f);
	  f.requestSubmit();
	})()`
	var marker, saveMarker, bodyText, path, echoed, offOrigin string
	var renderedPlatform chromedp.AttributeResult
	var transport bool
	var lightBG, darkBG string
	var editorError, draftRestored, searchWorked, layoutFits, targetsFit bool
	err = chromedp.Do(ctx, command(cdpruntime.AddBinding, cdpruntime.AddBindingParams{Name: "__simNativePost"}), command(page.Enable, page.EnableParams{}),
		command(fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}}}),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}),
		command(emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: true}),
		command(emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: iPhoneUA}),
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "light"}}}),
		chromedp.Navigate(origin+"/"),
		chromedp.WaitVisible(chromedp.CSS(`a[href="/notes/create"]`)),
		keep(chromedp.AttributeValue(chromedp.CSS(`[data-gfm-platform]`), "data-gfm-platform"), &renderedPlatform),
		chromedp.Poll[chromedp.Void](`typeof window.__gofastr_transport === "function" && !!window.__simPort`, chromedp.WithPollingTimeout(10*time.Second)),
		keep(chromedp.Evaluate[bool](`typeof window.__gofastr_transport === "function"`), &transport),
		keep(chromedp.Evaluate[string](offOriginProbeJS, chromedp.EvalAwaitPromise), &offOrigin),
		shot("01-list-empty-light"),
		chromedp.Evaluate[chromedp.Void](`window.__simMarker = "kept"`),
		chromedp.Click(chromedp.CSS(`a[href="/notes/create"]`)),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		keep(chromedp.Evaluate[string](`window.__simMarker || "lost"`), &marker),
		shot("02-create-light"),
		chromedp.SendKeys(chromedp.CSS(`input[name="title"]`), "Groceries"),
		chromedp.SendKeys(chromedp.CSS(`textarea[name="body"]`), "Milk, eggs, coffee"),
		chromedp.Click(chromedp.CSS(`button[form="note-editor"]`)),
		chromedp.Poll[chromedp.Void](`!location.pathname.endsWith("/create") && document.body.innerText.includes("Groceries")`, chromedp.WithPollingTimeout(15*time.Second)),
		keep(chromedp.Location(), &path),
		keep(chromedp.Evaluate[string](`window.__simMarker || "lost"`), &saveMarker),
		shot("03-after-save-light"),
		fill(`input[name="title"]`, "Groceries draft"),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)),
		chromedp.WaitVisible(chromedp.CSS(`a.gfm-row`)),
		chromedp.Click(chromedp.CSS(`a.gfm-row`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('input[name="title"]')?.value === 'Groceries draft'`),
		keep(chromedp.Evaluate[bool](`document.querySelector('[data-gfm-status]').textContent.includes('draft restored')`), &draftRestored),
		fill(`input[name="title"]`, "   "),
		chromedp.Click(chromedp.CSS(`button[form="note-editor"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfm-editor]')?.dataset.gfmError === 'true'`),
		keep(chromedp.Evaluate[bool](`document.querySelector('[data-gfm-status]').textContent === 'Give your note a title.' && document.querySelector('textarea').value === 'Milk, eggs, coffee'`), &editorError),
		fill(`input[name="title"]`, "Groceries"),
		fill(`textarea[name="body"]`, "Milk, eggs, coffee\n\nPick up something fresh for the weekend."),
		chromedp.Click(chromedp.CSS(`button[form="note-editor"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfm-editor]')?.dataset.gfmSaving !== 'true' && document.querySelector('[data-gfm-status]')?.textContent.startsWith('Saved on this device')`),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)),
		waitForPath("/notes", 10*time.Second),
		chromedp.WaitVisible(chromedp.CSS(`a.gfm-row`)),
		keep(chromedp.Text(chromedp.CSS(`body`)), &bodyText),
		fill(`input[name="q"]`, "zz-no-match"),
		chromedp.Click(chromedp.CSS(`.gfm-search button`)),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('No matching notes')`),
		keep(chromedp.Evaluate[bool](`location.search.includes('zz-no-match') && !document.querySelector('.gfm-row')`), &searchWorked),
		chromedp.Click(chromedp.CSS(`.gfm-empty a`)),
		chromedp.WaitVisible(chromedp.CSS(`a.gfm-row`)),
		shot("04-list-light"),
		keep(chromedp.Evaluate[string](`getComputedStyle(document.body).backgroundColor`), &lightBG),
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "dark"}}}),
		chromedp.Sleep(300*time.Millisecond),
		keep(chromedp.Evaluate[string](`getComputedStyle(document.body).backgroundColor`), &darkBG),
		shot("05-list-dark"),
		chromedp.Click(chromedp.CSS(`a.gfm-row`)),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		shot("07-editor-dark"),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)),
		chromedp.WaitVisible(chromedp.CSS(`a.gfm-row`)),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 320, Height: 844, DeviceScaleFactor: 3, Mobile: true}),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Sleep(100*time.Millisecond),
		keep(chromedp.Evaluate[bool](`document.documentElement.scrollWidth <= innerWidth + 1`), &layoutFits),
		keep(chromedp.Evaluate[bool](fmt.Sprintf(`Array.from(document.querySelectorAll('.gfm-nav-action, .gfm-search button, .gfm-fab, .gfm-row')).every(element => { const rect = element.getBoundingClientRect(); return rect.height >= %d && rect.width >= %d; })`, map[bool]int{false: 44, true: 48}[android], map[bool]int{false: 44, true: 48}[android])), &targetsFit),
		shot("08-list-large-text"),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}),
		chromedp.Click(chromedp.CSS(`a[href="/notes/create"]`)),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		shot("06-create-dark"),
		chromedp.Poll[chromedp.Void](`!!window.__simPort`, chromedp.WithPollingTimeout(10*time.Second)),
		chromedp.Evaluate[chromedp.Void](nativeFormJS),
		waitForPath("/sim/echoed", 15*time.Second),
		keep(chromedp.Text(chromedp.CSS(`body`)), &echoed),
	)
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, p := range st.paths {
		t.Log(p)
	}
	for _, e := range st.errs {
		t.Log("NOTE:", e)
	}
	t.Logf("served in-process: %d, bridged: %d, sse aborted: %d, blocked off-origin: %d, after save at %s, shots in %s",
		st.served.Load(), st.bridged.Load(), st.sse.Load(), st.blocked.Load(), path, dir)
	mustErrf(t, err, "phone flow")
	mustErrLogIf(t, lightBG == darkBG, "light and dark list backgrounds are both %q: the scheme emulation did not take", lightBG)
	mustErrLogIf(t, !transport, "bridge.js did not install window.__gofastr_transport")
	mustErrLogIf(t, marker != "kept", "navigation to /notes/create was a full page load, not a client-side swap")
	mustErrLogIf(t, saveMarker != "kept", "saving replaced the document instead of using the existing router")
	mustErrLogIf(t, renderedPlatform.Value != string(platform), "platform = %q, want %q regardless of the iPhone user agent", renderedPlatform.Value, platform)
	mustErrLogIf(t, !draftRestored || !editorError || !searchWorked || !layoutFits || !targetsFit,
		"mobile behavior: draft=%v validation=%v search=%v large-text-fit=%v touch-targets=%v", draftRestored, editorError, searchWorked, layoutFits, targetsFit)
	mustErrLogIf(t, !strings.Contains(bodyText, "Groceries"), "the saved note is not in the list")
	if want := "echoed:from a native form|a.txt:file bytes"; !strings.Contains(echoed, want) {
		t.Errorf("native form answer = %q, want %q", echoed, want)
	}
	mustErrLogIf(t, st.bridged.Load() == 0, "no request went over the bridge")
	probed := strings.HasPrefix(offOrigin, "csp:"+offOriginProbeURL)
	others := st.blocked.Load()
	for _, e := range st.errs {
		if strings.Contains(e, offOriginProbeURL) {
			probed = true
			others--
		}
	}
	mustErrLogIf(t, !probed, "the off-origin Request never reached the page's fetch; the transport answered %q", offOrigin)
	mustErrLogIf(t, others != 0, "the page tried to reach %d off-origin URLs besides the probe", others)
}

func phoneBrowser() string {
	if executable := os.Getenv("SIM_CHROME"); executable != "" {
		return executable
	}
	candidates := []string{
		"/opt/pw-browsers/chromium-1243/chrome-linux64/chrome", "/usr/bin/google-chrome",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		filepath.Join(os.Getenv("PROGRAMFILES"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("PROGRAMFILES(X86)"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Google", "Chrome", "Application", "chrome.exe"),
		filepath.Join(os.Getenv("PROGRAMFILES(X86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "chrome", "msedge"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func TestPortableNotesFlowsInBrowser(t *testing.T) {
	t.Parallel()
	app, directory, host := screensHost(t, mobileui.Android)
	user, err := localapp.LoadOrMint(directory)
	mustErr(t, err)
	service := notesapp.Service(app)
	auth := handler.SetUser(context.Background(), user)
	for _, title := range []string{"Needle", "Other"} {
		if _, err := service.Save(auth, "", title, strings.Repeat("before ", 45)+"needle passage with <script>plain text</script>"); err != nil {
			t.Fatal(err)
		}
	}
	backup, err := notesbackup.Encode(notesbackup.Bundle{Format: "gofastr-notes", Version: 1, Notes: []notesbackup.Record{{Note: notes.Note{ID: "portable-source", Title: "Imported backup", Body: "Restored body", Details: notes.Details{Tag: "work"}}, Files: []files.Document{{Name: "brief.txt", MediaType: "text/plain", Data: []byte("Restored bytes")}}}}})
	mustErr(t, err)
	input := filepath.Join(t.TempDir(), "import.gfnbackup")
	if err = os.WriteFile(input, backup.Data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, traffic := mobileScreensBrowser(t, host, true, chromedp.NoSandbox)
	check := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := chromedp.Do(stage, actions...); err != nil {
			var diagnostic string
			_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`JSON.stringify({route:location.pathname+location.search,config:document.querySelector('[data-gfw-config]')?.dataset.gfwConfig,instance:document.querySelector('[data-gfw-screen]')?.dataset.gfwInstance,body:document.body.innerText})`), &diagnostic))
			t.Fatalf("%v\n%s", err, diagnostic)
		}
	}
	check(chromedp.Navigate(origin+"/notes?search=needle&order=relevance"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfm-row mark').length >= 3`),
		chromedp.Poll[chromedp.Void](`document.querySelector('.gfm-row h2')?.textContent === 'Needle' && document.querySelector('.gfm-row p')?.textContent.includes('needle passage')`),
		chromedp.Click(chromedp.CSS(`[data-gfw-selection-toggle]`)), chromedp.Click(chromedp.CSS(`[data-gfw-select-loaded]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 2`),
		chromedp.Click(chromedp.CSS(`[data-gfw-clear-selection]`)), chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 0`),
		chromedp.Click(chromedp.CSS(`[data-gfw-select-loaded]`)), clickMobileAction("Tag selected"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-option="ideas"]`)))
	check(chromedp.Click(chromedp.CSS(`[data-gfw-option="ideas"]`)), chromedp.Click(chromedp.CSS(`[data-gfw-choice="apply"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfw-row-metadata').length === 2 && Array.from(document.querySelectorAll('.gfw-row-metadata')).every(node => node.textContent.includes('ideas'))`),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfm-row mark').length >= 3`))
	var pixels []byte
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	if err = os.WriteFile(filepath.Join(shotsDir(t), "portable-search.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(chromedp.Navigate(origin+"/settings/backup"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)),
		clickMobileAction("Choose backup to restore"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{input}), fileDialogClosed(),
		chromedp.WaitVisible(chromedp.CSS(`.gfm-section-heading`)), chromedp.Poll[chromedp.Void](`document.body.innerText.includes('1 to restore') && document.body.innerText.includes('Imported backup')`), chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]')?.dataset.gfwInstance`))
	items, err := service.BackupNotes(auth)
	mustErrIf(t, err != nil || len(items) != 2, "browser file picker restored without review")
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	if err = os.WriteFile(filepath.Join(shotsDir(t), "portable-backup-review.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(clickMobileAction("Restore"), waitForFileScreen("/settings/backup"))
	items, err = service.BackupNotes(auth)
	mustErrIf(t, err != nil || len(items) != 3, "browser restore: notes=%d %v", len(items), err)
	downloadDir := t.TempDir()
	downloaded := make(chan struct{}, 1)
	mustErr(t, chromedp.ListenBrowser(ctx, func(event any) {
		if progress, ok := event.(*browser.EventDownloadProgress); ok && progress.State == browser.DownloadProgressStateCompleted {
			select {
			case downloaded <- struct{}{}:
			default:
			}
		}
	}))
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorAllow, DownloadPath: downloadDir, EventsEnabled: new(true)})
		return err
	}),
		clickMobileAction("Export backup"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-download]`)), chromedp.Click(chromedp.CSS(`[data-gfw-file-download]`)), fileDialogClosed())
	select {
	case <-downloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("backup download did not complete")
	}
	data, err := os.ReadFile(filepath.Join(downloadDir, "Notes.gfnbackup"))
	mustErr(t, err)
	exported, err := notesbackup.Decode(data)
	mustErrIf(t, err != nil || len(exported.Notes) != 3, "downloaded backup: %v", err)
	fileCount := 0
	for _, record := range exported.Notes {
		fileCount += len(record.Files)
	}
	mustErrIf(t, fileCount != 1, "download lost attachment")
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrIf(t, len(traffic.errs) > 0, "browser errors: %v", traffic.errs)
}

func TestNotesVisualHierarchyWebView(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			app, directory, host := screensHost(t, platform)
			photo := image.NewRGBA(image.Rect(0, 0, 800, 480))
			draw.Draw(photo, photo.Bounds(), &image.Uniform{C: color.RGBA{R: 165, G: 188, B: 187, A: 255}}, image.Point{}, draw.Src)
			draw.Draw(photo, image.Rect(0, 300, 800, 480), &image.Uniform{C: color.RGBA{R: 88, G: 117, B: 100, A: 255}}, image.Point{}, draw.Src)
			var photoBytes bytes.Buffer
			mustErr(t, jpeg.Encode(&photoBytes, photo, &jpeg.Options{Quality: 85}))
			user, err := localapp.LoadOrMint(directory)
			mustErr(t, err)
			userContext := handler.SetUser(context.Background(), user)
			service := notesapp.Service(app)
			note, err := service.SaveDetails(userContext, "", "A little space for good ideas", "A quiet place to think, collect, and make things.\n\nKeep the writing simple. Everything else can wait.", notes.Details{Pinned: true, Tag: "ideas"})
			mustErr(t, err)
			collection, err := service.Collection(userContext, notes.Query{Page: 1})
			if err != nil || len(collection.Notes) != 1 || collection.Notes[0].Body == "" || !collection.Notes[0].Pinned {
				row, _ := app.MustCrudHandler("notes").GetOne(userContext, note.ID, nil)
				t.Fatalf("collection must retain visual preview metadata: %+v, %v; source=%+v", collection, err, row)
			}
			if _, err := service.Save(userContext, "", "Weekend wandering", "The bookshop on the corner. A long walk home. Coffee with no plans."); err != nil {
				t.Fatal(err)
			}
			store, err := files.NewStore(filepath.Join(directory, "mobile-files"))
			mustErr(t, err)
			file, err := store.Put(userContext, note.ID, files.Document{Name: "Thoughts for later.md", MediaType: "text/markdown", Data: []byte("# Thoughts for later\n\nGood ideas need a little room to grow.")})
			mustErr(t, err)
			photoFile, err := store.Put(userContext, note.ID, files.Document{Name: "A quiet afternoon.jpg", MediaType: "image/jpeg", Data: photoBytes.Bytes()})
			mustErr(t, err)
			for _, scheme := range []string{"light", "dark"} {
				t.Run(scheme, func(t *testing.T) {
					ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
					check := deviceBrowserCheck(t, ctx)
					shot := func(name string) chromedp.Action[chromedp.Void] {
						return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
							var photoRect []float64
							if strings.HasPrefix(name, "photo-detail-") {
								var err error
								if photoRect, err = chromedp.Evaluate[[]float64](`(async () => {
									const photo = document.querySelector('[data-gfw-file-preview] img');
									await photo.decode();
									await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
									const rect = photo.getBoundingClientRect();
									return [rect.x, rect.y, rect.width, rect.height, innerWidth];
								})()`, chromedp.EvalAwaitPromise)(ctx, tab); err != nil {
									return err
								}
							}
							pixels, err := chromedp.CaptureScreenshot()(ctx, tab)
							if err != nil {
								return err
							}
							if len(photoRect) != 0 {
								preview, err := png.Decode(bytes.NewReader(pixels))
								if err != nil {
									return err
								}
								scale := float64(preview.Bounds().Dx()) / photoRect[4]
								point := image.Pt(int((photoRect[0]+photoRect[2]/2)*scale), int((photoRect[1]+photoRect[3]/4)*scale))
								actual := color.NRGBAModel.Convert(preview.At(point.X, point.Y)).(color.NRGBA)
								if photoRect[2] < 100 || photoRect[3] < 100 || actual.R < 157 || actual.R > 173 || actual.G < 180 || actual.G > 196 || actual.B < 179 || actual.B > 195 {
									return fmt.Errorf("photo must be painted in the detail preview: rect=%v, pixel=%v", photoRect, actual)
								}
							}
							return os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-design-"+name+".png"), pixels, 0600)
						})
					}
					check(command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}}}),
						chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
						chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-filters]').open && document.body.innerText.includes('Pinned')`), shot("list-"+scheme))
					check(chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`"]`)), waitForFileScreen("/notes/"+note.ID),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-form-style="document"]') && !document.querySelector('[data-gfw-details]').open && !document.body.innerText.includes('text/markdown') && document.body.innerText.includes('Markdown')`),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-image] img')?.naturalWidth === 512`),
						shot("editor-"+scheme),
						chromedp.Click(chromedp.CSS(`[data-gfw-details] > summary`)), chromedp.WaitVisible(chromedp.CSS(`input[name="pinned"]`)),
						command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 320, Height: 844, DeviceScaleFactor: 3, Mobile: true}), chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
						chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1 && document.querySelector('.gfm-back').getBoundingClientRect().right + 4 <= document.querySelector('.gfm-nav > .gfm-nav-actions').getBoundingClientRect().left`),
						chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('.gfw-detail-fields .gfw-field')).every(field => { const label = field.querySelector('label').getBoundingClientRect(); const control = field.querySelector('.gfw-input').getBoundingClientRect(); return label.bottom <= control.top + 1 || label.right + 4 <= control.left; })`),
						chromedp.Evaluate[chromedp.Void](`document.querySelector('[data-gfw-details]').scrollIntoView({block: 'center'})`), shot("large-text-"+scheme),
						command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}), chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`))
					check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)), waitForFileScreen("/files"),
						chromedp.Poll[chromedp.Void](`!document.querySelector('a.gfm-back') && document.body.innerText.includes('Thoughts for later.md') && document.body.innerText.includes('A little space for good ideas')`), shot("files-"+scheme),
						chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`/files/`+file.Handle+`"]`)), waitForFileScreen("/notes/"+note.ID+"/files/"+file.Handle),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] h1')?.textContent === 'Thoughts for later.md' && document.querySelector('[data-gfw-file-preview] pre')?.textContent.includes('Good ideas need a little room to grow.')`), shot("file-detail-"+scheme))
					check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)), waitForFileScreen("/files"),
						chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`/files/`+photoFile.Handle+`"]`)), waitForFileScreen("/notes/"+note.ID+"/files/"+photoFile.Handle),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] img')?.naturalWidth === 800`), shot("photo-detail-"+scheme))
					assertDeviceTraffic(t, traffic)
				})
			}
		})
	}
}

func TestWebViewReducedMotionFadeOutWaitsForDelay(t *testing.T) {
	t.Parallel()
	executable := phoneBrowser()
	if executable == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	app, err := nativeui.New("/fade", nativeui.Route{
		Path: "/fade",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			banner := nativeui.TextNode("+5", nil).WithID("banner").
				WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
			root := nativeui.VStack(0, banner)
			return nativeui.Screen{Title: "Fade", View: &root}, nil
		},
	})
	mustErr(t, err)
	renderer, err := webview.New(app, mobileui.IOS)
	mustErr(t, err)
	server := httptest.NewServer(renderer.UIHost())
	t.Cleanup(server.Close)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(executable), chromedp.NoSandbox, chromedp.Headless)...)
	t.Cleanup(cancelAllocator)
	ctx, cancelBrowser := chromedp.NewContext(allocator)
	t.Cleanup(cancelBrowser)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(cancel)
	// Pause the node's CSS animation and read its opacity at each time in ms.
	// A missing node or a missing animation reports -1.
	const sample = `(() => {
		const el = document.querySelector('.gfw-anim-fade-out');
		const anims = el ? el.getAnimations() : [];
		if (anims.length !== 1) return [-1];
		return [0, 1300, 2590, 2610, 3000].map(t => {
			anims[0].pause();
			anims[0].currentTime = t;
			return Number(getComputedStyle(el).opacity);
		});
	})()`
	visible := func(v float64) bool { return v >= 0.99 }
	fading := func(v float64) bool { return v > 0.5 && v < 0.99 }
	hidden := func(v float64) bool { return v >= 0 && v <= 0.01 }
	for _, tc := range []struct {
		motion string
		// want checks the samples at 0, 1300, 2590, 2610 and 3000 ms.
		want [5]func(float64) bool
	}{
		{"no-preference", [5]func(float64) bool{visible, visible, visible, fading, hidden}},
		{"reduce", [5]func(float64) bool{visible, visible, visible, hidden, hidden}},
	} {
		var got []float64
		if err := chromedp.Do(ctx,
			command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: tc.motion}}}),
			chromedp.Navigate(server.URL+"/fade"),
			chromedp.Poll[chromedp.Void](`!!document.querySelector('.gfw-anim-fade-out')`),
			keep(chromedp.Evaluate[[]float64](sample), &got),
		); err != nil {
			t.Fatalf("%s: %v", tc.motion, err)
		}
		mustErrIf(t, len(got) != len(tc.want), "prefers-reduced-motion: %s: fade-out has no running CSS animation, samples %v", tc.motion, got)
		for i, ok := range tc.want {
			if !ok(got[i]) {
				t.Errorf("prefers-reduced-motion: %s fade-out opacity samples at 0, 1300, 2590, 2610, 3000 ms = %v; sample %d is wrong", tc.motion, got, i)
				break
			}
		}
	}
}
