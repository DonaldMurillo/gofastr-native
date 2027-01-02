//go:build linux

package xdg

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

// DialSessionBus connects to an existing local Unix session bus without
// invoking an autolaunch helper or reading an address from the filesystem.
func DialSessionBus(ctx context.Context) (*net.UnixConn, error) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" || address == "autolaunch:" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(dir) {
			dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		}
		address = "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus"))
	}

	var dialer net.Dialer
	lastErr := errors.New("dbus: no local Unix session bus address")
	for candidate := range strings.SplitSeq(address, ";") {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		options, ok := strings.CutPrefix(candidate, "unix:")
		if !ok {
			continue
		}
		var path, abstract string
		for option := range strings.SplitSeq(options, ",") {
			key, value, _ := strings.Cut(option, "=")
			switch key {
			case "path":
				path = value
			case "abstract":
				abstract = value
			}
		}
		var name string
		switch {
		case path != "" && abstract == "":
			name = path
		case path == "" && abstract != "":
			name = "@" + abstract
		default:
			continue
		}
		name, err := dbus.UnescapeBusAddressValue(name)
		if err != nil {
			lastErr = err
			continue
		}
		if abstract == "" && !filepath.IsAbs(name) {
			continue
		}
		socket, err := dialer.DialContext(ctx, "unix", name)
		if err == nil {
			return socket.(*net.UnixConn), nil
		}
		lastErr = err
	}
	return nil, lastErr
}
