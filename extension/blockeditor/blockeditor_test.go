package blockeditor_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor/blockeditorbind"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestContract(t *testing.T) {
	definition := blockeditor.Definition()
	extensiontest.Check(t, definition)
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint: %v", problems)
	}
	m := definition.Manifest
	mustErrIf(t, m.Name != blockeditor.Name || m.Kind != extension.ComponentKind || m.API != extension.APIVersion, "manifest = %+v", m)
	mustErrIf(t, !m.HasIOS() || m.Android == nil || !m.HasWebView() || !slices.Equal(m.IOS.Bind, []string{"blockeditorbind"}) || !slices.Equal(m.Android.Bind, []string{"blockeditorbind"}),
		"manifest adapters/binds = %+v", m)
	for _, src := range []string{"BlockEditorCore.java", "GofastrBlockEditor.java"} {
		if !slices.Contains(m.Android.Sources, src) {
			t.Fatalf("android sources %v missing %s", m.Android.Sources, src)
		}
	}
}

func TestMarkdownRoundTrip(t *testing.T) {
	blocks := []blockeditor.ContentBlock{
		{Kind: blockeditor.KindHeading1, Text: "Release Plan"},
		{Kind: blockeditor.KindParagraph, Text: "Intro paragraph with **bold**, *italic*, and `code`."},
		{Kind: blockeditor.KindHeading2, Text: "Checklist"},
		{Kind: blockeditor.KindTodo, Text: "Draft spec", Checked: true},
		{Kind: blockeditor.KindTodo, Text: "Verify adapters"},
		{Kind: blockeditor.KindTodo},
		{Kind: blockeditor.KindHeading3, Text: "Bullets"},
		{Kind: blockeditor.KindBullet, Text: "First point"},
		{Kind: blockeditor.KindBullet, Text: "Second point"},
		{Kind: blockeditor.KindNumbered, Text: "Step one"},
		{Kind: blockeditor.KindNumbered, Text: "Step two"},
		{Kind: blockeditor.KindQuote, Text: "Simplicity is prerequisite\nfor reliability."},
		{Kind: blockeditor.KindCallout, Text: "Keep active editing state\non same-document refreshes."},
		{Kind: blockeditor.KindCode, Language: "go", Text: "func main() {\n\tprintln(\"ok\")\n}"},
		{Kind: blockeditor.KindCode, Text: "plain snippet"},
		{Kind: blockeditor.KindDivider},
		{Kind: blockeditor.KindParagraph, Text: "Closing note."},
	}
	mustErrf(t, blockeditor.ValidateBlocks(blocks), "ValidateBlocks")
	if rendered := blockeditor.RenderMarkdown(blocks); !reflect.DeepEqual(blockeditor.ParseMarkdown(rendered), blocks) {
		t.Fatalf("round-trip mismatch\nrendered:\n%s", rendered)
	}
	wantAlt := []blockeditor.ContentBlock{
		{Kind: blockeditor.KindHeading1, Text: "Title"}, {Kind: blockeditor.KindTodo, Text: "Done", Checked: true},
		{Kind: blockeditor.KindBullet, Text: "Item"}, {Kind: blockeditor.KindDivider},
		{Kind: blockeditor.KindCallout, Text: "Inline callout\nsecond line"},
	}
	if got := blockeditor.ParseMarkdown("# Title\r\n\r\n* [X] Done\r\n* Item\r\n***\r\n> [!CALLOUT] Inline callout\r\n> second line\r\n"); !reflect.DeepEqual(got, wantAlt) {
		t.Fatalf("alternate markdown parse\nwant: %#v\ngot:  %#v", wantAlt, got)
	}
	if empty := blockeditor.ParseMarkdown("   \r\n\n  "); len(empty) != 0 {
		t.Fatalf("expected empty slice for blank markdown, got %#v", empty)
	}
	if out := blockeditor.RenderMarkdown(nil); out != "" {
		t.Fatalf("expected empty string for nil blocks, got %q", out)
	}
	for kind, want := range map[string]string{
		blockeditor.KindParagraph: "One\u00a0 \nTwo", blockeditor.KindQuote: "> One\n> Two", blockeditor.KindCallout: "> [!NOTE]\n> One\n> Two",
	} {
		if got := blockeditor.RenderMarkdown([]blockeditor.ContentBlock{{Kind: kind, Text: "One\u00a0 \nTwo\u3000"}}); got != want {
			t.Errorf("%s: got %q, want %q", kind, got, want)
		}
	}
	edgeBlocks := []blockeditor.ContentBlock{
		{Kind: blockeditor.KindHeading1}, {Kind: blockeditor.KindHeading2}, {Kind: blockeditor.KindHeading3},
		{Kind: blockeditor.KindBullet}, {Kind: blockeditor.KindNumbered}, {Kind: blockeditor.KindTodo},
		{Kind: blockeditor.KindCode, Language: "markdown", Text: "Example:\n```go\nfmt.Println(1)\n```"},
		{Kind: blockeditor.KindCode, Language: "md", Text: "````\nnested four\n````"},
		{Kind: blockeditor.KindParagraph, Text: "```inline``` stays paragraph"},
	}
	if edgeMD := blockeditor.RenderMarkdown(edgeBlocks); !reflect.DeepEqual(blockeditor.ParseMarkdown(edgeMD), edgeBlocks) {
		t.Fatalf("edge round-trip mismatch\nrendered:\n%s", edgeMD)
	}
}

func TestBlockRoundTripAndDestinations(t *testing.T) {
	session, closeSave, err := blockeditor.RegisterSave("doc-42", func(context.Context, blockeditor.SaveRequest) error { return nil })
	mustErrf(t, err, "RegisterSave")
	defer closeSave()
	doc := blockeditor.Document{
		ID: "doc-42", Title: "Architecture Notes", Subtitle: "Updated 2m ago", Badge: "SPEC",
		Markdown: "# Overview\n\n- [ ] Review PR\n\n> [!NOTE]\n> Keep it generic.", Placeholder: "Start writing...", SaveSession: session,
	}
	destinations := map[string]string{"open_help": "/docs/help"}
	component, err := blockeditor.Block("editor", doc, destinations)
	mustErrf(t, err, "Block")
	registry, err := extension.New(blockeditor.Definition())
	mustErrf(t, err, "extension.New")
	mustErrf(t, registry.ValidateComponent(component), "ValidateComponent")
	for _, forbidden := range []string{"saveUrl", "authToken", "saveHeaders", "extraPayload", "saveActionId"} {
		mustErrIf(t, strings.Contains(component.Payload, forbidden), "payload leaked forbidden key %q: %s", forbidden, component.Payload)
	}
	var decoded blockeditor.Document
	if err := extension.DecodeComponent(component.Payload, &decoded); err != nil || !reflect.DeepEqual(decoded, doc) || !reflect.DeepEqual(component.Destinations, destinations) {
		t.Fatalf("round trip: err=%v doc=%#v dests=%v", err, decoded, component.Destinations)
	}
	for _, extra := range []string{`,"script":"x"`, `,"saveUrl":"https://example.com/save"`, `,"authToken":"tok-secret"`, `,"saveHeaders":{"X-A":"1"}`, `,"saveActionId":"save_doc"`} {
		unknown := component
		unknown.Payload = strings.Replace(component.Payload, `"id":"doc-42"`, `"id":"doc-42"`+extra, 1)
		mustErrIf(t, registry.ValidateComponent(unknown) == nil, "unknown payload field %s accepted", extra)
	}
	for _, badID := range []string{"", ".", "..", "../bad", "bad id", strings.Repeat("a", 129)} {
		if _, err := blockeditor.Block(badID, doc, nil); err == nil {
			t.Fatalf("Block accepted bad component id %q", badID)
		}
		badComp := component
		badComp.ID = badID
		mustErrIf(t, blockeditor.Definition().ValidateComponent(badComp) == nil, "ValidateComponent accepted bad component id %q", badID)
	}
	exactRoute := "/" + strings.Repeat("a", blockeditor.MaxDestinationRoute-1)
	if _, err := blockeditor.Block("editor", doc, map[string]string{"help": exactRoute}); err != nil {
		t.Fatalf("exact max destination route rejected: %v", err)
	}
	tooManyDests := make(map[string]string, blockeditor.MaxDestinations+1)
	for i := 0; i <= blockeditor.MaxDestinations; i++ {
		tooManyDests[fmt.Sprintf("k%d", i)] = "/ok"
	}
	for _, badDests := range []map[string]string{{"../bad": "/ok"}, {"help": ""}, {"help": exactRoute + "x"}, tooManyDests} {
		if _, err := blockeditor.Block("editor", doc, badDests); err == nil {
			t.Fatalf("accepted invalid destinations %d entries", len(badDests))
		}
	}
	expandedDoc := blockeditor.Document{ID: "doc-big", Markdown: strings.Repeat("<", 400_000)}
	mustErrf(t, blockeditor.Validate(expandedDoc), "Validate failed on 400KB markdown")
	if _, err := blockeditor.Block("editor", expandedDoc, nil); err == nil {
		t.Fatal("Block accepted JSON payload exceeding MaxComponentPayload")
	}
	renamed := component
	renamed.Name = "gofastr.other/v1"
	mustErrIf(t, blockeditor.Definition().ValidateComponent(renamed) == nil, "foreign component name accepted")
	if _, err := blockeditor.Block("readonly", blockeditor.Document{ID: "doc-min", ReadOnly: true, Markdown: "Hello"}, nil); err != nil {
		t.Fatalf("minimal Block: %v", err)
	}
}

func TestValidateComponentDocumentPayloads(t *testing.T) {
	validate := blockeditor.Definition().ValidateComponent
	comp := func(doc blockeditor.Document, dests map[string]string) extension.Component {
		data, err := json.Marshal(doc)
		mustErrf(t, err, "json.Marshal")
		return extension.Component{ID: "editor", Name: blockeditor.Name, Payload: string(data), Destinations: dests}
	}
	for name, c := range map[string]extension.Component{
		"empty document id":     comp(blockeditor.Document{ID: ""}, nil),
		"traversal document id": comp(blockeditor.Document{ID: "../bad"}, nil),
		"too many blocks":       comp(blockeditor.Document{ID: "doc-1", Markdown: strings.Repeat("- item\n", blockeditor.MaxBlocks+1)}, nil),
		"oversized markdown":    comp(blockeditor.Document{ID: "doc-1", Markdown: strings.Repeat("a", blockeditor.MaxMarkdownBytes+1)}, nil),
		"oversized title":       comp(blockeditor.Document{ID: "doc-1", Title: strings.Repeat("t", blockeditor.MaxTitleBytes+1)}, nil),
		"invalid saveSession":   comp(blockeditor.Document{ID: "doc-1", SaveSession: "https://example.com/save"}, nil),
		"invalid destination":   comp(blockeditor.Document{ID: "doc-1"}, map[string]string{"../bad": "/ok"}),
	} {
		t.Run(name, func(t *testing.T) { mustErrIf(t, validate(c) == nil, "ValidateComponent accepted %s", name) })
	}
}

func TestValidationBounds(t *testing.T) {
	for name, mutate := range map[string]func(*blockeditor.Document){
		"empty id":              func(d *blockeditor.Document) { d.ID = "" },
		"dot id":                func(d *blockeditor.Document) { d.ID = "." },
		"dotdot id":             func(d *blockeditor.Document) { d.ID = ".." },
		"unsafe id":             func(d *blockeditor.Document) { d.ID = "../bad" },
		"oversized id":          func(d *blockeditor.Document) { d.ID = strings.Repeat("a", blockeditor.MaxIDBytes+1) },
		"oversized title":       func(d *blockeditor.Document) { d.Title = strings.Repeat("a", blockeditor.MaxTitleBytes+1) },
		"title newline":         func(d *blockeditor.Document) { d.Title = "a\nb" },
		"title invalid utf8":    func(d *blockeditor.Document) { d.Title = string([]byte{0xff, 0xfe}) },
		"oversized subtitle":    func(d *blockeditor.Document) { d.Subtitle = strings.Repeat("a", blockeditor.MaxSubtitleBytes+1) },
		"subtitle control":      func(d *blockeditor.Document) { d.Subtitle = "sub\tline" },
		"oversized badge":       func(d *blockeditor.Document) { d.Badge = strings.Repeat("a", blockeditor.MaxBadgeBytes+1) },
		"oversized placeholder": func(d *blockeditor.Document) { d.Placeholder = strings.Repeat("a", blockeditor.MaxPlaceholderBytes+1) },
		"oversized markdown":    func(d *blockeditor.Document) { d.Markdown = strings.Repeat("a", blockeditor.MaxMarkdownBytes+1) },
		"markdown nul byte":     func(d *blockeditor.Document) { d.Markdown = "hello\x00world" },
		"markdown invalid utf8": func(d *blockeditor.Document) { d.Markdown = string([]byte{0xff, 0xfe}) },
		"markdown max blocks":   func(d *blockeditor.Document) { d.Markdown = strings.Repeat("- item\n", blockeditor.MaxBlocks+1) },
		"saveSession no prefix": func(d *blockeditor.Document) { d.SaveSession = "session-123" },
		"saveSession bare":      func(d *blockeditor.Document) { d.SaveSession = "blk-" },
		"saveSession url":       func(d *blockeditor.Document) { d.SaveSession = "https://example.com/save" },
		"saveSession unsafe":    func(d *blockeditor.Document) { d.SaveSession = "blk-../escape" },
		"saveSession oversized": func(d *blockeditor.Document) { d.SaveSession = "blk-" + strings.Repeat("a", blockeditor.MaxIDBytes) },
	} {
		t.Run(name, func(t *testing.T) {
			doc := blockeditor.Document{ID: "doc-1", Title: "Title", Markdown: "Body"}
			mutate(&doc)
			mustErrIf(t, blockeditor.Validate(doc) == nil, "expected validation error for %s", name)
		})
	}
	mustErrf(t, blockeditor.Validate(blockeditor.Document{
		ID: strings.Repeat("a", blockeditor.MaxIDBytes), Title: strings.Repeat("t", blockeditor.MaxTitleBytes),
		Subtitle: strings.Repeat("s", blockeditor.MaxSubtitleBytes), Badge: strings.Repeat("b", blockeditor.MaxBadgeBytes),
		Placeholder: strings.Repeat("p", blockeditor.MaxPlaceholderBytes), Markdown: strings.Repeat("- item\n", blockeditor.MaxBlocks),
		SaveSession: "blk-0123456789abcdef",
	}), "exact boundary Document rejected")
	for _, okBlk := range []blockeditor.ContentBlock{
		{Kind: blockeditor.KindParagraph, Text: strings.Repeat("x", blockeditor.MaxBlockTextBytes)},
		{Kind: blockeditor.KindCode, Language: strings.Repeat("a", blockeditor.MaxLanguageBytes)},
	} {
		mustErrf(t, blockeditor.ValidateBlock(okBlk), "exact boundary block rejected")
	}
	for _, badBlk := range []blockeditor.ContentBlock{
		{Kind: "table"}, {Kind: blockeditor.KindParagraph, Checked: true}, {Kind: blockeditor.KindParagraph, Language: "go"},
		{Kind: blockeditor.KindDivider, Text: "x"}, {Kind: blockeditor.KindParagraph, Text: "a\x00b"},
		{Kind: blockeditor.KindParagraph, Text: string([]byte{0xff, 0xfe})},
		{Kind: blockeditor.KindParagraph, Text: strings.Repeat("x", blockeditor.MaxBlockTextBytes+1)},
		{Kind: blockeditor.KindCode, Language: strings.Repeat("a", blockeditor.MaxLanguageBytes+1)},
		{Kind: blockeditor.KindCode, Language: "go`bad"}, {Kind: blockeditor.KindCode, Language: "go\nlang"},
		{ID: "../bad", Kind: blockeditor.KindParagraph}, {ID: strings.Repeat("b", blockeditor.MaxIDBytes+1), Kind: blockeditor.KindParagraph},
	} {
		mustErrIf(t, blockeditor.ValidateBlock(badBlk) == nil, "invalid block accepted: %+v", badBlk)
	}
	mustErrIf(t, blockeditor.ValidateBlocks([]blockeditor.ContentBlock{{ID: "b1", Kind: blockeditor.KindParagraph, Text: "a"}, {ID: "b1", Kind: blockeditor.KindParagraph, Text: "b"}}) == nil,
		"duplicate block id accepted")
	exactBlocks := make([]blockeditor.ContentBlock, blockeditor.MaxBlocks)
	for i := range exactBlocks {
		exactBlocks[i] = blockeditor.ContentBlock{Kind: blockeditor.KindParagraph, Text: "x"}
	}
	mustErrf(t, blockeditor.ValidateBlocks(exactBlocks), "exact MaxBlocks slice rejected")
	mustErrIf(t, blockeditor.ValidateBlocks(append(exactBlocks, blockeditor.ContentBlock{Kind: blockeditor.KindParagraph, Text: "y"})) == nil, "oversized block slice accepted")
}

func TestSaveSessionLifecycleAndBounds(t *testing.T) {
	noop := func(context.Context, blockeditor.SaveRequest) error { return nil }
	for _, tc := range []struct {
		id string
		fn func(context.Context, blockeditor.SaveRequest) error
	}{{"", noop}, {"../bad", noop}, {"doc-1", nil}} {
		if _, _, err := blockeditor.RegisterSave(tc.id, tc.fn); err == nil {
			t.Fatalf("RegisterSave(%q, %v) accepted", tc.id, tc.fn != nil)
		}
	}
	closers := make([]func(), 0, blockeditor.MaxActiveSaveSession)
	defer func() {
		for _, c := range closers {
			c()
		}
	}()
	for i := 0; i < blockeditor.MaxActiveSaveSession; i++ {
		s, c, err := blockeditor.RegisterSave(fmt.Sprintf("cap-%d", i), noop)
		mustErrIf(t, err != nil || !strings.HasPrefix(s, "blk-"), "RegisterSave %d: %q %v", i, s, err)
		closers = append(closers, c)
	}
	if _, _, err := blockeditor.RegisterSave("cap-overflow", noop); err == nil {
		t.Fatal("expected error when exceeding MaxActiveSaveSession")
	}
	closers[0]()
	closers[0]()
	closers = closers[1:]
	var gotReq blockeditor.SaveRequest
	session, closeSession, err := blockeditor.RegisterSave("doc-save", func(_ context.Context, req blockeditor.SaveRequest) error { gotReq = req; return nil })
	mustErrf(t, err, "RegisterSave after free failed")
	defer closeSession()
	if st, ok := blockeditor.Status(session); !ok || st.State != blockeditor.SaveIdle {
		t.Fatalf("initial status = (%+v, %v), want idle", st, ok)
	}
	if resp := blockeditorbind.Save(session, "", "My Title", "# Hello"); resp != `{"ok":true}` {
		t.Fatalf("Save response = %s", resp)
	}
	mustErrIf(t, gotReq.Session != session || gotReq.DocumentID != "doc-save" || gotReq.Title != "My Title" || gotReq.Markdown != "# Hello", "handler req = %+v", gotReq)
	if st, ok := blockeditor.Status(session); !ok || st.State != blockeditor.SaveSaved || st.Error != "" {
		t.Fatalf("saved status = (%+v, %v)", st, ok)
	}
	type saveResp struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	for name, raw := range map[string]string{
		"bad session":      blockeditor.Save("not-blk", "T", "M"),
		"unknown session":  blockeditor.Save("blk-00000000000000000000000000000000", "T", "M"),
		"title newline":    blockeditor.Save(session, "bad\ntitle", "M"),
		"title oversized":  blockeditor.Save(session, strings.Repeat("t", blockeditor.MaxTitleBytes+1), "M"),
		"md invalid utf8":  blockeditor.Save(session, "T", string([]byte{0xff, 0xfe})),
		"md nul":           blockeditor.Save(session, "T", "a\x00b"),
		"md oversized":     blockeditor.Save(session, "T", strings.Repeat("a", blockeditor.MaxMarkdownBytes+1)),
		"md too many blks": blockeditor.Save(session, "T", strings.Repeat("- x\n", blockeditor.MaxBlocks+1)),
	} {
		var parsed saveResp
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed.OK || parsed.Error == "" {
			t.Fatalf("%s: unexpected save response %q", name, raw)
		}
	}
	for _, c := range closers {
		c()
	}
	closers = nil
	errSession, closeErr, err := blockeditor.RegisterSave("doc-err", func(context.Context, blockeditor.SaveRequest) error {
		return errors.New("boom\n" + strings.Repeat("e", 500))
	})
	mustErr(t, err)
	defer closeErr()
	var errRes saveResp
	rawErr := blockeditor.Save(errSession, "T", "M")
	if err := json.Unmarshal([]byte(rawErr), &errRes); err != nil || errRes.OK || len(errRes.Error) > blockeditor.MaxSaveErrorBytes || strings.Contains(errRes.Error, "\n") {
		t.Fatalf("unexpected error response %q", rawErr)
	}
	if st, ok := blockeditor.Status(errSession); !ok || st.State != blockeditor.SaveFailed || st.Error != errRes.Error {
		t.Fatalf("failed status = (%+v, %v)", st, ok)
	}
	started, cancelled := make(chan struct{}), make(chan struct{})
	cancelSession, closeCancel, err := blockeditor.RegisterSave("doc-cancel", func(ctx context.Context, _ blockeditor.SaveRequest) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	mustErr(t, err)
	defer closeCancel()
	done := make(chan string, 1)
	go func() { done <- blockeditor.Save(cancelSession, "T", "M") }()
	<-started
	if st, ok := blockeditor.Status(cancelSession); !ok || st.State != blockeditor.SaveInFlight {
		t.Fatalf("in-flight status = (%+v, %v)", st, ok)
	}
	if dup := blockeditor.Save(cancelSession, "T", "M"); !strings.Contains(dup, `"ok":false`) {
		t.Fatalf("concurrent duplicate Save = %s, want failure", dup)
	}
	blockeditorbind.Cancel(cancelSession)
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("handler context was not cancelled")
	}
	if res := <-done; !strings.Contains(res, `"ok":false`) {
		t.Fatalf("cancelled Save response = %s", res)
	}
	if st, ok := blockeditor.Status(cancelSession); !ok || st.State != blockeditor.SaveCancelled {
		t.Fatalf("cancelled status = (%+v, %v)", st, ok)
	}
	for _, s := range []string{"bad", "blk-00000000000000000000000000000000"} {
		blockeditor.Cancel(s)
		if _, ok := blockeditor.Status(s); ok {
			t.Fatalf("session %q returned status", s)
		}
	}
}

func TestSaveSerializationAcrossCancelAndClose(t *testing.T) {
	save1Started, releaseSave1, save2Started := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var active, maxActive atomic.Int32
	var writesMu sync.Mutex
	var writes []string
	session, closeSession, err := blockeditor.RegisterSave("doc-serial", func(_ context.Context, req blockeditor.SaveRequest) error {
		cur := active.Add(1)
		for prev := maxActive.Load(); cur > prev && !maxActive.CompareAndSwap(prev, cur); prev = maxActive.Load() {
		}
		defer active.Add(-1)
		if req.Markdown == "older" {
			close(save1Started)
			<-releaseSave1
		} else if req.Markdown == "newer" {
			close(save2Started)
		}
		writesMu.Lock()
		writes = append(writes, req.Markdown)
		writesMu.Unlock()
		return nil
	})
	mustErrf(t, err, "RegisterSave")
	defer closeSession()
	res1Ch, res2Ch := make(chan string, 1), make(chan string, 1)
	go func() { res1Ch <- blockeditor.Save(session, "T1", "older") }()
	<-save1Started
	blockeditor.Cancel(session)
	if st, ok := blockeditor.Status(session); !ok || st.State != blockeditor.SaveCancelled {
		t.Fatalf("status after Cancel = (%+v, %v), want cancelled", st, ok)
	}
	go func() { res2Ch <- blockeditor.Save(session, "T2", "newer") }()
	select {
	case <-save2Started:
		t.Fatal("Save #2 started concurrently with cancelled Save #1")
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseSave1)
	select {
	case <-save2Started:
	case <-time.After(2 * time.Second):
		t.Fatal("Save #2 did not start after Save #1 returned")
	}
	if res1, res2 := <-res1Ch, <-res2Ch; !strings.Contains(res1, `"ok":false`) || res2 != `{"ok":true}` || maxActive.Load() != 1 {
		t.Fatalf("res1=%s res2=%s maxActive=%d", res1, res2, maxActive.Load())
	}
	writesMu.Lock()
	gotWrites := slices.Clone(writes)
	writesMu.Unlock()
	mustErrIf(t, !slices.Equal(gotWrites, []string{"older", "newer"}), "write order = %v, want [older newer]", gotWrites)
	if st, ok := blockeditor.Status(session); !ok || st.State != blockeditor.SaveSaved {
		t.Fatalf("final status = (%+v, %v), want saved", st, ok)
	}
	closeStarted, closeCancelled := make(chan struct{}), make(chan struct{})
	closeSess, closeFn, err := blockeditor.RegisterSave("doc-close-cancel", func(ctx context.Context, _ blockeditor.SaveRequest) error {
		close(closeStarted)
		<-ctx.Done()
		close(closeCancelled)
		return ctx.Err()
	})
	mustErrf(t, err, "RegisterSave close-cancel")
	closeResCh := make(chan string, 1)
	go func() { closeResCh <- blockeditor.Save(closeSess, "T", "M") }()
	<-closeStarted
	closeFn()
	select {
	case <-closeCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("close() did not cancel in-flight handler context")
	}
	if res := <-closeResCh; !strings.Contains(res, `"ok":false`) {
		t.Fatalf("closed Save response = %s, want ok:false", res)
	}
	if _, ok := blockeditor.Status(closeSess); ok {
		t.Fatal("closed session still present in status registry")
	}
}

