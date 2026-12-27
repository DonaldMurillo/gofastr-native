package notesapp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesterminal"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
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

func startNotes(t *testing.T, dir string) *mobilehost.Host {
	t.Helper()
	_, h, err := Build(dir, "")
	mustErrf(t, err, "Build")
	mustErrf(t, h.Start(), "Start")
	return h
}

func stopNotes(t *testing.T, h *mobilehost.Host) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mustErrf(t, h.Stop(ctx), "Stop")
}

func do(t *testing.T, h *mobilehost.Host, method, path, ctype, body string) *mobilehost.Response {
	t.Helper()
	hdr := http.Header{"Accept": {"text/html,application/json"}, "Sec-Fetch-Site": {"same-origin"}, "Origin": {mobilehost.DefaultOrigin}}
	if ctype != "" {
		hdr.Set("Content-Type", ctype)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := h.Do(ctx, &mobilehost.Request{Method: method, URL: mobilehost.DefaultOrigin + path, Header: hdr, Body: []byte(body)})
	mustErrf(t, err, "%s %s", method, path)
	return r
}

func TestNotesInProcess(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	dir := t.TempDir()
	h := startNotes(t, dir)
	page := do(t, h, "GET", "/", "", "")
	mustErrIf(t, page.Status != 200 || !strings.Contains(string(page.Body), "<html"), "GET / = %d, body starts %.200q", page.Status, page.Body)
	created := do(t, h, "POST", "/api/notes", "application/json", `{"title":"From the phone","body":"in-process"}`)
	mustErrIf(t, created.Status != 201 && created.Status != 200, "POST /api/notes = %d %s", created.Status, created.Body)
	var row map[string]any
	if err := json.Unmarshal(created.Body, &row); err != nil {
		t.Fatalf("decode create: %v (%s)", err, created.Body)
	}
	if d, ok := row["data"].(map[string]any); ok {
		row = d
	}
	firstOwner, _ := row["userId"].(string)
	mustErrIf(t, len(firstOwner) != 32, "created row owner = %q, want the 32-hex local identity; row %v", firstOwner, row)
	list := do(t, h, "GET", "/notes", "", "")
	mustErrIf(t, !strings.Contains(string(list.Body), "From the phone"), "list page does not show the new note")
	stopNotes(t, h)
	owner.SetExtractor(nil)
	h2 := startNotes(t, dir)
	defer stopNotes(t, h2)
	again := do(t, h2, "GET", "/api/notes", "", "")
	mustErrIf(t, !strings.Contains(string(again.Body), firstOwner) || !strings.Contains(string(again.Body), "From the phone"),
		"after relaunch the note (owner %s) is gone: %s", firstOwner, again.Body)
}

func TestRefusesForeignOrigin(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	h := startNotes(t, t.TempDir())
	defer stopNotes(t, h)
	_, err := h.Do(context.Background(), &mobilehost.Request{Method: "GET", URL: "https://example.com/"})
	mustErrIf(t, err == nil, "a foreign-origin request was served")
}

func TestLegacyBuildersKeepWebPresentationAndSharedService(t *testing.T) {
	builders := map[string]func(string, string) (*framework.App, *mobilehost.Host, error){
		"Build": Build,
		"BuildScreensWithPlatform": func(directory, origin string) (*framework.App, *mobilehost.Host, error) {
			return BuildScreensWithPlatform(directory, origin, mobileui.IOS)
		},
	}
	for name, build := range builders {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { owner.SetExtractor(nil) })
			directory := t.TempDir()
			app, host, err := build(directory, "")
			mustErr(t, err)
			t.Cleanup(func() { stopNotes(t, host) })
			mustErrIf(t, len(app.Mountables()) != 1, "legacy builder no longer mounts its web presentation")
			mustErr(t, host.Start())
			user, err := localapp.LoadOrMint(directory)
			mustErr(t, err)
			ctx := handler.SetUser(context.Background(), user)
			created, err := Service(app).Save(ctx, "", "Shared composition", "Legacy web callers still work.")
			mustErr(t, err)
			page := do(t, host, http.MethodGet, "/notes", "", "")
			mustErrIf(t, page.Status != http.StatusOK || !strings.Contains(string(page.Body), created.Title),
				"shared service missing from legacy presentation: %d %s", page.Status, page.Body)
			policy := "geolocation=(), microphone=(), camera=()"
			if name == "BuildScreensWithPlatform" {
				policy = "geolocation=(), microphone=(self), camera=()"
			}
			if page.Header.Get("Permissions-Policy") != policy || page.Header.Get("Content-Security-Policy") == "" {
				t.Fatalf("presentation permissions or security defaults changed: %v", page.Header)
			}
			if strings.Contains(page.Header.Get("Content-Security-Policy"), "media-src 'self' blob:") != (name == "BuildScreensWithPlatform") {
				t.Fatalf("private audio playback policy leaked across presentations: %v", page.Header)
			}
			bridge := do(t, host, http.MethodGet, "/__gofastr-mobile/bridge.js", "", "")
			mustErrIf(t, bridge.Status != http.StatusOK || len(bridge.Body) == 0, "legacy builder lost the WebView bridge")
			stopNotes(t, host)
			if err := app.DB.Ping(); err == nil {
				t.Fatal("legacy shutdown leaked installation data")
			}
		})
	}
}

