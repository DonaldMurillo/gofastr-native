package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/DonaldMurillo/gofastr-native/internal/rtcroom"
	"github.com/DonaldMurillo/gofastr-native/internal/wsclient"
)

const (
	maxMessageBytes = 64 * 1024
	maxSignalQueue  = 64
	maxPendingICE   = 64
	maxSDPBytes     = 48 * 1024
	maxCandidate    = 4 * 1024
	offerFallback   = 3 * time.Second
	tickEvery       = 500 * time.Millisecond
	slowAfter       = 10 * time.Second
	staleOffer      = 5 * time.Second
	// politeWait is longer than staleOffer, so an offer of the other side
	// that was lost arrives again before the polite side makes its own.
	politeWait = 8 * time.Second
	// pingWait is how long the server has to answer a ping.
	pingWait  = 3 * time.Second
	awayGrace = 10 * time.Second
	// frozenGap is a pause in the room's own clock that only a stopped
	// process explains.
	frozenGap = 5 * time.Second
	maxBars   = 256
	// readersPerLink is how many files are read at once for one peer. Each
	// holds one frame in memory.
	readersPerLink = 8
)

type peer struct {
	info rtcroom.PeerInfo
	link *link
	// away is a peer that left the room while a transfer with it goes on.
	away  bool
	guard guard

	// Owned by the run goroutine.
	pending   []webrtc.ICECandidateInit
	sawRemote bool
	signals   bucket
}

func (p *peer) view() Peer {
	return Peer{ID: p.info.ID, User: p.info.User, Name: p.info.Name, Link: p.link.state, Reason: p.link.reason, Relayed: p.link.relayed, Away: p.away}
}

// link is one connection to a peer and its data channel.
type link struct {
	peerID string
	pc     *webrtc.PeerConnection
	dc     *webrtc.DataChannel
	slots  chan struct{}
	gone   chan struct{}
	once   sync.Once

	wakeMu sync.Mutex
	wake   chan struct{}

	// Guarded by Room.mu.
	state   Link
	reason  string
	relayed bool
	open    bool
	in      map[uint32]*transfer
	strays  int
	dropped map[uint32]bool

	// Owned by the run goroutine.
	since         time.Time
	downSince     time.Time
	offeredAt     time.Time
	connected     bool
	everOpen      bool
	remoteOfferAt time.Time
	// owesOffer is an offer that waits for the server to come back.
	owesOffer bool
}

func (l *link) close() {
	l.once.Do(func() { close(l.gone) })
	_ = l.pc.Close()
}

// low is closed the next time the channel has room again, or something
// else changed for the link's senders.
func (l *link) low() <-chan struct{} {
	l.wakeMu.Lock()
	defer l.wakeMu.Unlock()
	return l.wake
}

func (l *link) poke() {
	l.wakeMu.Lock()
	close(l.wake)
	l.wake = make(chan struct{})
	l.wakeMu.Unlock()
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
		// A write can be waiting on the server. Closing the socket frees it.
		s.socket.CloseImmediate()
		return
	}
	defer s.writing.Unlock()
	s.socket.CloseWithCode(1000, "left")
}

func (r *Room) run() {
	defer close(r.done)
	connected := make(chan struct{})
	go func() {
		defer close(connected)
		r.connect()
	}()
	tick := time.NewTicker(tickEvery)
	defer tick.Stop()
	r.lastTick = time.Now()
	for r.ctx.Err() == nil {
		select {
		case <-r.ctx.Done():
		case task := <-r.tasks:
			task()
		case <-tick.C:
			r.tick()
		}
	}
	<-connected
	r.mu.Lock()
	links := make([]*link, 0, len(r.peers))
	for _, p := range r.peers {
		links = append(links, p.link)
	}
	var ended []*transfer
	for _, t := range r.order {
		if t.live() {
			if t.link != nil && t.link.open {
				t.link.sendControl(frame{T: "cancel", ID: t.wire})
			}
			r.endLocked(t, Cancelled, "the room was left")
			ended = append(ended, t)
		}
	}
	r.phase = Ended
	r.peers = map[string]*peer{}
	r.mu.Unlock()
	for _, t := range ended {
		t.release(r.store)
	}
	for _, l := range links {
		l.close()
	}
	r.senders.Wait()
	r.store.close()
	r.touch()
}

