package desktop

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/image/vector"
)

// Rasterizing view decorations and vector icons to bitmaps, in Go. The GPU
// window uploads each bitmap once as a texture and draws it with the
// node's transform and opacity, so a node that moves, turns or fades does
// not draw its pixels again.

// viewColor is a color with straight alpha, each channel 0..1.
type viewColor struct{ R, G, B, A float64 }

// parseViewColor reads "#RRGGBB" or "#RRGGBBAA".
func parseViewColor(hex string) (viewColor, bool) {
	if len(hex) != 7 && len(hex) != 9 || hex[0] != '#' {
		return viewColor{}, false
	}
	value, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return viewColor{}, false
	}
	if len(hex) == 7 {
		value = value<<8 | 0xff
	}
	return viewColor{
		R: float64(value>>24&0xff) / 255, G: float64(value>>16&0xff) / 255,
		B: float64(value>>8&0xff) / 255, A: float64(value&0xff) / 255,
	}, true
}

func viewRGB(r, g, b uint8) viewColor {
	return viewColor{float64(r) / 255, float64(g) / 255, float64(b) / 255, 1}
}

func (c viewColor) withAlpha(a float64) viewColor { c.A *= a; return c }

func (c viewColor) nrgba() color.NRGBA {
	to := func(v float64) uint8 { return uint8(math.Round(max(0, min(1, v)) * 255)) }
	return color.NRGBA{to(c.R), to(c.G), to(c.B), to(c.A)}
}

func (c viewColor) key() string {
	n := c.nrgba()
	return strconv.FormatUint(uint64(n.R)<<24|uint64(n.G)<<16|uint64(n.B)<<8|uint64(n.A), 16)
}

func lerpViewColor(a, b viewColor, t float64) viewColor {
	return viewColor{a.R + (b.R-a.R)*t, a.G + (b.G-a.G)*t, a.B + (b.B-a.B)*t, a.A + (b.A-a.A)*t}
}

// viewGradientAt is gradient g's color at x, y in a w by h box. A linear
// gradient follows CSS: 0 degrees runs bottom to top, 90 left to right,
// over the box's extent along that direction. A radial gradient runs from
// the center to the farthest corner.
func viewGradientAt(g *nativeui.Gradient, w, h, x, y float64) viewColor {
	var t float64
	if g.Kind == "radial" {
		cx, cy := w/2, h/2
		if r := math.Hypot(cx, cy); r > 0 {
			t = math.Hypot(x-cx, y-cy) / r
		}
	} else {
		s, c := math.Sincos(g.AngleDeg * math.Pi / 180)
		dx, dy := s, -c
		if length := math.Abs(w*dx) + math.Abs(h*dy); length > 0 {
			t = ((x-w/2)*dx+(y-h/2)*dy)/length + 0.5
		}
	}
	return viewStopColor(g.Stops, t)
}

type viewGradientStop struct {
	location float64
	color    viewColor
}

func prepareViewStops(stops []nativeui.ColorStop) []viewGradientStop {
	if len(stops) == 0 {
		return nil
	}
	sorted := slices.Clone(stops)
	slices.SortStableFunc(sorted, func(a, b nativeui.ColorStop) int {
		switch {
		case a.Location < b.Location:
			return -1
		case a.Location > b.Location:
			return 1
		}
		return 0
	})
	out := make([]viewGradientStop, len(sorted))
	for i, s := range sorted {
		c, _ := parseViewColor(s.ColorHex)
		out[i] = viewGradientStop{location: s.Location, color: c}
	}
	return out
}

func samplePreparedStops(stops []viewGradientStop, t float64) viewColor {
	if len(stops) == 0 {
		return viewColor{}
	}
	t = max(0, min(1, t))
	if t <= stops[0].location {
		return stops[0].color
	}
	for i := 1; i < len(stops); i++ {
		if t <= stops[i].location {
			span := stops[i].location - stops[i-1].location
			if span <= 0 {
				return stops[i].color
			}
			return lerpViewColor(stops[i-1].color, stops[i].color, (t-stops[i-1].location)/span)
		}
	}
	return stops[len(stops)-1].color
}

