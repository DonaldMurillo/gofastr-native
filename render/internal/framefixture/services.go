package framefixture

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ServiceCall records the inputs and outcome received by a continuation.
type ServiceCall struct {
	Request nativeui.Request
	Outcome nativeui.ServiceResult
}

// Services is a draft-backed editor with explicit desktop service actions.
type Services struct {
	app           *nativeui.App
	runtime       *nativeui.Runtime
	Calls         []ServiceCall
	ReadOperation string
}

func NewServices(t testing.TB) *Services {
	t.Helper()
	return newServices(t, false)
}

func NewFileSharing(t testing.TB) *Services {
	t.Helper()
	return newServices(t, true)
}

func newServices(t testing.TB, shareFiles bool) *Services {
	t.Helper()
	f := &Services{ReadOperation: sharing.ClipboardRead}
	shareLabel := "Share text"
	if shareFiles {
		shareLabel = "Share files"
	}
	settle := func(_ context.Context, request nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
		f.Calls = append(f.Calls, ServiceCall{request, outcome})
		return nativeui.Result{}, nil
	}
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Editor", Actions: []nativeui.Action{
				{ID: "copy", Label: "Copy text", Primary: true},
				{ID: "open", Label: "Open link", Icon: nativeui.IconInfo},
				{ID: "read", Label: "Read clipboard", Icon: nativeui.IconNotes},
				{ID: "share", Label: shareLabel, Icon: nativeui.IconShare},
			}, Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "body", Kind: "multiline", Label: "Text", Value: "saved text"},
				{Key: "url", Kind: "text", Label: "URL", Value: "https://example.org/help", Required: true},
			}, Draft: &nativeui.Draft{Key: "editor"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"copy": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "copy", Clipboard: &sharing.Clipboard{Text: request.Values["body"]}}}, nil
			},
			"open": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "open", OpenURL: &links.Open{URL: request.Values["url"]}}}, nil
			},
			"read": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "read", Clipboard: &sharing.Clipboard{Operation: f.ReadOperation}}}, nil
			},
			"share": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				body := request.Values["body"]
				share := sharing.Request{Title: "Editor text", Text: body}
				if shareFiles {
					share = sharing.Request{Files: []files.Document{{Name: "draft.txt", MediaType: "text/plain", Data: []byte(body)}}}
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "share", Share: &share}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{"copy": settle, "open": settle, "read": settle, "share": settle},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.app = app
	return f
}

func (f *Services) Root() string { return f.app.Root() }
func (f *Services) Stop() error  { return nil }

func (f *Services) Start(dir string) error {
	drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
	if err != nil {
		return err
	}
	f.runtime, err = nativeui.NewRuntime(f.app, nativeui.RuntimeOptions{Drafts: drafts})
	return err
}

func (f *Services) Command(payload string) (string, error) {
	return f.runtime.CommandJSON(context.Background(), payload)
}
