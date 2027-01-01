//go:build linux

package desktop

// AT-SPI2 bridge for the GPU window on Linux.
//
// The window paints its controls with OpenGL, so without help Orca and
// other assistive tools see an empty frame. The bridge publishes the
// scene snapshot (accSnapshot) on the accessibility bus in pure Go over
// godbus, with no cgo and no ATK:
//
//  1. It asks the session bus's org.a11y.Bus for the accessibility bus
//     address (or reads AT_SPI_BUS_ADDRESS), connects to it, and exports
//     the tree under /org/a11y/atspi/accessible.
//  2. It embeds the application root in the desktop by calling
//     org.a11y.atspi.Socket.Embed on the registry.
//  3. Each frame it diffs the snapshot against the last one and emits
//     org.a11y.atspi.Event.Object and Event.Window signals.
//
// The tree is: application (root) > frame (the window) > the snapshot's
// elements, nested by their Parent index. Method calls arrive on godbus
// goroutines and read the tree under the bridge's mutex; actions
// (Action, EditableText, Selection, GrabFocus) are queued and run on the
// UI thread from Update through accActions, like the Windows bridge.
//
// NO_AT_BRIDGE=1 turns the bridge off, as it does for GTK.

import (
	"image"
	"os"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/godbus/dbus/v5"
	"github.com/hajimehoshi/ebiten/v2"
)

const (
	atspiPathPrefix = dbus.ObjectPath("/org/a11y/atspi/accessible")
	atspiRootPath   = atspiPathPrefix + "/root"
	atspiFramePath  = atspiPathPrefix + "/window"
	atspiNullPath   = dbus.ObjectPath("/org/a11y/atspi/null")
	atspiCachePath  = dbus.ObjectPath("/org/a11y/atspi/cache")
	atspiRegistry   = "org.a11y.atspi.Registry"
)

// atspiRef is an AT-SPI object reference, D-Bus type (so).
type atspiRef struct {
	Name string
	Path dbus.ObjectPath
}

type atspiRelation struct {
	Type    uint32
	Targets []atspiRef
}

type atspiActionEntry struct {
	Name, Description, KeyBinding string
}

// atspiCacheItem is one entry of Cache.GetItems,
// a((so)(so)(so)iiassusau). The bridge sends none: clients fetch
// properties on demand.
type atspiCacheItem struct {
	Ref, App, Parent  atspiRef
	Index, ChildCount int32
	Interfaces        []string
	Name              string
	Role              uint32
	Description       string
	States            []uint32
}

var (
	atspiErrUnknownObject = dbus.NewError("org.freedesktop.DBus.Error.UnknownObject", []any{"the accessible object no longer exists"})
	atspiErrNotSupported  = dbus.NewError("org.freedesktop.DBus.Error.NotSupported", []any{"the accessible object does not implement this interface"})
	atspiErrUnknownProp   = dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"unknown property"})
)

type atspiBridge struct {
	actions accActions
	events  chan []atspiEvent
	done    chan struct{}

	mu      sync.Mutex
	conn    *dbus.Conn
	name    string // the bridge's unique name on the accessibility bus
	tree    *atspiTree
	desktop atspiRef
	appID   int32
	queue   []accPending
	closed  bool
}

func newATSPIBridge(actions accActions) *atspiBridge {
	return &atspiBridge{
		actions: actions,
		events:  make(chan []atspiEvent, 64),
		done:    make(chan struct{}),
		tree:    newATSPITree(),
	}
}

// atspiBusAddress returns the accessibility bus address.
func atspiBusAddress() (string, error) {
	if addr := os.Getenv("AT_SPI_BUS_ADDRESS"); addr != "" {
		return addr, nil
	}
	session, err := dbus.SessionBusPrivate()
	if err != nil {
		return "", err
	}
	defer session.Close()
	if err := session.Auth(nil); err != nil {
		return "", err
	}
	if err := session.Hello(); err != nil {
		return "", err
	}
	var addr string
	err = session.Object("org.a11y.Bus", "/org/a11y/bus").Call("org.a11y.Bus.GetAddress", 0).Store(&addr)
	return addr, err
}

