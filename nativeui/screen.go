// Package nativeui defines Go-authored mobile screens shared by bundled native
// and WebView renderers. It is independent of GoFastr's web design system.
package nativeui

import (
	"context"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/device/video"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Screen describes one task-shaped native screen, not an HTML document.
type Screen struct {
	Route       string                `json:"route"`
	Title       string                `json:"title"`
	Prompt      string                `json:"prompt,omitempty"`
	LargeTitle  bool                  `json:"largeTitle,omitempty"`
	Values      map[string]string     `json:"values,omitempty"`
	Actions     []Action              `json:"actions,omitempty"`
	List        *List                 `json:"list,omitempty"`
	Table       *Table                `json:"table,omitempty"`
	Form        *Form                 `json:"form,omitempty"`
	Text        string                `json:"text,omitempty"`
	RichText    RichText              `json:"richText,omitempty"`
	View        *View                 `json:"view,omitempty"`
	Theme       *ScreenTheme          `json:"theme,omitempty"`
	Progress    *Progress             `json:"progress,omitempty"`
	Video       *video.Player         `json:"video,omitempty"`
	FilePreview *FilePreview          `json:"filePreview,omitempty"`
	Images      []Image               `json:"images,omitempty"`
	Attachments []Attachment          `json:"attachments,omitempty"`
	Requires    []Requirement         `json:"requires,omitempty"`
	Tabs        []Tab                 `json:"tabs,omitempty"`
	ActiveTab   string                `json:"activeTab,omitempty"`
	AppMenu     []MenuGroup           `json:"appMenu,omitempty"`
	Live        *Live                 `json:"live,omitempty"`
	Composer    *Composer             `json:"composer,omitempty"`
	Components  []extension.Component `json:"components,omitempty"`
	Protection  *ScreenProtection     `json:"protection,omitempty"`
	// ScrollTo opens the screen at one row or node; see ScrollTo.
	ScrollTo *ScrollTo `json:"scrollTo,omitempty"`
	// LoadEarlier loads older content when the reader nears the top; see
	// LoadEarlier.
	LoadEarlier *LoadEarlier `json:"loadEarlier,omitempty"`
	// FileDropAction opts the pane into single-file drops on renderers with
	// files/v1 drop support. Name a declared non-commit action that returns
	// a StreamPick. Commit imported content in the file continuation. The
	// action's button still opens the file picker.
	FileDropAction string `json:"fileDropAction,omitempty"`
	// NotificationAreaMenu adds entries to the opt-in Windows or Linux GTK
	// notification-area icon's context menu while this screen is active in the
	// main window.
	NotificationAreaMenu []MenuEntry `json:"notificationAreaMenu,omitempty"`
	// LiveActivity describes an optional ongoing activity shown in the iOS
	// Dynamic Island and Lock Screen when the app is built with --live-activities.
	// Nil ends any active Live Activity. Other renderers ignore this field.
	LiveActivity *LiveActivity `json:"liveActivity,omitempty"`
	// Localization configures the screen's BCP 47 locale, layout direction, and
	// optional overrides for renderer-owned chrome strings (such as "Back",
	// "Cancel", "Done", "Clear", " (required)", and native date picker locale).
	// Any omitted string falls back to the renderer's default copy.
	Localization *ScreenLocalization `json:"localization,omitempty"`
}

// ScreenLocalization carries per-screen locale, text direction, and optional
// overrides for renderer-owned UI chrome so apps can switch languages without
// depending on hardcoded renderer copy.
type ScreenLocalization struct {
	Locale    string            `json:"locale,omitempty"`
	Direction string            `json:"direction,omitempty"`
	Strings   map[string]string `json:"strings,omitempty"`
}

// Well-known ScreenLocalization.Strings keys consumed by native renderers.
const (
	ChromeStringBack                 = "back"
	ChromeStringCancel               = "cancel"
	ChromeStringDone                 = "done"
	ChromeStringOK                   = "ok"
	ChromeStringClear                = "clear"
	ChromeStringNone                 = "none"
	ChromeStringChoose               = "choose"
	ChromeStringNotSet               = "not_set"
	ChromeStringRequiredSuffix       = "required_suffix"
	ChromeStringMoreActions          = "more_actions"
	ChromeStringSelect               = "select"
	ChromeStringReorder              = "reorder"
	ChromeStringRetry                = "retry"
	ChromeStringLoadMore             = "load_more"
	ChromeStringPause                = "pause"
	ChromeStringCancelLoading        = "cancel_loading"
	ChromeStringPauseLiveUpdates     = "pause_live_updates"
	ChromeStringShow                 = "show"
	ChromeStringHide                 = "hide"
	ChromeStringDismiss              = "dismiss"
	ChromeStringSearch               = "search"
	ChromeStringNoMatchingOptions    = "no_matching_options"
	ChromeStringNoRows               = "no_rows"
	ChromeStringLoading              = "loading"
	ChromeStringWorking              = "working"
	ChromeStringShowDetails          = "show_details"
	ChromeStringHideDetails          = "hide_details"
	ChromeStringSetPrefix            = "set_prefix"
	ChromeStringClearPrefix          = "clear_prefix"
	ChromeStringSearchPrefix         = "search_prefix"
	ChromeStringUnsavedCheckpointing = "unsaved_checkpointing"
	ChromeStringSavedEditsRemain     = "saved_edits_remain"
	ChromeStringLatestEditsRemain    = "latest_edits_remain"
	ChromeStringSavedUnsentRemain    = "saved_unsent_remain"
	ChromeStringUnsentRemain         = "unsent_remain"
	ChromeStringSavedGoBack          = "saved_go_back"
	ChromeStringSavedCouldNotOpen    = "saved_could_not_open"
	ChromeStringCouldNotFinish       = "could_not_finish"
)

// LiveActivity describes one bounded public activity rendered in the iOS
// Dynamic Island and Lock Screen. Never include secrets in it.
type LiveActivity struct {
	ID             string               `json:"id"`
	Title          string               `json:"title"`
	Subtitle       string               `json:"subtitle,omitempty"`
	Body           string               `json:"body,omitempty"`
	Badge          string               `json:"badge,omitempty"`
	LeadingIcon    string               `json:"leadingIcon,omitempty"`
	LeadingText    string               `json:"leadingText,omitempty"`
	LeadingTintHex string               `json:"leadingTintHex,omitempty"`
	TrailingIcon   string               `json:"trailingIcon,omitempty"`
	AccentHex      string               `json:"accentHex,omitempty"`
	Route          string               `json:"route,omitempty"`
	AlertRevision  string               `json:"alertRevision,omitempty"`
	Actions        []LiveActivityAction `json:"actions,omitempty"`
}

// LiveActivityAction is one interactive button rendered on a Live Activity
// Lock Screen banner and expanded Dynamic Island region.
type LiveActivityAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon,omitempty"`
	Route string `json:"route"`
	Style string `json:"style,omitempty"`
}

