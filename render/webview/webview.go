// Package webview renders shared nativeui definitions through GoFastr's SSR,
// client navigator, and mobileui design system. Applications own no web assets.
package webview

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	appui "github.com/DonaldMurillo/gofastr/core-ui/app"
	"github.com/DonaldMurillo/gofastr/core-ui/component"
	"github.com/DonaldMurillo/gofastr/core-ui/registry"
	"github.com/DonaldMurillo/gofastr/core-ui/style"
	"github.com/DonaldMurillo/gofastr/core/middleware"
	"github.com/DonaldMurillo/gofastr/core/render"
	"github.com/DonaldMurillo/gofastr/framework/headless"
	"github.com/DonaldMurillo/gofastr/framework/uihost"
)

// ActionPath is the fixed, same-origin POST endpoint for shared-screen actions.
// Mount Renderer.Actions() here before mounting Renderer.UIHost().
const ActionPath = "/_mobile/actions"

//go:embed webview.css
var stylesheet string

//go:embed webview.js
var behavior string

//go:embed presentation.js
var presentationAdapter string

//go:embed files.js
var filesAdapter string

//go:embed components.js
var componentsAdapter string

//go:embed rendering.js
var renderingAdapter string

//go:embed foreground.js
var foregroundAdapter string

//go:embed services.js
var servicesAdapter string

//go:embed live.js
var liveAdapter string

//go:embed lifecycle.js
var lifecycleAdapter string

//go:embed viewport.js
var viewportAdapter string

var rendererStyle = registry.RegisterStyle("gfm-webview", func(style.Theme) string { return stylesheet })
var rendererForeground = registry.RegisterBehavior("gfm-webview-foreground", foregroundAdapter, registry.Markers("[data-gfw-screen]"))
var rendererServices = registry.RegisterBehavior("gfm-webview-services", servicesAdapter, registry.Markers("[data-gfw-screen]"),
	registry.Requires("gfm-webview-foreground", "gfm-webview-components"))
var rendererLive = registry.RegisterBehavior("gfm-webview-live", liveAdapter, registry.Markers("[data-gfw-screen]"), registry.Requires("gfm-webview-components"))
var rendererLifecycle = registry.RegisterBehavior("gfm-webview-lifecycle", lifecycleAdapter, registry.Markers("[data-gfw-screen]"), registry.Requires(headless.LeaveGuardBehaviorName))
var rendererViewport = registry.RegisterBehavior("gfm-webview-viewport", viewportAdapter, registry.Markers("[data-gfw-screen]"))
var rendererComponents = registry.RegisterBehavior("gfm-webview-components", componentsAdapter, registry.Markers("[data-gfw-screen]"))
var rendererRendering = registry.RegisterBehavior("gfm-webview-rendering", renderingAdapter, registry.Markers("[data-gfw-screen]"))
var rendererFiles = registry.RegisterBehavior("gfm-webview-files", filesAdapter, registry.Markers("[data-gfw-screen]"),
	registry.Requires("gfm-webview-foreground", "gfm-webview-components"))
var rendererPresentation = registry.RegisterBehavior("gfm-webview-presentation", presentationAdapter, registry.Markers("[data-gfw-screen]"), registry.Requires("gfm-webview-foreground"))
var rendererBehavior = registry.RegisterBehavior("gfm-webview", behavior, registry.Markers("[data-gfw-screen]"),
	registry.Requires(headless.LeaveGuardBehaviorName, "gfm-webview-presentation", "gfm-webview-files", "gfm-webview-components", "gfm-webview-rendering", "gfm-webview-services", "gfm-webview-live", "gfm-webview-lifecycle", "gfm-webview-viewport"),
	registry.Interactions(registry.Interaction{Event: "click", Selector: "[data-gfw-screen] [form=\"gfw-form\"]"}))

// Renderer adapts an immutable registry to the existing GoFastr web host.
type Renderer struct {
	screens             *nativeui.App
	platform            mobileui.Platform
	host                *uihost.UIHost
	runtime             *nativeui.Runtime
	extensions          []string
	componentExtensions []string
	mapTiles            *mapTileSource
}

// New creates an SSR host without mounting routes or invoking screen handlers.
// The root document '/' renders screens.Root(), including its initial query.
// Navigation sheets use ordinary pages for compatibility; shared presentations
// use modal overlays. Navigation dismiss/pop use GoFastr's existing history.
func New(screens *nativeui.App, platform mobileui.Platform, options ...nativeui.RuntimeOptions) (*Renderer, error) {
	return newRenderer(screens, platform, nil, options...)
}