func viewStopColor(stops []nativeui.ColorStop, t float64) viewColor {
	return samplePreparedStops(prepareViewStops(stops), t)
}

// viewPaint is how a shape is colored: a solid color or a gradient over
// the node's box.
type viewPaint struct {
	solid    viewColor
	gradient *nativeui.Gradient
}

func (p viewPaint) visible() bool { return p.gradient != nil || p.solid.A > 0 }

func (p viewPaint) key() string {
	if g := p.gradient; g != nil {
		var b strings.Builder
		b.WriteString(g.Kind)
		b.WriteString(strconv.FormatFloat(g.AngleDeg, 'g', -1, 64))
		for _, stop := range g.Stops {
			b.WriteString("," + stop.ColorHex + "@" + strconv.FormatFloat(stop.Location, 'g', -1, 64))
		}
		return b.String()
	}
	return p.solid.key()
}

// viewPaintOfFill is a Fill as a paint.
func viewPaintOfFill(f *nativeui.Fill) viewPaint {
	if f == nil {
		return viewPaint{}
	}
	if f.Gradient != nil {
		return viewPaint{gradient: f.Gradient}
	}
	c, _ := parseViewColor(f.SolidHex)
	return viewPaint{solid: c}
}

// viewBoxSpec is a node's decoration: a rounded box with a fill, a border
// and a shadow, in logical pixels.
type viewBoxSpec struct {
	w, h, radius float64
	fill         viewPaint
	borderWidth  float64
	border       viewPaint
	shadow       *nativeui.ShadowStyle
}

func (s viewBoxSpec) visible() bool {
	return s.w > 0 && s.h > 0 && (s.fill.visible() || s.borderWidth > 0 && s.border.visible() || s.shadow != nil)
}

func (s viewBoxSpec) key(scale float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	key := "box:" + f(s.w) + "x" + f(s.h) + ":" + f(s.radius) + ":" + s.fill.key() + ":" + f(s.borderWidth) + ":" + s.border.key() + ":" + f(scale)
	if sh := s.shadow; sh != nil {
		key += ":" + sh.ColorHex + f(sh.Radius) + f(sh.Opacity) + f(sh.DX) + f(sh.DY)
	}
	return key
}

// margin is how far the decoration's shadow reaches outside its box.
func (s viewBoxSpec) margin() float64 {
	if s.shadow == nil {
		return 0
	}
	return math.Ceil(s.shadow.Radius*2 + max(math.Abs(s.shadow.DX), math.Abs(s.shadow.DY)) + 1)
}

// viewMaxRaster caps a bitmap's side in device pixels.
const viewMaxRaster = 4096

// rasterViewBox draws spec at scale device pixels per logical pixel. The
// bitmap's origin lies margin logical pixels above and left of the box.
func rasterViewBox(spec viewBoxSpec, scale float64) (*image.RGBA, float64) {
	margin := spec.margin()
	pw := min(viewMaxRaster, max(1, int(math.Ceil((spec.w+2*margin)*scale))))
	ph := min(viewMaxRaster, max(1, int(math.Ceil((spec.h+2*margin)*scale))))
	dst := image.NewRGBA(image.Rect(0, 0, pw, ph))
	radius := max(0, min(spec.radius, spec.w/2, spec.h/2))
	if sh := spec.shadow; sh != nil {
		if c, ok := parseViewColor(sh.ColorHex); ok {
			opacity := sh.Opacity
			if opacity == 0 {
				opacity = 1
			}
			mask := image.NewAlpha(dst.Bounds())
			z := vector.NewRasterizer(pw, ph)
			viewPolygon(z, viewRoundRect(margin+sh.DX, margin+sh.DY, spec.w, spec.h, radius), scale, false)
			z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
			blurViewAlpha(mask, int(math.Round(sh.Radius*scale/2)))
			draw.DrawMask(dst, dst.Bounds(), image.NewUniform(c.withAlpha(opacity).nrgba()), image.Point{}, mask, image.Point{}, draw.Over)
		}
	}
	if spec.fill.visible() {
		z := vector.NewRasterizer(pw, ph)
		viewPolygon(z, viewRoundRect(margin, margin, spec.w, spec.h, radius), scale, false)
		drawViewPaint(dst, z, spec.fill, spec.w, spec.h, margin, scale)
	}
	if bw := min(spec.borderWidth, spec.w/2, spec.h/2); bw > 0 && spec.border.visible() {
		z := vector.NewRasterizer(pw, ph)
		viewPolygon(z, viewRoundRect(margin, margin, spec.w, spec.h, radius), scale, false)
		viewPolygon(z, viewRoundRect(margin+bw, margin+bw, spec.w-2*bw, spec.h-2*bw, max(0, radius-bw)), scale, true)
		drawViewPaint(dst, z, spec.border, spec.w, spec.h, margin, scale)
	}
	return dst, margin
}

