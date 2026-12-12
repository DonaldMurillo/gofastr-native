package main

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

// Once pinned, a serial is never an AVD name, even if a phone selected
// through android-emu disappears. Only the initial lookup may boot an AVD.
func (s *devSession) checkAndroid(r *runner) error {
	if s.phone {
		_, err := androidDevice(r, s.sdk, s.serial, true)
		return err
	}
	listing, err := r.listAndroidDevices(s.sdk.adb, "check the pinned Android device", s.serial+"\tdevice", false)
	if err != nil {
		return err
	}
	for _, d := range parseADBDeviceStates(listing) {
		if d.serial == s.serial {
			if !d.ready() {
				return fmt.Errorf("device %s is %s: %s", d.serial, d.state, androidStateFix(d))
			}
			return nil
		}
	}
	return fmt.Errorf("pinned adb device %q is not attached", s.serial)
}

func (s *devSession) installAndroid(ctx context.Context, r *runner, apk string) error {
	s.stopLogs()
	// Verify before sending HOME, and again after the checkpoint wait.
	// A wireless address may now belong to a different target.
	if s.launched && s.checkpoint {
		if err := s.checkAndroid(r); err != nil {
			return fmt.Errorf("skipped checkpoint and install: %w. %s", err, s.reconnectAndroid())
		}
		s.checkpointApp(r)
	}
	if err := s.checkAndroid(r); err != nil {
		return fmt.Errorf("nothing was installed: %w. %s", err, s.reconnectAndroid())
	}
	before, _ := s.androidPackage(ctx)
	found, err := installAndroidAPK(r, s.sdk, s.serial, s.a.ID, apk)
	if ctx.Err() != nil {
		s.reportInterruptedAndroid(before)
		return ctx.Err()
	}
	if err != nil {
		switch {
		case found[signingMismatch]:
			return fmt.Errorf("%w: %s. To update in place, restore the original signing key. %w", errStopDev, signingMismatch, err)
		case found["INSTALL_FAILED"] || found["INSTALL_PARSE_FAILED"]:
			return fmt.Errorf("the package manager rejected the install, so the previously installed build is still in place. Save a change to try a new build: %w", err)
		default:
			check := shellJoin(s.sdk.adb, []string{"-s", s.serial, "shell", "dumpsys", "package", s.a.ID})
			return fmt.Errorf("install outcome unknown (%w). dev did not retry. Check with %s. %s", err, check, s.reconnectAndroid())
		}
	}
	if s.logs {
		s.startLogs(r)
	}
	if err := launchAndroid(r, s.sdk, s.serial, s.a.ID); err != nil {
		if ctx.Err() != nil {
			s.reportInterruptedAndroid(before)
			return ctx.Err()
		}
		return fmt.Errorf("installed %s on %s but launch failed (%w). %s", s.a.ID, s.serial, err, s.reconnectAndroid())
	}
	s.launched = true
	androidRunning(r, s.sdk, s.serial, s.a, s.phone)
	fmt.Fprintf(s.out, "\nrestarted %s on %s\n", s.a.ID, s.serial)
	if s.screenshot != "" {
		if err := screenshotAndroid(r, s.sdk, s.serial, s.screenshot, s.wait); err != nil {
			return fmt.Errorf("app launched on %s but the screenshot failed: %w", s.serial, err)
		}
	}
	return nil
}

func (s *devSession) reconnectAndroid() string {
	if s.phone {
		if devicekit.AndroidNetworkSerial(s.serial) {
			return "Check Wireless debugging and adb devices, then save a change to retry. If the wireless serial changed, restart dev with --device <serial>"
		}
		return "Reconnect the device over USB and accept the debugging prompt. Check adb devices, then save a change to retry"
	}
	return "Reconnect the device, then save a change to retry"
}

// logcat writes concurrently with the build and watch loop.
type devLogWriter struct {
	mu  sync.Mutex
	out io.Writer
}

func (w *devLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (s *devSession) stopLogs() {
	if s.stopLogcat != nil {
		s.stopLogcat()
		s.stopLogcat = nil
	}
}

// Start before launch to include startup messages. The next install
// joins this stream, including one that ended on disconnect.
func (s *devSession) startLogs(r *runner) {
	args := androidLogArgs(s.serial, "-T", "1")
	r.header("stream phone logs")
	fmt.Fprintf(s.out, "    $ %s\n", shellJoin(s.sdk.adb, args))
	if r.dryRun {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	logs := *r
	logs.ctx = ctx
	cmd := logs.command(s.sdk.adb, args...)
	cmd.Stdout, cmd.Stderr = s.out, s.out
	if err := cmd.Start(); err != nil {
		cancel()
		fmt.Fprintf(s.out, "could not stream logs from %s: %v\n", s.serial, err)
		return
	}
	done := make(chan struct{})
	s.stopLogcat = func() {
		cancel()
		<-done
	}
	go func() {
		defer close(done)
		err := cmd.Wait()
		if ctx.Err() == nil {
			fmt.Fprintf(s.out, "\nlogcat ended on %s. %s\n", s.serial, s.reconnectAndroid())
			if err != nil {
				fmt.Fprintf(s.out, "logcat: %v\n", err)
			}
		}
	}()
}
