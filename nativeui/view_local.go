package nativeui

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Client-side local state and sequenced animations for view/v1.
//
// A node's LocalState declares typed values that live in the renderer, on
// the UI thread, for that node's subtree. A LocalMutation changes one of them
// at once when a button, tap, hold, switch, picker, slider, overlay dismissal
// or animation step fires, before any Go action is sent, so a toggle, a
// counter or a sheet answers in the same frame. Bindings read the values to
// show or hide nodes, fill text, check switches, select picker options, open
// overlays and apply an active style. A key resolves to the nearest enclosing
// node (the node itself included) that declares it.
//
// Go stays the source of truth: each new screen or view patch carries the
// declared values again. A "preserve" value keeps the client's value while
// its key is declared; a "server" value takes Go's value again whenever Go's
// declared value changes.

const (
	maxLocalStateKeys    = 32
	maxLocalStringBytes  = 256
	maxLocalNumber       = 1e9
	maxLocalCycle        = 16
	maxTextTemplateBytes = 512
	maxAnimationSteps    = 16
	maxAnimationStepMs   = 10000
	maxAnimationRotation = 3600
)

// LocalStateVar declares one client-side value of a View's LocalState.
type LocalStateVar struct {
	// Type selects "bool", "number" or "string"; the matching field holds
	// the initial value.
	Type   string  `json:"type"`
	Bool   bool    `json:"bool,omitempty"`
	Number float64 `json:"number,omitempty"`
	String string  `json:"string,omitempty"`
	// Reconcile selects "" (same as "preserve") to keep the client's value
	// across new screens and patches while the key is declared, or "server"
	// to take the declared value again whenever it changes.
	Reconcile string `json:"reconcile,omitempty"`
	// Min and Max clamp a number's mutations.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
}

// LocalMutation changes one local-state value on the UI thread.
type LocalMutation struct {
	Key string `json:"key"`
	// Op selects "toggle" (bool), "set" (any type, from the matching
	// field), "increment" or "decrement" (number, by Number or 1) or
	// "cycle" (string, to the entry after the current one in Cycle). On a
	// switch, picker or slider the op is "set" and writes the control's
	// new checked state, option value or number.
	Op     string   `json:"op"`
	Bool   bool     `json:"bool,omitempty"`
	Number float64  `json:"number,omitempty"`
	String string   `json:"string,omitempty"`
	Cycle  []string `json:"cycle,omitempty"`
}

// LocalCondition tests one local-state value.
type LocalCondition struct {
	Key string `json:"key"`
	// Op selects "truthy", "falsy" (true, non-zero or non-empty), "eq",
	// "neq" (against the field of the key's type) or "gt", "gte", "lt",
	// "lte" (numbers, against Number).
	Op     string  `json:"op"`
	Bool   bool    `json:"bool,omitempty"`
	Number float64 `json:"number,omitempty"`
	String string  `json:"string,omitempty"`
}

// ViewBindings ties a node to local-state values.
type ViewBindings struct {
	// Visible hides the node, and its subtree, while the condition fails.
	Visible *LocalCondition `json:"visible,omitempty"`
	// TextTemplate replaces a text node's Text, or a button's, badge's or
	// switch's Label, with {{key}} replaced by each value: "true"/"false",
	// a number as Go's strconv.FormatFloat(x, 'f', -1, 64) writes it, or
	// a string as is.
	TextTemplate string `json:"textTemplate,omitempty"`
	// CheckedKey drives a switch's Checked from a bool key.
	CheckedKey string `json:"checkedKey,omitempty"`
	// SelectedKey drives a picker's Selected from a string key.
	SelectedKey string `json:"selectedKey,omitempty"`
	// OpenKey drives an overlay's Open from a bool key.
	OpenKey string `json:"openKey,omitempty"`
	// ActiveWhen layers ActiveStyle and ActiveTypography over the node's
	// Style and Typography while the condition holds. Each set field of
	// the active style replaces the node's.
	ActiveWhen       *LocalCondition `json:"activeWhen,omitempty"`
	ActiveStyle      *ViewStyle      `json:"activeStyle,omitempty"`
	ActiveTypography *TextStyle      `json:"activeTypography,omitempty"`
}

