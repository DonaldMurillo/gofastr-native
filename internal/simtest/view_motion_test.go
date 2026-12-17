package simtest

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

// TestWebViewReducedMotionFadeOutWaitsForDelay loads a view/v1 screen in
// Chromium and samples a delayed fade-out with and without reduced motion.
// Both must keep the node visible for DelayMs and hide it afterwards; reduced
// motion hides it without the 350 ms transition.
func TestWebViewReducedMotionFadeOutWaitsForDelay(t *testing.T) {
	executable := phoneBrowser()
	if executable == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	app, err := nativeui.New("/fade", nativeui.Route{
		Path: "/fade",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			banner := nativeui.TextNode("+5", nil).WithID("banner").
				WithAnimation(nativeui.ViewAnimation{Kind: "fade-out", DurationMs: 350, DelayMs: 2600})
			root := nativeui.VStack(0, banner)
			return nativeui.Screen{Title: "Fade", View: &root}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := webview.New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(renderer.UIHost())
	t.Cleanup(server.Close)

	allocator, cancelAllocator := chromedp.NewExecAllocator(context.Background(), append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(executable), chromedp.NoSandbox, chromedp.Headless)...)
	t.Cleanup(cancelAllocator)
	ctx, cancelBrowser := chromedp.NewContext(allocator)
	t.Cleanup(cancelBrowser)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(cancel)

	// Pause the node's CSS animation and read its opacity at each time in ms.
	// A missing node or a missing animation reports -1.
	const sample = `(() => {
		const el = document.querySelector('.gfw-anim-fade-out');
		const anims = el ? el.getAnimations() : [];
		if (anims.length !== 1) return [-1];
		return [0, 1300, 2590, 2610, 3000].map(t => {
			anims[0].pause();
			anims[0].currentTime = t;
			return Number(getComputedStyle(el).opacity);
		});
	})()`
	visible := func(v float64) bool { return v >= 0.99 }
	fading := func(v float64) bool { return v > 0.5 && v < 0.99 }
	hidden := func(v float64) bool { return v >= 0 && v <= 0.01 }
	for _, tc := range []struct {
		motion string
		// want checks the samples at 0, 1300, 2590, 2610 and 3000 ms.
		want [5]func(float64) bool
	}{
		// 2610 ms is 10 ms into the 350 ms fade.
		{"no-preference", [5]func(float64) bool{visible, visible, visible, fading, hidden}},
		// Reduced motion keeps the delay and hides the node without the fade.
		{"reduce", [5]func(float64) bool{visible, visible, visible, hidden, hidden}},
	} {
		var got []float64
		if err := chromedp.Do(ctx,
			command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: tc.motion}}}),
			chromedp.Navigate(server.URL+"/fade"),
			chromedp.Poll[chromedp.Void](`!!document.querySelector('.gfw-anim-fade-out')`),
			keep(chromedp.Evaluate[[]float64](sample), &got),
		); err != nil {
			t.Fatalf("%s: %v", tc.motion, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("prefers-reduced-motion: %s: fade-out has no running CSS animation, samples %v", tc.motion, got)
		}
		for i, ok := range tc.want {
			if !ok(got[i]) {
				t.Errorf("prefers-reduced-motion: %s fade-out opacity samples at 0, 1300, 2590, 2610, 3000 ms = %v; sample %d is wrong", tc.motion, got, i)
				break
			}
		}
	}
}
