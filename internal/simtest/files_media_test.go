package simtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/DonaldMurillo/gofastr-native/examples/capture/capturewebview"
	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/webhost"
	"github.com/DonaldMurillo/gofastr/framework/owner"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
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
		mustErr(t, os.WriteFile(filePath, []byte(content), 0600))
	}
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	mustErr(t, chromedp.Listen(ctx, func(event any) {
		if entry, ok := event.(*log.EventEntryAdded); ok {
			t.Logf("browser log: %s", entry.Entry.Text)
		}
	}))
	downloaded := make(chan struct{}, 8)
	stage := 0
	mustErr(t, chromedp.ListenBrowser(ctx, func(event any) {
		if beginning, ok := event.(*browser.EventDownloadWillBegin); ok {
			t.Logf("download started: %s", beginning.SuggestedFilename)
		}
		if progress, ok := event.(*browser.EventDownloadProgress); ok && progress.State == browser.DownloadProgressStateCompleted {
			downloaded <- struct{}{}
		}
	}))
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
	mustErrIf(t, err != nil || string(bytes) != "Exported locally\n\nUnsaved content", "downloaded export mismatch: %q %v", bytes, err)
	check(clickMobileAction("Attachments"), chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
		waitForFileScreen(strings.TrimPrefix(noteURL, origin)+"/files"))
	check(clickMobileAction("Add file"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{attachmentPath}),
		fileDialogClosed(), chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] pre')?.textContent === 'Private attachment'`))
	var attachmentURL string
	check(keep(chromedp.Location(), &attachmentURL), chromedp.Click(chromedp.CSS(`a.gfm-back`)), waitForFileScreen(strings.TrimPrefix(noteURL, origin)+"/files"),
		chromedp.Click(chromedp.CSS(`a.gfm-back`)), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-attachment]').textContent.includes('brief.txt') && document.querySelector('textarea[name="body"]').value === 'Unsaved content'`),
		chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
		chromedp.ScrollIntoView(chromedp.CSS(`[data-gfw-attachment]`)),
		chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1`))
	var attachmentPixels []byte
	check(keep(chromedp.CaptureScreenshot(), &attachmentPixels))
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-note-with-file.png"), attachmentPixels, 0600))
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`), chromedp.Click(chromedp.CSS(`[data-gfw-attachment]`)),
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
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), fmt.Sprintf("%s-file-picker.png", platform)), pixels, 0600))
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrLogIf(t, len(traffic.errs) != 0, "renderer errors: %v", traffic.errs)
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
	mustErr(t, png.Encode(&fixture, photo))
	mustErr(t, os.WriteFile(photoPath, fixture.Bytes(), 0600))
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), "photo-source.png"), fixture.Bytes(), 0600))
	invalidPath := filepath.Join(directory, "fake.jpg")
	mustErr(t, os.WriteFile(invalidPath, []byte("not a photograph"), 0600))
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
	downloaded := make(chan struct{}, 1)
	mustErr(t, chromedp.ListenBrowser(ctx, func(event any) {
		if progress, ok := event.(*browser.EventDownloadProgress); ok && progress.State == browser.DownloadProgressStateCompleted {
			select {
			case downloaded <- struct{}{}:
			default:
			}
		}
	}))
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
	mustErr(t, err)
	var normalized []byte
	for _, entry := range entries {
		extension := strings.ToLower(filepath.Ext(entry.Name()))
		if entry.Name() != "fake.jpg" && (extension == ".jpg" || extension == ".jpeg") {
			normalized, err = os.ReadFile(filepath.Join(directory, entry.Name()))
			mustErr(t, err)
		}
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(normalized))
	mustErrIf(t, err != nil || config.Width != photos.MaxDimension || config.Height > photos.MaxDimension || len(normalized) > files.MaxBytes,
		"photo was not normalized to a bounded JPEG: %+v %d bytes %v", config, len(normalized), err)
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
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-note-with-photo.png"), editorPixels, 0600))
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
	mustErr(t, os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-photo-picker.png"), pixels, 0600))
	check(chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`), chromedp.Navigate(detailURL), clickMobileAction("Remove"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-presentation]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-choice="remove"]`)), presentationClosed(),
		chromedp.Navigate(noteURL), chromedp.WaitVisible(chromedp.CSS(`textarea[name="body"]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-image]').length === 0 && document.querySelector('textarea[name="body"]').value.endsWith('Unsaved text survives photos.')`))
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	mustErrLogIf(t, len(traffic.errs) != 0, "photo renderer errors: %v", traffic.errs)
}

