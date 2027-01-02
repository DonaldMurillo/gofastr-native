package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/push"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func makePNGChunk(chunkType string, payload []byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(payload)))
	start := buf.Len()
	buf.WriteString(chunkType)
	buf.Write(payload)
	_ = binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(buf.Bytes()[start:]))
	return buf.Bytes()
}

func makeSyntheticPNG(width, height uint32, colorType byte, idat []byte, includeIEND bool) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8], ihdr[9] = 8, colorType
	buf.Write(makePNGChunk("IHDR", ihdr[:]))
	if idat != nil {
		buf.Write(makePNGChunk("IDAT", idat))
	}
	if includeIEND {
		buf.Write(makePNGChunk("IEND", nil))
	}
	return buf.Bytes()
}

func makeIOSNotificationImage(t *testing.T, width, height int, asJPEG bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			if asJPEG {
				img.Set(x, y, color.RGBA{R: 0xaa, G: uint8(0x40 + x*13), B: uint8(0x20 + y*15), A: 0xff})
			} else {
				img.Set(x, y, color.RGBA{R: uint8(0x20 + x*17), G: uint8(0x60 + y*19), B: 0xaa, A: 0xff})
			}
		}
	}
	var buf bytes.Buffer
	if asJPEG {
		must(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}))
	} else {
		must(t, png.Encode(&buf, img))
	}
	return buf.Bytes()
}

func makeJPEGBomb(width, height uint16) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xff, 0xd8, 0xff, 0xc0, 0x00, 0x0b, 0x08})
	_ = binary.Write(&buf, binary.BigEndian, height)
	_ = binary.Write(&buf, binary.BigEndian, width)
	buf.Write([]byte{0x01, 0x01, 0x11, 0x00, 0xff, 0xda, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3f, 0x00, 0x00, 0xff, 0xd9})
	return buf.Bytes()
}

func clipboardPNGBytes(t *testing.T, width, height int, comment string) []byte {
	t.Helper()
	var buf bytes.Buffer
	must(t, png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, width, height))))
	raw := buf.Bytes()
	if comment == "" {
		return raw
	}
	chunk := makePNGChunk("tEXt", append([]byte("Comment\x00"), []byte(comment)...))
	return append(append(append([]byte(nil), raw[:len(raw)-12]...), chunk...), raw[len(raw)-12:]...)
}

func TestUIKitNotificationReplyDelivery(t *testing.T) {
	ops := []string{notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount, notifications.RichAttachment}
	if want := `operations["notifications/v1"] = ["` + strings.Join(ops, `", "`) + `"]`; !strings.Contains(readSource(t, Sources, "GofastrNative.swift"), want) {
		t.Fatalf("UIKit notification operations declaration missing %s", want)
	}
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	_, nativeCaps, ok := strings.Cut(runner, "static func nativeCapabilities()")
	nativeCaps, _, _ = strings.Cut(nativeCaps, "private static var speechCapabilities")
	if !ok || !strings.Contains(nativeCaps, `"notification-actions/v1": "available"`) || !strings.Contains(nativeCaps, `"repeating-notifications/v1": "available"`) {
		t.Fatal("UIKit nativeCapabilities() must advertise notification-actions/v1 and repeating-notifications/v1")
	}
	_, sharedCaps, ok := strings.Cut(runner, "public static func capabilities()")
	sharedCaps, _, _ = strings.Cut(sharedCaps, "public func perform(")
	if !ok || strings.Contains(sharedCaps, `"notification-actions/v1"`) || strings.Contains(sharedCaps, `"repeating-notifications/v1"`) {
		t.Fatal("shared WebView capabilities() must exist and not advertise notification-actions/v1 or repeating-notifications/v1")
	}

	app := mustVal(nativeui.New("/messages", nativeui.Route{Path: "/messages", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Messages"}, nil
	}}))(t)
	ctx := context.Background()
	var events nativeui.AppEvents
	defer events.Close()
	ch, cancel := events.SubscribeNotificationReplies()
	defer cancel()
	var traces []nativeui.TraceEvent
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{Events: &events, Observer: func(e nativeui.TraceEvent) { traces = append(traces, e) }}))(t)
	hello := nativeui.Hello{
		Minimum: 1, Maximum: 1, Renderer: "uikit",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityEditor: nativeui.SupportAvailable, nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityNotifications: nativeui.SupportAvailable, nativeui.CapabilityNotificationActions: nativeui.SupportAvailable,
			nativeui.CapabilityLifecycle: nativeui.SupportAvailable,
		},
		Operations: map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops},
	}
	connect := func(target *nativeui.Runtime) nativeui.Reply {
		r := target.Handle(ctx, nativeui.Command{Version: 1, Kind: "hello", Hello: &hello})
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		return r
	}
	connected := connect(rt)
	for _, op := range ops {
		if connected.Contract.OperationSupport(nativeui.CapabilityNotifications, op) != nativeui.SupportAvailable {
			t.Fatalf("missing UIKit operation %s", op)
		}
	}
	send := func(event notifications.Reply, wantOK bool) {
		data := mustVal(json.Marshal(nativeui.Command{Version: 1, Kind: "notification-reply", Connection: connected.Connection, NotificationReply: &event}))(t)
		reply, err := rt.HandleJSON(ctx, string(data))
		if err != nil || (reply.Error == nil) != wantOK {
			t.Fatalf("delivery ok=%t: %v, %v", wantOK, reply.Error, err)
		}
		if out, _ := json.Marshal(reply); strings.Contains(string(out), "private") {
			t.Fatal("reply text echoed")
		}
		select {
		case got := <-ch:
			if !wantOK || got != event {
				t.Fatalf("unexpected reply %+v", got)
			}
		default:
			if wantOK {
				t.Fatal("missing reply")
			}
		}
	}
	event := notifications.Reply{Identifier: "messages:1", ActionID: "reply", Route: "/messages", Text: "private cold"}
	send(event, true)
	if r := rt.Handle(ctx, nativeui.Command{Version: 1, Kind: "lifecycle", Connection: connected.Connection, Lifecycle: nativeui.Foreground}); r.Error != nil {
		t.Fatal(r.Error)
	}
	event.Text = "private warm"
	send(event, true)
	for _, bad := range []notifications.Reply{
		{Identifier: event.Identifier, ActionID: event.ActionID, Route: event.Route, Text: strings.Repeat("x", notifications.MaxReplyBytes+1)},
		{Identifier: event.Identifier, ActionID: event.ActionID, Route: event.Route, Text: "   "},
		{Identifier: event.Identifier, ActionID: event.ActionID, Route: "/missing", Text: event.Text},
	} {
		send(bad, false)
	}
	if _, err := rt.HandleJSON(ctx, `{"version":1,"kind":"notification-reply","notificationReply":{"extras":"private"}}`); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("accepted or disclosed raw extras")
	}
	assertOpSupport := func(r nativeui.Reply, inline, badge, att nativeui.Support, msg string) {
		if r.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.InlineReply) != inline ||
			r.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.BadgeCount) != badge ||
			r.Contract.OperationSupport(nativeui.CapabilityNotifications, notifications.RichAttachment) != att {
			t.Fatal(msg)
		}
	}
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.BadgeCount, notifications.RichAttachment}}
	connected = connect(rt)
	assertOpSupport(connected, nativeui.SupportUnavailable, nativeui.SupportAvailable, nativeui.SupportAvailable, "selective inline-reply downgrade mismatch")
	send(event, false)

	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: {notifications.Status, notifications.Schedule, notifications.Cancel, notifications.InlineReply, notifications.BadgeCount}}
	connected = connect(rt)
	assertOpSupport(connected, nativeui.SupportAvailable, nativeui.SupportAvailable, nativeui.SupportUnavailable, "selective attachment downgrade mismatch")

	noEventsRT := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	hello.Operations = map[nativeui.Capability][]string{nativeui.CapabilityNotifications: ops}
	assertOpSupport(connect(noEventsRT), nativeui.SupportUnavailable, nativeui.SupportAvailable, nativeui.SupportAvailable, "no-AppEvents negotiation mismatch")
	if log, _ := json.Marshal(traces); strings.Contains(string(log), "private") {
		t.Fatal("reply leaked to observer")
	}
}

//gofastr:no-ci
func TestUIKitNotificationsSwiftContracts(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	replyOutPath := filepath.Join(dir, "reply.json")
	zero, seven := 0, 7
	pngBytes, jpegBytes := makeIOSNotificationImage(t, 12, 8, false), makeIOSNotificationImage(t, 14, 10, true)
	corruptJPEG := append([]byte(nil), jpegBytes...)
	if len(corruptJPEG) > 32 {
		for i := len(corruptJPEG) - 20; i < len(corruptJPEG)-4; i++ {
			corruptJPEG[i] = 0x55
		}
	}
	oversizedPNG := make([]byte, notifications.MaxAttachmentBytes+1)
	copy(oversizedPNG, pngBytes)
	b64 := base64.StdEncoding.EncodeToString
	fixturePath := writeJSON(t, dir, "fixture.json", map[string]any{
		"withActionsAndBadge": nativeui.ServiceRequest{ID: "reminder-reply", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "messages:42", Title: "New message", Body: "Can you review this?",
			Route: "/messages/42", Date: "2030-05-15", Time: "09:30", BadgeCount: &seven,
			Actions: []notifications.Action{
				{ID: "open", Label: "Open", Route: "/messages/42"},
				{ID: "reply", Label: "Reply", Route: "/messages/42?from=reply", Reply: &notifications.ReplyInput{Placeholder: "Write a reply", MaxBytes: 24}},
			},
		}},
		"badgeZero": nativeui.ServiceRequest{ID: "reminder-clear-badge", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "messages:43", Title: "Cleared", Route: "/messages/43", Date: "2030-05-15", Time: "10:00", BadgeCount: &zero,
		}},
		"plain": nativeui.ServiceRequest{ID: "reminder-plain", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "messages:44", Title: "Plain", Route: "/messages/44", Date: "2030-05-15", Time: "11:00",
		}},
		"withPNGAttachment": nativeui.ServiceRequest{ID: "reminder-png", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "photos:1", Title: "Photo ready", Body: "Tap to inspect", Route: "/photos/1", Date: "2030-05-15", Time: "12:00",
			Attachment: &notifications.Attachment{MediaType: "image/png", Data: pngBytes, AltText: "Private receipt thumbnail"},
		}},
		"withJPEGAttachment": nativeui.ServiceRequest{ID: "reminder-jpeg", Notification: &notifications.Request{
			Operation: notifications.Schedule, Identifier: "photos:2", Title: "Scan ready", Body: "Check document", Route: "/photos/2", Date: "2030-05-15", Time: "12:15",
			Attachment: &notifications.Attachment{MediaType: "image/jpeg", Data: jpegBytes},
		}},
		"pngBase64": b64(pngBytes), "jpegBase64": b64(jpegBytes),
		"truncatedPNGBase64":   b64(makeSyntheticPNG(8, 8, 2, nil, false)),
		"corruptIDATPNGBase64": b64(makeSyntheticPNG(8, 8, 2, []byte{0x78, 0x9c, 0xff, 0xff, 0x00, 0x01}, true)),
		"bombPNGWidthBase64":   b64(makeSyntheticPNG(notifications.MaxAttachmentDimension+1, 1, 2, nil, false)),
		"bombPNGHeightBase64":  b64(makeSyntheticPNG(1, notifications.MaxAttachmentDimension+1, 2, nil, false)),
		"bombPNGPixelsBase64":  b64(makeSyntheticPNG(4096, 4096, 2, nil, false)),
		"truncatedJPEGBase64":  b64(jpegBytes[:len(jpegBytes)/2]), "corruptJPEGBase64": b64(corruptJPEG),
		"bombJPEGWidthBase64":  b64(makeJPEGBomb(notifications.MaxAttachmentDimension+1, 1)),
		"bombJPEGHeightBase64": b64(makeJPEGBomb(1, notifications.MaxAttachmentDimension+1)),
		"oversizedPNGBase64":   b64(oversizedPNG),
	})
	compileRunChecks(t, dir, "ios-notifications-checks",
		"import Foundation\nimport UniformTypeIdentifiers\nimport UserNotifications\n"+draftDTOs(t)+iosNotificationSwiftChecks,
		"iOS notification Swift checks do not compile",
		"iOS notification actions, inline reply, badge count, attachment, or hello downgrade regression",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{fixturePath, dir, replyOutPath})
	replyBytes := mustVal(os.ReadFile(replyOutPath))(t)
	var got notifications.Reply
	if err := json.Unmarshal(replyBytes, &got); err != nil {
		t.Fatalf("Swift reply JSON did not decode into notifications.Reply: %v (%s)", err, replyBytes)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("Swift reply failed Go validation: %v (%+v)", err, got)
	}
	if got.Identifier != "messages:42" || got.ActionID != "reply" || got.Route != "/messages/42?from=reply" || got.Text != "Looks good!" {
		t.Fatalf("unexpected Swift reply payload: %+v", got)
	}
}

//gofastr:no-ci
func TestUIKitNotificationRunnerDeallocRollback(t *testing.T) {
	runUIKitCatalystChecks(t, iosNotificationRunnerDeallocChecks)
}

func TestPushInboxCallbackWiring(t *testing.T) {
	runner := readSource(t, Sources, "GofastrServiceRunner.swift")
	for _, check := range []struct {
		name, end string
		tokens    []string
	}{
		{"func handleSceneNotificationResponse(", "static func record(", []string{`guard enabled, response.actionIdentifier == UNNotificationDefaultActionIdentifier,
              response.notification.request.trigger is UNPushNotificationTrigger else { return }
        MobileNotificationRouter.shared.handleDefaultTap(response.notification)`}},
		{"static func record(", "public static func didRegister(", []string{`do { try inbox.append(message) }
            catch { NSLog("Could not save a push inbox entry.") }`}},
		{"static func perform(_ request: MobilePushRequest", "private static func observe(includeToken:", []string{`if request.operation == "next" || request.operation == "acknowledge" {
            inboxQueue.async {
                do {
                    let message = try inbox.perform(request)
                    observe(includeToken: false) { state in`}},
		{"private static func observe(includeToken:", "\n}", []string{`token: includeToken && registered && !token.isEmpty ? token : nil`}},
		{"didReceive response: UNNotificationResponse", "willPresent notification:", []string{
			`if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            handleDefaultTap(response.notification)`,
			`guard !(response.notification.request.trigger is UNPushNotificationTrigger) else { forward(); return }
        handleLocalActionResponse(response)`,
		}},
		{"willPresent notification: UNNotification", "func handleLocalActionResponse(", []string{
			"callback: .foreground", "GofastrPush.record(observation.inboxMessage)",
			`if !(request.trigger is UNPushNotificationTrigger), request.identifier.hasPrefix(Self.prefix), request.content.badge != nil {
                    completionHandler([.banner, .sound, .badge])
                } else {
                    completionHandler([.banner, .sound])`,
		}},
		{"func handleDefaultTap(", "private func observe(_ notification:", []string{"callback: .defaultTap", "GofastrPush.record(observation.inboxMessage)", `guard let route = observation.tapRoute else { completion(false); return }`, `self.routes.enqueue(route, remoteIdentifier: tapID)
                self.flush()`}},
		{"private func observe(_ notification:", "\n}", []string{"request.trigger is UNPushNotificationTrigger", "pushEnabled: GofastrPush.enabled", "date: notification.date"}},
	} {
		t.Run(check.name, func(t *testing.T) {
			_, after, ok := strings.Cut(runner, check.name)
			body, _, end := strings.Cut(after, check.end)
			if !ok || !end {
				t.Fatal("callback boundary missing")
			}
			requireTokens(t, body, "missing push callback wiring", check.tokens...)
			switch check.name {
			case "willPresent notification: UNNotification":
				if strings.Contains(body, "routes.") {
					t.Fatal("foreground delivery can enqueue a route")
				}
			case "static func record(":
				if strings.Count(body, "NSLog(") != 1 || strings.Contains(body, `\(`) || strings.Contains(body, "%@") {
					t.Fatal("record must emit only a fixed diagnostic without notification data")
				}
			}
		})
	}
	t.Run("private storage", func(t *testing.T) {
		requireTokens(t, runner, "push inbox must use private app support storage",
			`private static let inbox = MobilePushInbox(directory: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        .appendingPathComponent("gofastr-push", isDirectory: true))`,
		)
		inbox := readSource(t, Sources, "GofastrPushInbox.swift")
		requireTokens(t, inbox, "push inbox must be excluded from backup and use iOS file protection",
			`values.isExcludedFromBackup = true
        try url.setResourceValues(values)`,
			`#if os(iOS)
        try data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])`,
		)
	})
}

//gofastr:ci-uikit
func TestPushInboxSwiftCallbacks(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	resultFile := filepath.Join(dir, "result.json")
	compileRunChecks(t, dir, "push-inbox-checks", pushInboxChecks,
		"push inbox callback checks do not compile", "push inbox callback or storage behavior",
		swiftSources(t, dir, Sources, rendererSourceFiles...), []string{dir, resultFile})
	encoded := mustVal(os.ReadFile(resultFile))(t)
	var result nativeui.ServiceResult
	must(t, json.Unmarshal(encoded, &result))
	if result.Status != nativeui.EffectCompleted || result.Push == nil || result.Push.Message == nil {
		t.Fatalf("Swift next omitted the shared push result: %s", encoded)
	}
	if err := (push.Request{Operation: push.Next}).Accept(*result.Push); err != nil {
		t.Fatalf("Swift next result failed Go validation: %v", err)
	}
	if got := result.Push; got.Provider != push.ProviderAPNs || got.Token != "" || len(got.Message.Data) != 0 || got.Message.Route != "/notes/one?from=push" {
		t.Fatalf("unexpected Swift next result: %s", encoded)
	}
}

