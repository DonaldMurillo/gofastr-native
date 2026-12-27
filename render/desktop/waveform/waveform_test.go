package waveform

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/desktop"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

type ramp struct {
	n     int
	calls int
}

func (r *ramp) Len() int { return r.n }

func (r *ramp) Range(from, to int) (float32, float32) {
	r.calls++
	v := float32(to) / float32(r.n)
	return -v, v
}

type fill struct {
	rect image.Rectangle
	ink  color.Color
}

type canvas struct {
	size  image.Point
	fills []fill
}

func (c *canvas) Bounds() image.Rectangle { return image.Rectangle{Max: c.size} }

func (c *canvas) Fill(r image.Rectangle, ink color.Color) {
	c.fills = append(c.fills, fill{r, ink})
}

func (c *canvas) Text(image.Point, string, color.Color) {}

func TestColumnsFoldAndCachePerWidth(t *testing.T) {
	summary := &ramp{n: 1000}
	w := New(summary)
	columns := w.Columns(100)
	if len(columns) != 100 || columns[99][1] != 1 || columns[0][1] != 0.01 {
		t.Fatalf("columns: %d, first %v, last %v", len(columns), columns[0], columns[99])
	}
	calls := summary.calls
	w.Columns(100)
	mustErrIf(t, summary.calls != calls, "same width rescanned the summary")
	if wide := w.Columns(3000); len(wide) != 3000 || wide[2999][1] != 1 {
		t.Fatal("wider than the summary")
	}
}

func TestPaintDrawsPlayedPartAndPlayhead(t *testing.T) {
	position := 0.25
	w := New(&ramp{n: 400})
	surface := w.Surface(Options{Position: func() float64 { return position }})
	c := &canvas{size: image.Pt(200, 50)}
	surface.Paint(c)
	mustErrIf(t, len(c.fills) != 202, "%d fills", len(c.fills))
	mustErrIf(t, c.fills[1+10].ink != defaultPlayed || c.fills[1+60].ink != defaultWave, "played and unplayed columns use the wrong colors")
	head := c.fills[201]
	mustErrIf(t, head.ink != defaultPlayhead || head.rect.Min.X != 49 || head.rect.Dy() != 50, "playhead %+v", head)
	last := c.fills[200].rect
	mustErrIf(t, last.Min.Y != 0 || last.Max.Y != 50, "last column %v", last)
	c.fills = nil
	w.Surface(Options{Dim: true}).Paint(c)
	mustErrIf(t, len(c.fills) != 201 || c.fills[5].ink != defaultMuted, "dimmed wave without playhead")
}

func TestPressAndDragSeek(t *testing.T) {
	var seeks []float64
	surface := New(&ramp{n: 10}).Surface(Options{Seek: func(f float64) { seeks = append(seeks, f) }})
	size := image.Pt(200, 40)
	surface.Pointer(desktop.PointerEvent{Phase: desktop.PointerDown, At: image.Pt(50, 5), Size: size})
	surface.Pointer(desktop.PointerEvent{Phase: desktop.PointerDrag, At: image.Pt(-30, 5), Size: size})
	surface.Pointer(desktop.PointerEvent{Phase: desktop.PointerDrag, At: image.Pt(500, 5), Size: size})
	surface.Pointer(desktop.PointerEvent{Phase: desktop.PointerUp, At: image.Pt(100, 5), Size: size})
	mustErrIf(t, len(seeks) != 3 || seeks[0] != 0.25 || seeks[1] != 0 || seeks[2] != 1, "seeks %v", seeks)
	mustErrIf(t, New(&ramp{n: 10}).Surface(Options{}).Pointer != nil, "a waveform without Seek takes pointer input")
}

type strict []float32

func (s strict) Len() int { return len(s) }

func (s strict) Range(from, to int) (lo, hi float32) {
	if from < 0 || to > len(s) || from >= to {
		panic("span outside the summary")
	}
	for _, v := range s[from:to] {
		lo, hi = min(lo, -v), max(hi, v)
	}
	return lo, hi
}

func TestColumnsOfAnEmptySummary(t *testing.T) {
	columns := New(strict{}).Columns(50)
	if len(columns) != 50 || columns[0] != [2]float32{} {
		t.Fatalf("columns %v", columns[:1])
	}
}

func TestEachWideColumnCoversItsBucket(t *testing.T) {
	summary := strict{0.1, 0.2, 0.3, 0.4}
	columns := New(summary).Columns(10)
	for x, column := range columns {
		if want := summary[x*4/10]; column[1] != want {
			t.Fatalf("column %d = %v, want bucket %d (%v)", x, column, x*4/10, want)
		}
	}
}

func TestOddInputsDoNotSeekOrDrawOutside(t *testing.T) {
	mustErrIf(t, clamp(math.NaN()) != 0, "NaN not clamped")
	called := false
	surface := New(strict{1}).Surface(Options{Seek: func(float64) { called = true }})
	surface.Pointer(desktop.PointerEvent{Phase: desktop.PointerDown, At: image.Pt(5, 5)})
	mustErrIf(t, called, "a zero-size surface seeked")
}
