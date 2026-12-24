// Package voice joins a GoFastr battery/rtc room from a Go program without a
// WebView, such as a terminal app on a computer. It sends the microphone and
// plays everyone else in the room.
//
//	call, err := voice.Join(voice.Config{URL: "wss://chat.example.com/rtc/signal?room=call-1", AuthToken: token, OnChange: redraw})
//	defer call.Close()
//	call.SetMuted(true)
//
// Audio is G.711 at 8 kHz, which every WebRTC browser must support (RFC 7874),
// so no C library is needed. It sounds like a phone line. Video that others
// send is refused, and nothing here removes echo: the microphone is turned
// down while others speak louder than it, and headphones work best.
//
// Each program opens a direct connection to every other person, like the other
// extension/rtc clients. It must not be linked into a phone app: use
// extension/rtc there.
package voice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
)

const (
	maxMessageBytes = 64 * 1024
	maxSignalQueue  = 64
	maxPeers        = 16
	maxPendingICE   = 64
	maxRetries      = 8
	offerFallback   = 3 * time.Second
	closeLimit      = 3 * time.Second
	watchEvery      = 150 * time.Millisecond
)

// Reasons a call ended on its own. State.Err holds one of them, or an error of
// the last connection attempt.
var (
	ErrElsewhere = errors.New("voice: this person joined from another device")
	ErrRefused   = errors.New("voice: the server refused the connection")
	ErrFull      = errors.New("voice: the call is full")
	ErrOver      = errors.New("voice: the call is over")
)

// Config describes one call.
type Config struct {
	// URL is the signaling address with its room query. It must be wss, or ws to
	// this computer. It must not carry a credential.
	URL string
	// AuthToken is sent as a bearer token in the upgrade header.
	AuthToken string
	// Audio defaults to SystemAudio.
	Audio Audio
	// Muted starts the call with the microphone off.
	Muted bool
	// OnChange is called after State changed, from the call's own goroutine. It
	// must not block and must not call Close.
	OnChange func()
	// Settings tunes the WebRTC stack, for example its network interfaces. The
	// stack logs nothing unless Settings has a LoggerFactory.
	Settings *webrtc.SettingEngine
}

// Phase is where the connection to the room stands.
type Phase string

const (
	Connecting   Phase = "connecting"
	Connected    Phase = "connected"
	Reconnecting Phase = "reconnecting"
	Ended        Phase = "ended"
)

// Peer is someone else in the call.
type Peer struct {
	ID, User, Name string
	// Connected is true while sound can pass between you.
	Connected       bool
	Muted, Speaking bool
}

// State is a copy of what the call looks like now.
type State struct {
	Phase Phase
	Err   error
	Muted bool
	// Speaking is true while your microphone picks up speech and is not muted.
	Speaking bool
	// Microphone and Speaker are why a device is not in use, because it did not
	// open or stopped during the call. A call without a microphone goes on, and
	// the others see you as muted.
	Microphone, Speaker error
	// Peers is in the order they joined.
	Peers []Peer
}

func (s State) equal(o State) bool {
	return s.Phase == o.Phase && s.Err == o.Err && s.Muted == o.Muted && s.Speaking == o.Speaking &&
		s.Microphone == o.Microphone && s.Speaker == o.Speaker && slices.Equal(s.Peers, o.Peers)
}

// Call is one joined room. Its methods are safe from any goroutine.
type Call struct {
	cfg    Config
	api    *webrtc.API
	track  *webrtc.TrackLocalStaticSample
	guard  echoGuard
	cancel context.CancelFunc
	ctx    context.Context
	tasks  chan func()
	done   chan struct{}

	mu       sync.Mutex
	state    State
	voices   map[string]*stream
	micSpoke time.Time
	pending  []int16

	// Owned by the run goroutine.
	micOpen bool
	conn    *signalingConn
	self    peerInfo
	peers   map[string]*peer
	ice     []webrtc.ICEServer
	last    State
}

type peerInfo struct {
	ID     string `json:"id"`
	User   string `json:"user"`
	Name   string `json:"name"`
	Order  int64  `json:"order"`
	Status *struct {
		Muted bool `json:"muted"`
	} `json:"status"`
}

func (p peerInfo) muted() bool { return p.Status != nil && p.Status.Muted }

