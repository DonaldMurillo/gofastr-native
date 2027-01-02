package simtest

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/galleryweb"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/devtrace"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	cdpruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

func TestSharedMobileScreensWebView(t *testing.T) {
	t.Parallel()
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
	err := chromedp.Do(ctx, chromedp.Navigate(origin+"/"), chromedp.WaitVisible(chromedp.CSS(`input[type="search"]`)),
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
			const raw = typeof request.textBody === 'string' ? request.textBody : atob(request.body || '');
			if (request.method === 'POST' && new URL(request.url).pathname === '/_mobile/actions' && JSON.parse(raw).kind === 'action') {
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
	mustErrLogIf(t, invalidTitle != "   " || invalidBody != "An unsaved thought <not markup>.", "validation lost the editing buffer: %q %q", invalidTitle, invalidBody)
	mustErrLogIf(t, renderedPlatform.Value != string(platform) || savedMarker != "same-document" || !layoutFits || !editorFits,
		"platform=%q marker=%q list fits=%v editor fits=%v", renderedPlatform.Value, savedMarker, layoutFits, editorFits)
	user, err := localapp.LoadOrMint(dataDir)
	mustErr(t, err)
	items, err := notesapp.Service(app).List(handler.SetUser(context.Background(), user), "")
	mustErrLogIf(t, err != nil || len(items) != 1 || items[0].Title != "One definition, two renderers" || items[0].Body != "Newer edits during save." || !strings.HasSuffix(createdRoute, "/notes/"+items[0].ID),
		"shared actions persisted %+v, %v", items, err)
	if traffic.bridged.Load() < 1 || traffic.blocked.Load() != 0 {
		t.Errorf("transport: bridged=%d blocked=%d", traffic.bridged.Load(), traffic.blocked.Load())
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrLogIf(t, len(traffic.errs) != 0, "browser errors: %v", traffic.errs)
	t.Logf("screenshots: %s; actions use the local host bridge", shots)
}

func clickMobileAction(label string) chromedp.Action[chromedp.Void] {
	find := fmt.Sprintf(`Array.from(document.querySelectorAll('button,a')).find(element => !element.disabled && (element.getAttribute('aria-label') === %s || element.textContent.trim() === %s))`, mustJSON(label), mustJSON(label))
	return chromedp.Steps(chromedp.Poll[chromedp.Void](`!!(`+find+`)`), chromedp.Evaluate[chromedp.Void](`(`+find+`).click()`))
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
	var ctx context.Context
	var cancelBrowser context.CancelFunc
	if len(options) == 0 {
		ctx, cancelBrowser = chromedp.NewContext(sharedPhoneBrowser(t), chromedp.WithNewBrowserContext())
	} else {
		executable := phoneBrowser()
		if executable == "" {
			t.Skip("no Chromium found; set SIM_CHROME")
		}
		allocatorOptions := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(executable), chromedp.NoSandbox, chromedp.Headless,
			chromedp.ProxyServer("http://127.0.0.1:9"))
		allocatorOptions = append(allocatorOptions, options...)
		allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), allocatorOptions...)
		t.Cleanup(cancelAllocator)
		ctx, cancelBrowser = chromedp.NewContext(allocator)
	}
	t.Cleanup(cancelBrowser)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	t.Cleanup(cancel)
	traffic := &stats{shown: map[string]mobilehost.BridgeReply{}}
	mustErr(t, chromedp.Listen(ctx, func(event any) {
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
	}))
	mustErr(t, chromedp.Do(ctx, command(cdpruntime.AddBinding, cdpruntime.AddBindingParams{Name: "__simNativePost"}), command(page.Enable, page.EnableParams{}),
		command(fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{URLPattern: "*", RequestStage: fetch.RequestStageRequest}}}),
		command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}), command(emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{Enabled: true}),
		command(emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: iPhoneUA}),
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "light"}}})))
	return ctx, traffic
}

func TestMobileComponentsWebView(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runMobileComponents(t, platform) })
	}
}

