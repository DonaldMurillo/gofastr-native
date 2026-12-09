package simtest

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestNotesBehaviorShowcaseWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runNotesBehaviorShowcase(t, platform) })
	}
}

func runNotesBehaviorShowcase(t *testing.T, platform mobileui.Platform) {
	_, _, host := screensHost(t, platform)
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	if err := chromedp.Do(ctx, chromedp.Navigate(origin+"/"), clickMobileAction("Behaviors"), waitForPath("/behaviors", 10*time.Second), chromedp.WaitVisible(chromedp.CSS(`a[href="/behaviors/alert"]`))); err != nil {
		t.Fatal(err)
	}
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
			actions = append(actions,
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-option="shared"]').disabled`),
				clickMobileAction("Apply"),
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
	if err := chromedp.Do(ctx, chromedp.Navigate(origin+"/behaviors/multiple"), clickMobileAction("Show multiple selection"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)), keep(chromedp.CaptureScreenshot(), &pixels)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shotsDir(t), fmt.Sprintf("%s-behavior-selection.png", platform)), pixels, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx,
		command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: "dark"}}}),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`(() => { const dialog = document.querySelector('[data-gfw-presentation]'); return dialog.scrollWidth <= dialog.clientWidth + 1 && parseFloat(getComputedStyle(dialog).getPropertyValue('--gfm-target')) >= `+fmt.Sprint(map[mobileui.Platform]int{mobileui.IOS: 44, mobileui.Android: 48}[platform])+`; })()`)); err != nil {
		var metrics any
		_ = chromedp.Do(ctx, keep(chromedp.Evaluate[any](`(() => { const dialog = document.querySelector('[data-gfw-presentation]'); return {width: dialog.clientWidth, scrollWidth: dialog.scrollWidth, target: getComputedStyle(dialog).getPropertyValue('--gfm-target')}; })()`), &metrics))
		t.Fatalf("%s large-text presentation: %v; metrics: %v", platform, err, metrics)
	}
	if err := chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="cancel"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void](`document.activeElement?.matches('button[form="gfw-form"][value="show"]')`)); err != nil {
		var focused string
		_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`document.activeElement?.outerHTML`), &focused))
		t.Fatalf("%s dismissal and focus restoration: %v; focused: %s", platform, err, focused)
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Errorf("renderer errors: %v", traffic.errs)
	}
}

func presentationClosed() chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-presentation]')`)
}
