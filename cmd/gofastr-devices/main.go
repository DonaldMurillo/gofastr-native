// Command gofastr-devices opens a window that shows the phones, simulators
// and emulators this computer reaches, the apps installed on them, and the
// builds gofastr-native made. It can launch, install, uninstall and read
// the log of an app.
//
// It runs on macOS. Builds made with gofastr-native are read from the build
// history (see gofastr-native's GOFASTR_NATIVE_HISTORY).
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/DonaldMurillo/gofastr/framework"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
	"github.com/DonaldMurillo/gofastr-native/internal/companion"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
	"github.com/DonaldMurillo/gofastr-native/render/desktop"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "gofastr-devices:", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	history, err := buildhistory.DefaultPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gofastr-devices: build history unavailable:", err)
	}
	window := companion.New(ctx, devicekit.Tools{}, history)
	window.Start()
	app := framework.NewApp(framework.WithConfig(framework.AppConfig{
		Name: "GoFastr Devices", DisableSignalHandling: true,
	}))
	return app.Run(ctx, desktop.Host{View: window.View, Updates: window.Updates()})
}
