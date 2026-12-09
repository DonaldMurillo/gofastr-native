package webkitgtk

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// The window is a GtkApplicationWindow with a GtkHeaderBar: Back and
// Forward buttons at the start and the page's title in the middle. The
// web view fills the rest. Every GTK and WebKit call runs on the thread
// that called Run. Signal handlers are purego callbacks; purego can make
// only a fixed number of them, so each kind is made once and finds the
// host through the package's one current host.

// current is the host the signal handlers act on. A process has one.
var current *host

type host struct {
	app  App
	dir  string
	gapp uintptr
	win  uintptr
	view uintptr

	back, forward uintptr // the win.back and win.forward actions

	startCalled bool  // app.Start ran, so app.Stop must too
	started     bool  // app.Start returned nil
	startErr    error // what app.Start returned instead
	navigated   bool
	failed      bool
	dark        bool
	// committed is set once the first page commits; the window's color
	// behind the page stops following the style then.
	committed bool
	// answers holds native form answers until the web view loads them.
	answers map[string]bridgeAnswer
	// navigations counts the app's documents decidePolicy let through
	// whose request has not arrived yet, by URI.
	navigations map[string]int
	// streams are the open event streams.
	streams map[*pageStream]struct{}
}

// Main runs app in a window until the window closes and returns the
// process exit code. A generated main package calls it.
func Main(app App) int {
	err := Run(app)
	if err == nil {
		return 0
	}
	if errors.Is(err, errNoWebKit) {
		message := missingWebKit(app.Name)
		fmt.Fprintf(os.Stderr, "%s\n(%v)\n", message, err)
		showAlone(app.Name, message)
		return 1
	}
	fmt.Fprintf(os.Stderr, "%s: %v\n", app.Name, err)
	return 1
}