//gofastr:no-ci
func TestClipboardFilesSwiftExecutableFixtures(t *testing.T) {
	requireSwift(t)
	dir := t.TempDir()
	binaryData := make([]byte, 256)
	for i := range binaryData {
		binaryData[i] = byte(i)
	}
	pngBytes := clipboardPNGBytes(t, 2, 2, "uikit-file-canary-bytes")
	quarter := bytes.Repeat([]byte("A"), sharing.MaxBytes/sharing.MaxFiles)
	validWrite := func(name string, docs []files.Document) sharing.Clipboard {
		w := sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: docs}
		if err := w.Validate(); err != nil {
			t.Fatalf("%s write failed Go validation: %v", name, err)
		}
		return w
	}
	batchDocs := []files.Document{
		{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("héllo from UIKit\nline 2")},
		{Name: "report.pdf", MediaType: "application/pdf", Data: append([]byte("%PDF-1.7\n"), binaryData...)},
		{Name: "chart.png", MediaType: "image/png", Data: pngBytes},
		{Name: "data.json", MediaType: "application/json", Data: []byte(`{"ok":true,"n":4}`)},
	}
	extraDocs := []files.Document{
		{Name: "table.csv", MediaType: "text/csv", Data: []byte("a,b\n1,2\n")},
		{Name: "photo.jpg", MediaType: "image/jpeg", Data: []byte{0xFF, 0xD8, 0xFF, 0xD9}},
		{Name: "blob.bin", MediaType: "application/octet-stream", Data: []byte{0x00, 0x01, 0x02, 0xFF}},
		{Name: "custom.acme", MediaType: "application/vnd.example+json", Data: []byte(`{"custom":1}`)},
	}
	quotedDocs := []files.Document{{Name: "quoted.txt", MediaType: `text/plain; note="a;b"`, Data: []byte("quoted semicolon value")}}
	customDocs := []files.Document{{Name: "payload.gofastr", MediaType: "application/x-custom-gofastr", Data: []byte("custom-gofastr-bytes")}}
	rtfDocs := []files.Document{{Name: "doc.rtf", MediaType: "text/rtf", Data: []byte(`{\rtf1 doc}`)}}
	exactMaxDocs := []files.Document{
		{Name: "part-1.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-2.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-3.bin", MediaType: "application/octet-stream", Data: quarter},
		{Name: "part-4.bin", MediaType: "application/octet-stream", Data: quarter},
	}
	batchWrite, extraWrite, quotedWrite := validWrite("batch", batchDocs), validWrite("extra", extraDocs), validWrite("quoted", quotedDocs)
	customWrite, rtfWrite, exactMaxWrite := validWrite("custom", customDocs), validWrite("RTF", rtfDocs), validWrite("exact 1 MiB", exactMaxDocs)
	for _, blank := range []string{"\u00A0", "\u2003", "\u3000"} {
		if (sharing.Clipboard{Operation: sharing.ClipboardWriteFiles, Files: []files.Document{{Name: blank, MediaType: "text/plain", Data: []byte("x")}}}).Validate() == nil {
			t.Fatalf("Go unexpectedly accepted Unicode-whitespace-only filename %q", blank)
		}
	}
	b64 := base64.StdEncoding.EncodeToString
	fixturePath := writeJSON(t, dir, "clipboard-files-fixtures.json", map[string]any{
		"readRequest":     nativeui.ServiceRequest{ID: "clip-read-files", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}},
		"batchWrite":      nativeui.ServiceRequest{ID: "clip-write-batch", Clipboard: &batchWrite},
		"extraWrite":      nativeui.ServiceRequest{ID: "clip-write-extra", Clipboard: &extraWrite},
		"quotedWrite":     nativeui.ServiceRequest{ID: "clip-write-quoted", Clipboard: &quotedWrite},
		"customWrite":     nativeui.ServiceRequest{ID: "clip-write-custom", Clipboard: &customWrite},
		"rtfWrite":        nativeui.ServiceRequest{ID: "clip-write-rtf", Clipboard: &rtfWrite},
		"exactMaxWrite":   nativeui.ServiceRequest{ID: "clip-write-max", Clipboard: &exactMaxWrite},
		"oversizedSingle": b64(make([]byte, sharing.MaxBytes+1)),
		"halfMax":         b64(make([]byte, sharing.MaxBytes/2)),
		"halfMaxPlusOne":  b64(make([]byte, sharing.MaxBytes/2+1)),
		"pngBase64":       b64(pngBytes),
	})
	outPath := func(name string) string { return filepath.Join(dir, name) }
	writeOut, batchOut, extraOut, quotedOut, customOut, rtfOut, synthOut, sanitizedOut :=
		outPath("write-out.json"), outPath("batch-read-out.json"), outPath("extra-read-out.json"), outPath("quoted-read-out.json"),
		outPath("custom-read-out.json"), outPath("rtf-read-out.json"), outPath("synthesized-read-out.json"), outPath("sanitized-read-out.json")
	runFoundationChecks(t, "clipboard-files-checks", "", clipboardFilesChecks,
		"clipboard files Foundation checks do not compile", "UIKit clipboard files regression", nil,
		fixturePath, writeOut, batchOut, extraOut, quotedOut, customOut, rtfOut, synthOut, sanitizedOut)

	writeRaw := mustVal(os.ReadFile(writeOut))(t)
	for _, secret := range []string{"uikit-file-canary-bytes", "résumé.txt", "report.pdf", "clipboard"} {
		if bytes.Contains(writeRaw, []byte(secret)) {
			t.Fatalf("Swift write-files result leaked %q: %s", secret, writeRaw)
		}
	}
	var writeResult nativeui.ServiceResult
	if err := json.Unmarshal(writeRaw, &writeResult); err != nil || writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected Swift write-files result: %+v err=%v", writeResult, err)
	}
	verifyRead := func(path string, want []files.Document) []files.Document {
		t.Helper()
		raw := mustVal(os.ReadFile(path))(t)
		var result nativeui.ServiceResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("Swift read-files result (%s) failed Go JSON unmarshal: %v\n%s", filepath.Base(path), err, raw)
		}
		if result.Status != nativeui.EffectCompleted || result.Clipboard == nil || len(result.Clipboard.Files) == 0 {
			t.Fatalf("unexpected Swift read-files result (%s): %+v", filepath.Base(path), result)
		}
		if err := (sharing.Clipboard{Operation: sharing.ClipboardReadFiles}).Accept(*result.Clipboard); err != nil {
			t.Fatalf("Swift read-files result (%s) rejected by Go sharing.Clipboard.Accept: %v", filepath.Base(path), err)
		}
		if want != nil && !reflect.DeepEqual(result.Clipboard.Files, want) {
			t.Fatalf("Swift read-files documents (%s) differed:\ngot:  %+v\nwant: %+v", filepath.Base(path), result.Clipboard.Files, want)
		}
		return result.Clipboard.Files
	}
	verifyRead(batchOut, batchDocs)
	verifyRead(extraOut, extraDocs)
	verifyRead(quotedOut, []files.Document{{Name: "quoted.txt", MediaType: "text/plain", Data: []byte("quoted semicolon value")}})
	verifyRead(customOut, customDocs)
	verifyRead(rtfOut, rtfDocs)
	verifyRead(synthOut, []files.Document{
		{Name: "clipboard-1.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.7\nsynth")},
		{Name: "clipboard-2.png", MediaType: "image/png", Data: pngBytes},
		{Name: "clipboard-3.bin", MediaType: "application/octet-stream", Data: []byte{0xDE, 0xAD, 0xBE, 0xEF}},
	})
	sanitized := verifyRead(sanitizedOut, nil)
	if len(sanitized) != 4 || sanitized[0].Name != "my_file.txt" || sanitized[1].Name != "clipboard-2.txt" ||
		sanitized[2].Name != "clipboard-3.pdf" || len(sanitized[3].Name) > 200 || !strings.HasSuffix(sanitized[3].Name, ".txt") {
		t.Fatalf("unexpected sanitized clipboard names: %+v", sanitized)
	}
}

//gofastr:no-ci
func TestClipboardFilesIOSSimulatorCompileNoWarnings(t *testing.T) {
	dir := t.TempDir()
	args := append(uikitSimulatorArguments(t, dir, "-O", "-emit-library", "-module-name", "GofastrNative", "-parse-as-library"),
		swiftDirectorySources(t, dir, Sources)...)
	args = append(args, "-o", filepath.Join(dir, "libGofastrNative.dylib"))
	output, err := exec.Command("xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("iOS Simulator optimized library compile failed: %v\n%s", err, output)
	}
	if strings.Contains(string(output), "GofastrClipboard.swift") && strings.Contains(string(output), "warning:") {
		t.Fatalf("GofastrClipboard.swift produced compiler warnings:\n%s", output)
	}
}

func TestClipboardImageSwiftContractsAndSourceWiring(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {`operations["clipboard/v1"] = ["write", "read-image", "write-image", "read-files", "write-files"]`, `MobileHelloNegotiation(capabilities: capabilities, operations: operations)`, `retry(`},
		"GofastrServiceRunner.swift": {
			`private let admittedAction: Bool`, `private lazy var clipboardAdapter = MobileClipboardAdapter(`, `performClipboard(clipboard, token: token)`,
			`UIPasteboard.general.types.contains(type)`, `UIPasteboard.general.data(forPasteboardType: type)`, `UIPasteboard.general.items = [[type: data]]`,
			`UIPasteboard.general.numberOfItems`, `UIPasteboard.general.types(forItemSet:`, `UIPasteboard.general.data(forPasteboardType: type, inItemSet:`,
			`UIPasteboard.general.setItems(`, `scene.activationState == .foregroundActive`,
		},
		"GofastrClipboard.swift": {
			`protocol MobilePasteboard: AnyObject`, `enum MobileClipboardFiles`, `UTType.png.identifier`,
			`static let maxBytes = 1 << 20`, `static let maxDimension = 2048`, `static let maxFiles = 4`, `static let maxTotalBytes = 1 << 20`, `CGImageSourceCreateWithData`,
		},
		"GofastrComponents.swift": {`removeOperations(["read-files", "write-files"], for: "clipboard/v1")`, `removeOperations(["read-image", "write-image"], for: "clipboard/v1")`},
	}, "%s lost UIKit clipboard contract")
	forbidTokens(t, readSource(t, Sources, "GofastrClipboard.swift"), "GofastrClipboard.swift must remain Foundation-only and log-free", "NSLog(", "print(", "os_log(", "Logger(", "UIPasteboard")
	forbidTokens(t, readSource(t, Sources, "GofastrServiceRunner.swift"), "GofastrServiceRunner.swift must not use", "UIPasteboard.general.image", "UIPasteboard.general.images", "UIPasteboard.general.string\n")
}

//gofastr:ci-uikit
func TestClipboardImageSwiftExecutableFixtures(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	validPNG := clipboardPNGBytes(t, 2, 2, "uikit-swift-canary-bytes")
	boundaryPNG := clipboardPNGBytes(t, sharing.MaxImageDimension, 1, "")
	trailingPNG := append(append([]byte(nil), validPNG...), []byte("trailing-padding")...)
	var jpegBuf bytes.Buffer
	must(t, jpeg.Encode(&jpegBuf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil))
	oversizedPNG := make([]byte, sharing.MaxImageBytes+16)
	copy(oversizedPNG, validPNG)
	badCRCPNG := append([]byte(nil), validPNG...)
	badCRCPNG[len(badCRCPNG)-1] ^= 0xFF
	b64 := base64.StdEncoding.EncodeToString
	fixturePath := writeJSON(t, dir, "clipboard-fixtures.json", map[string]any{
		"validPNG": b64(validPNG), "boundaryPNG": b64(boundaryPNG), "trailingPNG": b64(trailingPNG),
		"validJPEG": b64(jpegBuf.Bytes()), "oversizedPNG": b64(oversizedPNG),
		"tooWidePNG":     b64(makeSyntheticPNG(2049, 1, 6, []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01}, true)),
		"zeroDimPNG":     b64(makeSyntheticPNG(0, 1, 6, []byte{0x78, 0x9c}, true)),
		"corruptIDATPNG": b64(makeSyntheticPNG(2, 2, 6, []byte{0x01, 0x02, 0x03, 0x04}, true)),
		"badCRCPNG":      b64(badCRCPNG), "truncatedPNG": b64(validPNG[:len(validPNG)-12]),
		"readRequest": nativeui.ServiceRequest{ID: "clip-read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}},
		"writeRequest": nativeui.ServiceRequest{ID: "clip-write", Clipboard: &sharing.Clipboard{
			Operation: sharing.ClipboardWriteImage, Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: validPNG},
		}},
	})
	readResultPath, writeResultPath := filepath.Join(dir, "swift-read-result.json"), filepath.Join(dir, "swift-write-result.json")
	runFoundationChecks(t, "clipboard-checks", "", clipboardChecks,
		"clipboard Foundation checks do not compile", "UIKit clipboard image or hello downgrade regression",
		nil, fixturePath, readResultPath, writeResultPath)

	readRaw := mustVal(os.ReadFile(readResultPath))(t)
	var readResult nativeui.ServiceResult
	if err := json.Unmarshal(readRaw, &readResult); err != nil || readResult.Status != nativeui.EffectCompleted || readResult.Clipboard == nil || readResult.Clipboard.Image == nil {
		t.Fatalf("unexpected Swift read-image result: %+v err=%v", readResult, err)
	}
	if err := (sharing.Clipboard{Operation: sharing.ClipboardReadImage}).Accept(*readResult.Clipboard); err != nil {
		t.Fatalf("Swift read-image result failed Go sharing.Clipboard.Accept: %v", err)
	}
	if !bytes.Equal(readResult.Clipboard.Image.Data, validPNG) {
		t.Fatal("Swift read-image bytes did not match exact PNG fixture")
	}
	writeRaw := mustVal(os.ReadFile(writeResultPath))(t)
	if bytes.Contains(writeRaw, []byte("uikit-swift-canary-bytes")) || bytes.Contains(writeRaw, []byte("clipboard")) {
		t.Fatalf("Swift write-image result echoed clipboard or image payload: %s", writeRaw)
	}
	var writeResult nativeui.ServiceResult
	if err := json.Unmarshal(writeRaw, &writeResult); err != nil || writeResult.Status != nativeui.EffectCompleted || writeResult.Clipboard != nil {
		t.Fatalf("unexpected Swift write-image result: %+v err=%v", writeResult, err)
	}
}

//gofastr:ci-uikit
func TestClipboardImageUIKitRendererLifecycle(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	dir := t.TempDir()
	fixturePath := writeJSON(t, dir, "requests.json", map[string]nativeui.ServiceRequest{
		"read":      {ID: "read", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadImage}},
		"write":     {ID: "write", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardWriteImage, Image: &sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: clipboardPNGBytes(t, 2, 2, "")}}},
		"readFiles": {ID: "read-files", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles}},
		"writeFiles": {ID: "write-files", Clipboard: &sharing.Clipboard{
			Operation: sharing.ClipboardWriteFiles,
			Files:     []files.Document{{Name: "summary.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.7\nlifecycle")}},
		}},
	})
	runUIKitCatalystFileChecks(t, dir, "dev.gofastr.clipboard-checks", "ClipboardChecks",
		filepath.Join("testdata", "clipboard_renderer.swift"),
		"compile UIKit clipboard lifecycle check", "UIKit clipboard lifecycle regression", nil, fixturePath)
}

