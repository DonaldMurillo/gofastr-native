// Package gallery is a runnable catalog of the screen contracts nativeui
// supports today. Each demo states what it needs and declares Requires, so a
// renderer without that capability refuses to open it instead of the demo
// faking a result. Demo state lives in memory; there is no repository.
package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/brightness"
	"github.com/DonaldMurillo/gofastr-native/device/calendar"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Root is the first screen.
const Root = "/gallery"

// LegacyRenderPath is the matrix copy shown when a screen renders outside a
// negotiated Runtime connection, for example through the legacy Render export.
const LegacyRenderPath = "unknown (legacy render path)"

// MatrixFooter qualifies every capability value the gallery prints.
const MatrixFooter = "Advertised by this renderer build. Not proof of device support."

// New returns the gallery screens with fresh in-memory demo state.
func New() (*nativeui.App, error) { return newApp(nil) }

type state struct {
	mu           sync.Mutex
	saved        map[string]string
	offset       string
	revised      bool
	tableRefresh int
	gain         int
	version      int
	progress     int32
	changed      chan struct{}
}

// newApp registers every route. onCall, when set, observes each application
// handler invocation as "<route pattern> <handler>", so tests can prove a
// refused screen ran nothing.
func newApp(onCall func(string)) (*nativeui.App, error) {
	demo := &state{saved: map[string]string{}, changed: make(chan struct{})}
	called := func(name string) {
		if onCall != nil {
			onCall(name)
		}
	}
	images, err := demoImages()
	if err != nil {
		return nil, err
	}
	ocrDemo, err := ocrRoute(called)
	if err != nil {
		return nil, err
	}
	controls := append([]nativeui.Row{
		{ID: "fields", Title: "Form fields", Subtitle: "Text, choices, dates and times", Destination: "/gallery/fields"},
		{ID: "number", Title: "Number field", Subtitle: "Optional decimal with a minimum and maximum", Destination: "/gallery/number"},
		{ID: "slider", Title: "Slider", Subtitle: "Adjust gain in 3 dB steps", Destination: "/gallery/slider"},
		{ID: "table", Title: "Sortable table", Subtitle: "Sort stock counts or open a row to edit its note", Destination: "/gallery/table"},
	}, platformControlRows()...)
	routes := []nativeui.Route{
		tabRoot(Root, "controls", "Controls", append(controls,
			nativeui.Row{ID: "document", Title: "Document form", Subtitle: "Document style with a details section", Icon: nativeui.IconFile, Destination: "/gallery/document"},
			nativeui.Row{ID: "progress", Title: "Progress indicator", Destination: "/gallery/progress"},
			nativeui.Row{ID: "draft", Title: "Drafts", Subtitle: "Local recovery and the leave prompt", Destination: "/gallery/draft"},
			nativeui.Row{ID: "unknown", Title: "Simulated unknown save", Subtitle: "Lost confirmation and reset", Destination: "/gallery/unknown"},
			nativeui.Row{ID: "rich-text", Title: "Rich text", Subtitle: "Read a notice with bold emphasis", Destination: "/gallery/rich-text"},
			nativeui.Row{ID: "secure-text", Title: "Secure text field", Subtitle: "Masked input omitted from drafts", Destination: "/gallery/secure-text"},
		), called),
		fieldsRoute(demo, called),
		numberRoute(demo, called),
		progressRoute(demo, called),
		tableRoute(demo, called),
		tableDetailRoute(called),
		secureTextRoute(called),
		sliderRoute(demo, called),
		documentRoute(demo, called),
		draftRoute(called),
		unknownRoute(called),
		richTextRoute(demo, called),
		tabRoot("/lists", "lists", "Lists", []nativeui.Row{
			{ID: "browse", Title: "Search, filter and page", Subtitle: "60 generated rows", Destination: "/lists/browse"},
			{ID: "grid", Title: "Grid", Subtitle: "Select items and reverse their order", Destination: "/lists/grid"},
			{ID: "actions", Title: "Row actions", Subtitle: "Leading and trailing swipe actions", Destination: "/lists/actions"},
			{ID: "select", Title: "Selection", Subtitle: "Pick up to three rows", Destination: "/lists/select"},
			{ID: "empty", Title: "Empty list", Destination: "/lists/empty"},
			{ID: "live", Title: "Live list", Subtitle: "Refreshes when Go data changes", Destination: "/lists/live"},
			{ID: "reorder", Title: "Reorder a list", Subtitle: "Move steps up or down", Destination: "/lists/reorder"},
			{ID: "sections", Title: "Sectioned list", Subtitle: "Select tasks across sections", Destination: "/lists/sections"},
			{ID: "board", Title: "Card board", Subtitle: "Drag cards between and inside columns", Destination: "/lists/board"},
			{ID: "history", Title: "Open at an item", Subtitle: "Scroll to a row and load earlier rows", Destination: "/lists/history"},
			{ID: "thread", Title: "Message thread", Subtitle: "Keeps the reading place as messages load", Destination: "/lists/thread"},
		}, called),
		browseRoute(called),
		gridRoute(called),
		{Path: "/lists/rows/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			called("/lists/rows/{id} screen")
			number, err := strconv.Atoi(request.Params["id"])
			if err != nil || number < 1 || number > browseRows {
				return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "That row does not exist."}
			}
			return nativeui.Screen{Title: rowTitle(number), Text: "Row details come from the route parameter. Nothing is stored."}, nil
		}},
		rowActionsRoute(called),
		selectRoute(called),
		{Path: "/lists/empty", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/lists/empty screen")
			return nativeui.Screen{Title: "Empty list", List: &nativeui.List{Empty: "Nothing here yet.\nThis list is empty on purpose.", Rows: []nativeui.Row{}}}, nil
		}},
		liveRoute(demo, called),
		sectionedRoute(called),
		tabRoot("/feedback", "feedback", "Feedback", feedbackRows(), called),
		presentRoute(called),
		{Path: "/feedback/effects", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/feedback/effects screen")
			return nativeui.Screen{Title: "Effects", List: &nativeui.List{Rows: []nativeui.Row{
				{ID: "haptic", Title: "Haptic", Destination: "/feedback/effects/haptic"},
				{ID: "announcement", Title: "Announcement", Destination: "/feedback/effects/announcement"},
				{ID: "share", Title: "Share text", Destination: "/feedback/effects/share"},
				{ID: "navigation", Title: "Push and pop", Destination: "/feedback/navigation"},
				{ID: "sheet", Title: "Sheet and dismiss", Destination: "/feedback/sheet"},
			}}}, nil
		}},
		effectRoute(called),
		{Path: "/feedback/text", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/feedback/text screen")
			return nativeui.Screen{Title: "Text", Text: sampleText}, nil
		}},
		{Path: "/feedback/images", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/feedback/images screen")
			return nativeui.Screen{Title: "Images", Text: "Go draws both previews at startup with image/png. nativeui.NewImage re-encodes them without metadata.", Images: images}, nil
		}},
		tabRoot("/device", "device", "Device", []nativeui.Row{
			{ID: "capabilities", Title: "Capability matrix", Subtitle: "Renderer support by feature", Destination: "/device/capabilities"},
			{ID: "files", Title: "Files", Subtitle: "Export and import", Icon: nativeui.IconFile, Destination: "/device/files"},
			{ID: "document-scan", Title: "Scan document", Subtitle: "Camera pages in one PDF", Icon: nativeui.IconFile, Destination: "/device/document-scan"},
			{ID: "ocr", Title: "Text recognition", Destination: "/device/ocr"},
			{ID: "calendar", Title: "Add to calendar", Destination: "/device/calendar"},
			{ID: "contacts", Title: "Contacts", Subtitle: "Choose one phone number", Destination: "/device/contacts"},
			{ID: "clipboard", Title: "Clipboard", Destination: "/device/clipboard"},
			{ID: "brightness", Title: "Window brightness", Destination: "/device/brightness"},
			{ID: "share-text", Title: "System share", Destination: "/device/share-text"},
			{ID: "protected", Title: "Protected screen", Destination: "/device/protected"},
			{ID: "more", Title: "More device features", Destination: "/device/more"},
		}, called),
		{Path: matrixPath, Screen: func(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
			called(matrixPath + " screen")
			return matrixScreen(ctx, request.Values["q"]), nil
		}},
		{Path: matrixPath + "/{id}", Screen: matrixDetail},
		filesRoute(called),
		documentScanRoute(called),
		brightnessRoute(),
		ocrDemo,
		serviceRoute("/device/calendar", "Add to calendar", "Opens an editable one-hour event. Closing the editor does not confirm a save.", "calendar", "Add to calendar", nativeui.CapabilityCalendar, nativeui.ServiceRequest{ID: "calendar", Calendar: &calendar.Request{Operation: calendar.Edit}}, called),
		contactsRoute(demo),
		clipboardRoute(called),
		serviceRoute("/device/share-text", "System share", "Opens the system share sheet with a fixed sentence.", "share", "Share text",
			nativeui.CapabilitySharing, nativeui.ServiceRequest{ID: "share", Share: &sharing.Request{Title: "Gallery", Text: "Shared from the GoFastr gallery."}}, called),
		{Path: "/device/protected", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/device/protected screen")
			return nativeui.Screen{Title: "Protected screen", Text: "Native hosts hide this screen in app snapshots and replace it with the lock screen when the app goes to the background. Renderers without privacy/v1, such as the browser, refuse to open it.",
				Protection: &nativeui.ScreenProtection{LockRoute: "/device/locked"}}, nil
		}},
		{Path: "/device/locked", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/device/locked screen")
			return nativeui.Screen{Title: "Locked", Text: "The protected screen was retired when the app left the foreground. Open it again from Device."}, nil
		}},
		{Path: "/device/more", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called("/device/more screen")
			return nativeui.Screen{Title: "More device features", Text: moreText}, nil
		}},
	}
	routes = append(routes, reorderRoutes(called)...)
	routes = append(routes, boardRoutes(called)...)
	routes = append(routes, historyRoutes(called)...)
	routes = append(routes, navigationRoutes(called)...)
	return platformApp(routes)
}

