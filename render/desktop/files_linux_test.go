//go:build linux

package desktop

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func TestPortalStartupBoundsStalledAuthentication(t *testing.T) {
	listener := listenPortalTestBus(t)
	done := make(chan fileDialogs, 1)
	go func() { done <- platformFileDialogs(context.Background()) }()
	peer, reader := acceptPortalTestBus(t, listener)
	select {
	case dialogs := <-done:
		if dialogs.choose != nil {
			t.Fatal("stalled bus advertised files")
		}
	case <-time.After(portalProbeTimeout + time.Second):
		t.Fatal("startup discovery waited past its deadline")
	}
	requirePortalPeerClosed(t, peer, reader)
}

func TestPortalWindowShutdownCancelsStalledHello(t *testing.T) {
	listener := listenPortalTestBus(t)
	window, closeWindow := context.WithCancel(context.Background())
	defer closeWindow()
	dialogs := buildPortalFileDialogs(context.Background(), 1, connectDBusPortalRequest)
	w := newScreensWithFileDialogs(nativeframe.App{}, t.TempDir(), nil, nil, dialogs, nil)
	var result nativeui.FileResult
	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
			w.File(nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}, func(reply nativeui.FileResult) { result = reply })
			<-window.Done()
			return nil
		})
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	_ = readPortalTestHello(t, peer, reader)
	closeWindow()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("window shutdown waited for a stalled D-Bus Hello")
	}
	w.drain()
	if result.Status != nativeui.EffectCancelled {
		t.Fatalf("file status = %q, want cancellation", result.Status)
	}
	requirePortalPeerClosed(t, peer, reader)
}

func TestPortalWindowShutdownRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pick.txt")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	dialogs := fileDialogs{
		async: true,
		choose: func(nativeui.FileRequest) (string, nativeui.EffectStatus) {
			return path, nativeui.EffectCompleted
		},
	}
	run := func(work func() func()) { go func() { work()() }() }
	w := newScreensWithFileDialogs(nativeframe.App{}, dir, run, nil, dialogs, nil)
	request := nativeui.FileRequest{Pick: &files.Pick{Title: "Open", MaxBytes: 16}}
	result := make(chan nativeui.FileResult, 1)
	done := make(chan error, 1)
	go func() {
		done <- w.runWindow(context.Background(), func(context.Context, func() View, <-chan struct{}) error {
			w.File(request, func(reply nativeui.FileResult) { result <- reply })
			w.fileWorkers.Wait()
			w.drain() // Start the import before teardown joins the worker.
			return nil
		})
	}()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline.C:
		t.Fatal("window shutdown waited for a bounded import from a FIFO with no writer")
	}
	select {
	case got := <-result:
		if got.Status != nativeui.EffectFailed || got.File != nil {
			t.Fatalf("FIFO import = %+v, want failure without file data", got)
		}
	case <-deadline.C:
		t.Fatal("FIFO import did not report its result")
	}
}

func TestPortalRequestConnectionCanCloseAfterCancellation(t *testing.T) {
	listener := listenPortalTestBus(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	path := portalRequestPathPrefix + "1_42/token"
	connected := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		client, err := connectDBusPortalRequest(ctx)
		if err != nil {
			done <- err
			return
		}
		defer client.Close()
		close(connected)
		<-ctx.Done()
		closeCtx, cancelClose := context.WithTimeout(context.Background(), portalCloseTimeout)
		defer cancelClose()
		done <- client.CloseRequest(closeCtx, path)
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	hello := readPortalTestHello(t, peer, reader)
	replyPortalTestBus(t, peer, hello, ":1.42")
	select {
	case <-connected:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("request connection did not finish its handshake")
	}
	cancel()
	message, err := dbus.DecodeMessage(reader)
	if err != nil {
		t.Fatal(err)
	}
	if member := message.Headers[dbus.FieldMember].Value(); member != "Close" {
		t.Fatalf("D-Bus method = %v, want Close", member)
	}
	if got := message.Headers[dbus.FieldPath].Value(); got != dbus.ObjectPath(path) {
		t.Fatalf("Close request path = %v, want %q", got, path)
	}
	replyPortalTestBus(t, peer, message)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	requirePortalPeerClosed(t, peer, reader)
}

func listenPortalTestBus(t *testing.T) *net.UnixListener {
	t.Helper()
	name := fmt.Sprintf("gofastr-portal-%d-%s", os.Getpid(), t.Name())
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:abstract="+dbus.EscapeBusAddressValue(name))
	return listener
}

func acceptPortalTestBus(t *testing.T, listener *net.UnixListener) (*net.UnixConn, *bufio.Reader) {
	t.Helper()
	if err := listener.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	peer, err := listener.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(peer)
	if command, err := reader.ReadString('\n'); err != nil || command != "\x00AUTH\r\n" {
		t.Fatalf("authentication start = %q, %v", command, err)
	}
	return peer, reader
}

func readPortalTestHello(t *testing.T, peer *net.UnixConn, reader *bufio.Reader) *dbus.Message {
	t.Helper()
	for _, step := range []struct{ reply, want string }{
		{"REJECTED EXTERNAL\r\n", "AUTH EXTERNAL\r\n"},
		{"OK 12345678901234567890123456789012\r\n", "NEGOTIATE_UNIX_FD\r\n"},
		{"AGREE_UNIX_FD\r\n", "BEGIN\r\n"},
	} {
		if _, err := io.WriteString(peer, step.reply); err != nil {
			t.Fatal(err)
		}
		if command, err := reader.ReadString('\n'); err != nil || command != step.want {
			t.Fatalf("authentication command = %q, %v, want %q", command, err, step.want)
		}
	}
	message, err := dbus.DecodeMessage(reader)
	if err != nil {
		t.Fatal(err)
	}
	if member := message.Headers[dbus.FieldMember].Value(); member != "Hello" {
		t.Fatalf("first D-Bus method = %v, want Hello", member)
	}
	return message
}

func replyPortalTestBus(t *testing.T, peer *net.UnixConn, call *dbus.Message, body ...any) {
	t.Helper()
	reply := dbus.Message{Type: dbus.TypeMethodReply, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
	}, Body: body}
	if len(body) != 0 {
		reply.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(body...))
	}
	if err := reply.EncodeTo(peer, binary.LittleEndian); err != nil {
		t.Fatal(err)
	}
}