const iosNotificationRunnerDeallocChecks = `
import UIKit
import UserNotifications
final class DeallocFakeCenter: MobileNotificationCenter {
    private let lock = NSLock()
    var requestedIncludeBadge: [Bool] = []
    var categories: Set<UNNotificationCategory> = []
    var pendingRequests: [String: UNNotificationRequest] = [:]
    var removedPending: [[String]] = []
    var removedDelivered: [[String]] = []
    var onAdd: ((UNNotificationRequest, @escaping (Error?) -> Void) -> Void)?
    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        lock.lock()
        requestedIncludeBadge.append(includeBadge)
        lock.unlock()
        completion(true, nil)
    }
    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) { completion(MobileNotificationSettings(authorizationStatus: .authorized, badgeSetting: .enabled)) }
    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        lock.lock()
        let ids = Array(pendingRequests.keys)
        lock.unlock()
        completion(ids)
    }
    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        lock.lock()
        let snapshot = categories
        lock.unlock()
        completion(snapshot)
    }
    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        lock.lock()
        self.categories = categories
        lock.unlock()
    }
    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        lock.lock()
        let hook = onAdd
        lock.unlock()
        let finish: (Error?) -> Void = { err in
            if err == nil {
                self.lock.lock()
                self.pendingRequests[request.identifier] = request
                self.lock.unlock()
            }
            completion(err)
        }
        if let hook { hook(request, finish) } else { finish(nil) }
    }
    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedPending.append(identifiers)
        for id in identifiers { pendingRequests.removeValue(forKey: id) }
        lock.unlock()
    }
    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedDelivered.append(identifiers)
        lock.unlock()
    }
    func hasRemovedPending(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return removedPending.contains { $0.contains(identifier) }
    }
    func hasRemovedDelivered(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return removedDelivered.contains { $0.contains(identifier) }
    }
    func hasPending(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return pendingRequests[identifier] != nil
    }
    func hasCategory(_ identifier: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        return categories.contains { $0.identifier == identifier }
    }
    func lastRequestedBadge() -> Bool? {
        lock.lock()
        defer { lock.unlock() }
        return requestedIncludeBadge.last
    }
}
@main
enum IOSNotificationRunnerDeallocChecks {
    static func check(_ condition: Bool, _ message: String = "", line: Int = #line) { precondition(condition, "UIKit runner notification check failed at line \(line): \(message)") }
    static func pumpUntil(_ condition: () -> Bool, timeout: TimeInterval = 5, line: Int = #line) {
        let deadline = Date().addingTimeInterval(timeout)
        while !condition() && Date() < deadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        precondition(condition(), "Timed out waiting for condition at line \(line)")
    }
    static func main() throws {
        let workDir = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-dealloc-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: workDir) }
        let store = MobileNotificationReplyStore(directory: workDir)
        let center = DeallocFakeCenter()
        let hostCat = UNNotificationCategory(identifier: "host.keep", actions: [], intentIdentifiers: [], options: [])
        center.categories = [hostCat]
        var tokenCounter = 0
        let tokenLock = NSLock()
        let coordinator = MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
            tokenLock.lock()
            defer { tokenLock.unlock() }
            tokenCounter += 1
            return "dealloc-tok-\(tokenCounter)"
        })
        let presenter = UIViewController()
        let scheduleJSON1 = #"{"id":"s1","notification":{"operation":"schedule","identifier":"dealloc:1","title":"Reminder","body":"Body","route":"/messages/1","date":"2035-06-15","time":"10:30","actions":[{"id":"reply","label":"Reply","route":"/messages/1","reply":{"placeholder":"Write"}}]}}"#
        var pausedAdd1: ((Error?) -> Void)?
        var capturedReq1: UNNotificationRequest?
        let hookLock = NSLock()
        center.onAdd = { req, finish in
            hookLock.lock()
            capturedReq1 = req
            pausedAdd1 = finish
            hookLock.unlock()
        }
        weak var weakRunner1: GofastrServiceRunner?
        do {
            var runner: GofastrServiceRunner? = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, notificationCoordinator: coordinator)
            weakRunner1 = runner
            runner!.perform(requestJSON: scheduleJSON1) { _ in }
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAdd1 != nil
            }
            runner!.cancel()
            runner = nil
        }
        check(weakRunner1 == nil, "GofastrServiceRunner must be deallocated before center.add completes")
        hookLock.lock()
        let resumeAdd1 = pausedAdd1
        let req1 = capturedReq1
        pausedAdd1 = nil
        hookLock.unlock()
        resumeAdd1?(nil)
        let claimsURL = workDir.appendingPathComponent("claims.json")
        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:1"), center.hasRemovedDelivered("gofastr.notification.dealloc:1"),
                  !center.hasCategory("gofastr.notification.category.dealloc:1") else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:1") && !raw.contains("dealloc-tok-1")
        }
        check(!center.hasPending("gofastr.notification.dealloc:1"), "leaked pending notification after runner dealloc")
        check(!center.hasCategory("gofastr.notification.category.dealloc:1"), "leaked category after runner dealloc")
        check(center.hasCategory("host.keep"), "host category lost during runner dealloc rollback")
        let claimsAfter1 = try String(contentsOf: claimsURL, encoding: .utf8)
        check(!claimsAfter1.contains("dealloc:1") && !claimsAfter1.contains("dealloc-tok-1"), "leaked token in claims.json: \(claimsAfter1)")
        var replayOutcome1: MobileNotificationActionOutcome?
        coordinator.handleLocalResponse(remote: false, requestIdentifier: req1!.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_800),
            actionIdentifier: "gofastr.notification.action.reply", userText: "Should be stale", userInfo: req1!.content.userInfo
        ) { replayOutcome1 = $0 }
        pumpUntil { replayOutcome1 != nil }
        check(replayOutcome1 == .staleOrDuplicate, "token from deallocated runner must not be claimable")
        var pausedAdd2: ((Error?) -> Void)?
        var capturedReq2: UNNotificationRequest?
        center.onAdd = { req, finish in
            hookLock.lock()
            capturedReq2 = req
            pausedAdd2 = finish
            hookLock.unlock()
        }
        let serviceReq2 = try JSONDecoder().decode(MobileServiceRequest.self,
            from: Data(#"{"id":"s2","notification":{"operation":"schedule","identifier":"dealloc:2","title":"Task Reminder","body":"Body","route":"/messages/2","date":"2035-06-15","time":"11:30","actions":[{"id":"reply","label":"Reply","route":"/messages/2","reply":{"placeholder":"Write"}}]}}"#.utf8)
        )
        weak var weakTask2: MobileServiceTask?
        weak var weakRunner2: GofastrServiceRunner?
        do {
            let runner2 = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, notificationCoordinator: coordinator)
            weakRunner2 = runner2
            var task: MobileServiceTask? = MobileServiceTask(serviceReq2, identifier: "fg-2", source: presenter,
                focus: MobileForegroundFocus(presenter), queue: DispatchQueue(label: "test.service-wire"), runner: runner2, respond: { _ in })
            weakTask2 = task
            task!.show()
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAdd2 != nil
            }
            task!.finish(restoreFocus: false) { task = nil }
        }
        check(weakTask2 == nil && weakRunner2 == nil, "MobileServiceTask and GofastrServiceRunner must be deallocated before center.add completes")
        hookLock.lock()
        let resumeAdd2 = pausedAdd2
        let req2 = capturedReq2
        pausedAdd2 = nil
        hookLock.unlock()
        resumeAdd2?(nil)
        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:2"), center.hasRemovedDelivered("gofastr.notification.dealloc:2"),
                  !center.hasCategory("gofastr.notification.category.dealloc:2") else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:2") && !raw.contains("dealloc-tok-2")
        }
        check(!center.hasPending("gofastr.notification.dealloc:2"), "leaked pending notification after MobileServiceTask.finish dealloc")
        check(!center.hasCategory("gofastr.notification.category.dealloc:2"), "leaked category after MobileServiceTask.finish dealloc")
        let claimsAfter2 = try String(contentsOf: claimsURL, encoding: .utf8)
        check(!claimsAfter2.contains("dealloc:2") && !claimsAfter2.contains("dealloc-tok-2"), "leaked token in claims.json after task finish: \(claimsAfter2)")
        var replayOutcome2: MobileNotificationActionOutcome?
        coordinator.handleLocalResponse(remote: false, requestIdentifier: req2!.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_801),
            actionIdentifier: "gofastr.notification.action.reply", userText: "Should be stale", userInfo: req2!.content.userInfo
        ) { replayOutcome2 = $0 }
        pumpUntil { replayOutcome2 != nil }
        check(replayOutcome2 == .staleOrDuplicate)
        center.onAdd = nil
        let plainJSON = #"{"id":"s3","notification":{"operation":"schedule","identifier":"plain:1","title":"Plain","route":"/messages/3","date":"2035-06-15","time":"12:30"}}"#
        let uikitRunner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, notificationCoordinator: coordinator)
        var uikitResult: String?
        uikitRunner.perform(requestJSON: plainJSON) { uikitResult = $0 }
        pumpUntil { uikitResult != nil }
        check(center.lastRequestedBadge() == true, "UIKit runner must request .badge even on a plain reminder")
        let webviewRunner = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: false, notificationCoordinator: coordinator)
        var webviewResult: String?
        webviewRunner.perform(requestJSON: plainJSON) { webviewResult = $0 }
        pumpUntil { webviewResult != nil }
        check(center.lastRequestedBadge() == false, "WebView runner must not request .badge on a plain reminder")
        let validPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
        let attachmentJSON = #"{"id":"s4","notification":{"operation":"schedule","identifier":"att:1","title":"Photo","body":"Preview","route":"/photos/1","date":"2035-06-15","time":"13:00","attachment":{"mediaType":"image/png","data":""# + validPNGBase64 + #"","altText":"Tiny pixel"}}}"#
        let invalidAttachmentJSON = #"{"id":"s4b","notification":{"operation":"schedule","identifier":"att:bad","title":"Photo","body":"Preview","route":"/photos/1","date":"2035-06-15","time":"13:00","attachment":{"mediaType":"image/png","data":"not-base64"}}}"#
        let attachmentsDir = workDir.appendingPathComponent("attachments", isDirectory: true)
        let badgeCallsBeforeWebView = center.requestedIncludeBadge.count
        var webviewAttResult: String?
        webviewRunner.perform(requestJSON: attachmentJSON) { webviewAttResult = $0 }
        pumpUntil { webviewAttResult != nil }
        let decodedWebViewAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(webviewAttResult!.utf8))
        check(decodedWebViewAtt.status == "unsupported", "WebView must reject notification attachment as unsupported, got \(decodedWebViewAtt.status)")
        check(center.requestedIncludeBadge.count == badgeCallsBeforeWebView, "WebView attachment refusal must not prompt for authorization")
        check(!FileManager.default.fileExists(atPath: attachmentsDir.path), "WebView attachment refusal must not create staging directory")
        var webviewBadAttResult: String?
        webviewRunner.perform(requestJSON: invalidAttachmentJSON) { webviewBadAttResult = $0 }
        pumpUntil { webviewBadAttResult != nil }
        let decodedWebViewBadAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(webviewBadAttResult!.utf8))
        check(decodedWebViewBadAtt.status == "unsupported", "WebView must reject invalid attachment as unsupported before decoding, got \(decodedWebViewBadAtt.status)")
        check(center.requestedIncludeBadge.count == badgeCallsBeforeWebView, "WebView invalid attachment refusal must not prompt")
        var capturedAttachmentReq: UNNotificationRequest?
        var stagedPathSeenInAdd: String?
        center.onAdd = { req, finish in
            capturedAttachmentReq = req
            stagedPathSeenInAdd = req.content.attachments.first?.url.path
            check(stagedPathSeenInAdd != nil && FileManager.default.fileExists(atPath: stagedPathSeenInAdd!), "staged attachment must exist during center.add")
            finish(nil)
        }
        var uikitAttResult: String?
        uikitRunner.perform(requestJSON: attachmentJSON) { uikitAttResult = $0 }
        pumpUntil { uikitAttResult != nil }
        center.onAdd = nil
        let decodedUIKitAtt = try JSONDecoder().decode(MobileServiceResult.self, from: Data(uikitAttResult!.utf8))
        check(decodedUIKitAtt.status == "completed" && decodedUIKitAtt.identifier == "att:1", "UIKit attachment schedule must complete, got \(decodedUIKitAtt)")
        check(capturedAttachmentReq?.content.attachments.count == 1, "expected 1 UNNotificationAttachment")
        check(capturedAttachmentReq?.content.attachments.first?.type == "public.png", "expected public.png attachment type")
        check(stagedPathSeenInAdd != nil && !FileManager.default.fileExists(atPath: stagedPathSeenInAdd!), "unmoved staged attachment must be cleaned up after add completes")
        let deallocAttJSON = #"{"id":"s5","notification":{"operation":"schedule","identifier":"dealloc:att","title":"Photo Cancel","body":"Preview","route":"/photos/2","date":"2035-06-15","time":"14:00","actions":[{"id":"reply","label":"Reply","route":"/photos/2","reply":{"placeholder":"Reply"}}],"attachment":{"mediaType":"image/png","data":""# + validPNGBase64 + #""}}}"#
        var pausedAddAtt: ((Error?) -> Void)?
        var stagedAttPathDealloc: String?
        center.onAdd = { req, finish in
            hookLock.lock()
            stagedAttPathDealloc = req.content.attachments.first?.url.path
            pausedAddAtt = finish
            hookLock.unlock()
        }
        weak var weakAttRunner: GofastrServiceRunner?
        do {
            var attRunner: GofastrServiceRunner? = GofastrServiceRunner(presenter: presenter, openRoute: { _ in false }, nativeServices: true, notificationCoordinator: coordinator)
            weakAttRunner = attRunner
            attRunner!.perform(requestJSON: deallocAttJSON) { _ in }
            pumpUntil {
                hookLock.lock()
                defer { hookLock.unlock() }
                return pausedAddAtt != nil
            }
            attRunner!.cancel()
            attRunner = nil
        }
        check(weakAttRunner == nil, "runner with attachment must deallocate before add finishes")
        hookLock.lock()
        let resumeAddAtt = pausedAddAtt
        let deallocStagedPath = stagedAttPathDealloc
        pausedAddAtt = nil
        hookLock.unlock()
        resumeAddAtt?(nil)
        pumpUntil {
            guard center.hasRemovedPending("gofastr.notification.dealloc:att"), center.hasRemovedDelivered("gofastr.notification.dealloc:att"),
                  !center.hasCategory("gofastr.notification.category.dealloc:att"), let p = deallocStagedPath, !FileManager.default.fileExists(atPath: p) else { return false }
            let raw = (try? String(contentsOf: claimsURL, encoding: .utf8)) ?? ""
            return !raw.contains("dealloc:att")
        }
        let leftoverDealloc = (try? FileManager.default.contentsOfDirectory(atPath: attachmentsDir.path)) ?? []
        check(leftoverDealloc.isEmpty, "dealloc rollback leaked attachment files: \(leftoverDealloc)")
    }
}
`