func brightnessRoute() nativeui.Route {
	return nativeui.Route{
		Path: "/device/brightness",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			contract, _ := nativeui.RendererContract(ctx)
			text := "Set this window to 40% brightness. Reset restores the previous brightness. Leaving this screen also resets it."
			if contract.Renderer == "uikit" {
				text = "Set the active display to 40% brightness while this screen stays active (iOS adjusts the entire display). Reset, leaving this screen, or switching apps restores your previous brightness unless you change it manually."
			}
			return nativeui.Screen{
				Title:    "Window brightness",
				Text:     text,
				Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityWindowBrightness}},
				Actions: []nativeui.Action{
					{ID: "reset-brightness", Label: "Reset", Leading: true},
					{ID: "set-brightness", Label: "Set to 40%", Primary: true},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"set-brightness": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "brightness", Brightness: &brightness.Request{Operation: brightness.Set, Percent: new(40)}}}, nil
			},
			"reset-brightness": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "brightness", Brightness: &brightness.Request{Operation: brightness.Reset}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"brightness": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: result.Message}, nil
			},
		},
	}
}

func contactsRoute(demo *state) nativeui.Route {
	request := contacts.Request{Fields: []contacts.Field{contacts.Phone}}
	return nativeui.Route{Path: "/device/contacts", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		demo.mu.Lock()
		text := demo.saved["contact"]
		demo.mu.Unlock()
		if text == "" {
			text = "Choose one contact phone number. Only the selected name and number are read; nothing is saved to disk."
		}
		return nativeui.Screen{Title: "Contacts", Text: text, Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityContacts}}, Actions: []nativeui.Action{{ID: "choose", Label: "Choose contact", Primary: true}}}, nil
	}, Actions: map[string]nativeui.Handle{"choose": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		copied := request
		return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "contact", Contacts: &copied}}, nil
	}}, Services: map[string]nativeui.ServiceRespond{"contact": func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
		if result.Status != nativeui.EffectCompleted || result.Contacts == nil || len(result.Contacts.Contacts) != 1 {
			return nativeui.Result{}, nil
		}
		contact := result.Contacts.Contacts[0]
		text := strings.TrimSpace(contact.GivenName + " " + contact.FamilyName)
		if len(contact.Phones) > 0 {
			text += "\n" + contact.Phones[0].Value
		}
		demo.mu.Lock()
		demo.saved["contact"] = text
		demo.mu.Unlock()
		return nativeui.Result{Announcement: "Contact selected."}, nil
	}}}
}

var tabs = []nativeui.Tab{
	{ID: "controls", Label: "Controls", Route: Root, Icon: nativeui.IconCompose},
	{ID: "lists", Label: "Lists", Route: "/lists", Icon: nativeui.IconNotes},
	{ID: "feedback", Label: "Feedback", Route: "/feedback", Icon: nativeui.IconInfo},
	{ID: "device", Label: "Device", Route: "/device", Icon: nativeui.IconSettings},
}

func tabRoot(path, id, title string, rows []nativeui.Row, called func(string)) nativeui.Route {
	return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(path + " screen")
		screen := nativeui.Screen{Title: title, LargeTitle: true, Tabs: tabs, ActiveTab: id, List: &nativeui.List{Rows: rows}}
		if path == Root {
			screen.Actions = []nativeui.Action{{ID: "draft-window", Label: "Open draft in new window", Primary: true, WindowRoute: "/gallery/draft"}}
		}
		return screen, nil
	}}
}

func editor() []nativeui.Requirement {
	return []nativeui.Requirement{{Capability: nativeui.CapabilityEditor}}
}

