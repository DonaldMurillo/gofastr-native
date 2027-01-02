// Command gofastr-devices opens the devices companion in a window: the
// phones, simulators and emulators this computer reaches, the apps
// installed on them, and the builds gofastr-native made. It can launch,
// install, uninstall and read the log of an app.
//
// It draws the companion's screens (package devicesnative) with the GPU
// window, so it runs from source on macOS, Windows and Linux. To build the
// same companion as an app drawn by a native renderer, see
// cmd/gofastr-devices/devicesnative. Builds are read from the build history
// (see gofastr-native's GOFASTR_NATIVE_HISTORY).
package main

import (
	"os"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-devices/devicesnative"
	"github.com/DonaldMurillo/gofastr-native/render/desktop"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func main() {
	os.Exit(desktop.MainScreens(nativeframe.App{
		Name:    "Devices",
		ID:      "dev.gofastr.devices",
		Start:   devicesnative.Start,
		Stop:    devicesnative.Stop,
		Root:    devicesnative.Root,
		Command: devicesnative.Command,
		Handle:  devicesnative.Handle,
	}))
}
