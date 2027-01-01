package gallery

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

const matrixPath = "/device/capabilities"

type matrixItem struct {
	capability nativeui.Capability
	title      string
	icon       nativeui.Icon
}

// The interactive list covers the full protocol. Matrix keeps its original
// text format and capability order for callers of the exported helper.
var matrixGroups = []struct {
	id, header string
	items      []matrixItem
}{
	{"ui", "UI & Controls", []matrixItem{
		{nativeui.CapabilityAnnouncement, "Accessibility announcements", ""},
		{nativeui.CapabilityView, "Composable views", ""},
		{nativeui.CapabilityViewPatch, "Incremental view patches", ""},
		{nativeui.CapabilityDrafts, "Drafts", ""},
		{nativeui.CapabilityEditor, "Editor", ""},
		{nativeui.CapabilityGrid, "Grid", ""},
		{nativeui.CapabilityHaptics, "Haptics", ""},
		{nativeui.CapabilityListReorder, "List reordering", ""},
		{nativeui.CapabilityLive, "Live updates", ""},
		{nativeui.CapabilityNavigation, "Navigation", ""},
		{nativeui.CapabilityNumberField, "Number field", ""},
		{nativeui.CapabilityPresentation, "Presentations", ""},
		{nativeui.CapabilityProgress, "Progress indicators", ""},
		{nativeui.CapabilityRichText, "Rich text", ""},
		{nativeui.CapabilitySecondaryWindows, "Secondary windows", ""},
		{nativeui.CapabilitySectionedList, "Sectioned lists", ""},
		{nativeui.CapabilitySecureTextField, "Secure text field", ""},
		{nativeui.CapabilitySheets, "Sheets", ""},
		{nativeui.CapabilitySlider, "Slider", ""},
		{nativeui.CapabilityStatusBar, "Status bar", ""},
		{nativeui.CapabilityTable, "Tables", ""},
		{nativeui.CapabilityViewport, "Viewport and orientation", ""},
		{nativeui.CapabilityWidgetActions, "Widget actions", ""},
		{nativeui.CapabilityWidgets, "Widgets", ""},
	}},
	{"media", "Files & Media", []matrixItem{
		{nativeui.CapabilityAudio, "Audio", nativeui.IconAudio},
		{nativeui.CapabilityCamera, "Camera", nativeui.IconPhoto},
		{nativeui.CapabilityFiles, "Files", nativeui.IconFile},
		{nativeui.CapabilityIncomingShares, "Incoming shares", ""},
		{nativeui.CapabilityMediaControls, "Media controls", ""},
		{nativeui.CapabilityPDFPreview, "PDF preview", nativeui.IconFile},
		{nativeui.CapabilityPhotos, "Photos", nativeui.IconPhoto},
		{nativeui.CapabilityPrint, "Printing", ""},
		{nativeui.CapabilityShare, "Share text", ""},
		{nativeui.CapabilitySharing, "System sharing", ""},
		{nativeui.CapabilityVideo, "Video", ""},
	}},
	{"device", "Device Services", []matrixItem{
		{nativeui.CapabilityLifecycle, "App lifecycle", ""},
		{nativeui.CapabilityAppSettings, "App settings", ""},
		{nativeui.CapabilityAR, "Augmented reality", ""},
		{nativeui.CapabilityBackgroundJobs, "Background jobs", ""},
		{nativeui.CapabilityBackgroundRefresh, "Background refresh", ""},
		{nativeui.CapabilityScanner, "Barcode scanner", ""},
		{nativeui.CapabilityBluetoothLE, "Bluetooth LE", ""},
		{nativeui.CapabilityBluetoothLEGATT, "Bluetooth LE GATT", ""},
		{nativeui.CapabilityBrowser, "Browser", ""},
		{nativeui.CapabilityCalendar, "Calendar", ""},
		{nativeui.CapabilityClipboard, "Clipboard", ""},
		{nativeui.CapabilityContacts, "Contacts", ""},
		{nativeui.CapabilityDeviceInfo, "Device information", ""},
		{nativeui.CapabilityIAP, "In-app purchases", ""},
		{nativeui.CapabilityKeepAwake, "Keep awake", ""},
		{nativeui.CapabilityLocation, "Location", ""},
		{nativeui.CapabilityMotion, "Motion", ""},
		{nativeui.CapabilityNetwork, "Network", ""},
		{nativeui.CapabilityNFC, "NFC", ""},
		{nativeui.CapabilityNotificationActions, "Notification actions", ""},
		{nativeui.CapabilityNotifications, "Notifications", ""},
		{nativeui.CapabilityOAuthWebLogin, "OAuth web login", ""},
		{nativeui.CapabilityOpenURL, "Open links", ""},
		{nativeui.CapabilityPasskeys, "Passkeys", ""},
		{nativeui.CapabilityPrivacy, "Privacy", ""},
		{nativeui.CapabilityPush, "Push notifications", ""},
		{nativeui.CapabilityQuickActions, "Quick actions", ""},
		{nativeui.CapabilityRepeatingNotifications, "Repeating notifications", ""},
		{nativeui.CapabilityScreenOrientation, "Screen orientation", ""},
		{nativeui.CapabilitySecureStorage, "Secure storage", ""},
		{nativeui.CapabilitySignInWithApple, "Sign in with Apple", ""},
		{nativeui.CapabilitySpeechPolicy, "Speech policy", ""},
		{nativeui.CapabilitySpeechRecognition, "Speech recognition", ""},
		{nativeui.CapabilitySpotlight, "Spotlight", ""},
		{nativeui.CapabilityStoreReview, "Store review", ""},
		{nativeui.CapabilitySystemHandoff, "System handoff", ""},
		{nativeui.CapabilityOCR, "Text recognition", ""},
		{nativeui.CapabilityTextToSpeech, "Text to speech", ""},
		{nativeui.CapabilityWindowBrightness, "Window brightness", ""},
	}},
}