func runMobileComponents(t *testing.T, platform mobileui.Platform) {
	app, directory, host := screensHost(t, platform)
	user, err := localapp.LoadOrMint(directory)
	mustErr(t, err)
	service := notesapp.Service(app)
	for index := 0; index < 24; index++ {
		if _, err := service.Save(handler.SetUser(context.Background(), user), "", fmt.Sprintf("Seed note %02d", index), "Reusable collection fixture"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	stage := 0
	check := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage++
		t.Logf("component stage %d", stage)
		stageContext, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		actionIndex := 0
		steps := make([]chromedp.Action[chromedp.Void], len(actions))
		for index, action := range actions {
			steps[index] = chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
				actionIndex = index + 1
				_, err := action(ctx, tab)
				return err
			})
		}
		if err := chromedp.Do(stageContext, steps...); err != nil {
			var body, location string
			var renderedState string
			var failurePixels []byte
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location), keep(chromedp.CaptureScreenshot(), &failurePixels), keep(chromedp.Evaluate[string](`JSON.stringify({config: JSON.parse(document.querySelector('[data-gfw-config]').dataset.gfwConfig).route, body: document.querySelector('textarea[name="body"]')?.value, interactions: window.__collectionInteractions})`), &renderedState))
			_ = os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-components-failure.png"), failurePixels, 0o600)
			t.Fatalf("%s component stage %d action %d: %v\n%s\nstate: %v\n%s", platform, stage, actionIndex, err, location, renderedState, body)
		}
	}
	check(chromedp.Navigate(origin+"/notes"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-tab="notes"]`)), traceComponentInteractions(),
		chromedp.Click(chromedp.CSS(`[data-gfw-filters] > summary`)),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-filter="view"]`)),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-load-more]`)))
	var initialRows int
	check(chromedp.Evaluate[chromedp.Void](`window.__collectionBeforePaging = {instance: document.querySelector('[data-gfw-screen]').dataset.gfwInstance}`),
		keep(chromedp.Evaluate[int](`document.querySelectorAll('a.gfm-row').length`), &initialRows),
		chromedp.Click(chromedp.CSS(`[data-gfw-load-more]`)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelectorAll('a.gfm-row').length > %d && !!document.querySelector('[data-gfw-screen]').dataset.gfwInstance && window.__collectionBeforePaging.instance !== document.querySelector('[data-gfw-screen]').dataset.gfwInstance`, initialRows), chromedp.WithPollingTimeout(10*time.Second)))
	runCollectionInteractions(t, service, handler.SetUser(context.Background(), user), check)
	var collectionPixels []byte
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`), chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`),
		keep(chromedp.CaptureScreenshot(), &collectionPixels),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`))
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-mobile-collection.png"), collectionPixels, 0o600))
	check(clickMobileAction("New note"), chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)))
	check(setMobileField(`input[name="title"]`, "Shared mobile controls"), setMobileField(`textarea[name="body"]`, "Saved controls and an unsaved draft."),
		chromedp.Click(chromedp.CSS(`[data-gfw-details] > summary`)),
		chromedp.Click(chromedp.CSS(`input[name="pinned"]`)),
		chromedp.Evaluate[chromedp.Void](`(() => {
			const tag = document.querySelector('select[name="tag"]');
			tag.value = Array.from(tag.options).find(option => option.value && !option.disabled).value;
			tag.dispatchEvent(new Event('change', {bubbles: true}));
		})()`),
		setMobileField(`input[name="reminder_date"]`, "2026-12-20"),
		setMobileField(`input[name="reminder_time"]`, "09:30"))
	check(clickMobileAction("Done"), waitForComponentPath("/notes"),
		chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('a.gfm-row')).some(row => row.textContent.includes('Shared mobile controls'))`))
	check(chromedp.Evaluate[chromedp.Void](`Array.from(document.querySelectorAll('a.gfm-row')).find(row => row.textContent.includes('Shared mobile controls')).click()`),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('input[name="pinned"]').checked && document.querySelector('select[name="tag"]').value !== '' && document.querySelector('input[name="reminder_date"]').value === '2026-12-20' && document.querySelector('input[name="reminder_time"]').value === '09:30'`))
	var editorURL string
	check(keep(chromedp.Location(), &editorURL), setMobileField(`textarea[name="body"]`, "Draft survives switching tabs."), chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForComponentPath("/files"))
	check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="notes"]`)), waitForComponentPath(strings.TrimPrefix(editorURL, origin)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Draft survives switching tabs.'`))
	check(chromedp.Reload(), chromedp.WaitVisible(chromedp.CSS(`textarea[name="body"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Draft survives switching tabs.' && document.querySelector('input[name="pinned"]').checked`),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`))
	var pixels []byte
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-mobile-controls.png"), pixels, 0600))
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrIf(t, len(traffic.errs) != 0, "component bridge errors: %v", traffic.errs)
}

func traceComponentInteractions() chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void](`(() => {
		window.__collectionInteractions = [];
		for (const type of ['pointerdown', 'pointerup', 'pointercancel', 'click', 'submit']) {
			document.addEventListener(type, event => {
				const root = document.querySelector('[data-gfw-screen]');
				const target = event.submitter || event.target;
				window.__collectionInteractions.push({type, time: Math.round(performance.now()),
					target: target.tagName, text: target.textContent?.trim().slice(0, 50),
					row: target.closest('[data-gfw-row]')?.dataset.gfwRow,
					action: target.dataset?.gfwRowAction, x: event.clientX, y: event.clientY,
					scroll: scrollY, busy: root?.querySelector('#gfw-form')?.getAttribute('aria-busy'),
					live: root?.dataset.gfwLiveState, instance: root?.dataset.gfwInstance,
					menus: Array.from(document.querySelectorAll('[data-gfw-row-menu][open]')).map(menu => menu.dataset.gfwRowMenu)});
				if (window.__collectionInteractions.length > 80) window.__collectionInteractions.shift();
			}, true);
		}
	})()`)
}

func runCollectionInteractions(t *testing.T, service *notes.Service, userContext context.Context, check func(...chromedp.Action[chromedp.Void])) {
	t.Helper()
	var selected []string
	check(chromedp.Click(chromedp.CSS(`[data-gfw-selection-toggle]`)), keep(chromedp.Evaluate[[]string](`Array.from(document.querySelectorAll('[data-gfw-select]')).slice(0, 2).map(control => control.dataset.gfwSelect)`), &selected))
	mustErrIf(t, len(selected) != 2, "need two selectable rows, got %v", selected)
	rowSelector := `[data-gfw-row="` + selected[0] + `"]`
	rowPresent := fmt.Sprintf(`!!document.querySelector(%s)`, mustJSON(rowSelector))
	check(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
		%s.forEach(identifier => document.querySelector('[data-gfw-select="' + identifier + '"]').click());
	})()`, mustJSON(selected))))
	check(chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 2`),
		clickMobileAction("Archive selected"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-choice="cancel"]`)),
		chromedp.Evaluate[chromedp.Void](`window.__collectionBeforeCancel = document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="cancel"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void](`window.__collectionBeforeCancel !== document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 2`))
	for _, identifier := range selected {
		note, err := service.Get(userContext, identifier)
		mustErrIf(t, err != nil || note.Archived, "cancel changed note %s: %+v, %v", identifier, note, err)
	}
	check(clickMobileAction("Archive selected"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-choice="apply"]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="apply"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void]("!"+rowPresent), clickMobileAction("Undo last change (30 seconds)"), chromedp.Poll[chromedp.Void](rowPresent))
	for _, identifier := range selected {
		note, err := service.Get(userContext, identifier)
		mustErrIf(t, err != nil || note.Archived, "undo did not restore note %s: %+v, %v", identifier, note, err)
	}
	check(chromedp.Click(chromedp.CSS(`[data-gfw-select="`+selected[0]+`"]`)), setMobileFilter("view", "trash"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-filter="view"]').value === 'trash' && !document.querySelector('[data-gfw-select]')`),
		setMobileFilter("view", "active"), chromedp.Poll[chromedp.Void](rowPresent),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-select]:checked')`))
	check(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.querySelector(%s).scrollIntoView({block: 'center'})`, mustJSON(rowSelector))),
		chromedp.Click(chromedp.CSS(rowSelector+` summary`)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`(() => {const menu=document.querySelector(%s + ' details[open] > div');if(!menu)return false;const rect=menu.getBoundingClientRect();return rect.left>=8 && rect.right<=innerWidth-8 && rect.bottom<=document.querySelector('[aria-label="App tabs"]').getBoundingClientRect().top;})()`, mustJSON(rowSelector))),
		chromedp.Click(chromedp.CSS(rowSelector+` [data-gfw-row-action="pin"]`)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelector(%s)?.textContent.includes('Pinned')`, mustJSON(rowSelector))))
	check(componentTouchSwipe(rowSelector, "right"), chromedp.Poll[chromedp.Void](fmt.Sprintf(`!document.querySelector(%s)?.textContent.includes('Pinned')`, mustJSON(rowSelector))))
	check(componentTouchSwipe(rowSelector, "left"), chromedp.Poll[chromedp.Void](fmt.Sprintf(`!!document.querySelector(%s)?.querySelector('details[open]')`, mustJSON(rowSelector))),
		chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
			const content = document.querySelector(%s).querySelector('.gfw-row-content');
			if (getComputedStyle(content).transform !== 'none') throw new Error('Open row actions must not move while accepting taps');
		})()`, mustJSON(rowSelector))),
		chromedp.Click(chromedp.CSS(rowSelector+` summary`)))
	check(componentTouchSwipe(rowSelector, "up"),
		chromedp.Evaluate[chromedp.Void](`new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))`, chromedp.EvalAwaitPromise),
		waitForComponentPath("/notes"),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`!document.querySelector(%s)?.querySelector('details[open]')`, mustJSON(rowSelector))))
	note, err := service.Get(userContext, selected[0])
	mustErrIf(t, err != nil || note.Pinned || note.Archived || note.Trashed, "menu/vertical gestures mutated the note: %+v, %v", note, err)
}

func setMobileFilter(key, value string) chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`(() => {
		const control = document.querySelector('[data-gfw-filter="' + %s + '"]');
		control.value = %s;
		control.dispatchEvent(new Event('change', {bubbles: true}));
	})()`, mustJSON(key), mustJSON(value)))
}

func componentTouchSwipe(selector, direction string) chromedp.Action[chromedp.Void] {
	type swipeBounds struct {
		Left, Top, Width, Height, StartX, RightX float64
	}
	var bounds swipeBounds
	return chromedp.Steps(
		chromedp.ScrollIntoView(chromedp.CSS(selector)),
		keep(chromedp.Evaluate[swipeBounds](fmt.Sprintf(`(() => { const row = document.querySelector(%s); const rect = row.getBoundingClientRect(); const link = row.querySelector('a.gfm-row').getBoundingClientRect(); return {Left: rect.left, Top: link.top, Width: rect.width, Height: link.height, StartX: link.left + 4, RightX: link.right - 4}; })()`, mustJSON(selector))), &bounds),
		chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
			startX, startY := bounds.StartX, bounds.Top+bounds.Height/2
			if direction == "left" {
				startX = bounds.RightX
			}
			if _, err := cdp.Call(ctx, tab, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventTypeTouchStart, TouchPoints: []*input.TouchPoint{{X: startX, Y: startY}}}); err != nil {
				return err
			}
			for step := 1; step <= 8; step++ {
				endX, endY := startX, startY
				switch direction {
				case "right":
					endX += (bounds.Left + bounds.Width - 5 - startX) * float64(step) / 8
				case "left":
					endX += (bounds.Left + 5 - startX) * float64(step) / 8
				default:
					endY -= 80 * float64(step) / 8
				}
				if _, err := cdp.Call(ctx, tab, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventTypeTouchMove, TouchPoints: []*input.TouchPoint{{X: endX, Y: endY}}}); err != nil {
					return err
				}
			}
			_, err := cdp.Call(ctx, tab, input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: input.DispatchTouchEventTypeTouchEnd, TouchPoints: []*input.TouchPoint{}})
			return err
		}),
	)
}

func waitForComponentPath(route string) chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](fmt.Sprintf(`(() => {
		const screen = document.querySelector('[data-gfw-config]');
		return screen && JSON.parse(screen.dataset.gfwConfig).route.split('?')[0] === %s;
	})()`, mustJSON(strings.Split(route, "?")[0])), chromedp.WithPollingTimeout(10*time.Second))
}

func TestGalleryWebView(t *testing.T) {
	t.Parallel()
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { t.Parallel(); runGallery(t, platform) })
	}
}

func runGallery(t *testing.T, platform mobileui.Platform) {
	recorder := devtrace.NewRecorder(devtrace.MaxSize)
	host, renderer, err := galleryweb.Build(t.TempDir(), platform, nativeui.RuntimeOptions{Observer: recorder.Observe})
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	session, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Timeout: 3 * time.Minute})
	mustErr(t, err)
	defer session.Close()
	ctx := session.Context()
	screen := func(path string) chromedp.Action[chromedp.Void] {
		return chromedp.Steps(chromedp.Navigate(origin+path), waitForPath(strings.SplitN(path, "?", 2)[0], 10*time.Second), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen]`)))
	}
	bodyHas := func(text string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](`document.body.innerText.includes(`+string(mustJSON(text))+`)`, chromedp.WithPollingTimeout(10*time.Second))
	}
	run := func(name string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := chromedp.Do(ctx, actions...); err != nil {
			var body, location, status string
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location),
				keep(chromedp.Evaluate[string](`Array.from(document.querySelectorAll('[data-gfw-status],[data-gfw-field-error]')).map(e => e.outerHTML).join('\n')`), &status))
			var trace []string
			for _, event := range recorder.Events() {
				trace = append(trace, devtrace.Format(event))
			}
			t.Fatalf("%s/%s: %v\n%s\n%s\nstatus: %s\ntrace:\n%s\nerrors: %v", platform, name, err, location, body, status, strings.Join(trace[max(0, len(trace)-8):], "\n"), session.Errors())
		}
	}
	run("unknown save", screen(gallery.Root), chromedp.Click(chromedp.CSS(`[data-gfw-row="unknown"] a`)), chromedp.WaitVisible(chromedp.CSS(`[name="text"]`)),
		setMobileField(`[name="text"]`, "Unsaved demo text"), bodyHas("Unsaved changes"),
		clickMobileAction("Save"), bodyHas("The save outcome is unknown"), clickMobileAction("Reset demo"),
		presentationClosed(), waitForPath(gallery.Root, 10*time.Second), bodyHas("Demo reset. Nothing was saved."))
	app, err := gallery.New()
	mustErr(t, err)
	for _, root := range []string{gallery.Root, "/lists", "/feedback", "/device"} {
		run("tab "+root, screen(root))
		rendered, err := app.Render(context.Background(), root, nil)
		mustErr(t, err)
		for _, row := range rendered.List.Rows {
			if row.Destination == "/device/protected" {
				continue
			}
			run("row "+row.Destination, screen(row.Destination))
		}
	}
	run("validation", screen("/gallery/fields"), setMobileField(`[name="name"]`, " "), chromedp.Click(chromedp.CSS(`[data-gfw-header-menu] summary`)), clickMobileAction("Validate"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-field-error="name"]').innerText === "Required."`, chromedp.WithPollingTimeout(10*time.Second)))
	run("save fields", setMobileField(`[name="name"]`, "Ada"), clickMobileAction("Save"), bodyHas("Saved in memory."))
	run("protected refuses", chromedp.Navigate(origin+"/device/protected"), bodyHas("privacy/v1"))
	run("number field saves", screen("/gallery/number"), setMobileField(`[name="offset"]`, "2.5"), clickMobileAction("Save"), bodyHas("Offset saved in memory."))
	run("progress advances", screen("/gallery/progress"), bodyHas("0 of 4 (0%)"), clickMobileAction("Advance"), bodyHas("1 of 4 (25%)"))
	run("rich text switches", screen("/gallery/rich-text"), bodyHas("10 a.m. to 4 p.m."), clickMobileAction("Switch hours"), bodyHas("Noon to 6 p.m."))
	run("secure text submits", screen("/gallery/secure-text"), setMobileField(`[name="sample"]`, "blue kite"), clickMobileAction("Submit"), bodyHas("Sample received."))
	run("slider saves", screen("/gallery/slider"), clickMobileAction("Save"), bodyHas("Gain saved in memory."))
	run("list reorder", screen("/lists/reorder"), bodyHas("Plan the route"), bodyHas("Move up"), bodyHas("Move down"))
	run("sectioned list", screen("/lists/sections"),
		chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('.gfm-section-heading')).map(e => e.textContent.trim()).join('|') === 'To do|Done'`, chromedp.WithPollingTimeout(10*time.Second)),
		bodyHas("Send agenda"), bodyHas("Book venue"))
	run("capability matrix", screen("/device/capabilities"), bodyHas("webview"), bodyHas("Protocol 1"), bodyHas("Privacy"), bodyHas(gallery.MatrixFooter),
		chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll(".gfw-section-heading")).map(e => e.textContent).join("|") === "Renderer & Protocol|Status Summary|UI & Controls|Files & Media|Device Services"`, chromedp.WithPollingTimeout(10*time.Second)))
	run("capability search", setMobileField("#gfw-search", "camera/v1"), chromedp.Click(chromedp.CSS(`[data-gfw-search] button`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll("[data-gfw-row]").length === 1`, chromedp.WithPollingTimeout(10*time.Second)),
		chromedp.Click(chromedp.CSS(`[data-gfw-row="camera-v1"] a`)), bodyHas("camera/v1"), bodyHas("Unavailable"))
	run("row action", screen("/lists/browse"), bodyHas("Row 01"), bodyHas("20 rows shown"))
	run("live bump", screen("/lists/live"), clickMobileAction("Add"), bodyHas("Update 1"))
	for _, kind := range gallery.PresentationKinds {
		close := clickMobileAction("Cancel")
		switch kind {
		case "alert":
			close = clickMobileAction("OK")
		case "dialog":
			close = clickMobileAction("Not now")
		case "sheet":
			close = clickMobileAction("Close")
		}
		run("presentation "+kind, screen("/feedback/present/"+kind), clickMobileAction("Show"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)), close, presentationClosed())
	}
	run("menu choice", screen("/feedback/present/menu"), clickMobileAction("Show"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-choice="unavailable"]').disabled`), clickMobileAction("First option"), presentationClosed(), bodyHas("You chose first."))
	run("announcement", screen("/feedback/effects/announcement"), clickMobileAction("Run"), bodyHas("This sentence came from Go."))
	run("push and pop", screen("/feedback/navigation"), clickMobileAction("Push"), waitForPath("/feedback/navigation/pushed", 10*time.Second), clickMobileAction("Pop"), waitForPath("/feedback/navigation", 10*time.Second))
	directory := shotsDir(t)
	for _, shot := range []struct{ path, name string }{{"/gallery/fields", "fields"}, {"/device/capabilities", "capabilities"}, {"/feedback/images", "images"}} {
		run("screenshot "+shot.name, screen(shot.path))
		mustErr(t, session.Screenshot(filepath.Join(directory, fmt.Sprintf("gallery-%s-%s.png", platform, shot.name))))
	}
	dark, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Dark: true, Timeout: time.Minute})
	mustErr(t, err)
	mustErr(t, chromedp.Do(dark.Context(), chromedp.Navigate(origin+"/gallery/fields"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen]`))))
	mustErr(t, dark.Screenshot(filepath.Join(directory, fmt.Sprintf("gallery-%s-fields-dark.png", platform))))
	dark.Close()
	kinds := map[string]bool{}
	for _, event := range recorder.Events() {
		kinds[event.Kind] = true
	}
	for _, kind := range []string{"hello", "open", "action", "complete", "respond"} {
		mustErrLogIf(t, !kinds[kind], "trace has no %s event: %v", kind, kinds)
	}
	if snapshot := renderer.Runtime().Inspect(); len(snapshot.Connections) == 0 || len(snapshot.Sessions) == 0 {
		t.Errorf("Inspect saw no live state: %+v", snapshot)
	}
	for _, message := range session.Errors() {
		mustErrLogIf(t, !strings.Contains(message, "privacy/v1"), "renderer error: %s", message)
	}
}

func TestNotesBehaviorShowcaseWebView(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runNotesBehaviorShowcase(t, platform) })
	}
}

func runNotesBehaviorShowcase(t *testing.T, platform mobileui.Platform) {
	_, _, host := screensHost(t, platform)
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	mustErr(t, chromedp.Do(ctx, chromedp.Navigate(origin+"/"), clickMobileAction("Behaviors"), waitForPath("/behaviors", 10*time.Second), chromedp.WaitVisible(chromedp.CSS(`a[href="/behaviors/alert"]`))))
	for _, example := range []struct{ name, label string }{{"alert", "alert"}, {"confirmation", "confirmation"}, {"menu", "action menu"}, {"dialog", "dialog"}, {"sheet", "bottom sheet"}, {"selection", "single selection"}, {"multiple", "multiple selection"}} {
		actions := []chromedp.Action[chromedp.Void]{
			chromedp.Navigate(origin + "/behaviors/" + example.name),
			chromedp.Evaluate[chromedp.Void](`window.__showcaseMarker = 'same-document'`),
			clickMobileAction("Show " + example.label),
			chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)),
			chromedp.Poll[chromedp.Void](`!!document.activeElement?.closest('[data-gfw-presentation]')`),
		}
		switch example.name {
		case "alert":
			actions = append(actions, clickMobileAction("Got it"))
		case "confirmation":
			actions = append(actions, clickMobileAction("Cancel"), presentationClosed(), clickMobileAction("Show confirmation"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)), clickMobileAction("Reset example"), presentationClosed(), chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Example reset confirmed')`))
		case "menu":
			actions = append(actions, chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-choice="unavailable"]').disabled`), clickMobileAction("Reset example"), chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-presentation]')?.innerText.includes('Reset this example?')`), clickMobileAction("Cancel"))
		case "dialog":
			actions = append(actions, chromedp.KeyEvent("\u001b"), chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-presentation]')`), clickMobileAction("Cancel"))
		case "sheet":
			actions = append(actions, chromedp.KeyEvent("\u001b"))
		case "selection":
			actions = append(actions, chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-option="shared"]').disabled`), chromedp.Click(chromedp.CSS(`[data-gfw-option="title"]`)), clickMobileAction("Apply"), waitForPath("/notes", 10*time.Second), chromedp.Poll[chromedp.Void](`location.search.includes('order=title')`))
		case "multiple":
			actions = append(actions, chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-option="shared"]').disabled`), clickMobileAction("Apply"),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-presentation-status]')?.innerText.includes('required number')`),
				chromedp.Click(chromedp.CSS(`[data-gfw-option="ideas"]`)),
				chromedp.Click(chromedp.CSS(`[data-gfw-option="work"]`)),
				chromedp.Click(chromedp.CSS(`[data-gfw-option="personal"]`)),
				clickMobileAction("Apply"), presentationClosed(),
				chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Selected tags: ideas, work, personal')`))
		}
		actions = append(actions, presentationClosed(), chromedp.Poll[chromedp.Void](`window.__showcaseMarker === 'same-document'`))
		if err := chromedp.Do(ctx, actions...); err != nil {
			var body, location string
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location))
			t.Fatalf("%s/%s: %v\n%s\n%s", platform, example.name, err, location, body)
		}
	}
	var pixels []byte
	mustErr(t, chromedp.Do(ctx, chromedp.Navigate(origin+"/behaviors/multiple"), clickMobileAction("Show multiple selection"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)), keep(chromedp.CaptureScreenshot(), &pixels)))
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), fmt.Sprintf("%s-behavior-selection.png", platform)), pixels, 0o600))
	if err := chromedp.Do(ctx,
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "dark"}}}),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`(() => { const dialog = document.querySelector('[data-gfw-presentation]'); return dialog.scrollWidth <= dialog.clientWidth + 1 && parseFloat(getComputedStyle(dialog).getPropertyValue('--gfm-target')) >= `+fmt.Sprint(map[mobileui.Platform]int{mobileui.IOS: 44, mobileui.Android: 48}[platform])+`; })()`)); err != nil {
		var metrics any
		_ = chromedp.Do(ctx, keep(chromedp.Evaluate[any](`(() => { const dialog = document.querySelector('[data-gfw-presentation]'); return {width: dialog.clientWidth, scrollWidth: dialog.scrollWidth, target: getComputedStyle(dialog).getPropertyValue('--gfm-target')}; })()`), &metrics))
		t.Fatalf("%s large-text presentation: %v; metrics: %v", platform, err, metrics)
	}
	if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`[data-gfw-choice="cancel"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void](`document.activeElement?.matches('button[form="gfw-form"][value="show"]')`)); err != nil {
		var focused string
		_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`document.activeElement?.outerHTML`), &focused))
		t.Fatalf("%s dismissal and focus restoration: %v; focused: %s", platform, err, focused)
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrLogIf(t, len(traffic.errs) != 0, "renderer errors: %v", traffic.errs)
}

func presentationClosed() chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-presentation]')`)
}

