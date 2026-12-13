package streambind

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/sharebridge"
)

var errShareTransfer = errors.New("sharing: streamed share failed")

type shareSession struct {
	id          string
	ctx         context.Context
	cancel      context.CancelFunc
	revoked     atomic.Bool
	stopAuto    func() bool
	unregister  func()
	mu          sync.Mutex
	files       []sharing.StreamFile
	done        []bool
	activeIndex int
	reader      io.ReadCloser
	fileBytes   int64
	totalBytes  int64
	pendingEOF  bool
	failed      bool
	closed      bool
}

var (
	shareMu       sync.Mutex
	shareSessions = make(map[string]*shareSession)
)

func (s *shareSession) triggerRevoke() {
	s.revoked.Store(true)
	s.cancel()
}

func (s *shareSession) cleanup() {
	if s.stopAuto != nil {
		s.stopAuto()
	}
	if s.unregister != nil {
		s.unregister()
	}
	s.cancel()
}

func (s *shareSession) closeReaderLocked() error {
	r := s.reader
	s.reader = nil
	s.activeIndex = -1
	s.pendingEOF = false
	if r == nil {
		return nil
	}
	return r.Close()
}

func (s *shareSession) failLocked() {
	s.failed = true
	_ = s.closeReaderLocked()
}

func lookupShareSession(id string) (*shareSession, error) {
	if id == "" {
		return nil, sharebridge.ErrUnavailable
	}
	shareMu.Lock()
	s := shareSessions[id]
	shareMu.Unlock()
	if s == nil {
		return nil, sharebridge.ErrUnavailable
	}
	return s, nil
}

// OpenShare claims one admitted streamed share once, attaches source-handle
// revocation watchers, and returns the number of files to stream.
func OpenShare(id string) (int, error) {
	if id == "" {
		return 0, sharebridge.ErrUnavailable
	}
	opCtx, source, ok := sharebridge.Take(id)
	if !ok {
		return 0, sharebridge.ErrUnavailable
	}
	if err := source.Validate(); err != nil {
		sharebridge.Release(id)
		for _, sf := range source.StreamFiles {
			if !filebridge.HandleActive(sf.Handle) {
				return 0, filebridge.ErrRevoked
			}
		}
		return 0, errShareTransfer
	}

	parent := opCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s := &shareSession{
		id:          id,
		ctx:         ctx,
		cancel:      cancel,
		files:       source.StreamFiles,
		done:        make([]bool, len(source.StreamFiles)),
		activeIndex: -1,
	}

	stops := make([]func(), 0, len(s.files))
	if !s.revoked.Load() && s.ctx.Err() == nil {
		for _, sf := range s.files {
			stops = append(stops, filebridge.HandleOnRevoke(sf.Handle, s.triggerRevoke))
			if !filebridge.HandleActive(sf.Handle) {
				s.triggerRevoke()
				break
			}
		}
	}

	var stopOnce sync.Once
	s.unregister = func() {
		stopOnce.Do(func() {
			for _, stop := range stops {
				stop()
			}
		})
	}
	s.stopAuto = context.AfterFunc(ctx, s.unregister)

	shareMu.Lock()
	if s.revoked.Load() || s.ctx.Err() != nil || sharebridge.Check(id) != nil {
		shareMu.Unlock()
		s.cleanup()
		if opCtx == nil || opCtx.Err() == nil {
			sharebridge.Release(id)
		}
		return 0, filebridge.ErrRevoked
	}
	previous := shareSessions[id]
	shareSessions[id] = s
	shareMu.Unlock()
	if previous != nil {
		previous.triggerRevoke()
		previous.cleanup()
		previous.mu.Lock()
		previous.closed = true
		_ = previous.closeReaderLocked()
		previous.mu.Unlock()
	}
	return len(s.files), nil
}

