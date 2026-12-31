package nativeui

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// Viewport orientations.
const (
	OrientationPortrait  = "portrait"
	OrientationLandscape = "landscape"
)

// Viewport size classes, by logical width.
const (
	SizeClassCompact  = "compact"  // narrower than 600
	SizeClassMedium   = "medium"   // 600 up to 840
	SizeClassExpanded = "expanded" // 840 and wider
)

// Viewport device classes, as the renderer reports them.
const (
	DeviceClassPhone    = "phone"
	DeviceClassTablet   = "tablet"
	DeviceClassDesktop  = "desktop"
	DeviceClassFoldable = "foldable"
)

const (
	maxViewportDimension = 16384
	maxViewportScale     = 6
	maxTitlebarHeight    = 256
	maxTitlebarEdge      = 512
	mediumViewportWidth  = 600
	expandedViewportWide = 840
)

// TitlebarInsets describes the region occupied by host window controls
// (such as macOS traffic-light buttons) when a full-bleed screen extends
// into the title bar. Zero when the host draws a separate title bar or in
// native full-screen mode.
type TitlebarInsets struct {
	// Height is the title-bar band height in logical points (0..256).
	Height float64 `json:"height,omitempty"`
	// Leading is the leading inset occupied by window controls (0..512).
	Leading float64 `json:"leading,omitempty"`
	// Trailing is the trailing inset occupied by window controls (0..512).
	Trailing float64 `json:"trailing,omitempty"`
}

// Viewport describes the renderer's current logical screen/window dimensions
// and layout classification. The zero value means the renderer has not
// reported a viewport; screens then pick their default layout.
type Viewport struct {
	// Width and Height are logical points/dp (0..16384).
	Width  float64 `json:"width,omitempty"`
	Height float64 `json:"height,omitempty"`
	// Orientation is "", "portrait", or "landscape".
	Orientation string `json:"orientation,omitempty"`
	// SizeClass is "", "compact" (<600), "medium" (600..839), or "expanded" (>=840).
	SizeClass string `json:"sizeClass,omitempty"`
	// DeviceClass is "", "phone", "tablet", "desktop", or "foldable".
	DeviceClass string `json:"deviceClass,omitempty"`
	// Scale is the display density multiplier (optional, 0 or 1..6).
	Scale float64 `json:"scale,omitempty"`
	// Titlebar reports the logical inset occupied by overlaid window
	// controls (such as macOS traffic lights) when content extends into
	// the title bar. Zero when the title bar is separate or in native
	// full-screen mode.
	Titlebar TitlebarInsets `json:"titlebar,omitzero"`
}

// NormalizeViewport validates a reported viewport and fills in the
// orientation and size class a renderer omitted. Width and height must be
// finite and within 0..16384, scale must be 0 or within 1..6, and the
// classifications must be known names. When both dimensions are positive,
// a missing orientation is "landscape" for a wider than tall viewport and
// "portrait" otherwise. When the width is positive, a missing size class
// follows the width breakpoints.
func NormalizeViewport(viewport Viewport) (Viewport, error) {
	for _, dim := range [...]struct {
		name  string
		value float64
	}{{"width", viewport.Width}, {"height", viewport.Height}} {
		name, value := dim.name, dim.value
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > maxViewportDimension {
			return Viewport{}, fmt.Errorf("nativeui: viewport %s must be within 0..%d", name, maxViewportDimension)
		}
	}
	if scale := viewport.Scale; math.IsNaN(scale) || math.IsInf(scale, 0) || scale != 0 && (scale < 1 || scale > maxViewportScale) {
		return Viewport{}, fmt.Errorf("nativeui: viewport scale must be 0 or within 1..%d", maxViewportScale)
	}
	for _, inset := range [...]struct {
		name  string
		value float64
		limit float64
	}{
		{"titlebar height", viewport.Titlebar.Height, maxTitlebarHeight},
		{"titlebar leading", viewport.Titlebar.Leading, maxTitlebarEdge},
		{"titlebar trailing", viewport.Titlebar.Trailing, maxTitlebarEdge},
	} {
		if math.IsNaN(inset.value) || math.IsInf(inset.value, 0) || inset.value < 0 || inset.value > inset.limit {
			return Viewport{}, fmt.Errorf("nativeui: viewport %s must be within 0..%d", inset.name, int(inset.limit))
		}
	}
	switch viewport.Orientation {
	case "", OrientationPortrait, OrientationLandscape:
	default:
		return Viewport{}, errors.New("nativeui: unknown viewport orientation")
	}
	switch viewport.SizeClass {
	case "", SizeClassCompact, SizeClassMedium, SizeClassExpanded:
	default:
		return Viewport{}, errors.New("nativeui: unknown viewport size class")
	}
	switch viewport.DeviceClass {
	case "", DeviceClassPhone, DeviceClassTablet, DeviceClassDesktop, DeviceClassFoldable:
	default:
		return Viewport{}, errors.New("nativeui: unknown viewport device class")
	}
	if viewport.Orientation == "" && viewport.Width > 0 && viewport.Height > 0 {
		viewport.Orientation = OrientationPortrait
		if viewport.Width > viewport.Height {
			viewport.Orientation = OrientationLandscape
		}
	}
	if viewport.SizeClass == "" && viewport.Width > 0 {
		viewport.SizeClass = sizeClassFor(viewport.Width)
	}
	return viewport, nil
}

