package files_test

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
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

	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr/battery/rtc"
	"github.com/DonaldMurillo/gofastr/core/router"
	wsstream "github.com/DonaldMurillo/gofastr/core/stream"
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
	// The queue holds a peer's whole burst: on a busy core a shorter one makes
	// the server drop the flooded peer before that peer's own limit acts.
	signaler := rtc.New(rtc.Config{Path: "/rtc/signal", MaxPeers: 24, ICEServers: ice, WS: wsstream.WSConfig{SendBuffer: 1024}, Authorize: func(q *http.Request) (rtc.Join, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.status != 0 {
			return rtc.Join{}, &rtc.HTTPError{Status: s.status}
		}
		name, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer ")
		if !ok {
			name = q.URL.Query().Get("as")
		}
		return rtc.Join{Room: "desk", PeerID: "p-" + name, User: name, DisplayName: strings.ToUpper(name)}, nil
	}})
	routes := router.New()
	signaler.Mount(routes)
	routes.Get("/page", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, s.page)
	}))
	s.http = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if name, ok := strings.CutPrefix(q.Header.Get("Authorization"), "Bearer "); ok {
			s.mu.Lock()
			s.tokens = append(s.tokens, name)
			s.mu.Unlock()
		}
		routes.ServeHTTP(w, q)
	}))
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
	defer func() {
		if t.Failed() {
			t.Logf("state: %+v", room.State())
		}
	}()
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
	if sent := settled(t, ada, ids[0]); sent.Status != files.Done || sent.Verified || sent.Done != sent.Size {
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

// slow is a source that gives its bytes in pieces with a wait in between,
// so a test can act while the file is on its way.
type slow struct {
	data  []byte
	step  int
	given int
	free  int
	wait  time.Duration
	gate  chan struct{}
	close chan struct{}
	once  sync.Once
}

func (s *slow) Read(p []byte) (int, error) {
	wait := time.After(s.wait)
	if s.given >= s.free {
		// The rest comes only when the test lets it.
		wait = nil
	}
	select {
	case <-s.gate:
	case <-s.close:
		return 0, io.ErrClosedPipe
	case <-wait:
	}
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.data[:min(s.step, len(s.data), len(p))])
	s.data = s.data[n:]
	s.given += n
	return n, nil
}

func (s *slow) Close() error {
	s.once.Do(func() { close(s.close) })
	return nil
}

// slowly returns a source and a function that lets the rest through at once.
func slowly(name string, data []byte) (files.Source, func(), *slow) {
	reader := &slow{data: data, step: 16 << 10, free: len(data) / 2, wait: 5 * time.Millisecond, gate: make(chan struct{}), close: make(chan struct{})}
	var once sync.Once
	return files.Source{Name: name, Size: int64(len(data)), Open: func() (io.ReadCloser, error) { return reader, nil }},
		func() { once.Do(func() { close(reader.gate) }) }, reader
}

func accept(t *testing.T, room *files.Room, n int) files.Transfer {
	t.Helper()
	offer := incoming(t, room, n)
	if err := room.Accept(offer.ID); err != nil {
		t.Fatal(err)
	}
	return offer
}

func moving(t *testing.T, room *files.Room, id string) {
	t.Helper()
	eventually(t, "bytes arrive", func() bool { return transferOf(room, id).Done > 0 })
}