func fieldsRoute(demo *state, called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/gallery/fields", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/gallery/fields screen")
		demo.mu.Lock()
		saved := demo.saved
		demo.mu.Unlock()
		return nativeui.Screen{Title: "Form fields", Requires: editor(),
			Actions: []nativeui.Action{{ID: "validate", Label: "Validate"}, {ID: "save", Label: "Save", Primary: true, Commit: true}},
			Form: &nativeui.Form{Status: "Saved values last until the gallery stops.", Fields: []nativeui.Field{
				{Key: "name", Label: "Name", Placeholder: "Required", Kind: "text", Style: "title", Required: true, Value: saved["name"]},
				{Key: "notes", Label: "Notes", Placeholder: "Several lines", Kind: "multiline", Style: "body", Value: saved["notes"]},
				{Key: "subscribed", Label: "Subscribe", Kind: "toggle", Value: saved["subscribed"]},
				{Key: "day", Label: "Day", Kind: "date", Value: saved["day"]},
				{Key: "at", Label: "Time", Kind: "time", Value: saved["at"]},
				{Key: "size", Label: "Size", Kind: "select", Value: saved["size"], Options: []nativeui.Option{
					{Value: "", Label: "Choose a size"}, {Value: "small", Label: "Small"}, {Value: "medium", Label: "Medium"}, {Value: "huge", Label: "Huge (unavailable)", Disabled: true}}},
				{Key: "fixed", Label: "Fixed", Kind: "text", Style: "detail", Disabled: true, Value: "Disabled fields cannot change"},
			}}}, nil
	}, Actions: map[string]nativeui.Handle{
		"validate": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			called("/gallery/fields validate")
			if strings.TrimSpace(request.Values["name"]) == "" {
				return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Fix the highlighted field.", Fields: map[string]string{"name": "Enter a name."}}
			}
			return nativeui.Result{Announcement: "All fields are valid."}, nil
		},
		"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			called("/gallery/fields save")
			if strings.TrimSpace(request.Values["name"]) == "" {
				return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Fix the highlighted field.", Fields: map[string]string{"name": "Enter a name."}}
			}
			values := map[string]string{}
			for _, key := range []string{"name", "notes", "subscribed", "day", "at", "size"} {
				values[key] = request.Values[key]
			}
			values["fixed"] = "Disabled fields cannot change"
			demo.mu.Lock()
			demo.saved = values
			demo.mu.Unlock()
			return nativeui.Result{Saved: &nativeui.SavedState{Route: "/gallery/fields", Values: values}, Announcement: "Saved in memory."}, nil
		},
	}}
}

func numberRoute(demo *state, called func(string)) nativeui.Route {
	const route = "/gallery/number"
	return nativeui.Route{Path: route, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		demo.mu.Lock()
		offset := demo.offset
		demo.mu.Unlock()
		return nativeui.Screen{Title: "Number field", Prompt: "Optional offset, -10.5 to 10.5 mm", Requires: editor(),
			Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
			Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "offset", Label: "Offset (mm)", Kind: "number", Value: offset, Number: &nativeui.NumberRange{Min: -10.5, Max: 10.5}},
				{Key: "reference", Label: "Reference (mm)", Kind: "number", Value: "0", Disabled: true, Number: &nativeui.NumberRange{}},
			}, Draft: &nativeui.Draft{Key: "gallery-number", Changed: "Draft saved on this device.", Restored: "Restored your offset draft.",
				Title: "Keep this draft?", Message: "Your offset has unsaved changes.", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"}}}, nil
	}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called(route + " save")
		demo.mu.Lock()
		demo.offset = request.Values["offset"]
		demo.mu.Unlock()
		return nativeui.Result{Saved: &nativeui.SavedState{Route: route}, Announcement: "Offset saved in memory."}, nil
	}}}
}

func richTextRoute(demo *state, called func(string)) nativeui.Route {
	const route = "/gallery/rich-text"
	return nativeui.Route{Path: route, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		demo.mu.Lock()
		revised := demo.revised
		demo.mu.Unlock()
		hours := "10 a.m. to 4 p.m."
		if revised {
			hours = "Noon to 6 p.m."
		}
		return nativeui.Screen{
			Title:   "Reading room hours",
			Actions: []nativeui.Action{{ID: "update", Label: "Switch hours", Primary: true}},
			RichText: nativeui.RichText{
				{Text: "Saturday", Bold: true},
				{Text: "\n" + hours + "\n\nCheck in at the front desk before you enter. Ask staff for a locker if you need to store a bag."},
			},
		}, nil
	}, Actions: map[string]nativeui.Handle{"update": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called(route + " update")
		demo.mu.Lock()
		demo.revised = !demo.revised
		demo.mu.Unlock()
		return nativeui.Result{}, nil
	}}}
}

func secureTextRoute(called func(string)) nativeui.Route {
	const route = "/gallery/secure-text"
	return nativeui.Route{Path: route, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		return nativeui.Screen{Title: "Secure text field", Prompt: "Enter \"blue kite\".", Requires: editor(),
			Actions: []nativeui.Action{{ID: "submit", Label: "Submit", Primary: true, Commit: true}},
			Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "sample", Label: "Sample text", Kind: nativeui.FieldSecureText, Required: true},
				{Key: "note", Label: "Note", Kind: "text"},
			}, Draft: &nativeui.Draft{Key: "gallery-secure-text", Changed: "Draft saved on this device.", Restored: "Restored your note draft.",
				Title: "Keep this draft?", Message: "Only the note can be restored.", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"}}}, nil
	}, Actions: map[string]nativeui.Handle{"submit": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called(route + " submit")
		if request.Values["sample"] != "blue kite" {
			return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Check the sample text.", Fields: map[string]string{"sample": "Type blue kite."}}
		}
		return nativeui.Result{Announcement: "Sample received."}, nil
	}}}
}

func sliderRoute(demo *state, called func(string)) nativeui.Route {
	const route = "/gallery/slider"
	gainRange := nativeui.SliderRange{NumberRange: nativeui.NumberRange{Min: -12, Max: 12}, Step: 3}
	return nativeui.Route{Path: route, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		demo.mu.Lock()
		gain := demo.gain
		demo.mu.Unlock()
		return nativeui.Screen{Title: "Slider", Prompt: "-12 to 12 dB in 3 dB steps", Requires: editor(),
			Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
			Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "gain", Label: "Gain (dB)", Kind: "slider", Value: strconv.Itoa(gain), Slider: &gainRange},
				{Key: "reference", Label: "Reference gain (dB)", Kind: "slider", Value: "0", Disabled: true, Slider: &gainRange},
			}, Draft: &nativeui.Draft{Key: "gallery-slider", Changed: "Draft saved on this device.", Restored: "Restored your gain draft.",
				Title: "Keep this draft?", Message: "Your gain has unsaved changes.", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"}}}, nil
	}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called(route + " save")
		gain, err := gainRange.Parse(request.Values["gain"])
		if err != nil {
			return nativeui.Result{}, err
		}
		demo.mu.Lock()
		demo.gain = gain
		demo.mu.Unlock()
		return nativeui.Result{Saved: &nativeui.SavedState{Route: route}, Announcement: "Gain saved in memory."}, nil
	}}}
}