// connect joins the accessibility bus, exports the tree and embeds the
// application in the desktop. It blocks on the bus, so the window runs
// it on its own goroutine.
func (b *atspiBridge) connect() error {
	addr, err := atspiBusAddress()
	if err != nil {
		return err
	}
	conn, err := dbus.Connect(addr)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return conn.Close()
	}
	b.conn, b.name = conn, conn.Names()[0]
	b.mu.Unlock()
	exports := []struct {
		v     any
		iface string
	}{
		{atspiAccessibleHandler{b}, atspiAccessible},
		{atspiApplicationHandler{b}, atspiApplication},
		{atspiComponentHandler{b}, atspiComponent},
		{atspiActionHandler{b}, atspiAction},
		{atspiTextHandler{b}, atspiText},
		{atspiEditableHandler{b}, atspiEditableText},
		{atspiSelectionHandler{b}, atspiSelection},
		{atspiPropertiesHandler{b}, "org.freedesktop.DBus.Properties"},
	}
	for _, e := range exports {
		if err := conn.ExportSubtree(e.v, atspiPathPrefix, e.iface); err != nil {
			conn.Close()
			return err
		}
	}
	if err := conn.Export(atspiCacheHandler{}, atspiCachePath, "org.a11y.atspi.Cache"); err != nil {
		conn.Close()
		return err
	}
	go b.send(conn)
	var desktop atspiRef
	err = conn.Object(atspiRegistry, atspiRootPath).Call("org.a11y.atspi.Socket.Embed", 0, atspiRef{b.name, atspiRootPath}).Store(&desktop)
	if err != nil {
		b.close()
		return err
	}
	b.mu.Lock()
	b.desktop = desktop
	b.mu.Unlock()
	return nil
}

// send emits event batches in order, off the UI thread.
func (b *atspiBridge) send(conn *dbus.Conn) {
	for {
		select {
		case <-b.done:
			return
		case batch := <-b.events:
			for _, ev := range batch {
				var value any = ev.value
				if n, ok := ev.value.(atspiNode); ok {
					value = b.ref(n)
				}
				conn.Emit(b.path(ev.node), "org.a11y.atspi.Event."+ev.class+"."+ev.member,
					ev.minor, ev.d1, ev.d2, dbus.MakeVariant(value), map[string]dbus.Variant{})
			}
		}
	}
}

// close leaves the accessibility bus. The registry drops the application
// when its connection goes.
func (b *atspiBridge) close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	conn := b.conn
	b.mu.Unlock()
	close(b.done)
	if conn != nil {
		conn.Close()
	}
}

// publish installs a snapshot and queues the events it raises. Call it on
// the UI thread.
func (b *atspiBridge) publish(snap accSnapshot, active bool, origin image.Point, scale float64) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	t := b.tree
	t.origin, t.scale = origin, scale
	if t.snap.Elements != nil && snap.State == t.snap.State && snap.Structure == t.snap.Structure &&
		snap.Title == t.snap.Title && active == t.active {
		b.mu.Unlock()
		return
	}
	events := t.diff(snap, active)
	connected := b.conn != nil
	b.mu.Unlock()
	if connected && len(events) > 0 {
		select {
		case b.events <- events:
		default: // the bus is not keeping up; drop rather than stall the window
		}
	}
}

// enqueue records an action from a bus goroutine and wakes the window.
func (b *atspiBridge) enqueue(p accPending) bool {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return false
	}
	b.queue = append(b.queue, p)
	b.mu.Unlock()
	if b.actions.Wake != nil {
		b.actions.Wake()
	}
	return true
}

// drain runs queued actions on the UI thread and reports whether any ran.
func (b *atspiBridge) drain() bool {
	b.mu.Lock()
	items := b.queue
	b.queue = nil
	b.mu.Unlock()
	for _, it := range items {
		b.actions.run(it)
	}
	return len(items) > 0
}

func (b *atspiBridge) path(n atspiNode) dbus.ObjectPath {
	switch n.kind {
	case atspiRootNode:
		return atspiRootPath
	case atspiFrameNode:
		return atspiFramePath
	}
	return atspiPathPrefix + "/" + dbus.ObjectPath(strconv.FormatUint(uint64(n.id), 10))
}

func (b *atspiBridge) ref(n atspiNode) atspiRef { return atspiRef{b.name, b.path(n)} }

func (b *atspiBridge) nullRef() atspiRef { return atspiRef{b.name, atspiNullPath} }

// lookupLocked resolves the message's object path to a live node.
func (b *atspiBridge) lookupLocked(msg dbus.Message) (atspiNode, *dbus.Error) {
	path, _ := msg.Headers[dbus.FieldPath].Value().(dbus.ObjectPath)
	switch path {
	case atspiRootPath:
		return atspiNode{kind: atspiRootNode}, nil
	case atspiFramePath:
		return atspiNode{kind: atspiFrameNode}, nil
	}
	rest, ok := strings.CutPrefix(string(path), string(atspiPathPrefix)+"/")
	if !ok {
		return atspiNode{}, atspiErrUnknownObject
	}
	id, err := strconv.ParseUint(rest, 10, 32)
	if err != nil {
		return atspiNode{}, atspiErrUnknownObject
	}
	n := atspiNode{kind: atspiElementNode, id: uint32(id)}
	if _, _, ok := b.tree.element(n.id); !ok {
		return atspiNode{}, atspiErrUnknownObject
	}
	return n, nil
}

