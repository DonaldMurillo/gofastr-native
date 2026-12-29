package featuresnative

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	rtcfiles "github.com/DonaldMurillo/gofastr-native/extension/rtc/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const sendFilePath = "/features/send-file"

// sendFiles holds the one room of the demo. A picked file's handle stays
// open until its transfer is over.
type sendFiles struct {
	follower sync.WaitGroup
	mu       sync.Mutex
	room     *rtcfiles.Room
	dir      string
	picked   map[string]*files.Handle
	saving   string
	version  int
	changed  chan struct{}
}

var fileSender = &sendFiles{picked: map[string]*files.Handle{}, changed: make(chan struct{})}

// follow tells the room when the app leaves and returns to the screen and
// when the phone moves to another network. Start calls it once.
func (s *sendFiles) follow(events *nativeui.AppEvents, dataDir string) {
	s.mu.Lock()
	s.dir = dataDir
	s.mu.Unlock()
	states, _ := events.SubscribeLifecycle()
	networks, _ := events.SubscribeNetwork()
	s.follower.Go(func() {
		var transport string
		for states != nil || networks != nil {
			select {
			case state, ok := <-states:
				if !ok {
					states = nil
				} else if room := s.current(); room != nil && state == nativeui.Background {
					room.Pause()
				} else if room != nil {
					room.Resume()
				}
			case status, ok := <-networks:
				if !ok {
					networks = nil
				} else if room := s.current(); room != nil && transport != "" && status.Transport != transport {
					room.NetworkChanged()
				}
				transport = status.Transport
			}
		}
		s.leave()
	})
}

func (s *sendFiles) current() *rtcfiles.Room {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.room
}

func (s *sendFiles) leave() {
	s.mu.Lock()
	room, picked := s.room, s.picked
	s.room, s.picked = nil, map[string]*files.Handle{}
	s.mu.Unlock()
	if room != nil {
		room.Close()
	}
	for _, handle := range picked {
		_ = handle.Close()
	}
	s.bump()
}

