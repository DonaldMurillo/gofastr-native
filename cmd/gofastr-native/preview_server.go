package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed preview
var previewAssets embed.FS

var previewShellTemplate = template.Must(template.ParseFS(previewAssets, "preview/shell.html"))

// previewUnavailable answers app requests while no build is running.
var previewUnavailable = template.Must(template.New("unavailable").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}}</title>
<style>body{font:14px/1.45 system-ui,sans-serif;margin:24px}pre{white-space:pre-wrap;font:12px/1.45 ui-monospace,Menlo,monospace}</style>
</head><body><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Error}}<pre>{{.Error}}</pre>{{end}}</body></html>
`))

// previewMaxError bounds the build output kept for the page.
const previewMaxError = 64 << 10

const previewShellPath = "/__gofastr/preview"

// previewFrame is one device choice in the shell. Width and Height are CSS
// pixels of the viewport including the safe areas; zero means the window.
type previewFrame struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	SafeTop    int    `json:"safeTop"`
	SafeBottom int    `json:"safeBottom"`
}

var previewFrames = []previewFrame{
	{ID: "iphone", Label: "iPhone (393 × 852)", Width: 393, Height: 852, SafeTop: 59, SafeBottom: 34},
	{ID: "pixel", Label: "Pixel (412 × 915)", Width: 412, Height: 915, SafeTop: 24, SafeBottom: 24},
	{ID: "responsive", Label: "Responsive (full window)"},
}

func previewFrameByID(id string) (previewFrame, bool) {
	for _, frame := range previewFrames {
		if frame.ID == id {
			return frame, true
		}
	}
	return previewFrame{}, false
}

// previewStatus is what the shell shows. Build counts successful builds;
// the shell reloads the app whenever it changes.
type previewStatus struct {
	State string `json:"state"` // starting, building, ready or failed
	Build int    `json:"build"`
	Error string `json:"error,omitempty"`
}

// previewShellOptions are the shell's starting choices.
type previewShellOptions struct {
	Name            string
	Frame           string
	FrameFixed      bool // --frame was given: ignore the tab's last choice
	Appearance      string
	AppearanceFixed bool
	SafeTop         int
	SafeBottom      int
	Start           string // first app path
}

// previewShownDoc is one document returned by a navigating native POST
// form through the bridge, held until the framed iframe fetches its URL.
type previewShownDoc struct {
	status  int
	headers [][2]string
	body    []byte
	at      time.Time
}

// previewServer serves the shell and its control endpoints itself and
// proxies everything else to the running app process. It answers only
// requests addressed to its own loopback origin.
type previewServer struct {
	origin string // http://127.0.0.1:port
	host   string // 127.0.0.1:port
	port   string
	shell  previewShellOptions
	client *http.Client
	proxy  *httputil.ReverseProxy

	mu          sync.Mutex
	status      previewStatus
	target      *url.URL // the app process; nil when none runs
	targetToken string   // per-process secret sent in previewTokenHeader
	shown       map[string]previewShownDoc
	clients     map[chan previewStatus]struct{}
	done        chan struct{}
	closed      bool
}

// listenPreview binds the preview to 127.0.0.1 only. Port 0 picks a free
// port.
func listenPreview(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("--port must be between 0 and 65535")
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func newPreviewServer(addr net.Addr, shell previewShellOptions) (*previewServer, error) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() || tcp.IP.To4() == nil {
		return nil, fmt.Errorf("preview must listen on 127.0.0.1, not %s", addr)
	}
	port := strconv.Itoa(tcp.Port)
	s := &previewServer{
		host:    net.JoinHostPort("127.0.0.1", port),
		port:    port,
		shell:   shell,
		status:  previewStatus{State: "starting"},
		shown:   map[string]previewShownDoc{},
		clients: map[chan previewStatus]struct{}{},
		done:    make(chan struct{}),
		client:  &http.Client{Timeout: 2 * time.Minute},
	}
	s.origin = "http://" + s.host
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(request *httputil.ProxyRequest) {
			if target, token := s.currentTarget(); target != nil {
				request.SetURL(target)
				if token != "" {
					request.Out.Header.Set(previewTokenHeader, token)
				} else {
					request.Out.Header.Del(previewTokenHeader)
				}
			}
			request.Out.Host = request.In.Host
		},
		FlushInterval:  -1, // stream server-sent events as they arrive
		ModifyResponse: allowSameOriginFraming,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.unavailable(w, http.StatusBadGateway, "The app did not answer", "The app process is restarting or stopped. The page reloads when the next build is ready.", "")
		},
	}
	return s, nil
}

// URL is the address to open in a browser.
func (s *previewServer) URL() string { return s.origin + previewShellPath }

func (s *previewServer) currentTarget() (*url.URL, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target, s.targetToken
}

// setTarget points the proxy at the app process listening on addr with
// per-process authentication token, or at nothing when addr is "".
func (s *previewServer) setTarget(addr, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.shown)
	if addr == "" {
		s.target = nil
		s.targetToken = ""
		return
	}
	s.target = &url.URL{Scheme: "http", Host: addr}
	s.targetToken = token
}

func (s *previewServer) putShown(uri string, doc previewShownDoc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, existing := range s.shown {
		if now.Sub(existing.at) > 30*time.Second {
			delete(s.shown, k)
		}
	}
	if len(s.shown) >= 16 {
		clear(s.shown)
	}
	doc.at = now
	s.shown[uri] = doc
}

func (s *previewServer) takeShown(uri string) (previewShownDoc, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.shown[uri]
	if ok {
		delete(s.shown, uri)
	}
	return doc, ok
}

// setStatus records the build state and sends it to every open shell.
func (s *previewServer) setStatus(status previewStatus) {
	if len(status.Error) > previewMaxError {
		status.Error = status.Error[:previewMaxError] + "\n[output truncated]"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
	for client := range s.clients {
		// Only the latest status matters: replace one a slow tab has not read.
		select {
		case <-client:
		default:
		}
		client <- status
	}
}

func (s *previewServer) currentStatus() previewStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// close ends every event stream, so http.Server.Shutdown does not wait for
// them.
func (s *previewServer) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
}

// ownHost reports whether a request is addressed to this server. Checking
// Host blocks DNS rebinding: a page on another name that resolves to
// 127.0.0.1 still sends its own name.
func (s *previewServer) ownHost(host string) bool { return host == s.host }

// ownOrigin reports whether an Origin header names this server.
func (s *previewServer) ownOrigin(origin string) bool { return origin == s.origin }

func (s *previewServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.ownHost(r.Host) {
		if r.Host == "localhost:"+s.port && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, s.origin+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		http.Error(w, "this preview answers only "+s.origin, http.StatusForbidden)
		return
	}
	path := r.URL.Path
	if path == "/__gofastr" || strings.HasPrefix(path, "/__gofastr/") {
		s.control(w, r)
		return
	}
	// The app's own pages. A state-changing request from another origin is
	// refused before it reaches the app.
	if origin := r.Header.Get("Origin"); origin != "" && !s.ownOrigin(origin) && !safeMethod(r.Method) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		if doc, ok := s.takeShown(r.URL.RequestURI()); ok {
			s.serveShown(w, doc)
			return
		}
	}
	if target, _ := s.currentTarget(); target == nil {
		status := s.currentStatus()
		if status.State == "failed" {
			s.unavailable(w, http.StatusServiceUnavailable, "Build failed", "Save a fix to rebuild. This page reloads when the build succeeds.", status.Error)
		} else {
			s.unavailable(w, http.StatusServiceUnavailable, "Building", "The first build is running. This page reloads when it is ready.", "")
		}
		return
	}
	s.proxy.ServeHTTP(w, r)
}

func safeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// control serves /__gofastr/. Endpoints that report or relay app state
// refuse an Origin other than the preview's own.
func (s *previewServer) control(w http.ResponseWriter, r *http.Request) {
	setPreviewHeaders(w.Header())
	switch r.URL.Path {
	case "/__gofastr", "/__gofastr/":
		http.Redirect(w, r, previewShellPath, http.StatusFound)
	case previewShellPath:
		s.serveShell(w, r)
	case "/__gofastr/preview.js":
		s.serveAsset(w, r, "preview/shell.js", "text/javascript; charset=utf-8")
	case "/__gofastr/preview.css":
		s.serveAsset(w, r, "preview/shell.css", "text/css; charset=utf-8")
	case "/__gofastr/events":
		if !s.controlAllowed(w, r, false) {
			return
		}
		s.serveEvents(w, r)
	case "/__gofastr/status":
		if !s.controlAllowed(w, r, false) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.currentStatus())
	case previewBridgePath:
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAllowed(w, r, true) {
			return
		}
		s.relayBridge(w, r)
	default:
		http.NotFound(w, r)
	}
}

// controlAllowed checks Origin and Sec-Fetch-Site. requireOrigin is set for
// requests that act on the app: browsers always send Origin on a POST.
func (s *previewServer) controlAllowed(w http.ResponseWriter, r *http.Request, requireOrigin bool) bool {
	origin := r.Header.Get("Origin")
	if origin != "" && !s.ownOrigin(origin) || origin == "" && requireOrigin {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		http.Error(w, "cross-site request refused", http.StatusForbidden)
		return false
	}
	return true
}

func setPreviewHeaders(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	header.Set("X-Frame-Options", "DENY")
}

// previewShellData is what shell.html renders. html/template writes Config
// as JSON escaped for the script element that holds it.
type previewShellData struct {
	Name, Frame, Appearance, Start, Error, StatusText string
	SafeTop, SafeBottom                               int
	Frames                                            []previewFrame
	Config                                            map[string]any
}

func (s *previewServer) shellData() (previewShellData, error) {
	status := s.currentStatus()
	config := map[string]any{
		"frames":          previewFrames,
		"frame":           s.shell.Frame,
		"frameFixed":      s.shell.FrameFixed,
		"appearanceFixed": s.shell.AppearanceFixed,
		"start":           s.shell.Start,
		"events":          "/__gofastr/events",
		"bridge":          previewBridgePath,
		"build":           status.Build,
		"status":          status,
	}
	text := map[string]string{"starting": "Starting…", "building": "Building…", "failed": "Build failed"}[status.State]
	if status.State == "ready" {
		text = "Build " + strconv.Itoa(status.Build)
	}
	return previewShellData{
		Name: s.shell.Name, Frame: s.shell.Frame, Appearance: s.shell.Appearance, Start: s.shell.Start,
		Error: status.Error, StatusText: text, SafeTop: s.shell.SafeTop, SafeBottom: s.shell.SafeBottom,
		Frames: previewFrames, Config: config,
	}, nil
}

func (s *previewServer) serveShell(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	data, err := s.shellData()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var page bytes.Buffer
	if err := previewShellTemplate.Execute(&page, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page.Bytes())
}

func (s *previewServer) serveAsset(w http.ResponseWriter, r *http.Request, name, contentType string) {
	content, err := previewAssets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(content)
}

// serveEvents streams status changes as server-sent events, starting with
// the current status.
func (s *previewServer) serveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	updates := make(chan previewStatus, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, "preview stopped", http.StatusServiceUnavailable)
		return
	}
	s.clients[updates] = struct{}{}
	updates <- s.status
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, updates)
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		case <-keepAlive.C:
			_, _ = io.WriteString(w, ": keep-alive\n\n")
		case status := <-updates:
			encoded, err := json.Marshal(status)
			if err != nil {
				return
			}
			if _, err := fmt.Fprintf(w, "event: status\ndata: %s\n\n", encoded); err != nil {
				return
			}
		}
		flusher.Flush()
	}
}

// relayBridge hands one bridge message to the app process and returns its
// reply. Navigating replies from native POST forms are staged for the
// iframe to load at the reply URL, matching browsersim.Session.relay.
func (s *previewServer) relayBridge(w http.ResponseWriter, r *http.Request) {
	target, token := s.currentTarget()
	if target == nil {
		http.Error(w, "no app is running", http.StatusServiceUnavailable)
		return
	}
	msg, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		http.Error(w, "message too large", http.StatusRequestEntityTooLarge)
		return
	}
	forward, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String()+previewBridgePath, bytes.NewReader(msg))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	forward.Header.Set("Content-Type", "application/json")
	if token != "" {
		forward.Header.Set(previewTokenHeader, token)
	}
	resp, err := s.client.Do(forward)
	if err != nil {
		http.Error(w, "the app did not answer", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		http.Error(w, "could not read bridge reply", http.StatusBadGateway)
		return
	}
	if resp.StatusCode == http.StatusOK {
		if navReply, handled := s.stageNavigationReply(raw); handled {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(navReply)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

func (s *previewServer) stageNavigationReply(raw []byte) ([]byte, bool) {
	var reply struct {
		ID       string      `json:"id"`
		Status   int         `json:"status"`
		URL      string      `json:"url"`
		Headers  [][2]string `json:"headers"`
		Body     string      `json:"body"`
		Error    string      `json:"error"`
		Navigate bool        `json:"navigate"`
	}
	if json.Unmarshal(raw, &reply) != nil || !reply.Navigate || reply.Error != "" {
		return nil, false
	}
	target, err := url.Parse(reply.URL)
	if err != nil || target.Path == "" {
		out, _ := json.Marshal(map[string]any{"id": reply.ID, "error": "invalid navigation reply URL"})
		return out, true
	}
	if target.Scheme != "" || target.Host != "" {
		if target.Scheme+"://"+target.Host != s.origin {
			out, _ := json.Marshal(map[string]any{"id": reply.ID, "error": "off-origin navigation reply refused"})
			return out, true
		}
	}
	uri := target.RequestURI()
	if !strings.HasPrefix(uri, "/") || uri == "/__gofastr" || strings.HasPrefix(uri, "/__gofastr/") {
		out, _ := json.Marshal(map[string]any{"id": reply.ID, "error": "invalid navigation path"})
		return out, true
	}
	body, err := base64.StdEncoding.DecodeString(reply.Body)
	if err != nil {
		out, _ := json.Marshal(map[string]any{"id": reply.ID, "error": "invalid navigation body encoding"})
		return out, true
	}
	status := reply.Status
	if status == 0 {
		status = http.StatusOK
	}
	s.putShown(uri, previewShownDoc{status: status, headers: reply.Headers, body: body})
	navURL := uri
	if target.Fragment != "" {
		navURL += "#" + target.Fragment
	}
	out, _ := json.Marshal(map[string]any{"id": reply.ID, "navigate": true, "url": navURL})
	return out, true
}

func (s *previewServer) serveShown(w http.ResponseWriter, doc previewShownDoc) {
	header := http.Header{}
	for _, pair := range doc.headers {
		if pair[0] != "" {
			header.Add(pair[0], pair[1])
		}
	}
	_ = allowSameOriginFraming(&http.Response{Header: header})
	for name, values := range header {
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.WriteHeader(doc.status)
	_, _ = w.Write(doc.body)
}

func (s *previewServer) unavailable(w http.ResponseWriter, code int, title, message, detail string) {
	setPreviewHeaders(w.Header())
	// The shell frames this page, so it may be framed by its own origin.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = previewUnavailable.Execute(w, map[string]string{"Title": title, "Message": message, "Error": detail})
}

// allowSameOriginFraming lets the shell frame the app's pages. Apps
// usually forbid all framing (frame-ancestors 'none', X-Frame-Options
// DENY); the preview allows its own origin instead and changes nothing
// else in the policy. It also drops Strict-Transport-Security.
func allowSameOriginFraming(resp *http.Response) error {
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		values := resp.Header.Values(name)
		if len(values) == 0 {
			continue
		}
		rewritten := make([]string, 0, len(values))
		for _, value := range values {
			rewritten = append(rewritten, sameOriginFrameAncestors(value))
		}
		resp.Header.Del(name)
		for _, value := range rewritten {
			resp.Header.Add(name, value)
		}
	}
	if resp.Header.Get("X-Frame-Options") != "" {
		resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
	}
	// The preview is plain HTTP on a loopback address; a browser must not
	// remember an HTTPS-only rule for it.
	resp.Header.Del("Strict-Transport-Security")
	return nil
}

func sameOriginFrameAncestors(policy string) string {
	directives := strings.Split(policy, ";")
	for i, directive := range directives {
		fields := strings.Fields(directive)
		if len(fields) > 0 && strings.EqualFold(fields[0], "frame-ancestors") {
			directives[i] = " frame-ancestors 'self'"
			if i == 0 {
				directives[i] = "frame-ancestors 'self'"
			}
		}
	}
	return strings.Join(directives, ";")
}

// shutdownPreview stops the HTTP server, ending open event streams first.
func shutdownPreview(server *http.Server, s *previewServer) error {
	s.close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return server.Shutdown(ctx)
}
