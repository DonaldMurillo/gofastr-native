package voice_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/voice"
)

// The page speaks the same signaling as the GoFastr browser client. Chrome's
// fake microphone beeps once a second, and its fake camera is turned on later.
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

func TestCallWithChrome(t *testing.T) {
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
	for _, first := range []string{"terminal", "browser"} {
		t.Run(first+" joins first", func(t *testing.T) {
			r := newRoom(t)
			r.page = browserPage
			options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(path),
				chromedp.Flag("use-fake-device-for-media-stream", true), chromedp.Flag("use-fake-ui-for-media-stream", true),
				chromedp.Flag("autoplay-policy", "no-user-gesture-required"), chromedp.Flag("mute-audio", true))
			if os.Getenv("CI") != "" {
				options = append(options, chromedp.NoSandbox)
			}
			alloc, stop := chromedp.NewExecAllocator(t.Context(), options...)
			defer stop()
			ctx, cancel := chromedp.NewContext(alloc)
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, 90*time.Second)
			defer cancel()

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
			both := func(what string) {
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
				log, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify(log)+' '+pc?.connectionState+' '+pc?.signalingState+' '+pc?.remoteDescription?.sdp`))
				t.Fatalf("%s: Chrome hears %.3f, state %+v, page %s", what, heard, call.State(), log)
			}
			both("both hear each other")
			for n := 1; n <= 2; n++ {
				if _, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](`camera().catch(e => log.push(String(e))),0`)); err != nil {
					t.Fatal(err)
				}
				eventually(t, "the video is refused", func() bool {
					ok, _ := chromedp.Run(ctx, chromedp.Evaluate[bool](fmt.Sprintf(`refused === %d && !log.length`, n)))
					return ok
				})
				both("sound goes on after the browser turned its camera on")
			}
		})
	}
}