// bump is the room's OnChange: it wakes the screen's Watch.
func (s *sendFiles) bump() {
	s.mu.Lock()
	s.version++
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

// text describes the room and closes the handles of finished transfers.
func (s *sendFiles) text() string {
	room := s.current()
	if room == nil {
		return "Enter the address of a GoFastr rtc room and join it from two devices. Files then travel straight between them."
	}
	state := room.State()
	var b strings.Builder
	fmt.Fprintf(&b, "Room: %s.", state.Phase)
	if state.Err != nil {
		fmt.Fprintf(&b, " %v.", state.Err)
	}
	if len(state.Peers) == 0 {
		b.WriteString("\nNo other device is here yet.")
	}
	for _, peer := range state.Peers {
		fmt.Fprintf(&b, "\n%s: %s.", peer.Name, peer.Link)
		if peer.Reason != "" {
			b.WriteString(" " + peer.Reason + ".")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, transfer := range state.Transfers {
		fmt.Fprintf(&b, "\n%s %s: %s, %d of %d bytes.", transfer.Direction, transfer.Name, transfer.Status, transfer.Done, transfer.Size)
		if transfer.Reason != "" {
			b.WriteString(" " + transfer.Reason + ".")
		}
		if handle := s.picked[transfer.ID]; handle != nil && !transfer.Live() {
			_ = handle.Close()
			delete(s.picked, transfer.ID)
		}
	}
	return b.String()
}

func sendFileRoute() nativeui.Route {
	s := fileSender
	say := func(format string, args ...any) (nativeui.Result, error) {
		return nativeui.Result{Announcement: fmt.Sprintf(format, args...)}, nil
	}
	// newest returns the last transfer that passes the test.
	newest := func(room *rtcfiles.Room, ok func(rtcfiles.Transfer) bool) (found rtcfiles.Transfer) {
		for _, transfer := range room.State().Transfers {
			if ok(transfer) {
				found = transfer
			}
		}
		return found
	}
	received := func(t rtcfiles.Transfer) bool { return t.File != nil }
	return nativeui.Route{
		Path: sendFilePath,
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			s.mu.Lock()
			version, joined := s.version, s.room != nil
			s.mu.Unlock()
			screen := nativeui.Screen{Title: "Send a file to a device", Text: s.text(), Live: &nativeui.Live{Version: strconv.Itoa(version)}}
			if !joined {
				screen.Form = &nativeui.Form{Fields: []nativeui.Field{
					{Key: "address", Label: "Room address", Placeholder: "wss://example.com/rtc/signal?room=desk", Kind: "text", Required: true},
					{Key: "token", Label: "Sign-in token", Kind: "text"},
				}}
				screen.Actions = []nativeui.Action{{ID: "join", Label: "Join", Primary: true}}
				return screen, nil
			}
			screen.Actions = []nativeui.Action{
				{ID: "pick", Label: "Pick a file and send it", Primary: true},
				{ID: "accept", Label: "Accept offered files"},
				{ID: "save", Label: "Save the last received file"},
				{ID: "leave", Label: "Leave"},
			}
			return screen, nil
		},
		Watch: func(ctx context.Context, _ nativeui.Request, seen string) (string, error) {
			for {
				s.mu.Lock()
				current, changed := strconv.Itoa(s.version), s.changed
				s.mu.Unlock()
				if current != seen {
					return current, nil
				}
				select {
				case <-ctx.Done():
					return seen, ctx.Err()
				case <-changed:
				}
			}
		},
		Actions: map[string]nativeui.Handle{
			"join": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
				s.mu.Lock()
				dir := s.dir
				s.mu.Unlock()
				room, err := rtcfiles.Join(rtcfiles.Config{
					URL:       strings.TrimSpace(request.Values["address"]),
					AuthToken: strings.TrimSpace(request.Values["token"]),
					Dir:       filepath.Join(dir, "received"),
					OnChange:  s.bump,
				})
				if err != nil {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: err.Error(), Fields: map[string]string{"address": err.Error()}}
				}
				s.mu.Lock()
				old := s.room
				s.room = room
				s.mu.Unlock()
				if old != nil {
					old.Close()
				}
				s.bump()
				return say("Joining. Keep this screen open while files travel.")
			},
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "send", StreamPick: &files.StreamPick{Title: "Choose a file to send", MaxBytes: rtcfiles.DefaultMaxFileBytes}}}, nil
			},
			"accept": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				room := s.current()
				if room == nil {
					return say("Join a room first.")
				}
				accepted := 0
				for _, transfer := range room.State().Transfers {
					if transfer.Direction == rtcfiles.Receiving && transfer.Status == rtcfiles.Waiting {
						if err := room.Accept(transfer.ID); err != nil {
							return say("%s was not accepted: %v.", transfer.Name, err)
						}
						accepted++
					}
				}
				return say("Accepted %d files.", accepted)
			},
			"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				room := s.current()
				if room == nil {
					return say("Join a room first.")
				}
				last := newest(room, received)
				if last.File == nil {
					return say("No file was received yet.")
				}
				// The answer comes later, and other files may arrive first.
				s.mu.Lock()
				s.saving = last.ID
				s.mu.Unlock()
				export := last.File.Export()
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "save", StreamExport: &export}}, nil
			},
			"leave": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				s.leave()
				return say("Left the room. Received files stay until they are saved.")
			},
		},
		Files: map[string]nativeui.FileRespond{
			"send": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				room := s.current()
				if result.Handle == nil || room == nil {
					if result.Handle != nil {
						_ = result.Handle.Close()
					}
					return say("Nothing was sent.")
				}
				for _, peer := range room.State().Peers {
					ids, err := room.Send(peer.ID, rtcfiles.FromHandle(result.Handle))
					if err != nil {
						_ = result.Handle.Close()
						return say("The file was not offered: %v.", err)
					}
					s.mu.Lock()
					s.picked[ids[0]] = result.Handle
					s.mu.Unlock()
					return say("Offered %s to %s.", result.Handle.Info().Name, peer.Name)
				}
				_ = result.Handle.Close()
				return say("No other device is in the room.")
			},
			"save": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				room := s.current()
				if result.Status != nativeui.EffectCompleted || room == nil {
					return say("The file was not saved and stays in the app.")
				}
				// The copy the person saved is theirs now. The app's own goes:
				// the one that was saved, not one that arrived meanwhile.
				s.mu.Lock()
				saved := s.saving
				s.saving = ""
				s.mu.Unlock()
				last := newest(room, func(t rtcfiles.Transfer) bool { return t.ID == saved && t.File != nil })
				if last.File == nil {
					return say("The file was saved.")
				}
				_ = last.File.Remove()
				_ = room.Dismiss(last.ID)
				return say("Saved %s.", last.Name)
			},
		},
	}
}