func sizeClassFor(width float64) string {
	switch {
	case width >= expandedViewportWide:
		return SizeClassExpanded
	case width >= mediumViewportWidth:
		return SizeClassMedium
	}
	return SizeClassCompact
}

// IsZero reports whether no viewport was reported.
func (viewport Viewport) IsZero() bool { return viewport == Viewport{} }

// IsLandscape reports a viewport wider than it is tall.
func (viewport Viewport) IsLandscape() bool { return viewport.Orientation == OrientationLandscape }

// IsPortrait reports a viewport at least as tall as it is wide.
func (viewport Viewport) IsPortrait() bool { return viewport.Orientation == OrientationPortrait }

// IsCompact reports a width under 600, such as a phone in portrait.
func (viewport Viewport) IsCompact() bool { return viewport.SizeClass == SizeClassCompact }

// IsMedium reports a width from 600 up to 840, such as a small tablet in
// portrait or an unfolded foldable.
func (viewport Viewport) IsMedium() bool { return viewport.SizeClass == SizeClassMedium }

// IsExpanded reports a width of 840 or more, such as a tablet in landscape
// or a desktop window.
func (viewport Viewport) IsExpanded() bool { return viewport.SizeClass == SizeClassExpanded }

// IsTablet reports room for a tablet layout: the renderer reported a tablet,
// the width is expanded, or both sides are at least 600.
func (viewport Viewport) IsTablet() bool {
	return viewport.DeviceClass == DeviceClassTablet || viewport.SizeClass == SizeClassExpanded ||
		viewport.Width > 0 && viewport.Height > 0 && min(viewport.Width, viewport.Height) >= mediumViewportWidth
}

type viewportKey struct{}

func withViewport(ctx context.Context, viewport Viewport) context.Context {
	return context.WithValue(ctx, viewportKey{}, viewport)
}

func viewportFrom(ctx context.Context) Viewport {
	viewport, _ := ctx.Value(viewportKey{}).(Viewport)
	return viewport
}

// RenderWithViewport renders destination as Render does, with
// Request.Viewport set to viewport. Use it to check a screen's phone,
// tablet and landscape layouts in tests. The viewport is normalized first.
func (app *App) RenderWithViewport(ctx context.Context, destination string, values map[string]string, viewport Viewport) (Screen, error) {
	normalized, err := NormalizeViewport(viewport)
	if err != nil {
		return Screen{}, err
	}
	return app.Render(withViewport(ctx, normalized), destination, values)
}

// DispatchWithViewport runs an action as Dispatch does, with
// Request.Viewport set to viewport. The viewport is normalized first.
func (app *App) DispatchWithViewport(ctx context.Context, destination, action string, values map[string]string, viewport Viewport) (Response, error) {
	normalized, err := NormalizeViewport(viewport)
	if err != nil {
		return Response{}, err
	}
	return app.Dispatch(withViewport(ctx, normalized), destination, action, values)
}

func supportsViewport(contract Contract) bool {
	support := contract.Capabilities[CapabilityViewport]
	return support == SupportAvailable || support == SupportFallback
}
