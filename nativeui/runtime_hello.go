package nativeui

import (
	"maps"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/device/audio"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/location"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

func (runtime *Runtime) hello(command Command, reply Reply) Reply {
	if command.Hello == nil {
		reply.Error = commandFailure("protocol", "A renderer advertisement is required.")
		return reply
	}
	hello := *command.Hello
	if required := runtime.options.RequiredRenderer; required != "" && hello.Renderer != required {
		reply.Error = commandFailure("unsupported", "This renderer is unavailable on this connection.")
		return reply
	}
	if len(hello.Components) > maxHelloCapabilities {
		reply.Error = commandFailure("protocol", "Too many renderer component adapters.")
		return reply
	}
	if len(hello.Components) != 0 {
		hello.Capabilities = make(map[Capability]Support, len(hello.Capabilities))
		maps.Copy(hello.Capabilities, command.Hello.Capabilities)
		for _, definition := range runtime.app.extensions.Definitions() {
			manifest := definition.Manifest
			if manifest.EffectiveKind() == extension.ComponentKind && slices.Contains(hello.Components, manifest.Name) {
				hello.Capabilities[Capability(manifest.Name)] = SupportAvailable
			}
		}
	}
	contract, err := negotiate(hello, func(capability Capability) bool {
		return knownCapability(capability) || runtime.app.extensions.Allows(string(capability))
	})
	if err != nil {
		reply.Error = commandFailure("protocol", err.Error())
		return reply
	}
	if runtime.options.Drafts == nil {
		contract.Capabilities[CapabilityDrafts] = SupportUnavailable
		delete(contract.Operations, CapabilityDrafts)
	}
	var viewport Viewport
	if hello.Viewport != nil {
		if !supportsViewport(contract) {
			reply.Error = commandFailure("protocol", "A viewport requires the viewport/v1 capability.")
			return reply
		}
		normalized, err := NormalizeViewport(*hello.Viewport)
		if err != nil {
			reply.Error = commandFailure("protocol", err.Error())
			return reply
		}
		viewport = normalized
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	runtime.expire()
	if len(runtime.connections) >= runtime.options.MaxSessions {
		reply.Error = commandFailure("busy", "Too many active renderer connections. Close an unused app window.")
		return reply
	}
	reply.Connection = runtimeID()
	reply.DraftNumbers = contract.Capabilities[CapabilityNumberField] == SupportAvailable
	reply.AppEvents = runtime.options.Events.attach(reply.Connection, contract)
	applyRendererPolicy(&contract, &reply)
	negotiated := contract.clone()
	reply.Contract = &negotiated
	reply.RecoverableCloseDiscard = true
	reply.RetainingOpen = contract.OperationSupport(CapabilityNavigation, "deferred-open") == SupportAvailable
	runtime.connections[reply.Connection] = runtimeConnection{contract: contract, used: runtime.options.Now(), viewport: viewport}
	if !viewport.IsZero() {
		runtime.options.Events.publishViewport(viewport)
	}
	return reply
}

// applyRendererPolicy narrows the private negotiated copy after event
// attachment. Derive subscriptions from the operations that survived.
func applyRendererPolicy(contract *Contract, reply *Reply) {
	android := contract.Renderer == "android"
	mobile := android || contract.Renderer == "uikit"
	mediaControlsRenderer := android || contract.Renderer == "win32" || contract.Renderer == "gpu"
	notificationExtras := mobile
	androidOrWebView := android || contract.Renderer == "webview"
	localeRead := androidOrWebView || contract.Renderer == "win32" || contract.Renderer == "gpu"
	streamShare := android || contract.Renderer == "win32" || contract.Renderer == "gpu"
	if !streamShare {
		contract.dropOperations(CapabilitySharing, func(op string) bool { return op == sharing.ShareStreamFiles })
	}
	contract.dropOperations(CapabilityNotifications, func(op string) bool {
		return op == notifications.InlineReply && (!notificationExtras || !reply.AppEvents || contract.Capabilities[CapabilityNotificationActions] != SupportAvailable) ||
			op == notifications.BadgeCount && !notificationExtras ||
			op == notifications.RichAttachment && !notificationExtras
	})
	if !reply.AppEvents || !android {
		contract.dropOperations(CapabilityDeviceInfo, func(operation string) bool {
			return operation == deviceinfo.ObserveBattery || operation == deviceinfo.ObserveThermal ||
				operation == deviceinfo.ObserveLocale ||
				(!androidOrWebView && operation == string(deviceinfo.ReadThermal)) ||
				(!localeRead && operation == string(deviceinfo.ReadLocale))
		})
		if contract.dropOperations(CapabilityAudio, func(operation string) bool {
			return operation == audio.ObserveRoute || operation == audio.ObserveInterruptions ||
				(!mobile && operation == audio.SelectRoute)
		}) && contract.Capabilities[CapabilityAudio] == SupportAvailable {
			contract.Capabilities[CapabilityAudio] = SupportUnavailable
		}
		contract.dropOperations(CapabilityLocation, func(operation string) bool {
			return operation == string(location.ObserveGeofences) ||
				operation == string(location.ObserveBackground) ||
				(!android && (operation == string(location.RegisterGeofence) ||
					operation == string(location.RemoveGeofence) ||
					operation == string(location.ListGeofences) ||
					operation == string(location.AuthorizeBackground) ||
					operation == string(location.StartBackground) ||
					operation == string(location.StopBackground)))
		})
		if !reply.AppEvents || !mobile {
			stripMotionCapability(contract)
		}
	}
	contract.dropOperations(CapabilityMediaControls, func(operation string) bool {
		if !mediaControlsRenderer {
			return true
		}
		return operation == mediacontrols.ObserveControls && !reply.AppEvents
	})
	reply.ThermalEvents = reply.AppEvents && android &&
		contract.OperationSupport(CapabilityDeviceInfo, deviceinfo.ObserveThermal) == SupportAvailable
	reply.AudioEvents = reply.AppEvents && android &&
		(contract.OperationSupport(CapabilityAudio, audio.ObserveRoute) == SupportAvailable ||
			contract.OperationSupport(CapabilityAudio, audio.ObserveInterruptions) == SupportAvailable)
	reply.GeofenceEvents = reply.AppEvents && android &&
		contract.OperationSupport(CapabilityLocation, string(location.ObserveGeofences)) == SupportAvailable
	reply.BackgroundLocationEvents = reply.AppEvents && android &&
		contract.OperationSupport(CapabilityLocation, string(location.ObserveBackground)) == SupportAvailable
	reply.MediaControlEvents = reply.AppEvents && mediaControlsRenderer &&
		contract.OperationSupport(CapabilityMediaControls, mediacontrols.ObserveControls) == SupportAvailable
	reply.MediaControlsUpdates = reply.MediaControlEvents &&
		contract.OperationSupport(CapabilityMediaControls, string(mediacontrols.Publish)) == SupportAvailable &&
		contract.OperationSupport(CapabilityMediaControls, string(mediacontrols.Clear)) == SupportAvailable
}

func stripMotionCapability(contract *Contract) {
	delete(contract.Operations, CapabilityMotion)
	if contract.Capabilities[CapabilityMotion] == SupportAvailable || contract.Capabilities[CapabilityMotion] == SupportFallback {
		contract.Capabilities[CapabilityMotion] = SupportUnavailable
	}
}

// dropOperations reports whether the last advertised operation was removed.
// A capability advertised without an operation list is left untouched.
func (contract *Contract) dropOperations(capability Capability, drop func(string) bool) bool {
	ops := contract.Operations[capability]
	if len(ops) == 0 {
		return false
	}
	ops = slices.DeleteFunc(ops, drop)
	if len(ops) == 0 {
		delete(contract.Operations, capability)
		return true
	}
	contract.Operations[capability] = ops
	return false
}
