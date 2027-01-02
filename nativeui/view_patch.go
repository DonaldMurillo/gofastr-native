package nativeui

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// CapabilityViewPatch advertises incremental view/v1 patch refreshes over the
// runtime command bridge instead of full-tree snapshot re-opens.
const CapabilityViewPatch Capability = "view-patch/v1"

const maxViewPatchOps = 256

// ViewPatch encodes a minimal ordered sequence of in-place mutations from one
// validated View tree to the next.
type ViewPatch struct {
	BaseRevision uint64        `json:"baseRevision,omitempty"`
	Ops          []ViewPatchOp `json:"ops"`
}

// ViewPatchOp is one atomic tree mutation addressed by child-index Path from the root.
type ViewPatchOp struct {
	// Op selects "set-text", "set-label", "set-checked", "set-disabled",
	// "set-style", "set-typography", "set-vector", "set-gestures",
	// "set-animation", "set-accessibility", "set-image", "set-value",
	// "set-slider", "set-picker", "set-open", "set-local-state",
	// "set-bindings", "replace", "insert", "remove", or "reorder".
	Op    string `json:"op"`
	Path  []int  `json:"path,omitempty"`
	Index *int   `json:"index,omitempty"`
	Order []int  `json:"order,omitempty"`
	Node  *View  `json:"node,omitempty"`

	Text               string            `json:"text,omitempty"`
	Label              string            `json:"label,omitempty"`
	Checked            *bool             `json:"checked,omitempty"`
	Disabled           *bool             `json:"disabled,omitempty"`
	Style              *ViewStyle        `json:"style,omitempty"`
	ClearStyle         bool              `json:"clearStyle,omitempty"`
	Typography         *TextStyle        `json:"typography,omitempty"`
	ClearTypography    bool              `json:"clearTypography,omitempty"`
	PathData           string            `json:"pathData,omitempty"`
	TintHex            string            `json:"tintHex,omitempty"`
	Thickness          float64           `json:"thickness,omitempty"`
	Gestures           *ViewGestures     `json:"gestures,omitempty"`
	ClearGestures      bool              `json:"clearGestures,omitempty"`
	Action             string            `json:"action,omitempty"`
	Values             map[string]string `json:"values,omitempty"`
	Destination        string            `json:"destination,omitempty"`
	Animation          *ViewAnimation    `json:"animation,omitempty"`
	ClearAnimation     bool              `json:"clearAnimation,omitempty"`
	AccessibilityLabel string            `json:"accessibilityLabel,omitempty"`
	AccessibilityHint  string            `json:"accessibilityHint,omitempty"`
	AccessibilityID    string            `json:"accessibilityId,omitempty"`

	// set-image
	ImageSource    string `json:"imageSource,omitempty"`
	ContentMode    string `json:"contentMode,omitempty"`
	PlaceholderHex string `json:"placeholderHex,omitempty"`
	// set-value
	Value        string `json:"value,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	Secure       bool   `json:"secure,omitempty"`
	Keyboard     string `json:"keyboard,omitempty"`
	MaxLength    int    `json:"maxLength,omitempty"`
	ChangeAction string `json:"changeAction,omitempty"`
	// set-slider
	SliderValue float64 `json:"sliderValue,omitempty"`
	Min         float64 `json:"min,omitempty"`
	Max         float64 `json:"max,omitempty"`
	Step        float64 `json:"step,omitempty"`
	// set-picker
	Options  []ViewPickerOption `json:"options,omitempty"`
	Selected string             `json:"selected,omitempty"`
	// set-open
	Open                 *bool          `json:"open,omitempty"`
	BackdropHex          string         `json:"backdropHex,omitempty"`
	DismissAction        string         `json:"dismissAction,omitempty"`
	DismissLocalMutation *LocalMutation `json:"dismissLocalMutation,omitempty"`
	// set-gestures also carries the node's LocalMutation.
	LocalMutation *LocalMutation `json:"localMutation,omitempty"`
	// set-local-state replaces the node's LocalState declarations; an empty
	// map removes them. The renderer keeps client values by the rules of
	// each key's Reconcile.
	LocalState map[string]LocalStateVar `json:"localState,omitempty"`
	// set-bindings replaces the node's Bindings; nil removes them.
	Bindings *ViewBindings `json:"bindings,omitempty"`
}

// DiffView computes an incremental ViewPatch transforming prev into next.
// Returns (nil, false) when both trees are identical, (patch, true) when a
// compact patch was produced, or (nil, true) when callers should send a full
// screen snapshot instead (for example when one tree is nil or the diff exceeds
// the patch budget).
func DiffView(prev, next *View) (*ViewPatch, bool) {
	if prev == nil && next == nil {
		return nil, false
	}
	if prev == nil || next == nil {
		return nil, true
	}
	if prev == next {
		return nil, false
	}
	var ops []ViewPatchOp
	tooLarge := false
	var pathBuf [16]int
	diffViewNode(prev, next, pathBuf[:0], &ops, &tooLarge)
	if tooLarge || len(ops) > maxViewPatchOps {
		return nil, true
	}
	if len(ops) == 0 {
		return nil, false
	}
	return &ViewPatch{Ops: ops}, true
}

func intPtr(v int) *int { return &v }

func screenMetadataEqualForViewPatch(a, b Screen) bool {
	a.View = nil
	b.View = nil
	a.Components = nil
	b.Components = nil
	if a.Live != nil {
		cp := *a.Live
		cp.Version = ""
		a.Live = &cp
	}
	if b.Live != nil {
		cp := *b.Live
		cp.Version = ""
		b.Live = &cp
	}
	return reflect.DeepEqual(a, b)
}

func clonePath(p []int) []int {
	if len(p) == 0 {
		return nil
	}
	out := make([]int, len(p))
	copy(out, p)
	return out
}

func canPatchInPlace(a, b *View) bool {
	if a.Kind != b.Kind || a.ID != b.ID {
		return false
	}
	// Structural container/leaf fields that require rebuilding layout constraints.
	if a.Axis != b.Axis || a.Spacing != b.Spacing || a.Align != b.Align ||
		a.Justify != b.Justify || a.MaxLines != b.MaxLines ||
		a.Icon != b.Icon || a.ComponentID != b.ComponentID {
		return false
	}
	// Control shapes a renderer builds differently: a multiline field, a
	// segmented row or menu, a grid's tracks and an overlay's presentation.
	if a.Multiline != b.Multiline || a.PickerStyle != b.PickerStyle ||
		a.Columns != b.Columns || a.MinItemWidth != b.MinItemWidth || a.ColumnSpacing != b.ColumnSpacing ||
		a.OverlayStyle != b.OverlayStyle {
		return false
	}
	aSafe := a.Style != nil && a.Style.SafeArea
	bSafe := b.Style != nil && b.Style.SafeArea
	if aSafe != bSafe {
		return false
	}
	aWrap := a.Style != nil || a.Gestures != nil
	bWrap := b.Style != nil || b.Gestures != nil
	return aWrap == bWrap
}

func diffViewNode(prev, next *View, path []int, ops *[]ViewPatchOp, tooLarge *bool) {
	if *tooLarge || prev == next {
		return
	}
	if !canPatchInPlace(prev, next) {
		cp := cloneViewPtr(next)
		*ops = append(*ops, ViewPatchOp{Op: "replace", Path: clonePath(path), Node: &cp})
		if len(*ops) > maxViewPatchOps {
			*tooLarge = true
		}
		return
	}

	diffViewNodeProps(prev, next, path, ops)
	if len(*ops) > maxViewPatchOps {
		*tooLarge = true
		return
	}
	diffChildren(prev.Children, next.Children, path, ops, tooLarge)
}

func diffViewNodeProps(prev, next *View, path []int, ops *[]ViewPatchOp) {
	diffViewNodeBasicProps(prev, next, path, ops)
	diffViewNodeInteractionProps(prev, next, path, ops)
	diffViewNodeControlProps(prev, next, path, ops)
}

func diffViewNodeBasicProps(prev, next *View, path []int, ops *[]ViewPatchOp) {
	if prev.Text != next.Text {
		*ops = append(*ops, ViewPatchOp{Op: "set-text", Path: clonePath(path), Text: next.Text})
	}
	if prev.Label != next.Label {
		*ops = append(*ops, ViewPatchOp{Op: "set-label", Path: clonePath(path), Label: next.Label})
	}
	if prev.Checked != next.Checked {
		v := next.Checked
		*ops = append(*ops, ViewPatchOp{Op: "set-checked", Path: clonePath(path), Checked: &v})
	}
	if prev.Disabled != next.Disabled {
		v := next.Disabled
		*ops = append(*ops, ViewPatchOp{Op: "set-disabled", Path: clonePath(path), Disabled: &v})
	}
	if !viewStyleEqual(prev.Style, next.Style) {
		op := ViewPatchOp{Op: "set-style", Path: clonePath(path)}
		if next.Style == nil {
			op.ClearStyle = true
		} else {
			cp := cloneViewStyle(*next.Style)
			op.Style = &cp
		}
		*ops = append(*ops, op)
	}
	if !textStyleEqual(prev.Typography, next.Typography) {
		op := ViewPatchOp{Op: "set-typography", Path: clonePath(path)}
		if next.Typography == nil {
			op.ClearTypography = true
		} else {
			cp := cloneTextStyle(*next.Typography)
			op.Typography = &cp
		}
		*ops = append(*ops, op)
	}
	if prev.PathData != next.PathData || prev.TintHex != next.TintHex || prev.Thickness != next.Thickness {
		*ops = append(*ops, ViewPatchOp{
			Op:        "set-vector",
			Path:      clonePath(path),
			PathData:  next.PathData,
			TintHex:   next.TintHex,
			Thickness: next.Thickness,
		})
	}
}

func diffViewNodeInteractionProps(prev, next *View, path []int, ops *[]ViewPatchOp) {
	if !viewGesturesEqual(prev.Gestures, next.Gestures) || prev.Action != next.Action ||
		prev.Destination != next.Destination || !maps.Equal(prev.Values, next.Values) ||
		!localMutationEqual(prev.LocalMutation, next.LocalMutation) {
		op := ViewPatchOp{
			Op:            "set-gestures",
			Path:          clonePath(path),
			Action:        next.Action,
			Values:        maps.Clone(next.Values),
			Destination:   next.Destination,
			LocalMutation: cloneLocalMutation(next.LocalMutation),
		}
		if next.Gestures == nil {
			op.ClearGestures = true
		} else {
			cp := cloneViewGestures(*next.Gestures)
			op.Gestures = &cp
		}
		*ops = append(*ops, op)
	}
	if !viewAnimationEqual(prev.Animation, next.Animation) {
		op := ViewPatchOp{Op: "set-animation", Path: clonePath(path)}
		if next.Animation == nil {
			op.ClearAnimation = true
		} else {
			op.Animation = cloneViewAnimation(next.Animation)
		}
		*ops = append(*ops, op)
	}
	if !localStateEqual(prev.LocalState, next.LocalState) {
		*ops = append(*ops, ViewPatchOp{Op: "set-local-state", Path: clonePath(path), LocalState: cloneLocalState(next.LocalState)})
	}
	if !viewBindingsEqual(prev.Bindings, next.Bindings) {
		*ops = append(*ops, ViewPatchOp{Op: "set-bindings", Path: clonePath(path), Bindings: cloneViewBindings(next.Bindings)})
	}
	if prev.AccessibilityLabel != next.AccessibilityLabel ||
		prev.AccessibilityHint != next.AccessibilityHint ||
		prev.AccessibilityID != next.AccessibilityID {
		*ops = append(*ops, ViewPatchOp{
			Op:                 "set-accessibility",
			Path:               clonePath(path),
			AccessibilityLabel: next.AccessibilityLabel,
			AccessibilityHint:  next.AccessibilityHint,
			AccessibilityID:    next.AccessibilityID,
		})
	}
}

func diffViewNodeControlProps(prev, next *View, path []int, ops *[]ViewPatchOp) {
	if prev.ImageSource != next.ImageSource || prev.ContentMode != next.ContentMode || prev.PlaceholderHex != next.PlaceholderHex {
		*ops = append(*ops, ViewPatchOp{
			Op:             "set-image",
			Path:           clonePath(path),
			ImageSource:    next.ImageSource,
			ContentMode:    next.ContentMode,
			PlaceholderHex: next.PlaceholderHex,
		})
	}
	if prev.Value != next.Value || prev.Placeholder != next.Placeholder || prev.Secure != next.Secure ||
		prev.Keyboard != next.Keyboard || prev.MaxLength != next.MaxLength || prev.ChangeAction != next.ChangeAction {
		*ops = append(*ops, ViewPatchOp{
			Op:           "set-value",
			Path:         clonePath(path),
			Value:        next.Value,
			Placeholder:  next.Placeholder,
			Secure:       next.Secure,
			Keyboard:     next.Keyboard,
			MaxLength:    next.MaxLength,
			ChangeAction: next.ChangeAction,
		})
	}
	if prev.SliderValue != next.SliderValue || prev.Min != next.Min || prev.Max != next.Max || prev.Step != next.Step {
		*ops = append(*ops, ViewPatchOp{
			Op:          "set-slider",
			Path:        clonePath(path),
			SliderValue: next.SliderValue,
			Min:         next.Min,
			Max:         next.Max,
			Step:        next.Step,
		})
	}
	if !slices.Equal(prev.Options, next.Options) || prev.Selected != next.Selected {
		*ops = append(*ops, ViewPatchOp{
			Op:       "set-picker",
			Path:     clonePath(path),
			Options:  slices.Clone(next.Options),
			Selected: next.Selected,
		})
	}
	if prev.Open != next.Open || prev.BackdropHex != next.BackdropHex || prev.DismissAction != next.DismissAction ||
		!localMutationEqual(prev.DismissLocalMutation, next.DismissLocalMutation) {
		open := next.Open
		*ops = append(*ops, ViewPatchOp{
			Op:                   "set-open",
			Path:                 clonePath(path),
			Open:                 &open,
			BackdropHex:          next.BackdropHex,
			DismissAction:        next.DismissAction,
			DismissLocalMutation: cloneLocalMutation(next.DismissLocalMutation),
		})
	}
}

func uniqueNonEmptyKeys(children []View) bool {
	if len(children) == 0 {
		return false
	}
	seen := make(map[string]struct{}, len(children))
	for i := range children {
		id := children[i].ID
		if id == "" {
			return false
		}
		if _, dup := seen[id]; dup {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}

func sameChildIDsInOrder(prev, next []View) bool {
	if len(prev) != len(next) {
		return false
	}
	for i := range prev {
		if prev[i].ID != next[i].ID {
			return false
		}
	}
	return true
}

func diffChildPairs(prev, next []View, count int, path []int, ops *[]ViewPatchOp, tooLarge *bool) {
	for i := 0; i < count; i++ {
		path = append(path, i)
		diffViewNode(&prev[i], &next[i], path, ops, tooLarge)
		path = path[:len(path)-1]
		if *tooLarge {
			return
		}
	}
}

func diffChildren(prev, next []View, path []int, ops *[]ViewPatchOp, tooLarge *bool) {
	if *tooLarge || (len(prev) == 0 && len(next) == 0) {
		return
	}
	// Fast path: equal length and identical IDs in place — recurse without maps or copies.
	if sameChildIDsInOrder(prev, next) {
		diffChildPairs(prev, next, len(prev), path, ops, tooLarge)
		return
	}
	// Keyed child reconciliation when both lists have unique non-empty IDs.
	if uniqueNonEmptyKeys(prev) && uniqueNonEmptyKeys(next) {
		diffKeyedChildren(prev, next, path, ops, tooLarge)
		return
	}
	// Positional child diffing when children are not all uniquely keyed.
	common := min(len(prev), len(next))
	for i := len(prev) - 1; i >= common; i-- {
		*ops = append(*ops, ViewPatchOp{Op: "remove", Path: clonePath(path), Index: intPtr(i)})
	}
	for i := common; i < len(next); i++ {
		cp := cloneViewPtr(&next[i])
		*ops = append(*ops, ViewPatchOp{Op: "insert", Path: clonePath(path), Index: intPtr(i), Node: &cp})
	}
	if len(*ops) > maxViewPatchOps {
		*tooLarge = true
		return
	}
	diffChildPairs(prev, next, common, path, ops, tooLarge)
}

func reorderKeptChildren(kept []*View, next []View, path []int, ops *[]ViewPatchOp) []*View {
	if len(kept) <= 1 {
		return kept
	}
	keptIndex := make(map[string]int, len(kept))
	for i, c := range kept {
		keptIndex[c.ID] = i
	}
	order := make([]int, 0, len(kept))
	needReorder := false
	for i := range next {
		oldIdx, ok := keptIndex[next[i].ID]
		if !ok {
			continue
		}
		if oldIdx != len(order) {
			needReorder = true
		}
		order = append(order, oldIdx)
	}
	if !needReorder {
		return kept
	}
	*ops = append(*ops, ViewPatchOp{Op: "reorder", Path: clonePath(path), Order: order})
	reordered := make([]*View, len(kept))
	for newIdx, oldIdx := range order {
		reordered[newIdx] = kept[oldIdx]
	}
	return reordered
}

func diffKeyedChildren(prev, next []View, path []int, ops *[]ViewPatchOp, tooLarge *bool) {
	nextByID := make(map[string]int, len(next))
	for i := range next {
		nextByID[next[i].ID] = i
	}
	// 1. Remove departed children (highest index first to keep indices stable).
	kept := make([]*View, 0, len(prev))
	for i := len(prev) - 1; i >= 0; i-- {
		if _, ok := nextByID[prev[i].ID]; !ok {
			*ops = append(*ops, ViewPatchOp{Op: "remove", Path: clonePath(path), Index: intPtr(i)})
		}
	}
	for i := range prev {
		if _, ok := nextByID[prev[i].ID]; ok {
			kept = append(kept, &prev[i])
		}
	}
	// 2. Reorder kept children if their relative order changed.
	kept = reorderKeptChildren(kept, next, path, ops)
	// 3. Insert newly added children at their final indices.
	keptByID := make(map[string]*View, len(kept))
	for _, c := range kept {
		keptByID[c.ID] = c
	}
	aligned := make([]*View, len(next))
	for i := range next {
		if old, ok := keptByID[next[i].ID]; ok {
			aligned[i] = old
		} else {
			cp := cloneViewPtr(&next[i])
			*ops = append(*ops, ViewPatchOp{Op: "insert", Path: clonePath(path), Index: intPtr(i), Node: &cp})
		}
	}
	if len(*ops) > maxViewPatchOps {
		*tooLarge = true
		return
	}
	// 4. Recursively diff each surviving aligned child.
	for i := range next {
		if aligned[i] == nil {
			continue
		}
		path = append(path, i)
		diffViewNode(aligned[i], &next[i], path, ops, tooLarge)
		path = path[:len(path)-1]
		if *tooLarge {
			return
		}
	}
}

type ownedChildSlices struct {
	inline [8]*View
	n      int
	extra  map[*View]struct{}
}

func (o *ownedChildSlices) has(s []View) bool {
	if len(s) == 0 {
		return false
	}
	p := &s[0]
	for i := 0; i < o.n; i++ {
		if o.inline[i] == p {
			return true
		}
	}
	if o.extra != nil {
		_, ok := o.extra[p]
		return ok
	}
	return false
}

func (o *ownedChildSlices) add(s []View) {
	if len(s) == 0 || o.has(s) {
		return
	}
	p := &s[0]
	if o.n < len(o.inline) {
		o.inline[o.n] = p
		o.n++
		return
	}
	if o.extra == nil {
		o.extra = make(map[*View]struct{})
	}
	o.extra[p] = struct{}{}
}

// ApplyViewPatch applies patch without mutating base, sharing untouched
// subtrees and path-copying ancestor slices along each operation's Path.
func ApplyViewPatch(base *View, patch *ViewPatch) (*View, error) {
	if base == nil {
		return nil, errors.New("nativeui: cannot patch nil base view")
	}
	if patch == nil || len(patch.Ops) == 0 {
		cp := *base
		return &cp, nil
	}
	if len(patch.Ops) > maxViewPatchOps {
		return nil, errors.New("nativeui: view patch exceeds op limit")
	}
	root := *base
	var owned ownedChildSlices
	for i := range patch.Ops {
		op := &patch.Ops[i]
		if op.Op == "replace" && len(op.Path) == 0 {
			if op.Node == nil {
				return nil, fmt.Errorf("nativeui: patch op %d replace missing node", i)
			}
			root = cloneViewPtr(op.Node)
			owned.add(root.Children)
			continue
		}
		target, err := resolveOwnedViewPath(&root, op.Path, &owned)
		if err != nil {
			return nil, fmt.Errorf("nativeui: patch op %d (%s): %w", i, op.Op, err)
		}
		if err := applyViewPatchOp(target, op, i, &owned); err != nil {
			return nil, err
		}
	}
	return &root, nil
}

func applyViewPatchInsert(target *View, op *ViewPatchOp, i int, owned *ownedChildSlices) error {
	if op.Node == nil || op.Index == nil || *op.Index < 0 || *op.Index > len(target.Children) {
		return fmt.Errorf("nativeui: patch op %d invalid insert index", i)
	}
	cp := cloneViewPtr(op.Node)
	idx := *op.Index
	if owned.has(target.Children) {
		target.Children = slices.Insert(target.Children, idx, cp)
	} else {
		next := make([]View, len(target.Children)+1)
		copy(next[:idx], target.Children[:idx])
		next[idx] = cp
		copy(next[idx+1:], target.Children[idx:])
		target.Children = next
	}
	owned.add(target.Children)
	return nil
}

func applyViewPatchRemove(target *View, op *ViewPatchOp, i int, owned *ownedChildSlices) error {
	if op.Index == nil || *op.Index < 0 || *op.Index >= len(target.Children) {
		return fmt.Errorf("nativeui: patch op %d invalid remove index", i)
	}
	idx := *op.Index
	if owned.has(target.Children) {
		target.Children = slices.Delete(target.Children, idx, idx+1)
		return nil
	}
	next := make([]View, len(target.Children)-1)
	copy(next[:idx], target.Children[:idx])
	copy(next[idx:], target.Children[idx+1:])
	target.Children = next
	owned.add(target.Children)
	return nil
}

func applyViewPatchReorder(target *View, op *ViewPatchOp, i int, owned *ownedChildSlices) error {
	if len(op.Order) != len(target.Children) {
		return fmt.Errorf("nativeui: patch op %d reorder length mismatch", i)
	}
	seen := make([]bool, len(op.Order))
	next := make([]View, len(op.Order))
	for newIdx, oldIdx := range op.Order {
		if oldIdx < 0 || oldIdx >= len(target.Children) || seen[oldIdx] {
			return fmt.Errorf("nativeui: patch op %d invalid reorder permutation", i)
		}
		seen[oldIdx] = true
		next[newIdx] = target.Children[oldIdx]
	}
	target.Children = next
	owned.add(target.Children)
	return nil
}

func applyViewPatchStyleOrInteraction(target *View, op *ViewPatchOp) bool {
	switch op.Op {
	case "set-style":
		if op.ClearStyle || op.Style == nil {
			target.Style = nil
		} else {
			cp := cloneViewStyle(*op.Style)
			target.Style = &cp
		}
	case "set-typography":
		if op.ClearTypography || op.Typography == nil {
			target.Typography = nil
		} else {
			cp := cloneTextStyle(*op.Typography)
			target.Typography = &cp
		}
	case "set-gestures":
		target.Action = op.Action
		target.Values = maps.Clone(op.Values)
		target.Destination = op.Destination
		target.LocalMutation = cloneLocalMutation(op.LocalMutation)
		if op.ClearGestures || op.Gestures == nil {
			target.Gestures = nil
		} else {
			cp := cloneViewGestures(*op.Gestures)
			target.Gestures = &cp
		}
	case "set-animation":
		if op.ClearAnimation || op.Animation == nil {
			target.Animation = nil
		} else {
			target.Animation = cloneViewAnimation(op.Animation)
		}
	case "set-local-state":
		target.LocalState = nil
		if len(op.LocalState) > 0 {
			target.LocalState = cloneLocalState(op.LocalState)
		}
	case "set-bindings":
		target.Bindings = cloneViewBindings(op.Bindings)
	default:
		return false
	}
	return true
}

func applyViewPatchOp(target *View, op *ViewPatchOp, i int, owned *ownedChildSlices) error {
	if applyViewPatchStyleOrInteraction(target, op) {
		return nil
	}
	switch op.Op {
	case "set-text":
		target.Text = op.Text
	case "set-label":
		target.Label = op.Label
	case "set-checked":
		if op.Checked == nil {
			return fmt.Errorf("nativeui: patch op %d set-checked missing value", i)
		}
		target.Checked = *op.Checked
	case "set-disabled":
		if op.Disabled == nil {
			return fmt.Errorf("nativeui: patch op %d set-disabled missing value", i)
		}
		target.Disabled = *op.Disabled
	case "set-vector":
		target.PathData = op.PathData
		target.TintHex = op.TintHex
		target.Thickness = op.Thickness
	case "set-accessibility":
		target.AccessibilityLabel = op.AccessibilityLabel
		target.AccessibilityHint = op.AccessibilityHint
		target.AccessibilityID = op.AccessibilityID
	case "set-image":
		target.ImageSource = op.ImageSource
		target.ContentMode = op.ContentMode
		target.PlaceholderHex = op.PlaceholderHex
	case "set-value":
		target.Value = op.Value
		target.Placeholder = op.Placeholder
		target.Secure = op.Secure
		target.Keyboard = op.Keyboard
		target.MaxLength = op.MaxLength
		target.ChangeAction = op.ChangeAction
	case "set-slider":
		target.SliderValue = op.SliderValue
		target.Min = op.Min
		target.Max = op.Max
		target.Step = op.Step
	case "set-picker":
		target.Options = slices.Clone(op.Options)
		target.Selected = op.Selected
	case "set-open":
		if op.Open == nil {
			return fmt.Errorf("nativeui: patch op %d set-open missing value", i)
		}
		target.Open = *op.Open
		target.BackdropHex = op.BackdropHex
		target.DismissAction = op.DismissAction
		target.DismissLocalMutation = cloneLocalMutation(op.DismissLocalMutation)
	case "replace":
		if op.Node == nil {
			return fmt.Errorf("nativeui: patch op %d replace missing node", i)
		}
		*target = cloneViewPtr(op.Node)
		owned.add(target.Children)
	case "insert":
		return applyViewPatchInsert(target, op, i, owned)
	case "remove":
		return applyViewPatchRemove(target, op, i, owned)
	case "reorder":
		return applyViewPatchReorder(target, op, i, owned)
	default:
		return fmt.Errorf("nativeui: unsupported view patch op %q", op.Op)
	}
	return nil
}

func resolveOwnedViewPath(root *View, path []int, owned *ownedChildSlices) (*View, error) {
	cur := root
	for _, idx := range path {
		if idx < 0 || idx >= len(cur.Children) {
			return nil, fmt.Errorf("child index %d out of bounds (len %d)", idx, len(cur.Children))
		}
		if !owned.has(cur.Children) {
			cur.Children = slices.Clone(cur.Children)
			owned.add(cur.Children)
		}
		cur = &cur.Children[idx]
	}
	return cur, nil
}

func cloneView(v View) View {
	return cloneViewPtr(&v)
}

func cloneViewPtr(v *View) View {
	out := *v
	out.Values = maps.Clone(v.Values)
	out.Options = slices.Clone(v.Options)
	if v.Style != nil {
		cp := cloneViewStyle(*v.Style)
		out.Style = &cp
	}
	if v.Typography != nil {
		cp := cloneTextStyle(*v.Typography)
		out.Typography = &cp
	}
	if v.Gestures != nil {
		cp := cloneViewGestures(*v.Gestures)
		out.Gestures = &cp
	}
	out.Animation = cloneViewAnimation(v.Animation)
	out.LocalState = cloneLocalState(v.LocalState)
	out.LocalMutation = cloneLocalMutation(v.LocalMutation)
	out.DismissLocalMutation = cloneLocalMutation(v.DismissLocalMutation)
	out.Bindings = cloneViewBindings(v.Bindings)
	if len(v.Children) > 0 {
		out.Children = make([]View, len(v.Children))
		for i := range v.Children {
			out.Children[i] = cloneViewPtr(&v.Children[i])
		}
	} else {
		out.Children = nil
	}
	return out
}

func cloneViewStyle(s ViewStyle) ViewStyle {
	out := s
	if s.Background != nil {
		cp := cloneFill(*s.Background)
		out.Background = &cp
	}
	if s.Border != nil {
		cp := *s.Border
		if s.Border.Gradient != nil {
			g := cloneGradient(*s.Border.Gradient)
			cp.Gradient = &g
		}
		out.Border = &cp
	}
	if s.Shadow != nil {
		cp := *s.Shadow
		out.Shadow = &cp
	}
	if s.Padding != nil {
		cp := *s.Padding
		out.Padding = &cp
	}
	if s.Opacity != nil {
		v := *s.Opacity
		out.Opacity = &v
	}
	return out
}

func cloneFill(f Fill) Fill {
	out := f
	if f.Gradient != nil {
		g := cloneGradient(*f.Gradient)
		out.Gradient = &g
	}
	return out
}

func cloneGradient(g Gradient) Gradient {
	out := g
	out.Stops = slices.Clone(g.Stops)
	return out
}

func cloneTextStyle(t TextStyle) TextStyle {
	out := t
	if t.Shadow != nil {
		cp := *t.Shadow
		out.Shadow = &cp
	}
	return out
}

func cloneViewGestures(g ViewGestures) ViewGestures {
	out := g
	if g.OnTap != nil {
		cp := *g.OnTap
		cp.Values = maps.Clone(g.OnTap.Values)
		cp.LocalMutation = cloneLocalMutation(g.OnTap.LocalMutation)
		if g.OnTap.GuardInsets != nil {
			gi := *g.OnTap.GuardInsets
			cp.GuardInsets = &gi
		}
		out.OnTap = &cp
	}
	if g.OnMultiTap != nil {
		cp := *g.OnMultiTap
		cp.Values = maps.Clone(g.OnMultiTap.Values)
		cp.LocalMutation = cloneLocalMutation(g.OnMultiTap.LocalMutation)
		out.OnMultiTap = &cp
	}
	if g.OnHold != nil {
		cp := *g.OnHold
		cp.Values = maps.Clone(g.OnHold.Values)
		cp.LocalMutation = cloneLocalMutation(g.OnHold.LocalMutation)
		out.OnHold = &cp
	}
	if g.OnSwipe != nil {
		cp := *g.OnSwipe
		cp.Values = maps.Clone(g.OnSwipe.Values)
		cp.LocalMutation = cloneLocalMutation(g.OnSwipe.LocalMutation)
		out.OnSwipe = &cp
	}
	if g.OnScrub != nil {
		cp := *g.OnScrub
		cp.Values = maps.Clone(g.OnScrub.Values)
		cp.TapHoldValues = maps.Clone(g.OnScrub.TapHoldValues)
		if g.OnScrub.MinValue != nil {
			mv := *g.OnScrub.MinValue
			cp.MinValue = &mv
		}
		if g.OnScrub.MaxValue != nil {
			mv := *g.OnScrub.MaxValue
			cp.MaxValue = &mv
		}
		out.OnScrub = &cp
	}
	if g.OnDraw != nil {
		cp := *g.OnDraw
		cp.Values = maps.Clone(g.OnDraw.Values)
		out.OnDraw = &cp
	}
	if g.Draggable != nil {
		cp := *g.Draggable
		out.Draggable = &cp
	}
	if g.DropTarget != nil {
		cp := *g.DropTarget
		cp.Values = maps.Clone(g.DropTarget.Values)
		if g.DropTarget.Positions != nil {
			positions := *g.DropTarget.Positions
			cp.Positions = &positions
		}
		out.DropTarget = &cp
	}
	if g.Motion != nil {
		cp := *g.Motion
		cp.SnapPoints = slices.Clone(g.Motion.SnapPoints)
		cp.Bindings = slices.Clone(g.Motion.Bindings)
		if g.Motion.OnSnap != nil {
			s := *g.Motion.OnSnap
			s.Values = maps.Clone(g.Motion.OnSnap.Values)
			cp.OnSnap = &s
		}
		out.Motion = &cp
	}
	return out
}
