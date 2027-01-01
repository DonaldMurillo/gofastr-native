// Package files sends files straight between the devices in a GoFastr
// battery/rtc room: phone to phone, phone to browser, phone to terminal. The
// server only introduces the devices. The files travel over WebRTC data
// channels and the server never sees them.
//
//	room, err := files.Join(files.Config{URL: "wss://chat.example.com/rtc/signal?room=desk", AuthToken: token, Dir: privateDir, OnChange: redraw})
//	defer room.Close()
//	ids, err := room.Send(peerID, files.FromHandle(picked))
//	room.Accept(room.State().Transfers[0].ID)
//
// It has no screen: the app draws State. It uses github.com/pion/webrtc and
// needs no C compiler, so it runs in a phone app bound with gomobile and in
// terminal and desktop programs. Only apps that import it carry WebRTC.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"

	devfiles "github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/rtcroom"
)

const (
	// DefaultLabel is the data channel's label when Config.Label is empty.
	DefaultLabel = "files"
	// DefaultMaxFileBytes is the largest file a room takes when
	// Config.MaxFileBytes is zero.
	DefaultMaxFileBytes = 4 << 30
	// ChunkBytes is the most file data one binary frame carries.
	ChunkBytes = 64 << 10
	// MaxPeers is how many other devices a room connects to. More are
	// ignored until one leaves.
	MaxPeers = 16
	// MaxOpenOffers is how many unanswered offers Send keeps open with one
	// device. Further files wait until one is answered.
	MaxOpenOffers = 16
	// MaxIncomingOffers is how many unanswered offers one device may have
	// here. Further ones are declined.
	MaxIncomingOffers = 64
	// MaxPeerTransfers is how many received transfers of one device State
	// holds, finished ones included. The oldest finished ones that hold no
	// file make room for new offers.
	MaxPeerTransfers = 128
	// MaxTransfers is how many transfers State holds. The oldest finished
	// ones that hold no received file make room for new ones. When none can
	// go, offers are declined and Send returns ErrTooMany.
	MaxTransfers = 256

	mediaTypeDefault = "application/octet-stream"
	maxSourceName    = 255
	maxOfferName     = 1024
	maxMediaType     = 128
)

// Reasons a room ended on its own, or a call was refused. State.Err holds
// one of the first five, or the last connection error while the room
// reconnects.
var (
	ErrElsewhere = errors.New("files: this device joined the room from somewhere else")
	ErrRefused   = errors.New("files: the server refused the connection")
	ErrSignedOut = errors.New("files: the sign-in is not valid any more")
	ErrFull      = errors.New("files: the room is full")
	ErrOver      = errors.New("files: the room is closed")
	ErrClosed    = errors.New("files: this room was left")
	ErrNoPeer    = errors.New("files: no such device in the room")
	ErrBlocked   = errors.New("files: this device is blocked for a while because it sent too many messages")
	ErrNoFile    = errors.New("files: no such transfer")
	ErrDiskFull  = errors.New("files: not enough free space")
	ErrTooMany   = errors.New("files: too many transfers, dismiss finished ones first")
)

// Config describes one room.
type Config struct {
	// URL is the signaling address with its room query. It must be wss, or ws
	// to this computer. It must not carry a credential.
	URL string
	// AuthToken is sent as a bearer token in the upgrade header, to URL only.
	// It is kept out of State, errors and logs.
	AuthToken string
	// Label and ChannelID name the data channel that both sides create.
	// They default to "files" and 0 and must match on every device.
	Label     string
	ChannelID uint16
	// MaxFileBytes is the largest file to send or take. Larger offers are
	// declined. It defaults to 4 GiB.
	MaxFileBytes int64
	// Dir is the folder that keeps received files. It must be private to the
	// app. It defaults to a folder in the user's cache directory, which a
	// phone app does not have: pass one there.
	Dir string
	// OnChange is called after State changed, from a goroutine of the room
	// and never twice at once. It may call the room, also Close.
	OnChange func()
	// Settings tunes the WebRTC stack, for example its network interfaces.
	// The stack logs nothing unless Settings has a LoggerFactory.
	Settings *webrtc.SettingEngine
	// Limits changes waiting times, for tests. The zero value is right for
	// apps.
	Limits Limits
}

// Limits are the room's waiting times.
type Limits struct {
	// LinkGrace is how long a transfer waits for a lost connection between
	// two devices before it fails. It defaults to 90 seconds.
	LinkGrace time.Duration
	// BarFor is how long a device that floods is ignored. It defaults to one
	// minute.
	BarFor time.Duration
	// AckWait is how long a sent file waits for the other side's answer
	// after its last byte left. It defaults to two minutes.
	AckWait time.Duration
	// FreeSpace says how many bytes the folder's disk has free, and whether
	// that is known. It defaults to asking the system.
	FreeSpace func() (free int64, known bool)
}

