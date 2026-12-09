package devicekit

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupported marks an action the platform tools cannot do for a device.
var ErrUnsupported = errors.New("not supported")

// ErrUnreachable marks an iPhone that devicectl lists but could not open a
// connection to, which happens when the phone is locked or its Wi-Fi
// connection to this Mac has just dropped.
var ErrUnreachable = errors.New("did not answer")

// unreachableRetry is how long an action waits before trying an iPhone
// that did not answer a second time.
var unreachableRetry = 2 * time.Second

// devicectl runs an action on iPhone d, trying once more when the phone
// did not answer: over Wi-Fi the first try after a quiet spell often finds
// the connection gone, and the next one opens it again.
func (t Tools) devicectl(ctx context.Context, d Device, args ...string) ([]byte, error) {
	args = append([]string{"devicectl"}, args...)
	out, err := t.run(ctx, "xcrun", args...)
	if err == nil || !unreachable(err) {
		return out, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(unreachableRetry):
	}
	out, err = t.run(ctx, "xcrun", args...)
	if err != nil && unreachable(err) {
		return nil, fmt.Errorf("%s %w. Unlock it, check that it is on the same Wi-Fi network as this Mac or connect its cable, and try again", d.Name, ErrUnreachable)
	}
	return out, err
}

// unreachable reports whether devicectl failed because it could not open
// a connection to the phone, rather than because the action failed.
func unreachable(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "CoreDeviceError error 4000") ||
		strings.Contains(msg, "connection to a remote process could not be established") ||
		strings.Contains(msg, "XPC connection to remoteService was unavailable")
}

// LogLines is how many of the most recent log lines Logs returns.
const LogLines = 400

// Launch starts the app with the given ID on d, stopping a copy that is
// already running.
func (t Tools) Launch(ctx context.Context, d Device, appID string) error {
	if err := validID(appID); err != nil {
		return err
	}
	switch {
	case d.Platform == IOS && d.Kind == Physical:
		_, err := t.devicectl(ctx, d, "device", "process", "launch", "--device", d.ID, "--terminate-existing", appID)
		return wrap(err, "launch %s on %s", appID, d.Name)
	case d.Platform == IOS && d.Kind == Simulator:
		_, err := t.run(ctx, "xcrun", "simctl", "launch", "--terminate-running-process", d.ID, appID)
		return wrap(err, "launch %s on %s", appID, d.Name)
	case d.Platform == Android:
		adb, err := t.adb()
		if err != nil {
			return err
		}
		// The launcher activity, as "package/activity" on the last line.
		out, err := t.run(ctx, adb, "-s", d.ID, "shell", "cmd", "package", "resolve-activity", "--brief", "-c", "android.intent.category.LAUNCHER", appID)
		if err != nil {
			return wrap(err, "find the launcher activity of %s", appID)
		}
		activity := lastLine(string(out))
		if !strings.HasPrefix(activity, appID+"/") {
			return fmt.Errorf("%s has no launcher activity on %s", appID, d.Name)
		}
		out, err = t.run(ctx, adb, "-s", d.ID, "shell", "am", "start", "-S", "-W", "-n", activity)
		if err != nil {
			return wrap(err, "launch %s on %s", appID, d.Name)
		}
		// am exits 0 when the start fails and prints the reason instead.
		if strings.Contains(string(out), "Error:") {
			return fmt.Errorf("launch %s on %s: %s", appID, d.Name, lastLine(string(out)))
		}
		return nil
	}
	return fmt.Errorf("launch on %s %s: %w", d.Platform, d.Kind, ErrUnsupported)
}

