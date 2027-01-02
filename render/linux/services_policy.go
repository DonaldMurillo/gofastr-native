package linux

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const (
	xdgOpenTimeout       = 10 * time.Second
	shareLaunchTimeout   = 30 * time.Second
	shareRetentionWindow = 15 * time.Minute
	shareSubdirName      = "share"
)

var (
	errClipboardOwnerUnavailable = errors.New("The app window is unavailable for clipboard access.")
	errClipboardNoText           = errors.New("The clipboard contains no text.")
	errClipboardNoImage          = errors.New("The clipboard does not contain a PNG image.")
	errClipboardReadFailed       = errors.New("Could not read text from the clipboard.")
	errClipboardImageReadFailed  = errors.New("Could not read a PNG image from the clipboard.")
)

// clipboardReadInput holds the observed outcome of a GTK clipboard text read.
type clipboardReadInput struct {
	text      string
	hasText   bool
	tooLong   bool
	cancelled bool
	err       error
}

// clipboardImageReadInput holds the observed outcome of a GTK clipboard PNG read.
type clipboardImageReadInput struct {
	data        []byte
	tooLong     bool
	cancelled   bool
	unsupported bool
	err         error
}

// uriLaunchInput holds the observed outcome of a GtkUriLauncher call.
type uriLaunchInput struct {
	ok          bool
	cancelled   bool
	unsupported bool
	err         error
}

// fileShareInput holds the observed outcome of a GtkFileLauncher call.
type fileShareInput struct {
	ok          bool
	cancelled   bool
	unsupported bool
	err         error
}

// linuxServiceBackend abstracts the GTK 4 and process calls used by serviceManager
// so policy, validation, cancellation and settlement run in tests on every OS.
type linuxServiceBackend interface {
	owner() uintptr
	hasBoundedClipboardRead() bool
	writeClipboard(owner uintptr, text string) bool
	startClipboardRead(owner uintptr, done func(clipboardReadInput)) (cancel func(), err error)
	writeClipboardImage(owner uintptr, pngBytes []byte) bool
	startClipboardImageRead(owner uintptr, done func(clipboardImageReadInput)) (cancel func(), err error)
	hasURILauncher() bool
	startURILaunch(owner uintptr, uri string, done func(uriLaunchInput)) (cancel func(), err error)
	runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult
	hasFileLauncher() bool
	startFileShare(owner uintptr, path string, done func(fileShareInput)) (cancel func(), err error)
	post(fn func())
}

// execCommandRunner executes a binary directly without a shell.
type execCommandRunner func(ctx context.Context, name string, args ...string) error

func defaultExecRunner(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

// validateClipboardWrite checks text against the sharing clipboard contract
// before any system clipboard call runs. Empty text is valid and clears the clipboard.
func validateClipboardWrite(text string) error {
	return (sharing.Clipboard{Operation: sharing.ClipboardWrite, Text: text}).Validate()
}

// validateExternalURL checks raw against the device/links contract before any
// platform launcher or fallback command runs.
func validateExternalURL(raw string) error {
	return (links.Open{URL: raw}).Validate()
}

// xdgOpenArgs validates the HTTP(S) operand before passing it to xdg-open.
func xdgOpenArgs(target string) ([]string, error) {
	if err := validateExternalURL(target); err != nil {
		return nil, err
	}
	return []string{target}, nil
}

// runXDGOpenCommand runs xdg-open directly (never through a shell) with a bounded
// timeout and maps exit, cancellation, and missing-binary outcomes to ServiceResult.
func runXDGOpenCommand(
	ctx context.Context,
	lookPath func(string) (string, error),
	run execCommandRunner,
	target string,
	timeout time.Duration,
) nativeui.ServiceResult {
	args, err := xdgOpenArgs(target)
	if err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.Canceled) {
			return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Opening the link was cancelled."}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
	}
	binary, err := lookPath("xdg-open")
	if err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "No desktop URL launcher is available."}
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := run(runCtx, binary, args...); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Opening the link was cancelled."}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
}

