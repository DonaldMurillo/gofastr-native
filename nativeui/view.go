package nativeui

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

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
	// ViewImage shows a bounded data URI, a bundled asset or an HTTPS image.
	ViewImage ViewKind = "image"
	// ViewTextInput is a single-line or multiline editable text field.
	ViewTextInput ViewKind = "text-input"
	// ViewSlider picks a number between Min and Max.
	ViewSlider ViewKind = "slider"
	// ViewPicker picks one of a few Options, as a segmented row or a menu.
	ViewPicker ViewKind = "picker"
	// ViewGrid lays its children out in fixed or adaptive columns.
	ViewGrid ViewKind = "grid"
	// ViewOverlay presents its children as a modal sheet, dialog, popover or
	// full-screen layer above the rest of the view while Open is set.
	ViewOverlay ViewKind = "overlay"
)

// MaxTextInputBytes caps a ViewTextInput's Value in UTF-8 bytes, whatever
// its MaxLength, which counts runes. Every renderer fits typed and pasted
// text to both limits and drops the characters Value may not hold, so a
// value echoed back into the tree stays valid.
const MaxTextInputBytes = 8192

const (
	maxImageDataBytes  = 512 * 1024
	maxImageURLBytes   = 2048
	maxTextInputBytes  = MaxTextInputBytes
	maxPickerOptions   = 64
	maxGridColumns     = 12
	maxSliderMagnitude = 1e9
)

