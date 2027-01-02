package webview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/middleware"
	"github.com/DonaldMurillo/gofastr/core/router"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/DonaldMurillo/gofastr/framework/owner"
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

func TestWebViewComposerBrowserInlineSubmit(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	var mu sync.Mutex
	messages := []string{"Welcome"}
	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			body := strings.Join(messages, "\n")
			count := len(messages)
			mu.Unlock()
			return nativeui.Screen{
				Title:    "Launch",
				Text:     body,
				Composer: &nativeui.Composer{Action: "send", Placeholder: "Message #launch", AutoScroll: true, MaxLength: 100 + count},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				text := strings.TrimSpace(req.Values["body"])
				if text == "reject" {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Rejected message."}
				}
				mu.Lock()
				messages = append(messages, text)
				mu.Unlock()
				return nativeui.Result{Announcement: "Message sent"}, nil
			},
		},
	})
	mustErr(t, err)
	renderer, err := New(app, mobileui.IOS)
	mustErr(t, err)
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	mustErr(t, session.Navigate("/chat"))
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	err = chromedp.Do(session.Context(), poll(`document.querySelector('[data-gfw-instance]') && document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput = document.querySelector('[data-gfw-composer-input]');
			window.composerInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			window.composerInput.value = 'Hello browser composer';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		poll(`document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('Hello browser composer') &&
			window.composerInput === document.querySelector('[data-gfw-composer-input]') &&
			window.composerInput.value === '' &&
			window.composerInstance === document.querySelector('[data-gfw-instance]').dataset.gfwInstance &&
			document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInitialMaxLength = window.composerInput.maxLength;
			window.composerInput.value = '<b>bold</b><img src=x onerror="window.composerXSS=1">';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('<b>bold</b>') &&
			window.composerInput.value === '' &&
			document.querySelector('[data-gfw-text] b, [data-gfw-text] img') === null &&
			window.composerXSS === undefined &&
			window.composerInput.maxLength === 103`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true, data: '' }));
			window.composerInput.value = 'mid composition';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		poll(`document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		chromedp.Sleep(400*time.Millisecond),
		poll(`window.composerInput.value === 'mid composition' &&
			!document.querySelector('[data-gfw-text]')?.textContent.includes('mid composition')`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true, data: 'mid composition' }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('mid composition') &&
			window.composerInput.value === ''`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.value = 'reject';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-status]')?.textContent.includes('Rejected message.') &&
			window.composerInput.value === 'reject' &&
			document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
	)
	if err != nil {
		t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
	}
	if len(session.Errors()) != 0 {
		t.Fatalf("unexpected browser errors: %v", session.Errors())
	}
}

func TestWebViewComposerBrowserEdit(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	var mu sync.Mutex
	message, editing := "[spec.pdf](/files/9) today", ""
	set := func(id string) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			mu.Lock()
			defer mu.Unlock()
			editing = id
			return nativeui.Result{}, nil
		}
	}
	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			defer mu.Unlock()
			header := nativeui.HStack(8, nativeui.ButtonNode("Edit", "edit", nil), nativeui.ButtonNode("Cancel", "cancel", nil),
				nativeui.ButtonNode("Edit another", "edit-another", nil), nativeui.ButtonNode("Refresh", "refresh", nil))
			composer := &nativeui.Composer{Action: "send", Multiline: true, Header: &header}
			switch editing {
			case "m4":
				composer.Edit = &nativeui.ComposerEdit{ID: "m4", Content: []nativeui.ComposerInsert{{Text: "[spec.pdf](/files/9)", TokenLabel: "spec.pdf"}, {Text: " today"}}}
			case "m5":
				composer.Edit = &nativeui.ComposerEdit{ID: "m5", Content: []nativeui.ComposerInsert{{Text: "another message"}}}
			}
			return nativeui.Screen{Title: "Launch", Text: message, Composer: composer}, nil
		},
		Actions: map[string]nativeui.Handle{
			"edit": set("m4"), "cancel": set(""), "edit-another": set("m5"),
			"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				defer mu.Unlock()
				message += " (refreshed)"
				return nativeui.Result{}, nil
			},
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				defer mu.Unlock()
				if req.Values[nativeui.ComposerEditValueKey] == "m4" {
					message = req.Values["body"]
				} else {
					message += " | New: " + req.Values["body"]
				}
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	renderer, err := New(app, mobileui.IOS)
	mustErr(t, err)
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	mustErr(t, session.Navigate("/chat"))
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	const input = `document.querySelector('[data-gfw-composer-input]')`
	const displayedText = `document.querySelector('[data-gfw-text]')?.textContent`
	typed := func(text string) chromedp.Action[chromedp.Void] {
		return chromedp.Evaluate[chromedp.Void](`(() => { const i = ` + input + `; i.value = ` + strconv.Quote(text) + `; i.dispatchEvent(new Event('input', { bubbles: true })); })()`)
	}
	press := func(action string) chromedp.Action[chromedp.Void] {
		return chromedp.Click(chromedp.CSS(`[data-gfw-view-action="` + action + `"]`))
	}
	err = chromedp.Do(session.Context(), poll(`document.querySelector('[data-gfw-instance]') && document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		typed("my draft"),
		press("edit"),
		poll(input+`.value === 'spec.pdf today' && document.querySelectorAll('[data-gfw-composer-token]').length === 1 && document.activeElement === `+input),
		typed("work in progress"),
		press("refresh"),
		poll(displayedText+` === '[spec.pdf](/files/9) today (refreshed)' && `+input+`.value === 'work in progress'`),
		press("edit-another"),
		poll(input+`.value === 'another message'`),
		press("cancel"),
		poll(input+`.value === 'my draft' && document.querySelectorAll('[data-gfw-composer-token]').length === 0`),
		press("edit"),
		poll(input+`.value === 'spec.pdf today' && document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		typed("spec.pdf tomorrow"),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow' && `+input+`.value === 'my draft'`),
		press("refresh"),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow (refreshed)' && `+input+`.value === 'my draft'`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow (refreshed) | New: my draft' && `+input+`.value === ''`),
	)
	if err != nil {
		t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
	}
	if len(session.Errors()) != 0 {
		t.Fatalf("unexpected browser errors: %v", session.Errors())
	}
}

func TestWebViewReloadAsksForUnsavedFields(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	const asks = `!window.dispatchEvent(new Event('beforeunload', { cancelable: true }))`
	field := func(key string) string { return `document.querySelector('[data-gfw-field="` + key + `"]')` }
	typed := func(key, text string) string {
		return `(() => { const f = ` + field(key) + `; f.focus(); f.value = ` + strconv.Quote(text) + `; for (const type of ['input', 'change']) f.dispatchEvent(new Event(type, { bubbles: true })); })()`
	}
	unsaved := asks + ` && document.querySelector('[data-gfw-status]').textContent.startsWith('Unsaved changes')`
	const clean = `!document.querySelector('[data-gfw-status]').textContent.startsWith('Unsaved changes')`
	tap := field("alerts") + `.click()`
	save := `document.querySelector('button[form="gfw-form"][value="save"]').click()`
	option := func(label string) string {
		return `Array.from(document.querySelectorAll('[data-gfw-combobox-option]')).find(option => option.textContent.trim() === '` + label + `')`
	}
	const stored = `document.body.innerText.includes('Stored B')`
	saved := `!(` + asks + `) && ` + stored
	const unknown = asks + ` && document.querySelector('[data-gfw-status]').textContent.includes('outcome is unknown')`
	combobox := `document.querySelector('[data-gfw-combobox-input]').click()`
	composing := `(() => { document.querySelector('button[form="gfw-form"][value="save"]').click(); const f = ` + field("title") + `;
		f.focus(); f.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true })); })()`
	during := func(edit string) string {
		return `(() => { const port = window.__simPort, receive = port.onmessage; port.onmessage = event => { const msg = JSON.parse(event.data); const raw = typeof msg.textBody === 'string' ? msg.textBody : (msg.body ? atob(msg.body) : '');
			if (raw && JSON.parse(raw).kind === 'action') ` + edit + `; receive.call(port, event); }; ` + save + ` })()`
	}
	const loseReply = `(() => { const port = window.__simPort, receive = port.onmessage, post = port.postMessage, lost = new Set(); window.confirm = () => true;
		port.onmessage = event => { const message = JSON.parse(event.data); const raw = typeof message.textBody === 'string' ? message.textBody : (message.body ? atob(message.body) : '');
			if (raw && JSON.parse(raw).kind === 'complete') lost.add(message.id); receive.call(port, event); };
		port.postMessage = raw => { const id = JSON.parse(raw).id; post.call(port, lost.has(id) ? JSON.stringify({ id, error: 'lost' }) : raw); }; })()`
	for _, draft := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			steps [][2]string
			draft bool // needs a draft, for its Discard button
		}{
			{name: "rendered value after a save", steps: [][2]string{{typed("title", "B"), unsaved}, {save, stored}, {typed("title", "A"), unsaved}}},
			{name: "unset toggle tapped twice", steps: [][2]string{{tap, unsaved}, {tap, `!` + field("alerts") + `.checked && ` + unsaved}}},
			{name: "cleared secure field", steps: [][2]string{{typed("pin", "1"), asks}, {tap, unsaved}, {tap, unsaved}, {typed("pin", ""), unsaved}}},
			{name: "picked combobox option", steps: [][2]string{{combobox, option("UTC")}, {option("UTC") + `.click()`, unsaved},
				{combobox, option("None")}, {option("None") + `.click()`, `!(` + asks + `)`}}},
			{name: "undone edit beside a secure field", steps: [][2]string{{typed("pin", "1"), asks}, {typed("title", "B"), unsaved}, {typed("title", "A"), clean + ` && ` + asks}}},
			{name: "unknown save outcome", steps: [][2]string{{typed("title", "lost"), unsaved}, {save, unknown}, {typed("title", "A"), clean + ` && ` + asks},
				{combobox, option("UTC")}, {option("UTC") + `.click()`, unsaved}, {combobox, option("None")}, {option("None") + `.click()`, clean + ` && ` + asks}}},
			{name: "edit during a save", steps: [][2]string{{typed("title", "B"), unsaved}, {during(typed("title", "A")), stored + ` && ` + asks}, {typed("title", "B"), clean + ` && !(` + asks + `)`}}},
			{name: "secure field cleared last", steps: [][2]string{{typed("pin", "1"), asks}, {combobox, option("UTC")}, {option("UTC") + `.click()`, unsaved}, {typed("pin", ""), unsaved},
				{typed("pin", "2"), unsaved}, {combobox, option("None")}, {option("None") + `.click()`, clean + ` && ` + asks}, {typed("pin", ""), `!(` + asks + `)`}}},
			{name: "refused discard", draft: true, steps: [][2]string{{typed("title", "lost"), unsaved}, {save, unknown},
				{`window.confirm = () => true; document.querySelector('[data-gfw-discard]').click()`,
					`document.querySelector('[data-gfw-status]').textContent.includes('has a pending save') && ` + field("title") + `.value === 'lost' && ` + asks},
				{typed("title", "A"), clean + ` && ` + asks}}},
			{name: "discarded after a lost reply", draft: true, steps: [][2]string{{typed("title", "B"), unsaved}, {loseReply, `true`},
				{save, asks + ` && document.querySelector('[data-gfw-status]').textContent.includes('lost')`}, {typed("title", "A"), clean + ` && ` + asks},
				{`document.querySelector('[data-gfw-discard]').click()`, field("title") + `.value === 'B' && !(` + asks + `)`},
				{typed("title", "A"), unsaved}, {typed("title", "B"), `!(` + asks + `)`}}},
			{name: "text composed during a save", steps: [][2]string{{typed("title", " B"), unsaved}, {composing, stored + ` && ` + asks}}},
			{name: "component edit", steps: [][2]string{{`(() => { const c = document.createElement('div'); c.dataset.gfwComponent = 'note'; c.contentEditable = 'true';
				document.querySelector('[data-gfw-form]').append(c); c.dispatchEvent(new Event('input', { bubbles: true })); })()`, asks},
				{typed("title", "B"), unsaved}, {typed("title", "A"), clean + ` && ` + asks}, {typed("title", "B"), unsaved}, {save, stored + ` && ` + asks}}},
			{name: "undone edit", steps: [][2]string{{typed("title", "B"), unsaved}, {typed("title", "A"), `!(` + asks + `)`}}},
			{name: "undone edit after a save", steps: [][2]string{{typed("title", "B"), unsaved}, {save, saved}, {typed("title", "C"), unsaved}, {typed("title", "B"), `!(` + asks + `)`}}},
		} {
			if tc.draft && !draft {
				continue
			}
			t.Run(tc.name+"/draft="+strconv.FormatBool(draft), func(t *testing.T) {
				screen := func(context.Context, nativeui.Request) (nativeui.Screen, error) {
					form := &nativeui.Form{Fields: []nativeui.Field{{Key: "title", Label: "Title", Kind: "text", Value: "A"},
						{Key: "alerts", Label: "Alerts", Kind: "toggle"}, {Key: "pin", Label: "PIN", Kind: nativeui.FieldSecureText},
						{Key: "zone", Label: "Zone", Kind: nativeui.FieldCombobox, Options: []nativeui.Option{{Value: "", Label: "None"}, {Value: "utc", Label: "UTC"}}}}}
					if draft {
						form.Draft = &nativeui.Draft{Key: "settings", Message: "Keep the draft?", Discard: "Discard", Changed: "Unsaved changes"}
					}
					return nativeui.Screen{Title: "Settings", Form: form, Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}}}, nil
				}
				app, err := nativeui.New("/settings", nativeui.Route{Path: "/settings", Screen: screen, Actions: map[string]nativeui.Handle{
					"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
						if request.Values["title"] == "lost" {
							return nativeui.Result{}, errors.New("connection lost")
						}
						return nativeui.Result{Saved: &nativeui.SavedState{Route: "/settings", Values: map[string]string{
							"title": strings.TrimSpace(request.Values["title"]), "alerts": request.Values["alerts"]}}, Announcement: "Stored " + strings.TrimSpace(request.Values["title"])}, nil
					},
				}})
				mustErr(t, err)
				renderer, err := New(app, mobileui.IOS)
				mustErr(t, err)
				session := openWebViewBrowser(t, renderer, mobileui.IOS)
				mustErr(t, session.Navigate("/settings"))
				steps := append([][2]string{{`0`, `document.querySelector('[data-gfw-instance]') && !!window.__gofastr._leaveGuard && !(` + asks + `)`}}, tc.steps...)
				for index, step := range steps {
					if err := chromedp.Do(session.Context(), chromedp.Evaluate[chromedp.Void](step[0]),
						chromedp.Poll[chromedp.Void](step[1], chromedp.WithPollingTimeout(5*time.Second))); err != nil {
						t.Fatalf("step %d: %v, browser errors %v, requests %v", index, err, session.Errors(), session.Requests())
					}
				}
			})
		}
	}
}

func TestGalleryWebViewMapHeadless(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	tile := tilePNG(t, 256)
	var unavailable atomic.Bool
	var requests atomic.Int32
	provider := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(tile)
	}))
	for _, test := range []struct {
		name       string
		configured bool
	}{
		{"default", false},
		{"configured", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
				t.Run(string(platform), func(t *testing.T) {
					unavailable.Store(false)
					app, err := gallery.New()
					mustErr(t, err)
					var renderer *Renderer
					if test.configured {
						renderer, err = NewWithMapTiles(app, platform, fixtureTiles)
					} else {
						renderer, err = New(app, platform)
					}
					mustErr(t, err)
					if test.configured {
						renderer.mapTiles.client.Transport = provider.Client().Transport
					}
					session := openWebViewBrowser(t, renderer, platform)
					check := func(actions ...chromedp.Action[chromedp.Void]) {
						t.Helper()
						if err := chromedp.Do(session.Context(), actions...); err != nil {
							t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
						}
					}
					navigate := func(path string) {
						t.Helper()
						mustErr(t, session.Navigate(path))
					}
					poll := func(expression string) chromedp.Action[chromedp.Void] {
						return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(10*time.Second))
					}
					before := requests.Load()
					navigate("/")
					check(poll("document.querySelector('[data-gfw-instance]')"))
					mustErrIf(t, requests.Load() != before, "a screen without a map requested tiles")
					navigate("/gallery/map")
					if !test.configured {
						check(poll("document.querySelector('[data-gfw-status]').textContent.includes('gofastr.maps/v1')"))
						mustErrIf(t, requests.Load() != before, "the default map screen requested tiles")
						for _, request := range session.Requests() {
							mustErrIf(t, strings.Contains(request, mapTilePrefix), "the default screen requested %s", request)
						}
						return
					}
					check(
						poll(`document.querySelectorAll('[data-gfw-map-pin]').length === 3 &&
							[...document.querySelectorAll('[data-gfw-map] img')].some(img => !img.hidden && img.naturalWidth === 256)`),
						poll(`document.querySelector('[data-gfw-map-attribution]').textContent.includes('Fixture tile authors')`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-pin="hall"]`)),
						poll(`document.querySelector('[data-gfw-map-callout] strong').textContent === 'City Hall'`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-open]`)),
						poll(`location.pathname === '/gallery/places/hall' && document.body.innerText.includes('Selected place: hall')`),
						poll(`!document.querySelector('[data-gfw-map]')`),
					)
					unavailable.Store(true)
					navigate("/gallery/map")
					check(
						poll(`document.querySelector('[data-gfw-map-status]')?.textContent === 'Map tiles could not load.'`),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-pin="hall"]`)),
						chromedp.Click(chromedp.CSS(`[data-gfw-map-open]`)),
						poll(`location.pathname === '/gallery/places/hall'`),
					)
				})
			}
		})
	}
}

