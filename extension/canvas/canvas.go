// Package canvas provides a compiled 2D vector canvas component with
// declarative native animations.
//
// A Scene describes layers of shapes in a logical coordinate space. Each
// renderer draws it at screen resolution and runs layer animations on its own
// frame clock, so a spinner, a progress ring or a flipping card animates at the
// display's refresh rate without a round trip to Go. Hit regions turn taps into
// the component's declared destination keys.
//
//	scene := canvas.NewScene(200, 200).
//		AddLayer(canvas.Layer{ID: "track", Shapes: []canvas.Shape{
//			canvas.Circle(100, 100, 80).Stroked("#E5E7EB", 16),
//		}}).
//		AddLayer(canvas.Layer{ID: "progress", Animation: canvas.Stroke(0, 0.72, 900), Shapes: []canvas.Shape{
//			canvas.Arc(100, 100, 80, -90, 270, true).Stroked("#2563EB", 16).Cap("round"),
//		}})
//	block, err := canvas.Block("ring", scene, nil)
package canvas

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Name is the compiled component capability.
const Name = "gofastr.canvas/v1"

// Scene limits. Validation rejects anything larger.
const (
	MaxLayers       = 64
	MaxShapes       = 512 // across all layers
	MaxPoints       = 256 // per polygon or polyline
	MaxPathCommands = 256 // per path
	MaxStops        = 8   // per gradient
	MaxHitRegions   = 64
	MaxTextBytes    = 256
	MaxLabelBytes   = 512
	MaxSceneSize    = 10000 // logical width or height
	MaxCoordinate   = 100000
	MaxMinHeight    = 2000
	MaxDurationMs   = 60000
	MaxRepeatCount  = 10000
	MaxIDBytes      = 64
)

// Shape kinds.
const (
	KindRect      = "rect"
	KindRoundRect = "roundrect"
	KindCircle    = "circle"
	KindEllipse   = "ellipse"
	KindLine      = "line"
	KindArc       = "arc"
	KindPolygon   = "polygon"
	KindPolyline  = "polyline"
	KindPath      = "path"
	KindText      = "text"
)

// Animation kinds.
const (
	AnimationSpin   = "spin"
	AnimationFlipY  = "flip-y"
	AnimationPulse  = "pulse"
	AnimationSpring = "spring"
	AnimationStroke = "stroke"
	AnimationCycle  = "cycle"
)

// Point is a position in the scene's logical coordinate space.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ClipRect is an axis-aligned clipping rectangle in logical coordinates.
type ClipRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Stop is one gradient colour stop. Offset runs from 0 to 1.
type Stop struct {
	Offset float64 `json:"offset"`
	Color  string  `json:"color"`
}

// Gradient is a linear or radial gradient in scene coordinates. A linear
// gradient runs from (X1, Y1) to (X2, Y2); a radial gradient spreads from
// (CX, CY) out to radius R.
type Gradient struct {
	Kind  string  `json:"kind"` // "linear" or "radial"
	X1    float64 `json:"x1,omitempty"`
	Y1    float64 `json:"y1,omitempty"`
	X2    float64 `json:"x2,omitempty"`
	Y2    float64 `json:"y2,omitempty"`
	CX    float64 `json:"cx,omitempty"`
	CY    float64 `json:"cy,omitempty"`
	R     float64 `json:"r,omitempty"`
	Stops []Stop  `json:"stops"`
}

// Fill paints a shape's interior with one colour or a gradient. Set exactly one.
type Fill struct {
	Color    string    `json:"color,omitempty"`
	Gradient *Gradient `json:"gradient,omitempty"`
}

// Shadow is a drop shadow drawn under a shape. Opacity defaults to 1.
type Shadow struct {
	Color   string   `json:"color"`
	Blur    float64  `json:"blur,omitempty"`
	DX      float64  `json:"dx,omitempty"`
	DY      float64  `json:"dy,omitempty"`
	Opacity *float64 `json:"opacity,omitempty"`
}

