package ios

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestUIKitSuspensionBeforeStreamActionReply(t *testing.T) {
	route := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Import", Actions: []nativeui.Action{{ID: "pick", Label: "Pick"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", StreamPick: &files.StreamPick{Title: "Open", MaxBytes: 16}}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"pick": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
			t.Error("cancelled picker invoked the import")
			return nativeui.Result{}, nil
		}},
	}
	var commands []string
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
		if command.FileResult != nil {
			commands = append(commands, string(command.FileResult.Status))
		} else if command.Kind == "action" || command.Kind == "complete" {
			commands = append(commands, command.Kind)
		}
	})
	runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "stream")
	settlement := []string{"action", "complete", "cancelled", "complete"}
	if !slices.Equal(commands, slices.Concat(settlement, settlement)) {
		t.Fatalf("stream settlement after suspension = %v", commands)
	}
}

// TestUIKitLiveReadsResumeAfterADialog closes a sheet the renderer did not
// open, as an extension's picker or the undo alert is.
func TestUIKitLiveReadsResumeAfterADialog(t *testing.T) {
	t.Parallel()
	route := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			view := nativeui.Text("One")
			return nativeui.Screen{Title: "Notes", View: &view, Live: &nativeui.Live{Version: "one"}}, nil
		},
		Watch: func(context.Context, nativeui.Request, string) (string, error) { return "one", nil },
	}
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(command nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", command.Kind, reply.Error)
		}
	})
	runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "dialog")
}

// TestUIKitRefusedActionShowsFieldErrors refuses actions on a form whose
// fields do not fit the window, and on a list with collapsed filters.
func TestUIKitRefusedActionShowsFieldErrors(t *testing.T) {
	t.Parallel()
	refuse := func(message string, fields map[string]string) error {
		return &nativeui.ActionError{Code: "validation", Message: message, Fields: fields}
	}
	action := func(err error) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) { return nativeui.Result{}, err }
	}
	const past = "Choose a time in the future."
	mixed := refuse("Check the to-do.", map[string]string{"remind_time": past, "note": "Write less.", "list_state": "The list is closed."})
	form := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			fields := []nativeui.Field{{Key: "title", Label: "To-do", Kind: "text"}, {Key: "note", Label: "Note", Kind: "multiline"}}
			for _, key := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight"} {
				fields = append(fields, nativeui.Field{Key: key, Label: key, Kind: "multiline"})
			}
			fields = append(fields, nativeui.Field{Key: "remind_date", Label: "Reminder date", Kind: "date"},
				nativeui.Field{Key: "remind_time", Label: "Reminder time", Kind: "time"})
			return nativeui.Screen{Title: "Add To-do", Form: &nativeui.Form{Fields: fields},
				Actions: []nativeui.Action{{ID: "past", Label: "Past"}, {ID: "mixed", Label: "Mixed"}, {ID: "plain", Label: "Plain"}, {ID: "ask", Label: "Ask"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"past":  action(refuse(past, map[string]string{"remind_time": past})),
			"mixed": action(mixed),
			"plain": action(refuse("Can't reach the server.", nil)),
			"ask": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Presentation: &nativeui.Presentation{ID: "ask", Kind: nativeui.PresentationSheet, Title: "Add it?",
					Choices: []nativeui.PresentationChoice{{ID: "yes", Label: "Yes"}}}}, nil
			},
		},
		Presentations: map[string]nativeui.Respond{"ask": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
			return nativeui.Result{}, mixed
		}},
	}
	list := nativeui.Route{
		Path: "/controls",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "To-dos", List: &nativeui.List{Rows: []nativeui.Row{{ID: "one", Title: "One", Destination: "/controls"}},
				Filters: []nativeui.Field{{Key: "due_by", Label: "Due", Kind: "date"}}},
				Actions: []nativeui.Action{{ID: "archive", Label: "Archive"}}}, nil
		},
		Actions: map[string]nativeui.Handle{"archive": action(refuse("Check the filters.", map[string]string{"due_by": "Choose a date."}))},
	}
	for name, route := range map[string]nativeui.Route{"form": form, "list": list} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(nativeui.Command, nativeui.Reply) {})
			// A reply without a response keeps the sheet open, as when Go
			// refuses the answer before calling its handler.
			answer := func(payload string) (string, error) {
				data, err := command(payload)
				var sent, reply map[string]any
				if err != nil || json.Unmarshal([]byte(payload), &sent) != nil || sent["kind"] != "respond" {
					return data, err
				}
				if err := json.Unmarshal([]byte(data), &reply); err != nil {
					return "", err
				}
				delete(reply, "response")
				changed, err := json.Marshal(reply)
				return string(changed), err
			}
			runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, answer, "refused-"+name)
		})
	}
}