type peer struct {
	info       peerInfo
	pc         *webrtc.PeerConnection
	voice      *stream
	pending    []webrtc.ICECandidateInit
	connected  bool
	sawRemote  bool
	canReplace bool
}

type descriptionSignal struct {
	SDP webrtc.SessionDescription `json:"sdp"`
	// ReplacePeerConnection advertises that the sender can accept an offer
	// from a replacement connection after the original transport fails.
	ReplacePeerConnection bool `json:"replacePeerConnection,omitempty"`
}

// Join opens the room in the background and returns at once. Watch State for
// the outcome. The error is about the Config only.
func Join(cfg Config) (*Call, error) {
	if err := checkURL(cfg.URL); err != nil {
		return nil, err
	}
	if strings.ContainsFunc(cfg.AuthToken, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errors.New("voice: invalid auth token")
	}
	if cfg.Audio == nil {
		cfg.Audio = SystemAudio()
	}
	settings := webrtc.SettingEngine{}
	if cfg.Settings != nil {
		settings = *cfg.Settings
	}
	if settings.LoggerFactory == nil {
		// The default one writes over a terminal app's screen.
		settings.LoggerFactory = &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}
	}
	engine := new(webrtc.MediaEngine)
	for _, codec := range []webrtc.RTPCodecParameters{
		{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: SampleRate}, PayloadType: 0},
		{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMA, ClockRate: SampleRate}, PayloadType: 8},
	} {
		if err := engine.RegisterCodec(codec, webrtc.RTPCodecTypeAudio); err != nil {
			return nil, err
		}
	}
	registry := new(interceptor.Registry)
	if err := webrtc.ConfigureRTCPReports(registry); err != nil {
		return nil, err
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: SampleRate}, "audio", "voice")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Call{
		cfg:    cfg,
		api:    webrtc.NewAPI(webrtc.WithMediaEngine(engine), webrtc.WithInterceptorRegistry(registry), webrtc.WithSettingEngine(settings)),
		track:  track,
		guard:  echoGuard{gain: 1},
		cancel: cancel, ctx: ctx,
		tasks:  make(chan func(), 64),
		done:   make(chan struct{}),
		state:  State{Phase: Connecting, Muted: cfg.Muted},
		voices: map[string]*stream{},
		peers:  map[string]*peer{},
	}
	go c.run()
	return c, nil
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("voice: invalid signaling address")
	}
	for key := range u.Query() {
		switch strings.ToLower(key) {
		case "token", "access_token", "auth_token", "auth", "key", "apikey", "api_key", "secret", "password", "jwt", "session", "bearer":
			return errors.New("voice: the signaling address must not carry a credential")
		}
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme == "wss" || u.Scheme == "ws" && (host == "localhost" || ip != nil && ip.IsLoopback()) {
		return nil
	}
	return errors.New("voice: a call needs wss, or ws to this computer")
}

// State returns the current state.
func (c *Call) State() State {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.state
	s.Speaking = !s.Muted && !c.micSpoke.IsZero() && now.Sub(c.micSpoke) < speechHold
	s.Peers = slices.Clone(s.Peers)
	for i := range s.Peers {
		if v := c.voices[s.Peers[i].ID]; v != nil {
			s.Peers[i].Speaking = v.speaking(now)
		}
	}
	return s
}

// SetMuted turns the microphone off or on. The microphone stays open while
// muted, and only silence is sent.
func (c *Call) SetMuted(muted bool) {
	c.mu.Lock()
	changed := c.state.Muted != muted
	c.state.Muted = muted
	c.mu.Unlock()
	if changed {
		c.do(c.sendStatus)
	}
}

// Close leaves the room, closes the devices and waits for both. It waits at
// most three seconds for a device that does not answer. That device is closed
// as soon as it does, and no sound is sent or played after Close.
func (c *Call) Close() {
	c.cancel()
	<-c.done
}

// Done is closed when the call is over, with the same limit as Close.
func (c *Call) Done() <-chan struct{} { return c.done }

func (c *Call) do(task func()) {
	select {
	case c.tasks <- task:
	case <-c.ctx.Done():
	}
}

func (c *Call) update(change func(*State)) {
	c.mu.Lock()
	change(&c.state)
	c.mu.Unlock()
}

