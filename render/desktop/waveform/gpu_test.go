//go:build windows || darwin || linux

package waveform

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/hajimehoshi/ebiten/v2"

	"github.com/DonaldMurillo/gofastr-native/render/desktop"
)

func TestMain(m *testing.M) {
	// RunGame must run on the main thread and opens a visible window, so
	// the frame-time check is opt-in.
	if os.Getenv("GOFASTR_DESKTOP_GPU_TEST") == "1" {
		if err := measureEightWaves(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

// noise is a summary with a louder and quieter envelope, about the size of
// a five-minute track at 256 frames per bucket.
type noise struct{ n int }

func (s noise) Len() int { return s.n }
func (s noise) Range(from, to int) (float32, float32) {
	v := float32(0.2 + 0.7*math.Abs(math.Sin(float64(to)/900)))
	return -v, v
}

// measureEightWaves animates eight waveforms with a moving playhead for
// 300 frames and fails if the 99th percentile of Update+Draw CPU time
// exceeds 8 ms.
func measureEightWaves() error {
	const frames = 300
	waves := make([]*Wave, 8)
	for i := range waves {
		waves[i] = New(noise{n: 55_000})
	}
	start := time.Now()
	position := func() float64 { return math.Mod(time.Since(start).Seconds()/20, 1) }
	view := func() desktop.View {
		rows := make([]desktop.Node, len(waves))
		for i, w := range waves {
			rows[i] = w.Node(fmt.Sprintf("wave-%d", i), Options{Position: position, Seek: func(float64) {}})
		}
		return desktop.View{Title: "Waveform frame time", Animate: true, Content: desktop.VStack(4, rows...).Padding(8)}
	}
	var work, gaps []time.Duration
	var last time.Time
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := desktop.RunInstrumented(ctx, view, nil, desktop.InstrumentOptions{}, func(t desktop.FrameTiming, _ *ebiten.Image) bool {
		if t.Frame < 10 { // skip startup and the first column fold
			last = t.DrawEnd
			return false
		}
		work = append(work, t.UpdateDuration()+t.DrawDuration())
		gaps = append(gaps, t.DrawEnd.Sub(last))
		last = t.DrawEnd
		return len(work) >= frames
	})
	if err != nil {
		return err
	}
	if len(work) < frames {
		return fmt.Errorf("drew %d animated frames in 30 s, want %d", len(work), frames)
	}
	slices.Sort(work)
	slices.Sort(gaps)
	p := func(d []time.Duration, q float64) time.Duration { return d[int(q*float64(len(d)-1))] }
	fmt.Printf("8 waveforms, %d frames: Update+Draw p50 %v p99 %v; frame interval p50 %v p95 %v\n",
		len(work), p(work, 0.5), p(work, 0.99), p(gaps, 0.5), p(gaps, 0.95))
	if p(work, 0.99) > 8*time.Millisecond {
		return fmt.Errorf("Update+Draw p99 %v exceeds 8 ms", p(work, 0.99))
	}
	return nil
}