func TestManyFilesAndSeveralDevicesAtOnce(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada, bo, cy := s.join(t, "ada"), s.join(t, "bo"), s.join(t, "cy")
	ready(t, ada, bo, cy)
	sizes := []int{0, 1, files.ChunkBytes - 1, files.ChunkBytes, files.ChunkBytes + 1, 3*files.ChunkBytes + 17, 0, 500_000}
	for len(sizes) < 100 {
		sizes = append(sizes, 1000+len(sizes))
	}
	var sources []files.Source
	want := map[string]string{}
	for i, size := range sizes {
		data := pattern(size, byte(i))
		name := fmt.Sprintf("file-%02d.bin", i)
		sources = append(sources, memory(name, data))
		want[name] = sum(data)
	}
	toBo, err := ada.Send("p-bo", sources...)
	if err != nil {
		t.Fatal(err)
	}
	toCy, err := ada.Send("p-cy", sources...)
	if err != nil {
		t.Fatal(err)
	}
	back := pattern(700_000, 99)
	toAda, err := bo.Send("p-ada", memory("back.bin", back))
	if err != nil {
		t.Fatal(err)
	}
	// Only so many offers are open at once. The rest follow as answers come.
	eventually(t, "the first offers reach Bo", func() bool { return len(bo.State().Transfers) == files.MaxOpenOffers+1 })
	time.Sleep(100 * time.Millisecond)
	if n := len(bo.State().Transfers); n != files.MaxOpenOffers+1 {
		t.Fatalf("Bo has %d transfers before answering, want %d offers and his own", n, files.MaxOpenOffers)
	}
	for _, room := range []*files.Room{bo, cy, ada} {
		go func() {
			answered := map[string]bool{}
			for range 2000 {
				for _, transfer := range room.State().Transfers {
					if transfer.Direction == files.Receiving && transfer.Status == files.Waiting && !answered[transfer.ID] {
						answered[transfer.ID] = true
						_ = room.Accept(transfer.ID)
					}
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	for _, id := range append(append(toBo, toCy...), toAda...) {
		room := ada
		if id == toAda[0] {
			room = bo
		}
		if got := settled(t, room, id); id != toAda[0] && (got.Status != files.Done || got.Verified) {
			t.Fatalf("sent %+v", got)
		}
	}
	for _, room := range []*files.Room{bo, cy} {
		got := map[string]string{}
		for _, transfer := range room.State().Transfers {
			if transfer.Direction == files.Receiving {
				if settled(t, room, transfer.ID).Status != files.Done {
					t.Fatalf("received %+v", transferOf(room, transfer.ID))
				}
				got[transfer.Name] = sum(readAll(t, transferOf(room, transfer.ID).File))
			}
		}
		if len(got) != len(want) {
			t.Fatalf("got %d files, want %d", len(got), len(want))
		}
		for name, digest := range want {
			if got[name] != digest {
				t.Fatalf("%s differs", name)
			}
		}
	}
	got := settled(t, ada, incoming(t, ada, len(sizes)*2+1).ID)
	if got.Status != files.Done || !bytes.Equal(readAll(t, got.File), back) {
		t.Fatalf("the file back to Ada: %+v", got)
	}
}

func TestTwoFilesWithOneNameBothStayAndNoLinkIsFollowed(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	base := t.TempDir()
	dir, outside := filepath.Join(base, "in"), filepath.Join(base, "outside.txt")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := os.Symlink(outside, filepath.Join(dir, "link.txt")) == nil
	ada, bo := s.join(t, "ada"), s.join(t, "bo", func(c *files.Config) { c.Dir = dir })
	ready(t, ada, bo)
	first, second := pattern(1000, 1), pattern(2000, 2)
	if _, err := ada.Send("p-bo", memory("same.txt", first), memory("same.txt", second), memory("link.txt", first)); err != nil {
		t.Fatal(err)
	}
	var got []files.Transfer
	for n := 1; n <= 3; n++ {
		got = append(got, settled(t, bo, accept(t, bo, n).ID))
	}
	// Storage without hard links, as on some phones, must not replace either.
	restore := files.NoHardLinks()
	third := pattern(3000, 3)
	if _, err := ada.Send("p-bo", memory("same.txt", third), memory("fresh.txt", third)); err != nil {
		t.Fatal(err)
	}
	again, fresh := settled(t, bo, accept(t, bo, 4).ID), settled(t, bo, accept(t, bo, 5).ID)
	restore()
	if again.Name != "same (3).txt" || fresh.Name != "fresh.txt" || !bytes.Equal(readAll(t, again.File), third) || !bytes.Equal(readAll(t, fresh.File), third) ||
		!bytes.Equal(readAll(t, got[0].File), first) || !bytes.Equal(readAll(t, got[1].File), second) {
		t.Fatalf("without hard links: %q and %q, or an older file was replaced", again.Name, fresh.Name)
	}
	if got[0].Name != "same.txt" || got[1].Name != "same (2).txt" || !bytes.Equal(readAll(t, got[0].File), first) || !bytes.Equal(readAll(t, got[1].File), second) {
		t.Fatalf("names %q and %q", got[0].Name, got[1].Name)
	}
	if !linked {
		t.Skip("this system makes no symbolic links")
	}
	if kept, _ := os.ReadFile(outside); string(kept) != "mine" || got[2].Name != "link (2).txt" || !bytes.Equal(readAll(t, got[2].File), first) {
		t.Fatalf("a symbolic link in the folder was followed: outside holds %q, the file is named %q", kept, got[2].Name)
	}
}

func TestDeclineCancelAndLimits(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	dir := filepath.Join(t.TempDir(), "in")
	free := int64(1 << 40)
	var freeMu sync.Mutex
	ada := s.join(t, "ada")
	bo := s.join(t, "bo", func(c *files.Config) {
		c.Dir, c.MaxFileBytes = dir, 5<<20
		c.Limits.FreeSpace = func() (int64, bool) { freeMu.Lock(); defer freeMu.Unlock(); return free, true }
	})
	ready(t, ada, bo)

	t.Run("an offer over the receiver's limit is declined", func(t *testing.T) {
		ids, err := ada.Send("p-bo", generated("huge.bin", 5<<20+1, 1))
		if err != nil {
			t.Fatal(err)
		}
		if got := settled(t, ada, ids[0]); got.Status != files.Declined || got.Reason == "" {
			t.Fatalf("%+v", got)
		}
		if n := len(bo.State().Transfers); n != 0 {
			t.Fatalf("Bo shows %d transfers", n)
		}
		if _, err := bo.Send("p-ada", generated("huge.bin", 5<<20+1, 1)); err == nil || !strings.Contains(err.Error(), "limit") {
			t.Fatalf("sending over the own limit: %v", err)
		}
	})
	t.Run("decline", func(t *testing.T) {
		ids, _ := ada.Send("p-bo", memory("no.bin", pattern(10, 0)))
		offer := incoming(t, bo, 1)
		if err := bo.Decline(offer.ID); err != nil {
			t.Fatal(err)
		}
		if got := settled(t, ada, ids[0]); got.Status != files.Declined || got.Done != 0 {
			t.Fatalf("%+v", got)
		}
		if err := bo.Accept(offer.ID); err == nil {
			t.Fatal("a declined offer was accepted")
		}
		_ = bo.Dismiss(offer.ID)
	})
	t.Run("a full disk is told before anything is sent", func(t *testing.T) {
		freeMu.Lock()
		free = 20 << 20
		freeMu.Unlock()
		ids, _ := ada.Send("p-bo", memory("fits-not.bin", pattern(4<<20+1, 0)))
		offer := incoming(t, bo, 1)
		err := bo.Accept(offer.ID)
		if !errors.Is(err, files.ErrDiskFull) || !strings.Contains(err.Error(), "4.0 MiB") {
			t.Fatalf("accepting without space: %v", err)
		}
		if got := transferOf(bo, offer.ID); got.Status != files.Waiting || len(listDir(t, dir)) != 0 {
			t.Fatalf("after a refused accept: %+v, folder %v", got, listDir(t, dir))
		}
		freeMu.Lock()
		free = 1 << 40
		freeMu.Unlock()
		if err := bo.Accept(offer.ID); err != nil {
			t.Fatal(err)
		}
		if got := settled(t, bo, offer.ID); got.Status != files.Done {
			t.Fatalf("%+v", got)
		}
		settled(t, ada, ids[0])
		_ = transferOf(bo, offer.ID).File.Remove()
		_ = bo.Dismiss(offer.ID)
	})
	t.Run("written bytes are not counted against the free space twice", func(t *testing.T) {
		freeMu.Lock()
		free = 16<<20 + 5<<20
		freeMu.Unlock()
		defer func() { freeMu.Lock(); free = 1 << 40; freeMu.Unlock() }()
		source, release, _ := slowly("first.bin", pattern(4<<20, 1))
		defer release()
		ids, _ := ada.Send("p-bo", source, memory("second.bin", pattern(2<<20+512<<10, 2)))
		first := accept(t, bo, 1)
		second := incoming(t, bo, 2)
		if err := bo.Accept(second.ID); !errors.Is(err, files.ErrDiskFull) {
			t.Fatalf("accepting more than fits beside a file that just started: %v", err)
		}
		eventually(t, "half of the first file is written", func() bool { return transferOf(bo, first.ID).Done >= 2<<20 })
		if err := bo.Accept(second.ID); err != nil {
			t.Fatalf("the written half of the first file is still reserved: %v", err)
		}
		release()
		for i, id := range []string{first.ID, second.ID} {
			if got := settled(t, bo, id); got.Status != files.Done {
				t.Fatalf("%+v", got)
			}
			settled(t, ada, ids[i])
			_ = transferOf(bo, id).File.Remove()
			_ = bo.Dismiss(id)
		}
	})
	t.Run("a cancel while the source opens closes it", func(t *testing.T) {
		opening, opened := make(chan struct{}), make(chan struct{})
		reader := &slow{gate: make(chan struct{}), close: make(chan struct{}), free: 0}
		ids, _ := ada.Send("p-bo", files.Source{Name: "late.bin", Size: 10, Open: func() (io.ReadCloser, error) {
			close(opening)
			<-opened
			return reader, nil
		}})
		offer := accept(t, bo, 1)
		<-opening
		if err := ada.Cancel(ids[0]); err != nil {
			t.Fatal(err)
		}
		close(opened)
		select {
		case <-reader.close:
		case <-time.After(10 * time.Second):
			t.Fatal("a source that opened after the cancel stayed open, and its reader waits forever")
		}
		settled(t, bo, offer.ID)
		_ = bo.Dismiss(offer.ID)
	})
	for _, who := range []string{"sender", "receiver"} {
		t.Run("the "+who+" cancels a running file", func(t *testing.T) {
			source, release, reader := slowly("long.bin", pattern(2<<20, 3))
			defer release()
			ids, _ := ada.Send("p-bo", source)
			offer := accept(t, bo, 1)
			moving(t, bo, offer.ID)
			if names := listDir(t, dir); len(names) != 1 || !strings.HasPrefix(names[0], ".part-") {
				t.Fatalf("a running file must have a temporary name: %v", names)
			}
			var err error
			if who == "sender" {
				err = ada.Cancel(ids[0])
			} else {
				err = bo.Cancel(offer.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			sent, got := settled(t, ada, ids[0]), settled(t, bo, offer.ID)
			if sent.Status != files.Cancelled || got.Status != files.Cancelled || sent.Reason == got.Reason || got.File != nil {
				t.Fatalf("sent %+v, received %+v", sent, got)
			}
			eventually(t, "the unfinished file is gone", func() bool { return len(listDir(t, dir)) == 0 })
			eventually(t, "the source is closed", func() bool {
				select {
				case <-reader.close:
					return true
				default:
					return false
				}
			})
			if err := bo.Cancel(offer.ID); err == nil {
				t.Fatal("cancelling twice gave no error")
			}
			_ = bo.Dismiss(offer.ID)
		})
	}
	t.Run("a file that changes while it is sent fails", func(t *testing.T) {
		short := files.Source{Name: "short.bin", Size: 1000, Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(make([]byte, 400))), nil }}
		long := files.Source{Name: "long.bin", Size: 1000, Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(make([]byte, 1001))), nil }}
		ids, _ := ada.Send("p-bo", short, long)
		for n := 1; n <= 2; n++ {
			offer := accept(t, bo, n)
			if got := settled(t, bo, offer.ID); got.Status == files.Done {
				t.Fatalf("%+v", got)
			}
			if got := settled(t, ada, ids[n-1]); got.Status != files.Failed || !strings.Contains(got.Reason, "changed") {
				t.Fatalf("%+v", got)
			}
		}
		eventually(t, "nothing is left", func() bool { return len(listDir(t, dir)) == 0 })
	})
}

func (s *server) joined(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, token := range s.tokens {
		if token == name {
			n++
		}
	}
	return n
}

func (s *server) refuse(status int) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
}

func TestTheServerEndsTheRoomWithItsOwnError(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]error{401: files.ErrSignedOut, 403: files.ErrRefused, 404: files.ErrOver, 410: files.ErrOver, 409: files.ErrFull} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			t.Parallel()
			s := newServer(t)
			var asked atomic.Int64
			s.http.Config.Handler = countRequests(s.http.Config.Handler, &asked)
			s.refuse(status)
			room := s.join(t, "ada")
			select {
			case <-room.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("the room went on")
			}
			if state := room.State(); state.Phase != files.Ended || !errors.Is(state.Err, want) {
				t.Fatalf("%+v", state)
			}
			time.Sleep(1200 * time.Millisecond)
			if n := asked.Load(); n != 1 {
				t.Fatalf("the server was asked %d times", n)
			}
			if _, err := room.Send("p-bo", memory("a", nil)); !errors.Is(err, files.ErrClosed) {
				t.Fatalf("sending in an ended room: %v", err)
			}
		})
	}
	t.Run("joined from another device", func(t *testing.T) {
		t.Parallel()
		s := newServer(t)
		first := s.join(t, "ada")
		eventually(t, "the first is in", func() bool { return first.State().Phase == files.Connected && first.State().Self == "p-ada" })
		second := s.join(t, "ada")
		eventually(t, "the first is told", func() bool {
			return errors.Is(first.State().Err, files.ErrElsewhere) && first.State().Phase == files.Ended
		})
		eventually(t, "the second is in", func() bool { return second.State().Phase == files.Connected })
	})
}

