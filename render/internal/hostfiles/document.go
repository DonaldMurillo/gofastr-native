// Package hostfiles provides file chooser and transfer helpers for desktop hosts.
package hostfiles

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// TransferDocument imports or exports a bounded document at the selected path.
func TransferDocument(path string, request nativeui.FileRequest) nativeui.FileResult {
	return TransferDocumentWithCommit(path, request, nil)
}

// TransferDocumentWithCommit lets the host arbitrate the final rename of
// a bounded export against cancellation.
func TransferDocumentWithCommit(path string, request nativeui.FileRequest, commit func(func() error) error) nativeui.FileResult {
	if pick := request.Pick; pick != nil {
		if document := readPickedFile(path, *pick); document != nil {
			return nativeui.FileResult{Status: nativeui.EffectCompleted, File: document}
		}
	} else if document := request.Export; document != nil && document.Validate() == nil {
		switch err := saveFile(path, document.Data, commit); {
		case err == nil:
			return nativeui.FileResult{Status: nativeui.EffectCompleted}
		case errors.Is(err, context.Canceled):
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		}
	}
	return nativeui.FileResult{Status: nativeui.EffectFailed}
}

func readPickedFile(path string, pick files.Pick) *files.Document {
	if path == "" || pick.Validate() != nil {
		return nil
	}
	linfo, err := os.Lstat(path)
	if err != nil || !linfo.Mode().IsRegular() || linfo.Size() > int64(pick.MaxBytes) {
		return nil
	}
	file, err := openInputFile(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(linfo, info) || info.Size() > int64(pick.MaxBytes) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(pick.MaxBytes)+1))
	if err != nil {
		return nil
	}
	document := &files.Document{Name: filepath.Base(path), MediaType: mediaType(path), Data: data}
	if pick.Accept(*document) != nil {
		return nil
	}
	return document
}

func saveFile(path string, data []byte, commit func(func() error) error) error {
	return writeFile(path, func(file *os.File) error {
		_, err := file.Write(data)
		return err
	}, commit)
}

// writeFile writes beside the selected destination before replacing it,
// so a failed write cannot truncate an existing file.
func writeFile(path string, write func(*os.File) error, commit func(func() error) error) error {
	if path == "" {
		return errors.New("invalid output path")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".gofastr-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := write(file)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	rename := func() error { return os.Rename(file.Name(), path) }
	if commit != nil {
		return commit(rename)
	}
	return rename()
}

// mediaType infers the file's type from its extension.
func mediaType(path string) string {
	if kind := mime.TypeByExtension(filepath.Ext(path)); kind != "" {
		return kind
	}
	return "application/octet-stream"
}