// Progress is a read-only, determinate indicator. Label names the task.
// Value counts completed units from zero through Max, which must be positive.
// A screen can show progress alone or above its other content.
type Progress struct {
	Label string `json:"label"`
	Value int32  `json:"value"`
	Max   int32  `json:"max"`
}

// ComposerDictation configures built-in inline voice-to-text dictation on a
// ComposerAction button. Audio capture stays on the active screen and streams
// recognized text directly into the composer input.
type ComposerDictation struct {
	Policy   speech.Policy `json:"policy,omitempty"`
	Language string        `json:"language,omitempty"`
}

// ComposerImagePaste handles an image from the system Paste command in a
// multiline UIKit composer. Action is a non-committing route action that
// returns a clipboard read-files service with ID "composer_paste_image".
// Values travel with the action, just as they do for a ComposerMenuItem.
type ComposerImagePaste struct {
	Action string            `json:"action"`
	Values map[string]string `json:"values,omitempty"`
}

// ComposerMenuItem describes one item inside a ComposerAction popup menu.
// Each item either dispatches a declared route Action or activates a declared
// ComposerTrigger inline without navigating away.
type ComposerMenuItem struct {
	ID              string            `json:"id"`
	Label           string            `json:"label"`
	Icon            Icon              `json:"icon,omitempty"`
	Action          string            `json:"action,omitempty"`
	Values          map[string]string `json:"values,omitempty"`
	ActivateTrigger string            `json:"activateTrigger,omitempty"`
	Disabled        bool              `json:"disabled,omitempty"`
}