func openWebViewBrowser(t *testing.T, renderer *Renderer, platform mobileui.Platform) *browsersim.Session {
	t.Helper()
	t.Cleanup(func() { owner.SetExtractor(nil) })
	data, err := localapp.Open(t.TempDir())
	mustErr(t, err)
	t.Cleanup(func() { _ = data.Close() })
	web := framework.NewApp(framework.WithDB(data.DB), framework.WithSecret(data.Secret),
		framework.WithSecurityHeaders(middleware.SecurityHeadersConfig{ContentSecurityPolicy: "default-src 'self'; img-src 'self' data:"}))
	web.Router().Post(ActionPath, renderer.Actions())
	web.Router().Post(blockeditor.WebViewPath, blockeditor.WebViewHandler())
	web.Router().Post(rtc.WebViewPath, rtc.WebViewHandler())
	renderer.MountMapTiles(web.Router())
	web.Mount(renderer.UIHost())
	host, err := mobilehost.New(web, mobilehost.Config{Data: data})
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	session, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Timeout: time.Minute})
	mustErr(t, err)
	t.Cleanup(func() { session.Close() })
	return session
}

func TestMapTileConfiguration(t *testing.T) {
	valid := MapTiles{Tiles: "https://tiles.example/terrain/{z}/{x}/{y}.png", MaxZoom: 22, Attribution: "© Tile authors"}
	if _, err := newMapTileSource(valid); err != nil {
		t.Fatal(err)
	}
	for _, template := range []string{
		"http://tiles.example/{z}/{x}/{y}.png", "//tiles.example/{z}/{x}/{y}",
		"https://user@tiles.example/{z}/{x}/{y}", "https://tiles.example/{z}/{x}/{y}?token=value",
		"https://tiles.example/{z}/{x}/{y}#fragment", "https://tiles.example/{z}/{x}/{y}?",
		"https://{z}.tiles.example/{x}/{y}", "https://tiles.example/{z}/{x}{y}", "https://tiles.example/{z}/{x}/{y}/{x}",
		"https://tiles.example/{z}/{x}/{y}/{other}", "https://tiles.example/{z}/{x}/{y}\\test",
	} {
		invalid := valid
		invalid.Tiles = template
		if _, err := newMapTileSource(invalid); err == nil {
			t.Errorf("accepted tile template %s", template)
		}
	}
	for _, invalid := range []MapTiles{
		{Tiles: valid.Tiles, MaxZoom: 23, Attribution: valid.Attribution},
		{Tiles: valid.Tiles, MaxZoom: 0, Attribution: valid.Attribution},
		{Tiles: valid.Tiles, MaxZoom: 18, Attribution: "  "},
		{Tiles: valid.Tiles, MaxZoom: 18, Attribution: "Tile authors\nMore text"},
	} {
		if _, err := newMapTileSource(invalid); err == nil {
			t.Errorf("accepted tile config %+v", invalid)
		}
	}
}

