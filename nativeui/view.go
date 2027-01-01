package nativeui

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
	// HandleID names a descendant node ID whose pan starts dragging this node
	// immediately (0ms delay), even when HoldDelayMs is set (UIKit).
	HandleID string `json:"handleId,omitempty"`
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
