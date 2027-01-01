package harpview

// Rect is measured in Android dp or UIKit points.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Deck is shared by drawing, hit testing and accessibility on both phones.
// The instrument calculates it once per resize, never during a strum.
type Deck struct {
	Controls  map[string]Rect `json:"controls"`
	Grid      Rect            `json:"grid"`
	Plate     Rect            `json:"plate"`
	Pattern   Rect            `json:"pattern"`
	Tempo     Rect            `json:"tempo"`
	Beats     Rect            `json:"beats"`
	Chord     Rect            `json:"chord"`
	Transpose bool            `json:"transpose"`
}

// Arrange keeps the bar on one line only when there is space for the
// buttons, pattern, tempo, beat lights and a readable chord name.
func Arrange(width, height float64) Deck {
	d := Deck{Controls: make(map[string]Rect)}
	if width <= 0 || height <= 0 {
		return d
	}
	pad := min(10, width/40, height/30)
	inner := width - 2*pad
	gap := pad
	two := inner < 760
	y := pad
	row := min(48, height/4.5)
	x := pad
	take := func(w float64) Rect {
		r := Rect{x, y, w, row}
		x += w
		return r
	}
	button := func(id string, w float64) { d.Controls[id] = take(w) }
	// On a compact phone, give the chord and pattern the space left
	// after the controls. Keep the hit areas separate in split views.
	key := min(48, inner/6)
	button("toggle", min(92, inner/4))
	x += gap
	button("pattern-", key)
	pattern := 124.0
	if two {
		pattern = width - pad - x - key - gap - min(64, inner/7)
	}
	d.Pattern = take(pattern)
	button("pattern+", key)
	x += gap
	if two {
		d.Beats = take(width - pad - x)
		x = pad
		y += row + 6
	}
	button("tempo-", key)
	d.Tempo = take(min(76, inner/4))
	button("tempo+", key)
	x += gap
	button("latch", min(84, inner/4))
	x += gap
	if !two {
		d.Beats = take(76)
		x += gap
	}
	d.Chord = take(width - pad - x)
	top := y + row + gap
	h := max(0, height-top-pad)
	plate := min(inner*0.4, max(96, inner*0.3))
	d.Plate = Rect{width - pad - plate, top, plate, h}
	d.Grid = Rect{pad, top, inner - plate - gap, h}
	// Put nine roots along the longer axis of the playable area.
	d.Transpose = h > d.Grid.W
	return d
}
