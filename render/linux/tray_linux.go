//go:build linux

package linux

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniWatcherBusName   = "org.kde.StatusNotifierWatcher"
	sniWatcherPath      = "/StatusNotifierWatcher"
	sniWatcherInterface = "org.kde.StatusNotifierWatcher"
	sniItemPath         = "/StatusNotifierItem"
	sniItemInterface    = "org.kde.StatusNotifierItem"
	dbusMenuPath        = "/MenuBar"
	dbusMenuInterface   = "com.canonical.dbusmenu"

	trayConnectTimeout = 2 * time.Second
)

// sniPixmap matches the StatusNotifierItem IconPixmap signature (iiay).
type sniPixmap struct {
	Width  int32
	Height int32
	Bytes  []byte
}

// sniToolTip matches the StatusNotifierItem ToolTip signature (sa(iiay)ss).
type sniToolTip struct {
	IconName    string
	IconPixmap  []sniPixmap
	Title       string
	Description string
}

// dbusMenuItem matches com.canonical.dbusmenu GetLayout's layout signature (ia{sv}av).
type dbusMenuItem struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

// dbusMenuGroupProp matches com.canonical.dbusmenu GetGroupProperties signature (ia{sv}).
type dbusMenuGroupProp struct {
	ID         int32
	Properties map[string]dbus.Variant
}

// dbusMenuEvent matches com.canonical.dbusmenu EventGroup input signature (isvu).
type dbusMenuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

type trayCallbacks struct {
	onOpen   func()
	onClose  func()
	onAction func(itemID int32)
}

// linuxTray exports a StatusNotifierItem and Canonical DBusMenu on a private
// session D-Bus connection for the primary GTK window when
// App.NotificationAreaIcon is true and a desktop StatusNotifierWatcher exists.
type linuxTray struct {
	id        string
	title     string
	callbacks trayCallbacks
	dialBus   func(context.Context) (*dbus.Conn, error)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	conn     *dbus.Conn
	closed   bool
	nextID   int32
	snapshot trayMenuSnapshot
	notifyCh chan uint32
}

func startLinuxTray(id, name string, callbacks trayCallbacks) *linuxTray {
	return startLinuxTrayWithDial(id, name, callbacks, openPrivateSessionBus)
}

func startLinuxTrayWithDial(id, name string, callbacks trayCallbacks, dial func(context.Context) (*dbus.Conn, error)) *linuxTray {
	ctx, cancel := context.WithCancel(context.Background())
	t := &linuxTray{
		id:        sanitizeTrayID(id, name),
		title:     strings.TrimSpace(name),
		callbacks: callbacks,
		dialBus:   dial,
		ctx:       ctx,
		cancel:    cancel,
		nextID:    trayItemFirstAction,
		snapshot:  trayMenuSnapshot{Revision: 1, Enabled: true},
		notifyCh:  make(chan uint32, 1),
	}
	t.wg.Add(1)
	go t.run()
	return t
}

func (t *linuxTray) sync(frame nativeframe.Frame, state menuState) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	next, changed := projectTrayMenu(frame, state, t.snapshot, &t.nextID)
	t.snapshot = next
	rev := next.Revision
	t.mu.Unlock()
	if !changed {
		return
	}
	select {
	case t.notifyCh <- rev:
	default:
		select {
		case <-t.notifyCh:
		default:
		}
		select {
		case t.notifyCh <- rev:
		default:
		}
	}
}

func (t *linuxTray) currentSnapshot() trayMenuSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.snapshot
}

func (t *linuxTray) close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.wg.Wait()
		return
	}
	t.closed = true
	conn := t.conn
	t.conn = nil
	t.mu.Unlock()
	t.cancel()
	if conn != nil {
		_ = conn.Close()
	}
	t.wg.Wait()
}

