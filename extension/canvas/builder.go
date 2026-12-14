package canvas

// Float returns a pointer to value, for the optional fields of Layer, Shape
// and Shadow.
func Float(value float64) *float64 { return &value }

// NewScene starts a scene with a width by height logical coordinate space.
func NewScene(width, height float64) Scene { return Scene{Width: width, Height: height} }

// AddLayer appends a layer.
func (scene Scene) AddLayer(layers ...Layer) Scene {
	scene.Layers = append(append([]Layer(nil), scene.Layers...), layers...)
	return scene
}

// AddHitRegion appends a tappable rectangle that emits key.
func (scene Scene) AddHitRegion(key string, x, y, w, h float64, label string) Scene {
	scene.HitRegions = append(append([]HitRegion(nil), scene.HitRegions...), HitRegion{Key: key, X: x, Y: y, W: w, H: h, Label: label})
	return scene
}

// WithBackground paints the whole view before the layers.
func (scene Scene) WithBackground(fill Fill) Scene {
	scene.Background = &fill
	return scene
}

// WithFit sets "contain", "cover" or "stretch".
func (scene Scene) WithFit(fit string) Scene {
	scene.Fit = fit
	return scene
}

// WithMinHeight sets the view's minimum height in points.
func (scene Scene) WithMinHeight(points float64) Scene {
	scene.MinHeight = points
	return scene
}

// WithLabel sets the accessibility label for the whole drawing.
func (scene Scene) WithLabel(label string) Scene {
	scene.AccessibilityLabel = label
	return scene
}

// NewLayer returns a layer holding shapes.
func NewLayer(id string, shapes ...Shape) Layer { return Layer{ID: id, Shapes: shapes} }

// Animated sets the layer's animation.
func (layer Layer) Animated(animation *Animation) Layer {
	layer.Animation = animation
	return layer
}

// Rotated sets the layer's rotation in degrees.
func (layer Layer) Rotated(degrees float64) Layer {
	layer.RotationDeg = degrees
	return layer
}

// Scaled sets the layer's horizontal and vertical scale.
func (layer Layer) Scaled(x, y float64) Layer {
	layer.ScaleX, layer.ScaleY = Float(x), Float(y)
	return layer
}

// Offset moves the layer.
func (layer Layer) Offset(x, y float64) Layer {
	layer.OffsetX, layer.OffsetY = x, y
	return layer
}

// Pivot sets the point the layer rotates and scales about.
func (layer Layer) Pivot(x, y float64) Layer {
	layer.PivotX, layer.PivotY = Float(x), Float(y)
	return layer
}

// Clipped clips the layer's shapes to a rectangle in its own coordinates.
func (layer Layer) Clipped(x, y, w, h float64) Layer {
	layer.Clip = &ClipRect{X: x, Y: y, W: w, H: h}
	return layer
}

// Faded sets the layer's opacity.
func (layer Layer) Faded(opacity float64) Layer {
	layer.Opacity = Float(opacity)
	return layer
}

// Rect returns a rectangle.
func Rect(x, y, w, h float64) Shape { return Shape{Kind: KindRect, X: x, Y: y, W: w, H: h} }

// RoundRect returns a rectangle with rounded corners.
func RoundRect(x, y, w, h, radius float64) Shape {
	return Shape{Kind: KindRoundRect, X: x, Y: y, W: w, H: h, Radius: radius}
}

// Circle returns a circle.
func Circle(cx, cy, r float64) Shape { return Shape{Kind: KindCircle, CX: cx, CY: cy, R: r} }

// Ellipse returns an ellipse.
func Ellipse(cx, cy, rx, ry float64) Shape {
	return Shape{Kind: KindEllipse, CX: cx, CY: cy, RX: rx, RY: ry}
}

// Line returns a line segment. Give it a stroke.
func Line(x1, y1, x2, y2 float64) Shape {
	return Shape{Kind: KindLine, X1: x1, Y1: y1, X2: x2, Y2: y2}
}

// Arc returns a circular arc. 0 degrees points right; angles grow clockwise.
func Arc(cx, cy, r, startDeg, endDeg float64, clockwise bool) Shape {
	return Shape{Kind: KindArc, CX: cx, CY: cy, R: r, StartDeg: startDeg, EndDeg: endDeg, Clockwise: clockwise}
}

// Polygon returns a closed polygon.
func Polygon(points ...Point) Shape { return Shape{Kind: KindPolygon, Points: points} }

// Polyline returns an open polyline. Give it a stroke.
func Polyline(points ...Point) Shape { return Shape{Kind: KindPolyline, Points: points} }

// Path returns a path built from commands.
func Path(commands ...PathCmd) Shape { return Shape{Kind: KindPath, Commands: commands} }

// MoveTo starts a subpath.
func MoveTo(x, y float64) PathCmd { return PathCmd{Op: "M", X: x, Y: y} }

// LineTo adds a straight segment.
func LineTo(x, y float64) PathCmd { return PathCmd{Op: "L", X: x, Y: y} }

// QuadTo adds a quadratic curve with control point (x1, y1).
func QuadTo(x1, y1, x, y float64) PathCmd { return PathCmd{Op: "Q", X1: x1, Y1: y1, X: x, Y: y} }

