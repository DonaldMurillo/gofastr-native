// Package windows is the native Windows renderer for nativeui screens. It
// draws the frames of a nativeframe.Controller with Win32 common controls
// and calls the app package's Start, Stop, Root and Command functions in
// the same process. Every screen is opened through the runtime's command
// protocol (docs/mobile-runtime.md), which owns form editing and drafts.
//
// The window is in window_windows.go; the controller and the screen
// mapping it draws are in render/nativeframe.
package windows

import (
	"maps"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// App holds the functions a nativeui app package exports
// (cmd/gofastr-native/scaffolds/app/bind.go.tmpl). ID names the per-user
// data directory, %LOCALAPPDATA%\<ID>.
type App = nativeframe.App

// RendererName is the name this renderer gives in the runtime's hello.
const RendererName = "win32"

// renderer lists the capabilities this renderer provides. The runtime
// refuses to open a screen that requires anything else.
var renderer = nativeframe.Renderer{Name: RendererName, Label: "Windows", MultiFilePick: true, FolderPick: true, Bookmarks: true, Capabilities: map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
	nativeui.CapabilityEditor:           nativeui.SupportAvailable,
	nativeui.CapabilityNumberField:      nativeui.SupportAvailable,
	nativeui.CapabilityRichText:         nativeui.SupportAvailable,
	nativeui.CapabilitySecureTextField:  nativeui.SupportAvailable,
	nativeui.CapabilitySlider:           nativeui.SupportAvailable,
	nativeui.CapabilitySectionedList:    nativeui.SupportAvailable,
	nativeui.CapabilityListReorder:      nativeui.SupportAvailable,
	nativeui.CapabilityGrid:             nativeui.SupportAvailable,
	nativeui.CapabilityTable:            nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:           nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement:     nativeui.SupportAvailable,
	nativeui.CapabilityPresentation:     nativeui.SupportAvailable,
	nativeui.CapabilitySheets:           nativeui.SupportAvailable,
	nativeui.CapabilityFiles:            nativeui.SupportAvailable,
	nativeui.CapabilityLive:             nativeui.SupportAvailable,
	nativeui.CapabilityProgress:         nativeui.SupportAvailable,
	nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
}}

func rendererWithPDF(decode winhost.PDFDecode) nativeframe.Renderer {
	r := renderer
	if decode != nil {
		r.Capabilities = maps.Clone(r.Capabilities)
		r.Capabilities[nativeui.CapabilityPDFPreview] = nativeui.SupportAvailable
	}
	return r
}

// Glyphs map nativeui icons to code points shared by Segoe Fluent Icons
// and Segoe MDL2 Assets.
var Glyphs = map[nativeui.Icon]rune{
	nativeui.IconAdd:      0xE710, // Add
	nativeui.IconCompose:  0xE70F, // Edit
	nativeui.IconInfo:     0xE946, // Info
	nativeui.IconShare:    0xE72D, // Share
	nativeui.IconFile:     0xE8A5, // Document
	nativeui.IconPhoto:    0xE91B, // Photo
	nativeui.IconAudio:    0xE8D6, // Audio
	nativeui.IconNotes:    0xE70B, // QuickNote
	nativeui.IconSettings: 0xE713, // Setting
	nativeui.IconRefresh:  0xE72C, // Refresh
	nativeui.IconDevice:   0xE8EA, // CellPhone
	nativeui.IconBuild:    0xE7B8, // Package
}

// Glyphs the window draws for its own buttons.
const (
	GlyphBack   rune = 0xE72B
	GlyphMore   rune = 0xE712
	GlyphFilter rune = 0xE71C
)