func TestUIKitFormAndProgressRuntime(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	t.Run("number draft", func(t *testing.T) {
		t.Parallel()
		var submitted []string
		var saved string
		route := nativeui.Route{
			Path: "/controls",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: "Amount",
					Form: &nativeui.Form{
						Fields: []nativeui.Field{{Key: "amount", Label: "Amount", Kind: "number", Value: saved, Number: &nativeui.NumberRange{Max: 5}}},
						Draft:  &nativeui.Draft{Key: "amount"},
					},
					Actions: []nativeui.Action{{ID: "preview", Label: "Preview"}, {ID: "link", Label: "Open link"}, {ID: "save", Label: "Save", Commit: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"preview": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					submitted = append(submitted, request.Values["amount"])
					return nativeui.Result{}, nil
				},
				"link": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "link", OpenURL: &links.Open{URL: "https://example.org/"}}}, nil
				},
				"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					saved = request.Values["amount"]
					submitted = append(submitted, saved)
					return nativeui.Result{Saved: &nativeui.SavedState{Route: "/controls", Values: map[string]string{"amount": saved}}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				"link": func(_ context.Context, request nativeui.Request, _ nativeui.ServiceResult) (nativeui.Result, error) {
					submitted = append(submitted, request.Values["amount"])
					return nativeui.Result{Announcement: "Link opened"}, nil
				},
			},
		}
		store, err := behavior.NewFileDraftStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var previewSnapshots []string
		var previewRequestID string
		command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{Drafts: store}, func(command nativeui.Command, reply nativeui.Reply) {
			if command.Kind == "action" && command.Action == "preview" {
				previewRequestID = command.RequestID
			}
			if reply.Editor != nil && previewRequestID != "" && command.RequestID == previewRequestID {
				previewSnapshots = append(previewSnapshots, reply.Editor.Values["amount"])
			}
		})
		runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "number", "-AppleLocale", "fr_FR")
		if !slices.Equal(previewSnapshots, []string{"1,5", "1,5"}) {
			t.Fatalf("preview action and complete drafts = %q", previewSnapshots)
		}
		if !slices.Equal(submitted, []string{"1.5", "1.5", "1.5"}) {
			t.Fatalf("preview, service and save submissions = %q", submitted)
		}
		if draft, found, err := store.Load(t.Context(), "amount"); err != nil || found {
			t.Fatalf("the commit left a draft: found = %t, draft = %+v, error = %v", found, draft, err)
		}
	})
	t.Run("busy progress reopen", func(t *testing.T) {
		t.Parallel()
		route := nativeui.Route{
			Path: "/controls",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Copy", Progress: &nativeui.Progress{Label: "Copy", Value: 1, Max: 4},
					Live: &nativeui.Live{Version: "one"}}, nil
			},
			Watch: func(context.Context, nativeui.Request, string) (string, error) { return "two", nil },
		}
		var commands []string
		command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{MaxSessions: 1}, func(command nativeui.Command, reply nativeui.Reply) {
			switch {
			case command.Kind == "watch" && reply.Changed:
				commands = append(commands, "changed")
			case command.Kind == "open" && reply.Error != nil && reply.Error.Code == "busy":
				commands = append(commands, "busy")
			}
		})
		runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "progress")
		if !slices.Equal(commands, []string{"changed", "busy", "busy"}) {
			t.Fatalf("live reads and failed reopens = %q", commands)
		}
	})
	t.Run("theme and controls", func(t *testing.T) {
		t.Parallel()
		runUIKitCatalystChecks(t, formControlsUIKitHarness+`
final class ThemeControlsApplication: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = ThemeControlsScene.self
        return configuration
    }
}

final class ThemeControlsScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let window = UIWindow(windowScene: scene as! UIWindowScene)
        self.window = window
        RunLoop.main.perform {
            do {
                try exerciseUIKitFormAndProgressControls(window: window)
                exit(EXIT_SUCCESS)
            } catch {
                FileHandle.standardError.write(Data(("\(error)\n").utf8))
                exit(EXIT_FAILURE)
            }
        }
    }
}

@main
enum FormControlsThemeMain {
    static func main() {
        UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(ThemeControlsApplication.self))
    }
}
`)
	})
}