func requirePortalPeerClosed(t *testing.T, peer *net.UnixConn, reader *bufio.Reader) {
	t.Helper()
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("read after cancel = %v, want EOF", err)
	}
}

func TestPortalFilterDBusSignature(t *testing.T) {
	filters := portalFiltersForExtensions([]string{".txt", ".md"})
	if got := dbus.SignatureOf(filters).String(); got != "a(sa(us))" {
		t.Fatalf("filters D-Bus signature = %q, want a(sa(us))", got)
	}
	variant := dbus.MakeVariant(filters)
	if got := variant.Signature().String(); got != "a(sa(us))" {
		t.Fatalf("filters variant signature = %q, want a(sa(us))", got)
	}
}

func TestDecodeDBusPortalResponse(t *testing.T) {
	sig := &dbus.Signal{
		Path: dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1_42/tok"),
		Name: portalRequestInterface + ".Response",
		Body: []any{
			uint32(0),
			map[string]dbus.Variant{
				"uris": dbus.MakeVariant([]string{"file:///tmp/a.txt", "file:///tmp/b.txt"}),
			},
		},
	}
	resp, ok := decodeDBusPortalResponse(sig)
	if !ok || resp.Path != "/org/freedesktop/portal/desktop/request/1_42/tok" ||
		resp.Code != portalResponseSuccess || !resp.HasURIs ||
		!slices.Equal(resp.URIs, []string{"file:///tmp/a.txt", "file:///tmp/b.txt"}) {
		t.Fatalf("unexpected decoded response: %+v (ok=%t)", resp, ok)
	}

	if _, ok := decodeDBusPortalResponse(&dbus.Signal{Name: "other.Signal"}); ok {
		t.Fatal("unrelated signal was decoded")
	}
}