// connect keeps the room's socket open. Files go on between devices while it
// reconnects.
func (r *Room) connect() {
	for retry := 0; ; retry++ {
		conn, err := wsclient.Dial(r.ctx, r.cfg.URL, r.cfg.AuthToken, maxMessageBytes)
		code := 1006
		if err == nil {
			link := &signalingConn{socket: conn, outbound: make(chan string, maxSignalQueue)}
			stop := context.AfterFunc(r.ctx, link.hangup)
			connDone, writerDone := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(writerDone)
				link.write(r.ctx, connDone)
			}()
			r.do(func() { r.conn = link })
			for {
				text, closed, readErr := conn.ReadText()
				if readErr != nil {
					code, err = closed, readErr
					if code >= 4100 && code < 5000 {
						err = fmt.Errorf("the server answered with status %d", code-4000)
					} else if code != 1006 {
						err = fmt.Errorf("the server closed the connection with code %d", code)
					}
					break
				}
				if message := rtcroom.Decode(text); message != nil {
					retry = 0
					r.do(func() { r.receive(message) })
				}
			}
			stop()
			close(connDone)
			conn.CloseImmediate()
			<-writerDone
			r.do(func() {
				if r.conn == link {
					r.conn = nil
				}
			})
		} else if refused := (*wsclient.HandshakeError)(nil); errors.As(err, &refused) {
			code = 4000 + refused.StatusCode
			err = fmt.Errorf("the server answered with status %d", refused.StatusCode)
		}
		if r.ctx.Err() != nil {
			return
		}
		switch rtcroom.CloseReason(code) {
		case rtcroom.EndElsewhere:
			r.fail(ErrElsewhere)
			return
		case rtcroom.EndFull:
			r.fail(ErrFull)
			return
		case rtcroom.EndOver:
			r.fail(ErrOver)
			return
		case rtcroom.EndSignedOut:
			r.fail(ErrSignedOut)
			return
		case rtcroom.EndRefused:
			r.fail(ErrRefused)
			return
		}
		r.mu.Lock()
		if r.phase == Connected {
			r.phase = Reconnecting
		}
		// A lost connection is tried again for as long as the room is open.
		// The app sees what is wrong and decides when to give up.
		r.err = fmt.Errorf("files: no connection to the room's server: %w", pathless(err))
		r.mu.Unlock()
		r.touch()
		select {
		case <-r.ctx.Done():
			return
		case <-r.kick:
			retry = 0
		case <-time.After(min(500*time.Millisecond<<min(retry, 5), 15*time.Second)):
		}
		// Joining anew tells the room that this device left and came back.
		// While files run on healthy links and no link needs the server,
		// that waits.
		for r.holding() {
			select {
			case <-r.ctx.Done():
				return
			case <-time.After(tickEvery):
			}
		}
	}
}

// holding asks the run goroutine whether a lost server connection should
// stay lost for now: files run on healthy links and no link is down.
func (r *Room) holding() bool {
	answer := make(chan bool, 1)
	r.do(func() {
		busy, down := false, false
		for _, p := range r.peersNow() {
			if l := p.link; l.connected {
				busy = busy || r.busy(l)
			} else if l.everOpen && !p.away {
				down = true
			}
		}
		answer <- busy && !down
	})
	select {
	case hold := <-answer:
		return hold
	case <-r.ctx.Done():
		return false
	}
}

func (r *Room) send(message map[string]any) {
	if r.conn == nil {
		return
	}
	data, err := json.Marshal(message)
	if err != nil {
		return
	}
	select {
	case r.conn.outbound <- string(data):
	default:
		// A missing signal can leave a peer waiting for an answer. A new
		// connection gets a fresh snapshot instead.
		go r.conn.socket.CloseImmediate()
		r.conn = nil
	}
}

func (r *Room) signal(to, kind string, data any) {
	r.send(map[string]any{"kind": "signal", "to": to, "type": kind, "data": data})
}

