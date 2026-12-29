package nativeframe

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Start runs the app's Start in dataDir, connects to the runtime and
// opens the root route.
func (c *Controller) Start(dataDir string) {
	c.begin("Starting…")
	c.run(func() func() {
		// If Start panics, Stop can release resources acquired before the panic.
		c.appStarted = true
		if err := c.app.Start(dataDir); err != nil {
			c.appStarted = false
			return func() { c.startFailed("The app could not start: " + err.Error()) }
		}
		root := c.app.Root()
		return func() { c.hello(root, c.startFailed, func() {}) }
	})
}

// Connect opens route using an already started app. The controller owns its
// renderer connection. The caller owns the app lifecycle. Call Start or
// Connect once per controller.
func (c *Controller) Connect(route string, ready func(error)) {
	c.begin("Opening…")
	c.hello(route, func(message string) {
		c.finish("")
		ready(errors.New(message))
	}, func() { ready(nil) })
}

func (c *Controller) hello(root string, failed func(string), ready func()) {
	hello := &nativeui.Hello{Minimum: nativeui.ProtocolVersion, Maximum: nativeui.ProtocolVersion, Renderer: c.renderer.Name, Capabilities: maps.Clone(c.renderer.Capabilities)}
	if c.renderer.MediaComponent != "" {
		hello.Components = []string{c.renderer.MediaComponent}
	}
	if _, ok := c.surface.(StreamFileSurface); ok && hello.Capabilities[nativeui.CapabilityFiles] == nativeui.SupportAvailable {
		hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation}}
		if c.renderer.FileDrop {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileDropOperation)
		}
		if c.renderer.MultiFilePick {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileMultiImportOperation)
		}
		if c.renderer.FolderPick {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileFolderImportOperation)
		}
		if c.renderer.Bookmarks {
			hello.Operations[nativeui.CapabilityFiles] = append(hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation)
		}
	}
	if surface, ok := c.surface.(ServiceSurface); ok {
		c.services = surface.DesktopServices()
		c.services.advertise(hello)
		c.renderer.Capabilities = maps.Clone(hello.Capabilities)
	}
	c.sendHello(hello, root, failed, ready)
}

// legacyDowngradableCapabilities are additive capabilities that an
// older Go runtime may reject during hello negotiation.
var legacyDowngradableCapabilities = []nativeui.Capability{
	nativeui.CapabilityNumberField,
	nativeui.CapabilitySecureTextField,
	nativeui.CapabilitySlider,
	nativeui.CapabilityProgress,
	nativeui.CapabilityTable,
	nativeui.CapabilityGrid,
	nativeui.CapabilityRichText,
	nativeui.CapabilitySectionedList,
	nativeui.CapabilityListReorder,
	nativeui.CapabilitySecondaryWindows,
	nativeui.CapabilityMediaControls,
	nativeui.CapabilityView,
	nativeui.CapabilityViewPatch,
	nativeui.CapabilityViewport,
}

func omitLegacyCapability(hello *nativeui.Hello, reply nativeui.Reply) bool {
	if reply.Error == nil || reply.Error.Code != "protocol" {
		return false
	}
	for _, capability := range legacyDowngradableCapabilities {
		if _, advertised := hello.Capabilities[capability]; !advertised {
			continue
		}
		if reply.Error.Message == fmt.Sprintf("nativeui: invalid capability %q", capability) {
			delete(hello.Capabilities, capability)
			delete(hello.Operations, capability)
			return true
		}
	}
	return false
}

func omitLegacyOperation(hello *nativeui.Hello, reply nativeui.Reply) bool {
	if reply.Error == nil || reply.Error.Code != "protocol" {
		return false
	}
	if ops := hello.Operations[nativeui.CapabilitySharing]; slices.Contains(ops, sharing.ShareStreamFiles) {
		switch reply.Error.Message {
		case fmt.Sprintf("nativeui: invalid operation %q for capability %q", sharing.ShareStreamFiles, nativeui.CapabilitySharing),
			fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilitySharing):
			filtered := slices.DeleteFunc(slices.Clone(ops), func(op string) bool { return op == sharing.ShareStreamFiles })
			if len(filtered) == 0 {
				delete(hello.Operations, nativeui.CapabilitySharing)
			} else {
				hello.Operations[nativeui.CapabilitySharing] = filtered
			}
			return true
		}
	}
	if ops := hello.Operations[nativeui.CapabilityMediaControls]; len(ops) > 0 {
		for _, op := range ops {
			if reply.Error.Message == fmt.Sprintf("nativeui: invalid operation %q for capability %q", op, nativeui.CapabilityMediaControls) {
				delete(hello.Capabilities, nativeui.CapabilityMediaControls)
				delete(hello.Operations, nativeui.CapabilityMediaControls)
				return true
			}
		}
		if reply.Error.Message == fmt.Sprintf("nativeui: invalid operations for capability %q", nativeui.CapabilityMediaControls) ||
			reply.Error.Message == fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilityMediaControls) {
			delete(hello.Capabilities, nativeui.CapabilityMediaControls)
			delete(hello.Operations, nativeui.CapabilityMediaControls)
			return true
		}
	}
	ops := hello.Operations[nativeui.CapabilityFiles]
	if !slices.Contains(ops, nativeui.FileBookmarkOperation) {
		return false
	}
	switch reply.Error.Message {
	case fmt.Sprintf("nativeui: invalid operation for capability %q", nativeui.CapabilityFiles),
		"nativeui: document bookmarks require streamed files":
		filtered := make([]string, 0, len(ops)-1)
		for _, op := range ops {
			if op != nativeui.FileBookmarkOperation {
				filtered = append(filtered, op)
			}
		}
		if len(filtered) == 0 {
			delete(hello.Operations, nativeui.CapabilityFiles)
		} else {
			hello.Operations[nativeui.CapabilityFiles] = filtered
		}
		return true
	}
	return false
}