func (c *Call) run() {
	defer close(c.done)
	devices := []<-chan struct{}{
		c.device(func() (io.Closer, error) { return c.cfg.Audio.Capture(c.heard) }, func(err error) {
			c.micOpen = err == nil
			c.update(func(s *State) { s.Microphone = err })
			c.sendStatus()
		}),
		c.device(func() (io.Closer, error) { return c.cfg.Audio.Play(c.fill) }, func(err error) {
			c.update(func(s *State) { s.Speaker = err })
		}),
	}
	go c.connect()
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for c.ctx.Err() == nil {
		select {
		case <-c.ctx.Done():
		case task := <-c.tasks:
			task()
		case <-tick.C:
		}
		c.report()
	}
	for _, p := range c.peers {
		_ = p.pc.Close()
	}
	limit, stop := context.WithTimeout(context.Background(), closeLimit)
	defer stop()
	for _, closed := range devices {
		select {
		case <-closed:
		case <-limit.Done():
		}
	}
	c.update(func(s *State) { s.Phase, s.Peers = Ended, nil })
	c.report()
}

func (c *Call) report() {
	if s := c.State(); !s.equal(c.last) {
		c.last = s
		if c.cfg.OnChange != nil {
			c.cfg.OnChange()
		}
	}
}

// device opens a microphone or speaker and closes it when the call ends. Each
// has its own goroutine, so one that hangs keeps neither the call waiting nor
// the other device open. The channel is closed once the device is.
func (c *Call) device(open func() (io.Closer, error), opened func(error)) <-chan struct{} {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		device, err := open()
		c.do(func() { opened(err) })
		if device == nil {
			return
		}
		var lost <-chan error
		if d, ok := device.(interface{ Lost() <-chan error }); ok {
			lost = d.Lost()
		}
		select {
		case <-c.ctx.Done():
		case err := <-lost:
			c.do(func() { opened(err) })
		}
		_ = device.Close()
	}()
	return closed
}

func (c *Call) heard(pcm []int16) {
	if c.ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	c.pending = append(c.pending, pcm...)
	muted := c.state.Muted
	var frames [][]int16
	for len(c.pending) >= FrameSamples {
		frames = append(frames, slices.Clone(c.pending[:FrameSamples]))
		c.pending = append(c.pending[:0], c.pending[FrameSamples:]...)
	}
	c.mu.Unlock()
	for _, frame := range frames {
		if muted {
			clear(frame)
		}
		c.guard.apply(frame, time.Now())
		if rms(frame) > speechRMS {
			c.mu.Lock()
			c.micSpoke = time.Now()
			c.mu.Unlock()
		}
		data := make([]byte, len(frame))
		for i, v := range frame {
			data[i] = encodeULaw(v)
		}
		_ = c.track.WriteSample(media.Sample{Data: data, Duration: 20 * time.Millisecond})
	}
}

func (c *Call) fill(pcm []int16) {
	if c.ctx.Err() != nil {
		clear(pcm)
		return
	}
	now := time.Now()
	sum := make([]int32, len(pcm))
	c.mu.Lock()
	for _, v := range c.voices {
		v.add(sum, now)
	}
	c.mu.Unlock()
	for i, v := range sum {
		pcm[i] = int16(max(-32768, min(32767, v)))
	}
	c.guard.heard(rms(pcm), now)
}

type signalingConn struct {
	socket   *wsclient.Conn
	outbound chan string
	writing  sync.Mutex
}

func (s *signalingConn) write(ctx context.Context, done <-chan struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case text := <-s.outbound:
			s.writing.Lock()
			err := s.socket.WriteText(text)
			s.writing.Unlock()
			if err != nil {
				s.socket.CloseImmediate()
				return
			}
		}
	}
}

func (s *signalingConn) hangup() {
	if !s.writing.TryLock() {
		// An in-flight write can be waiting on the server. Close the socket
		// directly to release it.
		s.socket.CloseImmediate()
		return
	}
	defer s.writing.Unlock()
	s.socket.CloseWithCode(1000, "hangup")
}