// Run opens the window, starts the app with its data in DataDir(app.ID)
// and returns when the window closes, after the app's Stop.
func Run(app App) error {
	if err := app.Validate(); err != nil {
		return err
	}
	if current != nil {
		return errors.New("webkitgtk: a window is already running in this process")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir, err := DataDir(app.ID)
	if err != nil {
		return err
	}
	if err := loadGTK(); err != nil {
		return fmt.Errorf("webkitgtk: %w", err)
	}
	if err := loadWebKit(); err != nil {
		return fmt.Errorf("webkitgtk: %w", err)
	}
	handlersOnce.Do(makeHandlers)
	h := &host{app: app, dir: dir, answers: map[string]bridgeAnswer{}, navigations: map[string]int{}, streams: map[*pageStream]struct{}{}}
	current = h
	defer func() { current = nil }()
	// An ID GApplication accepts makes the app single-instance: a second
	// launch shows the running window and starts nothing.
	var id *byte
	if gApplicationIDIsValid(app.ID) {
		id = cString(app.ID)
	}
	h.gapp = gtkApplicationNew(id, 0)
	runtime.KeepAlive(id)
	connect(h.gapp, "activate", onActivate, 0)
	status := gApplicationRun(h.gapp, 0, 0)
	h.closeStreams()
	if h.startCalled {
		err = app.Stop()
	}
	if h.startErr != nil {
		err = h.startErr
	}
	gObjectUnref(h.gapp)
	if status != 0 && err == nil {
		err = fmt.Errorf("webkitgtk: the application exited with status %d", status)
	}
	return err
}

// DataDir is the app's private data directory, $XDG_DATA_HOME/<id>, or
// ~/.local/share/<id> when XDG_DATA_HOME is unset or not absolute,
// created if missing.
func DataDir(id string) (string, error) {
	dir, err := xdg.DataDir(id)
	if err != nil {
		return "", fmt.Errorf("webkitgtk: %w", err)
	}
	return dir, nil
}

// Signal and source handlers, made once.
var (
	handlersOnce     sync.Once
	onActivate       uintptr // GApplication::activate
	onCloseRequest   uintptr // GtkWindow::close-request
	onAction         uintptr // GSimpleAction::activate
	onShortcut       uintptr // GtkShortcutFunc
	onSchemeRequest  uintptr // WebKitURISchemeRequestCallback
	onScriptMessage  uintptr // script-message-with-reply-received
	onDecidePolicy   uintptr // WebKitWebView::decide-policy
	onCreate         uintptr // WebKitWebView::create
	onNotify         uintptr // notify::title
	onHistory        uintptr // WebKitBackForwardList::changed
	onLoadChanged    uintptr // WebKitWebView::load-changed
	onTerminated     uintptr // WebKitWebView::web-process-terminated
	onIdle           uintptr // g_idle_add
	onFailClosed     uintptr // the startup failure dialog's answer
	onAloneActivate  uintptr // activate of the missing-WebKit message's app
	onAloneClosed    uintptr // the missing-WebKit message's answer
	onSettingChanged uintptr // the settings portal's SettingChanged
)

func makeHandlers() {
	onActivate = purego.NewCallback(func(app, data uintptr) {
		if h := current; h != nil {
			h.activate()
		}
	})
	onCloseRequest = purego.NewCallback(func(win, data uintptr) uintptr {
		if h := current; h != nil {
			h.closing()
		}
		return 0 // close
	})
	onAction = purego.NewCallback(func(simple, parameter, data uintptr) {
		if h := current; h != nil {
			h.run(action(data))
		}
	})
	onShortcut = purego.NewCallback(func(widget, args, data uintptr) uintptr {
		if h := current; h != nil {
			h.run(action(data))
			return 1
		}
		return 0
	})
	onSchemeRequest = purego.NewCallback(func(request, data uintptr) {
		if h := current; h != nil {
			h.schemeRequest(request)
		}
	})
	onScriptMessage = purego.NewCallback(func(manager, value, reply, data uintptr) uintptr {
		if h := current; h != nil {
			h.scriptMessage(value, reply)
			return 1
		}
		return 0
	})
	onDecidePolicy = purego.NewCallback(func(view, decision, kind, data uintptr) uintptr {
		if h := current; h != nil && h.decidePolicy(decision, int32(kind)) {
			return 1
		}
		return 0
	})
	onCreate = purego.NewCallback(func(view, navigation, data uintptr) uintptr {
		if h := current; h != nil {
			h.newWindow(navigation)
		}
		return 0 // no new web view
	})
	onNotify = purego.NewCallback(func(view, spec, data uintptr) {
		if h := current; h != nil {
			h.titleChanged()
		}
	})
	onHistory = purego.NewCallback(func(list, added, removed, data uintptr) {
		if h := current; h != nil {
			h.historyChanged()
		}
	})
	onLoadChanged = purego.NewCallback(func(view, event, data uintptr) {
		h := current
		switch {
		case h == nil:
		case int32(event) == loadCommitted:
			h.firstCommit()
		case int32(event) == loadFinished:
			// Every frame's document has arrived; a count left over is a
			// navigation within a page or one served from the page cache.
			clear(h.navigations)
		}
	})
	onTerminated = purego.NewCallback(func(view, reason, data uintptr) {
		if h := current; h != nil {
			h.webProcessTerminated(int32(reason))
		}
	})
	onIdle = purego.NewCallback(func(data uintptr) uintptr {
		runPosted()
		return sourceRemove
	})
	onFailClosed = purego.NewCallback(func(dialog, result, data uintptr) {
		if h := current; h != nil && h.win != 0 {
			gtkWindowDestroy(h.win)
		}
	})
	onAloneActivate = purego.NewCallback(func(app, data uintptr) {
		gApplicationHold(app)
		dialog := gtkAlertDialogNew(alertText(aloneTitle))
		gtkAlertDialogSetDetail(dialog, aloneDetail)
		gtkAlertDialogChoose(dialog, 0, 0, onAloneClosed, app)
		gObjectUnref(dialog)
	})
	onAloneClosed = purego.NewCallback(func(dialog, result, app uintptr) {
		gApplicationRelease(app)
	})
	onSettingChanged = purego.NewCallback(func(conn, sender, path, iface, signal, params, data uintptr) {
		if h := current; h != nil {
			h.settingChanged(params)
		}
	})
}

// Work finished on other goroutines comes back to the GTK thread through
// g_idle_add, which may be called from any thread.
var (
	postMu    sync.Mutex
	postQueue []func()
	postArmed bool
)

func post(run func()) {
	postMu.Lock()
	postQueue = append(postQueue, run)
	arm := !postArmed
	postArmed = true
	postMu.Unlock()
	if arm {
		gIdleAdd(onIdle, 0)
	}
}

func runPosted() {
	postMu.Lock()
	queue := postQueue
	postQueue, postArmed = nil, false
	postMu.Unlock()
	for _, run := range queue {
		run()
	}
}

// alertText escapes s for gtk_alert_dialog_new, whose message is a printf
// format.
func alertText(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// The missing-WebKit message, for showAlone's handlers.
var aloneTitle, aloneDetail string

// showAlone shows message in a dialog of its own when GTK loaded but the
// window cannot open, so an app started from a launcher does not vanish
// without a word.
func showAlone(name, message string) {
	if gtkApplicationNew == nil {
		return // GTK did not load either
	}
	handlersOnce.Do(makeHandlers)
	aloneTitle = name + " couldn’t open"
	aloneDetail = message
	app := gtkApplicationNew(nil, 0)
	connect(app, "activate", onAloneActivate, 0)
	gApplicationRun(app, 0, 0)
	gObjectUnref(app)
}

// activate builds the window, or shows it again when the app is launched
// a second time.
func (h *host) activate() {
	if h.win != 0 {
		gtkWindowPresent(h.win)
		return
	}
	h.followStyle()
	h.win = gtkApplicationWindowNew(h.gapp)
	gtkWindowSetTitle(h.win, h.app.Name)
	gtkWidgetSetSizeRequest(h.win, 480, 400)
	p, restored := loadPlacement(h.dir)
	if !restored {
		p = placement{W: 960, H: 680}
	}
	gtkWindowSetDefaultSize(h.win, int32(p.W), int32(p.H))
	if p.Maximized {
		gtkWindowMaximize(h.win)
	}
	connect(h.win, "close-request", onCloseRequest, 0)

	// Back and Forward sit together at the start of the header bar, as in
	// GNOME's browser and file manager; the header bar shows the page's
	// title.
	header := gtkHeaderBarNew()
	history := gtkBoxNew(orientationHorizontal, 0)
	gtkWidgetAddCSSClass(history, "linked")
	h.back = h.addAction("back", actionBack)
	h.forward = h.addAction("forward", actionForward)
	h.addAction("reload", actionReload)
	h.addAction("fullscreen", actionFullScreen)
	gtkBoxAppend(history, iconButton("go-previous-symbolic", "Back", "win.back"))
	gtkBoxAppend(history, iconButton("go-next-symbolic", "Forward", "win.forward"))
	gtkHeaderBarPackStart(header, history)
	gtkWindowSetTitlebar(h.win, header)

	// The capture phase sees the shortcuts before the web view.
	controller := gtkShortcutControllerNew()
	gtkEventControllerSetPropagationPhase(controller, phaseCapture)
	for _, s := range shortcuts {
		gtkShortcutControllerAddShortcut(controller, gtkShortcutNew(gtkShortcutTriggerParseString(s.trigger), gtkCallbackActionNew(onShortcut, uintptr(s.action), 0)))
	}
	gtkWidgetAddController(h.win, controller)

	h.view = h.newWebView()
	gtkWidgetSetHexpand(h.view, true)
	gtkWidgetSetVexpand(h.view, true)
	gtkWindowSetChild(h.win, h.view)
	h.historyChanged()
	gtkWindowPresent(h.win)
	gtkWidgetGrabFocus(h.view)

	h.startCalled = true
	go func() {
		err := h.app.Start(h.dir, Origin)
		post(func() { h.appStarted(err) })
	}()
}

// addAction adds a window action that runs a.
func (h *host) addAction(name string, a action) uintptr {
	simple := gSimpleActionNew(name, 0)
	connect(simple, "activate", onAction, uintptr(a))
	gActionMapAddAction(h.win, simple)
	return simple
}

// iconButton is a header bar button with a symbolic icon, a tooltip and
// an accessible name, that activates actionName.
func iconButton(icon, name, actionName string) uintptr {
	button := gtkButtonNewFromIconName(icon)
	gtkWidgetSetTooltipText(button, name)
	gtkAccessibleUpdateProperty(button, accessibleLabel, name, -1)
	gtkActionableSetActionName(button, actionName)
	return button
}

// The scheme is registered once per process, on the default web context.
var schemeOnce sync.Once

// newWebView makes the web view: the app's scheme, website data under the
// data directory, and the bridge's message handler.
func (h *host) newWebView() uintptr {
	schemeOnce.Do(func() {
		context := webkitWebContextGetDefault()
		webkitWebContextRegisterURIScheme(context, Scheme, onSchemeRequest, 0, 0)
		security := webkitWebContextGetSecurityManager(context)
		// Secure: the page is a secure context (crypto.randomUUID,
		// service APIs). CORS-enabled: fetch and XHR reach the scheme.
		webkitSecurityManagerRegisterSecure(security, Scheme)
		webkitSecurityManagerRegisterCORSEnabled(security, Scheme)
	})
	data, cache := webKitDirs(h.dir)
	for _, d := range []string{data, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			log.Printf("webkitgtk: %v", err)
		}
	}
	session := webkitNetworkSessionNew(data, cache)
	content := webkitUserContentManagerNew()
	webkitUserContentManagerRegisterWithReply(content, "gofastr", nil)
	connect(content, "script-message-with-reply-received::gofastr", onScriptMessage, 0)
	view := newObject(webkitWebViewGetType(),
		[]string{"network-session", "user-content-manager"},
		[]uintptr{webkitNetworkSessionGetType(), webkitUserContentManagerGetType()},
		[]uintptr{session, content})
	gObjectUnref(session)
	gObjectUnref(content)

	settings := webkitWebViewGetSettings(view)
	webkitSettingsSetEnableDeveloperExtras(settings, h.app.DevTools)
	webkitSettingsSetEnableBackForwardGestures(settings, true)
	color := background(h.dark)
	webkitWebViewSetBackgroundColor(view, &color)

	connect(view, "decide-policy", onDecidePolicy, 0)
	connect(view, "create", onCreate, 0)
	connect(view, "notify::title", onNotify, 0)
	connect(webkitWebViewGetBackForwardList(view), "changed", onHistory, 0)
	connect(view, "load-changed", onLoadChanged, 0)
	connect(view, "web-process-terminated", onTerminated, 0)
	return view
}

// appStarted records the app's start and loads its first page.
func (h *host) appStarted(err error) {
	if err != nil {
		h.startErr = fmt.Errorf("webkitgtk: start: %w", err)
		h.fail(err)
		return
	}
	h.started = true
	if !h.navigated && h.view != 0 {
		h.navigated = true
		webkitWebViewLoadURI(h.view, Origin+"/")
	}
}

// fail shows a startup failure and closes the window.
func (h *host) fail(err error) {
	log.Printf("webkitgtk: %v", err)
	if h.failed || h.win == 0 {
		return
	}
	h.failed = true
	dialog := gtkAlertDialogNew(alertText(h.app.Name + " couldn’t open"))
	gtkAlertDialogSetDetail(dialog, err.Error())
	gtkAlertDialogChoose(dialog, h.win, 0, onFailClosed, 0)
	gObjectUnref(dialog)
}

// closing saves the window's size and ends the page's streams.
func (h *host) closing() {
	var w, ht int32
	gtkWindowGetDefaultSize(h.win, &w, &ht)
	p := placement{W: int(w), H: int(ht), Maximized: gtkWindowIsMaximized(h.win)}
	if err := savePlacement(h.dir, p); err != nil {
		log.Printf("webkitgtk: save the window size: %v", err)
	}
	h.closeStreams()
}

// run runs a window action.
func (h *host) run(a action) {
	if a == actionClose && h.win != 0 {
		gtkWindowClose(h.win) // runs close-request, as the close button does
		return
	}
	if h.view == 0 {
		return
	}
	switch a {
	case actionReload:
		webkitWebViewReload(h.view)
	case actionBack:
		if webkitWebViewCanGoBack(h.view) {
			webkitWebViewGoBack(h.view)
		}
	case actionForward:
		if webkitWebViewCanGoForward(h.view) {
			webkitWebViewGoForward(h.view)
		}
	case actionFullScreen:
		if gtkWindowIsFullscreen(h.win) {
			gtkWindowUnfullscreen(h.win)
		} else {
			gtkWindowFullscreen(h.win)
		}
	}
}

// titleChanged shows the page's title in the header bar.
func (h *host) titleChanged() {
	title := webkitWebViewGetTitle(h.view)
	if strings.TrimSpace(title) == "" {
		title = h.app.Name
	}
	gtkWindowSetTitle(h.win, title)
}

// historyChanged enables Back and Forward when there is somewhere to go.
func (h *host) historyChanged() {
	if h.view == 0 {
		return
	}
	gSimpleActionSetEnabled(h.back, webkitWebViewCanGoBack(h.view))
	gSimpleActionSetEnabled(h.forward, webkitWebViewCanGoForward(h.view))
}

// webProcessTerminated reloads the page when its web process crashed or
// ran out of memory, rather than leaving the window blank.
func (h *host) webProcessTerminated(reason int32) {
	if !h.navigated || (reason != webProcessCrashed && reason != webProcessExceededLimit) {
		log.Printf("webkitgtk: the web process ended (reason %d)", reason)
		return
	}
	log.Printf("webkitgtk: the web process ended (reason %d); reloading", reason)
	webkitWebViewReload(h.view)
}

// ---- navigation ----------------------------------------------------------

// decidePolicy keeps the app's pages in the window, sends a web or mail
// link the user followed to its default app, and blocks everything else.
// A link meant for a new window opens in this one. Response decisions
// keep WebKit's default.
func (h *host) decidePolicy(decision uintptr, kind int32) bool {
	if kind != policyNavigationAction && kind != policyNewWindowAction {
		return false
	}
	navigation := webkitNavigationPolicyDecisionGetNavigation(decision)
	uri := webkitURIRequestGetURI(webkitNavigationActionGetRequest(navigation))
	user := webkitNavigationActionIsUserGesture(navigation) || webkitNavigationActionGetNavigationType(navigation) == navigationLinkClicked
	where := classify(uri)
	if kind == policyNewWindowAction {
		webkitPolicyDecisionIgnore(decision)
		h.openElsewhere(uri, where, user)
		return true
	}
	switch where {
	case navAllow:
		if ours(uri) {
			h.navigations[documentKey(uri)]++
		}
		webkitPolicyDecisionUse(decision)
	case navExternal:
		webkitPolicyDecisionIgnore(decision)
		if user {
			h.openExternal(uri)
		}
	default:
		webkitPolicyDecisionIgnore(decision)
	}
	return true
}

// newWindow handles a script's window.open: the app's page opens in this
// window and a web page in the browser.
func (h *host) newWindow(navigation uintptr) {
	uri := webkitURIRequestGetURI(webkitNavigationActionGetRequest(navigation))
	h.openElsewhere(uri, classify(uri), webkitNavigationActionIsUserGesture(navigation))
}

func (h *host) openElsewhere(uri string, where navigation, user bool) {
	switch {
	case ours(uri):
		webkitWebViewLoadURI(h.view, uri)
	case where == navExternal && user:
		h.openExternal(uri)
	}
}

// openExternal opens a web or mail address in its default app. Callers
// pass only addresses classify sends out.
func (h *host) openExternal(uri string) {
	launcher := gtkURILauncherNew(uri)
	gtkURILauncherLaunch(launcher, h.win, 0, 0, 0)
	gObjectUnref(launcher)
}

// ---- requests ------------------------------------------------------------

// schemeRequest answers a request for the app's origin from the Go app,
// off the GTK thread.
func (h *host) schemeRequest(req uintptr) {
	uri := webkitURISchemeRequestGetURI(req)
	method := webkitURISchemeRequestGetHTTPMethod(req)
	if method == "" {
		method = "GET"
	}
	headers := requestHeaders(webkitURISchemeRequestGetHTTPHeaders(req))
	body, err := readBody(webkitURISchemeRequestGetHTTPBody(req))
	if err != nil {
		finishBuffered(req, Response{Status: 413, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())})
		return
	}
	if answer, ok := h.answers[uri]; ok && method == "GET" {
		// A native form's answer, shown as the next document.
		delete(h.answers, uri)
		b, _ := base64.StdEncoding.DecodeString(answer.Body)
		finishBuffered(req, Response{Status: answer.Status, Headers: headerLines(answer.Headers), Body: b})
		return
	}
	// A request decidePolicy let through is a document: the window's page
	// or a frame's.
	key := documentKey(uri)
	document := h.navigations[key] > 0
	if document {
		h.navigations[key]--
		if h.navigations[key] == 0 {
			delete(h.navigations, key)
		}
	}
	gObjectRef(req)
	if wantsStream(headers) {
		go h.openStream(req, method, uri, headers, body)
		return
	}
	go func() {
		resp, err := h.app.Handle(method, uri, headers, body)
		post(func() {
			defer gObjectUnref(req)
			if err != nil {
				resp = Response{Status: 502, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())}
			}
			if target, ok := redirectTarget(uri, resp.Status, resp.Headers); ok && document {
				// A scheme request cannot redirect, so a document's
				// redirect is a page that replaces itself with the
				// target, in the window or the frame that asked.
				resp = redirectPage(target)
			}
			finishBuffered(req, resp)
		})
	}()
}

