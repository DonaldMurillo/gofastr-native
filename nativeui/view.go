package nativeui

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// CapabilityView identifies renderer support for Go-authored composable view
// trees (layout stacks, styling tokens, transforms, gestures, animations,
// themed chrome, and embedded compiled component slots).
const CapabilityView Capability = "view/v1"

const (
	maxViewNodes       = 1024
	maxViewDepth       = 24
	maxGradientStops   = 8
	maxActionValueKeys = 16
	maxVectorPathBytes = 1024
)

// ScreenTheme configures screen-level appearance, full-bleed presentation, and
// modal sheet styling independently of platform default light/grouped chrome.
type ScreenTheme struct {
	// Appearance selects "", "dark", or "light".
	Appearance string `json:"appearance,omitempty"`
	// Background fills the screen canvas behind the view tree.
	Background *Fill `json:"background,omitempty"`
	// AccentHex sets the primary tint color as "#RRGGBB" or "#RRGGBBAA".
	AccentHex string `json:"accentHex,omitempty"`
	// FullBleed hides standard navigation chrome and extends edge-to-edge.
	FullBleed bool `json:"fullBleed,omitempty"`
	// SheetStyle selects "", "frosted-dark", "frosted-light", or "card".
	SheetStyle string `json:"sheetStyle,omitempty"`
}

// ViewKind names one composable node type inside Screen.View.
type ViewKind string

const (
	ViewVStack  ViewKind = "vstack"
	ViewHStack  ViewKind = "hstack"
	ViewZStack  ViewKind = "zstack"
	ViewScroll  ViewKind = "scroll"
	ViewBox     ViewKind = "box"
	ViewSpacer  ViewKind = "spacer"
	ViewText    ViewKind = "text"
	ViewButton  ViewKind = "button"
	ViewBadge   ViewKind = "badge"
	ViewSwitch  ViewKind = "switch"
	ViewDivider ViewKind = "divider"
	ViewVector  ViewKind = "vector"
	ViewSlot    ViewKind = "slot"
)

// View is a Go-authored composable UI node rendered natively by renderers that
// advertise CapabilityView ("view/v1").
type View struct {
	ID   string   `json:"id,omitempty"`
	Kind ViewKind `json:"kind"`

	// Layout options (stacks and scroll containers).
	Spacing float64 `json:"spacing,omitempty"`
	// Align controls cross-axis alignment: "", "leading", "center", "trailing", "fill",
	// plus ZStack corner/edge alignments: "top", "bottom", "top-leading", "top-trailing",
	// "bottom-leading", "bottom-trailing".
	Align string `json:"align,omitempty"`
	// Justify controls main-axis distribution: "", "start", "center", "end", "space-between", "equal".
	Justify string `json:"justify,omitempty"`
	// Axis selects "vertical" (default) or "horizontal" for ViewScroll.
	Axis string `json:"axis,omitempty"`

	// Content properties (leaf controls).
	Text        string            `json:"text,omitempty"`
	Label       string            `json:"label,omitempty"`
	Icon        Icon              `json:"icon,omitempty"`
	MaxLines    int               `json:"maxLines,omitempty"`
	Checked     bool              `json:"checked,omitempty"`
	Disabled    bool              `json:"disabled,omitempty"`
	Action      string            `json:"action,omitempty"`
	Values      map[string]string `json:"values,omitempty"`
	Destination string            `json:"destination,omitempty"`
	TintHex     string            `json:"tintHex,omitempty"`
	Thickness   float64           `json:"thickness,omitempty"`
	// PathData holds a 24x24 viewBox SVG path with absolute M, L, Q, C and Z commands.
	PathData string `json:"pathData,omitempty"`

	// ComponentID binds a ViewSlot node to an entry in Screen.Components by ID.
	ComponentID string `json:"componentId,omitempty"`

	Style      *ViewStyle     `json:"style,omitempty"`
	Typography *TextStyle     `json:"typography,omitempty"`
	Gestures   *ViewGestures  `json:"gestures,omitempty"`
	Animation  *ViewAnimation `json:"animation,omitempty"`

	AccessibilityLabel string `json:"accessibilityLabel,omitempty"`
	AccessibilityHint  string `json:"accessibilityHint,omitempty"`
	AccessibilityID    string `json:"accessibilityId,omitempty"`

	Children []View `json:"children,omitempty"`
}

