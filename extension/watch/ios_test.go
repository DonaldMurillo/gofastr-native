package watch_test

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

	"github.com/DonaldMurillo/gofastr-native/extension/watch"
)

func TestIOSWatchManifestAndAssets(t *testing.T) {
	def := watch.Definition()
	ios := def.Manifest.IOS
	wantSources := []string{"GofastrWatch.swift", "WatchCompanionPolicy.swift"}
	if ios.Factory != "GofastrWatch" || !slices.Equal(ios.Sources, wantSources) {
		t.Fatalf("unexpected iOS watch manifest: %+v", ios)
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

func TestIOSWatchPolicyAndWireContract(t *testing.T) {
	swiftc, err := exec.LookPath("swiftc")
	if err != nil || (runtime.GOOS != "darwin" && runtime.GOOS != "linux") {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}

	dir := t.TempDir()
	binary := filepath.Join(dir, "watch-policy")
	compile := exec.Command(
		swiftc,
		"WatchCompanionPolicy.swift",
		filepath.Join("testdata", "main.swift"),
		"-o", binary,
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile Swift watch policy: %v\n%s", err, output)
	}

	slashHeavyEntries := map[string]string{
		"p0": strings.Repeat("/", 987),
		"p1": strings.Repeat("/", 987),
		"p2": strings.Repeat("/", 987),
		"p3": strings.Repeat("/", 987),
		"p4": strings.Repeat("/", 987),
		"p5": strings.Repeat("/", 987),
		"p6": strings.Repeat("/", 987),
		"p7": strings.Repeat("/", 991),
	}

	requests := []watch.Request{
		{Operation: watch.Status},
		{Operation: watch.UpdateState, Revision: 5, Entries: map[string]string{"workout": "running", "note": "<\n☃"}},
		{Operation: watch.UpdateState, Revision: 6, Entries: slashHeavyEntries},
		{Operation: watch.UpdateState, Revision: 9223372036854775807},
		{Operation: watch.SendMessage, Topic: "workout.pause", Payload: `{"reason":"user"}`},
		{Operation: watch.SendMessage, Topic: "ping", Payload: "", TimeoutMillis: 2500},
		{Operation: watch.NextMessage},
		{Operation: watch.NextMessage},
		{Operation: watch.Acknowledge, MessageID: validMessageID},
	}

	cmdArgs := []string{dir}
	ops := make([]*watch.Request, len(requests))
	for i := range requests {
		req := requests[i]
		ops[i] = &req
		op, err := watch.Service(req)
		if err != nil {
			t.Fatalf("watch.Service(%+v): %v", req, err)
		}
		if i == 2 && len(op.Payload) != 8017 {
			t.Fatalf("slash-heavy Go update-state payload length = %d, want 8017", len(op.Payload))
		}
		cmdArgs = append(cmdArgs, op.Payload)
	}

	output, err := exec.Command(binary, cmdArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("run Swift watch policy: %v\n%s", err, output)
	}

	var replies []string
	if err := json.Unmarshal(bytes.TrimSpace(output), &replies); err != nil {
		t.Fatalf("decode Swift replies: %v\n%s", err, output)
	}
	if len(replies) != len(requests) {
		t.Fatalf("got %d Swift replies, want %d", len(replies), len(requests))
	}

	def := watch.Definition()
	for i, req := range requests {
		op, err := watch.Service(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := def.AcceptService(*op, replies[i]); err != nil {
			t.Fatalf("case %d (%s): AcceptService rejected Swift reply %s: %v", i, req.Operation, replies[i], err)
		}
		res, err := watch.DecodeResult(replies[i])
		if err != nil {
			t.Fatalf("case %d (%s): DecodeResult(%s): %v", i, req.Operation, replies[i], err)
		}
		if err := req.Accept(res); err != nil {
			t.Fatalf("case %d (%s): Request.Accept: %v", i, req.Operation, err)
		}
		switch i {
		case 0:
			if !res.Paired || !res.CompanionInstalled || !res.Reachable || res.StateRevision != 0 || res.PendingMessages != 0 {
				t.Fatalf("unexpected status result: %+v", res)
			}
		case 1:
			if res.AcceptedRevision != 5 || !res.Delivered {
				t.Fatalf("unexpected reachable update-state result: %+v", res)
			}
		case 2:
			if res.AcceptedRevision != 6 || !res.Delivered {
				t.Fatalf("unexpected slash-heavy update-state result: %+v", res)
			}
		case 3:
			if res.AcceptedRevision != 9223372036854775807 || res.Delivered {
				t.Fatalf("unexpected unreachable Int64.max update-state result: %+v", res)
			}
		case 4:
			if !watch.ValidMessageID(res.MessageID) || res.ReplyPayload != `{"ok":true}` {
				t.Fatalf("unexpected send-message with reply: %+v", res)
			}
		case 5:
			if !watch.ValidMessageID(res.MessageID) || res.ReplyPayload != "" || strings.Contains(replies[i], "replyPayload") {
				t.Fatalf("unexpected send-message empty reply: %s", replies[i])
			}
		case 6:
			if res.HasMessage || res.Message != nil || strings.Contains(replies[i], `"message"`) {
				t.Fatalf("unexpected empty next-message: %s", replies[i])
			}
		case 7:
			if !res.HasMessage || res.Message == nil || !watch.ValidMessageID(res.Message.ID) || res.Message.Topic != "workout.lap" || res.Message.Payload != `{"lap":2}` {
				t.Fatalf("unexpected populated next-message: %+v", res)
			}
		case 8:
			if res.MessageID != validMessageID || res.PendingMessages != 1 {
				t.Fatalf("unexpected acknowledge result: %+v", res)
			}
		}
	}
}

func TestIOSWatchCompileAgainstSDK(t *testing.T) {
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
	def := watch.Definition()
	catalog := filepath.Join(dir, "WatchCatalog.swift")
	if err := os.WriteFile(catalog, []byte("func installWatch() {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    GofastrWatch.activate()\n"+
		"    _ = GofastrWatch.deliverInboundMessage(topic: \"ping\", payload: \"\")\n"+
		"    GofastrWatch.teardown()\n"+
		"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{
		"--sdk", "iphonesimulator", "swiftc",
		"-parse-as-library",
		"-whole-module-optimization",
		"-emit-module",
		"-module-name", "GofastrWatchHost",
		"-emit-module-path", filepath.Join(dir, "GofastrWatchHost.swiftmodule"),
		"-target", arch + "-apple-ios16.0-simulator",
		"-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"),
		catalog,
	}
	args = append(args, host...)
	args = append(args, def.Manifest.IOS.Sources...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile WatchConnectivity adapter with UIKit host: %v\n%s", err, output)
	}
}
