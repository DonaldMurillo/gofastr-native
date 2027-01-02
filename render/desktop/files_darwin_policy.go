package desktop

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
)

type macFilePanelMode uint8

const (
	macFileOpenSingle macFilePanelMode = iota + 1
	macFileOpenMultiple
	macFileOpenFolder
	macFileSave
)

type macFilePanelSpec struct {
	mode        macFilePanelMode
	title       string
	defaultName string
	extensions  []string
}

type macFilePanelFunc func(macFilePanelSpec) ([]string, nativeui.EffectStatus)

func buildMacFilePanelSpec(request nativeui.FileRequest) (macFilePanelSpec, nativeui.EffectStatus) {
	switch {
	case request.Pick != nil:
		if request.Pick.Validate() != nil {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:       macFileOpenSingle,
			title:      request.Pick.Title,
			extensions: macPickExtensions(request.Pick.Extensions),
		}, nativeui.EffectCompleted
	case request.StreamPick != nil:
		if request.StreamPick.Validate() != nil {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:       macFileOpenSingle,
			title:      request.StreamPick.Title,
			extensions: macPickExtensions(request.StreamPick.Extensions),
		}, nativeui.EffectCompleted
	case request.MultiPick != nil:
		if request.MultiPick.Validate() != nil {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:       macFileOpenMultiple,
			title:      request.MultiPick.Title,
			extensions: macPickExtensions(request.MultiPick.Extensions),
		}, nativeui.EffectCompleted
	case request.FolderPick != nil:
		if request.FolderPick.Validate() != nil {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:  macFileOpenFolder,
			title: request.FolderPick.Title,
		}, nativeui.EffectCompleted
	case request.Export != nil:
		if request.Export.Validate() != nil {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:        macFileSave,
			title:       "Save file",
			defaultName: request.Export.Name,
			extensions:  macSaveExtension(request.Export.Name),
		}, nativeui.EffectCompleted
	case request.StreamExport != nil:
		if !validMacSaveName(request.StreamExport.Name) {
			return macFilePanelSpec{}, nativeui.EffectFailed
		}
		return macFilePanelSpec{
			mode:        macFileSave,
			title:       "Save file",
			defaultName: request.StreamExport.Name,
			extensions:  macSaveExtension(request.StreamExport.Name),
		}, nativeui.EffectCompleted
	default:
		return macFilePanelSpec{}, nativeui.EffectUnsupported
	}
}

func macPickExtensions(suffixes []string) []string {
	if len(suffixes) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(suffixes))
	out := make([]string, 0, len(suffixes))
	for _, suffix := range suffixes {
		ext := strings.ToLower(strings.TrimPrefix(suffix, "."))
		if ext == "" {
			continue
		}
		if _, dup := seen[ext]; dup {
			continue
		}
		seen[ext] = struct{}{}
		out = append(out, ext)
	}
	return out
}

func macSaveExtension(name string) []string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if ext == "" || strings.ContainsAny(ext, "/\\ ") {
		return nil
	}
	return []string{ext}
}

// macFileChooser adapts native macOS file panels to the portable fileDialogs
// contract, enforcing window lifecycle cancellation and single active
// multi-import ticket ownership.
type macFileChooser struct {
	ctx       context.Context
	cancel    context.CancelFunc
	openPanel macFilePanelFunc

	mu          sync.Mutex
	closed      bool
	multiTicket string
}

func newMacFileChooser(ctx context.Context, openPanel macFilePanelFunc) *macFileChooser {
	if ctx == nil {
		ctx = context.Background()
	}
	child, cancel := context.WithCancel(ctx)
	return &macFileChooser{
		ctx:       child,
		cancel:    cancel,
		openPanel: openPanel,
	}
}

func (c *macFileChooser) dialogs() fileDialogs {
	if c == nil || c.openPanel == nil {
		return fileDialogs{}
	}
	return fileDialogs{
		choose:         c.choose,
		chooseStream:   c.chooseStream,
		chooseMultiple: c.chooseMultiple,
		transferFolder: winhost.TransferPortalFolderImport,
		close:          c.close,
	}
}

func (c *macFileChooser) isClosed() bool {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	return closed || c.ctx.Err() != nil
}

func (c *macFileChooser) close() {
	c.mu.Lock()
	c.closed = true
	ticket := c.multiTicket
	c.multiTicket = ""
	c.mu.Unlock()
	c.cancel()
	if ticket != "" {
		filebridge.Release(ticket)
	}
}

func (c *macFileChooser) trackMultiTicket(id string) bool {
	c.mu.Lock()
	if c.closed || c.ctx.Err() != nil || filebridge.Check(id) != nil {
		c.mu.Unlock()
		return false
	}
	previous := c.multiTicket
	c.multiTicket = id
	c.mu.Unlock()
	if previous != "" && previous != id {
		filebridge.Release(previous)
	}
	return true
}

func (c *macFileChooser) choose(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if c.isClosed() {
		return "", nativeui.EffectCancelled
	}
	spec, status := buildMacFilePanelSpec(request)
	if status != nativeui.EffectCompleted {
		return "", status
	}
	paths, status := c.openPanel(spec)
	if c.isClosed() {
		return "", nativeui.EffectCancelled
	}
	if status != nativeui.EffectCompleted {
		return "", status
	}
	if len(paths) != 1 || !isValidMacSelectedPath(paths[0]) {
		return "", nativeui.EffectFailed
	}
	return paths[0], nativeui.EffectCompleted
}

func (c *macFileChooser) chooseStream(id string, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
	if filebridge.Check(id) != nil {
		return "", nativeui.EffectCancelled
	}
	path, status := c.choose(request)
	if filebridge.Check(id) != nil {
		return "", nativeui.EffectCancelled
	}
	return path, status
}

func (c *macFileChooser) chooseMultiple(id string, request nativeui.FileRequest) ([]string, nativeui.EffectStatus) {
	if request.MultiPick == nil {
		return nil, nativeui.EffectUnsupported
	}
	spec, status := buildMacFilePanelSpec(request)
	if status != nativeui.EffectCompleted {
		return nil, status
	}
	if !c.trackMultiTicket(id) {
		return nil, nativeui.EffectCancelled
	}
	paths, status := c.openPanel(spec)
	if c.isClosed() || filebridge.Check(id) != nil {
		return nil, nativeui.EffectCancelled
	}
	if status != nativeui.EffectCompleted {
		return nil, status
	}
	if len(paths) == 0 || len(paths) > request.MultiPick.MaxFiles {
		return nil, nativeui.EffectFailed
	}
	for _, p := range paths {
		if !isValidMacSelectedPath(p) {
			return nil, nativeui.EffectFailed
		}
	}
	return paths, nativeui.EffectCompleted
}

func isValidMacSelectedPath(path string) bool {
	return path != "" && strings.HasPrefix(path, "/") && !strings.ContainsRune(path, 0)
}

func validMacSaveName(name string) bool {
	if name == "" || len(name) > 200 || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `/\`) && strings.IndexFunc(name, unicode.IsControl) < 0
}
