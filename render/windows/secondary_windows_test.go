package windows

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallery"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestSecondaryWindowKeepsItsDraftAndOwnsItsDialogs(t *testing.T) {
	const child = "GOFASTR_TEST_SECONDARY_WINDOW"
	if os.Getenv(child) == "" {
		// A thread reused by another window test can still have a hook
		// that prevents SetThreadDesktop.
		probe := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		probe.Env = append(os.Environ(), child+"=1")
		output, err := probe.CombinedOutput()
		if err != nil {
			t.Fatalf("secondary window fixture: %v\n%s", err, output)
		}
		if strings.Contains(string(output), "--- SKIP:") {
			t.Skip(string(output))
		}
		return
	}
	useNotificationTestDesktop(t)
	screens, err := gallery.New()
	if err != nil {
		t.Fatal(err)
	}
	var starts, stops int
	var rt *nativeui.Runtime
	app := App{Name: "Gallery", Root: screens.Root,
		Start: func(dir string) error {
			starts++
			drafts, err := behavior.NewFileDraftStore(dir)
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(screens, nativeui.RuntimeOptions{Drafts: drafts, MaxSessions: 4})
			return err
		},
		Stop: func() error { stops++; return nil },
		Command: func(payload string) (string, error) {
			return rt.CommandJSON(context.Background(), payload)
		}}
	main, err := newWindow(app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(main.close)
	main.start(t.TempDir())
	pumpAppWindows(t, main)
	origin, _ := main.controller.State(0)
	button := main.panes[0].primary
	if label := windowText(button.hwnd); label != "Open draft in new window" || !shown(button.hwnd) {
		t.Fatalf("secondary window button %q is not visible", label)
	}
	open := func() *window {
		send(main.hwnd, wmCommand, uintptr(button.id), button.hwnd)
		secondary := main.appWindows.secondary
		if secondary == nil {
			t.Fatal("opening did not reserve the secondary window")
		}
		send(main.hwnd, wmCommand, uintptr(button.id), button.hwnd)
		pumpAppWindows(t, main)
		if main.appWindows.secondary != secondary || !secondary.controller.Started() {
			t.Fatal("a repeated action changed the secondary window")
		}
		return secondary
	}
	// A failed open releases its connection and reserved window before a retry.
	var failed error
	main.appWindows.openSecondary("/missing", func(err error) { failed = err })
	pumpAppWindows(t, main)
	if failed == nil || main.appWindows.secondary != nil || len(rt.Inspect().Connections) != 1 {
		t.Fatal("failed open kept a window or connection")
	}
	second := open()
	edit := control(t, second.panes[0], "draft-text")
	owner, _, _ := user32.NewProc("GetWindow").Call(second.hwnd, 4) // GW_OWNER
	if owner != main.hwnd || !isWindowEnabled(main.hwnd) || windowOf(edit) != second || windowOf(button.hwnd) != main {
		t.Fatal("the secondary is not an independently routed owned window")
	}
	for _, w := range []*window{main, second} {
		var picked bool
		w.chooseFile = func(owner uintptr, _ nativeui.FileRequest) (string, nativeui.EffectStatus) {
			picked = owner == w.hwnd
			return "", nativeui.EffectCancelled
		}
		w.File(nativeui.FileRequest{}, func(result nativeui.FileResult) {
			if !picked || result.Status != nativeui.EffectCancelled {
				t.Error("file chooser used another window's owner")
			}
		})
	}
	typeText(edit, "a draft in the second window")
	answer := ""
	prompts := 0
	second.ask = func(prompt nativeframe.LeavePrompt) string {
		prompts++
		if second.dialogOwner() != second.hwnd || prompt.KeepDraft == "" {
			t.Error("secondary close prompt did not offer draft recovery")
		}
		return answer
	}
	for _, w := range []*window{second, main} {
		send(w.hwnd, wmClose, 0, 0)
		pumpAppWindows(t, main)
		if main.appWindows.secondary != second || windowText(edit) != "a draft in the second window" || stops != 0 {
			t.Fatal("Keep editing did not cancel the close")
		}
	}
	answer = "keep"
	send(second.hwnd, wmClose, 0, 0)
	pumpAppWindows(t, main)
	state, _ := main.controller.State(0)
	if prompts != 3 || stops != 0 || starts != 1 || state.Instance != origin.Instance ||
		main.appWindows.secondary != nil || len(rt.Inspect().Connections) != 1 {
		t.Fatalf("secondary close changed the primary: prompts %d, starts %d, stops %d, state %+v", prompts, starts, stops, state)
	}
	second = open()
	reopened, _ := second.controller.State(0)
	if !reopened.Dirty || reopened.Values["draft-text"] != "a draft in the second window" {
		t.Fatalf("secondary draft was not restored: %+v", reopened)
	}
	second.ask = func(nativeframe.LeavePrompt) string { return "discard" }
	send(main.hwnd, wmClose, 0, 0)
	pumpAppWindows(t, main)
	snapshot := rt.Inspect()
	if starts != 1 || stops != 1 || active != nil || len(windowsByHandle) != 0 ||
		len(snapshot.Connections) != 0 || len(snapshot.Sessions) != 0 || main.closeErr != nil || main.appWindows.secondaryErr != nil {
		t.Fatalf("shutdown: starts %d, stops %d, snapshot %+v, errors %v / %v", starts, stops, snapshot, main.closeErr, main.appWindows.secondaryErr)
	}
}

func pumpAppWindows(t *testing.T, main *window) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var quit bool
		for {
			var msg message
			ok, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
			if ok == 0 {
				break
			}
			if msg.Message == wmQuit {
				quit = true
				continue
			}
			dispatch(&msg)
		}
		if quit != main.closing {
			t.Fatal("WM_QUIT did not match the primary window's close")
		}
		second := main.appWindows.secondary
		if main.closing || !main.controller.Busy() && (second == nil || !second.controller.Busy()) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the windows did not settle")
}