// with runs fn under the lock with the message's node.
func (b *atspiBridge) with(msg dbus.Message, fn func(n atspiNode, e accElement) *dbus.Error) *dbus.Error {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, err := b.lookupLocked(msg)
	if err != nil {
		return err
	}
	var e accElement
	if n.kind == atspiElementNode {
		e, _, _ = b.tree.element(n.id)
	}
	return fn(n, e)
}

// element is with for interfaces only elements implement.
func (b *atspiBridge) element(msg dbus.Message, iface string, fn func(n atspiNode, e accElement)) *dbus.Error {
	return b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		if n.kind != atspiElementNode || !atspiImplements(e, iface) {
			return atspiErrNotSupported
		}
		fn(n, e)
		return nil
	})
}

func atspiImplements(e accElement, iface string) bool {
	for _, have := range atspiInterfaces(e) {
		if have == iface {
			return true
		}
	}
	return false
}

func (b *atspiBridge) nameLocked(n atspiNode, e accElement) string {
	switch n.kind {
	case atspiRootNode:
		return atspiAppName(b.tree.snap.Title, os.Args[0])
	case atspiFrameNode:
		return b.tree.snap.Title
	}
	return e.Name
}

func (b *atspiBridge) roleLocked(n atspiNode, e accElement) uint32 {
	switch n.kind {
	case atspiRootNode:
		return atspiRoleApplication
	case atspiFrameNode:
		return atspiRoleFrame
	}
	if e.Password {
		return atspiRolePasswordText
	}
	return atspiRole(e.Role)
}

func (b *atspiBridge) parentLocked(n atspiNode) atspiRef {
	if p, ok := b.tree.parent(n); ok {
		return b.ref(p)
	}
	if b.desktop.Name != "" {
		return b.desktop
	}
	return b.nullRef()
}

func atspiLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(key); v != "" {
			v, _, _ = strings.Cut(v, ".")
			return v
		}
	}
	return "C"
}

// ---- org.a11y.atspi.Accessible ----

type atspiAccessibleHandler struct{ b *atspiBridge }

func (h atspiAccessibleHandler) GetChildAtIndex(msg dbus.Message, index int32) (atspiRef, *dbus.Error) {
	var out atspiRef
	err := h.b.with(msg, func(n atspiNode, _ accElement) *dbus.Error {
		children := h.b.tree.childNodes(n)
		if index < 0 || int(index) >= len(children) {
			out = h.b.nullRef()
		} else {
			out = h.b.ref(children[index])
		}
		return nil
	})
	return out, err
}

func (h atspiAccessibleHandler) GetChildren(msg dbus.Message) ([]atspiRef, *dbus.Error) {
	out := []atspiRef{}
	err := h.b.with(msg, func(n atspiNode, _ accElement) *dbus.Error {
		for _, c := range h.b.tree.childNodes(n) {
			out = append(out, h.b.ref(c))
		}
		return nil
	})
	return out, err
}

func (h atspiAccessibleHandler) GetIndexInParent(msg dbus.Message) (int32, *dbus.Error) {
	var out int32
	err := h.b.with(msg, func(n atspiNode, _ accElement) *dbus.Error {
		out = int32(h.b.tree.indexInParent(n))
		return nil
	})
	return out, err
}

func (h atspiAccessibleHandler) GetRelationSet(msg dbus.Message) ([]atspiRelation, *dbus.Error) {
	return []atspiRelation{}, h.b.with(msg, func(atspiNode, accElement) *dbus.Error { return nil })
}

func (h atspiAccessibleHandler) GetRole(msg dbus.Message) (uint32, *dbus.Error) {
	var out uint32
	err := h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		out = h.b.roleLocked(n, e)
		return nil
	})
	return out, err
}

func (h atspiAccessibleHandler) GetRoleName(msg dbus.Message) (string, *dbus.Error) {
	role, err := h.GetRole(msg)
	return atspiRoleName(role), err
}

func (h atspiAccessibleHandler) GetLocalizedRoleName(msg dbus.Message) (string, *dbus.Error) {
	return h.GetRoleName(msg)
}