func tilePNG(t *testing.T, size int) []byte {
	t.Helper()
	var data bytes.Buffer
	mustErr(t, png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, size, size))))
	return data.Bytes()
}

var fixtureTiles = MapTiles{Tiles: "https://tiles.example/tiles/{z}/{x}/{y}.png", MaxZoom: 3, Attribution: "© Fixture tile authors"}

func TestMapTileEndpointChecksCoordinatesAndBoundsProviderResponses(t *testing.T) {
	tile, wrongSize := tilePNG(t, 256), tilePNG(t, 512)
	padded := append(append([]byte{}, tile...), make([]byte, maxTileBytes)...)
	var requests atomic.Int32
	provider := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		mustErrLogIf(t, r.Header.Get("Accept") != "image/png" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.URL.RawQuery != "" || r.TLS == nil,
			"unexpected upstream request headers or query")
		switch r.URL.Path {
		case "/tiles/3/1/0.png":
			_, _ = w.Write(wrongSize)
		case "/tiles/3/2/0.png":
			http.Redirect(w, r, "/tiles/3/0/0.png", http.StatusFound)
		case "/tiles/3/3/0.png":
			w.(http.Flusher).Flush()
			_, _ = io.Copy(w, strings.NewReader(strings.Repeat("a", maxTileBytes+1)))
		case "/tiles/3/4/0.png":
			_, _ = w.Write([]byte("broken PNG"))
		case "/tiles/3/5/0.png":
			<-r.Context().Done()
		case "/tiles/3/6/0.png":
			w.(http.Flusher).Flush()
			_, _ = w.Write(padded)
		case "/tiles/3/7/0.png":
			w.Header().Set("Content-Length", strconv.Itoa(len(padded)))
			_, _ = w.Write(tile)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			_, _ = w.Write(tile)
		}
	}))
	source, err := newMapTileSource(fixtureTiles)
	mustErr(t, err)
	source.client.Transport = provider.Client().Transport
	routes := router.New()
	(&Renderer{mapTiles: source}).MountMapTiles(routes)
	request := func(method, suffix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, mapTilePrefix+suffix, nil)
		r.Header.Set("Cookie", "app=private")
		r.Header.Set("Authorization", "Bearer private")
		r.Header.Set("Referer", "https://app.example/private")
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"4/0/0", "3/8/0", "3/0/8", "0/1/0", "3/00/0", "3/-1/0", "3/%30/0", "3/0/0?source=other"} {
		if got := request(http.MethodGet, path).Code; got != http.StatusNotFound {
			t.Errorf("%s returned %d", path, got)
		}
	}
	if w := request(http.MethodHead, "3/0/0"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("HEAD returned %d", w.Code)
	}
	for range cap(source.active) {
		source.active <- struct{}{}
	}
	if w := request(http.MethodGet, "3/0/0"); w.Code != http.StatusServiceUnavailable {
		t.Errorf("saturated source returned %d", w.Code)
	}
	for range cap(source.active) {
		<-source.active
	}
	mustErrIf(t, requests.Load() != 0, "an invalid or saturated request reached the provider")
	w := request(http.MethodGet, "3/0/0")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("tile status %d, headers %v", w.Code, w.Header())
	}
	if _, err := png.Decode(w.Body); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"3/1/0", "3/2/0", "3/3/0", "3/4/0", "3/6/0"} {
		if got := request(http.MethodGet, path).Code; got != http.StatusBadGateway {
			t.Errorf("%s returned %d", path, got)
		}
	}
	if got := requests.Load(); got != 6 {
		t.Fatalf("provider received %d requests, want 6 including the unfollowed redirect", got)
	}
	started := time.Now()
	if w := request(http.MethodGet, "3/7/0"); w.Code != http.StatusBadGateway {
		t.Errorf("oversized Content-Length returned %d", w.Code)
	}
	if elapsed := time.Since(started); elapsed >= source.client.Timeout/2 {
		t.Errorf("oversized Content-Length took %v; the body was read instead of refused", elapsed)
	}
	source.client.Timeout = 100 * time.Millisecond
	if w := request(http.MethodGet, "3/5/0"); w.Code != http.StatusBadGateway {
		t.Errorf("timed-out source returned %d", w.Code)
	}
	mustErrIf(t, len(source.active) != 0, "timed-out request retained its slot")
}