// documentKey is uri without its fragment, which a request never has.
func documentKey(uri string) string {
	key, _, _ := strings.Cut(uri, "#")
	return key
}

// requestHeaders reads a request's headers as "Name: value\n" lines.
func requestHeaders(headers uintptr) string {
	if headers == 0 {
		return ""
	}
	var it soupHeadersIter
	soupMessageHeadersIterInit(&it, headers)
	var b strings.Builder
	var name, value unsafe.Pointer
	for soupMessageHeadersIterNext(&it, &name, &value) {
		b.WriteString(goString(name))
		b.WriteString(": ")
		b.WriteString(goString(value))
		b.WriteByte('\n')
	}
	return b.String()
}

// readBody reads and releases a request's body stream.
func readBody(stream uintptr) ([]byte, error) {
	if stream == 0 {
		return nil, nil
	}
	defer gObjectUnref(stream)
	var body []byte
	buf := make([]byte, 32<<10)
	for {
		var failure uintptr
		n := gInputStreamRead(stream, unsafe.Pointer(&buf[0]), uintptr(len(buf)), 0, uintptr(unsafe.Pointer(&failure)))
		switch {
		case n < 0:
			return nil, fmt.Errorf("read the request body: %s", errorMessage(failure))
		case n == 0:
			return body, nil
		}
		body = append(body, buf[:n]...)
		if len(body) > maxRequestBody {
			return nil, fmt.Errorf("the request body is larger than %d bytes", maxRequestBody)
		}
	}
}