func TestWebViewHandler(t *testing.T) {
	handler := blockeditor.WebViewHandler()
	do := func(method string, body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var r *http.Request
		if body == nil {
			r = httptest.NewRequest(method, blockeditor.WebViewPath, nil)
		} else {
			r = httptest.NewRequest(method, blockeditor.WebViewPath, bytes.NewReader(body))
		}
		handler.ServeHTTP(rec, r)
		return rec
	}
	if rec := do(http.MethodGet, nil); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("GET = %d headers=%v", rec.Code, rec.Header())
	}
	for name, body := range map[string]string{
		"invalid json": `{bad`, "unknown field": `{"session":"blk-1234","extra":true}`,
		"trailing token": `{"session":"blk-1234"}{}`, "bad session": `{"session":"https://evil.com","title":"T","markdown":"M"}`,
	} {
		if rec := do(http.MethodPost, []byte(body)); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (body=%s)", name, rec.Code, rec.Body.String())
		}
	}
	if rec := do(http.MethodPost, bytes.Repeat([]byte("a"), extension.MaxComponentPayload+16)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", rec.Code)
	}
	if rec := do(http.MethodPost, []byte(`{"session":"blk-unknown1234","title":"T","markdown":"M"}`)); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("unknown session save = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodPost, []byte(`{"session":"blk-unknown1234","cancel":true}`)); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"ok":false`) {
		t.Fatalf("unknown session cancel = %d %s", rec.Code, rec.Body.String())
	}
	var savedTitle, savedMD string
	session, closeSave, err := blockeditor.RegisterSave("doc-web", func(_ context.Context, req blockeditor.SaveRequest) error {
		savedTitle, savedMD = req.Title, req.Markdown
		return nil
	})
	mustErr(t, err)
	defer closeSave()
	if rec := do(http.MethodPost, []byte(fmt.Sprintf(`{"session":%q,"title":"Web Title","markdown":"# Web"}`, session))); rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || rec.Header().Get("Cache-Control") != "no-store" || savedTitle != "Web Title" || savedMD != "# Web" {
		t.Fatalf("valid save = %d %s headers=%v got=(%q,%q)", rec.Code, rec.Body.String(), rec.Header(), savedTitle, savedMD)
	}
	started, ctxCancelled := make(chan struct{}), make(chan struct{})
	cSession, closeC, err := blockeditor.RegisterSave("doc-web-cancel", func(ctx context.Context, _ blockeditor.SaveRequest) error {
		close(started)
		<-ctx.Done()
		close(ctxCancelled)
		return ctx.Err()
	})
	mustErr(t, err)
	defer closeC()
	saveDone := make(chan int, 1)
	go func() {
		saveDone <- do(http.MethodPost, []byte(fmt.Sprintf(`{"session":%q,"title":"T","markdown":"M"}`, cSession))).Code
	}()
	<-started
	if rec := do(http.MethodPost, []byte(fmt.Sprintf(`{"session":%q,"cancel":true}`, cSession))); rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true}` {
		t.Fatalf("cancel POST = %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-ctxCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel POST did not cancel in-flight handler")
	}
	<-saveDone
	if st, ok := blockeditor.Status(cSession); !ok || st.State != blockeditor.SaveCancelled {
		t.Fatalf("status after cancel POST = (%+v, %v)", st, ok)
	}
}

func runNode(t *testing.T, node, source string) ([]byte, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "harness.js")
	mustErr(t, os.WriteFile(file, []byte(source), 0o600))
	return exec.Command(node, file).CombinedOutput()
}

func TestRevisionTravelsWithTheText(t *testing.T) {
	if err := blockeditor.Validate(blockeditor.Document{ID: "d", Revision: "bad revision"}); err == nil {
		t.Error("an unsafe revision was accepted")
	}
	if err := blockeditor.Validate(blockeditor.Document{ID: "d", Revision: "12"}); err != nil {
		t.Error(err)
	}
	var based []string
	stored := "13"
	session, done, err := blockeditor.RegisterRevisionSave("d", func(_ context.Context, req blockeditor.SaveRequest) (string, error) {
		based = append(based, req.Revision)
		return stored, nil
	})
	mustErr(t, err)
	defer done()
	if got := blockeditorbind.Save(session, "12", "T", "M"); got != `{"ok":true,"revision":"13"}` {
		t.Errorf("save = %s", got)
	}
	rec := httptest.NewRecorder()
	body := fmt.Sprintf(`{"session":%q,"revision":"13","title":"T","markdown":"M2"}`, session)
	stored = "not a token"
	blockeditor.WebViewHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, blockeditor.WebViewPath, strings.NewReader(body)))
	if rec.Body.String() != `{"ok":true}` {
		t.Errorf("an unusable revision should be dropped: %s", rec.Body)
	}
	if got := blockeditorbind.Save(session, "no spaces", "T", "M"); got != `{"ok":false,"error":"invalid revision","unhandled":true}` {
		t.Errorf("save = %s", got)
	}
	if got := blockeditor.Save(session, "T", "M"); got != `{"ok":true}` {
		t.Errorf("save without a revision = %s", got)
	}
	mustErrLogIf(t, fmt.Sprint(based) != "[12 13 ]", "saves were based on %q", based)
}

const webViewPrelude = `'use strict';
const assert = require('node:assert/strict');
const vm = require('node:vm');

// The mark of the save handler in Go.
const ours = new Map([['Gofastr-Block-Editor', 'save']]);

class MockNode {
  constructor(tag) {
    this.tagName = tag.toUpperCase();
    this.children = [];
    this.attributes = {};
    this.listeners = {};
    this.style = { setProperty(k, v) { this[k] = v; } };
    this.textContent = '';
    this.value = '';
    this.checked = false;
    this.disabled = false;
    this.hidden = false;
    this.parent = null;
    this.selectionStart = 0;
    this.selectionEnd = 0;
    this.focused = false;
  }
  focus() {
    this.focused = true;
    document.activeElement = this;
  }
  setSelectionRange(start, end) {
    this.selectionStart = start;
    this.selectionEnd = end;
  }
  setAttribute(k, v) {
    this.attributes[k] = String(v);
    if (k === 'hidden') this.hidden = true;
  }
  removeAttribute(k) {
    delete this.attributes[k];
  }
  append(...nodes) {
    for (const n of nodes) {
      if (n.parent) n.parent.children = n.parent.children.filter(c => c !== n);
      n.parent = this;
      this.children.push(n);
    }
  }
  replaceChildren(...nodes) {
    for (const c of this.children) c.parent = null;
    this.children = [];
    this.append(...nodes);
  }
  remove() {
    if (this.parent) {
      this.parent.children = this.parent.children.filter(c => c !== this);
      this.parent = null;
    }
  }
  contains(node) {
    if (node === this) return true;
    return this.children.some(c => c.contains(node));
  }
  addEventListener(type, fn) {
    (this.listeners[type] ||= []).push(fn);
  }
  dispatch(type, event) {
    for (const fn of this.listeners[type] || []) fn(event);
  }
  findAll(pred) {
    const out = [];
    if (pred(this)) out.push(this);
    for (const c of this.children) out.push(...c.findAll(pred));
    return out;
  }
}

const document = {
  activeElement: null,
  visibilityState: 'visible',
  listeners: {},
  addEventListener(type, fn) { (this.listeners[type] ||= new Set()).add(fn); },
  removeEventListener(type, fn) { this.listeners[type]?.delete(fn); },
  createElement: tag => new MockNode(tag),
};
const window = {};
let fetchCalls = [];
let nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
const fetch = (url, opts) => {
  fetchCalls.push({ url, opts });
  const body = opts && opts.body ? JSON.parse(opts.body) : {};
  if (body && body.cancel === true) {
    return Promise.resolve({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
  }
  return nextFetchHandler(url, opts);
};
const context = vm.createContext({
  window, document, TextEncoder, AbortController, fetch,
  JSON, Set, Object, Array, Boolean, Number, Error, Promise, setTimeout, clearTimeout,
});
window.window = window;
vm.runInContext(require('node:fs').readFileSync('blockeditor.js', 'utf8'), context);

(async () => {
const defs = window.__gofastr_component_extension_definitions;
assert.equal(defs.length, 1);
assert.equal(defs[0].name, 'gofastr.blockeditor/v1');
assert.equal(defs[0].capabilities()['gofastr.blockeditor/v1'], 'available');
`

var cursorMoves = [][3]string{
	{"hello| world", "Well, hello world again", "Well, hello| world again"},
	{"Team| meeting", "Our Team meeting today", "Our Team| meeting today"},
	{"hello world|", "Well, hello world again", "Well, hello world| again"},
	{"hello world |", "Well, hello world again", "Well, hello world |again "},
	{"Well, hello| world again", "hello world", "hello| world"},
	{"Well,| hello world again", "hello world", "|hello world"},
	{"и|", "Привет мир", "|"},
	{"ривет|", "Привет мир", "|"},
	{"can|", "I can't", "|"},
	{"team|", "A steam boat", "|"},
	{"not now|", "a not now, not now b", "|"},
	{"A| long prefix hello world again", "hello world", "|hello world"},
	{"can|", "I can't go", "|"},
	{"Is it OK to ship today?|", "OK", "|"},
	{"no go|", "A no go or no go B", "|"},
	{"Buy milk| today", "please Buy oat milk today now", "|"},
}

func cursorMoveLiterals(open, end string) string {
	var out strings.Builder
	for _, m := range cursorMoves {
		fmt.Fprintf(&out, "%s%q, %q, %q%s, ", open, m[0], m[1], m[2], end)
	}
	return strings.TrimSuffix(out.String(), ", ")
}

func TestWebViewAdapterRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	harness := webViewPrelude + `
// 1. Document WITHOUT saveSession: Save button hidden/disabled, never fakes "Saved".
const container = new MockNode('div');
const instance = defs[0].mount(container, {
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-1',
    title: 'Initial Title',
    badge: 'DOC',
    markdown: '# Heading\n\n## Sub\n\n- [ ] Task one\n\n> [!NOTE]\n> Keep state',
  }),
  destinations: {},
}, { open: () => {} });

const titleInput = container.findAll(n => 'data-gfw-be-title' in n.attributes)[0];
const statusEl = container.findAll(n => 'data-gfw-be-status' in n.attributes)[0];
const saveBtn = container.findAll(n => 'data-gfw-be-save' in n.attributes)[0];
const toolbarEl = container.findAll(n => 'data-gfw-be-toolbar' in n.attributes)[0];
const rows = () => container.findAll(n => 'data-kind' in n.attributes);
const inputs = () => container.findAll(n => n.tagName === 'TEXTAREA');

// Accessibility attribute assertions.
assert.equal(statusEl.attributes.role, 'status');
assert.equal(statusEl.attributes['aria-live'], 'polite');
assert.equal(titleInput.attributes['aria-label'], 'Document title');
assert.equal(saveBtn.attributes['aria-label'], 'Save document');
assert.equal(toolbarEl.attributes.role, 'toolbar');
assert.equal(toolbarEl.attributes['aria-label'], 'Insert block toolbar');
assert.equal(rows()[0].attributes.role, 'heading');
assert.equal(rows()[0].attributes['aria-level'], '1');
assert.equal(rows()[1].attributes.role, 'heading');
assert.equal(rows()[1].attributes['aria-level'], '2');
assert.equal(inputs()[0].attributes['aria-label'], 'Heading 1');
assert.equal(inputs()[2].attributes['aria-label'], 'To-do item');
assert.ok(toolbarEl.children.every(btn => typeof btn.attributes['aria-label'] === 'string' && btn.attributes['aria-label'].length > 0));

// Without saveSession, save is disabled/hidden and status is NOT "Saved".
assert.equal(saveBtn.hidden, true);
assert.equal(saveBtn.disabled, true);
assert.notEqual(statusEl.textContent, 'Saved');
saveBtn.dispatch('click');
assert.equal(fetchCalls.length, 0);

// 2. Edit title -> dirty state survives same-ID update.
titleInput.value = 'Edited Title';
titleInput.dispatch('input');
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-1',
    title: 'Server Stale Title',
    markdown: '# Heading',
  }),
  destinations: {},
});
assert.equal(titleInput.value, 'Edited Title');
assert.equal(rows().length, 4);

// 3. Enter vs Shift+Enter splitting & focus restore.
const h1Input = inputs()[0];
h1Input.value = 'HelloWorld';
h1Input.selectionStart = 5;
h1Input.selectionEnd = 5;

// Shift+Enter must NOT split!
let shiftPrevented = false;
h1Input.dispatch('keydown', { key: 'Enter', shiftKey: true, isComposing: false, preventDefault: () => { shiftPrevented = true; } });
assert.equal(shiftPrevented, false);
assert.equal(rows().length, 4);

// Plain Enter splits heading into heading + paragraph and focuses new block.
let prevented = false;
h1Input.dispatch('keydown', { key: 'Enter', shiftKey: false, isComposing: false, preventDefault: () => { prevented = true; } });
assert.equal(prevented, true);
assert.equal(rows().length, 5);
assert.equal(rows()[0].attributes['data-kind'], 'heading1');
assert.equal(inputs()[0].value, 'Hello');
assert.equal(rows()[1].attributes['data-kind'], 'paragraph');
assert.equal(inputs()[1].value, 'World');
assert.equal(document.activeElement, inputs()[1]);
assert.equal(inputs()[1].selectionStart, 0);

// Enter in title focuses first block.
let titlePrevented = false;
titleInput.dispatch('keydown', { key: 'Enter', isComposing: false, preventDefault: () => { titlePrevented = true; } });
assert.equal(titlePrevented, true);
assert.equal(document.activeElement, inputs()[0]);

// 4. Slash menu open, Escape, Cancel, auto-close.
const slashMenu = container.findAll(n => n.attributes.class === 'gfw-be-slash')[0];
const paraInput = inputs()[1];
paraInput.value = '/';
paraInput.dispatch('input');
assert.equal(slashMenu.hidden, false);
paraInput.dispatch('keydown', { key: 'Escape', preventDefault: () => {} });
assert.equal(slashMenu.hidden, true);
assert.equal(document.activeElement, paraInput);

paraInput.value = '/';
paraInput.dispatch('input');
assert.equal(slashMenu.hidden, false);
container.findAll(n => 'data-slash-cancel' in n.attributes)[0].dispatch('click');
assert.equal(slashMenu.hidden, true);

paraInput.value = '/';
paraInput.dispatch('input');
assert.equal(slashMenu.hidden, false);
paraInput.value = '/more';
paraInput.dispatch('input');
assert.equal(slashMenu.hidden, true);

// 5. Go-owned SaveSession: same-origin POST to /_blockeditor/save, duplicate-save guard, generation fences, cancel reporting.
let resolveSave1;
nextFetchHandler = () => new Promise(res => { resolveSave1 = res; });
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-save',
    title: 'Saved Doc',
    markdown: '#\n\n` + "````" + `md\n` + "```" + `go\n1\n` + "```" + `\n` + "````" + `',
    saveSession: 'blk-0123456789abcdef',
  }),
  destinations: {},
});
assert.equal(saveBtn.hidden, false);
assert.equal(saveBtn.disabled, false);
assert.equal(rows().length, 2);
assert.equal(rows()[1].attributes['data-kind'], 'code');

// Enter inside code block must NOT split.
let codeEnterPrevented = false;
inputs()[1].dispatch('keydown', { key: 'Enter', shiftKey: false, isComposing: false, preventDefault: () => { codeEnterPrevented = true; } });
assert.equal(codeEnterPrevented, false);
assert.equal(rows().length, 2);

// Trigger save + concurrent duplicate click -> ONLY 1 fetch sent!
saveBtn.dispatch('click');
saveBtn.dispatch('click');
assert.equal(saveBtn.disabled, true);
assert.equal(fetchCalls.length, 1);
assert.equal(fetchCalls[0].url, '/_blockeditor/save');
assert.equal(fetchCalls[0].opts.method, 'POST');
assert.equal(fetchCalls[0].opts.redirect, 'manual');
assert.equal(fetchCalls[0].opts.credentials, 'same-origin');
assert.deepEqual({ ...JSON.parse(fetchCalls[0].opts.body), base: undefined }, {
  base: undefined,
  session: 'blk-0123456789abcdef',
  title: 'Saved Doc',
  markdown: '#\n\n` + "````" + `md\n` + "```" + `go\n1\n` + "```" + `\n` + "````" + `',
});

// Same-doc update while saving preserves in-flight save.
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-save',
    title: 'Saved Doc',
    markdown: '#\n\n` + "````" + `md\n` + "```" + `go\n1\n` + "```" + `\n` + "````" + `',
    saveSession: 'blk-0123456789abcdef',
  }),
  destinations: {},
});
assert.equal(fetchCalls[0].opts.signal.aborted, false);
resolveSave1({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(saveBtn.disabled, false);
assert.equal(statusEl.textContent, 'Saved');

// Opaque redirect and {ok:false} both fail cleanly.
nextFetchHandler = async () => ({ ok: false, status: 0, type: 'opaqueredirect' });
saveBtn.dispatch('click');
await new Promise(r => setImmediate(r));
assert.equal(saveBtn.disabled, false);
assert.equal(statusEl.textContent, 'Save failed');

nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: false, error: 'denied' }) });
saveBtn.dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(saveBtn.disabled, false);
assert.equal(statusEl.textContent, 'Save failed');

// 6. Generation fence after fetch resolves + cancelInFlightSave reports cancel POST & resets saving=false.
let resolveStaleOk;
nextFetchHandler = () => new Promise(res => { resolveStaleOk = res; });
const beforeSwitchCount = fetchCalls.length;
saveBtn.dispatch('click');
assert.equal(fetchCalls.length, beforeSwitchCount + 1);
const staleSignal = fetchCalls[fetchCalls.length - 1].opts.signal;
assert.equal(staleSignal.aborted, false);

instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-2',
    title: 'Second Doc',
    markdown: 'Fresh paragraph',
    saveSession: 'blk-fedcba9876543210',
  }),
  destinations: {},
});
assert.equal(staleSignal.aborted, true);
// Cancel POST must have been sent to Go with keepalive: true!
const cancelCall = fetchCalls[fetchCalls.length - 1];
assert.equal(cancelCall.url, '/_blockeditor/save');
assert.equal(cancelCall.opts.keepalive, true);
assert.equal(cancelCall.opts.credentials, 'same-origin');
assert.equal(cancelCall.opts.redirect, 'manual');
assert.deepEqual(JSON.parse(cancelCall.opts.body), { session: 'blk-0123456789abcdef', cancel: true });
assert.equal(saveBtn.disabled, false);

// Edit doc-2 so it is dirty, then resolve stale doc-1 fetch -> must NOT clear dirty state of doc-2!
titleInput.value = 'Edited Second Doc';
titleInput.dispatch('input');
assert.equal(statusEl.textContent, 'Unsaved changes');
resolveStaleOk({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(statusEl.textContent, 'Unsaved changes');

// Because cancelInFlightSave reset saving=false, doc-2 can now trigger its own save!
let rejectStaleErr;
nextFetchHandler = () => new Promise((_, rej) => { rejectStaleErr = rej; });
const beforeDoc2Save = fetchCalls.length;
saveBtn.dispatch('click');
assert.equal(fetchCalls.length, beforeDoc2Save + 1);
assert.equal(JSON.parse(fetchCalls[fetchCalls.length - 1].opts.body).session, 'blk-fedcba9876543210');

// 7. Generation fence in catch: transition to readOnly cancels in-flight save, stale rejection must NOT overwrite "Read only".
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-2',
    title: 'Second Doc',
    markdown: 'Fresh paragraph',
    readOnly: true,
    saveSession: 'blk-fedcba9876543210',
  }),
  destinations: {},
});
const cancelCall2 = fetchCalls[fetchCalls.length - 1];
assert.deepEqual(JSON.parse(cancelCall2.opts.body), { session: 'blk-fedcba9876543210', cancel: true });
assert.equal(statusEl.textContent, 'Read only');
rejectStaleErr(new Error('aborted'));
await new Promise(r => setImmediate(r));
assert.equal(statusEl.textContent, 'Read only');

// 8. parsePayload rejections.
const badPayloads = [
  { id: '' },
  { id: '../bad' },
  { id: 'b1', saveSession: 'https://example.com/save' },
  { id: 'b1', saveSession: 'blk-' },
  { id: 'b1', saveSession: 'blk-../bad' },
  { id: 'b1', saveSession: 'not-blk' },
  { id: 'b1', markdown: '- a\n'.repeat(2001) },
];
for (const bad of badPayloads) {
  assert.throws(() => defs[0].mount(new MockNode('div'), {
    id: 'e', name: 'gofastr.blockeditor/v1', payload: JSON.stringify(bad), destinations: {},
  }, { open: () => {} }), 'expected reject: ' + JSON.stringify(bad));
}

// 9. js-sessionchanged: changing saveSession during an active save while dirty/focused
//    cancels the prior save, preserves edits, and lets the new session save cleanly.
let resolveOldSessionSave;
nextFetchHandler = () => new Promise(res => { resolveOldSessionSave = res; });
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-session-swap',
    title: 'Session Swap',
    markdown: 'Initial body',
    saveSession: 'blk-sessionold0001',
  }),
  destinations: {},
});
titleInput.focus();
titleInput.value = 'Session Swap Dirty';
titleInput.dispatch('input');
assert.equal(statusEl.textContent, 'Unsaved changes');
const beforeSessionSwap = fetchCalls.length;
saveBtn.dispatch('click');
assert.equal(fetchCalls.length, beforeSessionSwap + 1);
const oldSessionSignal = fetchCalls[fetchCalls.length - 1].opts.signal;
assert.equal(saveBtn.disabled, true);
assert.equal(oldSessionSignal.aborted, false);

// Same document ID while dirty & focused, but rotated saveSession -> must cancel old save & preserve edits.
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-session-swap',
    title: 'Session Swap',
    markdown: 'Initial body',
    saveSession: 'blk-sessionnew0002',
  }),
  destinations: {},
});
assert.equal(oldSessionSignal.aborted, true);
const swapCancel = fetchCalls[fetchCalls.length - 1];
assert.deepEqual(JSON.parse(swapCancel.opts.body), { session: 'blk-sessionold0001', cancel: true });
assert.equal(titleInput.value, 'Session Swap Dirty');
assert.equal(saveBtn.disabled, false);
assert.equal(statusEl.textContent, 'Unsaved changes');

// Stale resolution from old session must be ignored.
resolveOldSessionSave({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(statusEl.textContent, 'Unsaved changes');

// Saving now uses the new saveSession cleanly.
nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
saveBtn.dispatch('click');
assert.equal(JSON.parse(fetchCalls[fetchCalls.length - 1].opts.body).session, 'blk-sessionnew0002');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(statusEl.textContent, 'Saved');

// 10. js-fence-json: switching documents while resp.json() is pending (after fetch resolved)
//     ignores the stale JSON resolution without overwriting status.
let resolveStaleJson;
nextFetchHandler = async () => ({
  ok: true,
  status: 200,
  type: 'basic', headers: ours,
  json: () => new Promise(res => { resolveStaleJson = res; }),
});
saveBtn.dispatch('click');
// Advance past await fetch(...) so triggerSave is now suspended at await resp.json().
await new Promise(r => setImmediate(r));
assert.equal(typeof resolveStaleJson, 'function');

instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-after-json-fence',
    title: 'Fresh Doc',
    markdown: 'Body',
    saveSession: 'blk-jsonfence0003',
  }),
  destinations: {},
});
titleInput.value = 'Dirty Fresh Doc';
titleInput.dispatch('input');
assert.equal(statusEl.textContent, 'Unsaved changes');

resolveStaleJson({ ok: true });
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(statusEl.textContent, 'Unsaved changes');