// boardTouch sends one finger through CDP, so Chromium runs its real touch,
// pointer, scroll and click pipeline.
type boardTouch struct {
	t   *testing.T
	ctx context.Context
}

func (touch boardTouch) send(kind input.DispatchTouchEventType, points ...*input.TouchPoint) {
	touch.t.Helper()
	if points == nil {
		points = []*input.TouchPoint{}
	}
	mustErr(touch.t, chromedp.Do(touch.ctx, command(input.DispatchTouchEvent, input.DispatchTouchEventParams{Type: kind, TouchPoints: points})))
}

func (touch boardTouch) down(x, y float64) {
	touch.send(input.DispatchTouchEventTypeTouchStart, &input.TouchPoint{X: x, Y: y})
}
func (touch boardTouch) up() { touch.send(input.DispatchTouchEventTypeTouchEnd) }

// move slides the finger to x, y in small steps, a frame apart.
func (touch boardTouch) move(fromX, fromY, x, y float64) {
	touch.t.Helper()
	const steps = 8
	for step := 1; step <= steps; step++ {
		touch.send(input.DispatchTouchEventTypeTouchMove, &input.TouchPoint{X: fromX + (x-fromX)*float64(step)/steps, Y: fromY + (y-fromY)*float64(step)/steps})
		time.Sleep(16 * time.Millisecond)
	}
}

