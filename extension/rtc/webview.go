package rtc

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// WebViewPath is where the WebView adapter posts Go-owned signaling relay
// requests. Mount WebViewHandler there for POST next to the renderer's action
// route:
//
//	app.Router().Post(rtc.WebViewPath, rtc.WebViewHandler())
const WebViewPath = "/_rtc/signal"

const maxWebViewSignalBody = MaxSignalingMessageBytes + 4096

type webViewSignalRequest struct {
	Op      string `json:"op"`
	Session string `json:"session"`
	Message string `json:"message,omitempty"`
}

// WebViewHandler receives same-origin POST signaling relay requests from the
// WebView adapter and dispatches them to Connect, Send, Poll, or Close in Go.
func WebViewHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")

		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "method not allowed"}))
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxWebViewSignalBody)+1))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "invalid signaling request"}))
			return
		}
		if len(body) > maxWebViewSignalBody {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "request body too large"}))
			return
		}

		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		var req webViewSignalRequest
		if err := dec.Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "invalid signaling request"}))
			return
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "invalid signaling request"}))
			return
		}
		if !validSignalingSession(req.Session) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "invalid signaling session"}))
			return
		}

		switch req.Op {
		case "connect":
			_, _ = io.WriteString(w, Connect(req.Session))
		case "send":
			_, _ = io.WriteString(w, Send(req.Session, req.Message))
		case "poll":
			_, _ = io.WriteString(w, Poll(req.Session))
		case "close":
			if !closeSignalingSession(req.Session) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "unknown signaling session"}))
				return
			}
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: true, State: "closed"}))
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSignalResult(signalResult{OK: false, Error: "invalid signaling op"}))
		}
	})
}