// Install installs a built app on d, replacing an installed copy with the
// same ID and keeping its data: a .app bundle on iPhone or a simulator, an
// .apk on Android.
func (t Tools) Install(ctx context.Context, d Device, path string) error {
	ext := strings.ToLower(filepath.Ext(strings.TrimRight(path, `/\`)))
	switch {
	case d.Platform == IOS && ext != ".app":
		return fmt.Errorf("%s is not an .app bundle", filepath.Base(path))
	case d.Platform == Android && ext != ".apk":
		return fmt.Errorf("%s is not an .apk", filepath.Base(path))
	}
	switch {
	case d.Platform == IOS && d.Kind == Physical:
		_, err := t.devicectl(ctx, d, "device", "install", "app", "--device", d.ID, path)
		return wrap(err, "install on %s", d.Name)
	case d.Platform == IOS && d.Kind == Simulator:
		_, err := t.run(ctx, "xcrun", "simctl", "install", d.ID, path)
		return wrap(err, "install on %s", d.Name)
	case d.Platform == Android:
		adb, err := t.adb()
		if err != nil {
			return err
		}
		out, err := t.run(ctx, adb, "-s", d.ID, "install", "-r", "--no-incremental", path)
		if err != nil {
			return wrap(err, "install on %s", d.Name)
		}
		if s := string(out); strings.Contains(s, "Failure") {
			return fmt.Errorf("install on %s: %s", d.Name, lastLine(s))
		}
		return nil
	}
	return fmt.Errorf("install on %s %s: %w", d.Platform, d.Kind, ErrUnsupported)
}

// Uninstall removes the app with the given ID from d, and its data.
func (t Tools) Uninstall(ctx context.Context, d Device, appID string) error {
	if err := validID(appID); err != nil {
		return err
	}
	switch {
	case d.Platform == IOS && d.Kind == Physical:
		_, err := t.devicectl(ctx, d, "device", "uninstall", "app", "--device", d.ID, appID)
		return wrap(err, "uninstall %s from %s", appID, d.Name)
	case d.Platform == IOS && d.Kind == Simulator:
		_, err := t.run(ctx, "xcrun", "simctl", "uninstall", d.ID, appID)
		return wrap(err, "uninstall %s from %s", appID, d.Name)
	case d.Platform == Android:
		adb, err := t.adb()
		if err != nil {
			return err
		}
		out, err := t.run(ctx, adb, "-s", d.ID, "uninstall", appID)
		if err != nil {
			return wrap(err, "uninstall %s from %s", appID, d.Name)
		}
		if s := string(out); !strings.Contains(s, "Success") {
			return fmt.Errorf("uninstall %s from %s: %s", appID, d.Name, lastLine(s))
		}
		return nil
	}
	return fmt.Errorf("uninstall from %s %s: %w", d.Platform, d.Kind, ErrUnsupported)
}

// Logs returns the most recent log lines of an app: on Android those of its
// running process, on a simulator those its executable wrote in the last
// ten minutes (by process name, so another process with the same
// name would show too). devicectl cannot read an iPhone's log, so for one Logs
// returns ErrUnsupported; Console.app shows it.
func (t Tools) Logs(ctx context.Context, d Device, a App) (string, error) {
	if err := validID(a.ID); err != nil {
		return "", err
	}
	switch {
	case d.Platform == IOS && d.Kind == Simulator:
		// The log records the process name; processImagePath does not match
		// the simulator's bundle path.
		process := a.Executable
		if process == "" && a.Path != "" {
			process = strings.TrimSuffix(filepath.Base(strings.TrimRight(a.Path, "/")), ".app")
		}
		if process == "" {
			return "", fmt.Errorf("no process name for %s", a.ID)
		}
		predicate := "process == " + strconv.Quote(process)
		out, err := t.run(ctx, "xcrun", "simctl", "spawn", d.ID, "log", "show", "--last", "10m", "--style", "compact", "--predicate", predicate)
		if err != nil {
			return "", wrap(err, "read the log of %s", a.ID)
		}
		return tail(string(out), LogLines), nil
	case d.Platform == Android:
		adb, err := t.adb()
		if err != nil {
			return "", err
		}
		out, err := t.run(ctx, adb, "-s", d.ID, "shell", "pidof", a.ID)
		pid := strings.Fields(string(out))
		if err != nil || len(pid) == 0 {
			return "", fmt.Errorf("%s is not running on %s; launch it to read its log", a.ID, d.Name)
		}
		out, err = t.run(ctx, adb, "-s", d.ID, "logcat", "-d", "-t", strconv.Itoa(LogLines), "--pid="+pid[0])
		if err != nil {
			return "", wrap(err, "read the log of %s", a.ID)
		}
		return string(out), nil
	case d.Platform == IOS && d.Kind == Physical:
		return "", fmt.Errorf("reading an iPhone's log: %w by devicectl; open Console.app and select %s", ErrUnsupported, d.Name)
	}
	return "", fmt.Errorf("logs on %s %s: %w", d.Platform, d.Kind, ErrUnsupported)
}

// validID rejects an app ID that could be read as a flag or does not look
// like a bundle identifier or package name.
func validID(id string) error {
	if id == "" || strings.HasPrefix(id, "-") || strings.ContainsAny(id, " \t\n/\\\"'") {
		return fmt.Errorf("invalid app ID %q", id)
	}
	return nil
}

func wrap(err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", fmt.Sprintf(format, args...), err)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n") + "\n"
}