func documentRoute(demo *state, called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/gallery/document", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/gallery/document screen")
		demo.mu.Lock()
		title, body := demo.saved["doc-title"], demo.saved["doc-body"]
		demo.mu.Unlock()
		return nativeui.Screen{Title: "Document form", Requires: editor(),
			Actions: []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
			Form: &nativeui.Form{Style: "document", DetailsTitle: "Details", Fields: []nativeui.Field{
				{Key: "doc-title", Label: "Title", Placeholder: "Title", Kind: "text", Style: "title", Value: title},
				{Key: "doc-body", Label: "Body", Placeholder: "Start writing", Kind: "multiline", Style: "body", Value: body},
				{Key: "doc-pinned", Label: "Pinned", Kind: "toggle"},
			}}}, nil
	}, Actions: map[string]nativeui.Handle{"save": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called("/gallery/document save")
		values := map[string]string{"doc-title": request.Values["doc-title"], "doc-body": request.Values["doc-body"], "doc-pinned": request.Values["doc-pinned"]}
		demo.mu.Lock()
		demo.saved["doc-title"], demo.saved["doc-body"] = values["doc-title"], values["doc-body"]
		demo.mu.Unlock()
		return nativeui.Result{Saved: &nativeui.SavedState{Route: "/gallery/document", Values: values}, Announcement: "Saved in memory."}, nil
	}}}
}

func draftRoute(called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/gallery/draft", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/gallery/draft screen")
		return nativeui.Screen{Title: "Drafts",
			Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityEditor}, {Capability: nativeui.CapabilityDrafts, AllowFallback: true}},
			Actions:  []nativeui.Action{{ID: "finish", Label: "Finish", Primary: true, Commit: true}},
			Form: &nativeui.Form{Draft: &nativeui.Draft{Key: "gallery-draft", Changed: "Draft saved on this device.", Restored: "Restored your local draft.", BackLabel: "Back",
				Title: "Keep this draft?", Message: "Your text is stored only on this device.", KeepEditing: "Keep editing", KeepDraft: "Keep draft", Discard: "Discard"},
				Fields: []nativeui.Field{{Key: "draft-text", Label: "Draft", Placeholder: "Type a draft", Kind: "multiline", Style: "body"}}}}, nil
	}, Actions: map[string]nativeui.Handle{"finish": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called("/gallery/draft finish")
		return nativeui.Result{ClearDraft: true, Announcement: "Draft cleared. Nothing else was stored."}, nil
	}}}
}

// ErrSimulatedLoss was returned by the original unknown-save demo.
//
// Deprecated: The demo now presents a reset choice without failing a real commit.
var ErrSimulatedLoss = errors.New("gallery: simulated lost response")

func unknownRoute(called func(string)) nativeui.Route {
	const path = "/gallery/unknown"
	return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(path + " screen")
		return nativeui.Screen{Title: "Simulated unknown save",
			Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityEditor}, {Capability: nativeui.CapabilityPresentation}, {Capability: nativeui.CapabilityNavigation}},
			Actions:  []nativeui.Action{{ID: "save", Label: "Save", Primary: true, Commit: true}},
			Form: &nativeui.Form{Status: "Save simulates a lost confirmation. Nothing is written.",
				Fields: []nativeui.Field{{Key: "text", Label: "Text", Placeholder: "Anything", Kind: "text", Value: "Example"}}}}, nil
	}, Actions: map[string]nativeui.Handle{"save": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called(path + " save")
		// A real unknown commit blocks navigation and cannot be reset. Keep
		// this simulation locked by the presentation until the explicit reset.
		return nativeui.Result{Presentation: &nativeui.Presentation{
			ID: "loss", Kind: nativeui.PresentationAlert, Title: "The save outcome is unknown",
			Message: "A second save could create a duplicate. Reset this simulation to continue.",
			Choices: []nativeui.PresentationChoice{{ID: "reset", Label: "Reset demo"}},
		}}, nil
	}}, Presentations: map[string]nativeui.Respond{"loss": func(context.Context, nativeui.Request, nativeui.PresentationResult) (nativeui.Result, error) {
		called(path + " reset")
		// Reopening from Controls gives the next attempt a fresh set of action receipts.
		// Clear the demo draft so returning to Controls does not trigger an unsaved-changes prompt.
		return nativeui.Result{
			ClearDraft:   true,
			Navigation:   &nativeui.Navigation{Kind: "pop", Route: Root},
			Announcement: "Demo reset. Nothing was saved.",
		}, nil
	}}}
}

const browseRows, pageSize = 60, 20

func rowTitle(number int) string { return fmt.Sprintf("Row %02d", number) }

func progressRoute(demo *state, called func(string)) nativeui.Route {
	const total = 4
	return nativeui.Route{Path: "/gallery/progress", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/gallery/progress screen")
		demo.mu.Lock()
		value := demo.progress
		demo.mu.Unlock()
		return nativeui.Screen{Title: "Progress indicator",
			Progress: &nativeui.Progress{Label: "Files copied", Value: value, Max: total},
			Actions:  []nativeui.Action{{ID: "advance", Label: "Advance", Primary: true}}}, nil
	}, Actions: map[string]nativeui.Handle{"advance": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called("/gallery/progress advance")
		demo.mu.Lock()
		demo.progress = (demo.progress + 1) % (total + 1)
		demo.mu.Unlock()
		return nativeui.Result{}, nil
	}}}
}

func browseRoute(called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/lists/browse", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		called("/lists/browse screen")
		query := strings.ToLower(strings.TrimSpace(request.Values["q"]))
		parity := request.Values["parity"]
		shown := pageSize
		if page := request.Values["page"]; strings.HasPrefix(page, "p") {
			if count, err := strconv.Atoi(page[1:]); err == nil && count > 0 && count <= browseRows {
				shown = count
			}
		}
		var matching []nativeui.Row
		for number := 1; number <= browseRows; number++ {
			if parity == "even" && number%2 != 0 || parity == "odd" && number%2 == 0 {
				continue
			}
			title := rowTitle(number)
			row := nativeui.Row{ID: "r" + strconv.Itoa(number), Title: title, Subtitle: "Generated in Go", Metadata: "#" + strconv.Itoa(number), Destination: "/lists/rows/" + strconv.Itoa(number), Disabled: number == 7}
			if row.Disabled {
				row.Subtitle = "Disabled rows cannot be opened"
			}
			if query != "" {
				index := strings.Index(strings.ToLower(title), query)
				if index < 0 {
					continue
				}
				start := len([]rune(title[:index]))
				row.TitleMatches = []nativeui.TextRange{{Start: start, End: start + len([]rune(query))}}
			}
			matching = append(matching, row)
		}
		list := &nativeui.List{Header: "Generated rows", SearchKey: "q", SearchPlaceholder: "Search rows", Refreshable: true,
			Empty:   "No rows match.\nTry another search or filter.",
			Filters: []nativeui.Field{{Key: "parity", Label: "Show", Kind: "select", Value: parity, Options: []nativeui.Option{{Value: "", Label: "All rows"}, {Value: "even", Label: "Even rows"}, {Value: "odd", Label: "Odd rows"}}}},
			Paging:  &nativeui.Paging{Key: "page", Label: "Load more"}, Rows: []nativeui.Row{}}
		if len(matching) > shown {
			list.Paging.Next = "p" + strconv.Itoa(shown+pageSize)
			matching = matching[:shown]
		}
		list.Rows = append(list.Rows, matching...)
		list.Footer = fmt.Sprintf("%d rows shown", len(list.Rows))
		return nativeui.Screen{Title: "Search, filter and page", List: list}, nil
	}}
}