// Fill describes either a solid color or a multi-stop linear/radial gradient.
type Fill struct {
	SolidHex string    `json:"solidHex,omitempty"`
	Gradient *Gradient `json:"gradient,omitempty"`
}

// Gradient describes a bounded multi-stop color gradient.
type Gradient struct {
	// Kind is "linear" or "radial".
	Kind     string      `json:"kind"`
	AngleDeg float64     `json:"angleDeg,omitempty"`
	Stops    []ColorStop `json:"stops"`
}

// ColorStop positions one hex color along a gradient (0..1).
type ColorStop struct {
	ColorHex string  `json:"colorHex"`
	Location float64 `json:"location"`
}

// BorderStyle configures a node's stroke rim and corner radius.
type BorderStyle struct {
	ColorHex string    `json:"colorHex,omitempty"`
	Gradient *Gradient `json:"gradient,omitempty"`
	Width    float64   `json:"width,omitempty"`
	Radius   float64   `json:"radius,omitempty"`
}

// ShadowStyle configures drop shadow or ambient glow around a node.
type ShadowStyle struct {
	ColorHex string  `json:"colorHex"`
	Radius   float64 `json:"radius,omitempty"`
	Opacity  float64 `json:"opacity,omitempty"`
	DX       float64 `json:"dx,omitempty"`
	DY       float64 `json:"dy,omitempty"`
}

// EdgeInsets specifies logical point padding around a node's content.
type EdgeInsets struct {
	Top      float64 `json:"top,omitempty"`
	Leading  float64 `json:"leading,omitempty"`
	Bottom   float64 `json:"bottom,omitempty"`
	Trailing float64 `json:"trailing,omitempty"`
}

// ViewStyle carries declarative visual and layout properties for any View node.
type ViewStyle struct {
	Background *Fill `json:"background,omitempty"`
	// Blur selects "", "dark", "ultra-thin-dark", "light", or "system".
	Blur           string       `json:"blur,omitempty"`
	Border         *BorderStyle `json:"border,omitempty"`
	Shadow         *ShadowStyle `json:"shadow,omitempty"`
	Padding        *EdgeInsets  `json:"padding,omitempty"`
	Flex           float64      `json:"flex,omitempty"`
	Width          float64      `json:"width,omitempty"`
	Height         float64      `json:"height,omitempty"`
	MinWidth       float64      `json:"minWidth,omitempty"`
	MinHeight      float64      `json:"minHeight,omitempty"`
	MaxWidth       float64      `json:"maxWidth,omitempty"`
	MaxHeight      float64      `json:"maxHeight,omitempty"`
	Opacity        *float64     `json:"opacity,omitempty"`
	RotationDeg    float64      `json:"rotationDeg,omitempty"`
	Scale          float64      `json:"scale,omitempty"`
	OffsetX        float64      `json:"offsetX,omitempty"`
	OffsetY        float64      `json:"offsetY,omitempty"`
	SafeArea       bool         `json:"safeArea,omitempty"`       // UIKit content uses the safe-area guide.
	ShowsIndicator bool         `json:"showsIndicator,omitempty"` // UIKit and Android scroll indicator.
	ClipToBounds   bool         `json:"clipToBounds,omitempty"`
	MultiTouch     bool         `json:"multiTouch,omitempty"`
}

// TextStyle controls typography for ViewText, ViewButton, and ViewBadge nodes.
type TextStyle struct {
	Size float64 `json:"size,omitempty"`
	// Weight selects "", "light", "regular", "medium", "semibold", "bold", "heavy".
	Weight   string `json:"weight,omitempty"`
	ColorHex string `json:"colorHex,omitempty"`
	// Align selects "", "leading", "center", "trailing".
	Align        string       `json:"align,omitempty"`
	Tabular      bool         `json:"tabular,omitempty"`
	Monospace    bool         `json:"monospace,omitempty"`
	AdjustsToFit bool         `json:"adjustsToFit,omitempty"`
	Shadow       *ShadowStyle `json:"shadow,omitempty"`
}

// ViewGestures attaches direct-manipulation gestures directly to a Go View node.
type ViewGestures struct {
	OnTap      *ViewAction `json:"onTap,omitempty"`
	OnHold     *HoldAction `json:"onHold,omitempty"`
	Draggable  *DragSource `json:"draggable,omitempty"`
	DropTarget *DropZone   `json:"dropTarget,omitempty"`
	Motion     *ViewMotion `json:"motion,omitempty"`
}

