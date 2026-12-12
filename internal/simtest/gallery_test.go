package simtest

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr/framework/owner"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/galleryweb"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/nativeui/devtrace"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

// TestGalleryWebView walks the component gallery through sim/browsersim for
// both phone shapes. It checks behavior, not pixels; screenshots are saved
// to SIM_SHOTS for a person to inspect.
func TestGalleryWebView(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) { runGallery(t, platform) })
	}
}

func runGallery(t *testing.T, platform mobileui.Platform) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	recorder := devtrace.NewRecorder(devtrace.MaxSize)
	host, renderer, err := galleryweb.Build(t.TempDir(), platform, nativeui.RuntimeOptions{Observer: recorder.Observe})
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	session, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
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

	// Start on Controls before tab restoration can select another demo.
	run("unknown save", screen(gallery.Root), chromedp.Click(chromedp.CSS(`[data-gfw-row="unknown"] a`)),
		chromedp.WaitVisible(chromedp.CSS(`[name="text"]`)),
		setMobileField(`[name="text"]`, "Unsaved demo text"), bodyHas("Unsaved changes"),
		clickMobileAction("Save"), bodyHas("The save outcome is unknown"), clickMobileAction("Reset demo"),
		presentationClosed(), waitForPath(gallery.Root, 10*time.Second), bodyHas("Demo reset. Nothing was saved."))

	// Every tab and every row destination opens.
	app, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{gallery.Root, "/lists", "/feedback", "/device"} {
		run("tab "+root, screen(root))
		rendered, err := app.Render(context.Background(), root, nil)
		if err != nil {
			t.Fatal(err)
		}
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
	run("capability matrix", screen("/device/capabilities"),
		// The first paint precedes hello. Wait for the negotiated collection.
		bodyHas("webview"), bodyHas("Protocol 1"), bodyHas("Privacy"), bodyHas(gallery.MatrixFooter),
		chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll(".gfw-section-heading")).map(e => e.textContent).join("|") === "Renderer & Protocol|Status Summary|UI & Controls|Files & Media|Device Services"`, chromedp.WithPollingTimeout(10*time.Second)))
	run("capability search", setMobileField("#gfw-search", "camera/v1"),
		chromedp.Click(chromedp.CSS(`[data-gfw-search] button`)),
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
		if err := session.Screenshot(filepath.Join(directory, fmt.Sprintf("gallery-%s-%s.png", platform, shot.name))); err != nil {
			t.Fatal(err)
		}
	}
	dark, err := browsersim.Open(context.Background(), host, browsersim.Options{Platform: platform, Headless: true, Dark: true, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(dark.Context(), chromedp.Navigate(origin+"/gallery/fields"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen]`))); err != nil {
		t.Fatal(err)
	}
	if err := dark.Screenshot(filepath.Join(directory, fmt.Sprintf("gallery-%s-fields-dark.png", platform))); err != nil {
		t.Fatal(err)
	}
	dark.Close()

	kinds := map[string]bool{}
	for _, event := range recorder.Events() {
		kinds[event.Kind] = true
	}
	for _, kind := range []string{"hello", "open", "action", "complete", "respond"} {
		if !kinds[kind] {
			t.Errorf("trace has no %s event: %v", kind, kinds)
		}
	}
	if snapshot := renderer.Runtime().Inspect(); len(snapshot.Connections) == 0 || len(snapshot.Sessions) == 0 {
		t.Errorf("Inspect saw no live state: %+v", snapshot)
	}
	for _, message := range session.Errors() {
		// The protected screen's refusal is expected; anything else is a renderer error.
		if !strings.Contains(message, "privacy/v1") {
			t.Errorf("renderer error: %s", message)
		}
	}
}
