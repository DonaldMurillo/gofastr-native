// Package waveform draws an audio waveform with a playhead as a desktop
// Surface, and turns clicks and drags on it into seeks.
//
// A Wave folds a min/max summary to one column per logical pixel and keeps
// the columns until the width changes, so a moving playhead redraws without
// rescanning the summary.
package waveform

import (
	"image"
	"image/color"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/render/desktop"
)

// Summary is a min/max summary of a track in buckets of equal length,
// such as multitrack.Peaks. Range returns the extremes of buckets
// [from, to), scaled to [-1, 1].
type Summary interface {
	Len() int
	Range(from, to int) (lo, hi float32)
}

// Options configures one drawn waveform. Zero colors use defaults.
type Options struct {
	// Label names the waveform for accessibility.
	Label string
	// Position returns the playhead as a fraction of the track, 0 to 1. It
	// runs on every drawn frame, so it must be cheap. Nil draws no playhead.
	Position func() float64
	// Seek receives a fraction of the track, 0 to 1, when the waveform is
	// pressed or dragged. Nil makes the waveform display-only.
	Seek func(fraction float64)
	// Dim draws the wave in a muted color, for a track that is not heard.
	Dim bool

	Background, Wave, Played, Muted, Playhead color.Color
}

var (
	defaultBackground = color.RGBA{24, 29, 36, 255}
	defaultWave       = color.RGBA{86, 112, 138, 255}
	defaultPlayed     = color.RGBA{107, 219, 231, 255}
	defaultMuted      = color.RGBA{58, 66, 77, 255}
	defaultPlayhead   = color.RGBA{255, 255, 255, 255}
)

// Wave holds a summary and its columns at the last drawn width. Create one
// per track and reuse it across view rebuilds.
type Wave struct {
	summary Summary
	mu      sync.Mutex
	width   int
	columns [][2]float32
}

// New returns a Wave for s.
func New(s Summary) *Wave { return &Wave{summary: s} }

// Columns returns the min/max of each of width columns. The result is
// cached until the width changes and must not be modified.
func (w *Wave) Columns(width int) [][2]float32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if width == w.width && w.columns != nil {
		return w.columns
	}
	w.width = width
	w.columns = make([][2]float32, max(0, width))
	n := w.summary.Len()
	if n <= 0 {
		return w.columns
	}
	for x := range w.columns {
		from := x * n / width
		to := max(from+1, (x+1)*n/width)
		lo, hi := w.summary.Range(from, to)
		w.columns[x] = [2]float32{lo, hi}
	}
	return w.columns
}

// Node returns a keyed node that draws the wave.
func (w *Wave) Node(key string, o Options) desktop.Node {
	return desktop.Draw(key, w.Surface(o))
}

// Surface returns the wave's drawing and pointer handling, for use in a
// custom node.
func (w *Wave) Surface(o Options) desktop.Surface {
	background := pick(o.Background, defaultBackground)
	unplayed := pick(o.Wave, defaultWave)
	played := pick(o.Played, defaultPlayed)
	playhead := pick(o.Playhead, defaultPlayhead)
	if o.Dim {
		muted := pick(o.Muted, defaultMuted)
		unplayed, played = muted, muted
	}
	surface := desktop.Surface{Label: o.Label}
	surface.Paint = func(c desktop.Canvas) {
		bounds := c.Bounds()
		c.Fill(bounds, background)
		columns := w.Columns(bounds.Dx())
		head := -1
		if o.Position != nil {
			head = int(clamp(o.Position()) * float64(bounds.Dx()))
		}
		mid := float32(bounds.Dy()) / 2
		for x, column := range columns {
			top := int(mid - column[1]*mid)
			bottom := max(top+1, int(mid-column[0]*mid))
			ink := unplayed
			if x < head {
				ink = played
			}
			c.Fill(image.Rect(x, top, x+1, bottom), ink)
		}
		if head >= 0 {
			c.Fill(image.Rect(head-1, 0, head+1, bounds.Dy()), playhead)
		}
	}
	if o.Seek != nil {
		surface.Pointer = func(e desktop.PointerEvent) {
			if e.Phase != desktop.PointerUp && e.Size.X > 0 {
				o.Seek(clamp(float64(e.At.X) / float64(e.Size.X)))
			}
		}
	}
	return surface
}

func clamp(f float64) float64 {
	if f != f { // NaN
		return 0
	}
	return max(0, min(1, f))
}

func pick(c, fallback color.Color) color.Color {
	if c == nil {
		return fallback
	}
	return c
}