func countRequests(next http.Handler, n *atomic.Int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		next.ServeHTTP(w, r)
	})
}

func TestTheTokenGoesOnlyToTheConfiguredServer(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-token-value"
	var elsewhere atomic.Int64
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		http.Error(w, "no", http.StatusTeapot)
	}))
	t.Cleanup(other.Close)
	var asked atomic.Int64
	moved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+secret {
			asked.Add(1)
		}
		http.Redirect(w, r, other.URL+"/rtc/signal?room=desk", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(moved.Close)
	room, err := files.Join(files.Config{URL: "ws" + strings.TrimPrefix(moved.URL, "http") + "/rtc/signal?room=desk", AuthToken: secret, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(room.Close)
	eventually(t, "the redirect is reported and not followed", func() bool {
		return asked.Load() >= 2 && room.State().Err != nil && strings.Contains(room.State().Err.Error(), "307")
	})
	if n := elsewhere.Load(); n != 0 {
		t.Fatalf("the redirect was followed %d times", n)
	}
	if state := room.State(); state.Phase != files.Connecting || strings.Contains(fmt.Sprintf("%+v %v", state, state.Err), secret) {
		t.Fatalf("state: %+v", state)
	}
	for _, c := range []struct{ url, token, want string }{
		{"ws://example.com/rtc/signal?room=a", secret, "wss"},
		{"http://127.0.0.1/rtc/signal", secret, "wss"},
		{"wss://example.com/rtc/signal?room=a&token=abc", "", "credential"},
		{"wss://user:pw@example.com/rtc/signal", "", "not valid"},
		{"wss://example.com/rtc/signal#x", "", "not valid"},
		{"wss://example.com/rtc/signal", "two words", "token"},
		{"wss://example.com/rtc/signal", "line\nbreak", "token"},
	} {
		_, err := files.Join(files.Config{URL: c.url, AuthToken: c.token, Dir: t.TempDir()})
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "—") {
			t.Errorf("Join(%q): %v", c.url, err)
		}
	}
	for _, c := range []files.Config{{Label: strings.Repeat("x", 65)}, {Label: "a\tb"}, {ChannelID: 1024}, {MaxFileBytes: -1}} {
		c.URL, c.Dir = "wss://example.com/rtc/signal", t.TempDir()
		if _, err := files.Join(c); err == nil {
			t.Errorf("Join(%+v) gave no error", c)
		}
	}
}

func TestFilesGoOnWhileTheServerIsAway(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada, bo := s.join(t, "ada"), s.join(t, "bo")
	ready(t, ada, bo)
	first, releaseFirst, _ := slowly("first.bin", pattern(1<<20, 1))
	second, releaseSecond, _ := slowly("second.bin", pattern(1<<20, 2))
	defer releaseFirst()
	defer releaseSecond()
	ids, _ := ada.Send("p-bo", first, second)
	one, two := accept(t, bo, 1), accept(t, bo, 2)
	moving(t, bo, two.ID)
	s.refuse(503)
	s.cut()
	eventually(t, "both lost the server", func() bool {
		a, b := ada.State(), bo.State()
		return a.Phase == files.Reconnecting && b.Phase == files.Reconnecting && a.Err != nil && b.Err != nil
	})
	releaseFirst()
	if got := settled(t, bo, one.ID); got.Status != files.Done || bo.State().Phase != files.Reconnecting {
		t.Fatalf("the first file while the server is away: %+v in phase %s", got, bo.State().Phase)
	}
	if peers := ada.State().Peers; len(peers) != 1 || peers[0].Link != files.LinkReady {
		t.Fatalf("peers while the server is away: %+v", peers)
	}
	// The server is back. While a file runs on a healthy link nobody joins
	// anew: the server would announce a leave, and clients that close on
	// that would end the file.
	s.refuse(0)
	joins := s.joined("ada") + s.joined("bo")
	ada.Resume()
	bo.Resume()
	time.Sleep(1500 * time.Millisecond)
	if n := s.joined("ada") + s.joined("bo"); n != joins || transferOf(bo, two.ID).Status != files.Active {
		t.Fatalf("joined %d times anew during a running file, which is %+v", n-joins, transferOf(bo, two.ID))
	}
	releaseSecond()
	if got := settled(t, bo, two.ID); got.Status != files.Done || !bytes.Equal(readAll(t, got.File), pattern(1<<20, 2)) {
		t.Fatalf("%+v", got)
	}
	settled(t, ada, ids[1])
	ready(t, ada, bo)
	eventually(t, "both are back once the file is through", func() bool {
		return ada.State().Phase == files.Connected && bo.State().Phase == files.Connected && ada.State().Err == nil
	})
	// Both joined anew at about the same time, so each may see the other
	// leave and come back once more before the links settle.
	eventually(t, "a file goes through after the reconnect", func() bool {
		more, err := bo.Send("p-ada", memory("after.bin", pattern(5000, 3)))
		if err != nil {
			return false
		}
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			for _, offer := range ada.State().Transfers {
				if offer.Name == "after.bin" && offer.Status == files.Waiting {
					_ = ada.Accept(offer.ID)
				}
			}
			if got := transferOf(bo, more[0]); !got.Live() {
				return got.Status == files.Done
			}
		}
		return false
	})
}

