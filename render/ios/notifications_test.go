package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func makeIOSNotificationPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(0x20 + x*17), G: uint8(0x60 + y*19), B: 0xaa, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeIOSNotificationJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: 0xaa, G: uint8(0x40 + x*13), B: uint8(0x20 + y*15), A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makePNGChunk(chunkType string, payload []byte) []byte {
	var buf bytes.Buffer
	var lenBytes [4]byte
	binary.BigEndian.PutUint32(lenBytes[:], uint32(len(payload)))
	buf.Write(lenBytes[:])
	buf.WriteString(chunkType)
	buf.Write(payload)
	crc := crc32.ChecksumIEEE(append([]byte(chunkType), payload...))
	var crcBytes [4]byte
	binary.BigEndian.PutUint32(crcBytes[:], crc)
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func makePNGHeaderOnly(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8
	ihdr[9] = 2
	buf.Write(makePNGChunk("IHDR", ihdr[:]))
	return buf.Bytes()
}

func makePNGWithCorruptIDAT(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write(makePNGHeaderOnly(width, height))
	buf.Write(makePNGChunk("IDAT", []byte{0x78, 0x9c, 0xff, 0xff, 0x00, 0x01}))
	buf.Write(makePNGChunk("IEND", nil))
	return buf.Bytes()
}

func makeJPEGBomb(width, height uint16) []byte {
	var buf bytes.Buffer
	// SOI
	buf.Write([]byte{0xff, 0xd8})
	// SOF0 (baseline DCT): length=11, precision=8, height, width, 1 component
	buf.Write([]byte{0xff, 0xc0, 0x00, 0x0b, 0x08})
	var dims [4]byte
	binary.BigEndian.PutUint16(dims[0:2], height)
	binary.BigEndian.PutUint16(dims[2:4], width)
	buf.Write(dims[:])
	buf.Write([]byte{0x01, 0x01, 0x11, 0x00})
	// SOS + minimal entropy bytes + EOI
	buf.Write([]byte{0xff, 0xda, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3f, 0x00, 0x00, 0xff, 0xd9})
	return buf.Bytes()
}

func TestUIKitNotificationReplyDelivery(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount, notifications.RichAttachment}
	wantDecl := `operations["notifications/v1"] = ["` + strings.Join(ops, `", "`) + `"]`
	if !strings.Contains(native, wantDecl) {
		t.Fatalf("UIKit notification operations declaration missing %s", wantDecl)
	}
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, nativeCaps, ok := strings.Cut(runner, "static func nativeCapabilities()")
	if !ok {
		t.Fatal("missing nativeCapabilities() in GofastrServiceRunner.swift")
	}
	nativeCaps, _, _ = strings.Cut(nativeCaps, "private static var speechCapabilities")
	if !strings.Contains(nativeCaps, `"notification-actions/v1": "available"`) {
		t.Fatal("UIKit nativeCapabilities() must advertise notification-actions/v1")
	}
	_, sharedCaps, ok := strings.Cut(runner, "public static func capabilities()")
	if !ok {
		t.Fatal("missing capabilities() in GofastrServiceRunner.swift")
	}
	sharedCaps, _, _ = strings.Cut(sharedCaps, "public func perform(")
	if strings.Contains(sharedCaps, `"notification-actions/v1"`) {
		t.Fatal("shared WebView capabilities() must not advertise notification-actions/v1")
	}

	app, err := nativeui.New("/messages", nativeui.Route{Path: "/messages", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Messages"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var events nativeui.AppEvents
	defer events.Close()
	ch, cancel := events.SubscribeNotificationReplies()
	defer cancel()
	var traces []nativeui.TraceEvent
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: &events, Observer: func(e nativeui.TraceEvent) { traces = append(traces, e) }})
	if err != nil {
		t.Fatal(err)
	}
	hello := nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityEditor:              nativeui.SupportAvailable,
			nativeui.CapabilityNavigation:          nativeui.SupportAvailable,
			nativeui.CapabilityNotifications:       nativeui.SupportAvailable,
			nativeui.CapabilityNotificationActions: nativeui.SupportAvailable,
			nativeui.CapabilityLifecycle:           nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops},
	}
	connect := func() nativeui.Reply {
		r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		return r
	}
	connected := connect()
	for _, op := range ops {
		if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, op) != nativeui.SupportAvailable {
			t.Fatalf("missing UIKit operation %s", op)
		}
	}
	send := func(event notifications.Reply, ok bool) {
		data, err := json.Marshal(nativeui.Command{Version: 1, Kind: "notification-reply", Connection: connected.Connection, NotificationReply: &event})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := runtime.HandleJSON(ctx, string(data))
		if err != nil || (reply.Error == nil) != ok {
			t.Fatalf("delivery ok=%t: %v, %v", ok, reply.Error, err)
		}
		out, _ := json.Marshal(reply)
		if strings.Contains(string(out), "private") {
			t.Fatal("reply text echoed")
		}
		select {
		case got := <-ch:
			if !ok || got != event {
				t.Fatalf("unexpected reply %+v", got)
			}
		default:
			if ok {
				t.Fatal("missing reply")
			}
		}
	}
	// Cold delivery before lifecycle foreground.
	event := notifications.Reply{Identifier: "messages:1", ActionID: "reply", Route: "/messages", Text: "private cold"}
	send(event, true)
	// Warm delivery after lifecycle foreground.
	if r := runtime.Handle(ctx, nativeui.Command{Version: 1, Kind: "lifecycle", Connection: connected.Connection, Lifecycle: nativeui.Foreground}); r.Error != nil {
		t.Fatal(r.Error)
	}
	event.Text = "private warm"
	send(event, true)
	bad := event
	bad.Text = strings.Repeat("x", notifications.MaxReplyBytes+1)
	send(bad, false)
	bad = event
	bad.Text = "   "
	send(bad, false)
	bad = event
	bad.Route = "/missing"
	send(bad, false)
	if _, err := runtime.HandleJSON(ctx, `{"version":1,"kind":"notification-reply","notificationReply":{"extras":"private"}}`); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("accepted or disclosed raw extras")
	}
	// Downgraded hello without inline-reply refuses delivery while keeping badge-count and attachment.
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.BadgeCount, notifications.RichAttachment}}
	connected = connect()
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply) != nativeui.SupportUnavailable {
		t.Fatal("inline-reply remained available after downgrade")
	}
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.BadgeCount) != nativeui.SupportAvailable {
		t.Fatal("badge-count lost on selective inline-reply downgrade")
	}
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.RichAttachment) != nativeui.SupportAvailable {
		t.Fatal("attachment lost on selective inline-reply downgrade")
	}
	send(event, false)
	// Downgraded hello without attachment keeps inline-reply and badge-count.
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount}}
	connected = connect()
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.RichAttachment) != nativeui.SupportUnavailable {
		t.Fatal("attachment remained available after downgrade")
	}
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply) != nativeui.SupportAvailable ||
		connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.BadgeCount) != nativeui.SupportAvailable {
		t.Fatal("inline-reply or badge-count lost on selective attachment downgrade")
	}
	// Without AppEvents owner, Go strips inline-reply while keeping badge-count and attachment.
	noEventsRuntime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops}
	noEventsReply := noEventsRuntime.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
	if noEventsReply.Error != nil {
		t.Fatal(noEventsReply.Error)
	}
	if noEventsReply.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply) != nativeui.SupportUnavailable {
		t.Fatal("inline-reply must require AppEvents")
	}
	if noEventsReply.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.BadgeCount) != nativeui.SupportAvailable {
		t.Fatal("badge-count must remain available without AppEvents")
	}
	if noEventsReply.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.RichAttachment) != nativeui.SupportAvailable {
		t.Fatal("attachment must remain available without AppEvents")
	}
	log, _ := json.Marshal(traces)
	if strings.Contains(string(log), "private") {
		t.Fatal("reply leaked to observer")
	}
}

func TestUIKitNotificationsSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := filepath.Join(dir, "fixture.json")
	replyOutPath := filepath.Join(dir, "reply.json")
	zero := 0
	seven := 7
	pngBytes := makeIOSNotificationPNG(t, 12, 8)
	jpegBytes := makeIOSNotificationJPEG(t, 14, 10)
	corruptJPEG := append([]byte(nil), jpegBytes...)
	if len(corruptJPEG) > 32 {
		// Corrupt entropy bytes while preserving SOI, SOF, SOS, and EOI markers.
		for i := len(corruptJPEG) - 20; i < len(corruptJPEG)-4; i++ {
			corruptJPEG[i] = 0x55
		}
	}
	truncatedJPEG := append([]byte(nil), jpegBytes[:len(jpegBytes)/2]...)
	oversizedPNG := make([]byte, notifications.MaxAttachmentBytes+1)
	copy(oversizedPNG, pngBytes)
	fixture := map[string]any{
		"withActionsAndBadge": nativeui.ServiceRequest{
			ID: "reminder-reply",
			Notification: &notifications.Request{
				Operation:  notifications.Schedule,
				Identifier: "messages:42",
				Title:      "New message",
				Body:       "Can you review this?",
				Route:      "/messages/42",
				Date:       "2030-05-15",
				Time:       "09:30",
				BadgeCount: &seven,
				Actions: []notifications.Action{
					{ID: "open", Label: "Open", Route: "/messages/42"},
					{ID: "reply", Label: "Reply", Route: "/messages/42?from=reply", Reply: &notifications.ReplyInput{Placeholder: "Write a reply", MaxBytes: 24}},
				},
			},
		},
		"badgeZero": nativeui.ServiceRequest{
			ID: "reminder-clear-badge",
			Notification: &notifications.Request{
				Operation:  notifications.Schedule,
				Identifier: "messages:43",
				Title:      "Cleared",
				Route:      "/messages/43",
				Date:       "2030-05-15",
				Time:       "10:00",
				BadgeCount: &zero,
			},
		},
		"plain": nativeui.ServiceRequest{
			ID: "reminder-plain",
			Notification: &notifications.Request{
				Operation:  notifications.Schedule,
				Identifier: "messages:44",
				Title:      "Plain",
				Route:      "/messages/44",
				Date:       "2030-05-15",
				Time:       "11:00",
			},
		},
		"withPNGAttachment": nativeui.ServiceRequest{
			ID: "reminder-png",
			Notification: &notifications.Request{
				Operation:  notifications.Schedule,
				Identifier: "photos:1",
				Title:      "Photo ready",
				Body:       "Tap to inspect",
				Route:      "/photos/1",
				Date:       "2030-05-15",
				Time:       "12:00",
				Attachment: &notifications.Attachment{
					MediaType: "image/png",
					Data:      pngBytes,
					AltText:   "Private receipt thumbnail",
				},
			},
		},
		"withJPEGAttachment": nativeui.ServiceRequest{
			ID: "reminder-jpeg",
			Notification: &notifications.Request{
				Operation:  notifications.Schedule,
				Identifier: "photos:2",
				Title:      "Scan ready",
				Body:       "Check document",
				Route:      "/photos/2",
				Date:       "2030-05-15",
				Time:       "12:15",
				Attachment: &notifications.Attachment{
					MediaType: "image/jpeg",
					Data:      jpegBytes,
				},
			},
		},
		"pngBase64":            base64.StdEncoding.EncodeToString(pngBytes),
		"jpegBase64":           base64.StdEncoding.EncodeToString(jpegBytes),
		"truncatedPNGBase64":   base64.StdEncoding.EncodeToString(makePNGHeaderOnly(8, 8)),
		"corruptIDATPNGBase64": base64.StdEncoding.EncodeToString(makePNGWithCorruptIDAT(8, 8)),
		"bombPNGWidthBase64":   base64.StdEncoding.EncodeToString(makePNGHeaderOnly(notifications.MaxAttachmentDimension+1, 1)),
		"bombPNGHeightBase64":  base64.StdEncoding.EncodeToString(makePNGHeaderOnly(1, notifications.MaxAttachmentDimension+1)),
		"bombPNGPixelsBase64":  base64.StdEncoding.EncodeToString(makePNGHeaderOnly(4096, 4096)),
		"truncatedJPEGBase64":  base64.StdEncoding.EncodeToString(truncatedJPEG),
		"corruptJPEGBase64":    base64.StdEncoding.EncodeToString(corruptJPEG),
		"bombJPEGWidthBase64":  base64.StdEncoding.EncodeToString(makeJPEGBomb(notifications.MaxAttachmentDimension+1, 1)),
		"bombJPEGHeightBase64": base64.StdEncoding.EncodeToString(makeJPEGBomb(1, notifications.MaxAttachmentDimension+1)),
		"oversizedPNGBase64":   base64.StdEncoding.EncodeToString(oversizedPNG),
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixturePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, dir, "ios-notifications-checks", "import Foundation\nimport UniformTypeIdentifiers\nimport UserNotifications\n"+draftDTOs(t)+iosNotificationSwiftChecks,
		"iOS notification Swift checks do not compile", "iOS notification actions, inline reply, badge count, attachment, or hello downgrade regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{fixturePath, dir, replyOutPath})
	replyBytes, err := os.ReadFile(replyOutPath)
	if err != nil {
		t.Fatal(err)
	}
	var got notifications.Reply
	if err := json.Unmarshal(replyBytes, &got); err != nil {
		t.Fatalf("Swift reply JSON did not decode into notifications.Reply: %v (%s)", err, replyBytes)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Swift reply failed Go validation: %v (%+v)", err, got)
	}
	if got.Identifier != "messages:42" || got.ActionID != "reply" || got.Route != "/messages/42?from=reply" || got.Text != "Looks good!" {
		t.Fatalf("unexpected Swift reply payload: %+v", got)
	}
}

func TestUIKitNotificationRunnerDeallocRollback(t *testing.T) {
	runUIKitCatalystChecks(t, iosNotificationRunnerDeallocChecks)
}