// finishBuffered hands WebKit a buffered answer.
func finishBuffered(req uintptr, resp Response) {
	var bytes uintptr
	if len(resp.Body) > 0 {
		bytes = gBytesNew(unsafe.Pointer(&resp.Body[0]), uintptr(len(resp.Body)))
	} else {
		bytes = gBytesNew(nil, 0)
	}
	stream := gMemoryInputStreamFromData(bytes)
	gBytesUnref(bytes)
	finishWith(req, stream, int64(len(resp.Body)), resp.Status, resp.Headers)
	gObjectUnref(stream)
}

// finishWith answers req with stream as the body.
func finishWith(req, stream uintptr, length int64, status int, headerLines string) {
	if status == 0 {
		status = 200
	}
	response := webkitURISchemeResponseNew(stream, length)
	webkitURISchemeResponseSetStatus(response, uint32(status), nil)
	if contentType := headerValue(headerLines, "Content-Type"); contentType != "" {
		webkitURISchemeResponseSetContentType(response, contentType)
	}
	headers := soupMessageHeadersNew(soupHeadersResponse)
	for _, kv := range headerPairs(headerLines) {
		soupMessageHeadersAppend(headers, kv[0], kv[1])
	}
	webkitURISchemeResponseSetHTTPHeaders(response, headers) // takes the headers
	webkitURISchemeRequestFinishWithResponse(req, response)
	gObjectUnref(response)
}