func TestMapTileTemplateStaysOutOfThePage(t *testing.T) {
	app, err := gallery.New()
	mustErr(t, err)
	renderer, err := NewWithMapTiles(app, mobileui.IOS, fixtureTiles)
	mustErr(t, err)
	routes := router.New()
	renderer.MountMapTiles(routes)
	renderer.UIHost().Mount(routes)
	for _, partial := range []bool{false, true} {
		r := httptest.NewRequest(http.MethodGet, "http://localhost/gallery/map", nil)
		r.Header.Set("Accept", "text/html")
		if partial {
			r.Header.Set("Accept", "partial")
			r.Header.Set("X-Gofastr-Navigate", "1")
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		page := html.UnescapeString(w.Body.String())
		match := regexp.MustCompile(`data-gfw-config="([^"]+)"`).FindStringSubmatch(w.Body.String())
		mustErrIf(t, w.Code != http.StatusOK || len(match) != 2,
			"partial=%v: status %d, no client config", partial, w.Code)

		var config struct {
			ComponentOptions map[string]map[string]any `json:"componentOptions"`
		}
		mustErr(t, json.Unmarshal([]byte(html.UnescapeString(match[1])), &config))

		options := config.ComponentOptions[mapsComponent]
		mustErrIf(t, options["maxZoom"] != float64(fixtureTiles.MaxZoom) || options["attribution"] != fixtureTiles.Attribution,
			"partial=%v: map options %v", partial, options)

		for _, private := range []string{fixtureTiles.Tiles, "tiles.example", "/tiles/{z}", "/tiles/"} {
			mustErrLogIf(t, strings.Contains(page, private),
				"partial=%v: the page contains the provider template part %q", partial, private)

		}
	}
}

func TestWebViewRefreshFromGoScreenSnapshots(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	progress := nativeui.Progress{Label: "Copying", Value: 1, Max: 2}
	var noticeStep, editorStep, listStep, tableStep atomic.Int32
	advance := func(step *atomic.Int32) map[string]nativeui.Handle {
		return map[string]nativeui.Handle{"advance": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			step.Add(1)
			return nativeui.Result{}, nil
		}}
	}
	actions := []nativeui.Action{{ID: "advance", Label: "Advance", Primary: true}}
	app, err := nativeui.New("/notice",
		nativeui.Route{Path: "/notice", Actions: advance(&noticeStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Copy files", Actions: actions}
			switch step := noticeStep.Load(); step {
			case 0:
				screen.Progress = &progress
				screen.RichText = nativeui.RichText{{Text: "Preparing files."}}
			case 1:
				screen.RichText = nativeui.RichText{{Text: "Waiting for files."}}
			case 2:
				screen.Progress = &progress
			default:
				screen.Text = "Copy complete."
				if step >= 4 {
					screen.Progress = &progress
				}
				if step >= 5 {
					screen.Text = "Files ready."
					screen.Actions = nil
				}
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/edit", Actions: advance(&editorStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Edit note", Actions: actions, Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "note", Kind: "text", Label: "Note", Value: "Saved note"},
			}}}
			if editorStep.Load() == 1 {
				screen.Progress = &progress
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/items", Actions: advance(&listStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Items", LargeTitle: true, List: &nativeui.List{}}
			if listStep.Load() == 0 {
				screen.List.Rows = []nativeui.Row{{ID: "item", Title: "Before", Destination: "/edit"}}
				screen.Actions = actions
			} else {
				screen.List.Rows = []nativeui.Row{{ID: "item", Title: "After", Destination: "/edit"}}
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/stock", Actions: advance(&tableStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Stock", LargeTitle: true, Actions: actions, Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}},
				Rows:    []nativeui.TableRow{{ID: "box", Cells: []string{"Box"}}},
			}}
			switch tableStep.Load() {
			case 1:
				screen.Table.Rows[0].Cells[0] = "Updated box"
			case 2:
				screen.Title = "Stock ready"
				screen.Actions = []nativeui.Action{{ID: "advance", Label: "Finish", Primary: true}}
			case 3:
				screen.Table, screen.Actions, screen.Text = nil, nil, "Stock complete."
			}
			return screen, nil
		}},
	)
	mustErr(t, err)
	renderer, err := New(app, mobileui.IOS)
	mustErr(t, err)
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	check := func(t *testing.T, path string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		mustErr(t, session.Navigate(path))
		if err := chromedp.Do(session.Context(), append([]chromedp.Action[chromedp.Void]{poll("document.querySelector('[data-gfw-instance]')")}, actions...)...); err != nil {
			t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
		}
	}
	click := func() chromedp.Action[chromedp.Void] {
		return chromedp.Click(chromedp.CSS(`button[form="gfw-form"][value="advance"]`))
	}
	const progressVisible = `document.querySelector('[data-gfw-progress]:not([hidden]) progress')?.value === 1`
	const progressHidden = `!document.querySelector('[data-gfw-progress]:not([hidden])')`
	t.Run("read-only", func(t *testing.T) {
		check(t, "/notice", poll(progressVisible), click(), poll(progressHidden+` && document.querySelector('[data-gfw-rich-text]')?.textContent === 'Waiting for files.'`),
			click(), poll(progressVisible+` && !document.querySelector('[data-gfw-rich-text]') &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(progressHidden+` && document.querySelector('.gfw-text')?.textContent === 'Copy complete.' &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(progressVisible),
			click(), poll(`document.querySelector('.gfw-text')?.textContent === 'Files ready.' &&
				!document.querySelector('button[form="gfw-form"][value="advance"]') &&
				document.querySelector('[data-gfw-instance]')`),
		)
	})
	t.Run("editor", func(t *testing.T) {
		const sameEditor = ` && window.noteField === document.querySelector('[data-gfw-field="note"]') &&
			window.noteField.value === 'Unsaved note' &&
			window.noteInstance === document.querySelector('[data-gfw-instance]').dataset.gfwInstance`
		check(t, "/edit", poll(progressHidden),
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.noteField = document.querySelector('[data-gfw-field="note"]');
				window.noteInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
				window.noteField.value = 'Unsaved note';
				window.noteField.dispatchEvent(new Event('input', { bubbles: true }));
			})()`),
			click(), poll(progressVisible+sameEditor),
			click(), poll(progressHidden+sameEditor),
		)
	})
	t.Run("collection", func(t *testing.T) {
		check(t, "/items",
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.listForm = document.querySelector('[data-gfw-form]');
				window.listInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			})()`),
			click(), poll(`document.querySelector('[data-gfw-row="item"] h2')?.textContent === 'After' &&
				document.querySelector('[data-gfw-instance]').dataset.gfwInstance !== window.listInstance`),
			chromedp.Evaluate[chromedp.Void](`(() => {
				if (document.querySelector('button[form="gfw-form"][value="advance"]')) throw new Error('Advance is still visible');
				if (window.listForm !== document.querySelector('[data-gfw-form]')) throw new Error('Collection form was replaced');
				if (JSON.parse(document.querySelector('[data-gfw-config]').dataset.gfwConfig).defaultAction) throw new Error('Advance remains the default action');
			})()`),
		)
	})
	t.Run("table", func(t *testing.T) {
		check(t, "/stock", chromedp.Click(chromedp.CSS(`[data-gfw-table-sort="item"]`)),
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.stockForm = document.querySelector('[data-gfw-form]');
				window.stockInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			})()`),
			click(), poll(`document.querySelector('[data-gfw-table-row="box"]')?.textContent.includes('Updated box') &&
				document.querySelector('[data-gfw-instance]').dataset.gfwInstance !== window.stockInstance &&
				window.stockForm === document.querySelector('[data-gfw-form]') &&
				document.querySelector('[data-gfw-table-col="item"]').getAttribute('aria-sort') === 'ascending'`),
			click(), poll(`document.querySelector('h1')?.textContent.trim() === 'Stock ready' &&
				document.querySelector('button[form="gfw-form"][value="advance"]')?.textContent.trim() === 'Finish' &&
				window.stockForm !== document.querySelector('[data-gfw-form]') &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(`document.querySelector('.gfw-text')?.textContent === 'Stock complete.' &&
				!document.querySelector('[data-gfw-table-content]') &&
				!document.querySelector('button[form="gfw-form"][value="advance"]') &&
				document.querySelector('[data-gfw-instance]')`),
		)
	})
}