func (t *linuxTray) run() {
	defer t.wg.Done()
	dialCtx, cancel := context.WithTimeout(t.ctx, trayConnectTimeout)
	conn, err := t.dialBus(dialCtx)
	cancel()
	if err != nil || conn == nil {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = conn.Close()
		return
	}
	t.conn = conn
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		if t.conn == conn {
			t.conn = nil
		}
		t.mu.Unlock()
		_ = conn.Close()
	}()

	if err := t.exportObjects(conn); err != nil {
		return
	}

	sigCh := make(chan *dbus.Signal, 8)
	conn.Signal(sigCh)
	defer conn.RemoveSignal(sigCh)
	match := []dbus.MatchOption{
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, sniWatcherBusName),
	}
	_ = conn.AddMatchSignalContext(t.ctx, match...)
	t.registerWithWatcher(conn)

	for {
		select {
		case <-t.ctx.Done():
			return
		case rev := <-t.notifyCh:
			_ = conn.Emit(dbus.ObjectPath(dbusMenuPath), dbusMenuInterface+".LayoutUpdated", rev, trayItemRoot)
		case sig, open := <-sigCh:
			if !open {
				return
			}
			if sig != nil && sig.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(sig.Body) >= 3 {
				name, _ := sig.Body[0].(string)
				newOwner, _ := sig.Body[2].(string)
				if name == sniWatcherBusName && newOwner != "" {
					t.registerWithWatcher(conn)
				}
			}
		}
	}
}

func (t *linuxTray) registerWithWatcher(conn *dbus.Conn) {
	names := conn.Names()
	if len(names) == 0 {
		return
	}
	regCtx, cancel := context.WithTimeout(t.ctx, trayConnectTimeout)
	defer cancel()
	var owned bool
	if err := conn.BusObject().CallWithContext(regCtx, "org.freedesktop.DBus.NameHasOwner", 0, sniWatcherBusName).Store(&owned); err != nil || !owned {
		return
	}
	_ = conn.Object(sniWatcherBusName, dbus.ObjectPath(sniWatcherPath)).
		CallWithContext(regCtx, sniWatcherInterface+".RegisterStatusNotifierItem", 0, names[0]).Err
}

func (t *linuxTray) exportObjects(conn *dbus.Conn) error {
	sni := &sniHandler{tray: t}
	if err := conn.Export(sni, dbus.ObjectPath(sniItemPath), sniItemInterface); err != nil {
		return err
	}
	sniProps := prop.Map{
		sniItemInterface: {
			"Category":   {Value: "ApplicationStatus"},
			"Id":         {Value: t.id},
			"Title":      {Value: t.title},
			"Status":     {Value: "Active"},
			"WindowId":   {Value: uint32(0)},
			"IconName":   {Value: "application-x-executable"},
			"ItemIsMenu": {Value: false},
			"Menu":       {Value: dbus.ObjectPath(dbusMenuPath)},
			"ToolTip":    {Value: sniToolTip{Title: t.title}},
		},
	}
	if _, err := prop.Export(conn, dbus.ObjectPath(sniItemPath), sniProps); err != nil {
		return err
	}
	sniNode := &introspect.Node{
		Name: sniItemPath,
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:    sniItemInterface,
				Methods: introspect.Methods(sni),
				Properties: []introspect.Property{
					{Name: "Category", Type: "s", Access: "read"},
					{Name: "Id", Type: "s", Access: "read"},
					{Name: "Title", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "WindowId", Type: "u", Access: "read"},
					{Name: "IconName", Type: "s", Access: "read"},
					{Name: "ItemIsMenu", Type: "b", Access: "read"},
					{Name: "Menu", Type: "o", Access: "read"},
					{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read"},
				},
			},
		},
	}
	if err := conn.Export(introspect.NewIntrospectable(sniNode), dbus.ObjectPath(sniItemPath), "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	menu := &dbusMenuHandler{tray: t}
	if err := conn.Export(menu, dbus.ObjectPath(dbusMenuPath), dbusMenuInterface); err != nil {
		return err
	}
	menuProps := prop.Map{
		dbusMenuInterface: {
			"Version":       {Value: uint32(3)},
			"TextDirection": {Value: "ltr"},
			"Status":        {Value: "normal"},
			"IconThemePath": {Value: []string{}},
		},
	}
	if _, err := prop.Export(conn, dbus.ObjectPath(dbusMenuPath), menuProps); err != nil {
		return err
	}
	menuNode := &introspect.Node{
		Name: dbusMenuPath,
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:    dbusMenuInterface,
				Methods: introspect.Methods(menu),
				Properties: []introspect.Property{
					{Name: "Version", Type: "u", Access: "read"},
					{Name: "TextDirection", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "IconThemePath", Type: "as", Access: "read"},
				},
				Signals: []introspect.Signal{
					{
						Name: "LayoutUpdated",
						Args: []introspect.Arg{
							{Name: "revision", Type: "u"},
							{Name: "parent", Type: "i"},
						},
					},
				},
			},
		},
	}
	return conn.Export(introspect.NewIntrospectable(menuNode), dbus.ObjectPath(dbusMenuPath), "org.freedesktop.DBus.Introspectable")
}

