package nativeui

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateScreenTheme(theme ScreenTheme) error {
	switch theme.Appearance {
	case "", "dark", "light":
	default:
		return fmt.Errorf("nativeui: unsupported theme appearance %q", theme.Appearance)
	}
	if theme.Background != nil {
		if err := validateFill(*theme.Background); err != nil {
			return err
		}
	}
	if theme.AccentHex != "" && !validHexColor(theme.AccentHex) {
		return fmt.Errorf("nativeui: invalid theme accentHex %q", theme.AccentHex)
	}
	switch theme.SheetStyle {
	case "", "frosted-dark", "frosted-light", "card":
	default:
		return fmt.Errorf("nativeui: unsupported sheetStyle %q", theme.SheetStyle)
	}
	return nil
}

func validateViewTree(root View, actions map[string]Handle, componentIDs map[string]bool) error {
	count := 0
	return validateViewTreeWithCount(&root, actions, componentIDs, &count)
}

func validateViewTreeWithCount(root *View, actions map[string]Handle, componentIDs map[string]bool, count *int) error {
	v := viewTreeValidator{actions: actions, componentIDs: componentIDs, count: count, seenIDs: make(map[string]bool)}
	return v.walk(root, 1, nil)
}

type viewTreeValidator struct {
	actions      map[string]Handle
	componentIDs map[string]bool
	count        *int
	seenIDs      map[string]bool
}

func (v *viewTreeValidator) walk(node *View, depth int, scopes localScopes) error {
	*v.count++
	if *v.count > maxViewNodes {
		return fmt.Errorf("nativeui: view tree exceeds maximum %d nodes", maxViewNodes)
	}
	if depth > maxViewDepth {
		return fmt.Errorf("nativeui: view tree exceeds maximum depth %d", maxViewDepth)
	}
	if node.ID != "" {
		if !behavior.SafeToken(node.ID) || v.seenIDs[node.ID] {
			return fmt.Errorf("nativeui: invalid or duplicate view id %q", node.ID)
		}
		v.seenIDs[node.ID] = true
	}
	if len(node.LocalState) > 0 {
		if err := validateLocalState(node.LocalState); err != nil {
			return err
		}
		scopes = scopes.with(node.LocalState)
	}
	if err := validateViewLocal(node, depth == 1, scopes); err != nil {
		return err
	}
	if err := v.validateKind(node, scopes); err != nil {
		return err
	}
	if err := validateViewAppearance(node); err != nil {
		return err
	}
	if err := v.validateInteractions(node, scopes); err != nil {
		return err
	}
	for i := range node.Children {
		if err := v.walk(&node.Children[i], depth+1, scopes); err != nil {
			return err
		}
	}
	if g := node.Gestures; g != nil && (g.OnTap != nil || g.OnMultiTap != nil || g.OnHold != nil || g.OnSwipe != nil || g.OnScrub != nil || g.OnDraw != nil || g.Draggable != nil || g.Motion != nil) &&
		strings.TrimSpace(node.AccessibilityLabel) == "" {
		if vector, text := viewVectorAndText(node); vector && !text {
			return errors.New("nativeui: vector-only view gestures require an accessibilityLabel")
		}
	}
	return nil
}

