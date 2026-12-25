package ios

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
)

func TestComponentsWireRoutesAndState(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	arguments := append([]string{"-O"}, swiftSources(t, directory, Sources, rendererSourceFiles...)...)
	compileRunChecks(t, directory, "component-checks", "import Foundation\n"+draftDTOs(t)+componentChecks,
		"component checks do not compile", "wire, selection, date, route, or metadata regression", arguments, nil)
}

func TestComponentsUIKitOptimizedCompiles(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	arguments := uikitSimulatorArguments(t, directory,
		"-O", "-j", strconv.Itoa(swiftcheck.Jobs()), "-parse-as-library", "-emit-library", "-module-name", "GofastrComponentsChecks",
		"-emit-module", "-emit-module-path", filepath.Join(directory, "GofastrComponentsChecks.swiftmodule"))
	arguments = append(arguments, swiftDirectorySources(t, directory, Sources)...)
	arguments = append(arguments, "-o", filepath.Join(directory, "libGofastrComponentsChecks.dylib"))
	requireXcrun(t, "binding-independent optimized UIKit library does not compile/link", arguments...)
	client := filepath.Join(directory, "PublicServiceClient.swift")
	if err := os.WriteFile(client, []byte(`
import UIKit
import GofastrComponentsChecks
func usePublicServiceRunner(_ presenter: UIViewController, route: @escaping (String) -> Bool, request: String, completion: @escaping (String) -> Void) {
    let runner = GofastrServiceRunner(presenter: presenter, openRoute: route)
    let capabilities: [String: String] = GofastrServiceRunner.capabilities()
    precondition(!capabilities.isEmpty)
    runner.perform(requestJSON: request, completion: completion)
    runner.cancel()
}
func usePublicRendererLifecycle(_ renderer: GofastrNativeRenderer, completion: @escaping (Bool) -> Void) {
    renderer.checkpoint()
    renderer.checkpoint(completion: completion)
    renderer.suspend()
    renderer.resume()
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	clientArguments := uikitSimulatorArguments(t, directory, "-typecheck", "-parse-as-library", "-I", directory)
	requireXcrun(t, "public runner interface cannot be reused by a separate hosted/native module", append(clientArguments, client)...)
}

func TestComponentsUIKitContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`public func openURL(_ url: URL) -> Bool`, `public func checkpoint()`, `MobileLocalRoute.normalize(url)`, `return queue.sync`, `backend.render(route, "{}")`,
			`openReadOnlyRefresh(keeping: \.list, values: queryValues`, `host.render(screen.route, values: queryValues)`, `refreshedValues(values, authoritative: model.values)`, `selection.wire`, `selection.reset()`, `selection.reconcile(list.orderedRows)`,
			`listQuery[paging.key] = next`, `listQuery[paging.key] = ""`, `"native.load-more"`, `"native.select.\(row.id)"`,
			`extraValues: ["row": identifier]`, `leadingSwipeActionsConfigurationForRowAt`, `trailingSwipeActionsConfigurationForRowAt`,
			`configuration.performsFirstActionWithFullSwipe = declared.first?.allowsFullSwipe == true`, `showFieldErrors(editor?.fields ?? error.fields ?? [:])`,
			`if field.disabled == true { result[field.key] = field.value }`, `text.markedTextRange == nil`, `current == self.bufferRevision`, `navigationStillSafe`,
			`"native.list-empty"`, `screen.list?.displaySectionCount ?? 0`, `screen.list?.numberOfRows(inSection: section) ?? 0`, `screen.list?.row(section: indexPath.section, row: indexPath.row)`, `sizeListFooter()`, `table?.backgroundView = nil`,
			`struct MobileComposer: Decodable`, `final class MobileComposerBar: UIView, UITextFieldDelegate`, `"native.composer.input"`, `"native.composer.send"`, `scrollContentToBottom(animated:`, `refreshComponents()`,
			`screen.filePreview == nil`, `let targetRevision = host.mutationRevision`, `"kind": "render-screen"`, `syncComposer(`, `shouldAutoScrollOnRefresh(`, `inlinePredictionType = .no`, `!sending && !isDisabled`, `composerBar?.setBusy(value)`,
		},
		"GofastrFieldControl.swift": {
			`UISwitch()`, `UIDatePicker()`, `select.menu = UIMenu(children: options)`, `option.disabled == true ? [.disabled] : []`,
			`set.addTarget(self, action: #selector(dateStarted), for: .touchUpInside)`, `picker.setDate(MobileFieldDate.start(), animated: false)`,
			`toggle.isOn ? "true" : "false"`, `"native.field.\(field.key)"`, `"native.row-action.\(row.id).\(action.id)"`, `preferredFont(forTextStyle: .body)`,
		},
		"GofastrNavigation.swift": {
			`UITabBarController`, `UINavigationController(rootViewController: placeholder)`, `"native.tab.\(tab.id)"`,
			`screen.prepareForNavigation`, `openRestorationRoute`, `self.host.open(route, completion: completion)`, `self.navigations[index].tabBarItem.isEnabled = false`,
			`MobileNavigationMetadata.maximumDepth`, `MobileNavigationMetadata.maximumTabs`, `hasUncertainEditor`, `MobileRestorationSafety.canOpen`, `view.isUserInteractionEnabled = false`,
			`"compose": "square.and.pencil"`, `"share": "square.and.arrow.up"`, `UIImage(systemName: "square.grid.2x2")`, `placeholder.title = tab.label`,
		},
	}, "%s lost component/lifecycle contract")
	// TestUIKitComposerRuntime drives the protocol pop path; every pop and
	// dismiss path must use the same committing-only staleness decision.
	source, err := Sources.ReadFile("GofastrNative.swift")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(source), `if MobileRevealRefresh.navigationMarksMutation(navigation.kind, committing: committed) { host.mutationRevision += 1 }`); got != 4 {
		t.Errorf("pop/dismiss paths using the committing-only staleness decision = %d, want 4", got)
	}
	if strings.Count(string(source), "host.mutationRevision += 1") != 6 {
		t.Errorf("GofastrNative.swift gained or lost a mutationRevision bump; update the reveal refresh policy and its checks")
	}
}

const componentChecks = `
@main
enum ComponentChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let oldField = try decoder.decode(MobileField.self, from: Data(#"{"key":"body","label":"Body","value":"keep IME","kind":"multiline"}"#.utf8))
        precondition(oldField.options == nil && oldField.disabled == nil && oldField.required == nil)
        let field = try decoder.decode(MobileField.self, from: Data(#"{"key":"tag","label":"Tag","value":"work","kind":"select","required":true,"disabled":false,"options":[{"value":"work","label":"Work"},{"value":"locked","label":"Locked","disabled":true}]}"#.utf8))
        precondition(field.required == true && field.disabled == false)
        precondition(field.options?.first?.value == "work" && field.options?.last?.disabled == true)
        for kind in ["text", "multiline", "toggle", "select", "date", "time"] {
            let encoded = #"{"key":"field","label":"Field","value":"","kind":"KIND"}"#.replacingOccurrences(of: "KIND", with: kind)
            let decoded = try decoder.decode(MobileField.self, from: Data(encoded.utf8))
            precondition(decoded.kind == kind)
        }

        let oldRow = try decoder.decode(MobileRow.self, from: Data(#"{"id":"record-a","title":"A","destination":"/notes/a"}"#.utf8))
        let row = try decoder.decode(MobileRow.self, from: Data(#"{"id":"record-b","title":"B","destination":"/notes/b","disabled":false,"leadingActions":[{"id":"pin","label":"Pin","fullSwipe":true}],"trailingActions":[{"id":"trash","label":"Trash","role":"destructive","fullSwipe":true}]}"#.utf8))
        let locked = try decoder.decode(MobileRow.self, from: Data(#"{"id":"locked","title":"Locked","destination":"","disabled":true}"#.utf8))
        precondition(oldRow.disabled == nil && oldRow.actions.isEmpty)
        precondition(row.leadingActions?.first?.allowsFullSwipe == true)
        precondition(row.trailingActions?.first?.allowsFullSwipe == false, "destructive full swipe remains prohibited even for bad input")
        let selection = try decoder.decode(MobileListSelection.self, from: Data(#"{"key":"picked","selected":["record-b","record-b"],"maximum":2}"#.utf8))
        var state = MobileListSelectionState(selection)
        precondition(state.selected == ["record-b"] && state.wire == #"["record-b"]"#)
        precondition(!state.toggle(locked, maximum: 2))
        precondition(state.toggle(oldRow, maximum: 2))
        precondition(state.wire == #"["record-a","record-b"]"#)
        state.reconcile([row, oldRow])
        precondition(state.wire == #"["record-a","record-b"]"#, "stable IDs survive row reorder and pending snapshots")
        let third = try decoder.decode(MobileRow.self, from: Data(#"{"id":"third","title":"Third","destination":""}"#.utf8))
        precondition(!state.toggle(third, maximum: 2))
        precondition(state.toggle(row, maximum: 2))
        precondition(state.toggle(third, maximum: 0))
        state.reconcile([third])
        precondition(state.selected == ["third"], "deleted IDs must not be resubmitted")
        state.reset()
        precondition(state.wire == "[]")
        precondition(MobileListSelectionState(nil).selected.isEmpty)

        let screen = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/notes","title":"Notes","activeTab":"notes","tabs":[{"id":"notes","label":"Notes","route":"/notes","icon":"notes"},{"id":"files","label":"Files","route":"/files"}],"list":{"rows":[],"filters":[{"key":"archived","label":"Archived","kind":"toggle","value":"false"}],"selection":{"key":"selected","selected":[],"maximum":10},"paging":{"key":"cursor","next":"next-token","label":"More notes"}}}"#.utf8))
        precondition(screen.tabs?.count == 2 && screen.activeTab == "notes")
        precondition(screen.list?.filters?.first?.kind == "toggle")
        precondition(screen.list?.paging?.next == "next-token")
        let list = try decoder.decode(MobileList.self, from: Data(#"{"rows":[],"searchKey":"q","filters":[{"key":"archived","label":"Archived","kind":"toggle","value":"false"}],"selection":{"key":"selected"},"paging":{"key":"cursor"}}"#.utf8))
        let staleValues = ["q": "edited locally", "archived": "true", "cursor": "page-2", "selected": #"["deleted-record"]"#, "row": "deleted-record", "undo": "old-token"]
        let query = list.queryValues(staleValues)
        precondition(query == ["q": "edited locally", "archived": "true", "cursor": "page-2"], "read refresh must not submit deleted selection, row action context, or stale undo metadata")
        let refreshed = list.refreshedValues(query, authoritative: ["q": "edited locally", "undo": "fresh-token", "selected": "[]"])
        precondition(refreshed["undo"] == "fresh-token" && refreshed["row"] == nil)
        precondition(refreshed["cursor"] == "page-2" && refreshed["archived"] == "true", "legacy partial values must not reset live queries or accumulated pages")
        let withoutUndo = list.refreshedValues(refreshed, authoritative: ["selected": "[]"])
        precondition(withoutUndo["undo"] == nil && withoutUndo["selected"] == "[]", "removed authoritative action metadata must disappear")
        precondition(list.refreshedValues(query, authoritative: ["cursor": "canonical-page"])["cursor"] == "canonical-page")
        let oldScreen = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/notes","title":"Notes","list":{"rows":[]}}"#.utf8))
        precondition(oldScreen.tabs == nil && oldScreen.activeTab == nil && oldScreen.list?.filters == nil && oldScreen.composer == nil)
        let composerScreen = try decoder.decode(MobileScreen.self, from: Data(##"{"route":"/chat/1","title":"#Launch","text":"Hi","composer":{"action":"send","valueKey":"body","placeholder":"Message #Launch…","sendLabel":"Send","autoScroll":true}}"##.utf8))
        precondition(composerScreen.composer?.action == "send" && composerScreen.composer?.valueKey == "body" && composerScreen.composer?.autoScroll == true)
        let oldResponse = try decoder.decode(MobileResponse.self, from: Data(#"{"version":1}"#.utf8))
        precondition(oldResponse.screen == nil && oldResponse.files == nil)

        for value in ["2024-02-29", "2026-11-05", "2000-01-01"] {
            let date = MobileFieldDate.parse(value, kind: "date")!
            precondition(MobileFieldDate.formatter("date").string(from: date) == value)
        }
        for value in ["", "2026-02-29", "2026-13-01", "2026-1-1", "2026-11-05T12:00:00Z"] {
            precondition(MobileFieldDate.parse(value, kind: "date") == nil)
        }
        for value in ["00:00", "09:05", "23:59"] {
            let date = MobileFieldDate.parse(value, kind: "time")!
            precondition(MobileFieldDate.formatter("time").string(from: date) == value)
        }
        for value in ["", "24:00", "12:60", "9:05", "12:05:00"] {
            precondition(MobileFieldDate.parse(value, kind: "time") == nil)
        }
        let newYear = ISO8601DateFormatter().date(from: "2026-01-01T03:07:30Z")!
        for (zone, day, time) in [("America/New_York", "2025-12-31", "22:07"), ("Asia/Kolkata", "2026-01-01", "08:37"), ("UTC", "2026-01-01", "03:07")] {
            let start = MobileFieldDate.start(at: newYear, in: TimeZone(identifier: zone)!)
            precondition(MobileFieldDate.formatter("date").string(from: start) == day && MobileFieldDate.formatter("time").string(from: start) == time)
        }

        for (url, expected) in [
            ("notesapp://notes/new?tag=work", "/notes/new?tag=work"),
            ("notesapp://files", "/files"),
            ("notesapp:/notes?tag=work", "/notes?tag=work"),
            ("notesapp:/", "/"),
            ("/notes?term=hello%20world", "/notes?term=hello%20world"),
            ("/", "/")
        ] { precondition(MobileLocalRoute.normalize(URL(string: url)!) == expected, url) }
        for url in ["https://notes/new", "http://notes", "file:///notes", "mailto:a@example.com", "notesapp:notes", "notesapp:/%2fexternal", "notesapp://user@notes/new", "notesapp://notes:22/new", "notesapp://notes/new#effect", "//external/notes", "notes", "notesapp://notes/../files", "notesapp://notes/%2e%2e/files", "notesapp://notes/%2Ffiles", "/notes?value=%0a"] {
            precondition(MobileLocalRoute.normalize(URL(string: url)!) == nil, url)
        }
        for route in ["/notes/%", "/notes/%xz", "/notes//new", "/notes/./new", "/notes/../new", "/notes/\\new", "/notes\n", "/notes/%3fnew", String(repeating: "/", count: 2050)] {
            precondition(MobileLocalRoute.validate(route) == nil, route)
        }
        let tab = screen.tabs!.first!
        let metadata = MobileNavigationMetadata(version: 1, activeTab: "notes", stacks: ["notes": ["/notes", "/notes/a"]])
        precondition(metadata.routes(for: tab) == ["/notes", "/notes/a"])
        let encoded = try JSONEncoder().encode(metadata)
        let object = try JSONSerialization.jsonObject(with: encoded) as! [String: Any]
        precondition(Set(object.keys) == ["version", "activeTab", "stacks"], "persist only route metadata, never fields, effects, requests, or pending writes")
        let decodedMetadata = try decoder.decode(MobileNavigationMetadata.self, from: encoded)
        precondition(decodedMetadata.routes(for: tab) == ["/notes", "/notes/a"])
        for routes in [["/files", "/notes/a"], Array(repeating: "/notes", count: 7)] {
            precondition(MobileNavigationMetadata(version: 1, activeTab: "notes", stacks: ["notes": routes]).routes(for: tab) == ["/notes"])
        }
        precondition(MobileNavigationMetadata(version: 2, activeTab: "notes", stacks: metadata.stacks).routes(for: tab) == ["/notes"])
        precondition(MobileNavigationMetadata(version: 1, activeTab: "notes", stacks: ["notes": ["/notes", "https://bad", "/notes/b"]]).routes(for: tab) == ["/notes"])
        precondition(MobileNavigationMetadata(version: 1, activeTab: "notes", stacks: ["notes": ["/notes", "/notes/a", "/notes/a"]]).routes(for: tab) == ["/notes", "/notes/a"])
    }
}
`