// ViewPickerOption is one choice of a ViewPicker: the Value its action sends
// and the Label it shows.
type ViewPickerOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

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

	// ImageSource is a ViewImage's picture: a "data:image/png|jpeg|webp|gif;base64,"
	// URI of at most 512 KiB, "asset:<name>" for a bundled app asset, or an
	// "https://" URL of at most 2048 bytes. TintHex tints it as a template.
	ImageSource string `json:"imageSource,omitempty"`
	// ContentMode selects "" (same as "contain"), "contain", "cover", "fill" or "center".
	ContentMode string `json:"contentMode,omitempty"`
	// PlaceholderHex fills an image's box while it loads or when it fails.
	PlaceholderHex string `json:"placeholderHex,omitempty"`

	// Value is a ViewTextInput's text. Action runs on submit and ChangeAction,
	// when set, runs as the text changes; both merge "value" into Values.
	Value       string `json:"value,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Secure      bool   `json:"secure,omitempty"`
	Multiline   bool   `json:"multiline,omitempty"`
	// Keyboard selects "", "email", "number", "decimal", "phone", "url" or "search".
	Keyboard  string `json:"keyboard,omitempty"`
	MaxLength int    `json:"maxLength,omitempty"`
	// ChangeAction is a ViewTextInput's debounced live change action.
	ChangeAction string `json:"changeAction,omitempty"`

	// SliderValue, Min, Max and Step configure a ViewSlider. Step 0 is
	// continuous. Action merges the committed "value" into Values.
	SliderValue float64 `json:"sliderValue,omitempty"`
	Min         float64 `json:"min,omitempty"`
	Max         float64 `json:"max,omitempty"`
	Step        float64 `json:"step,omitempty"`

	// Options, Selected and PickerStyle configure a ViewPicker. PickerStyle
	// selects "" (same as "segmented"), "segmented" or "menu". Action merges
	// the chosen "value" into Values.
	Options     []ViewPickerOption `json:"options,omitempty"`
	Selected    string             `json:"selected,omitempty"`
	PickerStyle string             `json:"pickerStyle,omitempty"`

	// Columns fixes a ViewGrid's column count (1..12); MinItemWidth instead
	// fits as many columns of at least that width as the grid's width allows.
	// Spacing is the row gap and ColumnSpacing the column gap, which defaults
	// to Spacing.
	Columns       int     `json:"columns,omitempty"`
	MinItemWidth  float64 `json:"minItemWidth,omitempty"`
	ColumnSpacing float64 `json:"columnSpacing,omitempty"`

	// Open shows a ViewOverlay. OverlayStyle selects "" (same as "sheet"),
	// "sheet", "center", "popover" or "fullscreen". BackdropHex colors the
	// scrim. DismissAction runs, with Values, when the scrim is tapped or
	// Escape or Back is pressed.
	Open          bool   `json:"open,omitempty"`
	OverlayStyle  string `json:"overlayStyle,omitempty"`
	BackdropHex   string `json:"backdropHex,omitempty"`
	DismissAction string `json:"dismissAction,omitempty"`
	// DismissLocalMutation changes client-side local state when the scrim
	// is tapped or Escape or Back is pressed, with or without DismissAction.
	DismissLocalMutation *LocalMutation `json:"dismissLocalMutation,omitempty"`

	// LocalState declares client-side values scoped to this node's subtree;
	// see LocalStateVar. LocalMutation changes one of them on the UI thread
	// when a button is pressed or a switch, picker or slider changes, before
	// Action (if any) reaches Go. Bindings read them to show or hide nodes,
	// fill text and drive switches, pickers, overlays and active styles.
	LocalState    map[string]LocalStateVar `json:"localState,omitempty"`
	LocalMutation *LocalMutation           `json:"localMutation,omitempty"`
	Bindings      *ViewBindings            `json:"bindings,omitempty"`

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
	// AspectRatio keeps width/height at this positive ratio.
	AspectRatio float64 `json:"aspectRatio,omitempty"`
	// WidthFraction and HeightFraction size a node to a share (0 < f <= 1)
	// of its parent's width or height.
	WidthFraction  float64 `json:"widthFraction,omitempty"`
	HeightFraction float64 `json:"heightFraction,omitempty"`
	// ClipShape selects "", "circle", "capsule" or "rounded-rect" (which uses
	// Border.Radius) and clips the node's content to it.
	ClipShape string `json:"clipShape,omitempty"`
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
	OnTap      *ViewAction     `json:"onTap,omitempty"`
	OnMultiTap *MultiTapAction `json:"onMultiTap,omitempty"`
	OnHold     *HoldAction     `json:"onHold,omitempty"`
	OnSwipe    *SwipeAction    `json:"onSwipe,omitempty"`
	OnScrub    *ScrubAction    `json:"onScrub,omitempty"`
	OnDraw     *DrawAction     `json:"onDraw,omitempty"`
	Draggable  *DragSource     `json:"draggable,omitempty"`
	DropTarget *DropZone       `json:"dropTarget,omitempty"`
	Motion     *ViewMotion     `json:"motion,omitempty"`
}

// MultiTapAction dispatches a registered route action on a simultaneous
// multi-finger tap in UIKit and native Android. It fires when the last finger
// lifts if at least Touches fingers landed (2..4; 0 means 2) within 450 ms of
// the first, no finger moved more than 24 points (or OnHold's DragCancelPt
// when larger), and no hold fired. A second finger cancels any pending OnTap
// or OnHold on the node. With Draggable or Motion, a second finger that lands
// before the drag starts makes the touch a multi-tap; once the drag has
// started, extra fingers belong to it. WebView, desktop GPU, and nativeframe
// ignore it.
//
// Beside OnTap or OnHold, the multi-tap is a VoiceOver or TalkBack custom
// action named AccessibilityLabel, or "<N>-finger tap" when that is empty.
// Without OnTap and OnHold there is no custom action: the platform's default
// activation dispatches the multi-tap and AccessibilityLabel is unused.
type MultiTapAction struct {
	Action  string            `json:"action"`
	Values  map[string]string `json:"values,omitempty"`
	Touches int               `json:"touches,omitempty"`
	// Haptic is played by UIKit. Android plays its standard key-press
	// feedback, as it does for OnTap.
	Haptic             string `json:"haptic,omitempty"`
	FlashHex           string `json:"flashHex,omitempty"`
	AccessibilityLabel string `json:"accessibilityLabel,omitempty"`
	// LocalMutation changes client-side local state on the multi-finger tap,
	// before Action reaches Go. With a LocalMutation, Action may be empty.
	LocalMutation *LocalMutation `json:"localMutation,omitempty"`
}

// DrawAction attaches a freehand ink-stroke drawing surface to a View node.
// UIKit and Android render a glowing stroke trail. MinTouches accepts 0..5.
// With 0 or 1, each finger draws its own stroke and the commit delay starts
// once all fingers lift. With 2..5, single-finger touches pass through and
// each recognized drawing gesture traces one stroke along the fingers'
// centroid. Points before the threshold is reached are skipped. Android
// begins drawing on the threshold finger-down and ends the stroke when the
// count drops below the threshold. UIKit begins after the pan recognizes
// movement and ignores points below the threshold while the pan is active.
// After CommitDelayMs of inactivity, the client clears the trail and
// dispatches Action with Values merged with:
//   - "strokes": JSON array of strokes [[[x,y], ...], ...] normalized to 0..1000
//     within the node's bounds (at most 8 strokes, up to 32 sampled points each)
//   - "cx", "cy": normalized 0..1000 bounding-box center of the drawn gesture
//
// "strokes", "cx", and "cy" overwrite any keys of the same name in Values.
// WebView, desktop GPU, and nativeframe ignore OnDraw. UIKit and Android
// provide no VoiceOver or TalkBack action for drawing. Offer a separate
// accessible control for any operation that would otherwise require drawing.
type DrawAction struct {
	Action         string            `json:"action"`
	Values         map[string]string `json:"values,omitempty"`
	StrokeColorHex string            `json:"strokeColorHex,omitempty"`
	GlowColorHex   string            `json:"glowColorHex,omitempty"`
	StrokeWidth    float64           `json:"strokeWidth,omitempty"`
	CommitDelayMs  int               `json:"commitDelayMs,omitempty"`
	MinTouches     int               `json:"minTouches,omitempty"`
	Haptic         string            `json:"haptic,omitempty"`
}

// SwipeAction dispatches a registered route action on a directional single- or
// multi-finger swipe. Direction selects "", "any", "up", "down", "left",
// "right", "horizontal", or "vertical". Touches sets the required finger count
// (1..4; 0 defaults to 1).
type SwipeAction struct {
	Action    string            `json:"action"`
	Values    map[string]string `json:"values,omitempty"`
	Direction string            `json:"direction,omitempty"`
	Touches   int               `json:"touches,omitempty"`
	Haptic    string            `json:"haptic,omitempty"`
	// LocalMutation changes client-side local state on the swipe, before
	// Action reaches Go. With a LocalMutation, Action may be empty.
	LocalMutation *LocalMutation `json:"localMutation,omitempty"`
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
	// LocalMutation changes client-side local state on the tap, before
	// Action reaches Go. With a LocalMutation, Action may be empty.
	LocalMutation *LocalMutation `json:"localMutation,omitempty"`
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
	// LocalMutation changes client-side local state each time the hold
	// fires, before Action reaches Go. With a LocalMutation, Action may be empty.
	LocalMutation *LocalMutation `json:"localMutation,omitempty"`
}

// ScrubAction attaches a press-and-hold vertical scrub gauge to a View node.
// Holding for DelayMs reveals a live numeric gauge along the trailing (right)
// edge of the node (UIKit and WebView; Android provides haptic ticks without a
// visual gauge; desktop and nativeframe currently ignore OnScrub):
//   - Moving up continuously increments the value while held; moving down
//     continuously decrements it, with faster steps further from center.
//   - Releasing after a change commits once by dispatching Action with Values
//     merged with "value" (final integer) and "delta" (signed integer delta).
//     "value" and "delta" overwrite any keys of the same name in Values.
//     Both values are computed on the client from the last InitialValue it
//     received and are not re-clamped by Go; handlers must validate/clamp
//     "value" and choose between "value" and "delta" when concurrent updates
//     may have arrived during the gesture.
//   - If TapHoldAction is set and the user releases inside the center deadzone
//     with delta == 0, TapHoldAction is dispatched with TapHoldValues (for
//     example, to open an arbitrary-number picker).
//   - InitialValue, MinValue, and MaxValue must stay within ±1e9, and
//     MinValue <= InitialValue <= MaxValue when bounds are supplied.
//   - CenterFraction (0..1, 0 = full node) optionally restricts activation to
//     the centered horizontal band of the node so outer tap/hold zones stay free.
type ScrubAction struct {
	Action         string            `json:"action"`
	Values         map[string]string `json:"values,omitempty"`
	TapHoldAction  string            `json:"tapHoldAction,omitempty"`
	TapHoldValues  map[string]string `json:"tapHoldValues,omitempty"`
	InitialValue   int               `json:"initialValue"`
	MinValue       *int              `json:"minValue,omitempty"`
	MaxValue       *int              `json:"maxValue,omitempty"`
	DelayMs        int               `json:"delayMs,omitempty"`
	Step           int               `json:"step,omitempty"`
	FastStep       int               `json:"fastStep,omitempty"`
	CenterFraction float64           `json:"centerFraction,omitempty"`
	// InstantDrag lets a vertical touch-drag start scrubbing immediately without
	// waiting for DelayMs (quick taps still pass through to OnTap).
	InstantDrag bool   `json:"instantDrag,omitempty"`
	AccentHex   string `json:"accentHex,omitempty"`
	Label       string `json:"label,omitempty"`
	Haptic      string `json:"haptic,omitempty"`
}

// DragSource marks a node as draggable onto any View node with a DropTarget.
type DragSource struct {
	Payload          string `json:"payload"`
	MultiTouchRemove bool   `json:"multiTouchRemove,omitempty"`
	SwirlMultiply    bool   `json:"swirlMultiply,omitempty"`
	// TapMultiply lets extra finger taps anywhere on screen while dragging
	// increment the drop count (1..SwirlMax, defaulting to 20).
	TapMultiply     bool   `json:"tapMultiply,omitempty"`
	SwirlMax        int    `json:"swirlMax,omitempty"`
	PreviewLabel    string `json:"previewLabel,omitempty"`
	PreviewTintHex  string `json:"previewTintHex,omitempty"`
	DropBanner      string `json:"dropBanner,omitempty"`      // UIKit drop feedback.
	RemoveBanner    string `json:"removeBanner,omitempty"`    // UIKit removal feedback.
	ExcludeTargetID string `json:"excludeTargetId,omitempty"` // UIKit skips this drop target.
	SnapshotSource  bool   `json:"snapshotSource,omitempty"`
	// HoldDelayMs requires holding for at least this many milliseconds (50..3000)
	// before lifting the drag preview, so quick taps stay taps while a still press
	// lifts the drag bubble without needing to pan first.
	HoldDelayMs int `json:"holdDelayMs,omitempty"`
	// ExtractFromID names a node ID whose visual content (such as an image layer)
	// is lifted into a circular drag preview while the source node animates inward
	// and dims for the duration of the drag (UIKit and Android).
	ExtractFromID string `json:"extractFromId,omitempty"`
	// EdgeScroll scrolls the scroll areas under the finger while the drag is
	// held near one of their edges, faster nearer the edge, until the area
	// reaches its end. With nested areas the innermost one that can still
	// scroll that way moves first. UIKit, native Android and WebView.
	EdgeScroll bool `json:"edgeScroll,omitempty"`
	// MoveLabel names the screen-reader and keyboard action that picks the
	// node up without dragging, so it can be dropped before or after an item
	// of a DropZone with Positions. Plain text of at most 120 bytes; empty
	// means "Move". CancelLabel names the action that puts it back ("Cancel
	// move" when empty). MoveHint, when set, is announced after the pick-up.
	MoveLabel   string `json:"moveLabel,omitempty"`
	CancelLabel string `json:"cancelLabel,omitempty"`
	MoveHint    string `json:"moveHint,omitempty"`
}

// DropZone accepts a Draggable node and dispatches Action with Values merged
// with "dragPayload", "dropTarget", "count", and "remove".
type DropZone struct {
	Action           string            `json:"action"`
	Values           map[string]string `json:"values,omitempty"`
	HighlightTintHex string            `json:"highlightTintHex,omitempty"`
	Banner           string            `json:"banner,omitempty"`
	// Positions lets the target take a drop at a place among its items
	// instead of on the target as a whole. Nil keeps the plain drop.
	Positions *DropPositions `json:"positions,omitempty"`
}

// Value keys a DropZone with Positions adds to its action. Each holds the
// node ID of the item the dropped node landed before or after, or "" when
// there is none: both are empty in an empty target, and DropBeforeKey is
// empty at the end. The dragged node itself is never a neighbor. A renderer
// that does not know Positions sends neither key; treat that as the end.
const (
	DropBeforeKey = "dropBefore"
	DropAfterKey  = "dropAfter"
)

// DropPositions makes a DropZone accept a place among its items. The items
// are the direct children, with an ID and a Draggable, of the target or of
// the node named by ContainerID. While a drag hovers, the renderer shows an
// insertion line between two items; the space past the last item and an
// empty target count as the end. A drop sends DropBeforeKey and DropAfterKey
// next to the plain drop values. Dropping a node where it already is sends
// nothing.
//
// After a drop the renderer shows the node in its new place while the action
// runs. Go stays the authority on the order: the next tree Go sends decides
// where the node is, and a failed action moves it back and shows the error.
// UIKit, native Android and WebView; other renderers ignore Positions and
// send a plain drop.
type DropPositions struct {
	// ContainerID names the descendant of the target whose children are the
	// items. Empty means the target itself, which then needs an ID.
	ContainerID string `json:"containerId,omitempty"`
	// Axis is the direction the items run in: "" or "vertical", or
	// "horizontal".
	Axis string `json:"axis,omitempty"`
	// IndicatorHex colors the insertion line. Empty uses HighlightTintHex or
	// the renderer's accent.
	IndicatorHex string `json:"indicatorHex,omitempty"`
	// BeforeLabel and AfterLabel name the screen-reader and keyboard actions
	// an item offers while another node is picked up with its MoveLabel
	// action. Plain text of at most 120 bytes; empty means "Drop before" and
	// "Drop after".
	BeforeLabel string `json:"beforeLabel,omitempty"`
	AfterLabel  string `json:"afterLabel,omitempty"`
}

// ViewAnimation declares a native transition or continuous animation on a View node.
type ViewAnimation struct {
	// Kind selects "spring", "ease-out", "fade-out", "pulse", "spin", or
	// "flip-y". With a Sequence, Kind is "" or "sequence".
	Kind        string  `json:"kind"`
	DurationMs  int     `json:"durationMs,omitempty"`
	DelayMs     int     `json:"delayMs,omitempty"`
	Damping     float64 `json:"damping,omitempty"`
	RepeatCount int     `json:"repeatCount,omitempty"` // 0 = once, -1 = infinite
	AutoReverse bool    `json:"autoReverse,omitempty"`

	// Sequence chains 1..16 steps that run one after another; see
	// ViewAnimationStep. A sequence runs once when its node appears, or,
	// with TriggerKey, each time that local-state value changes.
	Sequence []ViewAnimationStep `json:"sequence,omitempty"`
	// OnComplete changes client-side local state when the sequence ends.
	OnComplete *LocalMutation `json:"onComplete,omitempty"`
	// OnCompleteAction, when set, sends this declared action with
	// OnCompleteValues once when the sequence ends.
	OnCompleteAction string            `json:"onCompleteAction,omitempty"`
	OnCompleteValues map[string]string `json:"onCompleteValues,omitempty"`
	// TriggerKey names an enclosing local-state key; each change of its
	// value restarts the sequence from the node's resting pose.
	TriggerKey string `json:"triggerKey,omitempty"`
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

// ImageNode constructs an image leaf from a data URI, "asset:<name>" or an
// HTTPS URL. A non-empty accessibilityLabel makes it an accessible image;
// an empty one marks it decorative.
func ImageNode(source, contentMode, accessibilityLabel string) View {
	return View{Kind: ViewImage, ImageSource: source, ContentMode: contentMode, AccessibilityLabel: accessibilityLabel}
}

// TextInputNode constructs a single-line text field. label names it for
// assistive technology; submitAction runs on Return with "value" merged
// into values.
func TextInputNode(label, value, placeholder, submitAction string, values map[string]string) View {
	return View{Kind: ViewTextInput, Label: label, Value: value, Placeholder: placeholder, Action: submitAction, Values: values}
}

// SliderNode constructs a slider over [min, max] snapping to step (0 is
// continuous). action runs on commit with "value" merged into values.
func SliderNode(label string, value, min, max, step float64, action string, values map[string]string) View {
	return View{Kind: ViewSlider, Label: label, SliderValue: value, Min: min, Max: max, Step: step, Action: action, Values: values}
}

// PickerNode constructs a single-choice picker. style is "", "segmented" or
// "menu"; action runs on change with "value" merged into values.
func PickerNode(label string, options []ViewPickerOption, selected, style, action string, values map[string]string) View {
	return View{Kind: ViewPicker, Label: label, Options: options, Selected: selected, PickerStyle: style, Action: action, Values: values}
}

// GridNode constructs a grid with a fixed number of columns.
func GridNode(columns int, spacing float64, children ...View) View {
	return View{Kind: ViewGrid, Columns: columns, Spacing: spacing, Children: children}
}

// AdaptiveGridNode constructs a grid that fits as many columns of at least
// minItemWidth as its width allows.
func AdaptiveGridNode(minItemWidth, spacing float64, children ...View) View {
	return View{Kind: ViewGrid, MinItemWidth: minItemWidth, Spacing: spacing, Children: children}
}

// OverlayNode constructs a modal overlay. style is "", "sheet", "center",
// "popover" or "fullscreen"; dismissAction runs when the scrim is tapped or
// Escape or Back is pressed.
func OverlayNode(open bool, style, dismissAction string, children ...View) View {
	return View{Kind: ViewOverlay, Open: open, OverlayStyle: style, DismissAction: dismissAction, Children: children}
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
	return validateViewTreeWithCount(root, actions, componentIDs, &count)
}

func validateViewTreeWithCount(root View, actions map[string]Handle, componentIDs map[string]bool, count *int) error {
	seenIDs := map[string]bool{}
	var walk func(node View, depth int, scopes localScopes) error
	walk = func(node View, depth int, scopes localScopes) error {
		*count++
		if *count > maxViewNodes {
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
		if len(node.LocalState) > 0 {
			if err := validateLocalState(node.LocalState); err != nil {
				return err
			}
			scopes = scopes.with(node.LocalState)
		}
		if err := validateViewLocal(node, depth == 1, scopes); err != nil {
			return err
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
		case ViewImage:
			if len(node.Children) != 0 {
				return errors.New("nativeui: image node cannot have children")
			}
			if err := validateImageNode(node); err != nil {
				return err
			}
		case ViewTextInput:
			if len(node.Children) != 0 {
				return errors.New("nativeui: text-input node cannot have children")
			}
			if err := validateTextInputNode(node, actions); err != nil {
				return err
			}
		case ViewSlider:
			if len(node.Children) != 0 {
				return errors.New("nativeui: slider node cannot have children")
			}
			if err := validateSliderNode(node, actions); err != nil {
				return err
			}
		case ViewPicker:
			if len(node.Children) != 0 {
				return errors.New("nativeui: picker node cannot have children")
			}
			if err := validatePickerNode(node, actions); err != nil {
				return err
			}
		case ViewGrid:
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
		case ViewOverlay:
			switch node.OverlayStyle {
			case "", "sheet", "center", "popover", "fullscreen":
			default:
				return fmt.Errorf("nativeui: unsupported overlayStyle %q", node.OverlayStyle)
			}
			if node.BackdropHex != "" && !validHexColor(node.BackdropHex) {
				return fmt.Errorf("nativeui: invalid overlay backdropHex %q", node.BackdropHex)
			}
			if node.DismissAction != "" && (!behavior.SafeToken(node.DismissAction) || actions[node.DismissAction] == nil) {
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
		default:
			return fmt.Errorf("nativeui: unsupported view kind %q", node.Kind)
		}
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
		if node.Gestures != nil {
			if err := validateViewGestures(*node.Gestures, actions); err != nil {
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
			if err := validateAnimationLocal(*node.Animation, scopes, actions); err != nil {
				return err
			}
		}
		for _, child := range node.Children {
			if err := walk(child, depth+1, scopes); err != nil {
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
	return walk(root, 1, nil)
}

var imageAssetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var imageDataPrefixes = []string{
	"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,", "data:image/gif;base64,",
}

// validImageSource reports whether source is an image source view/v1
// accepts: a bounded base64 PNG, JPEG, WebP or GIF data URI, "asset:" and a
// bundled asset name, or a bounded HTTPS URL with a host and no credentials.
func validImageSource(source string) bool {
	switch {
	case strings.HasPrefix(source, "data:"):
		if len(source) > maxImageDataBytes {
			return false
		}
		for _, prefix := range imageDataPrefixes {
			if payload, ok := strings.CutPrefix(source, prefix); ok {
				return payload != "" && len(payload)%4 == 0 && validBase64(payload)
			}
		}
		return false
	case strings.HasPrefix(source, "asset:"):
		name := strings.TrimPrefix(source, "asset:")
		return imageAssetName.MatchString(name) && !strings.Contains(name, "..")
	case strings.HasPrefix(source, "https://"):
		if len(source) > maxImageURLBytes || strings.ContainsFunc(source, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("\\\"'<>`", r) }) {
			return false
		}
		u, err := url.Parse(source)
		return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Hostname() != ""
	}
	return false
}

