package ios

import (
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/capture"
)

// Check the UIKit capture wiring on hosts without an iOS SDK.
func TestCaptureUIKitPrivacyAndLifecycle(t *testing.T) {
	assets := capture.Definition().Assets
	component := readSource(t, assets, "GofastrCapture.swift")
	requireTokens(t, component, "capture lost a privacy or lifecycle guard",
		`#selector(background(_:)), name: UIScene.didEnterBackgroundNotification`,
		`func background(_ note: Notification) {
        if note.object as? UIWindowScene === surface.window?.windowScene { run?.stop(.interrupted) }`,
		`if surface.window == nil { run.stop(.interrupted) }`,
		`NotificationCenter.default.removeObserver(self)
        run?.stop(.interrupted)`,
		`let scene = surface.window?.windowScene, scene.activationState == .foregroundActive,
              bridge.pending(session.id) else { return }`,
		`run.authorize()`,
		`guard scene?.activationState == .foregroundActive, authorizing else { return }`,
		`if self.request.config.audio == true && self.capabilities.audio {
                self.permission(.audio)`,
		`guard request.config.location == true && capabilities.location else { start(); return }`,
		`let video = bridge != nil && hasPurpose("NSCameraUsageDescription", bundle)`,
		`back: video && camera(.back) != nil, front: video && camera(.front) != nil`,
		`var awaitingSystemPermission: Bool { lifecycle.phase == .authorizing }`,
	)

	requireTokens(t, readSource(t, assets, "GofastrCaptureRecorder.swift"), "recorder lost a capture or cleanup guard",
		`if firstPTS == nil {
            guard bridge.pending(request.id) else { requestEnd(.requested); return }
            do {
                try startWriter(sample, at: pts)`,
		`} else if IOSCaptureLimits.reached(elapsed: now - readyAt, written: bytes) {
            requestEnd(.limit)`,
		`self.videoOutput.setSampleBufferDelegate(nil, queue: nil)
            self.audioOutput.setSampleBufferDelegate(nil, queue: nil)
            if self.captureSession.isRunning { self.captureSession.stopRunning() }`,
		`let keep = self.writer?.status == .completed && bytes > 0 && bytes <= IOSCaptureLimits.bytes`,
		`Self.queue.asyncAfter(deadline: .now() + IOSCaptureLimits.finishTimeout) { [weak self] in
                self?.finalize(keep: false, outcome: .storage)`,
		`if !keep {
            if writer?.status == .writing { writer?.cancelWriting() }
            if let file { try? FileManager.default.removeItem(at: file) }`,
	)
	requireTokens(t, readSource(t, assets, "GofastrCaptureState.swift"), "capture limits changed",
		`static let duration: TimeInterval = 10 * 60`,
		`static let bytes: Int64 = 256 * 1024 * 1024`,
	)
}

func TestCaptureUIKitRendererWiring(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "host lost capture permission or capability wiring",
		`forName: UIApplication.willResignActiveNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend(preservePermissionPrompts: true)`,
		`forName: UIApplication.didEnterBackgroundNotification, object: nil, queue: .main) { [weak self] _ in
            self?.suspend()`,
		`public func suspend() {
        suspend(preservePermissionPrompts: false)`,
		`retainedScreens.forEach { $0.suspendReads(preservePermissionPrompts: preservePermissionPrompts) }`,
		`if preservePermissionPrompts { componentViews?.suspendForPermissionPrompts() }
        else { componentViews?.dispose() }`,
		`var operations = MobileComponentExtensions.operations()`,
		`let negotiation = MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
		`command(["kind": "hello", "hello": negotiation.helloPayload])`,
	)
	if strings.Count(native, "suspend(preservePermissionPrompts: true)") != 1 {
		t.Error("only willResignActive should suspend while retaining permission prompts")
	}
	requireTokens(t, readSource(t, Sources, "GofastrComponentExtensions.swift"), "suspend must dispose components outside permission prompts",
		`func suspendForPermissionPrompts() {
        active = false
        reconciler.dispose(where: { !$0.awaitingSystemPermission })`,
	)
}
