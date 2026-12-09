package simtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestMobileComponentsWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runMobileComponents(t, platform) })
	}
}

func runMobileComponents(t *testing.T, platform mobileui.Platform) {
	app, directory, host := screensHost(t, platform)
	user, err := localapp.LoadOrMint(directory)
	if err != nil {
		t.Fatal(err)
	}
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
	check(chromedp.Navigate(origin+"/notes"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-tab="notes"]`)),
		traceComponentInteractions(),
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
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`),
		keep(chromedp.CaptureScreenshot(), &collectionPixels),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`))
	if err := os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-mobile-collection.png"), collectionPixels, 0o600); err != nil {
		t.Fatal(err)
	}
	check(clickMobileAction("New note"), chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)))
	check(setMobileField(`input[name="title"]`, "Shared mobile controls"),
		setMobileField(`textarea[name="body"]`, "Saved controls and an unsaved draft."),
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
	check(keep(chromedp.Location(), &editorURL), setMobileField(`textarea[name="body"]`, "Draft survives switching tabs."),
		chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForComponentPath("/files"))
	check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="notes"]`)), waitForComponentPath(strings.TrimPrefix(editorURL, origin)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Draft survives switching tabs.'`))
	check(chromedp.Reload(),
		chromedp.WaitVisible(chromedp.CSS(`textarea[name="body"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Draft survives switching tabs.' && document.querySelector('input[name="pinned"]').checked`),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`))
	var pixels []byte
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	if err := os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-mobile-controls.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Fatalf("component bridge errors: %v", traffic.errs)
	}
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
	if len(selected) != 2 {
		t.Fatalf("need two selectable rows, got %v", selected)
	}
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
		if err != nil || note.Archived {
			t.Fatalf("cancel changed note %s: %+v, %v", identifier, note, err)
		}
	}
	check(clickMobileAction("Archive selected"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-choice="apply"]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="apply"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void]("!"+rowPresent), clickMobileAction("Undo last change (30 seconds)"), chromedp.Poll[chromedp.Void](rowPresent))
	for _, identifier := range selected {
		note, err := service.Get(userContext, identifier)
		if err != nil || note.Archived {
			t.Fatalf("undo did not restore note %s: %+v, %v", identifier, note, err)
		}
	}
	check(chromedp.Click(chromedp.CSS(`[data-gfw-select="`+selected[0]+`"]`)),
		setMobileFilter("view", "trash"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-filter="view"]').value === 'trash' && !document.querySelector('[data-gfw-select]')`),
		setMobileFilter("view", "active"), chromedp.Poll[chromedp.Void](rowPresent),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-select]:checked')`))
	check(chromedp.Evaluate[chromedp.Void](fmt.Sprintf(`document.querySelector(%s).scrollIntoView({block: 'center'})`, mustJSON(rowSelector))),
		chromedp.Click(chromedp.CSS(rowSelector+` summary`)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`(() => {const menu=document.querySelector(%s + ' details[open] > div');if(!menu)return false;const rect=menu.getBoundingClientRect();return rect.left>=8 && rect.right<=innerWidth-8 && rect.bottom<=document.querySelector('[aria-label="App tabs"]').getBoundingClientRect().top;})()`, mustJSON(rowSelector))),
		chromedp.Click(chromedp.CSS(rowSelector+` [data-gfw-row-action="pin"]`)),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelector(%s)?.textContent.includes('Pinned')`, mustJSON(rowSelector))))
	check(componentTouchSwipe(rowSelector, "right"),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`!document.querySelector(%s)?.textContent.includes('Pinned')`, mustJSON(rowSelector))))
	check(componentTouchSwipe(rowSelector, "left"),
		chromedp.Poll[chromedp.Void](fmt.Sprintf(`!!document.querySelector(%s)?.querySelector('details[open]')`, mustJSON(rowSelector))),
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
	if err != nil || note.Pinned || note.Archived || note.Trashed {
		t.Fatalf("menu/vertical gestures mutated the note: %+v, %v", note, err)
	}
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