func newRenderer(screens *nativeui.App, platform mobileui.Platform, mapTiles *mapTileSource, options ...nativeui.RuntimeOptions) (*Renderer, error) {
	if screens == nil {
		return nil, errors.New("webview: screens are required")
	}
	if err := platform.Validate(); err != nil {
		return nil, err
	}
	if len(options) > 1 {
		return nil, errors.New("webview: provide at most one runtime configuration")
	}
	configuration := nativeui.RuntimeOptions{}
	if len(options) == 1 {
		configuration = options[0]
	}
	// HTTP clients cannot negotiate privileges reserved for native hosts.
	configuration.RequiredRenderer = "webview"
	runtime, err := nativeui.NewRuntime(screens, configuration)
	if err != nil {
		return nil, err
	}
	renderer := &Renderer{screens: screens, platform: platform, runtime: runtime, mapTiles: mapTiles}
	for _, definition := range screens.Extensions() {
		if !definition.Manifest.HasWebView() {
			// Native-only library: its capabilities stay unadvertised here.
			continue
		}
		if definition.Manifest.Name == mapsComponent && mapTiles == nil {
			continue
		}
		name, err := webassets.Module(definition)
		if err != nil {
			return nil, err
		}
		renderer.extensions = append(renderer.extensions, name)
		if definition.Manifest.Kind == extension.ComponentKind {
			renderer.componentExtensions = append(renderer.componentExtensions, definition.Manifest.Name)
		}
	}
	site := appui.NewApp("Mobile")
	site.WithTheme(mobileui.Theme(platform))
	for _, route := range screens.Routes() {
		if route.Path == ActionPath || strings.HasPrefix(route.Path, "/__gofastr/") ||
			(mapTiles != nil && strings.HasPrefix(route.Path, mapTilePrefix)) {
			return nil, errors.New("webview: screen conflicts with a library endpoint")
		}
		if route.Path != "/" {
			site.Register(route.Path, &pageScreen{renderer: renderer}, nil)
		}
	}
	site.Register("/", &pageScreen{renderer: renderer}, nil)
	renderer.host = uihost.New(site)
	return renderer, nil
}

// UIHost returns the ordinary GoFastr host to pass to framework.App.Mount.
func (renderer *Renderer) UIHost() *uihost.UIHost { return renderer.host }

// Actions returns the bounded POST handler to mount at ActionPath.
// Authentication and CSRF middleware remain the application's responsibility.
func (renderer *Renderer) Actions() http.Handler { return http.HandlerFunc(renderer.serveAction) }

type pageScreen struct {
	component.ContextOnly
	renderer   *Renderer
	definition *nativeui.Screen
	failure    *nativeui.ActionError
	effects    *nativeui.Result
	err        error
}

func (*pageScreen) SetParams(map[string]string) {}

func (screen *pageScreen) Load(ctx context.Context) error {
	if screen.definition != nil {
		return nil
	}
	destination := screen.renderer.screens.Root()
	if request := appui.RequestFromContext(ctx); request != nil {
		destination = request.URL.RequestURI()
		if request.URL.Path == "/" && screen.renderer.screens.Root() != "/" {
			root, _ := url.ParseRequestURI(screen.renderer.screens.Root())
			query := root.Query()
			for key, values := range request.URL.Query() {
				query[key] = values
			}
			root.RawQuery = query.Encode()
			destination = root.RequestURI()
		}
	}
	var definition nativeui.Screen
	var err error
	if viewport, ok := requestViewport(appui.RequestFromContext(ctx)); ok {
		definition, err = screen.renderer.screens.RenderWithViewport(ctx, destination, nil, viewport)
	} else {
		definition, err = screen.renderer.screens.Render(ctx, destination, nil)
	}
	screen.definition, screen.err = &definition, err
	return nil
}

func (screen *pageScreen) ScreenTitle(context.Context) string {
	if screen.definition != nil && screen.definition.Title != "" {
		return screen.definition.Title
	}
	return "Mobile"
}

func (screen *pageScreen) RenderCtx(ctx context.Context) render.HTML {
	if screen.err != nil || screen.definition == nil {
		status, failure := actionFailure(screen.err)
		appui.SetStatus(ctx, status)
		return mobileui.Screen(mobileui.Page{Platform: screen.renderer.platform, Title: "Screen unavailable"},
			mobileui.Empty("Could not open this screen", failure.Message, mobileui.Action{Label: "Back", Href: screen.renderer.screens.Root()}))
	}
	return screen.renderer.markup(ctx, *screen.definition, screen.failure, screen.effects)
}

type clientConfig struct {
	Extensions          []string              `json:"extensions,omitempty"`
	ComponentExtensions []string              `json:"componentExtensions,omitempty"`
	ComponentOptions    map[string]any        `json:"componentOptions,omitempty"`
	Components          []extension.Component `json:"components,omitempty"`
	DefaultAction       string                `json:"defaultAction,omitempty"`
	CommitActions       []string              `json:"commitActions,omitempty"`
	Committed           bool                  `json:"committed,omitempty"`
	Root                string                `json:"root"`
	Route               string                `json:"route"`
	Routes              []nativeui.RouteInfo  `json:"routes"`
	Draft               *nativeui.Draft       `json:"draft,omitempty"`
	List                *nativeui.List        `json:"list,omitempty"`
	Table               *nativeui.Table       `json:"table,omitempty"`
	Progress            *nativeui.Progress    `json:"progress,omitempty"`
	RichText            nativeui.RichText     `json:"richText,omitempty"`
	Tabs                []nativeui.Tab        `json:"tabs,omitempty"`
	ActiveTab           string                `json:"activeTab,omitempty"`
	Live                *nativeui.Live        `json:"live,omitempty"`
	Composer            *nativeui.Composer    `json:"composer,omitempty"`
	ScrollTo            *nativeui.ScrollTo    `json:"scrollTo,omitempty"`
	LoadEarlier         *nativeui.LoadEarlier `json:"loadEarlier,omitempty"`
}