// ShareFileName returns the validated leaf filename for file index in share id.
func ShareFileName(id string, index int) (string, error) {
	s, err := lookupShareSession(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.revoked.Load() || s.ctx.Err() != nil {
		return "", filebridge.ErrRevoked
	}
	if index < 0 || index >= len(s.files) {
		return "", errShareTransfer
	}
	return s.files[index].Name, nil
}

// ShareFileMediaType returns the validated media type for file index in share id.
func ShareFileMediaType(id string, index int) (string, error) {
	s, err := lookupShareSession(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.revoked.Load() || s.ctx.Err() != nil {
		return "", filebridge.ErrRevoked
	}
	if index < 0 || index >= len(s.files) {
		return "", errShareTransfer
	}
	return s.files[index].MediaType, nil
}

// ShareFileSize returns the declared byte length for file index in share id.
func ShareFileSize(id string, index int) (int64, error) {
	s, err := lookupShareSession(id)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.revoked.Load() || s.ctx.Err() != nil {
		return 0, filebridge.ErrRevoked
	}
	if index < 0 || index >= len(s.files) {
		return 0, errShareTransfer
	}
	return s.files[index].Size, nil
}

// ReadShareChunk reads up to len(data) bytes (at most ChunkSize) from file
// index in share id. Returning (0, nil) indicates clean EOF matching the
// declared size. Source-handle revocation or share cancellation returns
// filebridge.ErrRevoked.
func ReadShareChunk(id string, index int, data []byte) (int, error) {
	if len(data) == 0 || len(data) > ChunkSize {
		return 0, errShareTransfer
	}
	s, err := lookupShareSession(id)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.revoked.Load() || s.ctx.Err() != nil {
		_ = s.closeReaderLocked()
		return 0, filebridge.ErrRevoked
	}
	if s.failed {
		return 0, errShareTransfer
	}
	if index < 0 || index >= len(s.files) || s.done[index] {
		s.failLocked()
		return 0, errShareTransfer
	}
	if s.activeIndex != index {
		if s.reader != nil {
			s.failLocked()
			return 0, errShareTransfer
		}
		if !filebridge.HandleActive(s.files[index].Handle) {
			s.triggerRevoke()
			return 0, filebridge.ErrRevoked
		}
		r, openErr := s.files[index].Handle.Open()
		if openErr != nil {
			if errors.Is(openErr, filebridge.ErrRevoked) || s.revoked.Load() || s.ctx.Err() != nil {
				s.triggerRevoke()
				return 0, filebridge.ErrRevoked
			}
			s.failLocked()
			return 0, errShareTransfer
		}
		s.reader = r
		s.activeIndex = index
		s.fileBytes = 0
		s.pendingEOF = false
	}

	declared := s.files[index].Size
	if s.pendingEOF {
		closeErr := s.closeReaderLocked()
		if s.revoked.Load() || s.ctx.Err() != nil || !filebridge.HandleActive(s.files[index].Handle) {
			s.triggerRevoke()
			return 0, filebridge.ErrRevoked
		}
		if closeErr != nil || s.fileBytes != declared {
			s.failLocked()
			return 0, errShareTransfer
		}
		s.done[index] = true
		return 0, nil
	}

	for range 100 {
		if s.revoked.Load() || s.ctx.Err() != nil {
			_ = s.closeReaderLocked()
			return 0, filebridge.ErrRevoked
		}
		n, readErr := s.reader.Read(data)
		if n < 0 || n > len(data) {
			s.failLocked()
			return 0, errShareTransfer
		}
		if s.revoked.Load() || s.ctx.Err() != nil || errors.Is(readErr, filebridge.ErrRevoked) {
			_ = s.closeReaderLocked()
			s.triggerRevoke()
			return 0, filebridge.ErrRevoked
		}
		if n > 0 {
			if int64(n) > declared-s.fileBytes || int64(n) > sharing.MaxStreamBytes-s.totalBytes {
				s.failLocked()
				return 0, errShareTransfer
			}
			s.fileBytes += int64(n)
			s.totalBytes += int64(n)
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				s.failLocked()
				return 0, errShareTransfer
			}
			if errors.Is(readErr, io.EOF) {
				s.pendingEOF = true
			}
			return n, nil
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				closeErr := s.closeReaderLocked()
				if s.revoked.Load() || s.ctx.Err() != nil || !filebridge.HandleActive(s.files[index].Handle) {
					s.triggerRevoke()
					return 0, filebridge.ErrRevoked
				}
				if closeErr != nil || s.fileBytes != declared {
					s.failLocked()
					return 0, errShareTransfer
				}
				s.done[index] = true
				return 0, nil
			}
			s.failLocked()
			return 0, errShareTransfer
		}
	}
	s.failLocked()
	return 0, errShareTransfer
}

// CheckShareActive verifies that share id and every source snapshot handle are
// still live and uncancelled right before Android launches the share chooser.
func CheckShareActive(id string) error {
	s, err := lookupShareSession(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.revoked.Load() || s.ctx.Err() != nil {
		return filebridge.ErrRevoked
	}
	if s.failed {
		return errShareTransfer
	}
	if sharebridge.Check(id) != nil {
		s.triggerRevoke()
		return filebridge.ErrRevoked
	}
	for _, sf := range s.files {
		if !filebridge.HandleActive(sf.Handle) {
			s.triggerRevoke()
			return filebridge.ErrRevoked
		}
	}
	return nil
}

// CloseShare closes any active reader, unregisters all revocation watchers,
// and releases the sharebridge claim for id. It is safe to call repeatedly.
func CloseShare(id string) {
	if id == "" {
		return
	}
	sharebridge.Release(id)
	shareMu.Lock()
	s := shareSessions[id]
	delete(shareSessions, id)
	shareMu.Unlock()
	if s != nil {
		s.triggerRevoke()
		s.cleanup()
		s.mu.Lock()
		s.closed = true
		_ = s.closeReaderLocked()
		s.mu.Unlock()
	}
}