func (v *viewTreeValidator) validateKind(node *View, scopes localScopes) error {
	switch node.Kind {
	case ViewVStack, ViewHStack, ViewZStack, ViewBox:
	case ViewScroll:
		if node.Axis != "" && node.Axis != "vertical" && node.Axis != "horizontal" {
			return fmt.Errorf("nativeui: invalid scroll axis %q", node.Axis)
		}
	case ViewSpacer:
		if len(node.Children) != 0 {
			return errors.New("nativeui: spacer cannot have children")
		}
	case ViewText:
		return v.validateText(node)
	case ViewButton:
		return v.validateButton(node)
	case ViewBadge:
		return v.validateBadge(node)
	case ViewSwitch:
		return v.validateSwitch(node)
	case ViewDivider:
		if len(node.Children) != 0 {
			return errors.New("nativeui: divider node cannot have children")
		}
		if !validNonNeg(node.Thickness, 32) {
			return errors.New("nativeui: invalid divider thickness")
		}
	case ViewVector:
		return v.validateVector(node)
	case ViewSlot:
		return v.validateSlot(node)
	case ViewImage:
		if len(node.Children) != 0 {
			return errors.New("nativeui: image node cannot have children")
		}
		return validateImageNode(node)
	case ViewTextInput:
		if len(node.Children) != 0 {
			return errors.New("nativeui: text-input node cannot have children")
		}
		return validateTextInputNode(node, v.actions)
	case ViewSlider:
		if len(node.Children) != 0 {
			return errors.New("nativeui: slider node cannot have children")
		}
		return validateSliderNode(node, v.actions)
	case ViewPicker:
		if len(node.Children) != 0 {
			return errors.New("nativeui: picker node cannot have children")
		}
		return validatePickerNode(node, v.actions)
	case ViewGrid:
		return v.validateGrid(node)
	case ViewOverlay:
		return v.validateOverlay(node, scopes)
	default:
		return fmt.Errorf("nativeui: unsupported view kind %q", node.Kind)
	}
	return nil
}

func (v *viewTreeValidator) validateText(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: text node cannot have children")
	}
	if len(node.Text) > 8192 {
		return errors.New("nativeui: text node exceeds 8192 bytes")
	}
	if node.MaxLines < 0 || node.MaxLines > 100 {
		return errors.New("nativeui: invalid text maxLines")
	}
	return nil
}

func (v *viewTreeValidator) validateButton(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: button node cannot have children")
	}
	if strings.TrimSpace(node.Label) == "" {
		if node.Icon == "" {
			return errors.New("nativeui: button node requires a label or icon")
		}
		if strings.TrimSpace(node.AccessibilityLabel) == "" {
			return errors.New("nativeui: icon-only view button requires an accessibilityLabel")
		}
	}
	if node.Action != "" && node.Destination != "" {
		return errors.New("nativeui: button node cannot set both action and destination")
	}
	if node.Action != "" {
		if !behavior.SafeToken(node.Action) || v.actions[node.Action] == nil {
			return fmt.Errorf("nativeui: undeclared view button action %q", node.Action)
		}
	}
	if err := validateActionValues(node.Values); err != nil {
		return err
	}
	return nil
}

func (v *viewTreeValidator) validateGrid(node *View) error {
	if node.Columns < 0 || node.Columns > maxGridColumns {
		return fmt.Errorf("nativeui: grid columns must be 0..%d", maxGridColumns)
	}
	if !validNonNeg(node.MinItemWidth, 4096) {
		return errors.New("nativeui: invalid grid minItemWidth")
	}
	if node.Columns == 0 && node.MinItemWidth == 0 {
		return errors.New("nativeui: grid requires columns or minItemWidth")
	}
	if !validNonNeg(node.ColumnSpacing, 256) {
		return errors.New("nativeui: invalid grid columnSpacing")
	}
	return nil
}

func (v *viewTreeValidator) validateOverlay(node *View, scopes localScopes) error {
	switch node.OverlayStyle {
	case "", "sheet", "center", "popover", "fullscreen":
	default:
		return fmt.Errorf("nativeui: unsupported overlayStyle %q", node.OverlayStyle)
	}
	if node.BackdropHex != "" && !validHexColor(node.BackdropHex) {
		return fmt.Errorf("nativeui: invalid overlay backdropHex %q", node.BackdropHex)
	}
	if node.DismissAction != "" && (!behavior.SafeToken(node.DismissAction) || v.actions[node.DismissAction] == nil) {
		return fmt.Errorf("nativeui: undeclared overlay dismissAction %q", node.DismissAction)
	}
	if node.DismissLocalMutation != nil {
		if err := validateLocalMutation(*node.DismissLocalMutation, scopes, ""); err != nil {
			return err
		}
	}
	if err := validateActionValues(node.Values); err != nil {
		return err
	}
	return nil
}