func TestApplyScreenThemeAttrsRejectsMalformedHex(t *testing.T) {
	attrs := map[string]string{}
	applyScreenThemeAttrs(&nativeui.ScreenTheme{
		Background: &nativeui.Fill{SolidHex: "#0b0e14zz"},
		AccentHex:  "#6366f1;color:red",
	}, attrs)
	if attrs["data-gfw-themed"] != "true" {
		t.Fatalf("data-gfw-themed = %q, want true", attrs["data-gfw-themed"])
	}
	if got := attrs["data-gfw-vstyle"]; strings.Contains(got, "--gfw-accent") || strings.Contains(got, "color:red") || strings.Contains(got, "--color-bg") {
		t.Fatalf("malformed hex leaked into data-gfw-vstyle: %q", got)
	}
}

var testViewSlotDef = extension.Definition{
	Manifest: extension.Manifest{
		Name:         "example.viewslot/v1",
		API:          extension.APIVersion,
		Kind:         extension.ComponentKind,
		Capabilities: []string{"example.viewslot/v1"},
		WebView:      extension.WebView{Script: "slot.js"},
	},
	Assets: fstest.MapFS{
		extension.ManifestName: {Data: []byte(`{"name":"example.viewslot/v1","api":2,"kind":"component","capabilities":["example.viewslot/v1"],"webview":{"script":"slot.js"}}`)},
		"slot.js":              {Data: []byte(`// fixture`)},
	},
	ValidateComponent: func(extension.Component) error { return nil },
}

func init() { webassets.Register(testViewSlotDef) }

func renderViewRoute(t *testing.T, path string, route nativeui.Route, exts ...extension.Definition) string {
	t.Helper()
	var (
		app *nativeui.App
		err error
	)
	if len(exts) > 0 {
		app, err = nativeui.NewWithExtensions(path, exts, route)
	} else {
		app, err = nativeui.New(path, route)
	}
	mustErr(t, err)
	renderer, err := New(app, mobileui.IOS)
	mustErr(t, err)
	rec := httptest.NewRecorder()
	renderer.UIHost().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func expectViewMarkup(t *testing.T, name, html string, want, not []string) {
	t.Helper()
	for _, w := range want {
		mustErrLogIf(t, !strings.Contains(html, w), "%s: missing %s in %s", name, w, html)
	}
	for _, n := range not {
		mustErrLogIf(t, strings.Contains(html, n), "%s: should not contain %s in %s", name, n, html)
	}
}

func noopViewAction(context.Context, nativeui.Request) (nativeui.Result, error) {
	return nativeui.Result{}, nil
}

func TestWebViewRendersComposableViewAndComponentSlot(t *testing.T) {
	body := renderViewRoute(t, "/v", nativeui.Route{
		Path: "/v",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			root := nativeui.ZStack(nativeui.VStack(10, nativeui.Box(nativeui.TextNode("42", &nativeui.TextStyle{Size: 48, Weight: "bold", ColorHex: "#F8FAFC", Tabular: true})).
				WithID("card").
				WithStyle(nativeui.ViewStyle{Background: nativeui.Solid("#0B0D14"), Border: &nativeui.BorderStyle{ColorHex: "#38BDF8", Width: 2, Radius: 16}, RotationDeg: 180}).
				WithGestures(nativeui.ViewGestures{OnTap: &nativeui.ViewAction{Action: "inc", Values: map[string]string{"delta": "1"}}}),
				nativeui.SlotNode("embedded"),
			)).WithID("root").WithStyle(nativeui.ViewStyle{SafeArea: true, Padding: nativeui.UniformPadding(8)}).WithAnimation(nativeui.ViewAnimation{Kind: "pulse"})
			header := nativeui.SlotNode("composer_slot")
			return nativeui.Screen{
				Title: "View Test", Composer: &nativeui.Composer{Action: "inc", Header: &header},
				Theme:      &nativeui.ScreenTheme{Appearance: "dark", Background: nativeui.Solid("#06070B"), FullBleed: true},
				Components: []extension.Component{{ID: "embedded", Name: "example.viewslot/v1", Payload: `{"ok":true}`}, {ID: "composer_slot", Name: "example.viewslot/v1", Payload: "{}"}},
				View:       &root,
			}, nil
		},
		Actions: map[string]nativeui.Handle{"inc": noopViewAction},
	}, testViewSlotDef)
	expectViewMarkup(t, "composable view", body,
		[]string{`data-gfw-view=""`, `data-gfw-appearance="dark"`, `data-gfw-fullbleed="true"`, `data-gfw-safe-area="true"`, `var(--gfw-titlebar-height, 0px)`, `rotate(180.00deg)`, `data-gfw-view-action="inc"`, `data-gfw-component="embedded"`, `gfw-anim-pulse`}, nil)
	for _, id := range []string{"embedded", "composer_slot"} {
		if n := strings.Count(body, `data-gfw-component="`+id+`"`); n != 1 {
			t.Fatalf("expected slotted component %q to render once, got %d", id, n)
		}
	}
}

func TestWebViewViewRuntimeDispatchJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	if out, err := exec.Command(node, "--test", "view.test.cjs").CombinedOutput(); err != nil {
		t.Fatalf("node --test view.test.cjs failed: %v\n%s", err, out)
	}
}

func TestWebViewExtendedPrimitivesOutput(t *testing.T) {
	body := renderViewRoute(t, "/ext", nativeui.Route{
		Path: "/ext",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			corner := nativeui.ZStack(nativeui.VectorNode("M12 2 L22 20 L2 20 Z", "#F59E0B", 0, 20), nativeui.VectorNode("M2 12 L22 12", "#38BDF8", 2.0, 20)).
				WithStyle(nativeui.ViewStyle{OffsetX: 6, OffsetY: -8})
			corner.Align = "bottom-trailing"
			banner := nativeui.TextNode("+5", &nativeui.TextStyle{Size: 16, Weight: "heavy", ColorHex: "#4ADE80", Shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.5, DY: 2}}).
				WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
			pad := nativeui.Box(nativeui.TextNode("Tap", nil)).WithGestures(nativeui.ViewGestures{
				OnTap: &nativeui.ViewAction{Action: "hit", GuardInsets: &nativeui.EdgeInsets{Top: 22, Leading: 4, Bottom: 8}, FlashHex: "#FFFFFF14"},
			})
			scroll := nativeui.ScrollView("vertical", corner, banner, pad).WithID("main-scroll")
			return nativeui.Screen{Title: "Ext", View: &scroll}, nil
		},
		Actions: map[string]nativeui.Handle{"hit": noopViewAction},
	})
	expectViewMarkup(t, "extended primitives", body, []string{
		`viewBox="0 0 24 24"`, `d="M12 2 L22 20 L2 20 Z"`, `stroke="#38BDF8"`,
		`align-items:end;justify-items:end`, `translate(6.00px,-8.00px)`, `rgba(0,0,0,0.500)`,
		`gfw-anim-fade-out`, `animation-duration:350ms;animation-delay:2600ms`,
		`data-gfw-guard-insets="22.00,4.00,8.00,0.00"`, `data-gfw-flash-hex="#FFFFFF14"`, `data-gfw-scroll-id="main-scroll"`,
	}, nil)
}