func (r *Room) receive(message *rtcroom.Message) {
	p := message.Payload
	switch message.Type {
	case "snapshot":
		r.self, r.ice = *p.Self, p.ICEServers
		r.mu.Lock()
		r.phase, r.err, r.selfID = Connected, nil, r.self.ID
		r.mu.Unlock()
		r.roster(p.Peers)
		for _, known := range r.peersNow() {
			l := known.link
			owed := l.owesOffer
			l.owesOffer = false
			switch {
			case l.connected && !owed:
			case l.pc.RemoteDescription() == nil:
				r.start(known)
			default:
				// This side just joined anew, so it sorts last and waits:
				// the devices that stayed look for the new path.
				r.recoverLink(known)
			}
		}
	case "roster":
		r.roster(p.Peers)
	case "join":
		if !r.joins.take(time.Now()) {
			// Too many joins at once. The peer can join again later.
			return
		}
		r.add(p.PeerInfo)
	case "leave":
		r.leave(p.ID)
	case "iceServers":
		r.ice = p.ICEServers
		for _, known := range r.peersNow() {
			_ = known.link.pc.SetConfiguration(webrtc.Configuration{ICEServers: r.ice})
		}
	case "signal":
		r.relayed(p.From, p.Type, p.Data)
	}
	r.touch()
}

func (r *Room) peersNow() []*peer {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]*peer, 0, len(r.peers))
	for _, p := range r.peers {
		list = append(list, p)
	}
	return list
}

func (r *Room) peer(id string) *peer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.peers[id]
}

func (r *Room) roster(infos []rtcroom.PeerInfo) {
	listed := map[string]bool{}
	for _, info := range infos {
		listed[info.ID] = true
		r.add(info)
	}
	for _, p := range r.peersNow() {
		if !listed[p.info.ID] {
			r.leave(p.info.ID)
		}
	}
}

// yields reports whether this side is the polite one, which waits for the
// other's offer: the one that joined later.
func (r *Room) yields(info rtcroom.PeerInfo) bool { return rtcroom.Before(info, r.self) }

func (r *Room) barred(id string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	until, ok := r.bars[id]
	if ok && now.After(until) {
		delete(r.bars, id)
		return false
	}
	return ok
}

func (r *Room) add(info rtcroom.PeerInfo) {
	if info.ID == "" || info.ID == r.self.ID || len(info.ID) > 128 {
		return
	}
	now := time.Now()
	info.User, info.Name = showText(info.User), showText(info.Name)
	if known := r.peer(info.ID); known != nil {
		r.mu.Lock()
		rejoined := known.info.Order != info.Order
		known.info, known.away = info, false
		r.mu.Unlock()
		if rejoined && !r.yields(info) {
			// The peer joined again. A new ICE round tells whether it kept
			// its side of the connection: an answer from another one has
			// another fingerprint, and then this side starts over too.
			if known.link.pc.SignalingState() == webrtc.SignalingStateHaveLocalOffer {
				r.resend(known)
			} else {
				r.offer(known, true)
			}
		}
		return
	}
	// A peer that keeps joining and leaving is ignored for a while.
	churn := r.rejoins[info.ID]
	if churn == nil {
		if len(r.rejoins) >= maxBars {
			clear(r.rejoins)
		}
		churn = &bucket{burst: 10, perSecond: 0.2}
		r.rejoins[info.ID] = churn
	}
	if !churn.take(now) {
		r.bar(info.ID, "joined and left too often")
	}
	if r.barred(info.ID, now) {
		return
	}
	r.mu.Lock()
	full := len(r.peers) >= MaxPeers
	r.mu.Unlock()
	if full {
		return
	}
	// A negotiation is an offer or answer and a few dozen candidates. The
	// room's server lets a socket send far more before it cuts it off.
	p := &peer{info: info, signals: bucket{burst: 128, perSecond: 16}}
	l, err := r.open(p)
	if err != nil {
		return
	}
	r.mu.Lock()
	p.link = l
	r.peers[info.ID] = p
	r.mu.Unlock()
	r.start(p)
}

// start makes the first offer, or waits for the peer's.
func (r *Room) start(p *peer) {
	if !r.yields(p.info) {
		r.offer(p, false)
		return
	}
	l := p.link
	time.AfterFunc(offerFallback, func() {
		r.do(func() {
			if p.link == l && !p.sawRemote && r.peer(p.info.ID) == p {
				r.offer(p, false)
			}
		})
	})
}