const iosNotificationSwiftChecks = `
struct NotificationFixtureBundle: Decodable {
    let withActionsAndBadge: MobileServiceRequest
    let badgeZero: MobileServiceRequest
    let plain: MobileServiceRequest
    let withPNGAttachment: MobileServiceRequest
    let withJPEGAttachment: MobileServiceRequest
    let pngBase64: String
    let jpegBase64: String
    let truncatedPNGBase64: String
    let corruptIDATPNGBase64: String
    let bombPNGWidthBase64: String
    let bombPNGHeightBase64: String
    let bombPNGPixelsBase64: String
    let truncatedJPEGBase64: String
    let corruptJPEGBase64: String
    let bombJPEGWidthBase64: String
    let bombJPEGHeightBase64: String
    let oversizedPNGBase64: String
}
final class FakeNotificationCenter: MobileNotificationCenter {
    private let lock = NSLock()
    var authorized = true
    var authError: Error? = nil
    var addError: Error? = nil
    var authStatus: UNAuthorizationStatus = .authorized
    var badgeSetting: UNNotificationSetting = .enabled
    var requestedIncludeBadge: [Bool] = []
    var categories: Set<UNNotificationCategory> = []
    var addedRequests: [UNNotificationRequest] = []
    private var nextAddSeq: UInt64 = 0
    private var pendingEntries: [String: (seq: UInt64, request: UNNotificationRequest)] = [:]
    var pendingRequests: [String: UNNotificationRequest] {
        lock.lock()
        defer { lock.unlock() }
        return pendingEntries.mapValues(\.request)
    }
    var removedPending: [[String]] = []
    var removedDelivered: [[String]] = []
    var onRequestAuthorization: ((Bool, @escaping (Bool, Error?) -> Void) -> Void)? = nil
    var onGetCategories: ((Set<UNNotificationCategory>, @escaping (Set<UNNotificationCategory>) -> Void) -> Void)? = nil
    var onAdd: ((UNNotificationRequest, @escaping (Error?) -> Void) -> Void)? = nil
    func requestAuthorization(includeBadge: Bool, completion: @escaping (Bool, Error?) -> Void) {
        lock.lock()
        requestedIncludeBadge.append(includeBadge)
        let hook = onRequestAuthorization
        let auth = authorized
        let err = authError
        lock.unlock()
        if let hook { hook(includeBadge, completion) } else { completion(auth, err) }
    }
    func getNotificationSettings(completion: @escaping (MobileNotificationSettings) -> Void) {
        lock.lock()
        let settings = MobileNotificationSettings(authorizationStatus: authStatus, badgeSetting: badgeSetting)
        lock.unlock()
        completion(settings)
    }
    func getPendingNotificationRequestIdentifiers(completion: @escaping ([String]) -> Void) {
        lock.lock()
        let ids = Array(pendingEntries.keys)
        lock.unlock()
        completion(ids)
    }
    func getNotificationCategories(completion: @escaping (Set<UNNotificationCategory>) -> Void) {
        lock.lock()
        let snapshot = categories
        let hook = onGetCategories
        lock.unlock()
        if let hook { hook(snapshot, completion) } else { completion(snapshot) }
    }
    func setNotificationCategories(_ categories: Set<UNNotificationCategory>) {
        lock.lock()
        self.categories = categories
        lock.unlock()
    }
    func add(_ request: UNNotificationRequest, completion: @escaping (Error?) -> Void) {
        lock.lock()
        nextAddSeq += 1
        let seq = nextAddSeq
        addedRequests.append(request)
        let hook = onAdd
        let err = addError
        lock.unlock()
        let finish: (Error?) -> Void = { error in
            if error == nil {
                self.lock.lock()
                if let existing = self.pendingEntries[request.identifier], existing.seq > seq {
                } else { self.pendingEntries[request.identifier] = (seq, request) }
                self.lock.unlock()
            }
            completion(error)
        }
        if let hook { hook(request, finish) } else { finish(err) }
    }
    func removePendingNotificationRequests(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedPending.append(identifiers)
        addedRequests.removeAll { identifiers.contains($0.identifier) }
        for id in identifiers {
            pendingEntries.removeValue(forKey: id)
        }
        lock.unlock()
    }
    func removeDeliveredNotifications(withIdentifiers identifiers: [String]) {
        lock.lock()
        removedDelivered.append(identifiers)
        lock.unlock()
    }
}
@main
enum IOSNotificationChecks {
    static func check(_ condition: Bool, _ message: String = "", line: Int = #line) { precondition(condition, "Swift notification check failed at line \(line): \(message)") }
    static func rejects(_ op: () throws -> Void, line: Int = #line) {
        do { try op() } catch { return }
        preconditionFailure("Expected rejection at line \(line)")
    }
    static func awaitMain<T>(_ start: (@escaping (T) -> Void) -> Void) -> T {
        var result: T?
        let done = DispatchSemaphore(value: 0)
        start { value in
            result = value
            done.signal()
        }
        let deadline = Date().addingTimeInterval(5)
        while result == nil && Date() < deadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        precondition(result != nil, "Timed out waiting for async callback on main runloop")
        return result!
    }
    static func main() throws {
        let fixtureURL = URL(fileURLWithPath: CommandLine.arguments[1])
        let workDir = URL(fileURLWithPath: CommandLine.arguments[2])
        let replyOutURL = URL(fileURLWithPath: CommandLine.arguments[3])
        let bundle = try JSONDecoder().decode(NotificationFixtureBundle.self, from: Data(contentsOf: fixtureURL))
        try bundle.withActionsAndBadge.validate()
        try bundle.badgeZero.validate()
        try bundle.plain.validate()
        let storeDir = workDir.appendingPathComponent("claims", isDirectory: true)
        let store = MobileNotificationReplyStore(directory: storeDir)
        let center = FakeNotificationCenter()
        let hostCat = UNNotificationCategory(identifier: "host.other.category", actions: [], intentIdentifiers: [], options: [])
        let siblingCat = UNNotificationCategory(identifier: "gofastr.notification.category.other:1", actions: [], intentIdentifiers: [], options: [])
        center.categories = [hostCat, siblingCat]
        var nextTokenIndex = 0
        let makeCoordinator = {
            MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
                nextTokenIndex += 1
                return "tok-\(nextTokenIndex)"
            })
        }
        let coordinator = makeCoordinator()
        let fixedNow = Date(timeIntervalSince1970: 1_800_000_000) // 2027-01-15
        let utc = TimeZone(secondsFromGMT: 0)!
        let req1 = bundle.withActionsAndBadge.notification!
        let r1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r1.status == "completed" && r1.permission == "granted" && r1.identifier == "messages:42")
        check(center.requestedIncludeBadge == [true], "badgeCount=7 must request badge authorization")
        check(center.addedRequests.count == 1)
        let added1 = center.addedRequests[0]
        check(added1.identifier == "gofastr.notification.messages:42")
        check(added1.content.badge == NSNumber(value: 7), "content.badge must be 7")
        check(added1.content.categoryIdentifier == "gofastr.notification.category.messages:42")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }), "host category lost")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }), "sibling category lost")
        guard let registered = center.categories.first(where: { $0.identifier == "gofastr.notification.category.messages:42" }) else { preconditionFailure("missing registered reminder category") }
        check(registered.actions.count == 2)
        check(!(registered.actions[0] is UNTextInputNotificationAction), "regular action must not be text input")
        check(registered.actions[0].identifier == "gofastr.notification.action.open")
        check(registered.actions[0].title == "Open")
        check(registered.actions[0].options.contains(.foreground))
        guard let textAction = registered.actions[1] as? UNTextInputNotificationAction else { preconditionFailure("reply action must be UNTextInputNotificationAction") }
        check(textAction.identifier == "gofastr.notification.action.reply")
        check(textAction.title == "Reply")
        check(textAction.textInputButtonTitle == "Reply")
        check(textAction.textInputPlaceholder == "Write a reply")
        check(textAction.options.contains(.foreground))
        let deliveryDate1 = Date(timeIntervalSinceReferenceDate: 900_000_000)
        let warmOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: added1.identifier, deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier, userText: "Looks good!", userInfo: added1.content.userInfo, completion: done)
        }
        guard case .handledReply(let warmReply) = warmOutcome else { preconditionFailure("expected handledReply, got \(warmOutcome)") }
        check(warmReply == MobileNotificationReply(identifier: "messages:42", actionId: "reply", route: "/messages/42?from=reply", text: "Looks good!"))
        check(center.removedDelivered.last == ["gofastr.notification.messages:42"])
        let replyWireData = try JSONSerialization.data(withJSONObject: warmReply.wire)
        try replyWireData.write(to: replyOutURL)
        let warmQueue = MobileNotificationReplyQueue()
        var deliveredWarm: [MobileNotificationReply] = []
        warmQueue.enqueue(warmReply)
        warmQueue.flush { deliveredWarm.append($0); return true }
        check(deliveredWarm == [warmReply] && warmQueue.pending.isEmpty)
        let dupOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: added1.identifier, deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier, userText: "Looks good!", userInfo: added1.content.userInfo, completion: done)
        }
        check(dupOutcome == .staleOrDuplicate, "duplicate reply must be ignored")
        let relaunched = makeCoordinator()
        let relaunchDup: MobileNotificationActionOutcome = awaitMain { done in
            relaunched.handleLocalResponse(remote: false, requestIdentifier: added1.identifier, deliveryDate: deliveryDate1,
                actionIdentifier: textAction.identifier, userText: "Looks good!", userInfo: added1.content.userInfo, completion: done)
        }
        check(relaunchDup == .staleOrDuplicate, "relaunch duplicate reply must be ignored")
        let persistedClaims = try String(contentsOf: storeDir.appendingPathComponent("claims.json"), encoding: .utf8)
        check(!persistedClaims.contains("Looks good!"), "reply text leaked to claim store")
        let r2: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r2.status == "completed")
        let added2 = center.addedRequests.last!
        let coldCoordinator = makeCoordinator()
        let coldDate = Date(timeIntervalSinceReferenceDate: 900_000_100)
        let coldOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coldCoordinator.handleLocalResponse(remote: false, requestIdentifier: added2.identifier, deliveryDate: coldDate,
                actionIdentifier: "gofastr.notification.action.reply", userText: "Cold launch ok", userInfo: added2.content.userInfo, completion: done)
        }
        guard case .handledReply(let coldReply) = coldOutcome else { preconditionFailure("expected cold handledReply") }
        let coldQueue = MobileNotificationReplyQueue()
        coldQueue.enqueue(coldReply)
        coldQueue.flush { _ in false }
        check(coldQueue.pending == [coldReply])
        var deliveredCold: [MobileNotificationReply] = []
        coldQueue.flush { deliveredCold.append($0); return true }
        check(deliveredCold == [coldReply] && coldQueue.pending.isEmpty)
        let coldSceneDup: MobileNotificationActionOutcome = awaitMain { done in
            coldCoordinator.handleLocalResponse(remote: false, requestIdentifier: added2.identifier, deliveryDate: coldDate,
                actionIdentifier: "gofastr.notification.action.reply", userText: "Cold launch ok", userInfo: added2.content.userInfo, completion: done)
        }
        check(coldSceneDup == .staleOrDuplicate)
        let r3: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(r3.status == "completed")
        let added3 = center.addedRequests.last!
        let buttonOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: added3.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_200),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: added3.content.userInfo, completion: done)
        }
        check(buttonOutcome == .handledAction(route: "/messages/42"))
        let buttonDup: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: added3.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_200),
                actionIdentifier: "gofastr.notification.action.open", userText: nil, userInfo: added3.content.userInfo, completion: done)
        }
        check(buttonDup == .staleOrDuplicate)
        for badText in ["", "   ", "\u{00a0}", "line1\nline2", "nul\0byte", String(repeating: "a", count: 25), String(repeating: "é", count: 13)] {
            let rBad: MobileServiceResult = awaitMain { done in
                coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
            }
            check(rBad.status == "completed")
            let addedBad = center.addedRequests.last!
            let deliveredBefore = center.removedDelivered.count
            let badDate = Date(timeIntervalSinceReferenceDate: 900_000_300)
            let outcome: MobileNotificationActionOutcome = awaitMain { done in
                coordinator.handleLocalResponse(remote: false, requestIdentifier: addedBad.identifier, deliveryDate: badDate,
                    actionIdentifier: "gofastr.notification.action.reply", userText: badText, userInfo: addedBad.content.userInfo, completion: done)
            }
            check(outcome == .rejectedAfterClaim, "bad text must be rejected after claim")
            check(center.removedDelivered.count == deliveredBefore + 1, "rejected reply must still dismiss delivered notification")
            let afterBad: MobileNotificationActionOutcome = awaitMain { done in
                coordinator.handleLocalResponse(remote: false, requestIdentifier: addedBad.identifier, deliveryDate: badDate,
                    actionIdentifier: "gofastr.notification.action.reply", userText: "Valid later", userInfo: addedBad.content.userInfo, completion: done)
            }
            check(afterBad == .staleOrDuplicate, "consumed rejected delivery must not accept later retry")
        }
        let rOld: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rOld.status == "completed")
        let oldAdded = center.addedRequests.last!
        let rNew: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rNew.status == "completed")
        let newAdded = center.addedRequests.last!
        let deliveredBeforeStale = center.removedDelivered.count
        let staleOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: oldAdded.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_400),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Stale reply", userInfo: oldAdded.content.userInfo, completion: done)
        }
        check(staleOutcome == .staleOrDuplicate, "stale token after reschedule must be rejected")
        check(center.removedDelivered.count == deliveredBeforeStale, "stale reply must not dismiss newer notification")
        let newerOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: newAdded.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_401),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Fresh reply", userInfo: newAdded.content.userInfo, completion: done)
        }
        guard case .handledReply(let fresh) = newerOutcome, fresh.text == "Fresh reply" else { preconditionFailure("newer rescheduled notification must still deliver") }
        var reqNoActions = req1
        reqNoActions.actions = nil
        let rNoActions: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rNoActions.status == "completed")
        check(center.addedRequests.last?.content.categoryIdentifier == "")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }), "reschedule without actions must clear old category")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }))
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }))
        let rCancelTarget: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rCancelTarget.status == "completed")
        let cancelTarget = center.addedRequests.last!
        let _: Void = awaitMain { done in coordinator.cancel("messages:42") { done(()) } }
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }))
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }))
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.other:1" }))
        let afterCancel: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: cancelTarget.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_500),
                actionIdentifier: "gofastr.notification.action.reply", userText: "After cancel", userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(afterCancel == .staleOrDuplicate)
        let remoteOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: true, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: "gofastr.notification.action.reply", userText: "Hi", userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(remoteOutcome == .unhandled)
        let dismissOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: UNNotificationDismissActionIdentifier, userText: nil, userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(dismissOutcome == .unhandled)
        let defaultOutcome: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: cancelTarget.identifier, deliveryDate: fixedNow,
                                            actionIdentifier: UNNotificationDefaultActionIdentifier, userText: nil, userInfo: cancelTarget.content.userInfo, completion: done)
        }
        check(defaultOutcome == .defaultTap)
        let rZero: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.badgeZero.notification!, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rZero.status == "completed" && rZero.message == nil)
        check(center.requestedIncludeBadge.last == true, "badgeCount=0 must request badge authorization")
        check(center.addedRequests.last?.content.badge == NSNumber(value: 0), "badgeCount=0 must set content.badge=0")
        let rPlainUIKit: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.plain.notification!, requestBadgeAuthorization: true, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPlainUIKit.status == "completed" && rPlainUIKit.message == nil)
        check(center.requestedIncludeBadge.last == true, "UIKit plain reminder must request badge authorization")
        check(center.addedRequests.last?.content.badge == nil, "badgeCount=nil must leave content.badge unset")
        let rPlainWebView: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.plain.notification!, requestBadgeAuthorization: false, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPlainWebView.status == "completed" && rPlainWebView.message == nil)
        check(center.requestedIncludeBadge.last == false, "WebView plain reminder must not request badge authorization")
        check(center.addedRequests.last?.content.badge == nil)
        center.badgeSetting = .disabled
        let rBadgeDisabled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(bundle.badgeZero.notification!, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rBadgeDisabled.status == "completed" && rBadgeDisabled.permission == "granted")
        check(rBadgeDisabled.message == "Badge display is disabled in system notification settings.", "disabled badgeSetting must report diagnostic message")
        center.badgeSetting = .enabled
        let baseSchedule = bundle.plain.notification!
        var negBadge = baseSchedule; negBadge.badgeCount = -1
        rejects { try negBadge.validate() }
        var overBadge = baseSchedule; overBadge.badgeCount = 10_000
        rejects { try overBadge.validate() }
        var maxBadge = baseSchedule; maxBadge.badgeCount = 9_999
        try maxBadge.validate()
        var cancelWithBadge = MobileNotificationRequest(operation: "cancel", identifier: "messages:1", title: nil, body: nil, route: nil, date: nil, time: nil, badgeCount: 0)
        rejects { try cancelWithBadge.validate() }
        cancelWithBadge.badgeCount = nil
        cancelWithBadge.actions = [MobileNotificationAction(id: "a", label: "Open", route: "/messages")]
        rejects { try cancelWithBadge.validate() }
        var tooManyActions = baseSchedule
        tooManyActions.actions = (0..<4).map { MobileNotificationAction(id: "a\($0)", label: "Act \($0)", route: "/messages") }
        rejects { try tooManyActions.validate() }
        var dupActions = baseSchedule
        dupActions.actions = [MobileNotificationAction(id: "dup", label: "One", route: "/messages"), MobileNotificationAction(id: "dup", label: "Two", route: "/messages")]
        rejects { try dupActions.validate() }
        var badPlaceholder = baseSchedule
        badPlaceholder.actions = [MobileNotificationAction(id: "r", label: "Reply", route: "/messages", reply: MobileNotificationReplyInput(placeholder: "   "))]
        rejects { try badPlaceholder.validate() }
        var overMaxBytes = baseSchedule
        overMaxBytes.actions = [MobileNotificationAction(id: "r", label: "Reply", route: "/messages", reply: MobileNotificationReplyInput(placeholder: "Reply", maxBytes: 1025))]
        rejects { try overMaxBytes.validate() }
        var repeatingDaily = baseSchedule; repeatingDaily.repeat = "every-24-hours"
        try repeatingDaily.validate()
        var repeatingWeekly = baseSchedule; repeatingWeekly.repeat = "every-7-days"
        try repeatingWeekly.validate()
        var badRepeat = baseSchedule; badRepeat.repeat = "every-minute"
        rejects { try badRepeat.validate() }
        var cancelWithRepeat = MobileNotificationRequest(operation: "cancel", identifier: "messages:1", title: nil, body: nil, route: nil, date: nil, time: nil, repeat: "every-24-hours")
        rejects { try cancelWithRepeat.validate() }
        let cancelMidAdd = MobileNotificationScheduleCancellation()
        var midAddRequest: UNNotificationRequest?
        center.onAdd = { req, finishAdd in
            midAddRequest = req
            cancelMidAdd.cancel()
            finishAdd(nil)
        }
        let rCancelled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(req1, cancellation: cancelMidAdd, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rCancelled.status == "cancelled")
        check(center.pendingRequests["gofastr.notification.messages:42"] == nil, "mid-add cancel must remove pending notification")
        check(!center.categories.contains(where: { $0.identifier == "gofastr.notification.category.messages:42" }))
        let midAddReplay: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: midAddRequest!.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_550),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Should not claim", userInfo: midAddRequest!.content.userInfo, completion: done)
        }
        check(midAddReplay == .staleOrDuplicate, "mid-add cancel must remove active token")
        var reqOverlapA = req1
        reqOverlapA = MobileNotificationRequest(operation: "schedule", identifier: "overlap:1", title: "Overlap A", body: "A",
            route: "/messages/a", date: "2030-05-15", time: "09:30", actions: [MobileNotificationAction(id: "reply_a", label: "Reply A", route: "/messages/a", reply: MobileNotificationReplyInput(placeholder: "Reply A"))]
        )
        let reqOverlapB = MobileNotificationRequest(operation: "schedule", identifier: "overlap:2", title: "Overlap B", body: "B",
            route: "/messages/b", date: "2030-05-15", time: "09:35", actions: [MobileNotificationAction(id: "reply_b", label: "Reply B", route: "/messages/b", reply: MobileNotificationReplyInput(placeholder: "Reply B"))]
        )
        let overlapLock = NSLock()
        var inFlightCategoryReads = 0
        var maxConcurrentCategoryReads = 0
        center.onGetCategories = { snapshot, finishGet in
            overlapLock.lock()
            inFlightCategoryReads += 1
            if inFlightCategoryReads > maxConcurrentCategoryReads { maxConcurrentCategoryReads = inFlightCategoryReads }
            overlapLock.unlock()
            DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 0.03) {
                overlapLock.lock()
                inFlightCategoryReads -= 1
                overlapLock.unlock()
                finishGet(snapshot)
            }
        }
        var overlapResultA: MobileServiceResult?
        var overlapResultB: MobileServiceResult?
        coordinator.schedule(reqOverlapA, now: { fixedNow }, timeZone: utc) { overlapResultA = $0 }
        coordinator.schedule(reqOverlapB, now: { fixedNow }, timeZone: utc) { overlapResultB = $0 }
        let overlapDeadline = Date().addingTimeInterval(5)
        while (overlapResultA == nil || overlapResultB == nil) && Date() < overlapDeadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        center.onGetCategories = nil
        check(overlapResultA?.status == "completed" && overlapResultB?.status == "completed", "overlapping schedules must both complete")
        check(maxConcurrentCategoryReads == 1, "category read-modify-write must be serialized (saw \(maxConcurrentCategoryReads))")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.overlap:1" }), "overlap:1 category clobbered")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.overlap:2" }), "overlap:2 category clobbered")
        check(center.categories.contains(where: { $0.identifier == "host.other.category" }), "host category clobbered")
        check(center.pendingRequests["gofastr.notification.overlap:1"] != nil && center.pendingRequests["gofastr.notification.overlap:2"] != nil)
        let reqFencedOld = MobileNotificationRequest(operation: "schedule", identifier: "fenced:1", title: "Old", body: "Old body", route: "/messages/old", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "old_reply", label: "Old Reply", route: "/messages/old", reply: MobileNotificationReplyInput(placeholder: "Old"))])
        let reqFencedNew = MobileNotificationRequest(operation: "schedule", identifier: "fenced:1", title: "New", body: "New body", route: "/messages/new", date: "2030-05-15", time: "10:30",
            actions: [MobileNotificationAction(id: "new_reply", label: "New Reply", route: "/messages/new", reply: MobileNotificationReplyInput(placeholder: "New"))])
        let fencedCancel = MobileNotificationScheduleCancellation()
        var pausedOldAdd: ((Error?) -> Void)?
        var pausedOldRequest: UNNotificationRequest?
        center.onAdd = { req, finishAdd in
            DispatchQueue.main.async {
                pausedOldRequest = req
                pausedOldAdd = finishAdd
            }
        }
        var settlementOrder: [String] = []
        coordinator.schedule(reqFencedOld, cancellation: fencedCancel, now: { fixedNow }, timeZone: utc) { settlementOrder.append($0.status) }
        let waitOldAdd = Date().addingTimeInterval(5)
        while pausedOldAdd == nil && Date() < waitOldAdd { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
        check(pausedOldAdd != nil, "old schedule must reach center.add")
        fencedCancel.cancel()
        center.onAdd = nil
        let removedPendingBeforeRollback = center.removedPending.count
        let removedDeliveredBeforeRollback = center.removedDelivered.count
        let newFencedResult: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqFencedNew, beginCommit: {
                DispatchQueue.main.async { pausedOldAdd?(nil) }
            }, now: { fixedNow }, timeZone: utc) {
                settlementOrder.append($0.status)
                done($0)
            }
        }
        check(newFencedResult.status == "completed")
        check(settlementOrder == ["cancelled", "completed"], "new schedule must wait for rollback")
        check(center.removedPending.count == removedPendingBeforeRollback + 1, "older cancelled add must be removed once")
        check(center.removedDelivered.count == removedDeliveredBeforeRollback + 1, "older cancelled delivery must be removed once")
        guard let newerFencedRequest = center.pendingRequests["gofastr.notification.fenced:1"] else { preconditionFailure("newer request missing after rollback") }
        check(newerFencedRequest.content.title == "New")
        guard let survivingCat = center.categories.first(where: { $0.identifier == "gofastr.notification.category.fenced:1" }) else { preconditionFailure("late rollback deleted newer category") }
        check(survivingCat.actions.map(\.identifier) == ["gofastr.notification.action.new_reply"], "newer category actions corrupted")
        let staleOldReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: pausedOldRequest!.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_600),
                actionIdentifier: "gofastr.notification.action.old_reply", userText: "Stale old", userInfo: pausedOldRequest!.content.userInfo, completion: done)
        }
        check(staleOldReply == .staleOrDuplicate, "older token must be rejected")
        let freshNewReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: newerFencedRequest.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_601),
                actionIdentifier: "gofastr.notification.action.new_reply", userText: "Fresh survives", userInfo: newerFencedRequest.content.userInfo, completion: done)
        }
        guard case .handledReply(let fencedReply) = freshNewReply, fencedReply.text == "Fresh survives" else { preconditionFailure("newer schedule token must survive older cancelled rollback, got \(freshNewReply)") }
        let reqExistingFail = MobileNotificationRequest(operation: "schedule", identifier: "reschedule:fail", title: "Original", body: "Keep me",
            route: "/messages/keep", date: "2030-05-15", time: "09:30", actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/messages/keep", reply: MobileNotificationReplyInput(placeholder: "Keep"))])
        let rExist1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqExistingFail, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rExist1.status == "completed")
        guard let originalPending = center.pendingRequests["gofastr.notification.reschedule:fail"] else { preconditionFailure("original reminder not pending") }
        let removedPendingBeforeFail = center.removedPending.count
        let removedDeliveredBeforeFail = center.removedDelivered.count
        let reqRescheduleNoActions = MobileNotificationRequest(operation: "schedule", identifier: "reschedule:fail", title: "Replacement", body: "Fails",
            route: "/messages/fail", date: "2030-05-15", time: "11:00", actions: nil)
        let addFailure = NSError(domain: "test.notifications", code: 500, userInfo: [NSLocalizedDescriptionKey: "Simulated add failure"])
        var firstFailedResult: MobileServiceResult?
        let failFirst: (Error?) -> Void = awaitMain { entered in
            center.onAdd = { _, finish in DispatchQueue.main.async { entered(finish) } }
            coordinator.schedule(reqRescheduleNoActions, now: { fixedNow }, timeZone: utc) { firstFailedResult = $0 }
        }
        center.onAdd = nil
        center.addError = addFailure
        let rFailedReschedule: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqRescheduleNoActions, beginCommit: {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { failFirst(addFailure) }
            }, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.addError = nil
        check(firstFailedResult?.status == "failed" && rFailedReschedule.status == "failed", "both reschedules must fail in order")
        check(center.removedPending.count == removedPendingBeforeFail, "failed reschedule must not remove existing pending notification")
        check(center.removedDelivered.count == removedDeliveredBeforeFail, "failed reschedule must not remove existing delivered notification")
        check(center.pendingRequests["gofastr.notification.reschedule:fail"]?.content.title == "Original", "existing pending notification lost on failed reschedule")
        guard let restoredCat = center.categories.first(where: { $0.identifier == "gofastr.notification.category.reschedule:fail" }) else {
            preconditionFailure("original category must be restored after failed reschedule")
        }
        check(restoredCat.actions.map(\.identifier) == ["gofastr.notification.action.reply"])
        let survivingAfterFail: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: originalPending.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_700),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Still active after failed reschedule", userInfo: originalPending.content.userInfo, completion: done)
        }
        guard case .handledReply(let afterFailReply) = survivingAfterFail, afterFailReply.text == "Still active after failed reschedule" else {
            preconditionFailure("original active reply token must survive failed reschedule, got \(survivingAfterFail)")
        }
        let reqExistingPreCancel = MobileNotificationRequest(operation: "schedule", identifier: "reschedule:precancel", title: "Original PreCancel", body: "Keep me",
            route: "/messages/keep2", date: "2030-05-15", time: "09:30",
            actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/messages/keep2", reply: MobileNotificationReplyInput(placeholder: "Keep"))])
        let rPreExist: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqExistingPreCancel, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rPreExist.status == "completed")
        guard let originalPrePending = center.pendingRequests["gofastr.notification.reschedule:precancel"] else { preconditionFailure("original precancel reminder not pending") }
        let preCancelHandle = MobileNotificationScheduleCancellation()
        let addedCountBeforePreCancel = center.addedRequests.count
        let removedPendingBeforePreCancel = center.removedPending.count
        let removedDeliveredBeforePreCancel = center.removedDelivered.count
        center.onGetCategories = { snapshot, finishGet in
            preCancelHandle.cancel()
            finishGet(snapshot)
        }
        let reqPreCancelReplacement = MobileNotificationRequest(operation: "schedule", identifier: "reschedule:precancel", title: "Cancelled Replacement", body: "Should not commit",
            route: "/messages/cancel", date: "2030-05-15", time: "12:00", actions: nil)
        let rPreCancelled: MobileServiceResult = awaitMain { done in
            coordinator.schedule(reqPreCancelReplacement, cancellation: preCancelHandle, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onGetCategories = nil
        check(rPreCancelled.status == "cancelled")
        check(center.addedRequests.count == addedCountBeforePreCancel, "pre-add-cancelled reschedule must never call center.add")
        check(center.removedPending.count == removedPendingBeforePreCancel, "pre-add-cancelled reschedule must not remove pending notification")
        check(center.removedDelivered.count == removedDeliveredBeforePreCancel, "pre-add-cancelled reschedule must not remove delivered notification")
        check(center.pendingRequests["gofastr.notification.reschedule:precancel"]?.content.title == "Original PreCancel")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.reschedule:precancel" }), "pre-add cancel must preserve original category")
        let survivingAfterPreCancel: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: originalPrePending.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_750),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Still active after pre-add cancel", userInfo: originalPrePending.content.userInfo, completion: done)
        }
        guard case .handledReply(let afterPreCancelReply) = survivingAfterPreCancel, afterPreCancelReply.text == "Still active after pre-add cancel" else {
            preconditionFailure("original active reply token must survive pre-add cancel, got \(survivingAfterPreCancel)")
        }
        let corruptDir = workDir.appendingPathComponent("corrupt-claims", isDirectory: true)
        try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
        try Data("not-json".utf8).write(to: corruptDir.appendingPathComponent("claims.json"))
        let corruptCoordinator = MobileNotificationCoordinator(center: center, store: MobileNotificationReplyStore(directory: corruptDir))
        let corruptOutcome: MobileNotificationActionOutcome = awaitMain { done in
            corruptCoordinator.handleLocalResponse(remote: false, requestIdentifier: newAdded.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_999),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Should fail closed", userInfo: newAdded.content.userInfo, completion: done)
        }
        check(corruptOutcome == .rejectedAfterClaim, "corrupt store must fail closed")
        let boundedQueue = MobileNotificationReplyQueue()
        for i in 0..<(MobileNotificationBounds.maxPendingReplies + 5) {
            boundedQueue.enqueue(MobileNotificationReply(identifier: "messages:\(i)", actionId: "reply", route: "/messages", text: "msg \(i)"))
        }
        check(boundedQueue.pending.count == MobileNotificationBounds.maxPendingReplies)
        check(boundedQueue.pending.first?.identifier == "messages:5")
        check(boundedQueue.pending.last?.identifier == "messages:\(MobileNotificationBounds.maxPendingReplies + 4)")
        let fullCaps: [String: String] = ["navigation/v1": "available", "editor/v1": "available", "lifecycle/v1": "available",
            "notifications/v1": "available", "notification-actions/v1": "available", "clipboard/v1": "available"]
        let fullOps: [String: [String]] = ["notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"], "clipboard/v1": ["write", "read-image", "write-image"]]
        var dropAttachment = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropAttachment.downgradeForErrorMessage(#"nativeui: invalid operation "attachment" for capability "notifications/v1""#))
        check(dropAttachment.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "badge-count"])
        check(dropAttachment.capabilities["notification-actions/v1"] == "available")
        var dropInline = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropInline.downgradeForErrorMessage(#"nativeui: invalid operation "inline-reply" for capability "notifications/v1""#))
        check(dropInline.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count", "attachment"])
        check(dropInline.capabilities["notification-actions/v1"] == "available")
        var dropBadge = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropBadge.downgradeForErrorMessage(#"nativeui: invalid operation "badge-count" for capability "notifications/v1""#))
        check(dropBadge.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "attachment"])
        var dropNotifOps = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == ["status", "schedule", "cancel", "inline-reply", "badge-count"])
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == ["status", "schedule", "cancel"])
        check(dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#))
        check(dropNotifOps.operations["notifications/v1"] == nil)
        check(dropNotifOps.capabilities["notifications/v1"] == "available")
        check(!dropNotifOps.downgradeForErrorMessage(#"nativeui: invalid operation for capability "notifications/v1""#), "must terminate")
        var dropActionsCap = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(dropActionsCap.downgradeForErrorMessage(#"nativeui: invalid capability "notification-actions/v1""#))
        check(dropActionsCap.capabilities["notification-actions/v1"] == nil)
        check(dropActionsCap.capabilities["notifications/v1"] == "available")
        check(dropActionsCap.operations["notifications/v1"] == ["status", "schedule", "cancel", "badge-count", "attachment"])
        var veryOld = MobileHelloNegotiation(capabilities: fullCaps, operations: fullOps)
        check(veryOld.downgrade(commandError: "nativeui: invalid command"))
        check(veryOld.operations.isEmpty)
        check(veryOld.capabilities["notification-actions/v1"] == nil)
        check(veryOld.capabilities["notifications/v1"] == "available")
        check(!veryOld.downgrade(commandError: "nativeui: invalid command"))
        try bundle.withPNGAttachment.validate()
        try bundle.withJPEGAttachment.validate()
        let pngReq = bundle.withPNGAttachment.notification!
        let jpegReq = bundle.withJPEGAttachment.notification!
        let pngBytes = Data(base64Encoded: bundle.pngBase64)!
        let jpegBytes = Data(base64Encoded: bundle.jpegBase64)!
        let attachDir = storeDir.appendingPathComponent("attachments", isDirectory: true)
        let systemMovedDir = workDir.appendingPathComponent("system-moved", isDirectory: true)
        try FileManager.default.createDirectory(at: systemMovedDir, withIntermediateDirectories: true)
        var pngStagedURL1: URL?
        center.onAdd = { req, finish in
            check(req.content.attachments.count == 1, "PNG schedule must attach 1 UNNotificationAttachment")
            let att = req.content.attachments[0]
            check(att.identifier == MobileNotificationBounds.attachmentIdentifier)
            check(att.type == UTType.png.identifier, "expected public.png, got \(att.type)")
            let url = att.url
            pngStagedURL1 = url
            check(url.lastPathComponent.hasSuffix(".png"))
            check(url.lastPathComponent.split(separator: "-", maxSplits: 1).first?.count == 16, "filename must start with 16-hex hash prefix")
            let dirAttrs = try! FileManager.default.attributesOfItem(atPath: attachDir.path)
            let dirMode = (dirAttrs[.posixPermissions] as! NSNumber).uint16Value & 0o777
            check(dirMode == 0o700, "staging directory mode must be 0700, got \(String(dirMode, radix: 8))")
            let dirValues = try! attachDir.resourceValues(forKeys: [.isExcludedFromBackupKey])
            check(dirValues.isExcludedFromBackup == true, "staging directory must be excluded from backup")
            let fileAttrs = try! FileManager.default.attributesOfItem(atPath: url.path)
            let fileMode = (fileAttrs[.posixPermissions] as! NSNumber).uint16Value & 0o777
            check(fileMode == 0o600, "staged file mode must be 0600, got \(String(fileMode, radix: 8))")
            check((try? Data(contentsOf: url)) == pngBytes, "staged PNG bytes mismatch")
            let moved = systemMovedDir.appendingPathComponent(url.lastPathComponent)
            try! FileManager.default.moveItem(at: url, to: moved)
            finish(nil)
        }
        let rPNG1: MobileServiceResult = awaitMain { done in
            coordinator.schedule(pngReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rPNG1.status == "completed" && rPNG1.identifier == "photos:1")
        check(pngStagedURL1 != nil && !FileManager.default.fileExists(atPath: pngStagedURL1!.path))
        var pngStagedURL2: URL?
        center.onAdd = { req, finish in
            let url = req.content.attachments[0].url
            pngStagedURL2 = url
            check(url.lastPathComponent != pngStagedURL1?.lastPathComponent, "reschedule must use unique filename")
            finish(nil)
        }
        let rPNG2: MobileServiceResult = awaitMain { done in
            coordinator.schedule(pngReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rPNG2.status == "completed")
        check(pngStagedURL2 != nil && !FileManager.default.fileExists(atPath: pngStagedURL2!.path), "unmoved staged PNG must be removed after add")
        var jpegStagedURL: URL?
        center.onAdd = { req, finish in
            check(req.content.attachments.count == 1)
            let att = req.content.attachments[0]
            check(att.type == UTType.jpeg.identifier, "expected public.jpeg, got \(att.type)")
            jpegStagedURL = att.url
            check(att.url.lastPathComponent.hasSuffix(".jpg"))
            check((try? Data(contentsOf: att.url)) == jpegBytes, "staged JPEG bytes mismatch")
            finish(nil)
        }
        let rJPEG: MobileServiceResult = awaitMain { done in
            coordinator.schedule(jpegReq, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rJPEG.status == "completed" && rJPEG.identifier == "photos:2")
        check(jpegStagedURL != nil && !FileManager.default.fileExists(atPath: jpegStagedURL!.path))
        let claimsWithAlt = try String(contentsOf: storeDir.appendingPathComponent("claims.json"), encoding: .utf8)
        check(!claimsWithAlt.contains("Private receipt thumbnail"), "attachment altText leaked to claim store")
        let invalidAttachments: [(String, MobileNotificationAttachment)] = [("empty mediaType", MobileNotificationAttachment(mediaType: "", data: bundle.pngBase64)),
            ("gif mediaType", MobileNotificationAttachment(mediaType: "image/gif", data: bundle.pngBase64)), ("webp mediaType", MobileNotificationAttachment(mediaType: "image/webp", data: bundle.pngBase64)),
            ("uppercase mediaType", MobileNotificationAttachment(mediaType: "IMAGE/PNG", data: bundle.pngBase64)), ("png as jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.pngBase64)),
            ("jpeg as png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.jpegBase64)), ("empty base64", MobileNotificationAttachment(mediaType: "image/png", data: "")),
            ("invalid base64 chars", MobileNotificationAttachment(mediaType: "image/png", data: "not!valid!base64")),
            ("whitespace in base64", MobileNotificationAttachment(mediaType: "image/png", data: "\n" + bundle.pngBase64)),
            ("non-canonical trailing base64", MobileNotificationAttachment(mediaType: "image/png", data: "AQ==".replacingOccurrences(of: "Q", with: "R"))),
            ("oversized >1MiB", MobileNotificationAttachment(mediaType: "image/png", data: bundle.oversizedPNGBase64)),
            ("plain text as png", MobileNotificationAttachment(mediaType: "image/png", data: Data("not an image".utf8).base64EncodedString())),
            ("plain text as jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: Data("not an image".utf8).base64EncodedString())),
            ("truncated png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.truncatedPNGBase64)),
            ("corrupt IDAT png", MobileNotificationAttachment(mediaType: "image/png", data: bundle.corruptIDATPNGBase64)),
            ("bomb png width", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGWidthBase64)),
            ("bomb png height", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGHeightBase64)),
            ("bomb png 4096x4096", MobileNotificationAttachment(mediaType: "image/png", data: bundle.bombPNGPixelsBase64)),
            ("truncated jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.truncatedJPEGBase64)),
            ("corrupt jpeg", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.corruptJPEGBase64)),
            ("bomb jpeg width", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.bombJPEGWidthBase64)),
            ("bomb jpeg height", MobileNotificationAttachment(mediaType: "image/jpeg", data: bundle.bombJPEGHeightBase64)),
            ("whitespace altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "   ")),
            ("nbsp altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "\u{00a0}")),
            ("newline altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "line1\nline2")),
            ("nul altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: "bad\0alt")),
            ("oversized altText", MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64, altText: String(repeating: "a", count: 201)))]
        for (label, badAtt) in invalidAttachments {
            var badReq = baseSchedule
            badReq.attachment = badAtt
            do {
                try badReq.validate()
                preconditionFailure("Expected rejection for invalid attachment: \(label)")
            } catch {}
        }
        for nonScheduleOp in ["cancel", "status"] {
            let nonSched = MobileNotificationRequest(operation: nonScheduleOp, identifier: "photos:1",
                title: nil, body: nil, route: nil, date: nil, time: nil, attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64))
            rejects { try nonSched.validate() }
        }
        let existingAttReminder = MobileNotificationRequest(operation: "schedule", identifier: "att:preserve", title: "Original Attached", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30", actions: [MobileNotificationAction(id: "reply", label: "Reply", route: "/photos/keep", reply: MobileNotificationReplyInput(placeholder: "Keep"))],
            attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.pngBase64))
        let rOrigAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(existingAttReminder, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rOrigAtt.status == "completed")
        let origAttPending = center.pendingRequests["gofastr.notification.att:preserve"]!
        let authCountBeforeInvalid = center.requestedIncludeBadge.count
        let invalidReschedule = MobileNotificationRequest(operation: "schedule", identifier: "att:preserve", title: "Broken Replacement", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30", actions: existingAttReminder.actions, attachment: MobileNotificationAttachment(mediaType: "image/png", data: bundle.truncatedPNGBase64))
        let rInvalidAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(invalidReschedule, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rInvalidAtt.status == "failed")
        check(center.requestedIncludeBadge.count == authCountBeforeInvalid, "invalid attachment must fail before requesting authorization")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        var failedFactoryStagedURL: URL?
        let failingFactoryCoordinator = MobileNotificationCoordinator(center: center, store: store, tokenFactory: {
                nextTokenIndex += 1
                return "tok-\(nextTokenIndex)"
            }, attachmentFactory: { _, url, _ in
                failedFactoryStagedURL = url
                check(FileManager.default.fileExists(atPath: url.path), "staged file must exist when attachmentFactory is invoked")
                throw NSError(domain: "test.attachment", code: 42, userInfo: [NSLocalizedDescriptionKey: "Simulated attachment init failure"])
            })
        let replacementNoActions = MobileNotificationRequest(operation: "schedule", identifier: "att:preserve", title: "Factory Fail Replacement", body: "Keep",
            route: "/photos/keep", date: "2030-05-15", time: "09:30", actions: nil, attachment: existingAttReminder.attachment)
        let rFactoryFail: MobileServiceResult = awaitMain { done in
            failingFactoryCoordinator.schedule(replacementNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        check(rFactoryFail.status == "failed")
        check(failedFactoryStagedURL != nil && !FileManager.default.fileExists(atPath: failedFactoryStagedURL!.path), "staged file must be deleted on attachment init failure")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.att:preserve" }))
        var addFailStagedURL: URL?
        center.onAdd = { req, finish in
            addFailStagedURL = req.content.attachments.first?.url
            check(addFailStagedURL != nil && FileManager.default.fileExists(atPath: addFailStagedURL!.path))
            finish(NSError(domain: "test.notifications", code: 503, userInfo: [NSLocalizedDescriptionKey: "Simulated add error"]))
        }
        let rAddFailAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(replacementNoActions, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onAdd = nil
        check(rAddFailAtt.status == "failed")
        check(addFailStagedURL != nil && !FileManager.default.fileExists(atPath: addFailStagedURL!.path), "staged file must be deleted on add failure")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        check(center.categories.contains(where: { $0.identifier == "gofastr.notification.category.att:preserve" }))
        let preCancelAtt = MobileNotificationScheduleCancellation()
        center.onGetCategories = { snapshot, finish in
            preCancelAtt.cancel()
            finish(snapshot)
        }
        let rPreCancelAtt: MobileServiceResult = awaitMain { done in
            coordinator.schedule(replacementNoActions, cancellation: preCancelAtt, now: { fixedNow }, timeZone: utc, completion: done)
        }
        center.onGetCategories = nil
        check(rPreCancelAtt.status == "cancelled")
        check(((try? FileManager.default.contentsOfDirectory(atPath: attachDir.path)) ?? []).isEmpty, "pre-add cancel leaked attachment files")
        check(center.pendingRequests["gofastr.notification.att:preserve"]?.content.title == "Original Attached")
        let survivingAttReply: MobileNotificationActionOutcome = awaitMain { done in
            coordinator.handleLocalResponse(remote: false, requestIdentifier: origAttPending.identifier, deliveryDate: Date(timeIntervalSinceReferenceDate: 900_000_850),
                actionIdentifier: "gofastr.notification.action.reply", userText: "Original survives all attachment failures", userInfo: origAttPending.content.userInfo, completion: done)
        }
        guard case .handledReply(let attReply) = survivingAttReply, attReply.text == "Original survives all attachment failures" else {
            preconditionFailure("original active token must survive attachment failures/cancels, got \(survivingAttReply)")
        }
        let orphanTmp = attachDir.appendingPathComponent(".tmp-crash-leftover")
        let orphanPNG = attachDir.appendingPathComponent("0123456789abcdef-orphan.png")
        let orphanJPG = attachDir.appendingPathComponent("fedcba9876543210-orphan.jpg")
        try Data("partial".utf8).write(to: orphanTmp)
        try pngBytes.write(to: orphanPNG)
        try jpegBytes.write(to: orphanJPG)
        check(FileManager.default.fileExists(atPath: orphanTmp.path))
        let startupSweepCoordinator = makeCoordinator()
        let _: Void = awaitMain { done in startupSweepCoordinator.sweepOrphanedAttachments { done(()) } }
        check(!FileManager.default.fileExists(atPath: orphanTmp.path), "orphan .tmp-* not swept")
        check(!FileManager.default.fileExists(atPath: orphanPNG.path), "orphan .png not swept")
        check(!FileManager.default.fileExists(atPath: orphanJPG.path), "orphan .jpg not swept")
        check(FileManager.default.fileExists(atPath: storeDir.appendingPathComponent("claims.json").path), "orphan sweep must not touch claims.json")
    }
}
`