// CubicTo adds a cubic curve with control points (x1, y1) and (x2, y2).
func CubicTo(x1, y1, x2, y2, x, y float64) PathCmd {
	return PathCmd{Op: "C", X1: x1, Y1: y1, X2: x2, Y2: y2, X: x, Y: y}
}

// Close closes the current subpath.
func Close() PathCmd { return PathCmd{Op: "Z"} }

// Text returns a line of text whose vertical middle sits at y.
func Text(text string, x, y, fontSize float64) Shape {
	return Shape{Kind: KindText, Text: text, X: x, Y: y, FontSize: fontSize}
}

// Filled paints the shape with a hex colour.
func (shape Shape) Filled(color string) Shape {
	shape.Fill = &Fill{Color: color}
	return shape
}

// FilledWith paints the shape with a colour or gradient.
func (shape Shape) FilledWith(fill Fill) Shape {
	shape.Fill = &fill
	return shape
}

// Stroked outlines the shape.
func (shape Shape) Stroked(color string, width float64) Shape {
	shape.Stroke, shape.StrokeWidth = color, width
	return shape
}

// Cap sets the line cap: "butt", "round" or "square".
func (shape Shape) Cap(cap string) Shape {
	shape.LineCap = cap
	return shape
}

// Join sets the line join: "miter", "round" or "bevel".
func (shape Shape) Join(join string) Shape {
	shape.LineJoin = join
	return shape
}

// Dashed sets a repeating stroke dash pattern in logical coordinates.
func (shape Shape) Dashed(segments ...float64) Shape {
	shape.LineDash = append([]float64(nil), segments...)
	return shape
}

// Trim draws only the stroke between two fractions of its length.
func (shape Shape) Trim(start, end float64) Shape {
	shape.StrokeStart, shape.StrokeEnd = Float(start), Float(end)
	return shape
}

// WithShadow adds a drop shadow.
func (shape Shape) WithShadow(shadow Shadow) Shape {
	shape.Shadow = &shadow
	return shape
}

// WithOpacity sets the shape's opacity.
func (shape Shape) WithOpacity(opacity float64) Shape {
	shape.Opacity = Float(opacity)
	return shape
}

// Weighted sets a text weight.
func (shape Shape) Weighted(weight string) Shape {
	shape.Weight = weight
	return shape
}

// Aligned sets a text alignment.
func (shape Shape) Aligned(align string) Shape {
	shape.Align = align
	return shape
}

// TabularDigits gives text fixed-width digits so changing numbers do not jitter.
func (shape Shape) TabularDigits() Shape {
	shape.Tabular = true
	return shape
}

// SolidFill is a single-colour fill.
func SolidFill(color string) Fill { return Fill{Color: color} }

// At is a gradient stop.
func At(offset float64, color string) Stop { return Stop{Offset: offset, Color: color} }

// LinearGradient is a gradient from (x1, y1) to (x2, y2).
func LinearGradient(x1, y1, x2, y2 float64, stops ...Stop) Fill {
	return Fill{Gradient: &Gradient{Kind: "linear", X1: x1, Y1: y1, X2: x2, Y2: y2, Stops: stops}}
}

// RadialGradient is a gradient from (cx, cy) out to radius r.
func RadialGradient(cx, cy, r float64, stops ...Stop) Fill {
	return Fill{Gradient: &Gradient{Kind: "radial", CX: cx, CY: cy, R: r, Stops: stops}}
}

// Spin rotates a layer a full turn every durationMs, forever.
func Spin(durationMs int) *Animation {
	return &Animation{Kind: AnimationSpin, DurationMs: durationMs, RepeatCount: -1}
}

// FlipY turns a layer over about its vertical axis once.
func FlipY(fromDeg, toDeg float64, durationMs int) *Animation {
	return &Animation{Kind: AnimationFlipY, From: fromDeg, To: toDeg, DurationMs: durationMs}
}

// Pulse breathes a layer's scale between from and to, forever.
func Pulse(from, to float64, durationMs int) *Animation {
	return &Animation{Kind: AnimationPulse, From: from, To: to, DurationMs: durationMs, RepeatCount: -1, AutoReverse: true}
}

// Spring springs a layer to its new rotation, scale and offset on each update.
// damping is the damping ratio in (0, 1]; 0 uses 0.6.
func Spring(damping float64) *Animation {
	return &Animation{Kind: AnimationSpring, Damping: damping}
}

// Stroke draws the layer's strokes from fraction from to fraction to once.
func Stroke(from, to float64, durationMs int) *Animation {
	return &Animation{Kind: AnimationStroke, From: from, To: to, DurationMs: durationMs}
}

// Cycle steps a layer's text shapes through frames at stepMs intervals, landing
// on the final frame (with optional quadratic deceleration and landing spring pop).
func Cycle(frames []string, stepMs int, decelerate, endSpring bool) *Animation {
	return &Animation{
		Kind:       AnimationCycle,
		Frames:     append([]string(nil), frames...),
		StepMs:     stepMs,
		Decelerate: decelerate,
		EndSpring:  endSpring,
	}
}