func (h atspiAccessibleHandler) GetState(msg dbus.Message) ([]uint32, *dbus.Error) {
	var out atspiStateSet
	err := h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		switch n.kind {
		case atspiFrameNode:
			out = atspiFrameStates(h.b.tree.active)
		case atspiElementNode:
			out = atspiStates(e)
		}
		return nil
	})
	return out[:], err
}

func (h atspiAccessibleHandler) GetAttributes(msg dbus.Message) (map[string]string, *dbus.Error) {
	out := map[string]string{}
	err := h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		if n.kind == atspiElementNode {
			out = atspiAttributes(e)
		} else {
			out["toolkit"] = "gofastr"
		}
		return nil
	})
	return out, err
}

func (h atspiAccessibleHandler) GetApplication(msg dbus.Message) (atspiRef, *dbus.Error) {
	return h.b.ref(atspiNode{kind: atspiRootNode}), h.b.with(msg, func(atspiNode, accElement) *dbus.Error { return nil })
}

func (h atspiAccessibleHandler) GetInterfaces(msg dbus.Message) ([]string, *dbus.Error) {
	var out []string
	err := h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		switch n.kind {
		case atspiRootNode:
			out = []string{atspiAccessible, atspiApplication}
		case atspiFrameNode:
			out = []string{atspiAccessible, atspiComponent}
		default:
			out = atspiInterfaces(e)
		}
		return nil
	})
	return out, err
}

// ---- org.a11y.atspi.Application ----

type atspiApplicationHandler struct{ b *atspiBridge }

func (h atspiApplicationHandler) GetLocale(msg dbus.Message, lctype uint32) (string, *dbus.Error) {
	return atspiLocale(), nil
}

// ---- org.a11y.atspi.Component ----

type atspiComponentHandler struct{ b *atspiBridge }

func (h atspiComponentHandler) component(msg dbus.Message, fn func(n atspiNode, e accElement)) *dbus.Error {
	return h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		if n.kind == atspiRootNode {
			return atspiErrNotSupported
		}
		fn(n, e)
		return nil
	})
}

// atspiRect is D-Bus type (iiii).
type atspiRect struct{ X, Y, Width, Height int32 }

func (h atspiComponentHandler) extents(msg dbus.Message, coord uint32) (atspiRect, *dbus.Error) {
	var r atspiRect
	err := h.component(msg, func(n atspiNode, _ accElement) { r.X, r.Y, r.Width, r.Height = h.b.tree.extents(n, coord) })
	return r, err
}

func (h atspiComponentHandler) GetExtents(msg dbus.Message, coord uint32) (atspiRect, *dbus.Error) {
	return h.extents(msg, coord)
}

func (h atspiComponentHandler) GetPosition(msg dbus.Message, coord uint32) (int32, int32, *dbus.Error) {
	r, err := h.extents(msg, coord)
	return r.X, r.Y, err
}

func (h atspiComponentHandler) GetSize(msg dbus.Message) (int32, int32, *dbus.Error) {
	r, err := h.extents(msg, atspiCoordWindow)
	return r.Width, r.Height, err
}

func (h atspiComponentHandler) Contains(msg dbus.Message, x, y int32, coord uint32) (bool, *dbus.Error) {
	var in bool
	err := h.component(msg, func(n atspiNode, _ accElement) {
		ex, ey, ew, eh := h.b.tree.extents(n, coord)
		in = x >= ex && y >= ey && x < ex+ew && y < ey+eh
	})
	return in, err
}

func (h atspiComponentHandler) GetAccessibleAtPoint(msg dbus.Message, x, y int32, coord uint32) (atspiRef, *dbus.Error) {
	out := h.b.nullRef()
	err := h.component(msg, func(n atspiNode, _ accElement) {
		if found, ok := h.b.tree.at(n, x, y, coord); ok {
			out = h.b.ref(found)
		}
	})
	return out, err
}

func (h atspiComponentHandler) GetLayer(msg dbus.Message) (uint32, *dbus.Error) {
	layer := uint32(atspiLayerWidget)
	err := h.component(msg, func(n atspiNode, _ accElement) {
		if n.kind == atspiFrameNode {
			layer = atspiLayerWindow
		}
	})
	return layer, err
}

func (h atspiComponentHandler) GetMDIZOrder(msg dbus.Message) (int16, *dbus.Error) {
	return 0, h.component(msg, func(atspiNode, accElement) {})
}

func (h atspiComponentHandler) GetAlpha(msg dbus.Message) (float64, *dbus.Error) {
	return 1, h.component(msg, func(atspiNode, accElement) {})
}