// 11. Revisions: a clean editor shows newer text, a dirty one keeps its own.
const show = (revision, markdown, title = 'Shared') => instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({ id: 'doc-shared', revision, title, markdown, saveSession: 'blk-revision0001' }),
  destinations: {},
});
const areas = () => container.findAll(n => n.tagName === 'TEXTAREA');
const settle = async () => { for (let i = 0; i < 4; i++) await new Promise(r => setImmediate(r)); };
const lastSave = () => JSON.parse(fetchCalls[fetchCalls.length - 1].opts.body);
nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true, revision: 'r4' }) });
show('r1', 'One\n\nTwo');
areas()[1].focus();
areas()[1].setSelectionRange(2, 2);
show('r2', 'Zero\n\nOne\n\nTwo');
assert.deepEqual(areas().map(a => a.value), ['Zero', 'One', 'Two']);
assert.equal(document.activeElement, areas()[2]);
assert.equal(areas()[2].selectionStart, 2);
assert.equal(statusEl.textContent, 'Saved');
areas()[2].value = 'Two mine';
areas()[2].dispatch('input', {});
show('r3', 'Theirs');
assert.equal(areas()[2].value, 'Two mine');
assert.equal(statusEl.textContent, 'Newer version available');
saveBtn.dispatch('click');
assert.equal(lastSave().revision, 'r2');
await settle();
assert.equal(statusEl.textContent, 'Saved');
saveBtn.dispatch('click');
assert.equal(lastSave().revision, 'r4');
await settle();
// A save that landed without an answer: the app sends the same text back.
areas()[0].value = 'Landed';
areas()[0].dispatch('input', {});
show('r5', 'Landed\n\nOne\n\nTwo mine');
assert.equal(statusEl.textContent, 'Saved');
saveBtn.dispatch('click');
assert.equal(lastSave().revision, 'r5');
await settle();
assert.throws(() => show('bad revision', 'x'));
// A space or a new paragraph is not lost while someone is between two words.
const tick = () => new Promise(r => setTimeout(r, 5));
const values = () => areas().map(a => a.value);
const caret = i => [document.activeElement === areas()[i], areas()[i].selectionStart];
const type = (i, value) => { areas()[i].focus(); areas()[i].value = value; areas()[i].setSelectionRange(value.length, value.length); areas()[i].dispatch('input', {}); };
for (const [name, space] of [['full-width', '\u3000'], ['no-break', '\u00a0']]) {
  show(name + '-before', '東京');
  type(0, '東京' + space);
  assert.equal(statusEl.textContent, 'Saved');
  show(name + '-after', '見出し\n\n東京');
  await tick();
  assert.deepEqual(values(), ['見出し', '東京' + space]);
  assert.deepEqual(caret(1), [true, 3]);
  type(1, '東京' + space + '駅');
  saveBtn.dispatch('click');
  assert.equal(lastSave().markdown, '見出し\n\n東京' + space + '駅');
  await settle();
}
show('emoji', '👍👎');
areas()[0].focus();
areas()[0].setSelectionRange(2, 2);
show('emoji-2', '👎');
assert.deepEqual(caret(0), [true, 0]);
document.activeElement = null;
show('emoji-3', 'xxab');
areas()[0].focus();
areas()[0].setSelectionRange(3, 3);
show('emoji-4', 'xx👍');
assert.deepEqual(values(), ['xx👍']);
assert.deepEqual(caret(0), [true, 2]);
document.activeElement = null;
// What someone else ticked or changed the kind or language of is not put back.
for (const [i, [old, next]] of [['- [ ] Milk', '- [x] Milk'], ['- Milk', '- [ ] Milk'], ['# Milk', '## Milk'], ['\x60\x60\x60go\nx\n\x60\x60\x60', '\x60\x60\x60js\nx\n\x60\x60\x60']].entries()) {
  show('kind-' + i, old);
  show('kind-' + i + '-2', next);
  saveBtn.dispatch('click');
  assert.equal(lastSave().markdown, next);
  await settle();
}
// The paragraph being typed in is found by its text, also beside a new one.
for (const [name, next, shown, at] of [
  ['changed', 'New\n\nQQAB', ['New', 'QQAB '], 1],
  ['changed-below', 'ABQQ\n\nNew', ['ABQQ ', 'New'], 0],
  ['around', 'New\n\na AB c', ['New', 'a AB c '], 1],
  ['far-longer', 'some AB more', ['', 'some AB more'], 0],
  ['inside', 'someABmore', ['', 'someABmore'], 0],
  ['deleted', 'New', ['', 'New'], 0],
  ['list', '1. New\n2. Newer', ['', 'New', 'Newer'], 0],
]) {
  show(name, 'AB');
  type(0, 'AB ');
  show(name + '-2', next);
  await tick();
  assert.deepEqual(values(), shown, name);
  assert.equal(document.activeElement, areas()[at], name);
  type(at, areas()[at].value + 'W');
  saveBtn.dispatch('click');
  assert.equal(lastSave().markdown, name === 'deleted' ? 'W\n\nNew' : name === 'inside' ? 'W\n\nsomeABmore' : name === 'far-longer' ? 'W\n\nsome AB more' : name === 'list' ? 'W\n\n1. New\n2. Newer' : next.replace('QQAB', 'QQAB W').replace('ABQQ', 'ABQQ W').replace('AB c', 'AB c W'), name);
  await settle();
  document.activeElement = null;
}
// With words added or removed on both sides, the cursor stays at its own word.
// Where that would be a guess, what is typed next gets its own paragraph.
for (const [i, [before, next, after]] of [` + cursorMoveLiterals("[", "]") + `].entries()) {
  const at = before.indexOf('|');
  show('move-' + i, before.replace('|', '').trim());
  type(0, before.replace('|', ''));
  areas()[0].setSelectionRange(at, at);
  show('move-' + i + '-2', next);
  await tick();
  assert.equal(document.activeElement, areas()[0], before);
  const area = areas()[0], from = area.selectionStart;
  assert.equal(area.value.slice(0, from) + '|' + area.value.slice(from), after, before + ' in ' + next);
  document.activeElement = null;
}
// One letter in common does not make it the same paragraph.
show('unlike', 'Team plan');
type(0, 'Team plan ');
show('unlike-2', 'Tour of duty');
await tick();
assert.deepEqual(values(), ['', 'Tour of duty']);
document.activeElement = null;
// Between two list items an empty paragraph would start the list over, so it goes below.
show('numbered', '1. One\n2. AB\n3. Three');
type(1, 'AB ');
show('numbered-2', '1. One\n2. Three');
await tick();
assert.deepEqual(values(), ['One', 'Three', '']);
assert.equal(document.activeElement, areas()[2]);
document.activeElement = null;
show('s1', 'One\n\nTwo');
type(1, 'Two ');
assert.equal(statusEl.textContent, 'Saved');
show('s2', 'Zero\n\nOne\n\nTwo');
await tick();
assert.deepEqual(values(), ['Zero', 'One', 'Two ']);
assert.deepEqual(caret(2), [true, 4]);
assert.equal(statusEl.textContent, 'Saved');
show('s2b', 'Zero\n\nOne\n\nOh Two');
assert.deepEqual(values(), ['Zero', 'One', 'Oh Two ']);
assert.deepEqual(caret(2), [true, 7]);
type(2, 'Oh Two\n');
show('s2br', 'Zero\n\nOne\n\nOh Two\n\n');
assert.deepEqual(caret(2), [true, 7]);
show('s2br2', 'Zero\n\nOne more\n\nTwo');
assert.deepEqual(values(), ['Zero', 'One more', 'Two\n']);
assert.deepEqual(caret(2), [true, 4]);
type(2, 'Two');
show('s2st', 'One\n\nTwo');
type(0, ' One');
areas()[0].setSelectionRange(1, 1);
show('s2st2', 'Zero\n\nOne\n\nTwo');
assert.deepEqual(values(), ['Zero', ' One', 'Two']);
assert.deepEqual(caret(1), [true, 1]);
show('s2st3', 'Zero\n\nOne more\n\nTwo');
assert.deepEqual(values(), ['Zero', ' One more', 'Two']);
assert.deepEqual(caret(1), [true, 1]);
for (const [text, index, typed] of [['# Big\n\nEnd', 0, 'Big '], ['- [ ] Milk\n- [ ] Eggs', 0, 'Milk '], ['> A\n> B\n\nEnd', 0, 'A \nB'], ['Mid\n\nEnd', 0, 'Mid\n']]) {
  show('m' + typed.length, text);
  type(index, typed);
  assert.equal(statusEl.textContent, 'Saved', typed);
  show('n' + typed.length, 'Zero\n\n' + text);
  await tick();
  assert.equal(values()[index + 1], typed);
  assert.deepEqual(caret(index + 1), [true, typed.length]);
  assert.equal(statusEl.textContent, 'Saved', typed);
}
show('q1', '> One\n> Two');
type(0, 'One \nTwo');
areas()[0].setSelectionRange(4, 4);
show('q2', '> One\n> Two more');
assert.deepEqual(values(), ['One \nTwo more']);
assert.deepEqual(caret(0), [true, 4]);
show('q3', '> Zero\n> One\n> Two more');
assert.deepEqual(values(), ['Zero\nOne \nTwo more']);
assert.deepEqual(caret(0), [true, 9]);
assert.equal(statusEl.textContent, 'Saved');
// A long quote is not searched once for every line.
const many = Array.from({ length: 8000 }, (_, i) => 'Line ' + i);
const quoted = lines => lines.map(line => '> ' + line).join('\n');
document.activeElement = null;
show('q6', quoted(many));
type(0, many.join(' \n'));
const began = Date.now();
show('q7', quoted([...many, 'more']));
assert.ok(Date.now() - began < 5000, 'a long quote took ' + (Date.now() - began) + ' ms');
assert.equal(values()[0], many.join(' \n') + '\nmore');
document.activeElement = null;
show('q4', 'One');
type(0, 'One\n');
show('q5', '> One');
assert.deepEqual(values(), ['One']);
assert.equal(statusEl.textContent, 'Saved');
document.activeElement = null;
show('n1', 'One\n\nTwo');
type(0, 'One');
areas()[0].dispatch('keydown', { key: 'Enter' });
assert.equal(values().length, 3);
show('n2', '1. One\n2. Two');
assert.deepEqual(values(), ['One', 'Two', '']);
assert.equal(statusEl.textContent, 'Saved');
document.activeElement = null;
show('s2c', 'Zero\n\nOne\n\nTwo');
type(1, 'One ');
areas()[2].focus();
areas()[2].setSelectionRange(3, 3);
areas()[2].dispatch('keydown', { key: 'Enter' });
assert.equal(values().length, 4);
show('s3', 'One\n\nTwo more\n\nLast');
assert.deepEqual(values().map(v => v.trim()), ['One', 'Two more', '', 'Last']);
assert.equal(caret(2)[0], true);
show('s3b', 'Zero\n\nOne\n\nTwo');
await tick();
assert.equal(values().length, 4);
// Undoing the edit shows the text that waited.
type(3, 'Four');
document.activeElement = null;
show('s4', 'Fresh');
show('s5', 'Fresh\n\nText');
assert.equal(values().length, 4);
type(3, '');
document.activeElement = null;
container.children[0].dispatch('focusout', {});
await tick();
assert.deepEqual(values(), ['Fresh', 'Text']);
// Text that arrives during a save is not forgotten when the save finishes.
nextFetchHandler = async () => { show('s8', 'After the save'); return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true, revision: 's7' }) }; };
type(1, 'Text mine');
document.activeElement = null;
saveBtn.dispatch('click');
await settle();
await tick();
assert.deepEqual(values(), ['After the save']);
assert.equal(statusEl.textContent, 'Saved');
// Nor when the save is refused, or never reaches the app.
nextFetchHandler = async () => { show('s9', 'After a refusal'); return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: false }) }; };
saveBtn.dispatch('click');
await settle();
await tick();
assert.deepEqual(values(), ['After a refusal']);
nextFetchHandler = async () => { show('s10', 'After a failure'); throw new Error('offline'); };
saveBtn.dispatch('click');
await settle();
await tick();
assert.deepEqual(values(), ['After a failure']);
// The save's own text is not a newer version, even with more typed since.
type(0, 'Mine');
nextFetchHandler = async () => { type(0, 'Mine too'); show('s11', 'Mine'); return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true, revision: 's11' }) }; };
saveBtn.dispatch('click');
await settle();
await tick();
assert.deepEqual(values(), ['Mine too']);
assert.equal(statusEl.textContent, 'Unsaved changes');
type(0, 'Mine');
document.activeElement = null;
// A late answer does not undo a newer revision of the same text.
const answerAfter = (refresh, revision) => async () => { refresh(); return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true, revision }) }; };
show('w1', 'One');
type(0, 'One x');
nextFetchHandler = answerAfter(() => show('w3', 'One x'), 'w2');
saveBtn.dispatch('click');
await settle();
nextFetchHandler = answerAfter(() => {}, 'w4');
saveBtn.dispatch('click');
assert.equal(lastSave().revision, 'w3');
await settle();
// Another device undoing the save before its answer arrives is not hidden.
type(0, 'One y');
nextFetchHandler = answerAfter(() => show('w6', 'One x'), 'w5');
saveBtn.dispatch('click');
await settle();
await tick();
assert.deepEqual(values(), ['One x']);
assert.equal(statusEl.textContent, 'Saved');
document.activeElement = null;
nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
// The cursor stays with its paragraph, keeps a selection, and skips dividers.
show('u1', 'One\n\nTwo');
areas()[1].focus();
areas()[1].setSelectionRange(1, 3);
show('u2', 'Zero\n\nOne\n\nTwo');
assert.deepEqual(caret(2), [true, 1]);
assert.equal(areas()[2].selectionEnd, 3);
show('u3', 'Zero\n\nOne\n\nTwo more\n\nEnd');
assert.deepEqual(caret(2), [true, 1]);
// Text added before the cursor moves it along.
show('u3a', 'Zero\n\nOne\n\nAlso Two more\n\nEnd');
assert.deepEqual(caret(2), [true, 6]);
show('u4', 'Zero\n\nOne\n\n---');
assert.ok(areas().includes(document.activeElement));
// An open suggestion sheet keeps the text it was opened for.
document.activeElement = null;
const withPeople = (revision, markdown) => instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-shared', revision, title: 'Shared', markdown, saveSession: 'blk-revision0001',
    triggers: [{ prefix: '@', label: 'People', presentation: 'sheet', items: [{ id: 'p1', label: 'Alice', insertText: '@Alice' }] }],
    toolbarActions: [{ id: 'mention', label: 'Mention', triggerPrefix: '@' }],
  }),
  destinations: {},
});
withPeople('v1', 'Before');
const sheet = container.findAll(n => 'data-gfw-be-sheet-host' in n.attributes)[0];
toolbarEl.children[0].dispatch('click');
assert.equal(sheet.hidden, false);
document.activeElement = null;
withPeople('v2', 'Behind the sheet');
await tick();
assert.equal(sheet.hidden, false);
assert.deepEqual(values(), ['Before']);
assert.equal(statusEl.textContent, 'Newer version available');
sheet.findAll(n => n.tagName === 'BUTTON')[0].dispatch('click');
document.activeElement = null;
await tick();
assert.equal(sheet.hidden, true);
assert.deepEqual(values(), ['Behind the sheet']);
titleInput.focus();
titleInput.setSelectionRange(2, 2);
show('u5', 'Zero', 'Shared more');
assert.equal(titleInput.selectionStart, 2);
document.activeElement = null;

// 12. Dispose while saving reports cancel to Go.
let resolveDisposeSave;
nextFetchHandler = () => new Promise(res => { resolveDisposeSave = res; });
instance.update({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-3',
    title: 'Dispose Doc',
    markdown: 'Body',
    saveSession: 'blk-dispose1234',
  }),
  destinations: {},
});
saveBtn.dispatch('click');
instance.dispose();
const disposeCancel = fetchCalls[fetchCalls.length - 1];
assert.deepEqual(JSON.parse(disposeCancel.opts.body), { session: 'blk-dispose1234', cancel: true });
assert.equal(container.children.length, 0);
resolveDisposeSave({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) });
await new Promise(r => setImmediate(r));
})().catch(err => { console.error(err); process.exit(1); });
`
	if output, err := runNode(t, node, harness); err != nil {
		t.Fatalf("WebView adapter test: %v\n%s", err, output)
	}
}

func TestWebViewSavesByItself(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	harness := webViewPrelude + `
let timers = [];
let delay = 0;
context.setTimeout = (fn, ms) => { if (!ms) return setTimeout(fn, 0); delay = ms; timers.push(fn); return fn; };
context.clearTimeout = fn => { timers = timers.filter(t => t !== fn); };
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise(r => setImmediate(r)); };
const fire = async () => { const due = timers; timers = []; due.forEach(fn => fn()); await settle(); };
const answer = (ok, revision) => async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok, revision }) });
const component = doc => ({
  id: 'editor', name: 'gofastr.blockeditor/v1', destinations: {},
  payload: JSON.stringify({ title: 'T', saveSession: 'blk-auto0001', autoSave: true, ...doc }),
});
let container, instance;
const open = doc => { container = new MockNode('div'); instance = defs[0].mount(container, component(doc), {}); };
const area = () => container.findAll(n => n.tagName === 'TEXTAREA')[0];
const status = () => container.findAll(n => 'data-gfw-be-status' in n.attributes)[0].textContent;
const live = () => container.findAll(n => 'data-gfw-be-status' in n.attributes)[0].attributes['aria-live'];
const save = () => container.findAll(n => 'data-gfw-be-save' in n.attributes)[0].dispatch('click');
const type = value => { area().value = value; area().setSelectionRange(value.length, value.length); area().dispatch('input', {}); };
let bases = [];
let numbers = [];
const bodies = () => {
  const sent = fetchCalls.map(c => JSON.parse(c.opts.body));
  fetchCalls = [];
  for (const [id, number] of sent.filter(b => b.base).map(b => b.base.split('.'))) {
    assert.ok(id && Number(number) > 0, 'every save has an ID and a number');
  }
  bases = sent.map(b => (b.base || '').split('.')[0]);
  numbers = sent.map(b => Number((b.base || '').split('.')[1]));
  return sent.map(({ base, ...b }) => b);
};

// One save follows a pause, not every key.
open({ id: 'd1', revision: 'r1', markdown: 'One' });
assert.equal(timers.length, 0);
type('One t');
type('One tw');
assert.equal(timers.length, 1);
nextFetchHandler = answer(true, 'r2');
await fire();
assert.deepEqual(bodies(), [{ session: 'blk-auto0001', revision: 'r1', title: 'T', markdown: 'One tw' }]);
assert.equal(status(), 'Saved');
assert.equal(live(), 'off');
assert.equal(timers.length, 0);
// Text typed during a save is saved after it.
let release;
nextFetchHandler = () => new Promise(r => { release = r; });
type('One two');
await fire();
type('One two three');
assert.equal(timers.length, 0);
release(await answer(true, 'r3')());
await settle();
nextFetchHandler = answer(true, 'r4');
await fire();
assert.deepEqual(bodies().map(b => [b.revision, b.markdown]), [['r2', 'One two'], ['r3', 'One two three']]);
// A failed save is tried again by itself, and at once after a change or a refresh.
nextFetchHandler = async () => { throw new Error('offline'); };
type('Offline');
await fire();
assert.equal(status(), 'Save failed');
assert.equal(live(), 'polite');
const waits = [delay];
for (let i = 0; i < 5; i++) {
  assert.equal(timers.length, 1);
  await fire();
  waits.push(delay);
  assert.equal(status(), 'Save failed');
  assert.equal(live(), 'off');
}
assert.deepEqual(waits, [5000, 10000, 20000, 40000, 60000, 60000]);
save();
await settle();
assert.equal(delay, 5000);
assert.equal(live(), 'polite');
assert.deepEqual(new Set(bodies().map(b => b.markdown)), new Set(['Offline']));
instance.update(component({ id: 'd1', revision: 'r4', markdown: 'One two three' }));
assert.equal(timers.length, 1);
assert.equal(delay, 1000);
nextFetchHandler = answer(true, 'r5');
await fire();
assert.deepEqual(bodies().map(b => b.revision), ['r4']);
assert.equal(status(), 'Saved');
assert.equal(timers.length, 0);
// Text typed during a save that fails is tried after the usual pause.
let fail;
nextFetchHandler = () => new Promise((_, r) => { fail = r; });
type('Slow');
await fire();
type('Slow and more');
fail(new Error('offline'));
await settle();
assert.equal(status(), 'Save failed');
assert.equal(timers.length, 1);
assert.equal(delay, 1000);
nextFetchHandler = async () => { throw new Error('offline'); };
await fire();
assert.equal(timers.length, 1);
assert.equal(delay, 10000);
assert.deepEqual(bodies().map(b => b.markdown), ['Slow', 'Slow and more']);
// Turning AutoSave off still saves what was typed before, and nothing after that.
type('Switched');
instance.update(component({ id: 'd1', revision: 'r5', markdown: 'Offline', autoSave: false }));
assert.equal(timers.length, 1);
nextFetchHandler = answer(true, 'r6');
await fire();
assert.deepEqual(bodies().map(b => b.markdown), ['Switched']);
type('Switched off');
assert.equal(timers.length, 0);
instance.update(component({ id: 'd1', revision: 'r6', markdown: 'Switched' }));
assert.equal(timers.length, 1);
// Refused text waits for the reader.
nextFetchHandler = async () => { instance.update(component({ id: 'd1', revision: 'r9', markdown: 'Theirs' })); return answer(false)(); };
type('Mine');
await fire();
type('Mine too');
assert.equal(timers.length, 0);
bodies();
// A new save session cancels the save, so the same text is saved again.
open({ id: 'd6', revision: 'r1', markdown: 'One' });
nextFetchHandler = () => new Promise(() => {});
type('Kept');
await fire();
nextFetchHandler = answer(true, 'r2');
instance.update(component({ id: 'd6', revision: 'r1', markdown: 'One', saveSession: 'blk-auto0003' }));
assert.equal(timers.length, 1);
await fire();
assert.deepEqual(bodies().filter(b => !b.cancel).map(b => [b.session, b.markdown]), [['blk-auto0001', 'Kept'], ['blk-auto0003', 'Kept']]);
assert.equal(status(), 'Saved');
// Hiding the page saves at once.
nextFetchHandler = answer(true, 'r2');
open({ id: 'd2', revision: 'r1', markdown: 'One' });
type('Hidden');
document.visibilityState = 'hidden';
document.listeners.visibilitychange.forEach(fn => fn());
document.visibilityState = 'visible';
await settle();
assert.deepEqual(bodies().filter(b => b.markdown === 'Hidden').length, 1);
await fire();
bodies();
// Closing hands over unsaved text.
type('Left');
instance.dispose();
await settle();
assert.deepEqual(bodies(), [{ session: 'blk-auto0001', revision: 'r2', title: 'T', markdown: 'Left', leave: true }]);
await fire();
assert.deepEqual(bodies(), []);
// So does showing another document, after the save in flight.
open({ id: 'd3', revision: 'r1', markdown: 'One' });
type('First');
nextFetchHandler = () => new Promise(r => { release = r; });
save();
type('First and more');
instance.update(component({ id: 'd4', markdown: 'Other', saveSession: 'blk-auto0002' }));
assert.equal(area().value, 'Other');
await settle();
assert.equal(fetchCalls.length, 1);
nextFetchHandler = answer(true);
release(await answer(true, 'r2')());
await settle();
assert.deepEqual(bodies()[1], { session: 'blk-auto0001', revision: 'r2', title: 'T', markdown: 'First and more', leave: true });
assert.equal(status(), 'Saved');
// Closing during a save of the same text sends nothing else, and no cancel.
type('Same');
nextFetchHandler = () => new Promise(r => { release = r; });
save();
instance.dispose();
release(await answer(true, 'r3')());
await settle();
assert.equal(bodies().length, 1);
// A draft opens as unsaved text.
nextFetchHandler = answer(true, 'r2');
open({ id: 'd5', revision: 'r1', markdown: 'Saved text', draft: { title: 'T2', markdown: 'Kept' } });
assert.equal(area().value, 'Kept');
assert.equal(status(), 'Unsaved changes');
await fire();
assert.deepEqual(bodies(), [{ session: 'blk-auto0001', revision: 'r1', title: 'T2', markdown: 'Kept' }]);

