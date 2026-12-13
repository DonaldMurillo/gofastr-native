package winhost

import (
	"os"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

// fileSharePreparation owns WinRT operations on the HWND's STA. The window
// keeps pumping messages while Windows resolves each staged file.
type fileSharePreparation struct {
	dir *stagedShare
	ops []*shareCOM
}

type shareFileOffer struct {
	dir   *stagedShare
	items *storageCollection
}

func prepareShareFiles(documents []files.Document) (*fileSharePreparation, nativeui.EffectStatus) {
	factory := shareFactory(storageFileClass, &iidStorageFileStatics)
	if factory == nil {
		return nil, nativeui.EffectUnsupported
	}
	factory.release()
	dir, paths, err := stageShareFiles(os.TempDir(), documents)
	if err != nil {
		return nil, nativeui.EffectFailed
	}
	return prepareStagedShareFiles(dir, paths)
}

func prepareStagedShareFiles(dir *stagedShare, paths []string) (*fileSharePreparation, nativeui.EffectStatus) {
	factory := shareFactory(storageFileClass, &iidStorageFileStatics)
	if factory == nil {
		retireStagedShare(dir, false)
		return nil, nativeui.EffectUnsupported
	}
	defer factory.release()
	prep := &fileSharePreparation{dir: dir}
	for _, path := range paths {
		op := storageFileFromPathAsync(factory, path)
		if op == nil {
			prep.close()
			return nil, nativeui.EffectFailed
		}
		prep.ops = append(prep.ops, op)
	}
	return prep, ""
}

func (p *fileSharePreparation) poll() (*shareFileOffer, nativeui.EffectStatus) {
	for _, op := range p.ops {
		info := op.query(&iidAsyncInfo)
		if info == nil {
			return nil, nativeui.EffectFailed
		}
		status, ok := asyncStatus(info)
		info.release()
		switch {
		case !ok:
			return nil, nativeui.EffectFailed
		case status == asyncStarted:
			return nil, ""
		case status != asyncCompleted:
			return nil, nativeui.EffectFailed
		}
	}
	var items []*shareCOM
	defer func() {
		for _, item := range items {
			item.release()
		}
	}()
	for _, op := range p.ops {
		file := op.read(asyncGetResults)
		if file == nil {
			return nil, nativeui.EffectFailed
		}
		item := file.query(&iidStorageItem)
		file.release()
		if item == nil {
			return nil, nativeui.EffectFailed
		}
		items = append(items, item)
	}
	offer := &shareFileOffer{dir: p.dir, items: newStorageCollection(&storageIterableSlots, iidStorageIterable, items)}
	p.dir = nil
	return offer, ""
}

func (p *fileSharePreparation) close() {
	for _, op := range p.ops {
		if p.dir != nil {
			if info := op.query(&iidAsyncInfo); info != nil {
				info.call(asyncCancel)
				info.release()
			}
		}
		op.release()
	}
	retireStagedShare(p.dir, false)
}

func (s *stagedShare) pinTemp(temp string) (*folderDir, error) {
	if !fixedDropDrive(temp) {
		return nil, os.ErrInvalid
	}
	dir, err := s.pin(openFolderRoot(temp[:3]))
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(temp[3:], "\\") {
		dir, err = s.pin(dir.openDir(part))
		if err != nil {
			return nil, err
		}
	}
	return dir, nil
}

// Acquire the handle in the same operation that creates the directory.
// Only the shared outgoing directory may already exist.
func (dir *folderDir) makeShareDir(name string, allowExisting bool) (*folderDir, error) {
	disposition := uint32(windows.FILE_CREATE)
	if allowExisting {
		disposition = windows.FILE_OPEN_IF
	}
	file, err := dir.child(name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ, disposition, windows.FILE_DIRECTORY_FILE)
	if err != nil {
		return nil, err
	}
	return &folderDir{file}, nil
}

func (dir *folderDir) createShareFile(name string) (*os.File, error) {
	return dir.child(name, windows.FILE_GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, 0, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE)
}
