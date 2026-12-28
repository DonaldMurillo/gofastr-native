package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	devfiles "github.com/DonaldMurillo/gofastr-native/device/files"
)

const (
	partPrefix = ".part-"
	lockPrefix = ".run-"
	lockSuffix = ".lock"
	// maxNameBytes leaves room for a " (9999)" suffix under the 255 bytes
	// most file systems allow, also when the name is UTF-16 on disk.
	maxNameBytes = 120
	maxExtBytes  = 16
	// diskReserve is kept free besides the file itself.
	diskReserve = 16 << 20
)

// store is the private folder of received files. Every path goes through an
// os.Root, so no name and no symbolic link leads out of it.
type store struct {
	dir  string
	root *os.Root
	id   string
	lock *os.File
	free func() (int64, bool)

	mu sync.Mutex
	// reserved is what accepted files still have to write.
	reserved int64
	closed   bool
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("files: the folder for received files cannot be made: %w", pathless(err))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("files: the folder for received files is not usable: %w", pathless(err))
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("files: the folder for received files cannot be opened: %w", pathless(err))
	}
	s := &store{dir: abs, root: root, free: func() (int64, bool) { return freeSpace(abs) }}
	for range 8 {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err != nil {
			root.Close()
			return nil, err
		}
		id := hex.EncodeToString(raw[:])
		name := lockPrefix + id + lockSuffix
		lock, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		// A cleaner of another process can take a lock file between its
		// creation and its locking. Then it is gone, or not ours any more.
		if tryLock(lock) && sameFile(root, name, lock) {
			s.id, s.lock = id, lock
			break
		}
		lock.Close()
	}
	if s.lock == nil {
		root.Close()
		return nil, errors.New("files: the folder for received files cannot be locked")
	}
	s.sweep()
	return s, nil
}

func sameFile(root *os.Root, name string, file *os.File) bool {
	a, err := root.Lstat(name)
	if err != nil {
		return false
	}
	b, err := file.Stat()
	return err == nil && os.SameFile(a, b)
}

// sweep removes the unfinished files of processes that are gone. A running
// process holds the lock of its own files, so they are left alone.
func (s *store) sweep() {
	if !canLock {
		return
	}
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutPrefix(name, lockPrefix)
		id, ok2 := strings.CutSuffix(id, lockSuffix)
		if !ok || !ok2 || id == s.id || !entry.Type().IsRegular() {
			continue
		}
		lock, err := s.root.OpenFile(name, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		if tryLock(lock) && sameFile(s.root, name, lock) {
			for _, part := range entries {
				if strings.HasPrefix(part.Name(), partPrefix+id+"-") {
					_ = s.root.Remove(part.Name())
				}
			}
			_ = s.root.Remove(name)
		}
		lock.Close()
	}
	// A file without a lock beside it belongs to nobody: a process makes
	// its lock before its first file. The lock is looked up again here,
	// as the listing above may be older than a process that just started.
	for _, part := range entries {
		rest, ok := strings.CutPrefix(part.Name(), partPrefix)
		id, _, _ := strings.Cut(rest, "-")
		if !ok || id == s.id {
			continue
		}
		if _, err := s.root.Lstat(lockPrefix + id + lockSuffix); errors.Is(err, fs.ErrNotExist) {
			_ = s.root.Remove(part.Name())
		}
	}
}

func (s *store) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if entries, err := fs.ReadDir(s.root.FS(), "."); err == nil {
		for _, part := range entries {
			if strings.HasPrefix(part.Name(), partPrefix+s.id+"-") {
				_ = s.root.Remove(part.Name())
			}
		}
	}
	// Windows removes no open file, and a lock must not outlive its name.
	name := lockPrefix + s.id + lockSuffix
	if removeOpen {
		_ = s.root.Remove(name)
		s.lock.Close()
	} else {
		s.lock.Close()
		_ = s.root.Remove(name)
	}
	s.root.Close()
}

// reserve checks that size more bytes fit on the disk, counting what other
// accepted files still have to write.
func (s *store) reserve(size int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	free, known := s.free()
	if known && free-s.reserved-diskReserve < size {
		return fmt.Errorf("%w: the file needs %s and %s is free", ErrDiskFull, bytesText(size), bytesText(max(0, free-s.reserved-diskReserve)))
	}
	s.reserved += size
	return nil
}

func (s *store) release(size int64) {
	s.mu.Lock()
	s.reserved = max(0, s.reserved-size)
	s.mu.Unlock()
}

func bytesText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

// create opens a new unfinished file under a name no peer chose.
func (s *store) create() (*os.File, string, error) {
	// Under the lock, so no file appears after close removed them all.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, "", ErrClosed
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, "", err
	}
	name := partPrefix + s.id + "-" + hex.EncodeToString(raw[:])
	file, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", pathless(err)
	}
	return file, name, nil
}

var (
	errNoLinks = errors.New("no hard links")
	// noHardLinks makes publish take the way of storage without hard
	// links. Tests set it.
	noHardLinks atomic.Bool
)