// galleryPhone opens the gallery in a phone-sized Chromium with touch input
// and returns helpers that read the page.
type galleryPhone struct {
	t        *testing.T
	ctx      context.Context
	session  *browsersim.Session
	recorder *devtrace.Recorder
	shots    string
}

func openGalleryPhone(t *testing.T) *galleryPhone {
	t.Helper()
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	recorder := devtrace.NewRecorder(devtrace.MaxSize)
	host, _, err := galleryweb.Build(t.TempDir(), mobileui.IOS, nativeui.RuntimeOptions{Observer: recorder.Observe})
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	session, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: mobileui.IOS, Headless: true, Timeout: 3 * time.Minute})
	mustErr(t, err)
	t.Cleanup(session.Close)
	return &galleryPhone{t: t, ctx: session.Context(), session: session, recorder: recorder, shots: shotsDir(t)}
}

func (phone *galleryPhone) shot(name string) {
	phone.t.Helper()
	mustErr(phone.t, phone.session.Screenshot(filepath.Join(phone.shots, name+".png")))
}

func (phone *galleryPhone) eval(expression string, out any) {
	phone.t.Helper()
	raw, err := chromedp.Run(phone.ctx, chromedp.Evaluate[json.RawMessage](expression))
	mustErrf(phone.t, err, "evaluate %s", expression)
	if out != nil {
		mustErrf(phone.t, json.Unmarshal(raw, out), "decode %s from %s", expression, raw)
	}
}

