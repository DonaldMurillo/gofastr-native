package blockeditor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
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
// text it stored. The editor sends that revision with its next save. Return ""
// when the stored text differs from the request, for example because it was
// merged. The editor's next save then keeps the old revision.
//
// A save that failed may have been stored without an answer. The next save of
// the editor therefore sends its text once more first, so a handler should
// accept text that is already stored and return its revision.
type RevisionSaveHandler func(ctx context.Context, req SaveRequest) (revision string, err error)

type saveSessionEntry struct {
	documentID string
	handler    RevisionSaveHandler
	status     SaveStatus
	gen        uint64
	cancel     context.CancelFunc
	leaving    bool
	done       chan struct{}
	bases      []*saveBase
	// saves counts the calls to saveText that have not returned.
	saves int
	// closing is set by CloseAfterLeaving. left is set after the last text or
	// when the wait for it is over. The session ends when no save is running.
	closing, left bool
}

// maxSaveBases bounds the editors of one session whose last saves are known.
const maxSaveBases = 16

// saveBase is what became of the saves of one editor since it last learned the
// revision its text starts from.
type saveBase struct {
	id string
	// revision replaces the one the editor sends after a save whose answer the
	// editor never got.
	revision string
	// unsure are texts whose save failed, and that may have been stored. next
	// counts the tries of those between the oldest and the newest.
	unsure []SaveRequest
	next   int
	// number is the highest number a save of this editor had.
	number uint64
}

// maxUnsure bounds the texts of one editor that may have been stored.
const maxUnsure = 4

// base returns what is known about an editor's saves, or nil without an ID.
// The registry must be locked.
func (e *saveSessionEntry) base(id string) *saveBase {
	if id == "" {
		return nil
	}
	for _, known := range e.bases {
		if known.id == id {
			return known
		}
	}
	added := &saveBase{id: id}
	if e.bases = append(e.bases, added); len(e.bases) > maxSaveBases {
		e.bases = e.bases[1:]
	}
	return added
}

// failed remembers a text that may have been stored.
func (b *saveBase) failed(req SaveRequest) {
	if slices.ContainsFunc(b.unsure, req.sameText) {
		return
	}
	if len(b.unsure) == maxUnsure {
		b.unsure = slices.Delete(b.unsure, 1, 2)
	}
	b.unsure = append(b.unsure, req)
}

// retries returns the unsure texts to send before the next one: the oldest, the
// newest and one of the others in turn. A save calls the handler for at most
// four texts.
func (b *saveBase) retries() []SaveRequest {
	last := len(b.unsure) - 1
	if last < 2 {
		return b.unsure
	}
	b.next++
	return []SaveRequest{b.unsure[0], b.unsure[1+b.next%(last-1)], b.unsure[last]}
}

// stored records a save that worked. Without a valid revision the next save
// keeps the old one, so it is refused when the stored text is not the one sent.
func (b *saveBase) stored(revision string) {
	b.unsure, b.next = nil, 0
	if validRevision(revision) {
		b.revision = revision
	}
}

func (r SaveRequest) sameText(other SaveRequest) bool {
	return r.Title == other.Title && r.Markdown == other.Markdown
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
	// Unhandled marks text that never reached the app's handler.
	Unhandled bool `json:"unhandled,omitempty"`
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
	entry := &saveSessionEntry{
		documentID: documentID,
		handler:    handler,
		status:     SaveStatus{State: SaveIdle},
	}
	saveRegistry.sessions[id] = entry
	saveRegistry.mu.Unlock()

	return id, func() { saveRegistry.close(id, entry) }, nil
}

// CloseAfterLeaving closes a session once the editor using it has sent its last
// text, or after wait when it has none to send. A save running at that time
// finishes first. Use it instead of the close function of RegisterSave when the
// screen with the editor goes away.
func CloseAfterLeaving(session string, wait time.Duration) {
	session, _ = splitSaveSession(session)
	saveRegistry.mu.Lock()
	defer saveRegistry.mu.Unlock()
	entry, ok := saveRegistry.sessions[session]
	if !ok || entry.closing {
		return
	}
	entry.closing = true
	time.AfterFunc(wait, func() {
		saveRegistry.mu.Lock()
		defer saveRegistry.mu.Unlock()
		entry.left = true
		saveRegistry.closeLeft(session, entry)
	})
}

// closeLeft unregisters a session its editor has left, unless a save is
// running. The registry must be locked.
func (r *saveSessions) closeLeft(id string, entry *saveSessionEntry) {
	if entry.left && entry.saves == 0 && r.sessions[id] == entry {
		delete(r.sessions, id)
	}
}