// ViewAnimationStep is one step of a ViewAnimation sequence. Steps move the
// node's pose (scale, rotation, offset and opacity), which starts at rest
// (scale 1, no rotation or offset, opacity 1) and is drawn over the node's
// Style. The pose a sequence ends in stays until it runs again.
//
// "spring", "ease-out", "ease-in-out" and "linear" move the pose to Scale
// (0 means 1), RotationDeg, OffsetX, OffsetY and Opacity (nil means 1) along
// that curve; a spring uses Damping (0.1..1, default 0.72). "fade-out" moves
// only opacity, to Opacity (default 0). "pulse" scales by Scale (default
// 1.15) and back. "spin" turns by RotationDeg (default 360) and "flip-y"
// turns about the vertical axis by RotationDeg (default 360).
//
// DurationMs (0 means 300) and DelayMs are 0..10000. OnComplete fires when
// the step ends. With Reduce Motion the sequence ends at once: only its
// final opacity is shown, and every OnComplete, then the animation's
// OnComplete and OnCompleteAction, still fire in order.
type ViewAnimationStep struct {
	Kind        string         `json:"kind"`
	DurationMs  int            `json:"durationMs,omitempty"`
	DelayMs     int            `json:"delayMs,omitempty"`
	Damping     float64        `json:"damping,omitempty"`
	Scale       float64        `json:"scale,omitempty"`
	RotationDeg float64        `json:"rotationDeg,omitempty"`
	OffsetX     float64        `json:"offsetX,omitempty"`
	OffsetY     float64        `json:"offsetY,omitempty"`
	Opacity     *float64       `json:"opacity,omitempty"`
	OnComplete  *LocalMutation `json:"onComplete,omitempty"`
}

// WithLocalState returns a copy of v declaring one local-state value.
func (v View) WithLocalState(key string, value LocalStateVar) View {
	next := maps.Clone(v.LocalState)
	if next == nil {
		next = map[string]LocalStateVar{}
	}
	next[key] = value
	v.LocalState = next
	return v
}

// WithLocalMutation returns a copy of v that changes local state when a
// button is pressed or a switch, picker or slider changes.
func (v View) WithLocalMutation(m LocalMutation) View {
	v.LocalMutation = cloneLocalMutation(&m)
	return v
}

// WithBindings returns a copy of v bound to local state.
func (v View) WithBindings(b ViewBindings) View {
	v.Bindings = cloneViewBindings(&b)
	return v
}

// LocalBool declares a bool local-state value.
func LocalBool(initial bool) LocalStateVar { return LocalStateVar{Type: "bool", Bool: initial} }

// LocalNumber declares a number local-state value.
func LocalNumber(initial float64) LocalStateVar {
	return LocalStateVar{Type: "number", Number: initial}
}

// LocalString declares a string local-state value.
func LocalString(initial string) LocalStateVar { return LocalStateVar{Type: "string", String: initial} }

// --- Validation ---

// localScopes lists the LocalState declarations enclosing a node, outermost
// first.
type localScopes []map[string]LocalStateVar

func (s localScopes) with(state map[string]LocalStateVar) localScopes {
	return append(slices.Clip(s), state)
}

// lookup finds the nearest declaration of key.
func (s localScopes) lookup(key string) (LocalStateVar, bool) {
	for i := len(s) - 1; i >= 0; i-- {
		if v, ok := s[i][key]; ok {
			return v, true
		}
	}
	return LocalStateVar{}, false
}

func (s localScopes) resolve(field, key string) (LocalStateVar, error) {
	if !behavior.SafeToken(key) {
		return LocalStateVar{}, fmt.Errorf("nativeui: invalid local-state key %q in %s", key, field)
	}
	v, ok := s.lookup(key)
	if !ok {
		return LocalStateVar{}, fmt.Errorf("nativeui: %s refers to undeclared local-state key %q", field, key)
	}
	return v, nil
}

func validLocalNumber(v float64) bool { return validRange(v, -maxLocalNumber, maxLocalNumber) }

func validLocalString(s string) bool { return s == "" || uitext.Plain(s, maxLocalStringBytes) }

func validateLocalState(state map[string]LocalStateVar) error {
	if len(state) > maxLocalStateKeys {
		return fmt.Errorf("nativeui: localState declares more than %d keys", maxLocalStateKeys)
	}
	for key, v := range state {
		if !behavior.SafeToken(key) {
			return fmt.Errorf("nativeui: invalid local-state key %q", key)
		}
		switch v.Reconcile {
		case "", "preserve", "server":
		default:
			return fmt.Errorf("nativeui: unsupported local-state reconcile %q", v.Reconcile)
		}
		if v.Type != "number" && (v.Min != nil || v.Max != nil) {
			return fmt.Errorf("nativeui: local-state key %q sets min or max but is not a number", key)
		}
		if err := localValueFits(v.Type, v.Bool, v.Number, v.String); err != nil {
			return fmt.Errorf("nativeui: local-state key %q: %w", key, err)
		}
		if v.Type == "number" {
			if v.Min != nil && !validLocalNumber(*v.Min) || v.Max != nil && !validLocalNumber(*v.Max) {
				return fmt.Errorf("nativeui: local-state key %q has an invalid min or max", key)
			}
			if v.Min != nil && v.Max != nil && *v.Max < *v.Min {
				return fmt.Errorf("nativeui: local-state key %q max is below min", key)
			}
			if v.Min != nil && v.Number < *v.Min || v.Max != nil && v.Number > *v.Max {
				return fmt.Errorf("nativeui: local-state key %q starts outside min..max", key)
			}
		}
	}
	return nil
}

