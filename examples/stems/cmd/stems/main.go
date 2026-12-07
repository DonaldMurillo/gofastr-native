// Command stems plays WAV stems of one recording in sync in a desktop
// window: a waveform per track with a shared playhead, mute and solo
// toggles, a gain slider, and click or drag on any waveform to seek. It
// exercises device/audio/multitrack and the desktop renderer together.
//
//	stems vocals.wav drums.wav bass.wav other.wav
//
// -muted starts playing with every track muted, to watch the playhead
// without sound. Sound output and the window need macOS or Windows.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack"
	"github.com/DonaldMurillo/gofastr-native/device/audio/multitrack/ebitenout"
	"github.com/DonaldMurillo/gofastr-native/render/desktop"
	"github.com/DonaldMurillo/gofastr-native/render/desktop/waveform"
)

func main() {
	muted := flag.Bool("muted", false, "start playing with every track muted")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: stems [-muted] track.wav [track.wav ...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(flag.Args(), *muted); err != nil {
		log.Fatal(err)
	}
}

func run(paths []string, muted bool) error {
	if len(paths) == 0 {
		flag.Usage()
		return errors.New("give at least one WAV file")
	}
	player, err := load(paths)
	if err != nil {
		return err
	}
	out, err := ebitenout.Open(player.mixer)
	if err != nil {
		return err
	}
	defer out.Close()
	if muted {
		for i := range player.mixer.Tracks() {
			player.mixer.SetMute(i, true)
		}
		player.mixer.Play()
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	updates := make(chan struct{}, 1)
	go player.tick(ctx, updates, time.Second/5)
	// The desktop renderer must run on the main goroutine on macOS.
	return desktop.Run(ctx, player.view, updates)
}

type player struct {
	mixer *multitrack.Mixer
	waves []*waveform.Wave
}

func load(paths []string) (*player, error) {
	var tracks []*multitrack.Track
	var waves []*waveform.Wave
	for _, path := range paths {
		track, err := multitrack.LoadWAV(path)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, track)
		waves = append(waves, waveform.New(multitrack.NewPeaks(track, 0)))
	}
	mixer, err := multitrack.New(tracks...)
	if err != nil {
		return nil, err
	}
	return &player{mixer: mixer, waves: waves}, nil
}

// tick refreshes the time readout while playing, and once more when
// playback stops, so the view stops animating when it reaches the end on
// its own. Input rebuilds the view while paused.
func (p *player) tick(ctx context.Context, updates chan<- struct{}, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var t ticks
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !t.update(p.mixer.Playing()) {
				continue
			}
			select {
			case updates <- struct{}{}:
			default:
			}
		}
	}
}

// ticks decides which ticks refresh the view.
type ticks struct{ was bool }

// update reports whether a tick refreshes the view: every tick while
// playing, and the first after playback stops.
func (t *ticks) update(playing bool) bool {
	send := playing || t.was
	t.was = playing
	return send
}

func (p *player) fraction() float64 {
	return float64(p.mixer.Position()) / float64(max(1, p.mixer.Frames()))
}

func (p *player) seek(fraction float64) {
	p.mixer.SetPosition(int64(fraction * float64(p.mixer.Frames())))
}

// clock formats frames as minutes and seconds to a tenth.
func (p *player) clock(frames int64) string {
	d := time.Duration(frames) * time.Second / time.Duration(p.mixer.SampleRate())
	d = d.Round(time.Second / 10)
	return fmt.Sprintf("%d:%04.1f", int(d.Minutes()), (d % time.Minute).Seconds())
}

func (p *player) view() desktop.View {
	m := p.mixer
	label := "Play"
	if m.Playing() {
		label = "Pause"
	}
	transport := desktop.HStack(8,
		desktop.PushButton("play", desktop.Button{Label: label, Press: func() {
			if m.Playing() {
				m.Pause()
			} else {
				m.Play()
			}
		}}).Width(100),
		desktop.PushButton("back", desktop.Button{Label: "Back 10 s", Press: func() {
			m.SetPosition(m.Position() - 10*int64(m.SampleRate()))
		}}).Width(110),
		desktop.Text(p.clock(m.Position())+" / "+p.clock(m.Frames())),
	).Height(36)
	rows := []desktop.Node{transport}
	for i := range m.Tracks() {
		rows = append(rows, p.row(i))
	}
	return desktop.View{
		Title:   "Stems",
		Animate: m.Playing(),
		Content: desktop.VStack(8, rows...).Padding(12),
	}
}

func (p *player) row(i int) desktop.Node {
	m := p.mixer
	key := fmt.Sprintf("track-%d-", i)
	controls := desktop.VStack(2,
		desktop.Text(m.Track(i).Name),
		desktop.HStack(8,
			desktop.Checkbox(key+"mute", desktop.Toggle{Label: "Mute", Checked: m.Muted(i), Change: func(v bool) { m.SetMute(i, v) }}).Width(80),
			desktop.Checkbox(key+"solo", desktop.Toggle{Label: "Solo", Checked: m.Soloed(i), Change: func(v bool) { m.SetSolo(i, v) }}).Width(80),
		).Height(30),
		desktop.Slider(key+"gain", desktop.Range{
			Label: "Gain", Value: m.Gain(i), Max: 2, Step: 0.05,
			Change: func(v float64) { m.SetGain(i, v) },
		}),
	).Width(240)
	wave := p.waves[i].Node(key+"wave", waveform.Options{
		Label:    m.Track(i).Name + " waveform",
		Position: p.fraction,
		Seek:     p.seek,
		Dim:      !m.Audible(i),
	})
	return desktop.HStack(12, controls, wave).Height(96)
}
