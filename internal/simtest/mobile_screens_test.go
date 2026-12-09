package simtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestSharedMobileScreensWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runSharedMobileScreens(t, platform) })
	}
}

func runSharedMobileScreens(t *testing.T, platform mobileui.Platform) {
	app, dataDir, host := screensHost(t, platform)
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	shots := shotsDir(t)
	shot := func(name string) chromedp.Action[chromedp.Void] {
		return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			pixels, err := chromedp.CaptureScreenshot()(ctx, tab)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(shots, string(platform)+"-shared-"+name+".png"), pixels, 0o600)
		})
	}
	var savedMarker, invalidTitle, invalidBody, createdRoute string
	var renderedPlatform chromedp.AttributeResult
	var layoutFits, editorFits bool
	err := chromedp.Do(ctx,
		chromedp.Navigate(origin+"/"),
		chromedp.WaitVisible(chromedp.CSS(`input[type="search"]`)),
		chromedp.Poll[chromedp.Void](`!!window.__simPort && typeof window.__gofastr_transport === 'function'`),
		keep(chromedp.AttributeValue(chromedp.CSS(`[data-gfm-platform]`), "data-gfm-platform"), &renderedPlatform),
		chromedp.Evaluate[chromedp.Void](`window.__sharedScreenMarker = 'same-document'`),
		clickMobileAction("New note"),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		waitForFileScreen("/notes/new"),
		setMobileField(`input[name="title"]`, "   "),
		setMobileField(`textarea[name="body"]`, "An unsaved thought <not markup>."),
		clickMobileAction("Done"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-field="title"]').getAttribute('aria-invalid') === 'true' && document.querySelector('[data-gfw-field-error="title"]').textContent === 'Required.'`),
		keep(chromedp.Value(chromedp.CSS(`input[name="title"]`)), &invalidTitle),
		keep(chromedp.Value(chromedp.CSS(`textarea[name="body"]`)), &invalidBody),
		setMobileField(`input[name="title"]`, "One definition, two renderers"),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
		shot("editor-light"),
		chromedp.Evaluate[chromedp.Void](`window.__originalPortMessage = window.__simPort.onmessage; window.__simPort.onmessage = event => {
			const request = JSON.parse(event.data);
			if (request.method === 'POST' && new URL(request.url).pathname === '/_mobile/actions' && JSON.parse(atob(request.body || '')).kind === 'action') {
				window.__releaseSubmit = () => window.__originalPortMessage(event);
			} else window.__originalPortMessage(event);
		}`),
		clickMobileAction("Done"),
		chromedp.Poll[chromedp.Void](`typeof window.__releaseSubmit === 'function' && !document.querySelector('input[name="title"]').readOnly && !document.querySelector('textarea[name="body"]').readOnly`),
		setMobileField(`textarea[name="body"]`, "Newer edits during save."),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('textarea[name="body"]').focus(); document.querySelector('textarea[name="body"]').setSelectionRange(5, 5)`),
		chromedp.Evaluate[chromedp.Void](`window.__simPort.onmessage = window.__originalPortMessage; window.__releaseSubmit()`),
		chromedp.Poll[chromedp.Void](`location.pathname.startsWith('/notes/') && location.pathname !== '/notes/new' && document.body.innerText.includes('Newer edits remain unsaved')`),
		chromedp.Poll[chromedp.Void](`document.activeElement === document.querySelector('textarea[name="body"]') && document.activeElement.selectionStart === 5 && document.activeElement.value === 'Newer edits during save.'`),
		keep(chromedp.Location(), &createdRoute),
		clickMobileAction("Done"),
		waitForFileScreen("/notes"),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('One definition, two renderers')`),
		keep(chromedp.Evaluate[string](`window.__sharedScreenMarker || 'lost'`), &savedMarker),
		shot("list-light"),
		chromedp.Click(chromedp.CSS(`a[href^="/notes/"]:not([href="/notes/new"])`)),
		chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			_, err := waitForFileScreen(strings.TrimPrefix(createdRoute, origin))(ctx, tab)
			return err
		}),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Newer edits during save.'`),
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "dark"}}}),
		shot("editor-dark"),
		setMobileField(`textarea[name="body"]`, "Unsaved text to share"),
		chromedp.Evaluate[chromedp.Void](`Object.defineProperty(navigator, 'share', {value: data => { window.__sharedText = data.text; return Promise.resolve(); }, configurable: true}); Object.defineProperty(navigator, 'canShare', {value: () => true, configurable: true})`),
		clickMobileAction("Share note"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-service-perform]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-service-perform]`)),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]') && window.__sharedText === 'One definition, two renderers\n\nUnsaved text to share'`),
		clickMobileAction("Notes"),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForFileScreen("/notes"),
		chromedp.WaitVisible(chromedp.CSS(`a[href^="/notes/"]:not([href="/notes/new"])`)),
		chromedp.Click(chromedp.CSS(`a[href^="/notes/"]:not([href="/notes/new"])`)),
		chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			_, err := waitForFileScreen(strings.TrimPrefix(createdRoute, origin))(ctx, tab)
			return err
		}),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Unsaved text to share' && document.body.innerText.includes('draft restored')`),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor || '{}').draftStored === true`),
		chromedp.Evaluate[chromedp.Void](`sessionStorage.clear()`),
		chromedp.Reload(),
		chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			_, err := waitForFileScreen(strings.TrimPrefix(createdRoute, origin))(ctx, tab)
			return err
		}),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]')?.value === 'Unsaved text to share' && document.body.innerText.includes('draft restored')`),
		clickMobileAction("Discard Changes"),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Newer edits during save.'`),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 320, Height: 844, DeviceScaleFactor: 3, Mobile: true}),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		keep(chromedp.Evaluate[bool](`document.documentElement.scrollWidth <= innerWidth`), &editorFits),
		shot("editor-large-text"),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`),
		clickMobileAction("Done"),
		waitForFileScreen("/notes"),
		setMobileField(`input[type="search"]`, "does-not-match"),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('input[type="search"]').form.requestSubmit()`),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('No matching notes')`),
		setMobileField(`input[type="search"]`, "two renderers"),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('input[type="search"]').form.requestSubmit()`),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('One definition, two renderers')`),
		clickMobileAction("About Notes"),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Your notes stay on this device.')`),
		clickMobileAction("Done"),
		waitForComponentPath("/notes"),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
		chromedp.WaitVisible(chromedp.CSS(`input[type="search"]`)),
		keep(chromedp.Evaluate[bool](`document.documentElement.scrollWidth <= innerWidth`), &layoutFits),
		shot("list-dark"),
	)
	if err != nil {
		var location, text string
		_ = chromedp.Do(ctx, keep(chromedp.Location(), &location), keep(chromedp.Text(chromedp.CSS("body")), &text), shot("failure"))
		traffic.mu.Lock()
		paths := append([]string(nil), traffic.paths...)
		failures := append([]string(nil), traffic.errs...)
		traffic.mu.Unlock()
		t.Fatalf("shared screens: %v\nlocation: %s\nbody: %s\nrequests: %v\nerrors: %v", err, location, text, paths, failures)
	}
	if invalidTitle != "   " || invalidBody != "An unsaved thought <not markup>." {
		t.Errorf("validation lost the editing buffer: %q %q", invalidTitle, invalidBody)
	}
	if renderedPlatform.Value != string(platform) || savedMarker != "same-document" || !layoutFits || !editorFits {
		t.Errorf("platform=%q marker=%q list fits=%v editor fits=%v", renderedPlatform.Value, savedMarker, layoutFits, editorFits)
	}
	user, err := localapp.LoadOrMint(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	items, err := notesapp.Service(app).List(handler.SetUser(context.Background(), user), "")
	if err != nil || len(items) != 1 || items[0].Title != "One definition, two renderers" || items[0].Body != "Newer edits during save." || !strings.HasSuffix(createdRoute, "/notes/"+items[0].ID) {
		t.Errorf("shared actions persisted %+v, %v", items, err)
	}
	if traffic.bridged.Load() < 1 || traffic.blocked.Load() != 0 {
		t.Errorf("transport: bridged=%d blocked=%d", traffic.bridged.Load(), traffic.blocked.Load())
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Errorf("browser errors: %v", traffic.errs)
	}
	t.Logf("screenshots: %s; actions use the local host bridge", shots)
}

