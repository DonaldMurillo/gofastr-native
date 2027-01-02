package files

import (
	"bufio"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	keyBytes         = 4
	frameBytes       = keyBytes + ChunkBytes
	writeBufferBytes = 256 << 10
	// The sender stops reading the file while this much waits in the
	// channel, and goes on when it fell to bufferLow. That is all the file
	// data a transfer holds in memory.
	bufferHigh = 2 << 20
	bufferLow  = 512 << 10
	maxControl = 4096
	// straysPerStrike is how many frames for no known transfer are let
	// through, as some are on their way when a transfer is cancelled.
	straysPerStrike = 256
	maxDropped      = 64
)

// frame is a text frame of the format. Size and OK are pointers so that a
// frame without them differs from one with zero and false.
type frame struct {
	T      string `json:"t"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Size   *int64 `json:"size,omitempty"`
	Mime   string `json:"mime,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	OK     *bool  `json:"ok,omitempty"`
}

func (f frame) text() string {
	var data []byte
	switch f.T {
	case "done":
		// done always carries its hash field, empty when there is none.
		data, _ = json.Marshal(struct {
			T      string `json:"t"`
			ID     string `json:"id"`
			SHA256 string `json:"sha256"`
		}{f.T, f.ID, f.SHA256})
	default:
		data, _ = json.Marshal(f)
	}
	return string(data)
}

func validID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func keyOf(id string) uint32 {
	h := fnv.New32a()
	_, _ = io.WriteString(h, id)
	return h.Sum32()
}

type transfer struct {
	id       string
	wire     string
	key      uint32
	peer     string
	peerName string
	incoming bool
	name     string
	mime     string
	size     int64
	done     atomic.Int64

	// Guarded by Room.mu.
	link     *link
	status   Status
	reason   string
	verified bool
	offered  bool
	finished time.Time
	speed    float64
	lastDone int64
	lastAt   time.Time
	received *Received
	source   Source

	// io guards the file of a received transfer, which the room closes from
	// another goroutine than the one that writes it.
	io             sync.Mutex
	file           *os.File
	buf            *bufio.Writer
	part           string
	reserved       int64
	pendingRelease int64
	sum            hash.Hash
	sentAll        bool

	// reading guards only the pointer, so that closing the reader can end a
	// Read that waits.
	reading  sync.Mutex
	reader   io.ReadCloser
	released bool
}

// closeReader closes the source if it is still the open one.
func (t *transfer) closeReader(reader io.ReadCloser) {
	t.reading.Lock()
	if reader == nil {
		// The transfer is over. A source that opens after this is closed
		// by whoever opened it.
		t.released = true
	}
	if t.reader != nil && (reader == nil || t.reader == reader) {
		_ = t.reader.Close()
		t.reader = nil
	}
	t.reading.Unlock()
}

func (t *transfer) live() bool { return t.status == Waiting || t.status == Active }

func (t *transfer) view() Transfer {
	direction := Sending
	if t.incoming {
		direction = Receiving
	}
	return Transfer{
		ID: t.id, Direction: direction, Peer: t.peer, PeerName: t.peerName,
		Name: t.name, MediaType: t.mime, Size: t.size, Done: min(t.done.Load(), t.size),
		Speed: t.speed, Status: t.status, Reason: t.reason, Verified: t.verified, File: t.received,
	}
}

// release closes what a transfer that ended still holds and removes its
// unfinished file. It is called without Room.mu, as closing can take a while.
func (t *transfer) release(s *store) {
	t.closeReader(nil)
	t.io.Lock()
	defer t.io.Unlock()
	t.buf = nil
	if t.file != nil {
		_ = t.file.Close()
		t.file = nil
	}
	if t.part != "" {
		s.remove(t.part)
		t.part = ""
	}
	if release := t.reserved + t.pendingRelease; release > 0 {
		s.release(release)
		t.reserved, t.pendingRelease = 0, 0
	}
}