const offline = async () => { throw new Error('offline'); };
const refresh = doc => instance.update(component(doc));
// A draft keeps the revision it started from until it is saved.
nextFetchHandler = answer(false);
open({ id: 'e1', revision: 'r1', markdown: 'Theirs', draft: { title: 'T', markdown: 'Mine' } });
refresh({ id: 'e1', revision: 'r2', markdown: 'Theirs' });
assert.equal(status(), 'Newer version available');
save();
await settle();
assert.deepEqual(bodies().map(b => b.revision), ['r1']);
// Text that was stored without an answer is recognised when the app sends it.
open({ id: 'e2', revision: 'r1', markdown: 'One' });
nextFetchHandler = offline;
type('One two');
await fire();
type('One two three');
refresh({ id: 'e2', revision: 'r2', markdown: 'One two' });
assert.equal(status(), 'Unsaved changes');
nextFetchHandler = answer(true, 'r3');
await fire();
assert.deepEqual(bodies().map(b => [b.revision, b.markdown]), [['r1', 'One two'], ['r2', 'One two three']]);
assert.notEqual(bases[0], bases[1]);
// Until then every try names the same start, so Go can tell what was stored.
nextFetchHandler = offline;
type('Four');
await fire();
type('Four five');
await fire();
bodies();
assert.equal(bases.length, 2);
assert.equal(bases[0], bases[1]);
timers = [];
// Text the app changed while storing it is not replaced by the next save.
open({ id: 'e3', revision: 'r1', markdown: 'One' });
nextFetchHandler = answer(true, 'r2');
type('Mine');
await fire();
type('Mine and more');
refresh({ id: 'e3', revision: 'r2', markdown: 'Mine\n\nTheirs' });
assert.equal(status(), 'Newer version available');
nextFetchHandler = answer(false);
save();
await settle();
assert.deepEqual(bodies().map(b => b.revision), ['r1', 'r1']);
type('Mine');
await new Promise(r => setTimeout(r, 5));
assert.equal(area().value, 'Mine');
assert.equal(container.findAll(n => n.tagName === 'TEXTAREA').length, 2);
// An old document does not bring back text a save has replaced.
open({ id: 'e4', revision: 'r1', markdown: 'One' });
nextFetchHandler = answer(true, 'r2');
type('Two');
await fire();
refresh({ id: 'e4', revision: 'r1', markdown: 'One' });
assert.equal(area().value, 'Two');
instance.dispose();
open({ id: 'e4', revision: 'r1', markdown: 'One' });
assert.equal(area().value, 'Two');
assert.equal(status(), 'Saved');
bodies();
type('Three');
await fire();
assert.deepEqual(bodies().map(b => b.revision), ['r2']);
instance.dispose();
open({ id: 'e4', revision: 'r7', markdown: 'Theirs' });
assert.equal(area().value, 'Theirs');
// The last text of a closed editor is tried until the app answers.
type('Last');
nextFetchHandler = offline;
delay = 0;
instance.dispose();
await settle();
assert.equal(delay, 5000);
await fire();
assert.equal(delay, 10000);
assert.deepEqual(bodies().map(b => [b.revision, b.markdown, b.leave]), [['r7', 'Last', true], ['r7', 'Last', true]]);
// Opening the document again shows it, and takes over saving it.
open({ id: 'e4', revision: 'r7', markdown: 'Theirs' });
assert.equal(area().value, 'Last');
assert.equal(status(), 'Unsaved changes');
const leavingBase = bases[0];
const leavingNumber = numbers[0];
assert.equal(numbers[1], leavingNumber, 'a new try of the same text keeps its number');
nextFetchHandler = answer(true, 'r8');
await fire();
assert.deepEqual(bodies().map(b => [b.revision, b.markdown]), [['r7', 'Last']], 'the closed editor has stopped');
assert.equal(bases[0], leavingBase);
assert.ok(numbers[0] > leavingNumber, 'a later save has a higher number');
// Text the handler got and refused is the handler's to keep.
for (const [unhandled, shown] of [[undefined, 'Theirs'], [true, 'Refused']]) {
  open({ id: 'e5', revision: 'r1', markdown: 'Theirs' });
  type('Refused');
  nextFetchHandler = async () => ({ ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: false, unhandled }) });
  timers = [];
  instance.dispose();
  await settle();
  assert.equal(timers.length, 0);
  open({ id: 'e5', revision: 'r1', markdown: 'Theirs' });
  assert.equal(area().value, shown);
}
// Losing the save session hands the text over while it still can.
bodies();
nextFetchHandler = answer(true, 'r2');
open({ id: 'e6', revision: 'r1', markdown: 'One' });
type('Before');
refresh({ id: 'e6', revision: 'r1', markdown: 'One', saveSession: '' });
await settle();
assert.deepEqual(bodies().map(b => [b.markdown, b.leave]), [['Before', true]]);
timers = [];
// Without a revision, text that changed during an outage is not replaced by a new try.
open({ id: 'e7', markdown: 'One' });
nextFetchHandler = offline;
type('Mine');
await fire();
refresh({ id: 'e7', markdown: 'Theirs' });
assert.equal(status(), 'Newer version available');
await fire();
assert.equal(bodies().length, 1);
timers = [];
// Closes an editor of doc with unsaved text while the app cannot be reached.
const abandon = async (doc, text) => {
  nextFetchHandler = offline;
  open(doc);
  type(text);
  instance.dispose();
  await settle();
  timers = [];
  bodies();
};
// Unsent text keeps the revision it started from, so newer text is not replaced.
await abandon({ id: 'f1', revision: 'r1', markdown: 'One' }, 'Mine');
open({ id: 'f1', revision: 'r2', markdown: 'Theirs' });
assert.equal(area().value, 'Mine');
assert.equal(status(), 'Newer version available');
assert.equal(live(), 'polite');
await fire();
assert.deepEqual(bodies().map(b => [b.revision, b.markdown]), [['r1', 'Mine']]);
// It never shows in another session, which can belong to someone else.
await abandon({ id: 'f2', revision: 'r1', markdown: 'One' }, 'Secret');
open({ id: 'f2', revision: 'r1', markdown: 'One', saveSession: 'blk-auto0009' });
assert.equal(area().value, 'One');
// Text typed onto a draft wins over the draft.
await abandon({ id: 'f3', revision: 'r1', markdown: 'Theirs', draft: { title: 'T', markdown: 'A draft' } }, 'A draft NEW');
open({ id: 'f3', revision: 'r1', markdown: 'Theirs', draft: { title: 'T', markdown: 'A draft' } });
assert.equal(area().value, 'A draft NEW');
assert.equal(status(), 'Unsaved changes');
// More blocks than an editor takes are all kept.
const long = 'Long\n\nx' + '\n\nx'.repeat(2000);
await abandon({ id: 'f4', revision: 'r1', markdown: 'One' }, long);
open({ id: 'f4', revision: 'r1', markdown: 'One' });
nextFetchHandler = answer(true, 'r2');
await fire();
assert.deepEqual(bodies().map(b => b.markdown), [long]);
// The last save of a closing editor is known to the next one.
open({ id: 'f5', revision: 'r1', markdown: 'One' });
type('Two');
instance.dispose();
await settle();
bodies();
open({ id: 'f5', revision: 'r1', markdown: 'One' });
assert.equal(area().value, 'Two');
assert.equal(status(), 'Saved');
// An answer that arrives after that of a later save does not undo that save.
open({ id: 'g1', revision: 'r1', markdown: 'One' });
type('AB');
nextFetchHandler = () => new Promise(r => { release = r; });
save();
instance.dispose();
open({ id: 'g1', revision: 'r2', markdown: 'AB' });
nextFetchHandler = answer(true, 'r3');
type('ABC');
await fire();
release(await answer(true, 'r2')());
await settle();
refresh({ id: 'g1', revision: 'r3', markdown: 'ABC' });
assert.equal(area().value, 'ABC');
for (const [revision, markdown] of [['r1', 'One'], ['r2', 'AB'], ['r3', 'ABC']]) {
  instance.dispose();
  open({ id: 'g1', revision, markdown });
  assert.equal(area().value, 'ABC', 'opened from ' + revision);
}
bodies();
// Only the save handler's own answer says that it got the text.
for (const [code, headers] of [[401, new Map()], [429, new Map()], [200, new Map()], [403, undefined]]) {
  const id = 'f6-' + code;
  open({ id, revision: 'r1', markdown: 'One' });
  type('Mine');
  nextFetchHandler = async () => ({ ok: code === 200, status: code, type: 'basic', headers, json: async () => ({ ok: code === 200 }) });
  timers = [];
  instance.dispose();
  await settle();
  assert.equal(timers.length, 1, code + ' is tried again');
  open({ id, revision: 'r1', markdown: 'One' });
  assert.equal(area().value, 'Mine', code + ' keeps the text');
}
bodies();
timers = [];
// A failed save may have been stored, so going back to the old text is a change.
open({ id: 'f7', revision: 'r1', markdown: 'One' });
nextFetchHandler = offline;
type('One two');
await fire();
type('One');
assert.equal(status(), 'Unsaved changes');
nextFetchHandler = answer(true, 'r3');
await fire();
assert.deepEqual(bodies().map(b => b.markdown), ['One two', 'One']);
assert.equal(status(), 'Saved');
// So is closing then, and opening again.
nextFetchHandler = offline;
type('One two');
await fire();
type('One');
instance.dispose();
await settle();
assert.deepEqual(bodies().map(b => [b.markdown, b.leave]), [['One two', undefined], ['One', true]]);
timers = [];
await abandon({ id: 'f9', revision: 'r1', markdown: 'One' }, 'Mine');
open({ id: 'f9', revision: 'r1', markdown: 'One' });
type('One');
assert.equal(status(), 'Unsaved changes');
timers = [];
// Until the app sends that text.
open({ id: 'f10', markdown: 'One' });
nextFetchHandler = offline;
type('Mine');
await fire();
refresh({ id: 'f10', markdown: 'Mine' });
assert.equal(status(), 'Saved');
timers = [];
bodies();
// Unless newer text waits, which then shows.
nextFetchHandler = answer(false);
open({ id: 'f8', revision: 'r1', markdown: 'One' });
type('Mine');
await fire();
refresh({ id: 'f8', revision: 'r2', markdown: 'Theirs' });
assert.equal(status(), 'Newer version available');
type('One');
await new Promise(r => setTimeout(r, 5));
assert.equal(area().value, 'Theirs');
assert.equal(status(), 'Saved');
assert.equal(timers.length, 0);
})().catch(err => { console.error(err); process.exit(1); });
`
	if output, err := runNode(t, node, harness); err != nil {
		t.Fatalf("WebView save test: %v\n%s", err, output)
	}
}

func TestWebViewShowsKnownLinksAsLabels(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	harness := webViewPrelude + `
const settle = async () => { for (let i = 0; i < 5; i++) await new Promise(r => setImmediate(r)); };
const al = '[@Al](/p/1)';
const component = doc => ({
  id: 'editor', name: 'gofastr.blockeditor/v1', destinations: {},
  payload: JSON.stringify({ id: 'd1', title: 'T', saveSession: 'blk-tokens01', tokens: [{ label: '@Al', text: al }, { label: 'ENG-1', text: '[ENG-1](/t/1)', tint: '#FF0000' }], ...doc }),
});
const container = new MockNode('div');
const instance = defs[0].mount(container, component({ revision: 'r1', markdown: 'One\n\nHi ' + al + ', see [ENG-1](/t/1)!' }), {});
const areas = () => container.findAll(n => n.tagName === 'TEXTAREA');
const status = () => container.findAll(n => 'data-gfw-be-status' in n.attributes)[0].textContent;
const body = () => JSON.parse(fetchCalls[fetchCalls.length - 1].opts.body);
const save = async () => { container.findAll(n => 'data-gfw-be-save' in n.attributes)[0].dispatch('click'); await settle(); };
assert.equal(areas()[1].value, 'Hi @Al, see ENG-1!');
assert.equal(status(), 'Saved');
areas()[1].focus();
areas()[1].value = 'Hi @Al, see ENG-1!?';
areas()[1].setSelectionRange(19, 19);
areas()[1].dispatch('input', {});
await save();
assert.equal(body().markdown, 'One\n\nHi ' + al + ', see [ENG-1](/t/1)!?');
// The cursor keeps its place in a block another device changed.
instance.update(component({ revision: 'r2', markdown: 'One\n\nHi ' + al + ', see [ENG-1](/t/1)!? Yes' }));
assert.equal(areas()[1].value, 'Hi @Al, see ENG-1!? Yes');
assert.equal(areas()[1].selectionStart, 19);
instance.update(component({ revision: 'r3', markdown: '~~~\n' + al + '\n~~~\n\n[@Al](/p/2)' }));
assert.ok(areas().some(a => a.value.includes('[@Al](/p/2)')));
assert.throws(() => instance.update(component({ tokens: [{ label: ' ', text: 'x' }] })));
const links = Array.from({ length: 500 }, (_, i) => ({ label: 'a' + i, text: '[a](/' + i + ')' }));
const began = Date.now();
instance.update(component({ id: 'd2', tokens: links, markdown: '[a](/0) '.repeat(5000) + links.map(l => l.text).join(' ') }));
assert.ok(areas()[0].value.endsWith('a498 a499'));
assert.ok(Date.now() - began < 5000, 'a long text with many links is not searched over and over');
})().catch(err => { console.error(err); process.exit(1); });
`
	if output, err := runNode(t, node, harness); err != nil {
		t.Fatalf("WebView token test: %v\n%s", err, output)
	}
	for _, bad := range []blockeditor.Token{{Text: "x"}, {Label: "x"}, {Label: "a\nb", Text: "x"}, {Label: "x", Text: "a\nb"}, {Label: "x", Text: "x", Tint: "red"}} {
		mustErrLogIf(t, blockeditor.Validate(blockeditor.Document{ID: "d", Tokens: []blockeditor.Token{bad}}) == nil, "token %+v was accepted", bad)
	}
	mustErrLogIf(t, blockeditor.Validate(blockeditor.Document{ID: "d", Tokens: make([]blockeditor.Token, blockeditor.MaxTokens+1)}) == nil, "too many tokens were accepted")
}

func TestLeavingSaveWaitsItsTurn(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var saves []string
	session, done, err := blockeditor.RegisterRevisionSave("d", func(_ context.Context, req blockeditor.SaveRequest) (string, error) {
		if req.Markdown == "slow" {
			close(started)
			<-release
		}
		saves = append(saves, fmt.Sprint(req.Markdown, req.Leaving))
		return "2", nil
	})
	mustErr(t, err)
	slow, left := make(chan string), make(chan string)
	go func() { slow <- blockeditorbind.Save(session, "1", "T", "slow") }()
	<-started
	go func() { left <- blockeditorbind.Leave(session, "1", "T", "left") }()
	if got := blockeditorbind.Save(session, "1", "T", "again"); !strings.Contains(got, "in flight") {
		t.Errorf("a second save = %s", got)
	}
	close(release)
	for _, got := range []string{<-slow, <-left} {
		mustErrLogIf(t, got != `{"ok":true,"revision":"2"}`, "save = %s", got)
	}
	rec := httptest.NewRecorder()
	body := fmt.Sprintf(`{"session":%q,"title":"T","markdown":"web","leave":true}`, session)
	blockeditor.WebViewHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, blockeditor.WebViewPath, strings.NewReader(body)))
	if got := fmt.Sprint(saves); got != "[slowfalse lefttrue webtrue]" {
		t.Errorf("saves = %s", got)
	}
	done()
	if got := blockeditorbind.Leave(session, "1", "T", "late"); !strings.Contains(got, "unknown") {
		t.Errorf("a closed session = %s", got)
	}
	for _, bad := range []blockeditor.Draft{{Title: "a\nb"}, {Markdown: "\x00"}, {Markdown: strings.Repeat("- x\n", blockeditor.MaxBlocks+1)}} {
		mustErrLogIf(t, blockeditor.Validate(blockeditor.Document{ID: "d", Draft: &bad}) == nil, "draft %.20q was accepted", bad)
	}
}

type noteStore struct {
	revision int
	markdown string
	merge    string
	// lose stores the next save without an answer, down refuses to be reached.
	lose, down bool
	calls      []string
}

func (s *noteStore) save(_ context.Context, req blockeditor.SaveRequest) (string, error) {
	s.calls = append(s.calls, req.Revision+":"+req.Markdown)
	if s.down {
		return "", errors.New("offline")
	}
	if req.Markdown == s.markdown {
		return strconv.Itoa(s.revision), nil
	}
	if req.Revision != strconv.Itoa(s.revision) {
		return "", errors.New("changed on another device")
	}
	s.revision++
	s.markdown = req.Markdown + s.merge
	if s.merge != "" {
		return "", nil
	}
	if s.lose {
		s.lose = false
		return "", errors.New("connection reset")
	}
	return strconv.Itoa(s.revision), nil
}

func TestSaveAfterALostAnswer(t *testing.T) {
	open := func() (*noteStore, string) {
		store := &noteStore{revision: 1, markdown: "one"}
		session, done, err := blockeditor.RegisterRevisionSave("d", store.save)
		mustErr(t, err)
		t.Cleanup(done)
		return store, session
	}
	save := func(session, markdown string) string { return blockeditorbind.Save(session, "1", "T", markdown) }
	store, session := open()
	store.lose = true
	if got := save(session+".a", "two"); !strings.Contains(got, "reset") || strings.Contains(got, "unhandled") {
		t.Fatalf("lost save = %s", got)
	}
	store.down = true
	save(session+".a", "two t")
	save(session+".a", "two th")
	store.down = false
	if got := save(session+".b", "old text"); !strings.Contains(got, "another device") {
		t.Errorf("another editor = %s", got)
	}
	if got := save(session+".a", "two three"); got != `{"ok":true,"revision":"3"}` || store.markdown != "two three" {
		t.Errorf("the next save = %s, stored %q, calls %q", got, store.markdown, store.calls)
	}
	if got := save(session+".a", "two three four"); got != `{"ok":true,"revision":"4"}` {
		t.Errorf("an answer lost in a WebView = %s", got)
	}
	store.revision, store.markdown = 9, "theirs"
	if got := save(session+".a", "mine"); !strings.Contains(got, "another device") || store.markdown != "theirs" {
		t.Errorf("text of someone else = %s, stored %q", got, store.markdown)
	}
	store, session = open()
	store.merge = " and theirs"
	if got := save(session+".a", "two"); got != `{"ok":true}` {
		t.Errorf("merged save = %s", got)
	}
	if got := save(session+".a", "two more"); !strings.Contains(got, "another device") || store.markdown != "two and theirs" {
		t.Errorf("save after a merge = %s, stored %q", got, store.markdown)
	}
	store, session = open()
	store.lose = true
	save(session, "two")
	if got := save(session, "two three"); !strings.Contains(got, "another device") || len(store.calls) != 2 {
		t.Errorf("save without an ID = %s, calls %q", got, store.calls)
	}
	rec := httptest.NewRecorder()
	store, session = open()
	store.lose = true
	for _, markdown := range []string{"two", "two three"} {
		rec = httptest.NewRecorder()
		body := fmt.Sprintf(`{"session":%q,"base":"a","revision":"1","title":"T","markdown":%q}`, session, markdown)
		blockeditor.WebViewHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, blockeditor.WebViewPath, strings.NewReader(body)))
	}
	if rec.Body.String() != `{"ok":true,"revision":"3"}` {
		t.Errorf("WebView save = %s", rec.Body)
	}
}

func TestLateSaveDoesNotReplaceNewerText(t *testing.T) {
	for _, revision := range []string{"1", ""} {
		store := &noteStore{revision: 1, markdown: "A"}
		handler := store.save
		if revision == "" {
			handler = func(_ context.Context, req blockeditor.SaveRequest) (string, error) {
				store.markdown = req.Markdown
				return "", nil
			}
		}
		session, done, err := blockeditor.RegisterRevisionSave("d", handler)
		mustErr(t, err)
		t.Cleanup(done)
		if got := blockeditorbind.Save(session+".a.8", revision, "T", "ABC"); !strings.Contains(got, `"ok":true`) {
			t.Fatalf("revision %q: the newer save = %s", revision, got)
		}
		got := blockeditorbind.Leave(session+".a.7", revision, "T", "AB")
		mustErrLogIf(t, store.markdown != "ABC" || !strings.Contains(got, "newer save") || strings.Contains(got, "unhandled"),
			"revision %q: the late save = %s, stored %q", revision, got, store.markdown)
		if status, _ := blockeditor.Status(session); status.State != blockeditor.SaveSaved {
			t.Errorf("revision %q: status after the late save = %v", revision, status)
		}
		if got := blockeditorbind.Save(session+".a.8", revision, "T", "ABC"); !strings.Contains(got, `"ok":true`) {
			t.Errorf("revision %q: the same save again = %s", revision, got)
		}
		if got := blockeditorbind.Save(session+".b.1", "2", "T", "Other"); !strings.Contains(got, `"ok":true`) {
			t.Errorf("revision %q: another editor = %s", revision, got)
		}
	}
	for _, bad := range []string{".a.", ".a.x", ".a.-1", ".a.1.2", "..1"} {
		session, done, err := blockeditor.RegisterSave("d", func(context.Context, blockeditor.SaveRequest) error { return nil })
		mustErr(t, err)
		t.Cleanup(done)
		if got := blockeditorbind.Save(session+bad, "", "T", "x"); !strings.Contains(got, `"unhandled":true`) {
			t.Errorf("session ending in %q = %s", bad, got)
		}
	}
}

func TestEveryUnsureTextIsTriedAgain(t *testing.T) {
	store := &noteStore{revision: 1, markdown: "one"}
	session, done, err := blockeditor.RegisterRevisionSave("d", func(ctx context.Context, req blockeditor.SaveRequest) (string, error) {
		if req.Markdown == "a" {
			return "", errors.New("title required")
		}
		return store.save(ctx, req)
	})
	mustErr(t, err)
	defer done()
	save := func(markdown string) string { return blockeditorbind.Save(session+".a", "1", "T", markdown) }
	save("a")
	store.lose = true
	save("ab")
	store.down = true
	save("abc")
	save("abcd")
	store.down = false
	before := len(store.calls)
	got := save("abcde")
	if calls := len(store.calls) - before; calls > 4 {
		t.Errorf("one save called the handler %d times", calls)
	}
	if !strings.Contains(got, `"ok":true`) {
		got = save("abcde")
	}
	if !strings.Contains(got, `"ok":true`) || store.markdown != "abcde" {
		t.Errorf("the save after an outage = %s, stored %q, calls %q", got, store.markdown, store.calls)
	}
}

func TestTextOverALimitNeverReachesTheHandler(t *testing.T) {
	session, done, err := blockeditor.RegisterSave("d", func(context.Context, blockeditor.SaveRequest) error {
		t.Error("the handler got it")
		return nil
	})
	mustErr(t, err)
	defer done()
	for name, text := range map[string][2]string{
		"title":  {strings.Repeat("t", blockeditor.MaxTitleBytes+1), "x"},
		"text":   {"T", strings.Repeat("x", blockeditor.MaxMarkdownBytes+1)},
		"blocks": {"T", strings.Repeat("x\n\n", blockeditor.MaxBlocks+1)},
	} {
		if got := blockeditorbind.Leave(session, "", text[0], text[1]); !strings.Contains(got, `"unhandled":true`) {
			t.Errorf("%s over the limit = %s", name, got)
		}
	}
}

func TestCloseAfterLeaving(t *testing.T) {
	store := &noteStore{revision: 1}
	session, done, err := blockeditor.RegisterRevisionSave("d", store.save)
	mustErr(t, err)
	defer done()
	blockeditor.CloseAfterLeaving(session, time.Hour)
	if got := blockeditorbind.Leave(session+".a", "1", "T", "last"); got != `{"ok":true,"revision":"2"}` {
		t.Errorf("the last save = %s", got)
	}
	if got := blockeditorbind.Leave(session+".a", "1", "T", "late"); !strings.Contains(got, `"unhandled":true`) {
		t.Errorf("after the last save = %s", got)
	}
	session, done, err = blockeditor.RegisterRevisionSave("d", store.save)
	mustErr(t, err)
	defer done()
	blockeditor.CloseAfterLeaving(session, time.Millisecond)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, open := blockeditor.Status(session); !open {
			break
		}
		mustErrIf(t, time.Now().After(deadline), "a session nobody left stayed open")
	}
}

func TestCloseAfterLeavingLetsSavesFinish(t *testing.T) {
	for _, leaving := range []bool{true, false} {
		arrived, release := make(chan string, 2), make(chan struct{})
		session, done, err := blockeditor.RegisterRevisionSave("d", func(ctx context.Context, req blockeditor.SaveRequest) (string, error) {
			arrived <- req.Markdown
			select {
			case <-release:
				return "", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		})
		mustErr(t, err)
		defer done()
		answers := make(chan string, 2)
		save := blockeditorbind.Save
		if leaving {
			save = blockeditorbind.Leave
		}
		go func() { answers <- save(session+".a", "1", "T", "first") }()
		if got := <-arrived; got != "first" {
			t.Fatalf("first save = %q", got)
		}
		go func() { answers <- blockeditorbind.Leave(session+".b", "1", "T", "second") }()
		time.Sleep(20 * time.Millisecond)
		blockeditor.CloseAfterLeaving(session, time.Millisecond)
		time.Sleep(50 * time.Millisecond)
		if _, open := blockeditor.Status(session); !open {
			t.Fatalf("leaving %v: the session closed during a save", leaving)
		}
		close(release)
		for range 2 {
			if got := <-answers; got != `{"ok":true}` {
				t.Errorf("leaving %v: save = %s", leaving, got)
			}
		}
		if got := <-arrived; got != "second" {
			t.Errorf("leaving %v: second save = %q", leaving, got)
		}
		if _, open := blockeditor.Status(session); open {
			t.Errorf("leaving %v: the session stayed open", leaving)
		}
	}
}

func TestBlockWithActionsTriggersAndToolbarActions(t *testing.T) {
	doc := blockeditor.Document{
		ID: "doc-rich", Title: "Design Spec", Markdown: "# Summary\n\nDraft notes.",
		Triggers: []blockeditor.Trigger{
			{Prefix: "@", Label: "People", Presentation: blockeditor.TriggerPresentationPopover, Items: []blockeditor.TriggerItem{
				{ID: "u-ada", Label: "Ada Lovelace", Subtitle: "Engineering", Badge: "lead", Tint: "#2563EB", Keywords: "math compiler", InsertText: "[@Ada](user:u-ada)", TokenLabel: "@Ada", Event: "mentioned_user"},
			}},
			{Prefix: "[[", Label: "Documents", Presentation: blockeditor.TriggerPresentationSheet, Items: []blockeditor.TriggerItem{
				{ID: "d-arch", Label: "Architecture", Subtitle: "System overview", Tint: "#10B981", InsertText: "[[doc:d-arch|Architecture]]", TokenLabel: "Architecture"},
			}},
			{Prefix: ">", Label: "Citations", Presentation: blockeditor.TriggerPresentationPopover, Items: []blockeditor.TriggerItem{
				{ID: "c-1", Label: "Design Principle", Subtitle: "Section 2", InsertText: "> Keep contracts domain-agnostic.\n> — Engineering Guide"},
			}},
			{Prefix: ":", Label: "Quick Command", Presentation: blockeditor.TriggerPresentationAction, Event: "open_quick_cmd"},
		},
		ToolbarActions: []blockeditor.ToolbarAction{
			{ID: "tb-mention", Label: "Mention", Icon: "at", TriggerPrefix: "@"},
			{ID: "tb-cite", Label: "Cite", Icon: "quote", InsertText: "> Citation\n> — Source"},
			{ID: "tb-export", Label: "Export", Icon: "doc", Event: "export_doc"},
		},
	}
	destinations := map[string]string{"open_quick_cmd": "/commands", "legacy_help": "/help"}
	actions := map[string]string{"mentioned_user": "record_mention", "export_doc": "run_export"}
	comp, err := blockeditor.BlockWithActions("editor", doc, destinations, actions)
	mustErrf(t, err, "BlockWithActions")
	registry, err := extension.New(blockeditor.Definition())
	mustErrf(t, err, "extension.New")
	mustErrf(t, registry.ValidateComponent(comp), "ValidateComponent")
	var decoded blockeditor.Document
	if err := extension.DecodeComponent(comp.Payload, &decoded); err != nil || !reflect.DeepEqual(decoded, doc) || !reflect.DeepEqual(comp.Actions, actions) || !reflect.DeepEqual(comp.Destinations, destinations) {
		t.Fatalf("component mismatch: err=%v actions=%v dests=%v", err, comp.Actions, comp.Destinations)
	}
	actions["export_doc"] = "mutated"
	if comp.Actions["export_doc"] != "run_export" {
		t.Fatalf("component actions were not cloned: %v", comp.Actions)
	}
	var exported int
	app, err := nativeui.NewWithExtensions("/doc", []extension.Definition{blockeditor.Definition()},
		nativeui.Route{
			Path: "/doc",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Editor", Components: []extension.Component{comp}}, nil
			},
			Actions: map[string]nativeui.Handle{
				"record_mention": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Announcement: "Mention noted"}, nil
				},
				"run_export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					exported++
					return nativeui.Result{Announcement: "Exported"}, nil
				},
			},
		},
		nativeui.Route{Path: "/commands", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Commands", Text: "Quick command palette"}, nil
		}},
		nativeui.Route{Path: "/help", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Help", Text: "Help center"}, nil
		}},
	)
	mustErrf(t, err, "nativeui.NewWithExtensions")
	if screen, err := app.Render(context.Background(), "/doc", nil); err != nil || len(screen.Components) != 1 || screen.Components[0].Actions["export_doc"] != "run_export" {
		t.Fatalf("app.Render: err=%v components=%+v", err, screen.Components)
	}
	if res, err := app.Dispatch(context.Background(), "/doc", "run_export", nil); err != nil || exported != 1 || res.Announcement != "Exported" {
		t.Fatalf("app.Dispatch(run_export): err=%v exported=%d res=%+v", err, exported, res)
	}
}

func TestBlockTriggersAndToolbarValidation(t *testing.T) {
	reject := func(t *testing.T, label string, doc blockeditor.Document) {
		t.Helper()
		mustErrIf(t, blockeditor.Validate(doc) == nil, "accepted %s", label)
	}
	t.Run("too many triggers", func(t *testing.T) {
		doc := blockeditor.Document{ID: "doc-val"}
		for _, p := range []string{"@", "#", ":", ">", "/", "$", "+", "~", "!"} {
			doc.Triggers = append(doc.Triggers, blockeditor.Trigger{Prefix: p})
		}
		reject(t, "> MaxTriggers", doc)
	})
	t.Run("invalid and duplicate trigger prefixes", func(t *testing.T) {
		for _, bad := range []string{"", " ", "@ ", "@@@", "\t", "é"} {
			reject(t, fmt.Sprintf("bad prefix %q", bad), blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: bad}}})
		}
		reject(t, "duplicate trigger prefix", blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: "@"}, {Prefix: "@"}}})
	})
	t.Run("presentation and required action event", func(t *testing.T) {
		for label, trig := range map[string]blockeditor.Trigger{
			"unsupported presentation": {Prefix: "@", Presentation: "modal"},
			"action without event":     {Prefix: ":", Presentation: blockeditor.TriggerPresentationAction},
			"action bad event":         {Prefix: ":", Presentation: blockeditor.TriggerPresentationAction, Event: "../bad"},
		} {
			reject(t, label, blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{trig}})
		}
	})
	t.Run("trigger item limits and field validation", func(t *testing.T) {
		makeItems := func(n int) []blockeditor.TriggerItem {
			out := make([]blockeditor.TriggerItem, n)
			for i := range out {
				out[i] = blockeditor.TriggerItem{ID: fmt.Sprintf("it-%d", i), Label: "L"}
			}
			return out
		}
		reject(t, "> MaxTriggerItems", blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: "@", Items: makeItems(blockeditor.MaxTriggerItems + 1)}}})
		reject(t, "> MaxTotalTriggerItems", blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: "@", Items: makeItems(250)}, {Prefix: "#", Items: makeItems(250)}, {Prefix: ":", Items: makeItems(1)}}})
		for idx, bad := range []blockeditor.TriggerItem{
			{ID: "", Label: "Ok"}, {ID: "../bad", Label: "Ok"}, {ID: "i1", Label: "   "},
			{ID: "i1", Label: strings.Repeat("a", blockeditor.MaxTriggerItemLabel+1)},
			{ID: "i1", Label: "Ok", Subtitle: strings.Repeat("s", blockeditor.MaxTriggerItemSubtitle+1)},
			{ID: "i1", Label: "Ok", Badge: strings.Repeat("b", blockeditor.MaxTriggerItemBadge+1)},
			{ID: "i1", Label: "Ok", Tint: "#FFF"}, {ID: "i1", Label: "Ok", Tint: "red"}, {ID: "i1", Label: "Ok", Tint: "#GGGGGG"},
			{ID: "i1", Label: "Ok", Keywords: strings.Repeat("k", blockeditor.MaxTriggerItemKeywords+1)},
			{ID: "i1", Label: "Ok", InsertText: strings.Repeat("x", blockeditor.MaxInsertTextBytes+1)},
			{ID: "i1", Label: "Ok", InsertText: "bad\x00nul"}, {ID: "i1", Label: "Ok", TokenLabel: "   "},
			{ID: "i1", Label: "Ok", TokenLabel: strings.Repeat("t", blockeditor.MaxTokenLabelBytes+1)},
			{ID: "i1", Label: "Ok", Event: "bad event"},
		} {
			reject(t, fmt.Sprintf("case %d invalid trigger item %+v", idx, bad), blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: "@", Items: []blockeditor.TriggerItem{bad}}}})
		}
		reject(t, "duplicate trigger item id", blockeditor.Document{ID: "doc-val", Triggers: []blockeditor.Trigger{{Prefix: "@", Items: []blockeditor.TriggerItem{{ID: "same", Label: "One"}, {ID: "same", Label: "Two"}}}}})
	})
	t.Run("toolbar action limits and validation", func(t *testing.T) {
		doc := blockeditor.Document{ID: "doc-val"}
		for i := 0; i <= blockeditor.MaxToolbarActions; i++ {
			doc.ToolbarActions = append(doc.ToolbarActions, blockeditor.ToolbarAction{ID: fmt.Sprintf("a%d", i), Label: "Btn", InsertText: "x"})
		}
		reject(t, "> MaxToolbarActions", doc)
		for idx, bad := range []blockeditor.ToolbarAction{
			{ID: "", Label: "Btn"}, {ID: "../bad", Label: "Btn"}, {ID: "a1", Label: "  "},
			{ID: "a1", Label: strings.Repeat("l", blockeditor.MaxToolbarActionLabel+1)},
			{ID: "a1", Label: "Btn", Icon: "bad icon"}, {ID: "a1", Label: "Btn", TriggerPrefix: "@"},
			{ID: "a1", Label: "Btn", InsertText: strings.Repeat("x", blockeditor.MaxInsertTextBytes+1)},
			{ID: "a1", Label: "Btn", Event: "../bad"},
		} {
			reject(t, fmt.Sprintf("case %d invalid toolbar action %+v", idx, bad), blockeditor.Document{ID: "doc-val", ToolbarActions: []blockeditor.ToolbarAction{bad}})
		}
		reject(t, "duplicate toolbarAction id", blockeditor.Document{ID: "doc-val", ToolbarActions: []blockeditor.ToolbarAction{{ID: "dup", Label: "One"}, {ID: "dup", Label: "Two"}}})
	})
	t.Run("event bindings strictness", func(t *testing.T) {
		doc := blockeditor.Document{
			ID:             "doc-val",
			Triggers:       []blockeditor.Trigger{{Prefix: ":", Presentation: blockeditor.TriggerPresentationAction, Event: "cmd_ev"}},
			ToolbarActions: []blockeditor.ToolbarAction{{ID: "tb1", Label: "Run", Event: "tb_ev"}},
		}
		for label, tc := range map[string][2]map[string]string{
			"unbound trigger":     {nil, {"tb_ev": "do_tb"}},
			"unbound toolbar":     {{"cmd_ev": "/cmd"}, nil},
			"overlapping binding": {{"cmd_ev": "/cmd", "tb_ev": "/tb"}, {"tb_ev": "do_tb"}},
			"unreferenced action": {{"cmd_ev": "/cmd"}, {"tb_ev": "do_tb", "unused_ev": "do_unused"}},
			"invalid action id":   {{"cmd_ev": "/cmd"}, {"tb_ev": "../bad"}},
		} {
			if _, err := blockeditor.BlockWithActions("editor", doc, tc[0], tc[1]); err == nil {
				t.Fatalf("accepted %s", label)
			}
		}
		if _, err := blockeditor.BlockWithActions("editor", doc, map[string]string{"cmd_ev": "/cmd"}, map[string]string{"tb_ev": "do_tb"}); err != nil {
			t.Fatalf("valid split bindings rejected: %v", err)
		}
	})
}

func TestWebViewTriggersActionsAndTokens(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	harness := webViewPrelude + `
const savedBodies = [];
const emittedEvents = [];
nextFetchHandler = async (_url, opts) => {
  const body = JSON.parse(opts.body);
  if (!body.cancel) savedBodies.push(body);
  return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) };
};
const def = defs[0];
const container = new MockNode('div');