func clickMobileAction(label string) chromedp.Action[chromedp.Void] {
	find := fmt.Sprintf(`Array.from(document.querySelectorAll('button,a')).find(element => !element.disabled && (element.getAttribute('aria-label') === %s || element.textContent.trim() === %s))`, mustJSON(label), mustJSON(label))
	return chromedp.Steps(
		chromedp.Poll[chromedp.Void](`!!(`+find+`)`),
		chromedp.Evaluate[chromedp.Void](`(`+find+`).click()`),
	)
}

func setMobileField(selector, value string) chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
		const field = document.querySelector(%s);
		field.value = %s;
		field.dispatchEvent(new Event('input', {bubbles: true}));
	})()`, mustJSON(selector), mustJSON(value)))
}

func mobileScreensBrowser(t *testing.T, host *mobilehost.Host, android bool, options ...chromedp.ExecAllocatorOption) (context.Context, *stats) {
	t.Helper()
	executable := phoneBrowser()
	if executable == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	allocatorOptions := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(executable), chromedp.NoSandbox, chromedp.Headless,
		chromedp.ProxyServer("http://127.0.0.1:9"))
	allocatorOptions = append(allocatorOptions, options...)
	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), allocatorOptions...)
	t.Cleanup(cancelAllocator)
	ctx, cancelBrowser := chromedp.NewContext(allocator)
	t.Cleanup(cancelBrowser)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	t.Cleanup(cancel)
	traffic := &stats{shown: map[string]mobilehost.BridgeReply{}}
	if err := chromedp.Listen(ctx, func(event any) {
		switch event := event.(type) {
		case *fetch.EventRequestPaused:
			go serve(ctx, host, traffic, android, event)
		case *cdpruntime.EventBindingCalled:
			if event.Name == "__simNativePost" {
				go relay(ctx, host, traffic, event.Payload, event.ExecutionContextID)
			}
		case *page.EventLoadEventFired:
			go func() {
				if _, err := chromedp.Call(ctx, cdpruntime.Evaluate, cdpruntime.EvaluateParams{Expression: deliverPortJS}); err != nil {
					traffic.note("bridge port: %v", err)
				}
			}()
		case *page.EventJavascriptDialogOpening:
			go func() {
				if _, err := chromedp.Call(ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: true}); err != nil {
					traffic.note("leave/draft confirmation: %v", err)
				}
			}()
		case *cdpruntime.EventExceptionThrown:
			traffic.note("page exception: %s", (&chromedp.ExceptionError{ExceptionDetails: event.ExceptionDetails}).Error())
		case *cdpruntime.EventConsoleAPICalled:
			if event.Type == cdpruntime.ConsoleAPICalledTypeError {
				var messages []string
				for _, argument := range event.Args {
					messages = append(messages, string(argument.Value)+argument.Description)
				}
				traffic.note("console.error: %s", strings.Join(messages, " "))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, command(cdpruntime.AddBinding, cdpruntime.AddBindingParams{Name: "__simNativePost"}), command(page.Enable, page.EnableParams{}),
		command(fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}}}),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}), command(emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: true}),
		command(emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: iPhoneUA}),
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "light"}}})); err != nil {
		t.Fatal(err)
	}
	return ctx, traffic
}