// ComposerAction describes an icon button placed inside the composer card's
// accessory rail, either on the leading (bottom-left) or trailing
// (bottom-right, next to Send) side.
type ComposerAction struct {
	ID              string             `json:"id"`
	Label           string             `json:"label"`
	Icon            Icon               `json:"icon,omitempty"`
	Disabled        bool               `json:"disabled,omitempty"`
	Dictate         *ComposerDictation `json:"dictate,omitempty"`
	ActivateTrigger string             `json:"activateTrigger,omitempty"`
	Menu            []ComposerMenuItem `json:"menu,omitempty"`
}

// ComposerTriggerItem describes one selectable suggestion inside a
// ComposerTrigger picker.
type ComposerTriggerItem struct {
	ID         string            `json:"id"`
	Label      string            `json:"label"`
	Subtitle   string            `json:"subtitle,omitempty"`
	Badge      string            `json:"badge,omitempty"`
	Icon       Icon              `json:"icon,omitempty"`
	Tint       string            `json:"tint,omitempty"`
	Keywords   string            `json:"keywords,omitempty"`
	InsertText string            `json:"insertText,omitempty"`
	TokenLabel string            `json:"tokenLabel,omitempty"`
	Action     string            `json:"action,omitempty"`
	Values     map[string]string `json:"values,omitempty"`
}

// ComposerTrigger defines a prefix-activated inline picker or direct action in
// a Composer (such as "@", "#", "[[", "/", or ":").
type ComposerTrigger struct {
	Prefix       string                `json:"prefix"`
	Label        string                `json:"label,omitempty"`
	Presentation string                `json:"presentation,omitempty"`
	Action       string                `json:"action,omitempty"`
	QueryAction  string                `json:"queryAction,omitempty"`
	Items        []ComposerTriggerItem `json:"items,omitempty"`
}

// Composer pins an inline text composer bar to the bottom of the screen and
// dispatches Action with the trimmed text under ValueKey, without navigating
// away. Only UIKit, native Android and WebView draw it. Every other renderer
// (Desktop GPU, AppKit, Linux GTK, Win32, nativeframe and the TUI) ignores the
// field, so its action is unreachable there: keep another way to reach the
// same handler on screens those renderers show. See docs/composer.md.
type Composer struct {
	// Action names a handler declared on the route. It runs as a committing
	// action and cannot be the list reorder or file drop action.
	Action string `json:"action"`
	// ValueKey is the submitted value key. It defaults to "body" and cannot
	// be "row", "_csrf", "_gfw_selection" or ComposerEditValueKey.
	ValueKey string `json:"valueKey,omitempty"`
	// DraftKey binds transient input to a logical destination across refreshes.
	// Use an opaque, non-secret token when one route can change recipients.
	// Set PersistDraft separately to save text.
	DraftKey string `json:"draftKey,omitempty"`
	// InitialText seeds a UIKit multiline composer once on mount. A stored
	// draft takes precedence. Refreshes never replace the live buffer.
	InitialText string `json:"initialText,omitempty"`
	// PersistDraft checkpoints unsent multiline text in RuntimeOptions.Drafts
	// on UIKit. Use a distinct DraftKey for each account and destination.
	PersistDraft bool `json:"persistDraft,omitempty"`
	// Placeholder is plain text of at most 256 bytes. Renderers also use it
	// as the input's accessibility label ("Message" when empty).
	Placeholder string `json:"placeholder,omitempty"`
	// SendLabel is plain text of at most 64 bytes and defaults to "Send".
	SendLabel string `json:"sendLabel,omitempty"`
	// Disabled shows the bar but refuses input and dispatch.
	Disabled bool `json:"disabled,omitempty"`
	// AutoScroll scrolls the content to the bottom when the screen opens,
	// after a successful send of new text, on keyboard/height changes while near the
	// bottom, and on refreshes while the reader is already near the bottom.
	AutoScroll bool `json:"autoScroll,omitempty"`
	// MaxLength caps the submitted text in Unicode code points. Zero means
	// DefaultComposerMaxLength; the hard cap is MaxComposerLength. Renderers
	// stop input at the limit and Go rejects a longer submission with a
	// validation error before the handler runs.
	MaxLength int `json:"maxLength,omitempty"`
	// Multiline renders an auto-growing multiline text field (up to roughly
	// five visible lines) where Return inserts a newline on mobile/touch
	// keyboards while Cmd/Ctrl+Enter or the Send button submits. When false,
	// the composer retains single-line Return-to-send behavior.
	Multiline bool `json:"multiline,omitempty"`
	// ImagePaste enables image attachments through Paste without adding a
	// button. It requires UIKit clipboard/v1 read-files and an enabled new draft.
	ImagePaste *ComposerImagePaste `json:"imagePaste,omitempty"`
	// LeadingActions places up to MaxComposerActions icon buttons on the
	// bottom-left of the composer card's accessory rail.
	LeadingActions []ComposerAction `json:"leadingActions,omitempty"`
	// TrailingActions places up to MaxComposerActions icon buttons on the
	// bottom-right of the composer card's accessory rail, beside Send.
	TrailingActions []ComposerAction `json:"trailingActions,omitempty"`
	// Header renders an optional composable View tree inside the top of the
	// composer card above the text input.
	Header *View `json:"header,omitempty"`
	// Triggers declares up to MaxComposerTriggers prefix-activated inline
	// suggestion pickers or direct actions.
	Triggers []ComposerTrigger `json:"triggers,omitempty"`
	// Edit puts existing text in the composer for the reader to change. See
	// ComposerEdit.
	Edit *ComposerEdit `json:"edit,omitempty"`
	// AllowEmpty lets the reader send without text, for a message that is
	// only the attachments Header shows. The handler then receives "".
	AllowEmpty bool `json:"allowEmpty,omitempty"`
}