// publish gives a finished file its name. A name that is taken, also by a
// symbolic link, gets a number, so nothing is replaced or followed.
func (s *store) publish(part, wanted string) (string, error) {
	base := safeName(wanted)
	ext := extension(base)
	stem := strings.TrimSuffix(base, ext)
	var last error
	for n := 1; n < 10000; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		err := errNoLinks
		if !noHardLinks.Load() {
			err = s.root.Link(part, name)
		}
		if err == nil {
			_ = s.root.Remove(part)
			return name, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		// No hard links here, as on some phone storage. A rename would
		// replace a file of that name, so the name is taken first with an
		// empty file that only this call can have made, and the rename
		// replaces that one.
		holder, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			last = err
			break
		}
		_ = holder.Close()
		if err := s.root.Rename(part, name); err != nil {
			_ = s.root.Remove(name)
			last = err
			break
		}
		return name, nil
	}
	if last == nil {
		last = errors.New("too many files with this name")
	}
	return "", pathless(last)
}

func (s *store) remove(name string) {
	if name != "" {
		_ = s.root.Remove(name)
	}
}

// pathless drops the path from a file error, so no error text tells where
// the app keeps its files.
func pathless(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return linkErr.Err
	}
	return err
}

// extension returns the name's ending when it looks like a file type: a dot
// and a few letters or digits. Anything else is part of the name.
func extension(name string) string {
	ext := filepath.Ext(name)
	if len(ext) < 2 || len(ext) > maxExtBytes || ext == name {
		return ""
	}
	for _, r := range ext[1:] {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return ""
		}
	}
	return ext
}

var windowsReserved = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true}

// safeName turns a name a peer sent into a plain file name: no folders, no
// control or direction-changing characters, no name Windows keeps for a
// device, not hidden, and not too long.
func safeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == utf8.RuneError, unicode.Is(unicode.C, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
			// Control, format (which holds the direction marks), private
			// and unassigned characters, and line breaks.
		case strings.ContainsRune(`/\<>:"|?*`, r):
			b.WriteByte('_')
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), " .")
	ext := extension(clean)
	stem := strings.TrimRight(strings.TrimSuffix(clean, ext), " .")
	for len(stem)+len(ext) > maxNameBytes {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = strings.TrimRight(stem[:len(stem)-size], " .")
	}
	if stem == "" {
		stem = "file"
	}
	device, _, _ := strings.Cut(stem, ".")
	device = strings.ToUpper(strings.TrimSpace(device))
	if n := len(device); windowsReserved[device] || n >= 4 && (device[:3] == "COM" || device[:3] == "LPT") && strings.Contains("0123456789¹²³", device[3:]) {
		stem = "_" + stem
	}
	return stem + ext
}

// Received is a complete, checked file in the room's folder. It stays there
// until Remove, also after the transfer was dismissed and the room closed.
type Received struct {
	// Name is the file's name in the folder. It is the offered name made
	// safe, with a number when that name was taken.
	Name string
	// MediaType is what the sender said the file is.
	MediaType string
	Size      int64
	// Verified is true when the sender gave a SHA-256 and it matched.
	Verified bool

	store *store
}

// Open returns the file for reading. The caller closes it.
func (f *Received) Open() (io.ReadSeekCloser, error) {
	file, err := f.open()
	if err != nil {
		return nil, err
	}
	return file, nil
}

func (f *Received) open() (*os.File, error) {
	if f == nil || f.store == nil {
		return nil, errors.New("files: there is no received file")
	}
	// A new root each time, so the file opens after the room closed too.
	root, err := os.OpenRoot(f.store.dir)
	if err != nil {
		return nil, fmt.Errorf("files: the received file cannot be opened: %w", pathless(err))
	}
	defer root.Close()
	info, err := root.Lstat(f.Name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("files: the received file is gone")
	}
	file, err := root.Open(f.Name)
	if err != nil {
		return nil, fmt.Errorf("files: the received file cannot be opened: %w", pathless(err))
	}
	return file, nil
}

// Path is where the file is on disk, for programs on a computer. A phone
// app shows no path: it uses Open, Export or Handle.
func (f *Received) Path() string { return filepath.Join(f.store.dir, f.Name) }

// Remove deletes the file. Removing it twice is not an error.
func (f *Received) Remove() error {
	if f == nil || f.store == nil {
		return nil
	}
	root, err := os.OpenRoot(f.store.dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	if err := root.Remove(f.Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("files: the received file cannot be removed: %w", pathless(err))
	}
	return nil
}

// Export describes the file for device/files StreamExport, which lets the
// person save it where they choose. The bytes go from the folder to that
// place in pieces, never whole in memory.
func (f *Received) Export() devfiles.StreamExport {
	return devfiles.StreamExport{Name: f.Name, MediaType: f.MediaType, Open: func(context.Context) (io.ReadCloser, error) {
		file, err := f.open()
		if err != nil {
			return nil, err
		}
		return file, nil
	}}
}

// Handle opens the file as a device/files handle, for the sharing service
// (sharing.StreamFileFromHandle) and for sending it on with FromHandle. It
// makes no copy. Close the handle before Remove.
func (f *Received) Handle() (*devfiles.Handle, error) {
	file, err := f.open()
	if err != nil {
		return nil, err
	}
	return devfiles.NewHandle(file, f.Name, f.MediaType)
}