func (phone *galleryPhone) poll(what, expression string) {
	phone.t.Helper()
	if err := chromedp.Do(phone.ctx, chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(8*time.Second))); err != nil {
		var body string
		_ = chromedp.Do(phone.ctx, keep(chromedp.Text(chromedp.CSS("body")), &body))
		phone.shot("failed")
		phone.t.Fatalf("%s: %v\nerrors: %v\n%s", what, err, phone.session.Errors(), body[:min(len(body), 600)])
	}
}

func (phone *galleryPhone) open(path, ready string) {
	phone.t.Helper()
	mustErr(phone.t, chromedp.Do(phone.ctx, chromedp.Navigate(origin+path), waitForPath(path, 10*time.Second), chromedp.WaitVisible(chromedp.CSS(ready))))
}

// calls counts the runs of one action on one route.
func (phone *galleryPhone) calls(route, action string) int {
	count := 0
	for _, event := range phone.recorder.Events() {
		if event.Kind == "action" && event.Route == route && event.Action == action {
			count++
		}
	}
	return count
}

type pageBox struct{ X, Y, W, H float64 }

func (phone *galleryPhone) rect(selector string) pageBox {
	phone.t.Helper()
	var found pageBox
	phone.eval(fmt.Sprintf(`(() => { const r = document.querySelector(%s).getBoundingClientRect(); return {X: r.left, Y: r.top, W: r.width, H: r.height}; })()`, mustJSON(selector)), &found)
	return found
}

