package winhost

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const shareFileLifetime = 15 * time.Minute

func validShareFilenames(documents []files.Document) bool {
	for _, document := range documents {
		name := document.Name
		base, _, _ := strings.Cut(name, ".")
		base = strings.TrimRight(base, " ")
		if !utf8.ValidString(name) || strings.ContainsAny(name, `/\<>:"|?*`) || name != strings.Trim(name, " ") || strings.HasSuffix(name, ".") ||
			!filepath.IsLocal(name) || (base != "" && !filepath.IsLocal(base)) {
			return false
		}
	}
	return true
}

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

// Each file gets its own directory so repeated or case-equivalent names keep
// their original spelling without overwriting another document.
func stageShareFiles(temp string, documents []files.Document) (string, []string, error) {
	root := filepath.Join(temp, "gofastr-native-outgoing")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", nil, err
	}
	pruneStagedShares(root, time.Now())
	dir, err := os.MkdirTemp(root, "share-")
	if err != nil {
		return "", nil, err
	}
	var paths []string
	for i, document := range documents {
		folder := filepath.Join(dir, strconv.Itoa(i))
		path := filepath.Join(folder, document.Name)
		err := os.Mkdir(folder, 0700)
		if err == nil {
			err = os.WriteFile(path, document.Data, 0600)
		}
		if err != nil {
			retireStagedShare(dir, false)
			return "", nil, err
		}
		paths = append(paths, path)
	}
	return dir, paths, nil
}

func retireStagedShare(dir string, keep bool) {
	if dir == "" {
		return
	}
	delay := shareFileLifetime
	if !keep {
		if os.RemoveAll(dir) == nil {
			return
		}
		delay = time.Second // Give a cancelled lookup time to release its file handle.
	}
	// A chooser action such as Copy can leave a later reader with the files. The
	// next file share also prunes expired copies if this process exits first.
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
	time.AfterFunc(delay, func() { _ = os.RemoveAll(dir) })
}

func pruneStagedShares(root string, now time.Time) {
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "share-") {
			continue
		}
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) >= shareFileLifetime {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}
