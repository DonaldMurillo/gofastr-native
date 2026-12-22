package blockeditor

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// WebViewPath is where the WebView adapter posts save and cancel requests to
// Go. Mount WebViewHandler there for POST next to the renderer's action route:
//
//	app.Router().Post(blockeditor.WebViewPath, blockeditor.WebViewHandler())
const WebViewPath = "/_blockeditor/save"

// webViewSaveHeader marks the answers of WebViewHandler. The page keeps text
// that was answered by something else, such as a sign-in check in front of it.
const webViewSaveHeader = "Gofastr-Block-Editor"

const maxWebViewSaveBody = extension.MaxComponentPayload

type webViewSaveRequest struct {
	Session  string `json:"session"`
	Base     string `json:"base,omitempty"`
	Revision string `json:"revision,omitempty"`
	Title    string `json:"title,omitempty"`
	Markdown string `json:"markdown,omitempty"`
	Cancel   bool   `json:"cancel,omitempty"`
	Leave    bool   `json:"leave,omitempty"`
}

// WebViewHandler receives the POST save and cancel requests of the WebView
// adapter and dispatches them to Save or Cancel in Go. It does not check where
// a request comes from: whoever has a session ID can save with it.
func WebViewHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set(webViewSaveHeader, "save")

		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = io.WriteString(w, encodeSaveResult(false, "method not allowed"))
			return
		}

		body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxWebViewSaveBody)+1))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSaveResult(false, "invalid save request"))
			return
		}
		if len(body) > maxWebViewSaveBody {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = io.WriteString(w, unhandledSave("request body too large"))
			return
		}

		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		var req webViewSaveRequest
		if err := dec.Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSaveResult(false, "invalid save request"))
			return
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSaveResult(false, "invalid save request"))
			return
		}
		if !validSaveSession(req.Session) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, encodeSaveResult(false, "invalid save session"))
			return
		}

		if req.Cancel {
			if !cancelSession(req.Session) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, encodeSaveResult(false, "unknown save session"))
				return
			}
			_, _ = io.WriteString(w, encodeSaveResult(true, ""))
			return
		}

		_, _ = io.WriteString(w, saveText(req.Session, req.Base, req.Revision, req.Title, req.Markdown, req.Leave))
	})
}
