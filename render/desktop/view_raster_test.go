package desktop

import (
	"image"
	"image/color"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func rgbaAt(img *image.RGBA, x, y int) color.RGBA { return img.RGBAAt(x, y) }

func TestParseViewColor(t *testing.T) {
	c, ok := parseViewColor("#FF8000")
	if !ok || c.nrgba() != (color.NRGBA{255, 128, 0, 255}) {
		t.Fatalf("#FF8000 = %+v", c.nrgba())
	}
	c, ok = parseViewColor("#00000080")
	if !ok || c.nrgba().A != 128 {
		t.Fatalf("#00000080 = %+v", c.nrgba())
	}
	for _, bad := range []string{"", "FF8000", "#FF80", "#GG8000"} {
		if _, ok := parseViewColor(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestRasterViewBoxFillsRoundsAndBorders(t *testing.T) {
	red, _ := parseViewColor("#FF0000")
	green, _ := parseViewColor("#00FF00")
	img, margin := rasterViewBox(viewBoxSpec{w: 40, h: 20, radius: 8, fill: viewPaint{solid: red}, borderWidth: 2, border: viewPaint{solid: green}}, 2)
	if margin != 0 || img.Bounds().Dx() != 80 || img.Bounds().Dy() != 40 {
		t.Fatalf("bitmap %v, margin %v", img.Bounds(), margin)
	}
	if got := rgbaAt(img, 40, 20); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("center %+v", got)
	}
	if got := rgbaAt(img, 40, 1); got.G != 255 || got.R != 0 {
		t.Fatalf("top border %+v", got)
	}
	if got := rgbaAt(img, 0, 0); got.A != 0 {
		t.Fatalf("rounded corner %+v", got)
	}
}

func TestRasterViewGradients(t *testing.T) {
	black, white := nativeui.ColorStop{ColorHex: "#000000"}, nativeui.ColorStop{ColorHex: "#FFFFFF", Location: 1}
	linear := nativeui.LinearGradientFill(90, black, white)
	img, _ := rasterViewBox(viewBoxSpec{w: 100, h: 10, fill: viewPaintOfFill(linear)}, 1)
	left, right := rgbaAt(img, 2, 5), rgbaAt(img, 97, 5)
	if left.R > 20 || right.R < 235 {
		t.Fatalf("90 degrees runs left to right: left %+v, right %+v", left, right)
	}
	down := nativeui.LinearGradientFill(180, black, white)
	img, _ = rasterViewBox(viewBoxSpec{w: 10, h: 100, fill: viewPaintOfFill(down)}, 1)
	if top, bottom := rgbaAt(img, 5, 2), rgbaAt(img, 5, 97); top.R > 20 || bottom.R < 235 {
		t.Fatalf("180 degrees runs top to bottom: %+v %+v", top, bottom)
	}
	radial := nativeui.RadialGradientFill(nativeui.ColorStop{ColorHex: "#FFFFFF"}, nativeui.ColorStop{ColorHex: "#000000", Location: 1})
	img, _ = rasterViewBox(viewBoxSpec{w: 100, h: 100, fill: viewPaintOfFill(radial)}, 1)
	if center, corner := rgbaAt(img, 50, 50), rgbaAt(img, 1, 1); center.R < 240 || corner.R > 20 {
		t.Fatalf("radial: center %+v, corner %+v", center, corner)
	}
	if c := viewStopColor([]nativeui.ColorStop{{ColorHex: "#FFFFFF", Location: 1}, {ColorHex: "#000000"}}, 0.5); !viewNear(c.R, 0.5) {
		t.Fatalf("unsorted stops: %+v", c)
	}
}

func TestRasterViewShadowReachesOutsideTheBox(t *testing.T) {
	white, _ := parseViewColor("#FFFFFF")
	spec := viewBoxSpec{w: 20, h: 20, fill: viewPaint{solid: white}, shadow: &nativeui.ShadowStyle{ColorHex: "#000000", Radius: 4, Opacity: 0.8, DY: 3}}
	img, margin := rasterViewBox(spec, 1)
	if margin <= 0 {
		t.Fatal("a shadow left no margin")
	}
	m := int(margin)
	below := rgbaAt(img, m+10, m+22)
	above := rgbaAt(img, m+10, m-6)
	if below.A == 0 || below.A <= above.A {
		t.Fatalf("shadow below %+v, above %+v", below, above)
	}
	if got := rgbaAt(img, m+10, m+10); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("fill over the shadow %+v", got)
	}
}

func TestParseViewPathFlattensCommands(t *testing.T) {
	paths := parseViewPath("M 2 2 L 22 2 Q 22 22 2 22 Z M5,5 C 6 6 7 7 8 8 L 9 9 10 10")
	if len(paths) != 2 || !paths[0].closed || paths[1].closed {
		t.Fatalf("subpaths %+v", paths)
	}
	first := paths[0].points
	if first[0] != (viewPoint{2, 2}) || first[1] != (viewPoint{22, 2}) || first[len(first)-1] != (viewPoint{2, 22}) {
		t.Fatalf("first subpath %v", first)
	}
	if last := paths[1].points; last[len(last)-1] != (viewPoint{10, 10}) || last[len(last)-2] != (viewPoint{9, 9}) {
		t.Fatalf("an implicit line after L is lost: %v", last)
	}
	if got := parseViewPath("M1-2L3-4"); len(got) != 1 || got[0].points[1] != (viewPoint{3, -4}) {
		t.Fatalf("negative separators: %+v", got)
	}
}

func TestRasterViewVectorFillsAndStrokes(t *testing.T) {
	blue, _ := parseViewColor("#0000FF")
	filled := rasterViewVector(viewVectorSpec{path: "M 4 4 L 20 4 L 20 20 L 4 20 Z", color: blue, w: 24, h: 24}, 1)
	if got := rgbaAt(filled, 12, 12); got != (color.RGBA{0, 0, 255, 255}) {
		t.Fatalf("filled square center %+v", got)
	}
	if got := rgbaAt(filled, 1, 1); got.A != 0 {
		t.Fatalf("outside the square %+v", got)
	}
	stroked := rasterViewVector(viewVectorSpec{path: "M 4 12 L 20 12", color: blue, thickness: 2, w: 48, h: 48}, 1)
	if got := rgbaAt(stroked, 24, 24); got.B != 255 || got.A != 255 {
		t.Fatalf("stroke middle %+v", got)
	}
	if got := rgbaAt(stroked, 24, 30); got.A != 0 {
		t.Fatalf("beside the stroke %+v", got)
	}
	// Round caps reach past the ends.
	if got := rgbaAt(stroked, 7, 24); got.A == 0 {
		t.Fatalf("no round cap: %+v", got)
	}
	// A hole wound the other way stays empty; the outer ring is drawn.
	ring := rasterViewVector(viewVectorSpec{path: "M 2 2 L 22 2 L 22 22 L 2 22 Z M 8 8 L 8 16 L 16 16 L 16 8 Z", color: blue, w: 24, h: 24}, 1)
	if hole, solid := rgbaAt(ring, 12, 12), rgbaAt(ring, 4, 12); hole.A != 0 || solid.A != 255 {
		t.Fatalf("hole %+v, ring %+v", hole, solid)
	}
}

func TestViewAffineInvertsAndBounds(t *testing.T) {
	m := viewTranslate(-5, -5).then(viewRotate(90)).then(viewScale(2, 2)).then(viewTranslate(100, 50))
	p := m.apply(viewPoint{10, 0})
	inv, ok := m.invert()
	if !ok {
		t.Fatal("not invertible")
	}
	if back := inv.apply(p); !viewNear(back.X, 10) || !viewNear(back.Y, 0) {
		t.Fatalf("round trip %+v", back)
	}
	b := viewRotate(90).bounds(10, 20)
	if !viewNear(b.W, 20) || !viewNear(b.H, 10) {
		t.Fatalf("bounds %+v", b)
	}
}