func (r *Room) leave(id string) {
	p := r.peer(id)
	if p == nil {
		return
	}
	if r.busy(p.link) {
		// Maybe only the peer's connection to the server is gone. The files
		// between the two devices go on, and tick ends them if the path
		// between the devices is gone too.
		r.mu.Lock()
		p.away = true
		r.mu.Unlock()
		r.touch()
		return
	}
	r.drop(p, "the device left the room")
}

// busy reports whether a file is on its way over l.
func (r *Room) busy(l *link) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.order {
		if t.status == Active && t.link == l {
			return true
		}
	}
	return false
}

// drop forgets a peer and ends its transfers.
func (r *Room) drop(p *peer, reason string) {
	r.mu.Lock()
	if r.peers[p.info.ID] == p {
		delete(r.peers, p.info.ID)
	}
	ended := r.endLinkLocked(p.link, reason, endPeer)
	r.mu.Unlock()
	for _, t := range ended {
		t.release(r.store)
	}
	p.link.close()
	r.touch()
}

// bar ignores a peer for a while and ends what it had going.
func (r *Room) bar(id, why string) {
	r.mu.Lock()
	if len(r.bars) >= maxBars {
		clear(r.bars)
	}
	r.bars[id] = time.Now().Add(r.cfg.Limits.BarFor)
	p := r.peers[id]
	r.mu.Unlock()
	if p == nil {
		return
	}
	reason := "this device " + why + " and is ignored for a while"
	r.mu.Lock()
	ended := r.endLinkLocked(p.link, reason, endPeer)
	p.link.state, p.link.reason, p.link.open, p.link.relayed = LinkBlocked, reason, false, false
	r.mu.Unlock()
	for _, t := range ended {
		t.release(r.store)
	}
	p.link.close()
	r.touch()
}

// open makes a connection with its data channel. Both sides create the same
// channel, so the offer carries it and nothing is announced in band.
func (r *Room) open(p *peer) (*link, error) {
	pc, err := r.api.NewPeerConnection(webrtc.Configuration{ICEServers: r.ice})
	if err != nil {
		if pc, err = r.api.NewPeerConnection(webrtc.Configuration{}); err != nil {
			return nil, err
		}
	}
	negotiated, ordered, id := true, true, r.cfg.ChannelID
	dc, err := pc.CreateDataChannel(r.cfg.Label, &webrtc.DataChannelInit{Negotiated: &negotiated, Ordered: &ordered, ID: &id})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	l := &link{
		peerID: p.info.ID, pc: pc, dc: dc,
		wake: make(chan struct{}), gone: make(chan struct{}), slots: make(chan struct{}, readersPerLink),
		state: LinkOpening, in: map[uint32]*transfer{}, dropped: map[uint32]bool{},
		since: time.Now(),
	}
	p.pending, p.sawRemote = nil, false
	dc.SetBufferedAmountLowThreshold(bufferLow)
	dc.OnBufferedAmountLow(l.poke)
	dc.OnOpen(func() { r.do(func() { r.opened(p, l) }) })
	dc.OnClose(func() { r.post(func() { r.channelClosed(p, l) }) })
	dc.OnMessage(func(message webrtc.DataChannelMessage) {
		if message.IsString {
			r.control(p, l, message.Data)
		} else {
			r.chunk(p, l, message.Data)
		}
	})
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}
		r.do(func() {
			if p.link == l {
				r.signal(p.info.ID, "ice", map[string]any{"candidate": candidate.ToJSON()})
			}
		})
	})
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		r.do(func() { r.connection(p, l, state) })
	})
	return l, nil
}

// replace gives p a new connection. What ran on the old one is over.
func (r *Room) replace(p *peer, reason string) bool {
	old := p.link
	l, err := r.open(p)
	if err != nil {
		return false
	}
	r.mu.Lock()
	ended := r.endLinkLocked(old, reason, endLink)
	p.link = l
	r.mu.Unlock()
	for _, t := range ended {
		t.release(r.store)
	}
	old.close()
	r.touch()
	return true
}

func (r *Room) opened(p *peer, l *link) {
	if p.link != l || r.ctx.Err() != nil {
		return
	}
	l.everOpen = true
	r.mu.Lock()
	l.open, l.state, l.reason = true, LinkReady, ""
	r.mu.Unlock()
	r.path(l)
	r.pump(l)
	r.touch()
}