// Phase is where the connection to the room's server stands.
type Phase string

const (
	Connecting   Phase = "connecting"
	Connected    Phase = "connected"
	Reconnecting Phase = "reconnecting"
	Ended        Phase = "ended"
)

// Link is the state of the direct connection to one device.
type Link string

const (
	// LinkOpening is a connection that is being made.
	LinkOpening Link = "opening"
	// LinkReady is a connection files can travel on.
	LinkReady Link = "ready"
	// LinkSlow is a connection that takes long to open, was interrupted and
	// is being repaired, or belongs to a device that sends too many messages
	// and is held back. Peer.Reason says which.
	LinkSlow Link = "slow"
	// LinkBlocked is no connection: no path was found, or the device is
	// ignored for a while after flooding. Peer.Reason says which.
	LinkBlocked Link = "blocked"
)

// Peer is another device in the room.
type Peer struct {
	ID, User, Name string
	Link           Link
	// Reason explains a slow or blocked link, and a relayed one, in words
	// an app can show.
	Reason string
	// Relayed is true while the files travel through the server's relay
	// because the devices found no direct path. That is slower, and the relay
	// carries the bytes but cannot read them.
	Relayed bool
	// Away is true for a device that lost the server while a transfer with
	// it goes on.
	Away bool
}

// Direction says which way a file travels.
type Direction string

const (
	Sending   Direction = "sending"
	Receiving Direction = "receiving"
)

// Status is where a transfer stands.
type Status string

const (
	// Waiting is an offer nobody answered yet. A received one waits for
	// Accept or Decline.
	Waiting Status = "waiting"
	// Active is a file on its way. A sent one stays active until the other
	// device confirmed it.
	Active Status = "active"
	// Done is a file that arrived whole.
	Done Status = "done"
	// Declined is an offer the receiver said no to.
	Declined Status = "declined"
	// Cancelled is a transfer one side stopped.
	Cancelled Status = "cancelled"
	// Failed is a transfer that broke. Reason says why.
	Failed Status = "failed"
)

// Transfer is one file on its way, or the record of one that ended.
type Transfer struct {
	// ID names the transfer in this room's calls.
	ID        string
	Direction Direction
	// Peer is the other device's ID and PeerName its name when it was known.
	Peer, PeerName string
	// Name is the file's name. For a received file it is made safe to show
	// and to store.
	Name, MediaType string
	Size            int64
	// Done is how many bytes were sent or stored so far.
	Done int64
	// Speed is bytes per second over the last seconds.
	Speed  float64
	Status Status
	// Reason says why a transfer was declined, cancelled or failed.
	Reason string
	// Verified is true for a received file whose SHA-256 the sender gave and
	// this device checked. It is false for a sent file: the other device's
	// answer does not say whether it checked the hash.
	Verified bool
	// File is the received file once Status is Done.
	File *Received
}

// Live reports whether the transfer is still waiting or running.
func (t Transfer) Live() bool { return t.Status == Waiting || t.Status == Active }

// State is a copy of what the room looks like now.
type State struct {
	Phase Phase
	// Err says why the room ended, or what keeps it from connecting.
	Err error
	// Self is this device's ID in the room, once known.
	Self string
	// Paused is true between Pause and Resume.
	Paused bool
	// Peers is in the order they joined.
	Peers []Peer
	// Transfers is in the order they started.
	Transfers []Transfer
}

// Source is a file to send. Open is called once the other device accepted,
// from a goroutine of the room, and its reader is closed by the room. Closing
// the reader must unblock a pending Read.
type Source struct {
	Name      string
	MediaType string
	Size      int64
	Open      func() (io.ReadCloser, error)
}

// FromHandle sends a file the person picked with device/files StreamPick or
// MultiPick. The handle must stay open until the transfer ended.
func FromHandle(handle *devfiles.Handle) Source {
	if handle == nil {
		return Source{}
	}
	info := handle.Info()
	return Source{Name: info.Name, MediaType: info.MediaType, Size: info.Size, Open: handle.Open}
}