func TestWebViewMotionMarkup(t *testing.T) {
	body := renderViewRoute(t, "/motion", nativeui.Route{
		Path: "/motion",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			root := nativeui.VStack(8, nativeui.TextNode("Header", nil).WithID("hdr"),
				nativeui.Box(nativeui.TextNode("Slide", nil)).WithID("drawer").WithMotion(nativeui.ViewMotion{
					Axis: "x", MinX: -120, MaxX: 0, RubberBand: true,
					SnapPoints: []nativeui.MotionSnap{{ID: "closed", X: 0}, {ID: "open", X: -120}}, InitialSnapID: "closed",
					OnSnap:   &nativeui.ViewAction{Action: "snap", Values: map[string]string{"side": "right"}},
					Bindings: []nativeui.MotionBinding{{TargetID: "hdr", Input: "progress", Property: "opacity", InputMin: 0, InputMax: 1, OutputMin: 1, OutputMax: 0.3, Clamp: true}},
				}),
			).WithID("root")
			return nativeui.Screen{Title: "Motion", View: &root}, nil
		},
		Actions: map[string]nativeui.Handle{"snap": noopViewAction},
	})
	expectViewMarkup(t, "motion markup", body, []string{`data-gfw-vkind="vstack"`, `data-gfw-vkind="box"`, `data-gfw-motion=`, `touch-action:pan-y;cursor:grab`, `drawer`}, nil)
}

func TestWebViewViewAccessibilityMarkup(t *testing.T) {
	tap := &nativeui.ViewAction{Action: "tap"}
	render := func(node nativeui.View) string { return string(renderViewNode(node, nil, map[string]bool{})) }
	openTag := func(html string) string {
		end := strings.Index(html, ">")
		mustErrIf(t, end < 0, "no tag in %q", html)
		return html[:end+1]
	}
	with := func(v nativeui.View, fn func(*nativeui.View)) nativeui.View { fn(&v); return v }
	for _, c := range []struct {
		name      string
		node      nativeui.View
		want, not []string
	}{
		{"tap node is one button",
			with(nativeui.Box(nativeui.TextNode("Seat", nil)).WithGestures(nativeui.ViewGestures{OnTap: tap}), func(n *nativeui.View) { n.Checked, n.AccessibilityHint = true, "Opens the seat" }),
			[]string{`role="button"`, `tabindex="0"`, `aria-pressed="true"`, `aria-description="Opens the seat"`}, []string{`data-gfw-a11y-host`}},
		{"tap node with a nested button is a group host",
			with(nativeui.Box(nativeui.TextNode("Seven", nil), nativeui.ButtonNode("Reset", "reset", nil)).WithGestures(nativeui.ViewGestures{OnTap: tap}), func(n *nativeui.View) { n.Checked, n.AccessibilityHint = true, "Counts" }),
			[]string{`role="group"`, `data-gfw-a11y-host=""`, `data-gfw-vchecked=""`, `data-gfw-vhint="Counts"`}, []string{`role="button"`, `tabindex=`, `aria-pressed`, `aria-description`}},
		{"tap and hold node is a group host",
			nativeui.TextNode("7", nil).WithGestures(nativeui.ViewGestures{OnTap: tap, OnHold: &nativeui.HoldAction{Action: "hold"}}),
			[]string{`role="group"`, `data-gfw-a11y-host=""`}, nil},
		{"disabled tap node",
			with(nativeui.Box(nativeui.TextNode("Off", nil)).WithGestures(nativeui.ViewGestures{OnTap: tap}), func(n *nativeui.View) { n.Disabled = true }),
			[]string{`role="button"`, `aria-disabled="true"`, `data-gfw-vdisabled=""`}, nil},
		{"drag source names its excluded target",
			nativeui.TextNode("Chip", nil).WithGestures(nativeui.ViewGestures{Draggable: &nativeui.DragSource{Payload: "chip", ExcludeTargetID: "bin", PreviewTintHex: "#112233"}}),
			[]string{`role="group"`, `data-gfw-a11y-host=""`, `data-gfw-exclude-target="bin"`, `data-gfw-preview-tint="#112233"`}, nil},
		{"disabled drop target",
			with(nativeui.Box().WithGestures(nativeui.ViewGestures{DropTarget: &nativeui.DropZone{Action: "seat", Banner: "Bin", HighlightTintHex: "#445566"}}), func(n *nativeui.View) { n.Disabled = true }),
			[]string{`data-gfw-drop-banner="Bin"`, `data-gfw-drop-tint="#445566"`, `data-gfw-vdisabled=""`}, []string{`aria-disabled`, `role=`}},
		{"board drag source",
			nativeui.TextNode("Chip", nil).Draggable("chip", nativeui.DragHoldDelay(350), nativeui.DragSnapshotSource(), nativeui.DragEdgeScroll(), nativeui.DragMoveLabels("Move chip", "Put chip back", "Chip picked up.")),
			[]string{`data-gfw-drag-hold="350"`, `data-gfw-drag-snapshot="true"`, `data-gfw-drag-edge-scroll="true"`, `data-gfw-move-label="Move chip"`, `data-gfw-cancel-label="Put chip back"`, `data-gfw-move-hint="Chip picked up."`}, nil},
		{"plain drag source has no board attributes",
			nativeui.TextNode("Chip", nil).Draggable("chip"), nil,
			[]string{`data-gfw-drag-hold`, `data-gfw-drag-snapshot`, `data-gfw-drag-edge-scroll`, `data-gfw-move-label`, `data-gfw-cancel-label`, `data-gfw-move-hint`}},
		{"positional drop target",
			nativeui.Box().DropTarget("seat", nativeui.DropAtPositions(nativeui.DropPositions{ContainerID: "col", Axis: "horizontal", IndicatorHex: "#3366FF", BeforeLabel: "Put before", AfterLabel: "Put after"})),
			[]string{`data-gfw-drop-positions="{&quot;containerId&quot;:&quot;col&quot;,&quot;axis&quot;:&quot;horizontal&quot;,&quot;indicatorHex&quot;:&quot;#3366FF&quot;,&quot;beforeLabel&quot;:&quot;Put before&quot;,&quot;afterLabel&quot;:&quot;Put after&quot;}"`}, nil},
		{"default positions still mark the target", nativeui.Box().DropTarget("seat", nativeui.DropAtPositions(nativeui.DropPositions{})), []string{`data-gfw-drop-positions="{}"`}, nil},
		{"plain drop target has no positions", nativeui.Box().DropTarget("seat"), nil, []string{`data-gfw-drop-positions`}},
		{"sideways scroll names its axis", nativeui.ScrollView("horizontal", nativeui.Box()), []string{`data-gfw-scroll-axis="horizontal"`}, nil},
		{"vertical scroll names no axis", nativeui.ScrollView("vertical", nativeui.Box()), nil, []string{`data-gfw-scroll-axis`}},
		{"pan motion with snap points is a group host",
			nativeui.Box(nativeui.TextNode("Row", nil)).WithMotion(nativeui.ViewMotion{Axis: "x", MinX: -120, SnapPoints: []nativeui.MotionSnap{{ID: "open", X: -120}}}),
			[]string{`role="group"`, `data-gfw-a11y-host=""`}, nil},
		{"press motion is not a host",
			nativeui.Box(nativeui.TextNode("Row", nil)).WithMotion(nativeui.ViewMotion{Axis: "press"}),
			nil, []string{`role=`, `data-gfw-a11y-host`}},
		{"unlabeled vector is hidden", nativeui.VectorNode("M0 0 L1 1", "#FFFFFF", 0, 24), []string{`aria-hidden="true"`}, []string{`role=`}},
		{"labeled vector is an image",
			with(nativeui.VectorNode("M0 0 L1 1", "#FFFFFF", 0, 24), func(n *nativeui.View) { n.AccessibilityLabel = "Logo" }),
			[]string{`role="img"`, `aria-label="Logo"`}, []string{`aria-hidden`}},
		{"divider is hidden", nativeui.DividerNode("#FFFFFF", 1), []string{`aria-hidden="true"`}, nil},
	} {
		expectViewMarkup(t, c.name, openTag(render(c.node)), c.want, c.not)
	}
	sw := with(nativeui.SwitchNode("Mute", true, "toggle", nil), func(n *nativeui.View) { n.AccessibilityLabel, n.AccessibilityHint = "Mute sound", "Silences alerts" })
	html := render(sw)
	if wrapper := openTag(html); strings.Contains(wrapper, "aria-label") {
		t.Errorf("switch wrapper should not carry the name: %s", wrapper)
	}
	expectViewMarkup(t, "switch markup", html, []string{`<span aria-hidden="true">Mute</span>`, `role="switch"`, `aria-label="Mute sound"`, `aria-description="Silences alerts"`, `checked=""`}, nil)
	expectViewMarkup(t, "unlabeled switch", render(nativeui.SwitchNode("Vibrate", false, "toggle", nil)), []string{`aria-label="Vibrate"`}, nil)
}