const makeSnapshot = (extraItems = []) => ({
  id: 'editor',
  name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({
    id: 'doc-rich',
    title: 'Notes',
    markdown: 'Hello ',
    saveSession: 'blk-triggers0001',
    triggers: [
      {
        prefix: '@',
        label: 'People',
        presentation: 'popover',
        items: [
          { id: 'u1', label: 'Alice Chen', subtitle: 'Design', badge: 'lead', tint: '#3B82F6', keywords: 'ui', insertText: '[@Alice](user:u1)', tokenLabel: '@Alice', event: 'on_mention' },
          { id: 'u2', label: 'Bob Lee', subtitle: 'Infra', insertText: '[@Bob](user:u2)', tokenLabel: '@Bob' },
          ...extraItems,
        ],
      },
      {
        prefix: '[[',
        label: 'Pages',
        presentation: 'sheet',
        items: [
          { id: 'p1', label: 'Launch Plan', subtitle: 'Q4', tint: '#10B981', insertText: '[[page:p1]]', tokenLabel: 'Launch Plan' },
          { id: 'p2', label: 'Roadmap', insertText: '[[page:p2]]', tokenLabel: 'Roadmap' },
        ],
      },
      {
        prefix: ':',
        label: 'Commands',
        presentation: 'action',
        event: 'open_cmd',
      },
      {
        prefix: '>',
        label: 'Citations',
        presentation: 'popover',
        items: [
          { id: 'c1', label: 'Principle', insertText: '> Ship small\n> — Team' },
        ],
      },
    ],
    toolbarActions: [
      { id: 'tb_at', label: 'Mention', icon: 'at', triggerPrefix: '@' },
      { id: 'tb_cite', label: 'Cite', icon: 'quote', insertText: '> Quoted\n> — Ref' },
      { id: 'tb_ev', label: 'Publish', icon: 'doc', event: 'publish_doc' },
    ],
  }),
  destinations: { open_cmd: '/commands' },
  actions: { on_mention: 'handle_mention', publish_doc: 'handle_publish' },
});

const instance = def.mount(container, makeSnapshot(), { open: key => emittedEvents.push(key) });
const inputs = () => container.findAll(n => n.tagName === 'TEXTAREA');
const saveBtn = container.findAll(n => 'data-gfw-be-save' in n.attributes)[0];
const popover = container.findAll(n => 'data-gfw-be-trigger-popover' in n.attributes)[0];
const toolbar = container.findAll(n => 'data-gfw-be-toolbar' in n.attributes)[0];

// 1. Custom toolbar actions rendered with aria-labels.
const tbMention = container.findAll(n => n.attributes['data-gfw-be-action'] === 'tb_at')[0];
const tbCite = container.findAll(n => n.attributes['data-gfw-be-action'] === 'tb_cite')[0];
const tbPublish = container.findAll(n => n.attributes['data-gfw-be-action'] === 'tb_ev')[0];
assert.ok(tbMention && tbCite && tbPublish, 'all 3 custom toolbar actions rendered');
assert.ok(toolbar.children.every(b => typeof b.attributes['aria-label'] === 'string' && b.attributes['aria-label'].length > 0));

// 2. Clicking toolbar action with event emits via context.open.
tbPublish.dispatch('click');
assert.deepEqual(emittedEvents, ['publish_doc']);

// 3. Clicking toolbar action with triggerPrefix opens popover at caret & keyboard ArrowDown/ArrowUp/Enter selects token!
let ta = inputs()[0];
ta.focus();
ta.setSelectionRange(ta.value.length, ta.value.length);
tbMention.dispatch('click');
assert.equal(popover.hidden, false, 'popover opened by toolbar triggerPrefix');
let opts = popover.findAll(n => 'data-gfw-be-trigger-item' in n.attributes);
assert.equal(opts.length, 2);
assert.equal(opts[0].attributes['aria-selected'], 'true');

let prevented = false;
ta.dispatch('keydown', { key: 'ArrowDown', preventDefault() { prevented = true; } });
assert.equal(prevented, true);
opts = popover.findAll(n => 'data-gfw-be-trigger-item' in n.attributes);
assert.equal(opts[1].attributes['aria-selected'], 'true');

ta.dispatch('keydown', { key: 'ArrowUp', preventDefault() {} });
ta.dispatch('keydown', { key: 'Enter', preventDefault() {} });
assert.equal(popover.hidden, true, 'Enter selected item and closed popover');
assert.equal(ta.value, 'Hello @Alice ', 'display value uses tokenLabel');
assert.deepEqual(emittedEvents, ['publish_doc', 'on_mention'], 'item.event emitted');
const tokenPills = container.findAll(n => 'data-gfw-be-token' in n.attributes);
assert.equal(tokenPills.length, 1);
assert.equal(tokenPills[0].attributes['data-gfw-be-token'], '[@Alice](user:u1)');

// 4. Typing [[ opens searchable modal sheet, filtering + Enter inserts second token!
ta.value = 'Hello @Alice see [[Launch';
ta.setSelectionRange(ta.value.length, ta.value.length);
ta.dispatch('input');
const sheet = container.findAll(n => 'data-gfw-be-trigger-sheet' in n.attributes)[0];
assert.ok(sheet, 'sheet opened on [[');
const searchInput = sheet.findAll(n => 'data-gfw-be-trigger-sheet-search' in n.attributes)[0];
assert.equal(searchInput.value, 'Launch');
searchInput.dispatch('keydown', { key: 'Enter', preventDefault() {} });
assert.equal(container.findAll(n => 'data-gfw-be-trigger-sheet' in n.attributes).length, 0, 'sheet closed on Enter');
assert.equal(ta.value, 'Hello @Alice see Launch Plan ', 'sheet inserted tokenLabel');

// 5. Saving serializes BOTH styled inline tokens to their exact wire insertText!
saveBtn.dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(savedBodies.length, 1);
assert.equal(savedBodies[0].markdown, 'Hello [@Alice](user:u1) see [[page:p1]]', 'tokens serialized to exact wire insertText');

// 6. Atomic token deletion: backspacing one character off "Launch Plan" removes the whole token!
ta.value = 'Hello @Alice see Launch Pla ';
ta.dispatch('input');
assert.equal(ta.value, 'Hello @Alice see  ', 'partial backspace removed token atomically');
assert.equal(container.findAll(n => 'data-gfw-be-token' in n.attributes).length, 1, 'only first token remains');

// 6b. Prepending text before an existing token refreshes its remove handler bounds.
ta.value = 'XX Hello @Alice see  ';
ta.dispatch('input');
const removeAliceBtn = container.findAll(n => n.attributes['aria-label'] === 'Remove @Alice')[0];
assert.ok(removeAliceBtn, 'remove button rendered for @Alice');
removeAliceBtn.dispatch('click');
assert.equal(ta.value, 'XX Hello see  ', 'removing shifted token deletes the updated range');
assert.equal(container.findAll(n => 'data-gfw-be-token' in n.attributes).length, 0, 'token removed cleanly');

// 6c. One key press never costs more than the label it hits.
const sent = async () => {
  saveBtn.dispatch('click');
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  return savedBodies[savedBodies.length - 1].markdown;
};
const edit = (value, cursor, inputType, before) => {
  if (before !== undefined) {
    ta.setSelectionRange(...before);
    ta.dispatch('beforeinput', { inputType });
  }
  ta.value = value;
  ta.setSelectionRange(cursor, cursor);
  ta.dispatch('input', { inputType });
};
const withAlice = (text, count = 1) => {
  edit('', 0);
  for (let i = 0; i < count; i++) {
    edit(ta.value + '@Ali', ta.value.length + 4);
    ta.dispatch('keydown', { key: 'Enter', preventDefault() {} });
  }
  const start = text.indexOf('@Alice');
  edit(text.slice(0, start) + ta.value, start);
  edit(text, text.length);
};
const alice = '[@Alice](user:u1)';
for (const [name, value, cursor, inputType, before, shown, stored] of [
  ['the same letter before it', 'Please see @@Alice now', 12, 'insertText', undefined, 'Please see @@Alice now', 'Please see @' + alice + ' now'],
  ['a letter inside it', 'Please see @Axlice now', 14, 'insertText', undefined, 'Please see @Alicex now', 'Please see ' + alice + 'x now'],
  ['a line break inside it', 'Please see @A\nlice now', 14, 'insertLineBreak', undefined, 'Please see @Alice\n now', 'Please see ' + alice + '\n now'],
  ['a letter behind it', 'Please see @Alicee now', 18, 'insertText', undefined, 'Please see @Alicee now', 'Please see ' + alice + 'e now'],
  ['deleting its end', 'Please see @Alic now', 16, 'deleteContentBackward', undefined, 'Please see  now', 'Please see  now'],
  ['deleting its start', 'Please see Alice now', 11, 'deleteContentForward', undefined, 'Please see  now', 'Please see  now'],
  ['deleting across its start', 'Please ice now', 7, 'deleteContentBackward', [7, 14], 'Please  now', 'Please  now'],
  ['typing its first letter over it', 'Please see @ now', 12, 'insertText', [11, 17], 'Please see @ now', 'Please see @ now'],
  ['typing its last letter over it', 'Please see e now', 12, 'insertText', [11, 17], 'Please see e now', 'Please see e now'],
]) {
  withAlice('Please see @Alice now');
  assert.equal(await sent(), 'Please see ' + alice + ' now', name);
  edit(value, cursor, inputType, before);
  assert.equal(ta.value, shown, name);
  assert.equal(await sent(), stored, name);
}
// Deleting the first of two leaves the second.
withAlice('@Alice @Alice ', 2);
assert.equal(await sent(), alice + ' ' + alice);
edit(' @Alice ', 0, 'deleteContentBackward', [0, 6]);
assert.equal(await sent(), alice);
// Undo brings the label back as a link, and so does pasting it.
withAlice('Please see @Alice now');
edit('Please see  now', 11, 'deleteContentBackward', [11, 17]);
assert.equal(await sent(), 'Please see  now');
edit('Please see @Alice now', 17, 'historyUndo');
assert.equal(await sent(), 'Please see ' + alice + ' now');
const clipboard = () => {
  const data = new Map();
  return { getData: type => data.get(type) || '', setData: (type, value) => data.set(type, value) };
};
const execCommand = document.execCommand;
document.execCommand = () => {
  edit(ta.value.slice(0, ta.selectionStart) + ta.value.slice(ta.selectionEnd), ta.selectionStart, 'deleteContentBackward', [ta.selectionStart, ta.selectionEnd]);
  return true;
};
const own = clipboard();
let taken = false;
ta.setSelectionRange(13, 21);
ta.dispatch('cut', { type: 'cut', clipboardData: own, preventDefault() { taken = true; } });
document.execCommand = execCommand;
assert.ok(taken && own.getData('text/plain') === '@Alice now', 'a cut takes the whole label');
assert.equal(await sent(), 'Please see');
ta.dispatch('paste', { clipboardData: own });
edit('@Alice nowPlease see ', 10, 'insertFromPaste', [0, 0]);
assert.equal(await sent(), alice + ' nowPlease see');
// The same text from elsewhere is plain text, also in the next edit.
const other = clipboard();
other.setData('text/plain', '@Alice now');
ta.dispatch('paste', { clipboardData: other });
edit('@Alice nowPlease see @Alice now', 31, 'insertFromPaste', [21, 21]);
assert.equal(await sent(), alice + ' nowPlease see @Alice now');
ta.dispatch('paste', { clipboardData: own });
edit('@Alice nowPlease see ', 21, 'deleteContentBackward', [21, 31]);
edit('@Alice nowPlease see @Alice now', 31, 'insertFromPaste', [21, 21]);
assert.equal(await sent(), alice + ' nowPlease see @Alice now');
// Dragging keeps the link too. Copying plain text puts nothing of ours on the clipboard.
const drag = clipboard();
ta.setSelectionRange(0, 6);
ta.dispatch('dragstart', { dataTransfer: drag });
ta.dispatch('drop', { dataTransfer: drag });
edit('@Alice nowPlease see @Alice', 27, 'insertFromDrop', [21, 31]);
assert.equal(await sent(), alice + ' nowPlease see ' + alice);
ta.setSelectionRange(7, 10);
ta.dispatch('copy', { type: 'copy', clipboardData: other, preventDefault() { assert.fail('the browser copies plain text itself'); } });
edit('@Alice now', 10);
edit('@Alice', 6);
savedBodies.length = 1;

// 7. Escape dismisses popover cleanly.
ta.value = 'Hello @b';
ta.setSelectionRange(ta.value.length, ta.value.length);
ta.dispatch('input');
assert.equal(popover.hidden, false);
ta.dispatch('keydown', { key: 'Escape', preventDefault() {} });
assert.equal(popover.hidden, true, 'Escape dismissed popover');

// 8. Action trigger (:) removes prefix and emits bound destination event, and can fire again at the same caret position.
const beforeActionCount = emittedEvents.length;
ta.value = ':';
ta.setSelectionRange(1, 1);
ta.dispatch('input');
assert.equal(ta.value, '', 'action trigger removed prefix');
assert.equal(emittedEvents.length, beforeActionCount + 1);
assert.equal(emittedEvents[emittedEvents.length - 1], 'open_cmd');
ta.value = ':';
ta.setSelectionRange(1, 1);
ta.dispatch('input');
assert.equal(ta.value, '', 'repeated action trigger removed prefix');
assert.equal(emittedEvents.length, beforeActionCount + 2, 'repeated action trigger emitted event again');
assert.equal(emittedEvents[emittedEvents.length - 1], 'open_cmd');

// 9. Multi-line blockquote citation toolbar insertText round-trips cleanly on save!
tbCite.dispatch('click');
saveBtn.dispatch('click');
await new Promise(r => setImmediate(r));
await new Promise(r => setImmediate(r));
assert.equal(savedBodies.length, 2);
assert.equal(savedBodies[1].markdown, '> Quoted\n> — Ref');

// 10. Live refresh updates open popover items without losing edits.
ta.value = '@';
ta.setSelectionRange(1, 1);
ta.dispatch('input');
assert.equal(popover.findAll(n => 'data-gfw-be-trigger-item' in n.attributes).length, 2);
instance.update(makeSnapshot([{ id: 'u3', label: 'Cara Diaz', insertText: '[@Cara](user:u3)', tokenLabel: '@Cara' }]));
assert.equal(popover.findAll(n => 'data-gfw-be-trigger-item' in n.attributes).length, 3, 'live refresh updated open trigger items');

// 11. Suggestions stay open while someone else changes the text around them.
const shared = (revision, markdown) => {
  const snapshot = makeSnapshot();
  snapshot.payload = JSON.stringify({ ...JSON.parse(snapshot.payload), id: 'doc-shared', markdown, revision });
  return snapshot;
};
instance.update(shared('v1', 'One\n\nHi @'));
ta = inputs()[1];
ta.focus();
ta.setSelectionRange(4, 4);
ta.dispatch('input');
ta.dispatch('keydown', { key: 'ArrowDown', preventDefault: () => {} });
const chosen = () => popover.findAll(n => n.attributes['aria-selected'] === 'true').map(n => n.attributes['data-gfw-be-trigger-item']);
assert.deepEqual(chosen(), ['u2']);
instance.update(shared('v2', 'New\n\nHi @'));
assert.equal(inputs()[0].value, 'New');
assert.equal(popover.hidden, false, 'suggestions stay open when another block changes');
assert.deepEqual(chosen(), ['u2'], 'with the same one selected');
instance.update(shared('v3', 'New\n\nOh Hi @'));
assert.equal(popover.hidden, false, 'suggestions stay open when their block changes');
popover.findAll(n => n.attributes['data-gfw-be-trigger-item'] === 'u2')[0].dispatch('click');
assert.ok(inputs()[1].value.startsWith('Oh Hi @Bob'), 'picking replaces the prefix where it is now, got ' + inputs()[1].value);