// GrabFocus moves the keyboard focus to a focusable element.
func (h atspiComponentHandler) GrabFocus(msg dbus.Message) (bool, *dbus.Error) {
	var p accPending
	ok := false
	err := h.component(msg, func(n atspiNode, e accElement) {
		if n.kind != atspiElementNode || !e.Focusable || !e.Enabled {
			return
		}
		ok = true
		p = accPending{verb: "focus", key: e.Key}
		if e.Role == accMenuItemRole {
			p = accPending{verb: "menu-focus", key: e.Key, row: e.Row}
		}
	})
	if err != nil || !ok {
		return false, err
	}
	return h.b.enqueue(p), nil
}

// The window lays its controls out itself; Component cannot move them.
func (h atspiComponentHandler) SetExtents(msg dbus.Message, x, y, w, ht int32, coord uint32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiComponentHandler) SetPosition(msg dbus.Message, x, y int32, coord uint32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiComponentHandler) SetSize(msg dbus.Message, w, ht int32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiComponentHandler) ScrollTo(msg dbus.Message, kind uint32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiComponentHandler) ScrollToPoint(msg dbus.Message, coord uint32, x, y int32) (bool, *dbus.Error) {
	return false, nil
}

// ---- org.a11y.atspi.Action ----

type atspiActionHandler struct{ b *atspiBridge }

func (h atspiActionHandler) action(msg dbus.Message, i int32, field func(atspiActionInfo) string) (string, *dbus.Error) {
	var out string
	err := h.b.element(msg, atspiAction, func(_ atspiNode, e accElement) {
		if actions := atspiActions(e); i >= 0 && int(i) < len(actions) {
			out = field(actions[i])
		}
	})
	return out, err
}

func (h atspiActionHandler) GetName(msg dbus.Message, i int32) (string, *dbus.Error) {
	return h.action(msg, i, func(a atspiActionInfo) string { return a.Name })
}

func (h atspiActionHandler) GetLocalizedName(msg dbus.Message, i int32) (string, *dbus.Error) {
	return h.GetName(msg, i)
}

func (h atspiActionHandler) GetDescription(msg dbus.Message, i int32) (string, *dbus.Error) {
	return h.action(msg, i, func(a atspiActionInfo) string { return a.Description })
}

func (h atspiActionHandler) GetKeyBinding(msg dbus.Message, i int32) (string, *dbus.Error) {
	return h.action(msg, i, func(atspiActionInfo) string { return "" })
}

func (h atspiActionHandler) GetActions(msg dbus.Message) ([]atspiActionEntry, *dbus.Error) {
	out := []atspiActionEntry{}
	err := h.b.element(msg, atspiAction, func(_ atspiNode, e accElement) {
		for _, a := range atspiActions(e) {
			out = append(out, atspiActionEntry{a.Name, a.Description, ""})
		}
	})
	return out, err
}

func (h atspiActionHandler) DoAction(msg dbus.Message, i int32) (bool, *dbus.Error) {
	var p accPending
	ok := false
	err := h.b.element(msg, atspiAction, func(_ atspiNode, e accElement) {
		p, ok = atspiDoAction(e, int(i))
	})
	if err != nil || !ok {
		return false, err
	}
	return h.b.enqueue(p), nil
}

// ---- org.a11y.atspi.Text ----

type atspiTextHandler struct{ b *atspiBridge }

func (h atspiTextHandler) text(msg dbus.Message, fn func(e accElement, text string)) *dbus.Error {
	return h.b.element(msg, atspiText, func(_ atspiNode, e accElement) { fn(e, atspiTextContent(e)) })
}

func (h atspiTextHandler) GetText(msg dbus.Message, start, end int32) (string, *dbus.Error) {
	var out string
	err := h.text(msg, func(_ accElement, text string) { out = atspiSubstring(text, int(start), int(end)) })
	return out, err
}

func (h atspiTextHandler) GetCharacterAtOffset(msg dbus.Message, offset int32) (int32, *dbus.Error) {
	var out int32
	err := h.text(msg, func(_ accElement, text string) {
		if s := atspiSubstring(text, int(offset), int(offset)+1); s != "" && offset >= 0 {
			r, _ := utf8.DecodeRuneInString(s)
			out = r
		}
	})
	return out, err
}

func (h atspiTextHandler) GetStringAtOffset(msg dbus.Message, offset int32, granularity uint32) (string, int32, int32, *dbus.Error) {
	var s string
	var start, end int
	err := h.text(msg, func(_ accElement, text string) { s, start, end = atspiStringAt(text, int(offset), granularity) })
	return s, int32(start), int32(end), err
}