func TestPortalDirectoryDBusOption(t *testing.T) {
	listener := listenPortalTestBus(t)
	done := make(chan error, 1)
	go func() {
		client, err := connectDBusPortalRequest(t.Context())
		if err == nil {
			defer client.Close()
			for _, directory := range []bool{true, false} {
				_, err = client.OpenFile(t.Context(), "", "Open", portalOpenOptions{HandleToken: "tok", Modal: true, Directory: directory})
				if err != nil {
					break
				}
			}
		}
		done <- err
	}()
	peer, reader := acceptPortalTestBus(t, listener)
	replyPortalTestBus(t, peer, readPortalTestHello(t, peer, reader), ":1.42")
	for _, directory := range []bool{true, false} {
		call, err := dbus.DecodeMessage(reader)
		if err != nil {
			t.Fatal(err)
		}
		if call.Headers[dbus.FieldMember].Value() != "OpenFile" || len(call.Body) != 3 {
			t.Fatalf("unexpected call %v", call)
		}
		options := call.Body[2].(map[string]dbus.Variant)
		value, present := options["directory"]
		if present != directory || (present && (value.Signature().String() != "b" || value.Value() != true)) || options["multiple"].Value() != false {
			t.Fatalf("directory = %t, options = %v", directory, options)
		}
		replyPortalTestBus(t, peer, call, dbus.ObjectPath(portalRequestPathPrefix+"1_42/tok"))
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLinuxPortalFolderRollback(t *testing.T) {
	for _, reason := range []string{
		"root link", "ancestor link", "regular root", "directory link", "file link", "cycle",
		"fifo", "socket", "unsafe name", "depth", "count", "per file", "total",
		"growth", "cancel", "swap directory",
	} {
		t.Run(reason, func(t *testing.T) {
			root, scratch, outside := t.TempDir(), t.TempDir(), t.TempDir()
			pick := &files.FolderPick{Title: "Choose folder", Extensions: []string{".txt"}, Recursive: true, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			write := func(name, body string) {
				t.Helper()
				check(os.MkdirAll(filepath.Dir(name), 0700))
				check(os.WriteFile(name, []byte(body), 0600))
			}
			first := filepath.Join(root, "a.txt")
			second := filepath.Join(root, "sub", "b.txt")
			write(first, "abc")
			write(second, "def")
			selected := root
			switch reason {
			case "root link", "ancestor link":
				selected = filepath.Join(outside, "link")
				check(os.Symlink(root, selected))
				if reason == "ancestor link" {
					selected = filepath.Join(selected, "sub")
				}
			case "regular root":
				selected = first
			case "directory link":
				check(os.Symlink(outside, filepath.Join(root, "linked")))
			case "file link":
				write(filepath.Join(outside, "target"), "x")
				check(os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "link.bin")))
			case "cycle":
				check(os.Symlink(root, filepath.Join(root, "sub", "loop")))
			case "fifo":
				check(unix.Mkfifo(filepath.Join(root, "pipe.bin"), 0600))
			case "socket":
				listener, err := net.Listen("unix", filepath.Join(root, "socket"))
				check(err)
				defer listener.Close()
			case "unsafe name":
				write(filepath.Join(root, `..\escape.bin`), "")
			case "depth":
				check(os.MkdirAll(filepath.Join(root, strings.Repeat("dir/", files.MaxFolderDepth+1)), 0700))
			case "count":
				write(filepath.Join(root, "c.txt"), "")
			case "per file":
				write(first, "12345")
			case "total":
				write(first, "1234")
			}
			id := t.Name()
			var changed bool
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
				// BeginImport runs after the source identity and size checks.
				if name == "sub/b.txt" {
					switch reason {
					case "growth":
						write(second, "12345")
						changed = true
					case "cancel":
						filebridge.Cancel(id)
						changed = true
					}
				}
				if reason == "swap directory" && name == "a.txt" {
					check(os.Rename(filepath.Join(root, "sub"), filepath.Join(outside, "original")))
					check(os.Symlink(filepath.Join(outside, "original"), filepath.Join(root, "sub")))
					changed = true
				}
				return pick.Accept(name, mediaType)
			})
			defer filebridge.Release(id)
			fake := newFakePortalRequest(":1.88")
			fake.onOpen = func(req *fakePortalRequest, expected string) {
				uri := url.URL{Scheme: "file", Path: selected}
				req.responses <- portalResponse{Path: expected, HasURIs: true, URIs: []string{uri.String()}}
			}
			dialogs := buildPortalFileDialogs(t.Context(), 3, func(context.Context) (portalRequestClient, error) { return fake, nil })
			defer dialogs.close()
			w := newScreensWithFileDialogs(nativeframe.App{}, scratch, func(work func() func()) { work()() }, nil, dialogs, nil)
			var result nativeui.FileResult
			w.StreamFile(id, nativeui.FileRequest{FolderPick: pick}, func(r nativeui.FileResult) { result = r })
			w.fileWorkers.Wait()
			w.drain()
			want := nativeui.EffectFailed
			if reason == "cancel" {
				want = nativeui.EffectCancelled
			}
			if result.Status != want || transfer.BorrowMultiImport() != nil || filebridge.Check(id) == nil || w.presenting != nil {
				t.Fatalf("folder result = %+v, want %s with no handles or pending transfer", result, want)
			}
			if (reason == "cancel" || reason == "growth" || reason == "swap directory") && !changed {
				t.Fatal("did not reach copy")
			}
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Fatalf("scratch entries = %v, %v", entries, err)
			}
			// Linux unlinks each snapshot on creation. Check open descriptors too.
			fds, err := os.ReadDir("/proc/self/fd")
			check(err)
			for _, fd := range fds {
				target, _ := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
				if strings.HasPrefix(target, scratch+"/") {
					t.Fatal("snapshot descriptor survived rollback")
				}
			}
		})
	}
}