// 12. Enter keeps the links around it, also in a document that takes no more paragraphs.
for (const [id, others, want] of [
  ['doc-split', 1, 'See ' + alice + '\n\nand ' + alice + ' now'],
  ['doc-full', 1999, 'See ' + alice + ' and ' + alice + ' now'],
]) {
  const more = '\n\nx'.repeat(others);
  const snapshot = makeSnapshot();
  snapshot.payload = JSON.stringify({
    ...JSON.parse(snapshot.payload), id, revision: 'v1',
    tokens: [{ label: '@Alice', text: alice }], markdown: 'See ' + alice + ' and ' + alice + ' now' + more,
  });
  document.activeElement = null;
  instance.update(snapshot);
  ta = inputs()[0];
  assert.equal(ta.value, 'See @Alice and @Alice now');
  ta.focus();
  ta.setSelectionRange(10, 11);
  ta.dispatch('keydown', { key: 'Enter', preventDefault() {} });
  assert.equal(await sent(), want + more, id);
}

// 12b. Enter inside a label starts the new paragraph behind it.
{
  const snapshot = makeSnapshot();
  snapshot.payload = JSON.stringify({
    ...JSON.parse(snapshot.payload), id: 'doc-inside', revision: 'v1', tokens: [{ label: '@Alice', text: alice }], markdown: 'See ' + alice + ' now',
  });
  document.activeElement = null;
  instance.update(snapshot);
  ta = inputs()[0];
  ta.focus();
  ta.setSelectionRange(6, 6);
  ta.dispatch('keydown', { key: 'Enter', preventDefault() {} });
  assert.equal(await sent(), 'See ' + alice + '\n\nnow');
}

// 12c. A cut starts at the selection, also after a key press that changed nothing.
{
  const snapshot = makeSnapshot();
  snapshot.payload = JSON.stringify({
    ...JSON.parse(snapshot.payload), id: 'doc-cut', revision: 'v1', tokens: [{ label: '@Alice', text: alice }],
    markdown: 'Hi ' + alice + ' and ' + alice + ' more',
  });
  document.activeElement = null;
  instance.update(snapshot);
  ta = inputs()[0];
  ta.focus();
  ta.setSelectionRange(0, 0);
  ta.dispatch('beforeinput', { inputType: 'deleteContentBackward' });
  // Chromium sends no beforeinput event for a command.
  document.execCommand = () => {
    edit(ta.value.slice(0, ta.selectionStart) + ta.value.slice(ta.selectionEnd), ta.selectionStart, 'deleteByCut');
    return true;
  };
  ta.setSelectionRange(14, 20);
  ta.dispatch('cut', { type: 'cut', clipboardData: clipboard(), preventDefault() {} });
  document.execCommand = execCommand;
  assert.equal(ta.value, 'Hi @Alice and  more');
  assert.equal(await sent(), 'Hi ' + alice + ' and  more');
}

// 12d. Undo and redo preserve distinct links with the same displayed label.
{
  const newLink = '[@Al](/people/new)';
  const oldLink = '[@Al](/people/old)';
  const snapshot = makeSnapshot();
  snapshot.payload = JSON.stringify({
    ...JSON.parse(snapshot.payload), id: 'doc-undo-links', revision: 'v1',
    tokens: [newLink, oldLink].map(text => ({ label: '@Al', text })),
    markdown: newLink + '\n\n' + oldLink,
  });
  document.activeElement = null;
  instance.update(snapshot);
  const copy = clipboard();
  inputs()[0].setSelectionRange(0, 3);
  inputs()[0].dispatch('copy', { clipboardData: copy, preventDefault() {} });
  ta = inputs()[1];
  ta.focus();
  edit('', 0, 'deleteContentBackward', [0, 3]);
  ta.dispatch('paste', { clipboardData: copy });
  edit('@Al', 3, 'insertFromPaste', [0, 0]);
  assert.equal(await sent(), newLink + '\n\n' + newLink);
  edit('', 0, 'historyUndo');
  assert.equal(await sent(), newLink);
  edit('@Al', 3, 'historyUndo');
  assert.equal(await sent(), newLink + '\n\n' + oldLink);
  edit('', 0, 'historyRedo');
  assert.equal(await sent(), newLink);
  edit('@Al', 3, 'historyRedo');
  assert.equal(await sent(), newLink + '\n\n' + newLink);
  // A grouped undo can restore the old link without changing the shown text.
  edit('@Al', 3, 'historyUndo');
  assert.equal(await sent(), newLink + '\n\n' + oldLink);
  edit('@Al', 3, 'historyRedo');
  assert.equal(await sent(), newLink + '\n\n' + newLink);
}

// 12e. A link pasted over one with the same label replaces it, and can be undone.
{
  const twins = makeSnapshot();
  const open = (id, wire) => {
    twins.payload = JSON.stringify({ ...JSON.parse(twins.payload), id, revision: 'v1', markdown: wire, tokens: [{ label: '@Alice', text: wire }] });
    document.activeElement = null;
    instance.update(twins);
    ta = inputs()[0];
    ta.focus();
  };
  const twin = clipboard();
  open('doc-twin', alice);
  ta.setSelectionRange(0, 6);
  ta.dispatch('copy', { type: 'copy', clipboardData: twin, preventDefault() {} });
  open('doc-old', '[@Alice](user:old)');
  const stored = async want => assert.equal(await sent(), want);
  await stored('[@Alice](user:old)');
  ta.dispatch('paste', { clipboardData: twin });
  edit('@Alice', 6, 'insertFromPaste', [0, 6]);
  await stored(alice);
  edit('@Alice', 6, 'historyUndo');
  await stored('[@Alice](user:old)');
  edit('@Alice', 6, 'historyRedo');
  await stored(alice);
  edit('@Alice', 6, 'historyUndo');
  // A text from before the first link leaves the later states in reach.
  edit('Hi', 2, 'historyUndo');
  await stored('Hi');
  edit('@Alice', 6, 'historyRedo');
  await stored('[@Alice](user:old)');
  edit('@Alice', 6, 'historyRedo');
  await stored(alice);
}

// 13. Invalid trigger payload rejected on mount.
assert.throws(() => def.mount(new MockNode('div'), {
  id: 'bad', name: 'gofastr.blockeditor/v1',
  payload: JSON.stringify({ id: 'd1', triggers: [{ prefix: ':', presentation: 'action' }] }),
}, { open: () => {} }));

instance.dispose();
})().catch(err => { console.error(err); process.exit(1); });
`
	if output, err := runNode(t, node, harness); err != nil {
		t.Fatalf("WebView triggers/actions/tokens test: %v\n%s", err, output)
	}
}

// codecVectors is Markdown every codec must read and write the same way. The
// Java, JavaScript and Swift suites compare their own description of each
// entry with the one describeMarkdown gives.
var codecVectors = func() []string {
	wide := "|" + strings.Repeat(" h |", blockeditor.MaxTableColumns+1) + "\n|" + strings.Repeat("---|", blockeditor.MaxTableColumns+1)
	tall := "| a |\n|---|" + strings.Repeat("\n| r |", blockeditor.MaxTableRows)
	return []string{
		"![alt](a.png)",
		"![alt](a.png \"Title\")",
		"![alt](a.png 'Title')",
		"![alt](a.png (Title))",
		"![a \\[b\\] c](<my pic (1).png> \"T \\\"q\\\"\")",
		"![a [b] c](x(y)z)",
		"  ![lead](x.png)\t ",
		"![](x.png)",
		"![caf\u00e9 \U0001F600](https://example.test/\u56fe.png?a=1&b=2#frag)",
		"![a](b\\)c)",
		"![a\\\\](b)",
		"![a](<b\\>c> 'it\\'s')",
		"See ![i](x.png) here",
		"![a](x.png) ![b](y.png)",
		"![a](x.png)\nwith a caption",
		"- ![a](b)\n\n> ![a](b)\n\n1. ![a](b)\n\n- [ ] ![a](b)",
		"![a]()",
		"![a](b",
		"![a] (b)",
		"![a](b \"t)",
		"![a](<b)",
		"![a](b)c",
		"![a](b \"t\"x)",
		"![a](<b>\"t\")",
		"![a](b c)",
		"![a](b (t(u)))",
		"![",
		"!",
		"![a](b\\",
		"![a](" + strings.Repeat("x", blockeditor.MaxPictureAddressBytes) + ")",
		"![a](" + strings.Repeat("x", blockeditor.MaxPictureAddressBytes+1) + ")",
		"![" + strings.Repeat("\u00e9", blockeditor.MaxPictureAltBytes/2+1) + "](b)",
		"| a | b |\n|---|---|\n| 1 | 2 |",
		"a | b\n--- | ---\n1 | 2",
		"| Left | Mid | Right | None |\n|:--|:-:|--:|---|\n| l | m | r | n |",
		"| a \\| b | `c\\|d` |\n|---|---|\n| `x|y` | z |",
		"| a | b | c |\n|---|---|---|\n| 1 |\n| 1 | 2 | 3 | 4 | 5 |\nno pipes here",
		"|a|\n|-|\n|b|",
		"| a | b |\n|---|---|",
		"intro\n| a | b |\n|---|---|\n| 1 | 2 |",
		"| a | b |\n|---|\n| 1 | 2 |",
		"| a | b |\n|---|-x-|\n| 1 | 2 |",
		"| a | b |\n| 1 | 2 |",
		"a\n:-:",
		"| a\\\\| b |\n|---|---|\n| c\\\\\\| d | e |",
		"| caf\u00e9 | \u56fe |\n|---|---|\n| \U0001F600 | ![p](q.png \"t\") |",
		"|  |  |\n|---|---|\n|  |  |",
		"\t| a\t|\tb |\n\t|---|---|\n\t| 1 | 2 |",
		"| a | b |\r\n|---|---|\r\n| 1 | 2 |\r\n",
		"| a | b |\n| --- | --- |\n| 1 | 2 |\n\n| c |\n| :---: |\n| 3 |",
		"| a | b \\\n|---|---|\n| 1 | 2 \\",
		"|\n|",
		"||\n||",
		"|-|\n|-|",
		"|:|\n|:|",
		"| a |\n|---|\n| " + strings.Repeat("c", blockeditor.MaxTableCellBytes) + " |",
		"| a |\n|---|\n| " + strings.Repeat("c", blockeditor.MaxTableCellBytes+1) + " |",
		wide,
		tall,
		tall + "\n| one more |",
		"# Title\n\n![hero](hero.png)\n\nText\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n- item\n\n```\n![code](c.png)\n\n| x | y |\n|---|---|\n```\n\n---\n\n![last](z.png \"end\")",
		"> | a | b |\n> |---|---|\n\n- | a | b |\n\n![a](b)\n![c](d)",
	}
}()

// describeMarkdown tells what a codec made of Markdown: every block, the
// parts of every picture and table with their clean form, and the saved text.
func describeMarkdown(markdown string) string {
	const unit, record, cell, row = "\x1f", "\x1e", "\x1d", "\x1c"
	var b strings.Builder
	blocks := blockeditor.ParseMarkdown(markdown)
	for _, block := range blocks {
		b.WriteString("B" + unit + block.Kind + unit + block.Text + record)
		if p, ok := blockeditor.ParsePicture(block.Text); ok && block.Kind == blockeditor.KindPicture {
			b.WriteString("P" + unit + p.Alt + unit + p.Address + unit + p.Title + unit + blockeditor.RenderPicture(p) + record)
		}
		if tb, ok := blockeditor.ParseTable(block.Text); ok && block.Kind == blockeditor.KindTable {
			rows := make([]string, len(tb.Rows))
			for i, r := range tb.Rows {
				rows[i] = strings.Join(r, cell)
			}
			b.WriteString("T" + unit + strings.Join(tb.Header, cell) + unit + strings.Join(tb.Align, cell) + unit + strings.Join(rows, row) + unit + blockeditor.RenderTable(tb) + record)
		}
	}
	return b.String() + "R" + unit + blockeditor.RenderMarkdown(blocks)
}

// vectorLiterals writes every vector and its description as string literals
// of another language. escape writes one character outside printable ASCII.
func vectorLiterals(open, between, end string, escape func(rune) string) string {
	quote := func(s string) string {
		var b strings.Builder
		b.WriteByte('"')
		for _, r := range s {
			switch {
			case r == '"' || r == '\\':
				b.WriteString(`\` + string(r))
			case r == '$':
				b.WriteString(escape(r))
			case r >= 0x20 && r < 0x7f:
				b.WriteRune(r)
			default:
				b.WriteString(escape(r))
			}
		}
		return b.String() + `"`
	}
	var b strings.Builder
	for _, v := range codecVectors {
		b.WriteString(open + quote(v) + between + quote(describeMarkdown(v)) + end + "\n")
	}
	return b.String()
}

// javaEscape keeps control characters out of the source, where a Unicode
// escape would be read as the character itself.
func javaEscape(r rune) string {
	if r < 0x80 {
		return fmt.Sprintf(`\%03o`, r)
	}
	return utf16Escape(r)
}

func swiftEscape(r rune) string { return fmt.Sprintf(`\u{%x}`, r) }

