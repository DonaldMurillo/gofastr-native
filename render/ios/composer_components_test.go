package ios

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

//gofastr:ci-uikit
func TestUIKitComposerRuntime(t *testing.T) {
	t.Parallel()
	runUIKitCatalystChecks(t, composerRuntimeChecks)
}

//gofastr:no-ci
func TestUIKitComposerImagePasteService(t *testing.T) {
	t.Parallel()
	const paste = "composer_paste_image"
	var results []nativeui.ServiceResult
	route := nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			c := &nativeui.Composer{Action: "send", Multiline: true, ImagePaste: &nativeui.ComposerImagePaste{
				Action: "attach", Values: map[string]string{"target": "one"},
			}}
			return nativeui.Screen{Title: "Chat", Text: "Welcome", Composer: c}, nil
		},
		Actions: map[string]nativeui.Handle{
			"attach": func(_ context.Context, r nativeui.Request) (nativeui.Result, error) {
				if len(r.Values) != 1 || r.Values["target"] != "one" {
					t.Errorf("paste must submit only its target, got %v", r.Values)
				}
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: paste, Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}}}, nil
			},
			"send": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				t.Error("paste sent the draft")
				return nativeui.Result{}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{paste: func(_ context.Context, r nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
			if r.Service == nil || r.Service.Commit || len(r.ServiceValues) != 1 || r.ServiceValues["target"] != "one" {
				t.Error("paste continuation lost the admitted draft target or committed the draft")
			}
			results = append(results, result)
			return nativeui.Result{}, nil
		}},
	}
	command := formControlsRuntimeCommand(t, route, nativeui.RuntimeOptions{}, func(cmd nativeui.Command, reply nativeui.Reply) {
		if reply.Error != nil {
			t.Errorf("%s: %v", cmd.Kind, reply.Error)
		}
	})
	runUIKitCatalystCommandChecks(t, composerPasteServiceChecks, command)
	if len(results) != 2 || results[0].Status != nativeui.EffectCompleted || results[0].Clipboard == nil || len(results[0].Clipboard.Files) != 1 {
		t.Fatalf("expected a completed read and a cancellation, got %d responses", len(results))
	}
	if results[1].Status != nativeui.EffectCancelled || results[1].Clipboard != nil {
		t.Fatal("a paste returned image data after dismissal")
	}
	file := results[0].Clipboard.Files[0]
	if file.MediaType != "image/jpeg" || file.Name != "image.jpg" || len(file.Data) == 0 || len(file.Data) > sharing.MaxImageBytes {
		t.Errorf("unexpected clipboard result %s %s (%d bytes)", file.Name, file.MediaType, len(file.Data))
	}
}

//gofastr:no-ci
func TestComponentsWireRoutesAndState(t *testing.T) {
	runFoundationChecks(t, "component-checks", "", componentChecks,
		"component checks do not compile", "wire, selection, date, route, or metadata regression", nil)
}

//gofastr:ci-uikit-optimized
func TestComponentsUIKitOptimizedCompiles(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	arguments := append(uikitSimulatorArguments(t, directory,
		"-O", "-whole-module-optimization", "-num-threads", strconv.Itoa(swiftcheck.Jobs()), "-parse-as-library", "-emit-library", "-module-name", "GofastrComponentsChecks",
		"-emit-module", "-emit-module-path", filepath.Join(directory, "GofastrComponentsChecks.swiftmodule")),
		swiftDirectorySources(t, directory, Sources)...)
	arguments = append(arguments, "-o", filepath.Join(directory, "libGofastrComponentsChecks.dylib"))
	requireXcrun(t, "binding-independent optimized UIKit library does not compile/link", arguments...)
	client := filepath.Join(directory, "PublicServiceClient.swift")
	writeFile(t, client, []byte(componentsPublicServiceClient))
	requireXcrun(t, "public runner interface cannot be reused by a separate hosted/native module",
		append(uikitSimulatorArguments(t, directory, "-typecheck", "-parse-as-library", "-I", directory), client)...)
}

func TestComponentsUIKitContracts(t *testing.T) {
	forbidTokens(t, readSource(t, Sources, "GofastrComposerPaste.swift"), "composer paste must use the supplied provider and verified input",
		"UIPasteboard", "suggestedName", "CGImageSourceCreateWithURL", "Data(contentsOf:", "FileHandle(forReadingFrom:", "readToEnd(")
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
			`UITabBarController`, `MobileNavigationController(rootViewController: placeholder)`, `"native.tab.\(tab.id)"`,
			`screen.prepareForNavigation`, `openRestorationRoute`, `self.host.open(route, completion: completion)`, `self.navigations[index].tabBarItem.isEnabled = false`,
			`MobileNavigationMetadata.maximumDepth`, `MobileNavigationMetadata.maximumTabs`, `hasUncertainEditor`, `MobileRestorationSafety.canOpen`, `view.isUserInteractionEnabled = false`,
			`"compose": "square.and.pencil"`, `"share": "square.and.arrow.up"`, `UIImage(systemName: "square.grid.2x2")`, `placeholder.title = tab.label`,
		},
	}, "%s lost component/lifecycle contract")
	source := readSource(t, Sources, "GofastrNative.swift")
	if got := strings.Count(source, `if MobileRevealRefresh.navigationMarksMutation(navigation.kind, committing: committed) { host.mutationRevision += 1 }`); got != 1 {
		t.Errorf("expected one shared staleness decision before legacy and runtime navigation, got %d", got)
	}
	if strings.Count(source, "host.mutationRevision += 1") != 3 {
		t.Errorf("GofastrNative.swift gained or lost a mutationRevision bump; update the reveal refresh policy and its checks")
	}
}

//gofastr:no-ci
func TestRenderingComponentsSwiftLifecycleAndEvents(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	args := append(swiftSources(t, dir, Sources, rendererSourceFiles...), copyExtSwift(t, dir, "../../extension/media/GofastrMedia.swift"))
	compileRunChecks(t, dir, "rendering-checks", "import Foundation\n"+draftDTOs(t)+renderingComponentChecks,
		"rendering component executable does not compile", "component bounds, keyed retention, event allowlist, or disposal regression", args, nil)
}

//gofastr:no-ci
func TestRenderingComponentsMediaUIKitOptimizedCompiles(t *testing.T) {
	compileExtUIKitLib(t, "GofastrMediaChecks", "../../extension/media/GofastrMedia.swift",
		"import UIKit\nfunc installGeneratedMediaCatalog() {\n precondition(GofastrMediaComponent.name == \"gofastr.media/v1\")\n precondition(GofastrMediaComponent.capabilities() == [\"gofastr.media/v1\": \"available\"])\n MobileComponentExtensions.install([GofastrMediaComponent.self])\n MobileFileExtensions.install([])\n}\n",
		"libGofastrMediaChecks.dylib", "optimized media-enabled UIKit library/catalog must compile and link")
}

func TestRenderingComponentsHostContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`var components: [MobileComponent]?`, `MobileComponentExtensions.capabilities()`, `componentViews?.activate(screen.components ?? [])`,
			`self.screen.components = model.components`, `self.componentViews?.reconcile(model.components ?? [])`,
			`componentViews?.dispose()`, `if let action = event.action`, `self.perform(action)`, `self.performViewAction(action)`,
			`hostView.containsComponentEvent(event)`, `let destination = event.destination`, `components?.contains(event) == true`,
			`!self.navigationBlocked, stillValid()`, `self.openDestination(destination)`,
		},
		"GofastrViewTree.swift": {`func containsComponentEvent(_ event: MobileComponentEvent) -> Bool`},
		"GofastrComponentExtensions.swift": {
			`protocol MobileComponentExtensionFactory`, `protocol MobileComponentExtensionView`, `static func install(`,
			`let actions: [String: String]`, `var action: String? { component.actions[key] }`,
			`Set(destinations.keys).isDisjoint(with: actions.keys)`,
			`func update(payload: String, emit: @escaping (String) -> Void) throws`, `try component.update(payload: model.payload, emit: emit)`,
			`factory.capabilities()[component.name] == "available"`, `entry.generation == generation`,
			`entry.component.actions[event] != nil || entry.component.destinations[event] != nil`, `guard active else { return }`, `component.dispose()`,
		},
		"GofastrImages.swift":      {`MobileKeyedResources<MobileImageControl>`, `if preview?.data != next.data`, `let action = UIAction { _ in open?(destination) }`},
		"GofastrAttachments.swift": {`MobileKeyedResources<MobileAttachmentItem>`, `MobileRetainedResource<MobileAudioDocument, MobileAudioPreview>`, `playback.update(file.audio)`},
	}, "%s lost rendering component contract")
	media := string(mustVal(os.ReadFile("../../extension/media/GofastrMedia.swift"))(t))
	requireTokens(t, media, "media library lost retained update or queued-callback fencing",
		`func update(payload: String, emit: @escaping (String) -> Void) throws`, `guard self?.generation == current`, `gallery.open = callback`, `attachments.open = callback`)
	forbidTokens(t, media, "media library bypasses generic navigation or owns app-specific behavior",
		"pushViewController", "openDestination", "UIApplication.shared.open", "host.", "notes/", `send("`)
}

//gofastr:no-ci
func TestExtensionHostEventsAndResultsFoundation(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	compileRunChecks(t, dir, "ExtensionHostChecks", extensionHostFoundationChecks,
		"compile extension host checks", "run extension host checks", swiftSources(t, dir, Sources, rendererSourceFiles...), nil)
}

//gofastr:no-ci
func TestSwiftUIBridgeAndAsyncServiceFactory(t *testing.T) {
	runUIKitCatalystChecks(t, swiftUIBridgeCatalystChecks)
}

//gofastr:no-ci
func TestPDFPreviewAndPrintSwiftContract(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	samplePDF := []byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n%%EOF\n")
	doc := files.Document{Name: "report.pdf", MediaType: "application/pdf", Data: samplePDF}
	fixturePath := writeJSON(t, dir, "pdf-print-fixture.json", map[string]any{
		"preview": nativeui.FilePreview{
			File:    nativeui.Attachment{ID: "att-pdf", Name: doc.Name, MediaType: doc.MediaType, Size: len(doc.Data), Destination: "/notes/1/files/att-pdf"},
			Caption: "Private attachment", PreviewTitle: "PDF preview", PDF: &doc,
		},
		"printRequest": nativeui.ServiceRequest{ID: "print", Print: &nativeui.PrintRequest{PDF: doc}},
	})
	sources := append(swiftSources(t, dir, Sources, rendererSourceFiles...), copyExtSwift(t, dir, "../../extension/media/GofastrMedia.swift"))
	compileRunChecks(t, dir, "pdf-print-checks", "import Foundation\nimport CoreGraphics\n"+draftDTOs(t)+pdfPrintChecks,
		"PDF preview and print Foundation checks do not compile",
		"PDF preview, printing policy, lifecycle, or legacy hello regression", sources, []string{fixturePath})
}

//gofastr:no-ci
func TestPDFPreviewAndPrintUIKitSimulatorCompiles(t *testing.T) {
	compileExtUIKitLib(t, "GofastrPDFPrintChecks", "../../extension/media/GofastrMedia.swift",
		pdfPrintUIKitProbe, "libGofastrPDFPrintChecks.dylib", "UIKit simulator build for PDF preview and printing must compile and link")
}

func TestPDFPreviewAndPrintSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`"pdf-preview/v1": "available"`, `if capabilities["print/v1"] == "available" { operations["print/v1"] = ["pdf"] }`,
			`MobileHelloNegotiation(capabilities: capabilities, operations: operations)`,
			`if !preservePermissionPrompts { host.foreground.suspendPrint() }`, `makeWindow(MobileNativeWindow(windowScene: scene))`,
			`let pdf = MobilePDFPreviewControl()`, `self.updateFilePreview(model.filePreview)`, `self.pdfPreview?.resume()`,
			`host.command(["kind": "render-media", "instance": origin, "revision": bufferRevision])`,
			`let capabilities = routeCapabilities`, `guard capabilities != nil || duringStartup`, `host.foreground.cancelPrint(for: self)`,
		},
		"GofastrServiceRunner.swift": {
			`"print/v1": GofastrPrint.isPrintingAvailable ? "available" : "unavailable"`, `request.print != nil`,
			`if let printRequest = request.print { performPrint(printRequest, token: token); return }`,
			`if let printController { printController.cancel(); return }`, `UIKitPrintPresenter(anchorView: anchor)`,
		},
		"GofastrForeground.swift": {`func suspendPrint()`, `func cancelPrint(for source: UIViewController)`, `guard model.print != nil`},
		"GofastrPDFPreview.swift": {
			`CGDataProvider`, `CGPDFDocument`, `!document.isEncrypted`, `context.drawPDFPage(page)`,
			`"Previous page"`, `"Next page"`, `native.pdf.page`, `native.pdf.previous`, `native.pdf.next`, `native.pdf.status`, `native.pdf.unavailable`,
		},
		"GofastrPrint.swift": {
			`protocol MobilePrintPresenter`, `UIPrintInteractionController.isPrintingAvailable`, `UIPrintInfo(dictionary: nil)`,
			`info.outputType = .general`, `controller.printingItem = pdfData`, `UIPrintInteractionController.shared.dismiss(animated: animated)`,
		},
	}, "%s is missing PDF preview or print wiring")
	for _, name := range []string{"GofastrPDFPreview.swift", "GofastrPrint.swift", "GofastrNative.swift", "GofastrFilePreview.swift"} {
		forbidTokens(t, readSource(t, Sources, name), name+" must not mount interactive", "import PDFKit", "PDFView")
	}
	mediaSource := string(mustVal(os.ReadFile("../../extension/media/GofastrMedia.swift"))(t))
	requireTokens(t, mediaSource, "GofastrMedia.swift is missing PDF preview wiring",
		`MobilePDFPreviewControl()`, `pdfPreview.update(media.preview)`, `pdfPreview.update(nil)`)
	forbidTokens(t, mediaSource, "GofastrMedia.swift must not mount interactive", "import PDFKit", "PDFView")
}

//gofastr:no-ci
func TestPDFPreviewUIKitMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_PDF_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_PDF_UIKIT_DEVICE to an iOS Simulator ID")
	}
	runMountedUIKitTests(t, device, "NO", writePDFUIKitRouteFixture, "testdata/PDFUIKitTests.swift", "../../extension/media/GofastrMedia.swift")
}

//gofastr:no-ci
func TestNavigationAndSheetsUIKitMounted(t *testing.T) {
	device := os.Getenv("GOFASTR_UIKIT_DEVICE")
	if device == "" {
		t.Skip("set GOFASTR_UIKIT_DEVICE to an iOS Simulator ID")
	}
	for name, launchScreen := range map[string]string{"compact": "NO", "standard": "YES"} {
		t.Run(name, func(t *testing.T) {
			runMountedUIKitTests(t, device, launchScreen, nil, "testdata/NavigationAndSheetsTests.swift")
		})
	}
}

func runMountedUIKitTests(t *testing.T, device, launchScreen string, prepare func(*testing.T, string), extraFiles ...string) {
	t.Helper()
	requireSwift(t)
	directory := t.TempDir()
	sources, project, host := filepath.Join(directory, "Sources"), filepath.Join(directory, "PDFUIKit.xcodeproj"), filepath.Join(directory, "Host")
	for _, path := range []string{sources, project, host} {
		must(t, os.Mkdir(path, 0o700))
	}
	swiftDirectorySources(t, sources, Sources)
	if prepare != nil {
		prepare(t, sources)
	}
	var settings []string
	for _, path := range extraFiles {
		if filepath.Ext(path) == ".plist" {
			settings = append(settings, "INFOPLIST_FILE="+mustVal(filepath.Abs(path))(t))
			continue
		}
		writeFile(t, filepath.Join(sources, filepath.Base(path)), mustVal(os.ReadFile(path))(t))
	}
	writeFile(t, filepath.Join(host, "PDFUIKitHost.swift"), mustVal(os.ReadFile("testdata/PDFUIKitHost.swift"))(t))
	writeFile(t, filepath.Join(project, "project.pbxproj"), []byte(pdfUIKitProject))
	args := []string{"test", "-project", project, "-scheme", "PDFUIKit",
		"-destination", "platform=iOS Simulator,id=" + device, "-derivedDataPath", filepath.Join(directory, "build"),
		"-parallel-testing-enabled", "NO", "-collect-test-diagnostics", "never", "CODE_SIGNING_ALLOWED=NO",
		"INFOPLIST_KEY_UILaunchScreen_Generation=" + launchScreen}
	output, err := exec.Command("xcodebuild", append(args, settings...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("mounted UIKit tests: %v\n%s", err, output)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if strings.HasPrefix(line, "Test Case ") && strings.Contains(line, " passed ") {
			t.Log(line)
		}
	}
}

func writePDFUIKitRouteFixture(t *testing.T, directory string) {
	t.Helper()
	const route = "/requires-drafts"
	app := mustVal(nativeui.New(route, nativeui.Route{Path: route, Screen: func(_ context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Drafts", Text: "Draft recovery.", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityDrafts}}}, nil
	}}))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	hello := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityDrafts: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable,
			nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityHaptics: nativeui.SupportFallback,
		},
	}})
	if hello.Error != nil || hello.Contract == nil || hello.Contract.Capabilities[nativeui.CapabilityDrafts] != nativeui.SupportUnavailable {
		t.Fatalf("hello without a draft store: %+v", hello)
	}
	if opened := rt.Handle(t.Context(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: route}); opened.Error == nil || opened.Error.Code != "unsupported" {
		t.Fatalf("open route requiring drafts without a draft store: %+v", opened)
	}
	reply := mustVal(json.Marshal(hello))(t)
	rendered := mustVal(app.RenderJSON(t.Context(), route, "{}"))(t)
	writeFile(t, filepath.Join(directory, "PDFUIKitRouteFixture.swift"),
		[]byte(fmt.Sprintf("enum PDFUIKitRouteFixture {\n    static let hello = #\"%s\"#\n    static let draftRoute = #\"%s\"#\n}\n", reply, rendered)))
}

const composerPasteServiceChecks = `
import UIKit
@main
final class ComposerApp: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: nil, sessionRole: session.role)
        config.delegateClass = ComposerScene.self
        return config
    }
}
final class ComposerScene: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let window = UIWindow(windowScene: scene as! UIWindowScene)
        self.window = window
        RunLoop.main.perform {
            self.run(window)
            exit(EXIT_SUCCESS)
        }
    }
    func run(_ window: UIWindow) {
        func wait(_ message: String, _ condition: () -> Bool) {
            let deadline = Date().addingTimeInterval(8)
            while !condition() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
            precondition(condition(), message)
        }
        let lock = NSLock()
        var settled = 0
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" },
            render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                try lock.withLock {
                    FileHandle.standardOutput.write(Data((wire + "\n").utf8))
                    guard let reply = readLine() else { throw URLError(.networkConnectionLost) }
                    if wire.contains("\"service-result\"") { settled += 1 }
                    return reply
                }
            }))
        var opened: MobileReply?
        let hello = MobileHelloNegotiation(capabilities: ["navigation/v1":"available","editor/v1":"available","clipboard/v1":"available"],
                                           operations: ["clipboard/v1":["read-files"]])
        host.connect(hello) { _ in host.command(["kind":"open","route":"/chat"]) { opened = try? $0.get() } }
        wait("no composer screen") { opened?.screen != nil }
        let screen = NativeScreenController(opened!.screen!, host: host, reply: opened!)
        window.rootViewController = screen
        window.isHidden = false
        window.layoutIfNeeded()
        screen.viewDidAppear(false)
        func input(_ view: UIView) -> ComposerTextView? {
            (view as? ComposerTextView) ?? view.subviews.lazy.compactMap { input($0) }.first
        }
        let field = input(screen.view)!
        field.text = "unsent"
        let jpeg = UIGraphicsImageRenderer(size: CGSize(width: 16, height: 16)).jpegData(withCompressionQuality: 0.9) { _ in }
        func provider(_ onLoad: @escaping () -> Void) -> NSItemProvider {
            let item = NSItemProvider()
            item.suggestedName = "source-name.jpg"
            item.registerDataRepresentation(forTypeIdentifier: "public.jpeg", visibility: .all) { reply in
                DispatchQueue.main.async {
                    precondition(host.foreground.isActive, "image data loaded before the clipboard action was admitted")
                    onLoad()
                    DispatchQueue.global().async { reply(jpeg, nil) }
                }
                return nil
            }
            return item
        }
        field.paste(itemProviders: [provider { host.foregroundGeneration += 1 }])
        wait("paste never settled") { lock.withLock { settled == 1 } && !screen.navigationBlocked }
        precondition(field.text == "unsent", "pasting must keep the draft")
        field.paste(itemProviders: [provider {
            screen.viewWillDisappear(false)
            screen.viewDidDisappear(false)
        }])
        wait("dismissed paste never settled") { lock.withLock { settled == 2 } && !screen.navigationBlocked }
        field.paste(itemProviders: [provider { preconditionFailure("hidden composer loaded a provider") }])
        RunLoop.main.run(until: Date().addingTimeInterval(0.2))
        precondition(!screen.navigationBlocked, "a hidden composer cannot paste")
    }
}
`