func TestGalleryBoardWebView(t *testing.T) {
	t.Parallel()
	phone := openGalleryPhone(t)
	ctx, session := phone.ctx, phone.session
	shot := func(name string) { t.Helper(); phone.shot("board-" + name) }
	eval, poll, rect := phone.eval, phone.poll, phone.rect
	card := func(id string) string { return `[data-gfw-vid="card-` + id + `"]` }
	order := func(column string) string {
		t.Helper()
		var ids string
		eval(fmt.Sprintf(`Array.from(document.querySelectorAll('[data-gfw-vid="cards-%s"] > [data-gfw-draggable]')).map(el => el.dataset.gfwDraggable).join(' ')`, column), &ids)
		return ids
	}
	moves := func() int { return phone.calls("/lists/board", "move") }
	finger := boardTouch{t: t, ctx: ctx}
	mustErr(t, chromedp.Do(ctx, chromedp.Navigate(origin+"/lists/board"), waitForPath("/lists/board", 10*time.Second), chromedp.WaitVisible(chromedp.CSS(card("t01")))))
	shot("open")
	// A picture that finished loading before the page's scripts ran is shown, not left as its placeholder.
	poll("the picture is shown after a full page load", `(() => { const box = document.querySelector('[data-gfw-vid="board-mark"]'); const img = box?.querySelector('img'); return !!img && img.complete && box.getAttribute('data-gfw-image-state') === 'loaded' && getComputedStyle(img).opacity === '1'; })()`)
	// A sideways scroll keeps its columns at their own width and scrolls.
	var columns struct{ Width, Scroll, Client float64 }
	eval(`(() => { const row = document.querySelector('[data-gfw-vid="board-columns"]'); return {Width: document.querySelector('[data-gfw-vid="column-doing"]').getBoundingClientRect().width, Scroll: row.scrollWidth, Client: row.clientWidth}; })()`, &columns)
	mustErrIf(t, columns.Width != 232 || columns.Scroll < 4*232 || columns.Scroll <= columns.Client, "columns were squeezed instead of scrolling: %+v", columns)
	scroll := func() (page, columns float64) {
		t.Helper()
		var got struct{ Page, Columns float64 }
		eval(`({Page: document.scrollingElement.scrollTop + document.querySelector('[data-gfw-vid="board-page"]').scrollTop, Columns: document.querySelector('[data-gfw-vid="board-columns"]').scrollLeft})`, &got)
		return got.Page, got.Columns
	}
	lifted := `!!document.querySelector('[data-gfw-drag-ghost]')`
	settle := func() {
		t.Helper()
		poll("drag state cleared", `!document.querySelector('[data-gfw-drag-ghost]') && !document.querySelector('[data-gfw-drop-line]') && !document.querySelector('[data-gfw-drag-source]')`)
		poll("action finished", `!document.querySelector('[data-gfw-screen]').hasAttribute('aria-busy') && !/Working/.test(document.querySelector('[data-gfw-status]')?.textContent || '')`)
	}
	center := func(selector string) (float64, float64) {
		t.Helper()
		found := rect(selector)
		return found.X + found.W/2, found.Y + found.H/2
	}
	// hold presses a card until it lifts and returns where the finger is.
	hold := func(id string) (float64, float64) {
		t.Helper()
		x, y := center(card(id))
		finger.down(x, y)
		poll("card "+id+" lifted", lifted)
		return x, y
	}

	// Before the lift a card scrolls both ways and opens on a tap.
	x, y := center(card("t03"))
	finger.down(x, y)
	finger.move(x, y, x, y-220)
	finger.up()
	poll("the page scrolled under a card", `document.scrollingElement.scrollTop + document.querySelector('[data-gfw-vid="board-page"]').scrollTop > 100`)
	// A tap during a fling only stops it. Wait for scrolling to finish
	// before resetting the board and measuring the tap target.
	eval(`(() => {
		const row = document.querySelector('[data-gfw-vid="board-columns"]');
		row.addEventListener('scrollend', () => window.boardScrollEnded = true, { once: true });
		return true;
	})()`, nil)
	x, y = center(card("t04"))
	finger.down(x, y)
	finger.move(x, y, x-180, y)
	finger.up()
	poll("the columns scrolled under a card", `document.querySelector('[data-gfw-vid="board-columns"]').scrollLeft > 80`)
	if moves() != 0 || order("todo")[:11] != "t01 t02 t03" {
		t.Fatalf("scrolling moved a card: %d moves, %s", moves(), order("todo"))
	}
	var dragState bool
	eval(lifted, &dragState)
	mustErrIf(t, dragState, "a scroll lifted a card")
	poll("the horizontal fling finished", `window.boardScrollEnded === true`)
	eval(`(document.scrollingElement.scrollTop = 0, document.querySelector('[data-gfw-vid="board-page"]').scrollTop = 0, document.querySelector('[data-gfw-vid="board-columns"]').scrollLeft = 0, true)`, nil)
	x, y = center(card("t02"))
	finger.down(x, y)
	time.Sleep(60 * time.Millisecond)
	finger.up()
	if err := chromedp.Do(ctx, waitForPath("/lists/board/cards/t02", 10*time.Second)); err != nil {
		var body string
		_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body))
		t.Fatalf("a tap did not open the card: %v\nerrors: %v\n%s", err, session.Errors(), body[:min(len(body), 300)])
	}
	mustErr(t, chromedp.Do(ctx, chromedp.Navigate(origin+"/lists/board"), waitForPath("/lists/board", 10*time.Second), chromedp.WaitVisible(chromedp.CSS(card("t01")))))

	// A held card lifts, shows where it would land, and lands there.
	x, y = hold("t01")
	shot("lifted")
	third := rect(card("t03"))
	finger.move(x, y, x+6, third.Y+third.H-6)
	poll("insertion line after the third card", `document.querySelector('[data-gfw-drop-line]')?.getAttribute('data-gfw-drop-line') === 'card-t04'`)
	shot("line")
	finger.up()
	settle()
	if got := order("todo"); !strings.HasPrefix(got, "t02 t03 t01 t04") || moves() != 1 {
		t.Fatalf("after the first drop: %s, %d moves", got, moves())
	}
	shot("dropped")

	// Dropping a card where it is sends nothing.
	x, y = hold("t03")
	finger.move(x, y, x+4, y+10)
	finger.up()
	settle()
	if got := order("todo"); !strings.HasPrefix(got, "t02 t03 t01 t04") || moves() != 1 {
		t.Fatalf("a drop in place changed the board: %s, %d moves", got, moves())
	}

	// Held at the right edge the columns scroll; an empty column takes the card.
	x, y = hold("t02")
	finger.move(x, y, 380, y+40)
	poll("columns scrolled to the right edge", `(() => {
		const row = document.querySelector('[data-gfw-vid="board-columns"]');
		return row.scrollLeft > 200 && row.scrollLeft + row.clientWidth >= row.scrollWidth - 1;
	})()`)
	shot("edge-right")
	finger.move(380, y+40, 200, y+60)
	board := rect(`[data-gfw-vid="board-columns"]`)
	review := rect(`[data-gfw-vid="column-review"]`)
	left, right := max(board.X, review.X), min(board.X+board.W, review.X+review.W)
	mustErrIf(t, left >= right, "review column outside the board: %+v in %+v", review, board)
	finger.move(200, y+60, (left+right)/2, review.Y+140)
	poll("line in the empty column", `!!document.querySelector('[data-gfw-drop-line]')`)
	shot("empty-column")
	finger.up()
	settle()
	if order("review") != "t02" || moves() != 2 {
		t.Fatalf("empty column drop: review=%q moves=%d", order("review"), moves())
	}

	// Held at the bottom edge the page scrolls and stops at its end.
	eval(`(document.querySelector('[data-gfw-vid="board-columns"]').scrollLeft = 0, true)`, nil)
	x, y = hold("t03")
	finger.move(x, y, x+10, 836)
	poll("page scrolled at the bottom edge", `document.scrollingElement.scrollTop + document.querySelector('[data-gfw-vid="board-page"]').scrollTop > 300`)
	shot("edge-bottom")
	before, _ := scroll()
	finger.move(x+10, 836, x+10, 400)
	time.Sleep(200 * time.Millisecond)
	after, _ := scroll()
	time.Sleep(200 * time.Millisecond)
	later, _ := scroll()
	mustErrIf(t, later != after || after < before, "the page kept scrolling away from the edge: %v %v %v", before, after, later)
	// A second finger cancels the drag: the card stays where it was.
	first, second := 0.0, 1.0
	finger.send(input.DispatchTouchEventTypeTouchStart, &input.TouchPoint{X: x + 10, Y: 400, ID: &first}, &input.TouchPoint{X: 300, Y: 500, ID: &second})
	finger.up()
	settle()
	if got := order("todo"); !strings.HasPrefix(got, "t03 t01 t04") || moves() != 2 {
		t.Fatalf("a second finger did not cancel: %s, %d moves", got, moves())
	}

	// A refused move goes back with the message.
	eval(`(document.scrollingElement.scrollTop = 0, document.querySelector('[data-gfw-vid="board-page"]').scrollTop = 0, true)`, nil)
	mustErr(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(`[data-gfw-view-switch]`))))
	poll("switch on", `document.querySelector('[data-gfw-view-switch]').checked === true || document.querySelector('[data-gfw-view-switch]').getAttribute('aria-checked') === 'true'`)
	settle()
	x, y = hold("t03")
	fourth := rect(card("t04"))
	finger.move(x, y, x+6, fourth.Y+fourth.H-6)
	finger.up()
	poll("refusal message", `document.body.innerText.includes('That move was refused. The card is back where it was.')`)
	settle()
	if got := order("todo"); !strings.HasPrefix(got, "t03 t01 t04") {
		t.Fatalf("a refused move stayed: %s", got)
	}
	shot("refused")
	mustErrIf(t, len(session.Errors()) != 0, "browser errors: %v", session.Errors())
}