const iosNotificationRunnerDeallocChecks = `
import UIKit
import UserNotifications

final class DeallocFakeCenter: MobileNotificationCenter {
    private let lock = NSLock()
    var requestedIncludeBadge: [Bool] = []
    var categories: Set<UNNotificationCategory> = []
    var pendingRequests: [String: UNNotificationRequest] = [:]
    var removedPending: [[String]] = []
    var removedDelivered: [[String]] = []
    var onAdd: ((UNNotificationRequest, @escaping (Error?) -> Void) -> Void)?

    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        lock.lock()
        requestedIncludeBadge.append(includeBadge)
        lock.unlock()
        completion(true, nil)
    }

    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) {
        completion(MobileNotificationSettings(authorizationStatus: .authorized, badgeSetting: .enabled))
    }

    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        lock.lock()
        let ids = Array(pendingRequests.keys)
        lock.unlock()
        completion(ids)
    }

    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        lock.lock()
        let snapshot = categories
        lock.unlock()
        completion(snapshot)
    }

    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        lock.lock()
        self.categories = categories
        lock.unlock()
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        lock.lock()
        let hook = onAdd
        lock.unlock()
        let finish: (Error?) -> Void = { err in
            if err == nil {
                self.lock.lock()
                self.pendingRequests[request.identifier] = request
                self.lock.unlock()
            }
            completion(err)
        }
        if let hook {
            hook(request, finish)
        } else {
            finish(nil)
        }
    }

    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedPending.append(identifiers)
        for id in identifiers { pendingRequests.removeValue(forKey: id) }
        lock.unlock()
    }

    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedDelivered.append(identifiers)
        lock.unlock()
    }

    func hasRemovedPending(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return removedPending.contains { $0.contains(identifier) }
    }

    func hasRemovedDelivered(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return removedDelivered.contains { $0.contains(identifier) }
    }

    func hasPending(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return pendingRequests[identifier] != nil
    }

    func hasCategory(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return categories.contains { $0.identifier == identifier }
    }

    func lastRequestedBadge() -> Bool? {
        lock.lock()
        defer { lock.unlock() }
        return requestedIncludeBadge.last
    }
}

@main
enum IOSNotificationRunnerDeallocChecks {
    static func check(_ condition: Bool, _ message: String = "", line: Int = #line) {
        precondition(condition, "UIKit runner notification check failed at line \(line): \(message)")
    }

    static func pumpUntil(_ condition: () -> Bool, timeout: TimeInterval = 5, line: Int = #line) {
        let deadline = Date().addingTimeInterval(timeout)
        while !condition() && Date() < deadline {
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
        }
        precondition(condition(), "Timed out waiting for condition at line \(line)")
    }

    static func main() throws {
        let workDir = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-dealloc-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: workDir) }
        let store = MobileNotificationReplyStore(directory: workDir)
        let center = DeallocFakeCenter()
        let hostCat = UNNotificationCategory(identifier: "host.keep", actions: [], intentIdentifiers: [], options: [])
        center.categories = [hostCat]

        var tokenCounter = 0
        let tokenLock = NSLock()
        let coordinator = MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
            tokenLock.lock()
            defer { tokenLock.unlock() }
            tokenCounter += 1
            return "dealloc-tok-\(tokenCounter)"
        })
        let presenter = UIViewController()

        // 1. Direct GofastrServiceRunner: cancel() + immediate deallocation before center.add completes.
        let scheduleJSON1 = #"{"id":"s1","notification":{"operation":"schedule","identifier":"dealloc:1","title":"Reminder","body":"Body","route":"/messages/1","date":"2035-06-15","time":"10:30","actions":[{"id":"reply","label":"Reply","route":"/messages/1","reply":{"placeholder":"Write"}}]}}"#
        var pausedAdd1: ((Error?) -> Void)?
        var capturedReq1: UNNotificationRequest?
        let hookLock = NSLock()
        center.onAdd = { req, finish in
            hookLock.lock()
            capturedReq1 = req
            pausedAdd1 = finish
            hookLock.unlock()
        }
        weak var weakRunner1: GofastrServiceRunner?
        do {
            var runner: GofastrServiceRunner? = GofastrServiceRunner(
                presenter: presenter,
                openRoute: { _ in false },
                nativeServices: true,
                notificationCoordinator: coordinator
            )
            weakRunner1 = runner
            runner!.perform(requestJSON: scheduleJSON1) { _ in }
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAdd1 != nil
            }
            runner!.cancel()
            runner = nil
        }
        check(weakRunner1 == nil, "GofastrServiceRunner must be deallocated before center.add completes")

        hookLock.lock()
        let resumeAdd1 = pausedAdd1
        let req1 = capturedReq1
        pausedAdd1 = nil
        hookLock.unlock()
        resumeAdd1?(nil)

        let claimsURL = workDir.appendingPathComponent("claims.json")
        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:1"),
                  center.hasRemovedDelivered("gofastr.notification.dealloc:1"),
                  !center.hasCategory("gofastr.notification.category.dealloc:1") else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:1") && !raw.contains("dealloc-tok-1")
        }
        check(!center.hasPending("gofastr.notification.dealloc:1"), "leaked pending notification after runner dealloc")
        check(!center.hasCategory("gofastr.notification.category.dealloc:1"), "leaked category after runner dealloc")
        check(center.hasCategory("host.keep"), "host category lost during runner dealloc rollback")
        let claimsAfter1 = try String(contentsOf: claimsURL, encoding: .utf8)
        check(!claimsAfter1.contains("dealloc:1") && !claimsAfter1.contains("dealloc-tok-1"), "leaked token in claims.json: \(claimsAfter1)")
        var replayOutcome1: MobileNotificationActionOutcome?
        coordinator.handleLocalResponse(
            remote: false,
            requestIdentifier: req1!.identifier,
            deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_800),
            actionIdentifier: "gofastr.notification.action.reply",
            userText: "Should be stale",
            userInfo: req1!.content.userInfo
        ) { replayOutcome1 = $0 }
        pumpUntil { replayOutcome1 != nil }
        check(replayOutcome1 == .staleOrDuplicate, "token from deallocated runner must not be claimable")

        // 2. MobileServiceTask.finish path (matching MobileForegroundCoordinator.finish dropping the only reference).
        var pausedAdd2: ((Error?) -> Void)?
        var capturedReq2: UNNotificationRequest?
        center.onAdd = { req, finish in
            hookLock.lock()
            capturedReq2 = req
            pausedAdd2 = finish
            hookLock.unlock()
        }
        let serviceReq2 = try JSONDecoder().decode(
            MobileServiceRequest.self,
            from: Data(#"{"id":"s2","notification":{"operation":"schedule","identifier":"dealloc:2","title":"Task Reminder","body":"Body","route":"/messages/2","date":"2035-06-15","time":"11:30","actions":[{"id":"reply","label":"Reply","route":"/messages/2","reply":{"placeholder":"Write"}}]}}"#.utf8)
        )
        weak var weakTask2: MobileServiceTask?
        weak var weakRunner2: GofastrServiceRunner?
        do {
            let runner2 = GofastrServiceRunner(
                presenter: presenter,
                openRoute: { _ in false },
                nativeServices: true,
                notificationCoordinator: coordinator
            )
            weakRunner2 = runner2
            var task: MobileServiceTask? = MobileServiceTask(
                serviceReq2,
                identifier: "fg-2",
                source: presenter,
                focus: MobileForegroundFocus(presenter),
                queue: DispatchQueue(label: "test.service-wire"),
                runner: runner2,
                respond: { _ in }
            )
            weakTask2 = task
            task!.show()
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAdd2 != nil
            }
            task!.finish(restoreFocus: false) {
                task = nil
            }
        }
        check(weakTask2 == nil && weakRunner2 == nil, "MobileServiceTask and GofastrServiceRunner must be deallocated before center.add completes")

        hookLock.lock()
        let resumeAdd2 = pausedAdd2
        let req2 = capturedReq2
        pausedAdd2 = nil
        hookLock.unlock()
        resumeAdd2?(nil)

        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:2"),
                  center.hasRemovedDelivered("gofastr.notification.dealloc:2"),
                  !center.hasCategory("gofastr.notification.category.dealloc:2") else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:2") && !raw.contains("dealloc-tok-2")
        }
        check(!center.hasPending("gofastr.notification.dealloc:2"), "leaked pending notification after MobileServiceTask.finish dealloc")
        check(!center.hasCategory("gofastr.notification.category.dealloc:2"), "leaked category after MobileServiceTask.finish dealloc")
        let claimsAfter2 = try String(contentsOf: claimsURL, encoding: .utf8)
        check(!claimsAfter2.contains("dealloc:2") && !claimsAfter2.contains("dealloc-tok-2"), "leaked token in claims.json after task finish: \(claimsAfter2)")
        var replayOutcome2: MobileNotificationActionOutcome?
        coordinator.handleLocalResponse(
            remote: false,
            requestIdentifier: req2!.identifier,
            deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_801),
            actionIdentifier: "gofastr.notification.action.reply",
            userText: "Should be stale",
            userInfo: req2!.content.userInfo
        ) { replayOutcome2 = $0 }
        pumpUntil { replayOutcome2 != nil }
        check(replayOutcome2 == .staleOrDuplicate)

        // 3. UIKit vs WebView badge authorization wiring in GofastrServiceRunner.
        center.onAdd = nil
        let plainJSON = #"{"id":"s3","notification":{"operation":"schedule","identifier":"plain:1","title":"Plain","route":"/messages/3","date":"2035-06-15","time":"12:30"}}"#
        let uikitRunner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, notificationCoordinator: coordinator)
        var uikitResult: String?
        uikitRunner.perform(requestJSON: plainJSON) { uikitResult = $0 }
        pumpUntil { uikitResult != nil }
        check(center.lastRequestedBadge() == true, "UIKit runner must request .badge even on a plain reminder")

        let webviewRunner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: false, notificationCoordinator: coordinator)
        var webviewResult: String?
        webviewRunner.perform(requestJSON: plainJSON) { webviewResult = $0 }
        pumpUntil { webviewResult != nil }
        check(center.lastRequestedBadge() == false, "WebView runner must not request .badge on a plain reminder")

        // 4. WebView runner (nativeServices: false) refuses reminder attachments as unsupported BEFORE staging or prompting.
        let validPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
        let attachmentJSON = #"{"id":"s4","notification":{"operation":"schedule","identifier":"att:1","title":"Photo","body":"Preview","route":"/photos/1","date":"2035-06-15","time":"13:00","attachment":{"mediaType":"image/png","data":""# + validPNGBase64 + #"","altText":"Tiny pixel"}}}"#
        let invalidAttachmentJSON = #"{"id":"s4b","notification":{"operation":"schedule","identifier":"att:bad","title":"Photo","body":"Preview","route":"/photos/1","date":"2035-06-15","time":"13:00","attachment":{"mediaType":"image/png","data":"not-base64"}}}"#
        let attachmentsDir = workDir.appendingPathComponent("attachments", isDirectory: true)
        let badgeCallsBeforeWebView = center.requestedIncludeBadge.count
        var webviewAttResult: String?
        webviewRunner.perform(requestJSON: attachmentJSON) { webviewAttResult = $0 }
        pumpUntil { webviewAttResult != nil }
        let decodedWebViewAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(webviewAttResult!.utf8))
        check(decodedWebViewAtt.status == "unsupported", "WebView must reject notification attachment as unsupported, got \(decodedWebViewAtt.status)")
        check(center.requestedIncludeBadge.count == badgeCallsBeforeWebView, "WebView attachment refusal must not prompt for authorization")
        check(!FileManager.default.fileExists(atPath: attachmentsDir.path), "WebView attachment refusal must not create staging directory")

        var webviewBadAttResult: String?
        webviewRunner.perform(requestJSON: invalidAttachmentJSON) { webviewBadAttResult = $0 }
        pumpUntil { webviewBadAttResult != nil }
        let decodedWebViewBadAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(webviewBadAttResult!.utf8))
        check(decodedWebViewBadAtt.status == "unsupported", "WebView must reject invalid attachment as unsupported before decoding, got \(decodedWebViewBadAtt.status)")
        check(center.requestedIncludeBadge.count == badgeCallsBeforeWebView, "WebView invalid attachment refusal must not prompt")

        // 5. UIKit runner schedules a valid PNG attachment end-to-end, builds real UNNotificationAttachment, and cleans up staging.
        var capturedAttachmentReq: UNNotificationRequest?
        var stagedPathSeenInAdd: String?
        center.onAdd = { req, finish in
            capturedAttachmentReq = req
            stagedPathSeenInAdd = req.content.attachments.first?.url.path
            check(stagedPathSeenInAdd != nil && FileManager.default.fileExists(atPath: stagedPathSeenInAdd!), "staged attachment must exist during center.add")
            finish(nil)
        }
        var uikitAttResult: String?
        uikitRunner.perform(requestJSON: attachmentJSON) { uikitAttResult = $0 }
        pumpUntil { uikitAttResult != nil }
        center.onAdd = nil
        let decodedUIKitAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(uikitAttResult!.utf8))
        check(decodedUIKitAtt.status == "completed" && decodedUIKitAtt.identifier == "att:1", "UIKit attachment schedule must complete, got \(decodedUIKitAtt)")
        check(capturedAttachmentReq?.content.attachments.count == 1, "expected 1 UNNotificationAttachment")
        check(capturedAttachmentReq?.content.attachments.first?.type == "public.png", "expected public.png attachment type")
        check(stagedPathSeenInAdd != nil && !FileManager.default.fileExists(atPath: stagedPathSeenInAdd!), "unmoved staged attachment must be cleaned up after add completes")

        // 6. Mid-add cancellation + runner deallocation with attachment rolls back notification, category, token, and staged file.
        let deallocAttJSON = #"{"id":"s5","notification":{"operation":"schedule","identifier":"dealloc:att","title":"Photo Cancel","body":"Preview","route":"/photos/2","date":"2035-06-15","time":"14:00","actions":[{"id":"reply","label":"Reply","route":"/photos/2","reply":{"placeholder":"Reply"}}],"attachment":{"mediaType":"image/png","data":""# + validPNGBase64 + #""}}}"#
        var pausedAddAtt: ((Error?) -> Void)?
        var stagedAttPathDealloc: String?
        center.onAdd = { req, finish in
            hookLock.lock()
            stagedAttPathDealloc = req.content.attachments.first?.url.path
            pausedAddAtt = finish
            hookLock.unlock()
        }
        weak var weakAttRunner: GofastrServiceRunner?
        do {
            var attRunner: GofastrServiceRunner? = GofastrServiceRunner(
                presenter: presenter,
                openRoute: { _ in false },
                nativeServices: true,
                notificationCoordinator: coordinator
            )
            weakAttRunner = attRunner
            attRunner!.perform(requestJSON: deallocAttJSON) { _ in }
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAddAtt != nil
            }
            attRunner!.cancel()
            attRunner = nil
        }
        check(weakAttRunner == nil, "runner with attachment must deallocate before add finishes")
        hookLock.lock()
        let resumeAddAtt = pausedAddAtt
        let deallocStagedPath = stagedAttPathDealloc
        pausedAddAtt = nil
        hookLock.unlock()
        resumeAddAtt?(nil)
        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:att"),
                  center.hasRemovedDelivered("gofastr.notification.dealloc:att"),
                  !center.hasCategory("gofastr.notification.category.dealloc:att"),
                  let p = deallocStagedPath, !FileManager.default.fileExists(atPath: p) else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:att")
        }
        let leftoverDealloc = (try? FileManager.default.contentsOfDirectory(atPath: attachmentsDir.path)) ?? []
        check(leftoverDealloc.isEmpty, "dealloc rollback leaked attachment files: \(leftoverDealloc)")
    }
}
`