func rowActionsRoute(called func(string)) nativeui.Route {
	announce := func(name, verb string) nativeui.Handle {
		return func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
			called("/lists/actions " + name)
			return nativeui.Result{Announcement: verb + " " + strings.TrimPrefix(request.Values["row"], "a") + ". Nothing was stored.", Haptic: "selection"}, nil
		}
	}
	return nativeui.Route{Path: "/lists/actions", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/lists/actions screen")
		rows := make([]nativeui.Row, 0, 5)
		for number := 1; number <= 5; number++ {
			rows = append(rows, nativeui.Row{ID: "a" + strconv.Itoa(number), Title: "Swipe row " + strconv.Itoa(number), Destination: "/lists/rows/" + strconv.Itoa(number),
				LeadingActions:  []nativeui.RowAction{{ID: "flag", Label: "Flag", FullSwipe: true}},
				TrailingActions: []nativeui.RowAction{{ID: "remove", Label: "Remove", Role: "destructive"}}})
		}
		return nativeui.Screen{Title: "Row actions", Prompt: "Swipe to flag or remove.", List: &nativeui.List{Rows: rows}}, nil
	}, Actions: map[string]nativeui.Handle{"flag": announce("flag", "Flagged row"), "remove": announce("remove", "Would remove row")}}
}

func selectRoute(called func(string)) nativeui.Route {
	available := map[string]bool{}
	rows := make([]nativeui.Row, 0, 8)
	for number := 1; number <= 8; number++ {
		id := "s" + strconv.Itoa(number)
		available[id] = true
		rows = append(rows, nativeui.Row{ID: id, Title: "Choice " + strconv.Itoa(number), Destination: "/lists/rows/" + strconv.Itoa(number)})
	}
	return nativeui.Route{Path: "/lists/select", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/lists/select screen")
		return nativeui.Screen{Title: "Selection", Prompt: "Select up to three rows.", Actions: []nativeui.Action{{ID: "count", Label: "Count", Primary: true}},
			List: &nativeui.List{Selection: &nativeui.Selection{Key: "selected", Selected: []string{}, Maximum: 3}, Rows: rows}}, nil
	}, Actions: map[string]nativeui.Handle{"count": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called("/lists/select count")
		selected, err := behavior.DecodeSelection(request.Values["selected"], available, 3)
		if err != nil {
			return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Choose at most three rows.", Fields: map[string]string{"selected": "Choose at most three rows."}}
		}
		return nativeui.Result{Announcement: fmt.Sprintf("%d of 3 selected.", len(selected))}, nil
	}}}
}

func gridRoute(called func(string)) nativeui.Route {
	const route = "/lists/grid"
	var mu sync.Mutex
	reversed := false
	return nativeui.Route{Path: route, Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		called(route + " screen")
		rows := []nativeui.Row{
			{ID: "pears", Title: "Pears", Subtitle: "Four ripe", Destination: "/lists/rows/1"},
			{ID: "plums", Title: "Plums", Subtitle: "Out of stock", Disabled: true},
			{ID: "apples", Title: "Apples", Subtitle: "Six left", Destination: "/lists/rows/3"},
			{ID: "oranges", Title: "Oranges", Subtitle: "Three left", Destination: "/lists/rows/4"},
			{ID: "figs", Title: "Figs", Subtitle: "From the garden", Destination: "/lists/rows/5"},
			{ID: "lemons", Title: "Lemons", Subtitle: "Two left", Destination: "/lists/rows/6"},
		}
		mu.Lock()
		if reversed {
			slices.Reverse(rows)
		}
		mu.Unlock()
		list := &nativeui.List{Selection: &nativeui.Selection{Key: "selected", Maximum: 3}, Rows: rows}
		title := "Fruit list"
		if contract, ok := nativeui.RendererContract(ctx); ok && contract.Capabilities[nativeui.CapabilityGrid] == nativeui.SupportAvailable {
			list.Grid = &nativeui.GridLayout{Columns: 4}
			title = "Fruit grid"
		}
		return nativeui.Screen{Title: title, Prompt: "Select up to three items.", List: list,
			Actions: []nativeui.Action{{ID: "reverse", Label: "Reverse order", Primary: true}}}, nil
	}, Actions: map[string]nativeui.Handle{"reverse": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called(route + " reverse")
		mu.Lock()
		reversed = !reversed
		mu.Unlock()
		return nativeui.Result{Announcement: "Order reversed."}, nil
	}}}
}

func liveRoute(demo *state, called func(string)) nativeui.Route {
	version := func() string {
		demo.mu.Lock()
		defer demo.mu.Unlock()
		return "v" + strconv.Itoa(demo.version)
	}
	return nativeui.Route{Path: "/lists/live", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called("/lists/live screen")
		current := version()
		return nativeui.Screen{Title: "Live list", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityLive}},
			Live: &nativeui.Live{Version: current}, Actions: []nativeui.Action{{ID: "bump", Label: "Add", Primary: true}},
			List: &nativeui.List{Footer: "Data version " + current, Rows: liveRows(current)}}, nil
	}, Actions: map[string]nativeui.Handle{"bump": func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called("/lists/live bump")
		demo.mu.Lock()
		demo.version++
		close(demo.changed)
		demo.changed = make(chan struct{})
		demo.mu.Unlock()
		return nativeui.Result{Announcement: "Data changed in Go."}, nil
	}}, Watch: func(ctx context.Context, _ nativeui.Request, seen string) (string, error) {
		called("/lists/live watch")
		for {
			demo.mu.Lock()
			current, changed := "v"+strconv.Itoa(demo.version), demo.changed
			demo.mu.Unlock()
			if current != seen {
				return current, nil
			}
			select {
			case <-ctx.Done():
				return seen, ctx.Err()
			case <-changed:
			}
		}
	}}
}

