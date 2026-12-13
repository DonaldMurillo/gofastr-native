package car_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/car"
)

const sentinelAckEventID = "carevt-00000000000000000000000000000000"

func TestIOSCarManifestAndAssets(t *testing.T) {
	def := car.Definition()
	ios := def.Manifest.IOS
	wantSources := []string{"GofastrCar.swift", "CarTemplatePolicy.swift"}
	if ios.Factory != "GofastrCar" || !slices.Equal(ios.Sources, wantSources) {
		t.Fatalf("unexpected iOS car manifest: %+v", ios)
	}
	for _, name := range wantSources {
		embedded, err := def.Assets.ReadFile(name)
		if err != nil {
			t.Fatalf("read embedded %s: %v", name, err)
		}
		disk, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(embedded, disk) {
			t.Fatalf("embedded %s differs from disk: %v", name, err)
		}
	}
}

func TestIOSCarPolicyAndWireContract(t *testing.T) {
	swiftc, err := exec.LookPath("swiftc")
	if err != nil || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "car-policy")
	compile := exec.Command(
		swiftc,
		"CarTemplatePolicy.swift",
		filepath.Join("testdata", "main.swift"),
		"-o", binary,
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile Swift car policy: %v\n%s", err, output)
	}

	listWithSlashes := &car.Template{
		ID:    "root-list",
		Kind:  car.TemplateList,
		Title: "Home / Office",
		Items: []car.ListItem{
			{ID: "row-1", Title: "Home / Garage", Subtitle: "12 min / 8 km", ActionID: "nav-home"},
			{ID: "row-2", Title: "Work", ActionID: "nav-work"},
		},
		Actions: []car.Action{
			{ID: "refresh", Label: "Refresh", Primary: true},
		},
	}

	requests := []car.Request{
		{Operation: car.Status},                                    // 0: unavailable before connect
		{Operation: car.Status},                                    // 1: connected + foreground
		{Operation: car.SetRoot, Template: listWithSlashes},        // 2: set-root list (depth 1)
		{Operation: car.Push, Template: sampleGridTemplate()},      // 3: push grid (depth 2)
		{Operation: car.Push, Template: samplePaneTemplate()},      // 4: push pane (depth 3)
		{Operation: car.Update, Template: sampleMessageTemplate()}, // 5: update top to message (depth 3)
		{Operation: car.Pop},                                       // 6: pop (depth 2) after top action tap
		{Operation: car.PopToRoot},                                 // 7: pop-to-root (depth 1)
		{Operation: car.Pop},                                       // 8: pop at root refused (applied=false)
		{Operation: car.NextEvent},                                 // 9: connected event
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},  // 10: ack connected
		{Operation: car.NextEvent},                                 // 11: foreground event
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},  // 12: ack foreground
		{Operation: car.NextEvent},                                 // 13: action event ("ok" on "alert-msg")
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},  // 14: ack action
		{Operation: car.NextEvent},                                 // 15: empty inbox
		{Operation: car.Status},                                    // 16: disconnected status (pendingEvents=1)
		{Operation: car.NextEvent},                                 // 17: disconnected event
		{Operation: car.Acknowledge, EventID: sentinelAckEventID},  // 18: ack disconnected
	}

	var cmdArgs []string
	for _, req := range requests {
		op, err := car.Service(req)
		if err != nil {
			t.Fatalf("car.Service(%+v): %v", req, err)
		}
		cmdArgs = append(cmdArgs, op.Payload)
	}

	output, err := exec.Command(binary, cmdArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("run Swift car policy: %v\n%s", err, output)
	}

	var replies []string
	if err := json.Unmarshal(bytes.TrimSpace(output), &replies); err != nil {
		t.Fatalf("decode Swift replies: %v\n%s", err, output)
	}
	if len(replies) != len(requests) {
		t.Fatalf("got %d Swift replies, want %d", len(replies), len(requests))
	}

	def := car.Definition()
	var connectedSessionID string
	for i, req := range requests {
		if strings.Contains(replies[i], `\/`) {
			t.Fatalf("case %d (%s): reply escaped forward slashes: %s", i, req.Operation, replies[i])
		}
		op, err := car.Service(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := def.AcceptService(*op, replies[i]); err != nil {
			t.Fatalf("case %d (%s): AcceptService rejected Swift reply %s: %v", i, req.Operation, replies[i], err)
		}
		res, err := car.DecodeResult(replies[i])
		if err != nil {
			t.Fatalf("case %d (%s): DecodeResult(%s): %v", i, req.Operation, replies[i], err)
		}
		if err := req.Accept(res); err != nil {
			t.Fatalf("case %d (%s): Request.Accept: %v", i, req.Operation, err)
		}

		switch i {
		case 0:
			if res.Available || res.Connected || res.State != car.SessionDisconnected || res.StackDepth != 0 || res.PendingEvents != 0 {
				t.Fatalf("case 0 unexpected status: %+v", res)
			}
		case 1:
			if !res.Available || !res.Connected || res.State != car.SessionForeground || !car.ValidSessionID(res.SessionID) || res.PendingEvents != 2 {
				t.Fatalf("case 1 unexpected status: %+v", res)
			}
			connectedSessionID = res.SessionID
		case 2:
			if !res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 2 unexpected set-root: %+v", res)
			}
		case 3:
			if !res.Applied || res.StackDepth != 2 {
				t.Fatalf("case 3 unexpected push grid: %+v", res)
			}
		case 4:
			if !res.Applied || res.StackDepth != 3 {
				t.Fatalf("case 4 unexpected push pane: %+v", res)
			}
		case 5:
			if !res.Applied || res.StackDepth != 3 {
				t.Fatalf("case 5 unexpected update message: %+v", res)
			}
		case 6:
			if !res.Applied || res.StackDepth != 2 || res.PendingEvents != 3 {
				t.Fatalf("case 6 unexpected pop: %+v", res)
			}
		case 7:
			if !res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 7 unexpected pop-to-root: %+v", res)
			}
		case 8:
			if res.Applied || res.StackDepth != 1 {
				t.Fatalf("case 8 unexpected pop at root: %+v", res)
			}
		case 9:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventConnected || res.Event.SessionID != connectedSessionID {
				t.Fatalf("case 9 unexpected connected event: %+v", res)
			}
		case 10:
			if !res.Acknowledged || res.PendingEvents != 2 {
				t.Fatalf("case 10 unexpected ack: %+v", res)
			}
		case 11:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventForeground {
				t.Fatalf("case 11 unexpected foreground event: %+v", res)
			}
		case 12:
			if !res.Acknowledged || res.PendingEvents != 1 {
				t.Fatalf("case 12 unexpected ack: %+v", res)
			}
		case 13:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventAction || res.Event.ActionID != "ok" || res.Event.TemplateID != "alert-msg" {
				t.Fatalf("case 13 unexpected action event: %+v", res)
			}
		case 14:
			if !res.Acknowledged || res.PendingEvents != 0 {
				t.Fatalf("case 14 unexpected ack: %+v", res)
			}
		case 15:
			if res.HasEvent || res.Event != nil || res.PendingEvents != 0 || strings.Contains(replies[i], `"event"`) {
				t.Fatalf("case 15 unexpected empty next-event: %s", replies[i])
			}
		case 16:
			if res.Available || res.Connected || res.State != car.SessionDisconnected || res.SessionID != "" || res.StackDepth != 0 || res.PendingEvents != 1 {
				t.Fatalf("case 16 unexpected disconnected status: %+v", res)
			}
		case 17:
			if !res.HasEvent || res.Event == nil || res.Event.Kind != car.EventDisconnected || res.Event.SessionID != connectedSessionID {
				t.Fatalf("case 17 unexpected disconnected event: %+v", res)
			}
		case 18:
			if !res.Acknowledged || res.PendingEvents != 0 {
				t.Fatalf("case 18 unexpected final ack: %+v", res)
			}
		}
	}
}

