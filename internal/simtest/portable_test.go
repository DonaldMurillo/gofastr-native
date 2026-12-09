package simtest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesbackup"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/chromedp"
)

func TestPortableNotesFlowsInBrowser(t *testing.T) {
	app, directory, host := screensHost(t, mobileui.Android)
	user, err := localapp.LoadOrMint(directory)
	if err != nil {
		t.Fatal(err)
	}
	service := notesapp.Service(app)
	auth := handler.SetUser(context.Background(), user)
	for _, title := range []string{"Needle", "Other"} {
		if _, err := service.Save(auth, "", title, strings.Repeat("before ", 45)+"needle passage with <script>plain text</script>"); err != nil {
			t.Fatal(err)
		}
	}
	backup, err := notesbackup.Encode(notesbackup.Bundle{Format: "gofastr-notes", Version: 1, Notes: []notesbackup.Record{{Note: notes.Note{ID: "portable-source", Title: "Imported backup", Body: "Restored body", Details: notes.Details{Tag: "work"}}, Files: []files.Document{{Name: "brief.txt", MediaType: "text/plain", Data: []byte("Restored bytes")}}}}})
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), "import.gfnbackup")
	if err = os.WriteFile(input, backup.Data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, traffic := mobileScreensBrowser(t, host, true)
	check := func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := chromedp.Do(stage, actions...); err != nil {
			var diagnostic string
			_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`JSON.stringify({route:location.pathname+location.search,config:document.querySelector('[data-gfw-config]')?.dataset.gfwConfig,instance:document.querySelector('[data-gfw-screen]')?.dataset.gfwInstance,body:document.body.innerText})`), &diagnostic))
			t.Fatalf("%v\n%s", err, diagnostic)
		}
	}
	check(chromedp.Navigate(origin+"/notes?search=needle&order=relevance"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfm-row mark').length >= 3`),
		chromedp.Poll[chromedp.Void](`document.querySelector('.gfm-row h2')?.textContent === 'Needle' && document.querySelector('.gfm-row p')?.textContent.includes('needle passage')`),
		chromedp.Click(chromedp.CSS(`[data-gfw-selection-toggle]`)), chromedp.Click(chromedp.CSS(`[data-gfw-select-loaded]`)),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 2`),
		chromedp.Click(chromedp.CSS(`[data-gfw-clear-selection]`)), chromedp.Poll[chromedp.Void](`document.querySelectorAll('[data-gfw-select]:checked').length === 0`),
		chromedp.Click(chromedp.CSS(`[data-gfw-select-loaded]`)), clickMobileAction("Tag selected"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-option="ideas"]`)))
	check(chromedp.Click(chromedp.CSS(`[data-gfw-option="ideas"]`)), chromedp.Click(chromedp.CSS(`[data-gfw-choice="apply"]`)), presentationClosed(),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfw-row-metadata').length === 2 && Array.from(document.querySelectorAll('.gfw-row-metadata')).every(node => node.textContent.includes('ideas'))`),
		chromedp.Poll[chromedp.Void](`document.querySelectorAll('.gfm-row mark').length >= 3`))
	var pixels []byte
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	if err = os.WriteFile(filepath.Join(shotsDir(t), "portable-search.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(chromedp.Navigate(origin+"/settings/backup"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)),
		clickMobileAction("Choose backup to restore"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-input]`)),
		chromedp.SetUploadFiles(chromedp.CSS(`[data-gfw-file-input]`), []string{input}), fileDialogClosed(),
		chromedp.WaitVisible(chromedp.CSS(`.gfm-section-heading`)), chromedp.Poll[chromedp.Void](`document.body.innerText.includes('1 to restore') && document.body.innerText.includes('Imported backup')`), chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]')?.dataset.gfwInstance`))
	items, err := service.BackupNotes(auth)
	if err != nil || len(items) != 2 {
		t.Fatal("browser file picker restored without review")
	}
	check(keep(chromedp.CaptureScreenshot(), &pixels))
	if err = os.WriteFile(filepath.Join(shotsDir(t), "portable-backup-review.png"), pixels, 0600); err != nil {
		t.Fatal(err)
	}
	check(clickMobileAction("Restore"), waitForFileScreen("/settings/backup"))
	items, err = service.BackupNotes(auth)
	if err != nil || len(items) != 3 {
		t.Fatalf("browser restore: notes=%d %v", len(items), err)
	}
	// Verify an actual browser download, rather than just its admitted protocol.
	downloadDir := t.TempDir()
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
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetDownloadBehavior, browser.SetDownloadBehaviorParams{Behavior: browser.SetDownloadBehaviorBehaviorAllow, DownloadPath: downloadDir, EventsEnabled: new(true)})
		return err
	}),
		clickMobileAction("Export backup"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-file-download]`)), chromedp.Click(chromedp.CSS(`[data-gfw-file-download]`)), fileDialogClosed())
	select {
	case <-downloaded:
	case <-time.After(5 * time.Second):
		t.Fatal("backup download did not complete")
	}
	data, err := os.ReadFile(filepath.Join(downloadDir, "Notes.gfnbackup"))
	if err != nil {
		t.Fatal(err)
	}
	exported, err := notesbackup.Decode(data)
	if err != nil || len(exported.Notes) != 3 {
		t.Fatalf("downloaded backup: %v", err)
	}
	fileCount := 0
	for _, record := range exported.Notes {
		fileCount += len(record.Files)
	}
	if fileCount != 1 {
		t.Fatal("download lost attachment")
	}
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) > 0 {
		t.Fatalf("browser errors: %v", traffic.errs)
	}
}
