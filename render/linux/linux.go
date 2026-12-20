// Package linux is the native Linux renderer for nativeui screens. It
// draws the frames of a nativeframe.Controller with GTK 4 widgets and
// calls the app package's Start, Stop, Root and Command functions in the
// same process. Every screen is opened through the runtime's command
// protocol (docs/mobile-runtime.md).
//
// GTK is reached through purego, with no cgo: the library is opened with
// dlopen at run time, so the executable links GTK dynamically and builds
// with CGO_ENABLED=0 from any operating system. The widgets are in
// window_linux.go; the mapping from a frame to what they show is in
// view.go, which has no GTK calls and is tested everywhere.
package linux

import (
	"fmt"
	"maps"

	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/xdg"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// App holds the functions a nativeui app package exports
// (cmd/gofastr-native/scaffolds/app/bind.go.tmpl). ID names the per-user
// data directory, $XDG_DATA_HOME/<ID>, and the GApplication ID when it is
// a valid one.
type App = nativeframe.App

// RendererName is the name this renderer gives in the runtime's hello.
const RendererName = "gtk"

// renderer lists the capabilities this renderer provides. The runtime
// refuses to open a screen that requires anything else. Forms are
// editable, including number, secure-text and slider fields, and the
// controller keeps their drafts and asks before leaving unsaved changes,
// so the window offers the editor and drafts. Sheets are modal windows
// and presentations modal dialogs. Screens can show progress bars, and
// the controller watches a live list's data and reads it again when it
// changes.
var renderer = nativeframe.Renderer{Name: RendererName, Label: "GTK", MediaComponent: media.Name, FileDrop: true, Capabilities: map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
	nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
	nativeui.CapabilityEditor:           nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:           nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement:     nativeui.SupportAvailable,
	nativeui.CapabilityPresentation:     nativeui.SupportAvailable,
	nativeui.CapabilitySheets:           nativeui.SupportAvailable,
	nativeui.CapabilityFiles:            nativeui.SupportAvailable,
	nativeui.CapabilityLive:             nativeui.SupportAvailable,
	nativeui.CapabilityNumberField:      nativeui.SupportAvailable,
	nativeui.CapabilitySecureTextField:  nativeui.SupportAvailable,
	nativeui.CapabilitySlider:           nativeui.SupportAvailable,
	nativeui.CapabilityProgress:         nativeui.SupportAvailable,
	nativeui.CapabilityGrid:             nativeui.SupportAvailable,
	nativeui.CapabilityRichText:         nativeui.SupportAvailable,
	nativeui.CapabilityTable:            nativeui.SupportAvailable,
	nativeui.CapabilitySectionedList:    nativeui.SupportAvailable,
	nativeui.CapabilityListReorder:      nativeui.SupportAvailable,
}}

// rendererFor returns the renderer declaration with files/v1 included only
// when a native file chooser binding is available.
func rendererFor(filesAvailable bool) nativeframe.Renderer {
	r := renderer
	r.Capabilities = maps.Clone(renderer.Capabilities)
	if !filesAvailable {
		r.FileDrop = false
		delete(r.Capabilities, nativeui.CapabilityFiles)
	}
	return r
}

// Icons map nativeui icons to symbolic icon names from the freedesktop
// naming specification, as the Adwaita icon theme draws them.
var Icons = map[nativeui.Icon]string{
	nativeui.IconAdd:      "list-add-symbolic",
	nativeui.IconCompose:  "document-edit-symbolic",
	nativeui.IconInfo:     "help-about-symbolic",
	nativeui.IconShare:    "send-to-symbolic",
	nativeui.IconFile:     "text-x-generic-symbolic",
	nativeui.IconPhoto:    "image-x-generic-symbolic",
	nativeui.IconAudio:    "audio-x-generic-symbolic",
	nativeui.IconNotes:    "text-editor-symbolic",
	nativeui.IconSettings: "preferences-system-symbolic",
	nativeui.IconRefresh:  "view-refresh-symbolic",
	nativeui.IconDevice:   "phone-symbolic",
	nativeui.IconBuild:    "package-x-generic-symbolic",
}

// Icon names the window uses for its own buttons.
const (
	IconBack     = "go-previous-symbolic"
	IconMore     = "view-more-symbolic"
	IconMoveUp   = "go-up-symbolic"
	IconMoveDown = "go-down-symbolic"
)

// DataDir is the app's private data directory, $XDG_DATA_HOME/<id>, or
// ~/.local/share/<id> when XDG_DATA_HOME is unset or not absolute,
// created if missing.
func DataDir(id string) (string, error) {
	dir, err := xdg.DataDir(id)
	if err != nil {
		return "", fmt.Errorf("linux: %w", err)
	}
	return dir, nil
}

// dataDir picks the data directory for id from XDG_DATA_HOME and the home
// directory (see xdg.Dir).
func dataDir(id, xdgDataHome, home string) (string, error) {
	return xdg.Dir(id, xdgDataHome, home)
}