func TestAFileGoesOnWhenOnlyThePeerLosesTheServer(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada := s.join(t, "ada")
	eventually(t, "Ada is in", func() bool { return ada.State().Phase == files.Connected })
	bo := s.join(t, "bo")
	ready(t, ada, bo)
	source, release, _ := slowly("slow.bin", pattern(1<<20, 5))
	defer release()
	ids, _ := ada.Send("p-bo", source)
	offer := accept(t, bo, 1)
	moving(t, bo, offer.ID)
	s.refuse(503)
	s.mu.Lock()
	_ = s.sockets[1].Close()
	s.mu.Unlock()
	eventually(t, "Ada sees Bo as away", func() bool { peers := ada.State().Peers; return len(peers) == 1 && peers[0].Away })
	if got := transferOf(ada, ids[0]); got.Status != files.Active {
		t.Fatalf("%+v", got)
	}
	release()
	if got := settled(t, bo, offer.ID); got.Status != files.Done {
		t.Fatalf("%+v", got)
	}
	if got := settled(t, ada, ids[0]); got.Status != files.Done {
		t.Fatalf("%+v", got)
	}
	eventually(t, "Bo is gone once the file is through", func() bool { return len(ada.State().Peers) == 0 })
	s.refuse(0)
	bo.Resume()
	ready(t, ada, bo)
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

// cuttable is a device whose path to the others a test can interrupt.
func cuttable(t *testing.T, cut *atomic.Bool) func(*files.Config) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := webrtc.NewICEUDPMux(quiet(), wire{conn, cut})
	t.Cleanup(func() { _ = mux.Close() })
	return func(c *files.Config) {
		c.Settings.SetICEUDPMux(mux)
		c.Settings.SetICETimeouts(300*time.Millisecond, 600*time.Millisecond, 100*time.Millisecond)
	}
}