// close cancels a save in flight and unregisters the session.
func (r *saveSessions) close(id string, entry *saveSessionEntry) {
	r.mu.Lock()
	var cancel context.CancelFunc
	if r.sessions[id] == entry {
		entry.gen++
		cancel = entry.cancel
		entry.ended()
		delete(r.sessions, id)
	}
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Save validates inputs, invokes the registered SaveHandler for session, tracks
// save status, and returns compact JSON {"ok":true} or {"ok":false,"error":"..."}.
func Save(session, title, markdown string) string {
	return SaveRevision(session, "", title, markdown)
}

// SaveRevision is Save with the revision the edited text started from. The
// result also carries "revision" when the handler returned one. The renderers
// add "." and an ID to session that changes with every revision they learn, and
// then "." and a number that grows with every save.
func SaveRevision(session, revision, title, markdown string) string {
	session, base := splitSaveSession(session)
	return saveText(session, base, revision, title, markdown, false)
}

// LeaveRevision is SaveRevision for an editor that has closed. It sets
// SaveRequest.Leaving and waits for a save in flight instead of failing.
func LeaveRevision(session, revision, title, markdown string) string {
	session, base := splitSaveSession(session)
	return saveText(session, base, revision, title, markdown, true)
}

// splitSaveSession cuts the ID a renderer adds off a session.
func splitSaveSession(session string) (id, base string) {
	id, base, _ = strings.Cut(session, ".")
	return id, base
}

// splitSaveBase cuts the number of a save off the ID of its editor.
func splitSaveBase(base string) (id string, number uint64, ok bool) {
	id, digits, numbered := strings.Cut(base, ".")
	if !numbered {
		return id, 0, true
	}
	number, err := strconv.ParseUint(digits, 10, 64)
	return id, number, err == nil && id != ""
}

func saveText(session, base, revision, title, markdown string, leaving bool) string {
	if !validSaveSession(session) || (base != "" && !validRevision(base)) {
		return unhandledSave("invalid save session")
	}
	base, number, ok := splitSaveBase(base)
	if !ok {
		return unhandledSave("invalid save session")
	}
	if revision != "" && !validRevision(revision) {
		return unhandledSave("invalid revision")
	}
	if !plainLine(title, MaxTitleBytes) {
		return unhandledSave("invalid title")
	}
	if !validText(markdown, MaxMarkdownBytes) {
		return unhandledSave("invalid markdown")
	}
	if len(parseMarkdownLimited(markdown, MaxBlocks+1)) > MaxBlocks {
		return unhandledSave("markdown exceeds maximum blocks")
	}

	saveRegistry.mu.Lock()
	entry, ok := saveRegistry.sessions[session]
	if !ok {
		saveRegistry.mu.Unlock()
		return unhandledSave("unknown save session")
	}
	entry.saves++
	defer func() {
		saveRegistry.mu.Lock()
		defer saveRegistry.mu.Unlock()
		entry.saves--
		entry.left = entry.left || (leaving && entry.closing)
		saveRegistry.closeLeft(session, entry)
	}()
	for ok && entry.cancel != nil && (leaving || entry.leaving) {
		saveRegistry.free.Wait()
		_, ok = saveRegistry.sessions[session]
	}
	if !ok {
		saveRegistry.mu.Unlock()
		return unhandledSave("unknown save session")
	}
	if entry.cancel != nil {
		saveRegistry.mu.Unlock()
		return unhandledSave("save already in flight")
	}
	if known := entry.base(base); known != nil && number > 0 {
		// A save that was late on its way must not replace the text after it.
		if number < known.number {
			saveRegistry.mu.Unlock()
			return encodeSaveResult(false, "a newer save came first")
		}
		known.number = number
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry.gen++
	myGen := entry.gen
	entry.cancel = cancel
	entry.leaving = leaving
	entry.status = SaveStatus{State: SaveInFlight}
	prevDone := entry.done
	docID := entry.documentID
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

	req := SaveRequest{
		Session:    session,
		DocumentID: docID,
		Revision:   revision,
		Title:      title,
		Markdown:   markdown,
		Leaving:    leaving,
	}
	stored, err := entry.save(ctx, base, req)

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

// save hands text to the handler. Text of the same editor whose save failed goes
// first: when it was stored after all, the new text starts from its revision.
// Saves of a session take turns, so only the list of bases needs the lock.
func (e *saveSessionEntry) save(ctx context.Context, id string, req SaveRequest) (string, error) {
	saveRegistry.mu.Lock()
	base := e.base(id)
	saveRegistry.mu.Unlock()
	if base == nil || req.Revision == "" {
		return e.handler(ctx, req)
	}
	if base.revision != "" {
		req.Revision = base.revision
	}
	for _, unsure := range base.retries() {
		if unsure.sameText(req) {
			continue
		}
		unsure.Revision = req.Revision
		stored, err := e.handler(ctx, unsure)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err == nil {
			base.stored(stored)
			if base.revision != "" {
				req.Revision = base.revision
			}
			break
		}
	}
	stored, err := e.handler(ctx, req)
	if err != nil {
		req.Leaving = false
		base.failed(req)
		return stored, err
	}
	base.stored(stored)
	return stored, nil
}

// Cancel cancels any in-flight save for session and records SaveCancelled.
func Cancel(session string) {
	session, _ = splitSaveSession(session)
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

// unhandledSave is the result for text the app's handler never got.
func unhandledSave(errMsg string) string {
	return marshalSaveResult(saveResult{Error: sanitizeSaveError(errMsg), Unhandled: true})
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