func TestWebViewPrimitiveMarkup(t *testing.T) {
	render := func(node nativeui.View) string { return string(renderViewNode(node, nil, map[string]bool{})) }
	const png = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="
	expect := func(name, html string, want, not []string) { expectViewMarkup(t, name, html, want, not) }
	photo := nativeui.ImageNode(png, "cover", "Team photo")
	photo.PlaceholderHex = "#223344"
	expect("labeled image", render(photo),
		[]string{`role="img"`, `aria-label="Team photo"`, `data-gfw-image-fit="cover"`, `data-gfw-image-state="loading"`, `<img`, `alt=""`, `data-gfw-image=""`, `--gfw-image-placeholder:#223344`},
		[]string{`loading="lazy"`, `aria-hidden`})
	expect("remote image", render(nativeui.ImageNode("https://example.com/a.png", "", "")),
		[]string{`aria-hidden="true"`, `loading="lazy"`, `referrerpolicy="no-referrer"`, `data-gfw-image-fit="contain"`}, nil)
	expect("asset image", render(nativeui.ImageNode("asset:logo.png", "", "Logo")), []string{`src="assets/logo.png"`}, nil)
	tinted := nativeui.ImageNode("asset:icon", "", "Icon")
	tinted.TintHex = "#FF0000"
	expect("tinted image", render(tinted), []string{`data-gfw-image-mask="assets/icon"`, `class="gfw-image-mask"`, `--gfw-image-tint:#FF0000`}, []string{`<img`})
	field := nativeui.TextInputNode("Email", "ada@example.com", "you@example.com", "save", map[string]string{"form": "signup"})
	field.Keyboard, field.MaxLength, field.ChangeAction, field.AccessibilityHint = "email", 64, "draft", "Used for receipts"
	expect("text input", render(field),
		[]string{`<input`, `type="email"`, `inputmode="email"`, `aria-label="Email"`, `aria-description="Used for receipts"`, `placeholder="you@example.com"`,
			`data-gfw-max-length="64"`, `value="ada@example.com"`, `data-gfw-view-input="save"`, `data-gfw-view-change="draft"`, `data-gfw-view-values="{&quot;form&quot;:&quot;signup&quot;}"`},
		[]string{`role=`})
	secret := nativeui.TextInputNode("Password", "", "", "login", nil)
	secret.Secure = true
	expect("secure input", render(secret), []string{`type="password"`, `autocomplete="current-password"`}, []string{`value=`})
	notes := nativeui.TextInputNode("Notes", "line one", "", "", nil)
	notes.Multiline = true
	expect("multiline input", render(notes), []string{`<textarea`, `rows="3"`, `>line one</textarea>`, `data-gfw-view-input=""`}, nil)
	volume := nativeui.SliderNode("Volume", 0.5, 0, 1, 0.25, "volume", nil)
	volume.TintHex = "#00AA00"
	expect("slider", render(volume),
		[]string{`type="range"`, `min="0"`, `max="1"`, `value="0.5"`, `step="0.25"`, `aria-label="Volume"`, `data-gfw-view-slider="volume"`, `accent-color:#00AA00`}, nil)
	expect("continuous slider", render(nativeui.SliderNode("Level", 3, 1, 10, 0, "level", nil)), []string{`step="any"`, `value="3"`}, nil)
	options := []nativeui.ViewPickerOption{{Value: "day", Label: "Day"}, {Value: "week", Label: "Week"}}
	segments := render(nativeui.PickerNode("Range", options, "week", "", "range", nil))
	expect("segmented picker", segments, []string{`role="radiogroup"`, `aria-label="Range"`, `data-gfw-view-picker="range"`, `role="radio"`,
		`aria-checked="true" class="gfw-v-segment" data-gfw-pick-value="week"`, `tabindex="0"`}, nil)
	mustErrLogIf(t, strings.Count(segments, `tabindex="0"`) != 1, "segmented picker should have one tab stop: %s", segments)
	expect("menu picker", render(nativeui.PickerNode("Size", options, "", "menu", "size", nil)),
		[]string{`<select`, `data-gfw-view-select="size"`, `aria-label="Size"`, `>Choose…</option>`, `<option value="day">Day</option>`}, nil)
	expect("grid", render(nativeui.GridNode(3, 8, nativeui.TextNode("a", nil))),
		[]string{`display:grid`, `grid-template-columns:repeat(3,minmax(0,1fr))`, `row-gap:8.00px`, `column-gap:8.00px`}, nil)
	adaptive := nativeui.AdaptiveGridNode(120, 4, nativeui.TextNode("a", nil))
	adaptive.ColumnSpacing = 12
	expect("adaptive grid", render(adaptive), []string{`repeat(auto-fill,minmax(min(120.00px,100%),1fr))`, `row-gap:4.00px`, `column-gap:12.00px`}, nil)
	sheet := nativeui.OverlayNode(true, "center", "close", nativeui.TextNode("Hi", nil))
	sheet.AccessibilityLabel, sheet.BackdropHex, sheet.Style = "Details", "#00000080", &nativeui.ViewStyle{Background: nativeui.Solid("#FFFFFF")}
	html := render(sheet)
	expect("open overlay", html, []string{`data-gfw-overlay="center"`, `data-gfw-open=""`, `data-gfw-overlay-dismiss="close"`, `data-gfw-overlay-scrim=""`,
		`role="dialog"`, `aria-modal="true"`, `aria-label="Details"`, `data-gfw-vstyle="--gfw-overlay-backdrop:#00000080"`}, []string{`inert`})
	if root := html[:strings.Index(html, ">")+1]; strings.Contains(root, "aria-label") || strings.Contains(root, "background") {
		t.Errorf("overlay root should leave its name and style to the panel: %s", root)
	}
	expect("closed overlay", render(nativeui.OverlayNode(false, "", "", nativeui.TextNode("Hi", nil))),
		[]string{`data-gfw-overlay="sheet"`, `inert=""`, `aria-hidden="true"`}, []string{`data-gfw-open`})
	shaped := nativeui.Box(nativeui.TextNode("A", nil)).WithStyle(nativeui.ViewStyle{AspectRatio: 1.5, WidthFraction: 0.5, ClipShape: "circle"})
	expect("style", render(shaped), []string{`aspect-ratio:1.5000`, `width:50.000%`, `border-radius:50%`, `overflow:hidden`}, nil)
}

func TestWebViewFirstPaintResolvesLocalState(t *testing.T) {
	root := nativeui.VStack(8, nativeui.View{Kind: nativeui.ViewText, ID: "count", Bindings: &nativeui.ViewBindings{TextTemplate: "{{likes}} likes"}},
		nativeui.TextNode("Secret", nil).WithID("secret").WithBindings(nativeui.ViewBindings{Visible: &nativeui.LocalCondition{Key: "shown", Op: "truthy"}}),
		nativeui.OverlayNode(false, "sheet", "", nativeui.TextNode("Sheet body", nil)).WithID("sheet").WithBindings(nativeui.ViewBindings{OpenKey: "open"}),
		nativeui.Box(nativeui.TextNode("die", nil)).WithID("die").WithAnimation(nativeui.ViewAnimation{Sequence: []nativeui.ViewAnimationStep{{Kind: "spin"}}}),
	).WithID("root").WithLocalState("likes", nativeui.LocalNumber(12)).WithLocalState("shown", nativeui.LocalBool(false)).WithLocalState("open", nativeui.LocalBool(true))
	html, _ := viewMarkup(nativeui.Screen{View: &root})
	expectViewMarkup(t, "local state first paint", string(html), []string{">12 likes<", `data-gfw-vid="sheet"`, "data-gfw-open"}, []string{"Secret", "{{likes}}", "gfw-anim-"})
}