func TestALostPathBetweenTwoDevices(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		grace  time.Duration
		freeze bool
		reason string
	}{
		{"a short loss is repaired and the file goes on", time.Minute, false, ""},
		{"a long loss ends the file", time.Second, false, "the connection to the device was lost"},
		{"an app that was stopped says so", time.Minute, true, "stopped in the background"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newServer(t)
			var cut atomic.Bool
			dir := filepath.Join(t.TempDir(), "in")
			grace := func(cfg *files.Config) { cfg.Limits.LinkGrace = c.grace }
			ada := s.join(t, "ada", cuttable(t, &cut), grace)
			bo := s.join(t, "bo", cuttable(t, &cut), grace, func(cfg *files.Config) { cfg.Dir = dir })
			ready(t, ada, bo)
			source, release, _ := slowly("slow.bin", pattern(1<<20, 9))
			defer release()
			ids, _ := ada.Send("p-bo", source)
			offer := accept(t, bo, 1)
			moving(t, bo, offer.ID)
			cut.Store(true)
			eventually(t, "both see the interruption", func() bool {
				a, b := ada.State().Peers, bo.State().Peers
				return len(a) == 1 && len(b) == 1 && a[0].Link != files.LinkReady && b[0].Link != files.LinkReady && a[0].Reason != "" && b[0].Reason != ""
			})
			if c.freeze {
				ada.Freeze(2 * time.Minute)
				bo.Freeze(2 * time.Minute)
			}
			if c.reason == "" {
				time.Sleep(2 * time.Second)
				if got := transferOf(bo, offer.ID); got.Status != files.Active {
					t.Fatalf("during a short loss: %+v", got)
				}
			} else {
				sent, got := settled(t, ada, ids[0]), settled(t, bo, offer.ID)
				if sent.Status != files.Failed || got.Status != files.Failed || !strings.Contains(sent.Reason, c.reason) || !strings.Contains(got.Reason, c.reason) {
					t.Fatalf("sent %+v, received %+v", sent, got)
				}
				eventually(t, "the unfinished file is gone", func() bool { return len(listDir(t, dir)) == 0 })
			}
			cut.Store(false)
			ready(t, ada, bo)
			release()
			if c.reason == "" {
				if got := settled(t, bo, offer.ID); got.Status != files.Done || !bytes.Equal(readAll(t, got.File), pattern(1<<20, 9)) {
					t.Fatalf("after the path came back: %+v", got)
				}
			}
			again, _ := ada.Send("p-bo", memory("again.bin", pattern(70_000, 1)))
			accept(t, bo, 2)
			if got := settled(t, ada, again[0]); got.Status != files.Done {
				t.Fatalf("a new file after the path came back: %+v", got)
			}
		})
	}
}