func (c *Controller) sendHello(hello *nativeui.Hello, root string, failed func(string), ready func()) {
	attempt := *hello
	attempt.Capabilities = maps.Clone(hello.Capabilities)
	if len(hello.Operations) > 0 {
		attempt.Operations = maps.Clone(hello.Operations)
		for capability, operations := range hello.Operations {
			attempt.Operations[capability] = slices.Clone(operations)
		}
	}
	// Older runtimes must be able to decode hello before negotiating viewport/v1.
	c.command(nativeui.Command{Kind: "hello", Hello: &attempt}, func(reply nativeui.Reply, err error) {
		// Retry only a decoding rejection. A lost or malformed reply can
		// follow a successful hello.
		if len(hello.Operations) > 0 && err != nil && err.Error() == "nativeui: invalid command" {
			hello.Operations = nil
			c.renderer.Bookmarks = false
			c.sendHello(hello, root, failed, ready)
			return
		}
		if err == nil && omitLegacyCapability(hello, reply) {
			c.renderer.Capabilities = maps.Clone(hello.Capabilities)
			c.sendHello(hello, root, failed, ready)
			return
		}
		if err == nil && omitLegacyOperation(hello, reply) {
			if _, ok := hello.Operations[nativeui.CapabilityFiles]; !ok || !slices.Contains(hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation) {
				c.renderer.Bookmarks = false
			}
			c.renderer.Capabilities = maps.Clone(hello.Capabilities)
			c.sendHello(hello, root, failed, ready)
			return
		}
		if message := replyFailure(reply, err, "The app did not accept this window."); message != "" {
			failed(message)
			return
		}
		c.renderer.Capabilities = maps.Clone(hello.Capabilities)
		c.connection = reply.Connection
		if reply.Contract == nil || reply.Contract.Capabilities[nativeui.CapabilityViewport] != nativeui.SupportAvailable {
			delete(c.renderer.Capabilities, nativeui.CapabilityViewport)
		}
		c.fileDrop = c.renderer.FileDrop && reply.Contract != nil &&
			reply.Contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDropOperation) == nativeui.SupportAvailable
		c.mediaControlEvents = reply.MediaControlEvents && c.services.MediaControls != nil
		c.mediaControlsUpdates = reply.MediaControlsUpdates && c.services.MediaControls != nil
		if c.mediaControlEvents {
			c.startMediaControls()
		}
		c.open(root, nil, func(s *session) {
			c.started = true
			c.stack = []*session{s}
			c.finish("")
			ready()
		}, func(message string) { failed("The first screen could not be shown: " + message) })
	})
}

func (c *Controller) startFailed(message string) {
	c.busy, c.status = false, ""
	c.failed = message
	c.changed()
	c.surface.Alert(message)
}

// Started reports whether the first screen is showing.
func (c *Controller) Started() bool { return c.started }

// Shutdown drains commands and releases a secondary-window renderer's
// connection. Only a controller that started the app runs Stop. Call it
// after Close lets the window go.
func (c *Controller) Shutdown() error {
	c.ReleaseKeepAwake()
	if c.shutdown {
		return nil
	}
	c.shutdown = true
	c.stopViewport()
	c.cancelService()
	if c.ocr != nil {
		c.closeSession(c.ocr.owner)
	}
	if c.streamShare != nil {
		c.closeSession(c.streamShare.owner)
	}
	if c.speech != nil {
		c.closeSession(c.speech.owner)
	}
	for _, s := range c.stack {
		s.stopCheckpoint()
		s.secure = nil
	}
	// A watch can wait for seconds; stopping it ends it in the runtime.
	c.stopLive()
	c.stopMediaControls()
	if c.cancelSearch != nil {
		c.cancelSearch()
		c.cancelSearch = nil
	}
	c.calls.Wait()
	var err error
	if c.connected != "" && c.renderer.Capabilities[nativeui.CapabilitySecondaryWindows] == nativeui.SupportAvailable {
		reply, callErr := call(c.app, nativeui.Command{Version: nativeui.ProtocolVersion, Kind: "disconnect", Connection: c.connected})
		if message := replyFailure(reply, callErr, "Couldn't release the window's screens."); message != "" {
			err = errors.New(message)
		}
	}
	c.stack, c.waiting, c.closeAfterService, c.fileClose = nil, nil, nil, nil
	if c.appStarted {
		err = errors.Join(err, c.app.Stop())
	}
	return err
}