const composerRuntimeChecks = `
import UIKit
import ImageIO
final class ComposerBackend {
    private let lock = NSLock()
    private var sent: [String] = []
    private var sentEditIDs: [String?] = []
    private var actionsFired: [String] = []
    private var kinds: [String] = []
    private var replies: [String: String] = [:]
    private var transcript = "Welcome"
    private var dropComposer = false
    private var viewMode = false
    func removeComposer() { lock.withLock { dropComposer = true } }
    func enableViewMode() { lock.withLock { viewMode = true } }
    var bodies: [String] { lock.withLock { sent } }
    var editIDs: [String?] { lock.withLock { sentEditIDs } }
    var firedActions: [String] { lock.withLock { actionsFired } }
    var commands: [String] { lock.withLock { kinds } }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as? String ?? ""
        let requestID = request["requestId"] as? String ?? ""
        return lock.withLock { () -> String in
            kinds.append(kind)
            switch kind {
            case "action":
                let action = request["action"] as? String ?? ""
                let values = request["values"] as? [String: String]
                let body = values?["body"] ?? ""
                var reply = #"{"version":1,"revision":0,"response":{"version":1}}"#
                if action == "send" {
                    sent.append(body)
                    sentEditIDs.append(values?["_gfw_composer_edit"])
                    if body == "reject" || body == "reject\nline2" {
                        reply = #"{"version":1,"revision":0,"response":{"version":0},"error":{"code":"validation","message":"Rejected."}}"#
                    } else if body == "close" { reply = #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"pop"}}}"# } else { transcript += "\n" + body }
                } else if action == "cancel" {
                    reply = #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"pop"}}}"#
                } else if !action.isEmpty { actionsFired.append(action) }
                replies[requestID] = reply
                return reply
            case "complete":
                return replies[requestID] ?? #"{"version":1,"error":{"code":"unknown","message":"No such request."}}"#
            case "open":
                if viewMode {
                    let screen: [String: Any] = ["route": "/chat", "title": "Tally", "view": ["kind": "scroll", "id": "chat-scroll", "axis": "vertical", "children": [
                                ["kind": "text", "text": "First message"], ["kind": "spacer", "style": ["height": 1200]], ["kind": "text", "text": transcript]]
                        ], "composer": ["action": "send", "valueKey": "body", "placeholder": "Message Tally…", "sendLabel": "Send", "autoScroll": true, "maxLength": 24, "multiline": true,
                            "leadingActions": [["id": "attach", "label": "Attach file", "icon": "file"], ["id": "locked", "label": "Locked action", "icon": "photo", "disabled": true]],
                            "trailingActions": [["id": "voice", "label": "Voice input", "icon": "audio"]]]]
                    let data = try! JSONSerialization.data(withJSONObject: ["version": 1, "instance": "chat-multi-\(sent.count)", "screen": screen] as [String: Any])
                    return String(decoding: data, as: UTF8.self)
                }
                return #"{"version":1}"#
            case "render-screen":
                var screen: [String: Any] = ["route": "/chat", "title": "Chat", "text": transcript]
                if !dropComposer { screen["composer"] = ["action": "send", "valueKey": "body", "placeholder": "Message #launch", "sendLabel": "Post", "maxLength": 12] as [String: Any] }
                let data = try! JSONSerialization.data(withJSONObject: ["version": 1, "instance": "chat", "screen": screen] as [String: Any])
                return String(decoding: data, as: UTF8.self)
            default:
                return #"{"version":1}"#
            }
        }
    }
}
final class RetiredBackend {
    private let lock = NSLock()
    private var kinds: [String] = []
    private var watched: [String] = []
    private var closed: [String] = []
    private var opened = 0
    private let refusesEveryWatch: Bool
    private let replacementComposer: String?
    init(refusesEveryWatch: Bool, replacementComposer: String? = nil) {
        self.refusesEveryWatch = refusesEveryWatch
        self.replacementComposer = replacementComposer
    }
    func count(_ kind: String) -> Int { lock.withLock { kinds.filter { $0 == kind }.count } }
    var watchedInstances: [String] { lock.withLock { watched } }
    var closedInstances: [String] { lock.withLock { closed } }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as? String ?? ""
        let instance = request["instance"] as? String ?? ""
        return lock.withLock { () -> String in
            kinds.append(kind)
            switch kind {
            case "hello":
                return #"{"version":1,"connection":"c","contract":{"capabilities":{"view/v1":"available","view-patch/v1":"available","live/v1":"available"}}}"#
            case "refresh-view":
                return #"{"version":1,"changed":false,"viewRevision":1,"dataVersion":"v1"}"#
            case "open":
                opened += 1
                return Self.screen("chat-\(opened)", text: "Fresh", composer: replacementComposer)
            case "close":
                closed.append(instance)
                return #"{"version":1}"#
            case "watch":
                watched.append(instance)
                if refusesEveryWatch || instance == "chat-0" { return #"{"version":1,"error":{"code":"stale","message":"This live read belongs to an obsolete screen."}}"# }
                return #"{"version":1,"changed":false,"dataVersion":"v1"}"#
            default:
                return #"{"version":1}"#
            }
        }
    }
    static func screen(_ instance: String, text: String, composer: String? = nil) -> String {
        let bar = composer.map { #","composer":\#($0)"# } ?? ""
        return #"{"version":1,"instance":"\#(instance)","viewRevision":1,"dataVersion":"v1","screen":{"route":"/chat","title":"Chat","live":{"version":"v1"},"view":{"kind":"text","text":"\#(text)"}\#(bar)}}"#
    }
}
/// A board whose Go side accepts every move and changes nothing.
final class BoardBackend {
    private let lock = NSLock()
    private let release = DispatchSemaphore(value: 0)
    private var kinds: [String] = []
    private var sent: [String] = []
    func count(_ kind: String) -> Int { lock.withLock { kinds.filter { $0 == kind }.count } }
    var actions: [String] { lock.withLock { sent } }
    func finishSlow() { release.signal() }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        let kind = request["kind"] as? String ?? ""
        let action = request["action"] as? String ?? ""
        lock.withLock {
            kinds.append(kind)
            if kind == "action" { sent.append(action) }
        }
        switch kind {
        case "hello":
            return #"{"version":1,"connection":"c","contract":{"capabilities":{"view/v1":"available","view-patch/v1":"available"}}}"#
        case "action", "complete":
            if action == "slow" { precondition(release.wait(timeout: .now() + 12) == .success, "the fixture did not release the slow action") }
            return #"{"version":1,"revision":0,"response":{"version":1}}"#
        case "refresh-view":
            if actions.contains("find") {
                return Self.screen.replacingOccurrences(of: #""title":"Board","#, with: #""title":"Board","scrollTo":{"id":"card-b"},"#)
                    .replacingOccurrences(of: #""viewRevision":1"#, with: #""changed":true,"viewRevision":2"#)
            }
            return #"{"version":1,"changed":false,"viewRevision":1}"#
        default:
            return #"{"version":1}"#
        }
    }
    static var screen: String {
        let cards = ["a", "b"].map {
            #"{"id":"card-\#($0)","kind":"box","accessibilityLabel":"\#($0)","style":{"height":40},"gestures":{"draggable":{"payload":"\#($0)","moveLabel":"Move card"}}}"#
        }.joined(separator: ",")
        return #"""
        {"version":1,"instance":"board","viewRevision":1,"screen":{"route":"/board","title":"Board","actions":[{"id":"slow","label":"Slow"},{"id":"find","label":"Find"}],
         "view":{"id":"column","kind":"vstack","accessibilityLabel":"To do","gestures":{"dropTarget":{"action":"move","positions":{"containerId":"cards","beforeLabel":"Before"}}},
          "children":[{"id":"cards","kind":"vstack","children":[\#(cards)]}]}}}
        """#
    }
}
final class OverlayReturnBackend {
    private let lock = NSLock()
    private let releaseReply = DispatchSemaphore(value: 0)
    private var reads = 0
    private let menuRemainsOpen: Bool
    init(menuRemainsOpen: Bool) { self.menuRemainsOpen = menuRemainsOpen }
    var returnReads: Int { lock.withLock { reads } }
    func finishReturnRead() { releaseReply.signal() }
    func command(_ wire: String) throws -> String {
        let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
        switch request["kind"] as? String {
        case "action", "complete":
            return #"{"version":1,"revision":0,"response":{"version":1,"navigation":{"kind":"push","route":"/detail"}}}"#
        case "open":
            switch request["route"] as? String {
            case "/detail":
                return #"{"version":1,"instance":"detail","screen":{"route":"/detail","title":"Detail","text":"Detail"}}"#
            case "/menu":
                lock.withLock { reads += 1 }
                precondition(releaseReply.wait(timeout: .now() + 12) == .success, "the fixture did not release the return read")
                return Self.screen("menu-return", title: "Returned", open: menuRemainsOpen)
            default:
                preconditionFailure("unexpected open route")
            }
        default:
            return #"{"version":1}"#
        }
    }
    static func screen(_ instance: String, title: String, open: Bool) -> String {
        #"""
        {"version":1,"instance":"\#(instance)","screen":{"route":"/menu","title":"\#(title)",
         "view":{"kind":"vstack","children":[
           {"id":"return-menu","kind":"overlay","overlayStyle":"sheet","open":\#(open),"children":[
             {"id":"return-menu-row","kind":"box","style":{"height":40}}]}]}}}
        """#
    }
}
@main
enum ComposerChecks {
    static func wait(_ message: String, for ready: () -> Bool) {
        let end = Date().addingTimeInterval(5)
        while !ready() && Date() < end { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(ready(), message)
    }
    static func settle() { RunLoop.main.run(until: Date().addingTimeInterval(0.3)) }
    static func find<T: UIView>(_ type: T.Type, _ identifier: String, in view: UIView) -> T? {
        if let match = view as? T, match.accessibilityIdentifier == identifier { return match }
        return view.subviews.lazy.compactMap { find(type, identifier, in: $0) }.first
    }
    static func enter(_ text: String, in field: UITextField, bar: MobileComposerBar) {
        field.text = text
        let action = field.actions(forTarget: bar, forControlEvent: .editingChanged)!.first!
        _ = bar.perform(NSSelectorFromString(action))
    }
    static func host(_ backend: ComposerBackend, root: String) -> MobileHost {
        MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { root }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
    }
    static func checkImagePaste(_ decoder: JSONDecoder) throws {
        let model = #"{"action":"post","multiline":true,"imagePaste":{"action":"image","values":{"target":"one"}}}"#
        func composer(_ raw: String) throws -> MobileComposer {
            try decoder.decode(MobileComposer.self, from: Data(raw.utf8))
        }
        func hasAccessory(_ view: UIView) -> Bool {
            if let button = view as? UIButton, button.menu != nil || button.accessibilityIdentifier?.hasPrefix("native.composer.action.") == true { return true }
            return view.subviews.contains(where: hasAccessory)
        }
        let bar = MobileComposerBar(try composer(model))
        precondition(!hasAccessory(bar), "system Paste must not add a button or menu")
        let input = find(ComposerTextView.self, "native.composer.input", in: bar)!
        let types = input.pasteConfiguration!.acceptableTypeIdentifiers
        precondition(types.contains("public.image") && types.contains("public.utf8-plain-text"))
        var probes = 0
        input.hasPasteImage = { probes += 1; return true }
        precondition(input.canPerformAction(#selector(UIResponderStandardEditActions.paste(_:)), withSender: nil))
        precondition(probes == 1 && input.text.isEmpty, "image availability must enable the standard Paste action without reading data")
        input.hasPasteImage = { false }
        bar.onSend = { _ in preconditionFailure("pasting cannot send") }
        var actions: [String] = []
        bar.onImagePaste = { action, values in actions.append(action + "-" + values["target"]!) }
        input.text = "my draft"
        input.selectedRange = NSRange(location: 0, length: 2)
        let text = NSItemProvider(object: "our" as NSString)
        input.paste(itemProviders: [text])
        wait("text paste must still use UIKit's selected range") { input.text == "our draft" }
        precondition(actions.isEmpty && bar.takeImagePaste() == nil)
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: 2300, height: 40))
        let data = renderer.pngData { $0.fill(CGRect(x: 0, y: 0, width: 2300, height: 40)) }
        checkPasteDescriptor(data)
        let provider = NSItemProvider(item: data as NSData, typeIdentifier: "public.png")
        let selection = NSRange(location: 1, length: 3)
        input.selectedRange = selection
        input.paste(itemProviders: [provider])
        wait("native paste must dispatch the declared action") { actions == ["image-one"] }
        let paste = bar.takeImagePaste()!
        precondition(bar.takeImagePaste() == nil, "a paste is consumed only once")
        var outcome: MobileServiceResult?
        _ = paste.load { outcome = $0 }
        wait("provider paste did not settle") { outcome != nil }
        precondition(outcome?.status == "completed", "paste failed: \(String(describing: outcome?.status))")
        let file = outcome!.clipboard!.files!.first!
        let bytes = Data(base64Encoded: file.data)!
        precondition(file.mediaType == "image/png" && bytes.count <= MobileClipboardFiles.maxTotalBytes)
        precondition(UIImage(data: bytes)!.size.width <= 2048)
        precondition(input.text == "our draft" && input.selectedRange == selection, "no attachment character or draft replacement")
        bar.setBusy(true)
        input.paste(itemProviders: [provider])
        settle()
        precondition(actions.count == 1 && bar.takeImagePaste() == nil)
        bar.setBusy(false)
        input.paste(itemProviders: [provider])
        wait("missing second paste") { actions.count == 2 }
        let stale = bar.takeImagePaste()!
        bar.update(try composer(model.replacingOccurrences(of: "one", with: "two")))
        outcome = nil
        _ = stale.load { outcome = $0 }
        precondition(outcome?.status == "cancelled" && outcome?.clipboard == nil)
        input.paste(itemProviders: [provider])
        wait("missing paste into second target") { actions.last == "image-two" }
        outcome = nil
        let inFlight = bar.takeImagePaste()!.load { outcome = $0 }
        bar.update(try composer(model))
        precondition(inFlight?.isCancelled == true, "a replaced draft must stop image conversion")
        bar.update(try composer(model.replacingOccurrences(of: "one", with: "two")))
        wait("late provider never returned") { outcome != nil }
        precondition(outcome?.status == "cancelled" && outcome?.clipboard == nil, "returning to a draft must not revive a stale paste")
        for disallowed in [model.replacingOccurrences(of: #""action":"image""#, with: #""action":"post""#),
                           model.replacingOccurrences(of: #""action":"image""#, with: #""action":"""#),
                           model.replacingOccurrences(of: #""multiline":true"#, with: #""multiline":false"#),
                           model.replacingOccurrences(of: #""multiline":true"#, with: #""multiline":true,"disabled":true"#),
                           model.replacingOccurrences(of: #""multiline":true"#, with: #""multiline":true,"edit":{"id":"abc"}"#),
                           #"{"action":"post","multiline":true,"leadingActions":[{"id":"add","label":"Add","menu":[{"id":"composer_paste_image","label":"Item","action":"image"}]}]}"#,
                           #"{"action":"post","multiline":true}"#] {
            bar.update(try composer(disallowed))
            precondition(input.pasteDelegate == nil && input.pasteConfiguration == nil)
        }
        input.text = ""
        input.paste(itemProviders: [text])
        wait("ordinary text paste must survive disabling image paste") { input.text == "our" }
        bar.update(try composer(model))
        input.paste(itemProviders: [provider])
        wait("missing paste before dismissal") { actions.count == 4 }
        let dismissed = bar.takeImagePaste()!
        bar.dispose()
        outcome = nil
        _ = dismissed.load { outcome = $0 }
        precondition(outcome?.status == "cancelled" && outcome?.clipboard == nil)

        let bitmap = CGContext(data: nil, width: 1400, height: 1400, bitsPerComponent: 8, bytesPerRow: 0,
                               space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
        arc4random_buf(bitmap.data!, bitmap.height * bitmap.bytesPerRow)
        let large = UIImage(cgImage: bitmap.makeImage()!).pngData()!
        precondition(large.count > MobileClipboardFiles.maxTotalBytes)
        let photo = NSItemProvider(item: large as NSData, typeIdentifier: "public.png")
        outcome = nil
        _ = MobileComposerImagePaste(provider: photo, current: { true }).load { outcome = $0 }
        wait("large image did not settle") { outcome != nil }
        let compressed = outcome!.clipboard!.files!.first!
        let result = Data(base64Encoded: compressed.data)!
        precondition(compressed.mediaType == "image/jpeg" && result.count <= MobileClipboardFiles.maxTotalBytes)
        precondition(UIImage(data: result) != nil)
        if let formats = CGImageDestinationCopyTypeIdentifiers() as? [String], formats.contains("public.heic") {
            let encoded = NSMutableData()
            let dest = CGImageDestinationCreateWithData(encoded, "public.heic" as CFString, 1, nil)!
            let metadata = [kCGImagePropertyTIFFDictionary: [kCGImagePropertyTIFFMake: "Camera name"]]
            let crop = bitmap.makeImage()!.cropping(to: CGRect(x: 0, y: 0, width: 96, height: 64))!
            CGImageDestinationAddImage(dest, crop, metadata as CFDictionary)
            precondition(CGImageDestinationFinalize(dest))
            let heic = NSItemProvider(item: encoded, typeIdentifier: "public.heic")
            outcome = nil
            _ = MobileComposerImagePaste(provider: heic, current: { true }).load { outcome = $0 }
            wait("HEIC conversion did not settle") { outcome != nil }
            let file = outcome!.clipboard!.files!.first!
            let jpeg = Data(base64Encoded: file.data)!
            precondition(file.mediaType == "image/jpeg" && UIImage(data: jpeg) != nil)
            precondition(jpeg.range(of: Data("Camera name".utf8)) == nil)
        }
        let invalid = NSItemProvider(item: Data("invalid".utf8) as NSData, typeIdentifier: "public.png")
        outcome = nil
        _ = MobileComposerImagePaste(provider: invalid, current: { true }).load { outcome = $0 }
        wait("malformed image never settled") { outcome != nil }
        precondition(outcome?.status != "completed" && outcome?.clipboard == nil)
    }
    static func checkPasteDescriptor(_ png: Data) {
        let group = DispatchGroup()
        DispatchQueue.global().async(group: group) {
            let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".png")
            defer { try? FileManager.default.removeItem(at: url) }
            do {
                try png.write(to: url)
                let file = try MobileFileAccess.withStreamInput(url, allowedExtensions: [], limit: 20 << 20) { handle, size, _, _ in
                    try Data("replacement".utf8).write(to: url, options: .atomic)
                    let cancelled = Progress(totalUnitCount: 1)
                    cancelled.cancel()
                    do {
                        _ = try MobileComposerImagePaste.image(from: handle, size: size, work: cancelled)
                        preconditionFailure("cancelled input was read")
                    } catch CocoaError.userCancelled {}
                    let work = Progress(totalUnitCount: 1)
                    do {
                        _ = try MobileComposerImagePaste.image(from: handle, size: (20 << 20) + 1, work: work)
                        preconditionFailure("oversized input was accepted")
                    } catch MobileFileAccess.Failure.tooLarge {}
                    return try MobileComposerImagePaste.image(from: handle, size: size, work: work)
                }
                precondition(file.name == "image.png" && file.mediaType == "image/png", "paste must decode the original descriptor")
                for delta: Int64 in [1, -1] {
                    try png.write(to: url)
                    try MobileFileAccess.withStreamInput(url, allowedExtensions: [], limit: 20 << 20) { handle, size, _, _ in
                        let writer = try FileHandle(forWritingTo: url)
                        try writer.truncate(atOffset: UInt64(size + delta))
                        try writer.close()
                        do {
                            _ = try MobileComposerImagePaste.image(from: handle, size: size, work: Progress(totalUnitCount: 1))
                            preconditionFailure("a changed input size was accepted")
                        } catch MobileFileAccess.Failure.invalid {}
                    }
                }
            } catch { preconditionFailure("verified image read failed: \(error)") }
        }
        wait("verified image read timed out") { group.wait(timeout: .now()) == .success }
    }
    /// A move Go accepts without changing the board, and one that never reaches Go, both go back.
    static func checkUnappliedMoves(_ decoder: JSONDecoder) throws {
        let backend = BoardBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/board" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
        var connected = false
        host.connect(MobileHelloNegotiation(capabilities: ["view/v1": "available", "view-patch/v1": "available"], operations: [:])) { _ in connected = true }
        wait("The board backend did not connect") { connected }
        let reply = try decoder.decode(MobileReply.self, from: Data(BoardBackend.screen.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        func tree(in view: UIView) -> MobileViewTreeHost? {
            (view as? MobileViewTreeHost) ?? view.subviews.lazy.compactMap { tree(in: $0) }.first
        }
        guard let board = tree(in: controller.view) else { fatalError("the board must mount") }
        func move() {
            board.pickUp(nodeID: "card-a")
            precondition(board.dropPicked(on: "column", besideID: "card-b", after: true) && board.arrangedPlace(ofNode: "card-a") == 1, "the card must sit in its new place at once")
        }
        move()
        wait("the move must reach Go") { backend.actions == ["move"] }
        wait("a move that Go accepted without changing the board must go back") { board.arrangedPlace(ofNode: "card-a") == 0 }
        precondition(backend.count("refresh-view") >= 1, "the board must be read again first")
        settle()
        controller.perform("slow")
        move()
        controller.suspendReads()
        precondition(board.arrangedPlace(ofNode: "card-a") == 0, "a move that was still waiting must go back when the screen pauses")
        backend.finishSlow()
        settle()
        precondition(backend.actions == ["move", "slow"], "the waiting move must not reach Go: \(backend.actions)")
        controller.viewWillDisappear(false)
        controller.viewDidDisappear(false)
        try checkScrollTargetAlone(decoder)
    }
    /// A refresh that changes only ScrollTo asks for the layout pass that applies it.
    static func checkScrollTargetAlone(_ decoder: JSONDecoder) throws {
        let backend = BoardBackend()
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/board" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
        var connected = false
        host.connect(MobileHelloNegotiation(capabilities: ["view/v1": "available", "view-patch/v1": "available"], operations: [:])) { _ in connected = true }
        wait("The board backend did not connect") { connected }
        let reply = try decoder.decode(MobileReply.self, from: Data(BoardBackend.screen.utf8))
        let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
        controller.loadViewIfNeeded()
        controller.viewWillAppear(false)
        controller.viewDidAppear(false)
        settle()
        controller.view.layoutIfNeeded()
        precondition(!controller.view.layer.needsLayout(), "the board must be laid out first")
        controller.perform("find")
        wait("a new ScrollTo must ask for a layout pass") { backend.count("refresh-view") >= 1 && controller.view.layer.needsLayout() }
        controller.viewWillDisappear(false)
        controller.viewDidDisappear(false)
    }
    static func checkComposerOwnership(_ decoder: JSONDecoder) throws {
        let original = #"{"action":"send","draftKey":"one","multiline":true}"#
        let other = #"{"action":"send","draftKey":"two","multiline":true}"#
        let unkeyed = #"{"action":"send"}"#
        let editing = try decoder.decode(MobileComposer.self, from: Data(#"""
            {"action":"send","draftKey":"one","multiline":true,"edit":{"id":"item","content":[{"text":"Editing"}]}}
            """#.utf8))
        for replacement in [original, other, unkeyed, nil] {
            let backend = RetiredBackend(refusesEveryWatch: false, replacementComposer: replacement)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
            let json = RetiredBackend.screen("chat-0", text: "Original", composer: original)
            let reply = try decoder.decode(MobileReply.self, from: Data(json.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            var warning: String?
            controller.announceFailure = { warning = $0 }
            controller.loadViewIfNeeded()
            let bar = controller.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            let send = find(UIButton.self, "native.composer.send", in: bar)!
            bar.insertFromResult(MobileComposerInsert(text: "Draft", tokenLabel: nil, tint: nil))
            bar.update(editing)
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)
            wait("A stale watch did not settle its replacement") { !backend.closedInstances.isEmpty }
            if replacement == original {
                precondition(backend.closedInstances == ["chat-0"] && warning == nil && send.isEnabled)
            } else {
                precondition(backend.closedInstances == ["chat-1"] && warning?.contains("Reopen") == true)
                precondition(bar.editID == "item" && bar.currentSerializedText == "Editing" && !bar.isHidden)
                bar.finishSend(of: "item")
                precondition(!send.isEnabled)
                bar.onSend?("Draft")
                controller.perform("send", extraValues: ["body": "Draft"])
                precondition(!controller.navigationBlocked && backend.count("action") == 0)
            }
            precondition(bar.currentSerializedText == "Draft" && bar.draftKey == "one")
            controller.viewWillDisappear(false)
            controller.viewDidDisappear(false)
        }

        for conflict in [false, true] {
            let backend = RetiredBackend(refusesEveryWatch: false, replacementComposer: other)
            let releaseOpen = DispatchSemaphore(value: 0), releaseAction = DispatchSemaphore(value: 0)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" },
                render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: { wire in
                    let request = try JSONSerialization.jsonObject(with: Data(wire.utf8)) as! [String: Any]
                    let response = try backend.command(wire)
                    switch request["kind"] as? String {
                    case "open" where backend.count("open") == 1:
                        precondition(releaseOpen.wait(timeout: .now() + 12) == .success)
                    case "action":
                        let values = request["values"] as! [String: String]
                        precondition(request["instance"] as? String == "chat-0" && values["draftKey"] == nil)
                        precondition(values["body"] == "Editing" && values["_gfw_composer_edit"] == "item")
                        precondition(releaseAction.wait(timeout: .now() + 12) == .success)
                    case "complete":
                        return #"{"version":1,"revision":0,"committed":true,"response":{"version":1}}"#
                    case "refresh-view":
                        return conflict ? #"{"version":1,"error":{"code":"conflict","message":"Reopen this screen."}}"#
                            : #"{"version":1,"error":{"code":"stale","message":"View expired."}}"#
                    default: break
                    }
                    return response
                }))
            var connected = false
            host.connect(MobileHelloNegotiation(capabilities: ["view/v1": "available", "view-patch/v1": "available", "live/v1": "available"], operations: [:])) { _ in connected = true }
            wait("The composer backend did not connect") { connected }
            let json = RetiredBackend.screen("chat-0", text: "Original", composer: original)
            let reply = try decoder.decode(MobileReply.self, from: Data(json.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            var warning: String?
            controller.announceFailure = { warning = $0 }
            controller.loadViewIfNeeded()
            let bar = controller.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            bar.insertFromResult(MobileComposerInsert(text: "Draft", tokenLabel: nil, tint: nil))
            bar.update(editing)
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)
            wait("A stale watch must start a full read") { backend.count("open") == 1 }
            bar.onSend?(bar.currentSerializedText)
            wait("The edit did not reach the original instance") { backend.count("action") == 1 }
            releaseOpen.signal()
            wait("The send must invalidate the outstanding read") { backend.closedInstances == ["chat-1"] }
            precondition(warning == nil && bar.editID == "item" && controller.navigationBlocked)
            releaseAction.signal()
            wait("Saving the edit must keep the restored draft on its original screen") {
                warning?.contains("Reopen") == true && backend.closedInstances == (conflict ? ["chat-1"] : ["chat-1", "chat-2"])
            }
            precondition(backend.count("refresh-view") == 1 && bar.editID == nil && bar.currentSerializedText == "Draft")
            bar.onSend?(bar.currentSerializedText)
            precondition(!controller.navigationBlocked && backend.count("action") == 1)
            controller.viewWillDisappear(false)
            controller.viewDidDisappear(false)
        }

        let list = #"{"route":"/items","title":"Items","list":{"rows":[]},"composer":\#(unkeyed)}"#
        var model = try decoder.decode(MobileScreen.self, from: Data(list.utf8))
        let controller = NativeScreenController(model, host: host(ComposerBackend(), root: "/items"))
        controller.loadViewIfNeeded()
        let bar = controller.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        bar.insertFromResult(MobileComposerInsert(text: "Unsent", tokenLabel: nil, tint: nil))
        model.composer = nil
        controller.applyRefreshedList(model, list: model.list!, values: [:])
        precondition(bar.isHidden)
        model.composer = editing
        controller.applyRefreshedList(model, list: model.list!, values: [:])
        precondition(bar.isHidden && bar.editID == nil && bar.currentSerializedText == "Unsent")
        model.composer = try decoder.decode(MobileComposer.self, from: Data(unkeyed.utf8))
        controller.applyRefreshedList(model, list: model.list!, values: [:])
        precondition(!bar.isHidden && bar.currentSerializedText == "Unsent")

        // Legacy dispatch must bind keyed composer submissions to their original draftKey.
        var legacyValues: [String: String]?
        let legacyHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/messages" },
            render: { _, _ in #"{"version":1,"screen":{"route":"/messages","title":"Messages","text":"Messages"}}"# }, dispatch: { _, _, payload in
                legacyValues = try JSONDecoder().decode([String: String].self, from: Data(payload.utf8))
                return #"{"version":1}"#
            }))
        let legacyScreen = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/messages","title":"Messages","text":"Messages","composer":\#(original)}"#.utf8))
        let legacyController = NativeScreenController(legacyScreen, host: legacyHost)
        legacyController.loadViewIfNeeded()
        let legacyBar = legacyController.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        legacyBar.insertFromResult(MobileComposerInsert(text: "Hello", tokenLabel: nil, tint: nil))
        legacyBar.onSend?("Hello")
        wait("Legacy composer send did not dispatch") { legacyValues != nil }
        precondition(legacyValues?["body"] == "Hello" && legacyValues?["_gfw_composer_draft"] == "one", "Legacy dispatch missed draft binding: \(String(describing: legacyValues))")
    }
    static func checkOverlayOnReturn(_ decoder: JSONDecoder) throws {
        for menuRemainsOpen in [false, true] {
            let backend = OverlayReturnBackend(menuRemainsOpen: menuRemainsOpen)
            let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/menu" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() }, command: backend.command))
            let initial = OverlayReturnBackend.screen("menu-start", title: "Menu", open: true)
            let reply = try decoder.decode(MobileReply.self, from: Data(initial.utf8))
            let controller = NativeScreenController(reply.screen!, host: host, reply: reply)
            let navigation = UINavigationController(rootViewController: controller)
            controller.loadViewIfNeeded()
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)
            func menuShows() -> Bool {
                var next = find(UIView.self, "return-menu-row", in: controller.view)
                while let view = next {
                    if view.isHidden { return false }
                    if view === controller.view { return true }
                    next = view.superview
                }
                return false
            }
            precondition(menuShows(), "the menu must be open before the action")
            let mutationRevision = host.mutationRevision
            controller.perform("open-detail")
            wait("the action must push the detail controller") { navigation.topViewController?.title == "Detail" }
            precondition(backend.returnReads == 0, "the source should read again only on return")
            precondition(host.mutationRevision == mutationRevision, "the action must exercise the refresh flag without a host mutation")
            controller.viewWillDisappear(false)
            controller.viewDidDisappear(false)
            navigation.popViewController(animated: false)
            controller.viewWillAppear(false)
            controller.viewDidAppear(false)
            wait("the returning controller must read its source screen again") { backend.returnReads == 1 }
            precondition(!menuShows(), "the old menu must stay hidden while the return read is blocked")
            backend.finishReturnRead()
            wait("the return reply must be applied") { controller.title == "Returned" }
            if menuRemainsOpen {
                wait("the hold must release an overlay that the return reply keeps open") { menuShows() }
            } else {
                settle()
                precondition(!menuShows(), "the overlay must stay closed when the reply closes it")
            }
            precondition(backend.returnReads == 1, "the controller must read the source once")
        }
    }
    static func main() throws {
        let decoder = JSONDecoder()
        try checkImagePaste(decoder)
        precondition(MobileRevealRefresh.navigationMarksMutation("pop", committing: true))
        precondition(MobileRevealRefresh.navigationMarksMutation("dismiss", committing: true))
        precondition(MobileRevealRefresh.navigationMarksMutation("replace", committing: true))
        precondition(!MobileRevealRefresh.navigationMarksMutation("replace", committing: false))
        precondition(!MobileRevealRefresh.navigationMarksMutation("pop", committing: false), "a non-committing pop must not mark screens stale")
        precondition(!MobileRevealRefresh.navigationMarksMutation("dismiss", committing: false), "a Cancel dismissal must not mark screens stale")
        precondition(!MobileRevealRefresh.navigationMarksMutation("push", committing: true))
        let plain = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/a","title":"A","text":"Hi"}"#.utf8))
        let preview = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/f","title":"F","text":"Hi","filePreview":{"file":{"id":"f","name":"a.pdf","mediaType":"application/pdf","size":1,"destination":"/f"}}}"#.utf8))
        let list = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/l","title":"L","list":{"rows":[]}}"#.utf8))
        precondition(MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: true, renderedRevision: 0, currentRevision: 1))
        precondition(!MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: true, renderedRevision: 1, currentRevision: 1), "a plain screen re-reads only after a mutation")
        precondition(!MobileRevealRefresh.refreshesComponents(plain, hasComponentViews: false, renderedRevision: 0, currentRevision: 1))
        precondition(!MobileRevealRefresh.refreshesComponents(preview, hasComponentViews: true, renderedRevision: 0, currentRevision: 1), "file previews keep their media refresh")
        precondition(!MobileRevealRefresh.refreshesComponents(list, hasComponentViews: true, renderedRevision: 0, currentRevision: 1))
        let composerScreen = try decoder.decode(MobileScreen.self, from: Data(##"{"route":"/chat/1","title":"#Launch","text":"Hi","composer":{"action":"send","valueKey":"body","placeholder":"Message #Launch…","sendLabel":"Send","autoScroll":true,"maxLength":40}}"##.utf8))
        precondition(composerScreen.composer?.action == "send" && composerScreen.composer?.valueKey == "body" && composerScreen.composer?.autoScroll == true)
        precondition(composerScreen.composer?.resolvedMaxLength == 40)
        let bare = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send"}"#.utf8))
        precondition(bare.resolvedMaxLength == 2000 && bare.maxLength == nil)
        let protectedBar = MobileComposerBar(bare, protected: true)
        let protectedField = find(UITextField.self, "native.composer.input", in: protectedBar)!
        precondition(protectedField.autocorrectionType == .no && protectedField.spellCheckingType == .no)
        let openBar = MobileComposerBar(bare)
        precondition(find(UITextField.self, "native.composer.input", in: openBar)!.autocorrectionType == .yes)
        let backend = ComposerBackend()
        let chatHost = host(backend, root: "/chat")
        let reply = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"chat","screen":{"route":"/chat","title":"Chat","text":"Welcome",
             "composer":{"action":"send","valueKey":"body","placeholder":"Message #launch","sendLabel":"Post","maxLength":12}}}
            """#.utf8))
        let controller = NativeScreenController(reply.screen!, host: chatHost, reply: reply)
        controller.loadViewIfNeeded()
        let bar = controller.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let field = find(UITextField.self, "native.composer.input", in: bar)!
        let send = find(UIButton.self, "native.composer.send", in: bar)!
        precondition(field.accessibilityLabel == "Message #launch", "the field's VoiceOver label is the placeholder")
        precondition(send.accessibilityLabel == "Post", "the icon-only send button's VoiceOver label is SendLabel")
        precondition(field.returnKeyType == .send)
        precondition(!send.isEnabled, "an empty composer cannot send")
        enter("   ", in: field, bar: bar)
        precondition(!send.isEnabled, "whitespace-only text cannot send")
        enter("hi", in: field, bar: bar)
        precondition(send.isEnabled, "text enables send")
        bar.setBusy(true)
        precondition(!send.isEnabled, "a busy screen cannot send")
        bar.setBusy(false)
        bar.setSending(true)
        precondition(!send.isEnabled, "an in-flight send cannot send again")
        precondition(!bar.textField(field, shouldChangeCharactersIn: NSRange(location: 2, length: 0), replacementString: "!"), "text is locked while sending")
        bar.setSending(false)
        let disabled = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","disabled":true}"#.utf8))
        bar.update(disabled)
        precondition(!send.isEnabled && !field.isEnabled, "a disabled composer cannot send")
        bar.update(reply.screen!.composer!)
        precondition(send.isEnabled && field.isEnabled)
        field.text = "hello world!"
        precondition(!bar.textField(field, shouldChangeCharactersIn: NSRange(location: 12, length: 0), replacementString: "x"), "input stops at maxLength")
        precondition(bar.textField(field, shouldChangeCharactersIn: NSRange(location: 6, length: 6), replacementString: "there!"), "a same-length replacement fits")
        field.text = "hello"
        precondition(bar.textField(field, shouldChangeCharactersIn: NSRange(location: 5, length: 0), replacementString: " world!"))
        enter("   ", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        settle()
        precondition(backend.bodies.isEmpty, "whitespace-only text must not reach Go")
        enter("reject", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The rejected send did not settle") { backend.commands.contains("complete") && !controller.navigationBlocked }
        settle()
        precondition(backend.bodies == ["reject"])
        precondition(field.text == "reject", "a rejected send must keep the text")
        precondition(send.isEnabled, "the kept text can be sent again")
        enter("  hello  ", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The confirmed send did not clear the field") { field.text == "" && !controller.navigationBlocked }
        precondition(backend.bodies == ["reject", "hello"], "the composer sends trimmed text")
        wait("The screen did not refresh after the send") { backend.commands.contains("render-screen") }
        enter("draft", in: field, bar: bar)
        let editingMessage = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","edit":{"id":"m4","content":[{"text":"message"}]}}"#.utf8))
        bar.update(editingMessage)
        enter("updated", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("The edited send did not restore the draft") { field.text == "draft" && !controller.navigationBlocked }
        precondition(backend.bodies == ["reject", "hello", "updated"] && backend.editIDs == ["", "", "m4"], "the active edit ID must accompany the edited text only")
        backend.removeComposer()
        enter("bye", in: field, bar: bar)
        _ = bar.textFieldShouldReturn(field)
        wait("A refresh without a composer must hide the bar") { bar.isHidden }
        precondition(!send.isEnabled)
        let threadBackend = ComposerBackend()
        let threadHost = host(threadBackend, root: "/thread")
        let thread = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"thread","screen":{"route":"/thread","title":"Thread","text":"Hi",
             "composer":{"action":"send"},"actions":[{"id":"cancel","label":"Cancel"}]}}
            """#.utf8))
        let threadController = NativeScreenController(thread.screen!, host: threadHost, reply: thread)
        threadController.loadViewIfNeeded()
        let before = threadHost.mutationRevision
        threadController.perform("cancel")
        wait("Cancel did not settle") { threadBackend.commands.contains("complete") && !threadController.navigationBlocked }
        settle()
        precondition(threadHost.mutationRevision == before, "a non-committing pop must not mark revealed screens stale")
        let threadBar = threadController.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let threadField = find(UITextField.self, "native.composer.input", in: threadBar)!
        enter("close", in: threadField, bar: threadBar)
        _ = threadBar.textFieldShouldReturn(threadField)
        wait("The composer pop did not mark revealed screens stale") { threadHost.mutationRevision == before + 1 }
        let revealBackend = ComposerBackend()
        let revealHost = host(revealBackend, root: "/chat")
        let plainReply = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"instance":"chat","screen":{"route":"/chat","title":"Chat","text":"Welcome"}}"#.utf8))
        let revealed = NativeScreenController(plainReply.screen!, host: revealHost, reply: plainReply)
        revealed.loadViewIfNeeded()
        revealed.viewWillAppear(false)
        revealed.viewWillAppear(false)
        settle()
        precondition(!revealBackend.commands.contains("render-screen"), "re-appearing without a mutation must not re-read the screen")
        revealHost.mutationRevision += 1
        revealed.viewWillAppear(false)
        wait("Re-appearing after a mutation must re-read the screen") { revealBackend.commands.contains("render-screen") }
        try checkOverlayOnReturn(decoder)
        try checkComposerOwnership(decoder)
        try checkUnappliedMoves(decoder)
        for refusesEveryWatch in [false, true] {
            let retired = RetiredBackend(refusesEveryWatch: refusesEveryWatch)
            let retiredHost = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/chat" }, render: { _, _ in preconditionFailure() }, dispatch: { _, _, _ in preconditionFailure() },
                command: retired.command))
            var connected = false
            retiredHost.connect(MobileHelloNegotiation(capabilities: ["view/v1": "available", "view-patch/v1": "available", "live/v1": "available"], operations: [:])) { _ in connected = true }
            wait("The retired backend did not connect") { connected }
            precondition(retiredHost.supports("view-patch/v1"), "the check needs a host that patches views")
            let retiredReply = try decoder.decode(MobileReply.self, from: Data(RetiredBackend.screen("chat-0", text: "Old").utf8))
            let returning = NativeScreenController(retiredReply.screen!, host: retiredHost, reply: retiredReply)
            returning.loadViewIfNeeded()
            returning.viewWillAppear(false)
            returning.viewDidAppear(false)
            wait("A refused watch must open the screen again") { retired.count("open") > 0 && retired.watchedInstances.contains("chat-1") }
            for _ in 0..<4 { settle() }
            precondition(retired.count("open") == 1, "a refused watch reopens the screen once, got \(retired.count("open"))")
            precondition(retired.count("refresh-view") == 0, "a retired instance must not be patched and watched again")
            precondition(retired.watchedInstances.filter { $0 == "chat-0" }.count == 1, "a retired instance must be watched once")
            let watches = retired.watchedInstances.filter { $0 == "chat-1" }.count
            precondition(refusesEveryWatch ? watches == 1 : watches > 1, "a refused replacement stops and an accepted one keeps watching, got \(watches) watches")
            returning.viewWillDisappear(false)
            returning.viewDidDisappear(false)
        }
        precondition(MobileComposerScrollPolicy.bottomInset(composerHeight: 0, keyboardOverlap: 0, safeAreaBottom: 34) == 0)
        precondition(MobileComposerScrollPolicy.bottomInset(composerHeight: 56, keyboardOverlap: 300, safeAreaBottom: 34) == 56 + (300 - 34) + 8)
        precondition(MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308) == 1008)
        precondition(MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: 120, viewportHeight: 500, topInset: 44, bottomInset: 8) == -44)
        precondition(MobileComposerScrollPolicy.isNearBottom(contentOffsetY: 960, contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308, threshold: 64))
        precondition(!MobileComposerScrollPolicy.isNearBottom(contentOffsetY: 200, contentHeight: 1200, viewportHeight: 500, topInset: 0, bottomInset: 308, threshold: 64))
        let resizedAtBottom = MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(oldViewportHeight: 680, newViewportHeight: 380, contentHeight: 1400, contentOffsetY: 728, topInset: 0, bottomInset: 8)
        precondition(resizedAtBottom == 1028, "at bottom + viewport shrink must pin to new maxY (got \(String(describing: resizedAtBottom)))")
        let resizedShortChat = MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(oldViewportHeight: 680, newViewportHeight: 380, contentHeight: 520, contentOffsetY: 0, topInset: 0, bottomInset: 8)
        precondition(resizedShortChat == 148, "short chat becoming scrollable on shrink must pin to new maxY (got \(String(describing: resizedShortChat)))")
        precondition(MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(oldViewportHeight: 680, newViewportHeight: 380, contentHeight: 1400, contentOffsetY: 120, topInset: 0, bottomInset: 8
        ) == nil, "scrolled up + viewport shrink must not jump to bottom")
        precondition(MobileComposerScrollPolicy.pinnedOffsetOnViewportResize(oldViewportHeight: 380, newViewportHeight: 680, contentHeight: 1400, contentOffsetY: 1028, topInset: 0, bottomInset: 8
        ) == nil, "viewport growth (keyboard hide) must return nil")
        let multiBackend = ComposerBackend()
        multiBackend.enableViewMode()
        let multiHost = host(multiBackend, root: "/chat")
        let multiReply = try decoder.decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"chat-multi","screen":{
              "route":"/chat","title":"Tally","view":{
                "kind":"scroll","id":"chat-scroll","axis":"vertical","children":[
                  {"kind":"text","text":"First message"},
                  {"kind":"spacer","style":{"height":1200}},
                  {"kind":"text","text":"Latest message at bottom"}
                ]
              },
              "composer":{
                "action":"send","valueKey":"body","placeholder":"Message Tally…","sendLabel":"Send",
                "autoScroll":true,"maxLength":24,"multiline":true,
                "leadingActions":[
                  {"id":"attach","label":"Attach file","icon":"file"},
                  {"id":"locked","label":"Locked action","icon":"photo","disabled":true}
                ],
                "trailingActions":[
                  {"id":"voice","label":"Voice input","icon":"audio"}
                ]
              }
            }}
            """#.utf8))
        let multiController = NativeScreenController(multiReply.screen!, host: multiHost, reply: multiReply)
        multiController.loadViewIfNeeded()
        multiController.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        multiController.view.layoutIfNeeded()
        let multiBar = multiController.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        let textView = find(UITextView.self, "native.composer.input", in: multiBar)!
        let multiSend = find(UIButton.self, "native.composer.send", in: multiBar)!
        let attachBtn = find(UIButton.self, "native.composer.action.attach", in: multiBar)!
        let lockedBtn = find(UIButton.self, "native.composer.action.locked", in: multiBar)!
        let voiceBtn = find(UIButton.self, "native.composer.action.voice", in: multiBar)!
        let placeholder = textView.superview!.subviews.compactMap { $0 as? UILabel }.first(where: { $0.text == "Message Tally…" })!
        precondition(textView.returnKeyType == .default, "multiline composer must use .default return key so Return inserts newline")
        precondition(textView.accessibilityLabel == "Message Tally…")
        precondition(!placeholder.isHidden, "placeholder visible when empty")
        precondition(!multiSend.isEnabled)
        precondition(attachBtn.accessibilityLabel == "Attach file" && attachBtn.isEnabled)
        precondition(lockedBtn.accessibilityLabel == "Locked action" && !lockedBtn.isEnabled)
        precondition(voiceBtn.accessibilityLabel == "Voice input" && voiceBtn.isEnabled)
        let protectedMultiBar = MobileComposerBar(multiReply.screen!.composer!, protected: true)
        let protectedTV = find(UITextView.self, "native.composer.input", in: protectedMultiBar)!
        precondition(protectedTV.autocorrectionType == .no && protectedTV.spellCheckingType == .no)
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 0, length: 0), replacementText: "Hello"))
        textView.text = "Hello"
        multiBar.textViewDidChange(textView)
        precondition(placeholder.isHidden, "placeholder hides once text is entered")
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 5, length: 0), replacementText: "\n"))
        textView.text = "Hello\nWorld"
        multiBar.textViewDidChange(textView)
        settle()
        precondition(multiBackend.bodies.isEmpty, "inserting newline in multiline composer must not dispatch send")
        precondition(multiSend.isEnabled)
        precondition(!multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 11, length: 0), replacementText: String(repeating: "x", count: 14)), "multiline input stops at maxLength")
        precondition(multiBar.textView(textView, shouldChangeTextIn: NSRange(location: 11, length: 0), replacementText: String(repeating: "x", count: 13)), "exact maxLength fits")
        textView.text = "reject\nline2"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Rejected multiline send did not settle") { multiBackend.bodies.count == 1 && !multiController.navigationBlocked }
        settle()
        precondition(textView.text == "reject\nline2", "rejected multiline send must keep text")
        textView.text = "Line 1\nLine 2"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Confirmed multiline send did not clear") { textView.text == "" && !multiController.navigationBlocked }
        precondition(multiBackend.bodies == ["reject\nline2", "Line 1\nLine 2"], "multiline send must preserve newlines")
        precondition(!placeholder.isHidden, "placeholder reappears after clear")
        multiBar.setBusy(true)
        precondition(!attachBtn.isEnabled && !voiceBtn.isEnabled)
        multiBar.setBusy(false)
        precondition(attachBtn.isEnabled && !lockedBtn.isEnabled && voiceBtn.isEnabled)
        attachBtn.sendActions(for: .touchUpInside)
        wait("Attach accessory action did not dispatch") { multiBackend.firedActions == ["attach"] && !multiController.navigationBlocked }
        voiceBtn.sendActions(for: .touchUpInside)
        wait("Voice accessory action did not dispatch") { multiBackend.firedActions == ["attach", "voice"] && !multiController.navigationBlocked }
        let viewScroll = multiController.view.subviews.compactMap { v -> UIScrollView? in
            func findScroll(_ root: UIView) -> UIScrollView? {
                if let sv = root as? UIScrollView, !(sv is UITextView) { return sv }
                for s in root.subviews { if let f = findScroll(s) { return f } }
                return nil
            }
            return findScroll(v)
        }.first!
        viewScroll.layoutIfNeeded()
        precondition(viewScroll.contentSize.height >= 1200, "scroll content must overflow viewport")
        let initialPinned = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: viewScroll.contentSize.height, viewportHeight: viewScroll.bounds.height, topInset: viewScroll.adjustedContentInset.top,
            bottomInset: viewScroll.adjustedContentInset.bottom)
        viewScroll.contentOffset = CGPoint(x: 0, y: initialPinned)
        let kbNote = Notification(name: UIResponder.keyboardWillChangeFrameNotification, object: nil, userInfo: [
                UIResponder.keyboardFrameEndUserInfoKey: NSValue(cgRect: CGRect(x: 0, y: 544, width: 390, height: 300)), UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0),
                UIResponder.keyboardAnimationCurveUserInfoKey: NSNumber(value: 7)])
        multiController.handleKeyboardNotification(kbNote, hiding: false)
        precondition(viewScroll.contentInset.bottom >= 260, "keyboard notification must expand bottom inset when keyboard overlaps viewport")
        precondition(viewScroll.contentOffset.y > initialPinned + 200, "keyboard show while near bottom must pin latest message above keyboard")
        let offsetBeforeGrow = viewScroll.contentOffset.y
        textView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        multiBar.textViewDidChange(textView)
        multiController.view.layoutIfNeeded()
        precondition(viewScroll.contentOffset.y >= offsetBeforeGrow, "multiline composer growth must keep bottom message pinned")
        let kbHide = Notification(name: UIResponder.keyboardWillHideNotification, object: nil, userInfo: [UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0)])
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(viewScroll.contentInset.bottom < 40, "keyboard hide must restore bottom inset")
        let nearBottomNoKb = max(0, initialPinned - 24)
        viewScroll.contentOffset = CGPoint(x: 0, y: nearBottomNoKb)
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(viewScroll.contentOffset.y - nearBottomNoKb) < 1, "keyboard hide while near bottom must not snap scroll down to bottom")
        multiController.viewDidAppear(false)
        settle()
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)
        multiController.viewDidLayoutSubviews()
        multiController.viewDidAppear(false)
        settle()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "initial auto-scroll must not re-fire once already done")
        textView.text = ""
        multiBar.textViewDidChange(textView)
        multiController.view.layoutIfNeeded()
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)
        multiController.handleKeyboardNotification(kbNote, hiding: false)
        precondition(viewScroll.contentInset.bottom >= 260, "keyboard show still expands bottom inset while scrolled up")
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "keyboard show while scrolled up must not jump to bottom even with autoScroll=true")
        textView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        multiBar.textViewDidChange(textView)
        multiController.handleComposerHeightChange()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "composer height growth while scrolled up must not jump to bottom even with autoScroll=true")
        multiController.handleKeyboardNotification(kbHide, hiding: true)
        precondition(viewScroll.contentInset.bottom < 40, "keyboard hide restores bottom inset while scrolled up")
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "keyboard hide while scrolled up must not jump to bottom even with autoScroll=true")
        multiBar.textViewDidBeginEditing(textView)
        settle()
        precondition(abs(viewScroll.contentOffset.y - 100) < 1, "focusing composer while scrolled up must not jump to bottom even with autoScroll=true")
        let opensBeforeSend = multiBackend.commands.filter { $0 == "open" }.count
        viewScroll.contentOffset = CGPoint(x: 0, y: 100)
        textView.text = "Ping"
        multiBar.textViewDidChange(textView)
        multiSend.sendActions(for: .touchUpInside)
        wait("Screen.View refresh did not run after composer send") {
            multiBackend.commands.filter { $0 == "open" }.count > opensBeforeSend && !multiController.navigationBlocked
        }
        settle()
        let pinnedAfterSend = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: viewScroll.contentSize.height, viewportHeight: viewScroll.bounds.height, topInset: viewScroll.adjustedContentInset.top,
            bottomInset: viewScroll.adjustedContentInset.bottom)
        precondition(viewScroll.contentOffset.y >= pinnedAfterSend - 2, "sending a message on Screen.View with autoScroll=true must scroll to bottom after refresh (got \(viewScroll.contentOffset.y), expected >= \(pinnedAfterSend - 2))")
        func chatScroll() -> UIScrollView {
            func search(_ root: UIView) -> UIScrollView? {
                if let sv = root as? UIScrollView, !(sv is UITextView) { return sv }
                return root.subviews.lazy.compactMap(search).first
            }
            return multiController.view.subviews.lazy.compactMap(search).first!
        }
        let coveredAtBottom = chatScroll()
        multiController.viewWillDisappear(false)
        multiController.view.frame = CGRect(x: 0, y: 0, width: 390, height: 600)
        multiController.viewWillAppear(false)
        multiController.view.layoutIfNeeded()
        settle()
        let returned = chatScroll()
        precondition(returned !== coveredAtBottom, "covering the chat must remount its scroll view")
        let returnedPin = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: returned.contentSize.height, viewportHeight: returned.bounds.height, topInset: returned.adjustedContentInset.top,
            bottomInset: returned.adjustedContentInset.bottom)
        precondition(abs(returned.contentOffset.y - returnedPin) < 2, "a chat left at the bottom must return to the bottom (got \(returned.contentOffset.y), expected \(returnedPin))")
        returned.contentOffset = CGPoint(x: 0, y: 100)
        multiController.viewWillDisappear(false)
        multiController.viewWillAppear(false)
        multiController.view.layoutIfNeeded()
        settle()
        precondition(abs(chatScroll().contentOffset.y - 100) < 1, "a chat left in history must return to the same place (got \(chatScroll().contentOffset.y))")
        for startsLoading in [false, true] {
            let openingBackend = ComposerBackend()
            openingBackend.enableViewMode()
            let openingHost = host(openingBackend, root: "/chat")
            let body = startsLoading
                ? #"{"kind":"text","text":"Loading"}"#
                : #"{"kind":"text","text":"First message"},{"kind":"spacer","style":{"height":1200}},{"kind":"text","text":"Latest"}"#
            let openingReply = try decoder.decode(MobileReply.self, from: Data(#"""
                {"version":1,"instance":"opening","screen":{"route":"/chat","title":"Tally",
                 "view":{"kind":"scroll","id":"chat-scroll","axis":"vertical","children":[\#(body)]},
                 "composer":{"action":"send","valueKey":"body","placeholder":"Message Tally…","autoScroll":true}}}
                """#.utf8))
            let opening = NativeScreenController(openingReply.screen!, host: openingHost, reply: openingReply)
            opening.loadViewIfNeeded()
            let openingBar = opening.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            for c in opening.view.constraints where c.firstItem === openingBar && c.firstAttribute == .bottom { c.isActive = false }
            openingBar.bottomAnchor.constraint(equalTo: opening.view.bottomAnchor).isActive = true
            opening.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
            opening.viewWillAppear(false)
            opening.view.layoutIfNeeded()
            func views<T: UIView>(_ type: T.Type, in root: UIView) -> [T] {
                (root as? T).map { [$0] } ?? root.subviews.flatMap { views(type, in: $0) }
            }
            let openingScroll = views(UIScrollView.self, in: opening.view).first { !($0 is UITextView) }!
            precondition(openingScroll.bounds.height > 400, "the fixture must have a viewport")
            func fromBottom() -> CGFloat {
                MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: openingScroll.contentSize.height, viewportHeight: openingScroll.bounds.height, topInset: openingScroll.adjustedContentInset.top,
                    bottomInset: openingScroll.adjustedContentInset.bottom
                ) - openingScroll.contentOffset.y
            }
            func layOut() {
                func mark(_ root: UIView) { root.setNeedsLayout(); root.subviews.forEach(mark) }
                mark(opening.view)
                opening.view.layoutIfNeeded()
            }
            func heightConstraints(in root: UIView) -> [NSLayoutConstraint] {
                root.constraints.filter { $0.firstAttribute == .height } + root.subviews.flatMap { heightConstraints(in: $0) }
            }
            func grow(by points: CGFloat) {
                let spacer = heightConstraints(in: openingScroll).filter { $0.constant >= 1200 }
                precondition(!spacer.isEmpty, "the fixture must have a sized spacer")
                let height = openingScroll.contentSize.height
                spacer.forEach { $0.constant += points }
                layOut()
                precondition(abs(openingScroll.contentSize.height - height - points) < 1, "the fixture must grow the content")
            }
            if startsLoading {
                opening.viewDidAppear(false)
                openingHost.mutationRevision += 1
                opening.viewWillAppear(false)
                let end = Date().addingTimeInterval(5)
                layOut()
                while openingScroll.contentSize.height <= 1200, Date() < end {
                    RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
                    layOut()
                }
                precondition(openingScroll.contentSize.height > 1200, "the loaded content did not arrive")
                precondition(abs(fromBottom()) < 1, "content that replaces a loading state must show its newest message at once (\(fromBottom()) points away)")
                settle()
                precondition(abs(fromBottom()) < 1, "the newest message must stay in place after the loading state (\(fromBottom()) points away)")
            } else {
                precondition(openingScroll.contentSize.height > 1200, "the opening content must overflow")
                precondition(abs(fromBottom()) < 1, "a chat must be at its newest message before the push ends (\(fromBottom()) points away)")
            }
            grow(by: 150)
            precondition(abs(fromBottom()) < 1, "content that gets its size later must keep the newest message in place (\(fromBottom()) points away)")
            openingScroll.contentOffset = CGPoint(x: 0, y: 100)
            openingScroll.layoutIfNeeded()
            grow(by: 200)
            opening.viewDidAppear(false)
            settle()
            precondition(abs(openingScroll.contentOffset.y - 100) < 1, "a reader who scrolled up must stay in place (got \(openingScroll.contentOffset.y))")
        }
        func makeViewportRaceController(spacerHeight: Int) throws -> (NativeScreenController, MobileComposerBar, UIScrollView, NSLayoutConstraint, ComposerBackend) {
            let b = ComposerBackend()
            b.enableViewMode()
            let h = host(b, root: "/chat")
            let r = try decoder.decode(MobileReply.self, from: Data("""
                {"version":1,"instance":"race","screen":{
                  "route":"/chat","title":"Race","view":{
                    "kind":"scroll","id":"race-scroll","axis":"vertical","children":[
                      {"kind":"text","text":"First message"},
                      {"kind":"spacer","style":{"height":\(spacerHeight)}},
                      {"kind":"text","text":"Final message"}
                    ]
                  },
                  "composer":{
                    "action":"send","valueKey":"body","placeholder":"Message…","sendLabel":"Send",
                    "autoScroll":true,"multiline":true
                  }
                }}
                """.utf8))
            let vc = NativeScreenController(r.screen!, host: h, reply: r)
            vc.loadViewIfNeeded()
            let cBar = vc.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
            for c in vc.view.constraints where (c.firstItem === cBar && c.firstAttribute == .bottom) || (c.secondItem === cBar && c.secondAttribute == .bottom) {
                c.isActive = false
            }
            let kbBottom = cBar.bottomAnchor.constraint(equalTo: vc.view.bottomAnchor, constant: 0)
            kbBottom.isActive = true
            vc.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736)
            vc.view.layoutIfNeeded()
            vc.viewDidLayoutSubviews()
            let sv = vc.view.subviews.compactMap { v -> UIScrollView? in
                func findSV(_ root: UIView) -> UIScrollView? {
                    if let s = root as? UIScrollView, !(s is UITextView) { return s }
                    for sub in root.subviews { if let f = findSV(sub) { return f } }
                    return nil
                }
                return findSV(v)
            }.first!
            let delta = 680 - sv.bounds.height
            vc.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736 + delta)
            vc.view.layoutIfNeeded()
            vc.viewDidLayoutSubviews()
            sv.layoutIfNeeded()
            precondition(abs(sv.bounds.height - 680) < 1, "expected calibrated viewport height 680, got \(sv.bounds.height)")
            return (vc, cBar, sv, kbBottom, b)
        }
        let (race1VC, _, race1Scroll, race1KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        precondition(race1Scroll.contentSize.height >= 1380, "Test 1 content must overflow 680pt viewport (got \(race1Scroll.contentSize.height))")
        let race1OldMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race1Scroll.contentSize.height, viewportHeight: race1Scroll.bounds.height, topInset: race1Scroll.adjustedContentInset.top,
            bottomInset: race1Scroll.adjustedContentInset.bottom)
        race1Scroll.contentOffset = CGPoint(x: 0, y: race1OldMaxY)
        race1KbBottom.constant = -300
        race1VC.view.setNeedsLayout()
        race1VC.view.layoutIfNeeded()
        race1Scroll.layoutIfNeeded()
        precondition(abs(race1Scroll.bounds.height - 380) < 1, "Test 1 expected shrunk viewport 380, got \(race1Scroll.bounds.height)")
        let race1ExpectedBeforeKbNote = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race1Scroll.contentSize.height,
            viewportHeight: race1Scroll.bounds.height, topInset: race1Scroll.adjustedContentInset.top, bottomInset: race1Scroll.adjustedContentInset.bottom)
        precondition(abs(race1Scroll.contentOffset.y - race1ExpectedBeforeKbNote) < 1,
            "Test 1: keyboardLayoutGuide bounds shrink must pin immediately (got \(race1Scroll.contentOffset.y), want \(race1ExpectedBeforeKbNote))")
        let race1KbNote = Notification(name: UIResponder.keyboardWillChangeFrameNotification, object: nil, userInfo: [
                UIResponder.keyboardFrameEndUserInfoKey: NSValue(cgRect: CGRect(x: 0, y: race1VC.view.bounds.maxY, width: 390, height: 0)), UIResponder.keyboardAnimationDurationUserInfoKey: NSNumber(value: 0.0)])
        race1VC.handleKeyboardNotification(race1KbNote, hiding: false)
        let race1ExpectedAfterKbNote = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race1Scroll.contentSize.height,
            viewportHeight: race1Scroll.bounds.height, topInset: race1Scroll.adjustedContentInset.top, bottomInset: race1Scroll.adjustedContentInset.bottom)
        precondition(abs(race1Scroll.contentOffset.y - race1ExpectedAfterKbNote) < 1,
            "Test 1: scroll must remain pinned to newMaxY after handleKeyboardNotification (got \(race1Scroll.contentOffset.y), want \(race1ExpectedAfterKbNote))")
        let plainRaceBackend = ComposerBackend()
        let plainRaceHost = host(plainRaceBackend, root: "/chat")
        let longText = (1...80).map { "Message line \($0)" }.joined(separator: "\n")
        let plainRaceReply = try decoder.decode(MobileReply.self, from: Data("""
            {"version":1,"instance":"plain-race","screen":{"route":"/chat","title":"Plain","text":"\(longText.replacingOccurrences(of: "\n", with: "\\n"))",
             "composer":{"action":"send","valueKey":"body","placeholder":"Message…","autoScroll":true}}}
            """.utf8))
        let plainRaceVC = NativeScreenController(plainRaceReply.screen!, host: plainRaceHost, reply: plainRaceReply)
        plainRaceVC.loadViewIfNeeded()
        let plainRaceBar = plainRaceVC.view.subviews.compactMap { $0 as? MobileComposerBar }.first!
        for c in plainRaceVC.view.constraints where (c.firstItem === plainRaceBar && c.firstAttribute == .bottom) || (c.secondItem === plainRaceBar && c.secondAttribute == .bottom) {
            c.isActive = false
        }
        let plainRaceKbBottom = plainRaceBar.bottomAnchor.constraint(equalTo: plainRaceVC.view.bottomAnchor, constant: 0)
        plainRaceKbBottom.isActive = true
        plainRaceVC.view.frame = CGRect(x: 0, y: 0, width: 390, height: 736)
        plainRaceVC.view.layoutIfNeeded()
        plainRaceVC.viewDidLayoutSubviews()
        let plainRaceScroll = plainRaceVC.view.subviews.compactMap { $0 as? UIScrollView }.first!
        plainRaceScroll.layoutIfNeeded()
        let plainOldMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: plainRaceScroll.contentSize.height,
            viewportHeight: plainRaceScroll.bounds.height, topInset: plainRaceScroll.adjustedContentInset.top, bottomInset: plainRaceScroll.adjustedContentInset.bottom)
        precondition(plainOldMaxY > 200, "Test 1b text scroll must overflow viewport")
        plainRaceScroll.contentOffset = CGPoint(x: 0, y: plainOldMaxY)
        plainRaceKbBottom.constant = -300
        plainRaceVC.view.setNeedsLayout()
        plainRaceVC.view.layoutIfNeeded()
        plainRaceScroll.layoutIfNeeded()
        plainRaceVC.handleKeyboardNotification(race1KbNote, hiding: false)
        let plainNewMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: plainRaceScroll.contentSize.height,
            viewportHeight: plainRaceScroll.bounds.height, topInset: plainRaceScroll.adjustedContentInset.top, bottomInset: plainRaceScroll.adjustedContentInset.bottom)
        precondition(abs(plainRaceScroll.contentOffset.y - plainNewMaxY) < 1,
            "Test 1b: plain UIScrollView shrunk before handleKeyboardNotification must pin using prior viewport height (got \(plainRaceScroll.contentOffset.y), want \(plainNewMaxY))")
        let (race2VC, _, race2Scroll, race2KbBottom, _) = try makeViewportRaceController(spacerHeight: 480)
        precondition(race2Scroll.contentSize.height > 480 && race2Scroll.contentSize.height < 640, "Test 2 content should fit in 680pt but overflow 380pt (got \(race2Scroll.contentSize.height))")
        race2Scroll.contentOffset = CGPoint(x: 0, y: 0)
        race2KbBottom.constant = -300
        race2VC.view.setNeedsLayout()
        race2VC.view.layoutIfNeeded()
        race2Scroll.layoutIfNeeded()
        race2VC.handleKeyboardNotification(race1KbNote, hiding: false)
        let race2NewMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race2Scroll.contentSize.height, viewportHeight: race2Scroll.bounds.height, topInset: race2Scroll.adjustedContentInset.top,
            bottomInset: race2Scroll.adjustedContentInset.bottom)
        precondition(race2NewMaxY > 100, "Test 2 shrunk short chat must require scrolling (newMaxY=\(race2NewMaxY), contentH=\(race2Scroll.contentSize.height), boundsH=\(race2Scroll.bounds.height), inset=\(race2Scroll.adjustedContentInset))")
        precondition(abs(race2Scroll.contentOffset.y - race2NewMaxY) < 1, "Test 2: short chat becoming scrollable on keyboard show must pin to bottom (got \(race2Scroll.contentOffset.y), want \(race2NewMaxY))")
        let (race3VC, race3Bar, race3Scroll, race3KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        let race3TextView = find(UITextView.self, "native.composer.input", in: race3Bar)!
        race3Scroll.contentOffset = CGPoint(x: 0, y: 120)
        race3KbBottom.constant = -300
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        race3VC.handleKeyboardNotification(race1KbNote, hiding: false)
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3a: scrolled-up chat must stay at 120 on keyboard show (got \(race3Scroll.contentOffset.y))")
        race3TextView.text = "Line 1\nLine 2\nLine 3\nLine 4"
        race3Bar.textViewDidChange(race3TextView)
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        precondition(race3Scroll.bounds.height < 365, "Test 3b: multiline composer growth must shrink scroll viewport (got \(race3Scroll.bounds.height))")
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3b: scrolled-up chat must stay at 120 on composer growth (got \(race3Scroll.contentOffset.y))")
        race3TextView.text = ""
        race3Bar.textViewDidChange(race3TextView)
        race3KbBottom.constant = 0
        race3VC.view.setNeedsLayout()
        race3VC.view.layoutIfNeeded()
        race3Scroll.layoutIfNeeded()
        race3VC.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(race3Scroll.contentOffset.y - 120) < 1, "Test 3c: scrolled-up chat must stay at 120 on keyboard hide (got \(race3Scroll.contentOffset.y))")
        let (race4VC, _, race4Scroll, race4KbBottom, _) = try makeViewportRaceController(spacerHeight: 1360)
        let race4NoKbMaxY = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race4Scroll.contentSize.height, viewportHeight: race4Scroll.bounds.height, topInset: race4Scroll.adjustedContentInset.top,
            bottomInset: race4Scroll.adjustedContentInset.bottom)
        race4Scroll.contentOffset = CGPoint(x: 0, y: race4NoKbMaxY)
        race4KbBottom.constant = -300
        race4VC.view.setNeedsLayout()
        race4VC.view.layoutIfNeeded()
        race4Scroll.layoutIfNeeded()
        let midDragOffset = race4NoKbMaxY - 40
        race4Scroll.contentOffset = CGPoint(x: 0, y: midDragOffset)
        race4KbBottom.constant = 0
        race4VC.view.setNeedsLayout()
        race4VC.view.layoutIfNeeded()
        race4Scroll.layoutIfNeeded()
        race4VC.handleKeyboardNotification(kbHide, hiding: true)
        precondition(abs(race4Scroll.contentOffset.y - midDragOffset) < 1, "Test 4: keyboard hide (380->680) must not snap scroll back down to bottom (got \(race4Scroll.contentOffset.y), want \(midDragOffset))")
        let (race5VC, race5Bar, race5Scroll, _, race5Backend) = try makeViewportRaceController(spacerHeight: 1360)
        let race5TextView = find(UITextView.self, "native.composer.input", in: race5Bar)!
        let race5Send = find(UIButton.self, "native.composer.send", in: race5Bar)!
        race5Scroll.contentOffset = CGPoint(x: 0, y: 120)
        let race5OpensBefore = race5Backend.commands.filter { $0 == "open" }.count
        race5TextView.text = "Hello from scrolled up"
        race5Bar.textViewDidChange(race5TextView)
        race5Send.sendActions(for: .touchUpInside)
        wait("Test 5: send refresh did not complete") {
            race5Backend.commands.filter { $0 == "open" }.count > race5OpensBefore && !race5VC.navigationBlocked
        }
        settle()
        func shownScroll(_ root: UIView) -> UIScrollView? {
            if let scroll = root as? UIScrollView, !(scroll is UITextView) { return scroll }
            return root.subviews.lazy.compactMap(shownScroll).first
        }
        let race5Shown = shownScroll(race5VC.view)!
        precondition(race5Shown !== race5Scroll && race5Shown.contentSize.height > race5Shown.bounds.height, "Test 5: the refreshed chat must show a new, scrollable view")
        let race5Pinned = MobileComposerScrollPolicy.pinnedContentOffsetY(contentHeight: race5Shown.contentSize.height, viewportHeight: race5Shown.bounds.height, topInset: race5Shown.adjustedContentInset.top,
            bottomInset: race5Shown.adjustedContentInset.bottom)
        precondition(race5Shown.contentOffset.y >= race5Pinned - 2, "Test 5: explicit send while scrolled up must jump to bottom (got \(race5Shown.contentOffset.y), want >= \(race5Pinned - 2))")
        let triggerJSON = #"""
            {"version":1,"instance":"chat-trig","screen":{
              "route":"/chat","title":"Chat","text":"Welcome",
              "composer":{
                "action":"send","valueKey":"body","placeholder":"Message…","sendLabel":"Send",
                "autoScroll":true,"multiline":true,"maxLength":200,
                "header":{
                  "kind":"hstack","id":"hdr_row","spacing":8,"children":[
                    {"kind":"text","id":"hdr_txt","text":"Replying to launch note"},
                    {"kind":"button","id":"hdr_clear","label":"Dismiss","action":"clear_header"}
                  ]
                },
                "triggers":[
                  {
                    "prefix":"@","label":"Members","presentation":"popover","queryAction":"search_members",
                    "items":[
                      {"id":"u1","label":"Alice Chen","subtitle":"Design","badge":"lead","icon":"info","tint":"#3B82F6","keywords":"ui ux","insertText":"<@u1>","tokenLabel":"@Alice"},
                      {"id":"u2","label":"Invite Bot","action":"invite_member","values":{"role":"editor"}}
                    ]
                  },
                  {
                    "prefix":"[[","label":"Docs","presentation":"sheet","queryAction":"search_docs",
                    "items":[
                      {"id":"d1","label":"Launch Plan","insertText":"[[d1]]","tokenLabel":"Launch Plan","tint":"#10B981"}
                    ]
                  },
                  {
                    "prefix":"/","label":"Commands","presentation":"action","action":"run_slash"
                  }
                ]
              }
            }}
            """#
        let trigReply = try decoder.decode(MobileReply.self, from: Data(triggerJSON.utf8))
        let trigComp = trigReply.screen!.composer!
        precondition(trigComp.header?.id == "hdr_row" && trigComp.triggers?.count == 3, "header and triggers must decode")
        precondition(trigComp.usesCardLayout)
        let triggers = trigComp.triggers!
        let mAt = MobileComposerTriggerEngine.detect(in: "Hi @al" as NSString, cursorLocation: 6, triggers: triggers)
        precondition(mAt?.trigger.prefix == "@" && mAt?.query == "al" && mAt?.replaceRange == NSRange(location: 3, length: 3))
        precondition(MobileComposerTriggerEngine.detect(in: "foo@bar" as NSString, cursorLocation: 7, triggers: triggers) == nil, "mid-word @ must not trigger")
        let mWiki = MobileComposerTriggerEngine.detect(in: "See [[Launch Pl" as NSString, cursorLocation: 15, triggers: triggers)
        precondition(mWiki?.trigger.prefix == "[[" && mWiki?.query == "Launch Pl" && mWiki?.replaceRange == NSRange(location: 4, length: 11))
        precondition(MobileComposerTriggerEngine.detect(in: "See [[Launch Plan]]" as NSString, cursorLocation: 19, triggers: triggers) == nil, "closed ]] must not trigger")
        let filteredUX = MobileComposerTriggerEngine.filter(items: triggers[0].items ?? [], query: "ux")
        precondition(filteredUX.count == 1 && filteredUX[0].id == "u1", "keywords must match")
        var headerActionsFired: [(String, [String: String])] = []
        var triggerActionsFired: [(String, [String: String])] = []
        var triggerQueriesFired: [(String, [String: String])] = []
        var sentPayloads: [String] = []
        var lastPopoverItems: [MobileComposerTriggerItem] = []
        var lastSheetMatch: MobileComposerTriggerEngine.Match?
        let trigBar = MobileComposerBar(trigComp)
        trigBar.frame = CGRect(x: 0, y: 0, width: 390, height: 140)
        trigBar.layoutIfNeeded()
        trigBar.onHeaderAction = { act, vals in headerActionsFired.append((act, vals)) }
        trigBar.onTriggerAction = { act, vals in triggerActionsFired.append((act, vals)) }
        trigBar.onTriggerQuery = { act, vals in triggerQueriesFired.append((act, vals)) }
        trigBar.onTriggerPopoverUpdate = { _, items in lastPopoverItems = items }
        trigBar.onTriggerSheetRequest = { match, _ in lastSheetMatch = match }
        trigBar.onSend = { body in sentPayloads.append(body) }
        let hdrHost = find(MobileViewTreeHost.self, "native.composer.header", in: trigBar)!
        precondition(!hdrHost.isHidden, "header host must be visible when header is set")
        func findButtonWithTitle(_ title: String, in root: UIView) -> UIButton? {
            if let b = root as? UIButton, b.title(for: .normal) == title { return b }
            for sub in root.subviews { if let f = findButtonWithTitle(title, in: sub) { return f } }
            return nil
        }
        let dismissHdrBtn = findButtonWithTitle("Dismiss", in: hdrHost)!
        dismissHdrBtn.sendActions(for: .touchUpInside)
        precondition(headerActionsFired.count == 1 && headerActionsFired[0].0 == "clear_header", "header button must dispatch action")
        let trigTV = find(UITextView.self, "native.composer.input", in: trigBar)!
        trigTV.text = "Hello @al"
        trigTV.selectedRange = NSRange(location: 9, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastPopoverItems.count == 1 && lastPopoverItems[0].id == "u1", "popover must filter to Alice")
        wait("debounced queryAction did not fire") { !triggerQueriesFired.isEmpty }
        precondition(triggerQueriesFired[0].0 == "search_members" && triggerQueriesFired[0].1["trigger"] == "@" && triggerQueriesFired[0].1["query"] == "al")
        trigBar.selectTriggerItem(lastPopoverItems[0])
        precondition(lastPopoverItems.isEmpty, "selecting item closes popover")
        let attrAfterToken = trigTV.attributedText!
        var foundWire: String?
        var tokenRange = NSRange(location: NSNotFound, length: 0)
        attrAfterToken.enumerateAttribute(.composerTokenInsertText, in: NSRange(location: 0, length: attrAfterToken.length), options: []) { val, rng, _ in
            if let s = val as? String {
                foundWire = s
                tokenRange = rng
            }
        }
        precondition(foundWire == "<@u1>" && tokenRange.location != NSNotFound, "token must store wire insertText attribute")
        precondition(trigBar.currentSerializedText == "Hello <@u1> ", "serialized text must substitute token wire text (got \(trigBar.currentSerializedText))")
        let noHeaderComp = try decoder.decode(MobileComposer.self, from: Data(#"""
            {"action":"send","valueKey":"body","multiline":true,"maxLength":200,
             "triggers":[
               {"prefix":"@","label":"Members","presentation":"popover","items":[{"id":"u2","label":"Invite Bot","action":"invite_member","values":{"role":"editor"}}]},
               {"prefix":"[[","label":"Docs","presentation":"sheet","queryAction":"search_docs","items":[{"id":"d1","label":"Launch Plan","insertText":"[[d1]]","tokenLabel":"Launch Plan"}]},
               {"prefix":"/","label":"Commands","presentation":"action","action":"run_slash"}
             ]}
            """#.utf8))
        trigBar.update(noHeaderComp)
        precondition(hdrHost.isHidden, "header hides when cleared")
        precondition(trigBar.currentSerializedText == "Hello <@u1> ", "header removal must preserve draft and token")
        let trigSend = find(UIButton.self, "native.composer.send", in: trigBar)!
        trigSend.sendActions(for: .touchUpInside)
        precondition(sentPayloads == ["Hello <@u1>"], "send must serialize inline token to wire insertText (got \(sentPayloads))")
        let backspaceLoc = NSMaxRange(tokenRange) - 1
        let allowDefault = trigBar.textView(trigTV, shouldChangeTextIn: NSRange(location: backspaceLoc, length: 1), replacementText: "")
        precondition(!allowDefault, "atomic token backspace must be intercepted")
        precondition(trigBar.currentSerializedText == "Hello  ", "atomic backspace must remove entire token (got \(trigBar.currentSerializedText))")
        trigBar.clearText()
        trigTV.text = "Ping @inv"
        trigTV.selectedRange = NSRange(location: 9, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastPopoverItems.count == 1 && lastPopoverItems[0].id == "u2")
        trigBar.selectTriggerItem(lastPopoverItems[0])
        precondition(trigBar.currentSerializedText == "Ping ", "action-only item removes trigger query")
        precondition(triggerActionsFired.last?.0 == "invite_member" && triggerActionsFired.last?.1["role"] == "editor" && triggerActionsFired.last?.1["trigger"] == "@" && triggerActionsFired.last?.1["itemId"] == "u2")
        var sheetRequests = 0
        trigBar.onTriggerSheetRequest = { match, _ in
            sheetRequests += 1
            lastSheetMatch = match
        }
        trigBar.clearText()
        trigTV.text = "See [[Launch"
        trigTV.selectedRange = NSRange(location: 12, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(lastSheetMatch?.trigger.prefix == "[[" && lastSheetMatch?.query == "Launch", "sheet trigger must request sheet")
        let sheet = MobileComposerTriggerSheetController(trigger: lastSheetMatch!.trigger, initialQuery: "Roadmap", theme: nil)
        sheet.loadViewIfNeeded()
        let table = UITableView()
        precondition(sheet.tableView(table, numberOfRowsInSection: 0) == 0, "old suggestions do not match the sheet query")
        trigBar.onTriggerSheetUpdate = { triggers in
            guard let trigger = triggers.first(where: { $0.prefix == sheet.triggerPrefix }) else { return }
            sheet.update(trigger: trigger, items: trigger.items ?? [])
        }
        trigBar.dispatchTriggerQuery(trigger: lastSheetMatch!.trigger, query: "Roadmap")
        wait("debounced sheet query did not fire") { triggerQueriesFired.last?.0 == "search_docs" }
        precondition(triggerQueriesFired.last?.1["query"] == "Roadmap")
        let queryCount = triggerQueriesFired.count
        let refreshedJSON = triggerJSON.replacingOccurrences(of: "Launch Plan", with: "Roadmap")
        let refreshed = try decoder.decode(MobileReply.self, from: Data(refreshedJSON.utf8))
        trigBar.update(refreshed.screen!.composer!)
        settle()
        precondition(sheetRequests == 1 && triggerQueriesFired.count == queryCount, "model reconciliation must not reopen the sheet or start another query")
        precondition(sheet.tableView(table, numberOfRowsInSection: 0) == 1, "open sheet must show refreshed suggestions matching its own search text")
        trigBar.clearText()
        trigTV.text = "/"
        trigTV.selectedRange = NSRange(location: 1, length: 0)
        trigBar.textViewDidChange(trigTV)
        precondition(trigBar.currentSerializedText == "", "action presentation must remove prefix")
        precondition(triggerActionsFired.last?.0 == "run_slash" && triggerActionsFired.last?.1["trigger"] == "/")
        final class FakeSpeechProvider: MobileSpeechProviding {
            var emit: ((MobileSpeechEvent) -> Void)?
            var ended = false
            var stopped = false
            func authorization(for permission: MobileSpeechPermission) -> MobileSpeechAuthorization { .granted }
            func requestAuthorization(for permission: MobileSpeechPermission, completion: @escaping (MobileSpeechAuthorization) -> Void) { completion(.granted) }
            func supportsOnDevice(_ request: MobileSpeechRequest) -> Bool { true }
            func start(_ request: MobileSpeechRequest, onDevice: Bool, event: @escaping (MobileSpeechEvent) -> Void) throws { self.emit = event }
            func endInput() { ended = true }
            func stop() { stopped = true }
        }
        let upgradeJSON = ##"""
        {"action":"send","valueKey":"body","multiline":true,"maxLength":400,
         "leadingActions":[{"id":"add_menu","label":"Add","icon":"add","menu":[
           {"id":"pick_file","label":"Attach File","icon":"file","action":"attach_file","values":{"kind":"file"}},
           {"id":"link_issue","label":"Link Issue","activateTrigger":"#"}
         ]}],
         "trailingActions":[{"id":"dictate","label":"Dictate","icon":"audio","dictate":{"policy":"preferOnDevice"}}],
         "triggers":[{"prefix":"#","label":"Issues","presentation":"popover","items":[
           {"id":"t42","label":"ENG-42","insertText":"[ENG-42](/task/ENG-42)","tokenLabel":"#ENG-42","tint":"#10B981"}
         ]}]}
        """##
        let upgradeComp = try decoder.decode(MobileComposer.self, from: Data(upgradeJSON.utf8))
        let upBar = MobileComposerBar(upgradeComp)
        var upPopoverMatch: MobileComposerTriggerEngine.Match?
        var upPopoverItems: [MobileComposerTriggerItem] = []
        upBar.onTriggerPopoverUpdate = { m, items in
            upPopoverMatch = m
            upPopoverItems = items
        }
        let upHost = UIViewController()
        upHost.view.addSubview(upBar)
        upBar.frame = CGRect(x: 0, y: 0, width: 375, height: 110)
        upBar.layoutIfNeeded()
        let addBtn = find(UIButton.self, "native.composer.action.add_menu", in: upBar)!
        precondition(addBtn.image(for: .normal) != nil, "IconAdd must render SF Symbol image, not text fallback")
        precondition(addBtn.showsMenuAsPrimaryAction && addBtn.menu != nil && addBtn.menu!.children.count == 2, "ComposerAction.menu must attach native UIMenu with 2 items")
        upBar.activateTrigger(prefix: "#")
        precondition(upPopoverMatch?.trigger.prefix == "#" && upPopoverItems.count == 1, "activateTrigger must open inline popover")
        upBar.selectTriggerItem(upPopoverItems[0])
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) ", "selecting issue inserts wire token (got \(upBar.currentSerializedText))")
        let ins = try decoder.decode(MobileComposerInsert.self, from: Data(##"{"text":"[spec.pdf](/files/9)","tokenLabel":"spec.pdf","tint":"#6366F1"}"##.utf8))
        upBar.insertFromResult(ins)
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) ", "insertFromResult must append token cleanly (got \(upBar.currentSerializedText))")
        let fakeSpeech = FakeSpeechProvider()
        upBar.dictationProviderFactory = { fakeSpeech }
        upBar.dictationIsActiveOverride = { true }
        let micBtn = find(UIButton.self, "native.composer.action.dictate", in: upBar)!
        micBtn.sendActions(for: .touchUpInside)
        precondition(upBar.isDictating, "tapping dictate must start inline dictation")
        precondition(upHost.presentedViewController == nil, "inline dictation must NOT present any modal screen")
        precondition(micBtn.tintColor == .systemRed, "dictating button must tint red while recording")
        fakeSpeech.emit?(.partial("check this"))
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) check this", "partial dictation must stream directly into textView (got \(upBar.currentSerializedText))")
        fakeSpeech.emit?(.recognized("check this out"))
        precondition(!upBar.isDictating, "final recognition must stop dictating")
        precondition(upBar.currentSerializedText == "[ENG-42](/task/ENG-42) [spec.pdf](/files/9) check this out", "final transcript must replace partial directly in textView (got \(upBar.currentSerializedText))")
        upBar.dispose()
        func editing(_ extra: String) throws -> MobileComposer { try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","multiline":true\#(extra)}"#.utf8)) }
        let edit4 = #","edit":{"id":"m4","content":[{"text":"See "},{"text":"[spec.pdf](/files/9)","tokenLabel":"spec.pdf"},{"text":"\ntoday"}]}"#
        let edit5 = #","edit":{"id":"m5","content":[{"text":"Other"}]}"#
        let seeded = try editing(#","draftKey":"room","persistDraft":true,"initialText":"saved\n🐈""#)
        let draftBar = MobileComposerBar(seeded)
        let draftView = find(UITextView.self, "native.composer.input", in: draftBar)!
        precondition(draftBar.currentSerializedText == "saved\n🐈" && draftView.selectedRange.location == 8)
        var changes: [String] = []
        draftBar.onDraftChange = { changes.append($0) }
        draftView.text = "a new\nmessage"
        draftBar.textViewDidChange(draftView)
        draftView.selectedRange = NSRange(location: 2, length: 0)
        draftBar.update(seeded)
        precondition(draftBar.currentSerializedText == "a new\nmessage" && draftView.selectedRange.location == 2)
        draftBar.update(try editing(#","draftKey":"room","persistDraft":true"# + edit4))
        draftView.text = "editing"
        draftBar.textViewDidChange(draftView)
        draftBar.finishSend(of: "m4")
        precondition(draftBar.currentSerializedText == "a new\nmessage" && changes == ["a new\nmessage"])
        draftBar.dispose()
        let editBar = MobileComposerBar(try editing(""))
        let editHost = UIViewController()
        editHost.view.addSubview(editBar)
        editBar.frame = CGRect(x: 0, y: 0, width: 375, height: 110)
        editBar.layoutIfNeeded()
        let editView = find(UITextView.self, "native.composer.input", in: editBar)!
        let editSend = find(UIButton.self, "native.composer.send", in: editBar)!
        editBar.insertFromResult(try decoder.decode(MobileComposerInsert.self, from: Data(#"{"text":"my draft"}"#.utf8)))
        editBar.update(try editing(edit4))
        precondition(editBar.editID == "m4" && editBar.currentSerializedText == "See [spec.pdf](/files/9)\ntoday", "an edit must show the text with its tokens (got \(editBar.currentSerializedText))")
        precondition(editSend.isEnabled && editView.selectedRange.location == (editView.text as NSString).length)
        editView.text = "Changed"
        editBar.update(try editing(edit4))
        precondition(editBar.currentSerializedText == "Changed", "a refresh must keep the typed text")
        editBar.update(try editing(edit5))
        precondition(editBar.currentSerializedText == "Other", "another id must replace the text")
        editBar.update(try editing(""))
        precondition(editBar.editID == nil && editBar.currentSerializedText == "my draft", "ending the edit must restore the draft (got \(editBar.currentSerializedText))")
        editBar.update(try editing(edit4))
        editBar.finishSend(of: "m4")
        precondition(editBar.currentSerializedText == "my draft", "a confirmed edit must restore the draft")
        editBar.update(try editing(edit4))
        precondition(editBar.currentSerializedText == "my draft", "a late screen must not reopen a sent edit")
        editBar.update(try editing(""))
        editBar.finishSend(of: "m4")
        precondition(editBar.currentSerializedText == "my draft", "a late confirmation must not clear the draft")
        editBar.update(try editing(edit4))
        precondition(editBar.editID == "m4", "the same text can be edited again")
        editBar.finishSend(of: nil)
        editBar.update(try editing(""))
        precondition(editBar.currentSerializedText.isEmpty, "a draft sent before the edit began must not come back")
        precondition(!editSend.isEnabled, "an empty composer cannot send")
        editBar.update(try editing(#","allowEmpty":true"#))
        var emptySends: [String] = []
        editBar.onSend = { emptySends.append($0) }
        precondition(editSend.isEnabled, "allowEmpty must enable Send")
        editSend.sendActions(for: .touchUpInside)
        precondition(emptySends == [""], "allowEmpty must send an empty text")
        editBar.dispose()
        for multiline in [false, true] {
            let model = try decoder.decode(MobileComposer.self, from: Data(#"{"action":"send","multiline":\#(multiline),"maxLength":4,"edit":{"id":"emoji","content":[{"text":"😀😀😀😀"}]}}"#.utf8))
            let bar = MobileComposerBar(model)
            precondition(bar.currentSerializedText == "😀😀😀😀")
            let deletion = NSRange(location: 6, length: 2)
            let insertion = NSRange(location: 8, length: 0)
            if multiline {
                let view = find(UITextView.self, "native.composer.input", in: bar)!
                precondition(bar.textView(view, shouldChangeTextIn: deletion, replacementText: ""), "deleting an emoji must work at the limit")
                precondition(!bar.textView(view, shouldChangeTextIn: insertion, replacementText: "x"), "a fifth code point must be refused")
                bar.textViewDidChange(view)
                precondition(bar.currentSerializedText == "😀😀😀😀", "valid text must survive the change callback")
                let send = find(UIButton.self, "native.composer.send", in: bar)!
                view.text = "😀😀😀😀😀😀"
                bar.textViewDidChange(view)
                precondition(bar.currentSerializedText == "😀😀😀😀😀😀", "an oversized buffer must stay editable")
                precondition(!send.isEnabled, "an oversized buffer cannot be sent")
                precondition(bar.textView(view, shouldChangeTextIn: deletion, replacementText: ""), "an edit can shorten an oversized buffer")
            } else {
                let field = find(UITextField.self, "native.composer.input", in: bar)!
                precondition(bar.textField(field, shouldChangeCharactersIn: deletion, replacementString: ""), "deleting an emoji must work at the limit")
                precondition(!bar.textField(field, shouldChangeCharactersIn: insertion, replacementString: "x"), "a fifth code point must be refused")
            }
            bar.dispose()
        }
    }
}
`

