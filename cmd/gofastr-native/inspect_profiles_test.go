package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestInspectLinuxPortalProfile(t *testing.T) {
	profiles := inspectProfiles()
	index := slices.IndexFunc(profiles, func(profile inspectProfile) bool { return profile.Name == "linux-gpu-portal" })
	if index == -1 {
		t.Fatal("missing linux-gpu-portal inspect profile")
	}
	profile := profiles[index]
	if profile.Renderer != "gpu" || profile.Caps["files/v1"] != "available" ||
		!slices.Equal(profile.Operations["files/v1"], []string{nativeui.FileStreamOperation, nativeui.FileMultiImportOperation, nativeui.FileFolderImportOperation}) {
		t.Fatalf("Linux portal profile = %+v", profile)
	}
}

func TestInspectStreamShareProfiles(t *testing.T) {
	for _, profile := range inspectProfiles() {
		hasStreamShare := slices.Contains(profile.Operations[string(nativeui.CapabilitySharing)], sharing.ShareStreamFiles)
		want := profile.Name == "android" || profile.Name == "win32" || profile.Name == "windows-gpu"
		if hasStreamShare != want {
			t.Errorf("profile %q stream-files advertised = %t, want %t (ops=%v)", profile.Name, hasStreamShare, want, profile.Operations[string(nativeui.CapabilitySharing)])
		}
	}
}

func TestInspectWindowsMediaControlsProfiles(t *testing.T) {
	profiles := inspectProfiles()
	wantOps := []string{"publish", "clear", "observe-controls"}
	for _, name := range []string{"win32", "windows-gpu"} {
		index := slices.IndexFunc(profiles, func(profile inspectProfile) bool { return profile.Name == name })
		if index == -1 {
			t.Fatalf("missing %s inspect profile", name)
		}
		profile := profiles[index]
		if profile.Caps["media-controls/v1"] != "available" || !slices.Equal(profile.Operations["media-controls/v1"], wantOps) {
			t.Fatalf("%s media-controls profile = cap %q ops %v, want available %v",
				name, profile.Caps["media-controls/v1"], profile.Operations["media-controls/v1"], wantOps)
		}
	}
	for _, name := range []string{"gpu", "linux-gpu-portal"} {
		index := slices.IndexFunc(profiles, func(profile inspectProfile) bool { return profile.Name == name })
		if index == -1 {
			t.Fatalf("missing %s inspect profile", name)
		}
		profile := profiles[index]
		if _, present := profile.Caps["media-controls/v1"]; present || len(profile.Operations["media-controls/v1"]) != 0 {
			t.Fatalf("%s unexpectedly advertised media-controls/v1: %+v", name, profile)
		}
	}
}