func drawViewPaint(dst *image.RGBA, z *vector.Rasterizer, p viewPaint, w, h, margin, scale float64) {
	if p.gradient == nil {
		z.Draw(dst, dst.Bounds(), image.NewUniform(p.solid.nrgba()), image.Point{})
		return
	}
	grad := newViewGradientImage(p.gradient, w, h, margin, scale)
	mask := image.NewAlpha(dst.Bounds())
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	const m = 0xffff
	pw, ph := dst.Rect.Dx(), dst.Rect.Dy()
	for y := 0; y < ph; y++ {
		mRow := mask.Pix[y*mask.Stride : y*mask.Stride+pw]
		dRow := dst.Pix[y*dst.Stride : y*dst.Stride+pw*4]
		for x, alpha := range mRow {
			if alpha == 0 {
				continue
			}
			c, c64 := grad.sample(x, y)
			off := x * 4
			if alpha == 255 && c.A == 255 {
				dRow[off+0] = c.R
				dRow[off+1] = c.G
				dRow[off+2] = c.B
				dRow[off+3] = 255
				continue
			}
			ma := uint32(alpha) * 0x101
			a := (m - (uint32(c64.A)*ma)/m) * 0x101
			dRow[off+0] = uint8((uint32(dRow[off+0])*a + uint32(c64.R)*ma) / m >> 8)
			dRow[off+1] = uint8((uint32(dRow[off+1])*a + uint32(c64.G)*ma) / m >> 8)
			dRow[off+2] = uint8((uint32(dRow[off+2])*a + uint32(c64.B)*ma) / m >> 8)
			dRow[off+3] = uint8((uint32(dRow[off+3])*a + uint32(c64.A)*ma) / m >> 8)
		}
	}
}

// viewPaintImage is p as an image over the bitmap of a w by h box.
func viewPaintImage(p viewPaint, w, h, margin, scale float64) image.Image {
	if p.gradient == nil {
		return image.NewUniform(p.solid.nrgba())
	}
	return newViewGradientImage(p.gradient, w, h, margin, scale)
}

type viewGradientImage struct {
	radial               bool
	useLUT               bool
	cx, cy, invR         float64
	stepX, stepY, offset float64
	stops                []viewGradientStop
	lut                  [256]color.NRGBA
	lut64                [256]color.RGBA64
}

// gradientUsesLUT reports whether the nearest of 256 entries, at most 1/510
// away, is within one level of the color at every location.
func gradientUsesLUT(stops []viewGradientStop) bool {
	for i := 1; i < len(stops); i++ {
		a, b := stops[i-1].color, stops[i].color
		change := max(math.Abs(a.R-b.R), math.Abs(a.G-b.G), math.Abs(a.B-b.B), math.Abs(a.A-b.A))
		if change > 2*(stops[i].location-stops[i-1].location) {
			return false
		}
	}
	return true
}