// connect keeps the room's socket open. Sound goes on between people while it
// reconnects.
func (c *Call) connect() {
	for retry := 0; ; retry++ {
		conn, err := wsclient.Dial(c.ctx, c.cfg.URL, c.cfg.AuthToken, maxMessageBytes)
		code := 1006
		if err == nil {
			link := &signalingConn{socket: conn, outbound: make(chan string, maxSignalQueue)}
			stop := context.AfterFunc(c.ctx, link.hangup)
			connDone, writerDone := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(writerDone)
				link.write(c.ctx, connDone)
			}()
			c.do(func() { c.conn = link })
			for {
				text, closed, readErr := conn.ReadText()
				if readErr != nil {
					code, err = closed, readErr
					break
				}
				if message := decodeSignal(text); message != nil {
					retry = 0
					c.do(func() { c.receive(message) })
				}
			}
			stop()
			close(connDone)
			conn.CloseImmediate()
			<-writerDone
			c.do(func() {
				if c.conn == link {
					c.conn = nil
				}
			})
		} else if refused := (*wsclient.HandshakeError)(nil); errors.As(err, &refused) {
			code = 4000 + refused.StatusCode
		}
		if c.ctx.Err() != nil {
			return
		}
		if final := finalReason(code); final != nil {
			c.fail(final)
			return
		}
		if retry >= maxRetries {
			c.fail(fmt.Errorf("voice: no connection to the call: %w", err))
			return
		}
		c.do(func() {
			c.update(func(s *State) {
				if s.Phase == Connected {
					s.Phase = Reconnecting
				}
			})
		})
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(min(500*time.Millisecond<<retry, 8*time.Second)):
		}
	}
}

func finalReason(code int) error {
	switch code {
	case 1000:
		return ErrElsewhere
	case 4409:
		return ErrFull
	case 4404, 4410:
		return ErrOver
	}
	if code >= 4400 && code < 4500 {
		return ErrRefused
	}
	return nil
}

func (c *Call) fail(err error) {
	c.update(func(s *State) { s.Err = err })
	c.cancel()
}

func (c *Call) send(message map[string]any) {
	if c.conn == nil {
		return
	}
	data, err := json.Marshal(message)
	if err != nil {
		return
	}
	select {
	case c.conn.outbound <- string(data):
	default:
		// Missing a signal can leave peers waiting for an answer. Reconnect
		// for a fresh snapshot rather than dropping a message silently.
		go c.conn.socket.CloseImmediate()
		c.conn = nil
	}
}

func (c *Call) signal(to, kind string, data any) {
	c.send(map[string]any{"kind": "signal", "to": to, "type": kind, "data": data})
}

func (c *Call) sendStatus() {
	s := c.State()
	c.send(map[string]any{"kind": "status", "data": map[string]bool{"muted": s.Muted || !c.micOpen, "video": false, "sharing": false}})
}

type signalMessage struct {
	Type    string `json:"type"`
	Payload *struct {
		peerInfo
		Self       *peerInfo          `json:"self"`
		Peers      []peerInfo         `json:"peers"`
		ICEServers []webrtc.ICEServer `json:"iceServers"`
		From       string             `json:"from"`
		Type       string             `json:"type"`
		Data       json.RawMessage    `json:"data"`
	} `json:"payload"`
}

func decodeSignal(text string) *signalMessage {
	var message signalMessage
	if json.Unmarshal([]byte(text), &message) != nil || message.Payload == nil {
		return nil
	}
	switch message.Type {
	case "snapshot":
		if message.Payload.Self == nil || message.Payload.Self.ID == "" {
			return nil
		}
	case "join", "leave", "status":
		if message.Payload.ID == "" {
			return nil
		}
	case "signal":
		if message.Payload.From == "" || message.Payload.Type == "" {
			return nil
		}
	case "roster", "iceServers":
	default:
		return nil
	}
	return &message
}

func (c *Call) receive(message *signalMessage) {
	p := message.Payload
	switch message.Type {
	case "snapshot":
		if c.self.ID != "" && c.self.Order != p.Self.Order {
			for id := range c.peers {
				c.remove(id)
			}
		}
		c.self, c.ice = *p.Self, p.ICEServers
		c.update(func(s *State) { s.Phase = Connected })
		c.roster(p.Peers)
		c.sendStatus()
	case "roster":
		c.roster(p.Peers)
	case "join":
		c.add(p.peerInfo)
	case "leave":
		c.remove(p.ID)
	case "status":
		if known := c.peers[p.ID]; known != nil {
			known.info.Status = p.Status
		}
	case "iceServers":
		c.ice = p.ICEServers
		for _, known := range c.peers {
			_ = known.pc.SetConfiguration(webrtc.Configuration{ICEServers: c.ice})
		}
	case "signal":
		c.relayed(p.From, p.Type, p.Data)
	}
	c.publish()
}

