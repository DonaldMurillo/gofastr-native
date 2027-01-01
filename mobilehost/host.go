// Package mobilehost runs a GoFastr app inside a phone app's process.
// Service-only hosts use framework.App.Run with framework.ServicesHost:
// no listener, HTTP server or HTTP client. WebView hosts serve requests
// in-process with no listener socket, port or loopback origin. PROTOTYPE.
//
// The native side (a WKURLSchemeHandler on iOS, a WebViewClient's
// shouldInterceptRequest on Android) hands each WebView request to
// Host.Do (or Host.Open for a streamed body such as SSE) and writes the
// answer back to the WebView. Underneath, the request travels through the
// app's real net/http server over an in-memory net.Pipe
// (framework.App.Serve on a memListener), so every middleware, timeout,
// stream and shutdown path is the one a deployed server runs.
package mobilehost

import (
	"bytes"
	"context"
	"crypto/tls"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/uihost"
)

// DefaultOrigin is the origin the WebView loads the app under. Android's
// WebViewAssetLoader convention reserves this https host for in-app
// content, so the page is a secure context and the host never resolves on
// the network. iOS cannot intercept https (WKURLSchemeHandler refuses
// http/https), so the iOS shell uses a custom scheme (see shells/ios) and
// passes its own Origin.
const DefaultOrigin = "https://appassets.androidplatform.net"

// ErrServiceOnly reports that a service-only Host has no HTTP transport.
var ErrServiceOnly = errors.New("mobilehost: service-only host has no HTTP transport")

// maxBufferedBody caps Do's response body. A larger answer is a streamed
// one and belongs on Open.
const maxBufferedBody = 64 << 20

// Config configures a Host.
type Config struct {
	// Data is the app's opened data directory (localapp.Open). Its User
	// is the identity every request is served as.
	Data *localapp.Data
	// Origin is the scheme://host the WebView loads; DefaultOrigin when
	// empty. Requests for any other origin are refused.
	Origin string
	// StartTimeout bounds the readiness wait; 30s when zero. A timeout
	// requests Stop with a separate five-second shutdown context.
	StartTimeout time.Duration
	// ServiceOnly runs App.Run with framework.ServicesHost and waits on
	// App.ServicesReady. It creates no listener, HTTP server, client or
	// cookie jar, and needs no UIHost. Do and Open return ErrServiceOnly.
	// The App must not register OnReady hooks, which require HTTP.
	ServiceOnly bool
}

// Host owns one in-process app.
type Host struct {
	cfg           Config
	origin        *url.URL
	app           *framework.App
	ln            *memListener
	client        *http.Client
	jar           http.CookieJar
	bridgeContext context.Context
	cancelBridge  context.CancelFunc

	user             *localapp.User
	authOwnsIdentity bool

	mu       sync.Mutex
	started  bool
	ready    chan struct{}
	done     chan struct{}
	serveErr error
	stopDone chan struct{}
	stopErr  error
	handlers int
	drained  chan struct{}
}