func liveRows(version string) []nativeui.Row {
	count, _ := strconv.Atoi(strings.TrimPrefix(version, "v"))
	rows := []nativeui.Row{}
	for number := count; number >= 1 && len(rows) < 20; number-- {
		rows = append(rows, nativeui.Row{ID: "l" + strconv.Itoa(number), Title: "Update " + strconv.Itoa(number), Destination: "/lists/rows/" + strconv.Itoa(min(number, browseRows))})
	}
	if len(rows) == 0 {
		rows = append(rows, nativeui.Row{ID: "l0", Title: "No updates yet", Disabled: true})
	}
	return rows
}

var presentations = map[string]nativeui.Presentation{
	"alert": {Kind: nativeui.PresentationAlert, Title: "Alert", Message: "An alert has one acknowledgement.", Choices: []nativeui.PresentationChoice{{ID: "ok", Label: "OK"}}},
	"confirmation": {Kind: nativeui.PresentationConfirmation, Title: "Delete the sample?", Message: "Nothing is deleted. This only reports your choice.", Choices: []nativeui.PresentationChoice{
		{ID: "cancel", Label: "Cancel", Role: "cancel"}, {ID: "delete", Label: "Delete", Role: "destructive"}}, Dismissible: true},
	"menu": {Kind: nativeui.PresentationMenu, Title: "Choose an option", Choices: []nativeui.PresentationChoice{
		{ID: "first", Label: "First option"}, {ID: "second", Label: "Second option"}, {ID: "unavailable", Label: "Unavailable option", Disabled: true}, {ID: "cancel", Label: "Cancel", Role: "cancel"}}, Dismissible: true},
	"dialog": {Kind: nativeui.PresentationDialog, Title: "Dialog", Message: "A dialog asks one question.", Choices: []nativeui.PresentationChoice{
		{ID: "cancel", Label: "Not now", Role: "cancel"}, {ID: "continue", Label: "Continue"}}, Dismissible: true},
	"sheet": {Kind: nativeui.PresentationSheet, Title: "Sheet", Message: "A sheet holds more content than a dialog.", Choices: []nativeui.PresentationChoice{
		{ID: "cancel", Label: "Close", Role: "cancel"}, {ID: "done", Label: "Done"}}, Dismissible: true},
	"single": {Kind: nativeui.PresentationSheet, Title: "Pick one color", Choices: []nativeui.PresentationChoice{{ID: "cancel", Label: "Cancel", Role: "cancel"}, {ID: "choose", Label: "Choose"}}, Dismissible: true,
		Selection: &nativeui.Selection{Options: colorOptions(), Selected: []string{"blue"}, Min: 1, Max: 1}},
	"multiple": {Kind: nativeui.PresentationDialog, Title: "Pick up to two colors", Choices: []nativeui.PresentationChoice{{ID: "cancel", Label: "Cancel", Role: "cancel"}, {ID: "choose", Label: "Choose"}}, Dismissible: true,
		Selection: &nativeui.Selection{Options: colorOptions(), Selected: []string{}, Multiple: true, Min: 0, Max: 2}},
}

// PresentationKinds lists the presentation demos in display order.
var PresentationKinds = []string{"alert", "confirmation", "menu", "dialog", "sheet", "single", "multiple"}

func colorOptions() []nativeui.SelectionOption {
	return []nativeui.SelectionOption{{ID: "red", Label: "Red"}, {ID: "green", Label: "Green"}, {ID: "blue", Label: "Blue", Detail: "Selected by default in the single-choice demo"}, {ID: "gray", Label: "Gray", Disabled: true}}
}

func feedbackRows() []nativeui.Row {
	labels := map[string]string{"alert": "Alert", "confirmation": "Confirmation", "menu": "Menu with a disabled choice", "dialog": "Dialog", "sheet": "Sheet", "single": "Single selection", "multiple": "Multiple selection"}
	rows := make([]nativeui.Row, 0, len(PresentationKinds)+3)
	for _, kind := range PresentationKinds {
		rows = append(rows, nativeui.Row{ID: kind, Title: labels[kind], Destination: "/feedback/present/" + kind})
	}
	return append(rows, nativeui.Row{ID: "effects", Title: "Effects", Subtitle: "Haptic, announcement, share, navigation", Destination: "/feedback/effects"},
		nativeui.Row{ID: "text", Title: "Text", Destination: "/feedback/text"},
		nativeui.Row{ID: "images", Title: "Images", Icon: nativeui.IconPhoto, Destination: "/feedback/images"})
}

func presentRoute(called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/feedback/present/{kind}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		called("/feedback/present/{kind} screen")
		presentation, ok := presentations[request.Params["kind"]]
		if !ok {
			return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "That presentation demo does not exist."}
		}
		return nativeui.Screen{Title: presentation.Title, Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityPresentation}},
			Actions: []nativeui.Action{{ID: "show", Label: "Show", Primary: true}}, Text: "Kind: " + string(presentation.Kind) + "."}, nil
	}, Actions: map[string]nativeui.Handle{"show": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called("/feedback/present/{kind} show")
		presentation, ok := presentations[request.Params["kind"]]
		if !ok {
			return nativeui.Result{}, &nativeui.ActionError{Code: "not_found", Message: "That presentation demo does not exist."}
		}
		presentation.ID = "demo"
		if presentation.Selection != nil {
			selection := *presentation.Selection
			selection.Options = append([]nativeui.SelectionOption(nil), selection.Options...)
			selection.Selected = append([]string{}, selection.Selected...)
			presentation.Selection = &selection
		}
		presentation.Choices = append([]nativeui.PresentationChoice(nil), presentation.Choices...)
		return nativeui.Result{Presentation: &presentation}, nil
	}}, Presentations: map[string]nativeui.Respond{"demo": func(_ context.Context, _ nativeui.Request, result nativeui.PresentationResult) (nativeui.Result, error) {
		called("/feedback/present/{kind} demo")
		message := "You chose " + result.Choice + "."
		if len(result.Selected) != 0 {
			selected := append([]string(nil), result.Selected...)
			sort.Strings(selected)
			message += " Selected: " + strings.Join(selected, ", ") + "."
		}
		return nativeui.Result{Announcement: message}, nil
	}}}
}

// effects maps each effect demo to its capability and result.
var effects = map[string]struct {
	title, prompt string
	requirement   nativeui.Requirement
	result        nativeui.Result
}{
	"haptic":       {"Haptic", "Needs haptics/v1 (a fallback is allowed). Run plays a success haptic, or the renderer's fallback.", nativeui.Requirement{Capability: nativeui.CapabilityHaptics, AllowFallback: true}, nativeui.Result{Haptic: "success"}},
	"announcement": {"Announcement", "Needs announcement/v1. Run asks the screen reader to read a sentence.", nativeui.Requirement{Capability: nativeui.CapabilityAnnouncement}, nativeui.Result{Announcement: "This sentence came from Go."}},
	"share":        {"Share text", "Needs share/v1 (a fallback is allowed). Run offers a fixed sentence to share or copy.", nativeui.Requirement{Capability: nativeui.CapabilityShare, AllowFallback: true}, nativeui.Result{Share: "Shared from the GoFastr gallery."}},
}

