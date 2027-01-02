package nativeframe

import (
	"context"
	"maps"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ServiceSurface is a window that implements one or more desktop services.
type ServiceSurface interface {
	DesktopServices() DesktopServices
}

// DesktopServices performs admitted device requests on the window thread.
// A nil handler means the window cannot perform that operation.
type DesktopServices struct {
	ReadClipboard func() nativeui.ServiceResult
	// ReadClipboardAsync reads clipboard text and answers once on the controller's thread.
	ReadClipboardAsync  func(ctx context.Context, answer func(nativeui.ServiceResult))
	WriteClipboard      func(text string) bool
	WriteClipboardAsync func(ctx context.Context, text string, answer func(nativeui.ServiceResult))
	ReadClipboardImage  func() nativeui.ServiceResult
	// ReadClipboardImageAsync reads a bounded PNG image and answers once on the controller's thread.
	ReadClipboardImageAsync func(ctx context.Context, answer func(nativeui.ServiceResult))
	WriteClipboardImage     func(image sharing.ClipboardImage) nativeui.ServiceResult
	ReadClipboardFiles      func() nativeui.ServiceResult
	WriteClipboardFiles     func(documents []files.Document) nativeui.ServiceResult
	OpenURL                 func(url string) bool
	// OpenURLAsync hands off a validated URL and answers once on the controller's thread.
	OpenURLAsync func(ctx context.Context, url string, answer func(nativeui.ServiceResult))
	// CancelPending cancels the active window-owned operation and settles it once.
	CancelPending func()
	// ShareText answers on the controller's thread. Completed means the system
	// received the content for its chooser.
	ShareText func(title, text string, answer func(nativeui.EffectStatus))
	// PrintPDF answers on the controller's thread. Completed means the OS
	// accepted submission of the job.
	PrintPDF func(nativeui.PrintRequest, func(nativeui.EffectStatus))
	// RecognizeText works off the window thread and answers on it.
	RecognizeText func(context.Context, ocr.Request, func(ocr.Result, error))
	// SpeakText works off the window thread and answers on it.
	SpeakText func(context.Context, speech.Request, func(nativeui.ServiceResult))
	// ShareFiles handles requests that include documents, with the same answer contract.
	ShareFiles func(request sharing.Request, answer func(nativeui.EffectStatus))
	// ShareStreamFiles stages private snapshot handles off the window thread and
	// hands them to the OS share chooser. It observes ctx cancellation and answers
	// once on the controller's thread.
	ShareStreamFiles func(ctx context.Context, request sharing.Request, answer func(nativeui.EffectStatus))
	// KeepAwake enables or clears the window thread's continuous keep-awake request.
	KeepAwake func(enabled bool) bool
	// ReadDeviceInfo, ReadDeviceBattery and ReadDeviceLocale read on-demand snapshots.
	ReadDeviceInfo    func() nativeui.ServiceResult
	ReadDeviceBattery func() nativeui.ServiceResult
	ReadDeviceLocale  func() nativeui.ServiceResult
	// NetworkStatus takes a network snapshot off the window thread and
	// answers once on the controller's thread.
	NetworkStatus func(answer func(network.Result, error))
	// MediaControls publishes Now Playing state and observes OS transport commands.
	MediaControls MediaControlsService
}

func (services DesktopServices) advertiseClipboard(add func(nativeui.Capability, string)) {
	if services.ReadClipboard != nil || services.ReadClipboardAsync != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardRead)
	}
	if services.WriteClipboard != nil || services.WriteClipboardAsync != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardWrite)
	}
	if services.ReadClipboardImage != nil || services.ReadClipboardImageAsync != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardReadImage)
	}
	if services.WriteClipboardImage != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardWriteImage)
	}
	if services.ReadClipboardFiles != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardReadFiles)
	}
	if services.WriteClipboardFiles != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardWriteFiles)
	}
}

