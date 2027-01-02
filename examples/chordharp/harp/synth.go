package harp

import (
	"math"
	"sync"
	"sync/atomic"
)

// Params are the engine's mix and rhythm settings.
type Params struct {
	Master, Chord, Harp, Rhythm float64 // 0 to 1
	Sustain                     float64 // harp decay to -60 dB, seconds
	Tempo                       float64 // beats per minute
	Pattern                     int
	Playing                     bool // rhythm running
}

// Engine is the synthesizer: a sustained chord pad, harp plucks for the
// strumplate, and a drum machine with bass and chord accompaniment. All
// methods are safe from any goroutine; Render runs on the audio thread.
type Engine struct {
	mu   sync.Mutex
	rate float64
	p    Params

	chord Chord
	held  bool

	pads    []*padVoice
	plucks  []*pluck
	hits    []*hit
	pending []scheduled
	clock   int64

	stepPos float64 // samples into the current step
	step    int
	noise   uint32

	shownStep atomic.Int32 // step being played, -1 when stopped
}

type padVoice struct {
	freq, phase, vib float64
	env              float64
	on               bool
}

type pluck struct {
	freq, phase, phase2 float64
	amp, decay          float64
	bright, brightDecay float64
	age                 int
}

type hitKind uint8

const (
	hitKick hitKind = iota
	hitSnare
	hitHat
	hitRide
	hitRim
	hitBass
	hitComp
)

const (
	sinTableBits = 12
	sinTableSize = 1 << sinTableBits
	sinTableMask = sinTableSize - 1
)

var sinTable [sinTableSize + 1]float64

func init() {
	for i := 0; i <= sinTableSize; i++ {
		sinTable[i] = math.Sin(2 * math.Pi * float64(i) / sinTableSize)
	}
}

// fastSin evaluates sin(2*pi*phase) for non-negative phase in cycles using
// linear interpolation over sinTable.
func fastSin(phase float64) float64 {
	scaled := phase * sinTableSize
	idx := int(scaled)
	frac := scaled - float64(idx)
	i := idx & sinTableMask
	return sinTable[i] + frac*(sinTable[i+1]-sinTable[i])
}

// fastTanh evaluates a [5/6] Padé rational approximation of tanh(x), bounded
// strictly to [-1, 1].
func fastTanh(x float64) float64 {
	if x <= -5 {
		return -1
	}
	if x >= 5 {
		return 1
	}
	x2 := x * x
	x4 := x2 * x2
	return x * (10395 + 1260*x2 + 21*x4) / (10395 + 4725*x2 + 210*x4 + x4*x2)
}

type hit struct {
	kind      hitKind
	gain      float64
	freqs     []float64
	phase     []float64
	t         int
	last      float64 // previous noise sample for high-pass, or fixed-oscillator phase
	env       float64
	envDecay  float64
	env2      float64 // pitch envelope (kick) or tone envelope (snare)
	env2Decay float64
	phaseStep float64 // per-sample cycle step for snare tone / rim
	invAttack float64 // 1 / (attackSeconds * rate) for bass / comp
}

type scheduled struct {
	at   int64
	note int
}

const maxPlucks = 32

// NewEngine returns an engine that renders at rate samples per second.
func NewEngine(rate float64) *Engine {
	e := &Engine{rate: rate, noise: 0x9e3779b9}
	e.p = Params{Master: 0.8, Chord: 0.5, Harp: 0.8, Rhythm: 0.6, Sustain: 1.5, Tempo: 112}
	e.shownStep.Store(-1)
	return e
}

// Set replaces the parameters. Starting the rhythm begins at the top of
// the bar.
func (e *Engine) Set(p Params) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p.Pattern = min(max(p.Pattern, 0), len(Patterns)-1)
	if p.Playing && (!e.p.Playing || p.Pattern != e.p.Pattern) {
		e.step, e.stepPos = 0, 0
		e.playStep(Patterns[p.Pattern], 0, p)
	}
	if !p.Playing {
		e.shownStep.Store(-1)
	}
	e.p = p
	e.updatePads()
}

// Restart takes a running rhythm back to the top of the bar.
func (e *Engine) Restart() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.p.Playing {
		e.step, e.stepPos = 0, 0
		e.playStep(Patterns[e.p.Pattern], 0, e.p)
	}
}

// SetChord changes the held chord. held false releases it: the pad fades
// out and the accompaniment plays drums only.
func (e *Engine) SetChord(c Chord, held bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c == e.chord && held == e.held {
		return
	}
	e.chord, e.held = c, held
	for _, v := range e.pads {
		v.on = false
	}
	e.updatePads()
}

// updatePads starts pad voices for the held chord while the rhythm is
// stopped. With the rhythm running the accompaniment plays the chord.
func (e *Engine) updatePads() {
	want := e.held && !e.p.Playing
	active := false
	for _, v := range e.pads {
		if v.on {
			active = true
			if !want {
				v.on = false
			}
		}
	}
	if want && !active {
		for _, n := range PadNotes(e.chord) {
			e.pads = append(e.pads, &padVoice{freq: midiFreq(n), on: true})
		}
	}
}