const pushInboxChecks = `
import Foundation
@main struct PushInboxChecks {
    static func check(_ condition: Bool, line: Int = #line) { precondition(condition, "Swift push inbox check failed at line \(line)") }
    static func rejects(_ operation: () throws -> Void, line: Int = #line) {
        do { try operation() } catch { return }
        preconditionFailure("Expected a failure at line \(line)")
    }
    static func observation(_ callback: MobileNotificationObservation.Callback, request: String = "private-system-id", time: Double = 1, route: String = "/notes/one?from=push", remote: Bool = true,
                            enabled: Bool = true, title: String = "Alert 🚀", body: String = "First line\nSecond line") -> MobileNotificationObservation {
        MobileNotificationObservation(callback, remote: remote, pushEnabled: enabled, requestIdentifier: request, date: Date(timeIntervalSinceReferenceDate: time), title: title, body: body, userInfo: [
                "gofastr.route": route, "secret": "private-custom-value", "gofastr.data": ["private": "nested-secret"], "aps": ["alert": ["subtitle": "private-subtitle"], "badge": 9], "token": "private-token"])
    }
    static func main() throws {
        let directory = URL(fileURLWithPath: CommandLine.arguments[1]).appendingPathComponent("inbox")
        let inbox = MobilePushInbox(directory: directory)
        let next = MobilePushRequest(operation: "next")
        check(try inbox.perform(next) == nil)
        let foreground = observation(.foreground)
        check(foreground.presentsInForeground && foreground.tapRoute == nil)
        let first = foreground.inboxMessage!
        try inbox.append(first)
        check(try inbox.perform(next) == first)
        check(try MobilePushInbox(directory: directory).perform(next) == first)
        check(first.title == "Alert 🚀" && first.body == "First line\nSecond line")
        let state = MobilePushState(permission: "authorized", registered: true, message: first)
        try next.accept(state)
        rejects { try MobilePushRequest(operation: "status").accept(state) }
        rejects { try next.accept(MobilePushState(permission: "authorized", registered: true, token: "aabb")) }
        rejects { try MobilePushRequest(operation: "next", identifier: first.identifier).validate() }
        let result = MobileServiceResult(status: "completed", push: state).json
        let persisted = try String(contentsOf: directory.appendingPathComponent("inbox.json"), encoding: .utf8)
        for value in [result, persisted] {
            for privateField in ["private-system-id", "private-custom-value", "nested-secret", "private-subtitle", "private-token", "gofastr.data", "aps", "badge"] {
                check(!value.contains("\"" + privateField + "\""))
            }
        }
        try Data(result.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        let warmTap = observation(.defaultTap, title: "Updated presentation")
        check(warmTap.tapRoute == first.route && !warmTap.presentsInForeground)
        check(warmTap.inboxMessage!.identifier == first.identifier)
        try inbox.append(warmTap.inboxMessage!)
        check(try inbox.perform(next) == first)
        let acknowledge = MobilePushRequest(operation: "acknowledge", identifier: first.identifier)
        _ = try inbox.perform(acknowledge)
        _ = try inbox.perform(acknowledge)
        try MobilePushInbox(directory: directory).append(warmTap.inboxMessage!)
        check(try inbox.perform(next) == nil)
        rejects { _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: "../private")) }
        let reopenedInbox = MobilePushInbox(directory: directory)
        let warmRoutes = MobileNotificationRouteQueue()
        warmRoutes.enqueue(warmTap.tapRoute!, remoteIdentifier: warmTap.inboxMessage!.identifier)
        warmRoutes.flush { _ in false }
        check(warmRoutes.pending == first.route)
        var opened: [String] = []
        warmRoutes.flush { opened.append($0); return true }
        check(warmRoutes.pending == nil && opened == [first.route!])
        let coldTap = observation(.defaultTap, time: 2, route: "/notes/cold")
        check(coldTap.inboxMessage!.identifier != first.identifier)
        let coldRoutes = MobileNotificationRouteQueue()
        for _ in 0..<2 {
            try reopenedInbox.append(coldTap.inboxMessage!)
            coldRoutes.enqueue(coldTap.tapRoute!, remoteIdentifier: coldTap.inboxMessage!.identifier)
            coldRoutes.flush(nil)
        }
        check(try reopenedInbox.perform(next) == coldTap.inboxMessage)
        coldRoutes.flush { opened.append($0); return true }
        coldRoutes.enqueue(coldTap.tapRoute!, remoteIdentifier: coldTap.inboxMessage!.identifier)
        coldRoutes.flush { opened.append($0); return true }
        check(opened == [first.route!, "/notes/cold"] && coldRoutes.pending == nil)
        _ = try reopenedInbox.perform(MobilePushRequest(operation: "acknowledge", identifier: coldTap.inboxMessage!.identifier))
        check(try reopenedInbox.perform(next) == nil)
        let reminder = observation(.foreground, request: "gofastr.notification.reminder", remote: false)
        check(reminder.inboxMessage == nil && reminder.presentsInForeground)
        check(observation(.defaultTap, remote: false).inboxMessage == nil)
        check(observation(.foreground, enabled: false).inboxMessage == nil)
        let invalid = observation(.defaultTap, route: "https://example.com/private")
        check(invalid.tapRoute == nil && invalid.inboxMessage?.route == nil && invalid.inboxMessage?.title == "Alert 🚀")
        check(!observation(.foreground, route: "").presentsInForeground)
        check(!observation(.foreground, request: "gofastr.notification.x", route: "").presentsInForeground)
        let malformed = observation(.foreground, route: "", title: "Control\ncharacter", body: "nul\0byte")
        check(malformed.inboxMessage == nil)
        let oversized = observation(.foreground, title: String(repeating: "é", count: 101), body: String(repeating: "🚀", count: 1025))
        check(oversized.inboxMessage?.title == nil && oversized.inboxMessage?.body == nil && oversized.inboxMessage?.route == first.route)
        let overflow = (0...MobilePushInbox.capacity).map { observation(.foreground, time: Double($0 + 10)).inboxMessage! }
        for message in overflow { try inbox.append(message) }
        try inbox.append(overflow[0]) // A duplicate of an evicted notification stays evicted.
        _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: String(repeating: "f", count: 32)))
        for expected in overflow.dropFirst() {
            check(try inbox.perform(next) == expected)
            _ = try inbox.perform(MobilePushRequest(operation: "acknowledge", identifier: expected.identifier))
        }
        check(try inbox.perform(next) == nil)
        for offset in 0...MobilePushInbox.recentCapacity {
            let message = observation(.foreground, time: Double(offset + 100)).inboxMessage!
            try inbox.append(message)
            try inbox.acknowledge(message.identifier)
        }
        try inbox.append(first) // The bounded deduplication window has moved on.
        check(try inbox.perform(next) == first)
        let file = directory.appendingPathComponent("inbox.json")
        let valid = try Data(contentsOf: file)
        let corrupt = Data("invalid snapshot".utf8)
        try corrupt.write(to: file)
        rejects { _ = try inbox.perform(next) }
        rejects { _ = try inbox.perform(acknowledge) }
        rejects { try inbox.append(coldTap.inboxMessage!) }
        check(try Data(contentsOf: file) == corrupt)
        try valid.write(to: file)
        check(try inbox.perform(next) == first)
        let blocked = directory.appendingPathComponent("blocked")
        try Data().write(to: blocked)
        let blockedInbox = MobilePushInbox(directory: blocked)
        rejects { try blockedInbox.append(first) }
        try FileManager.default.removeItem(at: blocked)
        try blockedInbox.append(first)
        check(try blockedInbox.perform(next) == first)
    }
}
`