// ViewAction dispatches a registered route action with static values.
type ViewAction struct {
	Action string            `json:"action"`
	Values map[string]string `json:"values,omitempty"`
	// Haptic selects optional feedback: "", "light", "medium", "heavy", "rigid", "selection", "success", "warning", "error".
	Haptic string `json:"haptic,omitempty"`
	// GuardInset ignores taps within this many logical points of all four edges.
	GuardInset float64 `json:"guardInset,omitempty"`
	// GuardInsets ignores taps within per-edge logical points on UIKit for
	// adjacent controls and neighboring toolbars.
	GuardInsets *EdgeInsets `json:"guardInsets,omitempty"`
	// FlashHex triggers an immediate translucent touch-down wash fading out over 220ms.
	FlashHex string `json:"flashHex,omitempty"`
}

// HoldAction dispatches a registered route action on press-and-hold with optional
// repeat firing and automatic cancellation if the pointer moves beyond DragCancelPt.
type HoldAction struct {
	Action       string            `json:"action"`
	Values       map[string]string `json:"values,omitempty"`
	DelayMs      int               `json:"delayMs,omitempty"`
	RepeatMs     int               `json:"repeatMs,omitempty"`
	DragCancelPt float64           `json:"dragCancelPt,omitempty"`
	Haptic       string            `json:"haptic,omitempty"`
}

// DragSource marks a node as draggable onto any View node with a DropTarget.
type DragSource struct {
	Payload          string `json:"payload"`
	MultiTouchRemove bool   `json:"multiTouchRemove,omitempty"`
	SwirlMultiply    bool   `json:"swirlMultiply,omitempty"`
	SwirlMax         int    `json:"swirlMax,omitempty"`
	PreviewLabel     string `json:"previewLabel,omitempty"`
	PreviewTintHex   string `json:"previewTintHex,omitempty"`
	DropBanner       string `json:"dropBanner,omitempty"`      // UIKit drop feedback.
	RemoveBanner     string `json:"removeBanner,omitempty"`    // UIKit removal feedback.
	ExcludeTargetID  string `json:"excludeTargetId,omitempty"` // UIKit skips this drop target.
	SnapshotSource   bool   `json:"snapshotSource,omitempty"`
}

// DropZone accepts a Draggable node and dispatches Action with Values merged
// with "dragPayload", "dropTarget", "count", and "remove".
type DropZone struct {
	Action           string            `json:"action"`
	Values           map[string]string `json:"values,omitempty"`
	HighlightTintHex string            `json:"highlightTintHex,omitempty"`
	Banner           string            `json:"banner,omitempty"`
}

// ViewAnimation declares a native transition or continuous animation on a View node.
type ViewAnimation struct {
	// Kind selects "spring", "ease-out", "fade-out", "pulse", "spin", or "flip-y".
	Kind        string  `json:"kind"`
	DurationMs  int     `json:"durationMs,omitempty"`
	DelayMs     int     `json:"delayMs,omitempty"`
	Damping     float64 `json:"damping,omitempty"`
	RepeatCount int     `json:"repeatCount,omitempty"` // 0 = once, -1 = infinite
	AutoReverse bool    `json:"autoReverse,omitempty"`
}

// --- Fluent Go Constructors ---

// VStack constructs a vertical layout stack.
func VStack(spacing float64, children ...View) View {
	return View{Kind: ViewVStack, Spacing: spacing, Children: children}
}

// HStack constructs a horizontal layout stack.
func HStack(spacing float64, children ...View) View {
	return View{Kind: ViewHStack, Spacing: spacing, Children: children}
}

// ZStack constructs an overlay layout stack (later children layer on top).
func ZStack(children ...View) View {
	return View{Kind: ViewZStack, Children: children}
}

// Box constructs a generic styled container.
func Box(children ...View) View {
	return View{Kind: ViewBox, Children: children}
}

// ScrollView constructs a vertical or horizontal scroll container.
func ScrollView(axis string, children ...View) View {
	return View{Kind: ViewScroll, Axis: axis, Children: children}
}

