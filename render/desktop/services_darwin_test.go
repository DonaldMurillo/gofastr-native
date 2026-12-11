package desktop

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestDarwinServiceBinariesAndWiring(t *testing.T) {
	for _, path := range []string{macPBCopyPath, macPBPastePath, macOpenPath} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s missing on macOS: %v", path, err)
		}
		if info.IsDir() || info.Mode()&0o111 == 0 {
			t.Fatalf("%s is not executable: mode=%v", path, info.Mode())
		}
	}

	services := platformServices(nil)
	if services.ReadClipboardAsync == nil || services.WriteClipboardAsync == nil || services.OpenURLAsync == nil {
		t.Fatal("darwin platformServices must wire async clipboard read/write and open-url")
	}
	if services.ReadClipboard != nil || services.WriteClipboard != nil ||
		services.ReadClipboardImage != nil || services.WriteClipboardImage != nil ||
		services.OpenURL != nil || services.ShareText != nil || services.ShareFiles != nil ||
		services.PrintPDF != nil || services.RecognizeText != nil {
		t.Fatal("darwin platformServices advertised unexpected synchronous or unimplemented services")
	}

	f := framefixture.NewServices(t)
	var hello *nativeui.Hello
	app := nativeframe.App{
		Name: "Editor", ID: "dev.example.editor",
		Start: f.Start, Stop: f.Stop, Root: f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			if err := json.Unmarshal([]byte(payload), &command); err != nil {
				t.Fatal(err)
			}
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	w := newScreens(app, t.TempDir(), func(work func() func()) { work()() }, nil, nil, nil)
	w.services = platformServices(w.post)
	w.view()
	defer w.controller.Shutdown()

	if hello == nil || hello.Renderer != ScreensRenderer {
		t.Fatalf("unexpected hello: %+v", hello)
	}
	if hello.Capabilities[nativeui.CapabilityClipboard] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityClipboard], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) {
		t.Fatalf("unexpected clipboard advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	if hello.Capabilities[nativeui.CapabilityOpenURL] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityOpenURL], []string{links.OpenOperation}) {
		t.Fatalf("unexpected open-url advertisement on darwin gpu: caps=%v ops=%v", hello.Capabilities, hello.Operations)
	}
	for _, unexpected := range []nativeui.Capability{nativeui.CapabilitySharing, nativeui.CapabilityPrint, nativeui.CapabilityOCR} {
		if hello.Capabilities[unexpected] == nativeui.SupportAvailable {
			t.Fatalf("darwin gpu unexpectedly advertised %s", unexpected)
		}
	}
}

func TestDarwinExecMacCommandRunner(t *testing.T) {
	// Exercise execMacCommand against benign system binaries without mutating
	// the user's live pasteboard.
	const sample = "\ufeff雪 🖇\nmacOS GPU clipboard runner"
	res := execMacCommand(context.Background(), macCommand{
		Path:      "/bin/cat",
		Stdin:     sample,
		MaxOutput: sharing.MaxTextBytes,
	})
	if res.Err != nil || res.Truncated || string(res.Stdout) != sample {
		t.Fatalf("cat round-trip = %+v", res)
	}

	oversized := execMacCommand(context.Background(), macCommand{
		Path:      "/bin/cat",
		Stdin:     strings.Repeat("a", sharing.MaxTextBytes+1),
		MaxOutput: sharing.MaxTextBytes,
	})
	if !oversized.Truncated || oversized.Stdout != nil {
		t.Fatalf("oversized cat = %+v, want Truncated=true without stdout", oversized)
	}

	failed := execMacCommand(context.Background(), macCommand{Path: "/usr/bin/false"})
	if failed.Err == nil {
		t.Fatal("expected error from /usr/bin/false")
	}

	envRes := execMacCommand(context.Background(), macCommand{
		Path:      "/usr/bin/env",
		Env:       macClipboardEnv([]string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}),
		MaxOutput: sharing.MaxTextBytes,
	})
	if envRes.Err != nil || !strings.Contains(string(envRes.Stdout), macClipboardLocale) || strings.Contains(string(envRes.Stdout), "LC_ALL=C") {
		t.Fatalf("env check = %+v, stdout=%q", envRes, string(envRes.Stdout))
	}

	timeoutCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	timedOut := execMacCommand(timeoutCtx, macCommand{Path: "/bin/sleep", Args: []string{"5"}})
	if timedOut.Err == nil {
		t.Fatal("expected timeout error from /bin/sleep")
	}
}