// clipboardReadOutcome validates a clipboard read observation and maps it to
// the desktop clipboard ServiceResult contract.
func clipboardReadOutcome(input clipboardReadInput) nativeui.ServiceResult {
	if input.cancelled {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Clipboard read was cancelled."}
	}
	if input.tooLong {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard text exceeds 64 KiB."}
	}
	if input.err != nil {
		if errors.Is(input.err, errClipboardOwnerUnavailable) {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardOwnerUnavailable.Error()}
		}
		if errors.Is(input.err, errClipboardNoText) {
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: errClipboardNoText.Error()}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: errClipboardReadFailed.Error()}
	}
	if !input.hasText {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: errClipboardNoText.Error()}
	}
	if len(input.text) > sharing.MaxTextBytes {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard text exceeds 64 KiB."}
	}
	result := sharing.ClipboardResult{Text: input.text}
	if err := result.Validate(); err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard contains invalid text."}
	}
	message := "Read text from the clipboard."
	if input.text == "" {
		message = "The clipboard text is empty."
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message, Clipboard: &result}
}

// clipboardImageReadOutcome validates a bounded PNG clipboard read observation
// and maps it to the desktop clipboard ServiceResult contract.
func clipboardImageReadOutcome(input clipboardImageReadInput) nativeui.ServiceResult {
	if input.cancelled {
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Clipboard image read was cancelled."}
	}
	if input.tooLong {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard image exceeds 1 MiB."}
	}
	if input.unsupported {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardNoImage.Error()}
	}
	if input.err != nil {
		if errors.Is(input.err, errClipboardOwnerUnavailable) {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardOwnerUnavailable.Error()}
		}
		if errors.Is(input.err, errClipboardNoImage) {
			return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardNoImage.Error()}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: errClipboardImageReadFailed.Error()}
	}
	if len(input.data) == 0 {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardNoImage.Error()}
	}
	if len(input.data) > sharing.MaxBytes {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Clipboard image exceeds 1 MiB."}
	}
	img := sharing.ClipboardImage{
		MediaType: sharing.ClipboardPNGMediaType,
		Data:      slices.Clone(input.data),
	}
	if err := img.Validate(); err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard contains an invalid PNG image."}
	}
	return nativeui.ServiceResult{
		Status:    nativeui.EffectCompleted,
		Message:   "Read PNG image from the clipboard.",
		Clipboard: &sharing.ClipboardResult{Image: &img},
	}
}

func validShareLeafName(name string) bool {
	if name == "" || len(name) > 200 || name == "." || name == ".." || strings.TrimSpace(name) != name {
		return false
	}
	if strings.ContainsAny(name, `/\:`) || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	return true
}

func pruneExpiredShareDirs(root *os.Root, now time.Time) {
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close()
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "share-") {
			continue
		}
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if now.Sub(info.ModTime()) >= shareRetentionWindow {
			_ = root.RemoveAll(name)
		}
	}
}

func openShareRoot(baseDir string) (*os.Root, string, error) {
	if baseDir == "" {
		return nil, "", errors.New("linux: missing private share staging directory")
	}
	baseInfo, err := os.Lstat(baseDir)
	if err != nil {
		return nil, "", err
	}
	if err := verifyPrivateShareDir(baseInfo); err != nil {
		return nil, "", err
	}
	baseRoot, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, "", err
	}
	defer baseRoot.Close()
	if err := baseRoot.Mkdir(shareSubdirName, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, "", err
	}
	subInfo, err := baseRoot.Lstat(shareSubdirName)
	if err != nil {
		return nil, "", err
	}
	if err := verifyPrivateShareDir(subInfo); err != nil {
		return nil, "", err
	}
	shareRoot, err := baseRoot.OpenRoot(shareSubdirName)
	if err != nil {
		return nil, "", err
	}
	pinnedInfo, err := shareRoot.Stat(".")
	if err != nil || !os.SameFile(subInfo, pinnedInfo) || verifyPrivateShareDir(pinnedInfo) != nil {
		_ = shareRoot.Close()
		return nil, "", errors.New("linux: share staging directory changed during open")
	}
	return shareRoot, filepath.Join(baseDir, shareSubdirName), nil
}