func TestPauseResumeAndANewNetwork(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	var changes atomic.Int64
	ada := s.join(t, "ada", func(c *files.Config) { c.OnChange = func() { changes.Add(1) } })
	bo := s.join(t, "bo")
	ready(t, ada, bo)
	source, release, _ := slowly("slow.bin", pattern(1<<20, 4))
	defer release()
	ids, _ := ada.Send("p-bo", source)
	offer := accept(t, bo, 1)
	moving(t, bo, offer.ID)
	before := changes.Load()
	ada.Pause()
	eventually(t, "the pause shows", func() bool { return ada.State().Paused && changes.Load() > before })
	if got := transferOf(ada, ids[0]); got.Status != files.Active {
		t.Fatalf("a pause must not cancel: %+v", got)
	}
	// The server still answers, so nobody joins anew: not on the return to
	// the screen, not on a new network, not after the process was stopped.
	ada.Resume()
	ada.NetworkChanged()
	ada.Freeze(10 * time.Second)
	eventually(t, "the return shows", func() bool { return !ada.State().Paused })
	time.Sleep(4 * time.Second)
	if n := s.joined("ada"); n != 1 || ada.State().Phase != files.Connected {
		t.Fatalf("Ada joined %d times, phase %s", n, ada.State().Phase)
	}
	if got := transferOf(bo, offer.ID); got.Status != files.Active {
		t.Fatalf("the file did not survive: %+v", got)
	}
	release()
	if got := settled(t, bo, offer.ID); got.Status != files.Done {
		t.Fatalf("%+v", got)
	}
}

func TestLeftoversOfAKilledAppAreCleaned(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	dir := filepath.Join(t.TempDir(), "in")
	ada := s.join(t, "ada")
	bo := s.join(t, "bo", func(c *files.Config) { c.Dir = dir })
	ready(t, ada, bo)
	source, release, _ := slowly("slow.bin", pattern(1<<20, 6))
	defer release()
	if _, err := ada.Send("p-bo", source); err != nil {
		t.Fatal(err)
	}
	offer := accept(t, bo, 1)
	moving(t, bo, offer.ID)
	running := listDir(t, dir)
	dead := []string{".run-0123456789abcdef.lock", ".part-0123456789abcdef-aaaa", ".part-0123456789abcdef-bbbb", ".part-ffffffffffffffff-cccc"}
	for _, name := range append(dead, "kept.txt") {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	other, err := files.Join(files.Config{URL: s.url(), AuthToken: "cy", Dir: dir, Settings: loopback()})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("this system has no file locks")
	}
	for _, name := range dead {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s of a killed app is still there", name)
		}
	}
	for _, name := range append(running, "kept.txt") {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s of a running app was removed", name)
		}
	}
	release()
	if got := settled(t, bo, offer.ID); got.Status != files.Done || !bytes.Equal(readAll(t, got.File), pattern(1<<20, 6)) {
		t.Fatalf("the running app's file: %+v", got)
	}
	other.Close()
	bo.Close()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("after both closed the folder holds %v", entries)
	}
}

