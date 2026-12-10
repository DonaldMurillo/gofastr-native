package nativeui_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestRichTextDefinition(t *testing.T) {
	const raw = "{\\rtf1 <b>literal</b>}\n"
	rich := nativeui.RichText{{Text: raw}, {Text: "Café", Bold: true}}
	requirements := []nativeui.Requirement{{Capability: nativeui.CapabilityRichText, AllowFallback: true}}
	app := richTextApp(t, nativeui.Screen{Title: "Notice", RichText: rich, Requires: requirements})
	encoded, err := app.RenderJSON(t.Context(), "/", "{}")
	var response nativeui.Response
	if err != nil || json.Unmarshal([]byte(encoded), &response) != nil || response.Screen == nil {
		t.Fatalf("render: %v %s", err, encoded)
	}
	screen := response.Screen
	if screen.Text != "" || !slices.Equal(screen.RichText, rich) || screen.RichText.PlainText() != raw+"Café" ||
		!slices.Equal(screen.Requires, []nativeui.Requirement{{Capability: nativeui.CapabilityRichText}}) || !requirements[0].AllowFallback {
		t.Fatalf("rich text definition: %s", encoded)
	}
	outline := nativeui.Outline(app, *screen)
	if outline.Content != "rich-text" || !slices.Equal(outline.Requires, screen.Requires) {
		t.Fatalf("rich text outline: %+v", outline)
	}

	for _, test := range []struct {
		name   string
		screen nativeui.Screen
	}{
		{"empty document", nativeui.Screen{RichText: nativeui.RichText{}}},
		{"empty span", nativeui.Screen{RichText: nativeui.RichText{{Text: "A"}, {}}}},
		{"whitespace only", nativeui.Screen{RichText: nativeui.RichText{{Text: " \n "}}}},
		{"invalid UTF-8", nativeui.Screen{RichText: nativeui.RichText{{Text: "A\xff"}}}},
		{"NUL", nativeui.Screen{RichText: nativeui.RichText{{Text: "A\x00"}}}},
		{"CRLF", nativeui.Screen{RichText: nativeui.RichText{{Text: "A\r\n"}}}},
		{"tab", nativeui.Screen{RichText: nativeui.RichText{{Text: "A\t"}}}},
		{"too many spans", nativeui.Screen{RichText: slices.Repeat(nativeui.RichText{{Text: "a"}}, 65)}},
		{"combined byte limit", nativeui.Screen{RichText: nativeui.RichText{{Text: strings.Repeat("é", 4096)}, {Text: "a"}}}},
		{"with plain text", nativeui.Screen{RichText: rich, Text: "plain"}},
		{"with list", nativeui.Screen{RichText: rich, List: &nativeui.List{}}},
		{"with form", nativeui.Screen{RichText: rich, Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "text", Label: "Text", Kind: "text"}}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.screen.Title = "Notice"
			if _, err := richTextApp(t, test.screen).Render(t.Context(), "/", nil); err == nil {
				t.Fatal("render accepted an invalid rich text definition")
			}
		})
	}
	max := slices.Repeat(nativeui.RichText{{Text: strings.Repeat("é", 64)}}, 64)
	if _, err := richTextApp(t, nativeui.Screen{Title: "Notice", RichText: max}).Render(t.Context(), "/", nil); err != nil {
		t.Fatalf("render at both bounds: %v", err)
	}
}

func TestRichTextNegotiation(t *testing.T) {
	app := richTextApp(t, nativeui.Screen{Title: "Notice", RichText: nativeui.RichText{{Text: "Open", Bold: true}}})
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, support := range []nativeui.Support{"", nativeui.SupportUnavailable, nativeui.SupportFallback, nativeui.SupportAvailable} {
		caps := map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation: nativeui.SupportAvailable,
			nativeui.CapabilityEditor:     nativeui.SupportAvailable,
		}
		if support != "" {
			caps[nativeui.CapabilityRichText] = support
		}
		hello := rt.Handle(t.Context(), nativeui.Command{Kind: "hello", Version: 1, Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "win32", Capabilities: caps}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		open := rt.Handle(t.Context(), nativeui.Command{Kind: "open", Version: 1, Connection: hello.Connection, Route: "/"})
		if support == nativeui.SupportAvailable {
			if open.Error != nil || open.Screen == nil || open.Editor != nil || open.Screen.RichText.PlainText() != "Open" {
				t.Fatalf("rich text did not open as read-only content: %+v", open)
			}
		} else if open.Error == nil || open.Error.Code != "unsupported" || open.Instance != "" {
			t.Fatalf("support %q mounted the screen: %+v", support, open)
		}
	}
}

func richTextApp(t *testing.T, screen nativeui.Screen) *nativeui.App {
	t.Helper()
	app, err := nativeui.New("/", nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return screen, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return app
}