func (services DesktopServices) advertise(hello *nativeui.Hello) {
	add := func(capability nativeui.Capability, operation string) {
		if hello.Operations == nil {
			hello.Operations = make(map[nativeui.Capability][]string)
		}
		if hello.Capabilities == nil {
			hello.Capabilities = make(map[nativeui.Capability]nativeui.Support)
		}
		hello.Capabilities[capability] = nativeui.SupportAvailable
		hello.Operations[capability] = append(hello.Operations[capability], operation)
	}
	services.advertiseClipboard(add)
	if services.OpenURL != nil || services.OpenURLAsync != nil {
		add(nativeui.CapabilityOpenURL, links.OpenOperation)
	}
	if services.ShareText != nil {
		add(nativeui.CapabilitySharing, sharing.ShareText)
	}
	if services.ShareFiles != nil {
		add(nativeui.CapabilitySharing, sharing.ShareFiles)
	}
	if services.ShareStreamFiles != nil && (hello.Renderer == "win32" || hello.Renderer == "gpu") {
		add(nativeui.CapabilitySharing, sharing.ShareStreamFiles)
	}
	if services.RecognizeText != nil && (hello.Renderer == "gpu" || hello.Renderer == "win32") {
		add(nativeui.CapabilityOCR, ocr.Recognize)
	}
	if services.SpeakText != nil && (hello.Renderer == "win32" || hello.Renderer == "gpu") {
		add(nativeui.CapabilityTextToSpeech, string(speech.Speak))
	}
	if services.PrintPDF != nil {
		add(nativeui.CapabilityPrint, nativeui.PrintPDFOperation)
	}
	if services.KeepAwake != nil {
		add(nativeui.CapabilityKeepAwake, keepawake.Set)
	}
	if services.ReadDeviceInfo != nil {
		add(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadInfo))
	}
	if services.ReadDeviceBattery != nil {
		add(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadBattery))
	}
	if services.ReadDeviceLocale != nil {
		add(nativeui.CapabilityDeviceInfo, string(deviceinfo.ReadLocale))
	}
	if services.NetworkStatus != nil {
		add(nativeui.CapabilityNetwork, network.Status)
	}
	if services.MediaControls != nil && (hello.Renderer == "win32" || hello.Renderer == "gpu") {
		add(nativeui.CapabilityMediaControls, string(mediacontrols.Publish))
		add(nativeui.CapabilityMediaControls, string(mediacontrols.Clear))
		add(nativeui.CapabilityMediaControls, mediacontrols.ObserveControls)
	}
}

// runsAsync reports whether the handler uses the operation's context.
func (services DesktopServices) runsAsync(request nativeui.ServiceRequest) bool {
	switch {
	case request.OpenURL != nil:
		return services.OpenURLAsync != nil
	case request.Clipboard != nil:
		switch request.Clipboard.Operation {
		case sharing.ClipboardRead:
			return services.ReadClipboardAsync != nil
		case sharing.ClipboardReadImage:
			return services.ReadClipboardImageAsync != nil
		case "", sharing.ClipboardWrite:
			return services.WriteClipboardAsync != nil
		}
	}
	return false
}

func (services DesktopServices) perform(request nativeui.ServiceRequest, answer func(nativeui.ServiceResult)) {
	services.performContext(context.Background(), request, answer)
}

func (services DesktopServices) performContext(ctx context.Context, request nativeui.ServiceRequest, answer func(nativeui.ServiceResult)) {
	if err := request.Validate(); err != nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The device service request is invalid."})
		return
	}
	switch {
	case request.Print != nil:
		if services.PrintPDF == nil {
			answer(printResult(nativeui.EffectUnsupported))
			return
		}
		services.PrintPDF(*request.Print, func(status nativeui.EffectStatus) { answer(printResult(status)) })
	case request.DeviceInfo != nil:
		answer(services.deviceInfo(*request.DeviceInfo))
	case request.Clipboard != nil:
		services.performClipboard(ctx, *request.Clipboard, answer)
	case request.Share != nil:
		share := request.Share
		withFiles := len(share.Files) != 0
		settle := func(status nativeui.EffectStatus) { answer(shareResult(status, withFiles)) }
		switch {
		case withFiles && services.ShareFiles != nil:
			services.ShareFiles(*share, settle)
		case withFiles:
			answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "This window cannot share attachments."})
		case services.ShareText == nil:
			settle(nativeui.EffectUnsupported)
		default:
			services.ShareText(share.Title, share.Text, settle)
		}
	case request.OpenURL != nil && services.OpenURLAsync != nil:
		services.OpenURLAsync(ctx, request.OpenURL.URL, func(outcome nativeui.ServiceResult) {
			answer(openURLResult(outcome))
		})
	case request.OpenURL != nil && services.OpenURL != nil:
		if !services.OpenURL(request.OpenURL.URL) {
			answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."})
			return
		}
		answer(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."})
	case request.Network != nil:
		services.networkStatus(*request.Network, answer)
	default:
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: unsupportedEffect(nativeui.Result{Service: &request})})
	}
}