func (renderer *Renderer) pageActions(screen nativeui.Screen) (mobileui.Page, []nativeui.Action, string) {
	page := mobileui.Page{Platform: renderer.platform, Title: screen.Title, Subtitle: screen.Prompt, Editor: !screen.LargeTitle}
	tabRoot := false
	for _, tab := range screen.Tabs {
		if strings.Split(screen.Route, "?")[0] == strings.Split(tab.Route, "?")[0] {
			tabRoot = true
			break
		}
	}
	if screen.Route != renderer.screens.Root() && !tabRoot {
		page.BackHref, page.BackLabel = renderer.screens.Root(), "Back"
		if screen.Form != nil && screen.Form.Draft != nil && screen.Form.Draft.BackLabel != "" {
			page.BackLabel = screen.Form.Draft.BackLabel
		}
	}
	primary := -1
	for index, action := range screen.Actions {
		if action.Primary {
			primary = index
			break
		}
	}
	if primary < 0 {
		for index, action := range screen.Actions {
			if !action.Leading && !collectionAction(screen, action) {
				primary = index
				break
			}
		}
	}
	var overflow []nativeui.Action
	for index, action := range screen.Actions {
		if collectionAction(screen, action) {
			continue
		}
		endpoint := ActionPath + "?" + url.Values{"route": {screen.Route}, "action": {action.ID}}.Encode()
		button := mobileui.Action{Label: action.Label, Icon: string(action.Icon), Form: "gfw-form", Value: action.ID, FormAction: endpoint}
		switch {
		case action.Leading && len(page.Leading) == 0:
			page.Leading = append(page.Leading, button)
		case index == primary:
			page.Primary = button
		default:
			overflow = append(overflow, action)
		}
	}
	defaultAction := ""
	if primary >= 0 {
		defaultAction = screen.Actions[primary].ID
	}
	return page, overflow, defaultAction
}