// endLocked gives a live transfer its last status.
func (r *Room) endLocked(t *transfer, status Status, reason string) {
	if !t.live() {
		return
	}
	t.status, t.reason, t.speed, t.finished = status, reason, 0, time.Now()
	if l := t.link; l != nil {
		if t.incoming {
			if l.in[t.key] == t {
				delete(l.in, t.key)
				if len(l.dropped) >= maxDropped {
					clear(l.dropped)
				}
				l.dropped[t.key] = true
			}
		}
	}
	r.touch()
}

type endMode int

const (
	// endRunning fails the running transfers of a link that stays.
	endRunning endMode = iota
	// endLink is for a link that is replaced: what ran on it fails, offers
	// from the peer are void, and files not yet answered are offered again
	// on the next link.
	endLink
	// endPeer is for a peer that is gone: everything with it ends.
	endPeer
)

// endLinkLocked fails transfers of a link. The caller releases what it
// returns.
func (r *Room) endLinkLocked(l *link, reason string, mode endMode) []*transfer {
	var ended []*transfer
	for _, t := range r.order {
		if !t.live() || t.peer != l.peerID || t.link != nil && t.link != l {
			continue
		}
		if t.status == Waiting {
			if mode == endRunning {
				continue
			}
			if mode == endLink && !t.incoming {
				t.offered, t.link = false, nil
				continue
			}
		}
		r.endLocked(t, Failed, reason)
		ended = append(ended, t)
	}
	if mode != endRunning {
		l.open = false
	}
	return ended
}

func (l *link) sendControl(f frame) {
	_ = l.dc.SendText(f.text())
}

func newWireID() string {
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	return hex.EncodeToString(raw[:])
}

// Send offers files to a device. Each becomes a transfer that waits for the
// other side's answer. The returned IDs are in the order of the sources. A
// file is read only after it was accepted.
func (r *Room) Send(peerID string, sources ...Source) ([]string, error) {
	for i := range sources {
		if err := sources[i].check(r.cfg.MaxFileBytes); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return nil, ErrClosed
	}
	p := r.peers[peerID]
	if p == nil {
		r.mu.Unlock()
		return nil, ErrNoPeer
	}
	if _, barred := r.bars[peerID]; barred {
		r.mu.Unlock()
		return nil, ErrBlocked
	}
	for len(r.order)+len(sources) > MaxTransfers {
		if !r.evictLocked("") {
			r.mu.Unlock()
			return nil, ErrTooMany
		}
	}
	ids := make([]string, len(sources))
	for i, source := range sources {
		t := r.newLocked(peerID, p.info.Name)
		t.name, t.mime, t.size, t.source = source.Name, source.MediaType, source.Size, source
		ids[i] = t.id
	}
	l := p.link
	r.mu.Unlock()
	r.pump(l)
	r.touch()
	return ids, nil
}

// evictLocked drops the oldest finished transfer that holds no received
// file, of one peer's received ones or, without a peer, of all. Without it a
// device that offers and cancels over and over would fill State for good.
func (r *Room) evictLocked(peerID string) bool {
	for i, t := range r.order {
		if t.live() || t.received != nil || peerID != "" && (t.peer != peerID || !t.incoming) {
			continue
		}
		delete(r.transfers, t.id)
		r.order = append(r.order[:i], r.order[i+1:]...)
		return true
	}
	return false
}

func (r *Room) newLocked(peerID, peerName string) *transfer {
	r.seq++
	t := &transfer{id: "t" + strconv.FormatUint(r.seq, 10), peer: peerID, peerName: peerName, status: Waiting, lastAt: time.Now()}
	r.transfers[t.id] = t
	r.order = append(r.order, t)
	return t
}