func validBase64(s string) bool {
	padding := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '=':
			padding++
			if i < len(s)-2 {
				return false
			}
		case padding > 0:
			return false
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
		default:
			return false
		}
	}
	return padding <= 2
}

func validateImageNode(node View) error {
	if node.ImageSource != "" && !validImageSource(node.ImageSource) {
		return errors.New("nativeui: image source must be a bounded data:image URI, asset:<name> or https:// URL")
	}
	switch node.ContentMode {
	case "", "contain", "cover", "fill", "center":
	default:
		return fmt.Errorf("nativeui: unsupported image contentMode %q", node.ContentMode)
	}
	if node.PlaceholderHex != "" && !validHexColor(node.PlaceholderHex) {
		return fmt.Errorf("nativeui: invalid image placeholderHex %q", node.PlaceholderHex)
	}
	return nil
}

func validateViewControlAction(kind, field, action string, actions map[string]Handle) error {
	if action != "" && (!behavior.SafeToken(action) || actions[action] == nil) {
		return fmt.Errorf("nativeui: undeclared view %s %s %q", kind, field, action)
	}
	return nil
}

func validateTextInputNode(node View, actions map[string]Handle) error {
	if node.MaxLength < 0 || node.MaxLength > maxTextInputBytes {
		return fmt.Errorf("nativeui: text-input maxLength must be 0..%d", maxTextInputBytes)
	}
	valid := uitext.Plain
	if node.Multiline {
		valid = uitext.Multiline
	}
	if !valid(node.Value, maxTextInputBytes) {
		return errors.New("nativeui: invalid text-input value")
	}
	if node.MaxLength > 0 && utf8.RuneCountInString(node.Value) > node.MaxLength {
		return errors.New("nativeui: text-input value exceeds maxLength")
	}
	if node.Placeholder != "" && !uitext.Plain(node.Placeholder, 256) {
		return errors.New("nativeui: invalid text-input placeholder")
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid text-input label")
	}
	if node.Secure && node.Multiline {
		return errors.New("nativeui: a secure text-input cannot be multiline")
	}
	switch node.Keyboard {
	case "", "email", "number", "decimal", "phone", "url", "search":
	default:
		return fmt.Errorf("nativeui: unsupported text-input keyboard %q", node.Keyboard)
	}
	if err := validateViewControlAction("text-input", "action", node.Action, actions); err != nil {
		return err
	}
	if err := validateViewControlAction("text-input", "changeAction", node.ChangeAction, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func validateSliderNode(node View, actions map[string]Handle) error {
	for _, v := range []float64{node.Min, node.Max, node.Step, node.SliderValue} {
		if !validRange(v, -maxSliderMagnitude, maxSliderMagnitude) {
			return errors.New("nativeui: slider numbers must be finite and within ±1e9")
		}
	}
	if node.Max <= node.Min {
		return errors.New("nativeui: slider max must exceed min")
	}
	if node.Step < 0 || node.Step > node.Max-node.Min {
		return errors.New("nativeui: slider step must be 0..max-min")
	}
	if node.SliderValue < node.Min || node.SliderValue > node.Max {
		return errors.New("nativeui: slider value must be within min..max")
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid slider label")
	}
	if err := validateViewControlAction("slider", "action", node.Action, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func validatePickerNode(node View, actions map[string]Handle) error {
	if len(node.Options) == 0 || len(node.Options) > maxPickerOptions {
		return fmt.Errorf("nativeui: picker requires 1..%d options", maxPickerOptions)
	}
	seen := make(map[string]bool, len(node.Options))
	for _, option := range node.Options {
		if option.Value == "" || !uitext.Plain(option.Value, 256) || seen[option.Value] {
			return fmt.Errorf("nativeui: invalid or duplicate picker option value %q", option.Value)
		}
		if strings.TrimSpace(option.Label) == "" || !uitext.Plain(option.Label, 128) {
			return errors.New("nativeui: picker options need a plain label")
		}
		seen[option.Value] = true
	}
	if node.Selected != "" && !seen[node.Selected] {
		return fmt.Errorf("nativeui: picker selected %q is not an option", node.Selected)
	}
	switch node.PickerStyle {
	case "", "segmented", "menu":
	default:
		return fmt.Errorf("nativeui: unsupported pickerStyle %q", node.PickerStyle)
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid picker label")
	}
	if err := validateViewControlAction("picker", "action", node.Action, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func viewVectorAndText(node View) (vector, text bool) {
	switch node.Kind {
	case ViewVector:
		vector = true
	case ViewText:
		text = strings.TrimSpace(node.Text) != ""
	case ViewBadge, ViewButton, ViewSwitch, ViewTextInput, ViewSlider, ViewPicker:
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
	if s.AspectRatio != 0 && !validRange(s.AspectRatio, 0.01, 100) {
		return errors.New("nativeui: aspectRatio must be between 0.01 and 100")
	}
	if !validUnit(s.WidthFraction) || !validUnit(s.HeightFraction) {
		return errors.New("nativeui: widthFraction and heightFraction must be in (0, 1]")
	}
	switch s.ClipShape {
	case "", "circle", "capsule", "rounded-rect":
	default:
		return fmt.Errorf("nativeui: unsupported clipShape %q", s.ClipShape)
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
		if (g.OnTap.Action != "" || g.OnTap.LocalMutation == nil) && (!behavior.SafeToken(g.OnTap.Action) || actions[g.OnTap.Action] == nil) {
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
	if g.OnMultiTap != nil {
		mt := g.OnMultiTap
		if (mt.Action != "" || mt.LocalMutation == nil) && (!behavior.SafeToken(mt.Action) || actions[mt.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onMultiTap action %q", mt.Action)
		}
		if err := validateActionValues(mt.Values); err != nil {
			return err
		}
		if mt.Touches != 0 && (mt.Touches < 2 || mt.Touches > 4) {
			return errors.New("nativeui: invalid onMultiTap touches")
		}
		if err := validateHapticToken(mt.Haptic); err != nil {
			return err
		}
		if mt.FlashHex != "" && !validHexColor(mt.FlashHex) {
			return fmt.Errorf("nativeui: invalid onMultiTap flash color %q", mt.FlashHex)
		}
		if len(mt.AccessibilityLabel) > 120 {
			return errors.New("nativeui: onMultiTap accessibilityLabel too long")
		}
	}
	if g.OnHold != nil {
		if (g.OnHold.Action != "" || g.OnHold.LocalMutation == nil) && (!behavior.SafeToken(g.OnHold.Action) || actions[g.OnHold.Action] == nil) {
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
	if g.OnSwipe != nil {
		sw := g.OnSwipe
		if (sw.Action != "" || sw.LocalMutation == nil) && (!behavior.SafeToken(sw.Action) || actions[sw.Action] == nil) {
			return fmt.Errorf("nativeui: undeclared onSwipe action %q", sw.Action)
		}
		if err := validateActionValues(sw.Values); err != nil {
			return err
		}
		switch sw.Direction {
		case "", "any", "up", "down", "left", "right", "horizontal", "vertical":
		default:
			return fmt.Errorf("nativeui: invalid onSwipe direction %q", sw.Direction)
		}
		if sw.Touches < 0 || sw.Touches > 4 {
			return errors.New("nativeui: invalid onSwipe touches")
		}
		if err := validateHapticToken(sw.Haptic); err != nil {
			return err
		}
	}
	if g.OnScrub != nil {
		const maxScrubValue = 1_000_000_000
		sc := g.OnScrub
		if !behavior.SafeToken(sc.Action) || actions[sc.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onScrub action %q", sc.Action)
		}
		if err := validateActionValues(sc.Values); err != nil {
			return err
		}
		if sc.TapHoldAction != "" {
			if !behavior.SafeToken(sc.TapHoldAction) || actions[sc.TapHoldAction] == nil {
				return fmt.Errorf("nativeui: undeclared onScrub tapHoldAction %q", sc.TapHoldAction)
			}
		}
		if err := validateActionValues(sc.TapHoldValues); err != nil {
			return err
		}
		if sc.InitialValue < -maxScrubValue || sc.InitialValue > maxScrubValue {
			return errors.New("nativeui: onScrub initialValue out of ±1e9 range")
		}
		if sc.MinValue != nil && (*sc.MinValue < -maxScrubValue || *sc.MinValue > maxScrubValue) {
			return errors.New("nativeui: onScrub minValue out of ±1e9 range")
		}
		if sc.MaxValue != nil && (*sc.MaxValue < -maxScrubValue || *sc.MaxValue > maxScrubValue) {
			return errors.New("nativeui: onScrub maxValue out of ±1e9 range")
		}
		if sc.MinValue != nil && sc.MaxValue != nil && *sc.MinValue > *sc.MaxValue {
			return errors.New("nativeui: invalid onScrub minValue/maxValue range")
		}
		if sc.MinValue != nil && sc.InitialValue < *sc.MinValue {
			return errors.New("nativeui: onScrub initialValue below minValue")
		}
		if sc.MaxValue != nil && sc.InitialValue > *sc.MaxValue {
			return errors.New("nativeui: onScrub initialValue above maxValue")
		}
		if sc.DelayMs < 0 || sc.DelayMs > 5000 {
			return errors.New("nativeui: invalid onScrub delayMs")
		}
		if sc.Step < 0 || sc.Step > 10000 || sc.FastStep < 0 || sc.FastStep > 100000 {
			return errors.New("nativeui: invalid onScrub step")
		}
		if !validUnit(sc.CenterFraction) {
			return errors.New("nativeui: invalid onScrub centerFraction")
		}
		if sc.AccentHex != "" && !validHexColor(sc.AccentHex) {
			return fmt.Errorf("nativeui: invalid onScrub accentHex %q", sc.AccentHex)
		}
		if sc.Label != "" && !uitext.Plain(sc.Label, 64) {
			return errors.New("nativeui: invalid onScrub label")
		}
		if err := validateHapticToken(sc.Haptic); err != nil {
			return err
		}
	}
	if g.OnDraw != nil {
		dr := g.OnDraw
		if !behavior.SafeToken(dr.Action) || actions[dr.Action] == nil {
			return fmt.Errorf("nativeui: undeclared onDraw action %q", dr.Action)
		}
		if err := validateActionValues(dr.Values); err != nil {
			return err
		}
		if dr.StrokeColorHex != "" && !validHexColor(dr.StrokeColorHex) {
			return fmt.Errorf("nativeui: invalid onDraw strokeColorHex %q", dr.StrokeColorHex)
		}
		if dr.GlowColorHex != "" && !validHexColor(dr.GlowColorHex) {
			return fmt.Errorf("nativeui: invalid onDraw glowColorHex %q", dr.GlowColorHex)
		}
		if !validNonNeg(dr.StrokeWidth, 40) {
			return errors.New("nativeui: invalid onDraw strokeWidth")
		}
		if dr.CommitDelayMs < 0 || dr.CommitDelayMs > 3000 {
			return errors.New("nativeui: invalid onDraw commitDelayMs")
		}
		if dr.MinTouches < 0 || dr.MinTouches > 5 {
			return errors.New("nativeui: invalid onDraw minTouches")
		}
		if err := validateHapticToken(dr.Haptic); err != nil {
			return err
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
		if g.Draggable.HoldDelayMs != 0 && (g.Draggable.HoldDelayMs < 50 || g.Draggable.HoldDelayMs > 3000) {
			return errors.New("nativeui: invalid draggable holdDelayMs")
		}
		if g.Draggable.ExtractFromID != "" && !behavior.SafeToken(g.Draggable.ExtractFromID) {
			return errors.New("nativeui: invalid draggable extractFromId")
		}
		for name, label := range map[string]string{"moveLabel": g.Draggable.MoveLabel, "cancelLabel": g.Draggable.CancelLabel} {
			if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
				return fmt.Errorf("nativeui: invalid draggable %s", name)
			}
		}
		if g.Draggable.MoveHint != "" && !uitext.Plain(g.Draggable.MoveHint, 256) {
			return errors.New("nativeui: invalid draggable moveHint")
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
		if p := g.DropTarget.Positions; p != nil {
			if p.ContainerID != "" && !behavior.SafeToken(p.ContainerID) {
				return errors.New("nativeui: invalid dropTarget positions containerId")
			}
			if p.Axis != "" && p.Axis != "vertical" && p.Axis != "horizontal" {
				return fmt.Errorf("nativeui: invalid dropTarget positions axis %q", p.Axis)
			}
			if p.IndicatorHex != "" && !validHexColor(p.IndicatorHex) {
				return fmt.Errorf("nativeui: invalid dropTarget positions indicatorHex %q", p.IndicatorHex)
			}
			for name, label := range map[string]string{"beforeLabel": p.BeforeLabel, "afterLabel": p.AfterLabel} {
				if label != "" && (strings.TrimSpace(label) == "" || !uitext.Plain(label, 120)) {
					return fmt.Errorf("nativeui: invalid dropTarget positions %s", name)
				}
			}
			for _, key := range []string{DropBeforeKey, DropAfterKey} {
				if _, taken := g.DropTarget.Values[key]; taken {
					return fmt.Errorf("nativeui: dropTarget values cannot set %q beside positions", key)
				}
			}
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
	if len(a.Sequence) > 0 || a.Kind == "sequence" {
		return validateAnimationSequence(a)
	}
	if a.OnComplete != nil || a.OnCompleteAction != "" || len(a.OnCompleteValues) > 0 || a.TriggerKey != "" {
		return errors.New("nativeui: onComplete, onCompleteAction and triggerKey need an animation sequence")
	}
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

func validHexColorRGB(s string) bool {
	return len(s) == 7 && validHexColor(s)
}

func viewReferencesAction(node View, action string) bool {
	if action == "" {
		return false
	}
	if node.Animation != nil && node.Animation.OnCompleteAction == action {
		return true
	}
	switch node.Kind {
	case ViewButton, ViewSwitch, ViewSlider, ViewPicker:
		if node.Action == action {
			return true
		}
	case ViewTextInput:
		if node.Action == action || node.ChangeAction == action {
			return true
		}
	case ViewOverlay:
		if node.DismissAction == action {
			return true
		}
	}
	if g := node.Gestures; g != nil {
		if g.OnTap != nil && g.OnTap.Action == action {
			return true
		}
		if g.OnHold != nil && g.OnHold.Action == action {
			return true
		}
		if g.OnMultiTap != nil && g.OnMultiTap.Action == action {
			return true
		}
		if g.OnSwipe != nil && g.OnSwipe.Action == action {
			return true
		}
		if g.OnScrub != nil && (g.OnScrub.Action == action || (g.OnScrub.TapHoldAction != "" && g.OnScrub.TapHoldAction == action)) {
			return true
		}
		if g.OnDraw != nil && g.OnDraw.Action == action {
			return true
		}
		if g.DropTarget != nil && g.DropTarget.Action == action {
			return true
		}
		if g.Motion != nil && g.Motion.OnSnap != nil && g.Motion.OnSnap.Action == action {
			return true
		}
	}
	for _, child := range node.Children {
		if viewReferencesAction(child, action) {
			return true
		}
	}
	return false
}

func viewHasAction(node View, action string) bool {
	if node.Kind == ViewOverlay && !node.Open && (node.Bindings == nil || node.Bindings.OpenKey == "") {
		// A closed overlay shows nothing, so neither it nor its content acts.
		// One bound to local state may be open on the client.
		return false
	}
	if node.Animation != nil && node.Animation.OnCompleteAction == action {
		return true
	}
	if !node.Disabled {
		switch node.Kind {
		case ViewButton, ViewSwitch, ViewSlider, ViewPicker:
			if node.Action == action {
				return true
			}
		case ViewTextInput:
			if node.Action == action || node.ChangeAction == action {
				return true
			}
		case ViewOverlay:
			if node.DismissAction == action {
				return true
			}
		}
		if g := node.Gestures; g != nil {
			if g.OnTap != nil && g.OnTap.Action == action {
				return true
			}
			if g.OnHold != nil && g.OnHold.Action == action {
				return true
			}
			if g.OnMultiTap != nil && g.OnMultiTap.Action == action {
				return true
			}
			if g.OnSwipe != nil && g.OnSwipe.Action == action {
				return true
			}
			if g.OnScrub != nil && (g.OnScrub.Action == action || (g.OnScrub.TapHoldAction != "" && g.OnScrub.TapHoldAction == action)) {
				return true
			}
			if g.OnDraw != nil && g.OnDraw.Action == action {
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

func viewHasSlot(node View, componentID string) bool {
	if node.Kind == ViewSlot && node.ComponentID == componentID {
		return true
	}
	for _, child := range node.Children {
		if viewHasSlot(child, componentID) {
			return true
		}
	}
	return false
}

func viewHasActiveSlot(node View, componentID string) bool {
	if node.Kind == ViewOverlay && !node.Open && (node.Bindings == nil || node.Bindings.OpenKey == "") {
		return false
	}
	if !node.Disabled && node.Kind == ViewSlot && node.ComponentID == componentID {
		return true
	}
	for _, child := range node.Children {
		if viewHasActiveSlot(child, componentID) {
			return true
		}
	}
	return false
}

func componentHasAction(screen Screen, action string) bool {
	for _, component := range screen.Components {
		for _, id := range component.Actions {
			if id != action {
				continue
			}
			if screen.View != nil && viewHasSlot(*screen.View, component.ID) && !viewHasActiveSlot(*screen.View, component.ID) {
				continue
			}
			return true
		}
	}
	return false
}