func (h atspiTextHandler) around(msg dbus.Message, offset int32, boundary uint32, dir int) (string, int32, int32, *dbus.Error) {
	var s string
	var start, end int
	err := h.text(msg, func(_ accElement, text string) { s, start, end = atspiTextAround(text, int(offset), boundary, dir) })
	return s, int32(start), int32(end), err
}

func (h atspiTextHandler) GetTextBeforeOffset(msg dbus.Message, offset int32, boundary uint32) (string, int32, int32, *dbus.Error) {
	return h.around(msg, offset, boundary, -1)
}

func (h atspiTextHandler) GetTextAtOffset(msg dbus.Message, offset int32, boundary uint32) (string, int32, int32, *dbus.Error) {
	return h.around(msg, offset, boundary, 0)
}

func (h atspiTextHandler) GetTextAfterOffset(msg dbus.Message, offset int32, boundary uint32) (string, int32, int32, *dbus.Error) {
	return h.around(msg, offset, boundary, 1)
}

func (h atspiTextHandler) SetCaretOffset(msg dbus.Message, offset int32) (bool, *dbus.Error) {
	return false, h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) GetNSelections(msg dbus.Message) (int32, *dbus.Error) {
	var out int32
	err := h.text(msg, func(e accElement, _ string) {
		if _, _, ok := atspiSelectionRange(e); ok {
			out = 1
		}
	})
	return out, err
}

func (h atspiTextHandler) GetSelection(msg dbus.Message, i int32) (int32, int32, *dbus.Error) {
	var start, end int
	err := h.text(msg, func(e accElement, _ string) {
		if s, en, ok := atspiSelectionRange(e); ok && i == 0 {
			start, end = s, en
		}
	})
	return int32(start), int32(end), err
}

func (h atspiTextHandler) AddSelection(msg dbus.Message, start, end int32) (bool, *dbus.Error) {
	return false, h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) RemoveSelection(msg dbus.Message, i int32) (bool, *dbus.Error) {
	return false, h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) SetSelection(msg dbus.Message, i, start, end int32) (bool, *dbus.Error) {
	return false, h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) GetAttributes(msg dbus.Message, offset int32) (map[string]string, int32, int32, *dbus.Error) {
	var n int
	err := h.text(msg, func(_ accElement, text string) { n = utf8.RuneCountInString(text) })
	return map[string]string{}, 0, int32(n), err
}

func (h atspiTextHandler) GetAttributeRun(msg dbus.Message, offset int32, includeDefaults bool) (map[string]string, int32, int32, *dbus.Error) {
	return h.GetAttributes(msg, offset)
}

func (h atspiTextHandler) GetAttributeValue(msg dbus.Message, offset int32, name string) (string, *dbus.Error) {
	return "", h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) GetDefaultAttributes(msg dbus.Message) (map[string]string, *dbus.Error) {
	return map[string]string{}, h.text(msg, func(accElement, string) {})
}

func (h atspiTextHandler) GetDefaultAttributeSet(msg dbus.Message) (map[string]string, *dbus.Error) {
	return h.GetDefaultAttributes(msg)
}

// ---- org.a11y.atspi.EditableText ----

// EditableText methods return false, and change nothing, for a read-only
// or disabled field.
type atspiEditableHandler struct{ b *atspiBridge }

// edit queues a replacement of runes [start, end) with insert. The UI
// thread applies it to the field's value at that moment, so two edits
// that arrive before the next frame both land.
func (h atspiEditableHandler) edit(msg dbus.Message, start, end int, insert string) (bool, *dbus.Error) {
	var p accPending
	ok := false
	err := h.b.element(msg, atspiEditableText, func(_ atspiNode, e accElement) {
		if ok = atspiEditable(e); ok {
			p = accPending{verb: "edittext", key: e.Key, row: start, end: end, text: insert}
		}
	})
	if err != nil || !ok {
		return false, err
	}
	return h.b.enqueue(p), nil
}

func (h atspiEditableHandler) SetTextContents(msg dbus.Message, text string) (bool, *dbus.Error) {
	return h.edit(msg, 0, -1, text)
}

