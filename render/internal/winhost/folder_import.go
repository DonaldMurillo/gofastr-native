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

const maxFolderEntriesVisited = 8192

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
	absPath string
	relName string
	size    int64
}

type folderFS struct {
	lstat    func(string) (os.FileInfo, error)
	readDir  func(string) ([]os.DirEntry, error)
	open     func(string) (*os.File, error)
	sameFile func(os.FileInfo, os.FileInfo) bool
	reparse  func(os.FileInfo) bool
}

func defaultFolderFS() folderFS {
	return folderFS{
		lstat:    os.Lstat,
		readDir:  os.ReadDir,
		open:     os.Open,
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

func transferFolderImport(id, rootPath, scratchDir string, pick files.FolderPick, fs folderFS) nativeui.EffectStatus {
	if filebridge.Check(id) != nil {
		filebridge.AbortImport(id)
		return nativeui.EffectCancelled
	}
	if pick.Validate() != nil || rootPath == "" {
		filebridge.AbortImport(id)
		return nativeui.EffectFailed
	}
	entries, err := scanFolder(id, rootPath, pick, fs)
	if err != nil {
		filebridge.AbortImport(id)
		return folderTransferStatus(id, err)
	}
	var copiedTotal int64
	for _, entry := range entries {
		if filebridge.Check(id) != nil {
			filebridge.AbortImport(id)
			return nativeui.EffectCancelled
		}
		written, err := copyFolderFile(id, entry, scratchDir, pick.MaxBytes, pick.MaxTotalBytes-copiedTotal, fs)
		if err != nil {
			filebridge.AbortImport(id)
			return folderTransferStatus(id, err)
		}
		copiedTotal += written
	}
	if err := filebridge.FinishMultiImport(id); err != nil {
		filebridge.AbortImport(id)
		return folderTransferStatus(id, err)
	}
	return nativeui.EffectCompleted
}

func scanFolder(id, rootPath string, pick files.FolderPick, fs folderFS) ([]folderEntry, error) {
	rootInfo, err := fs.lstat(rootPath)
	if err != nil {
		return nil, err
	}
	if isSymlinkOrReparse(rootInfo, fs) {
		return nil, errSymlinkRefused
	}
	if !rootInfo.IsDir() {
		return nil, errInvalidFolder
	}

	visitedDirs := []os.FileInfo{rootInfo}
	visitedEntries := 0
	var selected []folderEntry
	var totalBytes int64

	var walk func(dirPath, relDir string, depth int) error
	walk = func(dirPath, relDir string, depth int) error {
		if err := filebridge.Check(id); err != nil {
			return err
		}
		dirEntries, err := fs.readDir(dirPath)
		if err != nil {
			return err
		}
		sorted := slices.Clone(dirEntries)
		slices.SortFunc(sorted, func(a, b os.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})
		for _, item := range sorted {
			if err := filebridge.Check(id); err != nil {
				return err
			}
			visitedEntries++
			if visitedEntries > maxFolderEntriesVisited {
				return errTooManyEntries
			}
			name := item.Name()
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
				return errInvalidFolder
			}
			childPath := filepath.Join(dirPath, name)
			info, err := fs.lstat(childPath)
			if err != nil {
				return err
			}
			if isSymlinkOrReparse(info, fs) {
				return errSymlinkRefused
			}
			if info.IsDir() {
				if !pick.Recursive || depth >= files.MaxFolderDepth {
					continue
				}
				for _, seen := range visitedDirs {
					if fs.sameFile(seen, info) {
						return errDirectoryCycle
					}
				}
				visitedDirs = append(visitedDirs, info)
				childRel := name
				if relDir != "" {
					childRel = relDir + "/" + name
				}
				if err := walk(childPath, childRel, depth+1); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return errNonRegularFile
			}
			if len(pick.Extensions) > 0 && !matchesFolderExtension(pick.Extensions, name) {
				continue
			}
			relName := name
			if relDir != "" {
				relName = relDir + "/" + name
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
			selected = append(selected, folderEntry{absPath: childPath, relName: relName, size: size})
			totalBytes += size
		}
		return nil
	}

	if err := walk(rootPath, "", 0); err != nil {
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

func copyFolderFile(id string, entry folderEntry, scratchDir string, maxBytes, remainingTotal int64, fs folderFS) (int64, error) {
	linfo, err := fs.lstat(entry.absPath)
	if err != nil {
		return 0, err
	}
	if isSymlinkOrReparse(linfo, fs) {
		return 0, errSymlinkRefused
	}
	if !linfo.Mode().IsRegular() {
		return 0, errNonRegularFile
	}
	if linfo.Size() < 0 || linfo.Size() > maxBytes {
		return 0, errFileTooLarge
	}
	if linfo.Size() > remainingTotal {
		return 0, errTotalTooLarge
	}

	input, err := fs.open(entry.absPath)
	if err != nil {
		return 0, err
	}
	defer input.Close()

	finfo, err := input.Stat()
	if err != nil {
		return 0, err
	}
	if !finfo.Mode().IsRegular() {
		return 0, errNonRegularFile
	}
	if !fs.sameFile(linfo, finfo) {
		return 0, errInputChanged
	}
	if finfo.Size() < 0 || finfo.Size() > maxBytes {
		return 0, errFileTooLarge
	}
	if finfo.Size() > remainingTotal {
		return 0, errTotalTooLarge
	}

	if err := filebridge.BeginImport(id, scratchDir, entry.relName, folderMediaType(entry.relName)); err != nil {
		return 0, err
	}
	buf := make([]byte, filebridge.ChunkSize)
	remaining := finfo.Size()
	for {
		if err := filebridge.Check(id); err != nil {
			return 0, err
		}
		n, err := input.Read(buf)
		if n > 0 {
			remaining -= int64(n)
			if remaining < 0 {
				return 0, errInputChanged
			}
			if writeErr := filebridge.WriteImport(id, buf[:n]); writeErr != nil {
				return 0, writeErr
			}
		}
		if err == io.EOF {
			if remaining != 0 {
				return 0, errInputChanged
			}
			if err := input.Close(); err != nil {
				return 0, err
			}
			return finfo.Size(), filebridge.FinishImport(id)
		}
		if err != nil {
			return 0, err
		}
	}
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
