package winhost

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

const (
	cfHDrop          = 15
	dropFilesHeader  = 20
	maxDropPathUnits = 32767
	maxDropBytes     = dropFilesHeader + 2*(sharing.MaxFiles*maxDropPathUnits+1)
)

var (
	errClipboardNoFiles     = errors.New("The clipboard contains no file list.")
	errClipboardFilesRead   = errors.New("Could not read the clipboard files.")
	errClipboardFilesWrite  = errors.New("Could not copy the files to the clipboard.")
	errClipboardFilesDenied = errors.New("Access to the clipboard files was denied.")
)

func (clipboard binaryClipboard) writeFiles(hwnd uintptr, temp string, documents []files.Document) nativeui.ServiceResult {
	request := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: documents}
	if request.Validate() != nil || !validShareFilenames(documents) {
		return clipboardFailure(errClipboardFilesWrite)
	}
	if err := clipboard.checkOwner(hwnd); err != nil {
		return clipboardFailure(err)
	}
	if !fixedDropDrive(temp) {
		return clipboardFailure(errClipboardFilesWrite)
	}
	dir, paths, err := stageShareFiles(temp, documents)
	if err != nil {
		return clipboardFileFailure(err, errClipboardFilesWrite)
	}
	// Other applications need the staged copies after CloseClipboard.
	// Keep them only on successful publication, under the share expiry policy.
	published := false
	defer func() { retireStagedShare(dir, published) }()
	data := encodeDropFiles(paths)
	if data == nil {
		return clipboardFailure(errClipboardFilesWrite)
	}
	if err := clipboard.writeBytes(hwnd, data, errClipboardFilesWrite); err != nil {
		return clipboardFailure(err)
	}
	published = true
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Copied files to the clipboard."}
}

func (clipboard binaryClipboard) readFiles(hwnd uintptr) nativeui.ServiceResult {
	data, err := clipboard.readBytes(hwnd, maxDropBytes, errClipboardNoFiles, errClipboardFilesRead)
	if err != nil {
		return clipboardFailure(err)
	}
	paths, err := decodeDropFiles(data)
	if err != nil {
		return clipboardFailure(err)
	}
	// CloseClipboard has already run. Delayed rendering can change the
	// foreground owner, so check again before opening any source file.
	remaining := sharing.MaxBytes
	var documents []files.Document
	for _, path := range paths {
		if err := clipboard.checkOwner(hwnd); err != nil {
			return clipboardFailure(err)
		}
		document, err := readDropFile(path, remaining)
		if err != nil {
			return clipboardFileFailure(err, errClipboardFilesRead)
		}
		remaining -= len(document.Data)
		documents = append(documents, document)
	}
	result := &sharing.ClipboardResult{Files: documents}
	if result.Validate() != nil {
		return clipboardFailure(errClipboardFilesRead)
	}
	if err := clipboard.checkOwner(hwnd); err != nil {
		return clipboardFailure(err)
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Read files from the clipboard.", Clipboard: result}
}

// Filesystem errors can contain private paths. Only send fixed messages to Go.
func clipboardFileFailure(err, failed error) nativeui.ServiceResult {
	if errors.Is(err, os.ErrPermission) {
		return clipboardFailure(errClipboardFilesDenied)
	}
	return clipboardFailure(failed)
}

// DROPFILES contains a byte offset and fWide flag followed by a doubly
// NUL-terminated list of absolute UTF-16 paths.
func encodeDropFiles(paths []string) []byte {
	if len(paths) == 0 || len(paths) > sharing.MaxFiles {
		return nil
	}
	data := make([]byte, dropFilesHeader)
	binary.LittleEndian.PutUint32(data, dropFilesHeader)
	binary.LittleEndian.PutUint32(data[16:], 1)
	for _, path := range paths {
		units, err := windows.UTF16FromString(path)
		if err != nil || len(units) > maxDropPathUnits || !validDropPath(path) {
			return nil
		}
		for _, unit := range units {
			data = binary.LittleEndian.AppendUint16(data, unit)
		}
	}
	return append(data, 0, 0)
}

func decodeDropFiles(data []byte) ([]string, error) {
	if len(data) < dropFilesHeader || binary.LittleEndian.Uint32(data[16:]) == 0 {
		return nil, errClipboardFilesRead
	}
	offset := binary.LittleEndian.Uint32(data)
	if offset < dropFilesHeader || offset%2 != 0 || uint64(offset) >= uint64(len(data)) {
		return nil, errClipboardFilesRead
	}
	data = data[offset:]
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	var paths []string
	for len(units) > 0 {
		end := slices.Index(units, 0)
		if end == 0 && len(paths) > 0 {
			return paths, nil
		}
		if end <= 0 || end >= maxDropPathUnits || len(paths) == sharing.MaxFiles {
			break
		}
		path, err := decodeClipboardText(units[:end+1])
		if err != nil || !validDropPath(path) {
			break
		}
		paths = append(paths, path)
		units = units[end+1:]
	}
	return nil, errClipboardFilesRead
}

// Refuse UNC, device, relative and alternate-stream paths before OS access.
func validDropPath(path string) bool {
	if len(path) < 4 || path[1:3] != ":\\" {
		return false
	}
	if drive := path[0]; !(drive >= 'A' && drive <= 'Z' || drive >= 'a' && drive <= 'z') {
		return false
	}
	parts := strings.Split(path[3:], "\\")
	if len(parts) > 64 {
		return false
	}
	for _, part := range parts {
		if !validShareFilename(part) {
			return false
		}
	}
	return len(parts[len(parts)-1]) <= 200
}

func fixedDropDrive(path string) bool {
	if !validDropPath(path) {
		return false
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func readDropFile(path string, remaining int) (files.Document, error) {
	if !fixedDropDrive(path) {
		return files.Document{}, errClipboardFilesRead
	}
	// Walk one component at a time relative to verified directory handles.
	// A junction, symlink or cloud placeholder cannot redirect the read.
	dir, err := openFolderRoot(path[:3])
	if err != nil {
		return files.Document{}, err
	}
	defer func() { dir.Close() }()
	parts := strings.Split(path[3:], "\\")
	for i, part := range parts {
		if _, err := checkedFolderInfo(dir, defaultFolderFS()); err != nil {
			return files.Document{}, err
		}
		if i == len(parts)-1 {
			break
		}
		next, err := dir.openDir(part)
		if err != nil {
			return files.Document{}, err
		}
		dir.Close()
		dir = next
	}
	name := parts[len(parts)-1]
	entry, err := dir.lstat(name)
	if err != nil {
		return files.Document{}, err
	}
	if !entry.Mode().IsRegular() || isReparsePoint(entry) {
		return files.Document{}, errClipboardFilesRead
	}
	file, err := dir.openSource(name)
	if err != nil {
		return files.Document{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return files.Document{}, err
	}
	if !info.Mode().IsRegular() || isReparsePoint(info) || !os.SameFile(entry, info) || info.Size() <= 0 || info.Size() > int64(remaining) {
		return files.Document{}, errClipboardFilesRead
	}
	data, err := io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil {
		return files.Document{}, err
	}
	if int64(len(data)) != info.Size() {
		return files.Document{}, errClipboardFilesRead
	}
	return files.Document{Name: name, MediaType: folderMediaType(name), Data: data}, nil
}
