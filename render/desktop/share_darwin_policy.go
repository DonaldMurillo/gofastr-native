package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const macShareDefaultTimeout = 30 * time.Second

type macShareRequest struct {
	title     string
	text      string
	filePaths []string
}

type macSharePresentFunc func(req macShareRequest, settle func(nativeui.EffectStatus)) (closePicker func())

type macShareController struct {
	mu     sync.Mutex
	active bool
	cancel func()
	done   chan struct{}
}

func newMacShareController() *macShareController {
	return &macShareController{}
}

func (c *macShareController) acquire() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active {
		return false
	}
	c.active = true
	return true
}

func (c *macShareController) setActive(cancel func(), done chan struct{}) {
	c.mu.Lock()
	c.cancel = cancel
	c.done = done
	c.mu.Unlock()
}

func (c *macShareController) clearActive(done chan struct{}) {
	c.mu.Lock()
	if c.done == done {
		c.cancel = nil
		c.done = nil
	}
	c.active = false
	c.mu.Unlock()
}

func (c *macShareController) release() {
	c.mu.Lock()
	c.active = false
	c.cancel = nil
	c.done = nil
	c.mu.Unlock()
}

func (c *macShareController) cancelActive() {
	c.mu.Lock()
	cancel := c.cancel
	done := c.done
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (h macServiceHost) cancelActiveShare() {
	if h.shareState != nil {
		h.shareState.cancelActive()
	}
}

func (h macServiceHost) shareLimit() time.Duration {
	if h.shareTimeout > 0 {
		return h.shareTimeout
	}
	return macShareDefaultTimeout
}

func (h macServiceHost) shareText(title, text string, answer func(nativeui.EffectStatus)) {
	h.startShare(sharing.Request{Title: title, Text: text}, answer)
}

func (h macServiceHost) shareFiles(request sharing.Request, answer func(nativeui.EffectStatus)) {
	h.startShare(request, answer)
}

func (h macServiceHost) startShare(request sharing.Request, answer func(nativeui.EffectStatus)) {
	if answer == nil {
		return
	}
	if h.presentShare == nil {
		answer(nativeui.EffectUnsupported)
		return
	}
	if request.Validate() != nil {
		answer(nativeui.EffectFailed)
		return
	}
	if serviceCancelled(h.windowCtx, nil) {
		answer(nativeui.EffectCancelled)
		return
	}
	if !h.foreground() {
		answer(nativeui.EffectDenied)
		return
	}
	if !h.shareState.acquire() {
		answer(nativeui.EffectFailed)
		return
	}
	if len(request.Files) == 0 {
		h.presentActiveShare(macShareRequest{title: request.Title, text: request.Text}, "", answer)
		return
	}
	h.launch(func() {
		shareDir, paths, err := stageMacShareFiles(h.shareStagingRoot, request.Files)
		if err != nil {
			h.deliverWithCancel(
				func() {
					h.shareState.release()
					answer(nativeui.EffectFailed)
				},
				func() {
					h.shareState.release()
					answer(nativeui.EffectCancelled)
				},
			)
			return
		}
		var cleaned atomic.Bool
		cleanup := func() {
			if cleaned.CompareAndSwap(false, true) {
				_ = os.RemoveAll(shareDir)
				h.shareState.release()
			}
		}
		h.deliverWithCancel(
			func() {
				if serviceCancelled(h.windowCtx, nil) {
					cleanup()
					answer(nativeui.EffectCancelled)
					return
				}
				if !h.foreground() {
					cleanup()
					answer(nativeui.EffectDenied)
					return
				}
				h.presentActiveShare(macShareRequest{title: request.Title, text: request.Text, filePaths: paths}, shareDir, answer)
			},
			func() {
				cleanup()
				answer(nativeui.EffectCancelled)
			},
		)
	})
}

func (h macServiceHost) presentActiveShare(req macShareRequest, shareDir string, answer func(nativeui.EffectStatus)) {
	var mu sync.Mutex
	var settled bool
	var closePicker func()
	var timer *time.Timer
	var stopCtx func() bool
	done := make(chan struct{})

	finish := func(status nativeui.EffectStatus, closeUI bool) {
		mu.Lock()
		if settled {
			mu.Unlock()
			return
		}
		settled = true
		closeFn := closePicker
		t := timer
		stop := stopCtx
		mu.Unlock()

		defer close(done)
		if t != nil {
			t.Stop()
		}
		if stop != nil {
			stop()
		}
		if closeUI && closeFn != nil {
			closeFn()
		}
		if shareDir != "" {
			_ = os.RemoveAll(shareDir)
		}
		h.shareState.clearActive(done)
		h.deliverWithCancel(func() { answer(status) }, func() { answer(status) })
	}

	h.shareState.setActive(func() { finish(nativeui.EffectCancelled, true) }, done)

	mu.Lock()
	timer = time.AfterFunc(h.shareLimit(), func() { finish(nativeui.EffectFailed, true) })
	if h.windowCtx != nil {
		stopCtx = context.AfterFunc(h.windowCtx, func() { finish(nativeui.EffectCancelled, true) })
	}
	mu.Unlock()

	closeFn := h.presentShare(req, func(status nativeui.EffectStatus) {
		finish(status, false)
	})
	if closeFn == nil {
		return
	}
	mu.Lock()
	if settled {
		mu.Unlock()
		closeFn()
		return
	}
	closePicker = closeFn
	mu.Unlock()
}

func stageMacShareFiles(root string, docs []files.Document) (string, []string, error) {
	if len(docs) == 0 || len(docs) > sharing.MaxFiles {
		return "", nil, errors.New("share: invalid file count")
	}
	if root == "" {
		root = filepath.Join(os.TempDir(), "gofastr-native-share")
	}
	if err := ensurePrivateShareRoot(root); err != nil {
		return "", nil, err
	}
	shareDir, err := os.MkdirTemp(root, "share-*")
	if err != nil {
		return "", nil, err
	}
	if err := os.Chmod(shareDir, 0o700); err != nil {
		_ = os.RemoveAll(shareDir)
		return "", nil, err
	}
	dirRoot, err := os.OpenRoot(shareDir)
	if err != nil {
		_ = os.RemoveAll(shareDir)
		return "", nil, err
	}
	defer dirRoot.Close()
	paths := make([]string, 0, len(docs))
	for i, doc := range docs {
		target, err := writeStagedMacShareFile(dirRoot, shareDir, i, doc)
		if err != nil {
			_ = os.RemoveAll(shareDir)
			return "", nil, err
		}
		paths = append(paths, target)
	}
	return shareDir, paths, nil
}

func ensurePrivateShareRoot(root string) error {
	info, err := os.Lstat(root)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("share: staging root is not a directory")
		}
		return os.Chmod(root, 0o700)
	}
	if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	return os.Chmod(root, 0o700)
}

func writeStagedMacShareFile(dirRoot *os.Root, shareDir string, index int, doc files.Document) (string, error) {
	if !validMacShareFilename(doc.Name) {
		return "", errors.New("share: invalid filename")
	}
	slotName := strconv.Itoa(index)
	if err := dirRoot.Mkdir(slotName, 0o700); err != nil {
		return "", err
	}
	slotRoot, err := dirRoot.OpenRoot(slotName)
	if err != nil {
		return "", err
	}
	defer slotRoot.Close()
	f, err := slotRoot.OpenFile(doc.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(doc.Data)
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return filepath.Join(shareDir, slotName, doc.Name), nil
}

func validMacShareFilename(name string) bool {
	if name == "" || len(name) > 200 || name == "." || name == ".." {
		return false
	}
	if strings.HasPrefix(name, " ") || strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\<>:"|?*`) {
		return false
	}
	return strings.IndexFunc(name, unicode.IsControl) < 0
}

func interpretDarwinShareError(domain string, code int) nativeui.EffectStatus {
	if domain == "NSCocoaErrorDomain" && code == 3072 {
		return nativeui.EffectCancelled
	}
	return nativeui.EffectFailed
}
