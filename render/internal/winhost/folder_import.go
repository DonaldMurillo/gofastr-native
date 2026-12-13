package winhost

import (
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const (
	maxFolderEntriesVisited = 8192
	folderReadBatchSize     = 64
)

var (
	errInvalidFolder   = errors.New("folder import: invalid folder")
	errSymlinkRefused  = errors.New("folder import: symbolic links and reparse points are refused")
	errDirectoryCycle  = errors.New("folder import: directory cycle detected")
	errNonRegularFile  = errors.New("folder import: non-regular file refused")
	errEmptyFolder     = errors.New("folder import: no matching regular files found")
	errTooManyFiles    = errors.New("folder import: folder exceeds maximum file count")
	errTooManyEntries  = errors.New("folder import: folder exceeds maximum scanned entries")
	errFileTooLarge    = errors.New("folder import: file exceeds per-file byte limit")
	errTotalTooLarge   = errors.New("folder import: folder exceeds combined byte limit")
	errInputChanged    = errors.New("folder import: input file changed during import")
	errDuplicateRelKey = errors.New("folder import: duplicate relative file name")
)

type folderEntry struct {
	parent  *scannedFolder
	relName string
	info    os.FileInfo
}

type scannedFolder struct {
	parent *scannedFolder
	name   string
	info   os.FileInfo
}

type folderFS struct {
	rejectDepthOverflow bool
	openRoot            func(string) (*folderDir, error)
	lstat               func(*folderDir, string) (os.FileInfo, error)
	readDir             func(*folderDir, int) ([]string, error)
	open                func(*folderDir, string) (*os.File, error)
	sameFile            func(os.FileInfo, os.FileInfo) bool
	reparse             func(os.FileInfo) bool
}

func defaultFolderFS() folderFS {
	return folderFS{
		openRoot: openFolderRoot,
		lstat:    (*folderDir).lstat,
		readDir:  (*folderDir).Readdirnames,
		open:     (*folderDir).openSource,
		sameFile: os.SameFile,
		reparse:  isReparsePoint,
	}
}

// TransferFolderImport scans rootPath according to pick, streams every matched
// regular file in deterministic sorted POSIX relative-path order into private
// scratch snapshots, and calls filebridge.FinishMultiImport only after every
// file has been read and closed cleanly. Any policy violation, symlink, cycle,
// non-regular entry, empty match set, I/O error, or cancellation aborts the
// entire batch and releases earlier snapshots without calling FinishMultiImport.
func TransferFolderImport(id, rootPath, scratchDir string, pick files.FolderPick) nativeui.EffectStatus {
	return transferFolderImport(id, rootPath, scratchDir, pick, defaultFolderFS())
}

// TransferPortalFolderImport applies the same limits as TransferFolderImport,
// but rejects an over-depth recursive selection instead of truncating it.
func TransferPortalFolderImport(id, rootPath, scratchDir string, pick files.FolderPick) nativeui.EffectStatus {
	fs := defaultFolderFS()
	fs.rejectDepthOverflow = true
	return transferFolderImport(id, rootPath, scratchDir, pick, fs)
}

func transferFolderImport(id, rootPath, scratchDir string, pick files.FolderPick, fs folderFS) nativeui.EffectStatus {
	if filebridge.Check(id) != nil {
		filebridge.AbortImport(id)
		return nativeui.EffectCancelled
	}
	if pick.Validate() != nil || rootPath == "" {
		filebridge.AbortImport(id)
		return nativeui.EffectFailed
	}
	rootPath, err := filepath.Abs(rootPath)
	if err != nil {
		filebridge.AbortImport(id)
		return folderTransferStatus(id, err)
	}
	if err := importFolder(id, rootPath, scratchDir, pick, fs); err != nil {
		filebridge.AbortImport(id)
		return folderTransferStatus(id, err)
	}
	return nativeui.EffectCompleted
}

func importFolder(id, rootPath, scratchDir string, pick files.FolderPick, fs folderFS) error {
	root, err := fs.openRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	rootInfo, err := checkedFolderInfo(root, fs)
	if err != nil {
		return err
	}
	entries, err := scanFolder(id, root, rootInfo, pick, fs)
	if err != nil {
		return err
	}
	if err := verifyFolderRoot(rootPath, rootInfo, fs); err != nil {
		return err
	}
	for _, entry := range entries {
		if err := filebridge.Check(id); err != nil {
			return err
		}
		if err := withScannedFolder(root, entry.parent, fs, func(dir *folderDir) error {
			return copyFolderFile(id, dir, entry, scratchDir, fs)
		}); err != nil {
			return err
		}
	}
	if err := verifyFolderRoot(rootPath, rootInfo, fs); err != nil {
		return err
	}
	return filebridge.FinishMultiImport(id)
}

func verifyFolderRoot(name string, want os.FileInfo, fs folderFS) error {
	dir, err := fs.openRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	return verifyFolderDir(dir, want, fs)
}

func checkedFolderInfo(dir *folderDir, fs folderFS) (os.FileInfo, error) {
	info, err := dir.Stat()
	if err != nil {
		return nil, err
	}
	if isSymlinkOrReparse(info, fs) {
		return nil, errSymlinkRefused
	}
	if !info.IsDir() {
		return nil, errInvalidFolder
	}
	return info, nil
}

func verifyFolderDir(dir *folderDir, want os.FileInfo, fs folderFS) error {
	info, err := checkedFolderInfo(dir, fs)
	if err != nil {
		return err
	}
	if !fs.sameFile(want, info) {
		return errInputChanged
	}
	return nil
}

func withFolderDir(parent *folderDir, name string, want os.FileInfo, fs folderFS, use func(*folderDir) error) error {
	dir, err := parent.openDir(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := verifyFolderDir(dir, want, fs); err != nil {
		return err
	}
	return use(dir)
}

// Reopen each component from its verified parent and keep the chain open
// until the file is copied. A replacement directory aborts the import even
// when the leaf still refers to the file seen during the scan.
func withScannedFolder(root *folderDir, folder *scannedFolder, fs folderFS, use func(*folderDir) error) error {
	if folder == nil {
		return use(root)
	}
	return withScannedFolder(root, folder.parent, fs, func(parent *folderDir) error {
		return withFolderDir(parent, folder.name, folder.info, fs, use)
	})
}

func scanFolder(id string, root *folderDir, rootInfo os.FileInfo, pick files.FolderPick, fs folderFS) ([]folderEntry, error) {
	visitedDirs := []os.FileInfo{rootInfo}
	visitedEntries := 0
	var selected []folderEntry
	var totalBytes int64

	var walk func(dir *folderDir, parent *scannedFolder, relDir string, depth int) error
	visit := func(dir *folderDir, parent *scannedFolder, relDir string, depth int, name string) error {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
			return errInvalidFolder
		}
		info, err := fs.lstat(dir, name)
		if err != nil {
			return err
		}
		if isSymlinkOrReparse(info, fs) {
			return errSymlinkRefused
		}
		relName := path.Join(relDir, name)
		if info.IsDir() {
			if !pick.Recursive {
				return nil
			}
			if depth >= files.MaxFolderDepth {
				if fs.rejectDepthOverflow {
					return errInvalidFolder
				}
				return nil
			}
			for _, seen := range visitedDirs {
				if fs.sameFile(seen, info) {
					return errDirectoryCycle
				}
			}
			visitedDirs = append(visitedDirs, info)
			child := &scannedFolder{parent: parent, name: name, info: info}
			return withFolderDir(dir, name, info, fs, func(childDir *folderDir) error {
				return walk(childDir, child, relName, depth+1)
			})
		}
		if !info.Mode().IsRegular() {
			return errNonRegularFile
		}
		if len(pick.Extensions) > 0 && !matchesFolderExtension(pick.Extensions, name) {
			return nil
		}
		if err := pick.Accept(relName, folderMediaType(relName)); err != nil {
			return err
		}
		size := info.Size()
		if size < 0 || size > pick.MaxBytes {
			return errFileTooLarge
		}
		if size > pick.MaxTotalBytes-totalBytes {
			return errTotalTooLarge
		}
		if len(selected) >= pick.MaxFiles {
			return errTooManyFiles
		}
		selected = append(selected, folderEntry{parent: parent, relName: relName, info: info})
		totalBytes += size
		return nil
	}
	walk = func(dir *folderDir, parent *scannedFolder, relDir string, depth int) error {
		for {
			if err := filebridge.Check(id); err != nil {
				return err
			}
			// One extra name distinguishes a full budget from a folder over the limit.
			names, readErr := fs.readDir(dir, min(folderReadBatchSize, maxFolderEntriesVisited-visitedEntries+1))
			if err := filebridge.Check(id); err != nil {
				return err
			}
			if readErr != nil && readErr != io.EOF {
				return readErr
			}
			visitedEntries += len(names)
			if visitedEntries > maxFolderEntriesVisited {
				return errTooManyEntries
			}
			for _, name := range names {
				if err := filebridge.Check(id); err != nil {
					return err
				}
				if err := visit(dir, parent, relDir, depth, name); err != nil {
					return err
				}
			}
			if readErr == io.EOF {
				return nil
			}
		}
	}

	if err := walk(root, nil, "", 0); err != nil {
		return nil, err
	}
	if len(selected) == 0 {
		return nil, errEmptyFolder
	}
	slices.SortFunc(selected, func(a, b folderEntry) int {
		return strings.Compare(a.relName, b.relName)
	})
	for i := 1; i < len(selected); i++ {
		if selected[i].relName == selected[i-1].relName {
			return nil, errDuplicateRelKey
		}
	}
	return selected, nil
}

func copyFolderFile(id string, dir *folderDir, entry folderEntry, scratchDir string, fs folderFS) error {
	name := path.Base(entry.relName)
	info, err := fs.lstat(dir, name)
	if err != nil {
		return err
	}
	if err := verifyFolderFile(info, entry.info, fs); err != nil {
		return err
	}

	input, err := fs.open(dir, name)
	if err != nil {
		return err
	}
	defer input.Close()

	info, err = input.Stat()
	if err != nil {
		return err
	}
	if err := verifyFolderFile(info, entry.info, fs); err != nil {
		return err
	}

	if err := filebridge.BeginImport(id, scratchDir, entry.relName, folderMediaType(entry.relName)); err != nil {
		return err
	}
	buf := make([]byte, filebridge.ChunkSize)
	remaining := entry.info.Size()
	for {
		if err := filebridge.Check(id); err != nil {
			return err
		}
		n, err := input.Read(buf)
		if n > 0 {
			remaining -= int64(n)
			if remaining < 0 {
				return errInputChanged
			}
			if writeErr := filebridge.WriteImport(id, buf[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			if remaining != 0 {
				return errInputChanged
			}
			if err := input.Close(); err != nil {
				return err
			}
			return filebridge.FinishImport(id)
		}
		if err != nil {
			return err
		}
	}
}

func verifyFolderFile(info, want os.FileInfo, fs folderFS) error {
	if isSymlinkOrReparse(info, fs) {
		return errSymlinkRefused
	}
	if !info.Mode().IsRegular() {
		return errNonRegularFile
	}
	if info.Size() != want.Size() || !fs.sameFile(want, info) {
		return errInputChanged
	}
	return nil
}

func isSymlinkOrReparse(info os.FileInfo, fs folderFS) bool {
	if info == nil {
		return false
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return true
	}
	return fs.reparse != nil && fs.reparse(info)
}

func matchesFolderExtension(extensions []string, name string) bool {
	ext := path.Ext(name)
	for _, allowed := range extensions {
		if strings.EqualFold(ext, allowed) {
			return true
		}
	}
	return false
}

func folderMediaType(relName string) string {
	if kind := mime.TypeByExtension(path.Ext(relName)); kind != "" {
		return kind
	}
	return "application/octet-stream"
}

func folderTransferStatus(id string, err error) nativeui.EffectStatus {
	switch {
	case err == nil:
		return nativeui.EffectCompleted
	case filebridge.Check(id) != nil:
		return nativeui.EffectCancelled
	case errors.Is(err, os.ErrPermission):
		return nativeui.EffectDenied
	default:
		return nativeui.EffectFailed
	}
}
