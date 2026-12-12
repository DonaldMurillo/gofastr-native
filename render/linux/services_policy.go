package linux

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const xdgOpenTimeout = 10 * time.Second

var (
	errClipboardOwnerUnavailable = errors.New("The app window is unavailable for clipboard access.")
	errClipboardNoText           = errors.New("The clipboard contains no text.")
	errClipboardReadFailed       = errors.New("Could not read text from the clipboard.")
)

// clipboardReadInput holds the observed outcome of a GTK clipboard text read.
type clipboardReadInput struct {
	text      string
	hasText   bool
	tooLong   bool
	cancelled bool
	err       error
}

// uriLaunchInput holds the observed outcome of a GtkUriLauncher call.
type uriLaunchInput struct {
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
	hasURILauncher() bool
	startURILaunch(owner uintptr, uri string, done func(uriLaunchInput)) (cancel func(), err error)
	runXDGOpen(ctx context.Context, target string) nativeui.ServiceResult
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

type pendingServiceOp struct {
	id            uint64
	owner         uintptr
	cancel        func()
	answer        func(nativeui.ServiceResult)
	cancelOutcome nativeui.ServiceResult
}

// serviceManager coordinates clipboard and external URL services, enforcing
// validation, owner checks, single settlement, and cancellation on close.
type serviceManager struct {
	backend linuxServiceBackend

	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]*pendingServiceOp
	closed  bool

	workers sync.WaitGroup
}

func newServiceManager(backend linuxServiceBackend) *serviceManager {
	return &serviceManager{
		backend: backend,
		pending: map[uint64]*pendingServiceOp{},
	}
}

// desktopServices exposes the GTK renderer's supported desktop services:
// clipboard/v1 (read, write) and open-url/v1 (open).
func (m *serviceManager) desktopServices() nativeframe.DesktopServices {
	services := nativeframe.DesktopServices{
		WriteClipboard: m.writeClipboard,
		OpenURLAsync:   m.openURL,
		CancelPending:  func() { m.cancelOwner(m.backend.owner()) },
	}
	if m.backend.hasBoundedClipboardRead() {
		services.ReadClipboardAsync = m.readClipboard
	}
	return services
}

func (m *serviceManager) hasPending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.pending) != 0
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

func (m *serviceManager) readClipboard(_ context.Context, answer func(nativeui.ServiceResult)) {
	if m.isClosed() {
		answer(clipboardReadOutcome(clipboardReadInput{err: errClipboardOwnerUnavailable}))
		return
	}
	owner := m.backend.owner()
	if owner == 0 {
		answer(clipboardReadOutcome(clipboardReadInput{err: errClipboardOwnerUnavailable}))
		return
	}
	cancelOutcome := nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Clipboard read was cancelled."}
	op, ok := m.addPending(owner, answer, cancelOutcome)
	if !ok {
		answer(clipboardReadOutcome(clipboardReadInput{err: errClipboardOwnerUnavailable}))
		return
	}
	cancel, err := m.backend.startClipboardRead(owner, func(input clipboardReadInput) {
		m.finish(op.id, clipboardReadOutcome(input))
	})
	if err != nil {
		m.finish(op.id, clipboardReadOutcome(clipboardReadInput{err: err}))
		return
	}
	m.setCancel(op.id, cancel)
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
