package simtest

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr/framework/owner"

	"github.com/DonaldMurillo/gofastr-native/examples/capture/capturewebview"
	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func captureStatus() any {
	if session := capture.Current(); session != nil {
		status := session.Status()
		return struct {
			State                  capture.State
			Reason                 string
			Frames, Bytes, Dropped int64
		}{status.State, status.Reason, status.Frames, status.Bytes, status.Dropped}
	}
	return "no current session"
}

// TestCaptureWebViewRecords drives the capture app's WebView adapter in
// Chromium with its synthetic camera and microphone. The capture screen has
// no collection, so its live refresh must swap the markup in place: the
// screen root and the playing preview survive every refresh.
func TestCaptureWebViewRecords(t *testing.T) {
	t.Cleanup(func() { owner.SetExtractor(nil) })
	directory := t.TempDir()
	host, err := capturewebview.Build(directory, origin, mobileui.Android)
	if err != nil {
		t.Fatal(err)
	}
	if err := host.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if session := capture.Current(); session != nil {
			session.Stop()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := host.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	ctx, traffic := mobileScreensBrowser(t, host, true,
		chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		traffic.mu.Lock()
		defer traffic.mu.Unlock()
		paths := traffic.paths[max(0, len(traffic.paths)-12):]
		t.Logf("bridge notes: %q\nlast requests: %q\nstatus: %+v", traffic.errs, paths, captureStatus())
	})
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		_, err := chromedp.CallBrowser(ctx, browser.SetPermission, browser.SetPermissionParams{
			Permission: &browser.PermissionDescriptor{Name: "geolocation"}, Setting: browser.PermissionSettingGranted, Origin: origin})
		return err
	}),
		command(emulation.SetGeolocationOverride, emulation.SetGeolocationOverrideParams{Latitude: new(48.8584), Longitude: new(2.2945), Accuracy: new(4.0)}),
		chromedp.Navigate(origin+"/capture"),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-screen][data-gfw-instance]`)))
	var support string
	check(keep(chromedp.Poll[string](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwCapabilities || '{}')['gofastr.capture/v1'] || ''`), &support))
	var encodes bool
	check(keep(chromedp.Evaluate[bool](`typeof VideoEncoder === 'function' ? VideoEncoder.isConfigSupported({ codec: 'avc1.42e01f', width: 640, height: 480, avc: { format: 'annexb' } }).then(r => r.supported) : false`, chromedp.EvalAwaitPromise), &encodes))
	if support != "available" || !encodes {
		t.Skipf("this Chromium cannot encode H.264 with WebCodecs (capability %q)", support)
	}

	check(chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-capture] video')?.srcObject`),
		clickMobileAction("Start"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText.includes('Recording for')`, chromedp.WithPollingTimeout(15*time.Second)),
		chromedp.Evaluate[chromedp.Void](`window.__capture = { root: document.querySelector('[data-gfw-screen]'), video: document.querySelector('[data-gfw-capture] video'),
			text: document.querySelector('[data-gfw-screen]').innerText }`),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText !== window.__capture.text &&
			document.querySelector('[data-gfw-screen]').innerText.includes('Location 48.858400, 2.294500')`, chromedp.WithPollingTimeout(15*time.Second)),
		// The started report and location can arrive before the encoder's
		// first output. Wait for recorded frames, rather than stopping an
		// empty session as soon as its status says Recording.
		chromedp.Poll[chromedp.Void](`/\b[1-9]\d* frames,/.test(document.querySelector('[data-gfw-screen]').innerText)`, chromedp.WithPollingTimeout(15*time.Second)))
	type keptState struct {
		Root, Video, Playing bool
		Components           int
	}
	var kept keptState
	check(keep(chromedp.Evaluate[keptState](`({ root: window.__capture.root === document.querySelector('[data-gfw-screen]'),
		video: window.__capture.video === document.querySelector('[data-gfw-capture] video'),
		playing: !window.__capture.video.paused, components: document.querySelectorAll('[data-gfw-component]').length })`), &kept))
	if !kept.Root || !kept.Video || !kept.Playing || kept.Components != 1 {
		t.Fatalf("live refresh replaced the screen or its preview: %+v", kept)
	}

	check(clickMobileAction("Stop"),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').innerText.includes('Stopped.')`, chromedp.WithPollingTimeout(15*time.Second)))
	assertDeviceTraffic(t, traffic)
	recordings, err := capture.Recordings()
	if err != nil || len(recordings) != 1 || !recordings[0].Complete() {
		t.Fatalf("recordings = %+v, %v", recordings, err)
	}
	if info := recordings[0].Info; info.Width == 0 || !info.Location || !info.Audio {
		t.Fatalf("recording info = %+v", info)
	}
	file, err := recordings[0].Segments[0].OpenVideo()
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Logf("ffprobe not on PATH; %d byte recording not decoded", len(content))
		return
	}
	path := filepath.Join(t.TempDir(), "video.mp4")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-count_frames", "-show_entries", "stream=codec_name,nb_read_frames", "-of", "json", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v\n%s", err, out)
	}
	var probe struct {
		Streams []struct {
			Codec string `json:"codec_name"`
			Read  string `json:"nb_read_frames"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &probe); err != nil || len(probe.Streams) != 2 || probe.Streams[0].Codec != "h264" || probe.Streams[1].Codec != "opus" ||
		probe.Streams[0].Read == "0" || probe.Streams[1].Read == "0" {
		t.Fatalf("ffprobe = %s", out)
	}
}