func newViewGradientImage(g *nativeui.Gradient, w, h, margin, scale float64) *viewGradientImage {
	stops := prepareViewStops(g.Stops)
	img := &viewGradientImage{
		radial: g.Kind == "radial",
		useLUT: gradientUsesLUT(stops),
		stops:  stops,
	}
	if img.useLUT {
		for i := range img.lut {
			c := samplePreparedStops(stops, float64(i)/255).nrgba()
			img.lut[i] = c
			r, gr, b, a := c.RGBA()
			img.lut64[i] = color.RGBA64{R: uint16(r), G: uint16(gr), B: uint16(b), A: uint16(a)}
		}
	}
	if scale <= 0 {
		return img
	}
	if img.radial {
		cx, cy := w/2, h/2
		if r := math.Hypot(cx, cy); r > 0 {
			img.cx = (margin+cx)*scale - 0.5
			img.cy = (margin+cy)*scale - 0.5
			img.invR = 1 / (r * scale)
		}
		return img
	}
	s, c := math.Sincos(g.AngleDeg * math.Pi / 180)
	dx, dy := s, -c
	if length := math.Abs(w*dx) + math.Abs(h*dy); length > 0 {
		inv := 1 / (scale * length)
		img.stepX = dx * inv
		img.stepY = dy * inv
		img.offset = ((0.5/scale-margin-w/2)*dx+(0.5/scale-margin-h/2)*dy)/length + 0.5
	}
	return img
}

func (g *viewGradientImage) param(x, y int) float64 {
	if g.radial {
		if g.invR <= 0 {
			return 0
		}
		dx, dy := float64(x)-g.cx, float64(y)-g.cy
		return math.Sqrt(dx*dx+dy*dy) * g.invR
	}
	return float64(x)*g.stepX + float64(y)*g.stepY + g.offset
}

func (g *viewGradientImage) lutIndex(t float64) int {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 255
	}
	return int(t*255 + 0.5)
}

func (g *viewGradientImage) sample(x, y int) (color.NRGBA, color.RGBA64) {
	t := g.param(x, y)
	if g.useLUT {
		idx := g.lutIndex(t)
		return g.lut[idx], g.lut64[idx]
	}
	c := samplePreparedStops(g.stops, t).nrgba()
	r, gr, b, a := c.RGBA()
	return c, color.RGBA64{R: uint16(r), G: uint16(gr), B: uint16(b), A: uint16(a)}
}

func (g *viewGradientImage) ColorModel() color.Model { return color.NRGBAModel }
func (g *viewGradientImage) Bounds() image.Rectangle {
	return image.Rect(-1e6, -1e6, 1e6, 1e6)
}
func (g *viewGradientImage) At(x, y int) color.Color {
	c, _ := g.sample(x, y)
	return c
}
func (g *viewGradientImage) RGBA64At(x, y int) color.RGBA64 {
	_, c64 := g.sample(x, y)
	return c64
}