func captureStatus() any {
	if session := capture.Current(); session != nil {
		status := session.Status()
		return struct {
			State                  capture.State
			Reason                 string
			Frames, Bytes, Dropped int64
		}{status.State, status.Reason, status.Frames, status.Bytes, status.Dropped}
	}
	return "no current session"
}

func TestCaptureWebViewRecords(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := t.TempDir()
	host, err := capturewebview.Build(directory, origin, mobileui.Android)
	mustErr(t, err)
	mustErr(t, host.Start())
	t.Cleanup(func() {
		if session := capture.Current(); session != nil {
			session.Stop()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx, traffic := mobileScreensBrowser(t, host, true, chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		traffic.mu.Lock()
		defer traffic.mu.Unlock()
		paths := traffic.paths[max(0, len(traffic.paths)-12):]
		t.Logf("bridge notes: %q\nlast requests: %q\nstatus: %+v", traffic.errs, paths, captureStatus())
	})
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetPermission, browser.SetPermissionParams{
			Permission: &browser.PermissionDescriptor{Name: "geolocation"}, Setting: browser.PermissionSettingGranted, Origin: origin})
		return err
	}),
		command(emulation.SetGeolocationOverride, emulation.SetGeolocationOverrideParams{Latitude: new(48.8584), Longitude: new(2.2945), Accuracy: new(4.0)}),
		chromedp.Navigate(origin+"/capture"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)))
	var support string
	check(keep(chromedp.Poll[string](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwCapabilities || '{}')['gofastr.capture/v1'] || ''`), &support))
	var encodes bool
	check(keep(chromedp.Evaluate[bool](`typeof VideoEncoder === 'function' ? VideoEncoder.isConfigSupported({ codec: 'avc1.42e01f', width: 640, height: 480, avc: { format: 'annexb' } }).then(r => r.supported) : false`, chromedp.EvalAwaitPromise), &encodes))
	if support != "available" || !encodes {
		t.Skipf("this Chromium cannot encode H.264 with WebCodecs (capability %q)", support)
	}
	check(chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-capture] video')?.srcObject`), clickMobileAction("Start"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText.includes('Recording for')`, chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.Evaluate[chromedp.Void](`window.__capture = { root: document.querySelector('[data-gfw-screen]'), video: document.querySelector('[data-gfw-capture] video'),
			text: document.querySelector('[data-gfw-screen]').innerText }`),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText !== window.__capture.text &&
			document.querySelector('[data-gfw-screen]').innerText.includes('Location 48.858400, 2.294500')`, chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.Poll[chromedp.Void](`/\b[1-9]\d* frames,/.test(document.querySelector('[data-gfw-screen]').innerText)`, chromedp.WithPollingTimeout(15*time.Second)))
	type keptState struct {
		Root, Video, Playing bool
		Components           int
	}
	var kept keptState
	check(keep(chromedp.Evaluate[keptState](`({ root: window.__capture.root === document.querySelector('[data-gfw-screen]'),
		video: window.__capture.video === document.querySelector('[data-gfw-capture] video'),
		playing: !window.__capture.video.paused, components: document.querySelectorAll('[data-gfw-component]').length })`), &kept))
	mustErrIf(t, !kept.Root || !kept.Video || !kept.Playing || kept.Components != 1, "live refresh replaced the screen or its preview: %+v", kept)
	check(clickMobileAction("Stop"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText.includes('Stopped.')`, chromedp.WithPollingTimeout(15*time.Second)))
	assertDeviceTraffic(t, traffic)
	recordings, err := capture.Recordings()
	mustErrIf(t, err != nil || len(recordings) != 1 || !recordings[0].Complete(), "recordings = %+v, %v", recordings, err)
	if info := recordings[0].Info; info.Width == 0 || !info.Location || !info.Audio {
		t.Fatalf("recording info = %+v", info)
	}
	file, err := recordings[0].Segments[0].OpenVideo()
	mustErr(t, err)
	content, err := io.ReadAll(file)
	file.Close()
	mustErr(t, err)
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Logf("ffprobe not on PATH; %d byte recording not decoded", len(content))
		return
	}
	path := filepath.Join(t.TempDir(), "video.mp4")
	mustErr(t, os.WriteFile(path, content, 0o600))
	out, err := exec.Command(ffprobe, "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,nb_read_frames", "-of", "json", path).CombinedOutput()
	mustErrIf(t, err != nil, "ffprobe: %v\n%s", err, out)
	var probe struct {
		Streams []struct {
			Codec string `json:"codec_name"`
			Read  string `json:"nb_read_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil || len(probe.Streams) != 2 || probe.Streams[0].Codec != "h264" || probe.Streams[1].Codec != "opus" ||
		probe.Streams[0].Read == "0" || probe.Streams[1].Read == "0" {
		t.Fatalf("ffprobe = %s", out)
	}
}

func scannerWebViewHost(t *testing.T, mode, label string, options ...webhost.Options) (*mobilehost.Host, <-chan nativeui.ServiceResult) {
	t.Helper()
	outcomes := make(chan nativeui.ServiceResult, 8)
	t.Cleanup(func() { owner.SetExtractor(nil) })
	app, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Scanner", Text: "Scan a barcode.", Actions: []nativeui.Action{{ID: "scan", Label: label}}}, nil
		},
		Actions: map[string]nativeui.Handle{"scan": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "scanned", Scan: &scanner.Request{
				Title: label, Mode: mode, Symbologies: []scanner.Symbology{scanner.QR},
			}}}, nil
		}},
		Services: map[string]nativeui.ServiceRespond{"scanned": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			outcomes <- result
			return nativeui.Result{Announcement: string(result.Status)}, nil
		}},
	})
	mustErr(t, err)
	host, _, err := webhost.Build(t.TempDir(), app, mobileui.IOS, nativeui.RuntimeOptions{}, options...)
	mustErr(t, err)
	if err = host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	return host, outcomes
}