// PathCmd is one path command. M and L use X and Y; Q adds the control point
// X1, Y1; C adds both control points X1, Y1 and X2, Y2; Z closes the subpath.
type PathCmd struct {
	Op string  `json:"op"`
	X  float64 `json:"x,omitempty"`
	Y  float64 `json:"y,omitempty"`
	X1 float64 `json:"x1,omitempty"`
	Y1 float64 `json:"y1,omitempty"`
	X2 float64 `json:"x2,omitempty"`
	Y2 float64 `json:"y2,omitempty"`
}

// Shape is one drawable primitive. Kind selects which geometry fields apply:
//
//   - rect, roundrect: X, Y, W, H, Radius
//   - circle: CX, CY, R
//   - ellipse: CX, CY, RX, RY
//   - line: X1, Y1, X2, Y2
//   - arc: CX, CY, R, StartDeg, EndDeg, Clockwise. 0 degrees points right and
//     angles grow clockwise on screen.
//   - polygon (closed), polyline (open): Points
//   - path: Commands, starting with M
//   - text: Text, X, Y, FontSize, Weight, Tabular, Align. Y is the vertical
//     middle of the line; X is its left edge, centre or right edge per Align.
//
// Fields that do not apply to the kind must be zero.
type Shape struct {
	Kind string `json:"kind"`

	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	W      float64 `json:"w,omitempty"`
	H      float64 `json:"h,omitempty"`
	Radius float64 `json:"radius,omitempty"`

	CX float64 `json:"cx,omitempty"`
	CY float64 `json:"cy,omitempty"`
	R  float64 `json:"r,omitempty"`
	RX float64 `json:"rx,omitempty"`
	RY float64 `json:"ry,omitempty"`

	X1 float64 `json:"x1,omitempty"`
	Y1 float64 `json:"y1,omitempty"`
	X2 float64 `json:"x2,omitempty"`
	Y2 float64 `json:"y2,omitempty"`

	StartDeg  float64 `json:"startDeg,omitempty"`
	EndDeg    float64 `json:"endDeg,omitempty"`
	Clockwise bool    `json:"clockwise,omitempty"`

	Points   []Point   `json:"points,omitempty"`
	Commands []PathCmd `json:"commands,omitempty"`

	Text     string  `json:"text,omitempty"`
	FontSize float64 `json:"fontSize,omitempty"`
	Weight   string  `json:"weight,omitempty"` // regular, medium, semibold, bold, heavy
	Tabular  bool    `json:"tabular,omitempty"`
	Align    string  `json:"align,omitempty"` // left, center, right

	Fill        *Fill     `json:"fill,omitempty"`
	Stroke      string    `json:"stroke,omitempty"`
	StrokeWidth float64   `json:"strokeWidth,omitempty"`
	LineCap     string    `json:"lineCap,omitempty"`  // butt, round, square
	LineJoin    string    `json:"lineJoin,omitempty"` // miter, round, bevel
	LineDash    []float64 `json:"lineDash,omitempty"` // Alternating dash and gap lengths, up to four pairs.
	StrokeStart *float64  `json:"strokeStart,omitempty"`
	StrokeEnd   *float64  `json:"strokeEnd,omitempty"`
	Shadow      *Shadow   `json:"shadow,omitempty"`
	Opacity     *float64  `json:"opacity,omitempty"`
}

