//go:build linux

package desktop

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

func platformFileDialogs(ctx context.Context) fileDialogs {
	version := portalFileChooserVersion(ctx, connectDBusPortalProbe)
	return buildPortalFileDialogs(ctx, version, connectDBusPortalRequest)
}

func platformFileDropsAvailable() bool { return false }

// dialPortalSessionBus connects to an existing local session bus. It never
// invokes an autolaunch helper or reads an address from the filesystem.
func dialPortalSessionBus(ctx context.Context) (*net.UnixConn, error) {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" || address == "autolaunch:" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(dir) {
			dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		}
		address = "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus"))
	}

	var dialer net.Dialer
	lastErr := errors.New("portal: no local Unix session bus address")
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

func openPrivateSessionBus(ctx context.Context, probe bool) (*dbusPortalClient, error) {
	socket, err := dialPortalSessionBus(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := dbus.DialUnix(socket)
	if err != nil {
		_ = socket.Close()
		return nil, err
	}
	// Close the socket directly to interrupt reads and writes inside Auth and
	// Hello. EXTERNAL uses Unix peer credentials without reading a cookie file.
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	uid := strconv.Itoa(os.Geteuid())
	if err = conn.Auth([]dbus.Auth{dbus.AuthExternal(uid)}); err == nil {
		err = conn.Hello()
	}
	if !probe {
		// The request connection must outlive setup and chooser cancellation so
		// its caller can still send Request.Close with a fresh context.
		stop()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	return &dbusPortalClient{conn: conn, stopContext: stop}, nil
}

type dbusPortalClient struct {
	conn        *dbus.Conn
	stopContext func() bool
}

func connectDBusPortalProbe(ctx context.Context) (portalProbeClient, error) {
	client, err := openPrivateSessionBus(ctx, true)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func connectDBusPortalRequest(ctx context.Context) (portalRequestClient, error) {
	setup, cancel := context.WithTimeout(ctx, portalConnectTimeout)
	defer cancel()
	client, err := openPrivateSessionBus(setup, false)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (c *dbusPortalClient) Close() error {
	c.stopContext()
	return c.conn.Close()
}

func (c *dbusPortalClient) NameHasOwner(ctx context.Context, name string) (bool, error) {
	var owned bool
	err := c.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name).Store(&owned)
	return owned, err
}

func (c *dbusPortalClient) ListActivatableNames(ctx context.Context) ([]string, error) {
	var names []string
	err := c.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.ListActivatableNames", 0).Store(&names)
	return names, err
}

func (c *dbusPortalClient) FileChooserVersion(ctx context.Context) (uint32, error) {
	var value dbus.Variant
	err := c.conn.Object(portalBusName, dbus.ObjectPath(portalObjectPath)).
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, portalFileChooserInterface, "version").
		Store(&value)
	if err != nil {
		return 0, err
	}
	version, ok := value.Value().(uint32)
	if !ok {
		return 0, errors.New("portal: FileChooser version property is not uint32")
	}
	return version, nil
}

func (c *dbusPortalClient) UniqueName() string {
	names := c.conn.Names()
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func (c *dbusPortalClient) SubscribeResponses(ctx context.Context, _ string) (<-chan portalResponse, func(), error) {
	sigCh := make(chan *dbus.Signal, 8)
	c.conn.Signal(sigCh)
	match := []dbus.MatchOption{
		dbus.WithMatchSender(portalBusName),
		dbus.WithMatchInterface(portalRequestInterface),
		dbus.WithMatchMember("Response"),
		dbus.WithMatchPathNamespace(dbus.ObjectPath(portalRequestPathNamespace)),
	}
	if err := c.conn.AddMatchSignalContext(ctx, match...); err != nil {
		c.conn.RemoveSignal(sigCh)
		return nil, nil, err
	}

	out := make(chan portalResponse, 8)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case sig, open := <-sigCh:
				if !open {
					return
				}
				resp, ok := decodeDBusPortalResponse(sig)
				if !ok {
					continue
				}
				select {
				case out <- resp:
				case <-done:
					return
				}
			}
		}
	}()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			close(done)
			c.conn.RemoveSignal(sigCh)
			removeCtx, cancel := context.WithTimeout(context.Background(), portalCloseTimeout)
			defer cancel()
			_ = c.conn.RemoveMatchSignalContext(removeCtx, match...)
		})
	}
	return out, unsubscribe, nil
}

func decodeDBusPortalResponse(sig *dbus.Signal) (portalResponse, bool) {
	if sig == nil || sig.Name != portalRequestInterface+".Response" || len(sig.Body) < 2 {
		return portalResponse{}, false
	}
	code, ok := sig.Body[0].(uint32)
	if !ok {
		return portalResponse{}, false
	}
	results, ok := sig.Body[1].(map[string]dbus.Variant)
	if !ok {
		return portalResponse{}, false
	}
	resp := portalResponse{Path: string(sig.Path), Code: code}
	if raw, found := results["uris"]; found {
		if uris, ok := raw.Value().([]string); ok {
			resp.URIs = uris
			resp.HasURIs = true
		}
	}
	return resp, true
}

func (c *dbusPortalClient) OpenFile(ctx context.Context, parentWindow, title string, options portalOpenOptions) (string, error) {
	opts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(options.HandleToken),
		"modal":        dbus.MakeVariant(options.Modal),
		"multiple":     dbus.MakeVariant(options.Multiple),
	}
	if options.Directory {
		opts["directory"] = dbus.MakeVariant(true)
	}
	if len(options.Filters) > 0 {
		opts["filters"] = dbus.MakeVariant(options.Filters)
	}
	var handle dbus.ObjectPath
	err := c.conn.Object(portalBusName, dbus.ObjectPath(portalObjectPath)).
		CallWithContext(ctx, portalFileChooserInterface+".OpenFile", 0, parentWindow, title, opts).
		Store(&handle)
	return string(handle), err
}

func (c *dbusPortalClient) SaveFile(ctx context.Context, parentWindow, title string, options portalSaveOptions) (string, error) {
	opts := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(options.HandleToken),
		"modal":        dbus.MakeVariant(options.Modal),
	}
	if options.CurrentName != "" {
		opts["current_name"] = dbus.MakeVariant(options.CurrentName)
	}
	if len(options.Filters) > 0 {
		opts["filters"] = dbus.MakeVariant(options.Filters)
	}
	var handle dbus.ObjectPath
	err := c.conn.Object(portalBusName, dbus.ObjectPath(portalObjectPath)).
		CallWithContext(ctx, portalFileChooserInterface+".SaveFile", 0, parentWindow, title, opts).
		Store(&handle)
	return string(handle), err
}

func (c *dbusPortalClient) CloseRequest(ctx context.Context, requestPath string) error {
	return c.conn.Object(portalBusName, dbus.ObjectPath(requestPath)).
		CallWithContext(ctx, portalRequestInterface+".Close", 0).Err
}