// Spacer constructs a flexible spacer inside a stack.
func Spacer(flex float64) View {
	if flex <= 0 {
		flex = 1
	}
	return View{Kind: ViewSpacer, Style: &ViewStyle{Flex: flex}}
}

// TextNode constructs a styled text leaf.
func TextNode(text string, style *TextStyle) View {
	return View{Kind: ViewText, Text: text, Typography: style}
}

// ButtonNode constructs an interactive button leaf bound to a registered action.
func ButtonNode(label, action string, values map[string]string) View {
	return View{Kind: ViewButton, Label: label, Action: action, Values: values}
}

// BadgeNode constructs a compact capsule badge leaf.
func BadgeNode(label string, style *ViewStyle, typography *TextStyle) View {
	return View{Kind: ViewBadge, Label: label, Style: style, Typography: typography}
}

// SwitchNode constructs a toggle switch leaf bound to a registered action.
func SwitchNode(label string, checked bool, action string, values map[string]string) View {
	return View{Kind: ViewSwitch, Label: label, Checked: checked, Action: action, Values: values}
}

// DividerNode constructs a hairline divider leaf.
func DividerNode(colorHex string, thickness float64) View {
	return View{Kind: ViewDivider, TintHex: colorHex, Thickness: thickness}
}

// VectorNode constructs a crisp 24x24 viewBox monochrome vector icon leaf.
// When strokeWidth is 0 the path is filled with colorHex; otherwise it is stroked.
func VectorNode(pathData, colorHex string, strokeWidth float64, size float64) View {
	v := View{
		Kind:      ViewVector,
		PathData:  pathData,
		TintHex:   colorHex,
		Thickness: strokeWidth,
	}
	if size > 0 {
		v.Style = &ViewStyle{Width: size, Height: size}
	}
	return v
}

// SlotNode mounts a registered extension.Component from Screen.Components by ID
// directly inside a Go layout tree.
func SlotNode(componentID string) View {
	return View{Kind: ViewSlot, ComponentID: componentID}
}

// Solid creates a solid hex Fill.
func Solid(hex string) *Fill { return &Fill{SolidHex: hex} }

// LinearGradientFill creates a linear gradient Fill.
func LinearGradientFill(angleDeg float64, stops ...ColorStop) *Fill {
	return &Fill{Gradient: &Gradient{Kind: "linear", AngleDeg: angleDeg, Stops: stops}}
}

// RadialGradientFill creates a radial gradient Fill.
func RadialGradientFill(stops ...ColorStop) *Fill {
	return &Fill{Gradient: &Gradient{Kind: "radial", Stops: stops}}
}

// UniformPadding creates equal EdgeInsets on all four sides.
func UniformPadding(pt float64) *EdgeInsets {
	return &EdgeInsets{Top: pt, Leading: pt, Bottom: pt, Trailing: pt}
}

// WithID returns a copy of v with a stable node identity.
func (v View) WithID(id string) View { v.ID = id; return v }

// WithStyle returns a copy of v with s attached.
func (v View) WithStyle(s ViewStyle) View { v.Style = &s; return v }

// WithGestures returns a copy of v with g attached.
func (v View) WithGestures(g ViewGestures) View { v.Gestures = &g; return v }

// WithAnimation returns a copy of v with a attached.
func (v View) WithAnimation(a ViewAnimation) View { v.Animation = &a; return v }