func (r *Room) channelClosed(p *peer, l *link) {
	if p.link != l || r.ctx.Err() != nil || r.peer(p.info.ID) != p {
		return
	}
	if r.barred(p.info.ID, time.Now()) {
		return
	}
	if p.away {
		r.drop(p, "the connection to the device was lost")
		return
	}
	if r.replace(p, "the other device closed the connection") {
		r.start(p)
	}
}

func (r *Room) connection(p *peer, l *link, state webrtc.PeerConnectionState) {
	if p.link != l {
		return
	}
	switch state {
	case webrtc.PeerConnectionStateConnected:
		l.connected, l.downSince = true, time.Time{}
		r.mu.Lock()
		if l.open {
			l.state, l.reason = LinkReady, ""
		} else if l.state != LinkOpening {
			l.state, l.reason = LinkOpening, ""
		}
		r.mu.Unlock()
		r.path(l)
		l.poke()
	case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed:
		l.connected = false
		if l.downSince.IsZero() {
			l.downSince = time.Now()
		}
		r.mu.Lock()
		if l.state != LinkBlocked {
			l.state, l.reason = LinkSlow, "the connection is interrupted and is being repaired"
		}
		r.mu.Unlock()
		if state == webrtc.PeerConnectionStateFailed {
			if !l.everOpen {
				// Never connected: there is no path, and the search goes on.
				r.mu.Lock()
				l.state, l.reason = LinkBlocked, r.noPath()
				r.mu.Unlock()
			}
			if p.away {
				r.drop(p, "the connection to the device was lost")
				return
			}
		}
		r.recoverLink(p)
	}
	r.touch()
}

// noPath words why two devices cannot reach each other.
func (r *Room) noPath() string {
	for _, server := range r.ice {
		for _, url := range server.URLs {
			if len(url) > 4 && url[:4] == "turn" {
				return "no path to this device was found, also not through the relay"
			}
		}
	}
	return "no direct path to this device was found and the server offers no relay. On a phone, check that the app may use the local network"
}

// path notes whether the link runs through the relay.
func (r *Room) path(l *link) {
	relayed := false
	if sctp := l.pc.SCTP(); sctp != nil && sctp.Transport() != nil && sctp.Transport().ICETransport() != nil {
		if pair, err := sctp.Transport().ICETransport().GetSelectedCandidatePair(); err == nil && pair != nil {
			relayed = pair.Local != nil && pair.Local.Typ == webrtc.ICECandidateTypeRelay || pair.Remote != nil && pair.Remote.Typ == webrtc.ICECandidateTypeRelay
		}
	}
	r.mu.Lock()
	changed := l.relayed != relayed
	l.relayed = relayed
	if relayed && l.state == LinkReady {
		l.reason = "connected through the relay, which is slower. No direct path was found. On a phone, check that the app may use the local network"
	} else if l.state == LinkReady {
		l.reason = ""
	}
	r.mu.Unlock()
	if changed {
		r.touch()
	}
}

// recoverLink looks for a new path on the same connection, so that what runs
// on it goes on. The stack cannot take an offer back, so two offers at once
// would cost the connection. Only the side that sorts first acts at once.
// The polite side waits longer than a lost offer takes to be sent again, and
// offers only when the other side stayed silent.
func (r *Room) recoverLink(p *peer) {
	l := p.link
	if !r.yields(p.info) {
		if !l.connected {
			r.offer(p, true)
		}
		return
	}
	time.AfterFunc(politeWait, func() {
		r.do(func() {
			if r.peer(p.info.ID) == p && p.link == l && !l.connected && time.Since(l.remoteOfferAt) > politeWait {
				r.offer(p, true)
			}
		})
	})
}

func (r *Room) offer(p *peer, restartICE bool) {
	l := p.link
	if r.conn == nil {
		// Nobody can carry the offer now, and an offer with new ICE
		// credentials that never arrives would cut the working path. The
		// next snapshot decides who offers.
		l.owesOffer = true
		return
	}
	if l.pc.SignalingState() != webrtc.SignalingStateStable {
		return
	}
	l.owesOffer = false
	offer, err := l.pc.CreateOffer(&webrtc.OfferOptions{ICERestart: restartICE})
	if err != nil || l.pc.SetLocalDescription(offer) != nil {
		return
	}
	l.offeredAt = time.Now()
	r.signal(p.info.ID, "offer", map[string]any{"sdp": l.pc.LocalDescription()})
}

