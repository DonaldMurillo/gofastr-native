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
	// Revision is the Document.Revision the edited text started from.
	Revision string
	Title    string
	Markdown string
	// Leaving marks the last save of an editor with Document.AutoSave that has
	// closed. Nobody sees its error. A handler that fails should keep the text
	// and return it as Document.Draft when the document opens again.
	Leaving bool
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

// RevisionSaveHandler is a SaveHandler that also returns the revision of the
// text it stored. The editor sends that revision with its next save.
type RevisionSaveHandler func(ctx context.Context, req SaveRequest) (revision string, err error)

type saveSessionEntry struct {
	documentID string
	handler    RevisionSaveHandler
	status     SaveStatus
	gen        uint64
	cancel     context.CancelFunc
	leaving    bool
	done       chan struct{}
}

// ended records that no save is in flight and wakes the saves waiting for it.
// The registry must be locked.
func (e *saveSessionEntry) ended() {
	e.cancel = nil
	e.leaving = false
	saveRegistry.free.Broadcast()
}

type saveResult struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	Revision string `json:"revision,omitempty"`
}

type saveSessions struct {
	mu       sync.Mutex
	free     *sync.Cond
	sessions map[string]*saveSessionEntry
}

var saveRegistry = newSaveSessions()

func newSaveSessions() *saveSessions {
	r := &saveSessions{sessions: make(map[string]*saveSessionEntry)}
	r.free = sync.NewCond(&r.mu)
	return r
}

// RegisterSave binds a Go-owned SaveHandler for documentID and returns an
// opaque SaveSession token ("blk-<hex>") to place in Document.SaveSession
// alongside a close function that cancels any in-flight save and unregisters
// the session.
func RegisterSave(documentID string, handler SaveHandler) (sessionID string, close func(), err error) {
	if handler == nil {
		return "", nil, errors.New("blockeditor: nil save handler")
	}
	return RegisterRevisionSave(documentID, func(ctx context.Context, req SaveRequest) (string, error) {
		return "", handler(ctx, req)
	})
}

// RegisterRevisionSave is RegisterSave for documents that set
// Document.Revision. A returned revision must be a safe token of at most
// MaxIDBytes; any other value is ignored.
func RegisterRevisionSave(documentID string, handler RevisionSaveHandler) (sessionID string, close func(), err error) {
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
				entry.ended()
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
	return SaveRevision(session, "", title, markdown)
}

// SaveRevision is Save with the revision the edited text started from. The
// result also carries "revision" when the handler returned one.
func SaveRevision(session, revision, title, markdown string) string {
	return saveText(session, revision, title, markdown, false)
}

// LeaveRevision is SaveRevision for an editor that has closed. It sets
// SaveRequest.Leaving and waits for a save in flight instead of failing.
func LeaveRevision(session, revision, title, markdown string) string {
	return saveText(session, revision, title, markdown, true)
}

func saveText(session, revision, title, markdown string, leaving bool) string {
	if !validSaveSession(session) {
		return encodeSaveResult(false, "invalid save session")
	}
	if revision != "" && !validRevision(revision) {
		return encodeSaveResult(false, "invalid revision")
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
	for ok && entry.cancel != nil && (leaving || entry.leaving) {
		saveRegistry.free.Wait()
		entry, ok = saveRegistry.sessions[session]
	}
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
	entry.leaving = leaving
	entry.status = SaveStatus{State: SaveInFlight}
	prevDone := entry.done
	docID := entry.documentID
	handler := entry.handler
	myDone := make(chan struct{})
	if prevDone == nil {
		entry.done = myDone
	}
	saveRegistry.mu.Unlock()

	defer cancel()

	if prevDone != nil {
		select {
		case <-prevDone:
		case <-ctx.Done():
			saveRegistry.mu.Lock()
			if current, exists := saveRegistry.sessions[session]; exists && current == entry && current.gen == myGen {
				current.ended()
				current.status = SaveStatus{State: SaveCancelled}
			}
			saveRegistry.mu.Unlock()
			return encodeSaveResult(false, "save cancelled")
		}

		saveRegistry.mu.Lock()
		current, exists := saveRegistry.sessions[session]
		if !exists || current != entry || current.gen != myGen || ctx.Err() != nil {
			if exists && current == entry && current.gen == myGen {
				current.ended()
				current.status = SaveStatus{State: SaveCancelled}
			}
			saveRegistry.mu.Unlock()
			return encodeSaveResult(false, "save cancelled")
		}
		entry.done = myDone
		saveRegistry.mu.Unlock()
	}

	finished := false
	defer func() {
		if !finished {
			saveRegistry.mu.Lock()
			if entry.done == myDone {
				entry.done = nil
			}
			if current, exists := saveRegistry.sessions[session]; exists && current == entry && current.gen == myGen {
				current.ended()
				current.status = SaveStatus{State: SaveFailed, Error: "save failed"}
			}
			saveRegistry.mu.Unlock()
			close(myDone)
		}
	}()

	stored, err := handler(ctx, SaveRequest{
		Session:    session,
		DocumentID: docID,
		Revision:   revision,
		Title:      title,
		Markdown:   markdown,
		Leaving:    leaving,
	})

	saveRegistry.mu.Lock()
	if entry.done == myDone {
		entry.done = nil
	}
	current, exists := saveRegistry.sessions[session]
	stillCurrent := exists && current == entry && current.gen == myGen
	if stillCurrent {
		current.ended()
	}
	cancelled := ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
	var res string
	if !stillCurrent || cancelled {
		if stillCurrent {
			current.status = SaveStatus{State: SaveCancelled}
		}
		res = encodeSaveResult(false, "save cancelled")
	} else if err != nil {
		msg := sanitizeSaveError(err.Error())
		current.status = SaveStatus{State: SaveFailed, Error: msg}
		res = encodeSaveResult(false, msg)
	} else {
		current.status = SaveStatus{State: SaveSaved}
		if !validRevision(stored) {
			stored = ""
		}
		res = marshalSaveResult(saveResult{OK: true, Revision: stored})
	}
	saveRegistry.mu.Unlock()
	finished = true
	close(myDone)
	return res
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
		entry.ended()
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
	return marshalSaveResult(res)
}

func validRevision(revision string) bool {
	return behavior.SafeToken(revision) && len(revision) <= MaxIDBytes
}

func marshalSaveResult(res saveResult) string {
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
