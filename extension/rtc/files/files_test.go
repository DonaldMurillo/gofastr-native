package files_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/files"
	"github.com/DonaldMurillo/gofastr/battery/rtc"
	"github.com/DonaldMurillo/gofastr/core/router"
)

type server struct {
	http    *httptest.Server
	mu      sync.Mutex
	status  int
	page    string
	sockets []net.Conn
	tokens  []string
	ice     []rtc.ICEServer
}

func newServer(t *testing.T, ice ...rtc.ICEServer) *server {
	t.Helper()
	s := &server{ice: ice}
	signaler := rtc.New(rtc.Config{Path: "/rtc/signal", MaxPeers: 6, ICEServers: ice, Authorize: func(q *http.Request) (rtc.Join, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.status != 0 {
			return rtc.Join{}, &rtc.HTTPError{Status: s.status}
		}
		name, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
		if !ok {
			name = q.URL.Query().Get("as")
		}
		s.tokens = append(s.tokens, name)
		return rtc.Join{Room: "desk", PeerID: "p-" + name, User: name, DisplayName: strings.ToUpper(name)}, nil
	}})
	routes := router.New()
	signaler.Mount(routes)
	routes.Get("/page", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, s.page)
	}))
	s.http = httptest.NewUnstartedServer(routes)
	s.http.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateHijacked {
			s.mu.Lock()
			s.sockets = append(s.sockets, conn)
			s.mu.Unlock()
		}
	}
	s.http.Start()
	t.Cleanup(func() { signaler.Close(); s.http.Close() })
	return s
}

func (s *server) url() string {
	return "ws" + strings.TrimPrefix(s.http.URL, "http") + "/rtc/signal?room=desk"
}

// cut drops every signaling socket, as a server restart would.
func (s *server) cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, socket := range s.sockets {
		_ = socket.Close()
	}
	s.sockets = nil
}

func loopback() *webrtc.SettingEngine {
	settings := new(webrtc.SettingEngine)
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	settings.SetInterfaceFilter(func(name string) bool { return strings.HasPrefix(name, "lo") })
	return settings
}

func (s *server) join(t *testing.T, name string, change ...func(*files.Config)) *files.Room {
	t.Helper()
	cfg := files.Config{URL: s.url(), AuthToken: name, Dir: filepath.Join(t.TempDir(), "in"), Settings: loopback()}
	for _, edit := range change {
		edit(&cfg)
	}
	room, err := files.Join(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(room.Close)
	return room
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func ready(t *testing.T, rooms ...*files.Room) {
	t.Helper()
	eventually(t, "every device has a ready link to every other", func() bool {
		for _, room := range rooms {
			state := room.State()
			if len(state.Peers) != len(rooms)-1 {
				return false
			}
			for _, peer := range state.Peers {
				if peer.Link != files.LinkReady {
					return false
				}
			}
		}
		return true
	})
}

func transferOf(room *files.Room, id string) files.Transfer {
	for _, transfer := range room.State().Transfers {
		if transfer.ID == id {
			return transfer
		}
	}
	return files.Transfer{}
}

// incoming waits for the n-th transfer of a room and returns it.
func incoming(t *testing.T, room *files.Room, n int) files.Transfer {
	t.Helper()
	var found files.Transfer
	eventually(t, fmt.Sprintf("transfer %d shows up", n), func() bool {
		transfers := room.State().Transfers
		if len(transfers) < n {
			return false
		}
		found = transfers[n-1]
		return true
	})
	return found
}

func settled(t *testing.T, room *files.Room, id string) files.Transfer {
	t.Helper()
	eventually(t, "transfer "+id+" is over", func() bool { return !transferOf(room, id).Live() })
	return transferOf(room, id)
}

func pattern(size int, seed byte) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i*7) ^ byte(i>>8) ^ seed
	}
	return data
}

func memory(name string, data []byte) files.Source {
	return files.Source{Name: name, MediaType: "application/x-test", Size: int64(len(data)), Open: func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}}
}