// resend sends an offer again that has no answer yet. The stack cannot take
// an offer back, and the first one may have gone to a socket the peer had
// already left.
func (r *Room) resend(p *peer) {
	l := p.link
	pending := l.pc.PendingLocalDescription()
	if pending == nil || l.pc.SignalingState() != webrtc.SignalingStateHaveLocalOffer || r.conn == nil {
		return
	}
	l.offeredAt = time.Now()
	r.signal(p.info.ID, "offer", map[string]any{"sdp": pending})
}

func (r *Room) relayed(from, kind string, data json.RawMessage) {
	p := r.peer(from)
	if p == nil || r.barred(from, time.Now()) {
		return
	}
	if !p.signals.take(time.Now()) {
		r.strike(p, "sent too many connection messages")
		return
	}
	l := p.link
	switch kind {
	case "offer", "answer":
		var body struct {
			SDP webrtc.SessionDescription `json:"sdp"`
		}
		if len(data) > maxSDPBytes+1024 || json.Unmarshal(data, &body) != nil || body.SDP.Type.String() != kind || len(body.SDP.SDP) > maxSDPBytes {
			r.strike(p, "sent a broken connection message")
			return
		}
		p.sawRemote = true
		if kind == "offer" {
			r.answer(p, body.SDP)
			return
		}
		if l.pc.SignalingState() != webrtc.SignalingStateHaveLocalOffer {
			return
		}
		if remote := l.pc.RemoteDescription(); remote != nil && rtcroom.Fingerprint(remote.SDP) != rtcroom.Fingerprint(body.SDP.SDP) {
			// The answer comes from a connection this one never talked to:
			// the peer started over. So does this side.
			if r.replace(p, "the other device started over") {
				r.offer(p, false)
			}
			return
		}
		if l.pc.SetRemoteDescription(body.SDP) == nil {
			r.flush(p)
		}
	case "ice":
		var body struct {
			Candidate webrtc.ICECandidateInit `json:"candidate"`
		}
		if len(data) > maxCandidate || json.Unmarshal(data, &body) != nil {
			r.strike(p, "sent a broken connection message")
			return
		}
		if l.pc.RemoteDescription() != nil {
			_ = l.pc.AddICECandidate(body.Candidate)
		} else if len(p.pending) < maxPendingICE {
			p.pending = append(p.pending, body.Candidate)
		}
	}
}

func (r *Room) flush(p *peer) {
	for _, candidate := range p.pending {
		_ = p.link.pc.AddICECandidate(candidate)
	}
	p.pending = nil
}

func (r *Room) answer(p *peer, offer webrtc.SessionDescription) {
	l := p.link
	busy := l.pc.SignalingState() != webrtc.SignalingStateStable
	if busy && !r.yields(p.info) {
		return
	}
	// A page that was loaded again offers from a new connection, which the
	// old one here cannot take.
	remote := l.pc.RemoteDescription()
	restarted := remote != nil && rtcroom.Fingerprint(remote.SDP) != rtcroom.Fingerprint(offer.SDP)
	if restarted || busy {
		// The stack cannot take an offer back, so a polite side that offered
		// at the same moment starts over with a new connection.
		reason := "the other device started over"
		if !restarted && remote != nil {
			reason = "both devices repaired the connection at the same moment"
		}
		pending := p.pending
		if !r.replace(p, reason) {
			return
		}
		p.pending, p.sawRemote = pending, true
		l = p.link
	}
	l.remoteOfferAt = time.Now()
	if l.pc.SetRemoteDescription(offer) != nil {
		return
	}
	r.flush(p)
	answer, err := l.pc.CreateAnswer(nil)
	if err != nil || l.pc.SetLocalDescription(answer) != nil {
		return
	}
	r.signal(p.info.ID, "answer", map[string]any{"sdp": l.pc.LocalDescription()})
}

