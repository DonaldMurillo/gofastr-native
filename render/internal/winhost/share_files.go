package winhost

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

const shareFileLifetime = 15 * time.Minute

var testOnStreamChunk func(index int, sf sharing.StreamFile, chunk int)

// Windows device names remain reserved here with or without an extension,
// including when filename validation runs on a different host.
func validShareFilenames(documents []files.Document) bool {
	for _, document := range documents {
		if !validShareFilename(document.Name) {
			return false
		}
	}
	return true
}

func validStreamShareFilenames(streamFiles []sharing.StreamFile) bool {
	for _, file := range streamFiles {
		if !validShareFilename(file.Name) {
			return false
		}
	}
	return true
}

func validShareFilename(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) ||
		strings.ContainsAny(name, "/\\<>:\"|?*") || name != strings.Trim(name, " ") || strings.HasSuffix(name, ".") {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			return false
		}
	}
	return true
}

// Keep the verified path and files pinned until the clipboard or share
// package has taken ownership. Only the outgoing root survives for expiry.
type stagedShare struct {
	pins []io.Closer
	root *os.Root
	name string
	info os.FileInfo
}

func (s *stagedShare) unpin() {
	for i := len(s.pins) - 1; i >= 0; i-- {
		s.pins[i].Close()
	}
	s.pins = nil
}

// Open a single component without following reparse points. The Windows
// directory handles exclude renames until publication.
func (s *stagedShare) pin(dir *folderDir, err error) (*folderDir, error) {
	if err != nil {
		return nil, err
	}
	s.pins = append(s.pins, dir)
	if _, err := checkedFolderInfo(dir, defaultFolderFS()); err != nil {
		return nil, err
	}
	return dir, nil
}