// Animation runs natively on a layer.
//
//   - spin: rotates the layer from From to To degrees (default 0 to 360).
//   - flip-y: rotates the layer about its vertical axis in perspective from
//     From to To degrees (default 0 to 180).
//   - pulse: breathes the layer's Property ("scale", the default, or
//     "opacity") from From to To (default 1 to 1.06 for scale, 1 to 0.5 for
//     opacity).
//   - spring: when an update changes the layer's rotation, scale or offset,
//     springs from the old values to the new ones. On first appearance it also
//     springs Property ("scale", "rotation", "offset-x" or "offset-y") from
//     From to rest: a scale factor springs to 1, the others to 0. Damping is the
//     damping ratio in (0, 1]; 0 uses 0.6. To must be 0.
//   - stroke: draws every stroked shape in the layer from stroke fraction From
//     to To (default 0 to 1).
//
// DurationMs is one play, or the settling time for spring; 0 uses the kind's
// default. RepeatCount is how many times it repeats after the first play: 0
// plays once and -1 repeats forever. AutoReverse plays each repeat forward then
// back. When the system asks for reduced motion, renderers show the final
// state of a finite animation and the starting state of an endless one.
type Animation struct {
	Kind           string    `json:"kind"`
	Property       string    `json:"property,omitempty"`
	DurationMs     int       `json:"durationMs,omitempty"`
	DelayMs        int       `json:"delayMs,omitempty"`
	RepeatCount    int       `json:"repeatCount,omitempty"`
	AutoReverse    bool      `json:"autoReverse,omitempty"`
	From           float64   `json:"from,omitempty"`
	To             float64   `json:"to,omitempty"`
	Damping        float64   `json:"damping,omitempty"`
	Trigger        string    `json:"trigger,omitempty"`
	Easing         string    `json:"easing,omitempty"` // "", "linear", "ease-in-out", "ease-out", "decelerate"
	ScalePeak      float64   `json:"scalePeak,omitempty"`
	IdleDurationMs int       `json:"idleDurationMs,omitempty"`
	Frames         []string  `json:"frames,omitempty"`
	OpacityFrames  []float64 `json:"opacityFrames,omitempty"`
	StepMs         int       `json:"stepMs,omitempty"`
	Decelerate     bool      `json:"decelerate,omitempty"`
	EndSpring      bool      `json:"endSpring,omitempty"`
	TickHaptic     string    `json:"tickHaptic,omitempty"`
	EndHaptic      string    `json:"endHaptic,omitempty"`
}

// Layer groups shapes under one transform, clip, opacity and animation.
// Rotation and scale turn about (PivotX, PivotY), which defaults to the scene
// centre. Opacity, ScaleX and ScaleY default to 1. Layer IDs must be unique;
// renderers use them to carry spring state across updates.
type Layer struct {
	ID          string     `json:"id"`
	Opacity     *float64   `json:"opacity,omitempty"`
	RotationDeg float64    `json:"rotationDeg,omitempty"`
	ScaleX      *float64   `json:"scaleX,omitempty"`
	ScaleY      *float64   `json:"scaleY,omitempty"`
	OffsetX     float64    `json:"offsetX,omitempty"`
	OffsetY     float64    `json:"offsetY,omitempty"`
	PivotX      *float64   `json:"pivotX,omitempty"`
	PivotY      *float64   `json:"pivotY,omitempty"`
	Clip        *ClipRect  `json:"clip,omitempty"`
	Animation   *Animation `json:"animation,omitempty"`
	Shapes      []Shape    `json:"shapes"`
}