// refresh runs after the app came back or the network changed. It does not
// join the room anew while the server still answers: the server would tell
// everyone that this device left, and clients that close a connection on
// that would end the files running with it. A socket that does not answer a
// ping in time is dropped, and connect replaces it.
func (r *Room) refresh() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
	if conn := r.conn; conn != nil {
		before := conn.socket.Pongs()
		// A write to a dead network can wait, so not on this goroutine.
		go func() {
			if conn.socket.Ping() != nil {
				conn.socket.CloseImmediate()
			}
		}()
		time.AfterFunc(pingWait, func() {
			if conn.socket.Pongs() == before {
				conn.socket.CloseImmediate()
			}
		})
	}
	for _, p := range r.peersNow() {
		if l := p.link; l.everOpen && !l.connected {
			r.recoverLink(p)
		}
	}
}

func (r *Room) tick() {
	now := time.Now()
	// The wall clock tells how long a stopped process slept. Round drops
	// the monotonic reading, which may not count that time.
	frozen := now.Round(0).Sub(r.lastTick.Round(0))
	r.lastTick = now
	if frozen > frozenGap {
		r.wokeAt = now
		r.refresh()
	}
	for _, p := range r.peersNow() {
		l := p.link
		if r.barred(p.info.ID, now) {
			continue
		}
		r.mu.Lock()
		if l.state == LinkOpening && now.Sub(l.since) > slowAfter {
			l.state, l.reason = LinkSlow, "connecting takes long. The devices are looking for a path"
			r.touch()
		}
		r.mu.Unlock()
		select {
		case <-l.gone:
			// The bar is over and the peer is still here.
			if r.replace(p, "") {
				r.start(p)
			}
			continue
		default:
		}
		// An offer whose answer was lost would hold every later one back.
		if now.Sub(l.offeredAt) > staleOffer {
			r.resend(p)
		}
		if p.away && !r.busy(l) {
			// The last file with a peer that left the room is through.
			r.drop(p, "the device left the room")
			continue
		}
		if l.connected {
			r.path(l)
			continue
		}
		down := l.downSince
		if down.IsZero() {
			down = l.since
		}
		lost := now.Sub(down)
		if frozen > frozenGap {
			lost += frozen
		}
		if p.away && lost > awayGrace {
			r.drop(p, "the connection to the device was lost")
			continue
		}
		if lost > r.cfg.Limits.LinkGrace {
			reason := "the connection to the device was lost"
			if !r.wokeAt.IsZero() && now.Sub(r.wokeAt) < 2*r.cfg.Limits.LinkGrace {
				reason = "the app was stopped in the background and the connection was lost"
			}
			r.mu.Lock()
			ended := r.endLinkLocked(l, reason, endRunning)
			if l.state != LinkBlocked {
				l.state, l.reason = LinkBlocked, r.noPath()
				if l.everOpen {
					l.reason = "the connection to the device was lost and has not come back yet"
				}
				r.touch()
			}
			r.mu.Unlock()
			for _, t := range ended {
				t.release(r.store)
			}
		}
	}
	r.progress(now)
}

// bucket lets a burst through and then a steady rate.
type bucket struct {
	burst, perSecond float64
	tokens           float64
	last             time.Time
}

func (b *bucket) take(now time.Time) bool {
	if b.last.IsZero() {
		b.tokens = b.burst
	} else {
		b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.perSecond)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// guard counts what a peer does wrong. Its fields are guarded by Room.mu.
type guard struct {
	strikes   int
	firstAt   time.Time
	slowUntil time.Time
	frames    bucket
	offers    bucket
}

const (
	strikesToBar = 3
	strikeWindow = time.Minute
	slowFor      = 5 * time.Second
)

// strike notes a broken rule. The peer is held back at once and barred when
// it goes on.
func (r *Room) strike(p *peer, why string) {
	now := time.Now()
	r.mu.Lock()
	g := &p.guard
	if now.Sub(g.firstAt) > strikeWindow {
		g.strikes, g.firstAt = 0, now
	}
	g.strikes++
	g.slowUntil = now.Add(slowFor)
	bar := g.strikes >= strikesToBar
	if !bar && p.link != nil && p.link.state != LinkBlocked {
		p.link.state, p.link.reason = LinkSlow, "this device "+why+" and is held back"
	}
	r.mu.Unlock()
	if bar {
		r.post(func() {
			if r.peer(p.info.ID) == p && !r.barred(p.info.ID, time.Now()) {
				r.bar(p.info.ID, why)
			}
		})
	}
	r.touch()
}

// showText makes a name from the server safe to show.
func showText(text string) string {
	if len(text) > 128 {
		text = text[:128]
	}
	return safeLabel(text)
}