// Pluck plays a harp note after delay seconds.
func (e *Engine) Pluck(note int, delay float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending = append(e.pending, scheduled{at: e.clock + int64(delay*e.rate), note: note})
}

// Params returns the current parameters.
func (e *Engine) Params() Params {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.p
}

// Clock returns how many samples the engine has rendered.
func (e *Engine) Clock() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.clock
}

// Step returns the rhythm step being played, or -1 when it is stopped.
func (e *Engine) Step() int { return int(e.shownStep.Load()) }

// Voices returns how many harp notes are sounding or scheduled.
func (e *Engine) Voices() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.plucks) + len(e.pending)
}

func midiFreq(n int) float64 { return 440 * math.Pow(2, float64(n-69)/12) }

func (e *Engine) startPluck(note int) {
	if len(e.plucks) >= maxPlucks {
		e.plucks = e.plucks[1:]
	}
	decay := math.Pow(0.001, 1/(max(e.p.Sustain, 0.05)*e.rate))
	e.plucks = append(e.plucks, &pluck{
		freq: midiFreq(note), amp: 1, decay: decay,
		bright: 1, brightDecay: math.Pow(0.001, 1/(0.25*e.rate)),
	})
}

func (e *Engine) rand() float64 {
	e.noise ^= e.noise << 13
	e.noise ^= e.noise >> 17
	e.noise ^= e.noise << 5
	return float64(e.noise)/float64(math.MaxUint32)*2 - 1
}

func level(c byte) float64 {
	switch c {
	case 'x':
		return 1
	case 'o':
		return 0.45
	}
	return 0
}

func at(track string, i int) byte {
	if i < len(track) {
		return track[i]
	}
	return '.'
}

// playStep starts the hits of one step.
func (e *Engine) playStep(pat Pattern, i int, p Params) {
	e.shownStep.Store(int32(i))
	dt := 1 / e.rate
	add := func(kind hitKind, gain float64, freqs ...float64) {
		if gain <= 0 {
			return
		}
		h := &hit{kind: kind, gain: gain, freqs: freqs, phase: make([]float64, len(freqs)), env: 1, env2: 1}
		switch kind {
		case hitKick:
			h.envDecay = math.Exp(-dt / 0.2)
			h.env2Decay = math.Exp(-dt / 0.035)
		case hitSnare:
			h.envDecay = math.Exp(-dt / 0.08)
			h.env2Decay = math.Exp(-dt / 0.04)
			h.phaseStep = 185 * dt
		case hitHat:
			h.envDecay = math.Exp(-dt / 0.018)
		case hitRide:
			h.envDecay = math.Exp(-dt / 0.2)
		case hitRim:
			h.envDecay = math.Exp(-dt / 0.012)
			h.phaseStep = 1750 * dt
		case hitBass:
			h.envDecay = math.Exp(-dt / 0.45)
			h.invAttack = dt / 0.004
		case hitComp:
			h.envDecay = math.Exp(-dt / 0.16)
			h.invAttack = dt / 0.005
		}
		e.hits = append(e.hits, h)
	}
	add(hitKick, level(at(pat.Kick, i)))
	add(hitSnare, level(at(pat.Snare, i)))
	add(hitHat, level(at(pat.Hat, i)))
	add(hitRide, level(at(pat.Ride, i)))
	add(hitRim, level(at(pat.Rim, i)))
	if !e.held {
		return
	}
	if d := at(pat.Bass, i); d != '.' {
		add(hitBass, 1, midiFreq(BassNote(e.chord, d)))
	}
	if g := level(at(pat.Comp, i)); g > 0 {
		notes := PadNotes(e.chord)
		freqs := make([]float64, len(notes))
		for k, n := range notes {
			freqs[k] = midiFreq(n + 12)
		}
		add(hitComp, g, freqs...)
	}
}