// InsertText inserts the first length bytes of text, the whole text when
// length is negative or past its end.
func (h atspiEditableHandler) InsertText(msg dbus.Message, position int32, text string, length int32) (bool, *dbus.Error) {
	if length >= 0 && int(length) < len(text) {
		cut := int(length)
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return h.edit(msg, int(position), int(position), text)
}

func (h atspiEditableHandler) DeleteText(msg dbus.Message, start, end int32) (bool, *dbus.Error) {
	return h.edit(msg, int(start), int(end), "")
}

func (h atspiEditableHandler) selected(msg dbus.Message, start, end int32) (string, *dbus.Error) {
	var out string
	err := h.b.element(msg, atspiEditableText, func(_ atspiNode, e accElement) {
		out = atspiSubstring(e.Value, int(start), int(end))
	})
	return out, err
}

func (h atspiEditableHandler) CopyText(msg dbus.Message, start, end int32) *dbus.Error {
	text, err := h.selected(msg, start, end)
	if err == nil && text != "" {
		writeClipboardText(text)
	}
	return err
}

func (h atspiEditableHandler) CutText(msg dbus.Message, start, end int32) (bool, *dbus.Error) {
	text, err := h.selected(msg, start, end)
	if err != nil {
		return false, err
	}
	var editable bool
	h.b.element(msg, atspiEditableText, func(_ atspiNode, e accElement) { editable = atspiEditable(e) })
	if !editable || (text != "" && !writeClipboardText(text)) {
		return false, nil
	}
	return h.edit(msg, int(start), int(end), "")
}

func (h atspiEditableHandler) PasteText(msg dbus.Message, position int32) (bool, *dbus.Error) {
	text, ok := readClipboard()
	if !ok {
		return false, nil
	}
	return h.edit(msg, int(position), int(position), text)
}

// ---- org.a11y.atspi.Selection ----

type atspiSelectionHandler struct{ b *atspiBridge }

func (h atspiSelectionHandler) GetSelectedChild(msg dbus.Message, i int32) (atspiRef, *dbus.Error) {
	out := h.b.nullRef()
	err := h.b.element(msg, atspiSelection, func(n atspiNode, _ accElement) {
		if sel := h.b.tree.selected(n); i >= 0 && int(i) < len(sel) {
			out = h.b.ref(h.b.tree.childNodes(n)[sel[i]])
		}
	})
	return out, err
}

func (h atspiSelectionHandler) SelectChild(msg dbus.Message, child int32) (bool, *dbus.Error) {
	var p accPending
	ok := false
	err := h.b.element(msg, atspiSelection, func(n atspiNode, _ accElement) {
		p, ok = h.b.tree.selectChild(n, int(child))
	})
	if err != nil || !ok {
		return false, err
	}
	return h.b.enqueue(p), nil
}

func (h atspiSelectionHandler) IsChildSelected(msg dbus.Message, child int32) (bool, *dbus.Error) {
	var out bool
	err := h.b.element(msg, atspiSelection, func(n atspiNode, _ accElement) {
		for _, k := range h.b.tree.selected(n) {
			out = out || k == int(child)
		}
	})
	return out, err
}

// The lists and tab strips hold exactly one selection, so nothing can be
// deselected or added to it.
func (h atspiSelectionHandler) DeselectSelectedChild(msg dbus.Message, i int32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiSelectionHandler) DeselectChild(msg dbus.Message, child int32) (bool, *dbus.Error) {
	return false, nil
}

func (h atspiSelectionHandler) SelectAll(msg dbus.Message) (bool, *dbus.Error) { return false, nil }

func (h atspiSelectionHandler) ClearSelection(msg dbus.Message) (bool, *dbus.Error) {
	return false, nil
}

// ---- org.a11y.atspi.Cache ----

type atspiCacheHandler struct{}

func (atspiCacheHandler) GetItems() ([]atspiCacheItem, *dbus.Error) { return []atspiCacheItem{}, nil }

// ---- org.freedesktop.DBus.Properties ----

type atspiPropertiesHandler struct{ b *atspiBridge }

func (h atspiPropertiesHandler) Get(msg dbus.Message, iface, name string) (dbus.Variant, *dbus.Error) {
	props, err := h.GetAll(msg, iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	v, ok := props[name]
	if !ok {
		return dbus.Variant{}, atspiErrUnknownProp
	}
	return v, nil
}

func (h atspiPropertiesHandler) GetAll(msg dbus.Message, iface string) (map[string]dbus.Variant, *dbus.Error) {
	out := map[string]dbus.Variant{}
	b := h.b
	err := b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		switch iface {
		case atspiAccessible:
			id := ""
			if n.kind == atspiElementNode && !e.static {
				id = e.Key
				if e.Row >= 0 {
					id += "/" + strconv.Itoa(e.Row)
				}
			}
			out["Name"] = dbus.MakeVariant(b.nameLocked(n, e))
			out["Description"] = dbus.MakeVariant(e.Help)
			out["HelpText"] = dbus.MakeVariant("")
			out["Parent"] = dbus.MakeVariant(b.parentLocked(n))
			out["ChildCount"] = dbus.MakeVariant(int32(len(b.tree.childNodes(n))))
			out["Locale"] = dbus.MakeVariant(atspiLocale())
			out["AccessibleId"] = dbus.MakeVariant(id)
		case atspiApplication:
			if n.kind != atspiRootNode {
				return atspiErrNotSupported
			}
			out["ToolkitName"] = dbus.MakeVariant("gofastr")
			out["Version"] = dbus.MakeVariant("1")
			out["AtspiVersion"] = dbus.MakeVariant("2.1")
			out["Id"] = dbus.MakeVariant(b.appID)
		case atspiAction:
			if n.kind != atspiElementNode {
				return atspiErrNotSupported
			}
			out["NActions"] = dbus.MakeVariant(int32(len(atspiActions(e))))
		case atspiText:
			if n.kind != atspiElementNode || !atspiHasText(e.Role) {
				return atspiErrNotSupported
			}
			out["CharacterCount"] = dbus.MakeVariant(int32(utf8.RuneCountInString(atspiTextContent(e))))
			out["CaretOffset"] = dbus.MakeVariant(int32(atspiCaret(e)))
		case atspiSelection:
			if n.kind != atspiElementNode || !e.Role.selectionContainer() {
				return atspiErrNotSupported
			}
			out["NSelectedChildren"] = dbus.MakeVariant(int32(len(b.tree.selected(n))))
		case atspiValue:
			if n.kind != atspiElementNode || (e.Role != accSliderRole && e.Role != accProgressRole) {
				return atspiErrNotSupported
			}
			lo, hi, step, current := atspiValueInfo(e)
			out["MinimumValue"] = dbus.MakeVariant(lo)
			out["MaximumValue"] = dbus.MakeVariant(hi)
			out["MinimumIncrement"] = dbus.MakeVariant(step)
			out["CurrentValue"] = dbus.MakeVariant(current)
			out["Text"] = dbus.MakeVariant(e.Value)
		}
		return nil
	})
	return out, err
}