func (v *viewTreeValidator) validateSwitch(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: switch node cannot have children")
	}
	if node.Action != "" && (!behavior.SafeToken(node.Action) || v.actions[node.Action] == nil) {
		return fmt.Errorf("nativeui: undeclared view switch action %q", node.Action)
	}
	if err := validateActionValues(node.Values); err != nil {
		return err
	}
	return nil
}

func validateViewAppearance(node *View) error {
	if node.Kind != ViewGrid && (node.Columns != 0 || node.MinItemWidth != 0 || node.ColumnSpacing != 0) {
		return errors.New("nativeui: columns, minItemWidth and columnSpacing are grid-only")
	}

	switch node.Align {
	case "", "leading", "center", "trailing", "fill",
		"top", "bottom", "top-leading", "top-trailing", "bottom-leading", "bottom-trailing":
	default:
		return fmt.Errorf("nativeui: unsupported view align %q", node.Align)
	}
	if node.Justify != "" && node.Justify != "start" && node.Justify != "center" && node.Justify != "end" && node.Justify != "space-between" && node.Justify != "equal" {
		return fmt.Errorf("nativeui: unsupported view justify %q", node.Justify)
	}
	if node.Spacing < 0 || node.Spacing > 256 || math.IsNaN(node.Spacing) || math.IsInf(node.Spacing, 0) {
		return errors.New("nativeui: invalid view spacing")
	}
	if node.Icon != "" && knownIcon(node.Icon) == "" {
		return fmt.Errorf("nativeui: unsupported view icon %q", node.Icon)
	}
	if node.TintHex != "" && !validHexColor(node.TintHex) {
		return fmt.Errorf("nativeui: invalid tintHex %q", node.TintHex)
	}
	if node.AccessibilityLabel != "" && !uitext.Plain(node.AccessibilityLabel, 256) {
		return errors.New("nativeui: invalid accessibilityLabel")
	}
	if node.AccessibilityHint != "" && !uitext.Plain(node.AccessibilityHint, 256) {
		return errors.New("nativeui: invalid accessibilityHint")
	}
	if node.Style != nil {
		if err := validateViewStyle(*node.Style); err != nil {
			return err
		}
	}
	if node.Typography != nil {
		if err := validateTextStyle(*node.Typography); err != nil {
			return err
		}
	}
	return nil
}

func (v *viewTreeValidator) validateInteractions(node *View, scopes localScopes) error {
	if node.Gestures != nil {
		if err := validateViewGestures(*node.Gestures, v.actions); err != nil {
			return err
		}
		// Native renderers find the items through a node ID.
		if drop := node.Gestures.DropTarget; drop != nil && drop.Positions != nil && drop.Positions.ContainerID == "" && node.ID == "" {
			return errors.New("nativeui: dropTarget positions need an id on the target or a containerId")
		}
		if err := validateGestureLocalMutations(*node.Gestures, scopes); err != nil {
			return err
		}
	}
	if node.Animation != nil {
		if err := validateViewAnimation(*node.Animation); err != nil {
			return err
		}
		if err := validateAnimationLocal(*node.Animation, scopes, v.actions); err != nil {
			return err
		}
	}
	return nil
}

var imageAssetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var imageDataPrefixes = []string{
	"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,", "data:image/gif;base64,",
}

func (v *viewTreeValidator) validateBadge(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: badge node cannot have children")
	}
	if strings.TrimSpace(node.Label) == "" && node.Icon == "" {
		return errors.New("nativeui: badge node requires a label or icon")
	}
	return nil
}

func (v *viewTreeValidator) validateVector(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: vector node cannot have children")
	}
	if err := validateVectorPath(node.PathData); err != nil {
		return err
	}
	if !validNonNeg(node.Thickness, 12) {
		return errors.New("nativeui: invalid vector thickness")
	}
	return nil
}

func (v *viewTreeValidator) validateSlot(node *View) error {
	if len(node.Children) != 0 {
		return errors.New("nativeui: slot node cannot have children; wrap in zstack for overlays")
	}
	if !behavior.SafeToken(node.ComponentID) || !v.componentIDs[node.ComponentID] {
		return fmt.Errorf("nativeui: slot references unknown componentId %q", node.ComponentID)
	}
	return nil
}
