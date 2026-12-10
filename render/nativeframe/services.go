package nativeframe

import (
	"maps"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ServiceSurface is a window that implements one or more desktop services.
type ServiceSurface interface {
	DesktopServices() DesktopServices
}

// DesktopServices performs explicit clipboard operations and hands web URLs to
// the system. A nil handler means the window cannot perform that operation.
// The controller calls a handler on the window thread after validating the
// admitted request. Clipboard reads return the observed outcome.
type DesktopServices struct {
	ReadClipboard  func() nativeui.ServiceResult
	WriteClipboard func(text string) bool
	OpenURL        func(url string) bool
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
	if services.ReadClipboard != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardRead)
	}
	if services.WriteClipboard != nil {
		add(nativeui.CapabilityClipboard, sharing.ClipboardWrite)
	}
	if services.OpenURL != nil {
		add(nativeui.CapabilityOpenURL, links.OpenOperation)
	}
}

func (services DesktopServices) perform(request nativeui.ServiceRequest) nativeui.ServiceResult {
	if err := request.Validate(); err != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The device service request is invalid."}
	}
	switch {
	case request.Clipboard != nil && request.Clipboard.Operation == sharing.ClipboardRead:
		if services.ReadClipboard != nil {
			outcome := services.ReadClipboard()
			if outcome.Status == nativeui.EffectCompleted && (outcome.Clipboard == nil || outcome.Clipboard.Validate() != nil) {
				return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The clipboard returned invalid text."}
			}
			if outcome.Status != nativeui.EffectCompleted {
				outcome.Clipboard = nil
			}
			return outcome
		}
	case request.Clipboard != nil && services.WriteClipboard != nil:
		text := request.Clipboard.Text
		if !services.WriteClipboard(text) {
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not write to the clipboard."}
		}
		message := "Copied to the clipboard."
		if text == "" {
			message = "Clipboard cleared."
		}
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message}
	case request.OpenURL != nil && services.OpenURL != nil:
		if !services.OpenURL(request.OpenURL.URL) {
			return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not hand off the link."}
		}
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Link handed to the system."}
	}
	return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: unsupportedEffect(nativeui.Result{Service: &request})}
}

const serviceUnconfirmed = "The app could not confirm the service result."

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
	c.filePending, c.servicePending = false, true
	c.busy = true
	c.settleService(s, values, id, c.services.perform(service))
}

func (c *Controller) settleService(s *session, values map[string]string, id string, outcome nativeui.ServiceResult) {
	s.stopCheckpoint()
	submitted := maps.Clone(values)
	if s.isForm() {
		maps.Copy(submitted, s.values)
	}
	sent := s.revision
	request := requestID()
	c.send(s, "service-result", func(command *nativeui.Command) {
		command.RequestID, command.ServiceID, command.ServiceResult, command.Values = request, id, &outcome, submitted
	}, func(reply nativeui.Reply, err error) {
		if s.closed {
			return
		}
		if err == nil && reply.Error != nil && reply.Response == nil && reply.Error.Code != "pending" {
			if s.isForm() && reply.Error.Code == "validation" && len(reply.Error.Fields) != 0 {
				// Go rejected the editor values before running the continuation.
				// Keep the OS outcome and retry settlement after the next edit.
				retry := func() { c.settleService(s, values, id, outcome) }
				if s.revision != sent {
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
		c.complete(request, s, 1, submitted, outcome.Message)
	})
}
