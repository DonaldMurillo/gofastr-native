package winhost

import (
	"os"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// fileSharePreparation owns WinRT operations on the HWND's STA. The window
// keeps pumping messages while Windows resolves each staged file.
type fileSharePreparation struct {
	dir string
	ops []*shareCOM
}

type shareFileOffer struct {
	dir   string
	items *storageCollection
}

func prepareShareFiles(documents []files.Document) (*fileSharePreparation, nativeui.EffectStatus) {
	factory := shareFactory(storageFileClass, &iidStorageFileStatics)
	if factory == nil {
		return nil, nativeui.EffectUnsupported
	}
	defer factory.release()
	dir, paths, err := stageShareFiles(os.TempDir(), documents)
	if err != nil {
		return nil, nativeui.EffectFailed
	}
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
	p.dir = ""
	return offer, ""
}

func (p *fileSharePreparation) close() {
	for _, op := range p.ops {
		if p.dir != "" {
			if info := op.query(&iidAsyncInfo); info != nil {
				info.call(asyncCancel)
				info.release()
			}
		}
		op.release()
	}
	retireStagedShare(p.dir, false)
}