func TestFailedPresentationConstructionClosesData(t *testing.T) {
	failure := errors.New("presentation construction failed")
	for _, origin := range []string{"", "not-an-origin"} {
		t.Run("origin="+origin, func(t *testing.T) {
			var database *sql.DB
			_, _, err := buildWithPresentation(t.TempDir(), origin, mobileui.IOS, func(app *framework.App, _ *notes.Service) error {
				database = app.DB
				if origin == "" {
					return failure
				}
				return nil
			})
			mustErrIf(t, err == nil, "invalid presentation or host configuration was accepted")
			mustErrIf(t, origin == "" && !errors.Is(err, failure), "lost construction failure: %v", err)
			mustErrIf(t, database == nil, "test did not reach shared composition")
			if err := database.Ping(); err == nil {
				t.Fatal("failed construction leaked the shared database")
			}
		})
	}
}

func TestTerminalAndWebSharePersistedNotes(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	dir := t.TempDir()
	app, host, err := BuildWithPlatform(dir, "", mobileui.Android)
	mustErr(t, err)
	mustErr(t, host.Start())
	defer stopNotes(t, host)
	user, err := localapp.LoadOrMint(dir)
	mustErr(t, err)
	ctx := handler.SetUser(context.Background(), user)
	service := Service(app)
	var terminal bytes.Buffer
	mustErr(t, notesterminal.Run(ctx, service, strings.NewReader("new\nA terminal thought\nWritten without a DOM.\n.\nlist\nquit\n"), &terminal))
	if !strings.Contains(terminal.String(), "Saved on this device:") || !strings.Contains(terminal.String(), "A terminal thought") {
		t.Fatalf("terminal workflow: %s", terminal.String())
	}
	page := do(t, host, http.MethodGet, "/notes", "", "")
	mustErrIf(t, page.Status != http.StatusOK || !strings.Contains(string(page.Body), "Written without a DOM.") || !strings.Contains(string(page.Body), `data-gfm-platform="android"`),
		"terminal note missing from web: %d %s", page.Status, page.Body)
	items, err := service.List(ctx, "terminal")
	mustErrIf(t, err != nil || len(items) != 1, "typed search = %+v, %v", items, err)
	mustErrLogIf(t, items[0].UpdatedAt.IsZero(), "the compatibility adapter lost the updated timestamp")
	id := items[0].ID
	form := url.Values{"id": {id}, "title": {"Edited from the web"}, "body": {"Same note, different presentation."}}
	response := do(t, host, http.MethodPost, "/notes/save", "application/x-www-form-urlencoded", form.Encode())
	mustErrIf(t, response.Status != http.StatusOK, "web edit: %d %s", response.Status, response.Body)
	terminal.Reset()
	mustErr(t, notesterminal.Run(ctx, service, strings.NewReader("open "+id+"\nquit\n"), &terminal))
	if !strings.Contains(terminal.String(), "Same note, different presentation.") {
		t.Fatalf("web edit missing from terminal: %s", terminal.String())
	}
	other := handler.SetUser(context.Background(), localapp.ForID(strings.Repeat("f", 32)))
	if _, err := service.Get(other, id); err == nil {
		t.Fatal("terminal service bypassed owner-scoped reads")
	}
	if _, err := service.Get(ctx, "missing-note"); !errors.Is(err, notes.ErrNotFound) {
		t.Fatalf("repository not-found classification = %v", err)
	}
	missing := do(t, host, http.MethodGet, "/notes/missing-note", "", "")
	mustErrLogIf(t, missing.Status != http.StatusNotFound, "unavailable note status = %d", missing.Status)
	if _, err := service.Save(other, id, "Not mine", "Not mine"); err == nil {
		t.Fatal("terminal service bypassed owner-scoped updates")
	}
	if _, err := service.List(context.Background(), ""); err == nil {
		t.Fatal("a renderer can access owner-scoped data without identity")
	}
	var validation *notes.ValidationError
	if _, err := service.Save(ctx, id, "  ", "Keep me"); !errors.As(err, &validation) {
		t.Fatalf("terminal validation = %v", err)
	}
	badForm := url.Values{"id": {id}, "title": {"  "}, "body": {"Keep me"}}
	badResponse := do(t, host, http.MethodPost, "/notes/save", "application/x-www-form-urlencoded", badForm.Encode())
	var payload map[string]string
	mustErr(t, json.Unmarshal(badResponse.Body, &payload))
	mustErrIf(t, badResponse.Status != http.StatusUnprocessableEntity || payload["error"] != validation.Message,
		"presentations disagree on validation: %d %s", badResponse.Status, badResponse.Body)
	current, err := service.Get(ctx, id)
	mustErrIf(t, err != nil || current.Title != "Edited from the web", "failed save changed persisted data: %+v %v", current, err)
	t.Log(terminal.String())
}

func TestPresentationCoreDoesNotImportWeb(t *testing.T) {
	output, err := exec.Command("go", "list", "-deps", "github.com/DonaldMurillo/gofastr-native/examples/notes/notes",
		"github.com/DonaldMurillo/gofastr-native/examples/notes/notesterminal").CombinedOutput()
	mustErrIf(t, err != nil, "dependency boundary: %v\n%s", err, output)
	mustErrIf(t, strings.Contains(string(output), "github.com/DonaldMurillo/gofastr/") || strings.Contains(string(output), "gofastr-native/render/webview/mobileui"),
		"shared behavior or terminal presentation imports the web stack:\n%s", output)
}
