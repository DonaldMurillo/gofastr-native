package ios

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestUIKitNotificationReplyDelivery(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount}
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
	// Downgraded hello without inline-reply refuses delivery.
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.BadgeCount}}
	connected = connect()
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply) != nativeui.SupportUnavailable {
		t.Fatal("inline-reply remained available after downgrade")
	}
	if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.BadgeCount) != nativeui.SupportAvailable {
		t.Fatal("badge-count lost on selective inline-reply downgrade")
	}
	send(event, false)
	// Without AppEvents owner, Go strips inline-reply while keeping badge-count.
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
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixturePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, dir, "ios-notifications-checks", "import Foundation\nimport UserNotifications\n"+draftDTOs(t)+iosNotificationSwiftChecks,
		"iOS notification Swift checks do not compile", "iOS notification actions, inline reply, badge count, or hello downgrade regression",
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

const iosNotificationSwiftChecks = `
struct NotificationFixtureBundle: Decodable {
    let withActionsAndBadge: MobileServiceRequest
    let badgeZero: MobileServiceRequest
    let plain: MobileServiceRequest
}

final class FakeNotificationCenter: MobileNotificationCenter {
    var authorized = true
    var authError: Error? = nil
    var addError: Error? = nil
    var authStatus: UNAuthorizationStatus = .authorized
    var requestedIncludeBadge: [Bool] = []
    var categories: Set<UNNotificationCategory> = []
    var addedRequests: [UNNotificationRequest] = []
    var removedPending: [[String]] = []
    var removedDelivered: [[String]] = []
    var onAdd: ((UNNotificationRequest, @escaping (Error?) -> Void) -> Void)? = nil

    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        requestedIncludeBadge.append(includeBadge)
        completion(authorized, authError)
    }

    func getNotificationSettings(completion: @escaping (UNAuthorizationStatus) -> Void) {
        completion(authStatus)
    }

    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        completion(addedRequests.map(\.identifier))
    }

    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        completion(categories)
    }

    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        self.categories = categories
    }

    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        addedRequests.append(request)
        if let onAdd {
            onAdd(request, completion)
        } else {
            completion(addError)
        }
    }

    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        removedPending.append(identifiers)
        addedRequests.removeAll { identifiers.contains($0.identifier) }
    }

    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        removedDelivered.append(identifiers)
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
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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
                coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rOld.status == "completed")
        let oldAdded = center.addedRequests.last!
        let rNew: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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
            coordinator.schedule(reqNoActions, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rNoActions.status == "completed")
        check(center.addedRequests.last?.content.categoryIdentifier == "")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }), "reschedule without actions must clear old category")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }))
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }))

        // 7. Cancel removes category, pending/delivered, and active token (stale reply rejected).
        let rCancelTarget: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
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

        // 9. badgeCount == 0 (clear) and badgeCount == nil (unset), plus out-of-range rejection.
        let rZero: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.badgeZero.notification!, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rZero.status == "completed")
        check(center.requestedIncludeBadge.last == true, "badgeCount=0 must request badge authorization")
        check(center.addedRequests.last?.content.badge == NSNumber(value: 0), "badgeCount=0 must set content.badge=0")

        let rPlain: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.plain.notification!, isCancelled: { false }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPlain.status == "completed")
        check(center.requestedIncludeBadge.last == false, "badgeCount=nil must not request badge authorization")
        check(center.addedRequests.last?.content.badge == nil, "badgeCount=nil must leave content.badge unset")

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
        var cancelledFlag = false
        center.onAdd = { _, finishAdd in
            cancelledFlag = true
            finishAdd(nil)
        }
        let rCancelled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, isCancelled: { cancelledFlag }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rCancelled.status == "cancelled")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }))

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

        // 12. Legacy hello downgrade for inline-reply, badge-count, notifications/v1, and notification-actions/v1.
        let fullCaps: [String: String] = [
            "navigation/v1": "available",
            "editor/v1": "available",
            "lifecycle/v1": "available",
            "notifications/v1": "available",
            "notification-actions/v1": "available",
            "clipboard/v1": "available"
        ]
        let fullOps: [String: [String]] = [
            "notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count"],
            "clipboard/v1": ["write", "read-image", "write-image"]
        ]

        // 12a. Reject only inline-reply -> keeps badge-count and base ops.
        var dropInline = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropInline.downgradeForErrorMessage(#"nativeui: invalid operation "inline-reply" for capability "notifications/v1""#))
        check(dropInline.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count"])
        check(dropInline.capabilities["notification-actions/v1"] == "available")

        // 12b. Reject only badge-count -> keeps inline-reply and base ops.
        var dropBadge = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropBadge.downgradeForErrorMessage(#"nativeui: invalid operation "badge-count" for capability "notifications/v1""#))
        check(dropBadge.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply"])

        // 12c. Generic invalid operation on notifications/v1 -> first drops inline-reply + badge-count, second drops notifications/v1 operations cleanly.
        var dropNotifOps = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == ["status", "schedule", "cancel"])
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == nil)
        check(dropNotifOps.capabilities["notifications/v1"] == "available")
        check(!dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#), "must terminate")

        // 12d. Reject notification-actions/v1 -> drops capability AND inline-reply, keeping badge-count.
        var dropActionsCap = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropActionsCap.downgradeForErrorMessage(#"nativeui: invalid capability "notification-actions/v1""#))
        check(dropActionsCap.capabilities["notification-actions/v1"] == nil)
        check(dropActionsCap.capabilities["notifications/v1"] == "available")
        check(dropActionsCap.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count"])

        // 12e. Very old Go runtime rejecting unknown command JSON -> drops operations & downgradable capabilities including notification-actions/v1.
        var veryOld = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(veryOld.downgrade(commandError: "nativeui: invalid command"))
        check(veryOld.operations.isEmpty)
        check(veryOld.capabilities["notification-actions/v1"] == nil)
        check(veryOld.capabilities["notifications/v1"] == "available")
        check(!veryOld.downgrade(commandError: "nativeui: invalid command"))
    }
}
`
