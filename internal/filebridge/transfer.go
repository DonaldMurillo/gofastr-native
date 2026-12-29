// Package filebridge connects admitted native file effects to their binary I/O.
package filebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

const ChunkSize = 32 << 10

var (
	ErrUnavailable = errors.New("files: transfer is unavailable")
	ErrRevoked     = errors.New("files: handle was revoked")
	errTransfer    = errors.New("files: transfer failed")
)

// Info is the validated metadata of a complete import.
type Info struct {
	Name, MediaType string
	Size            int64
}

// Handle owns a private snapshot of one imported file. Close revokes access.
// Copies of a Handle share the same ownership and revocation.
type Handle struct {
	info Info
	blob *blob
}

type blob struct {
	id          string
	mu          sync.Mutex
	file        *os.File
	nextWatcher uint64
	watchers    map[uint64]func()
}

// NewHandle wraps an open file as a snapshot handle, without copying it. The
// handle owns file and closes it. The caller keeps the file's bytes as they
// are while the handle is open.
func NewHandle(file *os.File, name, mediaType string) (*Handle, error) {
	if file == nil {
		return nil, ErrUnavailable
	}
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		_ = file.Close()
		return nil, errTransfer
	}
	var rawID [16]byte
	if _, err := rand.Read(rawID[:]); err != nil {
		_ = file.Close()
		return nil, errTransfer
	}
	return &Handle{info: Info{Name: name, MediaType: mediaType, Size: stat.Size()}, blob: &blob{id: hex.EncodeToString(rawID[:]), file: file}}, nil
}

// HandleID returns the opaque process-local identifier for an imported handle,
// or "" if the handle is nil or uninitialized.
func HandleID(h *Handle) string {
	if h == nil || h.blob == nil {
		return ""
	}
	return h.blob.id
}

// HandleActive reports whether h owns a live, unrevoked snapshot.
func HandleActive(h *Handle) bool {
	if h == nil || h.blob == nil || h.blob.id == "" {
		return false
	}
	h.blob.mu.Lock()
	defer h.blob.mu.Unlock()
	return h.blob.file != nil
}

// HandleOnRevoke registers fn to run once when h is revoked by Close.
// If h is already inactive or revoked, fn runs immediately and the returned
// stop function is a no-op. Calling stop unregisters fn if it has not fired.
func HandleOnRevoke(h *Handle, fn func()) func() {
	if fn == nil {
		return func() {}
	}
	if h == nil || h.blob == nil || h.blob.id == "" {
		fn()
		return func() {}
	}
	b := h.blob
	b.mu.Lock()
	if b.file == nil {
		b.mu.Unlock()
		fn()
		return func() {}
	}
	b.nextWatcher++
	id := b.nextWatcher
	if b.watchers == nil {
		b.watchers = make(map[uint64]func())
	}
	b.watchers[id] = fn
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.watchers, id)
			if len(b.watchers) == 0 {
				b.watchers = nil
			}
			b.mu.Unlock()
		})
	}
}

// SameHandle reports whether a and b reference the same underlying snapshot.
func SameHandle(a, b *Handle) bool {
	return a != nil && b != nil && a.blob != nil && a.blob == b.blob
}

// Info returns the filename, media type and observed byte count.
func (h *Handle) Info() Info {
	return h.info
}

// Open returns an independent reader at the start of the imported file.
// Close the reader after use. Closing the handle revokes all its readers.
func (h *Handle) Open() (io.ReadCloser, error) {
	if h == nil || h.blob == nil {
		return nil, ErrRevoked
	}
	h.blob.mu.Lock()
	defer h.blob.mu.Unlock()
	if h.blob.file == nil {
		return nil, ErrRevoked
	}
	return &handleReader{reader: io.NewSectionReader(h.blob.file, 0, h.info.Size), blob: h.blob}, nil
}

// Close revokes the handle and releases its private snapshot. It is idempotent.
func (h *Handle) Close() error {
	if h == nil || h.blob == nil {
		return nil
	}
	h.blob.mu.Lock()
	if h.blob.file == nil {
		h.blob.mu.Unlock()
		return nil
	}
	err := h.blob.file.Close()
	h.blob.file = nil
	watchers := h.blob.watchers
	h.blob.watchers = nil
	h.blob.mu.Unlock()
	for _, fn := range watchers {
		fn()
	}
	if err != nil {
		return errTransfer
	}
	return nil
}

type handleReader struct {
	mu     sync.Mutex
	reader *io.SectionReader
	blob   *blob
}

func (r *handleReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reader == nil {
		return 0, io.ErrClosedPipe
	}
	r.blob.mu.Lock()
	defer r.blob.mu.Unlock()
	if r.blob.file == nil {
		return 0, ErrRevoked
	}
	n, err := r.reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = errTransfer
	}
	return n, err
}

func (r *handleReader) Close() error {
	r.mu.Lock()
	r.reader = nil
	r.mu.Unlock()
	return nil
}