// --- Validation & Action Authorization ---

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
	seenIDs := map[string]bool{}
	var walk func(node View, depth int) error
	walk = func(node View, depth int) error {
		count++
		if count > maxViewNodes {
			return fmt.Errorf("nativeui: view tree exceeds maximum %d nodes", maxViewNodes)
		}
		if depth > maxViewDepth {
			return fmt.Errorf("nativeui: view tree exceeds maximum depth %d", maxViewDepth)
		}
		if node.ID != "" {
			if !behavior.SafeToken(node.ID) || seenIDs[node.ID] {
				return fmt.Errorf("nativeui: invalid or duplicate view id %q", node.ID)
			}
			seenIDs[node.ID] = true
		}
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
			if len(node.Children) != 0 {
				return errors.New("nativeui: text node cannot have children")
			}
			if len(node.Text) > 8192 {
				return errors.New("nativeui: text node exceeds 8192 bytes")
			}
			if node.MaxLines < 0 || node.MaxLines > 100 {
				return errors.New("nativeui: invalid text maxLines")
			}
		case ViewButton:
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
				if !behavior.SafeToken(node.Action) || actions[node.Action] == nil {
					return fmt.Errorf("nativeui: undeclared view button action %q", node.Action)
				}
			}
			if err := validateActionValues(node.Values); err != nil {
				return err
			}
		case ViewBadge:
			if len(node.Children) != 0 {
				return errors.New("nativeui: badge node cannot have children")
			}
			if strings.TrimSpace(node.Label) == "" && node.Icon == "" {
				return errors.New("nativeui: badge node requires a label or icon")
			}
		case ViewSwitch:
			if len(node.Children) != 0 {
				return errors.New("nativeui: switch node cannot have children")
			}
			if node.Action != "" && (!behavior.SafeToken(node.Action) || actions[node.Action] == nil) {
				return fmt.Errorf("nativeui: undeclared view switch action %q", node.Action)
			}
			if err := validateActionValues(node.Values); err != nil {
				return err
			}
		case ViewDivider:
			if len(node.Children) != 0 {
				return errors.New("nativeui: divider node cannot have children")
			}
			if node.Thickness < 0 || node.Thickness > 32 || math.IsNaN(node.Thickness) || math.IsInf(node.Thickness, 0) {
				return errors.New("nativeui: invalid divider thickness")
			}
		case ViewVector:
			if len(node.Children) != 0 {
				return errors.New("nativeui: vector node cannot have children")
			}
			if err := validateVectorPath(node.PathData); err != nil {
				return err
			}
			if node.Thickness < 0 || node.Thickness > 12 || math.IsNaN(node.Thickness) || math.IsInf(node.Thickness, 0) {
				return errors.New("nativeui: invalid vector thickness")
			}
		case ViewSlot:
			if len(node.Children) != 0 {
				return errors.New("nativeui: slot node cannot have children; wrap in zstack for overlays")
			}
			if !behavior.SafeToken(node.ComponentID) || !componentIDs[node.ComponentID] {
				return fmt.Errorf("nativeui: slot references unknown componentId %q", node.ComponentID)
			}
		default:
			return fmt.Errorf("nativeui: unsupported view kind %q", node.Kind)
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
		if node.Gestures != nil {
			if err := validateViewGestures(*node.Gestures, actions); err != nil {
				return err
			}
		}
		if node.Animation != nil {
			if err := validateViewAnimation(*node.Animation); err != nil {
				return err
			}
		}
		for _, child := range node.Children {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		if g := node.Gestures; g != nil && (g.OnTap != nil || g.OnHold != nil || g.Draggable != nil || g.Motion != nil) &&
			strings.TrimSpace(node.AccessibilityLabel) == "" {
			if vector, text := viewVectorAndText(node); vector && !text {
				return errors.New("nativeui: vector-only view gestures require an accessibilityLabel")
			}
		}
		return nil
	}
	return walk(root, 1)
}

func viewVectorAndText(node View) (vector, text bool) {
	switch node.Kind {
	case ViewVector:
		vector = true
	case ViewText:
		text = strings.TrimSpace(node.Text) != ""
	case ViewBadge, ViewButton, ViewSwitch:
		text = strings.TrimSpace(node.Label) != ""
	}
	for _, child := range node.Children {
		childVector, childText := viewVectorAndText(child)
		vector = vector || childVector
		text = text || childText
	}
	return vector, text
}