func utf16Escape(r rune) string {
	if r > 0xffff {
		r -= 0x10000
		return fmt.Sprintf(`\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
	}
	return fmt.Sprintf(`\u%04x`, r)
}

func TestPictureAndTableBlocks(t *testing.T) {
	kinds := func(markdown string) string {
		var out []string
		for _, b := range blockeditor.ParseMarkdown(markdown) {
			out = append(out, b.Kind)
		}
		return strings.Join(out, " ")
	}
	for markdown, want := range map[string]string{
		"![alt](a.png)":                                  "picture",
		"![alt](a.png \"t\")":                            "picture",
		"text ![alt](a.png)":                             "paragraph",
		"![alt](a.png)\nmore":                            "paragraph",
		"- ![alt](a.png)":                                "bullet",
		"> ![alt](a.png)":                                "quote",
		"| a |\n|---|\n| ![alt](a.png) |":                "table",
		"a | b\n--|--":                                   "table",
		"text\n| a | b |\n|---|---|":                     "paragraph",
		"| a | b |\n|---|":                               "paragraph",
		"![one](1.png)\n\n| a |\n|---|\n\n![two](2.png)": "picture table picture",
		"```\n![alt](a.png)\n| a |\n|---|\n```":          "code",
		"![a](" + strings.Repeat("x", 2049) + ")":        "paragraph",
		"|" + strings.Repeat("a|", 21) + "\n|" + strings.Repeat("-|", 21): "paragraph",
	} {
		if got := kinds(markdown); got != want {
			t.Errorf("kinds of %q = %q, want %q", markdown, got, want)
		}
	}
	for text, want := range map[string]blockeditor.Picture{
		`![alt](a.png)`:                             {Alt: "alt", Address: "a.png"},
		`![a \[b\]](<my pic.png> 'it\'s')`:          {Alt: "a [b]", Address: "my pic.png", Title: "it's"},
		`![a [b] c](x(y)z "T")`:                     {Alt: "a [b] c", Address: "x(y)z", Title: "T"},
		`![](https://example.test/p.jpg?x=1 (hey))`: {Address: "https://example.test/p.jpg?x=1", Title: "hey"},
	} {
		got, ok := blockeditor.ParsePicture(text)
		if !ok || got != want {
			t.Errorf("ParsePicture(%q) = %+v, %v, want %+v", text, got, ok, want)
		}
		again, ok := blockeditor.ParsePicture(blockeditor.RenderPicture(got))
		mustErrLogIf(t, !ok || again != got, "clean form of %q reads back as %+v", text, again)
	}
	if got := blockeditor.RenderPicture(blockeditor.Picture{Alt: "a]b\nc", Address: "my (1).png", Title: `say "hi"`}); got != `![a\]b c](<my (1).png> "say \"hi\"")` {
		t.Errorf("RenderPicture = %s", got)
	}
	table, ok := blockeditor.ParseTable("Name | Qty | Note\n:-- | --: | :-:\nApples \\| pears | 2\n`a\\|b` | 3 | x | extra")
	want := blockeditor.Table{
		Header: []string{"Name", "Qty", "Note", ""},
		Align:  []string{blockeditor.AlignLeft, blockeditor.AlignRight, blockeditor.AlignCenter, blockeditor.AlignNone},
		Rows:   [][]string{{"Apples | pears", "2", "", ""}, {"`a|b`", "3", "x", "extra"}},
	}
	if !ok || !reflect.DeepEqual(table, want) {
		t.Fatalf("ParseTable = %+v, %v", table, ok)
	}
	clean := "| Name | Qty | Note |  |\n| :--- | ---: | :---: | --- |\n| Apples \\| pears | 2 |  |  |\n| `a\\|b` | 3 | x | extra |"
	if got := blockeditor.RenderTable(table); got != clean {
		t.Fatalf("RenderTable =\n%s\nwant\n%s", got, clean)
	}
	if again, ok := blockeditor.ParseTable(clean); !ok || !reflect.DeepEqual(again, table) {
		t.Fatalf("clean table reads back as %+v", again)
	}
	if got := blockeditor.RenderTable(blockeditor.Table{Header: []string{"a\nb", `c\|d`, `e\`}, Rows: [][]string{{"x"}}}); got != "| a b | c\\|d | e\\ |\n| --- | --- | --- |\n| x |  |  |" {
		t.Fatalf("RenderTable of odd cells = %q", got)
	}
	// Untouched pictures and tables are stored byte for byte, whatever their form.
	for _, source := range []string{
		"![a \\[b\\]](<x y.png>   'T')", "a|b\n-|-\n1|2|3\nrest",
		"|  a  |  b  |\n|:-:|--:|\n| `x\\|y` |", "Intro\n\n![p](q)\n\nOutro\n\n| h |\n|---|\n\n- ![in](list.png)",
	} {
		if got := blockeditor.RenderMarkdown(blockeditor.ParseMarkdown(source)); got != strings.TrimSpace(source) {
			t.Errorf("saved %q as %q", source, got)
		}
	}
	for name, block := range map[string]blockeditor.ContentBlock{
		"text as picture":  {Kind: blockeditor.KindPicture, Text: "words"},
		"two line picture": {Kind: blockeditor.KindPicture, Text: "![a](b)\n"},
		"text as table":    {Kind: blockeditor.KindTable, Text: "| a |"},
		"checked picture":  {Kind: blockeditor.KindPicture, Text: "![a](b)", Checked: true},
	} {
		mustErrLogIf(t, blockeditor.ValidateBlock(block) == nil, "%s: accepted", name)
	}
	mustErr(t, blockeditor.ValidateBlocks([]blockeditor.ContentBlock{{Kind: blockeditor.KindPicture, Text: "![a](b)"}, {Kind: blockeditor.KindTable, Text: "|a|\n|-|"}}))
	// MaxBlocks counts a table as one block, as the paragraph it was before.
	many := strings.Repeat("| a |\n|---|\n| b |\n\n", blockeditor.MaxBlocks)
	mustErr(t, blockeditor.Validate(blockeditor.Document{ID: "doc", Markdown: many}))
	mustErrIf(t, blockeditor.Validate(blockeditor.Document{ID: "doc", Markdown: many + "![a](b)"}) == nil, "accepted a block over MaxBlocks")
	for _, v := range codecVectors {
		first := blockeditor.RenderMarkdown(blockeditor.ParseMarkdown(v))
		mustErrLogIf(t, blockeditor.RenderMarkdown(blockeditor.ParseMarkdown(first)) != first, "vector %q is not stable", v)
	}
}

func FuzzMarkdownKeepsText(f *testing.F) {
	for _, v := range codecVectors {
		f.Add(v)
	}
	f.Add("# T\n\ntext\n\n* [x] done\n1. one\n> q\n\n```go\ncode\n```\n___")
	f.Fuzz(func(t *testing.T, markdown string) {
		blocks := blockeditor.ParseMarkdown(markdown)
		saved := blockeditor.RenderMarkdown(blocks)
		// Earlier versions knew pictures and tables as paragraphs. Their text
		// must be stored as those versions stored it.
		older := slices.Clone(blocks)
		for i, block := range older {
			switch block.Kind {
			case blockeditor.KindPicture:
				p, ok := blockeditor.ParsePicture(block.Text)
				again, _ := blockeditor.ParsePicture(blockeditor.RenderPicture(p))
				if !ok || again != p || strings.Contains(block.Text, "\n") {
					t.Fatalf("picture %q: %+v reads back as %+v", block.Text, p, again)
				}
			case blockeditor.KindTable:
				tb, ok := blockeditor.ParseTable(block.Text)
				again, stable := blockeditor.ParseTable(blockeditor.RenderTable(tb))
				if !ok || !stable || !reflect.DeepEqual(again, tb) {
					t.Fatalf("table %q: %+v reads back as %+v", block.Text, tb, again)
				}
			default:
				continue
			}
			if !strings.Contains(saved, strings.TrimSpace(block.Text)) {
				t.Fatalf("%s %q is not in the saved text %q", block.Kind, block.Text, saved)
			}
			older[i].Kind = blockeditor.KindParagraph
		}
		if was := blockeditor.RenderMarkdown(older); was != saved {
			t.Fatalf("saved %q, earlier versions saved %q", saved, was)
		}
		if !utf8.ValidString(markdown) {
			return
		}
		reread := blockeditor.ParseMarkdown(saved)
		if again := blockeditor.RenderMarkdown(reread); again != saved {
			t.Fatalf("a second save changed %q to %q", saved, again)
		}
		pictures := func(blocks []blockeditor.ContentBlock) (n int) {
			for _, b := range blocks {
				if b.Kind == blockeditor.KindPicture || b.Kind == blockeditor.KindTable {
					n++
				}
			}
			return n
		}
		if pictures(reread) < pictures(blocks) {
			t.Fatalf("%q lost a picture or table when saved as %q", markdown, saved)
		}
	})
}

// testJPEG draws a JPEG and puts an Exif segment with a location in front.
func testJPEG(tb testing.TB, width, height int) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var buf bytes.Buffer
	mustErr(tb, jpeg.Encode(&buf, img, nil))
	exif := append([]byte("Exif\x00\x00GPSLatitude 52.5"), make([]byte, 8)...)
	comment := []byte("taken at home")
	segment := func(marker byte, body []byte) []byte {
		return append([]byte{0xff, marker, byte((len(body) + 2) >> 8), byte(len(body) + 2)}, body...)
	}
	out := append([]byte{0xff, 0xd8}, segment(0xe1, exif)...)
	out = append(out, segment(0xfe, comment)...)
	body := buf.Bytes()[2 : buf.Len()-2]
	// A comment behind the picture data, and bytes behind the end, are metadata too.
	out = append(append(out, body...), segment(0xfe, []byte("late note at home"))...)
	return append(out, 0xff, 0xd9, 'G', 'P', 'S')
}

func testPNG(tb testing.TB, width, height int) []byte {
	tb.Helper()
	var buf bytes.Buffer
	mustErr(tb, png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height))))
	return buf.Bytes()
}

func TestPictureSessions(t *testing.T) {
	small := testPNG(t, 4, 3)
	var mu sync.Mutex
	var asked []blockeditor.PictureRequest
	var got blockeditor.PictureUpload
	held, release := make(chan struct{}, 16), make(chan struct{})
	pictures := blockeditor.Pictures{
		Load: func(ctx context.Context, req blockeditor.PictureRequest) (blockeditor.PictureData, error) {
			mu.Lock()
			asked = append(asked, req)
			mu.Unlock()
			switch req.Address {
			case "/files/a.png":
				return blockeditor.PictureData{Data: small, MediaType: "image/png"}, nil
			case "/files/untyped":
				return blockeditor.PictureData{Data: testJPEG(t, 8, 8)}, nil
			case "/files/lying.png":
				return blockeditor.PictureData{Data: testJPEG(t, 8, 8), MediaType: "image/png"}, nil
			case "/files/page.svg":
				return blockeditor.PictureData{Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), MediaType: "image/svg+xml"}, nil
			case "/files/huge.png":
				return blockeditor.PictureData{Data: []byte("GIF89a\x40\x1f\x70\x17\x00\x00\x00")}, nil
			case "/files/heavy.png":
				return blockeditor.PictureData{Data: append(slices.Clone(small), make([]byte, blockeditor.MaxPictureBytes)...)}, nil
			case "/files/slow.png":
				held <- struct{}{}
				select {
				case <-ctx.Done():
					return blockeditor.PictureData{}, ctx.Err()
				case <-release:
					return blockeditor.PictureData{Data: small}, nil
				}
			case "/files/down.png":
				return blockeditor.PictureData{}, errors.New("token abc123 rejected by https://internal.example")
			}
			return blockeditor.PictureData{}, blockeditor.ErrNoPicture
		},
		Upload: func(ctx context.Context, upload blockeditor.PictureUpload) (blockeditor.UploadedPicture, error) {
			mu.Lock()
			got = upload
			mu.Unlock()
			switch upload.Name {
			case "refused.jpg":
				return blockeditor.UploadedPicture{}, errors.New("quota of user 7 exceeded")
			case "broken.jpg":
				return blockeditor.UploadedPicture{Address: "two\nlines"}, nil
			case "slow.jpg":
				held <- struct{}{}
				<-ctx.Done()
				return blockeditor.UploadedPicture{}, ctx.Err()
			}
			return blockeditor.UploadedPicture{Address: "/files/new 1.jpg", Alt: "A photo"}, nil
		},
	}
	session, closePictures, err := blockeditor.RegisterPictures("doc-pics", pictures)
	mustErr(t, err)
	defer closePictures()
	mustErrIf(t, !strings.HasPrefix(session, "blu-"), "session with uploader = %q", session)
	mustErr(t, blockeditor.Validate(blockeditor.Document{ID: "doc-pics", PictureSession: session}))
	mustErrIf(t, blockeditor.Validate(blockeditor.Document{ID: "doc-pics", PictureSession: "https://example.test/x"}) == nil, "accepted a URL as pictureSession")
	if _, _, err := blockeditor.RegisterPictures("doc", blockeditor.Pictures{}); err == nil {
		t.Fatal("registered a session without functions")
	}

	if p, err := blockeditor.LoadPicture(session, "r1", "/files/a.png"); err != nil || p.MediaType != "image/png" || !bytes.Equal(p.Data, small) {
		t.Fatalf("load = %v %q", err, p.MediaType)
	}
	mustErrIf(t, len(asked) != 1 || asked[0].DocumentID != "doc-pics" || asked[0].Session != session, "loader got %+v", asked)
	if p, err := blockeditor.LoadPicture(session, "r2", "/files/untyped"); err != nil || p.MediaType != "image/jpeg" {
		t.Fatalf("untyped load = %v %q", err, p.MediaType)
	}
	if _, err := blockeditor.LoadPicture(session, "r3", "https://tracker.example/pixel.gif"); !errors.Is(err, blockeditor.ErrNoPicture) {
		t.Fatalf("address without a picture: %v", err)
	}
	for address, want := range map[string]string{
		"/files/lying.png": "not of its media type", "/files/page.svg": "not a PNG, JPEG, GIF or WebP",
		"/files/huge.png": "too many pixels", "/files/heavy.png": "too large", "/files/down.png": "could not be loaded",
		"two\nlines": "invalid picture address", strings.Repeat("a", blockeditor.MaxPictureAddressBytes+1): "invalid picture address",
	} {
		_, err := blockeditor.LoadPicture(session, "r4", address)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "abc123") {
			t.Errorf("load %.20q: %v, want %q", address, err, want)
		}
	}
	if _, err := blockeditor.LoadPicture("blp-unknown", "r5", "/files/a.png"); err == nil {
		t.Fatal("loaded from an unknown session")
	}
	loadOnly, closeLoadOnly, err := blockeditor.RegisterPictures("doc-pics", blockeditor.Pictures{Load: pictures.Load})
	mustErr(t, err)
	defer closeLoadOnly()
	mustErrIf(t, !strings.HasPrefix(loadOnly, "blp-"), "session without uploader = %q", loadOnly)
	if res := blockeditor.UploadPicture(loadOnly, "u0", "a.jpg", testJPEG(t, 8, 8)); !strings.Contains(res, "takes no pictures") {
		t.Fatalf("upload without uploader = %s", res)
	}

	// Loads over MaxPictureLoads wait, and a cancelled one never reaches the loader.
	done := make(chan error, blockeditor.MaxPictureLoads+1)
	for i := range blockeditor.MaxPictureLoads + 1 {
		go func() {
			_, err := blockeditor.LoadPicture(session, "slow"+strconv.Itoa(i), "/files/slow.png")
			done <- err
		}()
	}
	for range blockeditor.MaxPictureLoads {
		<-held
	}
	time.Sleep(20 * time.Millisecond)
	mustErrIf(t, len(held) != 0, "more than MaxPictureLoads ran at once")
	if _, err := blockeditor.LoadPicture(session, "slow0", "/files/a.png"); err == nil {
		t.Fatal("ran two loads under one request ID")
	}
	blockeditor.CancelPicture(session, "slow0")
	blockeditorbind.CancelPicture(session, "slow1")
	close(release)
	var cancelled int
	for range blockeditor.MaxPictureLoads + 1 {
		if err := <-done; err != nil {
			mustErrIf(t, !strings.Contains(err.Error(), "cancelled"), "slow load: %v", err)
			cancelled++
		}
	}
	mustErrIf(t, cancelled != 2, "cancelled loads = %d, want 2", cancelled)
	// The load that waited for a slot also reported to held once it ran. Left
	// there, it would count as the start of an upload below.
	for len(held) > 0 {
		<-held
	}

	photo := testJPEG(t, 640, 480)
	var res struct {
		OK                  bool
		Address, Alt, Error string
	}
	upload := func(request, name string, data []byte) {
		t.Helper()
		res.OK, res.Address, res.Alt, res.Error = false, "", "", ""
		mustErr(t, json.Unmarshal([]byte(blockeditorbind.UploadPicture(session, request, name, data)), &res))
	}
	upload("u1", "IMG 0001.jpg", photo)
	if !res.OK || res.Address != "/files/new 1.jpg" || res.Alt != "A photo" {
		t.Fatalf("upload = %+v", res)
	}
	if got.DocumentID != "doc-pics" || got.MediaType != "image/jpeg" || got.Width != 640 || got.Height != 480 ||
		bytes.Contains(got.Data, []byte("Exif")) || bytes.Contains(got.Data, []byte("GPS")) || bytes.Contains(got.Data, []byte("at home")) {
		t.Fatalf("uploader got %dx%d %s, metadata kept: %v", got.Width, got.Height, got.MediaType, bytes.Contains(got.Data, []byte("Exif")))
	}
	if _, err := jpeg.Decode(bytes.NewReader(got.Data)); err != nil {
		t.Fatalf("uploaded picture without metadata does not decode: %v", err)
	}
	for name, c := range map[string]struct {
		file string
		data []byte
		want string
	}{
		"png":           {"a.jpg", small, "not a JPEG"},
		"text":          {"a.jpg", []byte("<html>"), "not a PNG, JPEG"},
		"cut short":     {"a.jpg", photo[:len(photo)/2], "not a JPEG"},
		"too wide":      {"a.jpg", testJPEG(t, blockeditor.MaxPictureUploadDimension+1, 4), "too large"},
		"too wide, cut": {"a.jpg", testJPEG(t, blockeditor.MaxPictureUploadDimension+1, 64)[:700], "too large"},
		"too heavy":     {"a.jpg", append(slices.Clone(photo), make([]byte, blockeditor.MaxPictureUploadBytes)...), "too large"},
		"path":          {"../a.jpg", photo, "invalid picture name"},
		"other type":    {"a.html", photo, "invalid picture name"},
		"app refuses":   {"refused.jpg", photo, "could not be added"},
		"bad address":   {"broken.jpg", photo, "no usable address"},
	} {
		upload("u2", c.file, c.data)
		if res.OK || !strings.Contains(res.Error, c.want) || strings.Contains(res.Error, "user 7") {
			t.Errorf("%s: upload = %+v, want %q", name, res, c.want)
		}
	}
	uploaded := make(chan string, blockeditor.MaxPictureUploads)
	for i := range blockeditor.MaxPictureUploads {
		go func() { uploaded <- blockeditor.UploadPicture(session, "slow-up"+strconv.Itoa(i), "slow.jpg", photo) }()
		<-held
	}
	upload("u3", "a.jpg", photo)
	mustErrIf(t, res.OK || !strings.Contains(res.Error, "too many"), "upload over MaxPictureUploads = %+v", res)
	blockeditor.CancelPicture(session, "slow-up0")
	if first := <-uploaded; !strings.Contains(first, "cancelled") {
		t.Fatalf("cancelled upload = %s", first)
	}
	// Closing the session cancels what still runs, and nothing can start.
	closePictures()
	for range blockeditor.MaxPictureUploads - 1 {
		if rest := <-uploaded; !strings.Contains(rest, "cancelled") {
			t.Fatalf("upload after close = %s", rest)
		}
	}
	if _, err := blockeditorbind.LoadPicture(session, "r9", "/files/a.png"); err == nil {
		t.Fatal("loaded from a closed session")
	}
	if _, err := blockeditorbind.LoadPicture(loadOnly, "r9", "/nowhere"); err == nil || err.Error() != "none" {
		t.Fatalf("bind load of an address without a picture: %v", err)
	}
}

func TestWebViewPictureHandler(t *testing.T) {
	small := testPNG(t, 2, 2)
	started := make(chan struct{}, 1)
	session, closePictures, err := blockeditor.RegisterPictures("doc-web-pics", blockeditor.Pictures{
		Load: func(ctx context.Context, req blockeditor.PictureRequest) (blockeditor.PictureData, error) {
			switch req.Address {
			case "/a.png":
				return blockeditor.PictureData{Data: small}, nil
			case "/page.html":
				return blockeditor.PictureData{Data: []byte("<html><script>alert(1)</script>"), MediaType: "image/png"}, nil
			case "/slow.png":
				started <- struct{}{}
				<-ctx.Done()
				return blockeditor.PictureData{}, ctx.Err()
			}
			return blockeditor.PictureData{}, blockeditor.ErrNoPicture
		},
		Upload: func(_ context.Context, upload blockeditor.PictureUpload) (blockeditor.UploadedPicture, error) {
			return blockeditor.UploadedPicture{Address: "/stored/" + upload.Name}, nil
		},
	})
	mustErr(t, err)
	defer closePictures()
	handler := blockeditor.WebViewPictureHandler()
	do := func(r *http.Request) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		h := rec.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Gofastr-Block-Editor") == "" {
			t.Fatalf("%s %d: headers = %v", r.Method, rec.Code, h)
		}
		return rec
	}
	ask := func(body string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, blockeditor.WebViewPicturePath, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return r
	}
	load := func(address string) *http.Request {
		return ask(fmt.Sprintf(`{"session":%q,"request":"q1","address":%q}`, session, address))
	}
	if rec := do(httptest.NewRequest(http.MethodGet, blockeditor.WebViewPicturePath+"?session="+session, nil)); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET = %d", rec.Code)
	}
	if rec := do(load("/a.png")); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), small) {
		t.Fatalf("load = %d %s %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	for name, c := range map[string]struct {
		r    *http.Request
		code int
	}{
		"no picture":      {load("https://outside.example/x.png"), http.StatusNotFound},
		"not a picture":   {load("/page.html"), http.StatusUnsupportedMediaType},
		"unknown session": {ask(`{"session":"blp-0000","request":"q1","address":"/a.png"}`), http.StatusNotFound},
		"bad session":     {ask(`{"session":"../x","request":"q1","address":"/a.png"}`), http.StatusBadRequest},
		"unknown field":   {ask(fmt.Sprintf(`{"session":%q,"request":"q1","address":"/a.png","url":"x"}`, session)), http.StatusBadRequest},
		"trailing":        {ask(fmt.Sprintf(`{"session":%q,"request":"q1","address":"/a.png"}{}`, session)), http.StatusBadRequest},
		"long request":    {ask(`{"session":"` + strings.Repeat("a", 17000) + `"}`), http.StatusBadRequest},
		"form post":       {httptest.NewRequest(http.MethodPost, blockeditor.WebViewPicturePath, strings.NewReader("session="+session)), http.StatusUnsupportedMediaType},
	} {
		rec := do(c.r)
		if rec.Code != c.code || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || strings.Contains(rec.Body.String(), "<script>") {
			t.Errorf("%s = %d %s %s, want %d", name, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String(), c.code)
		}
	}
	other := load("/a.png")
	other.Header.Set("Sec-Fetch-Site", "cross-site")
	if rec := do(other); rec.Code != http.StatusForbidden || bytes.Contains(rec.Body.Bytes(), small) {
		t.Fatalf("request from another site = %d", rec.Code)
	}

	put := func(name string, data []byte) *http.Request {
		r := httptest.NewRequest(http.MethodPost, blockeditor.WebViewPicturePath, bytes.NewReader(data))
		r.Header.Set("Content-Type", "image/jpeg")
		r.Header.Set("Gofastr-Picture-Session", session)
		r.Header.Set("Gofastr-Picture-Request", "up1")
		r.Header.Set("Gofastr-Picture-Name", name)
		return r
	}
	if rec := do(put("caf%C3%A9%201.jpg", testJPEG(t, 32, 32))); rec.Code != http.StatusOK || rec.Body.String() != `{"ok":true,"address":"/stored/café 1.jpg"}` {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(put("a.jpg", small)); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("PNG upload = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(put("a.jpg", make([]byte, blockeditor.MaxPictureUploadBytes+1))); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload = %d", rec.Code)
	}
	if rec := do(put("%zz.jpg", testJPEG(t, 8, 8))); rec.Code != http.StatusBadRequest {
		t.Fatalf("upload with a broken name = %d", rec.Code)
	}

	// A cancel request and a page that goes away both stop the loader.
	for _, stop := range []func(cancel context.CancelFunc){
		func(context.CancelFunc) {
			if rec := do(ask(fmt.Sprintf(`{"session":%q,"request":"q1","cancel":true}`, session))); rec.Code != http.StatusOK {
				t.Errorf("cancel = %d", rec.Code)
			}
		},
		func(cancel context.CancelFunc) { cancel() },
	} {
		ctx, cancel := context.WithCancel(context.Background())
		code := make(chan int, 1)
		go func() {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, load("/slow.png").WithContext(ctx))
			code <- rec.Code
		}()
		<-started
		stop(cancel)
		select {
		case got := <-code:
			mustErrIf(t, got != http.StatusRequestTimeout, "cancelled load = %d", got)
		case <-time.After(2 * time.Second):
			t.Fatal("the loader was not cancelled")
		}
		cancel()
	}
	if rec := do(ask(`{"session":"blp-0000","request":"q1","cancel":true}`)); rec.Code != http.StatusNotFound {
		t.Fatalf("cancel for an unknown session = %d", rec.Code)
	}
}

// jsDescribe is describeMarkdown for the JavaScript codec.
const jsDescribe = `
const describeMarkdown = markdown => {
  const U = '\x1f', R = '\x1e', C = '\x1d', W = '\x1c';
  const codec = defs[0].codec;
  const blocks = codec.parseMarkdown(markdown, Infinity);
  let out = '';
  for (const b of blocks) {
    out += 'B' + U + b.kind + U + b.text + R;
    const p = b.kind === 'picture' ? codec.parsePicture(b.text) : null;
    if (p) out += 'P' + U + p.alt + U + p.address + U + p.title + U + codec.renderPicture(p) + R;
    const t = b.kind === 'table' ? codec.parseTable(b.text) : null;
    if (t) out += 'T' + U + t.header.join(C) + U + t.align.join(C) + U + t.rows.map(r => r.join(C)).join(W) + U + codec.renderTable(t) + R;
  }
  return out + 'R' + U + codec.renderMarkdown(blocks);
};
`

func TestWebViewPicturesAndTables(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	harness := webViewPrelude + jsDescribe + `
for (const [markdown, want] of [
` + vectorLiterals("[", ", ", "],", utf16Escape) + `]) {
  assert.equal(describeMarkdown(markdown), want, 'codec differs from Go for ' + JSON.stringify(markdown));
}

// What a browser has and the fake page lacks.
const urls = new Set();
let made = 0;
context.URL = function () {};
const unreadable = new Set();
context.URL.createObjectURL = blob => { const u = 'blob:' + (++made); urls.add(u); if (blob.broken) unreadable.add(u); return u; };
context.URL.revokeObjectURL = u => { urls.delete(u); };
const observers = [];
context.IntersectionObserver = function (cb) {
  this.seen = new Set();
  this.observe = n => this.seen.add(n);
  this.unobserve = n => this.seen.delete(n);
  this.disconnect = () => { this.gone = true; };
  this.show = nodes => cb(nodes.map(target => ({ target, isIntersecting: true })));
  this.hide = nodes => cb(nodes.map(target => ({ target, isIntersecting: false })));
  observers.push(this);
};
const sent = [];
context.XMLHttpRequest = function () {
  this.headers = {};
  this.upload = {};
  this.open = (method, url) => { this.method = method; this.url = url; };
  this.setRequestHeader = (k, v) => { this.headers[k] = v; };
  this.getResponseHeader = () => 'picture';
  this.send = body => { this.body = body; sent.push(this); };
  this.abort = () => { this.aborted = true; this.onabort(); };
  this.answer = (status, result) => { this.status = status; this.responseText = JSON.stringify(result); this.onload(); };
};
context.createImageBitmap = async file => {
  if (file.broken) throw new Error('not a picture');
  return { width: file.width, height: file.height, close() {} };
};
const drawn = [];
const plainCreate = document.createElement;
document.createElement = tag => {
  const node = plainCreate(tag);
  if (tag === 'img') {
    let src = '';
    Object.defineProperty(node, 'src', { get: () => src, set: v => { src = v; if (unreadable.has(v)) setTimeout(() => node.dispatch('error'), 0); } });
  }
  if (tag === 'canvas') {
    node.getContext = () => ({ fillRect() {}, drawImage(src, x, y, w, h) { drawn.push([w, h]); } });
    node.toBlob = (done, type, quality) => done({ size: quality > 0.6 && node.heavy ? 5 * 1024 * 1024 : 1000, type });
  }
  return node;
};
const settle = async () => { for (let i = 0; i < 12; i++) await new Promise(r => setTimeout(r, 0)); };
const find = (root, attr) => root.findAll(n => attr in n.attributes);
const shownOnly = nodes => nodes.filter(n => !n.hidden);
const pictureMark = new Map([['Gofastr-Block-Editor', 'picture'], ['Content-Type', 'image/png']]);
const answers = { '/files/a.png': 'ok', '/files/b.png': 'ok', '/files/down.png': 'fail', 'https://other.example/x.png': 'none' };
let pictureCalls = [];
let running = 0, most = 0;
nextFetchHandler = async (url, opts) => {
  if (url !== '/_blockeditor/picture') return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) };
  const body = JSON.parse(opts.body);
  pictureCalls.push({ ...body, signal: opts.signal, credentials: opts.credentials, redirect: opts.redirect });
  most = Math.max(most, ++running);
  await new Promise(r => setTimeout(r, 0));
  running--;
  const kind = answers[body.address] || 'ok';
  if (opts.signal && opts.signal.aborted) throw new Error('aborted');
  if (kind === 'none') return { ok: false, status: 404, headers: new Map([['Gofastr-Block-Editor', 'no-picture']]), blob: async () => ({ size: 1 }) };
  if (kind === 'fail') return { ok: false, status: 502, headers: pictureMark, blob: async () => ({ size: 1 }) };
  if (kind === 'html') return { ok: true, status: 200, headers: new Map([['Gofastr-Block-Editor', 'picture'], ['Content-Type', 'text/html']]), blob: async () => ({ size: 10 }) };
  if (kind === 'proxy') return { ok: true, status: 200, headers: new Map([['Content-Type', 'image/png']]), blob: async () => ({ size: 10 }) };
  return { ok: true, status: 200, headers: pictureMark, blob: async () => ({ size: 100 }) };
};
const source = [
  '![First \\[one\\]](</files/a.png>   \'T\')', 'Text with ![inline](/files/a.png) stays text.', '![](/files/b.png)',
  '![Down](/files/down.png)', '![Elsewhere](https://other.example/x.png)',
  'a|b\n-|:-:\n1 \\| one|2|3\nlast', '- ![in a list](/files/a.png)',
].join('\n\n');
const mountDoc = (doc, host = new MockNode('div')) => {
  const snapshot = d => ({ id: 'editor', name: 'gofastr.blockeditor/v1', payload: JSON.stringify(d), destinations: {} });
  const editor = defs[0].mount(host, snapshot(doc), { open: () => {} });
  return { host, editor, update: d => editor.update(snapshot(d)), kinds: () => find(host, 'data-kind').map(n => n.attributes['data-kind']) };
};
const saveOf = async host => {
  fetchCalls = [];
  find(host, 'data-gfw-be-save')[0].dispatch('click');
  await settle();
  const call = fetchCalls.find(c => c.url === '/_blockeditor/save');
  return call ? JSON.parse(call.opts.body).markdown : null;
};

// 1. Without a picture session nothing is fetched and the alt text shows.
{
  const { host, kinds } = mountDoc({ id: 'doc-p', markdown: source, saveSession: 'blk-0123456789abcdef' });
  assert.deepEqual(kinds(), ['picture', 'paragraph', 'picture', 'picture', 'picture', 'table', 'bullet']);
  await settle();
  assert.equal(pictureCalls.length, 0);
  const figures = find(host, 'data-gfw-be-picture');
  assert.ok(figures.every(f => f.attributes['data-state'] === 'none'));
  assert.equal(find(figures[0], 'data-gfw-be-picture-open')[0].attributes['aria-label'], 'Picture: First [one]');
  assert.equal(figures[0].findAll(n => n.tagName === 'SPAN')[0].textContent, 'First [one]');
  assert.equal(figures[1].findAll(n => n.tagName === 'SPAN')[0].textContent, 'Picture without description');
  assert.ok(figures.every(f => f.findAll(n => n.tagName === 'IMG').every(img => img.hidden && !img.src)));
  assert.equal(shownOnly(find(host, 'data-insert-kind').filter(n => n.attributes['data-insert-kind'] === 'picture')).length, 0);
  // Untouched pictures and tables are saved byte for byte.
  find(host, 'data-gfw-be-title')[0].value = 'T';
  find(host, 'data-gfw-be-title')[0].dispatch('input');
  assert.equal(await saveOf(host), source);
}

// 2. With a session, pictures near the screen load through Go, a few at a time.
{
  const many = Array.from({ length: 30 }, (_, i) => '![p' + i + '](/many/' + i + '.png)').join('\n\n');
  pictureCalls = [];
  const { host, editor, update } = mountDoc({ id: 'doc-many', markdown: many, pictureSession: 'blp-0123456789abcdef' });
  const io = observers[observers.length - 1];
  const figures = find(host, 'data-gfw-be-picture');
  assert.equal(io.seen.size, 30);
  await settle();
  assert.equal(pictureCalls.length, 0, 'loaded a picture that is off screen');
  io.show(figures.slice(0, 10));
  await settle();
  assert.equal(pictureCalls.length, 10);
  assert.ok(most <= 4, 'ran ' + most + ' loads at once');
  assert.deepEqual([pictureCalls[0].session, pictureCalls[0].address, pictureCalls[0].credentials, pictureCalls[0].redirect],
    ['blp-0123456789abcdef', '/many/0.png', 'same-origin', 'manual']);
  assert.ok(pictureCalls[0].request && pictureCalls[0].request !== pictureCalls[1].request);
  assert.equal(figures[0].attributes['data-state'], 'ready');
  const img = figures[0].findAll(n => n.tagName === 'IMG')[0];
  assert.ok(img.src.startsWith('blob:') && img.alt === 'p0' && !img.hidden);
  assert.equal(find(figures[0], 'data-gfw-be-picture-open')[0].attributes['aria-label'], 'Open picture: p0');
  assert.equal(figures[20].attributes['data-state'], 'idle');
  // The size is known after the first load and kept for the placeholder.
  img.naturalWidth = 400; img.naturalHeight = 300;
  img.dispatch('load');
  assert.equal(find(figures[0], 'data-gfw-be-picture-open')[0].style.aspectRatio, '400 / 300');
  // Off screen pictures are freed once more than 24 are kept.
  io.hide(figures.slice(0, 10));
  io.show(figures.slice(10, 30));
  await settle();
  assert.equal(pictureCalls.length, 30);
  assert.equal(figures.filter(f => f.attributes['data-state'] === 'ready').length, 24);
  assert.equal(urls.size, 24);
  assert.equal(figures[1].attributes['data-state'], 'idle');
  assert.equal(figures[1].findAll(n => n.tagName === 'IMG')[0].hidden, true);
  assert.equal(find(figures[0], 'data-gfw-be-picture-open')[0].style.aspectRatio, '400 / 300');
  // A refresh of the same document keeps the pictures: no new request, same nodes.
  const shown = figures[29].findAll(n => n.tagName === 'IMG')[0];
  update({ id: 'doc-many', markdown: many + '\n\nAdded elsewhere.', pictureSession: 'blp-0123456789abcdef', revision: 'r2' });
  await settle();
  assert.equal(pictureCalls.length, 30);
  assert.equal(find(host, 'data-gfw-be-picture')[29].findAll(n => n.tagName === 'IMG')[0], shown);
  assert.equal(io.seen.size, 30);
  // A tap opens the picture large, with zoom and a way back.
  const frame = find(figures[29], 'data-gfw-be-picture-open')[0];
  frame.dispatch('click');
  const viewer = find(host, 'data-gfw-be-viewer')[0];
  assert.equal(viewer.attributes.role, 'dialog');
  assert.equal(viewer.attributes['aria-label'], 'Picture: p29');
  assert.equal(document.activeElement.attributes['aria-label'], 'Close picture');
  const zoomIn = viewer.findAll(n => n.attributes['aria-label'] === 'Zoom in')[0];
  zoomIn.dispatch('click');
  assert.equal(viewer.attributes['data-zoom'], '150');
  const stage = find(viewer, 'data-gfw-be-viewer-stage')[0];
  stage.dispatch('pointerdown', { pointerId: 1, clientX: 0, clientY: 0 });
  stage.dispatch('pointerdown', { pointerId: 2, clientX: 100, clientY: 0 });
  stage.dispatch('pointermove', { pointerId: 2, clientX: 200, clientY: 0 });
  assert.equal(viewer.attributes['data-zoom'], '300');
  viewer.dispatch('keydown', { key: 'Escape', preventDefault() {} });
  assert.equal(find(host, 'data-gfw-be-viewer').length, 0);
  assert.equal(document.activeElement, frame);
  // Another document forgets them, and closing ends what still loads.
  update({ id: 'doc-other', markdown: '![x](/files/a.png)', pictureSession: 'blp-0123456789abcdef' });
  assert.equal(urls.size, 0);
  observers[observers.length - 1].show(find(host, 'data-gfw-be-picture'));
  const pending = pictureCalls[pictureCalls.length - 1];
  editor.dispose();
  assert.equal(pending.signal.aborted, true);
  await settle();
  assert.equal(urls.size, 0);
  assert.equal(io.gone, true);
}

// 3. Failed, refused and foreign answers, and editing the alt text.
{
  pictureCalls = [];
  const { host, editor } = mountDoc({ id: 'doc-p', markdown: source, saveSession: 'blk-0123456789abcdef', pictureSession: 'blp-0123456789abcdef' });
  const figures = find(host, 'data-gfw-be-picture');
  observers[observers.length - 1].show(figures);
  await settle();
  assert.deepEqual(figures.map(f => f.attributes['data-state']), ['ready', 'ready', 'failed', 'none']);
  assert.deepEqual(pictureCalls.map(c => c.address), ['/files/a.png', '/files/b.png', '/files/down.png', 'https://other.example/x.png']);
  assert.equal(find(figures[2], 'data-gfw-be-picture-open')[0].attributes['aria-label'], 'Picture: Down, picture could not be loaded');
  assert.equal(shownOnly(find(figures[3], 'data-gfw-be-picture-retry')).length, 0);
  const retry = shownOnly(find(figures[2], 'data-gfw-be-picture-retry'))[0];
  answers['/files/down.png'] = 'html';
  retry.dispatch('click');
  await settle();
  assert.equal(figures[2].attributes['data-state'], 'failed', 'showed a page as a picture');
  answers['/files/down.png'] = 'proxy';
  retry.dispatch('click');
  await settle();
  assert.equal(figures[2].attributes['data-state'], 'failed', 'took an answer that is not from Go');
  answers['/files/down.png'] = 'ok';
  retry.dispatch('click');
  await settle();
  assert.equal(figures[2].attributes['data-state'], 'ready');
  assert.equal(pictureCalls.length, 7);
  const altInput = find(figures[0], 'data-gfw-be-picture-alt-input')[0];
  assert.equal(altInput.hidden, true);
  find(figures[0], 'data-gfw-be-picture-alt')[0].dispatch('click');
  assert.equal(altInput.hidden, false);
  assert.equal(altInput.value, 'First [one]');
  altInput.value = 'A [new] one';
  altInput.dispatch('input');
  assert.equal(figures[0].findAll(n => n.tagName === 'IMG')[0].alt, 'A [new] one');
  const saved = await saveOf(host);
  assert.equal(saved, source.replace('![First \\[one\\]](</files/a.png>   \'T\')', '![A \\[new\\] one](/files/a.png "T")'));
  assert.equal(shownOnly(find(host, 'data-gfw-be-picture-replace')).length, 0, 'offers to replace without an uploader');
  editor.dispose();
  assert.equal(urls.size, 0);
}

// 4. Tables: cells, keys, rows, columns, alignment and the clean form.
{
  const { host, update } = mountDoc({ id: 'doc-t', markdown: source, saveSession: 'blk-0123456789abcdef' });
  const cells = () => find(host, 'data-gfw-be-cell');
  const cell = at => cells().find(n => n.attributes['data-gfw-be-cell'] === at);
  const region = find(host, 'data-gfw-be-table')[0];
  assert.equal(region.attributes.role, 'region');
  assert.equal(region.attributes['aria-label'], 'Table with 3 rows and 3 columns');
  assert.deepEqual(cells().map(n => n.value), ['a', 'b', '', '1 | one', '2', '3', 'last', '', '']);
  assert.equal(cell('0:1').attributes['aria-label'], 'Column 2 header');
  assert.equal(cell('1:1').attributes['aria-label'], 'Row 2, column 2, b');
  assert.equal(cell('1:1').style.textAlign, 'center');
  assert.equal(cell('1:1').attributes.enterkeyhint, 'next');
  const type = (at, value) => { const c = cell(at); c.dispatch('focus'); c.value = value; c.dispatch('input'); };
  type('0:2', 'c | d');
  assert.equal(cell('2:2').attributes['aria-label'], 'Row 3, column 3, c | d');
  let prevented = 0;
  const key = (at, k, more = {}) => cell(at).dispatch('keydown', { key: k, preventDefault() { prevented++; }, ...more });
  cell('1:0').dispatch('focus');
  key('1:0', 'Tab');
  assert.equal(document.activeElement, cell('1:1'));
  key('1:1', 'Enter');
  assert.equal(document.activeElement, cell('1:2'));
  key('1:2', 'Tab', { shiftKey: true });
  assert.equal(document.activeElement, cell('1:1'));
  key('0:0', 'Tab', { shiftKey: true });
  assert.equal(prevented, 3, 'kept Shift+Tab inside the table at its first cell');
  key('2:2', 'Tab');
  assert.equal(cells().length, 12);
  assert.equal(document.activeElement, cell('3:0'));
  assert.equal(find(host, 'data-gfw-be-announce')[0].textContent, 'Row added. 4 rows, 3 columns.');
  type('3:0', 'new ` + "`x|y`" + `');
  const action = name => find(host, 'data-gfw-be-table-action').find(n => n.attributes['data-gfw-be-table-action'] === name);
  cell('1:1').dispatch('focus');
  assert.equal(action('delete-row').attributes['aria-label'], 'Delete row 2');
  action('add-column').dispatch('click');
  assert.equal(document.activeElement, cell('1:2'));
  type('0:2', 'mid');
  const align = action('align');
  align.value = 'right';
  align.dispatch('change');
  assert.equal(cell('2:2').style.textAlign, 'right');
  cell('2:0').dispatch('focus');
  action('delete-row').dispatch('click');
  cell('0:0').dispatch('focus');
  assert.equal(action('delete-row').disabled, true);
  const clean = '| a | b | mid | c \\| d |\n| --- | :---: | ---: | --- |\n| 1 \\| one | 2 |  | 3 |\n| new ` + "`x\\\\|y`" + ` |  |  |  |';
  assert.equal(await saveOf(host), source.replace('a|b\n-|:-:\n1 \\| one|2|3\nlast', clean));
  cell('0:3').dispatch('focus');
  action('delete-column').dispatch('click');
  action('delete-column').dispatch('click');
  action('delete-column').dispatch('click');
  assert.equal(action('delete-column').disabled, true);
  assert.equal(cells().length, 3);
  // A cell over the limit keeps its text.
  type('1:0', 'x'.repeat(2049));
  assert.equal(cell('1:0').value, '1 | one');
  // Newer text arrives while a cell has the focus: the cell keeps it.
  await saveOf(host);
  const now = find(host, 'data-kind').length;
  cell('1:0').focus();
  cell('1:0').dispatch('focus');
  cell('1:0').selectionStart = cell('1:0').selectionEnd = 3;
  update({ id: 'doc-t', markdown: source.replace('a|b\n-|:-:\n1 \\| one|2|3\nlast', '| a |\n| --- |\n| 1 \\| one |\n| new ` + "`x\\\\|y`" + ` |') + '\n\nAdded elsewhere.', saveSession: 'blk-0123456789abcdef', revision: 'r2' });
  assert.equal(find(host, 'data-kind').length, now + 1);
  assert.equal(document.activeElement, cell('1:0'));
  assert.equal(document.activeElement.selectionStart, 3);
  // Read-only shows a real table without fields, and a table over a bound stays text.
  const big = '|' + 'h|'.repeat(21) + '\n|' + '-|'.repeat(21);
  const ro = mountDoc({ id: 'doc-ro', markdown: '| a | b |\n|:--|--:|\n| 1 | 2 |\n\n' + big, readOnly: true });
  assert.deepEqual(ro.kinds(), ['table', 'paragraph']);
  assert.equal(find(ro.host, 'data-gfw-be-cell').length, 0);
  assert.deepEqual(ro.host.findAll(n => n.tagName === 'TH').map(n => [n.textContent, n.attributes.scope, n.style.textAlign]), [['a', 'col', 'left'], ['b', 'col', 'right']]);
  assert.deepEqual(ro.host.findAll(n => n.tagName === 'TD').map(n => n.textContent), ['1', '2']);
  assert.equal(find(ro.host, 'data-gfw-be-table-action').length, 0);
  assert.equal(ro.host.findAll(n => n.tagName === 'TEXTAREA')[0].value, big);
}

// 5. Inserting a table from the block menu and the toolbar.
{
  const { host, kinds } = mountDoc({ id: 'doc-i', markdown: 'Intro', saveSession: 'blk-0123456789abcdef' });
  find(host, 'data-insert-kind').find(n => n.attributes['data-insert-kind'] === 'paragraph').dispatch('click');
  const input = host.findAll(n => n.tagName === 'TEXTAREA')[1];
  input.value = '/';
  input.dispatch('input', {});
  find(host, 'data-slash-insert').find(n => n.attributes['data-slash-insert'] === 'table').dispatch('click');
  assert.deepEqual(kinds(), ['paragraph', 'table']);
  assert.equal(document.activeElement.attributes['data-gfw-be-cell'], '0:0');
  assert.equal(find(host, 'data-gfw-be-cell').length, 9);
  find(host, 'data-insert-kind').find(n => n.attributes['data-insert-kind'] === 'table').dispatch('click');
  assert.deepEqual(kinds(), ['paragraph', 'table', 'table']);
  const empty = '|  |  |  |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |';
  assert.equal(await saveOf(host), 'Intro\n\n' + empty + '\n\n' + empty);
  assert.equal(defs[0].codec.parseMarkdown(empty)[0].kind, 'table');
}

// 6. Adding pictures: only with an uploader, sent as a JPEG, never written before it has an address.
{
  const doc = { id: 'doc-u', markdown: 'Intro\n\nOutro', saveSession: 'blk-0123456789abcdef', pictureSession: 'blu-0123456789abcdef', revision: 'r1' };
  const { host, editor, update, kinds } = mountDoc(doc);
  const addButton = find(host, 'data-insert-kind').find(n => n.attributes['data-insert-kind'] === 'picture');
  assert.equal(addButton.hidden, false);
  const picker = find(host, 'data-gfw-be-picture-file')[0];
  assert.equal(picker.attributes.accept, 'image/*');
  const pick = file => { picker.files = [file]; picker.dispatch('change'); };
  const figure = () => find(host, 'data-gfw-be-picture');
  sent.length = 0; drawn.length = 0;
  addButton.dispatch('click');
  pick({ name: 'IMG 0042.HEIC', type: 'image/heic', size: 3000000, width: 4000, height: 3000 });
  assert.deepEqual(kinds(), ['paragraph', 'paragraph', 'picture']);
  await settle();
  assert.deepEqual(drawn[0], [2048, 1536], 'a large photo is shrunk to 2048 pixels');
  assert.equal(sent.length, 1);
  assert.deepEqual([sent[0].method, sent[0].url, sent[0].headers['Content-Type'], sent[0].headers['Gofastr-Picture-Session'], sent[0].headers['Gofastr-Picture-Name'], sent[0].body.type],
    ['POST', '/_blockeditor/picture', 'image/jpeg', 'blu-0123456789abcdef', 'IMG%200042.jpg', 'image/jpeg']);
  assert.equal(figure()[0].attributes['data-state'], 'uploading');
  sent[0].upload.onprogress({ lengthComputable: true, loaded: 40, total: 100 });
  const progress = figure()[0].findAll(n => n.attributes.role === 'progressbar')[0];
  assert.equal(progress.attributes['aria-valuenow'], '40');
  assert.equal(shownOnly(find(host, 'data-gfw-be-picture-cancel')).length, 1);
  // A save during the upload stores neither a path nor a placeholder, and the block keeps its place.
  const first = host.findAll(n => n.tagName === 'TEXTAREA')[0];
  first.value = 'Intro!';
  first.dispatch('input', {});
  assert.equal(await saveOf(host), 'Intro!\n\nOutro');
  assert.deepEqual(kinds(), ['paragraph', 'paragraph', 'picture']);
  // Newer text from elsewhere does not push the block out either.
  update({ ...doc, markdown: 'Intro!\n\nMiddle\n\nOutro', revision: 'r2' });
  assert.deepEqual(kinds(), ['paragraph', 'paragraph', 'paragraph', 'picture']);
  pictureCalls = [];
  sent[0].answer(200, { ok: true, address: '/files/new 1.jpg', alt: 'A photo' });
  await settle();
  assert.equal(figure()[0].attributes['data-state'], 'ready');
  assert.equal(pictureCalls.length, 0, 'loaded the picture it had just sent');
  assert.equal(find(host, 'data-gfw-be-announce')[0].textContent, 'Picture added');
  assert.equal(await saveOf(host), 'Intro!\n\nMiddle\n\nOutro\n\n![A photo](</files/new 1.jpg>)');
  // Cancel removes the block and stops the request.
  addButton.dispatch('click');
  pick({ name: 'b.png', type: 'image/png', size: 1000, width: 10, height: 10 });
  await settle();
  shownOnly(find(host, 'data-gfw-be-picture-cancel'))[0].dispatch('click');
  assert.equal(sent[1].aborted, true);
  assert.deepEqual(kinds(), ['paragraph', 'paragraph', 'paragraph', 'picture']);
  // A refused picture stays, with a way to try again and a way to remove it.
  addButton.dispatch('click');
  pick({ name: 'c.png', type: 'image/png', size: 1000, width: 10, height: 10 });
  await settle();
  sent[2].answer(413, { ok: false, error: 'picture is too large' });
  await settle();
  assert.equal(figure()[1].attributes['data-state'], 'failed');
  assert.equal(find(figure()[1], 'data-gfw-be-picture-open')[0].attributes['aria-label'], 'Picture: no description, picture could not be added');
  shownOnly(find(figure()[1], 'data-gfw-be-picture-retry'))[0].dispatch('click');
  await settle();
  assert.equal(sent.length, 4);
  sent[3].answer(200, { ok: true, address: 'two\nlines' });
  await settle();
  assert.equal(figure()[1].attributes['data-state'], 'failed', 'wrote an address that is not one line');
  shownOnly(find(figure()[1], 'data-gfw-be-picture-remove'))[0].dispatch('click');
  assert.equal(figure().length, 1);
  // A file that is no picture, or too large to read, is not sent.
  for (const file of [{ name: 'x.txt', size: 10, broken: true }, { name: 'huge.jpg', size: 41 * 1024 * 1024, width: 1, height: 1 }]) {
    addButton.dispatch('click');
    pick(file);
    await settle();
    assert.equal(figure()[1].attributes['data-state'], 'failed');
    shownOnly(find(figure()[1], 'data-gfw-be-picture-remove'))[0].dispatch('click');
  }
  assert.equal(sent.length, 4);
  // Paste of a picture adds a block below the one typed in. Text on the clipboard wins.
  const second = host.findAll(n => n.tagName === 'TEXTAREA')[1];
  let stopped = 0;
  second.focus();
  second.dispatch('paste', { clipboardData: { getData: () => 'words', files: [{ name: 'p.png', type: 'image/png', size: 9, width: 4, height: 4 }] }, preventDefault() { stopped++; } });
  assert.equal(stopped, 0);
  second.dispatch('paste', { clipboardData: { getData: () => '', files: [{ name: 'p.png', type: 'image/png', size: 9, width: 4, height: 4 }] }, preventDefault() { stopped++; } });
  assert.equal(stopped, 1);
  assert.deepEqual(kinds(), ['paragraph', 'paragraph', 'picture', 'paragraph', 'picture']);
  assert.equal(document.activeElement, host.findAll(n => n.tagName === 'TEXTAREA')[1]);
  await settle();
  // Replace keeps the old picture in the text until the new one has an address.
  find(figure()[1], 'data-gfw-be-picture-replace')[0].dispatch('click');
  pick({ name: 'r.png', type: 'image/png', size: 9, width: 4, height: 4 });
  await settle();
  assert.equal(await saveOf(host), 'Intro!\n\nMiddle\n\nOutro\n\n![A photo](</files/new 1.jpg>)');
  sent[sent.length - 1].answer(200, { ok: true, address: '/files/new2.jpg', alt: 'ignored' });
  await settle();
  // Leaving the document ends the upload that still runs: its picture is not added.
  const open = sent[4];
  assert.equal(open.aborted, undefined);
  editor.dispose();
  assert.equal(open.aborted, true);
  const left = fetchCalls.filter(c => c.url === '/_blockeditor/save').map(c => JSON.parse(c.opts.body)).filter(b => b.markdown);
  assert.ok(left.every(b => !b.markdown.includes('p.png') && !b.markdown.includes('blob:')));
  assert.equal(urls.size, 0);
}

// 7. A read-only document and one whose session has no uploader offer no way to add.
{
  const ro = mountDoc({ id: 'doc-r', markdown: '![a](/files/a.png)', pictureSession: 'blu-0123456789abcdef', readOnly: true });
  observers[observers.length - 1].show(find(ro.host, 'data-gfw-be-picture'));
  await settle();
  assert.equal(find(ro.host, 'data-gfw-be-picture')[0].attributes['data-state'], 'ready');
  assert.equal(shownOnly(find(ro.host, 'data-gfw-be-picture-alt')).length + shownOnly(find(ro.host, 'data-gfw-be-picture-replace')).length, 0);
  const loadOnly = mountDoc({ id: 'doc-l', markdown: 'x', pictureSession: 'blp-0123456789abcdef' });
  assert.equal(shownOnly(find(loadOnly.host, 'data-insert-kind').filter(n => n.attributes['data-insert-kind'] === 'picture')).length, 0);
  assert.equal(shownOnly(find(loadOnly.host, 'data-slash-insert').filter(n => n.attributes['data-slash-insert'] === 'picture')).length, 0);
  assert.throws(() => mountDoc({ id: 'doc-x', markdown: 'x', pictureSession: 'https://example.test/' }));
}
// 8. A file picked for one document is not added to the one shown since.
{
  const doc = { id: 'doc-a', markdown: 'A', saveSession: 'blk-0123456789abcdef', pictureSession: 'blu-0123456789abcdef' };
  const { host, editor, update, kinds } = mountDoc(doc);
  const picker = find(host, 'data-gfw-be-picture-file')[0];
  const add = () => find(host, 'data-insert-kind').find(n => n.attributes['data-insert-kind'] === 'picture').dispatch('click');
  const file = { name: 'late.png', type: 'image/png', size: 9, width: 4, height: 4 };
  const before = sent.length;
  add();
  update({ ...doc, id: 'doc-b', markdown: 'B' });
  picker.files = [file];
  picker.dispatch('change');
  await settle();
  assert.deepEqual(kinds(), ['paragraph'], 'added a picture that was picked for another document');
  add();
  update({ ...doc, id: 'doc-b', markdown: 'B', pictureSession: 'blu-fedcba9876543210' });
  picker.files = [file];
  picker.dispatch('change');
  await settle();
  assert.deepEqual(kinds(), ['paragraph'], 'added a picture that was picked for another session');
  assert.equal(sent.length, before);
  editor.dispose();
}

// 9. In a native shell every request goes over its channel, which keeps the body.
{
  const carried = [];
  let release = () => {};
  window.__gofastr_transport = async (url, opts) => {
    const call = { url, opts, json: typeof opts.body === 'string' ? JSON.parse(opts.body) : null };
    carried.push(call);
    if (url === '/_blockeditor/save') return { ok: true, status: 200, type: 'basic', headers: ours, json: async () => ({ ok: true }) };
    if (call.json && call.json.cancel) return { ok: true, status: 200, headers: pictureMark, text: async () => '{"ok":true}' };
    if (call.json) return { ok: true, status: 200, headers: pictureMark, blob: async () => ({ size: 100 }) };
    await new Promise(resolve => { release = resolve; });
    return { ok: true, status: 200, headers: pictureMark, text: async () => JSON.stringify({ ok: true, address: '/files/sent.jpg' }) };
  };
  const stock = context.XMLHttpRequest;
  context.XMLHttpRequest = function () { throw new Error('the shell loses the body of this request'); };
  fetchCalls = [];
  const { host, editor, kinds } = mountDoc({ id: 'doc-n', markdown: '![a](/files/a.png)\n\nText', saveSession: 'blk-0123456789abcdef', pictureSession: 'blu-0123456789abcdef' });
  observers[observers.length - 1].show(find(host, 'data-gfw-be-picture'));
  await settle();
  assert.equal(find(host, 'data-gfw-be-picture')[0].attributes['data-state'], 'ready');
  assert.deepEqual([carried[0].url, carried[0].json.address], ['/_blockeditor/picture', '/files/a.png']);
  const picker = find(host, 'data-gfw-be-picture-file')[0];
  const pick = () => {
    find(host, 'data-insert-kind').find(n => n.attributes['data-insert-kind'] === 'picture').dispatch('click');
    picker.files = [{ name: 'n.png', type: 'image/png', size: 9, width: 4, height: 4 }];
    picker.dispatch('change');
  };
  pick();
  await settle();
  const upload = carried[carried.length - 1];
  assert.deepEqual([upload.url, upload.opts.method, upload.opts.body.type, upload.opts.headers['Gofastr-Picture-Session']],
    ['/_blockeditor/picture', 'POST', 'image/jpeg', 'blu-0123456789abcdef']);
  // The channel does not tell how far an upload is, so the bar shows no number.
  const bar = find(host, 'data-gfw-be-picture')[1].findAll(n => n.attributes.role === 'progressbar')[0];
  assert.equal(bar.hidden, false);
  assert.equal(bar.attributes['data-progress'], 'unknown');
  assert.equal(bar.attributes['aria-valuenow'], undefined);
  assert.equal(bar.attributes['aria-valuetext'], 'Sending');
  release();
  await settle();
  assert.deepEqual(kinds(), ['picture', 'paragraph', 'picture']);
  assert.equal(find(host, 'data-gfw-be-picture')[1].attributes['data-state'], 'ready');
  // Cancel tells Go, since closing a request over the channel does not.
  pick();
  await settle();
  const request = carried[carried.length - 1].opts.headers['Gofastr-Picture-Request'];
  shownOnly(find(host, 'data-gfw-be-picture-cancel'))[0].dispatch('click');
  const cancel = carried[carried.length - 1];
  assert.deepEqual([cancel.url, cancel.json.cancel, cancel.json.request, cancel.json.session], ['/_blockeditor/picture', true, request, 'blu-0123456789abcdef']);
  // Saves and their cancellation take the same way.
  find(host, 'data-gfw-be-save')[0].dispatch('click');
  await settle();
  const save = carried.find(c => c.url === '/_blockeditor/save');
  assert.equal(save.json.markdown, '![a](/files/a.png)\n\nText\n\n![](/files/sent.jpg)');
  assert.equal(fetchCalls.length, 0, 'a request went past the shell');
  editor.dispose();
  delete window.__gofastr_transport;
  context.XMLHttpRequest = stock;
}
// 10. ChromeOnFocus keeps the main toolbar and table actions hidden until focused.
{
  const { host, editor, update } = mountDoc({
    id: 'doc-focus',
    markdown: 'Body\n\n| A | B |\n|---|---|\n| 1 | 2 |',
    chromeOnFocus: true,
  });
  const toolbar = host.findAll(n => n.attributes.class === 'gfw-be-toolbar')[0];
  const tableBar = host.findAll(n => n.attributes.class === 'gfw-be-table-actions')[0];
  const cell = host.findAll(n => n.attributes['data-gfw-be-cell'] === '1:0')[0];
  const root = find(host, 'data-gfw-blockeditor')[0];
  assert.equal(toolbar.hidden, true, 'main toolbar should be hidden at rest');
  assert.equal(tableBar.hidden, true, 'table actions bar should be hidden at rest');
  document.activeElement = cell;
  root.dispatch('focusin');
  assert.equal(toolbar.hidden, false, 'main toolbar should appear on focus');
  assert.equal(tableBar.hidden, false, 'table actions bar should appear when table cell is focused');
  document.activeElement = null;
  root.dispatch('focusout');
  await settle();
  assert.equal(toolbar.hidden, true, 'main toolbar should hide again after blur');
  assert.equal(tableBar.hidden, true, 'table actions bar should hide again after blur');
  // Switching from a populated doc to an empty doc (and back) recomputes idle chrome.
  update({ id: 'doc-empty-switch', markdown: '', chromeOnFocus: true });
  assert.equal(toolbar.hidden, false, 'empty doc should show toolbar even when unfocused');
  update({ id: 'doc-filled-switch', markdown: 'Filled again', chromeOnFocus: true });
  assert.equal(toolbar.hidden, true, 'switching back to populated doc should hide idle toolbar');
  editor.dispose();
}
console.log('WebView pictures and tables OK');
})().catch(err => { console.error(err); process.exit(1); });
`
	output, err := runNode(t, node, harness)
	if err != nil || !strings.Contains(string(output), "WebView pictures and tables OK") {
		t.Fatalf("WebView pictures and tables: %v\n%s", err, output)
	}
}
