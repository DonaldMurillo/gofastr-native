package simtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/mobilehost"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/framework"
	"github.com/DonaldMurillo/gofastr/framework/owner"
)

func screensHost(t *testing.T, platform mobileui.Platform) (*framework.App, string, *mobilehost.Host) {
	t.Helper()
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := t.TempDir()
	app, host, err := notesapp.BuildScreensWithPlatform(directory, origin, platform)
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
	return app, directory, host
}

// keep runs action as one step of a chromedp.Do sequence and stores its
// value in dst, for flows that read values between their steps.
func keep[T any](action chromedp.Action[T], dst *T) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		value, err := action(ctx, tab)
		if err != nil {
			return err
		}
		*dst = value
		return nil
	})
}

// command sends one protocol command to the tab as a step.
func command[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := cdp.Call(ctx, tab, cmd, params)
		return err
	})
}