func TestOnChangeMayCallTheRoomAndCloseLeavesNothingRunning(t *testing.T) {
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()
	func() {
		s := newServer(t)
		defer s.http.Close()
		dir := filepath.Join(t.TempDir(), "in")
		var bo *files.Room
		var got atomic.Pointer[files.Transfer]
		joined := make(chan struct{})
		ada := s.join(t, "ada")
		bo = s.join(t, "bo", func(c *files.Config) {
			c.Dir = dir
			c.OnChange = func() {
				<-joined
				for _, transfer := range bo.State().Transfers {
					switch transfer.Status {
					case files.Waiting:
						_ = bo.Accept(transfer.ID)
					case files.Done:
						got.Store(&transfer)
						bo.Close()
					}
				}
			}
		})
		close(joined)
		ready(t, ada, bo)
		source, release, _ := slowly("stuck.bin", pattern(1<<20, 1))
		defer release()
		if _, err := ada.Send("p-bo", memory("a.bin", pattern(200_000, 1))); err != nil {
			t.Fatal(err)
		}
		select {
		case <-bo.Done():
		case <-time.After(15 * time.Second):
			t.Fatal("Close from OnChange never finished")
		}
		if file := got.Load(); file == nil || !bytes.Equal(readAll(t, file.File), pattern(200_000, 1)) {
			t.Fatal("the file is not there after Close")
		}
		eventually(t, "Ada sees Bo leave", func() bool { return len(ada.State().Peers) == 0 })
		cy := s.join(t, "cy", func(c *files.Config) { c.Dir = dir })
		ready(t, ada, cy)
		ids, _ := ada.Send("p-cy", source)
		offer := accept(t, cy, 1)
		moving(t, cy, offer.ID)
		ada.Close()
		cy.Close()
		if a, c := transferOf(ada, ids[0]), transferOf(cy, offer.ID); a.Status != files.Cancelled || c.Live() || ada.State().Phase != files.Ended {
			t.Fatalf("after Close: sent %+v, received %+v", a, c)
		}
		if names := listDir(t, dir); len(names) != 1 || names[0] != "a.bin" {
			t.Fatalf("after Close the folder holds %v", names)
		}
		if err := cy.Accept(offer.ID); !errors.Is(err, files.ErrClosed) {
			t.Fatalf("Accept after Close: %v", err)
		}
	}()
	eventually(t, "every goroutine of the rooms ends", func() bool { return runtime.NumGoroutine() <= before+2 })
}

func TestASlowReceiverHoldsTheSenderBack(t *testing.T) {
	t.Parallel()
	s := newServer(t)
	ada, bo := s.join(t, "ada"), s.join(t, "bo")
	ready(t, ada, bo)
	const size = 48 << 20
	ids, _ := ada.Send("p-bo", generated("big.bin", size, 3))
	offer := accept(t, bo, 1)
	var ahead int64
	for transferOf(bo, offer.ID).Live() {
		ahead = max(ahead, transferOf(ada, ids[0]).Done-transferOf(bo, offer.ID).Done)
		time.Sleep(time.Millisecond)
	}
	if got := transferOf(bo, offer.ID); got.Status != files.Done || fileSum(t, got.File) != generatedSum(size, 3) {
		t.Fatalf("%+v", got)
	}
	if ahead > 12<<20 {
		t.Fatalf("the sender read %d MiB ahead of what arrived", ahead>>20)
	}
	if sent := settled(t, ada, ids[0]); sent.Speed != 0 || sent.Status != files.Done {
		t.Fatalf("%+v", sent)
	}
}

// quiet keeps the test's own packet switch from logging the cuts it makes.
func quiet() logging.LeveledLogger {
	return (&logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}).NewLogger("")
}