// The root used for pruning and delayed removal must identify the same
// directory as the no-follow handle used to create the copies.
func (dir *folderDir) shareRoot(root *os.Root, err error) (*os.Root, error) {
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err == nil {
		err = verifyFolderDir(dir, info, defaultFolderFS())
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

func stageShareFiles(temp string, documents []files.Document) (*stagedShare, []string, error) {
	s := &stagedShare{}
	ready := false
	defer func() {
		if !ready {
			retireStagedShare(s, false)
		}
	}()
	parent, err := s.pinTemp(temp)
	if err != nil {
		return nil, nil, err
	}
	base, err := parent.shareRoot(os.OpenRoot(temp))
	if err != nil {
		return nil, nil, err
	}
	defer base.Close()
	const outgoingName = "gofastr-native-outgoing"
	outgoing, err := s.pin(parent.makeShareDir(outgoingName, true))
	if err != nil {
		return nil, nil, err
	}
	root, err := outgoing.shareRoot(base.OpenRoot(outgoingName))
	if err != nil {
		return nil, nil, err
	}
	s.root = root
	pruneStagedShares(root, time.Now())
	s.name = "share-" + rand.Text()
	batch, err := s.pin(outgoing.makeShareDir(s.name, false))
	if err != nil {
		return nil, nil, err
	}
	s.info, err = batch.Stat()
	if err != nil {
		return nil, nil, err
	}
	// Separate directories preserve repeated and case-equivalent names.
	var paths []string
	for i, doc := range documents {
		path, err := s.write(batch, strconv.Itoa(i), doc)
		if err != nil {
			return nil, nil, err
		}
		paths = append(paths, path)
	}
	ready = true
	return s, paths, nil
}

func (s *stagedShare) write(batch *folderDir, index string, doc files.Document) (string, error) {
	if !validShareFilename(doc.Name) {
		return "", os.ErrInvalid
	}
	dir, err := s.pin(batch.makeShareDir(index, false))
	if err != nil {
		return "", err
	}
	f, err := dir.createShareFile(doc.Name)
	if err != nil {
		return "", err
	}
	_, err = f.Write(doc.Data)
	info, statErr := f.Stat()
	if err := errors.Join(err, statErr, f.Close()); err != nil {
		return "", err
	}
	return s.pinPublished(dir, doc.Name, info)
}

func stageStreamShareFiles(ctx context.Context, temp string, streamFiles []sharing.StreamFile) (*stagedShare, []string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(streamFiles) == 0 || !validStreamShareFilenames(streamFiles) {
		return nil, nil, os.ErrInvalid
	}
	if err := (sharing.Request{StreamFiles: streamFiles}).Validate(); err != nil {
		return nil, nil, err
	}
	s := &stagedShare{}
	ready := false
	defer func() {
		if !ready {
			retireStagedShare(s, false)
		}
	}()
	parent, err := s.pinTemp(temp)
	if err != nil {
		return nil, nil, err
	}
	base, err := parent.shareRoot(os.OpenRoot(temp))
	if err != nil {
		return nil, nil, err
	}
	defer base.Close()
	const outgoingName = "gofastr-native-outgoing"
	outgoing, err := s.pin(parent.makeShareDir(outgoingName, true))
	if err != nil {
		return nil, nil, err
	}
	root, err := outgoing.shareRoot(base.OpenRoot(outgoingName))
	if err != nil {
		return nil, nil, err
	}
	s.root = root
	pruneStagedShares(root, time.Now())
	s.name = "share-" + rand.Text()
	batch, err := s.pin(outgoing.makeShareDir(s.name, false))
	if err != nil {
		return nil, nil, err
	}
	s.info, err = batch.Stat()
	if err != nil {
		return nil, nil, err
	}
	buf := make([]byte, filebridge.ChunkSize)
	var totalCopied int64
	paths := make([]string, 0, len(streamFiles))
	for i, sf := range streamFiles {
		path, err := s.writeStream(ctx, batch, i, sf, buf, &totalCopied)
		if err != nil {
			return nil, nil, err
		}
		paths = append(paths, path)
	}
	ready = true
	return s, paths, nil
}

func (s *stagedShare) writeStream(ctx context.Context, batch *folderDir, index int, sf sharing.StreamFile, buf []byte, totalCopied *int64) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !validShareFilename(sf.Name) || sf.Size < 0 || sf.Size > sharing.MaxStreamBytes {
		return "", os.ErrInvalid
	}
	reader, err := sf.Handle.Open()
	if err != nil {
		return "", err
	}
	dir, err := s.pin(batch.makeShareDir(strconv.Itoa(index), false))
	if err != nil {
		_ = reader.Close()
		return "", err
	}
	f, err := dir.createShareFile(sf.Name)
	if err != nil {
		_ = reader.Close()
		return "", err
	}
	var fileCopied int64
	var copyErr error
	chunk := 0
	for {
		if err := ctx.Err(); err != nil {
			copyErr = err
			break
		}
		n, readErr := reader.Read(buf)
		if n > 0 {
			if int64(n) > sf.Size-fileCopied || int64(n) > sharing.MaxStreamBytes-*totalCopied {
				copyErr = errors.New("winhost: streamed share exceeded byte limit")
				break
			}
			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				copyErr = writeErr
				break
			}
			fileCopied += int64(n)
			*totalCopied += int64(n)
			chunk++
			if hook := testOnStreamChunk; hook != nil {
				hook(index, sf, chunk)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			copyErr = readErr
			break
		}
	}
	var info os.FileInfo
	var statErr error
	if copyErr == nil {
		if fileCopied != sf.Size {
			copyErr = errInputChanged
		} else {
			info, statErr = f.Stat()
			if statErr == nil && info.Size() != sf.Size {
				copyErr = errInputChanged
			}
		}
	}
	closeErr := errors.Join(reader.Close(), f.Close())
	if err := errors.Join(copyErr, statErr, closeErr); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return s.pinPublished(dir, sf.Name, info)
}

func (s *stagedShare) pinPublished(dir *folderDir, name string, info os.FileInfo) (string, error) {
	// Reopen without following links and hold the original file in place.
	file, err := dir.openSource(name)
	if err != nil {
		return "", err
	}
	s.pins = append(s.pins, file)
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || isReparsePoint(opened) || !os.SameFile(info, opened) {
		return "", errInputChanged
	}
	path := filepath.Join(dir.Name(), name)
	published, err := os.Lstat(path)
	if err != nil || isReparsePoint(published) || !os.SameFile(opened, published) {
		return "", errInputChanged
	}
	return path, nil
}

func retireStagedShare(s *stagedShare, keep bool) {
	if s == nil {
		return
	}
	if keep {
		now := time.Now()
		_ = s.root.Chtimes(s.name, now, now)
	}
	s.unpin()
	if s.root == nil {
		return
	}
	delay := shareFileLifetime
	if !keep {
		if s.info == nil || s.remove() == nil {
			s.root.Close()
			return
		}
		delay = time.Second // Give a cancelled lookup time to release its file handle.
	}
	// A chooser action such as Copy can leave a later reader with the files.
	time.AfterFunc(delay, func() {
		defer s.root.Close()
		_ = s.remove()
	})
}

func (s *stagedShare) remove() error {
	info, err := s.root.Lstat(s.name)
	if err != nil || isReparsePoint(info) || !os.SameFile(s.info, info) {
		return err
	}
	return s.root.RemoveAll(s.name)
}

func pruneStagedShares(root *os.Root, now time.Time) {
	entries, _ := fs.ReadDir(root.FS(), ".")
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "share-") {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err == nil && info.IsDir() && !isReparsePoint(info) && now.Sub(info.ModTime()) >= shareFileLifetime {
			_ = root.RemoveAll(entry.Name())
		}
	}
}
