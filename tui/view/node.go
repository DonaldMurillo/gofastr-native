package view

import (
	"reflect"

	"github.com/DonaldMurillo/gofastr-native/tui/layout"
)

// Node is the retained counterpart of an Element.
type Node struct {
	tree     *Tree
	parent   *Node
	children []*Node
	widget   Widget
	kind     reflect.Type
	key      string
	state    any
	mounted  bool
	order    uint64 // mount order, for focus traps

	size            layout.Size
	offset          layout.Point // relative to the parent's origin
	frame           uint64       // the frame this node was last laid out in
	rect            layout.Rect  // absolute, after resolve
	clip            layout.Rect  // visible part of rect
	lastConstraints layout.Constraints
	layoutMemoValid bool
}

// Widget returns the node's current description.
func (n *Node) Widget() Widget { return n.widget }

// Key returns the node's key, empty for positional children.
func (n *Node) Key() string { return n.key }

// State returns the value the widget's NewState made, or nil.
func (n *Node) State() any { return n.state }

// Tree returns the tree the node belongs to.
func (n *Node) Tree() *Tree { return n.tree }

// Parent returns the parent node, nil at the root.
func (n *Node) Parent() *Node { return n.parent }

// Len returns the number of children.
func (n *Node) Len() int { return len(n.children) }

// Child returns child i.
func (n *Node) Child(i int) *Node { return n.children[i] }

// Size returns the size from the last layout.
func (n *Node) Size() layout.Size { return n.size }

// Rect returns the node's screen rectangle from the last frame.
func (n *Node) Rect() layout.Rect { return n.rect }

// Visible returns the part of Rect not clipped away by ancestors.
func (n *Node) Visible() layout.Rect { return n.clip }

// Focused reports whether the node has keyboard focus.
func (n *Node) Focused() bool { return n.tree != nil && n.tree.focus == n }

// Hovered reports whether the pointer is over the node or a descendant.
func (n *Node) Hovered() bool {
	for h := n.tree.hover; h != nil; h = h.parent {
		if h == n {
			return true
		}
	}
	return false
}

// Captured reports whether the node holds pointer capture.
func (n *Node) Captured() bool { return n.tree != nil && n.tree.captor == n }

// Focus gives the node keyboard focus.
func (n *Node) Focus() { n.tree.SetFocus(n) }

// LayoutChild lays out child i within c and returns its size. Each child
// should be laid out once per frame; children that are not are not drawn.
func (n *Node) LayoutChild(i int, c layout.Constraints) layout.Size {
	return n.children[i].layout(c)
}

// Place positions child i relative to n's top-left corner.
func (n *Node) Place(i int, at layout.Point) { n.children[i].offset = at }

// SetChildren replaces the node's children during Layout, reconciling them
// against the current ones. Builder widgets call it before laying their
// children out.
func (n *Node) SetChildren(children []Element) {
	n.layoutMemoValid = false
	n.tree.reconcileChildren(n, children)
}

func (n *Node) layout(c layout.Constraints) layout.Size {
	if n.frame == n.tree.frame && n.layoutMemoValid && n.lastConstraints == c {
		n.offset = layout.Point{}
		return n.size
	}
	n.frame = n.tree.frame
	n.offset = layout.Point{}
	n.size = c.Constrain(n.widget.Layout(n, c))
	n.lastConstraints = c
	n.layoutMemoValid = true
	return n.size
}

func resolveWidget(w Widget) (Widget, reflect.Type) {
	if w == nil {
		w = emptyWidget{}
	}
	return w, reflect.TypeOf(w)
}

// reconcile returns the node for e, reusing old when the widget type and key
// match.
func (t *Tree) reconcile(parent, old *Node, e Element) *Node {
	w, kind := resolveWidget(e.Widget)
	return t.reconcileWithKind(parent, old, e, w, kind)
}

func (t *Tree) reconcileWithKind(parent, old *Node, e Element, w Widget, kind reflect.Type) *Node {
	n := old
	if n == nil || n.kind != kind || n.key != e.Key {
		if n != nil {
			t.unmount(n)
		}
		t.mountCount++
		n = &Node{tree: t, parent: parent, kind: kind, key: e.Key, mounted: true, order: t.mountCount}
		if s, ok := w.(Stateful); ok {
			n.state = s.NewState()
		}
	}
	n.widget = w
	n.layoutMemoValid = false
	if _, builds := w.(Builder); !builds {
		t.reconcileChildren(n, e.Children)
	}
	return n
}

type childKey struct {
	kind reflect.Type
	key  string
	pos  int // position among unkeyed siblings; -1 when keyed
}

func hasDuplicateElementKeys(elements []Element, kinds []reflect.Type) bool {
	if len(elements) <= 16 {
		for i := range elements {
			if elements[i].Key == "" {
				continue
			}
			for j := i + 1; j < len(elements); j++ {
				if elements[j].Key == elements[i].Key && kinds[j] == kinds[i] {
					return true
				}
			}
		}
		return false
	}
	seen := make(map[childKey]struct{}, len(elements))
	for i := range elements {
		if elements[i].Key == "" {
			continue
		}
		ck := childKey{kinds[i], elements[i].Key, -1}
		if _, dup := seen[ck]; dup {
			return true
		}
		seen[ck] = struct{}{}
	}
	return false
}

func (t *Tree) tryReconcileChildrenInPlace(n *Node, elements []Element) bool {
	if len(n.children) != len(elements) {
		return false
	}
	var kindsBuf [16]reflect.Type
	kinds := kindsBuf[:0]
	if len(elements) > len(kindsBuf) {
		kinds = make([]reflect.Type, 0, len(elements))
	}
	hasKey := false
	for i := range elements {
		_, kind := resolveWidget(elements[i].Widget)
		kinds = append(kinds, kind)
		c := n.children[i]
		if c.kind != kind || c.key != elements[i].Key {
			return false
		}
		if elements[i].Key != "" {
			hasKey = true
		}
	}
	if hasKey && hasDuplicateElementKeys(elements, kinds) {
		return false
	}
	for i, e := range elements {
		w := e.Widget
		if w == nil {
			w = emptyWidget{}
		}
		n.children[i] = t.reconcileWithKind(n, n.children[i], e, w, kinds[i])
	}
	return true
}

func (t *Tree) reconcileChildren(n *Node, elements []Element) {
	if len(n.children) == 0 && len(elements) == 0 {
		return
	}
	if t.tryReconcileChildrenInPlace(n, elements) {
		return
	}

	old := make(map[childKey]*Node, len(n.children))
	unkeyed := 0
	for _, c := range n.children {
		k := childKey{c.kind, c.key, -1}
		if c.key == "" {
			k.pos = unkeyed
			unkeyed++
		}
		old[k] = c
	}
	next := make([]*Node, len(elements))
	unkeyed = 0
	for i, e := range elements {
		w, kind := resolveWidget(e.Widget)
		k := childKey{kind, e.Key, -1}
		if e.Key == "" {
			k.pos = unkeyed
			unkeyed++
		}
		prev := old[k]
		delete(old, k) // a duplicate key gets a fresh node
		next[i] = t.reconcileWithKind(n, prev, e, w, kind)
	}
	for _, c := range old {
		t.unmount(c)
	}
	n.children = next
}

func (t *Tree) unmount(n *Node) {
	for _, c := range n.children {
		t.unmount(c)
	}
	n.mounted = false
	if u, ok := n.widget.(Unmounter); ok {
		u.Unmount(n)
	}
	if t.focus == n {
		t.focus = nil
	}
	if t.hover == n {
		t.hover = n.parent
	}
	if t.captor == n {
		t.captor = nil
	}
}