// TestAPickedFileIsSentAndAReceivedOneIsExported moves a file the way a
// phone app does: the picker's bytes come in through the file bridge in
// pieces, the handle is sent, and the received file leaves through the
// bridge again, as StreamExport does. RTCFILES_BIG sets the size in MiB.
func TestAPickedFileIsSentAndAReceivedOneIsExported(t *testing.T) {
	t.Parallel()
	size := int64(3<<20 + 5)
	if asked := os.Getenv("RTCFILES_BIG"); asked != "" && asked != "1" {
		var mib int64
		if _, err := fmt.Sscan(asked, &mib); err != nil || mib < 1 {
			t.Fatal("RTCFILES_BIG is 1 or a size in MiB")
		}
		size = mib<<20 + 5
	}
	const pick, export = "test-pick", "test-export"
	claim := filebridge.ClaimImport(pick, size, func(string, string) error { return nil })
	defer filebridge.Release(pick)
	if err := filebridge.BeginImport(pick, t.TempDir(), "holiday.mov", "video/quicktime"); err != nil {
		t.Fatal(err)
	}
	source, chunk := &stream{left: size, state: 11}, make([]byte, filebridge.ChunkSize)
	for {
		n, err := source.Read(chunk)
		if n > 0 {
			if err := filebridge.WriteImport(pick, chunk[:n]); err != nil {
				t.Fatal(err)
			}
		}
		if err != nil {
			break
		}
	}
	if err := filebridge.FinishImport(pick); err != nil {
		t.Fatal(err)
	}
	handle := claim.TakeImport()
	if handle == nil || handle.Info().Size != size {
		t.Fatalf("the picked file: %+v", handle)
	}
	defer handle.Close()

	s := newServer(t)
	ada, bo := s.join(t, "ada", func(c *files.Config) { c.MaxFileBytes = size }), s.join(t, "bo", func(c *files.Config) { c.MaxFileBytes = size })
	ready(t, ada, bo)
	if _, err := ada.Send("p-bo", files.FromHandle(handle)); err != nil {
		t.Fatal(err)
	}
	offer := accept(t, bo, 1)
	for transferOf(bo, offer.ID).Live() {
		time.Sleep(20 * time.Millisecond)
	}
	got := transferOf(bo, offer.ID)
	if got.Status != files.Done || !got.Verified || got.Name != "holiday.mov" || got.MediaType != "video/quicktime" {
		t.Fatalf("%+v", got)
	}

	request := got.File.Export()
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	filebridge.ClaimExport(export, request.Open)
	defer filebridge.Release(export)
	digest, total := sha256.New(), int64(0)
	for {
		n, err := filebridge.ReadExport(export, chunk)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		digest.Write(chunk[:n])
		total += int64(n)
	}
	if total != size || hex.EncodeToString(digest.Sum(nil)) != generatedSum(size, 11) {
		t.Fatalf("exported %d of %d bytes, or other bytes", total, size)
	}

	shared, err := got.File.Handle()
	if err != nil {
		t.Fatal(err)
	}
	share := sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(shared)}}
	if err := share.Validate(); (err == nil) != (size <= sharing.MaxStreamBytes) {
		t.Fatalf("sharing %d bytes: %v", size, err)
	}
	onward, _ := bo.Send("p-ada", files.FromHandle(shared))
	back := accept(t, ada, 2)
	for transferOf(ada, back.ID).Live() {
		time.Sleep(20 * time.Millisecond)
	}
	if again := transferOf(ada, back.ID); again.Status != files.Done || fileSum(t, again.File) != generatedSum(size, 11) || transferOf(bo, onward[0]).Status != files.Done {
		t.Fatalf("sending a received file on: %+v", again)
	}
	if err := shared.Close(); err != nil {
		t.Fatal(err)
	}
	if err := got.File.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := got.File.Open(); err == nil {
		t.Fatal("a removed file still opens")
	}
	if err := got.File.Remove(); err != nil {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestReceivedNamesAreMadeSafe(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ä", 200)
	for name, want := range map[string]string{
		"notes.txt":                     "notes.txt",
		"../../etc/passwd":              "_.._etc_passwd",
		`..\..\Windows\win.ini`:         "_.._Windows_win.ini",
		"/abs/path.txt":                 "_abs_path.txt",
		`C:\data\a.txt`:                 "C__data_a.txt",
		"a\x00b\nc\td.txt":              "abcd.txt",
		"invoice\u202Etxt.exe":          "invoicetxt.exe",
		"a\u200Fb\u2066c\u2069.txt":     "abc.txt",
		"a\u2028b.txt":                  "ab.txt",
		"CON":                           "_CON",
		"con.txt":                       "_con.txt",
		"nul.tar.gz":                    "_nul.tar.gz",
		"COM1.log":                      "_COM1.log",
		"lpt9":                          "_lpt9",
		"COM¹.txt":                      "_COM¹.txt",
		"console.txt":                   "console.txt",
		".hidden":                       "hidden",
		"...":                           "file",
		"":                              "file",
		"   ":                           "file",
		"trailing. . .":                 "trailing",
		"a<b>c:d\"e|f?g*h.txt":          "a_b_c_d_e_f_g_h.txt",
		"\xff\xfebad.txt":               "bad.txt",
		".part-0123456789abcdef-aaaa":   "part-0123456789abcdef-aaaa",
		".run-0123456789abcdef.lock":    "run-0123456789abcdef.lock",
		long + ".jpeg":                  strings.Repeat("ä", 57) + ".jpeg",
		"x." + strings.Repeat("y", 300): "x." + strings.Repeat("y", 118),
	} {
		got := files.SafeName(name)
		if got != want {
			t.Errorf("SafeName(%q) = %q, want %q", name, got, want)
		}
		if len(got) > 120 || got == "" || strings.ContainsAny(got, "/\\\x00") || strings.HasPrefix(got, ".") || files.SafeName(got) != got {
			t.Errorf("SafeName(%q) = %q is not a safe name", name, got)
		}
	}
}

// TestASilentServerIsReplaced uses a server that upgrades, sends a snapshot
// and then answers nothing, as a socket does whose network is gone.
func TestASilentServerIsReplaced(t *testing.T) {
	t.Parallel()
	var dials atomic.Int64
	silent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		dials.Add(1)
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		accept := sha1.Sum([]byte(q.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		snapshot := `{"type":"snapshot","payload":{"self":{"id":"p-ada","order":1},"peers":[],"iceServers":[]}}`
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(accept[:]))
		_, _ = rw.Write(append([]byte{0x81, byte(len(snapshot))}, snapshot...))
		_ = rw.Flush()
		_, _ = io.Copy(io.Discard, conn)
	}))
	t.Cleanup(silent.Close)
	room, err := files.Join(files.Config{URL: "ws" + strings.TrimPrefix(silent.URL, "http") + "/rtc/signal?room=desk", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(room.Close)
	eventually(t, "the room is in", func() bool { return room.State().Phase == files.Connected })
	time.Sleep(time.Second)
	if n := dials.Load(); n != 1 {
		t.Fatalf("dialed %d times without a reason", n)
	}
	room.Resume()
	eventually(t, "a server that answers no ping is dialed again", func() bool { return dials.Load() >= 2 })
}