type sniHandler struct {
	tray *linuxTray
}

func (h *sniHandler) Activate(x, y int32) *dbus.Error {
	if h.tray.callbacks.onOpen != nil {
		h.tray.callbacks.onOpen()
	}
	return nil
}

func (h *sniHandler) SecondaryActivate(x, y int32) *dbus.Error {
	return nil
}

func (h *sniHandler) ContextMenu(x, y int32) *dbus.Error {
	return nil
}

func (h *sniHandler) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

type dbusMenuHandler struct {
	tray *linuxTray
}

func filterMenuProps(all map[string]dbus.Variant, want []string) map[string]dbus.Variant {
	if len(want) == 0 {
		return all
	}
	out := make(map[string]dbus.Variant, len(want))
	for _, k := range want {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	return out
}

func buildDBusMenuItems(snap trayMenuSnapshot, propertyNames []string) (dbusMenuItem, map[int32]map[string]dbus.Variant) {
	byID := map[int32]map[string]dbus.Variant{}
	makeLeaf := func(id int32, props map[string]dbus.Variant) dbus.Variant {
		filtered := filterMenuProps(props, propertyNames)
		byID[id] = filtered
		return dbus.MakeVariant(dbusMenuItem{ID: id, Properties: filtered})
	}
	children := []dbus.Variant{
		makeLeaf(trayItemOpen, map[string]dbus.Variant{
			"label":   dbus.MakeVariant("Open"),
			"enabled": dbus.MakeVariant(true),
			"visible": dbus.MakeVariant(true),
		}),
	}
	if len(snap.Entries) > 0 {
		children = append(children, makeLeaf(trayItemSepTop, map[string]dbus.Variant{
			"type":    dbus.MakeVariant("separator"),
			"visible": dbus.MakeVariant(true),
		}))
		for _, entry := range snap.Entries {
			children = append(children, makeLeaf(entry.ID, map[string]dbus.Variant{
				"label":   dbus.MakeVariant(entry.Label),
				"enabled": dbus.MakeVariant(snap.Enabled),
				"visible": dbus.MakeVariant(true),
			}))
		}
	}
	children = append(children,
		makeLeaf(trayItemSepBottom, map[string]dbus.Variant{
			"type":    dbus.MakeVariant("separator"),
			"visible": dbus.MakeVariant(true),
		}),
		makeLeaf(trayItemClose, map[string]dbus.Variant{
			"label":   dbus.MakeVariant("Close"),
			"enabled": dbus.MakeVariant(true),
			"visible": dbus.MakeVariant(true),
		}),
	)
	rootProps := filterMenuProps(map[string]dbus.Variant{
		"children-display": dbus.MakeVariant("submenu"),
	}, propertyNames)
	byID[trayItemRoot] = rootProps
	return dbusMenuItem{ID: trayItemRoot, Properties: rootProps, Children: children}, byID
}

func (h *dbusMenuHandler) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, dbusMenuItem, *dbus.Error) {
	snap := h.tray.currentSnapshot()
	root, byID := buildDBusMenuItems(snap, propertyNames)
	if parentID != trayItemRoot {
		props, ok := byID[parentID]
		if !ok {
			return snap.Revision, dbusMenuItem{ID: parentID, Properties: map[string]dbus.Variant{}}, nil
		}
		return snap.Revision, dbusMenuItem{ID: parentID, Properties: props}, nil
	}
	if recursionDepth == 0 {
		root.Children = nil
	}
	return snap.Revision, root, nil
}