// ComposerEdit is text the reader changes in the composer, such as a message
// that was already sent. When a screen first carries an ID, the renderer sets
// the unsent draft aside, shows Content and focuses the field. Later screens
// with the same ID keep what the reader typed. The draft comes back when a
// screen has no Edit, or as soon as a send is confirmed. Content holds plain
// text and tokens in order, joined exactly as given.
type ComposerEdit struct {
	ID      string           `json:"id"`
	Content []ComposerInsert `json:"content,omitempty"`
}

// ComposerEditValueKey is the request value containing the edit ID captured
// when the reader pressed Send. It is empty for a new message. Authorize the
// requested edit in the handler before saving it.
const ComposerEditValueKey = "_gfw_composer_edit"

// ComposerDraftValueKey carries the rendered Composer.DraftKey on stateless
// legacy dispatch so Go can reject submissions after the destination changes.
const ComposerDraftValueKey = "_gfw_composer_draft"

// Text returns the text that sending the unchanged Content would submit,
// before trimming.
func (edit ComposerEdit) Text() string {
	var text strings.Builder
	for _, part := range edit.Content {
		text.WriteString(part.Text)
	}
	return text.String()
}

const (
	// DefaultComposerMaxLength is the Composer.MaxLength used when it is zero.
	DefaultComposerMaxLength = 2000
	// MaxComposerLength is the largest Composer.MaxLength a screen may set.
	MaxComposerLength = 8192
	// MaxComposerActions is the maximum number of LeadingActions or
	// TrailingActions a Composer may declare.
	MaxComposerActions = 3
	// MaxComposerMenuItems is the maximum number of Menu items a single
	// ComposerAction may declare.
	MaxComposerMenuItems = 12
	// MaxComposerTriggers is the maximum number of Triggers a Composer may
	// declare.
	MaxComposerTriggers = 8
	// MaxComposerTriggerItems is the maximum number of Items a single
	// ComposerTrigger may declare.
	MaxComposerTriggerItems = 250
	// MaxComposerTotalTriggerItems is the maximum total number of trigger
	// items across all Triggers on a single Composer.
	MaxComposerTotalTriggerItems = 500
	// MaxComposerEditParts is the largest number of Content parts a
	// ComposerEdit may hold.
	MaxComposerEditParts = 256
)

// ScreenProtection marks foreground-only content. Native hosts hide it in app
// snapshots and retire it on background. Its forms cannot use durable drafts.
type ScreenProtection struct {
	LockRoute string `json:"lockRoute"`
}

// TabItem defines a selectable entry inside an overflow/menu tab's popup list.
type TabItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Route string `json:"route"`
	Icon  Icon   `json:"icon,omitempty"`
	Badge string `json:"badge,omitempty"`
	// Push opens this item on the current tab stack instead of mounting it as
	// the overflow tab's root (for utility destinations like Settings).
	Push bool `json:"push,omitempty"`
}

