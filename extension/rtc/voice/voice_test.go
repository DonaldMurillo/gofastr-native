package voice_test

import (
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr/battery/rtc"
	"github.com/DonaldMurillo/gofastr/core/router"
	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
)

// tone is a microphone that hums at one frequency and a speaker that measures
// how much of each frequency it was given.
type tone struct {
	hertz                    float64
	noMic                    bool
	mu                       sync.Mutex
	played                   []int16
	micClosed, speakerClosed bool
}

func every20ms(work, onClose func()) io.Closer {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				work()
			}
		}
	}()
	return closer(func() error {
		close(stop)
		<-done
		onClose()
		return nil
	})
}

type closer func() error

func (c closer) Close() error { return c() }

func (d *tone) Capture(heard func([]int16)) (io.Closer, error) {
	if d.noMic {
		return nil, errors.New("no microphone")
	}
	n := 0
	return every20ms(func() {
		pcm := make([]int16, voice.FrameSamples)
		for i := range pcm {
			pcm[i] = int16(6000 * math.Sin(2*math.Pi*d.hertz*float64(n)/voice.SampleRate))
			n++
		}
		heard(pcm)
	}, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.micClosed = true
	}), nil
}

func (d *tone) Play(fill func([]int16)) (io.Closer, error) {
	return every20ms(func() {
		pcm := make([]int16, voice.FrameSamples)
		fill(pcm)
		d.mu.Lock()
		d.played = append(d.played, pcm...)
		if over := len(d.played) - voice.SampleRate/2; over > 0 {
			d.played = d.played[over:]
		}
		d.mu.Unlock()
	}, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.speakerClosed = true
	}), nil
}

func (d *tone) checkClosed(t *testing.T) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.micClosed || !d.speakerClosed {
		t.Errorf("devices after call ended: microphone closed=%t, speaker closed=%t", d.micClosed, d.speakerClosed)
	}
}

// level is the amplitude of one frequency in the last half second (Goertzel).
func (d *tone) level(hertz float64) float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	var a, b float64
	k := 2 * math.Cos(2*math.Pi*hertz/voice.SampleRate)
	for _, v := range d.played {
		a, b = float64(v)+k*a-b, a
	}
	return 2 * math.Sqrt(max(0, a*a+b*b-k*a*b)) / float64(max(1, len(d.played)))
}

type room struct {
	server  *httptest.Server
	mu      sync.Mutex
	status  int
	page    string
	sockets []net.Conn
}

func newRoom(t *testing.T) *room {
	t.Helper()
	r := new(room)
	signaler := rtc.New(rtc.Config{Path: "/rtc/signal", MaxPeers: 4, Authorize: func(q *http.Request) (rtc.Join, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.status != 0 {
			return rtc.Join{}, &rtc.HTTPError{Status: r.status}
		}
		name, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
		if !ok {
			name = q.URL.Query().Get("as")
		}
		return rtc.Join{Room: "call-1", PeerID: "p-" + name, User: name, DisplayName: strings.ToUpper(name)}, nil
	}})
	routes := router.New()
	signaler.Mount(routes)
	routes.Get("/page", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, r.page)
	}))
	r.server = httptest.NewUnstartedServer(routes)
	r.server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateHijacked {
			r.mu.Lock()
			r.sockets = append(r.sockets, conn)
			r.mu.Unlock()
		}
	}
	r.server.Start()
	t.Cleanup(func() { signaler.Close(); r.server.Close() })
	return r
}

func (r *room) url() string {
	return "ws" + strings.TrimPrefix(r.server.URL, "http") + "/rtc/signal?room=call-1"
}

