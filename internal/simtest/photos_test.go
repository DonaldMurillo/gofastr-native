package simtest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestNotesPhotosWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runNotesPhotos(t, platform) })
	}
}

func runNotesPhotos(t *testing.T, platform mobileui.Platform) {
	_, _, host := screensHost(t, platform)
	directory := t.TempDir()
	photoPath := filepath.Join(directory, "sample.png")
	photo := image.NewRGBA(image.Rect(0, 0, 3000, 1800))
	draw.Draw(photo, photo.Bounds(), &image.Uniform{C: color.RGBA{R: 32, G: 140, B: 220, A: 255}}, image.Point{}, draw.Src)
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, photo); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(photoPath, fixture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shotsDir(t), "photo-source.png"), fixture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	invalidPath := filepath.Join(directory, "fake.jpg")
	if err := os.WriteFile(invalidPath, []byte("not a photograph"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	downloaded := make(chan struct{}, 1)
	if err := chromedp.ListenBrowser(ctx, func(event any) {
		if progress, ok := event.(*browser.EventDownloadProgress); ok && progress.State == browser.DownloadProgressStateCompleted {
			select {
			case downloaded <- struct{}{}:
			default:
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	stage := 0
	check := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage++
		t.Logf("photo stage %d", stage)
		stageContext, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(stageContext, actions...); err != nil {
			var body, location string
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location))
			t.Fatalf("%s photo stage %d: %v\n%s\n%s", platform, stage, err, location, body)
		}
	}
	check(chromedp.Navigate(origin+"/"), clickMobileAction("New note"), chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)),
		setMobileField(`input[name="title"]`, "Photo attachments"), setMobileField(`textarea[name="body"]`, "A Go-authored photo task."),
		clickMobileAction("Done"), waitForFileScreen("/notes"), chromedp.Click(chromedp.CSS(`a.gfm-row`)),
		chromedp.WaitVisible(chromedp.CSS(`input[name="title"]`)), clickMobileAction("Attachments"),
		clickMobileAction("Choose photo"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.Poll[chromedp.Void](`(() => { const root = document.querySelector('[data-gfw-screen]'); const config = JSON.parse(root.dataset.gfwConfig); return config.extensions?.length === 2 && window.__gofastr_file_extension_definitions?.some(adapter => adapter.name === 'gofastr.photos/v1') && window.__gofastr_component_extension_definitions?.some(adapter => adapter.name === 'gofastr.media/v1'); })()`),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-photo-source="library"]')`),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{photoPath}),
		fileDialogClosed(), chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-file-preview] [data-gfw-file-icon="photo"]') && document.querySelector('.gfw-file-description').textContent.includes('Photo')`))
	check(chromedp.Poll[chromedp.Void](`(() => { const photo = document.querySelector('[data-gfw-image] img'); return photo?.complete && photo.naturalWidth > 0; })()`, chromedp.WithPollingTimeout(4*time.Second)))
	var detailURL string
	check(keep(chromedp.Location(), &detailURL), chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorAllow, DownloadPath: directory, EventsEnabled: new(true)})
		return err
	}), clickMobileAction("Export file"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-download]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-file-download]`)), fileDialogClosed())
	select {
	case <-downloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("normalized photo download did not complete")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	var normalized []byte
	for _, entry := range entries {
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if entry.Name() != "fake.jpg" && (extension == ".jpg" || extension == ".jpeg") {
			normalized, err = os.ReadFile(filepath.Join(directory, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(normalized))
	if err != nil || config.Width != photos.MaxDimension || config.Height > photos.MaxDimension || len(normalized) > files.MaxBytes {
		t.Fatalf("photo was not normalized to a bounded JPEG: %+v %d bytes %v", config, len(normalized), err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(normalized)); err != nil {
		t.Fatal("normalized photo is incomplete", err)
	}
	listURL := detailURL[:strings.LastIndex(detailURL, "/")]
	noteURL := strings.TrimSuffix(listURL, "/files")
	check(chromedp.Click(chromedp.CSS(`a.gfm-back`)), waitForFileScreen(strings.TrimPrefix(listURL, origin)),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), waitForFileScreen(strings.TrimPrefix(noteURL, origin)),
		chromedp.Poll[chromedp.Void](`(() => { const photo = document.querySelector('[data-gfw-image] img'); return photo?.complete && photo.naturalWidth > 0 && document.querySelector('textarea[name="body"]').value === 'A Go-authored photo task.'; })()`),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.ScrollIntoView(chromedp.CSS(`[data-gfw-image]`)),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`))
	var editorPixels []byte
	check(keep(chromedp.CaptureScreenshot(), &editorPixels))
	if err := os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-note-with-photo.png"), editorPixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`),
		setMobileField(`textarea[name="body"]`, "A Go-authored photo task. Unsaved text survives photos."),
		chromedp.Click(chromedp.CSS(`a[data-gfw-image]`)),
		chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForFileScreen(strings.TrimPrefix(detailURL, origin)),
		chromedp.WaitNotPresent(chromedp.CSS(`textarea[name="body"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-image] img')?.naturalWidth > 0`),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), waitForFileScreen(strings.TrimPrefix(noteURL, origin)),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value.endsWith('Unsaved text survives photos.') && document.querySelector('[data-gfw-image] img')?.naturalWidth > 0`))
	check(chromedp.Navigate(listURL), waitForFileScreen(strings.TrimPrefix(listURL, origin)), clickMobileAction("Take photo"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-photo-source="camera"]') && document.querySelector('[data-gfw-file-input]').getAttribute('capture') === 'environment'`),
		chromedp.Click(chromedp.CSS(`[data-gfw-file-cancel]`)), fileDialogClosed(),
		clickMobileAction("Choose photo"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{invalidPath}), fileDialogClosed(),
		chromedp.Poll[chromedp.Void](`location.href === `+fmt.Sprintf("%q", listURL)+` && document.querySelectorAll('a.gfm-row [data-gfw-file-icon="photo"]').length === 1`),
		clickMobileAction("Choose photo"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file]`)),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.Poll[chromedp.Void](`(() => { const dialog = document.querySelector('[data-gfw-file]'); return dialog.scrollWidth <= dialog.clientWidth + 1; })()`))
	var pixels []byte
	check(keep(chromedp.CaptureScreenshot(), &pixels), chromedp.Click(chromedp.CSS(`[data-gfw-file-cancel]`)), fileDialogClosed())
	if err := os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-photo-picker.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`),
		chromedp.Navigate(detailURL), clickMobileAction("Remove"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="remove"]`)), presentationClosed(),
		chromedp.Navigate(noteURL), chromedp.WaitVisible(chromedp.CSS(`textarea[name="body"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-image]').length === 0 && document.querySelector('textarea[name="body"]').value.endsWith('Unsaved text survives photos.')`))
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Errorf("photo renderer errors: %v", traffic.errs)
	}
}