type Tab struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Route string `json:"route"`
	Icon  Icon   `json:"icon,omitempty"`
	// HideBarOnPush keeps the UIKit tab bar at this tab's root and hides
	// it on deeper screens, including those restored at launch.
	HideBarOnPush bool `json:"hideBarOnPush,omitempty"`
	// Badge shows a short unread count or status bubble on the tab bar item
	// (for example "3", "99+", or "•"). Empty clears the badge.
	Badge string `json:"badge,omitempty"`
	// BadgeColor optionally tints the badge background as a hex color
	// (for example "#6366F1" or "#EF4444"). Empty uses the platform default.
	BadgeColor string `json:"badgeColor,omitempty"`
	// Sheet presents this tab's route in an expandable modal sheet instead of
	// switching away from the active tab (for example, an overflow "More" menu).
	Sheet bool `json:"sheet,omitempty"`
	// Items turns this tab into a select-style popup menu listing overflow
	// destinations that open full-screen instead of inside a modal drawer.
	Items []TabItem `json:"items,omitempty"`
}

// Action names a Go handler or a secondary-window destination.
type Action struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Icon    Icon   `json:"icon,omitempty"`
	Leading bool   `json:"leading,omitempty"`
	Primary bool   `json:"primary,omitempty"`
	Commit  bool   `json:"commit,omitempty"`
	// Shortcut is an optional desktop key chord, such as "Ctrl+S" or
	// "Ctrl+Shift+S". On macOS, Ctrl maps to Command. The active pane
	// or sheet owns the binding.
	Shortcut string `json:"shortcut,omitempty"`
	// WindowRoute opens a registered literal route in a secondary window.
	// The renderer handles this action without invoking a Go action handler.
	WindowRoute string `json:"windowRoute,omitempty"`
}

// Icon is a semantic mobile icon, mapped to platform assets by the renderer.
type Icon string

const (
	IconAdd      Icon = "add"
	IconCompose  Icon = "compose"
	IconInfo     Icon = "info"
	IconShare    Icon = "share"
	IconFile     Icon = "file"
	IconPhoto    Icon = "photo"
	IconAudio    Icon = "audio"
	IconNotes    Icon = "notes"
	IconSettings Icon = "settings"
	// Desktop tools: reading a list again, a phone or simulator, a build.
	IconRefresh Icon = "refresh"
	IconDevice  Icon = "device"
	IconBuild   Icon = "build"
)

// List uses platform list, search and refresh controls.
type List struct {
	// Grid opts into a responsive tile layout. A grid requires grid/v1.
	Grid              *GridLayout `json:"grid,omitempty"`
	Header            string      `json:"header,omitempty"`
	Footer            string      `json:"footer,omitempty"`
	Empty             string      `json:"empty,omitempty"`
	SearchKey         string      `json:"searchKey,omitempty"`
	SearchPlaceholder string      `json:"searchPlaceholder,omitempty"`
	Refreshable       bool        `json:"refreshable,omitempty"`
	Filters           []Field     `json:"filters,omitempty"`
	Selection         *Selection  `json:"selection,omitempty"`
	Paging            *Paging     `json:"paging,omitempty"`
	// ReorderAction opts an ordinary list into Move up and Move down on
	// supported renderers. Name a registered action used only for moves.
	// The handler receives "row" and either "moveBefore" or "moveAfter",
	// all stable row IDs. It commits the order and may return an Announcement.
	ReorderAction string `json:"reorderAction,omitempty"`
	Rows          []Row  `json:"rows"`
	// Sections replaces Rows. The renderer displays sections and their rows
	// in slice order and omits headers for empty sections.
	Sections []ListSection `json:"sections,omitempty"`
}

// GridLayout presents up to 128 rows as tiles in row-major order. Columns
// is the maximum number of columns (1–6). Narrow panes use fewer columns.
// Each row needs a stable ID. Swipe actions are available on ordinary lists.
// A grid cannot have sections or reordering.
type GridLayout struct {
	Columns int `json:"columns"`
}

// ListSection groups rows under a plain-text heading. IDs are stable and
// unique within the list. Row IDs are stable and unique across all sections.
type ListSection struct {
	ID     string `json:"id"`
	Header string `json:"header"`
	Rows   []Row  `json:"rows"`
}