func (renderer *Renderer) markup(ctx context.Context, screen nativeui.Screen, failure *nativeui.ActionError, effects *nativeui.Result) render.HTML {
	page, overflow, defaultAction := renderer.pageActions(screen)
	var images, attachments render.HTML
	if len(screen.Components) == 0 || len(screen.Images) != 0 {
		images = imageGallery(screen.Images)
	}
	if len(screen.Components) == 0 || len(screen.Attachments) != 0 {
		attachments = attachmentList(screen.Attachments)
	}
	config := clientConfig{Root: renderer.screens.Root(), Route: screen.Route, Routes: renderer.screens.Routes(),
		List: screen.List, Table: screen.Table, Progress: screen.Progress, RichText: screen.RichText, Tabs: screen.Tabs, ActiveTab: screen.ActiveTab, Live: screen.Live, Composer: screen.Composer, ScrollTo: screen.ScrollTo, LoadEarlier: screen.LoadEarlier, Extensions: renderer.extensions,
		ComponentExtensions: renderer.componentExtensions, Components: screen.Components, DefaultAction: defaultAction, CommitActions: commitActionIDs(screen.Actions)}
	if renderer.mapTiles != nil {
		config.ComponentOptions = map[string]any{mapsComponent: renderer.mapTiles}
	}
	if effects != nil {
		config.Committed = effects.ClearDraft
	}
	slottedComponents := make(map[string]bool)
	composerHTML := composerMarkup(ctx, screen, slottedComponents)
	controls := []render.HTML{}
	keys := make([]string, 0, len(screen.Values))
	for key := range screen.Values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	fieldKeys := make(map[string]bool)
	if screen.Form != nil {
		config.Draft = screen.Form.Draft
		for _, field := range screen.Form.Fields {
			fieldKeys[field.Key] = true
		}
	}
	for _, key := range keys {
		if !fieldKeys[key] {
			controls = append(controls, valueInput(key, screen.Values[key], "hidden"))
		}
	}
	if token := middleware.TokenFromContext(ctx); token != "" {
		controls = append(controls, hidden("_csrf", middleware.MaskCSRFToken(token)))
	}
	status := ""
	details := []render.HTML{}
	detailAttrs := map[string]string{"class": "gfw-disclosure gfw-document-details", "data-gfw-details": ""}
	if screen.Form != nil {
		status = screen.Form.Status
		for index, field := range screen.Form.Fields {
			identifier := "gfw-field-" + strconv.Itoa(index)
			message := ""
			if failure != nil {
				message = failure.Fields[field.Key]
			}
			control := fieldControl(field, identifier, "data-gfw-field", message)
			if screen.Form.Style == "document" && field.Style == "detail" {
				details = append(details, control)
				if message != "" {
					detailAttrs["open"] = ""
				}
			} else {
				controls = append(controls, control)
			}
		}
	}
	if failure != nil {
		status = failure.Message
	}
	shareText := ""
	if effects != nil {
		messages := []string{}
		if effects.Announcement != "" {
			messages = append(messages, effects.Announcement)
		}
		if effects.Haptic != "" {
			messages = append(messages, "Haptic feedback requires a supported browser or native host.")
		}
		if effects.Share != "" {
			shareText = effects.Share
			messages = append(messages, "System sharing requires JavaScript. Select and copy the share text below.")
		}
		if len(messages) != 0 {
			status = strings.Join(messages, " ")
		}
	}
	if screen.Form != nil {
		controls = appendFormExtras(controls, screen, images, attachments, slottedComponents)
		if len(details) != 0 {
			heading := screen.Form.DetailsTitle
			if heading == "" {
				heading = "Details"
			}
			controls = append(controls, render.Tag("details", detailAttrs, render.Tag("summary", nil, render.Text(heading)), render.Tag("div", map[string]string{"class": "gfw-detail-fields"}, details...)))
		}
	}
	controls = append(controls, composerDraftHidden(screen.Composer), render.Tag("p", map[string]string{"class": "gfm-save-status", "data-gfw-status": "", "role": "status", "aria-live": "polite"}, render.Text(status)))
	formAttrs := map[string]string{"id": "gfw-form", "method": "post", "action": ActionPath, "data-gfw-form": ""}
	if screen.Form != nil {
		formAttrs["class"] = "gfm-document"
		formAttrs["data-gfw-form-style"] = screen.Form.Style
		formAttrs["data-hui-leave-guard"] = ""
		formAttrs["data-hui-leave-guard-message"] = "Your changes have not been saved. Leave this screen?"
		if screen.Form.Draft != nil {
			formAttrs["data-hui-leave-guard-message"] = screen.Form.Draft.Message + " Leave this screen and keep the local draft?"
			controls = append(controls, render.Tag("button", map[string]string{"type": "button", "class": "gfw-discard", "data-gfw-discard": ""}, render.Text(screen.Form.Draft.Discard)))
		}
	}
	if failure != nil {
		formAttrs["data-gfw-error"] = "true"
	}
	content := []render.HTML{headerOverflow(screen, overflow)}
	if page.Editor && screen.Prompt != "" {
		content = append(content, render.Tag("p", map[string]string{"class": "gfw-prompt"}, render.Text(screen.Prompt)))
	}
	if screen.Progress != nil {
		content = append(content, progressMarkup(screen.Progress))
	}
	if screen.List != nil {
		content = append(content, listMarkup(screen, failure))
	}
	if screen.Table != nil {
		content = append(content, tableMarkup(screen))
	}
	if screen.Text != "" {
		content = append(content, images, attachments)
		content = append(content, render.Tag("div", map[string]string{"class": "gfw-text", "data-gfw-text": ""}, render.Text(screen.Text)))
	}
	if len(screen.RichText) != 0 {
		content = append(content, images, attachments)
		content = append(content, richTextMarkup(screen.RichText))
	}
	if screen.View != nil {
		viewHTML, viewSlots := viewMarkup(screen)
		for id := range viewSlots {
			slottedComponents[id] = true
		}
		content = append(content, viewHTML)
	}
	if preview := screen.FilePreview; preview != nil {
		header := render.Tag("header", map[string]string{"class": "gfw-file-heading"}, fileIcon(nativeui.FileIcon(preview.File.MediaType)),
			render.Tag("h1", nil, render.Text(preview.File.Name)),
			render.Tag("p", map[string]string{"class": "gfw-file-description"}, render.Text(nativeui.FileDescription(preview.File.MediaType, preview.File.Size))),
			render.Tag("p", map[string]string{"class": "gfw-file-caption"}, render.Text(preview.Caption)))
		parts := []render.HTML{header, images, attachments}
		if preview.Text != "" {
			parts = append(parts, render.Tag("section", map[string]string{"class": "gfw-file-text"},
				render.Tag("h2", nil, render.Text(preview.PreviewTitle)), render.Tag("pre", nil, render.Text(preview.Text))))
		}
		content = append(content, render.Tag("article", map[string]string{"class": "gfw-file-preview", "data-gfw-file-preview": ""}, parts...))
	}
	if screen.List != nil || screen.Table != nil {
		content = append(content, images)
	}
	if screen.Form == nil {
		content = append(content, componentMarkup(screen.Components, slottedComponents))
	}
	shareAttrs := map[string]string{"class": "gfw-share", "data-gfw-share": ""}
	if shareText == "" {
		shareAttrs["hidden"] = ""
	} else {
		shareAttrs["open"] = ""
	}
	content = append(content, render.Tag("form", formAttrs, controls...),
		render.Tag("details", shareAttrs,
			render.Tag("summary", nil, render.Text("Share text · select and copy")),
			render.Tag("textarea", map[string]string{"readonly": "", "aria-label": "Text to share", "rows": "8"}, render.Text(shareText))))
	content = append(content, composerHTML)
	if len(screen.Tabs) != 0 {
		content = append(content, tabMarkup(screen))
	}
	encoded, _ := json.Marshal(config)
	screenAttrs := map[string]string{
		"data-gfw-screen":       "",
		"data-gfw-config":       string(encoded),
		"data-gfw-capabilities": `{"sheet":"full-page","presentation":"modal-overlay","share":"system-or-copy","haptic":"vibration-or-announcement","announcement":"aria-live","draft":"session-storage"}`,
	}
	applyScreenThemeAttrs(screen.Theme, screenAttrs)
	return rendererStyle.WrapHTML(render.Tag("div", screenAttrs, mobileui.Screen(page, content...)))
}