func TestAndroidEditorBridge(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	saved := make(chan blockeditor.SaveRequest, 4)
	cancelled := make(chan struct{}, 1)
	key, stop, err := blockeditor.RegisterSave("note", func(ctx context.Context, req blockeditor.SaveRequest) error {
		saved <- req
		if req.Title == "Cancel" {
			select {
			case <-ctx.Done():
				cancelled <- struct{}{}
				return ctx.Err()
			case <-time.After(10 * time.Second):
				return errors.New("missing cancellation")
			}
		}
		return nil
	})
	mustErr(t, err)
	defer stop()
	block, err := blockeditor.Block("page", blockeditor.Document{ID: "page", Title: "Notes", Markdown: "Intro"}, nil)
	mustErr(t, err)
	app, err := nativeui.NewWithExtensions("/notes", []extension.Definition{blockeditor.Definition()},
		nativeui.Route{Path: "/notes", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Notes", Components: []extension.Component{block}}, nil
		}})
	mustErr(t, err)
	r, err := New(app, mobileui.Android)
	mustErr(t, err)
	s := openWebViewBrowser(t, r, mobileui.Android)
	mustErr(t, s.Navigate("/notes"))
	mustErr(t, chromedp.Do(s.Context(), chromedp.Poll[chromedp.Void](`window.__gofastr_component_extension_definitions?.some(d=>d.name==='gofastr.blockeditor/v1') && !!window.__gofastr_transport`, chromedp.WithPollingTimeout(6*time.Second))))
	for _, title := range []string{"Save", "Leave", "Cancel"} {
		script := `(() => {
			const def = window.__gofastr_component_extension_definitions.find(d=>d.name==='gofastr.blockeditor/v1');
			const host = document.createElement('div');
			window.editorHost = host; document.body.append(host);
			const title = '` + title + `';
			window.editor = def.mount(host, {id:'editor', name:def.name, destinations:{},
				payload:JSON.stringify({id:'note', title:'Before', markdown:'Text', saveSession:'` + key + `', autoSave:title==='Leave'})}, {});
			const input = host.querySelector('[data-gfw-be-title]');
			input.value = title;
			input.dispatchEvent(new Event('input', {bubbles:true}));
			if (title==='Leave') window.editor.dispose();
			else host.querySelector('[data-gfw-be-save]').click();
		})()`
		mustErr(t, chromedp.Do(s.Context(), chromedp.Evaluate[chromedp.Void](script)))
		select {
		case req := <-saved:
			if req.Title != title || req.Markdown != "Text" || req.Leaving != (title == "Leave") {
				t.Fatalf("%s: unexpected save %+v", title, req)
			}
		case <-time.After(8 * time.Second):
			t.Fatalf("%s request did not reach Go", title)
		}
		if title == "Save" {
			mustErr(t, chromedp.Do(s.Context(), chromedp.Poll[chromedp.Void](`window.editorHost.querySelector('[data-gfw-be-status]')?.textContent==='Saved'`)))
		}
		if title != "Leave" {
			mustErr(t, chromedp.Do(s.Context(), chromedp.Evaluate[chromedp.Void](`window.editor.dispose()`)))
		}
	}
	select {
	case <-cancelled:
	case <-time.After(8 * time.Second):
		t.Fatal("cancel request did not reach Go")
	}
}

func TestAndroidRelayBridge(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	// Only a well-formed connect request reaches the Go session lookup.
	call, err := rtc.Block("stage", rtc.Session{
		ID: "call", Room: "room", Title: "Standup", Mode: rtc.ModeHuddle, Kind: rtc.KindAudio, State: rtc.StateActive,
		SignalingSession: "rtc-0123456789abcdef",
	}, nil)
	mustErr(t, err)
	app, err := nativeui.NewWithExtensions("/call", []extension.Definition{rtc.Definition()},
		nativeui.Route{Path: "/call", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Calls", Components: []extension.Component{call}}, nil
		}})
	mustErr(t, err)
	r, err := New(app, mobileui.Android)
	mustErr(t, err)
	s := openWebViewBrowser(t, r, mobileui.Android)
	mustErr(t, s.Navigate("/call"))
	mustErr(t, chromedp.Do(s.Context(),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-rtc-join]')`, chromedp.WithPollingTimeout(10*time.Second)),
		chromedp.Evaluate[chromedp.Void](`(() => {
			Object.defineProperty(navigator,'mediaDevices',{value:null});
			document.querySelector('[data-gfw-rtc-join]').click();
		})()`),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-rtc-notice]')?.textContent==='unknown signaling session'`, chromedp.WithPollingTimeout(10*time.Second))))
}

func TestWebViewStatelessComposerDraftKey(t *testing.T) {
	var mu sync.Mutex
	key := "alice"
	delivered := ""
	app, err := nativeui.New("/m", nativeui.Route{
		Path: "/m",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			current := key
			mu.Unlock()
			return nativeui.Screen{
				Title:    "Messages",
				Text:     "Messages",
				Actions:  []nativeui.Action{{ID: "archive", Label: "Archive"}},
				Composer: &nativeui.Composer{Action: "send", DraftKey: current, Multiline: true},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"archive": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				delivered = "archive:" + req.ComposerDraftKey
				mu.Unlock()
				return nativeui.Result{}, nil
			},
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				delivered = req.ComposerDraftKey + ":" + req.Values["body"]
				mu.Unlock()
				return nativeui.Result{}, nil
			},
		},
	})
	mustErr(t, err)
	renderer, err := New(app, mobileui.IOS)
	mustErr(t, err)
	// Both gfw-form and composer form carry the draft key as a hidden input.
	getRec := httptest.NewRecorder()
	renderer.UIHost().ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/m", nil))
	body := getRec.Body.String()
	if getRec.Code != http.StatusOK || strings.Count(body, `name="`+nativeui.ComposerDraftValueKey+`"`) < 2 || !strings.Contains(body, `value="alice"`) {
		t.Fatalf("rendered screen missing hidden draft key on both forms: status=%d count=%d", getRec.Code, strings.Count(body, `name="`+nativeui.ComposerDraftValueKey+`"`))
	}
	postForm := func(action, formBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, ActionPath+"?route=/m&action="+action, strings.NewReader(formBody))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		renderer.Actions().ServeHTTP(rec, req)
		return rec
	}
	postJSON := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, ActionPath, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		renderer.Actions().ServeHTTP(rec, req)
		return rec
	}

	// Toolbar action from gfw-form works when draft key matches.
	if rec := postForm("archive", nativeui.ComposerDraftValueKey+"=alice"); rec.Code != http.StatusOK || delivered != "archive:alice" {
		t.Fatalf("matching toolbar form POST failed: status=%d delivered=%q", rec.Code, delivered)
	}
	delivered = ""

	mu.Lock()
	key = "bob"
	mu.Unlock()
	if rec := postForm("archive", nativeui.ComposerDraftValueKey+"=alice"); rec.Code != http.StatusConflict || delivered != "" {
		t.Fatalf("stale toolbar form POST succeeded: status=%d delivered=%q", rec.Code, delivered)
	}
	if rec := postForm("send", "body=secret&"+nativeui.ComposerDraftValueKey+"=alice"); rec.Code != http.StatusConflict || delivered != "" {
		t.Fatalf("stale form POST succeeded: status=%d delivered=%q", rec.Code, delivered)
	}
	if rec := postForm("send", "body=secret"); rec.Code != http.StatusConflict || delivered != "" {
		t.Fatalf("keyless form POST succeeded: status=%d delivered=%q", rec.Code, delivered)
	}
	if rec := postJSON(`{"route":"/m","action":"send","values":{"body":"secret"}}`); rec.Code != http.StatusConflict || delivered != "" {
		t.Fatalf("keyless JSON POST succeeded: status=%d delivered=%q", rec.Code, delivered)
	}
	if rec := postJSON(`{"route":"/m","action":"send","values":{"body":"secret","` + nativeui.ComposerDraftValueKey + `":"alice"}}`); rec.Code != http.StatusConflict || delivered != "" {
		t.Fatalf("stale JSON POST succeeded: status=%d delivered=%q", rec.Code, delivered)
	}
	if rec := postForm("send", "body=secret&"+nativeui.ComposerDraftValueKey+"=bob"); rec.Code != http.StatusOK || delivered != "bob:secret" {
		t.Fatalf("matching form POST failed: status=%d delivered=%q", rec.Code, delivered)
	}
	delivered = ""
	if rec := postJSON(`{"route":"/m","action":"send","values":{"body":"secret","` + nativeui.ComposerDraftValueKey + `":"bob"}}`); rec.Code != http.StatusOK || delivered != "bob:secret" {
		t.Fatalf("matching JSON POST failed: status=%d delivered=%q", rec.Code, delivered)
	}
}