// HitRegion is a tappable rectangle in scene coordinates. Key names an entry
// in the component's destinations. Label is read by screen readers and is
// required.
type HitRegion struct {
	Key   string  `json:"key"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Label string  `json:"label"`
}

// Scene is an immutable canvas snapshot. Width and Height define the logical
// coordinate space. Fit maps it into the view: "contain" (the default) shows
// all of it, "cover" fills the view and crops, "stretch" fills without keeping
// the aspect ratio. The view takes the scene's aspect ratio at the available
// width and is at least MinHeight points tall. AccessibilityLabel describes the
// whole drawing; without hit regions it is required.
type Scene struct {
	Width              float64     `json:"width"`
	Height             float64     `json:"height"`
	Fit                string      `json:"fit,omitempty"`
	Background         *Fill       `json:"background,omitempty"`
	MinHeight          float64     `json:"minHeight,omitempty"`
	Layers             []Layer     `json:"layers"`
	HitRegions         []HitRegion `json:"hitRegions,omitempty"`
	AccessibilityLabel string      `json:"accessibilityLabel,omitempty"`
}

//go:embed gofastr-native.extension.json GofastrCanvas.swift GofastrCanvas.java canvas.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Definition returns the renderer adapters and authoritative Go validation.
func Definition() extension.Definition {
	data, _ := assets.ReadFile(extension.ManifestName)
	manifest, _ := extension.ParseManifest(data)
	return extension.Definition{Manifest: manifest, Assets: assets, ValidateComponent: validate}
}

// Block validates scene and freezes it with its navigation destinations. Every
// hit region key must have a destination, and every destination must belong to
// a hit region.
func Block(id string, scene Scene, destinations map[string]string) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("canvas: invalid identity")
	}
	if err := Validate(scene); err != nil {
		return extension.Component{}, err
	}
	if err := checkDestinations(scene, destinations); err != nil {
		return extension.Component{}, err
	}
	data, err := json.Marshal(scene)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("canvas: payload exceeds component limit")
	}
	return extension.Component{ID: id, Name: Name, Payload: string(data), Destinations: maps.Clone(destinations)}, nil
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("canvas: invalid identity")
	}
	var scene Scene
	if err := extension.DecodeComponent(component.Payload, &scene); err != nil {
		return err
	}
	if err := Validate(scene); err != nil {
		return err
	}
	return checkDestinations(scene, component.Destinations)
}

func checkDestinations(scene Scene, destinations map[string]string) error {
	keys := map[string]bool{}
	for _, region := range scene.HitRegions {
		keys[region.Key] = true
		if destinations[region.Key] == "" {
			return fmt.Errorf("canvas: hit region %q has no destination", region.Key)
		}
	}
	for key, route := range destinations {
		if !keys[key] {
			return fmt.Errorf("canvas: destination %q has no hit region", key)
		}
		if len(route) > 4096 {
			return fmt.Errorf("canvas: destination %q is too long", key)
		}
	}
	return nil
}

// Validate checks a scene against the limits and value rules every renderer
// relies on.
func Validate(scene Scene) error {
	if !positive(scene.Width, MaxSceneSize) || !positive(scene.Height, MaxSceneSize) {
		return errors.New("canvas: width and height must be in (0, 10000]")
	}
	switch scene.Fit {
	case "", "contain", "cover", "stretch":
	default:
		return fmt.Errorf("canvas: unknown fit %q", scene.Fit)
	}
	if !bounded(scene.MinHeight, 0, MaxMinHeight) {
		return errors.New("canvas: minHeight must be in [0, 2000]")
	}
	if scene.Background != nil {
		if err := checkFill(*scene.Background); err != nil {
			return fmt.Errorf("canvas: background: %w", err)
		}
	}
	if !plain(scene.AccessibilityLabel, MaxLabelBytes) {
		return errors.New("canvas: invalid accessibility label")
	}
	if len(scene.Layers) == 0 || len(scene.Layers) > MaxLayers {
		return fmt.Errorf("canvas: expected 1 to %d layers", MaxLayers)
	}
	if len(scene.HitRegions) > MaxHitRegions {
		return fmt.Errorf("canvas: expected at most %d hit regions", MaxHitRegions)
	}
	if len(scene.HitRegions) == 0 && scene.AccessibilityLabel == "" {
		return errors.New("canvas: a scene without hit regions needs an accessibility label")
	}
	seen := map[string]bool{}
	shapes := 0
	for i, layer := range scene.Layers {
		if !id(layer.ID) || seen[layer.ID] {
			return fmt.Errorf("canvas: layer %d: invalid or duplicate ID %q", i, layer.ID)
		}
		seen[layer.ID] = true
		if err := checkLayer(layer); err != nil {
			return fmt.Errorf("canvas: layer %q: %w", layer.ID, err)
		}
		shapes += len(layer.Shapes)
		if shapes > MaxShapes {
			return fmt.Errorf("canvas: expected at most %d shapes", MaxShapes)
		}
	}
	for i, region := range scene.HitRegions {
		if !behavior.SafeToken(region.Key) || len(region.Key) > MaxIDBytes {
			return fmt.Errorf("canvas: hit region %d: invalid key %q", i, region.Key)
		}
		if !coordinate(region.X) || !coordinate(region.Y) || !positive(region.W, MaxCoordinate) || !positive(region.H, MaxCoordinate) {
			return fmt.Errorf("canvas: hit region %q: invalid rectangle", region.Key)
		}
		if region.Label == "" || !plain(region.Label, MaxLabelBytes) {
			return fmt.Errorf("canvas: hit region %q: needs a plain-text label", region.Key)
		}
	}
	return nil
}

func checkLayer(layer Layer) error {
	if layer.Opacity != nil && !bounded(*layer.Opacity, 0, 1) {
		return errors.New("opacity must be in [0, 1]")
	}
	if !coordinate(layer.RotationDeg) || !coordinate(layer.OffsetX) || !coordinate(layer.OffsetY) {
		return errors.New("invalid rotation or offset")
	}
	for _, scale := range []*float64{layer.ScaleX, layer.ScaleY} {
		if scale != nil && !bounded(*scale, -100, 100) {
			return errors.New("scale must be in [-100, 100]")
		}
	}
	for _, pivot := range []*float64{layer.PivotX, layer.PivotY} {
		if pivot != nil && !coordinate(*pivot) {
			return errors.New("invalid pivot")
		}
	}
	if clip := layer.Clip; clip != nil {
		if !coordinate(clip.X) || !coordinate(clip.Y) || !positive(clip.W, MaxCoordinate) || !positive(clip.H, MaxCoordinate) {
			return errors.New("invalid clip rectangle")
		}
	}
	if layer.Animation != nil {
		if err := checkAnimation(*layer.Animation); err != nil {
			return fmt.Errorf("animation: %w", err)
		}
	}
	if len(layer.Shapes) > MaxShapes {
		return fmt.Errorf("expected at most %d shapes", MaxShapes)
	}
	for i, shape := range layer.Shapes {
		if err := checkShape(shape); err != nil {
			return fmt.Errorf("shape %d (%s): %w", i, shape.Kind, err)
		}
	}
	return nil
}

func checkAnimation(animation Animation) error {
	if animation.DurationMs != 0 && (animation.DurationMs < 16 || animation.DurationMs > MaxDurationMs) {
		return errors.New("durationMs must be 0 or in [16, 60000]")
	}
	if animation.DelayMs < 0 || animation.DelayMs > 10000 {
		return errors.New("delayMs must be in [0, 10000]")
	}
	if animation.RepeatCount < -1 || animation.RepeatCount > MaxRepeatCount {
		return errors.New("repeatCount must be -1 or in [0, 10000]")
	}
	if !coordinate(animation.From) || !coordinate(animation.To) {
		return errors.New("invalid from or to")
	}
	if animation.Trigger != "" && len(animation.Trigger) > MaxIDBytes {
		return errors.New("trigger exceeds 64 bytes")
	}
	switch animation.Easing {
	case "", "linear", "ease-in-out", "ease-out", "decelerate":
	default:
		return fmt.Errorf("unknown easing %q", animation.Easing)
	}
	if animation.ScalePeak != 0 && !bounded(animation.ScalePeak, 0.5, 3.0) {
		return errors.New("scalePeak must be 0 or in [0.5, 3.0]")
	}
	if animation.IdleDurationMs != 0 && (animation.IdleDurationMs < 500 || animation.IdleDurationMs > MaxDurationMs) {
		return errors.New("idleDurationMs must be 0 or in [500, 60000]")
	}
	if animation.Damping != 0 && animation.Kind != AnimationSpring {
		return errors.New("damping applies only to spring")
	}
	if len(animation.OpacityFrames) > 32 {
		return errors.New("opacityFrames accepts at most 32 frames")
	}
	for _, op := range animation.OpacityFrames {
		if !bounded(op, 0, 1) {
			return errors.New("opacityFrames values must be in [0, 1]")
		}
	}
	if len(animation.OpacityFrames) > 0 && animation.StepMs != 0 && (animation.StepMs < 16 || animation.StepMs > 2000) {
		return errors.New("cycle stepMs must be 0 or in [16, 2000]")
	}
	switch animation.Kind {
	case AnimationSpin, AnimationFlipY:
		if animation.Property != "" {
			return errors.New("property applies only to pulse and spring")
		}
	case AnimationPulse:
		switch animation.Property {
		case "", "scale":
			if !bounded(animation.From, -100, 100) || !bounded(animation.To, -100, 100) {
				return errors.New("scale must be in [-100, 100]")
			}
		case "opacity":
			if !bounded(animation.From, 0, 1) || !bounded(animation.To, 0, 1) {
				return errors.New("opacity must be in [0, 1]")
			}
		default:
			return fmt.Errorf("unknown pulse property %q", animation.Property)
		}
	case AnimationSpring:
		switch animation.Property {
		case "", "scale", "rotation", "offset-x", "offset-y":
		default:
			return fmt.Errorf("unknown spring property %q", animation.Property)
		}
		if animation.Property == "" && animation.From != 0 {
			return errors.New("spring from needs a property")
		}
		if animation.To != 0 || animation.AutoReverse || animation.RepeatCount != 0 {
			return errors.New("spring takes no to, autoReverse or repeatCount")
		}
		if !bounded(animation.Damping, 0, 1) {
			return errors.New("damping must be in (0, 1]")
		}
	case AnimationStroke:
		if animation.Property != "" {
			return errors.New("property applies only to pulse and spring")
		}
		if !bounded(animation.From, 0, 1) || !bounded(animation.To, 0, 1) {
			return errors.New("stroke fractions must be in [0, 1]")
		}
	case AnimationCycle:
		if (len(animation.Frames) == 0 && len(animation.OpacityFrames) == 0) || len(animation.Frames) > 32 {
			return errors.New("cycle requires 1 to 32 frames")
		}
		for _, f := range animation.Frames {
			if len(f) > 64 {
				return errors.New("cycle frame exceeds 64 bytes")
			}
		}
		if animation.StepMs != 0 && (animation.StepMs < 16 || animation.StepMs > 2000) {
			return errors.New("cycle stepMs must be 0 or in [16, 2000]")
		}
	default:
		return fmt.Errorf("unknown kind %q", animation.Kind)
	}
	return nil
}

// geometry lists which numeric fields each kind uses, by JSON name.
var geometry = map[string][]string{
	KindRect:      {"x", "y", "w", "h", "radius"},
	KindRoundRect: {"x", "y", "w", "h", "radius"},
	KindCircle:    {"cx", "cy", "r"},
	KindEllipse:   {"cx", "cy", "rx", "ry"},
	KindLine:      {"x1", "y1", "x2", "y2"},
	KindArc:       {"cx", "cy", "r", "startDeg", "endDeg"},
	KindPolygon:   {},
	KindPolyline:  {},
	KindPath:      {},
	KindText:      {"x", "y", "fontSize"},
}

func (shape Shape) numbers() map[string]float64 {
	return map[string]float64{
		"x": shape.X, "y": shape.Y, "w": shape.W, "h": shape.H, "radius": shape.Radius,
		"cx": shape.CX, "cy": shape.CY, "r": shape.R, "rx": shape.RX, "ry": shape.RY,
		"x1": shape.X1, "y1": shape.Y1, "x2": shape.X2, "y2": shape.Y2,
		"startDeg": shape.StartDeg, "endDeg": shape.EndDeg, "fontSize": shape.FontSize,
	}
}

func checkShape(shape Shape) error {
	used, known := geometry[shape.Kind]
	if !known {
		return fmt.Errorf("unknown shape kind %q", shape.Kind)
	}
	allowed := map[string]bool{}
	for _, name := range used {
		allowed[name] = true
	}
	for name, value := range shape.numbers() {
		if !coordinate(value) {
			return fmt.Errorf("invalid %s", name)
		}
		if value != 0 && !allowed[name] {
			return fmt.Errorf("%s does not apply", name)
		}
	}
	if shape.Clockwise && shape.Kind != KindArc {
		return errors.New("clockwise applies only to arc")
	}
	if len(shape.Points) > 0 && shape.Kind != KindPolygon && shape.Kind != KindPolyline {
		return errors.New("points apply only to polygon and polyline")
	}
	if len(shape.Commands) > 0 && shape.Kind != KindPath {
		return errors.New("commands apply only to path")
	}
	if shape.Kind != KindText && (shape.Text != "" || shape.Weight != "" || shape.Tabular || shape.Align != "") {
		return errors.New("text fields apply only to text")
	}
	switch shape.Kind {
	case KindRect, KindRoundRect:
		if !positive(shape.W, MaxCoordinate) || !positive(shape.H, MaxCoordinate) || shape.Radius < 0 {
			return errors.New("needs a positive size and a non-negative radius")
		}
		if shape.Kind == KindRoundRect && shape.Radius == 0 {
			return errors.New("roundrect needs a radius")
		}
	case KindCircle, KindArc:
		if !positive(shape.R, MaxCoordinate) {
			return errors.New("needs a positive radius")
		}
	case KindEllipse:
		if !positive(shape.RX, MaxCoordinate) || !positive(shape.RY, MaxCoordinate) {
			return errors.New("needs positive radii")
		}
	case KindPolygon, KindPolyline:
		if len(shape.Points) < 2 || len(shape.Points) > MaxPoints {
			return fmt.Errorf("expected 2 to %d points", MaxPoints)
		}
		for _, point := range shape.Points {
			if !coordinate(point.X) || !coordinate(point.Y) {
				return errors.New("invalid point")
			}
		}
	case KindPath:
		if err := checkPath(shape.Commands); err != nil {
			return err
		}
	case KindText:
		if shape.Text == "" || !plain(shape.Text, MaxTextBytes) {
			return fmt.Errorf("needs 1 to %d bytes of plain text", MaxTextBytes)
		}
		if !positive(shape.FontSize, 1000) {
			return errors.New("fontSize must be in (0, 1000]")
		}
		switch shape.Weight {
		case "", "regular", "medium", "semibold", "bold", "heavy":
		default:
			return fmt.Errorf("unknown weight %q", shape.Weight)
		}
		switch shape.Align {
		case "", "left", "center", "right":
		default:
			return fmt.Errorf("unknown align %q", shape.Align)
		}
		if shape.Fill != nil && shape.Fill.Gradient != nil {
			return errors.New("text takes a solid fill colour")
		}
		if shape.Stroke != "" || shape.StrokeWidth != 0 || shape.StrokeStart != nil || shape.StrokeEnd != nil || shape.LineCap != "" || shape.LineJoin != "" {
			return errors.New("text takes no stroke")
		}
	}
	if len(shape.LineDash) > 8 {
		return errors.New("lineDash allows at most 8 segments")
	}
	if len(shape.LineDash)%2 != 0 {
		return errors.New("lineDash requires dash and gap pairs")
	}
	for _, seg := range shape.LineDash {
		if !positive(seg, MaxCoordinate) {
			return errors.New("lineDash segments must be positive")
		}
	}
	return checkPaint(shape)
}

func checkPath(commands []PathCmd) error {
	if len(commands) == 0 || len(commands) > MaxPathCommands {
		return fmt.Errorf("expected 1 to %d path commands", MaxPathCommands)
	}
	if commands[0].Op != "M" {
		return errors.New("path must start with M")
	}
	for i, command := range commands {
		values := []float64{command.X, command.Y, command.X1, command.Y1, command.X2, command.Y2}
		for _, value := range values {
			if !coordinate(value) {
				return fmt.Errorf("command %d: invalid coordinate", i)
			}
		}
		var unused []float64
		switch command.Op {
		case "M", "L":
			unused = values[2:]
		case "Q":
			unused = values[4:]
		case "C":
		case "Z":
			unused = values
		default:
			return fmt.Errorf("command %d: unknown op %q", i, command.Op)
		}
		for _, value := range unused {
			if value != 0 {
				return fmt.Errorf("command %d: coordinate does not apply to %s", i, command.Op)
			}
		}
	}
	return nil
}

func checkPaint(shape Shape) error {
	if shape.Fill != nil {
		if err := checkFill(*shape.Fill); err != nil {
			return fmt.Errorf("fill: %w", err)
		}
	}
	if shape.Stroke != "" && !Color(shape.Stroke) {
		return fmt.Errorf("invalid stroke colour %q", shape.Stroke)
	}
	if !bounded(shape.StrokeWidth, 0, 1000) {
		return errors.New("strokeWidth must be in [0, 1000]")
	}
	if shape.StrokeWidth != 0 && shape.Stroke == "" {
		return errors.New("strokeWidth needs a stroke colour")
	}
	if shape.Stroke != "" && shape.StrokeWidth == 0 {
		return errors.New("stroke needs a strokeWidth")
	}
	switch shape.LineCap {
	case "", "butt", "round", "square":
	default:
		return fmt.Errorf("unknown lineCap %q", shape.LineCap)
	}
	switch shape.LineJoin {
	case "", "miter", "round", "bevel":
	default:
		return fmt.Errorf("unknown lineJoin %q", shape.LineJoin)
	}
	for _, fraction := range []*float64{shape.StrokeStart, shape.StrokeEnd, shape.Opacity} {
		if fraction != nil && !bounded(*fraction, 0, 1) {
			return errors.New("strokeStart, strokeEnd and opacity must be in [0, 1]")
		}
	}
	if shape.StrokeStart != nil && shape.StrokeEnd != nil && *shape.StrokeStart > *shape.StrokeEnd {
		return errors.New("strokeStart is after strokeEnd")
	}
	if shadow := shape.Shadow; shadow != nil {
		if !Color(shadow.Color) || !bounded(shadow.Blur, 0, 1000) || !coordinate(shadow.DX) || !coordinate(shadow.DY) || shadow.Opacity != nil && !bounded(*shadow.Opacity, 0, 1) {
			return errors.New("invalid shadow")
		}
	}
	if shape.Kind != KindText && shape.Fill == nil && shape.Stroke == "" {
		return errors.New("needs a fill or a stroke")
	}
	if (shape.Kind == KindLine || shape.Kind == KindPolyline) && shape.Stroke == "" {
		return errors.New("needs a stroke")
	}
	return nil
}

func checkFill(fill Fill) error {
	if (fill.Color == "") == (fill.Gradient == nil) {
		return errors.New("set exactly one of color and gradient")
	}
	if fill.Color != "" {
		if !Color(fill.Color) {
			return fmt.Errorf("invalid colour %q", fill.Color)
		}
		return nil
	}
	g := fill.Gradient
	for _, value := range []float64{g.X1, g.Y1, g.X2, g.Y2, g.CX, g.CY, g.R} {
		if !coordinate(value) {
			return errors.New("invalid gradient coordinate")
		}
	}
	switch g.Kind {
	case "linear":
		if g.CX != 0 || g.CY != 0 || g.R != 0 {
			return errors.New("linear gradient takes x1, y1, x2, y2")
		}
		if g.X1 == g.X2 && g.Y1 == g.Y2 {
			return errors.New("linear gradient needs distinct end points")
		}
	case "radial":
		if g.X1 != 0 || g.Y1 != 0 || g.X2 != 0 || g.Y2 != 0 {
			return errors.New("radial gradient takes cx, cy, r")
		}
		if !positive(g.R, MaxCoordinate) {
			return errors.New("radial gradient needs a positive radius")
		}
	default:
		return fmt.Errorf("unknown gradient kind %q", g.Kind)
	}
	if len(g.Stops) < 2 || len(g.Stops) > MaxStops {
		return fmt.Errorf("expected 2 to %d gradient stops", MaxStops)
	}
	last := -1.0
	for _, stop := range g.Stops {
		if !bounded(stop.Offset, 0, 1) || stop.Offset < last {
			return errors.New("gradient stop offsets must rise from 0 to 1")
		}
		if !Color(stop.Color) {
			return fmt.Errorf("invalid gradient colour %q", stop.Color)
		}
		last = stop.Offset
	}
	return nil
}

// Color reports whether value is a "#RRGGBB" or "#RRGGBBAA" hex colour.
func Color(value string) bool {
	if len(value) != 7 && len(value) != 9 || value[0] != '#' {
		return false
	}
	for _, r := range value[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func id(value string) bool { return behavior.SafeToken(value) && len(value) <= MaxIDBytes }

func bounded(value, min, max float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= min && value <= max
}

func positive(value, max float64) bool { return bounded(value, 0, max) && value > 0 }

func coordinate(value float64) bool { return bounded(value, -MaxCoordinate, MaxCoordinate) }

func plain(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