// localValueFits checks a typed value and that the fields of other types
// are left empty.
func localValueFits(typ string, b bool, n float64, s string) error {
	switch typ {
	case "bool":
		if n != 0 || s != "" {
			return errors.New("a bool takes only bool")
		}
	case "number":
		if b || s != "" {
			return errors.New("a number takes only number")
		}
		if !validLocalNumber(n) {
			return errors.New("numbers must be finite and within ±1e9")
		}
	case "string":
		if b || n != 0 {
			return errors.New("a string takes only string")
		}
		if !validLocalString(s) {
			return fmt.Errorf("strings must be plain text of at most %d bytes", maxLocalStringBytes)
		}
	default:
		return fmt.Errorf("unsupported type %q", typ)
	}
	return nil
}

// validateLocalMutation checks m against the enclosing scopes. control is
// the node kind for a switch, picker or slider mutation, which writes the
// control's value, and "" otherwise.
func validateLocalMutation(m LocalMutation, scopes localScopes, control ViewKind) error {
	v, err := scopes.resolve("localMutation", m.Key)
	if err != nil {
		return err
	}
	fail := func(format string, args ...any) error {
		return fmt.Errorf("nativeui: localMutation on %q: "+format, append([]any{m.Key}, args...)...)
	}
	if m.Op != "cycle" && len(m.Cycle) > 0 {
		return fail("cycle entries need op cycle")
	}
	if control != "" {
		want := map[ViewKind]string{ViewSwitch: "bool", ViewPicker: "string", ViewSlider: "number"}[control]
		if m.Op != "set" || m.Bool || m.Number != 0 || m.String != "" {
			return fail("a %s writes its own value with op set and no value", control)
		}
		if v.Type != want {
			return fail("a %s writes a %s, not a %s", control, want, v.Type)
		}
		return nil
	}
	switch m.Op {
	case "toggle":
		if v.Type != "bool" || m.Bool || m.Number != 0 || m.String != "" {
			return fail("toggle needs a bool key and no value")
		}
	case "set":
		if err := localValueFits(v.Type, m.Bool, m.Number, m.String); err != nil {
			return fail("%v", err)
		}
	case "increment", "decrement":
		if v.Type != "number" || m.Bool || m.String != "" {
			return fail("%s needs a number key", m.Op)
		}
		if !validRange(m.Number, 0, maxLocalNumber) {
			return fail("%s step must be 0..1e9", m.Op)
		}
	case "cycle":
		if v.Type != "string" || m.Bool || m.Number != 0 || m.String != "" {
			return fail("cycle needs a string key and only cycle entries")
		}
		if len(m.Cycle) < 2 || len(m.Cycle) > maxLocalCycle {
			return fail("cycle needs 2..%d entries", maxLocalCycle)
		}
		for _, entry := range m.Cycle {
			if !validLocalString(entry) {
				return fail("cycle entries must be plain text of at most %d bytes", maxLocalStringBytes)
			}
		}
	default:
		return fail("unsupported op %q", m.Op)
	}
	return nil
}

func validateLocalCondition(field string, c LocalCondition, scopes localScopes) error {
	v, err := scopes.resolve(field, c.Key)
	if err != nil {
		return err
	}
	switch c.Op {
	case "truthy", "falsy":
		if c.Bool || c.Number != 0 || c.String != "" {
			return fmt.Errorf("nativeui: %s %s takes no value", field, c.Op)
		}
	case "eq", "neq":
		if err := localValueFits(v.Type, c.Bool, c.Number, c.String); err != nil {
			return fmt.Errorf("nativeui: %s on %q: %w", field, c.Key, err)
		}
	case "gt", "gte", "lt", "lte":
		if v.Type != "number" {
			return fmt.Errorf("nativeui: %s %s needs a number key", field, c.Op)
		}
		if err := localValueFits("number", c.Bool, c.Number, c.String); err != nil {
			return fmt.Errorf("nativeui: %s on %q: %w", field, c.Key, err)
		}
	default:
		return fmt.Errorf("nativeui: unsupported %s op %q", field, c.Op)
	}
	return nil
}

var localTemplateToken = regexp.MustCompile(`\{\{([A-Za-z0-9_.:-]+)\}\}`)

