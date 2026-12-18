package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestPushInboxCallbackWiring(t *testing.T) {
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	for _, check := range []struct {
		name, end string
		tokens    []string
	}{
		{"func handleSceneNotificationResponse(", "static func record(", []string{`guard enabled, response.actionIdentifier == UNNotificationDefaultActionIdentifier,
              response.notification.request.trigger is UNPushNotificationTrigger else { return }
        MobileNotificationRouter.shared.handleDefaultTap(response.notification)`}},
		{"static func record(", "public static func didRegister(", []string{`do { try inbox.append(message) }
            catch { NSLog("Could not save a push inbox entry.") }`}},
		{"static func perform(_ request: MobilePushRequest", "private static func observe(includeToken:", []string{`if request.operation == "next" || request.operation == "acknowledge" {
            inboxQueue.async {
                do {
                    let message = try inbox.perform(request)
                    observe(includeToken: false) { state in`}},
		{"private static func observe(includeToken:", "\n}", []string{`token: includeToken && registered && !token.isEmpty ? token : nil`}},
		{"didReceive response: UNNotificationResponse", "willPresent notification:", []string{
			`if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            handleDefaultTap(response.notification)`,
			`guard !(response.notification.request.trigger is UNPushNotificationTrigger) else { forward(); return }
        handleLocalActionResponse(response)`,
		}},
		{"willPresent notification: UNNotification", "func handleLocalActionResponse(", []string{
			"callback: .foreground", "GofastrPush.record(observation.inboxMessage)",
			`if !(request.trigger is UNPushNotificationTrigger), request.identifier.hasPrefix(Self.prefix), request.content.badge != nil {
                    completionHandler([.banner, .sound, .badge])
                } else {
                    completionHandler([.banner, .sound])`,
		}},
		{"func handleDefaultTap(", "private func observe(_ notification:", []string{"callback: .defaultTap", "GofastrPush.record(observation.inboxMessage)", `guard let route = observation.tapRoute else { completion(false); return }`, `self.routes.enqueue(route, remoteIdentifier: tapID)
                self.flush()`}},
		{"private func observe(_ notification:", "\n}", []string{"request.trigger is UNPushNotificationTrigger", "pushEnabled: GofastrPush.enabled", "date: notification.date"}},
	} {
		t.Run(check.name, func(t *testing.T) {
			_, after, ok := strings.Cut(runner, check.name)
			body, _, end := strings.Cut(after, check.end)
			if !ok || !end {
				t.Fatal("callback boundary missing")
			}
			requireTokens(t, body, "missing push callback wiring", check.tokens...)
			switch check.name {
			case "willPresent notification: UNNotification":
				if strings.Contains(body, "routes.") {
					t.Fatal("foreground delivery can enqueue a route")
				}
			case "static func record(":
				if strings.Count(body, "NSLog(") != 1 || strings.Contains(body, `\(`) || strings.Contains(body, "%@") {
					t.Fatal("record must emit only a fixed diagnostic without notification data")
				}
			}
		})
	}
	t.Run("private storage", func(t *testing.T) {
		requireTokens(t, runner, "push inbox must use private app support storage",
			`private static let inbox = MobilePushInbox(directory: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("gofastr-push", isDirectory: true))`,
		)
		inbox := readSource(t, Sources, "GofastrPushInbox.swift")
		requireTokens(t, inbox, "push inbox must be excluded from backup and use iOS file protection",
			`values.isExcludedFromBackup = true
        try url.setResourceValues(values)`,
			`#if os(iOS)
        try data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])`,
		)
	})
}

func TestPushInboxSwiftCallbacks(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	resultFile := filepath.Join(dir, "result.json")
	compileRunChecks(t, dir, "push-inbox-checks", pushInboxChecks,
		"push inbox callback checks do not compile", "push inbox callback or storage behavior",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{dir, resultFile})
	encoded, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	var result nativeui.ServiceResult
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != nativeui.EffectCompleted || result.Push == nil || result.Push.Message == nil {
		t.Fatalf("Swift next omitted the shared push result: %s", encoded)
	}
	if err := (push.Request{Operation: push.Next}).Accept(*result.Push); err != nil {
		t.Fatalf("Swift next result failed Go validation: %v", err)
	}
	if got := result.Push; got.Provider != push.ProviderAPNs || got.Token != "" || len(got.Message.Data) != 0 || got.Message.Route != "/notes/one?from=push" {
		t.Fatalf("unexpected Swift next result: %s", encoded)
	}
}