// Transfer is the worker state for a single opaque effect ID.
type Transfer struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex

	accept   func(string, string) error
	maxBytes int64
	imported *Handle
	multi    *multiImport

	open    func(context.Context) (io.ReadCloser, error)
	source  io.ReadCloser
	stop    func() bool
	readErr error
	ready   atomic.Bool
	failed  bool
}

type multiImport struct {
	maxFiles      int
	maxTotalBytes int64
	totalBytes    int64
	finished      []*Handle
	borrowed      bool
}

var (
	transfers     sync.Map
	closedChannel = func() chan struct{} {
		ch := make(chan struct{})
		close(ch)
		return ch
	}()
)

func ClaimImport(id string, maxBytes int64, accept func(string, string) error) *Transfer {
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transfer{ctx: ctx, cancel: cancel, maxBytes: maxBytes, accept: accept}
	transfers.Store(id, t)
	return t
}

func ClaimMultiImport(id string, maxFiles int, maxBytes, maxTotalBytes int64, accept func(string, string) error) *Transfer {
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transfer{ctx: ctx, cancel: cancel, maxBytes: maxBytes, accept: accept,
		multi: &multiImport{maxFiles: maxFiles, maxTotalBytes: maxTotalBytes}}
	transfers.Store(id, t)
	return t
}

func ClaimExport(id string, open func(context.Context) (io.ReadCloser, error)) *Transfer {
	ctx, cancel := context.WithCancel(context.Background())
	t := &Transfer{ctx: ctx, cancel: cancel, open: open}
	transfers.Store(id, t)
	return t
}

func lookup(id string) (*Transfer, error) {
	t, found := transfers.Load(id)
	if !found {
		return nil, ErrUnavailable
	}
	return t.(*Transfer), nil
}

// Check returns an error if the effect has been cancelled or released.
func Check(id string) error {
	t, err := lookup(id)
	if err != nil {
		return err
	}
	return t.ctx.Err()
}

// Done returns a channel that closes when id is cancelled or released.
// If id is not active, it returns an already-closed channel.
func Done(id string) <-chan struct{} {
	t, err := lookup(id)
	if err != nil {
		return closedChannel
	}
	return t.ctx.Done()
}

// Cancel asks the worker to stop. It never waits for provider or source I/O.
func Cancel(id string) {
	if t, err := lookup(id); err == nil {
		t.cancel()
	}
}

// AbortImport marks an in-flight import failed and immediately closes any
// scratch snapshots it owns without cancelling the transfer context.
func AbortImport(id string) {
	t, err := lookup(id)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.accept == nil || t.ready.Load() {
		return
	}
	t.failed = true
	t.imported.Close()
	t.imported = nil
	if t.multi != nil {
		for _, handle := range t.multi.finished {
			handle.Close()
		}
		t.multi.finished = nil
	}
}

// Release removes the adapter's access and discards snapshots it still owns.
func Release(id string) {
	value, found := transfers.LoadAndDelete(id)
	if !found {
		return
	}
	t := value.(*Transfer)
	t.cancel()
	if t.accept == nil {
		return
	}
	// Let a pending disk write return before discarding its scratch file.
	clean := func() {
		t.imported.Close()
		t.imported = nil
		if t.multi != nil {
			for _, handle := range t.multi.finished {
				handle.Close()
			}
			t.multi.finished = nil
		}
		t.mu.Unlock()
	}
	if t.mu.TryLock() {
		clean()
	} else {
		go func() {
			t.mu.Lock()
			clean()
		}()
	}
}

// BeginImport opens a scratch file under the host's app-private directory.
// The selected path or provider URI never crosses the binding.
func BeginImport(id, directory, name, mediaType string) error {
	t, err := lookup(id)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.accept == nil || t.imported != nil || t.failed || t.ctx.Err() != nil {
		return ErrUnavailable
	}
	if t.multi != nil && (t.ready.Load() || len(t.multi.finished) >= t.multi.maxFiles) {
		t.failed = true
		return errTransfer
	}
	if err := t.accept(name, mediaType); err != nil {
		t.failed = t.multi != nil
		return err
	}
	file, err := scratchFile(directory)
	if err != nil {
		t.failed = t.multi != nil
		return errTransfer
	}
	var rawID [16]byte
	if _, err := rand.Read(rawID[:]); err != nil {
		_ = file.Close()
		t.failed = t.multi != nil
		return errTransfer
	}
	t.imported = &Handle{info: Info{Name: name, MediaType: mediaType}, blob: &blob{id: hex.EncodeToString(rawID[:]), file: file}}
	return nil
}