func (r *room) join(t *testing.T, name string, audio voice.Audio) *voice.Call {
	t.Helper()
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	c, err := voice.Join(voice.Config{URL: r.url(), AuthToken: name, Audio: audio, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func TestThreePeopleHearEachOther(t *testing.T) {
	r := newRoom(t)
	ada, bo, cy := &tone{hertz: 440}, &tone{hertz: 700}, &tone{hertz: 1100}
	a := r.join(t, "ada", ada)
	eventually(t, "Ada is in the call", func() bool { return a.State().Phase == voice.Connected })
	b := r.join(t, "bo", bo)
	eventually(t, "Ada and Bo hear each other", func() bool { return ada.level(700) > 3000 && bo.level(440) > 3000 })
	c := r.join(t, "cy", cy)
	eventually(t, "everyone hears both others", func() bool {
		return ada.level(700) > 3000 && ada.level(1100) > 3000 && bo.level(440) > 3000 && bo.level(1100) > 3000 &&
			cy.level(440) > 3000 && cy.level(700) > 3000
	})
	if own := ada.level(440); own > 300 {
		t.Fatalf("Ada hears herself at %.0f", own)
	}
	s := c.State()
	if s.Phase != voice.Connected || len(s.Peers) != 2 || s.Peers[0].Name != "ADA" || s.Peers[1].User != "bo" || !s.Peers[0].Connected || !s.Peers[0].Speaking || !s.Speaking {
		t.Fatalf("state %+v", s)
	}

	b.SetMuted(true)
	eventually(t, "a muted person is silent and shown as muted", func() bool {
		s := a.State()
		return ada.level(700) < 100 && ada.level(1100) > 3000 && len(s.Peers) == 2 && s.Peers[0].Muted && !s.Peers[0].Speaking
	})
	if s := b.State(); !s.Muted || s.Speaking {
		t.Fatalf("muted state %+v", s)
	}
	b.SetMuted(false)
	eventually(t, "sound returns after muting", func() bool { return ada.level(700) > 3000 && !a.State().Peers[0].Muted })

	c.Close()
	cy.checkClosed(t)
	if s := c.State(); s.Phase != voice.Ended || s.Err != nil {
		t.Fatalf("after leaving %+v", s)
	}
	eventually(t, "the person who left is gone", func() bool { return len(a.State().Peers) == 1 && ada.level(1100) < 100 })
}

func TestACallWithoutAMicrophoneListens(t *testing.T) {
	r := newRoom(t)
	ada, bo := &tone{hertz: 440}, &tone{noMic: true}
	a, b := r.join(t, "ada", ada), r.join(t, "bo", bo)
	eventually(t, "Bo listens and shows as muted", func() bool {
		s := a.State()
		return bo.level(440) > 3000 && len(s.Peers) == 1 && s.Peers[0].Muted
	})
	if s := b.State(); s.Microphone == nil || s.Speaker != nil || s.Phase != voice.Connected {
		t.Fatalf("state %+v", s)
	}
}

func TestJoiningFromAnotherDeviceEndsThisCall(t *testing.T) {
	r := newRoom(t)
	ada, bo := &tone{hertz: 440}, &tone{hertz: 700}
	r.join(t, "ada", ada)
	b := r.join(t, "bo", bo)
	eventually(t, "Ada hears Bo", func() bool { return ada.level(700) > 3000 })
	again := &tone{hertz: 1300}
	r.join(t, "bo", again)
	select {
	case <-b.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the first device stayed in the call")
	}
	if s := b.State(); !errors.Is(s.Err, voice.ErrElsewhere) {
		t.Fatalf("reason %v", s.Err)
	}
	eventually(t, "Ada hears the second device", func() bool { return ada.level(1300) > 3000 && again.level(440) > 3000 && ada.level(700) < 100 })
}

func TestRefusedAndFinishedCallsEnd(t *testing.T) {
	r := newRoom(t)
	for status, want := range map[int]error{403: voice.ErrRefused, 404: voice.ErrOver, 409: voice.ErrFull} {
		r.mu.Lock()
		r.status = status
		r.mu.Unlock()
		audio := &tone{hertz: 440}
		c := r.join(t, "ada", audio)
		select {
		case <-c.Done():
		case <-time.After(10 * time.Second):
			t.Fatalf("HTTP %d did not end the call", status)
		}
		if err := c.State().Err; !errors.Is(err, want) {
			t.Fatalf("HTTP %d gave %v", status, err)
		}
		audio.checkClosed(t)
	}
}

func TestTheServerComesBack(t *testing.T) {
	r := newRoom(t)
	ada, bo := &tone{hertz: 440}, &tone{hertz: 700}
	a := r.join(t, "ada", ada)
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	b, err := voice.Join(voice.Config{URL: r.url(), AuthToken: "bo", Audio: bo, Muted: true, Settings: settings})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	boListensMuted := func() bool {
		s := a.State()
		return len(s.Peers) == 1 && s.Peers[0].Muted && b.State().Muted && ada.level(700) < 100 && bo.level(440) > 3000
	}
	eventually(t, "Bo starts muted and can still hear Ada", boListensMuted)

	// httptest does not close connections once the server has upgraded them.
	r.mu.Lock()
	sockets := append([]net.Conn(nil), r.sockets...)
	r.status = http.StatusServiceUnavailable
	r.mu.Unlock()
	for _, conn := range sockets {
		_ = conn.Close()
	}
	eventually(t, "both calls lose signaling", func() bool {
		return a.State().Phase == voice.Reconnecting && b.State().Phase == voice.Reconnecting
	})
	r.mu.Lock()
	r.status = 0
	r.mu.Unlock()
	eventually(t, "both calls use new signaling sockets", func() bool {
		r.mu.Lock()
		connected := len(r.sockets) >= len(sockets)+2
		r.mu.Unlock()
		return connected && a.State().Phase == voice.Connected && b.State().Phase == voice.Connected
	})
	eventually(t, "Bo stays muted after reconnecting", boListensMuted)
	b.SetMuted(false)
	eventually(t, "they hear each other again", func() bool {
		s := a.State()
		return s.Phase == voice.Connected && len(s.Peers) == 1 && s.Peers[0].Connected && ada.level(700) > 3000 && bo.level(440) > 3000
	})
}

func TestTheAddressIsChecked(t *testing.T) {
	for _, bad := range []string{
		"", "https://chat.example.com/rtc/signal", "ws://chat.example.com/rtc/signal?room=1", "ws://192.0.2.7:8742/rtc/signal",
		"wss://user@chat.example.com/rtc/signal", "wss://chat.example.com/rtc/signal?room=1&token=x", "wss://chat.example.com/a#b",
	} {
		if c, err := voice.Join(voice.Config{URL: bad, Audio: &tone{}}); err == nil {
			c.Close()
			t.Errorf("%q was accepted", bad)
		}
	}
	if c, err := voice.Join(voice.Config{URL: "wss://chat.example.com/", AuthToken: "a\r\nHost: b", Audio: &tone{}}); err == nil {
		c.Close()
		t.Error("a token with a line break was accepted")
	}
}