const pushInboxChecks = `import Foundation

@main struct PushInboxChecks {
    static func check(_ condition: Bool, line: Int = #line) {
        precondition(condition, "Swift push inbox check failed at line \(line)")
    }

    static func rejects(_ operation: () throws -> Void, line: Int = #line) {
        do { try operation() } catch { return }
        preconditionFailure("Expected a failure at line \(line)")
    }

    static func observation(_ callback: MobileNotificationObservation.Callback, request: String = "private-system-id",
                            time: Double = 1, route: String = "/notes/one?from=push", remote: Bool = true,
                            enabled: Bool = true, title: String = "Alert 🚀", body: String = "First line\nSecond line") -> MobileNotificationObservation {
        MobileNotificationObservation(callback, remote: remote, pushEnabled: enabled, requestIdentifier: request,
            date: Date(timeIntervalSinceReferenceDate: time), title: title, body: body, userInfo: [
                "gofastr.route": route, "secret": "private-custom-value", "gofastr.data": ["private": "nested-secret"],
                "aps": ["alert": ["subtitle": "private-subtitle"], "badge": 9], "token": "private-token"
            ])
    }

    static func main() throws {
        let directory = URL(fileURLWithPath: CommandLine.arguments[1]).appendingPathComponent("inbox")
        let inbox = MobilePushInbox(directory: directory)
        let next = MobilePushRequest(operation: "next")
        check(try inbox.perform(next) == nil)

        let foreground = observation(.foreground)
        check(foreground.presentsInForeground && foreground.tapRoute == nil)
        let first = foreground.inboxMessage!
        try inbox.append(first)
        check(try inbox.perform(next) == first)
        check(try MobilePushInbox(directory: directory).perform(next) == first)
        check(first.title == "Alert 🚀" && first.body == "First line\nSecond line")
        let state = MobilePushState(permission: "authorized", registered: true, message: first)
        try next.accept(state)
        rejects { try MobilePushRequest(operation: "status").accept(state) }
        rejects { try next.accept(MobilePushState(permission: "authorized", registered: true, token: "aabb")) }
        rejects { try MobilePushRequest(operation: "next", identifier: first.identifier).validate() }
        let result = MobileServiceResult(status: "completed", push: state).json
        let persisted = try String(contentsOf: directory.appendingPathComponent("inbox.json"), encoding: .utf8)
        for value in [result, persisted] {
            for privateField in ["private-system-id", "private-custom-value", "nested-secret", "private-subtitle", "private-token", "gofastr.data", "aps", "badge"] {
                check(!value.contains("\"" + privateField + "\""))
            }
        }
        try Data(result.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))

        let warmTap = observation(.defaultTap, title: "Updated presentation")
        check(warmTap.tapRoute == first.route && !warmTap.presentsInForeground)
        check(warmTap.inboxMessage!.identifier == first.identifier)
        try inbox.append(warmTap.inboxMessage!)
        check(try inbox.perform(next) == first)
        let acknowledge = MobilePushRequest(operation: "acknowledge", identifier: first.identifier)
        _ = try inbox.perform(acknowledge)
        _ = try inbox.perform(acknowledge)
        try MobilePushInbox(directory: directory).append(warmTap.inboxMessage!)
        check(try inbox.perform(next) == nil)
        rejects { _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: "../private")) }

        let reopenedInbox = MobilePushInbox(directory: directory)
        let warmRoutes = MobileNotificationRouteQueue()
        warmRoutes.enqueue(warmTap.tapRoute!, remoteIdentifier: warmTap.inboxMessage!.identifier)
        warmRoutes.flush { _ in false }
        check(warmRoutes.pending == first.route)
        var opened: [String] = []
        warmRoutes.flush { opened.append($0); return true }
        check(warmRoutes.pending == nil && opened == [first.route!])

        // A cold launch's first observation can be the tap. The same tap can
        // reach both scene connection and the notification-center delegate.
        let coldTap = observation(.defaultTap, time: 2, route: "/notes/cold")
        check(coldTap.inboxMessage!.identifier != first.identifier)
        let coldRoutes = MobileNotificationRouteQueue()
        for _ in 0..<2 {
            try reopenedInbox.append(coldTap.inboxMessage!)
            coldRoutes.enqueue(coldTap.tapRoute!, remoteIdentifier: coldTap.inboxMessage!.identifier)
            coldRoutes.flush(nil)
        }
        check(try reopenedInbox.perform(next) == coldTap.inboxMessage)
        coldRoutes.flush { opened.append($0); return true }
        coldRoutes.enqueue(coldTap.tapRoute!, remoteIdentifier: coldTap.inboxMessage!.identifier)
        coldRoutes.flush { opened.append($0); return true }
        check(opened == [first.route!, "/notes/cold"] && coldRoutes.pending == nil)
        _ = try reopenedInbox.perform(MobilePushRequest(operation: "acknowledge", identifier: coldTap.inboxMessage!.identifier))
        check(try reopenedInbox.perform(next) == nil)

        let reminder = observation(.foreground, request: "gofastr.notification.reminder", remote: false)
        check(reminder.inboxMessage == nil && reminder.presentsInForeground)
        check(observation(.defaultTap, remote: false).inboxMessage == nil)
        check(observation(.foreground, enabled: false).inboxMessage == nil)
        let invalid = observation(.defaultTap, route: "https://example.com/private")
        check(invalid.tapRoute == nil && invalid.inboxMessage?.route == nil && invalid.inboxMessage?.title == "Alert 🚀")
        check(!observation(.foreground, route: "").presentsInForeground)
        check(!observation(.foreground, request: "gofastr.notification.x", route: "").presentsInForeground)
        let malformed = observation(.foreground, route: "", title: "Control\ncharacter", body: "nul\0byte")
        check(malformed.inboxMessage == nil)
        let oversized = observation(.foreground, title: String(repeating: "é", count: 101), body: String(repeating: "🚀", count: 1025))
        check(oversized.inboxMessage?.title == nil && oversized.inboxMessage?.body == nil && oversized.inboxMessage?.route == first.route)

        let overflow = (0...MobilePushInbox.capacity).map { observation(.foreground, time: Double($0 + 10)).inboxMessage! }
        for message in overflow { try inbox.append(message) }
        try inbox.append(overflow[0]) // A duplicate of an evicted notification stays evicted.
        _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: String(repeating: "f", count: 32)))
        for expected in overflow.dropFirst() {
            check(try inbox.perform(next) == expected)
            _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: expected.identifier))
        }
        check(try inbox.perform(next) == nil)
        for offset in 0...MobilePushInbox.recentCapacity {
            let message = observation(.foreground, time: Double(offset + 100)).inboxMessage!
            try inbox.append(message)
            try inbox.acknowledge(message.identifier)
        }
        try inbox.append(first) // The bounded deduplication window has moved on.
        check(try inbox.perform(next) == first)

        let file = directory.appendingPathComponent("inbox.json")
        let valid = try Data(contentsOf: file)
        let corrupt = Data("invalid snapshot".utf8)
        try corrupt.write(to: file)
        rejects { _ = try inbox.perform(next) }
        rejects { _ = try inbox.perform(acknowledge) }
        rejects { try inbox.append(coldTap.inboxMessage!) }
        check(try Data(contentsOf: file) == corrupt)
        try valid.write(to: file)
        check(try inbox.perform(next) == first)

        let blocked = directory.appendingPathComponent("blocked")
        try Data().write(to: blocked)
        let blockedInbox = MobilePushInbox(directory: blocked)
        rejects { try blockedInbox.append(first) }
        try FileManager.default.removeItem(at: blocked)
        try blockedInbox.append(first)
        check(try blockedInbox.perform(next) == first)
    }
}
`