func validateTextTemplate(template string, scopes localScopes) error {
	if len(template) > maxTextTemplateBytes || !utf8.ValidString(template) || strings.ContainsRune(template, 0) {
		return fmt.Errorf("nativeui: textTemplate must be valid text of at most %d bytes", maxTextTemplateBytes)
	}
	for _, match := range localTemplateToken.FindAllStringSubmatch(template, -1) {
		if _, err := scopes.resolve("textTemplate", match[1]); err != nil {
			return err
		}
	}
	rest := localTemplateToken.ReplaceAllString(template, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return errors.New("nativeui: textTemplate has a malformed {{key}} token")
	}
	return nil
}

func validateBoundKey(field, key, want string, scopes localScopes) error {
	v, err := scopes.resolve(field, key)
	if err != nil {
		return err
	}
	if v.Type != want {
		return fmt.Errorf("nativeui: %s %q must be a %s key", field, key, want)
	}
	return nil
}

// validateViewLocal checks a node's LocalMutation and Bindings against the
// scopes that enclose it, its own LocalState included.
func validateViewLocal(node *View, root bool, scopes localScopes) error {
	if m := node.LocalMutation; m != nil {
		switch node.Kind {
		case ViewButton:
			if err := validateLocalMutation(*m, scopes, ""); err != nil {
				return err
			}
		case ViewSwitch, ViewPicker, ViewSlider:
			if err := validateLocalMutation(*m, scopes, node.Kind); err != nil {
				return err
			}
		default:
			return fmt.Errorf("nativeui: localMutation is for buttons, switches, pickers and sliders, not %s", node.Kind)
		}
	}
	if node.DismissLocalMutation != nil && node.Kind != ViewOverlay {
		return errors.New("nativeui: dismissLocalMutation is overlay-only")
	}
	b := node.Bindings
	if b == nil {
		return nil
	}
	if b.Visible != nil {
		if root {
			return errors.New("nativeui: the root view cannot bind visible")
		}
		if err := validateLocalCondition("visible", *b.Visible, scopes); err != nil {
			return err
		}
	}
	if b.TextTemplate != "" {
		switch node.Kind {
		case ViewText, ViewButton, ViewBadge, ViewSwitch:
		default:
			return fmt.Errorf("nativeui: textTemplate is for text, buttons, badges and switches, not %s", node.Kind)
		}
		if err := validateTextTemplate(b.TextTemplate, scopes); err != nil {
			return err
		}
	}
	for _, bound := range []struct {
		field, key, typ string
		kind            ViewKind
	}{
		{"checkedKey", b.CheckedKey, "bool", ViewSwitch},
		{"selectedKey", b.SelectedKey, "string", ViewPicker},
		{"openKey", b.OpenKey, "bool", ViewOverlay},
	} {
		if bound.key == "" {
			continue
		}
		if node.Kind != bound.kind {
			return fmt.Errorf("nativeui: %s is %s-only", bound.field, bound.kind)
		}
		if err := validateBoundKey(bound.field, bound.key, bound.typ, scopes); err != nil {
			return err
		}
	}
	if b.ActiveWhen == nil && (b.ActiveStyle != nil || b.ActiveTypography != nil) {
		return errors.New("nativeui: activeStyle and activeTypography need activeWhen")
	}
	if b.ActiveWhen != nil {
		if b.ActiveStyle == nil && b.ActiveTypography == nil {
			return errors.New("nativeui: activeWhen needs activeStyle or activeTypography")
		}
		if err := validateLocalCondition("activeWhen", *b.ActiveWhen, scopes); err != nil {
			return err
		}
		if b.ActiveStyle != nil {
			if err := validateViewStyle(*b.ActiveStyle); err != nil {
				return err
			}
		}
		if b.ActiveTypography != nil {
			if err := validateTextStyle(*b.ActiveTypography); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateGestureLocalMutations(g ViewGestures, scopes localScopes) error {
	if g.OnTap != nil && g.OnTap.LocalMutation != nil {
		if err := validateLocalMutation(*g.OnTap.LocalMutation, scopes, ""); err != nil {
			return err
		}
	}
	if g.OnHold != nil && g.OnHold.LocalMutation != nil {
		if err := validateLocalMutation(*g.OnHold.LocalMutation, scopes, ""); err != nil {
			return err
		}
	}
	if g.OnMultiTap != nil && g.OnMultiTap.LocalMutation != nil {
		if err := validateLocalMutation(*g.OnMultiTap.LocalMutation, scopes, ""); err != nil {
			return err
		}
	}
	if g.OnSwipe != nil && g.OnSwipe.LocalMutation != nil {
		if err := validateLocalMutation(*g.OnSwipe.LocalMutation, scopes, ""); err != nil {
			return err
		}
	}
	return nil
}

// validateAnimationSequence checks a sequence's shape; validateAnimationLocal
// checks its local-state references and completion action.
func validateAnimationSequence(a ViewAnimation) error {
	if a.Kind != "" && a.Kind != "sequence" {
		return fmt.Errorf("nativeui: an animation with a sequence has kind \"\" or \"sequence\", not %q", a.Kind)
	}
	if len(a.Sequence) == 0 || len(a.Sequence) > maxAnimationSteps {
		return fmt.Errorf("nativeui: animation sequence needs 1..%d steps", maxAnimationSteps)
	}
	if a.DurationMs != 0 || a.DelayMs != 0 || a.Damping != 0 || a.RepeatCount != 0 || a.AutoReverse {
		return errors.New("nativeui: a sequence sets durationMs, delayMs and damping on its steps and does not repeat")
	}
	for i, step := range a.Sequence {
		if err := validateAnimationStep(step); err != nil {
			return fmt.Errorf("nativeui: animation step %d: %w", i, err)
		}
	}
	return nil
}

func validateAnimationStep(s ViewAnimationStep) error {
	if s.DurationMs < 0 || s.DurationMs > maxAnimationStepMs || s.DelayMs < 0 || s.DelayMs > maxAnimationStepMs {
		return errors.New("durationMs and delayMs must be 0..10000")
	}
	if s.Damping != 0 && (s.Kind != "spring" || !validRange(s.Damping, 0.1, 1.0)) {
		return errors.New("damping is for springs and must be 0.1..1.0")
	}
	if s.Scale != 0 && !validRange(s.Scale, 0.05, 10) {
		return errors.New("scale must be 0.05..10")
	}
	if !validRange(s.RotationDeg, -maxAnimationRotation, maxAnimationRotation) {
		return errors.New("rotationDeg must be -3600..3600")
	}
	if !validRange(s.OffsetX, -2048, 2048) || !validRange(s.OffsetY, -2048, 2048) {
		return errors.New("offsets must be -2048..2048")
	}
	if s.Opacity != nil && !validUnit(*s.Opacity) {
		return errors.New("opacity must be 0..1")
	}
	moves := s.OffsetX != 0 || s.OffsetY != 0
	switch s.Kind {
	case "spring", "ease-out", "ease-in-out", "linear":
	case "fade-out":
		if moves || s.Scale != 0 || s.RotationDeg != 0 {
			return errors.New("fade-out sets only opacity")
		}
	case "pulse":
		if moves || s.RotationDeg != 0 || s.Opacity != nil {
			return errors.New("pulse sets only scale")
		}
	case "spin", "flip-y":
		if moves || s.Scale != 0 || s.Opacity != nil {
			return fmt.Errorf("%s sets only rotationDeg", s.Kind)
		}
	default:
		return fmt.Errorf("unsupported kind %q", s.Kind)
	}
	return nil
}

func validateAnimationLocal(a ViewAnimation, scopes localScopes, actions map[string]Handle) error {
	for _, step := range a.Sequence {
		if step.OnComplete != nil {
			if err := validateLocalMutation(*step.OnComplete, scopes, ""); err != nil {
				return err
			}
		}
	}
	if a.OnComplete != nil {
		if err := validateLocalMutation(*a.OnComplete, scopes, ""); err != nil {
			return err
		}
	}
	if a.OnCompleteAction != "" && (!behavior.SafeToken(a.OnCompleteAction) || actions[a.OnCompleteAction] == nil) {
		return fmt.Errorf("nativeui: undeclared animation onCompleteAction %q", a.OnCompleteAction)
	}
	if len(a.OnCompleteValues) > 0 && a.OnCompleteAction == "" {
		return errors.New("nativeui: animation onCompleteValues need onCompleteAction")
	}
	if err := validateActionValues(a.OnCompleteValues); err != nil {
		return err
	}
	if a.TriggerKey != "" {
		if _, err := scopes.resolve("triggerKey", a.TriggerKey); err != nil {
			return err
		}
	}
	return nil
}

// --- Client-side store ---

// LocalStore keeps the local-state values of one mounted view tree. A
// renderer written in Go (the desktop window and the WebView's first paint)
// calls Sync with each tree Go sends, Resolve to get the tree it draws, and
// Apply when a control fires a LocalMutation.
type LocalStore struct {
	scopes map[string]map[string]*localEntry
	// chains maps each node of the last resolved tree to the scope keys
	// enclosing it, outermost first.
	chains map[*View][]string
	// keys maps each node of the last resolved tree to its scope key in
	// the tree Resolve was given.
	keys map[*View]string
}

type localEntry struct {
	decl  LocalStateVar
	value LocalStateVar
}

// NewLocalStore returns an empty store.
func NewLocalStore() *LocalStore {
	return &LocalStore{scopes: map[string]map[string]*localEntry{}, chains: map[*View][]string{}, keys: map[*View]string{}}
}

// LocalScopeKey is a node's local-state scope identity: "#" and its ID when
// it has one, otherwise its parent's key and its index, with "/" for an
// unidentified root.
func LocalScopeKey(v *View, parent string, index int) string {
	if v.ID != "" {
		return "#" + v.ID
	}
	switch parent {
	case "":
		return "/"
	case "/":
		return "/" + strconv.Itoa(index)
	}
	return parent + "/" + strconv.Itoa(index)
}

func localInitial(decl LocalStateVar) LocalStateVar {
	return LocalStateVar{Type: decl.Type, Bool: decl.Bool, Number: decl.Number, String: decl.String}
}

func localSameValue(a, b LocalStateVar) bool {
	return a.Type == b.Type && a.Bool == b.Bool && a.Number == b.Number && a.String == b.String
}

func localClamp(v LocalStateVar, decl LocalStateVar) LocalStateVar {
	if v.Type != "number" {
		return v
	}
	v.Number = math.Max(-maxLocalNumber, math.Min(maxLocalNumber, v.Number))
	if decl.Min != nil {
		v.Number = math.Max(*decl.Min, v.Number)
	}
	if decl.Max != nil {
		v.Number = math.Min(*decl.Max, v.Number)
	}
	return v
}

// Sync records the values declared in root. A new key starts at its
// declared value; a "server" key takes a changed declared value; keys and
// scopes no longer declared are forgotten.
func (s *LocalStore) Sync(root *View) {
	seen := map[string]bool{}
	var walk func(v *View, key string)
	walk = func(v *View, key string) {
		if len(v.LocalState) > 0 {
			seen[key] = true
			vars := s.scopes[key]
			if vars == nil {
				vars = map[string]*localEntry{}
				s.scopes[key] = vars
			}
			for name := range vars {
				if _, ok := v.LocalState[name]; !ok {
					delete(vars, name)
				}
			}
			for name, decl := range v.LocalState {
				e := vars[name]
				switch {
				case e == nil || e.decl.Type != decl.Type:
					vars[name] = &localEntry{decl: decl, value: localInitial(decl)}
					continue
				case decl.Reconcile == "server" && !localSameValue(localInitial(e.decl), localInitial(decl)):
					e.value = localInitial(decl)
				}
				e.decl = decl
				e.value = localClamp(e.value, decl)
			}
		}
		for i := range v.Children {
			walk(&v.Children[i], LocalScopeKey(&v.Children[i], key, i))
		}
	}
	if root != nil {
		walk(root, LocalScopeKey(root, "", 0))
	}
	for key := range s.scopes {
		if !seen[key] {
			delete(s.scopes, key)
		}
	}
}

func (s *LocalStore) entry(chain []string, key string) *localEntry {
	for i := len(chain) - 1; i >= 0; i-- {
		if e := s.scopes[chain[i]][key]; e != nil {
			return e
		}
	}
	return nil
}

// LocalConditionHolds reports whether c holds for value.
func LocalConditionHolds(c LocalCondition, value LocalStateVar) bool {
	switch c.Op {
	case "truthy":
		return localTruthy(value)
	case "falsy":
		return !localTruthy(value)
	case "eq", "neq":
		same := false
		switch value.Type {
		case "bool":
			same = value.Bool == c.Bool
		case "number":
			same = value.Number == c.Number
		case "string":
			same = value.String == c.String
		}
		return same == (c.Op == "eq")
	case "gt":
		return value.Type == "number" && value.Number > c.Number
	case "gte":
		return value.Type == "number" && value.Number >= c.Number
	case "lt":
		return value.Type == "number" && value.Number < c.Number
	case "lte":
		return value.Type == "number" && value.Number <= c.Number
	}
	return false
}

func localTruthy(v LocalStateVar) bool {
	switch v.Type {
	case "bool":
		return v.Bool
	case "number":
		return v.Number != 0
	case "string":
		return v.String != ""
	}
	return false
}

// FormatLocalValue writes a value as a text template shows it.
func FormatLocalValue(v LocalStateVar) string {
	switch v.Type {
	case "bool":
		return strconv.FormatBool(v.Bool)
	case "number":
		return strconv.FormatFloat(v.Number, 'f', -1, 64)
	}
	return v.String
}

func (s *LocalStore) holds(chain []string, c *LocalCondition) (holds, known bool) {
	e := s.entry(chain, c.Key)
	if e == nil {
		return false, false
	}
	return LocalConditionHolds(*c, e.value), true
}

// Resolve returns the tree root shows with the store's values: nodes whose
// Visible condition fails are left out, and text, checked, selected, open
// and active styles follow their bindings. The result shares unchanged
// parts with root; treat both as read-only. Apply and TriggerValue take
// nodes of the tree Resolve last returned.
func (s *LocalStore) Resolve(root *View) *View {
	s.chains, s.keys = map[*View][]string{}, map[*View]string{}
	if root == nil {
		return nil
	}
	key := LocalScopeKey(root, "", 0)
	out, chain, _ := s.resolveNode(*root, key, nil)
	resolved := &out
	s.chains[resolved], s.keys[resolved] = chain, key
	return resolved
}

func (s *LocalStore) resolveNode(v View, key string, chain []string) (View, []string, bool) {
	if len(v.LocalState) > 0 {
		chain = append(slices.Clip(chain), key)
	}
	if b := v.Bindings; b != nil {
		if b.Visible != nil {
			if holds, known := s.holds(chain, b.Visible); known && !holds {
				return View{}, nil, false
			}
		}
		if b.TextTemplate != "" {
			text := localTemplateToken.ReplaceAllStringFunc(b.TextTemplate, func(token string) string {
				if e := s.entry(chain, token[2:len(token)-2]); e != nil {
					return FormatLocalValue(e.value)
				}
				return token
			})
			if v.Kind == ViewText {
				v.Text = text
			} else {
				v.Label = text
			}
		}
		if e := s.boundEntry(chain, b.CheckedKey, "bool"); e != nil {
			v.Checked = e.value.Bool
		}
		if e := s.boundEntry(chain, b.SelectedKey, "string"); e != nil {
			v.Selected = e.value.String
		}
		if e := s.boundEntry(chain, b.OpenKey, "bool"); e != nil {
			v.Open = e.value.Bool
		}
		if b.ActiveWhen != nil {
			if holds, _ := s.holds(chain, b.ActiveWhen); holds {
				if b.ActiveStyle != nil {
					merged := MergeViewStyle(v.Style, *b.ActiveStyle)
					v.Style = &merged
				}
				if b.ActiveTypography != nil {
					merged := MergeTextStyle(v.Typography, *b.ActiveTypography)
					v.Typography = &merged
				}
			}
		}
	}
	if len(v.Children) > 0 {
		kids := make([]View, 0, len(v.Children))
		chains := make([][]string, 0, len(v.Children))
		keys := make([]string, 0, len(v.Children))
		for i := range v.Children {
			childKey := LocalScopeKey(&v.Children[i], key, i)
			child, childChain, visible := s.resolveNode(v.Children[i], childKey, chain)
			if visible {
				kids = append(kids, child)
				chains = append(chains, childChain)
				keys = append(keys, childKey)
			}
		}
		for i := range kids {
			s.chains[&kids[i]], s.keys[&kids[i]] = chains[i], keys[i]
		}
		if len(kids) == 0 {
			kids = nil
		}
		v.Children = kids
	}
	return v, chain, true
}

func (s *LocalStore) boundEntry(chain []string, key, typ string) *localEntry {
	if key == "" {
		return nil
	}
	if e := s.entry(chain, key); e != nil && e.value.Type == typ {
		return e
	}
	return nil
}

// Key returns node's scope key, a node of the tree Resolve last returned.
// The key counts the node's position among its siblings in the tree
// Resolve was given, so it does not move when a binding hides a sibling.
func (s *LocalStore) Key(node *View) (string, bool) {
	key, ok := s.keys[node]
	return key, ok
}

// Value returns the value key resolves to at node, a node of the tree
// Resolve last returned.
func (s *LocalStore) Value(node *View, key string) (LocalStateVar, bool) {
	chain, ok := s.chains[node]
	if !ok {
		return LocalStateVar{}, false
	}
	if e := s.entry(chain, key); e != nil {
		return e.value, true
	}
	return LocalStateVar{}, false
}

// TriggerValue returns the formatted value of node's animation TriggerKey.
func (s *LocalStore) TriggerValue(node *View) (string, bool) {
	if node == nil || node.Animation == nil || node.Animation.TriggerKey == "" {
		return "", false
	}
	v, ok := s.Value(node, node.Animation.TriggerKey)
	if !ok {
		return "", false
	}
	return v.Type + ":" + FormatLocalValue(v), true
}

// Apply runs m at node, a node of the tree Resolve last returned. control,
// when not nil, is a switch's, picker's or slider's new value, which a
// "set" writes. Apply reports whether a value changed; the caller then
// resolves the tree again.
func (s *LocalStore) Apply(node *View, m LocalMutation, control *LocalStateVar) bool {
	chain, ok := s.chains[node]
	if !ok {
		return false
	}
	e := s.entry(chain, m.Key)
	if e == nil {
		return false
	}
	next, ok := NextLocalValue(e.value, m, control)
	if !ok {
		return false
	}
	next = localClamp(next, e.decl)
	if localSameValue(next, e.value) {
		return false
	}
	e.value = next
	return true
}

// NextLocalValue returns the value m makes of current, or false when m
// does not apply to its type.
func NextLocalValue(current LocalStateVar, m LocalMutation, control *LocalStateVar) (LocalStateVar, bool) {
	next := current
	switch m.Op {
	case "toggle":
		if current.Type != "bool" {
			return current, false
		}
		next.Bool = !current.Bool
	case "set":
		src := LocalStateVar{Type: current.Type, Bool: m.Bool, Number: m.Number, String: m.String}
		if control != nil {
			src = *control
		}
		if src.Type != current.Type {
			return current, false
		}
		next = LocalStateVar{Type: current.Type, Bool: src.Bool, Number: src.Number, String: src.String}
	case "increment", "decrement":
		if current.Type != "number" {
			return current, false
		}
		step := m.Number
		if step == 0 {
			step = 1
		}
		if m.Op == "decrement" {
			step = -step
		}
		next.Number = current.Number + step
	case "cycle":
		if current.Type != "string" || len(m.Cycle) == 0 {
			return current, false
		}
		i := slices.Index(m.Cycle, current.String)
		next.String = m.Cycle[(i+1)%len(m.Cycle)]
	default:
		return current, false
	}
	return next, true
}

// MergeViewStyle returns base with each set field of over in its place.
func MergeViewStyle(base *ViewStyle, over ViewStyle) ViewStyle {
	var out ViewStyle
	if base != nil {
		out = cloneViewStyle(*base)
	}
	mergeSetFields(reflect.ValueOf(&out).Elem(), reflect.ValueOf(cloneViewStyle(over)))
	return out
}

// MergeTextStyle returns base with each set field of over in its place.
func MergeTextStyle(base *TextStyle, over TextStyle) TextStyle {
	var out TextStyle
	if base != nil {
		out = cloneTextStyle(*base)
	}
	mergeSetFields(reflect.ValueOf(&out).Elem(), reflect.ValueOf(cloneTextStyle(over)))
	return out
}

func mergeSetFields(dst, src reflect.Value) {
	for i := 0; i < src.NumField(); i++ {
		field, value := dst.Field(i), src.Field(i)
		if field.CanSet() && value.CanInterface() && !value.IsZero() {
			field.Set(value)
		}
	}
}

// --- Cloning ---

func cloneLocalMutation(m *LocalMutation) *LocalMutation {
	if m == nil {
		return nil
	}
	cp := *m
	cp.Cycle = slices.Clone(m.Cycle)
	return &cp
}

func cloneLocalCondition(c *LocalCondition) *LocalCondition {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

func cloneLocalState(state map[string]LocalStateVar) map[string]LocalStateVar {
	if state == nil {
		return nil
	}
	out := make(map[string]LocalStateVar, len(state))
	for k, v := range state {
		if v.Min != nil {
			n := *v.Min
			v.Min = &n
		}
		if v.Max != nil {
			n := *v.Max
			v.Max = &n
		}
		out[k] = v
	}
	return out
}

func cloneViewBindings(b *ViewBindings) *ViewBindings {
	if b == nil {
		return nil
	}
	cp := *b
	cp.Visible = cloneLocalCondition(b.Visible)
	cp.ActiveWhen = cloneLocalCondition(b.ActiveWhen)
	if b.ActiveStyle != nil {
		st := cloneViewStyle(*b.ActiveStyle)
		cp.ActiveStyle = &st
	}
	if b.ActiveTypography != nil {
		t := cloneTextStyle(*b.ActiveTypography)
		cp.ActiveTypography = &t
	}
	return &cp
}

func cloneViewAnimation(a *ViewAnimation) *ViewAnimation {
	if a == nil {
		return nil
	}
	cp := *a
	cp.OnComplete = cloneLocalMutation(a.OnComplete)
	cp.OnCompleteValues = maps.Clone(a.OnCompleteValues)
	if a.Sequence != nil {
		cp.Sequence = make([]ViewAnimationStep, len(a.Sequence))
		for i, step := range a.Sequence {
			if step.Opacity != nil {
				o := *step.Opacity
				step.Opacity = &o
			}
			step.OnComplete = cloneLocalMutation(step.OnComplete)
			cp.Sequence[i] = step
		}
	}
	return &cp
}