// stageShareFile validates doc and writes it inside a UID/mode-verified,
// os.OpenRoot-pinned subdirectory of the app's private data directory so
// GtkFileLauncher can hand it to the desktop app chooser without touching
// world-writable /tmp.
func stageShareFile(baseDir string, doc files.Document, now time.Time) (filePath string, cleanup, release func(), err error) {
	if err := doc.Validate(); err != nil || !validShareLeafName(doc.Name) {
		return "", nil, nil, errors.New("linux: invalid share document")
	}
	shareRoot, rootPath, err := openShareRoot(baseDir)
	if err != nil {
		return "", nil, nil, err
	}
	pruneExpiredShareDirs(shareRoot, now)
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		_ = shareRoot.Close()
		return "", nil, nil, err
	}
	sub := "share-" + hex.EncodeToString(token[:])
	if err := shareRoot.Mkdir(sub, 0o700); err != nil {
		_ = shareRoot.Close()
		return "", nil, nil, err
	}
	f, err := shareRoot.OpenFile(path.Join(sub, doc.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = shareRoot.RemoveAll(sub)
		_ = shareRoot.Close()
		return "", nil, nil, err
	}
	if _, err := f.Write(doc.Data); err != nil {
		_ = f.Close()
		_ = shareRoot.RemoveAll(sub)
		_ = shareRoot.Close()
		return "", nil, nil, err
	}
	if err := f.Close(); err != nil {
		_ = shareRoot.RemoveAll(sub)
		_ = shareRoot.Close()
		return "", nil, nil, err
	}
	var once sync.Once
	cleanup = func() {
		once.Do(func() {
			_ = shareRoot.RemoveAll(sub)
			_ = shareRoot.Close()
		})
	}
	release = func() {
		once.Do(func() {
			_ = shareRoot.Close()
		})
	}
	return filepath.Join(rootPath, sub, doc.Name), cleanup, release, nil
}

type pendingServiceOp struct {
	id            uint64
	owner         uintptr
	cancel        func()
	answer        func(nativeui.ServiceResult)
	cancelOutcome nativeui.ServiceResult
}

// serviceManager coordinates clipboard, external URL, and single-file share
// services, enforcing validation, owner checks, single settlement, and
// cancellation on close.
type serviceManager struct {
	backend      linuxServiceBackend
	shareBaseDir string
	now          func() time.Time

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]*pendingServiceOp
	closed  bool

	workers sync.WaitGroup
}

func newServiceManager(backend linuxServiceBackend) *serviceManager {
	return &serviceManager{
		backend: backend,
		now:     time.Now,
		pending: map[uint64]*pendingServiceOp{},
	}
}

// desktopServices exposes the GTK renderer's supported desktop services:
// clipboard/v1 (read, write, read-image, write-image), open-url/v1 (open),
// and sharing/v1 (files).
func (m *serviceManager) desktopServices() nativeframe.DesktopServices {
	services := nativeframe.DesktopServices{
		WriteClipboard:      m.writeClipboard,
		WriteClipboardImage: m.writeClipboardImage,
		OpenURLAsync:        m.openURL,
		CancelPending:       func() { m.cancelOwner(m.backend.owner()) },
	}
	if m.backend.hasBoundedClipboardRead() {
		services.ReadClipboardAsync = m.readClipboard
		services.ReadClipboardImageAsync = m.readClipboardImage
	}
	if m.backend.hasFileLauncher() {
		services.ShareFiles = m.shareFiles
	}
	return services
}

func (m *serviceManager) isClosed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

func (m *serviceManager) addPending(owner uintptr, answer func(nativeui.ServiceResult), cancelOutcome nativeui.ServiceResult) (*pendingServiceOp, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, false
	}
	m.nextID++
	op := &pendingServiceOp{
		id:            m.nextID,
		owner:         owner,
		answer:        answer,
		cancelOutcome: cancelOutcome,
	}
	m.pending[op.id] = op
	return op, true
}

func (m *serviceManager) setCancel(id uint64, cancel func()) bool {
	m.mu.Lock()
	op, ok := m.pending[id]
	if ok && !m.closed {
		op.cancel = cancel
		m.mu.Unlock()
		return true
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return false
}

func (m *serviceManager) finish(id uint64, outcome nativeui.ServiceResult) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	op, ok := m.pending[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.pending, id)
	m.mu.Unlock()
	if op.answer != nil {
		op.answer(outcome)
	}
}