func (c *Call) publish() {
	list := make([]*peer, 0, len(c.peers))
	for _, p := range c.peers {
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b *peer) int {
		if a.info.Order != b.info.Order {
			return int(max(-1, min(1, a.info.Order-b.info.Order)))
		}
		return strings.Compare(a.info.ID, b.info.ID)
	})
	out := make([]Peer, len(list))
	for i, p := range list {
		out[i] = Peer{ID: p.info.ID, User: p.info.User, Name: p.info.Name, Connected: p.connected, Muted: p.info.muted()}
	}
	c.update(func(s *State) { s.Peers = out })
}

func (c *Call) roster(infos []peerInfo) {
	listed := map[string]bool{}
	for _, info := range infos {
		listed[info.ID] = true
		c.add(info)
	}
	for id := range c.peers {
		if !listed[id] {
			c.remove(id)
		}
	}
}

// yields reports whether this side gives way when both offer at once. The
// newcomer gives way, and whoever was there first makes the first offer.
func (c *Call) yields(info peerInfo) bool {
	return info.Order < c.self.Order || info.Order == c.self.Order && info.ID < c.self.ID
}

func (c *Call) add(info peerInfo) {
	if info.ID == "" || info.ID == c.self.ID {
		return
	}
	if known := c.peers[info.ID]; known != nil {
		if known.info.Order == info.Order {
			if info.Status == nil {
				info.Status = known.info.Status
			}
			known.info = info
			return
		}
		c.remove(info.ID)
	}
	if len(c.peers) >= maxPeers {
		return
	}
	p := &peer{info: info}
	if c.open(p) != nil {
		return
	}
	c.peers[info.ID] = p
	if !c.yields(info) {
		c.offer(p, false)
		return
	}
	pc := p.pc
	time.AfterFunc(offerFallback, func() {
		c.do(func() {
			if p.pc == pc && !p.sawRemote && c.peers[info.ID] == p {
				c.offer(p, false)
			}
		})
	})
}

func (c *Call) remove(id string) {
	if p := c.peers[id]; p != nil {
		delete(c.peers, id)
		_ = p.pc.Close()
		c.mu.Lock()
		delete(c.voices, id)
		c.mu.Unlock()
	}
}

// open gives p a new connection, in place of the one it may have.
func (c *Call) open(p *peer) error {
	pc, err := c.api.NewPeerConnection(webrtc.Configuration{ICEServers: c.ice})
	if err != nil {
		if pc, err = c.api.NewPeerConnection(webrtc.Configuration{}); err != nil {
			return err
		}
	}
	sender, err := pc.AddTrack(c.track)
	if err != nil {
		_ = pc.Close()
		return err
	}
	go func() {
		buf := make([]byte, 1500)
		for {
			if _, _, err := sender.Read(buf); err != nil {
				return
			}
		}
	}()
	if p.pc != nil {
		_ = p.pc.Close()
	}
	p.pc, p.voice, p.pending, p.connected, p.sawRemote = pc, new(stream), nil, false, false
	c.mu.Lock()
	c.voices[p.info.ID] = p.voice
	c.mu.Unlock()
	voice := p.voice
	pc.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) { listen(remote, voice) })
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}
		c.do(func() {
			if p.pc == pc {
				c.signal(p.info.ID, "ice", map[string]any{"candidate": candidate.ToJSON()})
			}
		})
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		c.do(func() {
			if p.pc != pc {
				return
			}
			p.connected = state == webrtc.PeerConnectionStateConnected
			if state == webrtc.PeerConnectionStateFailed {
				c.recoverPeer(p)
			}
			c.publish()
		})
	})
	return nil
}