// FromPath sends a file by its path, for programs on a computer.
func FromPath(path string) (Source, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Source{}, fmt.Errorf("files: the file cannot be read: %w", pathless(err))
	}
	if !info.Mode().IsRegular() {
		return Source{}, errors.New("files: only regular files can be sent")
	}
	kind := mime.TypeByExtension(filepath.Ext(path))
	if kind == "" || len(kind) > maxMediaType {
		kind = mediaTypeDefault
	}
	return Source{Name: filepath.Base(path), MediaType: kind, Size: info.Size(), Open: func() (io.ReadCloser, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, pathless(err)
		}
		return file, nil
	}}, nil
}

func (s *Source) check(limit int64) error {
	if s.Open == nil {
		return errors.New("files: a file to send needs a way to open it")
	}
	if s.Name == "" || len(s.Name) > maxSourceName || !utf8.ValidString(s.Name) || strings.ContainsAny(s.Name, `/\`) || strings.ContainsFunc(s.Name, unicode.IsControl) {
		return errors.New("files: a file to send needs a plain name of at most 255 bytes")
	}
	if s.MediaType == "" {
		s.MediaType = mediaTypeDefault
	}
	if !plainMediaType(s.MediaType) {
		return errors.New("files: the media type is not valid")
	}
	if s.Size < 0 {
		return errors.New("files: the file size is not known")
	}
	if s.Size > limit {
		return fmt.Errorf("files: %q has %s and the limit is %s", s.Name, bytesText(s.Size), bytesText(limit))
	}
	return nil
}

func plainMediaType(kind string) bool {
	if kind == "" || len(kind) > maxMediaType || strings.ContainsFunc(kind, func(r rune) bool { return r < ' ' || r > '~' }) {
		return false
	}
	parsed, _, err := mime.ParseMediaType(kind)
	return err == nil && strings.Contains(parsed, "/")
}

// Room is one joined room. Its methods are safe from any goroutine.
type Room struct {
	cfg     Config
	api     *webrtc.API
	store   *store
	ctx     context.Context
	cancel  context.CancelFunc
	tasks   chan func()
	done    chan struct{}
	changed chan struct{}
	kick    chan struct{}
	left    atomic.Bool
	senders sync.WaitGroup

	mu        sync.Mutex
	phase     Phase
	err       error
	selfID    string
	paused    bool
	peers     map[string]*peer
	transfers map[string]*transfer
	order     []*transfer
	seq       uint64
	bars      map[string]time.Time

	// Owned by the run goroutine.
	conn     *signalingConn
	self     rtcroom.PeerInfo
	ice      []webrtc.ICEServer
	lastTick time.Time
	wokeAt   time.Time
	joins    bucket
	rejoins  map[string]*bucket
}

// Join checks the Config, opens the folder and joins the room in the
// background. Watch State for the outcome. The error is about the Config and
// the folder only.
func Join(cfg Config) (*Room, error) {
	switch rtcroom.CheckURL(cfg.URL) {
	case rtcroom.URLInvalid:
		return nil, errors.New("files: the signaling address is not valid")
	case rtcroom.URLCredential:
		return nil, errors.New("files: the signaling address must not carry a credential")
	case rtcroom.URLInsecure:
		return nil, errors.New("files: the signaling address must be wss, or ws to this computer")
	}
	if !rtcroom.ValidToken(cfg.AuthToken) {
		return nil, errors.New("files: the sign-in token has characters a header cannot carry")
	}
	if cfg.Label == "" {
		cfg.Label = DefaultLabel
	}
	if len(cfg.Label) > 64 || strings.ContainsFunc(cfg.Label, func(r rune) bool { return r < ' ' || r > '~' }) {
		return nil, errors.New("files: the channel label must be at most 64 plain characters")
	}
	if cfg.ChannelID > 1023 {
		return nil, errors.New("files: the channel ID must be at most 1023")
	}
	if cfg.MaxFileBytes < 0 {
		return nil, errors.New("files: the size limit must not be negative")
	}
	if cfg.MaxFileBytes == 0 {
		cfg.MaxFileBytes = DefaultMaxFileBytes
	}
	if cfg.Limits.LinkGrace <= 0 {
		cfg.Limits.LinkGrace = 90 * time.Second
	}
	if cfg.Limits.BarFor <= 0 {
		cfg.Limits.BarFor = time.Minute
	}
	if cfg.Limits.AckWait <= 0 {
		cfg.Limits.AckWait = 2 * time.Minute
	}
	if cfg.Dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return nil, errors.New("files: set Config.Dir to a private folder for received files")
		}
		cfg.Dir = filepath.Join(cache, "gofastr-rtc-files")
	}
	settings := webrtc.SettingEngine{}
	if cfg.Settings != nil {
		settings = *cfg.Settings
	}
	if settings.LoggerFactory == nil {
		// The default one writes over a terminal app's screen.
		settings.LoggerFactory = &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}
	}
	// No frame of the format is larger, so nothing larger is put together
	// in memory, whatever the other side sends.
	settings.SetSCTPMaxMessageSize(frameBytes)
	store, err := openStore(cfg.Dir)
	if err != nil {
		return nil, err
	}
	if cfg.Limits.FreeSpace != nil {
		store.free = cfg.Limits.FreeSpace
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &Room{
		cfg:    cfg,
		api:    webrtc.NewAPI(webrtc.WithSettingEngine(settings)),
		store:  store,
		ctx:    ctx,
		cancel: cancel,
		tasks:  make(chan func(), 256),
		done:   make(chan struct{}),
		// One pending note is enough: OnChange reads the newest State.
		changed:   make(chan struct{}, 1),
		kick:      make(chan struct{}, 1),
		phase:     Connecting,
		peers:     map[string]*peer{},
		transfers: map[string]*transfer{},
		bars:      map[string]time.Time{},
		joins:     bucket{burst: 32, perSecond: 2},
		rejoins:   map[string]*bucket{},
	}
	go r.run()
	go r.notify()
	return r, nil
}

// State returns the current state.
func (r *Room) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := State{Phase: r.phase, Err: r.err, Self: r.selfID, Paused: r.paused}
	for _, p := range r.peers {
		s.Peers = append(s.Peers, p.view())
	}
	slices.SortFunc(s.Peers, func(a, b Peer) int {
		x, y := r.peers[a.ID].info, r.peers[b.ID].info
		if rtcroom.Before(x, y) {
			return -1
		}
		return 1
	})
	s.Transfers = make([]Transfer, 0, len(r.order))
	for _, t := range r.order {
		// A message can arrive before the local OnOpen callback. Wait for
		// opened to notify observers so they can accept the offer immediately.
		if t.incoming && t.status == Waiting && (t.link == nil || !t.link.open) {
			continue
		}
		s.Transfers = append(s.Transfers, t.view())
	}
	return s
}

// Done is closed when the room is over.
func (r *Room) Done() <-chan struct{} { return r.done }

// Close leaves the room. Running transfers are cancelled, unfinished files
// are removed, and received files stay. After Close no new OnChange call
// starts.
func (r *Room) Close() {
	r.left.Store(true)
	r.cancel()
	<-r.done
}

// Pause tells the room that the app went to the background. Transfers go on
// for as long as the system lets the app run. iOS stops an app moments after
// it left the screen. Android does so later, or not while a foreground
// service runs. Nothing is cancelled here: Resume finds out what survived.
func (r *Room) Pause() {
	r.mu.Lock()
	r.paused = true
	r.mu.Unlock()
	r.touch()
}

// Resume tells the room that the app is on screen again. The room checks
// that the server still answers and joins anew only when it does not, has
// lost connections to other devices repaired, and ends the transfers whose
// connection did not survive, with a reason. A room also does this by itself
// when it notices that it was stopped for a while.
func (r *Room) Resume() {
	r.mu.Lock()
	r.paused = false
	r.mu.Unlock()
	r.do(r.refresh)
	r.touch()
}

// NetworkChanged tells the room that the device moved to another network,
// such as from Wi-Fi to mobile data. The room does what Resume does: a
// server connection that still answers is kept, a dead one is replaced, and
// new paths are looked for to the devices whose connection is down. Running
// transfers go on when a path is found before Limits.LinkGrace is over.
func (r *Room) NetworkChanged() {
	r.do(r.refresh)
}

func (r *Room) do(task func()) {
	select {
	case r.tasks <- task:
	case <-r.ctx.Done():
	}
}

// post is do for callers that must not wait, such as a data channel's reader.
func (r *Room) post(task func()) {
	select {
	case r.tasks <- task:
	case <-r.ctx.Done():
	default:
		go r.do(task)
	}
}

// touch says that State changed.
func (r *Room) touch() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// notify calls OnChange from its own goroutine, so a callback can call the
// room, and a slow one holds nothing up.
func (r *Room) notify() {
	for {
		select {
		case <-r.changed:
		case <-r.done:
			// The last change, such as why the room ended.
			if !r.left.Load() && r.cfg.OnChange != nil {
				r.cfg.OnChange()
			}
			return
		}
		if r.left.Load() {
			return
		}
		if r.cfg.OnChange != nil {
			r.cfg.OnChange()
		}
	}
}

func (r *Room) fail(err error) {
	r.mu.Lock()
	r.err = err
	r.mu.Unlock()
	r.cancel()
}
