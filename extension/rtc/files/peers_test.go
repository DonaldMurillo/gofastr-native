package files_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"github.com/pion/turn/v5"
	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/extension/rtc/files"
	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
	"github.com/DonaldMurillo/gofastr/battery/rtc"
)

// stranger is a peer written by hand. It joins the room and opens the data
// channel as the format says, and then sends whatever a test tells it to.
type stranger struct {
	t      *testing.T
	socket *wsclient.Conn
	pc     *webrtc.PeerConnection
	dc     *webrtc.DataChannel
	open   chan struct{}
	closed chan struct{}
	texts  chan map[string]any
	target string
	// receives makes the stranger a plain client: it accepts what is
	// offered, counts the bytes, acknowledges, and closes its connection
	// when the room says that the other device left.
	receives atomic.Bool
	got      atomic.Int64
	left     atomic.Bool
}

func (s *server) stranger(t *testing.T, name, target string) *stranger {
	t.Helper()
	socket, err := wsclient.Dial(t.Context(), s.url(), name, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(*loopback())).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	negotiated, id := true, uint16(0)
	dc, err := pc.CreateDataChannel("files", &webrtc.DataChannelInit{Negotiated: &negotiated, ID: &id})
	if err != nil {
		t.Fatal(err)
	}
	x := &stranger{t: t, socket: socket, pc: pc, dc: dc, open: make(chan struct{}), closed: make(chan struct{}), texts: make(chan map[string]any, 4096), target: target}
	dc.OnOpen(func() { close(x.open) })
	dc.OnClose(func() { close(x.closed) })
	dc.OnMessage(func(message webrtc.DataChannelMessage) {
		var frame map[string]any
		if x.receives.Load() {
			if !message.IsString {
				x.got.Add(int64(len(message.Data) - 4))
			} else if json.Unmarshal(message.Data, &frame) == nil && frame["t"] == "offer" {
				x.text(fmt.Sprintf(`{"t":"accept","id":%q}`, frame["id"]))
			} else if frame["t"] == "done" {
				x.text(fmt.Sprintf(`{"t":"ack","id":%q,"ok":true}`, frame["id"]))
			}
			return
		}
		if message.IsString && json.Unmarshal(message.Data, &frame) == nil {
			select {
			case x.texts <- frame:
			default:
			}
		}
	})
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate != nil {
			_ = x.signal("ice", map[string]any{"candidate": candidate.ToJSON()})
		}
	})
	done := make(chan struct{})
	t.Cleanup(func() { socket.CloseImmediate(); <-done; _ = pc.Close() })
	go func() {
		defer close(done)
		for {
			raw, _, err := socket.ReadText()
			if err != nil {
				return
			}
			var message struct {
				Type    string `json:"type"`
				Payload struct {
					From string `json:"from"`
					Type string `json:"type"`
					Data struct {
						SDP       webrtc.SessionDescription `json:"sdp"`
						Candidate webrtc.ICECandidateInit   `json:"candidate"`
					} `json:"data"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(raw), &message) == nil && message.Type == "leave" && x.receives.Load() {
				x.left.Store(true)
				_ = pc.Close()
			}
			if json.Unmarshal([]byte(raw), &message) != nil || message.Type != "signal" || message.Payload.From != target {
				continue
			}
			switch data := message.Payload.Data; message.Payload.Type {
			case "ice":
				_ = pc.AddICECandidate(data.Candidate)
			case "offer":
				if pc.SetRemoteDescription(data.SDP) != nil {
					continue
				}
				answer, err := pc.CreateAnswer(nil)
				if err != nil || pc.SetLocalDescription(answer) != nil {
					return
				}
				_ = x.signal("answer", map[string]any{"sdp": pc.LocalDescription()})
			}
		}
	}()
	return x
}

func (x *stranger) signal(kind string, data any) error {
	out, err := json.Marshal(map[string]any{"kind": "signal", "to": x.target, "type": kind, "data": data})
	if err != nil {
		return err
	}
	return x.socket.WriteText(string(out))
}

func (x *stranger) ready() *stranger {
	x.t.Helper()
	select {
	case <-x.open:
	case <-time.After(15 * time.Second):
		x.t.Fatal("the stranger's channel never opened")
	}
	return x
}

func (x *stranger) text(frame string) { _ = x.dc.SendText(frame) }

func (x *stranger) offer(id, name string, size int64) {
	x.text(fmt.Sprintf(`{"t":"offer","id":%q,"name":%q,"size":%d,"mime":"text/plain"}`, id, name, size))
}

func key(id string) []byte {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return binary.BigEndian.AppendUint32(nil, h.Sum32())
}

func (x *stranger) data(id string, data []byte) { _ = x.dc.Send(append(key(id), data...)) }

// next returns the next text frame of the given type for id.
func (x *stranger) next(kind, id string) map[string]any {
	x.t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case frame := <-x.texts:
			if frame["t"] == kind && frame["id"] == id {
				return frame
			}
		case <-timeout:
			x.t.Fatalf("no %s for %s", kind, id)
		}
	}
}

func (x *stranger) none(wait time.Duration) {
	x.t.Helper()
	select {
	case frame := <-x.texts:
		x.t.Fatalf("an unexpected frame: %v", frame)
	case <-time.After(wait):
	}
}

func linkOf(room *files.Room, id string) files.Peer {
	for _, peer := range room.State().Peers {
		if peer.ID == id {
			return peer
		}
	}
	return files.Peer{}
}

func hostileRoom(t *testing.T, change ...func(*files.Config)) (*server, *files.Room, string) {
	t.Helper()
	s := newServer(t)
	dir := filepath.Join(t.TempDir(), "in")
	room := s.join(t, "ada", append([]func(*files.Config){func(c *files.Config) { c.Dir, c.MaxFileBytes = dir, 1<<20 }}, change...)...)
	eventually(t, "Ada is in", func() bool { return room.State().Phase == files.Connected })
	return s, room, dir
}

func TestAHostilePeerDamagesNothing(t *testing.T) {
	t.Parallel()
	t.Run("what it sends is checked", func(t *testing.T) {
		t.Parallel()
		s, ada, dir := hostileRoom(t)
		x := s.stranger(t, "mallory", "p-ada").ready()

		x.offer("up", "../../../outside/passwd", 5)
		got := incoming(t, ada, 1)
		if got.Name != "_.._.._outside_passwd" {
			t.Fatalf("name %q", got.Name)
		}
		if err := ada.Accept(got.ID); err != nil {
			t.Fatal(err)
		}
		x.next("accept", "up")
		x.data("up", []byte("hello"))
		x.text(`{"t":"done","id":"up","sha256":""}`)
		if ack := x.next("ack", "up"); ack["ok"] != true {
			t.Fatalf("ack %v", ack)
		}
		done := settled(t, ada, got.ID)
		if done.Status != files.Done || done.Verified || string(readAll(t, done.File)) != "hello" {
			t.Fatalf("a file without a hash: %+v", done)
		}
		if names := listDir(t, dir); len(names) != 1 || filepath.Dir(done.File.Path()) != dir {
			t.Fatalf("the file left the folder: %v, %s", names, done.File.Path())
		}
		if _, err := os.Stat(filepath.Join(dir, "..", "..", "outside")); err == nil {
			t.Fatal("a folder outside was made")
		}
		_ = done.File.Remove()

		x.offer("big", "big.bin", 1<<20+1)
		x.next("decline", "big")
		x.offer("neg", "neg.bin", -1)
		x.text(`{"t":"offer","id":"bad id!","name":"a","size":1}`)
		x.text(`{"t":"offer","id":"` + strings.Repeat("a", 65) + `","name":"a","size":1}`)
		eventually(t, "Mallory is barred for breaking the format", func() bool { return linkOf(ada, "p-mallory").Link == files.LinkBlocked })
		if peer := linkOf(ada, "p-mallory"); !strings.Contains(peer.Reason, "ignored for a while") {
			t.Fatalf("reason %q", peer.Reason)
		}
		if _, err := ada.Send("p-mallory", memory("a.bin", nil)); err != files.ErrBlocked {
			t.Fatalf("sending to a barred peer: %v", err)
		}
		if n := len(ada.State().Transfers); n != 1 {
			t.Fatalf("%d transfers after broken offers", n)
		}
	})
	for name, c := range map[string]struct {
		size   int64
		send   func(x *stranger)
		ack    any
		reason string
	}{
		"more bytes than offered are cancelled":    {5, func(x *stranger) { x.data("f", []byte("hello!")) }, nil, "more than it offered"},
		"a second chunk over the size is too much": {5, func(x *stranger) { x.data("f", []byte("hell")); x.data("f", []byte("oo")) }, nil, "more than it offered"},
		"a wrong hash is refused": {5, func(x *stranger) {
			x.data("f", []byte("hello"))
			x.text(`{"t":"done","id":"f","sha256":"` + sum([]byte("hellO")) + `"}`)
		}, false, "SHA-256"},
		"a hash that is none is refused":  {5, func(x *stranger) { x.data("f", []byte("hello")); x.text(`{"t":"done","id":"f","sha256":"abc"}`) }, false, "SHA-256"},
		"a short file is refused":         {5, func(x *stranger) { x.data("f", []byte("hell")); x.text(`{"t":"done","id":"f","sha256":""}`) }, false, "incomplete"},
		"an empty file that claims bytes": {5, func(x *stranger) { x.text(`{"t":"done","id":"f","sha256":""}`) }, false, "incomplete"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, ada, dir := hostileRoom(t)
			x := s.stranger(t, "mallory", "p-ada").ready()
			x.offer("f", "f.txt", c.size)
			offer := accept(t, ada, 1)
			x.next("accept", "f")
			c.send(x)
			if c.ack == nil {
				x.next("cancel", "f")
			} else if ack := x.next("ack", "f"); ack["ok"] != c.ack {
				t.Fatalf("ack %v", ack)
			}
			got := settled(t, ada, offer.ID)
			if got.Status != files.Failed || !strings.Contains(got.Reason, c.reason) || got.File != nil {
				t.Fatalf("%+v", got)
			}
			eventually(t, "nothing is left in the folder", func() bool { return len(listDir(t, dir)) == 0 })
		})
	}
	t.Run("data before accept", func(t *testing.T) {
		t.Parallel()
		s, ada, dir := hostileRoom(t)
		x := s.stranger(t, "mallory", "p-ada").ready()
		x.offer("f", "f.txt", 5)
		incoming(t, ada, 1)
		x.data("f", []byte("hello"))
		x.text(`{"t":"done","id":"f","sha256":""}`)
		eventually(t, "Mallory is held back", func() bool { return linkOf(ada, "p-mallory").Link == files.LinkSlow })
		x.none(300 * time.Millisecond)
		if got := ada.State().Transfers[0]; got.Status != files.Waiting || got.Done != 0 || len(listDir(t, dir)) != 0 {
			t.Fatalf("%+v, folder %v", got, listDir(t, dir))
		}
	})
	t.Run("offers are limited, a flood is slowed and then barred", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t, func(c *files.Config) { c.Limits.BarFor = 2 * time.Second })
		x := s.stranger(t, "mallory", "p-ada").ready()
		for i := range files.MaxIncomingOffers {
			x.offer(fmt.Sprint("o", i), "a.txt", 1)
		}
		x.offer("f", "one-too-many.txt", 1)
		x.next("decline", "f")
		eventually(t, "the open offers are there", func() bool { return len(ada.State().Transfers) == files.MaxIncomingOffers })
		// A person may pick more files than fit. That is no fault.
		if peer := linkOf(ada, "p-mallory"); peer.Link != files.LinkReady || peer.Reason != "" {
			t.Fatalf("after one offer too many: %+v", peer)
		}
		x.offer("o1", "again.txt", 1)
		x.next("decline", "o1")
		eventually(t, "an ID used twice holds Mallory back", func() bool {
			peer := linkOf(ada, "p-mallory")
			return peer.Link == files.LinkSlow && strings.Contains(peer.Reason, "held back")
		})
		for i := range 2000 {
			x.offer(fmt.Sprint("x", i), "a.txt", 1)
		}
		eventually(t, "Mallory is barred", func() bool { return linkOf(ada, "p-mallory").Link == files.LinkBlocked })
		select {
		case <-x.closed:
		case <-time.After(10 * time.Second):
			t.Fatal("the barred peer's channel stayed open")
		}
		if n := len(ada.State().Transfers); n != files.MaxIncomingOffers {
			t.Fatalf("%d transfers after a flood", n)
		}
		for _, transfer := range ada.State().Transfers {
			if transfer.Status != files.Failed || !strings.Contains(transfer.Reason, "ignored for a while") {
				t.Fatalf("an offer of a barred peer: %+v", transfer)
			}
		}
		eventually(t, "the bar ends and a new link is made", func() bool {
			link := linkOf(ada, "p-mallory").Link
			return link == files.LinkOpening || link == files.LinkSlow
		})
	})
	t.Run("a flood of connection messages is slowed and then barred", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t)
		x := s.stranger(t, "mallory", "p-ada").ready()
		candidate := map[string]any{"candidate": map[string]any{"candidate": "candidate:1 1 udp 1 192.0.2.1 9 typ host", "sdpMid": "0"}}
		// Fewer than the server lets through, so it is the app that acts.
		for range 200 {
			if err := x.signal("ice", candidate); err != nil {
				t.Fatal(err)
			}
		}
		// The server passes on only part of a burst, so go on until the limit acts.
		// That stays under the server's 128 a second.
		eventually(t, "Mallory is barred", func() bool {
			_ = x.signal("ice", candidate)
			return linkOf(ada, "p-mallory").Link == files.LinkBlocked
		})
	})
	t.Run("offers that are cancelled again do not fill the room", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t)
		bo := s.join(t, "bo")
		x := s.stranger(t, "mallory", "p-ada").ready()
		eventually(t, "Bo and Ada are linked", func() bool { return linkOf(bo, "p-ada").Link == files.LinkReady })
		for i := range 250 {
			id := fmt.Sprint("p", i)
			x.offer(id, "a.txt", 1)
			x.text(fmt.Sprintf(`{"t":"cancel","id":%q}`, id))
		}
		x.offer("last", "last.txt", 1)
		eventually(t, "the last offer is in", func() bool {
			transfers := ada.State().Transfers
			return len(transfers) > 0 && transfers[len(transfers)-1].Name == "last.txt"
		})
		if n := len(ada.State().Transfers); n > files.MaxPeerTransfers {
			t.Fatalf("one device holds %d entries", n)
		}
		if peer := linkOf(ada, "p-mallory"); peer.Link != files.LinkReady {
			t.Fatalf("offering and cancelling is allowed: %+v", peer)
		}
		var sources []files.Source
		for i := range files.MaxTransfers - 10 {
			sources = append(sources, memory(fmt.Sprint(i, ".bin"), nil))
		}
		if _, err := ada.Send("p-bo", sources...); err != nil {
			t.Fatalf("sending while a device's finished offers fill State: %v", err)
		}
		ids, err := bo.Send("p-ada", memory("from-bo.bin", pattern(10, 1)))
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "Bo's offer is not declined", func() bool {
			for _, transfer := range ada.State().Transfers {
				if transfer.Name == "from-bo.bin" {
					return transferOf(bo, ids[0]).Status == files.Waiting
				}
			}
			return false
		})
	})
	t.Run("a peer that closes on leave keeps its file through Resume and a new network", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t)
		x := s.stranger(t, "web", "p-ada")
		x.receives.Store(true)
		x.ready()
		source, release, _ := slowly("slow.bin", pattern(1<<20, 2))
		defer release()
		ids, _ := ada.Send("p-web", source)
		eventually(t, "bytes arrive at the peer", func() bool { return x.got.Load() > 0 })
		ada.Resume()
		ada.NetworkChanged()
		ada.Freeze(10 * time.Second)
		time.Sleep(4 * time.Second)
		if x.left.Load() || transferOf(ada, ids[0]).Status != files.Active {
			t.Fatalf("the peer saw a leave: %t, the file is %+v", x.left.Load(), transferOf(ada, ids[0]))
		}
		release()
		if got := settled(t, ada, ids[0]); got.Status != files.Done || x.got.Load() != 1<<20 {
			t.Fatalf("%+v, the peer got %d bytes", got, x.got.Load())
		}
	})
	t.Run("only so many devices get a connection", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t, func(*files.Config) {})
		for i := range files.MaxPeers + 3 {
			socket, err := wsclient.Dial(t.Context(), s.url(), fmt.Sprint("guest", i), 64*1024)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(socket.CloseImmediate)
		}
		eventually(t, "the room is full of peers", func() bool { return len(ada.State().Peers) == files.MaxPeers })
		time.Sleep(300 * time.Millisecond)
		if n := len(ada.State().Peers); n != files.MaxPeers {
			t.Fatalf("%d peers", n)
		}
	})
	t.Run("a peer that joins and leaves over and over is ignored", func(t *testing.T) {
		t.Parallel()
		s, ada, _ := hostileRoom(t)
		seen := 0
		for range 16 {
			socket, err := wsclient.Dial(t.Context(), s.url(), "mallory", 64*1024)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(60 * time.Millisecond)
			seen += len(ada.State().Peers)
			socket.CloseImmediate()
			time.Sleep(60 * time.Millisecond)
		}
		if seen < 5 || seen > 11 {
			t.Fatalf("Mallory was let in %d of 16 times", seen)
		}
		s.stranger(t, "mallory", "p-ada")
		time.Sleep(500 * time.Millisecond)
		if peers := ada.State().Peers; len(peers) != 0 {
			t.Fatalf("a peer that kept joining is back at once: %+v", peers)
		}
	})
}

// relay starts a TURN server on this computer and returns its entry for the
// room's server.
func relay(t *testing.T) rtc.ICEServer {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, err := turn.NewServer(turn.ServerConfig{
		Realm: "test",
		AuthHandler: func(request *turn.RequestAttributes) (string, []byte, bool) {
			return request.Username, turn.GenerateAuthKey(request.Username, request.Realm, "pass"), true
		},
		PacketConnConfigs: []turn.PacketConnConfig{{PacketConn: conn, RelayAddressGenerator: &turn.RelayAddressGeneratorStatic{RelayAddress: net.ParseIP("127.0.0.1"), Address: "127.0.0.1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return rtc.ICEServer{URLs: []string{"turn:" + conn.LocalAddr().String() + "?transport=udp"}, Username: "user", Credential: "pass"}
}

// onlyTo is a socket that reaches one address and nothing else.
type onlyTo struct {
	net.PacketConn
	open string
}

func (c onlyTo) WriteTo(p []byte, to net.Addr) (int, error) {
	if to.String() != c.open {
		return len(p), nil
	}
	return c.PacketConn.WriteTo(p, to)
}

func (c onlyTo) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.PacketConn.ReadFrom(p)
		if err != nil || from.String() == c.open {
			return n, from, err
		}
	}
}

// onlyToUDP is onlyTo for the sockets the stack opens to ask a server for
// its own address.
type onlyToUDP struct {
	transport.UDPConn
	open string
}

func (c onlyToUDP) WriteTo(p []byte, to net.Addr) (int, error) {
	if to.String() != c.open {
		return len(p), nil
	}
	return c.UDPConn.WriteTo(p, to)
}

func (c onlyToUDP) WriteToUDP(p []byte, to *net.UDPAddr) (int, error) { return c.WriteTo(p, to) }

func (c onlyToUDP) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.UDPConn.ReadFrom(p)
		if err != nil || from.String() == c.open {
			return n, from, err
		}
	}
}

func (c onlyToUDP) ReadFromUDP(p []byte) (int, *net.UDPAddr, error) {
	for {
		n, from, err := c.UDPConn.ReadFromUDP(p)
		if err != nil || from.String() == c.open {
			return n, from, err
		}
	}
}

type internetOnly struct {
	*stdnet.Net
	open string
}

func (n internetOnly) ListenPacket(network, address string) (net.PacketConn, error) {
	conn, err := n.Net.ListenPacket(network, address)
	if err != nil {
		return nil, err
	}
	return onlyTo{conn, n.open}, nil
}

func (n internetOnly) ListenUDP(network string, address *net.UDPAddr) (transport.UDPConn, error) {
	conn, err := n.Net.ListenUDP(network, address)
	if err != nil {
		return nil, err
	}
	return onlyToUDP{conn, n.open}, nil
}

// noLocalNetwork is a device that may not use the local network, as a phone
// whose owner did not allow it: it has addresses to offer, and every packet
// from and to them is lost. Only its way out to the relay is open.
func noLocalNetwork(t *testing.T, relay rtc.ICEServer) func(*files.Config) {
	t.Helper()
	var lost atomic.Bool
	lost.Store(true)
	cut := cuttable(t, &lost)
	outside, err := stdnet.NewNet()
	if err != nil {
		t.Fatal(err)
	}
	open := ""
	if len(relay.URLs) > 0 {
		open = strings.TrimSuffix(strings.TrimPrefix(relay.URLs[0], "turn:"), "?transport=udp")
	}
	return func(c *files.Config) {
		cut(c)
		c.Settings.SetNet(internetOnly{outside, open})
		c.Settings.SetICETimeouts(time.Second, 2*time.Second, 200*time.Millisecond)
	}
}

func TestWithoutTheLocalNetworkFilesGoThroughTheRelay(t *testing.T) {
	t.Parallel()
	t.Run("with a relay", func(t *testing.T) {
		t.Parallel()
		turn := relay(t)
		s := newServer(t, turn)
		ada, bo := s.join(t, "ada", noLocalNetwork(t, turn)), s.join(t, "bo", noLocalNetwork(t, turn))
		ready(t, ada, bo)
		eventually(t, "both say that the relay is used", func() bool {
			a, b := linkOf(ada, "p-bo"), linkOf(bo, "p-ada")
			return a.Relayed && b.Relayed && strings.Contains(a.Reason, "relay") && strings.Contains(a.Reason, "local network")
		})
		data := pattern(900_000, 4)
		ids, _ := ada.Send("p-bo", memory("relayed.bin", data))
		offer := accept(t, bo, 1)
		if got := settled(t, bo, offer.ID); got.Status != files.Done || sum(readAll(t, got.File)) != sum(data) {
			t.Fatalf("%+v", got)
		}
		settled(t, ada, ids[0])
	})
	t.Run("without a relay the link says why it is blocked", func(t *testing.T) {
		t.Parallel()
		s := newServer(t)
		ada, bo := s.join(t, "ada", noLocalNetwork(t, rtc.ICEServer{})), s.join(t, "bo", noLocalNetwork(t, rtc.ICEServer{}))
		eventually(t, "the links are blocked with a reason", func() bool {
			a, b := linkOf(ada, "p-bo"), linkOf(bo, "p-ada")
			return a.Link == files.LinkBlocked && b.Link == files.LinkBlocked && strings.Contains(a.Reason, "no relay") && strings.Contains(a.Reason, "local network")
		})
		ids, err := ada.Send("p-bo", memory("waits.bin", nil))
		if err != nil {
			t.Fatal(err)
		}
		if got := transferOf(ada, ids[0]); got.Status != files.Waiting {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("two devices in one network need no relay", func(t *testing.T) {
		t.Parallel()
		s := newServer(t, relay(t))
		ada, bo := s.join(t, "ada"), s.join(t, "bo")
		ready(t, ada, bo)
		time.Sleep(time.Second)
		if a, b := linkOf(ada, "p-bo"), linkOf(bo, "p-ada"); a.Relayed || b.Relayed || a.Reason != "" {
			t.Fatalf("a relay was used: %+v %+v", a, b)
		}
	})
}

const browserPage = `<!doctype html><script>
const log = [], sent = {}, got = {}, out = {}, inc = {}
let self, pc, dc, peer, work = Promise.resolve()
const ws = new WebSocket(location.origin.replace('http', 'ws') + '/rtc/signal?room=desk&as=web')
const signal = (type, data) => ws.send(JSON.stringify({kind: 'signal', to: peer.id, type, data}))
const hex = b => [...new Uint8Array(b)].map(x => x.toString(16).padStart(2, '0')).join('')
function key(id) {
  let h = 0x811c9dc5
  for (const c of new TextEncoder().encode(id)) h = Math.imul(h ^ c, 0x01000193) >>> 0
  return h
}
function open(info, ice) {
  peer = info
  pc = new RTCPeerConnection({iceServers: ice || []})
  dc = pc.createDataChannel('files', {negotiated: true, id: 0, ordered: true})
  dc.binaryType = 'arraybuffer'
  dc.onmessage = e => { work = work.then(() => typeof e.data === 'string' ? control(JSON.parse(e.data)) : chunk(new Uint8Array(e.data))).catch(err => log.push(String(err))) }
  pc.onicecandidate = e => e.candidate && signal('ice', {candidate: e.candidate})
  // The one that sorts first offers. The other, the polite one, waits.
  if (self.order < peer.order || self.order === peer.order && self.id < peer.id) offer()
}
async function offer() {
  await pc.setLocalDescription(await pc.createOffer())
  signal('offer', {sdp: pc.localDescription})
}
let signals = Promise.resolve()
ws.onmessage = e => { signals = signals.then(async () => {
  const m = JSON.parse(e.data), p = m.payload
  if (m.type === 'snapshot') { self = p.self; for (const x of p.peers) if (x.id !== self.id && !pc) open(x, p.iceServers) }
  if (m.type === 'join' && p.id !== self.id && !pc) open(p)
  if (m.type !== 'signal') return
  if (p.type === 'offer') {
    await pc.setRemoteDescription(p.data.sdp)
    await pc.setLocalDescription(await pc.createAnswer())
    signal('answer', {sdp: pc.localDescription})
  } else if (p.type === 'answer') await pc.setRemoteDescription(p.data.sdp)
  else if (p.type === 'ice') await pc.addIceCandidate(p.data.candidate)
}).catch(err => log.push(String(err))) }
function make(size, seed) {
  const bytes = new Uint8Array(size)
  for (let i = 0; i < size; i++) bytes[i] = (i * 7) ^ (i >> 8) ^ seed
  return bytes
}
function sendFile(id, name, size, seed, withHash) {
  out[id] = {bytes: make(size, seed), withHash}
  dc.send(JSON.stringify({t: 'offer', id, name, size, mime: 'application/octet-stream'}))
}
async function control(m) {
  if (m.t === 'accept') {
    const {bytes, withHash} = out[m.id], k = key(m.id)
    for (let at = 0; at < bytes.length; at += 65536) {
      while (dc.bufferedAmount > 1 << 20) await new Promise(r => setTimeout(r, 2))
      const part = bytes.subarray(at, at + 65536), frame = new Uint8Array(4 + part.length)
      new DataView(frame.buffer).setUint32(0, k)
      frame.set(part, 4)
      dc.send(frame)
    }
    dc.send(JSON.stringify({t: 'done', id: m.id, sha256: withHash ? hex(await crypto.subtle.digest('SHA-256', bytes)) : ''}))
  }
  if (m.t === 'ack' || m.t === 'decline') sent[m.id] = m.t === 'ack' ? m.ok : 'declined'
  if (m.t === 'offer') {
    inc[key(m.id)] = {id: m.id, name: m.name, size: m.size, parts: [], have: 0}
    dc.send(JSON.stringify({t: 'accept', id: m.id}))
  }
  if (m.t === 'done') {
    const f = inc[key(m.id)], all = new Uint8Array(f.have)
    let at = 0
    for (const part of f.parts) { all.set(part, at); at += part.length }
    const sum = hex(await crypto.subtle.digest('SHA-256', all))
    const ok = f.have === f.size && (!m.sha256 || m.sha256 === sum)
    got[f.name] = {ok, sum, size: f.have, hashed: !!m.sha256}
    dc.send(JSON.stringify({t: 'ack', id: m.id, ok}))
  }
}
function chunk(data) {
  const f = inc[new DataView(data.buffer).getUint32(0)]
  if (!f || data.length > 4 + 65536) return log.push('a bad frame')
  f.parts.push(data.subarray(4)); f.have += data.length - 4
}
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
	// Chrome keeps hiding its addresses behind mDNS names, as it does for
	// every page that has no camera or microphone access.
	options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(path), chromedp.Flag("allow-loopback-in-peer-connection", true))
	if os.Getenv("CI") != "" || os.Getuid() == 0 {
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

func page[T any](t *testing.T, ctx context.Context, script string) T {
	t.Helper()
	value, err := chromedp.Run(ctx, chromedp.Evaluate[T](script))
	if err != nil {
		t.Fatalf("%s: %v", script, err)
	}
	return value
}

func TestFilesWithChromeInBothDirections(t *testing.T) {
	t.Parallel()
	path := chromePath(t)
	for _, first := range []string{"app", "browser"} {
		t.Run(first+" joins first", func(t *testing.T) {
			t.Parallel()
			s := newServer(t)
			s.page = browserPage
			ctx := openChrome(t, path)
			everywhere := func(c *files.Config) {
				c.Settings = new(webrtc.SettingEngine)
				c.Settings.SetIncludeLoopbackCandidate(true)
			}
			var ada *files.Room
			if first == "app" {
				ada = s.join(t, "ada", everywhere)
				eventually(t, "Ada is in", func() bool { return ada.State().Phase == files.Connected })
			}
			if _, err := chromedp.Run(ctx, chromedp.Navigate(s.http.URL+"/page")); err != nil {
				t.Fatal(err)
			}
			if ada == nil {
				eventually(t, "the page is in", func() bool { return page[bool](t, ctx, `!!self?.id`) })
				ada = s.join(t, "ada", everywhere)
			}
			defer func() {
				if t.Failed() && ctx.Err() == nil {
					diagnostic, cancel := context.WithTimeout(ctx, 2*time.Second)
					defer cancel()
					state, err := chromedp.Run(diagnostic, chromedp.Evaluate[string](`JSON.stringify({
						connection: pc?.connectionState, signaling: pc?.signalingState,
						gathering: pc?.iceGatheringState, localCandidates: pc?.localDescription?.sdp.match(/^a=candidate:/gm)?.length ?? 0,
						channel: dc?.readyState, log
					})`))
					if err != nil {
						t.Logf("Chrome diagnostics: %v", err)
					} else {
						t.Logf("Chrome peer: %s", state)
					}
				}
			}()
			eventually(t, "the link is ready", func() bool { return linkOf(ada, "p-web").Link == files.LinkReady })
			if !page[bool](t, ctx, `pc.localDescription.sdp.includes('.local ')`) {
				t.Fatal("Chrome offered no mDNS name, so this test proves nothing about them")
			}
			if peer := linkOf(ada, "p-web"); peer.Relayed || peer.Reason != "" || peer.Name != "WEB" {
				t.Fatalf("%+v", peer)
			}

			const size = 3<<20 + 123
			page[chromedp.Void](t, ctx, fmt.Sprintf(`sendFile('web-1', 'from web.bin', %d, 5, true), sendFile('web-2', 'no hash.bin', 70000, 6, false), sendFile('web-3', 'empty.bin', 0, 0, true), 0`, size))
			var names []string
			for n := 1; n <= 3; n++ {
				got := settled(t, ada, accept(t, ada, n).ID)
				wantSize, seed := map[int]int{1: size, 2: 70000, 3: 0}[n], map[int]byte{1: 5, 2: 6, 3: 0}[n]
				if got.Status != files.Done || got.Verified != (n != 2) || sum(readAll(t, got.File)) != sum(pattern(wantSize, seed)) {
					t.Fatalf("from the browser: %+v", got)
				}
				names = append(names, got.Name)
			}
			if strings.Join(names, "|") != "from web.bin|no hash.bin|empty.bin" {
				t.Fatalf("names %v", names)
			}
			eventually(t, "the page got its acks", func() bool {
				return page[bool](t, ctx, `sent['web-1'] === true && sent['web-2'] === true && sent['web-3'] === true`)
			})

			data := pattern(2<<20+7, 9)
			ids, err := ada.Send("p-web", memory("to web.bin", data), memory("nothing.bin", nil))
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				if got := settled(t, ada, id); got.Status != files.Done || got.Verified {
					t.Fatalf("to the browser: %+v", got)
				}
			}
			type received struct {
				OK, Hashed bool
				Sum        string
				Size       int
			}
			at := page[map[string]received](t, ctx, `got`)
			if f := at["to web.bin"]; !f.OK || !f.Hashed || f.Sum != sum(data) || f.Size != len(data) {
				t.Fatalf("the browser got %+v", at)
			}
			if f := at["nothing.bin"]; !f.OK || f.Size != 0 {
				t.Fatalf("the browser got %+v", at)
			}
			page[chromedp.Void](t, ctx, `dc.send(JSON.stringify({t: 'offer', id: 'web-4', name: 'too big.bin', size: 5 * 2 ** 30, mime: ''})), 0`)
			eventually(t, "an offer over the limit is declined", func() bool { return page[bool](t, ctx, `sent['web-4'] === 'declined'`) })
			if log := page[[]string](t, ctx, `log`); len(log) != 0 {
				t.Fatalf("the page logged %v", log)
			}
		})
	}
}