func validateViewStyle(s ViewStyle) error {
	if s.Background != nil {
		if err := validateFill(*s.Background); err != nil {
			return err
		}
	}
	switch s.Blur {
	case "", "dark", "ultra-thin-dark", "light", "system":
	default:
		return fmt.Errorf("nativeui: unsupported blur style %q", s.Blur)
	}
	if s.Border != nil {
		if s.Border.ColorHex != "" && !validHexColor(s.Border.ColorHex) {
			return fmt.Errorf("nativeui: invalid border colorHex %q", s.Border.ColorHex)
		}
		if s.Border.Gradient != nil {
			if err := validateGradient(*s.Border.Gradient); err != nil {
				return err
			}
		}
		if !validNonNeg(s.Border.Width, 32) || !validNonNeg(s.Border.Radius, 512) {
			return errors.New("nativeui: invalid border dimensions")
		}
	}
	if s.Shadow != nil {
		if !validHexColor(s.Shadow.ColorHex) {
			return fmt.Errorf("nativeui: invalid shadow colorHex %q", s.Shadow.ColorHex)
		}
		if !validNonNeg(s.Shadow.Radius, 128) || !validUnit(s.Shadow.Opacity) ||
			!validRange(s.Shadow.DX, -128, 128) || !validRange(s.Shadow.DY, -128, 128) {
			return errors.New("nativeui: invalid shadow parameters")
		}
	}
	if s.Padding != nil {
		if !validNonNeg(s.Padding.Top, 256) || !validNonNeg(s.Padding.Leading, 256) ||
			!validNonNeg(s.Padding.Bottom, 256) || !validNonNeg(s.Padding.Trailing, 256) {
			return errors.New("nativeui: invalid padding")
		}
	}
	if !validNonNeg(s.Flex, 100) || !validNonNeg(s.Width, 4096) || !validNonNeg(s.Height, 4096) ||
		!validNonNeg(s.MinWidth, 4096) || !validNonNeg(s.MinHeight, 4096) ||
		!validNonNeg(s.MaxWidth, 4096) || !validNonNeg(s.MaxHeight, 4096) {
		return errors.New("nativeui: invalid view dimensions")
	}
	if s.Opacity != nil && !validUnit(*s.Opacity) {
		return errors.New("nativeui: invalid view opacity")
	}
	if !validRange(s.RotationDeg, -360, 360) {
		return errors.New("nativeui: rotationDeg must be between -360 and 360")
	}
	if s.Scale != 0 && !validRange(s.Scale, 0.05, 10) {
		return errors.New("nativeui: invalid view scale")
	}
	if !validRange(s.OffsetX, -2048, 2048) || !validRange(s.OffsetY, -2048, 2048) {
		return errors.New("nativeui: invalid view offset")
	}
	return nil
}

func validateTextStyle(t TextStyle) error {
	if t.Size != 0 && !validRange(t.Size, 6, 200) {
		return errors.New("nativeui: text size must be between 6 and 200")
	}
	switch t.Weight {
	case "", "light", "regular", "medium", "semibold", "bold", "heavy":
	default:
		return fmt.Errorf("nativeui: unsupported text weight %q", t.Weight)
	}
	if t.ColorHex != "" && !validHexColor(t.ColorHex) {
		return fmt.Errorf("nativeui: invalid text colorHex %q", t.ColorHex)
	}
	switch t.Align {
	case "", "leading", "center", "trailing":
	default:
		return fmt.Errorf("nativeui: unsupported text align %q", t.Align)
	}
	if t.Shadow != nil {
		if !validHexColor(t.Shadow.ColorHex) {
			return fmt.Errorf("nativeui: invalid text shadow colorHex %q", t.Shadow.ColorHex)
		}
		if !validNonNeg(t.Shadow.Radius, 64) || !validUnit(t.Shadow.Opacity) ||
			!validRange(t.Shadow.DX, -64, 64) || !validRange(t.Shadow.DY, -64, 64) {
			return errors.New("nativeui: invalid text shadow parameters")
		}
	}
	return nil
}

var vectorCoordinate = regexp.MustCompile(`^-?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)`)

func validateVectorPath(path string) error {
	if len(path) == 0 || len(path) > maxVectorPathBytes {
		return errors.New("nativeui: vector pathData must be 1..1024 bytes")
	}
	path = strings.TrimLeft(path, " ")
	if !strings.HasPrefix(path, "M") {
		return errors.New("nativeui: vector pathData must begin with an absolute M command")
	}
	var command byte
	arity, operands := 0, 0
	badOperands := func() error {
		return fmt.Errorf("nativeui: invalid vector pathData operands for %c", command)
	}
	for len(path) > 0 {
		remaining := strings.TrimLeft(path, " ")
		separated := len(remaining) != len(path)
		path = remaining
		if path == "" {
			break
		}
		nextArity := 0
		switch path[0] {
		case 'M', 'L':
			nextArity = 2
		case 'Q':
			nextArity = 4
		case 'C':
			nextArity = 6
		case 'Z':
		default:
			if arity == 0 {
				return badOperands()
			}
			if path[0] == ',' && operands > 0 {
				path = strings.TrimLeft(path[1:], " ")
				separated = true
			}
			token := vectorCoordinate.FindString(path)
			if token == "" || (operands > 0 && !separated && token[0] != '-') {
				return badOperands()
			}
			value, err := strconv.ParseFloat(token, 64)
			if err != nil || !validRange(value, -1024, 1024) {
				return errors.New("nativeui: vector pathData coordinates must be between -1024 and 1024")
			}
			operands++
			path = path[len(token):]
			continue
		}
		if arity != 0 && (operands == 0 || operands%arity != 0) {
			return badOperands()
		}
		command, arity, operands = path[0], nextArity, 0
		path = path[1:]
	}
	if arity != 0 && (operands == 0 || operands%arity != 0) {
		return badOperands()
	}
	return nil
}