// ---- streams -------------------------------------------------------------

// pageStream is one streamed answer: the app's stream, copied into a pipe
// whose read end is the response body WebKit reads as data arrives.
type pageStream struct {
	stream Stream
	w      int // the pipe's write end
	once   sync.Once
	done   atomic.Bool
}

// openStream calls the app's Open and answers req with a pipe the stream
// is copied into.
func (h *host) openStream(req uintptr, method, uri, headers string, body []byte) {
	st, err := h.app.Open(method, uri, headers, body)
	if err != nil {
		post(func() {
			defer gObjectUnref(req)
			finishBuffered(req, Response{Status: 502, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())})
		})
		return
	}
	var fds [2]int
	if err := unix.Pipe2(fds[:], unix.O_CLOEXEC); err != nil {
		st.Close()
		post(func() {
			defer gObjectUnref(req)
			finishBuffered(req, Response{Status: 502, Headers: "Content-Type: text/plain; charset=utf-8\n", Body: []byte(err.Error())})
		})
		return
	}
	s := &pageStream{stream: st, w: fds[1]}
	post(func() {
		defer gObjectUnref(req)
		// GLib owns the read end from here and closes it when WebKit is
		// done with the body: when the page closes the stream, leaves,
		// or the window closes.
		in := gUnixInputStreamNew(int32(fds[0]), true)
		finishWith(req, in, -1, st.Status, st.Headers)
		gObjectUnref(in)
		h.streams[s] = struct{}{}
		go s.pump(func() { post(func() { delete(h.streams, s) }) })
	})
}

