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

type macShareOp struct {
	mu            sync.Mutex
	cancelled     bool
	presentCancel func()
	done          chan struct{}
}

func (o *macShareOp) isCancelled() bool {
	o.mu.Lock()
	cancelled := o.cancelled
	o.mu.Unlock()
	return cancelled
}

func (o *macShareOp) bindPresentation(cancel func()) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cancelled {
		return false
	}
	o.presentCancel = cancel
	return true
}

func (o *macShareOp) cancel() {
	o.mu.Lock()
	o.cancelled = true
	presentCancel := o.presentCancel
	done := o.done
	o.mu.Unlock()
	if presentCancel != nil {
		presentCancel()
		<-done
	}
}

type macShareController struct {
	mu      sync.Mutex
	current *macShareOp
}

func newMacShareController() *macShareController {
	return &macShareController{}
}

func (c *macShareController) acquire() *macShareOp {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current != nil {
		return nil
	}
	op := &macShareOp{done: make(chan struct{})}
	c.current = op
	return op
}

func (c *macShareController) release(op *macShareOp) {
	c.mu.Lock()
	if c.current == op {
		c.current = nil
	}
	c.mu.Unlock()
}

func (c *macShareController) cancelActive() {
	c.mu.Lock()
	op := c.current
	c.mu.Unlock()
	if op != nil {
		op.cancel()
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
	op := h.shareState.acquire()
	if op == nil {
		answer(nativeui.EffectFailed)
		return
	}
	if len(request.Files) == 0 {
		h.presentActiveShare(op, macShareRequest{title: request.Title, text: request.Text}, "", answer)
		return
	}
	h.stageAndPresentShare(op, request, answer)
}

func (h macServiceHost) stageAndPresentShare(op *macShareOp, request sharing.Request, answer func(nativeui.EffectStatus)) {
	h.launch(func() {
		shareDir, paths, err := stageMacShareFiles(h.shareStagingRoot, request.Files)
		if err != nil {
			h.finishStagedShareFailure(op, answer)
			return
		}
		var cleaned atomic.Bool
		cleanup := func() {
			if cleaned.CompareAndSwap(false, true) {
				_ = os.RemoveAll(shareDir)
				h.shareState.release(op)
				close(op.done)
			}
		}
		h.deliverWithCancel(
			func() {
				if op.isCancelled() || serviceCancelled(h.windowCtx, nil) {
					cleanup()
					answer(nativeui.EffectCancelled)
					return
				}
				if !h.foreground() {
					cleanup()
					answer(nativeui.EffectDenied)
					return
				}
				h.presentActiveShare(op, macShareRequest{title: request.Title, text: request.Text, filePaths: paths}, shareDir, answer)
			},
			func() {
				cleanup()
				answer(nativeui.EffectCancelled)
			},
		)
	})
}

func (h macServiceHost) finishStagedShareFailure(op *macShareOp, answer func(nativeui.EffectStatus)) {
	var once sync.Once
	settle := func(status nativeui.EffectStatus) {
		once.Do(func() {
			h.shareState.release(op)
			close(op.done)
			answer(status)
		})
	}
	status := nativeui.EffectFailed
	if op.isCancelled() || serviceCancelled(h.windowCtx, nil) {
		status = nativeui.EffectCancelled
	}
	h.deliverWithCancel(
		func() { settle(status) },
		func() { settle(nativeui.EffectCancelled) },
	)
}

func (h macServiceHost) presentActiveShare(op *macShareOp, req macShareRequest, shareDir string, answer func(nativeui.EffectStatus)) {
	var mu sync.Mutex
	var settled bool
	var closePicker func()
	var timer *time.Timer
	var stopCtx func() bool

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

		defer close(op.done)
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
		h.shareState.release(op)
		h.deliverWithCancel(func() { answer(status) }, func() { answer(status) })
	}

	if !op.bindPresentation(func() { finish(nativeui.EffectCancelled, true) }) {
		finish(nativeui.EffectCancelled, false)
		return
	}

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
