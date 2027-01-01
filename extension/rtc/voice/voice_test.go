package voice_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
	"github.com/DonaldMurillo/gofastr/battery/rtc"
	"github.com/DonaldMurillo/gofastr/core/router"
	"github.com/chromedp/chromedp"
	"github.com/pion/webrtc/v4"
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
	mustErrLogIf(t, !d.micClosed || !d.speakerClosed, "devices after call ended: microphone closed=%t, speaker closed=%t", d.micClosed, d.speakerClosed)
}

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
	mustErr(t, err)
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
		return ada.level(700) > 3000 && ada.level(1100) > 3000 && bo.level(440) > 3000 && bo.level(1100) > 3000 && cy.level(440) > 3000 && cy.level(700) > 3000
	})
	if own := ada.level(440); own > 300 {
		t.Fatalf("Ada hears herself at %.0f", own)
	}
	s := c.State()
	mustErrIf(t, s.Phase != voice.Connected || len(s.Peers) != 2 || s.Peers[0].Name != "ADA" || s.Peers[1].User != "bo" || !s.Peers[0].Connected || !s.Peers[0].Speaking || !s.Speaking,
		"state %+v", s)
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
	mustErr(t, err)
	t.Cleanup(b.Close)
	boListensMuted := func() bool {
		s := a.State()
		return len(s.Peers) == 1 && s.Peers[0].Muted && b.State().Muted && ada.level(700) < 100 && bo.level(440) > 3000
	}
	eventually(t, "Bo starts muted and can still hear Ada", boListensMuted)
	r.mu.Lock()
	sockets := append([]net.Conn(nil), r.sockets...)
	r.status = http.StatusServiceUnavailable
	r.mu.Unlock()
	for _, conn := range sockets {
		_ = conn.Close()
	}
	eventually(t, "both calls lose signaling", func() bool { return a.State().Phase == voice.Reconnecting && b.State().Phase == voice.Reconnecting })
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

const browserPage = `<!doctype html><meta charset="utf-8"><script>
const log = []; let ws, self, remote, polite, pc, level = 0, stream
const send = (type, data) => ws.send(JSON.stringify({kind:'signal', to:remote, type, data}))
let offering = false
async function offer() { offering = true; try { await pc.setLocalDescription(); send('offer', {sdp: pc.localDescription}) } finally { offering = false } }
function open(peer) {
  remote = peer.id; polite = peer.order < self.order
  pc = new RTCPeerConnection()
  pc.onicecandidate = e => e.candidate && send('ice', {candidate: e.candidate.toJSON()})
  pc.onnegotiationneeded = () => { if (!polite || pc.remoteDescription) offer().catch(e => log.push(String(e))) }
  let restarted = false
  pc.onconnectionstatechange = () => {
    if (pc.connectionState === 'connected') restarted = false
    else if (pc.connectionState === 'failed' && !restarted) { restarted = true; pc.restartIce() }
  }
  pc.ontrack = e => {
    const audio = new Audio(); audio.srcObject = new MediaStream([e.track]); audio.play()
    const ctx = new AudioContext(), node = ctx.createAnalyser(); ctx.resume()
    ctx.createMediaStreamSource(audio.srcObject).connect(node)
    const wave = new Float32Array(node.fftSize)
    setInterval(() => { node.getFloatTimeDomainData(wave); level = Math.sqrt(wave.reduce((a,v) => a+v*v, 0)/wave.length) }, 50)
  }
  for (const t of stream.getTracks()) pc.addTrack(t, stream)
}
async function signal(m) {
  if (m.type === 'ice') return pc.addIceCandidate(m.data.candidate).catch(() => {})
  if (m.type === 'offer' && (offering || pc.signalingState !== 'stable') && !polite) return
  await pc.setRemoteDescription(m.data.sdp)
  if (m.type === 'offer') { await pc.setLocalDescription(); send('answer', {sdp: pc.localDescription}) }
}
async function join() {
  stream = await navigator.mediaDevices.getUserMedia({audio: true})
  ws = new WebSocket('ws://' + location.host + '/rtc/signal?room=call-1&as=web')
  let chain = Promise.resolve()
  ws.onmessage = e => { chain = chain.then(async () => {
    const m = JSON.parse(e.data)
    if (m.type === 'snapshot') { self = m.payload.self; m.payload.peers.filter(p => p.id !== self.id).forEach(open) }
    if (m.type === 'join' && m.payload.id !== self.id && !pc) open(m.payload)
    if (m.type === 'signal') await signal(m.payload)
  }).catch(err => log.push(String(err))) }
}
let cameras = 0, refused = 0
async function camera() {
  const video = await navigator.mediaDevices.getUserMedia({video: true})
  const before = pc.remoteDescription.sdp
  pc.addTrack(video.getTracks()[0], stream); cameras++
  while (pc.signalingState !== 'stable' || pc.remoteDescription.sdp === before) await new Promise(r => setTimeout(r, 20))
  if (/m=video 0 /.test(pc.remoteDescription.sdp)) refused++
}
join().catch(e => log.push(String(e)))
</script>`