func (m *serviceManager) writeClipboard(text string) bool {
	if validateClipboardWrite(text) != nil {
		return false
	}
	if m.isClosed() {
		return false
	}
	owner := m.backend.owner()
	if owner == 0 {
		return false
	}
	return m.backend.writeClipboard(owner, text)
}

func (m *serviceManager) startClipboardOp(
	cancelMsg string,
	answer func(nativeui.ServiceResult),
	onErr func(error) nativeui.ServiceResult,
	start func(owner uintptr, opID uint64) (func(), error),
) {
	if m.isClosed() {
		answer(onErr(errClipboardOwnerUnavailable))
		return
	}
	owner := m.backend.owner()
	if owner == 0 {
		answer(onErr(errClipboardOwnerUnavailable))
		return
	}
	cancelOutcome := nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: cancelMsg}
	op, ok := m.addPending(owner, answer, cancelOutcome)
	if !ok {
		answer(onErr(errClipboardOwnerUnavailable))
		return
	}
	cancel, err := start(owner, op.id)
	if err != nil {
		m.finish(op.id, onErr(err))
		return
	}
	m.setCancel(op.id, cancel)
}

func (m *serviceManager) readClipboard(_ context.Context, answer func(nativeui.ServiceResult)) {
	m.startClipboardOp(
		"Clipboard read was cancelled.",
		answer,
		func(err error) nativeui.ServiceResult { return clipboardReadOutcome(clipboardReadInput{err: err}) },
		func(owner uintptr, opID uint64) (func(), error) {
			return m.backend.startClipboardRead(owner, func(input clipboardReadInput) {
				m.finish(opID, clipboardReadOutcome(input))
			})
		},
	)
}

func (m *serviceManager) writeClipboardImage(img sharing.ClipboardImage) nativeui.ServiceResult {
	if err := img.Validate(); err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The PNG image is invalid for the clipboard."}
	}
	if m.isClosed() {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardOwnerUnavailable.Error()}
	}
	owner := m.backend.owner()
	if owner == 0 {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: errClipboardOwnerUnavailable.Error()}
	}
	if !m.backend.writeClipboardImage(owner, img.Data) {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not write the PNG image to the clipboard."}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Copied PNG image to the clipboard."}
}

func (m *serviceManager) readClipboardImage(_ context.Context, answer func(nativeui.ServiceResult)) {
	m.startClipboardOp(
		"Clipboard image read was cancelled.",
		answer,
		func(err error) nativeui.ServiceResult {
			return clipboardImageReadOutcome(clipboardImageReadInput{err: err})
		},
		func(owner uintptr, opID uint64) (func(), error) {
			return m.backend.startClipboardImageRead(owner, func(input clipboardImageReadInput) {
				m.finish(opID, clipboardImageReadOutcome(input))
			})
		},
	)
}

func (m *serviceManager) shareFiles(request sharing.Request, answer func(nativeui.EffectStatus)) {
	if request.Validate() != nil || len(request.Files) == 0 {
		answer(nativeui.EffectFailed)
		return
	}
	// GtkFileLauncher and XDG Desktop Portal OpenURI.OpenFile hand off one file
	// without an accompanying text payload; refuse multi-file or text-bearing
	// batches honestly rather than silently dropping content.
	if len(request.Files) > 1 || request.Text != "" {
		answer(nativeui.EffectUnsupported)
		return
	}
	if m.isClosed() || !m.backend.hasFileLauncher() {
		answer(nativeui.EffectUnsupported)
		return
	}
	owner := m.backend.owner()
	if owner == 0 {
		answer(nativeui.EffectUnsupported)
		return
	}
	now := m.now
	if now == nil {
		now = time.Now
	}
	stagedPath, cleanup, release, err := stageShareFile(m.shareBaseDir, request.Files[0], now())
	if err != nil {
		answer(nativeui.EffectFailed)
		return
	}
	cancelOutcome := nativeui.ServiceResult{Status: nativeui.EffectCancelled}
	op, ok := m.addPending(owner, func(res nativeui.ServiceResult) {
		answer(res.Status)
	}, cancelOutcome)
	if !ok {
		cleanup()
		answer(nativeui.EffectUnsupported)
		return
	}
	var settled bool
	claim := func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if settled {
			return false
		}
		settled = true
		return true
	}
	cancel, err := m.backend.startFileShare(owner, stagedPath, func(input fileShareInput) {
		if !claim() {
			return
		}
		switch {
		case input.ok:
			release()
			m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectCompleted})
		case input.cancelled:
			cleanup()
			m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectCancelled})
		case input.unsupported:
			cleanup()
			m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectUnsupported})
		default:
			cleanup()
			m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectFailed})
		}
	})
	if err != nil {
		if claim() {
			cleanup()
		}
		m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectFailed})
		return
	}
	m.setCancel(op.id, func() {
		if !claim() {
			return
		}
		if cancel != nil {
			cancel()
		}
		cleanup()
	})
}

