package blockeditor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// SaveRequest carries a validated document save payload to a Go SaveHandler.
type SaveRequest struct {
	Session    string
	DocumentID string
	Title      string
	Markdown   string
}

// SaveState reports the lifecycle state of a registered Go save session.
type SaveState string

const (
	SaveIdle      SaveState = "idle"
	SaveInFlight  SaveState = "in_flight"
	SaveSaved     SaveState = "saved"
	SaveFailed    SaveState = "failed"
	SaveCancelled SaveState = "cancelled"
)

// SaveStatus records the latest state and bounded error for a save session.
type SaveStatus struct {
	State SaveState
	Error string
}

// SaveHandler persists a document edit on the Go side. Context is cancelled if
// the renderer cancels the save or the session is closed.
type SaveHandler func(ctx context.Context, req SaveRequest) error

type saveSessionEntry struct {
	documentID string
	handler    SaveHandler
	status     SaveStatus
	gen        uint64
	cancel     context.CancelFunc
}

type saveResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

var saveRegistry = struct {
	mu       sync.Mutex
	sessions map[string]*saveSessionEntry
}{
	sessions: make(map[string]*saveSessionEntry),
}

// RegisterSave binds a Go-owned SaveHandler for documentID and returns an
// opaque SaveSession token ("blk-<hex>") to place in Document.SaveSession
// alongside a close function that cancels any in-flight save and unregisters
// the session.
func RegisterSave(documentID string, handler SaveHandler) (sessionID string, close func(), err error) {
	if !behavior.SafeToken(documentID) || len(documentID) > MaxIDBytes {
		return "", nil, errors.New("blockeditor: invalid document id")
	}
	if handler == nil {
		return "", nil, errors.New("blockeditor: nil save handler")
	}

	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", nil, err
	}
	id := "blk-" + hex.EncodeToString(token[:])

	saveRegistry.mu.Lock()
	if len(saveRegistry.sessions) >= MaxActiveSaveSession {
		saveRegistry.mu.Unlock()
		return "", nil, errors.New("blockeditor: too many active save sessions")
	}
	saveRegistry.sessions[id] = &saveSessionEntry{
		documentID: documentID,
		handler:    handler,
		status:     SaveStatus{State: SaveIdle},
	}
	saveRegistry.mu.Unlock()

	var once sync.Once
	closeFn := func() {
		once.Do(func() {
			saveRegistry.mu.Lock()
			entry, ok := saveRegistry.sessions[id]
			var cancel context.CancelFunc
			if ok {
				entry.gen++
				cancel = entry.cancel
				entry.cancel = nil
				delete(saveRegistry.sessions, id)
			}
			saveRegistry.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		})
	}
	return id, closeFn, nil
}

// Save validates inputs, invokes the registered SaveHandler for session, tracks
// save status, and returns compact JSON {"ok":true} or {"ok":false,"error":"..."}.
func Save(session, title, markdown string) string {
	if !validSaveSession(session) {
		return encodeSaveResult(false, "invalid save session")
	}
	if !plainLine(title, MaxTitleBytes) {
		return encodeSaveResult(false, "invalid title")
	}
	if !validText(markdown, MaxMarkdownBytes) {
		return encodeSaveResult(false, "invalid markdown")
	}
	if len(parseMarkdownLimited(markdown, MaxBlocks+1)) > MaxBlocks {
		return encodeSaveResult(false, "markdown exceeds maximum blocks")
	}

	saveRegistry.mu.Lock()
	entry, ok := saveRegistry.sessions[session]
	if !ok {
		saveRegistry.mu.Unlock()
		return encodeSaveResult(false, "unknown save session")
	}
	if entry.cancel != nil {
		saveRegistry.mu.Unlock()
		return encodeSaveResult(false, "save already in flight")
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry.gen++
	myGen := entry.gen
	entry.cancel = cancel
	entry.status = SaveStatus{State: SaveInFlight}
	docID := entry.documentID
	handler := entry.handler
	saveRegistry.mu.Unlock()

	defer cancel()

	err := handler(ctx, SaveRequest{
		Session:    session,
		DocumentID: docID,
		Title:      title,
		Markdown:   markdown,
	})

	saveRegistry.mu.Lock()
	current, exists := saveRegistry.sessions[session]
	stillCurrent := exists && current == entry && current.gen == myGen
	if stillCurrent {
		current.cancel = nil
	}
	cancelled := ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	if !stillCurrent || cancelled {
		if stillCurrent {
			current.status = SaveStatus{State: SaveCancelled}
		}
		saveRegistry.mu.Unlock()
		return encodeSaveResult(false, "save cancelled")
	}
	if err != nil {
		msg := sanitizeSaveError(err.Error())
		current.status = SaveStatus{State: SaveFailed, Error: msg}
		saveRegistry.mu.Unlock()
		return encodeSaveResult(false, msg)
	}
	current.status = SaveStatus{State: SaveSaved}
	saveRegistry.mu.Unlock()
	return encodeSaveResult(true, "")
}

// Cancel cancels any in-flight save for session and records SaveCancelled.
func Cancel(session string) {
	cancelSession(session)
}

func cancelSession(session string) bool {
	if !validSaveSession(session) {
		return false
	}
	saveRegistry.mu.Lock()
	entry, ok := saveRegistry.sessions[session]
	var cancel context.CancelFunc
	if ok {
		entry.gen++
		cancel = entry.cancel
		entry.cancel = nil
		entry.status = SaveStatus{State: SaveCancelled}
	}
	saveRegistry.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return ok
}

// Status returns the current SaveStatus for an active save session.
func Status(session string) (SaveStatus, bool) {
	if !validSaveSession(session) {
		return SaveStatus{}, false
	}
	saveRegistry.mu.Lock()
	entry, ok := saveRegistry.sessions[session]
	if !ok {
		saveRegistry.mu.Unlock()
		return SaveStatus{}, false
	}
	status := entry.status
	saveRegistry.mu.Unlock()
	return status, true
}

func encodeSaveResult(ok bool, errMsg string) string {
	res := saveResult{OK: ok}
	if !ok {
		res.Error = sanitizeSaveError(errMsg)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return `{"ok":false,"error":"save failed"}`
	}
	return string(encoded)
}

func sanitizeSaveError(raw string) string {
	if raw == "" {
		return "save failed"
	}
	var b strings.Builder
	b.Grow(min(len(raw), MaxSaveErrorBytes))
	for _, r := range raw {
		if r == utf8.RuneError && !utf8.ValidString(raw) {
			continue
		}
		if unicode.IsControl(r) {
			r = ' '
		}
		runeLen := utf8.RuneLen(r)
		if runeLen <= 0 || b.Len()+runeLen > MaxSaveErrorBytes {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "save failed"
	}
	return out
}