func matrixStatus(contract nativeui.Contract, capability nativeui.Capability) string {
	switch contract.Capabilities[capability] {
	case nativeui.SupportAvailable:
		return "Available"
	case nativeui.SupportUnavailable:
		return "Unavailable"
	case nativeui.SupportFallback:
		return "Fallback"
	}
	if contract.Renderer == "" {
		return "Unknown"
	}
	return "Not advertised"
}

func (item matrixItem) id() string {
	return strings.ReplaceAll(string(item.capability), "/", "-")
}

func matrixScreen(ctx context.Context, query string) nativeui.Screen {
	contract, negotiated := nativeui.RendererContract(ctx)
	query = strings.ToLower(strings.TrimSpace(query))
	list := &nativeui.List{SearchKey: "q", SearchPlaceholder: "Search capabilities", Empty: "No matching capabilities.", Footer: MatrixFooter}
	counts := map[string]int{}
	for _, group := range matrixGroups {
		section := nativeui.ListSection{ID: group.id, Header: group.header}
		for _, item := range group.items {
			status := matrixStatus(contract, item.capability)
			counts[status]++
			if query != "" && query != strings.ToLower(status) && !strings.Contains(strings.ToLower(item.title), query) && !strings.Contains(string(item.capability), query) {
				continue
			}
			section.Rows = append(section.Rows, nativeui.Row{ID: item.id(), Title: item.title, Subtitle: status,
				Icon: item.icon, Destination: matrixPath + "/" + item.id()})
		}
		if len(section.Rows) > 0 {
			list.Sections = append(list.Sections, section)
		}
	}
	if query == "" {
		renderer := nativeui.Row{ID: "renderer", Title: "Renderer", Subtitle: LegacyRenderPath, Destination: matrixPath + "/renderer"}
		if negotiated {
			renderer.Title = contract.Renderer
			renderer.Subtitle = fmt.Sprintf("Protocol %d · Negotiated", contract.Version)
		}
		summary := nativeui.ListSection{ID: "summary", Header: "Status Summary"}
		for _, status := range []string{"Available", "Fallback", "Unavailable", "Not advertised", "Unknown"} {
			if count := counts[status]; count > 0 {
				summary.Rows = append(summary.Rows, nativeui.Row{ID: strings.ReplaceAll(strings.ToLower(status), " ", "-"),
					Title: fmt.Sprintf("%d %s", count, strings.ToLower(status)), Destination: matrixPath + "?q=" + url.QueryEscape(status)})
			}
		}
		list.Sections = append([]nativeui.ListSection{{ID: "connection", Header: "Renderer & Protocol", Rows: []nativeui.Row{renderer}}, summary}, list.Sections...)
	}
	// App.Render infers a strict sectioned-list requirement from Sections.
	if contract.Capabilities[nativeui.CapabilitySectionedList] != nativeui.SupportAvailable {
		list.Rows = list.OrderedRows()
		list.Sections = nil
	}
	return nativeui.Screen{Title: "Capability matrix", List: list}
}

func matrixDetail(ctx context.Context, request nativeui.Request) (nativeui.Screen, error) {
	id := request.Params["id"]
	if id == "renderer" {
		return nativeui.Screen{Title: "Renderer & Protocol", Text: "The renderer reports its capabilities when it connects. A fallback uses an alternative implementation. Missing entries appear as not advertised. Before the connection opens, support is unknown.\n\n" + MatrixFooter}, nil
	}
	contract, _ := nativeui.RendererContract(ctx)
	for _, group := range matrixGroups {
		for _, item := range group.items {
			if item.id() != id {
				continue
			}
			list := &nativeui.List{Footer: MatrixFooter, Rows: []nativeui.Row{{
				ID: id, Title: string(item.capability), Subtitle: matrixStatus(contract, item.capability),
				Metadata: contract.Renderer, Icon: item.icon, Destination: matrixPath + "/renderer",
			}}}
			if operations := contract.Operations[item.capability]; len(operations) > 0 {
				list.Footer = "Operations: " + strings.Join(operations, ", ") + "\n\n" + MatrixFooter
			}
			return nativeui.Screen{Title: item.title, List: list}, nil
		}
	}
	return nativeui.Screen{}, &nativeui.ActionError{Code: "not_found", Message: "Unknown capability."}
}