func (m *serviceManager) openURL(_ context.Context, target string, answer func(nativeui.ServiceResult)) {
	if validateExternalURL(target) != nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."})
		return
	}
	if m.isClosed() {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Opening external links is unavailable in this window."})
		return
	}
	owner := m.backend.owner()
	if owner == 0 {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Opening external links is unavailable in this window."})
		return
	}
	cancelOutcome := nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Opening the link was cancelled."}
	op, ok := m.addPending(owner, answer, cancelOutcome)
	if !ok {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Opening external links is unavailable in this window."})
		return
	}
	if m.backend.hasURILauncher() {
		cancel, err := m.backend.startURILaunch(owner, target, func(input uriLaunchInput) {
			switch {
			case input.ok:
				m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."})
			case input.cancelled:
				m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Opening the link was cancelled."})
			case input.unsupported:
				m.fallbackXDGOpen(op, owner, target)
			default:
				m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."})
			}
		})
		if err == nil {
			m.setCancel(op.id, cancel)
			return
		}
		// If GtkUriLauncher could not be constructed, fall through to xdg-open.
	}
	m.launchXDGOpen(op, target)
}

func (m *serviceManager) fallbackXDGOpen(op *pendingServiceOp, owner uintptr, target string) {
	m.mu.Lock()
	active := !m.closed && m.pending[op.id] == op
	m.mu.Unlock()
	if !active {
		return
	}
	if m.backend.owner() != owner {
		m.finish(op.id, nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Opening the link was cancelled."})
		return
	}
	m.launchXDGOpen(op, target)
}

func (m *serviceManager) launchXDGOpen(op *pendingServiceOp, target string) {
	ctx, cancel := context.WithCancel(context.Background())
	if !m.setCancel(op.id, cancel) {
		return
	}
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer cancel()
		outcome := m.backend.runXDGOpen(ctx, target)
		if m.isClosed() {
			return
		}
		m.backend.post(func() {
			m.finish(op.id, outcome)
		})
	}()
}

// cancelOwner cancels every in-flight service operation owned by owner (such as
// a closing modal sheet) and settles each once as cancelled.
func (m *serviceManager) cancelOwner(owner uintptr) {
	if owner == 0 {
		return
	}
	m.mu.Lock()
	var cancelled []*pendingServiceOp
	for id, op := range m.pending {
		if op.owner == owner {
			delete(m.pending, id)
			cancelled = append(cancelled, op)
		}
	}
	closed := m.closed
	m.mu.Unlock()
	for _, op := range cancelled {
		if op.cancel != nil {
			op.cancel()
		}
		if !closed && op.answer != nil {
			op.answer(op.cancelOutcome)
		}
	}
}

// shutdown cancels every in-flight service operation, suppresses further
// settlement callbacks, and waits for background fallback commands to exit.
func (m *serviceManager) shutdown() {
	m.mu.Lock()
	m.closed = true
	var cancelled []*pendingServiceOp
	for id, op := range m.pending {
		delete(m.pending, id)
		cancelled = append(cancelled, op)
	}
	m.mu.Unlock()
	for _, op := range cancelled {
		if op.cancel != nil {
			op.cancel()
		}
	}
	m.workers.Wait()
}