func readAll(t *testing.T, file *files.Received) []byte {
	t.Helper()
	if file == nil {
		t.Fatal("no received file")
	}
	reader, err := file.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".lock") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestAFileGoesFromOneDeviceToAnother(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	dir := filepath.Join(t.TempDir(), "in")
	ada := s.join(t, "ada")
	bo := s.join(t, "bo", func(c *files.Config) { c.Dir = dir })
	ready(t, ada, bo)
	data := pattern(300_000, 1)
	ids, err := ada.Send("p-bo", memory("notes.bin", data))
	if err != nil {
		t.Fatal(err)
	}
	offer := incoming(t, bo, 1)
	if offer.Status != files.Waiting || offer.Direction != files.Receiving || offer.Name != "notes.bin" || offer.Size != int64(len(data)) || offer.Peer != "p-ada" || offer.PeerName != "ADA" || offer.MediaType != "application/x-test" {
		t.Fatalf("offer: %+v", offer)
	}
	if sent := transferOf(ada, ids[0]); sent.Status != files.Waiting || sent.Done != 0 {
		t.Fatalf("nothing may be sent before accept: %+v", sent)
	}
	if names := listDir(t, dir); len(names) != 0 {
		t.Fatalf("files before accept: %v", names)
	}
	if err := bo.Accept(offer.ID); err != nil {
		t.Fatal(err)
	}
	got := settled(t, bo, offer.ID)
	if got.Status != files.Done || !got.Verified || got.Done != got.Size || got.File == nil {
		t.Fatalf("received: %+v", got)
	}
	if !bytes.Equal(readAll(t, got.File), data) {
		t.Fatal("the received bytes differ")
	}
	if sent := settled(t, ada, ids[0]); sent.Status != files.Done || !sent.Verified || sent.Done != sent.Size {
		t.Fatalf("sent: %+v", sent)
	}
	if names := listDir(t, dir); len(names) != 1 || names[0] != "notes.bin" {
		t.Fatalf("folder: %v", names)
	}
	if got.File.Path() != filepath.Join(dir, "notes.bin") {
		t.Fatalf("path: %s", got.File.Path())
	}
	if err := bo.Dismiss(offer.ID); err != nil {
		t.Fatal(err)
	}
	if len(bo.State().Transfers) != 0 || !bytes.Equal(readAll(t, got.File), data) {
		t.Fatal("a dismissed transfer keeps its file and leaves State")
	}
	if err := got.File.Remove(); err != nil {
		t.Fatal(err)
	}
	if names := listDir(t, dir); len(names) != 0 {
		t.Fatalf("after Remove: %v", names)
	}
}

// stream makes size bytes without holding them, the same for the same seed.
type stream struct {
	left  int64
	state uint64
}

func (s *stream) Read(p []byte) (int, error) {
	if s.left == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), s.left))
	for i := 0; i < n; i += 8 {
		s.state = s.state*6364136223846793005 + 1442695040888963407
		v := s.state
		for j := i; j < min(i+8, n); j++ {
			p[j] = byte(v)
			v >>= 8
		}
	}
	s.left -= int64(n)
	return n, nil
}

func generated(name string, size int64, seed uint64) files.Source {
	return files.Source{Name: name, Size: size, Open: func() (io.ReadCloser, error) {
		return io.NopCloser(&stream{left: size, state: seed}), nil
	}}
}

func generatedSum(size int64, seed uint64) string {
	digest := sha256.New()
	_, _ = io.Copy(digest, &stream{left: size, state: seed})
	return hex.EncodeToString(digest.Sum(nil))
}

func fileSum(t *testing.T, file *files.Received) string {
	t.Helper()
	reader, err := file.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, reader); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

// TestOneGiBOverLoopback measures speed and memory. It needs time and disk,
// so it runs only when asked: RTCFILES_BIG=1, or a size in MiB.
func TestOneGiBOverLoopback(t *testing.T) {
	size := int64(1 << 30)
	switch asked := os.Getenv("RTCFILES_BIG"); asked {
	case "":
		t.Skip("set RTCFILES_BIG=1 to send 1 GiB over loopback")
	case "1":
	default:
		var mib int64
		if _, err := fmt.Sscan(asked, &mib); err != nil || mib < 1 {
			t.Fatal("RTCFILES_BIG is 1 or a size in MiB")
		}
		size = mib << 20
	}
	s := newServer(t)
	ada, bo := s.join(t, "ada"), s.join(t, "bo")
	ready(t, ada, bo)
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var peak atomic.Uint64
	stop := make(chan struct{})
	go func() {
		var now runtime.MemStats
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
				runtime.ReadMemStats(&now)
				if now.HeapInuse > peak.Load() {
					peak.Store(now.HeapInuse)
				}
			}
		}
	}()
	start := time.Now()
	ids, err := ada.Send("p-bo", generated("big.bin", size, 7))
	if err != nil {
		t.Fatal(err)
	}
	offer := incoming(t, bo, 1)
	if err := bo.Accept(offer.ID); err != nil {
		t.Fatal(err)
	}
	for transferOf(bo, offer.ID).Live() || transferOf(ada, ids[0]).Live() {
		time.Sleep(20 * time.Millisecond)
		if time.Since(start) > 30*time.Minute {
			t.Fatal("too slow")
		}
	}
	took := time.Since(start)
	close(stop)
	got := transferOf(bo, offer.ID)
	if got.Status != files.Done || !got.Verified || transferOf(ada, ids[0]).Status != files.Done {
		t.Fatalf("received %+v, sent %+v", got, transferOf(ada, ids[0]))
	}
	if fileSum(t, got.File) != generatedSum(size, 7) {
		t.Fatal("the received bytes differ")
	}
	var rss string
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		for line := range strings.Lines(string(status)) {
			if strings.HasPrefix(line, "VmHWM:") {
				rss = strings.Join(strings.Fields(line)[1:], " ")
			}
		}
	}
	t.Logf("%d MiB in %s: %.1f MiB/s. Heap in use before %.1f MiB, peak %.1f MiB (both devices in this process). Peak resident memory of the process: %s",
		size>>20, took.Round(time.Millisecond), float64(size>>20)/took.Seconds(), float64(before.HeapInuse)/(1<<20), float64(peak.Load())/(1<<20), rss)
	if grown := int64(peak.Load()) - int64(before.HeapInuse); grown > 64<<20 {
		t.Fatalf("the heap grew by %d MiB while a file went through", grown>>20)
	}
}