func commitActionIDs(actions []nativeui.Action) []string {
	var ids []string
	for _, action := range actions {
		if action.Commit {
			ids = append(ids, action.ID)
		}
	}
	return ids
}

func appendFormExtras(controls []render.HTML, screen nativeui.Screen, images, attachments render.HTML, slotted map[string]bool) []render.HTML {
	components := componentMarkup(screen.Components, slotted)
	if screen.Form.ComponentsFirst {
		out := make([]render.HTML, 0, len(controls)+3)
		out = append(out, components)
		out = append(out, controls...)
		return append(out, images, attachments)
	}
	return append(controls, images, attachments, components)
}

func setFullBleedAttr(fullBleed bool, attrs map[string]string) {
	if fullBleed {
		attrs["data-gfw-fullbleed"] = "true"
	}
}

func applyScreenThemeAttrs(theme *nativeui.ScreenTheme, attrs map[string]string) {
	if theme == nil {
		return
	}
	attrs["data-gfw-themed"] = "true"
	setFullBleedAttr(theme.FullBleed, attrs)
	if theme.Appearance == "dark" || theme.Appearance == "light" {
		attrs["data-gfw-appearance"] = theme.Appearance
	}
	var styles []string
	if theme.Background != nil {
		if bg := cssFill(*theme.Background); bg != "" {
			styles = append(styles, "--gfw-screen-bg:"+bg)
		}
		if hex := theme.Background.SolidHex; hex != "" {
			if r, g, b, normalized, ok := parseHexRGB(hex); ok {
				dark := theme.Appearance == "dark" || (theme.Appearance != "light" && (0.2126*float64(r)+0.7152*float64(g)+0.0722*float64(b))/255.0 < 0.5)
				if _, has := attrs["data-gfw-appearance"]; !has {
					if dark {
						attrs["data-gfw-appearance"] = "dark"
					} else {
						attrs["data-gfw-appearance"] = "light"
					}
				}
				surface := adjustHexBrightness(r, g, b, func() float64 {
					if dark {
						return 0.08
					}
					return -0.03
				}())
				border := adjustHexBrightness(r, g, b, func() float64 {
					if dark {
						return 0.16
					}
					return -0.18
				}())
				styles = append(styles,
					"--color-bg:"+normalized,
					"--gfm-bg:"+normalized,
					"--color-surface:"+surface,
					"--gfm-surface:"+surface,
					"--gfw-input-surface:"+surface,
					"--color-border:"+border,
					"--gfm-border:"+border,
					"--gfw-input-border:"+border,
				)
			}
		}
	}
	if theme.AccentHex != "" {
		if ar, ag, ab, normalized, ok := parseHexRGB(theme.AccentHex); ok {
			styles = append(styles,
				"--gfw-accent:"+normalized,
				"--color-primary:"+normalized,
				"--gfm-accent:"+normalized,
				"--gfw-composer-send-fg:"+composerSendForeground(ar, ag, ab),
			)
		}
	}
	if len(styles) > 0 {
		attrs["data-gfw-vstyle"] = strings.Join(styles, ";")
	}
}

func parseHexRGB(hex string) (uint8, uint8, uint8, string, bool) {
	clean := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(clean) != 6 && len(clean) != 8 {
		return 0, 0, 0, "", false
	}
	rv, err1 := strconv.ParseUint(clean[0:2], 16, 8)
	gv, err2 := strconv.ParseUint(clean[2:4], 16, 8)
	bv, err3 := strconv.ParseUint(clean[4:6], 16, 8)
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, "", false
	}
	if len(clean) == 8 {
		if _, err4 := strconv.ParseUint(clean[6:8], 16, 8); err4 != nil {
			return 0, 0, 0, "", false
		}
	}
	return uint8(rv), uint8(gv), uint8(bv), "#" + strings.ToLower(clean), true
}