// Keep the synthetic profiles aligned with the actual Hello declarations.
// Dynamic declarations contribute a name. Their values depend on the build
// and environment described by the profile.
func TestInspectProfilesMatchRendererDeclarations(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	block := func(source, from, to string) string {
		t.Helper()
		_, tail, found := strings.Cut(source, from)
		part, _, closed := strings.Cut(tail, to)
		if !found || !closed {
			t.Fatalf("could not locate renderer declaration between %q and %q", from, to)
		}
		return part
	}
	dictionary := regexp.MustCompile(`["']([a-z-]+/v1)["']:\s*(?:["'](available|fallback|unavailable)["'])?`)
	dictionaryFacts := func(source string) map[string]string {
		facts := make(map[string]string)
		for _, match := range dictionary.FindAllStringSubmatch(source, -1) {
			facts[match[1]] = match[2]
		}
		return facts
	}

	iosSource := read("render/ios/GofastrNative.swift")
	ios := dictionaryFacts(block(iosSource, "private var advertisedCapabilities: [String: String] {", "].merging("))
	runner := read("render/ios/GofastrServiceRunner.swift")
	maps.Copy(ios, dictionaryFacts(block(runner, "public static func capabilities()", "public func perform(")))
	maps.Copy(ios, dictionaryFacts(block(runner, "static func nativeCapabilities()", "private static var speechCapabilities")))
	maps.Copy(ios, dictionaryFacts(block(read("render/ios/GofastrSpeechSession.swift"), "var facts:", "enum MobileSpeechPermission")))
	iosOperations := make(map[string][]string)
	quoted := regexp.MustCompile(`"([a-z-]+)"`)
	for _, match := range regexp.MustCompile(`operations\["([a-z-]+/v1)"\] = \[([^\]]+)\]`).FindAllStringSubmatch(iosSource, -1) {
		for _, operation := range quoted.FindAllStringSubmatch(match[2], -1) {
			iosOperations[match[1]] = append(iosOperations[match[1]], operation[1])
		}
	}
	android := make(map[string]string)
	activity := read("render/android/GofastrActivity.java")
	androidHello := block(activity, "Map<String,String> caps =", "Map<String,List<String>> operations =")
	for _, match := range regexp.MustCompile(`"([a-z]+)"`).FindAllStringSubmatch(block(androidHello, "new String[]{", "}"), -1) {
		android[match[1]+"/v1"] = "available"
	}
	for _, match := range regexp.MustCompile(`caps\.put\("([a-z-]+/v1)",\s*(?:"(available|fallback|unavailable)")?`).FindAllStringSubmatch(androidHello, -1) {
		android[match[1]] = match[2]
	}
	brightness := read("render/android/WindowBrightness.java")
	brightnessCapability := regexp.MustCompile(`\bCAPABILITY\s*=\s*"([a-z-]+/v1)"`).FindStringSubmatch(brightness)
	brightnessSupport := regexp.MustCompile(`caps\.put\(WindowBrightness\.CAPABILITY,\s*"(available|fallback|unavailable)"\)`).FindStringSubmatch(activity)
	brightnessOps := regexp.MustCompile(`\bSET\s*=\s*"([a-z-]+)",\s*RESET\s*=\s*"([a-z-]+)"`).FindStringSubmatch(brightness)
	if len(brightnessCapability) != 2 || len(brightnessSupport) != 2 || len(brightnessOps) != 3 {
		t.Fatal("could not find the Android window brightness declaration")
	}
	android[brightnessCapability[1]] = brightnessSupport[1]
	if strings.Contains(androidHello, "caps.put(BluetoothLE.CAPABILITY,") {
		bluetooth := regexp.MustCompile(`CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(read("render/android/BluetoothLE.java"))
		if len(bluetooth) != 2 {
			t.Fatal("could not find the Android Bluetooth LE capability declaration")
		}
		android[bluetooth[1]] = ""
	}
	if strings.Contains(androidHello, "caps.put(NfcReader.CAPABILITY,") {
		nfcCap := regexp.MustCompile(`CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(read("render/android/NfcReader.java"))
		if len(nfcCap) != 2 {
			t.Fatal("could not find the Android NFC capability declaration")
		}
		android[nfcCap[1]] = ""
	}
	delete(android, "network/v1") // Only declared with the network status opt-in.
	oauth := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(read("render/android/OAuthLogin.java"))
	if len(oauth) != 2 || !strings.Contains(androidHello, "caps.put(OAuthLogin.CAPABILITY,") {
		t.Fatal("could not find the Android OAuth capability declaration")
	}
	android[oauth[1]] = "unavailable" // The default host has no OAuth redirect URI.
	passkeys := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(read("render/android/Passkeys.java"))
	if len(passkeys) != 2 ||
		!strings.Contains(activity, "applyPasskeySupport(caps, operations);") ||
		!strings.Contains(activity, `capabilities.put(Passkeys.CAPABILITY, passkeys ? "available" : "unavailable")`) {
		t.Fatal("could not find the Android passkeys capability declaration")
	}
	android[passkeys[1]] = "unavailable" // The default host has no configured relying party ID.
	orientationSource := read("render/android/ScreenOrientation.java")
	orientation := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(orientationSource)
	if len(orientation) != 2 || !strings.Contains(androidHello, `caps.put(ScreenOrientation.CAPABILITY, "available")`) ||
		!strings.Contains(activity, "operations.put(ScreenOrientation.CAPABILITY, ScreenOrientation.operations())") {
		t.Fatal("could not find the Android orientation capability and operations")
	}
	android[orientation[1]] = "available"
	orientationConstants := block(orientationSource, "private static final String PORTRAIT", ";")
	var orientationOperations []string
	for _, match := range quoted.FindAllStringSubmatch(orientationConstants, -1) {
		orientationOperations = append(orientationOperations, match[1])
	}
	statusBar := read("render/android/StatusBar.java")
	statusBarCapability := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(statusBar)
	if len(statusBarCapability) != 2 || !strings.Contains(androidHello, `caps.put(StatusBar.CAPABILITY, "available")`) {
		t.Fatal("could not find the Android status-bar capability declaration")
	}
	android[statusBarCapability[1]] = "available"
	grids := read("render/android/Grids.java")
	gridCapability := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(grids)
	if len(gridCapability) != 2 || !strings.Contains(androidHello, `caps.put(Grids.CAPABILITY, "available")`) {
		t.Fatal("could not find the Android grid capability declaration")
	}
	android[gridCapability[1]] = "available"
	richText := read("render/android/RichText.java")
	richTextCapability := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(richText)
	if len(richTextCapability) != 2 || !strings.Contains(androidHello, `caps.put(RichText.CAPABILITY, "available")`) {
		t.Fatal("could not find the Android rich-text capability declaration")
	}
	android[richTextCapability[1]] = "available"
	var statusBarOps []string
	for _, match := range quoted.FindAllStringSubmatch(block(statusBar, "String LIGHT_ICONS", ";"), -1) {
		statusBarOps = append(statusBarOps, match[1])
	}
	audioObserver := read("render/android/AudioObserver.java")
	audioRouteOp := regexp.MustCompile(`\bOBSERVE_ROUTE\s*=\s*"([a-z-]+)"`).FindStringSubmatch(audioObserver)
	audioIntOp := regexp.MustCompile(`\bOBSERVE_INTERRUPTIONS\s*=\s*"([a-z-]+)"`).FindStringSubmatch(audioObserver)
	audioSelectOp := regexp.MustCompile(`\bSELECT_ROUTE\s*=\s*"([a-z-]+)"`).FindStringSubmatch(audioObserver)
	if len(audioRouteOp) != 2 || len(audioIntOp) != 2 || len(audioSelectOp) != 2 {
		t.Fatal("could not find the Android audio operation declarations")
	}
	audioOps := []string{audioRouteOp[1], audioIntOp[1], audioSelectOp[1]}
	photoLibrary := read("render/android/PhotoLibrary.java")
	photoLibraryCapability := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(photoLibrary)
	photoLibrarySave := regexp.MustCompile(`static final String SAVE = "([a-z-]+)"`).FindStringSubmatch(photoLibrary)
	photoLibraryPickMedia := regexp.MustCompile(`static final String PICK_MEDIA = "([a-z-]+)"`).FindStringSubmatch(photoLibrary)
	if len(photoLibraryCapability) != 2 || len(photoLibrarySave) != 2 || len(photoLibraryPickMedia) != 2 ||
		!strings.Contains(androidHello, `if (savePhotos || pickMedia) caps.put(PhotoLibrary.CAPABILITY, "available");`) ||
		!strings.Contains(activity, `PhotoLibrary.mergeOperations(`) {
		t.Fatal("could not find the Android photo-library capability declaration")
	}
	android[photoLibraryCapability[1]] = "available"
	clipboardSource := read("render/android/ClipboardAccess.java")
	var clipboardOps []string
	for _, match := range quoted.FindAllStringSubmatch(block(clipboardSource, "private static final String READ", ";"), -1) {
		clipboardOps = append(clipboardOps, match[1])
	}
	if len(clipboardOps) == 0 || !strings.Contains(activity, `operations.put("clipboard/v1", clipboardModes)`) {
		t.Fatal("could not find the Android clipboard operation declaration")
	}
	videoSource := read("render/android/VideoPlayer.java")
	videoCapability := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(videoSource)
	videoPipOp := regexp.MustCompile(`static final String PICTURE_IN_PICTURE = "([a-z-]+)"`).FindStringSubmatch(videoSource)
	if len(videoCapability) != 2 || len(videoPipOp) != 2 || videoPipOp[1] != "picture-in-picture" ||
		!strings.Contains(androidHello, `caps.put(VideoPlayer.CAPABILITY, "available")`) ||
		!strings.Contains(activity, "operations.put(VideoPlayer.CAPABILITY, VideoPlayer.operations(this, pictureInPictureEnabled()))") {
		t.Fatal("could not find the Android video capability and operations")
	}
	android[videoCapability[1]] = "available"
	var videoOps []string
	for _, match := range quoted.FindAllStringSubmatch(block(videoSource, "String PLAY_LOCAL", ";"), -1) {
		videoOps = append(videoOps, match[1])
	}
	storeReview := regexp.MustCompile(`static final String CAPABILITY = "([a-z-]+/v1)"`).FindStringSubmatch(read("render/android/StoreReview.java"))
	if len(storeReview) != 2 || !strings.Contains(androidHello, "caps.put(StoreReview.CAPABILITY,") {
		t.Fatal("could not find the Android store-review capability declaration")
	}
	android[storeReview[1]] = "unavailable" // The baseline profile assumes no optional store app is installed.
	androidCalendar := regexp.MustCompile(`operations\.put\("calendar/v1", calendarProviderEnabled\(\)\s+\? Arrays\.asList\(([^)]+)\)\s+: Collections\.singletonList\("([a-z-]+)"\)\)`).FindStringSubmatch(activity)
	if len(androidCalendar) != 3 {
		t.Fatal("could not find the Android calendar operation declaration")
	}
	bookmarkOp := regexp.MustCompile(`static final String OPERATION = "([a-z-]+)"`).FindStringSubmatch(read("render/android/DocumentBookmarks.java"))
	if len(bookmarkOp) != 2 || !strings.Contains(activity, `fileOps.add("stream");`) || !strings.Contains(activity, `if (services.supportsDocumentBookmarks()) fileOps.add(DocumentBookmarks.OPERATION);`) {
		t.Fatal("could not find the Android files/v1 bookmarks operation declaration")
	}
	var providerOps []string
	for _, match := range quoted.FindAllStringSubmatch(androidCalendar[1], -1) {
		providerOps = append(providerOps, match[1])
	}
	if want := []string{"edit", "status", "read", "calendars", "add", "update", "delete"}; !slices.Equal(providerOps, want) {
		t.Errorf("Android calendar provider operations = %v, want %v", providerOps, want)
	}
	multiImportSource := read("render/android/MultiImport.java")
	fileStreamOp := regexp.MustCompile(`\bSTREAM_OPERATION\s*=\s*"([a-z-]+)"`).FindStringSubmatch(multiImportSource)
	fileMultiOp := regexp.MustCompile(`\bOPERATION\s*=\s*"([a-z-]+)"`).FindStringSubmatch(multiImportSource)
	fileFolderOp := regexp.MustCompile(`\bOPERATION\s*=\s*"([a-z-]+)"`).FindStringSubmatch(read("render/android/FolderImport.java"))
	if len(fileStreamOp) != 2 || len(fileMultiOp) != 2 || len(fileFolderOp) != 2 ||
		!strings.Contains(activity, `if (services.supportsFolderImport()) fileOps.add(FolderImport.OPERATION);`) ||
		!strings.Contains(activity, `if (services.supportsMultiImport()) fileOps.add(MultiImport.OPERATION);`) ||
		!strings.Contains(activity, `operations.put("files/v1", fileOps)`) {
		t.Fatal("could not find the Android files operation declaration")
	}
	androidFilesOps := []string{fileStreamOp[1], bookmarkOp[1], fileMultiOp[1], fileFolderOp[1]}
	notificationOps := block(activity, `operations.put("notifications/v1", Arrays.asList(`, "))")
	var androidNotifications []string
	for _, match := range quoted.FindAllStringSubmatch(notificationOps, -1) {
		androidNotifications = append(androidNotifications, match[1])
	}
	androidPrint := regexp.MustCompile(`operations\.put\("print/v1",\s*Collections\.singletonList\("([a-z-]+)"\)\)`).FindStringSubmatch(activity)
	if len(androidPrint) != 2 {
		t.Fatal("could not find the Android print operation declaration")
	}
	streamShareSource := read("render/android/StreamShare.java")
	streamShareText := regexp.MustCompile(`\bOP_TEXT\s*=\s*"([a-z-]+)"`).FindStringSubmatch(streamShareSource)
	streamShareFiles := regexp.MustCompile(`\bOP_FILES\s*=\s*"([a-z-]+)"`).FindStringSubmatch(streamShareSource)
	streamShareStream := regexp.MustCompile(`\bOP_STREAM_FILES\s*=\s*"([a-z-]+)"`).FindStringSubmatch(streamShareSource)
	if len(streamShareText) != 2 || len(streamShareFiles) != 2 || len(streamShareStream) != 2 ||
		!strings.Contains(activity, `operations.put(StreamShare.CAPABILITY, services.sharingOperations());`) {
		t.Fatal("could not find the Android sharing/v1 operation declaration")
	}
	androidSharingOps := []string{streamShareText[1], streamShareFiles[1], streamShareStream[1]}

	webview := dictionaryFacts(block(read("render/webview/webview.js"), "renderer: 'webview', capabilities: {", "operations:"))
	webviewServices := read("render/webview/services.js")
	maps.Copy(webview, dictionaryFacts(block(webviewServices, "const fallbackCapabilities =", "const serviceDefinitions =")))
	files := regexp.MustCompile(`capability: '(available|fallback|unavailable)'`).FindStringSubmatch(read("render/webview/files.js"))
	if len(files) != 2 {
		t.Fatal("could not find the WebView file adapter capability")
	}
	webview["files/v1"] = files[1]
	androidWebView := maps.Clone(webview)
	androidWebViewOperations := make(map[string][]string)
	androidCatalog := block(webviewServices, "const snapshotKinds =", "const androidBridged =")
	operationEntry := regexp.MustCompile(`(?:'([a-z-]+)'|([a-z-]+)):\s*'[a-z-]+'`)
	for _, match := range regexp.MustCompile(`capability: '([a-z-]+/v1)', operations: \{([^}]+)\}`).FindAllStringSubmatch(androidCatalog, -1) {
		for _, operation := range operationEntry.FindAllStringSubmatch(match[2], -1) {
			androidWebViewOperations[match[1]] = append(androidWebViewOperations[match[1]], operation[1]+operation[2])
		}
		androidWebView[match[1]] = "available"
	}
	androidServices := block(read("mobilehost/android/WebViewServices.java"), "private JSONObject capabilities()", "private boolean available(")
	androidCapabilities := regexp.MustCompile(`"([a-z-]+/v1)"\s*,`)
	var javaCapabilities []string
	for _, match := range androidCapabilities.FindAllStringSubmatch(androidServices, -1) {
		javaCapabilities = append(javaCapabilities, match[1])
	}
	if !slices.Equal(slices.Sorted(slices.Values(javaCapabilities)), slices.Sorted(maps.Keys(androidWebViewOperations))) {
		t.Fatalf("Android WebView Java advertises %v, JavaScript expects %v", javaCapabilities, slices.Sorted(maps.Keys(androidWebViewOperations)))
	}

	appkit := read("render/macos/GofastrMac.swift")
	appkitOperations := make(map[string][]string)
	appkitHelloOperations := block(appkit, "var operations = [", "let hello:")
	for _, match := range regexp.MustCompile(`"([a-z-]+/v1)"(?:: |\] = )\[([^\]]+)\]`).FindAllStringSubmatch(appkitHelloOperations, -1) {
		for _, operation := range quoted.FindAllStringSubmatch(match[2], -1) {
			appkitOperations[match[1]] = append(appkitOperations[match[1]], operation[1])
		}
	}
	// The AppKit profile describes the generated host with its batch finalizer.
	for _, match := range regexp.MustCompile(`operations\["([a-z-]+/v1)"\]\?\.append\("([a-z-]+)"\)`).FindAllStringSubmatch(appkitHelloOperations, -1) {
		appkitOperations[match[1]] = append(appkitOperations[match[1]], match[2])
	}
	declarations := map[string]map[string]string{
		"android": android, "uikit": ios, "webview": webview, "android-webview": androidWebView,
		"appkit": dictionaryFacts(block(appkit, "let capabilities = [", "]")),
	}
	constants := make(map[string]string)
	for _, path := range []string{"nativeui/protocol.go", "nativeui/view.go", "nativeui/view_patch.go"} {
		for _, match := range regexp.MustCompile(`\b(Capability\w+)\s+Capability\s*=\s*"([a-z-]+/v1)"`).FindAllStringSubmatch(read(path), -1) {
			constants[match[1]] = match[2]
		}
	}
	windowsOperations := make(map[string][]string)
	fileHello := block(read("render/nativeframe/controller.go"), "if _, ok := c.surface.(StreamFileSurface)", "if surface, ok :=")
	fileOperations := map[string]string{
		"FileStreamOperation": nativeui.FileStreamOperation, "FileDropOperation": nativeui.FileDropOperation,
		"FileMultiImportOperation": nativeui.FileMultiImportOperation, "FileFolderImportOperation": nativeui.FileFolderImportOperation,
		"FileBookmarkOperation": nativeui.FileBookmarkOperation,
	}
	for _, match := range regexp.MustCompile(`nativeui\.(File\w+Operation)`).FindAllStringSubmatch(fileHello, -1) {
		operation, ok := fileOperations[match[1]]
		if !ok {
			t.Fatalf("unexpected desktop file operation %s", match[1])
		}
		capability := string(nativeui.CapabilityFiles)
		windowsOperations[capability] = append(windowsOperations[capability], operation)
	}
	serviceOps := regexp.MustCompile(`add\(nativeui\.(Capability\w+), (?:string\()?(\w+)\.(\w+)\)?\)`)
	for _, match := range serviceOps.FindAllStringSubmatch(read("render/nativeframe/services.go"), -1) {
		sourcePath := "device/" + match[2] + "/" + match[2] + ".go"
		if match[2] == "nativeui" && match[3] == "PrintPDFOperation" {
			sourcePath = "nativeui/print.go"
		}
		operation := regexp.MustCompile(`\b` + match[3] + `(?:\s+\w+)?\s*=\s*"([a-z-]+)"`).FindStringSubmatch(read(sourcePath))
		capability := constants[match[1]]
		if len(operation) != 2 || capability == "" {
			t.Fatalf("could not resolve %s", match[0])
		}
		windowsOperations[capability] = append(windowsOperations[capability], operation[1])
	}
	for renderer, file := range map[string]string{"win32": "windows/windows.go", "gtk": "linux/linux.go", "gpu": "desktop/screens.go"} {
		caps := block(read("render/"+file), "Capabilities: map[nativeui.Capability]nativeui.Support{", "}}")
		facts := make(map[string]string)
		for _, match := range regexp.MustCompile(`nativeui\.(Capability\w+):\s*nativeui\.Support(\w+),`).FindAllStringSubmatch(caps, -1) {
			facts[constants[match[1]]] = strings.ToLower(match[2])
		}
		declarations[renderer] = facts
	}
	declarations["windows-gpu"] = maps.Clone(declarations["gpu"])
	declarations["linux-gpu-portal"] = maps.Clone(declarations["gpu"])
	declarations["linux-gpu-portal"][string(nativeui.CapabilityFiles)] = "available"
	windowsGPU := block(read("render/desktop/screens.go"), `if runtime.GOOS == "windows" {`, "}")
	for _, match := range regexp.MustCompile(`renderer\.Capabilities\[nativeui\.(Capability\w+)\]\s*=\s*nativeui\.Support(\w+)`).FindAllStringSubmatch(windowsGPU, -1) {
		declarations["windows-gpu"][constants[match[1]]] = strings.ToLower(match[2])
	}
	gtkServices := block(read("render/linux/services_policy.go"), "func (m *serviceManager) desktopServices()", "\n}")
	gtkServicesBlock := block(gtkServices, "nativeframe.DesktopServices{", "\n\t}")
	gtkOperations := map[string][]string{string(nativeui.CapabilityFiles): {nativeui.FileStreamOperation}}
	if regexp.MustCompile(`\bFileDrop:\s*true\b`).MatchString(read("render/linux/linux.go")) {
		gtkOperations[string(nativeui.CapabilityFiles)] = append(gtkOperations[string(nativeui.CapabilityFiles)], nativeui.FileDropOperation)
	}
	gtkFieldToOp := map[string][2]string{
		"ReadClipboard":       {"clipboard/v1", "read"},
		"ReadClipboardAsync":  {"clipboard/v1", "read"},
		"WriteClipboard":      {"clipboard/v1", "write"},
		"ReadClipboardImage":  {"clipboard/v1", "read-image"},
		"WriteClipboardImage": {"clipboard/v1", "write-image"},
		"OpenURL":             {"open-url/v1", "open"},
		"OpenURLAsync":        {"open-url/v1", "open"},
		"ShareText":           {"sharing/v1", "text"},
		"ShareFiles":          {"sharing/v1", "files"},
		"PrintPDF":            {"print/v1", "pdf"},
		"NetworkStatus":       {"network/v1", "status"},
	}
	recordGTKOperation := func(field string) {
		if field == "CancelPending" {
			return // Lifecycle callback, with no negotiated operation.
		}
		mapping, ok := gtkFieldToOp[field]
		if !ok {
			t.Fatalf("unmapped GTK DesktopServices field %q", field)
		}
		gtkOperations[mapping[0]] = append(gtkOperations[mapping[0]], mapping[1])
	}
	// Clipboard reads are installed conditionally for supported displays.
	for _, match := range regexp.MustCompile(`\bservices\.(\w+)\s*=`).FindAllStringSubmatch(gtkServices, -1) {
		recordGTKOperation(match[1])
	}
	for _, match := range regexp.MustCompile(`\b(\w+):`).FindAllStringSubmatch(gtkServicesBlock, -1) {
		recordGTKOperation(match[1])
	}
	desktopOperations := map[string]map[string][]string{"win32": windowsOperations, "windows-gpu": windowsOperations, "gtk": gtkOperations}
	for renderer, operations := range desktopOperations {
		for capability := range operations {
			declarations[renderer][capability] = "available"
		}
	}

	for _, profile := range inspectProfiles() {
		t.Run(profile.Name, func(t *testing.T) {
			capabilities := make(map[nativeui.Capability]nativeui.Support)
			for name, support := range profile.Caps {
				capabilities[nativeui.Capability(name)] = nativeui.Support(support)
			}
			operations := make(map[nativeui.Capability][]string)
			for name, names := range profile.Operations {
				operations[nativeui.Capability(name)] = names
			}
			if _, err := nativeui.Negotiate(nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: profile.Renderer, Capabilities: capabilities, Operations: operations}); err != nil {
				t.Fatal(err)
			}
			if profile.Name == "minimal" {
				return
			}
			if profile.Name == "android" {
				if modes := profile.Operations[brightnessCapability[1]]; !slices.Equal(modes, brightnessOps[1:]) {
					t.Errorf("brightness operations are %v in the profile and %v in the renderer", modes, brightnessOps[1:])
				}
				if modes := profile.Operations["calendar/v1"]; !slices.Equal(modes, []string{androidCalendar[2]}) {
					t.Errorf("calendar operations are %v in the profile and %q in the default renderer", modes, androidCalendar[2])
				}
				if modes := profile.Operations[orientation[1]]; !slices.Equal(modes, orientationOperations) {
					t.Errorf("orientation operations are %v in the profile and %v in the renderer", modes, orientationOperations)
				}
				if modes := profile.Operations[statusBarCapability[1]]; !slices.Equal(modes, statusBarOps) {
					t.Errorf("status-bar operations are %v in the profile and %v in the renderer", modes, statusBarOps)
				}
				if modes := profile.Operations["audio/v1"]; !slices.Equal(modes, audioOps) {
					t.Errorf("audio operations are %v in the profile and %v in the renderer", modes, audioOps)
				}
				if modes := profile.Operations[photoLibraryCapability[1]]; !slices.Equal(modes, []string{photoLibrarySave[1], photoLibraryPickMedia[1]}) {
					t.Errorf("photo-library operations are %v in the profile and %v in the renderer", modes, []string{photoLibrarySave[1], photoLibraryPickMedia[1]})
				}
				if modes := profile.Operations["clipboard/v1"]; !slices.Equal(modes, clipboardOps) {
					t.Errorf("clipboard operations are %v in the profile and %v in the renderer", modes, clipboardOps)
				}
				if modes := profile.Operations[videoCapability[1]]; !slices.Equal(modes, videoOps) {
					t.Errorf("video operations are %v in the profile and %v in the renderer", modes, videoOps)
				}
				if modes := profile.Operations["files/v1"]; !slices.Equal(modes, androidFilesOps) {
					t.Errorf("files/v1 operations are %v in the profile and %v in the renderer", modes, androidFilesOps)
				}
				if modes := profile.Operations["notifications/v1"]; !slices.Equal(modes, androidNotifications) {
					t.Errorf("notification operations are %v in the profile and %v in the renderer", modes, androidNotifications)
				}
				if modes := profile.Operations["print/v1"]; !slices.Equal(modes, []string{androidPrint[1]}) {
					t.Errorf("print operations are %v in the profile and %q in the renderer", modes, androidPrint[1])
				}
				if modes := profile.Operations["sharing/v1"]; !slices.Equal(modes, androidSharingOps) {
					t.Errorf("sharing operations are %v in the profile and %v in the renderer", modes, androidSharingOps)
				}
			}
			if profile.Name == "uikit" {
				if profile.Caps["photos/v1"] != "available" || !slices.Equal(profile.Operations["photos/v1"], []string{"pick-media"}) {
					t.Errorf("uikit photos/v1 = %q ops=%v, want available [pick-media]", profile.Caps["photos/v1"], profile.Operations["photos/v1"])
				}
				for capability, declared := range iosOperations {
					expected := declared
					if profile.Caps[capability] != "available" {
						expected = nil
					}
					if assumed := profile.Operations[capability]; !slices.Equal(assumed, expected) {
						t.Errorf("%s operations are %v in the profile and %v in the renderer", capability, assumed, declared)
					}
				}
				for capability := range profile.Operations {
					if _, ok := iosOperations[capability]; !ok {
						t.Errorf("%s operations are declared only in the profile", capability)
					}
				}
			}
			if declared, ok := desktopOperations[profile.Name]; ok && !maps.EqualFunc(profile.Operations, declared, slices.Equal[[]string]) {
				t.Errorf("operations are %v in the profile and %v in the renderer", profile.Operations, declared)
			}
			if profile.Name == "android-webview" && !maps.EqualFunc(profile.Operations, androidWebViewOperations, slices.Equal[[]string]) {
				t.Errorf("operations are %v in the profile and %v in the renderer", profile.Operations, androidWebViewOperations)
			}
			if profile.Name == "appkit" && !maps.EqualFunc(profile.Operations, appkitOperations, slices.Equal[[]string]) {
				t.Errorf("operations are %v in the profile and %v in the renderer", profile.Operations, appkitOperations)
			}
			facts := declarations[profile.Name]
			for name, support := range facts {
				if got, ok := profile.Caps[name]; !ok || support != "" && got != support {
					t.Errorf("%s is %q in the profile and %q in the renderer", name, got, support)
				}
			}
			for name := range profile.Caps {
				if _, ok := facts[name]; !ok {
					t.Errorf("%s is declared only in the profile", name)
				}
			}
		})
	}
}