const componentsPublicServiceClient = `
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
`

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
        let screen = try decoder.decode(MobileScreen.self, from: Data(#"{"route":"/notes","title":"Notes","activeTab":"notes","tabs":[{"id":"notes","label":"Notes","route":"/notes","icon":"notes","hideBarOnPush":true},{"id":"files","label":"Files","route":"/files"}],"list":{"rows":[],"filters":[{"key":"archived","label":"Archived","kind":"toggle","value":"false"}],"selection":{"key":"selected","selected":[],"maximum":10},"paging":{"key":"cursor","next":"next-token","label":"More notes"}}}"#.utf8))
        precondition(screen.tabs?.count == 2 && screen.activeTab == "notes")
        precondition(screen.tabs?.first?.hideBarOnPush == true && screen.tabs?.last?.hideBarOnPush == nil)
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
        for (url, expected) in [("notesapp://notes/new?tag=work", "/notes/new?tag=work"), ("notesapp://files", "/files"), ("notesapp:/notes?tag=work", "/notes?tag=work"),
            ("notesapp:/", "/"), ("/notes?term=hello%20world", "/notes?term=hello%20world"), ("/", "/")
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

const renderingComponentChecks = `
final class RenderingProbe {
    var emit: (String) -> Void
    var disposals = 0
    var updates = 0
    var playing = true
    init(_ emit: @escaping (String) -> Void) { self.emit = emit }
    func update(_ emit: @escaping (String) -> Void) { updates += 1; self.emit = emit }
    func dispose() { disposals += 1; playing = false; emit("image.0") }
}
@main struct RenderingChecks {
    static func component(_ id: String, payload: String = "{}", name: String = "gofastr.media/v1", destinations: [String: String] = ["image.0": "/allowed"], actions: [String: String]? = nil) throws -> MobileComponent {
        var object: [String: Any] = ["id": id, "name": name, "payload": payload, "destinations": destinations]
        if let actions { object["actions"] = actions }
        let bytes = try JSONSerialization.data(withJSONObject: object)
        return try JSONDecoder().decode(MobileComponent.self, from: bytes)
    }
    static func rejects(_ body: () throws -> Void) {
        do { try body() } catch { return }
        preconditionFailure("invalid component was accepted")
    }
    static func main() throws {
        let legacy = try JSONDecoder().decode(MobileScreen.self, from: Data(#"{"route":"/legacy","title":"Legacy"}"#.utf8))
        precondition(legacy.components == nil)
        let screenData = try JSONSerialization.data(withJSONObject: ["route": "/editor", "title": "Editor", "components": [["id": "media", "name": "gofastr.media/v1", "payload": "{}"]]])
        let screen = try JSONDecoder().decode(MobileScreen.self, from: screenData)
        precondition(screen.components?.first?.destinations == [:] && screen.components?.first?.actions == [:] && screen.images == nil && screen.attachments == nil)
        let emptyMedia = try screen.components!.first!.decodePayload(GofastrMediaPayload.self)
        precondition(emptyMedia.images == nil)
        let limit = MobileComponent.maximumPayloadBytes
        _ = try component("max", payload: "\"" + String(repeating: "a", count: limit - 2) + "\"")
        rejects { _ = try component("large", payload: "\"" + String(repeating: "a", count: limit - 1) + "\"") }
        rejects { _ = try component("utf8", payload: "\"" + String(repeating: "é", count: limit / 2) + "\"") }
        rejects { _ = try component("empty", payload: "") }
        rejects { _ = try component("broken", payload: "{bad") }
        rejects { _ = try component("") }
        rejects { _ = try component("missing", name: "") }
        rejects { _ = try component("routes", destinations: ["image.0": ""]) }
        rejects { _ = try component("routes", destinations: ["image.0": String(repeating: "x", count: 4097)]) }
        rejects { _ = try component("routes", destinations: Dictionary(uniqueKeysWithValues: (0..<201).map { ("event.\($0)", "/allowed") })) }
        rejects { _ = try component("bad-action-key", destinations: [:], actions: ["../bad": "leave"]) }
        rejects { _ = try component("bad-action-val", destinations: [:], actions: ["leave": ""]) }
        rejects { _ = try component("bad-action-space", destinations: [:], actions: ["leave": "bad action"]) }
        rejects { _ = try component("bad-action-len", destinations: [:], actions: ["leave": String(repeating: "a", count: 129)]) }
        rejects { _ = try component("overlap", destinations: ["leave": "/done"], actions: ["leave": "leave_call"]) }
        rejects { _ = try component("too-many-actions", destinations: [:], actions: Dictionary(uniqueKeysWithValues: (0..<201).map { ("act.\($0)", "run") })) }
        rejects { _ = try JSONDecoder().decode(MobileComponent.self, from: Data(#"{"id":"x","name":"gofastr.media/v1","payload":{}}"#.utf8)) }
        rejects { _ = try GofastrMediaPayload.decode(String(repeating: " ", count: limit + 1)) }
        var created: [RenderingProbe] = []
        var events: [MobileComponentEvent] = []
        let reconciler = MobileComponentReconciler<RenderingProbe>(make: { _, emit in
            let probe = RenderingProbe(emit)
            created.append(probe)
            return probe
        }, update: { probe, _, emit in probe.update(emit) }, dispose: { $0.dispose() }, emit: { events.append($0) })
        let first = try component("first")
        let second = try component("second")
        try reconciler.reconcile([first, second])
        let original = reconciler.resources[0]
        original.emit("https://untrusted.invalid")
        original.emit("file.99")
        precondition(events.isEmpty, "unknown keys and direct routes must be ignored")
        original.emit("image.0")
        let checkpointEvent = events.last!
        precondition(checkpointEvent.destination == "/allowed" && reconciler.contains(checkpointEvent))
        try reconciler.reconcile([second, first])
        precondition(created.count == 2 && reconciler.resources[1] === original && original.playing)
        try reconciler.reconcile([second, first])
        precondition(original.disposals == 0 && reconciler.contains(checkpointEvent))
        let queuedBeforeRemap = original.emit
        let remapped = try component("first", destinations: ["image.0": "/updated"])
        try reconciler.reconcile([remapped, second])
        precondition(created.count == 2 && reconciler.resources[0] === original && original.playing)
        precondition(!reconciler.contains(checkpointEvent), "an in-flight checkpoint must not use an outdated route map")
        let countBeforeRemapCallback = events.count
        queuedBeforeRemap("image.0")
        precondition(events.count == countBeforeRemapCallback, "queued callbacks from the old route map are revoked")
        original.emit("image.0")
        precondition(events.last!.destination == "/updated" && events.last!.action == nil)
        let withActions = try component("first", destinations: ["image.0": "/updated"], actions: ["leave": "leave_call"])
        try reconciler.reconcile([withActions, second])
        precondition(created.count == 2 && reconciler.resources[0] === original && original.disposals == 0)
        original.emit("leave")
        let leaveEvent = events.last!
        precondition(leaveEvent.action == "leave_call" && leaveEvent.destination == nil && reconciler.contains(leaveEvent))
        let queuedBeforeActionRebind = original.emit
        let countBeforeActionRebind = events.count
        let reboundActions = try component("first", destinations: ["image.0": "/updated"], actions: ["leave": "end_all_call"])
        try reconciler.reconcile([reboundActions, second])
        precondition(created.count == 2 && reconciler.resources[0] === original && original.disposals == 0)
        precondition(!reconciler.contains(leaveEvent), "action map updates invalidate prior event generations")
        queuedBeforeActionRebind("leave")
        precondition(events.count == countBeforeActionRebind, "old emitter is revoked on action-only update")
        original.emit("leave")
        precondition(events.last!.action == "end_all_call" && events.last!.destination == nil)
        let queuedBeforeUpdate = original.emit
        let countBeforeUpdate = events.count
        try reconciler.reconcile([try component("first", payload: #"{"changed":true}"#), second])
        precondition(original.disposals == 0 && original.playing && created.count == 2)
        precondition(reconciler.resources[0] === original && original.updates == 4 && created[1].updates == 0)
        queuedBeforeUpdate("image.0")
        precondition(events.count == countBeforeUpdate, "payload updates revoke old queued emitters without replacing the resource")
        original.emit("image.0")
        precondition(events.count == countBeforeUpdate + 1 && events.last!.destination == "/allowed")
        let countBeforeRemove = events.count
        try reconciler.reconcile([second])
        precondition(original.disposals == 1 && events.count == countBeforeRemove)
        original.emit("image.0")
        precondition(events.count == countBeforeRemove, "removed callbacks cannot navigate")
        rejects { _ = try reconciler.reconcile([second, second]) }
        precondition(reconciler.resources.count == 1 && reconciler.resources[0] === created[1])
        created[1].emit("image.0")
        let beforeDisappearance = events.last!
        reconciler.disposeAll()
        reconciler.disposeAll()
        precondition(created.allSatisfy { $0.disposals == 1 } && reconciler.resources.isEmpty)
        try reconciler.reconcile([second])
        precondition(!reconciler.contains(beforeDisappearance), "reappearing identical content must not revive prior callbacks")
        let last = reconciler.resources[0]
        let countBeforeFactoryReplace = events.count
        try reconciler.reconcile([try component("second", name: "other.component/v1")])
        precondition(last.disposals == 1 && events.count == countBeforeFactoryReplace)
        reconciler.disposeAll()
        try reconciler.reconcile([first, second])
        let awaitingPermission = reconciler.resources[0]
        let suspendedSibling = reconciler.resources[1]
        let beforeInactivity = events.count
        reconciler.dispose(where: { $0 !== awaitingPermission })
        precondition(reconciler.resources.count == 1 && reconciler.resources[0] === awaitingPermission)
        precondition(suspendedSibling.disposals == 1 && events.count == beforeInactivity)
        try reconciler.reconcile([first, second])
        precondition(reconciler.resources[0] === awaitingPermission && awaitingPermission.disposals == 0)
        reconciler.disposeAll()
        precondition(awaitingPermission.disposals == 1)
        var released: RenderingProbe?
        do {
            let temporary = MobileComponentReconciler<RenderingProbe>(make: { _, emit in
                let probe = RenderingProbe(emit); released = probe; return probe
            }, update: { probe, _, emit in probe.update(emit) }, dispose: { $0.dispose() }, emit: { _ in preconditionFailure("retired event escaped") })
            try temporary.reconcile([first])
        }
        precondition(released?.disposals == 1)
        let failing = MobileComponentReconciler<RenderingProbe>(make: { _, _ in throw MobileComponentFailure.unavailable("absent") }, update: { _, _, _ in }, dispose: { $0.dispose() }, emit: { _ in })
        let unavailable = try failing.reconcile([first])
        precondition(unavailable.count == 1 && unavailable[0].id == first.id && failing.resources.isEmpty)
        failing.disposeAll()
        var updateResources: [RenderingProbe] = []
        var updateEvents = 0
        let updateFailure = MobileComponentReconciler<RenderingProbe>(make: { _, emit in
            let probe = RenderingProbe(emit); updateResources.append(probe); return probe
        }, update: { probe, model, emit in
            if model.payload == #"{"fail":true}"# { throw MobileComponentFailure.invalidPayload }
            probe.update(emit)
        }, dispose: { $0.dispose() }, emit: { _ in updateEvents += 1 })
        try updateFailure.reconcile([first, second])
        let failed = updateResources[0]
        let queuedBeforeFailure = failed.emit
        let issues = try updateFailure.reconcile([try component("first", payload: #"{"fail":true}"#), second])
        precondition(issues.count == 1 && failed.disposals == 1 && updateFailure.resources[0] === updateResources[1])
        precondition(updateResources[1].playing && updateResources[1].disposals == 0)
        queuedBeforeFailure("image.0")
        precondition(updateEvents == 0, "failed update events are revoked before disposal")
        try updateFailure.reconcile([first, second])
        precondition(updateResources.count == 3 && updateResources[1].disposals == 0)
        updateFailure.disposeAll()
        let children = MobileKeyedResources<RenderingProbe>(dispose: { $0.dispose() })
        children.reconcile(["photo", "audio"]) { _ in RenderingProbe { _ in } }
        let photo = children["photo"]!
        let audio = children["audio"]!
        children.reconcile(["audio", "new-photo", "photo"]) { _ in RenderingProbe { _ in } }
        precondition(children.resources[0] === audio && children.resources[2] === photo && audio.playing && photo.disposals == 0)
        children.reconcile(["audio", "new-photo"]) { _ in RenderingProbe { _ in } }
        precondition(photo.disposals == 1 && audio.disposals == 0 && audio.playing)
        let audioState = MobileRetainedResource<MobileAudioDocument, RenderingProbe>(dispose: { $0.dispose() })
        let document = MobileAudioDocument(file: MobileFileExport(name: "one.wav", mediaType: "audio/wav", data: "AQ=="), durationMillis: 1)
        let firstPlayer = audioState.update(document) { _ in RenderingProbe { _ in } }!
        let unchangedPlayer = audioState.update(document) { _ in preconditionFailure("unchanged audio was recreated") }!
        precondition(unchangedPlayer === firstPlayer && firstPlayer.playing && firstPlayer.disposals == 0)
        let changedDocument = MobileAudioDocument(file: MobileFileExport(name: "one.wav", mediaType: "audio/wav", data: "Ag=="), durationMillis: 1)
        let replacementPlayer = audioState.update(changedDocument) { _ in RenderingProbe { _ in } }!
        precondition(firstPlayer.disposals == 1 && replacementPlayer !== firstPlayer)
        audioState.update(nil) { _ in preconditionFailure("removed audio was created") }
        precondition(replacementPlayer.disposals == 1 && audioState.resource == nil)
        let media = try GofastrMediaPayload.decode(#"{"images":[{"id":"photo","alt":"Photo","data":"AQ==","width":1,"height":1,"destination":"https://untrusted.invalid"},{"id":"photo2","alt":"Second","data":"AQ==","width":1,"height":1}],"attachments":[{"id":"file","name":"Private file","mediaType":"text/plain","size":1,"destination":"/payload-route"}],"preview":{"file":{"id":"preview","name":"Preview","mediaType":"text/plain","size":1,"destination":"/payload-preview"},"text":"Content"}}"#)
        precondition(media.eventImages.map { $0.destination! } == ["image.0", "image.1"])
        precondition(media.eventAttachments.map(\.destination) == ["file.0"])
        precondition(media.eventImages[0].id == "photo" && media.eventAttachments[0].id == "file")
        precondition(media.preview?.file.name == "Preview" && media.preview?.text == "Content")
        print("Rendering component wire bounds, keyed playback retention, event allowlist, and disposal checks passed")
    }
}
`

const extensionHostFoundationChecks = `
import Foundation
struct Reading: Codable { let z: Int; let a: String }
struct Broken: LocalizedError { var errorDescription: String? { "The sensor is busy." } }
@main
struct ExtensionHostChecks {
    static func main() throws {
        precondition(MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: #"{"a":1}"#))
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: "[1]"))
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: "{"))
        precondition(!MobileExtensionHost.validEvent(extensionName: "", payload: "{}"))
        precondition(!MobileExtensionHost.validEvent(extensionName: String(repeating: "a", count: 86), payload: "{}"))
        let large = #"{"a":""# + String(repeating: "x", count: MobileExtensionHost.maximumEventPayloadBytes) + #""}"#
        precondition(!MobileExtensionHost.validEvent(extensionName: "example.sensor/v1", payload: large))
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}"))
        var received: [(String, String)] = []
        let first = MobileExtensionHost.installEventSink { name, payload in received.append((name, payload)); return true }
        precondition(MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: #"{"n":1}"#))
        precondition(received.count == 1 && received[0].0 == "example.sensor/v1" && received[0].1 == #"{"n":1}"#)
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "[]"))
        precondition(MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", encodable: Reading(z: 2, a: "b")))
        precondition(received.last?.1 == #"{"a":"b","z":2}"#, "encodable events use sorted keys")
        var mainDelivery = false
        let second = MobileExtensionHost.installEventSink { _, _ in mainDelivery = Thread.isMainThread; return true }
        MobileExtensionHost.uninstallEventSink(first) // a stale token leaves the newer sink
        let sent = DispatchSemaphore(value: 0)
        var queued = false
        DispatchQueue.global().async {
            queued = MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}")
            sent.signal()
        }
        sent.wait()
        let deadline = Date().addingTimeInterval(5)
        while !mainDelivery && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(queued && mainDelivery, "background emit must reach the sink on main")
        MobileExtensionHost.uninstallEventSink(second)
        precondition(!MobileExtensionHost.emitEvent(extensionName: "example.sensor/v1", payload: "{}"))
        guard case .completed(let json) = try MobileServiceExtensionResult.completed(encodable: Reading(z: 1, a: "x")) else { preconditionFailure("completed(encodable:)") }
        precondition(json == #"{"a":"x","z":1}"#)
        func message(_ error: Error) -> String {
            switch MobileServiceExtensionError.outcome(for: error) {
            case .completed(let value): return "completed " + value
            case .cancelled: return "cancelled"
            case .denied(let text): return "denied " + (text ?? "-")
            case .unsupported(let text): return "unsupported " + (text ?? "-")
            case .failed(let text): return "failed " + (text ?? "-")
            }
        }
        precondition(message(CancellationError()) == "cancelled")
        precondition(message(MobileServiceExtensionError.denied("No access.")) == "denied No access.")
        precondition(message(MobileServiceExtensionError.unsupported(nil)) == "unsupported -")
        precondition(message(MobileServiceExtensionError.cancelled) == "cancelled")
        precondition(message(Broken()) == "failed The sensor is busy.")
        precondition(message(URLError(.badURL)).hasPrefix("failed "))
        precondition(message(NSError(domain: "x", code: 1)) == "failed -" || message(NSError(domain: "x", code: 1)).hasPrefix("failed "))
        do {
            _ = try JSONDecoder().decode(Reading.self, from: Data("{}".utf8))
            preconditionFailure("decoded")
        } catch { precondition(message(error) == "failed The request is not valid.") }
        print("ok")
    }
}
`

const swiftUIBridgeCatalystChecks = `
import SwiftUI
import UIKit
struct BadgeProps: Decodable, Equatable { let title: String; let count: Int }
enum BadgeFactory: MobileComponentExtensionFactory {
    static let name = "example.badge/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: BadgeProps, context) in
            Button("\(props.title) \(props.count)") { context.emit("open") }
                .font(.headline)
        }
    }
}
struct Request: Decodable { let delayMillis: Int; let fail: String? }
struct Answer: Encodable { let echoed: Int }
enum SlowService: MobileAsyncServiceExtensionFactory {
    static let name = "example.slow/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    @MainActor
    static func performAsync(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext) async throws -> MobileServiceExtensionResult {
        precondition(Thread.isMainThread)
        let request = try JSONDecoder().decode(Request.self, from: Data(payload.utf8))
        try await Task.sleep(nanoseconds: UInt64(request.delayMillis) * 1_000_000)
        if let fail = request.fail { throw MobileServiceExtensionError.denied(fail) }
        return try .completed(encodable: Answer(echoed: request.delayMillis))
    }
}
func describe(_ result: MobileServiceExtensionResult) -> String {
    switch result {
    case .completed(let json): return "completed " + json
    case .cancelled: return "cancelled"
    case .denied(let text): return "denied " + (text ?? "-")
    case .unsupported(let text): return "unsupported " + (text ?? "-")
    case .failed(let text): return "failed " + (text ?? "-")
    }
}
func wait(until done: () -> Bool) {
    let deadline = Date().addingTimeInterval(5)
    while !done() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(done(), "timed out")
}
@main
struct Checks {
    static func main() {
        let made = try! BadgeFactory.make(payload: #"{"title":"Inbox","count":3}"#, compact: true) { _ in }
        let view = made.view
        precondition(!view.translatesAutoresizingMaskIntoConstraints)
        precondition(view.backgroundColor == .clear)
        let container = UIStackView(arrangedSubviews: [view])
        container.frame = CGRect(x: 0, y: 0, width: 320, height: 480)
        container.layoutIfNeeded()
        let size = view.systemLayoutSizeFitting(UIView.layoutFittingCompressedSize)
        precondition(size.height > 0 && size.width > 0, "SwiftUI content must size the hosted view: \(size)")
        try! made.update(payload: #"{"title":"Inbox","count":4}"#) { _ in }
        for invalid in [#"{"title":"Inbox"}"#, "", "[]"] {
            do {
                _ = try BadgeFactory.make(payload: invalid, compact: false) { _ in }
                preconditionFailure("invalid payload decoded: \(invalid)")
            } catch {}
        }
        made.dispose()
        precondition(view.superview == nil, "dispose removes the hosted view")
        var events: [String] = []
        let direct = try! MobileSwiftUIComponentView(payload: #"{"title":"A","count":1}"#, emit: { events.append("first:" + $0) }) { (props: BadgeProps, context) in Text(props.title) }
        precondition(direct.props == BadgeProps(title: "A", count: 1))
        try! direct.update(payload: #"{"title":"B","count":2}"#) { events.append("second:" + $0) }
        precondition(direct.props == BadgeProps(title: "B", count: 2))
        do {
            try direct.update(payload: #"{"title":"C"}"#) { _ in }
            preconditionFailure("invalid update decoded")
        } catch {}
        precondition(direct.props == BadgeProps(title: "B", count: 2), "a failed update keeps the props")
        let context = MobileSwiftUIComponentContext(compact: true) { events.append("context:" + $0) }
        context.emit("open")
        precondition(context.compact && events == ["context:open"])
        direct.dispose()
        direct.dispose()
        try! direct.update(payload: #"{"title":"D","count":3}"#) { _ in }
        precondition(direct.props == BadgeProps(title: "B", count: 2), "updates after dispose are ignored")
        runServices()
    }
    static func runServices() {
        var outcomes: [String] = []
        SlowService.perform(payload: #"{"delayMillis":1}"#, presenter: nil) { outcomes.append(describe($0)) }
        precondition(MobileAsyncServiceTasks.isRunning(SlowService.name))
        wait { outcomes.count == 1 }
        precondition(outcomes[0] == #"completed {"echoed":1}"#, outcomes[0])
        precondition(!MobileAsyncServiceTasks.isRunning(SlowService.name))
        SlowService.perform(payload: #"{"delayMillis":1,"fail":"No sensor access."}"#, presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 2 }
        precondition(outcomes[1] == "denied No sensor access.", outcomes[1])
        SlowService.perform(payload: "not json", presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 3 }
        precondition(outcomes[2] == "failed The request is not valid.", outcomes[2])
        SlowService.perform(payload: #"{"delayMillis":5000}"#, presenter: nil) { outcomes.append(describe($0)) }
        SlowService.cancel()
        wait { outcomes.count == 4 }
        precondition(outcomes[3] == "cancelled", outcomes[3])
        precondition(!MobileAsyncServiceTasks.isRunning(SlowService.name))
        SlowService.perform(payload: #"{"delayMillis":5000}"#, presenter: nil) { outcomes.append("replaced " + describe($0)) }
        SlowService.perform(payload: #"{"delayMillis":2}"#, presenter: nil) { outcomes.append(describe($0)) }
        wait { outcomes.count == 6 }
        precondition(outcomes.contains("replaced cancelled") && outcomes.contains(#"completed {"echoed":2}"#), "\(outcomes)")
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        precondition(outcomes.count == 6, "a request settled twice")
        print("ok")
    }
}
`

const pdfPrintUIKitProbe = `
import UIKit
func verifyPDFPreviewAndPrintTypes() {
    let preview = MobilePDFPreviewControl()
    preview.suspend()
    let presenter = UIKitPrintPresenter(anchorView: preview)
    let controller = MobilePrintController(presenter: presenter, isForegroundActive: { true })
    controller.cancel()
    _ = GofastrPrint.isPrintingAvailable
}
`

const pdfPrintChecks = `
private struct PDFPrintWireFixture: Decodable {
    let preview: MobileFilePreview
    let printRequest: MobileServiceRequest
}
private final class FakePrintPresenter: MobilePrintPresenter {
    var isPrintingAvailable: Bool
    var canPrint: Bool
    var presentReturns: Bool
    var presentedData: [Data] = []
    var presentedTitles: [String] = []
    var dismissCount = 0
    var pendingCompletion: ((MobilePrintOutcome) -> Void)?
    var onPresent: (() -> Void)?
    init(available: Bool = true, canPrint: Bool = true, presentReturns: Bool = true) {
        self.isPrintingAvailable = available
        self.canPrint = canPrint
        self.presentReturns = presentReturns
    }
    func canPrintData(_ data: Data) -> Bool { canPrint }
    func present(pdfData: Data, jobTitle: String, completion: @escaping (MobilePrintOutcome) -> Void) -> Bool {
        presentedData.append(pdfData)
        presentedTitles.append(jobTitle)
        guard presentReturns else { return false }
        pendingCompletion = completion
        onPresent?()
        return true
    }
    func dismiss(animated: Bool) { dismissCount += 1 }
}
private func makeColoredPDF(pages: [(size: CGSize, r: CGFloat, g: CGFloat, b: CGFloat)]) -> Data {
    let data = NSMutableData()
    guard let consumer = CGDataConsumer(data: data as CFMutableData) else { preconditionFailure("failed to create CGDataConsumer") }
    var defaultBox = CGRect(origin: .zero, size: pages.first?.size ?? CGSize(width: 200, height: 200))
    guard let context = CGContext(consumer: consumer, mediaBox: &defaultBox, nil) else { preconditionFailure("failed to create PDF CGContext") }
    let rgb = CGColorSpaceCreateDeviceRGB()
    for page in pages {
        var box = CGRect(origin: .zero, size: page.size)
        let info = [kCGPDFContextMediaBox as String: Data(bytes: &box, count: MemoryLayout<CGRect>.size)] as CFDictionary
        context.beginPDFPage(info)
        let color = CGColor(colorSpace: rgb, components: [page.r, page.g, page.b, 1])!
        context.setFillColor(color)
        context.fill(CGRect(x: page.size.width * 0.25, y: page.size.height * 0.25, width: page.size.width * 0.5, height: page.size.height * 0.5))
        context.endPDFPage()
    }
    context.closePDF()
    return data as Data
}
private func buildSyntheticPDF(objects: [String], extraTrailer: String = "") -> Data {
    var text = "%PDF-1.4\n"
    var offsets: [Int] = [0]
    for (index, body) in objects.enumerated() {
        offsets.append(text.utf8.count)
        text += "\(index + 1) 0 obj\n\(body)\nendobj\n"
    }
    let xrefStart = text.utf8.count
    text += "xref\n0 \(objects.count + 1)\n"
    text += "0000000000 65535 f \n"
    for offset in offsets.dropFirst() {
        text += String(format: "%010d 00000 n \n", offset)
    }
    text += "trailer\n<< /Size \(objects.count + 1) /Root 1 0 R \(extraTrailer)>>\n"
    text += "startxref\n\(xrefStart)\n%%EOF\n"
    return Data(text.utf8)
}
private func samplePixelRGBA(_ image: CGImage, x: Int, y: Int) -> (UInt8, UInt8, UInt8, UInt8) {
    let width = image.width
    let height = image.height
    precondition(x >= 0 && x < width && y >= 0 && y < height)
    var buffer = [UInt8](repeating: 0, count: width * height * 4)
    let colorSpace = CGColorSpaceCreateDeviceRGB()
    guard let ctx = CGContext(data: &buffer, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4, space: colorSpace, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
    ) else { preconditionFailure("could not read rendered CGImage pixels") }
    ctx.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
    let idx = (y * width + x) * 4
    return (buffer[idx], buffer[idx + 1], buffer[idx + 2], buffer[idx + 3])
}
private func check(_ condition: Bool, _ message: String, line: Int = #line) {
    if !condition {
        fputs("check failed at line \(line): \(message)\n", stderr)
        exit(1)
    }
}
@main
enum PDFPrintChecks {
    static func main() throws {
        let fixtureURL = URL(fileURLWithPath: CommandLine.arguments[1])
        let fixture = try JSONDecoder().decode(PDFPrintWireFixture.self, from: Data(contentsOf: fixtureURL))
        check(fixture.preview.pdf?.name == "report.pdf", "preview name")
        check(fixture.preview.pdf?.mediaType == "application/pdf", "preview mediaType")
        let decodedPreviewBytes = try MobilePDFValidation.validatePreviewBytes(fixture.preview)
        check(decodedPreviewBytes.starts(with: Data("%PDF-".utf8)), "preview PDF header")
        try fixture.printRequest.validate()
        let commitPrint = MobileServiceRequest(id: "print-commit", notification: nil, share: nil, print: fixture.printRequest.print, clipboard: nil, audio: nil, incomingShare: nil,
            secureStorage: nil, location: nil, widget: nil, contacts: nil, authentication: nil, refresh: nil, commit: true)
        do {
            try commitPrint.validate()
            check(false, "print request with commit=true must be rejected")
        } catch {}
        let multiPage = makeColoredPDF(pages: [(CGSize(width: 200, height: 100), 1, 0, 0), (CGSize(width: 100, height: 200), 0, 0, 1)])
        let doc = try MobilePDFValidation.openDocument(multiPage)
        check(doc.numberOfPages == 2, "multiPage count=\(doc.numberOfPages)")
        let page1 = try MobilePDFValidation.rasterize(document: doc, pageNumber: 1, maxPixelEdge: 2048, scale: 1.0)
        check(page1.pixelWidth == 200 && page1.pixelHeight == 100 && page1.pageCount == 2, "page1 dims \(page1.pixelWidth)x\(page1.pixelHeight)")
        let corner1 = samplePixelRGBA(page1.image, x: 2, y: 2)
        check(corner1 == (255, 255, 255, 255), "background must be opaque white, got \(corner1)")
        let center1 = samplePixelRGBA(page1.image, x: 100, y: 50)
        check(center1.0 > 200 && center1.1 < 30 && center1.2 < 30 && center1.3 == 255, "page 1 center must be red, got \(center1)")
        let page2 = try MobilePDFValidation.rasterize(document: doc, pageNumber: 2, maxPixelEdge: 2048, scale: 1.0)
        check(page2.pixelWidth == 100 && page2.pixelHeight == 200, "page2 dims \(page2.pixelWidth)x\(page2.pixelHeight)")
        let center2 = samplePixelRGBA(page2.image, x: 50, y: 100)
        check(center2.2 > 200 && center2.0 < 30 && center2.1 < 30 && center2.3 == 255, "page 2 center must be blue, got \(center2)")
        let largeValid = makeColoredPDF(pages: [(CGSize(width: 4000, height: 2000), 0, 1, 0)])
        let largeDoc = try MobilePDFValidation.openDocument(largeValid)
        let largeRendered = try MobilePDFValidation.rasterize(document: largeDoc, pageNumber: 1, maxPixelEdge: 2048, scale: 2.0)
        check(largeRendered.pixelWidth == 2048 && largeRendered.pixelHeight == 1024, "expected 2048x1024, got \(largeRendered.pixelWidth)x\(largeRendered.pixelHeight)")
        var nav = MobilePDFPageNavigation(pageCount: 2)
        check(!nav.canGoPrevious && nav.canGoNext && nav.statusText == "Page 1 of 2", "nav page 1")
        check(!nav.previous(), "nav prev at 1")
        check(nav.next() && nav.currentPage == 2 && nav.canGoPrevious && !nav.canGoNext && nav.statusText == "Page 2 of 2", "nav page 2")
        check(!nav.next(), "nav next at 2")
        check(nav.previous() && nav.currentPage == 1, "nav back to 1")
        let hugePagePDF = buildSyntheticPDF(objects: ["<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 20000 100] >>"])
        let hugeDoc = try MobilePDFValidation.openDocument(hugePagePDF)
        do {
            _ = try MobilePDFValidation.rasterize(document: hugeDoc, pageNumber: 1)
            check(false, "expected page > 16384 pt to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .pageTooLarge, "expected .pageTooLarge, got \(error)") }
        let encryptedPDF = buildSyntheticPDF(objects: ["<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>",
            "<< /Filter /Standard /V 1 /R 2 /O (01234567890123456789012345678901) /U (01234567890123456789012345678901) /P -4 >>"
        ], extraTrailer: "/Encrypt 4 0 R /ID [<0123456789abcdef> <0123456789abcdef>] ")
        do {
            _ = try MobilePDFValidation.openDocument(encryptedPDF)
            check(false, "expected encrypted PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .encrypted, "expected .encrypted, got \(error)") }
        let tooManyPagesData = NSMutableData()
        guard let manyConsumer = CGDataConsumer(data: tooManyPagesData as CFMutableData) else { preconditionFailure("failed to create CGDataConsumer") }
        var smallBox = CGRect(x: 0, y: 0, width: 100, height: 100)
        guard let manyCtx = CGContext(consumer: manyConsumer, mediaBox: &smallBox, nil) else { preconditionFailure("failed to create 1001-page CGContext") }
        for _ in 0..<1001 {
            manyCtx.beginPDFPage(nil)
            manyCtx.endPDFPage()
        }
        manyCtx.closePDF()
        let tooManyPagesPDF = tooManyPagesData as Data
        check(tooManyPagesPDF.count <= MobilePDFBounds.maximumBytes, "1001-page fixture fits 1 MiB: \(tooManyPagesPDF.count)")
        do {
            _ = try MobilePDFValidation.openDocument(tooManyPagesPDF)
            check(false, "expected >1000 page PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .tooManyPages, "expected .tooManyPages, got \(error)") }
        let zeroPagePDF = buildSyntheticPDF(objects: ["<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"])
        do {
            _ = try MobilePDFValidation.openDocument(zeroPagePDF)
            check(false, "expected zero-page PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .emptyDocument || error == .corrupt, "zero-page got \(error)") }
        do {
            _ = try MobilePDFValidation.openDocument(Data("%PDF-1.4\ngarbage".utf8))
            check(false, "expected corrupt PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .corrupt || error == .emptyDocument, "corrupt got \(error)") }
        do {
            _ = try MobilePDFValidation.openDocument(Data("not a pdf".utf8))
            check(false, "expected non-PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .notPDF, "non-pdf got \(error)") }
        let oversizedData = Data("%PDF-1.4\n".utf8) + Data(repeating: 0x20, count: MobilePDFBounds.maximumBytes)
        do {
            _ = try MobilePDFValidation.openDocument(oversizedData)
            check(false, "expected >1 MiB PDF to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .tooLarge, "oversized got \(error)") }
        let mismatchedPreview = MobileFilePreview(file: MobileAttachment(id: "id", name: "a.pdf", mediaType: "application/pdf", size: multiPage.count + 1, destination: "/f", audio: nil, icon: nil, displayDetail: nil),
            caption: nil, previewTitle: nil, text: nil, pdf: MobileFileExport(name: "a.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()))
        do {
            _ = try MobilePDFValidation.validatePreviewBytes(mismatchedPreview)
            check(false, "expected size-mismatched preview to be rejected")
        } catch let error as MobilePDFValidationError { check(error == .invalidMetadata, "mismatched got \(error)") }
        let cbQueue = DispatchQueue(label: "pdf.checks.callback")
        let cancelWorker = MobilePDFPreviewWorker(callbackQueue: cbQueue, timeoutSeconds: 5.0)
        let enteredWorker = DispatchSemaphore(value: 0)
        let releaseWorker = DispatchSemaphore(value: 0)
        var cancelledCallbackCount = 0
        cancelWorker.beforeRenderHook = {
            enteredWorker.signal()
            _ = releaseWorker.wait(timeout: .now() + 2.0)
        }
        cancelWorker.render(data: multiPage, pageNumber: 1) { _ in cancelledCallbackCount += 1 }
        check(enteredWorker.wait(timeout: .now() + 2.0) == .success, "enteredWorker")
        cancelWorker.cancel()
        releaseWorker.signal()
        let drain = DispatchSemaphore(value: 0)
        cbQueue.asyncAfter(deadline: .now() + 0.1) { drain.signal() }
        check(drain.wait(timeout: .now() + 2.0) == .success, "cancel drain")
        check(cancelledCallbackCount == 0, "cancelled render must not invoke completion")
        let timeoutWorker = MobilePDFPreviewWorker(callbackQueue: cbQueue, timeoutSeconds: 0.05)
        let releaseSlow = DispatchSemaphore(value: 0)
        let timedOut = DispatchSemaphore(value: 0)
        var timeoutErrors: [MobilePDFValidationError] = []
        timeoutWorker.beforeRenderHook = { _ = releaseSlow.wait(timeout: .now() + 1.0) }
        timeoutWorker.render(data: multiPage, pageNumber: 1) { result in
            if case .failure(let err) = result { timeoutErrors.append(err) }
            timedOut.signal()
        }
        check(timedOut.wait(timeout: .now() + 2.0) == .success, "timedOut")
        releaseSlow.signal()
        check(timeoutErrors == [.timedOut], "expected single .timedOut, got \(timeoutErrors)")
        let printCallbackQueue = DispatchQueue(label: "print.checks.callback")
        func runPrint(pdf: MobileFileExport, presenter: FakePrintPresenter, foreground: Bool = true, outcome: MobilePrintOutcome? = nil
        ) -> [MobileServiceResult] {
            var results: [MobileServiceResult] = []
            let done = DispatchSemaphore(value: 0)
            let controller = MobilePrintController(presenter: presenter, isForegroundActive: { foreground }, callbackQueue: printCallbackQueue)
            if let outcome {
                presenter.onPresent = {
                    presenter.pendingCompletion?(outcome)
                    presenter.pendingCompletion?(.failed("duplicate"))
                }
            }
            controller.perform(MobilePrintRequest(pdf: pdf)) { result in
                results.append(result)
                done.signal()
            }
            check(done.wait(timeout: .now() + 2.0) == .success, "runPrint done")
            let settleDrain = DispatchSemaphore(value: 0)
            printCallbackQueue.asyncAfter(deadline: .now() + 0.05) { settleDrain.signal() }
            check(settleDrain.wait(timeout: .now() + 2.0) == .success, "runPrint drain")
            return results
        }
        let validExport = MobileFileExport(name: "Q4\u{0007} " + String(repeating: "a", count: 140) + ".pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString())
        check(MobilePrintValidation.sanitizedJobTitle(validExport.name).utf8.count <= 128, "job title len")
        check(!MobilePrintValidation.sanitizedJobTitle(validExport.name).contains("\u{0007}"), "job title control")
        let completedPresenter = FakePrintPresenter()
        let completed = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: completedPresenter, outcome: .completed)
        check(completed.count == 1 && completed[0].status == "completed", "completed=\(completed)")
        check(completedPresenter.presentedData == [multiPage] && completedPresenter.presentedTitles == ["invoice.pdf"], "presented data/title")
        let cancelledPresenter = FakePrintPresenter()
        let cancelled = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: cancelledPresenter, outcome: .cancelled)
        check(cancelled.count == 1 && cancelled[0].status == "cancelled", "cancelled=\(cancelled)")
        let unavailablePresenter = FakePrintPresenter(available: false)
        let unavailable = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: unavailablePresenter)
        check(unavailable.count == 1 && unavailable[0].status == "unsupported" && unavailablePresenter.presentedData.isEmpty, "unavailable=\(unavailable)")
        let encryptedPresenter = FakePrintPresenter()
        let encryptedRes = runPrint(pdf: MobileFileExport(name: "locked.pdf", mediaType: "application/pdf", data: encryptedPDF.base64EncodedString()), presenter: encryptedPresenter)
        check(encryptedRes.count == 1 && encryptedRes[0].status == "unsupported" && encryptedPresenter.presentedData.isEmpty, "encrypted=\(encryptedRes)")
        let corruptPresenter = FakePrintPresenter()
        let corruptRes = runPrint(pdf: MobileFileExport(name: "bad.pdf", mediaType: "application/pdf", data: Data("%PDF-1.4\n???".utf8).base64EncodedString()), presenter: corruptPresenter)
        check(corruptRes.count == 1 && corruptRes[0].status == "failed" && corruptPresenter.presentedData.isEmpty, "corrupt=\(corruptRes)")
        let oversizedPresenter = FakePrintPresenter()
        let oversizedRes = runPrint(pdf: MobileFileExport(name: "big.pdf", mediaType: "application/pdf", data: oversizedData.base64EncodedString()), presenter: oversizedPresenter)
        check(oversizedRes.count == 1 && oversizedRes[0].status == "failed" && oversizedPresenter.presentedData.isEmpty, "oversized=\(oversizedRes)")
        let bgPresenter = FakePrintPresenter()
        let bgRes = runPrint(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()), presenter: bgPresenter, foreground: false)
        check(bgRes.count == 1 && bgRes[0].status == "cancelled" && bgPresenter.presentedData.isEmpty, "bg=\(bgRes)")
        let activePresenter = FakePrintPresenter()
        let presentedSem = DispatchSemaphore(value: 0)
        activePresenter.onPresent = { presentedSem.signal() }
        let liveController = MobilePrintController(presenter: activePresenter, isForegroundActive: { true }, callbackQueue: printCallbackQueue)
        var primaryResults: [MobileServiceResult] = []
        let primaryDone = DispatchSemaphore(value: 0)
        let validReq = MobilePrintRequest(pdf: MobileFileExport(name: "invoice.pdf", mediaType: "application/pdf", data: multiPage.base64EncodedString()))
        liveController.perform(validReq) { result in
            primaryResults.append(result)
            primaryDone.signal()
        }
        check(presentedSem.wait(timeout: .now() + 2.0) == .success, "presentedSem")
        var concurrentResults: [MobileServiceResult] = []
        let concurrentDone = DispatchSemaphore(value: 0)
        liveController.perform(validReq) { result in
            concurrentResults.append(result)
            concurrentDone.signal()
        }
        check(concurrentDone.wait(timeout: .now() + 2.0) == .success, "concurrentDone")
        check(concurrentResults.count == 1 && concurrentResults[0].status == "failed", "concurrent=\(concurrentResults)")
        check(activePresenter.presentedData.count == 1, "activePresenter presented count")
        printCallbackQueue.sync {
            liveController.cancel()
            liveController.cancel()
        }
        check(primaryDone.wait(timeout: .now() + 2.0) == .success, "primaryDone")
        activePresenter.pendingCompletion?(.completed) // Late OS callback after cancel must be ignored.
        let finalDrain = DispatchSemaphore(value: 0)
        printCallbackQueue.asyncAfter(deadline: .now() + 0.05) { finalDrain.signal() }
        check(finalDrain.wait(timeout: .now() + 2.0) == .success, "finalDrain")
        check(primaryResults.count == 1 && primaryResults[0].status == "cancelled", "primary=\(primaryResults)")
        check(activePresenter.dismissCount == 1, "dismissCount=\(activePresenter.dismissCount)")
        let initialCaps: [String: String] = ["navigation/v1": "available", "editor/v1": "available", "lifecycle/v1": "available", "pdf-preview/v1": "available", "print/v1": "available", "network/v1": "available"]
        let initialOps: [String: [String]] = ["network/v1": ["status"], "print/v1": ["pdf"]]
        var veryOld = MobileHelloNegotiation(capabilities: initialCaps, operations: initialOps)
        check(veryOld.downgrade(commandError: "nativeui: invalid command"), "veryOld downgrade")
        check(!veryOld.includeOperations && veryOld.operations.isEmpty, "veryOld ops")
        check(veryOld.capabilities["lifecycle/v1"] == nil && veryOld.capabilities["pdf-preview/v1"] == nil && veryOld.capabilities["print/v1"] == nil, "veryOld caps")
        check(veryOld.capabilities["network/v1"] == "available", "veryOld keeps network")
        check(!veryOld.downgrade(commandError: "nativeui: invalid command"), "veryOld no repeat")
        var intermediate = MobileHelloNegotiation(capabilities: initialCaps, operations: initialOps)
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"print/v1\""), "strip print")
        check(intermediate.capabilities["print/v1"] == nil && intermediate.operations["print/v1"] == nil, "print stripped")
        check(intermediate.capabilities["pdf-preview/v1"] == "available" && intermediate.operations["network/v1"] == ["status"], "keeps pdf-preview")
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"pdf-preview/v1\""), "strip pdf-preview")
        check(intermediate.capabilities["pdf-preview/v1"] == nil, "pdf-preview stripped")
        check(intermediate.downgradeForErrorMessage("nativeui: invalid capability \"lifecycle/v1\""), "strip lifecycle")
        check(intermediate.capabilities["lifecycle/v1"] == nil && intermediate.includeOperations, "lifecycle stripped")
        check(!intermediate.downgradeForErrorMessage("nativeui: invalid capability \"unknown/v1\""), "unknown not stripped")
    }
}
`

const pdfUIKitProject = `
// !$*UTF8*$!
{
 archiveVersion = 1; objectVersion = 77; objects = {
  A00000000000000000000001 = {isa = PBXProject; buildConfigurationList = A00000000000000000000002; mainGroup = A00000000000000000000003; targets = (A00000000000000000000004,A00000000000000000000011,); };
  A00000000000000000000002 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000005,); defaultConfigurationName = Debug; };
  A00000000000000000000003 = {isa = PBXGroup; children = (A00000000000000000000006,A00000000000000000000007,A00000000000000000000012,A00000000000000000000013,); sourceTree = "<group>"; };
  A00000000000000000000004 = {isa = PBXNativeTarget; name = PDFUIKit; productName = PDFUIKit; productReference = A00000000000000000000007; productType = "com.apple.product-type.bundle.unit-test"; buildConfigurationList = A00000000000000000000008; buildPhases = (A00000000000000000000009,); dependencies = (A00000000000000000000017,); fileSystemSynchronizedGroups = (A00000000000000000000006,); };
  A00000000000000000000005 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {SDKROOT = iphonesimulator; IPHONEOS_DEPLOYMENT_TARGET = 17.0; ALWAYS_SEARCH_USER_PATHS = NO; }; };
  A00000000000000000000006 = {isa = PBXFileSystemSynchronizedRootGroup; path = Sources; sourceTree = "<group>"; };
  A00000000000000000000007 = {isa = PBXFileReference; path = PDFUIKit.xctest; sourceTree = BUILT_PRODUCTS_DIR; explicitFileType = wrapper.cfbundle; };
  A00000000000000000000008 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000010,); defaultConfigurationName = Debug; };
  A00000000000000000000009 = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
  A00000000000000000000010 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {TEST_HOST = "$(BUILT_PRODUCTS_DIR)/PDFUIKitHost.app/PDFUIKitHost"; BUNDLE_LOADER = "$(TEST_HOST)"; PRODUCT_BUNDLE_IDENTIFIER = dev.gofastr.pdfuikittests; PRODUCT_NAME = "$(TARGET_NAME)"; GENERATE_INFOPLIST_FILE = YES; SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; }; };
  A00000000000000000000011 = {isa = PBXNativeTarget; name = PDFUIKitHost; productName = PDFUIKitHost; productReference = A00000000000000000000013; productType = "com.apple.product-type.application"; buildConfigurationList = A00000000000000000000014; buildPhases = (A00000000000000000000015,); fileSystemSynchronizedGroups = (A00000000000000000000012,); };
  A00000000000000000000012 = {isa = PBXFileSystemSynchronizedRootGroup; path = Host; sourceTree = "<group>"; };
  A00000000000000000000013 = {isa = PBXFileReference; path = PDFUIKitHost.app; sourceTree = BUILT_PRODUCTS_DIR; explicitFileType = wrapper.application; };
  A00000000000000000000014 = {isa = XCConfigurationList; buildConfigurations = (A00000000000000000000016,); defaultConfigurationName = Debug; };
  A00000000000000000000015 = {isa = PBXSourcesBuildPhase; buildActionMask = 2147483647; files = (); runOnlyForDeploymentPostprocessing = 0; };
  A00000000000000000000016 = {isa = XCBuildConfiguration; name = Debug; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = dev.gofastr.pdfuikit; PRODUCT_NAME = "$(TARGET_NAME)"; GENERATE_INFOPLIST_FILE = YES; INFOPLIST_KEY_UIApplicationSceneManifest_Generation = YES; SWIFT_VERSION = 5.0; TARGETED_DEVICE_FAMILY = "1,2"; }; };
  A00000000000000000000017 = {isa = PBXTargetDependency; target = A00000000000000000000011; targetProxy = A00000000000000000000018; };
  A00000000000000000000018 = {isa = PBXContainerItemProxy; containerPortal = A00000000000000000000001; proxyType = 1; remoteGlobalIDString = A00000000000000000000011; remoteInfo = PDFUIKitHost; };
 };
 rootObject = A00000000000000000000001;
}

`