func effectRoute(called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/feedback/effects/{effect}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
		called("/feedback/effects/{effect} screen")
		effect, ok := effects[request.Params["effect"]]
		if !ok {
			return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "That effect demo does not exist."}
		}
		return nativeui.Screen{Title: effect.title, Text: effect.prompt, Requires: []nativeui.Requirement{effect.requirement}, Actions: []nativeui.Action{{ID: "run", Label: "Run", Primary: true}}}, nil
	}, Actions: map[string]nativeui.Handle{"run": func(_ context.Context, request nativeui.Request) (nativeui.Result, error) {
		called("/feedback/effects/{effect} run")
		effect, ok := effects[request.Params["effect"]]
		if !ok {
			return nativeui.Result{}, &nativeui.ActionError{Code: "not_found", Message: "That effect demo does not exist."}
		}
		return effect.result, nil
	}}}
}

func navigationRoutes(called func(string)) []nativeui.Route {
	navigate := func(route, name string, navigation nativeui.Navigation) map[string]nativeui.Handle {
		return map[string]nativeui.Handle{name: func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called(route + " " + name)
			return nativeui.Result{Navigation: &navigation}, nil
		}}
	}
	text := func(route, title, body string, requires []nativeui.Requirement, action nativeui.Action, navigation nativeui.Navigation) nativeui.Route {
		return nativeui.Route{Path: route, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			called(route + " screen")
			return nativeui.Screen{Title: title, Text: body, Requires: requires, Actions: []nativeui.Action{action}}, nil
		}, Actions: navigate(route, action.ID, navigation)}
	}
	navigation := []nativeui.Requirement{{Capability: nativeui.CapabilityNavigation}}
	sheets := []nativeui.Requirement{{Capability: nativeui.CapabilitySheets, AllowFallback: true}}
	return []nativeui.Route{
		text("/feedback/navigation", "Push and pop", "Needs navigation/v1. Push renders the next screen in Go before the renderer shows it.", navigation,
			nativeui.Action{ID: "push", Label: "Push", Primary: true}, nativeui.Navigation{Kind: "push", Route: "/feedback/navigation/pushed"}),
		text("/feedback/navigation/pushed", "Pushed screen", "Pop returns to the previous screen.", navigation,
			nativeui.Action{ID: "pop", Label: "Pop", Primary: true}, nativeui.Navigation{Kind: "pop"}),
		text("/feedback/sheet", "Sheet and dismiss", "Needs sheets/v1 (a fallback is allowed). Browser renderers show the sheet as a full page.", sheets,
			nativeui.Action{ID: "open", Label: "Open sheet", Primary: true}, nativeui.Navigation{Kind: "sheet", Route: "/feedback/sheet/open"}),
		text("/feedback/sheet/open", "Sheet", "Dismiss closes the sheet.", sheets,
			nativeui.Action{ID: "dismiss", Label: "Dismiss", Primary: true}, nativeui.Navigation{Kind: "dismiss"}),
	}
}

// ExportText is the fixed document the files demo exports.
const ExportText = "This file was generated by the GoFastr gallery.\n"

func filesRoute(called func(string)) nativeui.Route {
	return nativeui.Route{Path: "/device/files", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
		called("/device/files screen")
		screen := nativeui.Screen{Title: "Files", Requires: []nativeui.Requirement{{Capability: nativeui.CapabilityFiles}},
			Text:    "Needs files/v1. Export saves a fixed text file you choose where to put. Import reports the media type and size only; the gallery never shows a file's name or content.",
			Actions: []nativeui.Action{{ID: "export", Label: "Export"}, {ID: "import", Label: "Import", Primary: true}}}
		if contract, ok := nativeui.RendererContract(ctx); ok && contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation) == nativeui.SupportAvailable {
			screen.Text = "Export and Import handle files up to 1 MiB. Export 2 MiB sample writes a test file. Import large file reads up to 64 MiB and reports its size and SHA-256."
			screen.Actions = append(screen.Actions,
				nativeui.Action{ID: "stream-export", Label: "Export 2 MiB sample"},
				nativeui.Action{ID: "stream-import", Label: "Import large file"})
			if contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDropOperation) == nativeui.SupportAvailable {
				screen.FileDropAction = "stream-import"
				screen.Prompt = "Drop one file up to 64 MiB."
			}
		}
		return screen, nil
	}, Actions: map[string]nativeui.Handle{
		"export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called("/device/files export")
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "export", Export: &files.Document{Name: "gallery-sample.txt", MediaType: "text/plain", Data: []byte(ExportText)}}}, nil
		},
		"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called("/device/files import")
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", Pick: &files.Pick{Title: "Choose a file", MaxBytes: 1 << 20}}}, nil
		},
		"stream-export": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called("/device/files stream-export")
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "stream-export", StreamExport: &files.StreamExport{
				Name: "gallery-sample-2mib.bin", MediaType: "application/octet-stream",
				Open: func(context.Context) (io.ReadCloser, error) {
					return io.NopCloser(io.LimitReader(&sampleBytes{}, 2<<20)), nil
				},
			}}}, nil
		},
		"stream-import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			called("/device/files stream-import")
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "stream-import", StreamPick: &files.StreamPick{
				Title: "Choose a file up to 64 MiB", MaxBytes: 64 << 20,
			}}}, nil
		},
	}, Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
		called("/device/files import-result")
		if result.Status != nativeui.EffectCompleted || result.File == nil {
			return nativeui.Result{Announcement: "Import " + string(result.Status) + ". Nothing was read."}, nil
		}
		return nativeui.Result{Announcement: fmt.Sprintf("Import completed: %d bytes of %s.", len(result.File.Data), mediaType(result.File.MediaType))}, nil
	}, "stream-import": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
		defer result.Handle.Close()
		input, err := result.Handle.Open()
		if err != nil {
			return nativeui.Result{}, err
		}
		defer input.Close()
		digest := sha256.New()
		size, err := io.Copy(digest, input)
		if err != nil {
			return nativeui.Result{}, err
		}
		return nativeui.Result{Announcement: fmt.Sprintf("Imported %d bytes. SHA-256 %x", size, digest.Sum(nil))}, nil
	}}}
}

type sampleBytes struct{ next byte }

func (sample *sampleBytes) Read(buf []byte) (int, error) {
	for i := range buf {
		buf[i] = sample.next
		sample.next++
	}
	return len(buf), nil
}

// mediaType keeps only a well-formed type/subtype so a picker cannot inject text.
func mediaType(value string) string {
	kind, subtype, ok := strings.Cut(value, "/")
	if !ok || !behavior.SafeToken(kind) || !behavior.SafeToken(strings.ReplaceAll(subtype, "+", "-")) {
		return "an unrecognized type"
	}
	return kind + "/" + subtype
}

