package previewhost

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
var PreviewAssets embed.FS

var (
	previewShellTemplate = template.Must(template.ParseFS(PreviewAssets, "preview/shell.html"))
	previewUnavailable   = template.Must(template.New("unavailable").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}}</title>
<style>body{font:14px/1.45 system-ui,sans-serif;margin:24px}pre{white-space:pre-wrap;font:12px/1.45 ui-monospace,Menlo,monospace}</style>
</head><body><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Error}}<pre>{{.Error}}</pre>{{end}}</body></html>
`))
)

const (
	previewMaxError  = 64 << 10
	PreviewShellPath = "/__gofastr/preview"
)

type PreviewFrame struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	SafeTop    int    `json:"safeTop"`
	SafeBottom int    `json:"safeBottom"`
}

var previewFrames = []PreviewFrame{
	{ID: "iphone", Label: "iPhone (393 × 852)", Width: 393, Height: 852, SafeTop: 59, SafeBottom: 34},
	{ID: "pixel", Label: "Pixel (412 × 915)", Width: 412, Height: 915, SafeTop: 24, SafeBottom: 24},
	{ID: "responsive", Label: "Responsive (full window)"},
}

func PreviewFrameByID(id string) (PreviewFrame, bool) {
	for _, f := range previewFrames {
		if f.ID == id {
			return f, true
		}
	}
	return PreviewFrame{}, false
}

type PreviewStatus struct {
	State string `json:"state"`
	Build int    `json:"build"`
	Error string `json:"error,omitempty"`
}

type PreviewShellOptions struct {
	Name            string
	Frame           string
	FrameFixed      bool
	Appearance      string
	AppearanceFixed bool
	SafeTop         int
	SafeBottom      int
	Start           string
}

type previewShownDoc struct {
	status  int
	headers [][2]string
	body    []byte
	at      time.Time
}

type PreviewServer struct {
	Origin, Host, Port string
	shell              PreviewShellOptions
	client             *http.Client
	proxy              *httputil.ReverseProxy

	mu          sync.Mutex
	status      PreviewStatus
	target      *url.URL
	targetToken string
	shown       map[string]previewShownDoc
	clients     map[chan PreviewStatus]struct{}
	done        chan struct{}
	closed      bool
}

func ListenPreview(port int) (net.Listener, error) {
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("--port must be between 0 and 65535")
	}
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func NewPreviewServer(addr net.Addr, shell PreviewShellOptions) (*PreviewServer, error) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() || tcp.IP.To4() == nil {
		return nil, fmt.Errorf("preview must listen on 127.0.0.1, not %s", addr)
	}
	port := strconv.Itoa(tcp.Port)
	host := net.JoinHostPort("127.0.0.1", port)
	s := &PreviewServer{
		Origin: "http://" + host, Host: host, Port: port, shell: shell,
		status:  PreviewStatus{State: "starting"},
		shown:   map[string]previewShownDoc{},
		clients: map[chan PreviewStatus]struct{}{},
		done:    make(chan struct{}),
		client:  &http.Client{Timeout: 2 * time.Minute},
	}
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(req *httputil.ProxyRequest) {
			if target, token := s.currentTarget(); target != nil {
				req.SetURL(target)
				if token != "" {
					req.Out.Header.Set(PreviewTokenHeader, token)
				} else {
					req.Out.Header.Del(PreviewTokenHeader)
				}
			}
			req.Out.Host = req.In.Host
		},
		FlushInterval:  -1,
		ModifyResponse: allowSameOriginFraming,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.unavailable(w, http.StatusBadGateway, "The app did not answer", "The app process is restarting or stopped. The page reloads when the next build is ready.", "")
		},
	}
	return s, nil
}

func (s *PreviewServer) URL() string { return s.Origin + PreviewShellPath }

// ownHost reports whether a request is addressed to this server. Checking
// Host blocks DNS rebinding: a page on another name that resolves to
// 127.0.0.1 still sends its own name.
func (s *PreviewServer) ownHost(host string) bool { return host == s.Host }

func (s *PreviewServer) ownOrigin(o string) bool { return o == s.Origin }

func (s *PreviewServer) currentTarget() (*url.URL, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.target, s.targetToken
}

func (s *PreviewServer) SetTarget(addr, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.shown)
	if addr == "" {
		s.target, s.targetToken = nil, ""
		return
	}
	s.target, s.targetToken = &url.URL{Scheme: "http", Host: addr}, token
}

func (s *PreviewServer) putShown(uri string, doc previewShownDoc) {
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

func (s *PreviewServer) takeShown(uri string) (previewShownDoc, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, ok := s.shown[uri]
	if ok {
		delete(s.shown, uri)
	}
	return doc, ok
}

func (s *PreviewServer) SetStatus(status PreviewStatus) {
	if len(status.Error) > previewMaxError {
		status.Error = status.Error[:previewMaxError] + "\n[output truncated]"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
	for client := range s.clients {
		select {
		case <-client:
		default:
		}
		client <- status
	}
}

func (s *PreviewServer) CurrentStatus() PreviewStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *PreviewServer) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
}

func (s *PreviewServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.ownHost(r.Host) {
		if r.Host == "localhost:"+s.Port && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, s.Origin+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		http.Error(w, "this preview answers only "+s.Origin, http.StatusForbidden)
		return
	}
	if s.control(w, r) {
		return
	}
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
		if st := s.CurrentStatus(); st.State == "failed" {
			s.unavailable(w, http.StatusServiceUnavailable, "Build failed", "Save a fix to rebuild. This page reloads when the build succeeds.", st.Error)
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

// previewControlPaths are the preview's own endpoints. Everything else
// under /__gofastr/ belongs to the app: its runtime scripts, component
// styles and action endpoints live there too.
var previewControlPaths = map[string]bool{
	"/__gofastr": true, "/__gofastr/": true, PreviewShellPath: true, "/__gofastr/preview.js": true, "/__gofastr/preview.css": true,
	"/__gofastr/events": true, "/__gofastr/status": true, PreviewBridgePath: true,
}

// control answers the preview's own endpoints and reports whether it did.
func (s *PreviewServer) control(w http.ResponseWriter, r *http.Request) bool {
	if !previewControlPaths[r.URL.Path] {
		return false
	}
	setPreviewHeaders(w.Header())
	switch r.URL.Path {
	case "/__gofastr", "/__gofastr/":
		http.Redirect(w, r, PreviewShellPath, http.StatusFound)
	case PreviewShellPath:
		s.serveShell(w, r)
	case "/__gofastr/preview.js":
		s.serveAsset(w, r, "preview/shell.js", "text/javascript; charset=utf-8")
	case "/__gofastr/preview.css":
		s.serveAsset(w, r, "preview/shell.css", "text/css; charset=utf-8")
	case "/__gofastr/events":
		if s.controlAllowed(w, r, false) {
			s.serveEvents(w, r)
		}
	case "/__gofastr/status":
		if s.controlAllowed(w, r, false) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(s.CurrentStatus())
		}
	case PreviewBridgePath:
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return true
		}
		if s.controlAllowed(w, r, true) {
			s.relayBridge(w, r)
		}
	}
	return true
}

func (s *PreviewServer) controlAllowed(w http.ResponseWriter, r *http.Request, requireOrigin bool) bool {
	if origin := r.Header.Get("Origin"); origin != "" && !s.ownOrigin(origin) || origin == "" && requireOrigin {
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

type previewShellData struct {
	Name, Frame, Appearance, Start, Error, StatusText string
	SafeTop, SafeBottom                               int
	Frames                                            []PreviewFrame
	Config                                            map[string]any
}

func (s *PreviewServer) shellData() (previewShellData, error) {
	status := s.CurrentStatus()
	config := map[string]any{
		"frames": previewFrames, "frame": s.shell.Frame, "frameFixed": s.shell.FrameFixed,
		"appearanceFixed": s.shell.AppearanceFixed, "start": s.shell.Start,
		"events": "/__gofastr/events", "bridge": PreviewBridgePath, "build": status.Build, "status": status,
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

func (s *PreviewServer) serveShell(w http.ResponseWriter, r *http.Request) {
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

func (s *PreviewServer) serveAsset(w http.ResponseWriter, r *http.Request, name, contentType string) {
	content, err := PreviewAssets.ReadFile(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(content)
}

func (s *PreviewServer) serveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	updates := make(chan PreviewStatus, 1)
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

func (s *PreviewServer) relayBridge(w http.ResponseWriter, r *http.Request) {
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
	forward, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target.String()+PreviewBridgePath, bytes.NewReader(msg))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	forward.Header.Set("Content-Type", "application/json")
	if token != "" {
		forward.Header.Set(PreviewTokenHeader, token)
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
	w.Header().Set("Content-Type", "application/json")
	if resp.StatusCode == http.StatusOK {
		if navReply, handled := s.stageNavigationReply(raw); handled {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(navReply)
			return
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(raw)
}

func (s *PreviewServer) stageNavigationReply(raw []byte) ([]byte, bool) {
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
	navErr := func(msg string) ([]byte, bool) {
		out, _ := json.Marshal(map[string]any{"id": reply.ID, "error": msg})
		return out, true
	}
	target, err := url.Parse(reply.URL)
	if err != nil || target.Path == "" {
		return navErr("invalid navigation reply URL")
	}
	if (target.Scheme != "" || target.Host != "") && target.Scheme+"://"+target.Host != s.Origin {
		return navErr("off-origin navigation reply refused")
	}
	uri := target.RequestURI()
	if !strings.HasPrefix(uri, "/") || uri == "/__gofastr" || strings.HasPrefix(uri, "/__gofastr/") {
		return navErr("invalid navigation path")
	}
	body, err := base64.StdEncoding.DecodeString(reply.Body)
	if err != nil {
		return navErr("invalid navigation body encoding")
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

func (s *PreviewServer) serveShown(w http.ResponseWriter, doc previewShownDoc) {
	header := http.Header{}
	for _, pair := range doc.headers {
		if pair[0] != "" {
			header.Add(pair[0], pair[1])
		}
	}
	_ = allowSameOriginFraming(&http.Response{Header: header})
	for name, values := range header {
		for _, v := range values {
			w.Header().Add(name, v)
		}
	}
	w.WriteHeader(doc.status)
	_, _ = w.Write(doc.body)
}

func (s *PreviewServer) unavailable(w http.ResponseWriter, code int, title, message, detail string) {
	setPreviewHeaders(w.Header())
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'self'")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_ = previewUnavailable.Execute(w, map[string]string{"Title": title, "Message": message, "Error": detail})
}

func allowSameOriginFraming(resp *http.Response) error {
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		if values := resp.Header.Values(name); len(values) > 0 {
			resp.Header.Del(name)
			for _, v := range values {
				resp.Header.Add(name, SameOriginFrameAncestors(v))
			}
		}
	}
	if resp.Header.Get("X-Frame-Options") != "" {
		resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
	}
	resp.Header.Del("Strict-Transport-Security")
	return nil
}

func SameOriginFrameAncestors(policy string) string {
	directives := strings.Split(policy, ";")
	for i, d := range directives {
		if fields := strings.Fields(d); len(fields) > 0 && strings.EqualFold(fields[0], "frame-ancestors") {
			directives[i] = " frame-ancestors 'self'"
			if i == 0 {
				directives[i] = "frame-ancestors 'self'"
			}
		}
	}
	return strings.Join(directives, ";")
}

func ShutdownPreview(server *http.Server, s *PreviewServer) error {
	s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return server.Shutdown(ctx)
}
