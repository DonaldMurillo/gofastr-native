package voice_test

import (
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
)

// stuckSpeaker has a speaker that does not answer until release is closed.
type stuckSpeaker struct {
	tone
	release chan struct{}
}

func (d *stuckSpeaker) Play(fill func([]int16)) (io.Closer, error) {
	<-d.release
	return d.tone.Play(fill)
}

func (d *stuckSpeaker) closed() (microphone, speaker bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.micClosed, d.speakerClosed
}

func TestAStuckSpeakerDoesNotKeepTheMicrophoneOpen(t *testing.T) {
	r := newRoom(t)
	ada, bo := &stuckSpeaker{tone: tone{hertz: 440}, release: make(chan struct{})}, &tone{hertz: 700}
	release := sync.OnceFunc(func() { close(ada.release) })
	t.Cleanup(release)
	a := r.join(t, "ada", ada)
	r.join(t, "bo", bo)
	eventually(t, "Bo hears Ada while her speaker is still opening", func() bool { return bo.level(440) > 3000 })

	left := make(chan struct{})
	go func() { a.Close(); close(left) }()
	for end := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		if microphone, _ := ada.closed(); microphone {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the microphone is still open a second after leaving")
		}
	}
	select {
	case <-left:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waits for a speaker that does not answer")
	}
	if s := a.State(); s.Phase != voice.Ended {
		t.Fatalf("after leaving %+v", s)
	}
	release()
	eventually(t, "a speaker that opens after the call is closed again", func() bool { _, speaker := ada.closed(); return speaker })
}

func TestOthersSeeMutedUntilTheMicrophoneOpens(t *testing.T) {
	r := newRoom(t)
	ada, bo := &slowMicrophone{tone: tone{hertz: 440}, release: make(chan struct{})}, &tone{hertz: 700}
	release := sync.OnceFunc(func() { close(ada.release) })
	t.Cleanup(release)
	b := r.join(t, "bo", bo)
	eventually(t, "Bo is in the call", func() bool { return b.State().Phase == voice.Connected })
	r.join(t, "ada", ada)
	eventually(t, "Ada hears Bo and shows as muted", func() bool {
		s := b.State()
		return ada.level(700) > 3000 && len(s.Peers) == 1 && s.Peers[0].Muted
	})
	release()
	eventually(t, "Bo hears Ada", func() bool { return bo.level(440) > 3000 && !b.State().Peers[0].Muted })
}

type slowMicrophone struct {
	tone
	release chan struct{}
}

func (d *slowMicrophone) Capture(heard func([]int16)) (io.Closer, error) {
	<-d.release
	return d.tone.Capture(heard)
}

// wire is a UDP socket that can lose everything.
type wire struct {
	net.PacketConn
	cut *atomic.Bool
}

func (w wire) WriteTo(p []byte, to net.Addr) (int, error) {
	if w.cut.Load() {
		return len(p), nil
	}
	return w.PacketConn.WriteTo(p, to)
}

func TestSoundReturnsAfterBothSidesLoseTheNetwork(t *testing.T) {
	r := newRoom(t)
	var cut atomic.Bool
	join := func(name string, audio voice.Audio) *voice.Call {
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		mux := webrtc.NewICEUDPMux(nil, wire{conn, &cut})
		t.Cleanup(func() { _ = mux.Close() })
		settings := new(webrtc.SettingEngine)
		settings.SetIncludeLoopbackCandidate(true)
		settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		settings.SetICEUDPMux(mux)
		settings.SetICETimeouts(300*time.Millisecond, 600*time.Millisecond, 100*time.Millisecond)
		c, err := voice.Join(voice.Config{URL: r.url(), AuthToken: name, Audio: audio, Settings: settings})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	ada, bo := &tone{hertz: 440}, &tone{hertz: 700}
	a, b := join("ada", ada), join("bo", bo)
	both := func() bool { return ada.level(700) > 3000 && bo.level(440) > 3000 }
	eventually(t, "they hear each other", both)
	for _, outage := range []time.Duration{1200 * time.Millisecond, 2 * time.Second, 5 * time.Second} {
		cut.Store(true)
		eventually(t, "both lose the other", func() bool {
			x, y := a.State().Peers, b.State().Peers
			return len(x) == 1 && len(y) == 1 && !x[0].Connected && !y[0].Connected && ada.level(700) < 100 && bo.level(440) < 100
		})
		time.Sleep(outage)
		cut.Store(false)
		eventually(t, "sound returns after "+outage.String(), both)
	}
}
