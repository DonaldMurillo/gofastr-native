// Command preview shows the app's screens through the WebView renderer in a
// phone-shaped Chromium window, with every request answered in process. Use
// it to see the WebView adapters of the extensions the app selects. Data lives
// in a temporary directory that is removed on exit.
//
//	go run ./cmd/preview
//	go run ./cmd/preview --platform android --headless --screenshot shot.png
//
// It is a development preview, not WebKit or Android WebView, and not a
// device run.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/webhost"

	"github.com/DonaldMurillo/gofastr-native/examples/starter/screens"
)

func main() {
	platform := flag.String("platform", "ios", "phone shape: ios or android")
	route := flag.String("route", "/", "route to open first")
	headless := flag.Bool("headless", false, "run without a window (use with --screenshot)")
	dark := flag.Bool("dark", false, "emulate prefers-color-scheme: dark")
	screenshot := flag.String("screenshot", "", "save a PNG of the first screen to this path, then exit")
	flag.Parse()
	if err := run(mobileui.Platform(*platform), *route, *headless, *dark, *screenshot); err != nil {
		fmt.Fprintln(os.Stderr, "preview:", err)
		os.Exit(1)
	}
}

func run(platform mobileui.Platform, route string, headless, dark bool, screenshot string) (failure error) {
	if headless && screenshot == "" {
		return errors.New("--headless needs --screenshot; there is no window to close")
	}
	dataDir, err := os.MkdirTemp("", "starter-preview-")
	if err != nil {
		return err
	}
	defer func() { failure = errors.Join(failure, os.RemoveAll(dataDir)) }()
	store, err := screens.OpenStore(filepath.Join(dataDir, "items"))
	if err != nil {
		return err
	}
	app, err := screens.New(store)
	if err != nil {
		return err
	}
	if err := app.Start(context.Background()); err != nil {
		return err
	}
	defer func() { failure = errors.Join(failure, app.Stop(context.Background())) }()
	host, _, err := webhost.Build(filepath.Join(dataDir, "web"), app, platform, nativeui.RuntimeOptions{}, webhost.Options{Name: "Starter"})
	if err != nil {
		return err
	}
	if err := host.Start(); err != nil {
		return err
	}
	defer func() {
		stopping, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		failure = errors.Join(failure, host.Stop(stopping))
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	session, err := browsersim.Open(ctx, host, browsersim.Options{Platform: platform, Headless: headless, Dark: dark})
	if err != nil {
		return err
	}
	defer session.Close()
	if err := session.Navigate(route); err != nil {
		return err
	}
	if screenshot != "" {
		time.Sleep(time.Second)
		err := session.Screenshot(screenshot)
		for _, message := range session.Errors() {
			err = errors.Join(err, errors.New("page: "+message))
		}
		return err
	}
	fmt.Fprintln(os.Stderr, "preview: close the window or press Ctrl+C to exit")
	session.Wait()
	for _, message := range session.Errors() {
		fmt.Fprintln(os.Stderr, "preview: page:", message)
	}
	return nil
}
