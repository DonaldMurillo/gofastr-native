//go:build ignore

// gen draws the devices companion's app icon, icon.png: a phone in front
// of a tablet on a blue rounded square, in the 824-pixel shape macOS icons
// use on a 1024-pixel canvas. Run it from this directory:
//
//	go run gen.go
package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const size = 1024

// roundedRect is the signed distance from (x, y) to a rounded rectangle
// centred at (cx, cy) with half-sizes hw, hh and corner radius r: negative
// inside.
func roundedRect(x, y, cx, cy, hw, hh, r float64) float64 {
	qx, qy := math.Abs(x-cx)-hw+r, math.Abs(y-cy)-hh+r
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return outside + math.Min(math.Max(qx, qy), 0) - r
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// fill and stroke are a shape's coverage of the pixel at distance d.
func fill(d float64) float64          { return clamp(0.5 - d) }
func stroke(d, width float64) float64 { return clamp(0.5 - (math.Abs(d) - width/2)) }

type rgba struct{ r, g, b, a float64 }

func over(dst rgba, src rgba, coverage float64) rgba {
	a := src.a * coverage
	return rgba{
		r: src.r*a + dst.r*(1-a),
		g: src.g*a + dst.g*(1-a),
		b: src.b*a + dst.b*(1-a),
		a: a + dst.a*(1-a),
	}
}

func main() {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	top, bottom := rgba{0.25, 0.55, 0.98, 1}, rgba{0.11, 0.25, 0.66, 1}
	white := rgba{1, 1, 1, 1}
	tablet := rgba{0.80, 0.88, 1, 1}
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			// Sample at four points a pixel for smooth edges.
			var acc rgba
			for _, o := range [][2]float64{{0.25, 0.25}, {0.75, 0.25}, {0.25, 0.75}, {0.75, 0.75}} {
				x, y := float64(px)+o[0], float64(py)+o[1]
				c := rgba{}
				t := (y - 100) / 824
				bg := rgba{top.r + (bottom.r-top.r)*t, top.g + (bottom.g-top.g)*t, top.b + (bottom.b-top.b)*t, 1}
				c = over(c, bg, fill(roundedRect(x, y, 512, 512, 412, 412, 185)))
				// The tablet, behind and to the left.
				c = over(c, rgba{bg.r, bg.g, bg.b, 1}, fill(roundedRect(x, y, 430, 470, 170, 230, 40)))
				c = over(c, tablet, stroke(roundedRect(x, y, 430, 470, 170, 230, 40), 30))
				// The phone, in front: a gap in the background colour first,
				// so the tablet's outline stops short of it.
				c = over(c, bg, fill(roundedRect(x, y, 640, 590, 140, 250, 52)-22))
				c = over(c, white, stroke(roundedRect(x, y, 640, 590, 140, 250, 52), 34))
				// The phone's speaker slot.
				c = over(c, white, fill(roundedRect(x, y, 640, 395, 40, 9, 9)))
				acc.r += c.r / 4
				acc.g += c.g / 4
				acc.b += c.b / 4
				acc.a += c.a / 4
			}
			if acc.a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{
					R: uint8(math.Round(255 * acc.r / acc.a)), G: uint8(math.Round(255 * acc.g / acc.a)),
					B: uint8(math.Round(255 * acc.b / acc.a)), A: uint8(math.Round(255 * acc.a)),
				})
			}
		}
	}
	out, err := os.Create("icon.png")
	if err != nil {
		panic(err)
	}
	if err := png.Encode(out, img); err != nil {
		panic(err)
	}
	if err := out.Close(); err != nil {
		panic(err)
	}
}