// New prepares a Host for app and registers it as the app's "mobile"
// battery (its Init installs the local identity). Call it after the app's
// UI host is mounted and before Start, unless Config.ServiceOnly is set.
func New(app *framework.App, cfg Config) (*Host, error) {
	if app == nil {
		return nil, errors.New("mobilehost: app is required")
	}
	if cfg.Origin == "" {
		cfg.Origin = DefaultOrigin
	}
	if cfg.StartTimeout == 0 {
		cfg.StartTimeout = 30 * time.Second
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Scheme == "" || origin.Host == "" || (origin.Path != "" && origin.Path != "/") {
		return nil, fmt.Errorf("mobilehost: Origin %q must be scheme://host", cfg.Origin)
	}
	if cfg.Data == nil || cfg.Data.User == nil {
		return nil, errors.New("mobilehost: Config.Data is required; open it with localapp.Open")
	}
	bridgeContext, cancelBridge := context.WithCancel(context.Background())
	h := &Host{
		cfg:           cfg,
		origin:        origin,
		app:           app,
		user:          cfg.Data.User,
		ready:         make(chan struct{}),
		done:          make(chan struct{}),
		bridgeContext: bridgeContext,
		cancelBridge:  cancelBridge,
	}
	if !cfg.ServiceOnly {
		jar, err := cookiejar.New(nil)
		if err != nil {
			cancelBridge()
			return nil, err
		}
		h.jar = jar
		h.ln = newMemListener()
		app.WrapServer(markSecure)
		//gofastr:allow(clienttimeout) the same client carries held SSE streams (Open), which a client-wide Timeout would cut; Do is bounded by its caller's context and a Stream by Close
		h.client = &http.Client{
			Transport: &http.Transport{
				DialContext: h.ln.dial,
				// The WebView negotiates its own encodings; pass bytes
				// through untouched.
				DisableCompression:  true,
				MaxIdleConnsPerHost: 8,
				IdleConnTimeout:     90 * time.Second,
			},
			// The WebView, not the host, decides what a redirect means:
			// hand 3xx back as-is. (See README: neither platform's
			// interception API can return a redirect to the WebView, so the
			// native shim follows it there.)
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	app.RegisterBattery(h)
	return h, nil
}

// Name implements framework.Battery.
func (h *Host) Name() string { return "mobile" }

// bridgeScriptPath serves bridge.js (see Bridge).
const bridgeScriptPath = "/__gofastr-mobile/bridge.js"

//go:embed bridge.js
var bridgeJS []byte

// Init implements framework.Battery: the identity middleware and the
// owner extractor, so owner-scoped entities answer the phone's one user,
// and bridge.js on every page, so the page's requests reach Bridge.
func (h *Host) Init(app *framework.App) error {
	h.authOwnsIdentity = localapp.Install()
	if !h.authOwnsIdentity {
		// Every request is the phone's one user (identityMiddleware), so
		// the startup banner's "No auth is wired" does not apply.
		app.NoteAuthenticator()
	}
	app.Use(h.trackHandlers, h.identityMiddleware)
	if h.cfg.ServiceOnly {
		return nil
	}
	app.OnReady(func(string) { close(h.ready) })
	var ui *uihost.UIHost
	for _, m := range app.Mountables() {
		if u, ok := m.(*uihost.UIHost); ok {
			ui = u
			break
		}
	}
	if ui == nil {
		return errors.New("mobilehost: mount the app's uihost.UIHost before mobilehost.New")
	}
	app.Router().Get(bridgeScriptPath, uihost.ScriptHandler(bridgeJS))
	if err := ui.RegisterExternalScript(uihost.ScriptURL(bridgeScriptPath, bridgeJS)); err != nil {
		return fmt.Errorf("mobilehost: register bridge script: %w", err)
	}
	return nil
}

// OnStart implements framework.BatteryLifecycle. Init installed the middleware.
func (h *Host) OnStart(context.Context) error { return nil }

// OnStop joins canceled handlers before the app's storage stop hooks run.
// The framework timeout middleware can return to net/http while its worker
// is still cleaning up, so draining the HTTP server alone is insufficient.
func (h *Host) OnStop(ctx context.Context) error {
	h.mu.Lock()
	if h.drained == nil {
		h.drained = make(chan struct{})
	}
	if h.handlers == 0 {
		h.mu.Unlock()
		return nil
	}
	drained := h.drained
	h.mu.Unlock()
	select {
	case <-drained:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("mobilehost: waiting for request handlers: %w", ctx.Err())
	}
}

// Count inside the timeout middleware, including cleanup after cancellation.
func (h *Host) trackHandlers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		if h.drained != nil {
			h.mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		h.handlers++
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			h.handlers--
			if h.handlers == 0 && h.drained != nil {
				close(h.drained)
			}
			h.mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

// Start runs the app and waits for ServicesReady in service-only mode,
// or OnReady after Serve starts the WebView's in-memory listener.
// Migrations, seeds and start hooks run here, so the native side should
// call it off the UI thread and show its launch screen meanwhile.
func (h *Host) Start() error {
	h.mu.Lock()
	if h.started || h.stopDone != nil {
		h.mu.Unlock()
		return errors.New("mobilehost: Start called twice")
	}
	h.started = true
	ready := (<-chan struct{})(h.ready)
	if h.cfg.ServiceOnly {
		ready = h.app.ServicesReady()
	} else {
		// The OS owns a phone app's lifecycle; there is no SIGTERM to drain on.
		h.app.Config.DisableSignalHandling = true
	}
	go func() {
		var err error
		if h.cfg.ServiceOnly {
			err = h.app.Run(context.Background(), framework.ServicesHost())
		} else {
			err = h.app.Serve(h.ln)
		}
		var shutdownDone chan struct{}
		h.mu.Lock()
		if h.stopDone == nil {
			shutdownDone = make(chan struct{})
			h.stopDone = shutdownDone
		}
		h.mu.Unlock()
		if shutdownDone != nil {
			h.cancelBridge()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = errors.Join(err, h.app.Shutdown(ctx), h.waitDatabase(ctx))
			cancel()
			h.closeTransport()
		}
		h.serveErr = err
		if h.client != nil {
			h.client.CloseIdleConnections()
		}
		close(h.done)
		if shutdownDone != nil {
			h.stopErr = err
			close(shutdownDone)
		}
	}()
	h.mu.Unlock()
	timer := time.NewTimer(h.cfg.StartTimeout)
	defer timer.Stop()
	select {
	case <-ready:
		h.mu.Lock()
		stopping := h.stopDone != nil
		h.mu.Unlock()
		if stopping {
			return errors.New("mobilehost: start: app stopped before it was ready")
		}
		return nil
	case <-h.done:
		err := h.serveErr
		if err == nil {
			err = errors.New("app stopped before it was ready")
		}
		return fmt.Errorf("mobilehost: start: %w", err)
	case <-timer.C:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return errors.Join(fmt.Errorf("mobilehost: app not ready within %s", h.cfg.StartTimeout), h.Stop(ctx))
	}
}

// Stop drains the app (OnStop hooks, batteries, open streams) and waits
// for Run or Serve to return within ctx. It then waits until no
// connection to Config.Data's database is in use or still opening (see
// waitDatabase), so no query runs on the data directory after Stop
// returns. Concurrent calls share one result.
func (h *Host) Stop(ctx context.Context) error {
	h.mu.Lock()
	if done := h.stopDone; done != nil {
		h.mu.Unlock()
		select {
		case <-done:
			return h.stopErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	h.stopDone = make(chan struct{})
	started := h.started
	h.mu.Unlock()
	h.cancelBridge()
	err := h.app.Shutdown(ctx)
	h.closeTransport()
	if started {
		select {
		case <-h.done:
			err = errors.Join(err, h.serveErr)
		case <-ctx.Done():
			err = errors.Join(err, ctx.Err())
		}
	}
	err = errors.Join(err, h.waitDatabase(ctx))
	h.stopErr = err
	close(h.stopDone)
	return err
}

// waitDatabase waits until no connection to Config.Data's database is in
// use or still opening. sql.DB.Close closes idle connections only: a
// connection a query still holds closes when the query ends, and one still
// opening opens after Close returns. App.Shutdown waits for GoFastr's own
// erasure-retention sweep, but not for a query on a goroutine it does not
// know about, such as one a caller started on Data.DB. A SQLite
// connection that opens after the caller has deleted the data directory's
// files creates app.db again. Once the app's stop hooks have closed the
// database no new connection can start, so after this returns no
// connection is left.
func (h *Host) waitDatabase(ctx context.Context) error {
	db := h.cfg.Data.DB
	if db == nil || db.Stats().InUse == 0 {
		return nil
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for db.Stats().InUse > 0 {
		select {
		case <-ctx.Done():
			return fmt.Errorf("mobilehost: database connections still in use after shutdown: %w", ctx.Err())
		case <-ticker.C:
		}
	}
	return nil
}

func (h *Host) closeTransport() {
	if h.ln != nil {
		_ = h.ln.Close()
	}
	if h.client != nil {
		h.client.CloseIdleConnections()
	}
}

// Request is one WebView request.
type Request struct {
	Method string
	// URL is absolute, under the Host's origin.
	URL    string
	Header http.Header
	Body   []byte
}

// Response is a buffered answer.
type Response struct {
	Status int
	// Header carries no Set-Cookie: cookies stay in the host's jar (see
	// roundTrip).
	Header http.Header
	Body   []byte
}

// Do serves req and buffers the whole answer, or returns ErrServiceOnly
// when the Host has no HTTP transport.
func (h *Host) Do(ctx context.Context, req *Request) (*Response, error) {
	resp, err := h.roundTrip(ctx, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBufferedBody+1))
	if err != nil {
		return nil, fmt.Errorf("mobilehost: read response: %w", err)
	}
	if len(body) > maxBufferedBody {
		return nil, fmt.Errorf("mobilehost: response over %d bytes; use Open", maxBufferedBody)
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// Stream is an answer whose body the native side pulls as it arrives:
// an SSE stream, a download, anything not worth buffering.
type Stream struct {
	Status int
	Header http.Header
	body   io.ReadCloser
}

// Read returns up to max bytes of the body, blocking until some arrive.
// It returns io.EOF at the end.
func (s *Stream) Read(max int) ([]byte, error) {
	if max <= 0 {
		max = 32 << 10
	}
	buf := make([]byte, max)
	n, err := s.body.Read(buf)
	return buf[:n], err
}

// Close ends the stream; the server sees the request context cancelled.
func (s *Stream) Close() error { return s.body.Close() }

// Open serves req and returns as soon as the response headers are in,
// or returns ErrServiceOnly when the Host has no HTTP transport.
func (h *Host) Open(ctx context.Context, req *Request) (*Stream, error) {
	resp, err := h.roundTrip(ctx, req)
	if err != nil {
		return nil, err
	}
	return &Stream{Status: resp.StatusCode, Header: resp.Header, body: resp.Body}, nil
}

// roundTrip forwards req over the in-memory transport.
//
// Cookies: neither platform lets an intercepted response set cookies in
// the WebView (WKURLSchemeHandler responses never reach WKHTTPCookieStore;
// Android ignores Set-Cookie on a WebResourceResponse), and neither
// reliably hands the WebView's cookies to the interceptor. So the host
// keeps the cookie jar itself, keyed by the WebView-visible URL: it adds
// the jar's cookies to every request and moves every Set-Cookie into the
// jar. The page's JavaScript therefore never sees these cookies (see
// README: the runtime's serverAction reads one from document.cookie).
func (h *Host) roundTrip(ctx context.Context, req *Request) (*http.Response, error) {
	if h.cfg.ServiceOnly {
		return nil, ErrServiceOnly
	}
	if req == nil {
		return nil, errors.New("mobilehost: nil request")
	}
	ext, err := url.Parse(req.URL)
	if err != nil {
		return nil, fmt.Errorf("mobilehost: bad URL: %w", err)
	}
	if !strings.EqualFold(ext.Scheme, h.origin.Scheme) || !strings.EqualFold(ext.Host, h.origin.Host) {
		return nil, fmt.Errorf("mobilehost: %s is not under the app origin %s", ext.Redacted(), h.origin)
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	// The pipe speaks plain HTTP/1.1; the URL only names the path. Host
	// stays the WebView-visible host so absolute URLs the app builds and
	// same-origin checks agree with what the page sees.
	inner := &url.URL{Scheme: "http", Host: h.origin.Host, Path: ext.Path, RawPath: ext.RawPath, RawQuery: ext.RawQuery}
	var body io.Reader
	if len(req.Body) > 0 {
		body = bytes.NewReader(req.Body)
	}
	hr, err := http.NewRequestWithContext(ctx, method, inner.String(), body)
	if err != nil {
		return nil, fmt.Errorf("mobilehost: build request: %w", err)
	}
	for k, vs := range req.Header {
		if hopByHop(k) {
			continue
		}
		for _, v := range vs {
			hr.Header.Add(k, v)
		}
	}
	// The page is a secure context (https on Android; a custom scheme the
	// shell serves on iOS). markSecure tells the app so on the server
	// side; the header carries the same answer to code that reads it
	// directly, replacing the WebView's own value, if any.
	hr.Header.Set("X-Forwarded-Proto", "https")
	jarURL := h.jarURL(ext)
	for _, c := range h.jar.Cookies(jarURL) {
		hr.AddCookie(c)
	}
	resp, err := h.client.Do(hr)
	if err != nil {
		return nil, fmt.Errorf("mobilehost: %w", err)
	}
	if cs := resp.Cookies(); len(cs) > 0 {
		h.jar.SetCookies(jarURL, cs)
	}
	resp.Header.Del("Set-Cookie")
	return resp, nil
}

// jarURL keys the cookie jar. It is always https: net/http/cookiejar
// sends a Secure cookie only to an https URL, and the iOS shell's custom
// scheme is as private as https (nothing outside the app can load it).
func (h *Host) jarURL(ext *url.URL) *url.URL {
	return &url.URL{Scheme: "https", Host: h.origin.Host, Path: ext.Path}
}

func hopByHop(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Connection", "Keep-Alive", "Proxy-Connection", "Transfer-Encoding", "Upgrade", "Te", "Trailer", "Host", "Content-Length":
		return true
	}
	return false
}

// markSecure marks every request the in-memory listener serves as
// arriving over TLS. The page is a secure context, but the pipe carries
// no TLS, so without it the app reads each request as plaintext: no HSTS,
// no Secure or __Host- CSRF cookie, handler.IsHTTPS false. gofastr
// honours X-Forwarded-Proto only from a TrustedProxies peer, and a pipe
// peer has no IP address to list. Only this transport can reach the
// server (there is no socket), so the TLS it reports is the one the
// WebView's origin stands for. The state carries no peer certificates:
// nothing was presented.
func markSecure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			r = r.WithContext(r.Context())
			r.TLS = &tls.ConnectionState{HandshakeComplete: true}
		}
		next.ServeHTTP(w, r)
	})
}

// identityMiddleware hands every request the local identity. Unlike the
// desktop shell's, it needs no boot gate: only the in-process transport
// can reach the server (there is no socket), so every request that
// arrives came from this app's WebView. When battery/auth owns identity
// it hands out nothing: auth's "anonymous" is a decision.
func (h *Host) identityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.authOwnsIdentity {
			if _, ok := handler.GetUser(r.Context()); !ok {
				r = r.WithContext(handler.SetUser(r.Context(), h.user))
			}
		}
		next.ServeHTTP(w, r)
	})
}