// OrderedRows returns the list's rows in display order, without headings.
func (list List) OrderedRows() []Row {
	if len(list.Sections) == 0 {
		return list.Rows
	}
	var rows []Row
	for _, section := range list.Sections {
		rows = append(rows, section.Rows...)
	}
	return rows
}

type Paging struct {
	Key   string `json:"key"`
	Next  string `json:"next"`
	Label string `json:"label"`
}

// Row is an accessible list item or grid tile.
type Row struct {
	ID              string      `json:"id"`
	Title           string      `json:"title"`
	Subtitle        string      `json:"subtitle,omitempty"`
	Metadata        string      `json:"metadata,omitempty"`
	Icon            Icon        `json:"icon,omitempty"`
	Destination     string      `json:"destination"`
	Disabled        bool        `json:"disabled,omitempty"`
	LeadingActions  []RowAction `json:"leadingActions,omitempty"`
	TrailingActions []RowAction `json:"trailingActions,omitempty"`
	TitleMatches    []TextRange `json:"titleMatches,omitempty"`
	SubtitleMatches []TextRange `json:"subtitleMatches,omitempty"`
}

// TextRange is an optional visual hint into plain text, indexed by Unicode
// code points. Renderers without styled text keep displaying the original text.
type TextRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type RowAction struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Role      string `json:"role,omitempty"`
	FullSwipe bool   `json:"fullSwipe,omitempty"`
}

// Form binds mobile controls to named string values supplied to Go actions.
type Form struct {
	Fields          []Field `json:"fields"`
	Status          string  `json:"status,omitempty"`
	Draft           *Draft  `json:"draft,omitempty"`
	Style           string  `json:"style,omitempty"`
	DetailsTitle    string  `json:"detailsTitle,omitempty"`
	ComponentsFirst bool    `json:"componentsFirst,omitempty"`
}

// FieldSecureText is a single-line, masked form input. Its initial Value must
// be empty. Only an explicit action receives what the user enters.
const FieldSecureText = "secure-text"

// FieldCombobox is a searchable single-selection picker backed by bounded
// Options (up to MaxComboboxOptions). UIKit, native Android, and WebView
// render it as a searchable picker.
const FieldCombobox = "combobox"

// MaxComboboxOptions is the maximum number of options permitted on a combobox field.
const MaxComboboxOptions = 500

// Field describes a form or filter control. Values and labels are always plain text.
type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Value       string `json:"value"`
	Kind        string `json:"kind"`
	Style       string `json:"style,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"`
	// ReadOnly lets a secure text field take focus while refusing edits.
	ReadOnly bool     `json:"readOnly,omitempty"`
	Options  []Option `json:"options,omitempty"`
	// Number is required for a field of kind "number". It defines the
	// inclusive bounds and parses values from the form's string map.
	Number *NumberRange `json:"number,omitempty"`
	// Slider is required for a field of kind "slider". Value is a selectable
	// integer in decimal notation, including when the field is disabled.
	Slider *SliderRange `json:"slider,omitempty"`
}

type Option struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	Disabled bool   `json:"disabled,omitempty"`
}

