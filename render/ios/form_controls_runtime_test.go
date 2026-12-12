package ios

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestUIKitFormAndProgressRuntime(t *testing.T) {
	requireSwift(t)
	t.Run("number draft", func(t *testing.T) {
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
					Actions: []nativeui.Action{{ID: "preview", Label: "Preview"}, {ID: "save", Label: "Save", Commit: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"preview": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					submitted = append(submitted, request.Values["amount"])
					return nativeui.Result{}, nil
				},
				"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
					saved = request.Values["amount"]
					submitted = append(submitted, saved)
					return nativeui.Result{Saved: &nativeui.SavedState{Route: "/controls", Values: map[string]string{"amount": saved}}}, nil
				},
			},
		}
		store, err := behavior.NewFileDraftStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var previewSnapshots []string
		command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{Drafts: store}, func(command nativeui.Command, reply nativeui.Reply) {
			if reply.Editor != nil && (command.Kind == "action" && command.Action == "preview" ||
				command.Kind == "complete" && reply.Editor.Dirty) {
				previewSnapshots = append(previewSnapshots, reply.Editor.Values["amount"])
			}
		})
		runUIKitCatalystCommandChecks(t, formControlsRuntimeChecks, command, "number", "-AppleLocale", "fr_FR")
		if !slices.Equal(previewSnapshots, []string{"1,5", "1,5"}) {
			t.Fatalf("preview action and complete drafts = %q", previewSnapshots)
		}
		if !slices.Equal(submitted, []string{"1.5", "1.5"}) {
			t.Fatalf("preview and save submissions = %q", submitted)
		}
		if draft, found, err := store.Load(t.Context(), "amount"); err != nil || found {
			t.Fatalf("the commit left a draft: found = %t, draft = %+v, error = %v", found, draft, err)
		}
	})
	t.Run("busy progress reopen", func(t *testing.T) {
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

    static func open(_ host: MobileHost) -> NativeScreenController {
        var reply: MobileReply?
        host.open("/controls") { reply = try! $0.get() }
        wait("The runtime did not open the screen") { reply != nil }
        expect(reply?.error == nil, "The runtime refused the screen")
        let controller = NativeScreenController(reply!.screen!, host: host, reply: reply!)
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
        restored.text = "1.234,5"
        reopened.perform("save")
        wait("Malformed text did not return to editing") { !reopened.navigationBlocked }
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

    static func main() {
        let pipe = NSLock()
        var failedOpens = 0
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/controls" },
            render: { _, _ in #"{"version":1}"# }, dispatch: { _, _, _ in preconditionFailure() },
            command: { wire in
                try pipe.withLock {
                    FileHandle.standardOutput.write(Data((wire + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    if (try? JSONDecoder().decode(MobileReply.self, from: Data(reply.utf8)))?.error?.code == "busy" {
                        failedOpens += 1
                    }
                    return reply
                }
            }))
        let capabilities = ["number-field/v1", "navigation/v1", "editor/v1", "drafts/v1", "progress/v1", "live/v1"]
        let negotiation = MobileHelloNegotiation(capabilities: Dictionary(uniqueKeysWithValues: capabilities.map { ($0, "available") }),
                                                 operations: [:])
        var connected = false
        host.connect(negotiation) { connected = (try? $0.get().connection) != nil }
        wait("The runtime did not negotiate capabilities") { connected }
        if CommandLine.arguments[1] == "number" { checkNumber(host) }
        else { checkProgress(host) { pipe.withLock { failedOpens } } }
    }
}
`