// Set accepts the application id the registry assigns and a slider's
// CurrentValue.
func (h atspiPropertiesHandler) Set(msg dbus.Message, iface, name string, value dbus.Variant) *dbus.Error {
	var p accPending
	queue := false
	err := h.b.with(msg, func(n atspiNode, e accElement) *dbus.Error {
		switch {
		case n.kind == atspiRootNode && iface == atspiApplication && name == "Id":
			if id, ok := value.Value().(int32); ok {
				h.b.appID = id
				return nil
			}
		case n.kind == atspiElementNode && iface == atspiValue && name == "CurrentValue":
			if v, ok := value.Value().(float64); ok {
				if p, queue = atspiSetValue(e, v); queue {
					return nil
				}
				return dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"the value is read-only or disabled"})
			}
		}
		return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name + " is read-only"})
	})
	if err == nil && queue {
		h.b.enqueue(p)
	}
	return err
}

// ---- gpuWindow integration ----

var atspiWindows sync.Map // *gpuWindow -> *atspiBridge

// accessibilityUpdate creates the bridge on the first frame (it joins the
// bus on its own goroutine), runs queued actions, and publishes the
// snapshot. Call it from Update, after w.scene.layout.
func (w *gpuWindow) accessibilityUpdate() {
	v, loaded := atspiWindows.Load(w)
	if !loaded {
		if os.Getenv("NO_AT_BRIDGE") == "1" {
			return
		}
		b := newATSPIBridge(w.accDefaultActions())
		v, loaded = atspiWindows.LoadOrStore(w, b)
		if !loaded {
			go func() {
				if b.connect() != nil {
					// No accessibility bus: stop tracking the tree.
					b.close()
				}
			}()
		}
	}
	b := v.(*atspiBridge)
	if b.drain() {
		w.scene.layout(w.layoutSize)
	}
	snap := w.scene.accSnapshotWithMenu(w.openMenu)
	snap.Title = w.current.Title
	// WindowPosition is relative to the window's monitor, so on a second
	// monitor the screen extents are off by that monitor's origin;
	// window-relative extents are exact.
	scale := float64(w.deviceScale)
	x, y := ebiten.WindowPosition()
	origin := image.Pt(int(float64(x)*scale), int(float64(y)*scale))
	b.publish(snap, ebiten.IsFocused(), origin, scale)
}

// accessibilityClose leaves the accessibility bus. Call it on the
// termination path.
func (w *gpuWindow) accessibilityClose() {
	if v, ok := atspiWindows.LoadAndDelete(w); ok {
		v.(*atspiBridge).close()
	}
}
