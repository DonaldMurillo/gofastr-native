package behavior

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
)

const (
	MaxDraftBytes    = 1 << 20
	MaxDraftKeyBytes = 4096
	MaxDraftFields   = 1024
)

var (
	ErrDraftConflict = errors.New("behavior: draft version conflict")
	ErrDraftTooLarge = errors.New("behavior: draft exceeds storage limits")
	draftStoreLocks  sync.Map
)

type FileDraftStore struct {
	root     string
	identity os.FileInfo
	mu       *sync.Mutex
}

type draftFile struct {
	Format   int      `json:"format"`
	Snapshot Snapshot `json:"snapshot"`
}

func NewFileDraftStore(root string) (*FileDraftStore, error) {
	if root == "" {
		return nil, errors.New("behavior: trusted draft directory is required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("behavior: draft directory must not be a symlink")
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	lock, _ := draftStoreLocks.LoadOrStore(root, &sync.Mutex{})
	store := &FileDraftStore{root: root, mu: lock.(*sync.Mutex)}
	store.mu.Lock()
	defer store.mu.Unlock()
	if err := privatefile.Harden(root, true); err != nil {
		return nil, err
	}
	// Capture identity from an open handle. In particular, Windows can defer
	// looking up the file ID for metadata obtained from a path.
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	store.identity, err = dir.Stat()
	if err != nil {
		return nil, err
	}
	return store, nil
}

func (store *FileDraftStore) Load(ctx context.Context, key string) (Snapshot, bool, error) {
	name, err := draftName(key)
	if err != nil {
		return Snapshot{}, false, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, false, err
	}
	root, err := store.openRoot()
	if err != nil {
		return Snapshot{}, false, err
	}
	defer root.Close()
	draft, info, err := readDraftFile(root, name)
	return draft, info != nil, err
}

func (store *FileDraftStore) Put(ctx context.Context, key string, snapshot Snapshot) error {
	return store.put(ctx, key, snapshot, nil, false)
}

// PutIfRevision writes a draft only when the stored revision matches
// expected. Nil expects an unused key. The comparison and write share the
// same lock as Put and ClearIfRevision within this process.
func (store *FileDraftStore) PutIfRevision(ctx context.Context, key string, snapshot Snapshot, expected *DraftRevision) error {
	return store.put(ctx, key, snapshot, expected, true)
}

func (store *FileDraftStore) put(ctx context.Context, key string, snapshot Snapshot, expected *DraftRevision, conditional bool) error {
	name, err := draftName(key)
	if err != nil {
		return err
	}
	if err := validateDraftSnapshot(snapshot); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := store.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	existing, info, err := readDraftFile(root, name)
	exists := info != nil
	if err != nil {
		return err
	}
	if conditional {
		switch {
		case expected == nil && exists:
			return ErrDraftConflict
		case expected != nil && (!exists || !expected.Matches(existing)):
			return ErrDraftConflict
		}
	}
	if exists && existing.InstanceID == snapshot.InstanceID &&
		(existing.Revision > snapshot.Revision || snapshotSaveToken(existing) > snapshotSaveToken(snapshot)) {
		return ErrDraftConflict
	}
	encoded, err := json.Marshal(draftFile{Format: 1, Snapshot: snapshot})
	if err != nil {
		return err
	}
	if len(encoded) > MaxDraftBytes {
		return ErrDraftTooLarge
	}
	return privatefile.WriteIn(ctx, root, name, encoded)
}

func (store *FileDraftStore) ClearIfRevision(ctx context.Context, key string, expected DraftRevision) (bool, error) {
	name, err := draftName(key)
	if err != nil {
		return false, err
	}
	if expected.InstanceID == "" || expected.Token == "" {
		return false, errors.New("behavior: valid draft version is required for cleanup")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	root, err := store.openRoot()
	if err != nil {
		return false, err
	}
	defer root.Close()
	draft, info, err := readDraftFile(root, name)
	if err != nil || info == nil || !expected.Matches(draft) {
		return false, err
	}
	current, err := root.Lstat(name)
	if err != nil {
		return false, err
	}
	if !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return false, ErrDraftConflict
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := root.Remove(name); err != nil {
		return false, err
	}
	return true, privatefile.SyncRoot(root)
}

func (store *FileDraftStore) openRoot() (*os.Root, error) {
	root, err := os.OpenRoot(store.root)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(store.identity, info) {
		root.Close()
		return nil, errors.New("behavior: draft directory changed")
	}
	return root, nil
}

func draftName(key string) (string, error) {
	if len(key) == 0 || len(key) > MaxDraftKeyBytes || !utf8.ValidString(key) {
		return "", errors.New("behavior: draft key must be valid UTF-8 and 1..4096 bytes")
	}
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:]) + ".json", nil
}

// A nil file identity denotes a missing draft.
func readDraftFile(root *os.Root, name string) (Snapshot, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, nil, nil
	}
	if err != nil {
		return Snapshot{}, nil, err
	}
	if !info.Mode().IsRegular() {
		return Snapshot{}, nil, errors.New("behavior: draft must be an owner-only regular file")
	}
	if info.Size() > MaxDraftBytes {
		return Snapshot{}, nil, ErrDraftTooLarge
	}
	file, err := root.Open(name)
	if err != nil {
		return Snapshot{}, nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return Snapshot{}, nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || privatefile.CheckFile(file) != nil {
		return Snapshot{}, nil, errors.New("behavior: draft must be an owner-only regular file")
	}
	encoded, err := io.ReadAll(io.LimitReader(file, MaxDraftBytes+1))
	if err != nil {
		return Snapshot{}, nil, err
	}
	if len(encoded) > MaxDraftBytes {
		return Snapshot{}, nil, ErrDraftTooLarge
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var disk draftFile
	if err := decoder.Decode(&disk); err != nil {
		return Snapshot{}, nil, fmt.Errorf("behavior: invalid draft file: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Snapshot{}, nil, errors.New("behavior: draft file has trailing content")
	}
	if disk.Format != 1 {
		return Snapshot{}, nil, errors.New("behavior: unsupported draft format")
	}
	if err := validateDraftSnapshot(disk.Snapshot); err != nil {
		return Snapshot{}, nil, err
	}
	return disk.Snapshot, opened, nil
}

func snapshotSaveToken(snapshot Snapshot) uint64 {
	if snapshot.Submitted == nil {
		return 0
	}
	return snapshot.Submitted.Token
}

func validateDraftSnapshot(snapshot Snapshot) error {
	if snapshot.InstanceID == "" || snapshot.DraftToken == "" {
		return errors.New("behavior: draft snapshot instance ID and token are required")
	}
	if snapshot.Outcome != "" && snapshot.Outcome != SaveSucceeded && snapshot.Outcome != SaveFailed && snapshot.Outcome != SaveUnknown {
		return errors.New("behavior: invalid draft save outcome")
	}
	total := 0
	add := func(value string) error {
		if len(value) > MaxDraftBytes-total {
			return ErrDraftTooLarge
		}
		if !utf8.ValidString(value) {
			return errors.New("behavior: draft text must be valid UTF-8")
		}
		total += len(value)
		return nil
	}
	fields := []map[string]string{snapshot.Baseline, snapshot.Current, snapshot.FieldErrors}
	texts := []string{snapshot.InstanceID, snapshot.DraftToken, snapshot.Route, snapshot.Message, string(snapshot.Outcome)}
	if snapshot.Submitted != nil {
		fields = append(fields, snapshot.Submitted.Values)
		texts = append(texts, snapshot.Submitted.InstanceID, snapshot.Submitted.DraftToken, snapshot.Submitted.Route)
	}
	for _, text := range texts {
		if err := add(text); err != nil {
			return err
		}
	}
	for _, values := range fields {
		if len(values) > MaxDraftFields {
			return ErrDraftTooLarge
		}
		for field, value := range values {
			if err := add(field); err != nil {
				return err
			}
			if err := add(value); err != nil {
				return err
			}
		}
	}
	return nil
}