func expectScannerOutcome(t *testing.T, outcomes <-chan nativeui.ServiceResult, status nativeui.EffectStatus, scan *scanner.Result) nativeui.ServiceResult {
	t.Helper()
	select {
	case result := <-outcomes:
		if result.Status != status || (scan == nil && result.Scan != nil) || (scan != nil && (result.Scan == nil || *scan != *result.Scan)) || result.File != nil {
			t.Fatalf("unexpected scanner outcome: %#v", result)
		}
		return result
	default:
		t.Fatal("the dialog closed without settling the Go continuation")
		return nativeui.ServiceResult{}
	}
}

func scannerDialogClosed() chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service="scan"]')`)
}

func TestSelectedImageScannerWebView(t *testing.T) {
	const payload = "selected-image-fixture"
	const picker = "[data-gfw-scan-input]"
	host, outcomes := scannerWebViewHost(t, scanner.ModeImage, "Scan selected image")
	ctx, traffic := mobileScreensBrowser(t, host, false)
	check := deviceBrowserCheck(t, ctx)
	selectImage := func(path string) {
		t.Helper()
		check(clickMobileAction("Scan selected image"), chromedp.WaitVisible(chromedp.CSS(picker)), chromedp.SetUploadFiles(chromedp.CSS(picker), []string{path}), scannerDialogClosed())
	}
	directory := t.TempDir()
	qr := filepath.Join(directory, "code.png")
	blank := filepath.Join(directory, "blank.png")
	matrix, err := qrcode.NewQRCodeWriter().Encode(payload, gozxing.BarcodeFormat_QR_CODE, 116, 116, nil)
	mustErr(t, err)
	fixture := image.NewGray(image.Rect(0, 0, matrix.GetWidth(), matrix.GetHeight()))
	for y := range fixture.Bounds().Dy() {
		for x := range fixture.Bounds().Dx() {
			if !matrix.Get(x, y) {
				fixture.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	writeScannerPNG(t, qr, fixture)
	writeScannerPNG(t, blank, image.NewGray(image.Rect(0, 0, 16, 16)))
	decoded := &scanner.Result{Value: payload, Symbology: scanner.QR}
	check(chromedp.Navigate(origin+"/"), waitForFileScreen("/"))
	var supported bool
	check(keep(chromedp.Evaluate[bool](`(async () => {
		const facts = await window.__gofastr_services.negotiate();
		return !!facts.operations['scanner/v1']?.includes('image') && (await BarcodeDetector.getSupportedFormats()).includes('qr_code');
	})()`, chromedp.EvalAwaitPromise), &supported))
	if supported {
		selectImage(qr)
		expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, decoded)
		t.Log("browser BarcodeDetector decoded the QR fixture")
	} else {
		check(clickMobileAction("Scan selected image"), chromedp.Click(chromedp.CSS(`[data-gfw-service="scan"] [data-gfw-service-perform]`)), scannerDialogClosed())
		expectScannerOutcome(t, outcomes, nativeui.EffectUnsupported, nil)
		t.Log("browser did not expose a usable BarcodeDetector, and the scan settled as unsupported")
	}
	marker := matrix.GetTopLeftOnBit()
	check(command(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: fmt.Sprintf(`
		window.__scanDocument = document;
		window.__scanDetections = 0;
		window.BarcodeDetector = class {
			static async getSupportedFormats() { return ['qr_code']; }
			constructor({ formats }) {
				if (formats.length !== 1 || formats[0] !== 'qr_code') throw new Error('Unexpected formats');
			}
			async detect(bitmap) {
				window.__scanDetections++;
				const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
				const context = canvas.getContext('2d');
				context.drawImage(bitmap, 0, 0);
				const pixel = (x, y) => context.getImageData(x, y, 1, 1).data[0];
				return bitmap.width === %d && pixel(0, 0) === 255 && pixel(%d, %d) === 0
					? [{ format: 'qr_code', rawValue: %q }]
					: [];
			}
		};`, matrix.GetWidth(), marker[0], marker[1], payload)}), chromedp.Reload(), waitForFileScreen("/"),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwContract).operations['scanner/v1'].join() === 'image'`),
		clickMobileAction("Scan selected image"), chromedp.WaitVisible(chromedp.CSS(picker)),
		chromedp.Click(chromedp.CSS("[data-gfw-service-cancel]")), scannerDialogClosed())
	expectScannerOutcome(t, outcomes, nativeui.EffectCancelled, nil)
	selectImage(blank)
	expectScannerOutcome(t, outcomes, nativeui.EffectFailed, nil)
	selectImage(qr)
	expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, decoded)
	check(chromedp.Poll[chromedp.Void](`document === window.__scanDocument && window.__scanDetections === 2`))
	mustErrIf(t, len(outcomes) != 0, "scanner ran an extra continuation")
	assertDeviceTraffic(t, traffic)
}

func TestLiveScannerWebView(t *testing.T) {
	const label = "Scan live"
	const payload = "live-camera-fixture"
	const start = "[data-gfw-scan-start]"
	host, outcomes := scannerWebViewHost(t, scanner.ModeLive, label, webhost.Options{PermissionsPolicy: "geolocation=(), microphone=(), camera=(self)"})
	ctx, traffic := mobileScreensBrowser(t, host, false, chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	check := deviceBrowserCheck(t, ctx)
	check(command(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: fmt.Sprintf(`
		const fixture = window.__liveScan = { requests: 0, detections: 0, tracks: [], detect: false, deny: false };
		const getUserMedia = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
		navigator.mediaDevices.getUserMedia = async constraints => {
			fixture.requests++;
			if (!constraints.video || constraints.audio !== false) throw new Error('Expected a video-only request');
			if (fixture.deny) throw new DOMException('Fixture denied', 'NotAllowedError');
			const stream = await getUserMedia(constraints);
			fixture.tracks.push(...stream.getTracks());
			return stream;
		};
		window.BarcodeDetector = class {
			static async getSupportedFormats() { return ['qr_code']; }
			constructor({ formats }) {
				if (formats.length !== 1 || formats[0] !== 'qr_code') throw new Error('Unexpected formats');
			}
			async detect(video) {
				if (!(video instanceof HTMLVideoElement) || !(video.srcObject instanceof MediaStream) ||
					!video.videoWidth || video.readyState < video.HAVE_CURRENT_DATA) throw new Error('No camera frame');
				fixture.detections++;
				return fixture.detect ? [{ format: 'qr_code', rawValue: %q }] : [];
			}
		};`, payload)}), chromedp.Navigate(origin+"/"), waitForFileScreen("/"),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwContract).operations['scanner/v1']?.includes('live')`))
	check(clickMobileAction(label), chromedp.WaitVisible(chromedp.CSS(start)), chromedp.Evaluate[chromedp.Void](`document.querySelector('[data-gfw-scan-start]').click()`),
		chromedp.Poll[chromedp.Void](`window.__liveScan.requests === 0 && !document.querySelector('[data-gfw-scan-preview]').srcObject`),
		chromedp.Click(chromedp.CSS(start)), chromedp.Poll[chromedp.Void](`window.__liveScan.detections > 0`),
		chromedp.Click(chromedp.CSS("[data-gfw-service-cancel]")), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.tracks.length === 1 && window.__liveScan.tracks[0].readyState === 'ended'`))
	expectScannerOutcome(t, outcomes, nativeui.EffectCancelled, nil)
	check(chromedp.Evaluate[chromedp.Void](`window.__liveScan.detect = true`), clickMobileAction(label), chromedp.Click(chromedp.CSS(start)), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.tracks.length === 2 && window.__liveScan.tracks.every(track => track.readyState === 'ended')`))
	expectScannerOutcome(t, outcomes, nativeui.EffectCompleted, &scanner.Result{Value: payload, Symbology: scanner.QR})
	check(chromedp.Evaluate[chromedp.Void](`window.__liveScan.deny = true`), clickMobileAction(label), chromedp.Click(chromedp.CSS(start)), scannerDialogClosed(),
		chromedp.Poll[chromedp.Void](`window.__liveScan.requests === 3 && window.__liveScan.tracks.length === 2`))
	if denied := expectScannerOutcome(t, outcomes, nativeui.EffectDenied, nil); denied.Permission != "camera" {
		t.Fatalf("unexpected permission: %q", denied.Permission)
	}
	mustErrIf(t, len(outcomes) != 0, "live scanner ran an extra continuation")
	assertDeviceTraffic(t, traffic)
}

func writeScannerPNG(t *testing.T, path string, fixture image.Image) {
	t.Helper()
	file, err := os.Create(path)
	mustErr(t, err)
	err = png.Encode(file, fixture)
	closeErr := file.Close()
	mustErr(t, err)
	mustErr(t, closeErr)
}