func chromePath(t *testing.T) string {
	t.Helper()
	path := os.Getenv("CHROME_PATH")
	for _, name := range []string{"google-chrome", "chromium", "chrome"} {
		if path == "" {
			path, _ = exec.LookPath(name)
		}
	}
	if path == "" {
		for _, known := range []string{`C:\Program Files\Google\Chrome\Application\chrome.exe`, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
			if _, err := os.Stat(known); err == nil {
				path = known
			}
		}
	}
	if path == "" {
		t.Skip("Chrome is not installed")
	}
	return path
}

func openChrome(t *testing.T, path string) context.Context {
	t.Helper()
	options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(path),
		chromedp.Flag("use-fake-device-for-media-stream", true), chromedp.Flag("use-fake-ui-for-media-stream", true),
		chromedp.Flag("autoplay-policy", "no-user-gesture-required"), chromedp.Flag("mute-audio", true),
		chromedp.Flag("allow-loopback-in-peer-connection", true), chromedp.Flag("disable-features", "WebRtcHideLocalIpsWithMdns"))
	if os.Getenv("CI") != "" {
		options = append(options, chromedp.NoSandbox)
	}
	alloc, stop := chromedp.NewExecAllocator(t.Context(), options...)
	t.Cleanup(stop)
	ctx, cancel := chromedp.NewContext(alloc)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, 3*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func both(t *testing.T, ctx context.Context, call *voice.Call, what string) {
	t.Helper()
	var heard float64
	end := time.Now().Add(20 * time.Second)
	for ; time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		s := call.State()
		heard, _ = chromedp.Run(ctx, chromedp.Evaluate[float64](`level`))
		if heard > 0.05 && len(s.Peers) == 1 && s.Peers[0].Connected && s.Peers[0].Speaking {
			return
		}
	}
	log, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify({
		connection: pc?.connectionState, signaling: pc?.signalingState,
		gathering: pc?.iceGatheringState, localCandidates: pc?.localDescription?.sdp.match(/^a=candidate:/gm)?.length ?? 0,
		remoteCandidates: pc?.remoteDescription?.sdp.match(/^a=candidate:/gm)?.length ?? 0, log
	})`))
	if err != nil {
		t.Fatalf("%s: read Chrome peer state: %v", what, err)
	}
	t.Fatalf("%s: Chrome hears %.3f, state %+v, page %s", what, heard, call.State(), log)
}

func TestCallWithChrome(t *testing.T) {
	t.Parallel()
	path := chromePath(t)
	for _, first := range []string{"terminal", "browser"} {
		t.Run(first+" joins first", func(t *testing.T) {
			t.Parallel()
			r := newRoom(t)
			r.page = browserPage
			ctx := openChrome(t, path)
			ada := &tone{hertz: 440}
			var call *voice.Call
			if first == "terminal" {
				call = r.join(t, "ada", ada)
				eventually(t, "Ada is in the call", func() bool { return call.State().Phase == voice.Connected })
			}
			if _, err := chromedp.Run(ctx, chromedp.Navigate(r.server.URL+"/page")); err != nil {
				t.Fatal(err)
			}
			if call == nil {
				eventually(t, "the page is in the call", func() bool { v, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](`!!self?.id`)); return v })
				call = r.join(t, "ada", ada)
			}
			both(t, ctx, call, "both hear each other")
			for n := 1; n <= 2; n++ {
				if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`camera().catch(e => log.push(String(e))),0`)); err != nil {
					t.Fatal(err)
				}
				eventually(t, "the video is refused", func() bool {
					ok, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`refused === %d && !log.length`, n)))
					return ok
				})
				both(t, ctx, call, "sound goes on after the browser turned its camera on")
			}
		})
	}
}

func TestSoundReturnsAfterChromeLosesTheNetwork(t *testing.T) {
	t.Parallel()
	path := chromePath(t)
	for _, first := range []string{"terminal", "browser"} {
		for cameras := range 3 {
			t.Run(fmt.Sprintf("%s joins first, camera turned on %d times", first, cameras), func(t *testing.T) {
				t.Parallel()
				r := newRoom(t)
				r.page = browserPage
				ctx := openChrome(t, path)
				var cut atomic.Bool
				ada := &tone{hertz: 440}
				var call *voice.Call
				if first == "terminal" {
					call = joinWithMediaCut(t, r, "ada", ada, &cut)
					eventually(t, "Ada is in the call", func() bool { return call.State().Phase == voice.Connected })
				}
				if _, err := chromedp.Run(ctx, chromedp.Navigate(r.server.URL+"/page")); err != nil {
					t.Fatal(err)
				}
				if call == nil {
					eventually(t, "the page is in the call", func() bool { v, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](`!!self?.id`)); return v })
					call = joinWithMediaCut(t, r, "ada", ada, &cut)
				}
				both(t, ctx, call, "both hear each other")
				for n := 1; n <= cameras; n++ {
					if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`camera().catch(e => log.push(String(e))),0`)); err != nil {
						t.Fatal(err)
					}
					eventually(t, "the video is refused", func() bool {
						ok, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`refused === %d`, n)))
						return ok
					})
				}
				for _, outage := range []time.Duration{3 * time.Second, 30 * time.Second} {
					cut.Store(true)
					eventually(t, "the call loses Chrome", func() bool {
						peers := call.State().Peers
						return len(peers) == 1 && !peers[0].Connected
					})
					time.Sleep(outage)
					cut.Store(false)
					both(t, ctx, call, "sound returns after "+outage.String())
				}
			})
		}
	}
}

func TestSystemAudio(t *testing.T) {
	if os.Getenv("VOICE_DEVICE_TEST") == "" {
		t.Skip("set VOICE_DEVICE_TEST=1 to use the real microphone and speaker")
	}
	before := runtime.NumGoroutine()
	var heard, played, loudest atomic.Int64
	microphone, err := voice.SystemAudio().Capture(func(pcm []int16) {
		heard.Add(int64(len(pcm)))
		for _, v := range pcm {
			loudest.Store(max(loudest.Load(), int64(math.Abs(float64(v)))))
		}
	})
	mustErrLogIf(t, err != nil, "microphone: %v", err)
	speaker, err := voice.SystemAudio().Play(func(pcm []int16) {
		clear(pcm)
		played.Add(int64(len(pcm)))
	})
	mustErrLogIf(t, err != nil, "speaker: %v", err)
	time.Sleep(2 * time.Second)
	if microphone != nil {
		if err := microphone.Close(); err != nil {
			t.Error(err)
		}
	}
	if speaker != nil {
		if err := speaker.Close(); err != nil {
			t.Error(err)
		}
	}
	after := heard.Load() + played.Load()
	time.Sleep(200 * time.Millisecond)
	mustErrLogIf(t, heard.Load()+played.Load() != after, "a device went on after it was closed")
	for end := time.Now().Add(3 * time.Second); runtime.NumGoroutine() > before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Errorf("%d goroutines before the devices opened, %d after they closed", before, runtime.NumGoroutine())
			break
		}
	}
	t.Logf("2 seconds: %d samples heard, loudest %d, %d played", heard.Load(), loudest.Load(), played.Load())
	for name, n := range map[string]int64{"microphone": heard.Load(), "speaker": played.Load()} {
		if n < 1.6*voice.SampleRate || n > 2.6*voice.SampleRate {
			t.Errorf("%s moved %d samples in 2 seconds, want about %d", name, n, 2*voice.SampleRate)
		}
	}
}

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
		mustErrIf(t, time.Now().After(end), "the microphone is still open a second after leaving")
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
	mustErr(t, err)
	mux := webrtc.NewICEUDPMux(nil, wire{conn, cut})
	t.Cleanup(func() { _ = mux.Close() })
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	settings.SetICEUDPMux(mux)
	settings.SetICETimeouts(300*time.Millisecond, 600*time.Millisecond, 100*time.Millisecond)
	c, err := voice.Join(voice.Config{URL: r.url(), AuthToken: name, Audio: audio, Settings: settings})
	mustErr(t, err)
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
		return len(peers) == 1 && peers[0].Connected && peers[0].Muted && b.State().Muted && bo.level(440) > 3000 && ada.level(700) < 100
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

func recoverWithPeer(t *testing.T, takesNew bool) {
	r := newRoom(t)
	var cut atomic.Bool
	call := joinWithMediaCut(t, r, "ada", &tone{hertz: 440}, &cut)
	eventually(t, "Ada is in the call", func() bool { return call.State().Phase == voice.Connected })
	socket, err := wsclient.Dial(t.Context(), r.url(), "legacy", 64*1024)
	mustErr(t, err)
	t.Cleanup(socket.CloseImmediate)
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(*settings)).NewPeerConnection(webrtc.Configuration{})
	mustErr(t, err)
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
	mustErrIf(t, replaced.Load(), "recovery replaced the established connection of a legacy peer")
	before := packets.Load()
	cut.Store(false)
	eventually(t, "audio returns on the original connection", func() bool { return packets.Load() >= before+5 })
}