func printResult(status nativeui.EffectStatus) nativeui.ServiceResult {
	switch status {
	case nativeui.EffectCompleted:
		return nativeui.ServiceResult{Status: status, Message: "Print job submitted."}
	case nativeui.EffectCancelled:
		return nativeui.ServiceResult{Status: status, Message: "Printing cancelled."}
	case nativeui.EffectUnsupported:
		return nativeui.ServiceResult{Status: status, Message: "PDF printing is unavailable in this window."}
	default:
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not confirm print submission."}
	}
}

func (services DesktopServices) performClipboard(ctx context.Context, request sharing.Clipboard, answer func(nativeui.ServiceResult)) {
	switch request.Operation {
	case sharing.ClipboardRead:
		if services.ReadClipboardAsync != nil {
			services.ReadClipboardAsync(ctx, func(outcome nativeui.ServiceResult) {
				answer(clipboardReadResult(request, outcome, "The clipboard returned invalid text."))
			})
			return
		}
	case sharing.ClipboardReadImage:
		if services.ReadClipboardImageAsync != nil {
			services.ReadClipboardImageAsync(ctx, func(outcome nativeui.ServiceResult) {
				answer(clipboardReadResult(request, outcome, "The clipboard returned an invalid PNG image."))
			})
			return
		}
	case "", sharing.ClipboardWrite:
		if services.WriteClipboardAsync != nil {
			services.WriteClipboardAsync(ctx, request.Text, func(outcome nativeui.ServiceResult) {
				outcome.Clipboard = nil
				answer(outcome)
			})
			return
		}
	}
	answer(services.clipboard(request))
}

func (services DesktopServices) clipboard(request sharing.Clipboard) nativeui.ServiceResult {
	switch request.Operation {
	case sharing.ClipboardRead:
		if services.ReadClipboard != nil {
			return clipboardReadResult(request, services.ReadClipboard(), "The clipboard returned invalid text.")
		}
	case sharing.ClipboardReadImage:
		if services.ReadClipboardImage != nil {
			return clipboardReadResult(request, services.ReadClipboardImage(), "The clipboard returned an invalid PNG image.")
		}
	case sharing.ClipboardWriteImage:
		if services.WriteClipboardImage != nil {
			outcome := services.WriteClipboardImage(*request.Image)
			outcome.Clipboard = nil
			return outcome
		}
	case sharing.ClipboardReadFiles:
		if services.ReadClipboardFiles != nil {
			return clipboardReadResult(request, services.ReadClipboardFiles(), "The clipboard returned invalid files.")
		}
	case sharing.ClipboardWriteFiles:
		if services.WriteClipboardFiles != nil {
			outcome := services.WriteClipboardFiles(request.Files)
			outcome.Clipboard = nil
			return outcome
		}
	case "", sharing.ClipboardWrite:
		if services.WriteClipboard != nil {
			if !services.WriteClipboard(request.Text) {
				return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not write to the clipboard."}
			}
			message := "Copied to the clipboard."
			if request.Text == "" {
				message = "Clipboard cleared."
			}
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message}
		}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "This window does not support the requested clipboard operation."}
}