func TestIOSCarCompileAgainstSDK(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	host, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit sources: %v", err)
	}
	dir := t.TempDir()
	def := car.Definition()
	catalog := filepath.Join(dir, "CarCatalog.swift")
	if err := os.WriteFile(catalog, []byte("import CarPlay\n"+
		"import UIKit\n\n"+
		"@MainActor\n"+
		"func installCar(controller: CPInterfaceController) {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    let delegate = GofastrCarPlaySceneDelegate()\n"+
		"    _ = delegate\n"+
		"    GofastrCar.installGridImageProvider { _, _ in nil }\n"+
		"    GofastrCar.didConnect(interfaceController: controller)\n"+
		"    GofastrCar.sceneWillEnterForeground()\n"+
		"    GofastrCar.sceneDidEnterBackground()\n"+
		"    GofastrCar.didDisconnect(interfaceController: controller)\n"+
		"    GofastrCar.teardown()\n"+
		"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--sdk", "iphonesimulator", "swiftc",
		"-parse-as-library",
		"-whole-module-optimization",
		"-emit-module",
		"-module-name", "GofastrCarHost",
		"-emit-module-path", filepath.Join(dir, "GofastrCarHost.swiftmodule"),
		"-target", arch + "-apple-ios16.0-simulator",
		"-sdk", strings.TrimSpace(string(sdk)),
		"-framework", "CarPlay",
		"-module-cache-path", filepath.Join(dir, "module-cache"),
		catalog,
	}
	args = append(args, host...)
	args = append(args, def.Manifest.IOS.Sources...)
	output, err := exec.Command("xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("compile CarPlay adapter with UIKit host: %v\n%s", err, output)
	}
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, src := range def.Manifest.IOS.Sources {
			if strings.Contains(line, src+":") {
				t.Fatalf("unexpected compiler warning in %s:\n%s", src, line)
			}
		}
	}
}