// Draft opts a form into local recovery and a native unsaved-changes prompt.
// Drafts are not encrypted storage, repository saves, or conflict resolution.
type Draft struct {
	Key         string `json:"key"`
	Changed     string `json:"changed"`
	Restored    string `json:"restored"`
	BackLabel   string `json:"backLabel"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	KeepEditing string `json:"keepEditing"`
	KeepDraft   string `json:"keepDraft"`
	Discard     string `json:"discard"`
}

// Request carries route parameters and submitted/search values. Authentication
// comes from the caller's context, never from these values.
type Request struct {
	Route  string
	Params map[string]string
	Values map[string]string
	// Baseline is the immutable form baseline admitted by the runtime. Clients
	// cannot replace it by submitting values with the same names.
	Baseline map[string]string
	// ComposerDraftKey comes from the admitted composer, never submitted values.
	ComposerDraftKey string
	// Service and ServiceValues are immutable admitted inputs, populated only
	// for a device-service continuation. Values may contain newer editor text.
	Service       *ServiceRequest
	ServiceValues map[string]string
	// Viewport is the latest window size the renderer connection reported,
	// or the zero value when it reported none. Use it to choose a phone,
	// tablet or landscape layout. A "viewport" command renders the screen
	// again when the window changes.
	Viewport Viewport
	// Instance identifies the open runtime screen instance, or is empty for
	// stateless App.Render and App.Dispatch calls. Clients cannot spoof it.
	Instance string
	// ForAction reports that the screen render was invoked internally while
	// validating an action or continuation rather than opening or refreshing
	// a screen.
	ForAction bool
	// Refresh reports that the screen render is refreshing an already-open
	// runtime instance (such as render-media, render-screen, refresh-view,
	// viewport, or live watch) rather than performing the initial open.
	Refresh bool
}

// Navigation requests push, sheet, replace, pop, dismiss or ResetTabs. Replace opens a
// destination in place of the current screen. Runtime hosts without the replace
// operation receive push. Hosts advertising deferred-open load the destination
// after the action settles. Other hosts receive it with the action response.
type Navigation struct {
	Kind  string `json:"kind"`
	Route string `json:"route,omitempty"`
}

// ResetTabs asks UIKit to discard all tab stacks and reopen the app root
// after a workspace change. Check the navigation/v1 reset-tabs operation
// before switching. The old stacks cannot be recovered after this effect.
func ResetTabs() *Navigation { return &Navigation{Kind: "reset-tabs"} }

// ComposerInsert inserts plain text or a styled inline token directly into
// the active screen's Composer input when an action or continuation completes.
type ComposerInsert struct {
	Text       string `json:"text"`
	TokenLabel string `json:"tokenLabel,omitempty"`
	Tint       string `json:"tint,omitempty"`
}

// Result describes an action's presentation effects after its Go work succeeds.
type Result struct {
	Service        *ServiceRequest `json:"service,omitempty"`
	Files          *FileRequest    `json:"files,omitempty"`
	Presentation   *Presentation   `json:"presentation,omitempty"`
	Navigation     *Navigation     `json:"navigation,omitempty"`
	Share          string          `json:"share,omitempty"`
	Haptic         string          `json:"haptic,omitempty"`
	Announcement   string          `json:"announcement,omitempty"`
	ClearDraft     bool            `json:"clearDraft,omitempty"`
	Saved          *SavedState     `json:"saved,omitempty"`
	ComposerInsert *ComposerInsert `json:"composerInsert,omitempty"`
	DraftAppend    *DraftAppend    `json:"-"`
}

// DraftAppend adds lines to a writable multiline field after a successful
// contact pick. Runtime applies it to the latest buffer on completion. The
// renderer receives the updated EditorState.Values with the original baseline.
type DraftAppend struct {
	Field string
	Text  string
}

// SavedState identifies a committed entity and its canonical field baseline.
// Renderers adopt Route without rebuilding a live editor when newer edits exist.
type SavedState struct {
	Route    string            `json:"route"`
	Values   map[string]string `json:"values"`
	DraftKey string            `json:"draftKey,omitempty"`
}

// Render builds a screen from application state.
type Render func(context.Context, Request) (Screen, error)

// Handle performs a named application action using submitted field values.
type Handle func(context.Context, Request) (Result, error)

// Route registers a Go screen and its available actions.
type Route struct {
	Path          string
	Screen        Render
	Actions       map[string]Handle
	Presentations map[string]Respond
	Files         map[string]FileRespond
	Services      map[string]ServiceRespond
	Watch         Watch
}

// RouteInfo is a copy of a registered route's public presentation metadata.
// It contains no executable handlers and may be shared with a local renderer.
type RouteInfo struct {
	Path    string   `json:"path"`
	Actions []string `json:"actions"`
}

// ActionError describes an expected action failure without hiding its cause.
// Code "validation" identifies invalid fields; "not_found", "forbidden", and
// "conflict" identify other expected failures. Unrecognized codes stay internal.
// Message and Fields are safe, user-facing plain text, never HTML.
type ActionError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	Err     error             `json:"-"`
}

func (err *ActionError) Error() string { return err.Message }

// Unwrap preserves errors.Is/errors.As behavior for application service errors.
func (err *ActionError) Unwrap() error { return err.Err }

// Response is the versioned, local gomobile wire envelope. Applications author
// Go definitions; only the renderer and binding boundary use this JSON format.
type Response struct {
	Version int     `json:"version"`
	Screen  *Screen `json:"screen,omitempty"`
	Result
}
