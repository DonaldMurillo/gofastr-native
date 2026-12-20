package desktop

import (
	"embed"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
)

// Icon names a symbol the GPU window draws from the icon set it bundles,
// in the text colour, at any display scale. A Button or Menu with an icon
// the window knows shows the icon instead of its label; the label stays
// its accessible name and shows as a tooltip while the pointer rests on
// it. An unknown icon, or "", leaves the label showing. The native-control
// renderer ignores icons.
type Icon string

// The icons the window bundles. The names other than Back and More match
// nativeui's semantic icons.
const (
	IconBack     Icon = "back"
	IconMore     Icon = "more"
	IconAdd      Icon = "add"
	IconCompose  Icon = "compose"
	IconInfo     Icon = "info"
	IconShare    Icon = "share"
	IconFile     Icon = "file"
	IconPhoto    Icon = "photo"
	IconAudio    Icon = "audio"
	IconNotes    Icon = "notes"
	IconSettings Icon = "settings"
	IconRefresh  Icon = "refresh"
	IconDevice   Icon = "device"
	IconBuild    Icon = "build"
)

// iconFiles are the Lucide icons (icons/LICENSE) each Icon draws.
var iconFiles = map[Icon]string{
	IconBack:     "chevron-left.svg",
	IconMore:     "ellipsis.svg",
	IconAdd:      "plus.svg",
	IconCompose:  "square-pen.svg",
	IconInfo:     "info.svg",
	IconShare:    "share.svg",
	IconFile:     "file.svg",
	IconPhoto:    "image.svg",
	IconAudio:    "audio-waveform.svg",
	IconNotes:    "notepad-text.svg",
	IconSettings: "settings.svg",
	IconRefresh:  "rotate-cw.svg",
	IconDevice:   "smartphone.svg",
	IconBuild:    "package.svg",
}

//go:embed icons/*.svg
var iconFS embed.FS

// iconGrid is the side of the square the icons are drawn in, in their own
// units; iconStroke is the width of their strokes in those units.
const (
	iconGrid   = 24
	iconStroke = 2
)

// iconSize is the side of the square an icon is drawn in, in logical
// pixels, and iconButtonWidth the width of a button that shows only one.
const (
	iconSize        = 18
	iconButtonWidth = 40
)

type iconPoint struct{ x, y float64 }

// iconOp is one drawing step of an icon outline: a move, a line, a cubic
// curve through two control points, or a close back to the last move.
type iconOp struct {
	kind byte // 'M', 'L', 'C' or 'Z'
	pts  [3]iconPoint
}

// iconShape is an icon's outline, stroked with round caps and joins.
type iconShape []iconOp

var loadIcons = sync.OnceValues(func() (map[Icon]iconShape, error) {
	shapes := make(map[Icon]iconShape, len(iconFiles))
	for icon, file := range iconFiles {
		data, err := iconFS.ReadFile("icons/" + file)
		if err != nil {
			return nil, err
		}
		shape, err := parseIcon(data)
		if err != nil {
			return nil, fmt.Errorf("desktop: icon %s: %w", file, err)
		}
		shapes[icon] = shape
	}
	return shapes, nil
})

// iconShapeFor returns the outline the window draws for an icon, or false
// when it has none.
func iconShapeFor(icon Icon) (iconShape, bool) {
	if icon == "" {
		return nil, false
	}
	shapes, err := loadIcons()
	if err != nil {
		return nil, false
	}
	shape, ok := shapes[icon]
	return shape, ok
}