const clipboardFilesChecks = `
struct ClipboardFilesFixtureInput: Decodable {
    let readRequest: MobileServiceRequest
    let batchWrite: MobileServiceRequest
    let extraWrite: MobileServiceRequest
    let quotedWrite: MobileServiceRequest
    let customWrite: MobileServiceRequest
    let rtfWrite: MobileServiceRequest
    let exactMaxWrite: MobileServiceRequest
    let oversizedSingle: String
    let halfMax: String
    let halfMaxPlusOne: String
    let pngBase64: String
}
final class MultiItemMockPasteboard: MobilePasteboard {
    var pasteboardItems: [[String: Data]] = []
    var suggestedNames: [Int: String] = [:]
    var denyRead = false
    var itemCountCalls = 0
    var itemTypesCalls = 0
    var suggestedNameCalls = 0
    var itemDataReadCalls = 0
    var setItemsCalls = 0
    var setStringCalls = 0
    func hasType(_ type: String) -> Bool { pasteboardItems.first?[type] != nil }
    func data(forPasteboardType type: String) -> Data? {
        if denyRead { return nil }
        return pasteboardItems.first?[type]
    }
    func setData(_ data: Data, forPasteboardType type: String) {
        pasteboardItems = [[type: data]]
        suggestedNames = [:]
    }
    func setString(_ text: String) {
        setStringCalls += 1
        suggestedNames = [:]
        if text.isEmpty { pasteboardItems = [] } else { pasteboardItems = [["public.utf8-plain-text": Data(text.utf8)]] }
    }
    var itemCount: Int {
        itemCountCalls += 1
        return pasteboardItems.count
    }
    func itemTypes(at index: Int) -> [String] {
        itemTypesCalls += 1
        guard index >= 0, index < pasteboardItems.count else { return [] }
        return Array(pasteboardItems[index].keys)
    }
    func itemSuggestedNames() -> [String?] {
        suggestedNameCalls += 1
        return (0..<pasteboardItems.count).map { suggestedNames[$0] }
    }
    func data(forPasteboardType type: String, at index: Int) -> Data? {
        itemDataReadCalls += 1
        if denyRead { return nil }
        guard index >= 0, index < pasteboardItems.count else { return nil }
        return pasteboardItems[index][type]
    }
    func setItems(_ items: [[String: Data]]) {
        setItemsCalls += 1
        pasteboardItems = items
        suggestedNames = [:]
    }
    func resetCounts() {
        itemCountCalls = 0
        itemTypesCalls = 0
        suggestedNameCalls = 0
        itemDataReadCalls = 0
        setItemsCalls = 0
        setStringCalls = 0
    }
}
@main
enum ClipboardFilesChecks {
    static func main() throws {
        let fixture = try JSONDecoder().decode(ClipboardFilesFixtureInput.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixture.readRequest.validate()
        try fixture.batchWrite.validate()
        try fixture.extraWrite.validate()
        try fixture.quotedWrite.validate()
        try fixture.customWrite.validate()
        try fixture.rtfWrite.validate()
        try fixture.exactMaxWrite.validate()
        let pngBytes = Data(base64Encoded: fixture.pngBase64)!
        let baseCaps = ["navigation/v1": "available", "editor/v1": "available", "clipboard/v1": "available", "lifecycle/v1": "available", "notifications/v1": "available", "passkeys/v1": "available", ]
        let baseOps: [String: [String]] = ["clipboard/v1": ["write", "read-image", "write-image", "read-files", "write-files"],
            "notifications/v1": ["status", "schedule", "cancel", "inline-reply", "badge-count", "attachment"], "passkeys/v1": ["create", "sign-in"], "network/v1": ["status"], ]
        let initial = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        let dropReadOnly = initial.retry(protocolError: #"nativeui: invalid operation "read-files" for capability "clipboard/v1""#)
        precondition(dropReadOnly?.operations["clipboard/v1"] == ["write", "read-image", "write-image", "write-files"])
        precondition(dropReadOnly?.operations["notifications/v1"] == baseOps["notifications/v1"])
        precondition(dropReadOnly?.operations["passkeys/v1"] == ["create", "sign-in"])
        let dropWriteOnly = initial.retry(protocolError: #"nativeui: invalid operation "write-files" for capability "clipboard/v1""#)
        precondition(dropWriteOnly?.operations["clipboard/v1"] == ["write", "read-image", "write-image", "read-files"])
        let stage1 = initial.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(stage1?.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        let stage2 = stage1!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(stage2?.operations["clipboard/v1"] == ["write"])
        precondition(stage2!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#) == nil)
        let chained = initial
            .retry(protocolError: #"nativeui: invalid capability "passkeys/v1""#)!
            .retry(protocolError: #"nativeui: invalid capability "lifecycle/v1""#)!
            .retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)!
        precondition(chained.capabilities["passkeys/v1"] == nil)
        precondition(chained.capabilities["lifecycle/v1"] == nil)
        precondition(chained.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        precondition(chained.operations["network/v1"] == ["status"])
        let legacyTransport = initial.retry(transportError: "nativeui: invalid command")
        precondition(legacyTransport != nil && legacyTransport?.helloPayload()["operations"] == nil)
        let pasteboard = MultiItemMockPasteboard()
        var foreground = true
        let adapter = MobileClipboardAdapter(pasteboard: pasteboard, isForeground: { foreground })
        let batchWriteRes = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(batchWriteRes.status == "completed" && batchWriteRes.clipboard == nil && batchWriteRes.wire["clipboard"] == nil)
        precondition(pasteboard.setItemsCalls == 1 && pasteboard.pasteboardItems.count == 4)
        precondition(pasteboard.pasteboardItems[0]["public.utf8-plain-text"] != nil)
        precondition(pasteboard.pasteboardItems[1]["com.adobe.pdf"] != nil)
        precondition(pasteboard.pasteboardItems[2]["public.png"] != nil)
        precondition(pasteboard.pasteboardItems[3]["public.json"] != nil)
        for item in pasteboard.pasteboardItems {
            precondition(item["public.file-url"] == nil, "write-files must never write file URLs")
        }
        try Data(batchWriteRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        pasteboard.resetCounts()
        let batchReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(batchReadRes.status == "completed" && batchReadRes.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0, "explicit filename metadata must not access itemProviders")
        try Data(batchReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))
        let extraWriteRes = adapter.perform(fixture.extraWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 4)
        precondition(pasteboard.pasteboardItems[0]["public.comma-separated-values-text"] != nil)
        precondition(pasteboard.pasteboardItems[1]["public.jpeg"] != nil)
        precondition(pasteboard.pasteboardItems[2]["public.data"] != nil)
        precondition(pasteboard.pasteboardItems[3]["public.data"] != nil, "unregistered MIME type must fall back to public.data")
        precondition(pasteboard.pasteboardItems[3][MobileClipboardFiles.mediaTypeIdentifier] == Data("application/vnd.example+json".utf8))
        precondition(!pasteboard.pasteboardItems[3].keys.contains(where: { $0.hasPrefix("dyn.") }), "write-files must not emit dynamic UTIs")
        pasteboard.resetCounts()
        let extraReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(extraReadRes.status == "completed" && extraReadRes.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(extraReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[4]))
        let quotedWriteRes = adapter.perform(fixture.quotedWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedWriteRes.status == "completed")
        pasteboard.resetCounts()
        let quotedReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(quotedReadRes.status == "completed" && quotedReadRes.clipboard?.files?.first?.mediaType == "text/plain")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(quotedReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[5]))
        let customWriteRes = adapter.perform(fixture.customWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(customWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 1)
        precondition(pasteboard.pasteboardItems[0]["public.data"] == Data("custom-gofastr-bytes".utf8))
        precondition(pasteboard.pasteboardItems[0][MobileClipboardFiles.mediaTypeIdentifier] == Data("application/x-custom-gofastr".utf8))
        precondition(pasteboard.pasteboardItems[0][MobileClipboardFiles.filenameTypeIdentifier] == Data("payload.gofastr".utf8))
        precondition(!pasteboard.pasteboardItems[0].keys.contains(where: { $0.hasPrefix("dyn.") }), "custom MIME must not write dynamic UTI")
        pasteboard.resetCounts()
        let customReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(customReadRes.status == "completed" && customReadRes.clipboard?.files?.count == 1)
        precondition(customReadRes.clipboard?.files?.first?.mediaType == "application/x-custom-gofastr")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(customReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[6]))
        let rtfWriteRes = adapter.perform(fixture.rtfWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfWriteRes.status == "completed" && pasteboard.pasteboardItems.count == 1)
        precondition(pasteboard.pasteboardItems[0]["public.rtf"] == Data("{\\rtf1 doc}".utf8))
        precondition(pasteboard.pasteboardItems[0]["com.apple.rtfd"] == nil, "write-files must not emit com.apple.rtfd")
        precondition(MobileClipboardFiles.isForbiddenTypeIdentifier("com.apple.rtfd"), "standalone com.apple.rtfd remains a forbidden package")
        for flatTextType in ["public.utf8-plain-text", "public.plain-text", "public.text", "public.utf16-plain-text", "public.utf16-external-plain-text", "com.apple.traditional-mac-plain-text", "public.rtf",
            "com.apple.flat-rtfd", "public.html", "com.apple.webarchive", "public.xhtml", ] {
            precondition(!MobileClipboardFiles.isForbiddenTypeIdentifier(flatTextType), "flat text UTI must not be shadowed by isForbiddenTypeIdentifier: \(flatTextType)")
        }
        precondition(MobileClipboardFiles.classifyItem(types: ["com.apple.rtfd", "public.rtf", MobileClipboardFiles.filenameTypeIdentifier, MobileClipboardFiles.mediaTypeIdentifier,
            ]) == .file(typeIdentifier: "public.rtf", hasFilenameType: true, hasURLNameType: false, hasMediaType: true), "com.apple.rtfd must never be chosen over public.rtf")
        precondition(MobileClipboardFiles.classifyItem(types: ["com.apple.rtfd", "com.apple.flat-rtfd",
                MobileClipboardFiles.filenameTypeIdentifier, ]) == .file(typeIdentifier: "com.apple.flat-rtfd", hasFilenameType: true, hasURLNameType: false, hasMediaType: false),
            "com.apple.rtfd must never be chosen in the fallback payload loop")
        pasteboard.pasteboardItems[0]["com.apple.rtfd"] = Data("synthesized-rtfd".utf8)
        pasteboard.resetCounts()
        let rtfReadRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfReadRes.status == "completed" && rtfReadRes.clipboard?.files?.count == 1)
        precondition(rtfReadRes.clipboard?.files?.first?.name == "doc.rtf" && rtfReadRes.clipboard?.files?.first?.mediaType == "text/rtf")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(rtfReadRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[7]))
        let exactMaxRes = adapter.perform(fixture.exactMaxWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRes.status == "completed")
        pasteboard.resetCounts()
        let exactMaxRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(exactMaxRead.status == "completed" && exactMaxRead.clipboard?.files?.count == 4)
        precondition(pasteboard.suggestedNameCalls == 0)
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7\nsynth".utf8)], ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00]), "public.png": pngBytes], ["public.data": Data([0xDE, 0xAD, 0xBE, 0xEF])], ]
        pasteboard.suggestedNames = [:]
        pasteboard.resetCounts()
        let synthRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(synthRes.status == "completed")
        precondition(pasteboard.suggestedNameCalls == 1, "itemProviders must be read at most once per read-files call")
        try Data(synthRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[8]))
        let longStem = String(repeating: "é", count: 120) + ".txt" // 244 UTF-8 bytes
        pasteboard.pasteboardItems = [["public.utf8-plain-text": Data("a".utf8), MobileClipboardFiles.filenameTypeIdentifier: Data("../../secret/dir/my:file\u{0007}.txt".utf8),
            ], ["public.utf8-plain-text": Data("b".utf8), MobileClipboardFiles.filenameTypeIdentifier: Data("\u{2003}\u{00A0}\u{3000}".utf8),
            ], ["com.adobe.pdf": Data("%PDF-1.7".utf8), MobileClipboardFiles.filenameTypeIdentifier: Data("..".utf8),
            ], ["public.utf8-plain-text": Data("d".utf8), MobileClipboardFiles.filenameTypeIdentifier: Data(longStem.utf8), ], ]
        pasteboard.suggestedNames = [:]
        pasteboard.resetCounts()
        let sanitizedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(sanitizedRes.status == "completed")
        precondition(pasteboard.suggestedNameCalls == 0)
        try Data(sanitizedRes.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[9]))
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7\nprovider".utf8)], ["public.png": pngBytes], ["public.data": Data([0xCA, 0xFE])], ]
        pasteboard.suggestedNames = [0: "from-files.pdf", 1: "diagram.png"]
        pasteboard.resetCounts()
        let providerRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(providerRes.status == "completed")
        precondition(providerRes.clipboard?.files?.count == 3)
        precondition(providerRes.clipboard?.files?[0].name == "from-files.pdf" && providerRes.clipboard?.files?[0].mediaType == "application/pdf")
        precondition(providerRes.clipboard?.files?[1].name == "diagram.png" && providerRes.clipboard?.files?[1].mediaType == "image/png")
        precondition(providerRes.clipboard?.files?[2].name == "clipboard-3.bin" && providerRes.clipboard?.files?[2].mediaType == "application/octet-stream")
        precondition(pasteboard.suggestedNameCalls == 1, "external file batch must read itemProviders at most once per read-files")
        pasteboard.pasteboardItems = [["public.utf8-plain-text": Data("provider text".utf8)]]
        pasteboard.suggestedNames = [0: "from-files.txt"]
        pasteboard.resetCounts()
        let bareTextWithSuggested = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(bareTextWithSuggested.status == "unsupported" && bareTextWithSuggested.clipboard == nil)
        precondition(pasteboard.itemDataReadCalls == 0 && pasteboard.suggestedNameCalls == 0)
        let sentinel: [[String: Data]] = [["public.utf8-plain-text": Data("sentinel".utf8)]]
        let validB64 = Data("hello".utf8).base64EncodedString()
        let invalidWriteBatches: [[MobileFileExport]] = [
            [], // 0 files
            Array(repeating: MobileFileExport(name: "f.txt", mediaType: "text/plain", data: validB64), count: 5), // >4 files
            [MobileFileExport(name: "huge.bin", mediaType: "application/octet-stream", data: fixture.oversizedSingle)], // >1 MiB single
            [MobileFileExport(name: "a.bin", mediaType: "application/octet-stream", data: fixture.halfMax), MobileFileExport(name: "b.bin", mediaType: "application/octet-stream", data: fixture.halfMaxPlusOne),
            ], // >1 MiB combined
            [MobileFileExport(name: "empty.txt", mediaType: "text/plain", data: "")], // empty data
            [MobileFileExport(name: "badb64.txt", mediaType: "text/plain", data: "not!base64")], // bad base64
            [MobileFileExport(name: "noncanon.txt", mediaType: "text/plain", data: validB64 + "\n")], // non-canonical base64
            [MobileFileExport(name: "", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: "   ", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "\u{00A0}", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: "\u{2003}", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "\u{3000}", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: ".", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "..", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: "../escape.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "dir/file.txt", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: "dir\\file.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "C:file.txt", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: "bad\u{0000}nul.txt", mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "bad\nline.txt", mediaType: "text/plain", data: validB64)], [MobileFileExport(name: String(repeating: "x", count: 201), mediaType: "text/plain", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "", data: validB64)], [MobileFileExport(name: "ok.txt", mediaType: "invalid", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/", data: validB64)], [MobileFileExport(name: "ok.txt", mediaType: "/plain", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain;", data: validB64)], [MobileFileExport(name: "ok.txt", mediaType: "text/plain; bad", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain; charset=utf-8; CHARSET=latin1", data: validB64)], [MobileFileExport(name: "ok.txt", mediaType: "text/plain; note=\"unclosed", data: validB64)],
            [MobileFileExport(name: "ok.txt", mediaType: "text/plain\n", data: validB64)], [MobileFileExport(name: "ok.txt", mediaType: "text/" + String(repeating: "a", count: 124), data: validB64)], ]
        for badFiles in invalidWriteBatches {
            pasteboard.pasteboardItems = sentinel
            pasteboard.resetCounts()
            let req = MobileClipboardRequest(operation: "write-files", files: badFiles)
            let res = adapter.perform(req, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.setItemsCalls == 0 && pasteboard.pasteboardItems == sentinel)
            precondition(!res.json.contains("escape.txt") && !res.json.contains(validB64))
        }
        let nonFileCases: [[[String: Data]]] = [
            [], // empty
            [["public.utf8-plain-text": Data("plain text only".utf8)]], // bare text
            [["public.url": Data("https://example.org".utf8)]], // web URL
            [["public.url": Data("https://example.org".utf8), "public.url-name": Data("Example Domain".utf8), "public.utf8-plain-text": Data("https://example.org".utf8),
            ]], // Safari / iOS copied web link
            [["com.apple.webarchive": Data("<webarchive/>".utf8), "public.rtf": Data("{\\rtf1 formatted}".utf8), "public.utf8-plain-text": Data("formatted".utf8),
            ]], // Safari / Mail copied rich text (webarchive + rtf + plain text)
            [["com.apple.webarchive": Data("<webarchive/>".utf8), "public.html": Data("<p>formatted</p>".utf8), "public.rtf": Data("{\\rtf1 formatted}".utf8),
                "public.utf8-plain-text": Data("formatted".utf8), "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // Safari / Mail / Notes copied rich text with UIKit-synthesized com.apple.rtfd
            [["public.rtf": Data("{\\rtf1 formatted}".utf8), "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // bare RTF with UIKit-synthesized com.apple.rtfd
            [["com.apple.flat-rtfd": Data("flat-rtfd".utf8), "com.apple.rtfd": Data("synthesized-rtfd".utf8),
            ]], // bare flat-RTFD with companion com.apple.rtfd
            [["public.xhtml": Data("<html/>".utf8), "public.utf8-plain-text": Data("formatted".utf8),
            ]], // Safari / Mail copied XHTML selection
            [["com.example.unregistered": Data("opaque".utf8)]], // unregistered UTI without metadata
        ]
        for items in nonFileCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [0: "should-not-read.txt"]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "unsupported" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "non-file pasteboard must not read item data")
            precondition(pasteboard.suggestedNameCalls == 0, "non-file pasteboard must not access itemProviders")
        }
        let forbiddenCases: [[[String: Data]]] = [[["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8)]],
            [["public.file-url": Data("file:///private/var/mobile/secret.pdf".utf8), "com.adobe.pdf": Data("%PDF-1.7".utf8)]], [["public.symlink": Data("link".utf8)]],
            [["public.directory": Data("dir".utf8)]], [["public.folder": Data("folder".utf8)]], [["com.apple.alias-file": Data("alias".utf8)]], [["com.apple.package": Data("pkg".utf8)]],
            [["com.apple.package": Data("pkg".utf8), "public.utf8-plain-text": Data("name".utf8)]], [["com.apple.bundle": Data("bundle".utf8)]],
            [["com.apple.application-bundle": Data("app".utf8)]], [["com.apple.application-bundle": Data("app".utf8), "public.rtf": Data("{\\rtf1 x}".utf8)]], [["com.apple.rtfd": Data("standalone-rtfd-pkg".utf8)]], [[
                "com.apple.rtfd": Data("standalone-rtfd-pkg".utf8), MobileClipboardFiles.filenameTypeIdentifier: Data("doc.rtfd".utf8), ]], [[
                "public.file-url": Data("file:///private/var/mobile/doc.rtfd".utf8), "com.apple.rtfd": Data("rtfd-pkg".utf8), "public.rtf": Data("{\\rtf1 doc}".utf8), ]],
            Array(repeating: ["com.adobe.pdf": Data("%PDF-1.7".utf8)], count: 5), // >4 files
            [["com.adobe.pdf": Data("%PDF-1.7".utf8)], ["public.utf8-plain-text": Data("mixed text".utf8)]], // mixed
            [["public.utf8-plain-text": Data("mixed text".utf8)], ["com.adobe.pdf": Data("%PDF-1.7".utf8)]], // mixed reversed
            [["com.adobe.pdf": Data("%PDF-1.7".utf8)], ["public.url": Data("https://example.org".utf8), "public.url-name": Data("Example Domain".utf8), "public.utf8-plain-text": Data("https://example.org".utf8), ],
            ], // mixed with Safari web link
            [["com.adobe.pdf": Data("%PDF-1.7".utf8)], ["com.apple.webarchive": Data("<webarchive/>".utf8), "public.utf8-plain-text": Data("hi".utf8)],
            ], // mixed with Safari rich text
        ]
        for items in forbiddenCases {
            pasteboard.pasteboardItems = items
            pasteboard.suggestedNames = [0: "should-not-read.pdf"]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            precondition(pasteboard.itemDataReadCalls == 0, "forbidden/oversized-count/mixed pasteboard must fail before reading item data")
            precondition(pasteboard.suggestedNameCalls == 0, "forbidden/oversized-count/mixed pasteboard must fail before accessing itemProviders")
            precondition(!res.json.contains("/private/var") && !res.json.contains("secret.pdf"))
        }
        let oversizedRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes + 1)
        let halfRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes / 2)
        let halfPlusOneRead = Data(repeating: 0x42, count: MobileClipboardFiles.maxTotalBytes / 2 + 1)
        for badItems in [
            [["com.adobe.pdf": Data()]], // 0-byte file
            [["com.adobe.pdf": oversizedRead]], // >1 MiB single
            [["com.adobe.pdf": halfRead], ["com.adobe.pdf": halfPlusOneRead]], // >1 MiB combined
        ] {
            pasteboard.pasteboardItems = badItems
            pasteboard.suggestedNames = [:]
            pasteboard.resetCounts()
            let res = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil && res.wire["clipboard"] == nil)
            if badItems.count == 1 { precondition(pasteboard.suggestedNameCalls == 0, "single invalid payload must fail before accessing itemProviders") }
        }
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7".utf8)]]
        pasteboard.denyRead = true
        pasteboard.resetCounts()
        let deniedRes = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(deniedRes.status == "denied" && deniedRes.clipboard == nil && deniedRes.wire["clipboard"] == nil)
        precondition(pasteboard.suggestedNameCalls == 0)
        pasteboard.denyRead = false
        for (fg, admitted) in [(false, true), (true, false), (false, false)] {
            foreground = fg
            pasteboard.pasteboardItems = sentinel
            pasteboard.resetCounts()
            let r = adapter.perform(fixture.readRequest.clipboard!, admittedAction: admitted, allowImage: true, allowFiles: true)
            let w = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: admitted, allowImage: true, allowFiles: true)
            precondition(r.status == "cancelled" && r.clipboard == nil)
            precondition(w.status == "cancelled" && w.clipboard == nil)
            precondition(pasteboard.itemCountCalls == 0 && pasteboard.itemTypesCalls == 0 && pasteboard.suggestedNameCalls == 0 && pasteboard.itemDataReadCalls == 0 && pasteboard.setItemsCalls == 0)
            precondition(pasteboard.pasteboardItems == sentinel)
        }
        foreground = true
        pasteboard.pasteboardItems = sentinel
        pasteboard.resetCounts()
        var pendingWork: (() -> Void)?
        var asyncResult: MobileServiceResult?
        adapter.perform(fixture.batchWrite.clipboard!, admittedAction: true, allowImage: true, allowFiles: true, isActive: { true }, offMain: { pendingWork = $0 }, onMain: { $0() }, completion: { asyncResult = $0 })
        foreground = false
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && pasteboard.setItemsCalls == 0 && pasteboard.pasteboardItems == sentinel)
        foreground = true
        pasteboard.pasteboardItems = [["com.adobe.pdf": Data("%PDF-1.7".utf8)]]
        var active = true
        pendingWork = nil
        asyncResult = nil
        adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, allowFiles: true, isActive: { active }, offMain: { pendingWork = $0 }, onMain: { $0() }, completion: { asyncResult = $0 })
        foreground = false
        active = false
        foreground = true
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && asyncResult?.clipboard == nil)
        pasteboard.pasteboardItems = sentinel
        pasteboard.resetCounts()
        let wvRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: false, allowImage: false, allowFiles: false)
        let wvWrite = adapter.perform(fixture.batchWrite.clipboard!, admittedAction: false, allowImage: false, allowFiles: false)
        precondition(wvRead.status == "unsupported" && wvRead.clipboard == nil)
        precondition(wvWrite.status == "unsupported" && wvWrite.clipboard == nil)
        precondition(pasteboard.itemCountCalls == 0 && pasteboard.itemTypesCalls == 0 && pasteboard.suggestedNameCalls == 0 && pasteboard.itemDataReadCalls == 0 && pasteboard.setItemsCalls == 0)
        precondition(pasteboard.pasteboardItems == sentinel)
    }
}
`