// stop closes the app's stream, which ends a Read waiting for data.
func (s *pageStream) stop() {
	s.once.Do(func() { go s.stream.Close() })
}

// pump copies the stream into the pipe until either ends, then closes
// both and calls finished.
func (s *pageStream) pump(finished func()) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.watch() }()
	for {
		chunk, err := s.stream.Read(streamChunk)
		if len(chunk) > 0 && writeAll(s.w, chunk) != nil {
			break
		}
		if err != nil {
			break
		}
	}
	s.done.Store(true)
	s.stop()
	wg.Wait()
	unix.Close(s.w)
	finished()
}

// watch stops the stream as soon as WebKit closes the pipe's read end,
// even while the app's stream sends nothing, until the pump is done.
func (s *pageStream) watch() {
	fds := []unix.PollFd{{Fd: int32(s.w)}}
	for !s.done.Load() {
		n, err := unix.Poll(fds, 500)
		if err == nil && n > 0 && fds[0].Revents&(unix.POLLERR|unix.POLLHUP) != 0 {
			s.stop()
			return
		}
	}
}

// writeAll writes b to fd, which is in blocking mode.
func writeAll(fd int, b []byte) error {
	for len(b) > 0 {
		n, err := unix.Write(fd, b)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// closeStreams ends every stream: the window is closing.
func (h *host) closeStreams() {
	for s := range h.streams {
		delete(h.streams, s)
		s.stop()
	}
}

// ---- bridge --------------------------------------------------------------

// scriptMessage passes a bridge.js message to the Go app and replies with
// its answer. Only the app's own page reaches the app: the host checks the
// page's address, and decidePolicy keeps other origins out of the window
// and its frames.
func (h *host) scriptMessage(value, reply uintptr) {
	if !ours(webkitWebViewGetURI(h.view)) || !jscValueIsString(value) {
		webkitScriptMessageReplyReturnErrorMessage(reply, "gofastr-native: refused")
		return
	}
	message := takeString(jscValueToString(value))
	context := gObjectRef(jscValueGetContext(value))
	webkitScriptMessageReplyRef(reply)
	go func() {
		raw := h.app.Bridge(message)
		post(func() { h.answer(context, reply, raw) })
	}()
}

// answer replies to a bridge message. A native form's answer is shown as
// the next document, under its own URL, so back, reload and relative
// links behave as after a browser's POST.
func (h *host) answer(context, reply uintptr, raw string) {
	defer gObjectUnref(context)
	defer webkitScriptMessageReplyUnref(reply)
	var a bridgeAnswer
	show := json.Unmarshal([]byte(raw), &a) == nil && a.Navigate && a.Error == ""
	if show {
		if ours(a.URL) {
			raw = shownReply(nil)
		} else {
			raw, show = shownReply(errors.New("the answer is not on the app's origin")), false
		}
	}
	value := jscValueNewString(context, raw)
	webkitScriptMessageReplyReturnValue(reply, value)
	gObjectUnref(value)
	if show {
		h.answers[a.URL] = a
		webkitWebViewLoadURI(h.view, a.URL)
	}
}

// ---- style ---------------------------------------------------------------

// The settings portal: GTK before 4.20 does not follow the desktop's
// dark style by itself, so the host reads org.freedesktop.appearance
// color-scheme and sets gtk-application-prefer-dark-theme, which WebKit
// passes to the page as prefers-color-scheme.
const (
	portalName      = "org.freedesktop.portal.Desktop"
	portalPath      = "/org/freedesktop/portal/desktop"
	portalSettings  = "org.freedesktop.portal.Settings"
	appearanceSpace = "org.freedesktop.appearance"
	colorSchemeKey  = "color-scheme"
)

// followStyle sets the dark style from the desktop's setting and follows
// its changes. Without a session bus or a settings portal, GTK's own
// default stays.
func (h *host) followStyle() {
	var failure uintptr
	bus := gBusGetSync(busSession, 0, uintptr(unsafe.Pointer(&failure)))
	if bus == 0 {
		log.Printf("webkitgtk: no session bus for the desktop's style: %s", errorMessage(failure))
		return
	}
	if scheme, ok := readColorScheme(bus); ok {
		h.setDark(prefersDark(scheme))
	}
	sender, iface, member, path, arg0 := cString(portalName), cString(portalSettings), cString("SettingChanged"), cString(portalPath), cString(appearanceSpace)
	gDBusConnectionSubscribe(bus, sender, iface, member, path, arg0, dbusSignalFlagsNone, onSettingChanged, 0, 0)
	runtime.KeepAlive([]*byte{sender, iface, member, path, arg0})
}

// readColorScheme asks the settings portal for the color scheme, with
// ReadOne or, on a portal older than version 2, Read.
func readColorScheme(bus uintptr) (uint32, bool) {
	for _, method := range []string{"ReadOne", "Read"} {
		children := [2]uintptr{gVariantNewString(appearanceSpace), gVariantNewString(colorSchemeKey)}
		params := gVariantNewTuple(unsafe.Pointer(&children[0]), 2)
		var failure uintptr
		result := gDBusConnectionCallSync(bus, portalName, portalPath, portalSettings, method, params, 0, dbusCallFlagsNone, portalTimeoutMillis, 0, uintptr(unsafe.Pointer(&failure)))
		if result == 0 {
			errorMessage(failure)
			continue
		}
		boxed := gVariantGetChildValue(result, 0)
		gVariantUnref(result)
		scheme, ok := unboxUint32(boxed)
		return scheme, ok
	}
	return 0, false
}

// unboxUint32 unwraps variants around a uint32 and releases v.
func unboxUint32(v uintptr) (uint32, bool) {
	for v != 0 && gVariantGetTypeString(v) == "v" {
		inner := gVariantGetVariant(v)
		gVariantUnref(v)
		v = inner
	}
	if v == 0 {
		return 0, false
	}
	defer gVariantUnref(v)
	if gVariantGetTypeString(v) != "u" {
		return 0, false
	}
	return gVariantGetUint32(v), true
}

// settingChanged follows a SettingChanged signal, (ssv).
func (h *host) settingChanged(params uintptr) {
	key := gVariantGetChildValue(params, 1)
	name := gVariantGetString(key, 0)
	gVariantUnref(key)
	if name != colorSchemeKey {
		return
	}
	if scheme, ok := unboxUint32(gVariantGetChildValue(params, 2)); ok {
		h.setDark(prefersDark(scheme))
	}
}

// setDark sets the style, and the color behind the page until the first
// page commits.
func (h *host) setDark(dark bool) {
	h.dark = dark
	if settings := gtkSettingsGetDefault(); settings != 0 {
		setBool(settings, "gtk-application-prefer-dark-theme", dark)
	}
	if h.view != 0 && !h.committed {
		color := background(dark)
		webkitWebViewSetBackgroundColor(h.view, &color)
	}
}

// firstCommit gives the web view WebKit's white base once the first page
// is in: WebKitGTK paints a page that sets no background of its own in
// the view's color, and a page that does not ask for a dark scheme
// expects white under its dark text. Until then the style's color keeps
// a dark window from flashing white.
func (h *host) firstCommit() {
	if h.committed {
		return
	}
	h.committed = true
	white := rgba{1, 1, 1, 1}
	webkitWebViewSetBackgroundColor(h.view, &white)
}