func clipboardReadResult(request sharing.Clipboard, outcome nativeui.ServiceResult, invalid string) nativeui.ServiceResult {
	if outcome.Status != nativeui.EffectCompleted {
		outcome.Clipboard = nil
	} else if outcome.Clipboard == nil || request.Accept(*outcome.Clipboard) != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: invalid}
	}
	return outcome
}

func openURLResult(outcome nativeui.ServiceResult) nativeui.ServiceResult {
	switch outcome.Status {
	case nativeui.EffectCompleted:
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: firstNonEmpty(outcome.Message, "Link handed to the system.")}
	case nativeui.EffectCancelled:
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: firstNonEmpty(outcome.Message, "Opening the link was cancelled.")}
	case nativeui.EffectUnsupported:
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: firstNonEmpty(outcome.Message, "Opening external links is unavailable in this window.")}
	case nativeui.EffectDenied:
		return nativeui.ServiceResult{Status: nativeui.EffectDenied, Message: firstNonEmpty(outcome.Message, "Opening external links was denied.")}
	default:
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: firstNonEmpty(outcome.Message, "Could not hand off the link.")}
	}
}

func (services DesktopServices) deviceInfo(request deviceinfo.Request) nativeui.ServiceResult {
	var read func() nativeui.ServiceResult
	switch request.Operation {
	case deviceinfo.ReadInfo:
		read = services.ReadDeviceInfo
	case deviceinfo.ReadBattery:
		read = services.ReadDeviceBattery
	case deviceinfo.ReadLocale:
		read = services.ReadDeviceLocale
	}
	if read == nil {
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "This window does not support the requested device snapshot."}
	}
	outcome := read()
	if outcome.Status != nativeui.EffectCompleted {
		outcome.DeviceInfo = nil
		return outcome
	}
	if outcome.DeviceInfo == nil || request.Accept(*outcome.DeviceInfo) != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The device returned an invalid snapshot."}
	}
	return outcome
}

func shareResult(status nativeui.EffectStatus, withFiles bool) nativeui.ServiceResult {
	switch status {
	case nativeui.EffectCompleted:
		if withFiles {
			return nativeui.ServiceResult{Status: status, Message: "Files handed to the share chooser. Delivery is unconfirmed."}
		}
		return nativeui.ServiceResult{Status: status, Message: "Text handed to the share chooser. Delivery is unconfirmed."}
	case nativeui.EffectCancelled:
		return nativeui.ServiceResult{Status: status, Message: "Sharing cancelled."}
	case nativeui.EffectUnsupported:
		return nativeui.ServiceResult{Status: status, Message: "The share chooser is unavailable."}
	default:
		if withFiles {
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand files to the share chooser."}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand text to the share chooser."}
	}
}

const serviceUnconfirmed = "The app could not confirm the service result."

func (c *Controller) cancelService() {
	if c.serviceCancel != nil {
		c.serviceCancel()
		c.serviceCancel = nil
		c.serviceAsync = false
	}
	c.serviceOwner = nil
}