// viewRoundRect is a rounded rectangle as a clockwise polygon.
func viewRoundRect(x, y, w, h, r float64) []viewPoint {
	if w <= 0 || h <= 0 {
		return nil
	}
	r = max(0, min(r, w/2, h/2))
	if r < 0.01 {
		return []viewPoint{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
	}
	steps := max(3, min(16, int(math.Ceil(r/2))))
	var points []viewPoint
	corner := func(cx, cy, from float64) {
		for i := 0; i <= steps; i++ {
			s, c := math.Sincos((from + 90*float64(i)/float64(steps)) * math.Pi / 180)
			points = append(points, viewPoint{cx + r*c, cy + r*s})
		}
	}
	corner(x+w-r, y+r, -90)
	corner(x+w-r, y+h-r, 0)
	corner(x+r, y+h-r, 90)
	corner(x+r, y+r, 180)
	return points
}

// viewPolygon adds a closed polygon in logical pixels to z.
func viewPolygon(z *vector.Rasterizer, points []viewPoint, scale float64, reverse bool) {
	if len(points) < 3 {
		return
	}
	if reverse {
		points = slices.Clone(points)
		slices.Reverse(points)
	}
	z.MoveTo(float32(points[0].X*scale), float32(points[0].Y*scale))
	for _, p := range points[1:] {
		z.LineTo(float32(p.X*scale), float32(p.Y*scale))
	}
	z.ClosePath()
}

// blurViewAlpha blurs mask with three box passes of radius r, close to a
// Gaussian.
func blurViewAlpha(mask *image.Alpha, r int) {
	if r <= 0 {
		return
	}
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	buf := make([]uint8, max(w, h))
	pass := func(get func(i int) uint8, set func(i int, v uint8), n int) {
		sum := 0
		for i := -r; i <= r; i++ {
			if i >= 0 && i < n {
				sum += int(get(i))
			}
		}
		for i := 0; i < n; i++ {
			buf[i] = uint8(sum / (2*r + 1))
			if out := i - r; out >= 0 {
				sum -= int(get(out))
			}
			if in := i + r + 1; in < n {
				sum += int(get(in))
			}
		}
		for i := 0; i < n; i++ {
			set(i, buf[i])
		}
	}
	for range 3 {
		for y := 0; y < h; y++ {
			row := mask.Pix[y*mask.Stride:]
			pass(func(i int) uint8 { return row[i] }, func(i int, v uint8) { row[i] = v }, w)
		}
		for x := 0; x < w; x++ {
			pass(func(i int) uint8 { return mask.Pix[i*mask.Stride+x] }, func(i int, v uint8) { mask.Pix[i*mask.Stride+x] = v }, h)
		}
	}
}

// viewSubpath is one flattened subpath of a vector path, in viewBox units.
type viewSubpath struct {
	points []viewPoint
	closed bool
}

// parseViewPath flattens SVG path data with absolute M, L, Q, C and Z
// commands, as nativeui validates it. Pairs after an M are lines.
func parseViewPath(d string) []viewSubpath {
	var paths []viewSubpath
	var current *viewSubpath
	var cur, start viewPoint
	command := byte(0)
	i := 0
	number := func() (float64, bool) {
		for i < len(d) && (d[i] == ' ' || d[i] == ',') {
			i++
		}
		j := i
		if j < len(d) && d[j] == '-' {
			j++
		}
		for j < len(d) && (d[j] >= '0' && d[j] <= '9' || d[j] == '.') {
			j++
		}
		if j == i {
			return 0, false
		}
		value, err := strconv.ParseFloat(d[i:j], 64)
		if err != nil {
			return 0, false
		}
		i = j
		return value, true
	}
	point := func() (viewPoint, bool) {
		x, ok := number()
		if !ok {
			return viewPoint{}, false
		}
		y, ok := number()
		return viewPoint{x, y}, ok
	}
	lineTo := func(p viewPoint) {
		if current == nil {
			paths = append(paths, viewSubpath{points: []viewPoint{cur}})
			current = &paths[len(paths)-1]
		}
		current.points = append(current.points, p)
		cur = p
	}
	const steps = 12
	for i < len(d) {
		for i < len(d) && (d[i] == ' ' || d[i] == ',') {
			i++
		}
		if i >= len(d) {
			break
		}
		switch c := d[i]; c {
		case 'M', 'L', 'Q', 'C', 'Z':
			command = c
			i++
			if c == 'Z' {
				if current != nil {
					current.closed = true
				}
				current, cur = nil, start
			}
			continue
		}
		switch command {
		case 'M':
			p, ok := point()
			if !ok {
				return paths
			}
			paths = append(paths, viewSubpath{points: []viewPoint{p}})
			current = &paths[len(paths)-1]
			cur, start, command = p, p, 'L'
		case 'L':
			p, ok := point()
			if !ok {
				return paths
			}
			lineTo(p)
		case 'Q':
			c1, ok1 := point()
			p, ok2 := point()
			if !ok1 || !ok2 {
				return paths
			}
			from := cur
			for s := 1; s <= steps; s++ {
				t := float64(s) / steps
				u := 1 - t
				lineTo(viewPoint{u*u*from.X + 2*u*t*c1.X + t*t*p.X, u*u*from.Y + 2*u*t*c1.Y + t*t*p.Y})
			}
		case 'C':
			c1, ok1 := point()
			c2, ok2 := point()
			p, ok3 := point()
			if !ok1 || !ok2 || !ok3 {
				return paths
			}
			from := cur
			for s := 1; s <= steps; s++ {
				t := float64(s) / steps
				u := 1 - t
				lineTo(viewPoint{
					u*u*u*from.X + 3*u*u*t*c1.X + 3*u*t*t*c2.X + t*t*t*p.X,
					u*u*u*from.Y + 3*u*u*t*c1.Y + 3*u*t*t*c2.Y + t*t*t*p.Y,
				})
			}
		default:
			return paths
		}
	}
	return paths
}

// viewVectorSpec is a vector node: a 24 by 24 viewBox path filled with
// color, or stroked thickness viewBox units wide, in a w by h box.
type viewVectorSpec struct {
	path      string
	color     viewColor
	thickness float64
	w, h      float64
}

func (s viewVectorSpec) key(scale float64) string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	return "vec:" + s.path + ":" + s.color.key() + ":" + f(s.thickness) + ":" + f(s.w) + "x" + f(s.h) + ":" + f(scale)
}