// Render fills out with mono samples in [-1, 1].
func (e *Engine) Render(out []float32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(out) == 0 {
		return
	}
	dt := 1 / e.rate
	attack := 1 - math.Exp(-dt/0.04)
	release := 1 - math.Exp(-dt/0.25)
	vibStep := 5.2 * dt
	invPluckAttack := 1 / (0.002 * e.rate)
	playing := e.p.Playing
	var pat Pattern
	var perStep float64
	if playing {
		pat = Patterns[e.p.Pattern]
		perStep = e.rate * 60 / max(e.p.Tempo, 20) / float64(pat.PerBeat)
	}
	padScale := 0.12 * e.p.Chord
	accompScale := 0.16 * e.p.Chord
	harpScale := 0.14 * e.p.Harp
	drumScale := 0.5 * e.p.Rhythm
	master := e.p.Master

	for s := range out {
		e.clock++
		if len(e.pending) > 0 {
			kept := e.pending[:0]
			for _, ev := range e.pending {
				if ev.at <= e.clock {
					e.startPluck(ev.note)
				} else {
					kept = append(kept, ev)
				}
			}
			e.pending = kept
		}
		if playing {
			e.stepPos++
			if e.stepPos >= perStep {
				e.stepPos -= perStep
				e.step = (e.step + 1) % pat.Steps
				e.playStep(pat, e.step, e.p)
			}
		}

		var pad float64
		for _, v := range e.pads {
			target := 0.0
			coef := release
			if v.on {
				target, coef = 1, attack
			}
			v.env += (target - v.env) * coef
			v.vib += vibStep
			if v.vib >= 1 {
				v.vib -= 1
			}
			f := v.freq * (1 + 0.0025*fastSin(v.vib))
			v.phase += f * dt
			if v.phase >= 1 {
				v.phase -= 1
			}
			ph := v.phase
			pad += v.env * (fastSin(ph) + 0.35*fastSin(2*ph) + 0.18*fastSin(3*ph) + 0.08*fastSin(5*ph))
		}

		var harp float64
		for _, v := range e.plucks {
			on := min(float64(v.age)*invPluckAttack, 1)
			v.age++
			step := v.freq * dt
			v.phase += step
			v.phase2 += step * 1.004
			if v.phase >= 1 {
				v.phase -= 1
			}
			if v.phase2 >= 1 {
				v.phase2 -= 1
			}
			ph := v.phase
			tone := fastSin(ph) + 0.4*fastSin(v.phase2) +
				v.bright*(0.5*fastSin(2*ph)+0.3*fastSin(3*ph)+0.15*fastSin(4*ph))
			harp += on * v.amp * tone
			v.amp *= v.decay
			v.bright *= v.brightDecay
		}

		var drums, accomp float64
		for _, h := range e.hits {
			d, a := e.voice(h, dt)
			drums += d
			accomp += a
			h.t++
		}

		mix := padScale*pad + accompScale*accomp + harpScale*harp + drumScale*drums
		out[s] = float32(fastTanh(mix * master))
	}

	if len(e.pads) > 0 {
		kept := e.pads[:0]
		for _, v := range e.pads {
			if v.on || v.env > 1e-4 {
				kept = append(kept, v)
			}
		}
		e.pads = kept
	}
	if len(e.plucks) > 0 {
		kept := e.plucks[:0]
		for _, v := range e.plucks {
			if v.amp > 1e-4 {
				kept = append(kept, v)
			}
		}
		e.plucks = kept
	}
	if len(e.hits) > 0 {
		kept := e.hits[:0]
		for _, h := range e.hits {
			if h.env > 1e-4 && float64(h.t) < h.life()*e.rate {
				kept = append(kept, h)
			}
		}
		e.hits = kept
	}
}

// life is how long a hit sounds, in seconds, before it is dropped: long
// enough that its envelope is below -45 dB.
func (h *hit) life() float64 {
	if h.kind == hitBass {
		return 2.5
	}
	return 1.2
}

// voice renders one sample of a hit, split into drums and accompaniment.
func (e *Engine) voice(h *hit, dt float64) (drums, accomp float64) {
	switch h.kind {
	case hitKick:
		f := 48 + 110*h.env2
		h.last += f * dt
		if h.last >= 1 {
			h.last -= 1
		}
		out := h.gain * fastSin(h.last) * h.env
		h.env *= h.envDecay
		h.env2 *= h.env2Decay
		return out, 0
	case hitSnare:
		tone := fastSin(h.last) * h.env2
		h.last += h.phaseStep
		if h.last >= 1 {
			h.last -= 1
		}
		out := h.gain * (0.55*e.rand()*h.env + 0.35*tone)
		h.env *= h.envDecay
		h.env2 *= h.env2Decay
		return out, 0
	case hitHat, hitRide:
		n := e.rand()
		hp := n - h.last
		h.last = n
		gain := 0.22
		if h.kind == hitRide {
			gain = 0.13
		}
		out := h.gain * gain * hp * h.env
		h.env *= h.envDecay
		return out, 0
	case hitRim:
		out := h.gain * 0.35 * fastSin(h.last) * h.env
		h.last += h.phaseStep
		if h.last >= 1 {
			h.last -= 1
		}
		h.env *= h.envDecay
		return out, 0
	case hitBass:
		h.phase[0] += h.freqs[0] * dt
		if h.phase[0] >= 1 {
			h.phase[0] -= 1
		}
		on := min(float64(h.t)*h.invAttack, 1)
		ph := h.phase[0]
		out := h.gain * on * 1.3 * (fastSin(ph) + 0.3*fastSin(2*ph)) * h.env
		h.env *= h.envDecay
		return 0, out
	case hitComp:
		var sum float64
		for i, f := range h.freqs {
			h.phase[i] += f * dt
			if h.phase[i] >= 1 {
				h.phase[i] -= 1
			}
			ph := h.phase[i]
			sum += fastSin(ph) + 0.3*fastSin(2*ph) + 0.12*fastSin(3*ph)
		}
		on := min(float64(h.t)*h.invAttack, 1)
		out := h.gain * on * 0.55 * sum * h.env
		h.env *= h.envDecay
		return 0, out
	}
	return 0, 0
}