func relativeLuminance(r, g, b uint8) float64 {
	linear := func(c uint8) float64 {
		s := float64(c) / 255.0
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func composerSendForeground(r, g, b uint8) string {
	accentL := relativeLuminance(r, g, b)
	darkL := relativeLuminance(0x11, 0x18, 0x27)
	whiteContrast := (1.0 + 0.05) / (accentL + 0.05)
	darkContrast := (accentL + 0.05) / (darkL + 0.05)
	if whiteContrast >= darkContrast {
		return "#ffffff"
	}
	return "#111827"
}

func adjustHexBrightness(r, g, b uint8, delta float64) string {
	adj := func(c uint8) uint8 {
		v := float64(c)
		if delta >= 0 {
			v = v + (255.0-v)*math.Min(1, delta)
		} else {
			v = v * math.Max(0, 1+delta)
		}
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return uint8(math.Round(v))
	}
	return fmt.Sprintf("#%02x%02x%02x", adj(r), adj(g), adj(b))
}

func hidden(name, value string) render.HTML {
	return render.VoidTag("input", map[string]string{"type": "hidden", "name": name, "value": value})
}

func componentMarkup(components []extension.Component, slotted map[string]bool) render.HTML {
	children := make([]render.HTML, 0, len(components))
	for _, snapshot := range components {
		if slotted[snapshot.ID] {
			continue
		}
		children = append(children, render.Tag("div", map[string]string{"data-gfw-component": snapshot.ID,
			"data-gfw-component-name": snapshot.Name}, render.Text("Loading component…")))
	}
	if len(children) == 0 && len(slotted) > 0 {
		return ""
	}
	return render.Tag("div", map[string]string{"data-gfw-components": ""}, children...)
}

func attachmentList(attachments []nativeui.Attachment) render.HTML {
	attrs := map[string]string{"class": "gfw-attachments", "data-gfw-attachments": "", "aria-label": "File attachments"}
	if len(attachments) == 0 {
		attrs["hidden"] = ""
	}
	rows := make([]render.HTML, 0, len(attachments))
	for _, attachment := range attachments {
		parts := []render.HTML{
			render.Tag("a", map[string]string{"href": attachment.Destination, "data-gfw-attachment": attachment.ID},
				fileIcon(nativeui.FileIcon(attachment.MediaType)),
				render.Tag("div", map[string]string{"class": "gfw-file-copy"}, render.Tag("strong", nil, render.Text(attachment.Name)),
					render.Tag("span", nil, render.Text(nativeui.FileDescription(attachment.MediaType, attachment.Size)))))}
		if attachment.Audio != nil {
			parts = append(parts, render.Tag("p", map[string]string{"data-gfw-audio-pending": attachment.ID}, render.Text("Audio playback becomes available after this screen connects.")))
		}
		rows = append(rows, render.Tag("li", nil, parts...))
	}
	return render.Tag("section", attrs, render.Tag("h2", nil, render.Text("Attachments")), render.Tag("ul", nil, rows...))
}

func fileIcon(icon nativeui.Icon) render.HTML {
	path := "M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6Zm0 0v6h6M8 13h8M8 17h6"
	if icon == nativeui.IconPhoto {
		path = "M4 3h16v18H4zM4 16l5-5 4 4 3-3 4 4M16 7h.01"
	}
	if icon == nativeui.IconAudio {
		path = "M3 10v4m4-8v12m5-16v20m5-16v12m4-8v4"
	}
	return render.Tag("span", map[string]string{"class": "gfw-file-icon", "data-gfw-file-icon": string(icon), "aria-hidden": "true"},
		render.Tag("svg", map[string]string{"viewBox": "0 0 24 24", "fill": "none", "stroke": "currentColor", "stroke-width": "1.6", "stroke-linecap": "round", "stroke-linejoin": "round"}, render.Tag("path", map[string]string{"d": path})))
}

func imageGallery(images []nativeui.Image) render.HTML {
	attrs := map[string]string{"class": "gfw-images", "data-gfw-images": "", "aria-label": "Photos"}
	if len(images) == 0 {
		attrs["hidden"] = ""
	}
	children := []render.HTML{render.Tag("h2", nil, render.Text("Photos"))}
	for _, preview := range images {
		picture := render.VoidTag("img", map[string]string{
			"src": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(preview.Data), "alt": preview.Alt,
			"width": strconv.Itoa(preview.Width), "height": strconv.Itoa(preview.Height), "decoding": "async", "loading": "lazy",
		})
		itemAttrs := map[string]string{"data-gfw-image": preview.ID}
		kind := "figure"
		if preview.Destination != "" {
			kind, itemAttrs["href"] = "a", preview.Destination
			itemAttrs["aria-label"] = "Open photo: " + preview.Alt
		}
		children = append(children, render.Tag(kind, itemAttrs, picture))
	}
	return render.Tag("section", attrs, children...)
}

func valueInput(key, value, kind string) render.HTML {
	return render.VoidTag("input", map[string]string{"type": kind, "name": key, "value": value, "data-gfw-field": key})
}

func composerActionSVG(icon nativeui.Icon) render.HTML {
	path := ""
	switch icon {
	case nativeui.IconAdd:
		path = "M12 5v14M5 12h14"
	case nativeui.IconFile:
		path = "M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48"
	case nativeui.IconAudio:
		path = "M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3zM19 10v2a7 7 0 0 1-14 0v-2M12 19v3M8 22h8"
	case nativeui.IconPhoto:
		path = "M4 3h16v18H4zM4 16l5-5 4 4 3-3 4 4M16 7h.01"
	case nativeui.IconCompose:
		path = "M13 5H5v14h14v-8M15 5l4-4 4 4-11 11-5 1 1-5 7-7"
	case nativeui.IconInfo:
		path = "M12 11v6M12 7v.01M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0"
	case nativeui.IconShare:
		path = "M12 16V2M7 7l5-5 5 5M5 12v9h14v-9"
	case nativeui.IconNotes:
		path = "M5 3h14v18H5zM8 8h8M8 12h8M8 16h5"
	case nativeui.IconSettings:
		path = "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 2v3m0 14v3M2 12h3m14 0h3"
	case nativeui.IconRefresh:
		path = "M21 12a9 9 0 1 1-2.64-6.36M21 3v6h-6"
	case nativeui.IconDevice:
		path = "M8 2h8a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1M10 18h4"
	case nativeui.IconBuild:
		path = "M3 7l9-4 9 4-9 4zM3 7v10l9 4 9-4V7M12 11v10"
	default:
		return ""
	}
	return render.Tag("svg", map[string]string{
		"viewBox": "0 0 24 24", "width": "18", "height": "18",
		"fill": "none", "stroke": "currentColor", "stroke-width": "1.8",
		"stroke-linecap": "round", "stroke-linejoin": "round",
		"aria-hidden": "true", "focusable": "false",
		"data-gfw-composer-icon": string(icon),
	}, render.Tag("path", map[string]string{"d": path}))
}

func composerSendArrowSVG() render.HTML {
	return render.Tag("svg", map[string]string{
		"viewBox": "0 0 24 24", "width": "16", "height": "16",
		"fill": "none", "stroke": "currentColor", "stroke-width": "2.4",
		"stroke-linecap": "round", "stroke-linejoin": "round",
		"aria-hidden": "true", "focusable": "false",
	}, render.Tag("path", map[string]string{"d": "M12 19V5M6 11l6-6 6 6"}))
}

func composerActionButton(route string, composerDisabled bool, act nativeui.ComposerAction) render.HTML {
	isClientAction := act.Dictate != nil || act.ActivateTrigger != "" || len(act.Menu) > 0
	attrs := map[string]string{
		"type":                         "submit",
		"class":                        "gfw-composer-action",
		"value":                        act.ID,
		"aria-label":                   act.Label,
		"title":                        act.Label,
		"data-gfw-composer-action-btn": act.ID,
	}
	if isClientAction {
		attrs["type"] = "button"
	} else {
		endpoint := ActionPath + "?" + url.Values{"route": {route}, "action": {act.ID}}.Encode()
		attrs["formaction"] = endpoint
		attrs["formnovalidate"] = ""
	}
	if composerDisabled || act.Disabled {
		attrs["disabled"] = ""
	}
	content := composerActionSVG(act.Icon)
	if content == "" {
		content = render.Text(act.Label)
	}
	return render.Tag("button", attrs, content)
}

func composerDraftHidden(composer *nativeui.Composer) render.HTML {
	if composer == nil || composer.DraftKey == "" {
		return render.Raw("")
	}
	return hidden(nativeui.ComposerDraftValueKey, composer.DraftKey)
}

func composerMarkup(ctx context.Context, screen nativeui.Screen, slotted map[string]bool) render.HTML {
	composer := screen.Composer
	if composer == nil {
		return ""
	}
	valueKey := composer.ValueKey
	if valueKey == "" {
		valueKey = "body"
	}
	sendLabel := strings.TrimSpace(composer.SendLabel)
	if sendLabel == "" {
		sendLabel = "Send"
	}
	maxLength := composer.MaxLength
	if maxLength <= 0 {
		maxLength = nativeui.DefaultComposerMaxLength
	}
	ariaLabel := composer.Placeholder
	if ariaLabel == "" {
		ariaLabel = "Message"
	}
	usesCard := composer.Multiline || composer.Header != nil || len(composer.LeadingActions) > 0 || len(composer.TrailingActions) > 0
	endpoint := ActionPath + "?" + url.Values{"route": {screen.Route}, "action": {composer.Action}}.Encode()
	formClass := "gfw-composer"
	if usesCard {
		formClass = "gfw-composer gfw-composer--card"
	}
	formAttrs := map[string]string{
		"class":                    formClass,
		"method":                   "post",
		"action":                   endpoint,
		"data-gfw-composer":        "",
		"data-gfw-composer-action": composer.Action,
		"data-gfw-composer-key":    valueKey,
	}
	if composer.AutoScroll {
		formAttrs["data-gfw-composer-autoscroll"] = "true"
	}
	if composer.Multiline {
		formAttrs["data-gfw-composer-multiline"] = "true"
	}
	if len(composer.Triggers) > 0 {
		formAttrs["data-gfw-composer-triggers"] = "true"
	}
	children := []render.HTML{}
	if token := middleware.TokenFromContext(ctx); token != "" {
		children = append(children, hidden("_csrf", middleware.MaskCSRFToken(token)))
	}
	editing, editID := "", ""
	if composer.Edit != nil {
		editing = composer.Edit.Text()
		editID = composer.Edit.ID
	}
	children = append(children, hidden(nativeui.ComposerEditValueKey, editID), hidden(nativeui.ComposerDraftValueKey, composer.DraftKey))
	if !usesCard {
		inputAttrs := map[string]string{
			"type":                    "text",
			"class":                   "gfw-composer-input",
			"name":                    valueKey,
			"placeholder":             composer.Placeholder,
			"aria-label":              ariaLabel,
			"autocomplete":            "off",
			"maxlength":               strconv.Itoa(maxLength),
			"data-gfw-composer-input": "",
		}
		if editing != "" {
			inputAttrs["value"] = strings.ReplaceAll(editing, "\n", " ")
		}
		buttonAttrs := map[string]string{
			"type":                   "submit",
			"class":                  "gfw-composer-send",
			"value":                  composer.Action,
			"aria-label":             sendLabel,
			"data-gfw-composer-send": "",
		}
		if composer.Disabled {
			inputAttrs["disabled"] = ""
			buttonAttrs["disabled"] = ""
		}
		children = append(children,
			render.VoidTag("input", inputAttrs),
			render.Tag("button", buttonAttrs, render.Text(sendLabel)),
		)
		return render.Tag("form", formAttrs, children...)
	}

	var inputNode render.HTML
	if composer.Multiline {
		taAttrs := map[string]string{
			"class":                   "gfw-composer-input gfw-composer-textarea",
			"rows":                    "1",
			"name":                    valueKey,
			"placeholder":             composer.Placeholder,
			"aria-label":              ariaLabel,
			"autocomplete":            "off",
			"maxlength":               strconv.Itoa(maxLength),
			"data-gfw-composer-input": "",
		}
		if composer.Disabled {
			taAttrs["disabled"] = ""
		}
		inputNode = render.Tag("textarea", taAttrs, render.Text(editing))
	} else {
		inAttrs := map[string]string{
			"type":                    "text",
			"class":                   "gfw-composer-input",
			"name":                    valueKey,
			"placeholder":             composer.Placeholder,
			"aria-label":              ariaLabel,
			"autocomplete":            "off",
			"maxlength":               strconv.Itoa(maxLength),
			"data-gfw-composer-input": "",
		}
		if composer.Disabled {
			inAttrs["disabled"] = ""
		}
		if editing != "" {
			inAttrs["value"] = strings.ReplaceAll(editing, "\n", " ")
		}
		inputNode = render.VoidTag("input", inAttrs)
	}

	leadingBtns := make([]render.HTML, 0, len(composer.LeadingActions))
	for _, act := range composer.LeadingActions {
		leadingBtns = append(leadingBtns, composerActionButton(screen.Route, composer.Disabled, act))
	}
	trailingBtns := make([]render.HTML, 0, len(composer.TrailingActions)+1)
	for _, act := range composer.TrailingActions {
		trailingBtns = append(trailingBtns, composerActionButton(screen.Route, composer.Disabled, act))
	}
	sendAttrs := map[string]string{
		"type":                   "submit",
		"class":                  "gfw-composer-send gfw-composer-send--circle",
		"value":                  composer.Action,
		"aria-label":             sendLabel,
		"title":                  sendLabel,
		"data-gfw-composer-send": "",
	}
	if composer.Disabled {
		sendAttrs["disabled"] = ""
	}
	trailingBtns = append(trailingBtns, render.Tag("button", sendAttrs, composerSendArrowSVG()))

	railChildren := make([]render.HTML, 0, 2)
	if len(leadingBtns) > 0 {
		railChildren = append(railChildren, render.Tag("div", map[string]string{"class": "gfw-composer-leading", "data-gfw-composer-leading": ""}, leadingBtns...))
	}
	railChildren = append(railChildren, render.Tag("div", map[string]string{"class": "gfw-composer-trailing", "data-gfw-composer-trailing": ""}, trailingBtns...))
	rail := render.Tag("div", map[string]string{"class": "gfw-composer-rail", "data-gfw-composer-rail": ""}, railChildren...)

	cardChildren := make([]render.HTML, 0, 4)
	if composer.Header != nil {
		comps := make(map[string]extension.Component, len(screen.Components))
		for _, c := range screen.Components {
			comps[c.ID] = c
		}
		local := nativeui.NewLocalStore()
		local.Sync(composer.Header)
		headerAttrs := map[string]string{
			"class":                    "gfw-composer-header",
			"data-gfw-composer-header": "",
		}
		if composer.Disabled {
			headerAttrs["data-gfw-disabled"] = "true"
		}
		cardChildren = append(cardChildren, render.Tag("div", headerAttrs, renderViewNode(*local.Resolve(composer.Header), comps, slotted)))
	}
	cardChildren = append(cardChildren, inputNode)
	if !composer.Multiline {
		// Place a non-tabbable, aria-hidden default submit button ahead of the
		// accessory rail so single-line HTML implicit submission (Return) always
		// runs Send instead of the first leading or trailing accessory button,
		// without changing visual layout or keyboard Tab order.
		defaultSendAttrs := map[string]string{
			"type":                             "submit",
			"class":                            "gfw-composer-default-submit",
			"value":                            composer.Action,
			"tabindex":                         "-1",
			"aria-hidden":                      "true",
			"data-gfw-composer-default-submit": "",
		}
		if composer.Disabled {
			defaultSendAttrs["disabled"] = ""
		}
		cardChildren = append(cardChildren, render.Tag("button", defaultSendAttrs))
	}
	cardChildren = append(cardChildren, rail)
	card := render.Tag("div", map[string]string{"class": "gfw-composer-card"}, cardChildren...)
	children = append(children, card)
	return render.Tag("form", formAttrs, children...)
}