func clipboardRoute(called func(string)) nativeui.Route {
	const path = "/device/clipboard"
	route := serviceRoute(path, "Clipboard", "Copy text puts a sample sentence on the clipboard.", "copy", "Copy text",
		nativeui.CapabilityClipboard, nativeui.ServiceRequest{ID: "clipboard", Clipboard: &sharing.Clipboard{Text: "Copied from the GoFastr gallery."}}, called)
	screen := route.Screen
	route.Screen = func(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
		result, err := screen(ctx, request)
		if contract, ok := nativeui.RendererContract(ctx); ok && contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead) == nativeui.SupportAvailable {
			result.Actions = append(result.Actions, nativeui.Action{ID: "read", Label: "Read clipboard", Leading: true})
			result.Text += " Read clipboard reports the number of UTF-8 bytes in the text."
		}
		return result, err
	}
	route.Actions["read"] = func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called(path + " read")
		return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "read-clipboard", Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead}}}, nil
	}
	route.Services["read-clipboard"] = func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
		called(path + " read-clipboard-result")
		if result.Status == nativeui.EffectCompleted {
			return nativeui.Result{Announcement: fmt.Sprintf("Read %d bytes of clipboard text.", len(result.Clipboard.Text))}, nil
		}
		return nativeui.Result{Announcement: "Could not read clipboard text."}, nil
	}
	return route
}

func serviceRoute(path, title, text, action, label string, capability nativeui.Capability, request nativeui.ServiceRequest, called func(string)) nativeui.Route {
	return nativeui.Route{Path: path, Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		called(path + " screen")
		return nativeui.Screen{Title: title, Text: "Needs " + string(capability) + ". " + text, Requires: []nativeui.Requirement{{Capability: capability}}, Actions: []nativeui.Action{{ID: action, Label: label, Primary: true}}}, nil
	}, Actions: map[string]nativeui.Handle{action: func(context.Context, nativeui.Request) (nativeui.Result, error) {
		called(path + " " + action)
		copied := request
		if copied.Calendar != nil {
			start := time.Now().Truncate(time.Hour).Add(time.Hour)
			copied.Calendar = &calendar.Request{Operation: calendar.Edit, Event: &calendar.Event{Title: "Gallery event", Start: start, End: start.Add(time.Hour)}}
		}
		return nativeui.Result{Service: &copied}, nil
	}}, Services: map[string]nativeui.ServiceRespond{request.ID: func(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
		called(path + " " + request.ID + "-result")
		if request.Share != nil && result.Message != "" {
			return nativeui.Result{Announcement: result.Message}, nil
		}
		return nativeui.Result{Announcement: title + ": " + string(result.Status) + "."}, nil
	}}}
}

// Matrix prints one line per known capability with the value the current
// renderer connection advertised, or LegacyRenderPath outside a Runtime.
func Matrix(ctx context.Context) string {
	contract, ok := nativeui.RendererContract(ctx)
	var lines strings.Builder
	if ok {
		fmt.Fprintf(&lines, "Renderer: %s, protocol %d\n\n", contract.Renderer, contract.Version)
	} else {
		lines.WriteString("Renderer: " + LegacyRenderPath + "\n\n")
	}
	for _, capability := range KnownCapabilities {
		value := LegacyRenderPath
		if ok {
			value = string(contract.Capabilities[capability])
			if value == "" {
				value = "not advertised"
			}
		}
		lines.WriteString(string(capability) + ": " + value + "\n")
	}
	lines.WriteString("\n" + MatrixFooter)
	return lines.String()
}

// KnownCapabilities preserves the original set and order of the Matrix text report.
var KnownCapabilities = []nativeui.Capability{nativeui.CapabilityNavigation, nativeui.CapabilitySecondaryWindows, nativeui.CapabilityEditor, nativeui.CapabilityNumberField, nativeui.CapabilityRichText, nativeui.CapabilitySecureTextField, nativeui.CapabilitySlider, nativeui.CapabilitySectionedList, nativeui.CapabilityListReorder, nativeui.CapabilityGrid, nativeui.CapabilityTable, nativeui.CapabilityDrafts, nativeui.CapabilityShare,
	nativeui.CapabilityHaptics, nativeui.CapabilitySheets, nativeui.CapabilityAnnouncement, nativeui.CapabilityPresentation, nativeui.CapabilityFiles,
	nativeui.CapabilityPhotos, nativeui.CapabilityCamera, nativeui.CapabilityNotifications, nativeui.CapabilitySharing, nativeui.CapabilityBrowser, nativeui.CapabilityClipboard,
	nativeui.CapabilityAudio, nativeui.CapabilityLive, nativeui.CapabilityProgress, nativeui.CapabilityIncomingShares, nativeui.CapabilitySecureStorage, nativeui.CapabilityLocation, nativeui.CapabilityWidgets, nativeui.CapabilityPrivacy,
	nativeui.CapabilityCalendar, nativeui.CapabilityAR, nativeui.CapabilityOCR, nativeui.CapabilityWindowBrightness}

func demoImages() ([]nativeui.Image, error) {
	draw := func(pixel func(x, y int) color.Color) ([]byte, error) {
		canvas := image.NewRGBA(image.Rect(0, 0, 240, 160))
		for y := 0; y < 160; y++ {
			for x := 0; x < 240; x++ {
				canvas.Set(x, y, pixel(x, y))
			}
		}
		var encoded bytes.Buffer
		err := png.Encode(&encoded, canvas)
		return encoded.Bytes(), err
	}
	gradient, err := draw(func(x, y int) color.Color { return color.RGBA{uint8(40 + x/2), uint8(90 + y/2), 200, 255} })
	if err != nil {
		return nil, err
	}
	checks, err := draw(func(x, y int) color.Color {
		if (x/20+y/20)%2 == 0 {
			return color.RGBA{230, 230, 230, 255}
		}
		return color.RGBA{60, 60, 70, 255}
	})
	if err != nil {
		return nil, err
	}
	first, err := nativeui.NewImage("gradient", "A blue and green gradient", gradient, 240)
	if err != nil {
		return nil, err
	}
	second, err := nativeui.NewImage("checks", "A gray checkerboard", checks, 240)
	if err != nil {
		return nil, err
	}
	return []nativeui.Image{first, second}, nil
}

const sampleText = "Text screens show plain text from Go. Renderers never interpret it as HTML or Markdown, so <b>tags</b> and *asterisks* stay literal.\n\n" +
	"Long paragraphs wrap to the screen width and follow the system text size. Blank lines separate paragraphs.\n\n" +
	"This screen needs no capability, so every renderer opens it."

const moreText = "Audio, photos, camera, notifications, secure storage, home-screen widgets and the incoming share inbox are covered elsewhere so this gallery does not duplicate them.\n\n" +
	"examples/devicefeatures: secure storage, widgets and the share inbox on both native platforms.\n\n" +
	"examples/notes: audio recording and playback, photos, camera, notifications, attachments and backups inside a full app."