// rasterViewVector draws spec at scale. The viewBox fits the box's
// shorter side, centered, as an SVG with the default aspect ratio does;
// strokes have round caps and joins.
func rasterViewVector(spec viewVectorSpec, scale float64) *image.RGBA {
	pw := min(viewMaxRaster, max(1, int(math.Ceil(spec.w*scale))))
	ph := min(viewMaxRaster, max(1, int(math.Ceil(spec.h*scale))))
	dst := image.NewRGBA(image.Rect(0, 0, pw, ph))
	unit := min(spec.w, spec.h) / 24
	ox, oy := (spec.w-24*unit)/2, (spec.h-24*unit)/2
	at := func(p viewPoint) viewPoint { return viewPoint{ox + p.X*unit, oy + p.Y*unit} }
	z := vector.NewRasterizer(pw, ph)
	paths := parseViewPath(spec.path)
	if spec.thickness <= 0 {
		for _, sub := range paths {
			points := make([]viewPoint, len(sub.points))
			for i, p := range sub.points {
				points[i] = at(p)
			}
			viewPolygon(z, points, scale, false)
		}
	} else {
		half := spec.thickness * unit / 2
		for _, sub := range paths {
			points := make([]viewPoint, 0, len(sub.points)+1)
			for _, p := range sub.points {
				points = append(points, at(p))
			}
			if sub.closed && len(points) > 1 {
				points = append(points, points[0])
			}
			for i, p := range points {
				viewPositive(z, viewDisc(p, half), scale)
				if i == 0 {
					continue
				}
				q := points[i-1]
				dx, dy := p.X-q.X, p.Y-q.Y
				length := math.Hypot(dx, dy)
				if length < 1e-9 {
					continue
				}
				nx, ny := -dy/length*half, dx/length*half
				viewPositive(z, []viewPoint{{q.X + nx, q.Y + ny}, {p.X + nx, p.Y + ny}, {p.X - nx, p.Y - ny}, {q.X - nx, q.Y - ny}}, scale)
			}
		}
	}
	z.Draw(dst, dst.Bounds(), image.NewUniform(spec.color.nrgba()), image.Point{})
	return dst
}

func viewDisc(c viewPoint, r float64) []viewPoint {
	const sides = 16
	points := make([]viewPoint, sides)
	for i := range points {
		s, cs := math.Sincos(2 * math.Pi * float64(i) / sides)
		points[i] = viewPoint{c.X + r*cs, c.Y + r*s}
	}
	return points
}

// viewPositive adds a polygon wound so its signed area is positive, so
// overlapping stroke pieces add up instead of cancelling.
func viewPositive(z *vector.Rasterizer, points []viewPoint, scale float64) {
	area := 0.0
	for i, p := range points {
		q := points[(i+1)%len(points)]
		area += p.X*q.Y - q.X*p.Y
	}
	viewPolygon(z, points, scale, area < 0)
}