const clipboardChecks = `
struct ClipboardFixtureInput: Decodable {
    let validPNG: String
    let boundaryPNG: String
    let trailingPNG: String
    let validJPEG: String
    let oversizedPNG: String
    let tooWidePNG: String
    let zeroDimPNG: String
    let corruptIDATPNG: String
    let badCRCPNG: String
    let truncatedPNG: String
    let readRequest: MobileServiceRequest
    let writeRequest: MobileServiceRequest
}
final class MockPasteboard: MobilePasteboard {
    var items: [String: Data] = [:]
    var denyRead = false
    var stringValue: String?
    var hasTypeCalls = 0
    var readCalls = 0
    var writeDataCalls = 0
    var writeStringCalls = 0
    var lastWrittenType: String?
    var lastWrittenData: Data?
    func hasType(_ type: String) -> Bool {
        hasTypeCalls += 1
        return items[type] != nil
    }
    func data(forPasteboardType type: String) -> Data? {
        readCalls += 1
        if denyRead { return nil }
        return items[type]
    }
    func setData(_ data: Data, forPasteboardType type: String) {
        writeDataCalls += 1
        lastWrittenType = type
        lastWrittenData = data
        items = [type: data]
        stringValue = nil
    }
    func setString(_ text: String) {
        writeStringCalls += 1
        if text.isEmpty {
            items = [:]
            stringValue = nil
        } else {
            items = ["public.utf8-plain-text": Data(text.utf8)]
            stringValue = text
        }
    }
    var itemCount: Int { items.isEmpty ? 0 : 1 }
    func itemTypes(at index: Int) -> [String] { index == 0 ? Array(items.keys) : [] }
    func itemSuggestedNames() -> [String?] { [] }
    func data(forPasteboardType type: String, at index: Int) -> Data? {
        guard index == 0 else { return nil }
        return data(forPasteboardType: type)
    }
    func setItems(_ newItems: [[String: Data]]) {
        items = newItems.first ?? [:]
        stringValue = nil
    }
    func resetCounts() {
        hasTypeCalls = 0
        readCalls = 0
        writeDataCalls = 0
        writeStringCalls = 0
    }
}
@main
enum ClipboardChecks {
    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(ClipboardFixtureInput.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixture.readRequest.validate()
        try fixture.writeRequest.validate()
        let validPNG = Data(base64Encoded: fixture.validPNG)!
        let boundaryPNG = Data(base64Encoded: fixture.boundaryPNG)!
        let trailingPNG = Data(base64Encoded: fixture.trailingPNG)!
        let validJPEG = Data(base64Encoded: fixture.validJPEG)!
        let oversizedPNG = Data(base64Encoded: fixture.oversizedPNG)!
        let tooWidePNG = Data(base64Encoded: fixture.tooWidePNG)!
        let zeroDimPNG = Data(base64Encoded: fixture.zeroDimPNG)!
        let corruptIDATPNG = Data(base64Encoded: fixture.corruptIDATPNG)!
        let badCRCPNG = Data(base64Encoded: fixture.badCRCPNG)!
        let truncatedPNG = Data(base64Encoded: fixture.truncatedPNG)!
        let baseCaps = ["navigation/v1": "available", "editor/v1": "available", "clipboard/v1": "available", "lifecycle/v1": "available"]
        let baseOps: [String: [String]] = ["clipboard/v1": ["write", "read-image", "write-image"], "network/v1": ["status"], "deviceinfo/v1": ["info", "battery"], "text-to-speech/v1": ["speak"], "ar/v1": ["check"], ]
        let initial = MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps)
        let downgradedOps = initial.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(downgradedOps != nil)
        precondition(downgradedOps?.operations["clipboard/v1"] == ["write"])
        precondition(downgradedOps?.operations["network/v1"] == ["status"])
        precondition(downgradedOps?.operations["deviceinfo/v1"] == ["info", "battery"])
        precondition(downgradedOps?.capabilities["lifecycle/v1"] == "available")
        precondition(downgradedOps!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#) == nil)
        let downgradedReadErr = initial.retry(protocolError: #"nativeui: unsupported operation "read-image""#)
        precondition(downgradedReadErr?.operations["clipboard/v1"] == ["write"])
        let downgradedWriteErr = initial.retry(protocolError: #"nativeui: unsupported operation "write-image""#)
        precondition(downgradedWriteErr?.operations["clipboard/v1"] == ["write"])
        let noLifecycle = initial.retry(protocolError: #"nativeui: invalid capability "lifecycle/v1""#)
        precondition(noLifecycle != nil && noLifecycle?.capabilities["lifecycle/v1"] == nil)
        precondition(noLifecycle?.operations["clipboard/v1"] == ["write", "read-image", "write-image"])
        let noLifecycleOrImg = noLifecycle!.retry(protocolError: #"nativeui: invalid operation for capability "clipboard/v1""#)
        precondition(noLifecycleOrImg?.capabilities["lifecycle/v1"] == nil)
        precondition(noLifecycleOrImg?.operations["clipboard/v1"] == ["write"])
        let legacyTransport = initial.retry(transportError: "nativeui: invalid command")
        precondition(legacyTransport != nil && legacyTransport?.helloPayload()["operations"] == nil && legacyTransport?.capabilities["lifecycle/v1"] == nil)
        precondition(legacyTransport!.retry(transportError: "nativeui: invalid command") == nil)
        precondition(initial.retry(protocolError: "nativeui: incompatible mobile protocol") == nil)
        let pasteboard = MockPasteboard()
        var foreground = true
        var decodeCalls = 0
        let adapter = MobileClipboardAdapter(pasteboard: pasteboard, isForeground: { foreground }, decode: { data, width, height in
                decodeCalls += 1
                return MobileClipboardPNG.defaultDecode(data, width: width, height: height)
            })
        pasteboard.items = ["public.png": validPNG]
        pasteboard.resetCounts()
        decodeCalls = 0
        let validRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(validRead.status == "completed")
        precondition(validRead.clipboard?.image?.mediaType == "image/png")
        precondition(validRead.clipboard?.image?.data == fixture.validPNG)
        precondition(decodeCalls == 1 && pasteboard.readCalls == 1)
        try Data(validRead.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[2]))
        pasteboard.items = ["public.png": boundaryPNG]
        decodeCalls = 0
        let boundaryRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(boundaryRead.status == "completed" && boundaryRead.clipboard?.image?.data == fixture.boundaryPNG && decodeCalls == 1)
        pasteboard.items = ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00]), "public.png": trailingPNG]
        let trimmedRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(trimmedRead.status == "completed" && trimmedRead.clipboard?.image?.data == fixture.validPNG)
        let nonPNGCases: [[String: Data]] = [
            [:], // empty
            ["public.utf8-plain-text": Data("hello".utf8)], // text-only
            ["public.jpeg": validJPEG], // JPEG-only
            ["public.tiff": Data([0x49, 0x49, 0x2A, 0x00, 0x08, 0x00, 0x00, 0x00])], // TIFF-only
            ["public.heic": Data("fake-heic".utf8)], // HEIC-only
            ["public.file-url": Data("file:///tmp/photo.png".utf8)], // file-URL
            ["com.example.custom": validPNG], // custom UTI
        ]
        for items in nonPNGCases {
            pasteboard.items = items
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
            precondition(result.status == "unsupported" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(pasteboard.readCalls == 0 && decodeCalls == 0, "non-PNG pasteboard must not read data or decode")
        }
        for badBytes in [oversizedPNG, tooWidePNG, zeroDimPNG, validJPEG, Data("not-a-png".utf8), Data(), badCRCPNG, truncatedPNG] {
            pasteboard.items = ["public.png": badBytes]
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
            precondition(result.status == "failed" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(result.message == "The clipboard image is invalid or exceeds the PNG limits.")
            precondition(decodeCalls == 0, "invalid/oversized/>2048px PNG must fail before ImageIO decode")
        }
        pasteboard.items = ["public.png": corruptIDATPNG]
        decodeCalls = 0
        let badIDAT = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(badIDAT.status == "failed" && badIDAT.clipboard == nil && decodeCalls == 1)
        precondition(badIDAT.message == "The clipboard image is invalid or exceeds the PNG limits.")
        pasteboard.items = ["public.png": validPNG]
        pasteboard.denyRead = true
        decodeCalls = 0
        let deniedRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(deniedRead.status == "denied" && deniedRead.clipboard == nil && decodeCalls == 0)
        pasteboard.denyRead = false
        pasteboard.items = ["public.png": validPNG]
        for (fg, admitted) in [(false, true), (true, false), (false, false)] {
            foreground = fg
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.readRequest.clipboard!, admittedAction: admitted, allowImage: true)
            precondition(result.status == "cancelled" && result.clipboard == nil)
            precondition(pasteboard.hasTypeCalls == 0 && pasteboard.readCalls == 0 && decodeCalls == 0)
        }
        foreground = true
        pasteboard.resetCounts()
        decodeCalls = 0
        let webviewRead = adapter.perform(fixture.readRequest.clipboard!, admittedAction: false, allowImage: false)
        let webviewWrite = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: false, allowImage: false)
        precondition(webviewRead.status == "unsupported" && webviewWrite.status == "unsupported")
        precondition(pasteboard.hasTypeCalls == 0 && pasteboard.readCalls == 0 && pasteboard.writeDataCalls == 0 && decodeCalls == 0)
        let textRead = adapter.perform(MobileClipboardRequest(operation: "read"), admittedAction: true, allowImage: true)
        precondition(textRead.status == "unsupported" && textRead.clipboard == nil)
        pasteboard.items = ["public.utf8-plain-text": Data("existing".utf8)]
        pasteboard.resetCounts()
        decodeCalls = 0
        let validWrite = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: true, allowImage: true)
        precondition(validWrite.status == "completed" && validWrite.clipboard == nil && validWrite.wire["clipboard"] == nil)
        precondition(pasteboard.writeDataCalls == 1 && pasteboard.lastWrittenType == "public.png" && pasteboard.lastWrittenData == validPNG)
        precondition(Array(pasteboard.items.keys) == ["public.png"])
        precondition(!validWrite.json.contains(fixture.validPNG) && !validWrite.json.contains("uikit-swift-canary-bytes"))
        try Data(validWrite.json.utf8).write(to: URL(fileURLWithPath: CommandLine.arguments[3]))
        let sentinel = Data("sentinel".utf8)
        let invalidWriteInputs: [MobileClipboardImage] = [MobileClipboardImage(mediaType: "image/jpeg", data: fixture.validPNG),
            MobileClipboardImage(mediaType: "image/png", data: "not valid base64!!!"), MobileClipboardImage(mediaType: "image/png", data: fixture.validPNG + "\n"),
            MobileClipboardImage(mediaType: "image/png", data: fixture.oversizedPNG), MobileClipboardImage(mediaType: "image/png", data: fixture.tooWidePNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.zeroDimPNG), MobileClipboardImage(mediaType: "image/png", data: fixture.validJPEG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.trailingPNG), MobileClipboardImage(mediaType: "image/png", data: fixture.badCRCPNG),
            MobileClipboardImage(mediaType: "image/png", data: fixture.truncatedPNG), MobileClipboardImage(mediaType: "image/png", data: fixture.corruptIDATPNG), ]
        for badImage in invalidWriteInputs {
            pasteboard.items = ["public.utf8-plain-text": sentinel]
            pasteboard.resetCounts()
            let req = MobileClipboardRequest(operation: "write-image", text: "", image: badImage)
            let result = adapter.perform(req, admittedAction: true, allowImage: true)
            precondition(result.status == "failed" && result.clipboard == nil && result.wire["clipboard"] == nil)
            precondition(result.message == "The clipboard image is invalid or exceeds the PNG limits.")
            precondition(pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
            precondition(!result.json.contains("uikit-swift-canary-bytes"))
        }
        for (fg, admitted) in [(false, true), (true, false)] {
            foreground = fg
            pasteboard.items = ["public.utf8-plain-text": sentinel]
            pasteboard.resetCounts()
            decodeCalls = 0
            let result = adapter.perform(fixture.writeRequest.clipboard!, admittedAction: admitted, allowImage: true)
            precondition(result.status == "cancelled" && result.clipboard == nil)
            precondition(decodeCalls == 0 && pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
        }
        foreground = true
        pasteboard.items = ["public.utf8-plain-text": sentinel]
        pasteboard.resetCounts()
        var pendingWork: (() -> Void)?
        var asyncResult: MobileServiceResult?
        adapter.perform(fixture.writeRequest.clipboard!, admittedAction: true, allowImage: true, isActive: { true }, offMain: { pendingWork = $0 }, onMain: { $0() }, completion: { asyncResult = $0 })
        foreground = false
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && pasteboard.writeDataCalls == 0 && pasteboard.items["public.utf8-plain-text"] == sentinel)
        foreground = true
        pasteboard.items = ["public.png": validPNG]
        var active = true
        pendingWork = nil
        asyncResult = nil
        adapter.perform(fixture.readRequest.clipboard!, admittedAction: true, allowImage: true, isActive: { active }, offMain: { pendingWork = $0 }, onMain: { $0() }, completion: { asyncResult = $0 })
        foreground = false
        active = false
        foreground = true
        pendingWork?()
        precondition(asyncResult?.status == "cancelled" && asyncResult?.clipboard == nil)
        pasteboard.resetCounts()
        let textWrite = adapter.perform(MobileClipboardRequest(operation: "write", text: "copied"), admittedAction: true, allowImage: true)
        precondition(textWrite.status == "completed" && pasteboard.stringValue == "copied")
        let textClear = adapter.perform(MobileClipboardRequest(operation: "", text: ""), admittedAction: true, allowImage: true)
        precondition(textClear.status == "completed" && pasteboard.stringValue == nil && pasteboard.items.isEmpty)
    }
}
`