const iosNotificationSwiftChecks = `
struct NotificationFixtureBundle: Decodable {
    let withActionsAndBadge: MobileServiceRequest
    let badgeZero: MobileServiceRequest
    let plain: MobileServiceRequest
    let withPNGAttachment: MobileServiceRequest
    let withJPEGAttachment: MobileServiceRequest
    let pngBase64: String
    let jpegBase64: String
    let truncatedPNGBase64: String
    let corruptIDATPNGBase64: String
    let bombPNGWidthBase64: String
    let bombPNGHeightBase64: String
    let bombPNGPixelsBase64: String
    let truncatedJPEGBase64: String
    let corruptJPEGBase64: String
    let bombJPEGWidthBase64: String
    let bombJPEGHeightBase64: String
    let oversizedPNGBase64: String
}

final class FakeNotificationCenter: MobileNotificationCenter {
    private let lock = NSLock()
    var authorized = true
    var authError: Error? = nil
    var addError: Error? = nil
    var authStatus: UNAuthorizationStatus = .authorized
    var badgeSetting: UNNotificationSetting = .enabled
    var requestedIncludeBadge: [Bool] = []
    var categories: Set<UNNotificationCategory> = []
    var addedRequests: [UNNotificationRequest] = []
    private var nextAddSeq: UInt64 = 0
    private var pendingEntries: [String: (seq: UInt64, request: UNNotificationRequest)] = [:]
    var pendingRequests: [String: UNNotificationRequest] {
        lock.lock()
        defer { lock.unlock() }
        return pendingEntries.mapValues(\.request)
    }
    var removedPending: [[String]] = []
    var removedDelivered: [[String]] = []
    var onRequestAuthorization: ((Bool, @escaping (Bool, Error?) -> Void) -> Void)? = nil
    var onGetCategories: ((Set<UNNotificationCategory>, @escaping (Set<UNNotificationCategory>) -> Void) -> Void)? = nil
    var onAdd: ((UNNotificationRequest, @escaping (Error?) -> Void) -> Void)? = nil

    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        lock.lock()
        requestedIncludeBadge.append(includeBadge)
        let hook = onRequestAuthorization
        let auth = authorized
        let err = authError
        lock.unlock()
        if let hook {
            hook(includeBadge, completion)
        } else {
            completion(auth, err)
        }
    }

    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) {
        lock.lock()
        let settings = MobileNotificationSettings(authorizationStatus: authStatus, badgeSetting: badgeSetting)
        lock.unlock()
        completion(settings)
    }

    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        lock.lock()
        let ids = Array(pendingEntries.keys)
        lock.unlock()
        completion(ids)
    }

    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        lock.lock()
        let snapshot = categories
        let hook = onGetCategories
        lock.unlock()
        if let hook {
            hook(snapshot, completion)
        } else {
            completion(snapshot)
        }
    }

    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        lock.lock()
        self.categories = categories
        lock.unlock()
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        lock.lock()
        nextAddSeq += 1
        let seq = nextAddSeq
        addedRequests.append(request)
        let hook = onAdd
        let err = addError
        lock.unlock()
        let finish: (Error?) -> Void = { error in
            if error == nil {
                self.lock.lock()
                if let existing = self.pendingEntries[request.identifier], existing.seq > seq {
                    // A newer add submission already superseded this request in FIFO order.
                } else {
                    self.pendingEntries[request.identifier] = (seq, request)
                }
                self.lock.unlock()
            }
            completion(error)
        }
        if let hook {
            hook(request, finish)
        } else {
            finish(err)
        }
    }

    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedPending.append(identifiers)
        addedRequests.removeAll { identifiers.contains($0.identifier) }
        for id in identifiers {
            pendingEntries.removeValue(forKey: id)
        }
        lock.unlock()
    }

    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedDelivered.append(identifiers)
        lock.unlock()
    }
}

@main
enum IOSNotificationChecks {
    static func check(_ condition: Bool, _ message: String = "", line: Int = #line) {
        precondition(condition, "Swift notification check failed at line \(line): \(message)")
    }

    static func rejects(_ op: () throws -> Void, line: Int = #line) {
        do { try op() } catch { return }
        preconditionFailure("Expected rejection at line \(line)")
    }

    static func awaitMain<T>(_ start: (@escaping (T) -> Void) -> Void) -> T {
        var result: T?
        let done = DispatchSemaphore(value: 0)
        start { value in
            result = value
            done.signal()
        }
        let deadline = Date().addingTimeInterval(5)
        while result == nil && Date() < deadline {
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
        }
        precondition(result != nil, "Timed out waiting for async callback on main runloop")
        return result!
    }

    static func main() throws {
        let fixtureURL = URL(fileURLWithPath: CommandLine.arguments[1])
        let workDir = URL(fileURLWithPath: CommandLine.arguments[2])
        let replyOutURL = URL(fileURLWithPath: CommandLine.arguments[3])

        let bundle = try JSONDecoder().decode(NotificationFixtureBundle.self, from: Data(contentsOf: fixtureURL))
        try bundle.withActionsAndBadge.validate()
        try bundle.badgeZero.validate()
        try bundle.plain.validate()

        let storeDir = workDir.appendingPathComponent("claims", isDirectory: true)
        let store = MobileNotificationReplyStore(directory: storeDir)
        let center = FakeNotificationCenter()
        // Seed unrelated host category and another reminder's category to verify preservation.
        let hostCat = UNNotificationCategory(identifier: "host.other.category", actions: [], intentIdentifiers: [], options: [])
        let siblingCat = UNNotificationCategory(identifier: "gofastr.notification.category.other:1", actions: [], intentIdentifiers: [], options: [])
        center.categories = [hostCat, siblingCat]

        var nextTokenIndex = 0
        let makeCoordinator = {
            MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
                nextTokenIndex += 1
                return "tok-\(nextTokenIndex)"
            })
        }
        let coordinator = makeCoordinator()
        let fixedNow = Date(timeIntervalSince1970: 1_800_000_000) // 2027-01-15
        let utc = TimeZone(secondsFromGMT: 0)!

        // 1. Schedule with actions (regular + UNTextInputNotificationAction) and positive badgeCount (7).
        let req1 = bundle.withActionsAndBadge.notification!
        let r1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r1.status == "completed" && r1.permission == "granted" && r1.identifier == "messages:42")
        check(center.requestedIncludeBadge == [true], "badgeCount=7 must request badge authorization")
        check(center.addedRequests.count == 1)
        let added1 = center.addedRequests[0]
        check(added1.identifier == "gofastr.notification.messages:42")
        check(added1.content.badge == NSNumber(value: 7), "content.badge must be 7")
        check(added1.content.categoryIdentifier == "gofastr.notification.category.messages:42")

        // Verify category registration and preservation of unrelated/sibling categories.
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }), "host category lost")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }), "sibling category lost")
        guard let registered = center.categories.first(where: { $0.identifier == "gofastr.notification.category.messages:42" }) else {
            preconditionFailure("missing registered reminder category")
        }
        check(registered.actions.count == 2)
        check(!(registered.actions[0] is UNTextInputNotificationAction), "regular action must not be text input")
        check(registered.actions[0].identifier == "gofastr.notification.action.open")
        check(registered.actions[0].title == "Open")
        check(registered.actions[0].options.contains(.foreground))
        guard let textAction = registered.actions[1] as? UNTextInputNotificationAction else {
            preconditionFailure("reply action must be UNTextInputNotificationAction")
        }
        check(textAction.identifier == "gofastr.notification.action.reply")
        check(textAction.title == "Reply")
        check(textAction.textInputButtonTitle == "Reply")
        check(textAction.textInputPlaceholder == "Write a reply")
        check(textAction.options.contains(.foreground))

        // 2. Warm inline reply delivery + deduplication (same callback & relaunched coordinator).
        let deliveryDate1 = Date(timeIntervalSinceReferenceDate: 900_000_000)
        let warmOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added1.identifier,
                deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier,
                userText: "Looks good!",
                userInfo: added1.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let warmReply) = warmOutcome else {
            preconditionFailure("expected handledReply, got \(warmOutcome)")
        }
        check(warmReply == MobileNotificationReply(identifier: "messages:42", actionId: "reply", route: "/messages/42?from=reply", text: "Looks good!"))
        check(center.removedDelivered.last == ["gofastr.notification.messages:42"])

        // Write Swift reply wire JSON for Go validation.
        let replyWireData = try JSONSerialization.data(withJSONObject: warmReply.wire)
        try replyWireData.write(to: replyOutURL)

        // Warm delivery queue flushes immediately when connected.
        let warmQueue = MobileNotificationReplyQueue()
        var deliveredWarm: [MobileNotificationReply] = []
        warmQueue.enqueue(warmReply)
        warmQueue.flush { deliveredWarm.append($0); return true }
        check(deliveredWarm == [warmReply] && warmQueue.pending.isEmpty)

        // Duplicate callback (e.g., scene connection + delegate) must NOT deliver twice.
        let dupOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added1.identifier,
                deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier,
                userText: "Looks good!",
                userInfo: added1.content.userInfo,
                completion: done
            )
        }
        check(dupOutcome == .staleOrDuplicate, "duplicate reply must be ignored")

        // Relaunched process (fresh coordinator, same storeDir) must also refuse replay.
        let relaunched = makeCoordinator()
        let relaunchDup: MobileNotificationActionOutcome = awaitMain { done in
            relaunched.handleLocalResponse(
                remote: false,
                requestIdentifier: added1.identifier,
                deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier,
                userText: "Looks good!",
                userInfo: added1.content.userInfo,
                completion: done
            )
        }
        check(relaunchDup == .staleOrDuplicate, "relaunch duplicate reply must be ignored")

        // Ensure reply text is never persisted in claims.json.
        let persistedClaims = try String(contentsOf: storeDir.appendingPathComponent("claims.json"), encoding: .utf8)
        check(!persistedClaims.contains("Looks good!"), "reply text leaked to claim store")

        // 3. Cold-launch inline reply delivery: schedule -> new process -> reply before hello -> flush after hello.
        let r2: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r2.status == "completed")
        let added2 = center.addedRequests.last!
        let coldCoordinator = makeCoordinator()
        let coldDate = Date(timeIntervalSinceReferenceDate: 900_000_100)
        let coldOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coldCoordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added2.identifier,
                deliveryDate: coldDate,
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Cold launch ok",
                userInfo: added2.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let coldReply) = coldOutcome else {
            preconditionFailure("expected cold handledReply")
        }
        let coldQueue = MobileNotificationReplyQueue()
        coldQueue.enqueue(coldReply)
        // Before hello connects, deliver returns false -> remains queued.
        coldQueue.flush { _ in false }
        check(coldQueue.pending == [coldReply])
        // After hello connects, flushes once.
        var deliveredCold: [MobileNotificationReply] = []
        coldQueue.flush { deliveredCold.append($0); return true }
        check(deliveredCold == [coldReply] && coldQueue.pending.isEmpty)
        // Second callback from scene connection after delegate must not replay.
        let coldSceneDup: MobileNotificationActionOutcome = awaitMain { done in
            coldCoordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added2.identifier,
                deliveryDate: coldDate,
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Cold launch ok",
                userInfo: added2.content.userInfo,
                completion: done
            )
        }
        check(coldSceneDup == .staleOrDuplicate)

        // 4. Regular action button delivery (no reply event) & duplicate tap refusal.
        let r3: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r3.status == "completed")
        let added3 = center.addedRequests.last!
        let buttonOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added3.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_200),
                actionIdentifier: "gofastr.notification.action.open",
                userText: nil,
                userInfo: added3.content.userInfo,
                completion: done
            )
        }
        check(buttonOutcome == .handledAction(route: "/messages/42"))
        let buttonDup: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: added3.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_200),
                actionIdentifier: "gofastr.notification.action.open",
                userText: nil,
                userInfo: added3.content.userInfo,
                completion: done
            )
        }
        check(buttonDup == .staleOrDuplicate)

        // 5. Invalid / blank / control / oversized reply text rejection (claims & dismisses, zero event).
        for badText in ["", "   ", "\u{00a0}", "line1\nline2", "nul\0byte", String(repeating: "a", count: 25), String(repeating: "é", count: 13)] {
            let rBad: MobileServiceResult = awaitMain { done in
                coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
            }
            check(rBad.status == "completed")
            let addedBad = center.addedRequests.last!
            let deliveredBefore = center.removedDelivered.count
            let badDate = Date(timeIntervalSinceReferenceDate: 900_000_300)
            let outcome: MobileNotificationActionOutcome = awaitMain { done in
                coordinator.handleLocalResponse(
                    remote: false,
                    requestIdentifier: addedBad.identifier,
                    deliveryDate: badDate,
                    actionIdentifier: "gofastr.notification.action.reply",
                    userText: badText,
                    userInfo: addedBad.content.userInfo,
                    completion: done
                )
            }
            check(outcome == .rejectedAfterClaim, "bad text must be rejected after claim")
            check(center.removedDelivered.count == deliveredBefore + 1, "rejected reply must still dismiss delivered notification")
            // Replaying with valid text afterwards must fail because the delivery was already claimed.
            let afterBad: MobileNotificationActionOutcome = awaitMain { done in
                coordinator.handleLocalResponse(
                    remote: false,
                    requestIdentifier: addedBad.identifier,
                    deliveryDate: badDate,
                    actionIdentifier: "gofastr.notification.action.reply",
                    userText: "Valid later",
                    userInfo: addedBad.content.userInfo,
                    completion: done
                )
            }
            check(afterBad == .staleOrDuplicate, "consumed rejected delivery must not accept later retry")
        }

        // 6. Stale reply after reschedule leaves newer notification untouched; newer reply still works.
        let rOld: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rOld.status == "completed")
        let oldAdded = center.addedRequests.last!
        let rNew: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rNew.status == "completed")
        let newAdded = center.addedRequests.last!
        let deliveredBeforeStale = center.removedDelivered.count
        let staleOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: oldAdded.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_400),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Stale reply",
                userInfo: oldAdded.content.userInfo,
                completion: done
            )
        }
        check(staleOutcome == .staleOrDuplicate, "stale token after reschedule must be rejected")
        check(center.removedDelivered.count == deliveredBeforeStale, "stale reply must not dismiss newer notification")
        let newerOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: newAdded.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_401),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Fresh reply",
                userInfo: newAdded.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let fresh) = newerOutcome, fresh.text == "Fresh reply" else {
            preconditionFailure("newer rescheduled notification must still deliver")
        }

        // 6b. Rescheduling with no actions removes the reminder's category while preserving unrelated/sibling categories.
        var reqNoActions = req1
        reqNoActions.actions = nil
        let rNoActions: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rNoActions.status == "completed")
        check(center.addedRequests.last?.content.categoryIdentifier == "")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }), "reschedule without actions must clear old category")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }))
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }))

        // 7. Cancel removes category, pending/delivered, and active token (stale reply rejected).
        let rCancelTarget: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rCancelTarget.status == "completed")
        let cancelTarget = center.addedRequests.last!
        let _: Void = awaitMain { done in coordinator.cancel("messages:42") { done(()) } }
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }))
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }))
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }))
        let afterCancel: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: cancelTarget.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_500),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "After cancel",
                userInfo: cancelTarget.content.userInfo,
                completion: done
            )
        }
        check(afterCancel == .staleOrDuplicate)

        // 8. Unrelated / remote / dismissal / tampered responses.
        let remoteOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: true, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: "gofastr.notification.action.reply", userText: "Hi", userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(remoteOutcome == .unhandled)
        let dismissOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: UNNotificationDismissActionIdentifier, userText: nil, userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(dismissOutcome == .unhandled)
        let defaultOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: UNNotificationDefaultActionIdentifier, userText: nil, userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(defaultOutcome == .defaultTap)

        // 9. badgeCount == 0 (clear), badgeCount == nil (UIKit vs WebView badge auth), badgeSetting disabled, and out-of-range rejection.
        let rZero: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.badgeZero.notification!, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rZero.status == "completed" && rZero.message == nil)
        check(center.requestedIncludeBadge.last == true, "badgeCount=0 must request badge authorization")
        check(center.addedRequests.last?.content.badge == NSNumber(value: 0), "badgeCount=0 must set content.badge=0")

        // On UIKit (requestBadgeAuthorization: true), a plain reminder still requests .badge
        // so a later reminder with badgeCount does not silently lose badge permission.
        let rPlainUIKit: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.plain.notification!, requestBadgeAuthorization: true, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPlainUIKit.status == "completed" && rPlainUIKit.message == nil)
        check(center.requestedIncludeBadge.last == true, "UIKit plain reminder must request badge authorization")
        check(center.addedRequests.last?.content.badge == nil, "badgeCount=nil must leave content.badge unset")

        // On WebView (requestBadgeAuthorization: false), a plain reminder omits .badge.
        let rPlainWebView: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.plain.notification!, requestBadgeAuthorization: false, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPlainWebView.status == "completed" && rPlainWebView.message == nil)
        check(center.requestedIncludeBadge.last == false, "WebView plain reminder must not request badge authorization")
        check(center.addedRequests.last?.content.badge == nil)

        // When badgeSetting is disabled/notSupported in system settings, badged reminders still schedule
        // and surface an explicit diagnostic message rather than failing silently.
        center.badgeSetting = .disabled
        let rBadgeDisabled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.badgeZero.notification!, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rBadgeDisabled.status == "completed" && rBadgeDisabled.permission == "granted")
        check(rBadgeDisabled.message == "Badge display is disabled in system notification settings.", "disabled badgeSetting must report diagnostic message")
        center.badgeSetting = .enabled

        // Out-of-range badgeCount, invalid actions, and non-schedule content rejection.
        let baseSchedule = bundle.plain.notification!
        var negBadge = baseSchedule; negBadge.badgeCount = -1
        rejects { try negBadge.validate() }
        var overBadge = baseSchedule; overBadge.badgeCount = 10_000
        rejects { try overBadge.validate() }
        var maxBadge = baseSchedule; maxBadge.badgeCount = 9_999
        try maxBadge.validate()
        var cancelWithBadge = MobileNotificationRequest(operation: "cancel", identifier: "messages:1", title: nil, body: nil, route: nil, date: nil, time: nil, badgeCount: 0)
        rejects { try cancelWithBadge.validate() }
        cancelWithBadge.badgeCount = nil
        cancelWithBadge.actions = [MobileNotificationAction(id: "a", label: "Open", route: "/messages")]
        rejects { try cancelWithBadge.validate() }
        var tooManyActions = baseSchedule
        tooManyActions.actions = (0..<4).map { MobileNotificationAction(id: "a\($0)", label: "Act \($0)", route: "/messages") }
        rejects { try tooManyActions.validate() }
        var dupActions = baseSchedule
        dupActions.actions = [
            MobileNotificationAction(id: "dup", label: "One", route: "/messages"),
            MobileNotificationAction(id: "dup", label: "Two", route: "/messages")
        ]
        rejects { try dupActions.validate() }
        var badPlaceholder = baseSchedule
        badPlaceholder.actions = [MobileNotificationAction(id: "r", label: "Reply", route: "/messages", reply: MobileNotificationReplyInput(placeholder: "   "))]
        rejects { try badPlaceholder.validate() }
        var overMaxBytes = baseSchedule
        overMaxBytes.actions = [MobileNotificationAction(id: "r", label: "Reply", route: "/messages", reply: MobileNotificationReplyInput(placeholder: "Reply", maxBytes: 1025))]
        rejects { try overMaxBytes.validate() }
        var repeating = baseSchedule; repeating.repeat = "every-24-hours"
        rejects { try repeating.validate() }

        // 10. Cancel mid-flight during center.add rolls back pending/delivered, category, and active token.
        let cancelMidAdd = MobileNotificationScheduleCancellation()
        var midAddRequest: UNNotificationRequest?
        center.onAdd = { req, finishAdd in
            midAddRequest = req
            cancelMidAdd.cancel()
            finishAdd(nil)
        }
        let rCancelled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, cancellation: cancelMidAdd, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rCancelled.status == "cancelled")
        check(center.pendingRequests["gofastr.notification.messages:42"] == nil, "mid-add cancel must remove pending notification")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }))
        let midAddReplay: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: midAddRequest!.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_550),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Should not claim",
                userInfo: midAddRequest!.content.userInfo,
                completion: done
            )
        }
        check(midAddReplay == .staleOrDuplicate, "mid-add cancel must remove active token")

        // 10a. Regression: overlapping schedules with different action categories preserve BOTH categories.
        var reqOverlapA = req1
        reqOverlapA = MobileNotificationRequest(
            operation: "schedule", identifier: "overlap:1", title: "Overlap A", body: "A",
            route: "/messages/a", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "reply_a", label: "Reply A", route: "/messages/a", reply: MobileNotificationReplyInput(placeholder: "Reply A"))]
        )
        let reqOverlapB = MobileNotificationRequest(
            operation: "schedule", identifier: "overlap:2", title: "Overlap B", body: "B",
            route: "/messages/b", date: "2030-05-15", time: "09:35",
            actions: [MobileNotificationAction(id: "reply_b", label: "Reply B", route: "/messages/b", reply: MobileNotificationReplyInput(placeholder: "Reply B"))]
        )
        let overlapLock = NSLock()
        var inFlightCategoryReads = 0
        var maxConcurrentCategoryReads = 0
        center.onGetCategories = { snapshot, finishGet in
            overlapLock.lock()
            inFlightCategoryReads += 1
            if inFlightCategoryReads > maxConcurrentCategoryReads {
                maxConcurrentCategoryReads = inFlightCategoryReads
            }
            overlapLock.unlock()
            DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 0.03) {
                overlapLock.lock()
                inFlightCategoryReads -= 1
                overlapLock.unlock()
                finishGet(snapshot)
            }
        }
        var overlapResultA: MobileServiceResult?
        var overlapResultB: MobileServiceResult?
        coordinator.schedule(reqOverlapA, now: { fixedNow }, timeZone: utc) { overlapResultA = $0 }
        coordinator.schedule(reqOverlapB, now: { fixedNow }, timeZone: utc) { overlapResultB = $0 }
        let overlapDeadline = Date().addingTimeInterval(5)
        while (overlapResultA == nil || overlapResultB == nil) && Date() < overlapDeadline {
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
        }
        center.onGetCategories = nil
        check(overlapResultA?.status == "completed" && overlapResultB?.status == "completed", "overlapping schedules must both complete")
        check(maxConcurrentCategoryReads == 1, "category read-modify-write must be serialized (saw \(maxConcurrentCategoryReads))")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.overlap:1" }), "overlap:1 category clobbered")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.overlap:2" }), "overlap:2 category clobbered")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }), "host category clobbered")
        check(center.pendingRequests["gofastr.notification.overlap:1"] != nil && center.pendingRequests["gofastr.notification.overlap:2"] != nil)

        // 10b. A newer schedule for the same identifier waits for the older
        // cancelled schedule to finish its add and rollback.
        let reqFencedOld = MobileNotificationRequest(
            operation: "schedule", identifier: "fenced:1", title: "Old", body: "Old body",
            route: "/messages/old", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "old_reply", label: "Old Reply", route: "/messages/old", reply: MobileNotificationReplyInput(placeholder: "Old"))]
        )
        let reqFencedNew = MobileNotificationRequest(
            operation: "schedule", identifier: "fenced:1", title: "New", body: "New body",
            route: "/messages/new", date: "2030-05-15", time: "10:30",
            actions: [MobileNotificationAction(id: "new_reply", label: "New Reply", route: "/messages/new", reply: MobileNotificationReplyInput(placeholder: "New"))]
        )
        let fencedCancel = MobileNotificationScheduleCancellation()
        var pausedOldAdd: ((Error?) -> Void)?
        var pausedOldRequest: UNNotificationRequest?
        center.onAdd = { req, finishAdd in
            DispatchQueue.main.async {
                pausedOldRequest = req
                pausedOldAdd = finishAdd
            }
        }
        var settlementOrder: [String] = []
        coordinator.schedule(reqFencedOld, cancellation: fencedCancel, now: { fixedNow }, timeZone: utc) {
            settlementOrder.append($0.status)
        }
        let waitOldAdd = Date().addingTimeInterval(5)
        while pausedOldAdd == nil && Date() < waitOldAdd {
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
        }
        check(pausedOldAdd != nil, "old schedule must reach center.add")
        fencedCancel.cancel()
        center.onAdd = nil
        let removedPendingBeforeRollback = center.removedPending.count
        let removedDeliveredBeforeRollback = center.removedDelivered.count
        let newFencedResult: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqFencedNew, beginCommit: {
                DispatchQueue.main.async { pausedOldAdd?(nil) }
            }, now: { fixedNow }, timeZone: utc) {
                settlementOrder.append($0.status)
                done($0)
            }
        }
        check(newFencedResult.status == "completed")
        check(settlementOrder == ["cancelled", "completed"], "new schedule must wait for rollback")
        check(center.removedPending.count == removedPendingBeforeRollback + 1, "older cancelled add must be removed once")
        check(center.removedDelivered.count == removedDeliveredBeforeRollback + 1, "older cancelled delivery must be removed once")
        guard let newerFencedRequest = center.pendingRequests["gofastr.notification.fenced:1"] else {
            preconditionFailure("newer request missing after rollback")
        }
        check(newerFencedRequest.content.title == "New")
        guard let survivingCat = center.categories.first(where: { $0.identifier == "gofastr.notification.category.fenced:1" }) else {
            preconditionFailure("late rollback deleted newer category")
        }
        check(survivingCat.actions.map(\.identifier) == ["gofastr.notification.action.new_reply"], "newer category actions corrupted")
        let staleOldReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: pausedOldRequest!.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_600),
                actionIdentifier: "gofastr.notification.action.old_reply",
                userText: "Stale old",
                userInfo: pausedOldRequest!.content.userInfo,
                completion: done
            )
        }
        check(staleOldReply == .staleOrDuplicate, "older token must be rejected")
        let freshNewReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: newerFencedRequest.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_601),
                actionIdentifier: "gofastr.notification.action.new_reply",
                userText: "Fresh survives",
                userInfo: newerFencedRequest.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let fencedReply) = freshNewReply, fencedReply.text == "Fresh survives" else {
            preconditionFailure("newer schedule token must survive older cancelled rollback, got \(freshNewReply)")
        }

        // 10c. Two failed reschedules preserve the last successful reminder,
        // category, and active reply token.
        let reqExistingFail = MobileNotificationRequest(
            operation: "schedule", identifier: "reschedule:fail", title: "Original", body: "Keep me",
            route: "/messages/keep", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/messages/keep", reply: MobileNotificationReplyInput(placeholder: "Keep"))]
        )
        let rExist1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqExistingFail, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rExist1.status == "completed")
        guard let originalPending = center.pendingRequests["gofastr.notification.reschedule:fail"] else {
            preconditionFailure("original reminder not pending")
        }
        let removedPendingBeforeFail = center.removedPending.count
        let removedDeliveredBeforeFail = center.removedDelivered.count
        let reqRescheduleNoActions = MobileNotificationRequest(
            operation: "schedule", identifier: "reschedule:fail", title: "Replacement", body: "Fails",
            route: "/messages/fail", date: "2030-05-15", time: "11:00", actions: nil
        )
        let addFailure = NSError(domain: "test.notifications", code: 500, userInfo: [NSLocalizedDescriptionKey: "Simulated add failure"])
        var firstFailedResult: MobileServiceResult?
        let failFirst: (Error?) -> Void = awaitMain { entered in
            center.onAdd = { _, finish in DispatchQueue.main.async { entered(finish) } }
            coordinator.schedule(reqRescheduleNoActions, now: { fixedNow }, timeZone: utc) { firstFailedResult = $0 }
        }
        center.onAdd = nil
        center.addError = addFailure
        let rFailedReschedule: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqRescheduleNoActions, beginCommit: {
                // Give the queued replacement a chance to expose an overlapping add.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { failFirst(addFailure) }
            }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.addError = nil
        check(firstFailedResult?.status == "failed" && rFailedReschedule.status == "failed", "both reschedules must fail in order")
        check(center.removedPending.count == removedPendingBeforeFail, "failed reschedule must not remove existing pending notification")
        check(center.removedDelivered.count == removedDeliveredBeforeFail, "failed reschedule must not remove existing delivered notification")
        check(center.pendingRequests["gofastr.notification.reschedule:fail"]?.content.title == "Original", "existing pending notification lost on failed reschedule")
        guard let restoredCat = center.categories.first(where: { $0.identifier == "gofastr.notification.category.reschedule:fail" }) else {
            preconditionFailure("original category must be restored after failed reschedule")
        }
        check(restoredCat.actions.map(\.identifier) == ["gofastr.notification.action.reply"])
        let survivingAfterFail: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: originalPending.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_700),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Still active after failed reschedule",
                userInfo: originalPending.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let afterFailReply) = survivingAfterFail, afterFailReply.text == "Still active after failed reschedule" else {
            preconditionFailure("original active reply token must survive failed reschedule, got \(survivingAfterFail)")
        }

        // 10d. Regression: pre-add-cancelled reschedule (during getNotificationCategories) preserves existing reminder, category, and active token.
        let reqExistingPreCancel = MobileNotificationRequest(
            operation: "schedule", identifier: "reschedule:precancel", title: "Original PreCancel", body: "Keep me",
            route: "/messages/keep2", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/messages/keep2", reply: MobileNotificationReplyInput(placeholder: "Keep"))]
        )
        let rPreExist: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqExistingPreCancel, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPreExist.status == "completed")
        guard let originalPrePending = center.pendingRequests["gofastr.notification.reschedule:precancel"] else {
            preconditionFailure("original precancel reminder not pending")
        }
        let preCancelHandle = MobileNotificationScheduleCancellation()
        let addedCountBeforePreCancel = center.addedRequests.count
        let removedPendingBeforePreCancel = center.removedPending.count
        let removedDeliveredBeforePreCancel = center.removedDelivered.count
        center.onGetCategories = { snapshot, finishGet in
            preCancelHandle.cancel()
            finishGet(snapshot)
        }
        let reqPreCancelReplacement = MobileNotificationRequest(
            operation: "schedule", identifier: "reschedule:precancel", title: "Cancelled Replacement", body: "Should not commit",
            route: "/messages/cancel", date: "2030-05-15", time: "12:00", actions: nil
        )
        let rPreCancelled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqPreCancelReplacement, cancellation: preCancelHandle, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onGetCategories = nil
        check(rPreCancelled.status == "cancelled")
        check(center.addedRequests.count == addedCountBeforePreCancel, "pre-add-cancelled reschedule must never call center.add")
        check(center.removedPending.count == removedPendingBeforePreCancel, "pre-add-cancelled reschedule must not remove pending notification")
        check(center.removedDelivered.count == removedDeliveredBeforePreCancel, "pre-add-cancelled reschedule must not remove delivered notification")
        check(center.pendingRequests["gofastr.notification.reschedule:precancel"]?.content.title == "Original PreCancel")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.reschedule:precancel" }), "pre-add cancel must preserve original category")
        let survivingAfterPreCancel: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: originalPrePending.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_750),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Still active after pre-add cancel",
                userInfo: originalPrePending.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let afterPreCancelReply) = survivingAfterPreCancel, afterPreCancelReply.text == "Still active after pre-add cancel" else {
            preconditionFailure("original active reply token must survive pre-add cancel, got \(survivingAfterPreCancel)")
        }

        // 11. Corrupt claim store fails closed without emitting reply.
        let corruptDir = workDir.appendingPathComponent("corrupt-claims", isDirectory: true)
        try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
        try Data("not-json".utf8).write(to: corruptDir.appendingPathComponent("claims.json"))
        let corruptCoordinator = MobileNotificationCoordinator(center: center, store: MobileNotificationReplyStore(directory: corruptDir))
        let corruptOutcome: MobileNotificationActionOutcome = awaitMain { done in
            corruptCoordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: newAdded.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_999),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Should fail closed",
                userInfo: newAdded.content.userInfo,
                completion: done
            )
        }
        check(corruptOutcome == .rejectedAfterClaim, "corrupt store must fail closed")

        // 11b. Pending reply queue keeps at most 64 replies in FIFO order.
        let boundedQueue = MobileNotificationReplyQueue()
        for i in 0..<(MobileNotificationBounds.maxPendingReplies + 5) {
            boundedQueue.enqueue(MobileNotificationReply(identifier: "messages:\(i)", actionId: "reply", route: "/messages", text: "msg \(i)"))
        }
        check(boundedQueue.pending.count == MobileNotificationBounds.maxPendingReplies)
        check(boundedQueue.pending.first?.identifier == "messages:5")
        check(boundedQueue.pending.last?.identifier == "messages:\(MobileNotificationBounds.maxPendingReplies + 4)")

        // 12. Legacy hello downgrade for attachment, inline-reply, badge-count, notifications/v1, and notification-actions/v1.
        let fullCaps: [String: String] = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "lifecycle/v1": "available",
            "notifications/v1": "available",
            "notification-actions/v1": "available",
            "clipboard/v1": "available"
        ]
        let fullOps: [String: [String]] = [
            "notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"],
            "clipboard/v1": ["write", "read-image", "write-image"]
        ]

        // 12a. Reject only attachment -> keeps inline-reply, badge-count, and base ops.
        var dropAttachment = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropAttachment.downgradeForErrorMessage(#"nativeui: invalid operation "attachment" for capability "notifications/v1""#))
        check(dropAttachment.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "badge-count"])
        check(dropAttachment.capabilities["notification-actions/v1"] == "available")

        // 12b. Reject only inline-reply -> keeps badge-count, attachment, and base ops.
        var dropInline = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropInline.downgradeForErrorMessage(#"nativeui: invalid operation "inline-reply" for capability "notifications/v1""#))
        check(dropInline.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count", "attachment"])
        check(dropInline.capabilities["notification-actions/v1"] == "available")

        // 12c. Reject only badge-count -> keeps inline-reply, attachment, and base ops.
        var dropBadge = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropBadge.downgradeForErrorMessage(#"nativeui: invalid operation "badge-count" for capability "notifications/v1""#))
        check(dropBadge.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "attachment"])

        // 12d. Generic invalid operation on notifications/v1 -> first drops attachment, then drops inline-reply + badge-count, then drops notifications/v1 operations cleanly.
        var dropNotifOps = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "badge-count"])
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == ["status", "schedule", "cancel"])
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == nil)
        check(dropNotifOps.capabilities["notifications/v1"] == "available")
        check(!dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#), "must terminate")

        // 12e. Reject notification-actions/v1 -> drops capability AND inline-reply, keeping badge-count and attachment.
        var dropActionsCap = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropActionsCap.downgradeForErrorMessage(#"nativeui: invalid capability "notification-actions/v1""#))
        check(dropActionsCap.capabilities["notification-actions/v1"] == nil)
        check(dropActionsCap.capabilities["notifications/v1"] == "available")
        check(dropActionsCap.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count", "attachment"])

        // 12f. Very old Go runtime rejecting unknown command JSON -> drops operations & downgradable capabilities including notification-actions/v1.
        var veryOld = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(veryOld.downgrade(commandError: "nativeui: invalid command"))
        check(veryOld.operations.isEmpty)
        check(veryOld.capabilities["notification-actions/v1"] == nil)
        check(veryOld.capabilities["notifications/v1"] == "available")
        check(!veryOld.downgrade(commandError: "nativeui: invalid command"))

        // 13. Rich PNG & JPEG notification attachments: wire decode, staging permissions/uniqueness,
        // UNNotificationAttachment construction, OS move vs unmoved cleanup, validation rejection,
        // rollback preservation, and orphan sweep.
        try bundle.withPNGAttachment.validate()
        try bundle.withJPEGAttachment.validate()
        let pngReq = bundle.withPNGAttachment.notification!
        let jpegReq = bundle.withJPEGAttachment.notification!
        let pngBytes = Data(base64Encoded: bundle.pngBase64)!
        let jpegBytes = Data(base64Encoded: bundle.jpegBase64)!
        let attachDir = storeDir.appendingPathComponent("attachments", isDirectory: true)

        // 13a. Valid PNG schedule stages atomically with 0700 dir (excluded from backup), 0600 unique <hash>-<uuid>.png,
        // passes UTType.png type hint, and cleans up after add completes (both OS-moved and unmoved).
        let systemMovedDir = workDir.appendingPathComponent("system-moved", isDirectory: true)
        try FileManager.default.createDirectory(at: systemMovedDir, withIntermediateDirectories: true)
        var pngStagedURL1: URL?
        center.onAdd = { req, finish in
            check(req.content.attachments.count == 1, "PNG schedule must attach 1 UNNotificationAttachment")
            let att = req.content.attachments[0]
            check(att.identifier == MobileNotificationBounds.attachmentIdentifier)
            check(att.type == UTType.png.identifier, "expected public.png, got \(att.type)")
            let url = att.url
            pngStagedURL1 = url
            check(url.lastPathComponent.hasSuffix(".png"))
            check(url.lastPathComponent.split(separator: "-", maxSplits: 1).first?.count == 16, "filename must start with 16-hex hash prefix")
            let dirAttrs = try! FileManager.default.attributesOfItem(atPath: attachDir.path)
            let dirMode = (dirAttrs[.posixPermissions] as! NSNumber).uint16Value & 0o777
            check(dirMode == 0o700, "staging directory mode must be 0700, got \(String(dirMode, radix: 8))")
            let dirValues = try! attachDir.resourceValues(forKeys: [.isExcludedFromBackupKey])
            check(dirValues.isExcludedFromBackup == true, "staging directory must be excluded from backup")
            let fileAttrs = try! FileManager.default.attributesOfItem(atPath: url.path)
            let fileMode = (fileAttrs[.posixPermissions] as! NSNumber).uint16Value & 0o777
            check(fileMode == 0o600, "staged file mode must be 0600, got \(String(fileMode, radix: 8))")
            check((try? Data(contentsOf: url)) == pngBytes, "staged PNG bytes mismatch")
            // Simulate iOS moving the file into the system notification data store during add.
            let moved = systemMovedDir.appendingPathComponent(url.lastPathComponent)
            try! FileManager.default.moveItem(at: url, to: moved)
            finish(nil)
        }
        let rPNG1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(pngReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rPNG1.status == "completed" && rPNG1.identifier == "photos:1")
        check(pngStagedURL1 != nil && !FileManager.default.fileExists(atPath: pngStagedURL1!.path))

        // 13b. Rescheduling the same reminder with identical PNG uses a distinct filename and cleans up if unmoved.
        var pngStagedURL2: URL?
        center.onAdd = { req, finish in
            let url = req.content.attachments[0].url
            pngStagedURL2 = url
            check(url.lastPathComponent != pngStagedURL1?.lastPathComponent, "reschedule must use unique filename")
            // Leave file unmoved to verify coordinator cleans it up after add completes.
            finish(nil)
        }
        let rPNG2: MobileServiceResult = awaitMain { done in
            coordinator.schedule(pngReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rPNG2.status == "completed")
        check(pngStagedURL2 != nil && !FileManager.default.fileExists(atPath: pngStagedURL2!.path), "unmoved staged PNG must be removed after add")

        // 13c. Valid JPEG schedule passes UTType.jpeg type hint and stages .jpg file cleanly.
        var jpegStagedURL: URL?
        center.onAdd = { req, finish in
            check(req.content.attachments.count == 1)
            let att = req.content.attachments[0]
            check(att.type == UTType.jpeg.identifier, "expected public.jpeg, got \(att.type)")
            jpegStagedURL = att.url
            check(att.url.lastPathComponent.hasSuffix(".jpg"))
            check((try? Data(contentsOf: att.url)) == jpegBytes, "staged JPEG bytes mismatch")
            finish(nil)
        }
        let rJPEG: MobileServiceResult = awaitMain { done in
            coordinator.schedule(jpegReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rJPEG.status == "completed" && rJPEG.identifier == "photos:2")
        check(jpegStagedURL != nil && !FileManager.default.fileExists(atPath: jpegStagedURL!.path))

        // Verify altText is never persisted to claims.json.
        let claimsWithAlt = try String(contentsOf: storeDir.appendingPathComponent("claims.json"), encoding: .utf8)
        check(!claimsWithAlt.contains("Private receipt thumbnail"), "attachment altText leaked to claim store")

        // 13d. Validation rejects invalid MIME, magic mismatch, malformed base64, >1 MiB, >2048x2048 / >4M px,
        // truncated/corrupt images, invalid altText, and attachments on cancel/status.
        let invalidAttachments: [(String, MobileNotificationAttachment)] = [
            ("empty mediaType", MobileNotificationAttachment(mediaType: "", data: bundle.pngBase64)),
            ("gif mediaType", MobileNotificationAttachment(mediaType: "image/gif", data: bundle.pngBase64)),
            ("webp mediaType", MobileNotificationAttachment(mediaType: "image/webp", data: bundle.pngBase64)),
            ("uppercase mediaType", MobileNotificationAttachment(mediaType: "IMAGE/PNG", data: bundle.pngBase64)),
            ("png as jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.pngBase64)),
            ("jpeg as png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.jpegBase64)),
            ("empty base64", MobileNotificationAttachment(mediaType: "image/png", data: "")),
            ("invalid base64 chars", MobileNotificationAttachment(mediaType: "image/png", data: "not!valid!base64")),
            ("whitespace in base64", MobileNotificationAttachment(mediaType: "image/png", data: "\n" + bundle.pngBase64)),
            ("non-canonical trailing base64", MobileNotificationAttachment(mediaType: "image/png", data: "AQ==".replacingOccurrences(of: "Q", with: "R"))),
            ("oversized >1MiB", MobileNotificationAttachment(mediaType: "image/png", data: bundle.oversizedPNGBase64)),
            ("plain text as png", MobileNotificationAttachment(mediaType: "image/png", data: Data("not an image".utf8).base64EncodedString())),
            ("plain text as jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: Data("not an image".utf8).base64EncodedString())),
            ("truncated png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.truncatedPNGBase64)),
            ("corrupt IDAT png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.corruptIDATPNGBase64)),
            ("bomb png width", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGWidthBase64)),
            ("bomb png height", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGHeightBase64)),
            ("bomb png 4096x4096", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGPixelsBase64)),
            ("truncated jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.truncatedJPEGBase64)),
            ("corrupt jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.corruptJPEGBase64)),
            ("bomb jpeg width", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.bombJPEGWidthBase64)),
            ("bomb jpeg height", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.bombJPEGHeightBase64)),
            ("whitespace altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "   ")),
            ("nbsp altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "\u{00a0}")),
            ("newline altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "line1\nline2")),
            ("nul altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "bad\0alt")),
            ("oversized altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: String(repeating: "a", count: 201)))
        ]
        for (label, badAtt) in invalidAttachments {
            var badReq = baseSchedule
            badReq.attachment = badAtt
            do {
                try badReq.validate()
                preconditionFailure("Expected rejection for invalid attachment: \(label)")
            } catch {}
        }
        // Cancel and status reject attachments.
        for nonScheduleOp in ["cancel", "status"] {
            let nonSched = MobileNotificationRequest(
                operation: nonScheduleOp, identifier: "photos:1",
                title: nil, body: nil, route: nil, date: nil, time: nil,
                attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64)
            )
            rejects { try nonSched.validate() }
        }

        // 13e. Invalid attachment fails BEFORE requesting authorization and preserves prior active reminder.
        let existingAttReminder = MobileNotificationRequest(
            operation: "schedule", identifier: "att:preserve", title: "Original Attached", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/photos/keep", reply: MobileNotificationReplyInput(placeholder: "Keep"))],
            attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64)
        )
        let rOrigAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(existingAttReminder, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rOrigAtt.status == "completed")
        let origAttPending = center.pendingRequests["gofastr.notification.att:preserve"]!
        let authCountBeforeInvalid = center.requestedIncludeBadge.count
        let invalidReschedule = MobileNotificationRequest(
            operation: "schedule", identifier: "att:preserve", title: "Broken Replacement", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30",
            actions: existingAttReminder.actions,
            attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.truncatedPNGBase64)
        )
        let rInvalidAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(invalidReschedule, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rInvalidAtt.status == "failed")
        check(center.requestedIncludeBadge.count == authCountBeforeInvalid, "invalid attachment must fail before requesting authorization")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")

        // 13f. UNNotificationAttachment factory failure cleans up staged file and preserves prior active reminder, category, and token.
        var failedFactoryStagedURL: URL?
        let failingFactoryCoordinator = MobileNotificationCoordinator(
            center: center,
            store: store,
            tokenFactory: {
                nextTokenIndex += 1
                return "tok-\(nextTokenIndex)"
            },
            attachmentFactory: { _, url, _ in
                failedFactoryStagedURL = url
                check(FileManager.default.fileExists(atPath: url.path), "staged file must exist when attachmentFactory is invoked")
                throw NSError(domain: "test.attachment", code: 42, userInfo: [NSLocalizedDescriptionKey: "Simulated attachment init failure"])
            }
        )
        let replacementNoActions = MobileNotificationRequest(
            operation: "schedule", identifier: "att:preserve", title: "Factory Fail Replacement", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30",
            actions: nil,
            attachment: existingAttReminder.attachment
        )
        let rFactoryFail: MobileServiceResult = awaitMain { done in
            failingFactoryCoordinator.schedule(replacementNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rFactoryFail.status == "failed")
        check(failedFactoryStagedURL != nil && !FileManager.default.fileExists(atPath: failedFactoryStagedURL!.path), "staged file must be deleted on attachment init failure")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.att:preserve" }))

        // 13g. center.add error with attachment cleans up staged file and preserves prior reminder, category, and active token.
        var addFailStagedURL: URL?
        center.onAdd = { req, finish in
            addFailStagedURL = req.content.attachments.first?.url
            check(addFailStagedURL != nil && FileManager.default.fileExists(atPath: addFailStagedURL!.path))
            finish(NSError(domain: "test.notifications", code: 503, userInfo: [NSLocalizedDescriptionKey: "Simulated add error"]))
        }
        let rAddFailAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(replacementNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rAddFailAtt.status == "failed")
        check(addFailStagedURL != nil && !FileManager.default.fileExists(atPath: addFailStagedURL!.path), "staged file must be deleted on add failure")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.att:preserve" }))

        // 13h. Pre-add cancellation with attachment leaves zero staged files and preserves prior reminder, category, and active token.
        let preCancelAtt = MobileNotificationScheduleCancellation()
        center.onGetCategories = { snapshot, finish in
            preCancelAtt.cancel()
            finish(snapshot)
        }
        let rPreCancelAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(replacementNoActions, cancellation: preCancelAtt, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onGetCategories = nil
        check(rPreCancelAtt.status == "cancelled")
        check(((try? FileManager.default.contentsOfDirectory(atPath: attachDir.path)) ?? []).isEmpty, "pre-add cancel leaked attachment files")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        let survivingAttReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(
                remote: false,
                requestIdentifier: origAttPending.identifier,
                deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_850),
                actionIdentifier: "gofastr.notification.action.reply",
                userText: "Original survives all attachment failures",
                userInfo: origAttPending.content.userInfo,
                completion: done
            )
        }
        guard case .handledReply(let attReply) = survivingAttReply, attReply.text == "Original survives all attachment failures" else {
            preconditionFailure("original active token must survive attachment failures/cancels, got \(survivingAttReply)")
        }

        // 13i. Orphan sweep removes leftover .tmp-* and unmoved .png/.jpg files on startup and explicit sweep without touching claims.json.
        let orphanTmp = attachDir.appendingPathComponent(".tmp-crash-leftover")
        let orphanPNG = attachDir.appendingPathComponent("0123456789abcdef-orphan.png")
        let orphanJPG = attachDir.appendingPathComponent("fedcba9876543210-orphan.jpg")
        try Data("partial".utf8).write(to: orphanTmp)
        try pngBytes.write(to: orphanPNG)
        try jpegBytes.write(to: orphanJPG)
        check(FileManager.default.fileExists(atPath: orphanTmp.path))
        // Startup sweep via fresh coordinator init.
        let startupSweepCoordinator = makeCoordinator()
        let _: Void = awaitMain { done in startupSweepCoordinator.sweepOrphanedAttachments { done(()) } }
        check(!FileManager.default.fileExists(atPath: orphanTmp.path), "orphan .tmp-* not swept")
        check(!FileManager.default.fileExists(atPath: orphanPNG.path), "orphan .png not swept")
        check(!FileManager.default.fileExists(atPath: orphanJPG.path), "orphan .jpg not swept")
        check(FileManager.default.fileExists(atPath: storeDir.appendingPathComponent("claims.json").path), "orphan sweep must not touch claims.json")
    }
}
`