func (h *dbusMenuHandler) GetGroupProperties(ids []int32, propertyNames []string) ([]dbusMenuGroupProp, *dbus.Error) {
	snap := h.tray.currentSnapshot()
	_, byID := buildDBusMenuItems(snap, propertyNames)
	out := make([]dbusMenuGroupProp, 0, len(ids))
	for _, id := range ids {
		if props, ok := byID[id]; ok {
			out = append(out, dbusMenuGroupProp{ID: id, Properties: props})
		}
	}
	return out, nil
}

func (h *dbusMenuHandler) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	snap := h.tray.currentSnapshot()
	_, byID := buildDBusMenuItems(snap, []string{name})
	if props, ok := byID[id]; ok {
		if v, exists := props[name]; exists {
			return v, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (h *dbusMenuHandler) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	switch {
	case id == trayItemOpen:
		if h.tray.callbacks.onOpen != nil {
			h.tray.callbacks.onOpen()
		}
	case id == trayItemClose:
		if h.tray.callbacks.onClose != nil {
			h.tray.callbacks.onClose()
		}
	case id >= trayItemFirstAction:
		if h.tray.callbacks.onAction != nil {
			h.tray.callbacks.onAction(id)
		}
	}
	return nil
}

func (h *dbusMenuHandler) EventGroup(events []dbusMenuEvent) ([]int32, *dbus.Error) {
	for _, ev := range events {
		_ = h.Event(ev.ID, ev.EventID, ev.Data, ev.Timestamp)
	}
	return nil, nil
}

func (h *dbusMenuHandler) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (h *dbusMenuHandler) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}

func openPrivateSessionBus(ctx context.Context) (*dbus.Conn, error) {
	socket, err := xdg.DialSessionBus(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := dbus.DialUnix(socket)
	if err != nil {
		_ = socket.Close()
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	uid := strconv.Itoa(os.Geteuid())
	if err = conn.Auth([]dbus.Auth{dbus.AuthExternal(uid)}); err == nil {
		err = conn.Hello()
	}
	stop()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// startTray attaches a StatusNotifierItem + DBusMenu tray icon to the primary
// GTK window when NotificationAreaIcon is enabled.
func (w *window) startTray() {
	if !w.app.NotificationAreaIcon || w.route != "" || w.tray != nil {
		return
	}
	id := w.id
	w.tray = startLinuxTray(w.app.ID, w.app.Name, trayCallbacks{
		onOpen: func() {
			post(func() {
				if cur := windows[id]; cur != nil && !cur.closing && cur.win != 0 {
					gtkWindowPresent(cur.top())
				}
			})
		},
		onClose: func() {
			post(func() {
				if cur := windows[id]; cur != nil && !cur.closing && cur.win != 0 {
					gtkWindowPresent(cur.top())
					if cur.fileProgress == nil && len(cur.fileDialogs) == 0 && len(cur.nativeDialogs) == 0 {
						cur.requestClose()
					}
				}
			})
		},
		onAction: func(itemID int32) {
			post(func() {
				cur := windows[id]
				if cur == nil || cur.closing || cur.win == 0 || cur.tray == nil || cur.controller == nil {
					return
				}
				level, actionID, ok := resolveTrayAction(cur.tray.currentSnapshot(), cur.frame, itemID, cur.menuState())
				if !ok {
					return
				}
				gtkWindowPresent(cur.win)
				cur.remaskAll()
				cur.controller.Action(level, actionID)
			})
		},
	})
	w.syncTray()
}

func (w *window) syncTray() {
	if w.tray == nil || w.route != "" {
		return
	}
	w.tray.sync(w.frame, w.menuState())
}

func (w *window) stopTray() {
	if w.tray != nil {
		tray := w.tray
		w.tray = nil
		tray.close()
	}
}