func (c *Controller) service(s *session, values map[string]string, id string, service nativeui.ServiceRequest) {
	if s.services[id] {
		c.servicePending = false
		c.report(s, &nativeui.ActionError{Code: "conflict", Message: serviceUnconfirmed})
		return
	}
	if s.services == nil {
		s.services = make(map[string]bool)
	}
	s.services[id] = true
	c.cancelService()
	serviceCtx, cancel := context.WithCancel(context.Background())
	c.serviceCancel = cancel
	c.serviceAsync = c.services.runsAsync(service)
	c.serviceOwner = s
	c.filePending, c.servicePending = false, true
	c.busy = true
	answered := false
	claimAnswer := func() bool {
		if answered {
			return false
		}
		answered = true
		if c.serviceOwner == s {
			c.cancelService()
		} else {
			cancel()
		}
		if c.shutdown {
			c.servicePending = false
			return false
		}
		if s.closed {
			c.servicePending = false
			c.finish("")
			return false
		}
		return true
	}
	answer := func(outcome nativeui.ServiceResult) {
		if !claimAnswer() {
			return
		}
		c.settleService(s, values, id, outcome, service.Print != nil)
	}
	if c.closeAfterService != nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "The window is closing."})
		return
	}
	if service.OCR != nil {
		c.recognizeText(s, id, answer)
		return
	}
	if service.Share != nil && len(service.Share.StreamFiles) != 0 {
		c.shareStreamFiles(s, id, *service.Share, answer)
		return
	}
	if service.KeepAwake != nil {
		if err := service.Validate(); err != nil {
			answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The device service request is invalid."})
			return
		}
		c.performKeepAwake(s, *service.KeepAwake, answer)
		return
	}
	if service.MediaControls != nil {
		if err := service.Validate(); err != nil {
			answer(nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The device service request is invalid."})
			return
		}
		c.performMediaControls(*service.MediaControls, answer)
		return
	}
	if service.Speech != nil {
		c.speakText(s, id, *service.Speech, func(outcome nativeui.ServiceResult, stale bool) {
			if !claimAnswer() {
				return
			}
			if stale {
				c.settleStaleService(s, values, id, outcome)
				return
			}
			c.settleService(s, values, id, outcome, false)
		})
		return
	}
	c.services.performContext(serviceCtx, service, answer)
}

func (c *Controller) settleStaleService(s *session, values map[string]string, id string, outcome nativeui.ServiceResult) {
	s.stopCheckpoint()
	submitted := maps.Clone(values)
	if s.isForm() {
		maps.Copy(submitted, s.values)
	}
	c.sendStaleServiceResult(s, values, submitted, id, outcome, true)
}

func (c *Controller) sendStaleServiceResult(s *session, admitted, submitted map[string]string, id string, outcome nativeui.ServiceResult, allowFallback bool) {
	request := requestID()
	c.send(s, "service-result", func(command *nativeui.Command) {
		command.RequestID, command.ServiceID, command.ServiceResult, command.Values = request, id, &outcome, submitted
	}, func(reply nativeui.Reply, err error) {
		if s.closed {
			c.servicePending = false
			c.finish(c.status)
			return
		}
		if allowFallback && err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code == "validation" && s.isForm() {
			c.sendStaleServiceResult(s, admitted, maps.Clone(admitted), id, outcome, false)
			return
		}
		if err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code != "pending" {
			c.servicePending = false
			c.finish(c.status)
			return
		}
		c.send(s, "complete", func(command *nativeui.Command) { command.RequestID = request }, func(nativeui.Reply, error) {
			c.filePending, c.servicePending = false, false
			c.finish(c.status)
		})
	})
}

func (c *Controller) settleService(s *session, values map[string]string, id string, outcome nativeui.ServiceResult, keepScreen bool) {
	s.stopCheckpoint()
	submitted := maps.Clone(values)
	if s.isForm() {
		maps.Copy(submitted, s.values)
	}
	sent := s.revision
	closing := c.closeAfterService != nil
	request := requestID()
	c.send(s, "service-result", func(command *nativeui.Command) {
		command.RequestID, command.ServiceID, command.ServiceResult, command.Values = request, id, &outcome, submitted
		command.ServiceClosing = closing
	}, func(reply nativeui.Reply, err error) {
		if s.closed {
			c.servicePending = false
			c.finish("")
			return
		}
		if err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code != "pending" {
			if !closing && s.isForm() && reply.Error.Code == "validation" && len(reply.Error.Fields) != 0 {
				// Go rejected the editor values before running the continuation.
				// Keep the OS outcome and retry after an edit or on close.
				retry := func() { c.settleService(s, values, id, outcome, keepScreen) }
				if s.revision != sent || c.closeAfterService != nil {
					retry()
					return
				}
				s.retryService = retry
				s.errors = reply.Error.Fields
				c.notify(s, reply.Error.Message)
				return
			}
			c.servicePending = false
			c.report(s, reply.Error)
			return
		}
		// Read completion even if the result acknowledgement was lost.
		c.complete(request, "", s, 1, submitted, outcome.Message, nil, keepScreen)
	})
}