func TestGalleryReadingPlaceWebView(t *testing.T) {
	t.Parallel()
	phone := openGalleryPhone(t)
	eval, poll, rect := phone.eval, phone.poll, phone.rect
	row := func(number int) string { return fmt.Sprintf(`[data-gfw-row="entry-%d"]`, number) }
	top := func(selector string) float64 { t.Helper(); return rect(selector).Y }
	scrollTop := `document.scrollingElement.scrollTop`
	idle := func() {
		t.Helper()
		poll("screen idle", `!!document.querySelector('[data-gfw-screen]') && !/Working/.test(document.querySelector('[data-gfw-status]')?.textContent || '')`)
	}

	// The list opens with entry 100 in the middle, tinted, and loads nothing yet.
	phone.open("/lists/history", row(100))
	poll("entry 100 centered", fmt.Sprintf(`(() => { const r = document.querySelector(%s).getBoundingClientRect(); return Math.abs((r.top + r.bottom) / 2 - (60 + innerHeight) / 2) < 40; })()`, mustJSON(row(100))))
	poll("entry 100 highlighted", fmt.Sprintf(`document.querySelector(%s).hasAttribute('data-gfw-scroll-highlight')`, mustJSON(row(100))))
	phone.shot("history-open")
	mustErrIf(t, phone.calls("/lists/history", "earlier") != 0, "opening away from the top loaded an earlier page")

	// Near the top the earlier page loads once, and the rows on screen stay put.
	eval(`(document.scrollingElement.scrollTop = 40, true)`, nil)
	before := top(row(82))
	poll("earlier page loaded", fmt.Sprintf(`!!document.querySelector(%s)`, mustJSON(row(61))))
	idle()
	after := top(row(82))
	mustErrIf(t, before != after, "rows moved when earlier rows arrived: %v then %v", before, after)
	var offset float64
	eval(scrollTop, &offset)
	mustErrIf(t, offset < 500, "the page did not keep its place: scrollTop %v", offset)
	mustErrIf(t, phone.calls("/lists/history", "earlier") != 1, "earlier ran %d times for one page", phone.calls("/lists/history", "earlier"))
	// The same ScrollTo on that refresh did not pull the reader back to entry 100.
	mustErrIf(t, top(row(100)) < 844, "the refresh scrolled back to entry 100")
	// Scrolling around away from the top asks for nothing more.
	eval(`(document.scrollingElement.scrollTop += 300, true)`, nil)
	time.Sleep(300 * time.Millisecond)
	mustErrIf(t, phone.calls("/lists/history", "earlier") != 1, "earlier ran again away from the top")
	phone.shot("history-earlier")

	// A new ScrollTo value scrolls again: entry 110 lands under the bar.
	mustErr(t, chromedp.Do(phone.ctx, clickMobileAction("Go to entry 110")))
	poll("entry 110 at the top", fmt.Sprintf(`(() => { const r = document.querySelector(%s).getBoundingClientRect(); const bar = document.querySelector('.gfm-nav').getBoundingClientRect().bottom; return Math.abs(r.top - bar) < 3 && document.querySelector(%s).hasAttribute('data-gfw-scroll-highlight'); })()`, mustJSON(row(110)), mustJSON(row(110))))
	phone.shot("history-jump")

	// The thread opens at its newest message and follows a sent one.
	message := func(number int) string { return fmt.Sprintf(`[data-gfw-vid="message-%d"]`, number) }
	atEnd := `(() => { const s = document.querySelector('[data-gfw-vid="thread-messages"]'); const page = document.scrollingElement; return (s.scrollHeight - s.clientHeight - s.scrollTop < 4) && (page.scrollHeight - innerHeight - page.scrollTop < 4); })()`
	phone.open("/lists/thread", message(60))
	poll("thread opens at the end", atEnd)
	mustErrIf(t, phone.calls("/lists/thread", "earlier") != 0, "the thread loaded older messages at the end")
	mustErr(t, chromedp.Do(phone.ctx, setMobileField(`[data-gfw-composer-input]`, "Hello"), chromedp.Click(chromedp.CSS(`[data-gfw-composer] [type="submit"]`))))
	poll("sent message shown", fmt.Sprintf(`!!document.querySelector(%s)`, mustJSON(message(61))))
	poll("thread follows the new message", atEnd)
	phone.shot("thread-end")

	// Scrolled to the top, older messages load and the visible ones stay put.
	eval(`(document.scrollingElement.scrollTop = 0, document.querySelector('[data-gfw-vid="thread-messages"]').scrollTop = 0, true)`, nil)
	before = top(message(41))
	poll("older messages loaded", fmt.Sprintf(`!!document.querySelector(%s)`, mustJSON(message(21))))
	idle()
	after = top(message(41))
	// Chromium rounds a scroll offset to a whole pixel and these rows have fractional heights.
	mustErrIf(t, math.Abs(before-after) >= 1, "messages moved when older ones arrived: %v then %v", before, after)
	mustErrIf(t, phone.calls("/lists/thread", "earlier") != 1, "earlier ran %d times for one page", phone.calls("/lists/thread", "earlier"))
	phone.shot("thread-earlier")

	// A reader in history stays there when a message is sent; Find scrolls to a message.
	mustErr(t, chromedp.Do(phone.ctx, clickMobileAction("Find message 45")))
	poll("message 45 centered", fmt.Sprintf(`(() => { const el = document.querySelector(%s); const r = el.getBoundingClientRect(); return el.hasAttribute('data-gfw-scroll-highlight') && r.top > 200 && r.bottom < 700; })()`, mustJSON(message(45))))
	time.Sleep(250 * time.Millisecond)
	var tinted bool
	eval(fmt.Sprintf(`document.querySelector(%s).hasAttribute('data-gfw-scroll-highlight')`, mustJSON(message(45))), &tinted)
	mustErrIf(t, !tinted, "the tint was lost when the view was reconciled")
	phone.shot("thread-find")
	poll("the tint ends", `!document.querySelector('[data-gfw-scroll-highlight]')`)
	mustErrIf(t, len(phone.session.Errors()) != 0, "browser errors: %v", phone.session.Errors())
}