// recoverPeer gives the other side a chance to offer first when it has
// priority. Only replace a connection if the peer advertised support.
// Older clients expect an ICE restart on the established connection.
func (c *Call) recoverPeer(p *peer) {
	pc := p.pc
	again := func() {
		if c.peers[p.info.ID] != p || p.pc != pc || pc.ConnectionState() != webrtc.PeerConnectionStateFailed {
			return
		}
		if !p.canReplace {
			c.offer(p, true)
			return
		}
		if c.open(p) == nil {
			c.offer(p, false)
			c.publish()
		}
	}
	if c.yields(p.info) {
		time.AfterFunc(offerFallback, func() { c.do(again) })
		return
	}
	again()
}

func listen(remote *webrtc.TrackRemote, voice *stream) {
	decode := decodeULaw
	if strings.EqualFold(remote.Codec().MimeType, webrtc.MimeTypePCMA) {
		decode = decodeALaw
	}
	for {
		packet, _, err := remote.ReadRTP()
		if err != nil {
			return
		}
		if len(packet.Payload) == 0 || len(packet.Payload) > maxDepth {
			continue
		}
		pcm := make([]int16, len(packet.Payload))
		for i, b := range packet.Payload {
			pcm[i] = decode(b)
		}
		voice.push(packet.Timestamp, pcm)
	}
}

func (c *Call) offer(p *peer, restartICE bool) {
	if p.pc.SignalingState() != webrtc.SignalingStateStable {
		return
	}
	offer, err := p.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: restartICE})
	if err != nil || p.pc.SetLocalDescription(offer) != nil {
		return
	}
	c.signal(p.info.ID, "offer", descriptionSignal{SDP: *p.pc.LocalDescription(), ReplacePeerConnection: true})
}

func (c *Call) relayed(from, kind string, data json.RawMessage) {
	p := c.peers[from]
	if p == nil {
		return
	}
	switch kind {
	case "offer", "answer":
		var body descriptionSignal
		if json.Unmarshal(data, &body) != nil || body.SDP.Type.String() != kind {
			return
		}
		p.sawRemote = true
		if kind == "offer" {
			c.answer(p, body)
		} else if p.pc.SignalingState() == webrtc.SignalingStateHaveLocalOffer && p.pc.SetRemoteDescription(body.SDP) == nil {
			p.canReplace = body.ReplacePeerConnection
			p.flush()
		}
	case "ice":
		var body struct {
			Candidate webrtc.ICECandidateInit `json:"candidate"`
		}
		if json.Unmarshal(data, &body) != nil {
			return
		}
		if p.pc.RemoteDescription() != nil {
			_ = p.pc.AddICECandidate(body.Candidate)
		} else if len(p.pending) < maxPendingICE {
			p.pending = append(p.pending, body.Candidate)
		}
	}
}

func (p *peer) flush() {
	for _, candidate := range p.pending {
		_ = p.pc.AddICECandidate(candidate)
	}
	p.pending = nil
}

func (c *Call) answer(p *peer, body descriptionSignal) {
	offer := body.SDP
	busy := p.pc.SignalingState() != webrtc.SignalingStateStable
	if busy && !c.yields(p.info) {
		return
	}
	// A page that was reloaded offers from a new connection, which the old one
	// here cannot take.
	replaced := p.pc.RemoteDescription() != nil && fingerprint(p.pc.RemoteDescription().SDP) != fingerprint(offer.SDP)
	if busy || replaced {
		pending := p.pending
		if c.open(p) != nil {
			return
		}
		p.pending, p.sawRemote = pending, true
	}
	if p.pc.SetRemoteDescription(offer) != nil {
		return
	}
	p.canReplace = body.ReplacePeerConnection
	refuseVideo(p.pc)
	p.flush()
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil || p.pc.SetLocalDescription(answer) != nil {
		return
	}
	c.signal(p.info.ID, "answer", descriptionSignal{SDP: *p.pc.LocalDescription(), ReplacePeerConnection: true})
}

// refuseVideo stops what the other side offered besides sound. Left as it is,
// the connection could answer but never again make an offer of its own: it
// wants to receive video, has no codec for it, and CreateOffer gives up.
func refuseVideo(pc *webrtc.PeerConnection) {
	for _, transceiver := range pc.GetTransceivers() {
		if transceiver.Kind() == webrtc.RTPCodecTypeVideo {
			_ = transceiver.Stop()
		}
	}
}

func fingerprint(sdp string) string {
	_, rest, _ := strings.Cut(sdp, "a=fingerprint:")
	line, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(line)
}