// WriteImport appends one binary chunk. A failed write cannot be resumed.
func WriteImport(id string, data []byte) error {
	t, err := lookup(id)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.imported == nil || t.ready.Load() || t.failed || t.ctx.Err() != nil {
		return ErrUnavailable
	}
	if len(data) == 0 || len(data) > ChunkSize || int64(len(data)) > t.maxBytes-t.imported.info.Size {
		t.failed = true
		return errTransfer
	}
	if t.multi != nil && int64(len(data)) > t.multi.maxTotalBytes-t.multi.totalBytes {
		t.failed = true
		return errTransfer
	}
	n, err := t.imported.blob.file.Write(data)
	// os.File.Write reports an error whenever it writes fewer bytes.
	if err != nil {
		t.failed = true
		return errTransfer
	}
	t.imported.info.Size += int64(n)
	if t.multi != nil {
		t.multi.totalBytes += int64(n)
	}
	return nil
}

// FinishImport marks the snapshot complete after the host reaches EOF and
// successfully closes the selected input.
func FinishImport(id string) error {
	t, err := lookup(id)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.imported == nil || t.ready.Load() || t.failed || t.ctx.Err() != nil {
		return ErrUnavailable
	}
	if t.multi != nil {
		t.multi.finished = append(t.multi.finished, t.imported)
		t.imported = nil
		return nil
	}
	t.ready.Store(true)
	return nil
}

// TakeImport consumes the snapshot once, on settlement by the issuing runtime.
func (t *Transfer) TakeImport() *Handle {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.multi != nil || !t.ready.Load() || t.ctx.Err() != nil {
		return nil
	}
	file := t.imported
	t.imported = nil
	return file
}

// FinishMultiImport marks the whole selection ready after every file finished.
func FinishMultiImport(id string) error {
	t, err := lookup(id)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.multi == nil || len(t.multi.finished) == 0 || t.imported != nil || t.ready.Load() || t.failed || t.ctx.Err() != nil {
		return ErrUnavailable
	}
	t.ready.Store(true)
	return nil
}

// BorrowMultiImport gives the continuation the ordered snapshots once. The
// transfer owns the snapshots until settlement and can still revoke them.
func (t *Transfer) BorrowMultiImport() []*Handle {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.multi == nil || t.multi.borrowed || !t.ready.Load() || t.failed || t.ctx.Err() != nil {
		return nil
	}
	t.multi.borrowed = true
	return t.multi.finished
}

// SettleMultiImport ends the transfer and passes ownership to the borrower
// if the host has not released it. On failure the caller must release the ID.
func (t *Transfer) SettleMultiImport(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.multi == nil || !t.multi.borrowed || t.ctx.Err() != nil || !transfers.CompareAndDelete(id, t) {
		return false
	}
	t.multi.finished = nil
	t.cancel()
	return true
}

// ReadExportChunk supplies the buffer for bindings that cannot fill a caller's slice.
func ReadExportChunk(id string) ([]byte, error) {
	data := make([]byte, ChunkSize)
	n, err := ReadExport(id, data)
	if err != nil {
		return nil, err
	}
	return data[:n], nil
}

// ReadExport fills a buffer supplied by the host. Zero bytes with no error
// means the source reached EOF and closed successfully.
func ReadExport(id string, data []byte) (int, error) {
	t, err := lookup(id)
	if err != nil {
		return 0, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open == nil || t.failed || t.ctx.Err() != nil || len(data) == 0 || len(data) > ChunkSize {
		return 0, ErrUnavailable
	}
	if t.ready.Load() {
		return 0, nil
	}
	if t.source == nil {
		source, err := t.open(t.ctx)
		if source != nil {
			t.source = &onceReader{ReadCloser: source}
			t.stop = context.AfterFunc(t.ctx, func() { t.source.Close() })
		}
		if err != nil || source == nil || t.ctx.Err() != nil {
			return 0, t.endExport(errTransfer)
		}
	}
	if t.readErr != nil {
		return 0, t.endExport(t.readErr)
	}
	for range 100 {
		n, err := t.source.Read(data)
		if n < 0 || n > len(data) {
			return 0, t.endExport(errTransfer)
		}
		if t.ctx.Err() != nil {
			return 0, t.endExport(errTransfer)
		}
		if n > 0 {
			t.readErr = err
			return n, nil
		}
		if err != nil {
			return 0, t.endExport(err)
		}
	}
	return 0, t.endExport(io.ErrNoProgress)
}

func (t *Transfer) endExport(err error) error {
	if t.source != nil {
		t.stop()
		if closeErr := t.source.Close(); closeErr != nil {
			err = errTransfer
		}
	}
	if err == io.EOF {
		t.ready.Store(true)
		return nil
	}
	t.failed = true
	return errTransfer
}

// ExportReady checks that the worker observed the complete, clean source.
// A renderer still has to successfully close or commit its destination.
func (t *Transfer) ExportReady() bool {
	return t.ready.Load()
}

type onceReader struct {
	io.ReadCloser
	once sync.Once
	err  error
}

func (r *onceReader) Close() error {
	r.once.Do(func() { r.err = r.ReadCloser.Close() })
	return r.err
}