// parseIcon reads the outline of a stroked SVG icon: its path, circle,
// rect, line and polyline elements.
func parseIcon(data []byte) (iconShape, error) {
	var doc struct {
		Elements []struct {
			XMLName xml.Name
			Attrs   []xml.Attr `xml:",any,attr"`
		} `xml:",any"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var shape iconShape
	for _, element := range doc.Elements {
		attrs := map[string]string{}
		for _, a := range element.Attrs {
			attrs[a.Name.Local] = a.Value
		}
		number := func(name string) float64 {
			v, _ := strconv.ParseFloat(attrs[name], 64)
			return v
		}
		var err error
		switch element.XMLName.Local {
		case "path":
			shape, err = appendPath(shape, attrs["d"])
		case "circle":
			shape = appendEllipse(shape, number("cx"), number("cy"), number("r"), number("r"))
		case "rect":
			rx, ry := attrs["rx"], attrs["ry"]
			if rx == "" {
				rx = ry
			}
			if ry == "" {
				ry = rx
			}
			r := func(v string) float64 { f, _ := strconv.ParseFloat(v, 64); return f }
			shape = appendRect(shape, number("x"), number("y"), number("width"), number("height"), r(rx), r(ry))
		case "line":
			shape = append(shape, iconOp{kind: 'M', pts: [3]iconPoint{{number("x1"), number("y1")}}},
				iconOp{kind: 'L', pts: [3]iconPoint{{number("x2"), number("y2")}}})
		case "polyline", "polygon":
			s := &pathScanner{s: attrs["points"]}
			for i := 0; s.more(); i++ {
				x, y, err := s.pair()
				if err != nil {
					return nil, err
				}
				kind := byte('L')
				if i == 0 {
					kind = 'M'
				}
				shape = append(shape, iconOp{kind: kind, pts: [3]iconPoint{{x, y}}})
			}
			if element.XMLName.Local == "polygon" {
				shape = append(shape, iconOp{kind: 'Z'})
			}
		default:
			err = fmt.Errorf("unsupported element <%s>", element.XMLName.Local)
		}
		if err != nil {
			return nil, err
		}
	}
	if len(shape) == 0 {
		return nil, fmt.Errorf("no outline")
	}
	return shape, nil
}

// kappa places the control points of a cubic curve that follows a
// quarter circle.
const kappa = 0.5522847498307936

func appendEllipse(shape iconShape, cx, cy, rx, ry float64) iconShape {
	kx, ky := rx*kappa, ry*kappa
	return append(shape,
		iconOp{kind: 'M', pts: [3]iconPoint{{cx + rx, cy}}},
		iconOp{kind: 'C', pts: [3]iconPoint{{cx + rx, cy + ky}, {cx + kx, cy + ry}, {cx, cy + ry}}},
		iconOp{kind: 'C', pts: [3]iconPoint{{cx - kx, cy + ry}, {cx - rx, cy + ky}, {cx - rx, cy}}},
		iconOp{kind: 'C', pts: [3]iconPoint{{cx - rx, cy - ky}, {cx - kx, cy - ry}, {cx, cy - ry}}},
		iconOp{kind: 'C', pts: [3]iconPoint{{cx + kx, cy - ry}, {cx + rx, cy - ky}, {cx + rx, cy}}},
		iconOp{kind: 'Z'},
	)
}

func appendRect(shape iconShape, x, y, w, h, rx, ry float64) iconShape {
	rx, ry = max(0, min(rx, w/2)), max(0, min(ry, h/2))
	kx, ky := rx*kappa, ry*kappa
	op := func(kind byte, pts ...iconPoint) {
		var o iconOp
		o.kind = kind
		copy(o.pts[:], pts)
		shape = append(shape, o)
	}
	op('M', iconPoint{x + rx, y})
	op('L', iconPoint{x + w - rx, y})
	if rx > 0 && ry > 0 {
		op('C', iconPoint{x + w - rx + kx, y}, iconPoint{x + w, y + ry - ky}, iconPoint{x + w, y + ry})
	}
	op('L', iconPoint{x + w, y + h - ry})
	if rx > 0 && ry > 0 {
		op('C', iconPoint{x + w, y + h - ry + ky}, iconPoint{x + w - rx + kx, y + h}, iconPoint{x + w - rx, y + h})
	}
	op('L', iconPoint{x + rx, y + h})
	if rx > 0 && ry > 0 {
		op('C', iconPoint{x + rx - kx, y + h}, iconPoint{x, y + h - ry + ky}, iconPoint{x, y + h - ry})
	}
	op('L', iconPoint{x, y + ry})
	if rx > 0 && ry > 0 {
		op('C', iconPoint{x, y + ry - ky}, iconPoint{x + rx - kx, y}, iconPoint{x + rx, y})
	}
	op('Z')
	return shape
}

// pathScanner reads the numbers and flags of SVG path data and point lists.
type pathScanner struct {
	s string
	i int
}

func (s *pathScanner) skip() {
	for s.i < len(s.s) && (s.s[s.i] == ' ' || s.s[s.i] == ',' || s.s[s.i] == '\t' || s.s[s.i] == '\n' || s.s[s.i] == '\r') {
		s.i++
	}
}

// more reports whether a number follows.
func (s *pathScanner) more() bool {
	s.skip()
	if s.i >= len(s.s) {
		return false
	}
	c := s.s[s.i]
	return c == '-' || c == '+' || c == '.' || (c >= '0' && c <= '9')
}

func (s *pathScanner) number() (float64, error) {
	s.skip()
	start := s.i
	if s.i < len(s.s) && (s.s[s.i] == '-' || s.s[s.i] == '+') {
		s.i++
	}
	dot, digits := false, false
	for s.i < len(s.s) {
		c := s.s[s.i]
		switch {
		case c >= '0' && c <= '9':
			digits = true
		case c == '.' && !dot:
			dot = true
		case (c == 'e' || c == 'E') && digits:
			s.i++
			if s.i < len(s.s) && (s.s[s.i] == '-' || s.s[s.i] == '+') {
				s.i++
			}
			for s.i < len(s.s) && s.s[s.i] >= '0' && s.s[s.i] <= '9' {
				s.i++
			}
			return strconv.ParseFloat(s.s[start:s.i], 64)
		default:
			if !digits {
				return 0, fmt.Errorf("expected a number at %q", s.s[start:])
			}
			return strconv.ParseFloat(s.s[start:s.i], 64)
		}
		s.i++
	}
	if !digits {
		return 0, fmt.Errorf("expected a number at %q", s.s[start:])
	}
	return strconv.ParseFloat(s.s[start:s.i], 64)
}

func (s *pathScanner) pair() (float64, float64, error) {
	x, err := s.number()
	if err != nil {
		return 0, 0, err
	}
	y, err := s.number()
	return x, y, err
}

// flag reads an arc flag, which may run into the next number ("011").
func (s *pathScanner) flag() (bool, error) {
	s.skip()
	if s.i < len(s.s) && (s.s[s.i] == '0' || s.s[s.i] == '1') {
		s.i++
		return s.s[s.i-1] == '1', nil
	}
	return false, fmt.Errorf("expected an arc flag at %q", s.s[s.i:])
}

// appendPath reads SVG path data: every command in absolute and relative
// form, with arcs turned into cubic curves.
func appendPath(shape iconShape, d string) (iconShape, error) {
	s := &pathScanner{s: d}
	var cur, start, ctrl iconPoint // ctrl: last control point, for S and T
	var last byte
	add := func(kind byte, pts ...iconPoint) {
		var o iconOp
		o.kind = kind
		copy(o.pts[:], pts)
		shape = append(shape, o)
	}
	for {
		s.skip()
		if s.i >= len(s.s) {
			return shape, nil
		}
		command := s.s[s.i]
		if strings.IndexByte("MmLlHhVvCcSsQqTtAaZz", command) < 0 {
			return nil, fmt.Errorf("unexpected %q in path data", command)
		}
		s.i++
		relative := command >= 'a'
		upper := command &^ 0x20
		at := func(x, y float64) iconPoint {
			if relative {
				return iconPoint{cur.x + x, cur.y + y}
			}
			return iconPoint{x, y}
		}
		if upper == 'Z' {
			add('Z')
			cur, last = start, 'Z'
			continue
		}
		for first := true; first || s.more(); first = false {
			switch upper {
			case 'M', 'L', 'T':
				x, y, err := s.pair()
				if err != nil {
					return nil, err
				}
				p := at(x, y)
				switch {
				case upper == 'M' && first:
					add('M', p)
					start = p
				case upper == 'T':
					c := cur
					if last == 'Q' || last == 'T' {
						c = iconPoint{2*cur.x - ctrl.x, 2*cur.y - ctrl.y}
					}
					add('C', quadControls(cur, c, p)...)
					ctrl = c
				default:
					add('L', p)
				}
				cur = p
			case 'H':
				x, err := s.number()
				if err != nil {
					return nil, err
				}
				if relative {
					x += cur.x
				}
				cur = iconPoint{x, cur.y}
				add('L', cur)
			case 'V':
				y, err := s.number()
				if err != nil {
					return nil, err
				}
				if relative {
					y += cur.y
				}
				cur = iconPoint{cur.x, y}
				add('L', cur)
			case 'C', 'S', 'Q':
				var pts []iconPoint
				n := 3
				if upper != 'C' {
					n = 2
				}
				for range n {
					x, y, err := s.pair()
					if err != nil {
						return nil, err
					}
					pts = append(pts, at(x, y))
				}
				switch upper {
				case 'C':
					add('C', pts...)
					ctrl = pts[1]
					cur = pts[2]
				case 'S':
					c := cur
					if last == 'C' || last == 'S' {
						c = iconPoint{2*cur.x - ctrl.x, 2*cur.y - ctrl.y}
					}
					add('C', c, pts[0], pts[1])
					ctrl = pts[0]
					cur = pts[1]
				case 'Q':
					add('C', quadControls(cur, pts[0], pts[1])...)
					ctrl = pts[0]
					cur = pts[1]
				}
			case 'A':
				rx, err := s.number()
				if err != nil {
					return nil, err
				}
				ry, err := s.number()
				if err != nil {
					return nil, err
				}
				rotation, err := s.number()
				if err != nil {
					return nil, err
				}
				large, err := s.flag()
				if err != nil {
					return nil, err
				}
				sweep, err := s.flag()
				if err != nil {
					return nil, err
				}
				x, y, err := s.pair()
				if err != nil {
					return nil, err
				}
				p := at(x, y)
				for _, c := range arcCurves(cur, p, rx, ry, rotation, large, sweep) {
					add('C', c[:]...)
				}
				cur = p
			}
			last = upper
		}
		if upper == 'M' {
			last = 'L'
		}
	}
}

// quadControls returns the cubic curve's points for a quadratic curve
// from p0 through control c to p.
func quadControls(p0, c, p iconPoint) []iconPoint {
	return []iconPoint{
		{p0.x + 2.0/3*(c.x-p0.x), p0.y + 2.0/3*(c.y-p0.y)},
		{p.x + 2.0/3*(c.x-p.x), p.y + 2.0/3*(c.y-p.y)},
		p,
	}
}

// arcCurves turns an SVG elliptical arc from p0 to p into cubic curves of
// at most a quarter turn each, following the SVG specification's
// conversion from endpoint to centre parameters.
func arcCurves(p0, p iconPoint, rx, ry, rotation float64, large, sweep bool) [][3]iconPoint {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if p0 == p {
		return nil
	}
	if rx == 0 || ry == 0 {
		return [][3]iconPoint{{p0, p, p}}
	}
	phi := rotation * math.Pi / 180
	cos, sin := math.Cos(phi), math.Sin(phi)
	dx, dy := (p0.x-p.x)/2, (p0.y-p.y)/2
	x1 := cos*dx + sin*dy
	y1 := -sin*dx + cos*dy
	if lambda := x1*x1/(rx*rx) + y1*y1/(ry*ry); lambda > 1 {
		rx, ry = rx*math.Sqrt(lambda), ry*math.Sqrt(lambda)
	}
	num := rx*rx*ry*ry - rx*rx*y1*y1 - ry*ry*x1*x1
	den := rx*rx*y1*y1 + ry*ry*x1*x1
	factor := math.Sqrt(max(0, num/den))
	if large == sweep {
		factor = -factor
	}
	cx1, cy1 := factor*rx*y1/ry, -factor*ry*x1/rx
	cx := cos*cx1 - sin*cy1 + (p0.x+p.x)/2
	cy := sin*cx1 + cos*cy1 + (p0.y+p.y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		return math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
	}
	theta := angle(1, 0, (x1-cx1)/rx, (y1-cy1)/ry)
	delta := angle((x1-cx1)/rx, (y1-cy1)/ry, (-x1-cx1)/rx, (-y1-cy1)/ry)
	if !sweep && delta > 0 {
		delta -= 2 * math.Pi
	} else if sweep && delta < 0 {
		delta += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(delta)/(math.Pi/2) - 1e-9))
	n = max(1, n)
	step := delta / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	point := func(t float64) (iconPoint, iconPoint) {
		ex, ey := rx*math.Cos(t), ry*math.Sin(t)
		tx, ty := -rx*math.Sin(t), ry*math.Cos(t)
		at := iconPoint{cx + cos*ex - sin*ey, cy + sin*ex + cos*ey}
		tangent := iconPoint{cos*tx - sin*ty, sin*tx + cos*ty}
		return at, tangent
	}
	curves := make([][3]iconPoint, 0, n)
	from, fromTangent := point(theta)
	for i := range n {
		to, toTangent := point(theta + float64(i+1)*step)
		if i == n-1 {
			to = p
		}
		curves = append(curves, [3]iconPoint{
			{from.x + k*fromTangent.x, from.y + k*fromTangent.y},
			{to.x - k*toTangent.x, to.y - k*toTangent.y},
			to,
		})
		from, fromTangent = to, toTangent
	}
	return curves
}
