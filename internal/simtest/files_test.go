package simtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestNotesFilesWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runNotesFiles(t, platform) })
	}
}

func runNotesFiles(t *testing.T, platform mobileui.Platform) {
	_, _, host := screensHost(t, platform)
	directory := t.TempDir()
	importPath := filepath.Join(directory, "idea.md")
	attachmentPath := filepath.Join(directory, "brief.txt")
	for filePath, content := range map[string]string{importPath: "# Imported idea\n\nA file became a note.", attachmentPath: "Private attachment"} {
		if err := os.WriteFile(filePath, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	if err := chromedp.Listen(ctx, func(event any) {
		if entry, ok := event.(*log.EventEntryAdded); ok {
			t.Logf("browser log: %s", entry.Entry.Text)
		}
	}); err != nil {
		t.Fatal(err)
	}
	downloaded := make(chan struct{}, 8)
	stage := 0
	if err := chromedp.ListenBrowser(ctx, func(event any) {
		if beginning, ok := event.(*browser.EventDownloadWillBegin); ok {
			t.Logf("download started: %s", beginning.SuggestedFilename)
		}
		if progress, ok := event.(*browser.EventDownloadProgress); ok && progress.State == browser.DownloadProgressStateCompleted {
			downloaded <- struct{}{}
		}
	}); err != nil {
		t.Fatal(err)
	}
	check := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage++
		t.Logf("%s file flow stage %d", platform, stage)
		if err := chromedp.Do(ctx, actions...); err != nil {
			var body, location string
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location))
			t.Fatalf("%s files stage %d: %v\n%s\n%s", platform, stage, err, location, body)
		}
	}
	check(chromedp.Navigate(origin+"/"), clickMobileAction("Files"), waitForFileScreen("/files"),
		clickMobileAction("Import note"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.Poll[chromedp.Void](`!!document.activeElement?.closest('[data-gfw-file]')`),
		chromedp.KeyEvent("\u001b"), fileDialogClosed(), chromedp.Poll[chromedp.Void](`document.body.innerText.includes('File task cancelled')`),
		clickMobileAction("Import note"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{importPath}),
		fileDialogClosed(), chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('input[name="title"]').value === 'Imported idea'`))
	var noteURL string
	check(keep(chromedp.Location(), &noteURL), command(log.Enable, cdp.Empty{}), chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorAllow, DownloadPath: directory, EventsEnabled: new(true)})
		return err
	}), setMobileField(`input[name="title"]`, "Exported locally"), setMobileField(`textarea[name="body"]`, "Unsaved content"),
		clickMobileAction("Export"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-download]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-file-download]`)), fileDialogClosed(),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Download initiated')`),
		chromedp.Poll[chromedp.Void](`document.querySelector('input[name="title"]').value === 'Exported locally'`))
	select {
	case <-downloaded:
	case <-time.After(5 * time.Second):
		entries, _ := os.ReadDir(directory)
		traffic.mu.Lock()
		details := fmt.Sprint(traffic.errs)
		traffic.mu.Unlock()
		t.Fatalf("download did not complete; files: %v; bridge: %s", entries, details)
	case <-ctx.Done():
		t.Fatal("download did not complete", ctx.Err())
	}
	bytes, err := os.ReadFile(filepath.Join(directory, "Exported locally.md"))
	if err != nil || string(bytes) != "Exported locally\n\nUnsaved content" {
		t.Fatalf("downloaded export mismatch: %q %v", bytes, err)
	}
	check(clickMobileAction("Attachments"),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForFileScreen(strings.TrimPrefix(noteURL, origin)+"/files"))
	check(clickMobileAction("Add file"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{attachmentPath}),
		fileDialogClosed(), chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] pre')?.textContent === 'Private attachment'`))
	var attachmentURL string
	check(keep(chromedp.Location(), &attachmentURL),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), waitForFileScreen(strings.TrimPrefix(noteURL, origin)+"/files"),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-attachment]').textContent.includes('brief.txt') && document.querySelector('textarea[name="body"]').value === 'Unsaved content'`),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.ScrollIntoView(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`))
	var attachmentPixels []byte
	check(keep(chromedp.CaptureScreenshot(), &attachmentPixels))
	if err := os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-note-with-file.png"), attachmentPixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`),
		chromedp.Click(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForFileScreen(strings.TrimPrefix(attachmentURL, origin)),
		clickMobileAction("Export file"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-download]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-file-cancel]`)), fileDialogClosed(),
		clickMobileAction("Remove"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="remove"]`)), presentationClosed(),
		waitForFileScreen(strings.TrimPrefix(noteURL, origin)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-attachments]').hidden && document.querySelector('textarea[name="body"]').value === 'Unsaved content'`),
		clickMobileAction("Add file"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{attachmentPath}), fileDialogClosed(),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Private attachment stored on this device')`),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Unsaved content'`))
	var pixels []byte
	check(chromedp.Navigate(origin+"/files"), clickMobileAction("Import note"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file]`)),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`(() => { const dialog = document.querySelector('[data-gfw-file]'); return dialog.scrollWidth <= dialog.clientWidth + 1; })()`),
		keep(chromedp.CaptureScreenshot(), &pixels))
	if err := os.WriteFile(filepath.Join(shotsDir(t), fmt.Sprintf("%s-file-picker.png", platform)), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Errorf("renderer errors: %v", traffic.errs)
	}
}

func fileDialogClosed() chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-file]')`)
}

func waitForFileScreen(route string) chromedp.Action[chromedp.Void] {
	predicate := fmt.Sprintf(`(() => {
		const screen = document.querySelector('[data-gfw-config]');
		return screen && screen.dataset.gfwInstance && JSON.parse(screen.dataset.gfwConfig).route === %s;
	})()`, mustJSON(route))
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for {
			_, err := chromedp.Poll[chromedp.Void](predicate, chromedp.WithPollingTimeout(0))(ctx, tab)
			if err == nil || !strings.Contains(err.Error(), "Cannot find context with specified id (-32000)") {
				return err
			}
			// Poll binds one JavaScript context. Navigation can replace it
			// before CDP evaluates this read-only readiness predicate. Recheck
			// the new document without repeating navigation or user actions.
			timer := time.NewTimer(10 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	})
}