func validateViewGestures(g ViewGestures, actions map[string]Handle) error {
	if g.OnTap != nil {
		if !behavior.SafeToken(g.OnTap.Action) || actions[g.OnTap.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onTap action %q", g.OnTap.Action)
		}
		if err := validateActionValues(g.OnTap.Values); err != nil {
			return err
		}
		if err := validateHapticToken(g.OnTap.Haptic); err != nil {
			return err
		}
		if !validNonNeg(g.OnTap.GuardInset, 128) {
			return errors.New("nativeui: invalid onTap guardInset")
		}
		if gi := g.OnTap.GuardInsets; gi != nil {
			if !validNonNeg(gi.Top, 128) || !validNonNeg(gi.Leading, 128) ||
				!validNonNeg(gi.Bottom, 128) || !validNonNeg(gi.Trailing, 128) {
				return errors.New("nativeui: invalid onTap guardInsets")
			}
		}
		if g.OnTap.FlashHex != "" && !validHexColor(g.OnTap.FlashHex) {
			return fmt.Errorf("nativeui: invalid onTap flashHex %q", g.OnTap.FlashHex)
		}
	}
	if g.OnHold != nil {
		if !behavior.SafeToken(g.OnHold.Action) || actions[g.OnHold.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onHold action %q", g.OnHold.Action)
		}
		if err := validateActionValues(g.OnHold.Values); err != nil {
			return err
		}
		if err := validateHapticToken(g.OnHold.Haptic); err != nil {
			return err
		}
		if g.OnHold.DelayMs < 0 || g.OnHold.DelayMs > 5000 || g.OnHold.RepeatMs < 0 || g.OnHold.RepeatMs > 5000 {
			return errors.New("nativeui: invalid onHold timing")
		}
		if !validNonNeg(g.OnHold.DragCancelPt, 256) {
			return errors.New("nativeui: invalid onHold dragCancelPt")
		}
	}
	if g.Draggable != nil {
		if strings.TrimSpace(g.Draggable.Payload) == "" || len(g.Draggable.Payload) > 256 {
			return errors.New("nativeui: draggable requires a bounded non-empty payload")
		}
		if g.Draggable.SwirlMax < 0 || g.Draggable.SwirlMax > 99 {
			return errors.New("nativeui: invalid draggable swirlMax")
		}
		if g.Draggable.PreviewTintHex != "" && !validHexColor(g.Draggable.PreviewTintHex) {
			return fmt.Errorf("nativeui: invalid draggable previewTintHex %q", g.Draggable.PreviewTintHex)
		}
		if g.Draggable.DropBanner != "" && !uitext.Plain(g.Draggable.DropBanner, 64) {
			return errors.New("nativeui: invalid draggable dropBanner")
		}
		if g.Draggable.RemoveBanner != "" && !uitext.Plain(g.Draggable.RemoveBanner, 64) {
			return errors.New("nativeui: invalid draggable removeBanner")
		}
		if g.Draggable.ExcludeTargetID != "" && !behavior.SafeToken(g.Draggable.ExcludeTargetID) {
			return errors.New("nativeui: invalid draggable excludeTargetId")
		}
	}
	if g.DropTarget != nil {
		if !behavior.SafeToken(g.DropTarget.Action) || actions[g.DropTarget.Action] == nil {
			return fmt.Errorf("nativeui: undeclared dropTarget action %q", g.DropTarget.Action)
		}
		if err := validateActionValues(g.DropTarget.Values); err != nil {
			return err
		}
		if g.DropTarget.HighlightTintHex != "" && !validHexColor(g.DropTarget.HighlightTintHex) {
			return fmt.Errorf("nativeui: invalid dropTarget highlightTintHex %q", g.DropTarget.HighlightTintHex)
		}
	}
	if g.Motion != nil {
		if err := validateViewMotion(*g.Motion, actions); err != nil {
			return err
		}
	}
	return nil
}