func formControlsRuntimeCommand(t *testing.T, route nativeui.Route, options nativeui.RuntimeOptions,
	observed func(nativeui.Command, nativeui.Reply)) func(string) (string, error) {
	t.Helper()
	app, err := nativeui.New(route.Path, route)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, options)
	if err != nil {
		t.Fatal(err)
	}
	return func(payload string) (string, error) {
		data, err := runtime.CommandJSON(t.Context(), payload)
		if err != nil {
			return "", err
		}
		var command nativeui.Command
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(payload), &command); err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(data), &reply); err != nil {
			return "", err
		}
		observed(command, reply)
		return data, nil
	}
}

const formControlsRuntimeChecks = `
import UIKit

final class StreamApplication: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: nil, sessionRole: session.role)
        configuration.delegateClass = StreamScene.self
        return configuration
    }
}

final class StreamScene: UIResponder, UIWindowSceneDelegate {
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        RunLoop.main.perform {
            FormControlsRuntimeChecks.run(window: UIWindow(windowScene: scene as! UIWindowScene))
            exit(EXIT_SUCCESS)
        }
    }
}

@main
enum FormControlsRuntimeChecks {
    static func expect(_ condition: Bool, _ message: String) {
        guard condition else {
            FileHandle.standardError.write(Data((message + "\n").utf8))
            exit(EXIT_FAILURE)
        }
    }

    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        expect(ready(), message)
    }

    static func control<T: UIView>(in view: UIView, matching predicate: @escaping (T) -> Bool = { _ in true }) -> T? {
        if let match = view as? T, predicate(match) { return match }
        return view.subviews.lazy.compactMap { control(in: $0, matching: predicate) }.first
    }

    static func send(_ fields: [String: Any], to host: MobileHost) -> MobileReply {
        var reply: MobileReply?
        host.command(fields) { reply = try! $0.get() }
        wait("The runtime did not reply to \(fields["kind"] ?? "")") { reply != nil }
        return reply!
    }

    static func open(_ host: MobileHost) -> NativeScreenController {
        let reply = send(["kind": "open", "route": "/controls"], to: host)
        expect(reply.error == nil, "The runtime refused the screen")
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        return controller
    }

    static func checkNumber(_ host: MobileHost) {
        expect(Locale.current.decimalSeparator == ",", "The test requires a comma-decimal locale")
        let controller = open(host)
        let field: MobileNumberTextField = control(in: controller.view)!
        field.text = "1,5"
        var checkpointed = false
        controller.checkpointForBackground { checkpointed = $0 }
        wait("The runtime did not checkpoint the draft") { checkpointed }
        var settled = false
        host.navigationChanged = { settled = true }
        controller.perform("preview")
        wait("The preview did not complete") { settled }
        expect(field.text == "1,5", "Preview changed the control text")

        let reopened = open(host)
        let restored: MobileNumberTextField = control(in: reopened.view)!
        expect(restored.text == "1,5", "Preview rewrote the stored draft as \(restored.text ?? "")")
        checkServiceReplay(host, field: restored)

        let editing = open(host)
        let editingField: MobileNumberTextField = control(in: editing.view)!
        editingField.text = "1.234,5"
        editing.perform("save")
        wait("Malformed text did not return to editing") { !editing.navigationBlocked }
        let invalid = open(host)
        let invalidField: MobileNumberTextField = control(in: invalid.view)!
        expect(invalidField.text == "1.234,5", "Validation changed the draft")
        invalidField.text = "1,5"
        settled = false
        invalid.perform("save")
        wait("The save did not complete") { settled }
        expect(invalidField.text == "1.5", "The confirmed save did not update the buffer")
        let afterSave: MobileNumberTextField = control(in: open(host).view)!
        expect(afterSave.text == "1.5", "Reopening did not show the saved value")
    }

    static func checkServiceReplay(_ host: MobileHost, field: MobileNumberTextField) {
        let opened = send(["kind": "open", "route": "/controls"], to: host)
        let instance = opened.instance!
        var action: [String: Any] = [
            "kind": "action", "instance": instance, "requestId": "link", "action": "link", "revision": 1,
            "values": ["amount": field.wireValue()], "draftNumbers": ["amount": field.text!],
        ]
        expect(send(action, to: host).error == nil, "The runtime refused the link action")
        action["kind"] = "complete"
        let admitted = send(action, to: host)
        expect(admitted.error == nil && admitted.serviceId != nil, "The service was not admitted")

        var result: [String: Any] = [
            "kind": "service-result", "instance": instance, "requestId": "link-result", "revision": 2,
            "serviceId": admitted.serviceId!, "serviceResult": MobileServiceResult(status: "completed").wire,
            "values": ["amount": field.wireValue()], "draftNumbers": ["amount": field.text!],
        ]
        expect(send(result, to: host).response?.announcement == "Link opened", "The service did not complete")
        expect(send(result, to: host).response?.announcement == "Link opened", "The exact replay lost the service outcome")
        result.removeValue(forKey: "draftNumbers")
        let conflict = send(result, to: host)
        let completed = send(["kind": "complete", "instance": instance, "requestId": "link-result", "revision": 2], to: host)
        expect(completed.editor?.values["amount"] == "1,5", "The service replay rewrote the entered draft")
        expect(conflict.error?.code == "conflict", "The service replay accepted changed draft input")
        expect(send(["kind": "close", "instance": instance], to: host).error == nil, "The settled editor did not close")
        let restored: MobileNumberTextField = control(in: open(host).view)!
        expect(restored.text == "1,5", "The reopened field lost the entered draft after a service replay")
    }

    static func checkProgress(_ host: MobileHost, busyReplies: () -> Int) {
        let controller = open(host)
        let status = control(in: controller.view) { (label: UILabel) in label.accessibilityIdentifier == "native.status" }!
        controller.viewDidAppear(false)
        controller.startProgressWatch(applicationActive: true)
        wait("A busy progress reopen did not pause live reads") { status.text == "Progress could not be refreshed." }
        // Another start on the same appearance must respect the pause.
        controller.startProgressWatch(applicationActive: true)
        controller.viewWillDisappear(false)
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        wait("Reactivation did not retry the failed open") { busyReplies() == 2 }
        expect(controller.title == "Copy", "The displayed progress screen was lost")
    }

    static func checkStream(_ host: MobileHost, window: UIWindow) {
        let controller = open(host)
        window.addSubview(controller.view)
        defer { controller.view.removeFromSuperview() }
        expect(controller.view.window === window, "The picker source must be attached")
        controller.perform("pick")
        expect(controller.navigationBlocked, "The action was not dispatched")
        host.active = false
        host.active = true
        wait("The stale stream did not settle") { !controller.navigationBlocked }
        expect(controller.presentedViewController == nil && !host.foreground.isActive, "The picker remained active")
    }

    static func checkDialog(_ host: MobileHost, window: UIWindow, watches: () -> Int) {
        let controller = open(host)
        window.rootViewController = controller
        window.makeKeyAndVisible()
        wait("The app did not become active, state \(UIApplication.shared.applicationState.rawValue)") { UIApplication.shared.applicationState == .active }
        controller.viewDidAppear(false)
        wait("A live screen must read") { watches() > 1 }
        controller.present(UIViewController(), animated: false)
        wait("The dialog did not open") { controller.presentedViewController != nil }
        RunLoop.main.run(until: Date().addingTimeInterval(1))
        let during = watches()
        RunLoop.main.run(until: Date().addingTimeInterval(1))
        expect(watches() == during, "Live reads must wait for the dialog")
        controller.dismiss(animated: false)
        wait("Live reads must go on after the dialog closes") { watches() > during + 1 }
    }

    static func status(_ controller: UIViewController) -> String? {
        (control(in: controller.view) { (label: UILabel) in label.accessibilityIdentifier == "native.status" })?.text
    }

    static func refuse(_ action: String, on controller: NativeScreenController, status expected: String, spoken: String?) {
        var heard: [String] = []
        controller.announceFailure = { heard.append($0) }
        controller.perform(action)
        expect(controller.navigationBlocked, "\(action) was not dispatched")
        wait("\(action) did not settle") { !controller.navigationBlocked }
        expect(status(controller) == expected, "The status after \(action) is \(status(controller) ?? "missing")")
        expect(heard == (spoken.map { [$0] } ?? []), "VoiceOver heard \(heard) after \(action)")
    }

    static func show(_ controller: NativeScreenController, in window: UIWindow) {
        window.rootViewController = UINavigationController(rootViewController: controller)
        window.makeKeyAndVisible()
        wait("The app did not become active") { UIApplication.shared.applicationState == .active }
        window.layoutIfNeeded()
    }

    static func checkRefusedForm(_ host: MobileHost, window: UIWindow) {
        let past = "Choose a time in the future."
        let controller = open(host)
        show(controller, in: window)
        let title: UITextField = control(in: controller.view) { $0.accessibilityIdentifier == "native.field.title" }!
        title.text = "Past check"
        title.sendActions(for: .editingChanged)
        expect(title.becomeFirstResponder(), "The title did not take the focus")
        let scroll: UIScrollView = control(in: controller.view) { !($0 is UITextView) }!
        func visible(_ identifier: String) -> Bool {
            let found: UIView? = control(in: controller.view) { $0.accessibilityIdentifier == identifier }
            guard let found, !found.isHidden else { return false }
            return scroll.bounds.inset(by: scroll.adjustedContentInset).insetBy(dx: 0, dy: -0.5).contains(found.convert(found.bounds, to: scroll))
        }
        expect(!visible("native.field.remind_time.set"), "The time field must start out of view")
        refuse("past", on: controller, status: past, spoken: past)
        wait("The refused time and its error are not in view") {
            visible("native.field.remind_time.set") && visible("native.field.remind_time.error")
        }
        expect(title.text == "Past check" && title.isFirstResponder, "The refusal changed the text or the focus")

        let all = "Check the to-do.\nNote: Write less.\nReminder time: \(past)\nThe list is closed."
        refuse("mixed", on: controller, status: "Check the to-do.\nThe list is closed.", spoken: all)
        wait("The first field with an error is not in view") { visible("native.field.note") && visible("native.field.note.error") }

        expect(!visible("native.status"), "The message at the form's end must start out of view")
        refuse("plain", on: controller, status: "Can't reach the server.", spoken: "Can't reach the server.")
        wait("The message of a failure without a field is not in view") { visible("native.status") }

        controller.perform("ask")
        wait("The sheet did not open") { controller.presentedViewController?.isBeingPresented == false }
        let table: UITableView = control(in: controller.presentedViewController!.view)!
        table.delegate!.tableView!(table, didSelectRowAt: IndexPath(row: 0, section: 0))
        func answer() -> String? { table.dataSource!.tableView?(table, titleForFooterInSection: 0) ?? nil }
        wait("The refused sheet does not name the fields") { answer() == all }
    }

    static func checkRefusedList(_ host: MobileHost, window: UIWindow) {
        let controller = open(host)
        show(controller, in: window)
        // The error's field is inside the collapsed filters. The alert speaks for itself.
        let all = "Check the filters.\nDue: Choose a date."
        refuse("archive", on: controller, status: all, spoken: nil)
        wait("No alert explains the refusal") { controller.presentedViewController is UIAlertController }
        expect((controller.presentedViewController as! UIAlertController).message == all, "The alert shows another text")
    }

    static func main() {
        if ["stream", "dialog", "refused-form", "refused-list"].contains(CommandLine.arguments[1]) {
            UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(StreamApplication.self))
        } else { run() }
    }

    static func run(window: UIWindow? = nil) {
        let pipe = NSLock()
        var failedOpens = 0
        var watches = 0
        let mode = CommandLine.arguments[1]
        let dialog = mode == "dialog"
        let refused = mode.hasPrefix("refused-")
        var dropActionReply = false
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/controls" },
            render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in preconditionFailure() },
            command: { wire in
                try pipe.withLock {
                    if wire.contains("\"watch\"") { watches += 1 }
                    FileHandle.standardOutput.write(Data((wire + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    if dropActionReply, let fields = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as? [String: Any], fields["kind"] as? String == "action" {
                        throw URLError(.networkConnectionLost)
                    }
                    if (try? JSONDecoder().decode(MobileReply.self, from: Data(reply.utf8)))?.error?.code == "busy" {
                        failedOpens += 1
                    }
                    return reply
                }
            }))
        let capabilities = refused ? ["navigation/v1", "editor/v1", "presentation/v1"] : dialog ? ["view/v1", "navigation/v1", "editor/v1", "live/v1"] : window == nil ? ["number-field/v1", "navigation/v1", "editor/v1", "drafts/v1", "progress/v1", "live/v1", "open-url/v1"]
                                         : ["navigation/v1", "editor/v1", "files/v1"]
        let negotiation = MobileHelloNegotiation(capabilities: Dictionary(uniqueKeysWithValues: capabilities.map { ($0, "available") }),
                                                 operations: window == nil || dialog || refused ? [:] : ["files/v1": ["stream"]])
        var connected = false
        host.connect(negotiation) { connected = (try? $0.get().connection) != nil }
        wait("The runtime did not negotiate capabilities") { connected }
        if CommandLine.arguments[1] == "number" { checkNumber(host) }
        else if let window, mode == "refused-form" { checkRefusedForm(host, window: window) }
        else if let window, refused { checkRefusedList(host, window: window) }
        else if let window, dialog { checkDialog(host, window: window) { pipe.withLock { watches } } }
        else if let window {
            checkStream(host, window: window)
            pipe.withLock { dropActionReply = true }
            checkStream(host, window: window)
        }
        else { checkProgress(host) { pipe.withLock { failedOpens } } }
    }
}
`
