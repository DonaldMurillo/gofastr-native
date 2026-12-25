package voice_test

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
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

func TestTheCallSaysWhenADeviceStops(t *testing.T) {
	r := newRoom(t)
	ada, bo := &unplugged{tone: tone{hertz: 440}, lost: make(chan error, 2)}, &tone{hertz: 700}
	a, b := r.join(t, "ada", ada), r.join(t, "bo", bo)
	eventually(t, "they hear each other", func() bool { return ada.level(700) > 3000 && bo.level(440) > 3000 })
	stopped := errors.New("the audio server stopped")
	ada.lost <- stopped
	ada.lost <- stopped
	eventually(t, "Ada's app knows, and Bo sees Ada as muted", func() bool {
		s, peers := a.State(), b.State().Peers
		return s.Microphone == stopped && s.Speaker == stopped && s.Phase == voice.Connected && len(peers) == 1 && peers[0].Muted
	})
	eventually(t, "both devices are closed", func() bool {
		ada.mu.Lock()
		defer ada.mu.Unlock()
		return ada.micClosed && ada.speakerClosed
	})
}

// unplugged has devices that stop on their own.
type unplugged struct {
	tone
	lost chan error
}

type lostDevice struct {
	io.Closer
	lost chan error
}

func (d lostDevice) Lost() <-chan error { return d.lost }

func (d *unplugged) Capture(heard func([]int16)) (io.Closer, error) {
	device, err := d.tone.Capture(heard)
	return lostDevice{device, d.lost}, err
}

func (d *unplugged) Play(fill func([]int16)) (io.Closer, error) {
	device, err := d.tone.Play(fill)
	return lostDevice{device, d.lost}, err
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

func (w wire) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, from, err := w.PacketConn.ReadFrom(p)
		if err != nil || !w.cut.Load() {
			return n, from, err
		}
	}
}

func joinWithMediaCut(t *testing.T, r *room, name string, audio voice.Audio, cut *atomic.Bool) *voice.Call {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := webrtc.NewICEUDPMux(nil, wire{conn, cut})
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

func TestSoundReturnsAfterBothSidesLoseTheNetwork(t *testing.T) {
	t.Parallel()
	r := newRoom(t)
	var cut atomic.Bool
	ada, bo := &tone{hertz: 440}, &tone{hertz: 700}
	a, b := joinWithMediaCut(t, r, "ada", ada, &cut), joinWithMediaCut(t, r, "bo", bo, &cut)
	both := func() bool { return ada.level(700) > 3000 && bo.level(440) > 3000 }
	eventually(t, "they hear each other", both)
	b.SetMuted(true)
	boListensMuted := func() bool {
		peers := a.State().Peers
		return len(peers) == 1 && peers[0].Connected && peers[0].Muted && b.State().Muted &&
			bo.level(440) > 3000 && ada.level(700) < 100
	}
	eventually(t, "Bo hears Ada and stays silent while muted", boListensMuted)
	for _, outage := range []time.Duration{1200 * time.Millisecond, 2 * time.Second, 5 * time.Second} {
		cut.Store(true)
		eventually(t, "both lose the other", func() bool {
			x, y := a.State().Peers, b.State().Peers
			return len(x) == 1 && len(y) == 1 && !x[0].Connected && !y[0].Connected && ada.level(700) < 100 && bo.level(440) < 100
		})
		time.Sleep(outage)
		cut.Store(false)
		eventually(t, "Bo hears Ada and stays muted after "+outage.String(), boListensMuted)
	}
	b.SetMuted(false)
	eventually(t, "both hear each other after Bo unmutes", both)
}

func TestMediaReturnsToPeerThatKeepsItsConnection(t *testing.T) {
	t.Parallel()
	recoverWithPeer(t, false)
}

func TestAPeerThatCanTakeANewConnectionGetsOne(t *testing.T) {
	t.Parallel()
	recoverWithPeer(t, true)
}

// recoverWithPeer cuts the media to a peer that says whether it can take a new
// connection, and checks which kind of offer it gets.
func recoverWithPeer(t *testing.T, takesNew bool) {
	r := newRoom(t)
	var cut atomic.Bool
	call := joinWithMediaCut(t, r, "ada", &tone{hertz: 440}, &cut)
	eventually(t, "Ada is in the call", func() bool { return call.State().Phase == voice.Connected })
	socket, err := wsclient.Dial(t.Context(), r.url(), "legacy", 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(socket.CloseImmediate)
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(*settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	var packets atomic.Int64
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			if _, _, err := track.ReadRTP(); err != nil {
				return
			}
			packets.Add(1)
		}
	})
	sendSignal := func(kind string, data any) error {
		out, err := json.Marshal(map[string]any{"kind": "signal", "to": "p-ada", "type": kind, "data": data})
		if err != nil {
			return err
		}
		return socket.WriteText(string(out))
	}
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate != nil {
			_ = sendSignal("ice", map[string]any{"candidate": candidate.ToJSON()})
		}
	})
	var offers atomic.Int64
	var replaced atomic.Bool
	done := make(chan struct{})
	t.Cleanup(func() { socket.CloseImmediate(); <-done })
	go func() {
		defer close(done)
		// This peer answers on its original connection, like an existing client.
		fingerprint := regexp.MustCompile(`(?m)^a=fingerprint:[^\r\n]+`)
		var remoteFingerprint string
		for {
			raw, _, err := socket.ReadText()
			if err != nil {
				return
			}
			var message struct {
				Type    string `json:"type"`
				Payload struct {
					Type string `json:"type"`
					Data struct {
						SDP       webrtc.SessionDescription `json:"sdp"`
						Candidate webrtc.ICECandidateInit   `json:"candidate"`
					} `json:"data"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(raw), &message) != nil || message.Type != "signal" {
				continue
			}
			data := message.Payload.Data
			switch message.Payload.Type {
			case "ice":
				_ = pc.AddICECandidate(data.Candidate)
			case "offer":
				id := fingerprint.FindString(data.SDP.SDP)
				if remoteFingerprint != "" && remoteFingerprint != id {
					replaced.Store(true)
					return
				}
				remoteFingerprint = id
				if err := pc.SetRemoteDescription(data.SDP); err != nil {
					return
				}
				answer, err := pc.CreateAnswer(nil)
				if err != nil || pc.SetLocalDescription(answer) != nil {
					return
				}
				offers.Add(1)
				if sendSignal("answer", map[string]any{"sdp": pc.LocalDescription(), "replacePeerConnection": takesNew}) != nil {
					return
				}
			}
		}
	}()
	eventually(t, "the peer hears Ada", func() bool { return packets.Load() >= 5 })
	cut.Store(true)
	if takesNew {
		eventually(t, "an offer from a new connection", replaced.Load)
		return
	}
	eventually(t, "recovery retries during the outage", func() bool { return offers.Load() >= 3 || replaced.Load() })
	if replaced.Load() {
		t.Fatal("recovery replaced the established connection of a legacy peer")
	}
	before := packets.Load()
	cut.Store(false)
	eventually(t, "audio returns on the original connection", func() bool { return packets.Load() >= before+5 })
}
