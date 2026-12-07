//go:build darwin || windows

// Command playstems plays WAV stems in sync in a small window, to check
// sound output on real hardware without the desktop renderer.
//
//	playstems vocals.wav drums.wav bass.wav other.wav
//
// Space plays or pauses. Left and Right seek 5 s, Home returns to the
// start, and a click seeks to that point of the window's width. Keys 1-9
// mute a track; with Shift they solo it. Minus and Equals lower and raise
// the gain of the last track you muted or soloed by 0.1.
//
// -check 3s plays every track muted for three seconds, prints how far the
// playhead moved against the wall clock, and exits. It checks the device
// and the playhead clock without making a sound.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/inpututil"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack/ebitenout"
)

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: playstems track.wav [track.wav ...]")
	}
	check := flag.Duration("check", 0, "play muted for this long, report the playhead, and exit")
	flag.Parse()
	if err := run(flag.Args(), *check); err != nil {
		log.Fatal(err)
	}
}

func run(paths []string, check time.Duration) error {
	if len(paths) == 0 || len(paths) > 9 {
		flag.Usage()
		return errors.New("give one to nine WAV files")
	}
	var tracks []*multitrack.Track
	for _, path := range paths {
		track, err := multitrack.LoadWAV(path)
		if err != nil {
			return err
		}
		tracks = append(tracks, track)
	}
	mixer, err := multitrack.New(tracks...)
	if err != nil {
		return err
	}
	out, err := ebitenout.Open(mixer)
	if err != nil {
		return err
	}
	defer out.Close()
	ebiten.SetWindowTitle("playstems")
	ebiten.SetWindowSize(640, 80+20*len(tracks))
	p := &player{mixer: mixer}
	if check > 0 {
		for i := range mixer.Tracks() {
			mixer.SetMute(i, true)
		}
		mixer.Play()
		p.checkUntil = time.Now().Add(check)
		p.checkStart = time.Now()
	}
	return ebiten.RunGame(p)
}

type player struct {
	mixer      *multitrack.Mixer
	selected   int
	checkStart time.Time
	checkUntil time.Time
	started    time.Time // when the playhead first moved, in check mode
	startFrame int64
}

func (p *player) Update() error {
	m := p.mixer
	if !p.checkUntil.IsZero() {
		return p.check()
	}
	second := int64(m.SampleRate())
	switch {
	case inpututil.IsKeyJustPressed(ebiten.KeySpace):
		if m.Playing() {
			m.Pause()
		} else {
			m.Play()
		}
	case inpututil.IsKeyJustPressed(ebiten.KeyArrowLeft):
		m.SetPosition(m.Position() - 5*second)
	case inpututil.IsKeyJustPressed(ebiten.KeyArrowRight):
		m.SetPosition(m.Position() + 5*second)
	case inpututil.IsKeyJustPressed(ebiten.KeyHome):
		m.SetPosition(0)
	case inpututil.IsKeyJustPressed(ebiten.KeyMinus):
		m.SetGain(p.selected, m.Gain(p.selected)-0.1)
	case inpututil.IsKeyJustPressed(ebiten.KeyEqual):
		m.SetGain(p.selected, m.Gain(p.selected)+0.1)
	case inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft):
		x, _ := ebiten.CursorPosition()
		width, _ := ebiten.WindowSize()
		m.SetPosition(m.Frames() * int64(x) / int64(max(1, width)))
	}
	shift := ebiten.IsKeyPressed(ebiten.KeyShift)
	for i := range m.Tracks() {
		if inpututil.IsKeyJustPressed(ebiten.KeyDigit1 + ebiten.Key(i)) {
			p.selected = i
			if shift {
				m.SetSolo(i, !m.Soloed(i))
			} else {
				m.SetMute(i, !m.Muted(i))
			}
		}
	}
	return nil
}

// check measures playhead speed from its first movement, since the device
// opens on the game loop's first update.
func (p *player) check() error {
	m, now := p.mixer, time.Now()
	if p.started.IsZero() {
		if position := m.Position(); position > 0 {
			p.started, p.startFrame = now, position
			fmt.Printf("device started %v after launch\n", now.Sub(p.checkStart).Round(time.Millisecond))
		}
	}
	if now.Before(p.checkUntil) {
		return nil
	}
	if p.started.IsZero() {
		return errors.New("the playhead never moved: no sound device output")
	}
	wall := now.Sub(p.started)
	heard := time.Duration(m.Position()-p.startFrame) * time.Second / time.Duration(m.SampleRate())
	fmt.Printf("playhead moved %v in %v of wall time (drift %v)\n", heard.Round(time.Millisecond), wall.Round(time.Millisecond), (heard - wall).Round(time.Millisecond))
	return ebiten.Termination
}

func (p *player) Draw(screen *ebiten.Image) {
	m := p.mixer
	rate := time.Duration(m.SampleRate())
	state := "paused"
	if m.Playing() {
		state = "playing"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %v / %v\n\n", state,
		(time.Duration(m.Position()) * time.Second / rate).Truncate(100*time.Millisecond),
		(time.Duration(m.Frames()) * time.Second / rate).Truncate(time.Second))
	for i := range m.Tracks() {
		flags := ""
		if m.Muted(i) {
			flags += " MUTE"
		}
		if m.Soloed(i) {
			flags += " SOLO"
		}
		if !m.Audible(i) {
			flags += " (silent)"
		}
		fmt.Fprintf(&b, "%d %-40.40s gain %.2f%s\n", i+1, m.Track(i).Name, m.Gain(i), flags)
	}
	ebitenutil.DebugPrint(screen, b.String())
}

func (p *player) Layout(width, height int) (int, int) { return width, height }