// pump offers waiting files on an open link, a few at a time.
func (r *Room) pump(l *link) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !l.open {
		return
	}
	open := 0
	taken := map[uint32]bool{}
	for _, t := range r.order {
		if !t.incoming && t.live() && t.link == l {
			taken[t.key] = true
			if t.status == Waiting {
				open++
			}
		}
	}
	for _, t := range r.order {
		if open >= MaxOpenOffers {
			return
		}
		if t.incoming || t.peer != l.peerID || t.status != Waiting || t.offered {
			continue
		}
		// The key in front of every chunk must be the only one of its kind
		// among this link's transfers.
		for {
			t.wire = newWireID()
			if t.key = keyOf(t.wire); !taken[t.key] {
				break
			}
		}
		taken[t.key] = true
		t.offered, t.link = true, l
		size := t.size
		l.sendControl(frame{T: "offer", ID: t.wire, Name: t.name, Size: &size, Mime: t.mime})
		open++
	}
}

func (r *Room) find(id string) (*transfer, error) {
	if r.ctx.Err() != nil {
		return nil, ErrClosed
	}
	t := r.transfers[id]
	if t == nil {
		return nil, ErrNoFile
	}
	return t, nil
}

// Accept takes a file another device offered. It fails with ErrDiskFull, and
// leaves the offer open, when the file does not fit on the disk.
func (r *Room) Accept(id string) error {
	r.mu.Lock()
	t, err := r.find(id)
	if err == nil && (!t.incoming || t.status != Waiting) {
		err = errors.New("files: this transfer does not wait for an answer")
	}
	if err == nil && (t.link == nil || !t.link.open) {
		err = errors.New("files: the device is not connected now")
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	l := t.link
	// The offer is taken out of the waiting ones before the lock is given
	// up, so a second Accept does not open a second file.
	t.status = Active
	r.mu.Unlock()

	fail := func(err error) error {
		r.mu.Lock()
		if t.status == Active {
			t.status = Waiting
		}
		r.mu.Unlock()
		return err
	}
	if err := r.store.reserve(t.size); err != nil {
		return fail(err)
	}
	file, part, err := r.store.create()
	if err != nil {
		r.store.release(t.size)
		return fail(fmt.Errorf("files: the file cannot be stored: %w", err))
	}
	t.io.Lock()
	t.file, t.buf, t.part, t.reserved, t.pendingRelease, t.sum = file, bufio.NewWriterSize(file, writeBufferBytes), part, t.size, 0, sha256.New()
	t.io.Unlock()
	r.mu.Lock()
	if t.status != Active || t.link != l || !l.open {
		// Cancelled, or the link went away, in between.
		r.mu.Unlock()
		t.release(r.store)
		return errors.New("files: the transfer ended before it was accepted")
	}
	l.in[t.key] = t
	t.lastAt = time.Now()
	l.sendControl(frame{T: "accept", ID: t.wire})
	r.mu.Unlock()
	r.touch()
	return nil
}

// Decline refuses a file another device offered.
func (r *Room) Decline(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, err := r.find(id)
	if err != nil {
		return err
	}
	if !t.incoming || t.status != Waiting {
		return errors.New("files: this transfer does not wait for an answer")
	}
	if t.link != nil && t.link.open {
		t.link.sendControl(frame{T: "decline", ID: t.wire})
	}
	r.endLocked(t, Declined, "you declined the file")
	return nil
}

// Cancel stops a transfer that waits or runs, in either direction. The
// unfinished file is removed.
func (r *Room) Cancel(id string) error {
	r.mu.Lock()
	t, err := r.find(id)
	if err == nil && !t.live() {
		err = errors.New("files: this transfer is already over")
	}
	if err != nil {
		r.mu.Unlock()
		return err
	}
	if t.link != nil && t.link.open && t.offered {
		t.link.sendControl(frame{T: "cancel", ID: t.wire})
	}
	l := t.link
	r.endLocked(t, Cancelled, "you cancelled the transfer")
	r.mu.Unlock()
	t.release(r.store)
	if l != nil {
		r.pump(l)
		l.poke()
	}
	return nil
}

// Dismiss takes a transfer that is over out of State. A received file stays
// in the folder until its Remove.
func (r *Room) Dismiss(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.transfers[id]
	if t == nil {
		return ErrNoFile
	}
	if t.live() {
		return errors.New("files: this transfer still runs, cancel it first")
	}
	delete(r.transfers, id)
	for i, other := range r.order {
		if other == t {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	r.touch()
	return nil
}

// sendFile reads one accepted file and writes it to the link. Every running
// file has its own reader, so one that is slow to read holds no other back,
// and all of a link's files share its back pressure: nobody reads on while
// the channel holds enough. A slow peer costs no memory.
func (r *Room) waitBufferLow(l *link, stallTimer **time.Timer) bool {
	for l.dc.BufferedAmount() > bufferHigh {
		if *stallTimer == nil {
			*stallTimer = time.NewTimer(time.Second)
		} else {
			(*stallTimer).Reset(time.Second)
		}
		select {
		case <-l.low():
			if !(*stallTimer).Stop() {
				select {
				case <-(*stallTimer).C:
				default:
				}
			}
		case <-l.gone:
			return false
		case <-r.ctx.Done():
			return false
		// The low mark's callback can be lost when a connection stalls.
		case <-(*stallTimer).C:
		}
	}
	return true
}

func (r *Room) sendFile(l *link, t *transfer) {
	// Only so many files are read at once. The others wait their turn.
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
	case <-l.gone:
		return
	case <-r.ctx.Done():
		return
	}
	buf := make([]byte, frameBytes)
	var stallTimer *time.Timer
	defer func() {
		if stallTimer != nil {
			stallTimer.Stop()
		}
	}()
	for {
		if !r.waitBufferLow(l, &stallTimer) {
			return
		}
		r.mu.Lock()
		running := t.status == Active && !t.sentAll && t.link == l
		r.mu.Unlock()
		if !running {
			return
		}
		if err := r.sendChunk(l, t, buf); err != nil {
			r.mu.Lock()
			if t.live() && t.link == l && l.open {
				l.sendControl(frame{T: "cancel", ID: t.wire})
			}
			r.endLocked(t, Failed, err.Error())
			r.mu.Unlock()
			t.release(r.store)
			r.pump(l)
			return
		}
	}
}

var errChanged = errors.New("the file changed while it was sent")

// sendChunk reads and sends the next piece of t, and done after the last.
func (r *Room) sendChunk(l *link, t *transfer, buf []byte) error {
	t.reading.Lock()
	reader := t.reader
	t.reading.Unlock()
	if reader == nil {
		opened, err := t.source.Open()
		if err != nil || opened == nil {
			return errors.New("the file could not be opened")
		}
		// Under the lock that release takes: either release finds the
		// reader and closes it, or this side sees that it came too late.
		t.reading.Lock()
		if t.released {
			t.reading.Unlock()
			_ = opened.Close()
			return nil
		}
		t.reader, reader = opened, opened
		t.reading.Unlock()
		t.sum = sha256.New()
	}
	left := t.size - t.done.Load()
	n := 0
	if left > 0 {
		var err error
		n, err = io.ReadFull(reader, buf[keyBytes:keyBytes+min(left, ChunkBytes)])
		if err != nil {
			r.mu.Lock()
			gone := t.status != Active
			r.mu.Unlock()
			if gone {
				// Cancelled, and the reader was closed under the Read.
				return nil
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return errChanged
			}
			return errors.New("the file could not be read")
		}
		binary.BigEndian.PutUint32(buf, t.key)
		if err := l.dc.Send(buf[:keyBytes+n]); err != nil {
			return errors.New("the connection to the device was lost")
		}
		t.sum.Write(buf[keyBytes : keyBytes+n])
		t.done.Add(int64(n))
	}
	if t.done.Load() < t.size {
		return nil
	}
	// One more byte would mean that the file grew since it was offered.
	var extra [1]byte
	if n, _ := reader.Read(extra[:]); n > 0 {
		return errChanged
	}
	t.closeReader(reader)
	r.mu.Lock()
	t.sentAll, t.finished = true, time.Now()
	r.mu.Unlock()
	if err := l.dc.SendText(frame{T: "done", ID: t.wire, SHA256: hex.EncodeToString(t.sum.Sum(nil))}.text()); err != nil {
		return errors.New("the connection to the device was lost")
	}
	return nil
}

// chunk stores one binary frame. It runs on the channel's reader, so a slow
// disk slows the sender down instead of filling memory.
func (r *Room) chunk(p *peer, l *link, data []byte) {
	if len(data) <= keyBytes || len(data) > frameBytes {
		r.strike(p, "sent a broken frame")
		return
	}
	key := binary.BigEndian.Uint32(data)
	r.mu.Lock()
	t := l.in[key]
	if t == nil {
		strike := false
		if !l.dropped[key] {
			l.strays++
			strike = l.strays%straysPerStrike == 0 || l.strays == 1 && len(l.in) == 0 && len(l.dropped) == 0
		}
		r.mu.Unlock()
		if strike {
			// Nothing may be sent before accept.
			r.strike(p, "sent file data nobody accepted")
		}
		return
	}
	r.mu.Unlock()
	data = data[keyBytes:]
	t.io.Lock()
	if t.file == nil {
		t.io.Unlock()
		return
	}
	var problem string
	tooMuch := t.done.Load()+int64(len(data)) > t.size
	if tooMuch {
		problem = "the other device sent more than it offered"
	} else if _, err := t.buf.Write(data); err != nil {
		problem = "the file could not be stored"
		if errors.Is(err, syscall.ENOSPC) {
			problem = "the disk is full"
		}
	} else {
		t.sum.Write(data)
		t.done.Add(int64(len(data)))
		// What is on the disk already shows in its free space, so only
		// the rest stays reserved. Batch releases to match the write buffer.
		written := min(int64(len(data)), t.reserved)
		t.reserved -= written
		t.pendingRelease += written
		if t.pendingRelease >= writeBufferBytes {
			r.store.release(t.pendingRelease)
			t.pendingRelease = 0
		}
	}
	t.io.Unlock()
	if problem == "" {
		return
	}
	r.mu.Lock()
	if t.live() {
		l.sendControl(frame{T: "cancel", ID: t.wire})
	}
	r.endLocked(t, Failed, problem)
	r.mu.Unlock()
	t.release(r.store)
	if tooMuch {
		r.strike(p, "sent more than it offered")
	}
}

// control handles one text frame. Every field is checked: the other side
// may be anything.
func (r *Room) control(p *peer, l *link, data []byte) {
	now := time.Now()
	r.mu.Lock()
	if p.guard.frames.burst == 0 {
		// A device may offer as many files in one go as State holds, each
		// with a few frames. More than that is a flood.
		p.guard.frames = bucket{burst: 4 * MaxTransfers, perSecond: 256}
		p.guard.offers = bucket{burst: MaxTransfers, perSecond: 32}
	}
	allowed := p.guard.frames.take(now)
	r.mu.Unlock()
	if !allowed {
		r.strike(p, "sent too many messages")
		return
	}
	var f frame
	if len(data) > maxControl || !utf8.Valid(data) || json.Unmarshal(data, &f) != nil || !validID(f.ID) {
		r.strike(p, "sent a broken message")
		return
	}
	switch f.T {
	case "offer":
		r.offered(p, l, f, now)
	case "accept", "decline", "ack":
		r.answered(p, l, f)
	case "cancel":
		r.cancelled(l, f)
	case "done":
		r.finish(p, l, f)
	default:
		r.strike(p, "sent a broken message")
	}
}

func (r *Room) offered(p *peer, l *link, f frame, now time.Time) {
	if f.Size == nil || *f.Size < 0 || f.Name == "" || len(f.Name) > maxOfferName {
		r.strike(p, "sent a broken offer")
		return
	}
	mime := f.Mime
	if !plainMediaType(mime) {
		mime = mediaTypeDefault
	}
	key := keyOf(f.ID)
	r.mu.Lock()
	defer r.mu.Unlock()
	// The frame can be here before this side noted that the channel opened.
	if p.link != l || l.state == LinkBlocked {
		return
	}
	decline := func(strike bool, why string) {
		l.sendControl(frame{T: "decline", ID: f.ID})
		if strike {
			r.mu.Unlock()
			r.strike(p, why)
			r.mu.Lock()
		}
	}
	if !p.guard.offers.take(now) {
		decline(true, "offered too many files at once")
		return
	}
	open, held := 0, 0
	for _, t := range r.order {
		if t.peer != l.peerID {
			continue
		}
		if t.incoming {
			held++
		}
		if !t.live() {
			continue
		}
		// An ID or key that is in use, in either direction, would make a
		// later frame mean two transfers.
		if t.wire == f.ID || t.incoming && t.key == key {
			decline(true, "offered a file twice")
			return
		}
		if t.incoming && t.status == Waiting {
			open++
		}
	}
	// Over a limit is no fault: a person may pick many files at once. A
	// flood is what the rate limit above is for.
	if open >= MaxIncomingOffers || *f.Size > r.cfg.MaxFileBytes {
		decline(false, "")
		return
	}
	for ; held >= MaxPeerTransfers; held-- {
		if !r.evictLocked(l.peerID) {
			decline(false, "")
			return
		}
	}
	for len(r.order) >= MaxTransfers {
		if !r.evictLocked("") {
			decline(false, "")
			return
		}
	}
	t := r.newLocked(l.peerID, p.info.Name)
	t.incoming, t.offered, t.link = true, true, l
	t.wire, t.key = f.ID, key
	t.name, t.mime, t.size = safeName(f.Name), mime, *f.Size
	r.touch()
}

// outgoing finds the sent transfer a frame from the peer speaks of.
func (r *Room) outgoingLocked(l *link, wire string) *transfer {
	for _, t := range r.order {
		if !t.incoming && t.link == l && t.offered && t.wire == wire && t.live() {
			return t
		}
	}
	return nil
}

func (r *Room) answered(p *peer, l *link, f frame) {
	r.mu.Lock()
	t := r.outgoingLocked(l, f.ID)
	if t == nil {
		// An answer to something cancelled a moment ago is no fault.
		r.mu.Unlock()
		return
	}
	bad := false
	switch {
	case f.T == "accept" && t.status == Waiting:
		t.status, t.lastAt = Active, time.Now()
		r.senders.Go(func() { r.sendFile(l, t) })
	case f.T == "decline" && t.status == Waiting:
		r.endLocked(t, Declined, "the other device declined the file")
	case f.T == "ack" && t.status == Active && t.sentAll && f.OK != nil:
		if *f.OK {
			r.endLocked(t, Done, "")
		} else {
			r.endLocked(t, Failed, "the other device got a damaged or incomplete file")
		}
	default:
		bad = true
	}
	over := !t.live()
	r.mu.Unlock()
	if bad {
		r.strike(p, "sent an answer out of turn")
		return
	}
	if over {
		t.release(r.store)
	}
	r.pump(l)
	l.poke()
	r.touch()
}

func (r *Room) cancelled(l *link, f frame) {
	r.mu.Lock()
	t := r.outgoingLocked(l, f.ID)
	if t == nil {
		for _, other := range r.order {
			if other.incoming && other.link == l && other.wire == f.ID && other.live() {
				t = other
			}
		}
	}
	if t == nil {
		r.mu.Unlock()
		return
	}
	r.endLocked(t, Cancelled, "the other device cancelled the transfer")
	r.mu.Unlock()
	t.release(r.store)
	r.pump(l)
	l.poke()
}

func (r *Room) finalizeReceived(t *transfer, want string) (*Received, string, bool) {
	t.io.Lock()
	defer t.io.Unlock()
	if t.file == nil {
		return nil, "", false
	}
	if t.done.Load() != t.size {
		return nil, "the file arrived incomplete", true
	}
	if want != "" && (len(want) != 64 || want != hex.EncodeToString(t.sum.Sum(nil))) {
		return nil, "the file arrived damaged: its SHA-256 does not match", true
	}
	var err error
	if t.buf != nil {
		err = t.buf.Flush()
		t.buf = nil
	}
	if closeErr := t.file.Close(); err == nil {
		err = closeErr
	}
	t.file = nil
	if t.pendingRelease > 0 {
		r.store.release(t.pendingRelease)
		t.pendingRelease = 0
	}
	name := ""
	if err == nil {
		name, err = r.store.publish(t.part, t.name)
	}
	if err != nil {
		if errors.Is(err, syscall.ENOSPC) {
			return nil, "the disk is full", true
		}
		return nil, "the file could not be stored", true
	}
	t.part = ""
	return &Received{Name: name, MediaType: t.mime, Size: t.size, Verified: want != "", store: r.store}, "", true
}

// finish checks a received file and gives it its name.
func (r *Room) finish(p *peer, l *link, f frame) {
	r.mu.Lock()
	var t *transfer
	for _, other := range r.order {
		if other.incoming && other.link == l && other.wire == f.ID && other.status == Active {
			t = other
		}
	}
	r.mu.Unlock()
	if t == nil {
		return
	}
	received, problem, hasFile := r.finalizeReceived(t, strings.ToLower(f.SHA256))
	if !hasFile {
		return
	}
	ok := problem == ""
	r.mu.Lock()
	if !t.live() {
		// Cancelled while the file got its name.
		r.mu.Unlock()
		if received != nil {
			_ = received.Remove()
		}
		t.release(r.store)
		return
	}
	l.sendControl(frame{T: "ack", ID: t.wire, OK: &ok})
	if ok {
		t.received, t.verified, t.name = received, received.Verified, received.Name
		r.endLocked(t, Done, "")
	} else {
		r.endLocked(t, Failed, problem)
	}
	r.mu.Unlock()
	t.release(r.store)
	if !ok {
		r.strike(p, "sent a damaged file")
	}
}

// progress works out speeds and ends sent files nobody confirmed.
func (r *Room) progress(now time.Time) {
	r.mu.Lock()
	var ended []*transfer
	moved := false
	for _, t := range r.order {
		if t.status != Active {
			continue
		}
		if !t.incoming && t.sentAll && now.Sub(t.finished) > r.cfg.Limits.AckWait {
			r.endLocked(t, Failed, "the other device did not confirm the file")
			ended = append(ended, t)
			continue
		}
		done := t.done.Load()
		if span := now.Sub(t.lastAt).Seconds(); span >= 0.4 {
			rate := float64(done-t.lastDone) / span
			if t.speed == 0 {
				t.speed = rate
			} else {
				t.speed = 0.6*t.speed + 0.4*rate
			}
			moved = moved || done != t.lastDone
			t.lastDone, t.lastAt = done, now
		}
	}
	for _, p := range r.peers {
		l := p.link
		if g := &p.guard; !g.slowUntil.IsZero() && now.After(g.slowUntil) {
			g.slowUntil = time.Time{}
			if l.state == LinkSlow && l.open && l.connected {
				l.state, l.reason = LinkReady, ""
				moved = true
			}
		}
	}
	r.mu.Unlock()
	for _, t := range ended {
		t.release(r.store)
	}
	if moved {
		r.touch()
	}
}

// safeLabel drops what must not reach a screen from a text another device
// or the server chose: control and direction-changing characters.
func safeLabel(text string) string {
	return strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.Is(unicode.C, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return -1
		}
		return r
	}, text)
}