func validateViewAnimation(a ViewAnimation) error {
	switch a.Kind {
	case "spring", "ease-out", "fade-out", "pulse", "spin", "flip-y":
	default:
		return fmt.Errorf("nativeui: unsupported animation kind %q", a.Kind)
	}
	if a.DurationMs < 0 || a.DurationMs > 30000 {
		return errors.New("nativeui: animation durationMs must be 0..30000")
	}
	if a.DelayMs < 0 || a.DelayMs > 30000 {
		return errors.New("nativeui: animation delayMs must be 0..30000")
	}
	if a.Damping != 0 && !validRange(a.Damping, 0.1, 1.0) {
		return errors.New("nativeui: animation damping must be 0.1..1.0")
	}
	if a.RepeatCount < -1 || a.RepeatCount > 1000 {
		return errors.New("nativeui: invalid animation repeatCount")
	}
	return nil
}

func validateFill(f Fill) error {
	if f.SolidHex != "" && f.Gradient != nil {
		return errors.New("nativeui: fill cannot specify both solidHex and gradient")
	}
	if f.SolidHex == "" && f.Gradient == nil {
		return errors.New("nativeui: fill requires solidHex or gradient")
	}
	if f.SolidHex != "" && !validHexColor(f.SolidHex) {
		return fmt.Errorf("nativeui: invalid fill solidHex %q", f.SolidHex)
	}
	if f.Gradient != nil {
		return validateGradient(*f.Gradient)
	}
	return nil
}

func validateGradient(g Gradient) error {
	if g.Kind != "linear" && g.Kind != "radial" {
		return fmt.Errorf("nativeui: unsupported gradient kind %q", g.Kind)
	}
	if !validRange(g.AngleDeg, -360, 360) {
		return errors.New("nativeui: gradient angleDeg out of range")
	}
	if len(g.Stops) < 2 || len(g.Stops) > maxGradientStops {
		return errors.New("nativeui: gradient requires 2 to 8 color stops")
	}
	for _, stop := range g.Stops {
		if !validHexColor(stop.ColorHex) || !validUnit(stop.Location) {
			return errors.New("nativeui: invalid gradient color stop")
		}
	}
	return nil
}

func validateActionValues(values map[string]string) error {
	if len(values) > maxActionValueKeys {
		return errors.New("nativeui: too many view action values")
	}
	for k, v := range values {
		if !behavior.SafeToken(k) || len(v) > 512 {
			return fmt.Errorf("nativeui: invalid view action value key %q", k)
		}
	}
	return nil
}

func validateHapticToken(h string) error {
	switch h {
	case "", "light", "medium", "heavy", "rigid", "soft", "selection", "success", "warning", "error":
		return nil
	default:
		return fmt.Errorf("nativeui: unsupported haptic style %q", h)
	}
}

func validHexColor(s string) bool {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func validNonNeg(v, maxVal float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= maxVal
}

func validUnit(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

func validRange(v, minVal, maxVal float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= minVal && v <= maxVal
}

func viewHasAction(node View, action string) bool {
	if !node.Disabled {
		if (node.Kind == ViewButton || node.Kind == ViewSwitch) && node.Action == action {
			return true
		}
		if g := node.Gestures; g != nil {
			if g.OnTap != nil && g.OnTap.Action == action {
				return true
			}
			if g.OnHold != nil && g.OnHold.Action == action {
				return true
			}
			if g.DropTarget != nil && g.DropTarget.Action == action {
				return true
			}
			if g.Motion != nil && g.Motion.OnSnap != nil && g.Motion.OnSnap.Action == action {
				return true
			}
		}
	}
	for _, child := range node.Children {
		if viewHasAction(child, action) {
			return true
		}
	}
	return false
}

func viewDestinations(node View, out *[]string) {
	if node.Destination != "" {
		*out = append(*out, node.Destination)
	}
	for _, child := range node.Children {
		viewDestinations(child, out)
	}
}
