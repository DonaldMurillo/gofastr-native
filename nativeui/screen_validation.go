package nativeui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateScreen(screen Screen, actions map[string]Handle) error {
	if err := validateScreenMedia(screen); err != nil {
		return err
	}
	if err := validateScreenContent(screen, actions); err != nil {
		return err
	}
	viewNodeCount := 0
	var compIDs map[string]bool
	if screen.View != nil || (screen.Composer != nil && screen.Composer.Header != nil) {
		compIDs = make(map[string]bool, len(screen.Components))
		for _, comp := range screen.Components {
			compIDs[comp.ID] = true
		}
	}
	if screen.View != nil {
		if err := validateViewTreeWithCount(*screen.View, actions, compIDs, &viewNodeCount); err != nil {
			return definitionPart("view", err)
		}
	}
	if err := validateScreenPreview(screen); err != nil {
		return err
	}

	if err := validateContentKind(screen); err != nil {
		return err
	}
	if err := validateScreenActions(screen, actions); err != nil {
		return err
	}
	if err := validateScrollTo(screen.ScrollTo); err != nil {
		return definitionPart("scroll-to", err)
	}
	if err := validateLoadEarlier(screen, actions); err != nil {
		return definitionPart("load-earlier", err)
	}
	if err := validateLiveActivity(screen.LiveActivity); err != nil {
		return definitionPart("live-activity", err)
	}
	if err := validateScreenLocalization(screen.Localization); err != nil {
		return definitionPart("localization", err)
	}
	if screen.Composer != nil {
		if err := validateComposerConfig(screen, actions); err != nil {
			return err
		}
		if err := validateComposerActions(screen, actions); err != nil {
			return err
		}
		return validateComposerHeader(screen, actions, compIDs, &viewNodeCount)
	}
	return nil
}

func validateScreenContent(screen Screen, actions map[string]Handle) error {
	if screen.List != nil {
		if err := validateScreenList(screen, actions); err != nil {
			return err
		}
	}
	if screen.Table != nil {
		if err := validateTable(*screen.Table); err != nil {
			return definitionPart("table", err)
		}
	}
	if screen.Form != nil {
		if err := validateScreenForm(screen.Form); err != nil {
			return err
		}
	}
	if screen.RichText != nil {
		if err := screen.RichText.validate(); err != nil {
			return definitionPart("rich-text", err)
		}
	}
	if screen.Theme != nil {
		if err := validateScreenTheme(*screen.Theme); err != nil {
			return definitionPart("theme", err)
		}
	}
	return nil
}

func validateLiveActivity(la *LiveActivity) error {
	if la == nil {
		return nil
	}
	if !uitext.Token(la.ID, 64) {
		return errors.New("nativeui: invalid liveActivity id")
	}
	if strings.TrimSpace(la.Title) == "" || !uitext.Plain(la.Title, 120) {
		return errors.New("nativeui: invalid liveActivity title")
	}
	if !uitext.Plain(la.Subtitle, 120) || !uitext.Plain(la.Body, 240) || !uitext.Plain(la.Badge, 12) || !uitext.Plain(la.LeadingText, 4) {
		return errors.New("nativeui: invalid liveActivity text field")
	}
	if err := validateLiveActivityTokens(la); err != nil {
		return err
	}
	if la.Route != "" && !uitext.LocalRoute(la.Route) {
		return errors.New("nativeui: invalid liveActivity route")
	}
	if la.AlertRevision != "" && !uitext.Token(la.AlertRevision, 64) {
		return errors.New("nativeui: invalid liveActivity alertRevision")
	}
	if err := validateLiveActivityActions(la.Actions); err != nil {
		return err
	}
	return validateLiveActivitySize(la)
}

const maxLiveActivityPayloadBytes = 3072

func validateLiveActivitySize(la *LiveActivity) error {
	encoded, err := json.Marshal(la)
	if err != nil {
		return errors.New("nativeui: liveActivity could not be encoded")
	}
	if len(encoded)+bytes.Count(encoded, []byte("/")) > maxLiveActivityPayloadBytes {
		return errors.New("nativeui: liveActivity payload exceeds 4 KB ActivityKit budget")
	}
	return nil
}

func validateLiveActivityActions(actions []LiveActivityAction) error {
	if len(actions) > 2 {
		return errors.New("nativeui: liveActivity allows at most 2 actions")
	}
	seenActions := map[string]bool{}
	for _, action := range actions {
		if !uitext.Token(action.ID, 64) || seenActions[action.ID] {
			return errors.New("nativeui: invalid or duplicate liveActivity action id")
		}
		if strings.TrimSpace(action.Label) == "" || !uitext.Plain(action.Label, 32) {
			return errors.New("nativeui: invalid liveActivity action label")
		}
		if action.Icon != "" && !validLiveActivityIcon(action.Icon) {
			return fmt.Errorf("nativeui: invalid liveActivity action icon %q", action.Icon)
		}
		if !uitext.LocalRoute(action.Route) {
			return errors.New("nativeui: invalid liveActivity action route")
		}
		if action.Style != "" && action.Style != "primary" && action.Style != "destructive" {
			return errors.New("nativeui: invalid liveActivity action style")
		}
		seenActions[action.ID] = true
	}
	return nil
}

func validateLiveActivityTokens(la *LiveActivity) error {
	for _, hex := range []string{la.LeadingTintHex, la.AccentHex} {
		if hex != "" && !validHexColor(hex) {
			return fmt.Errorf("nativeui: invalid liveActivity color %q", hex)
		}
	}
	if la.LeadingIcon != "" && !validLiveActivityIcon(la.LeadingIcon) {
		return fmt.Errorf("nativeui: invalid liveActivity leadingIcon %q", la.LeadingIcon)
	}
	if la.TrailingIcon != "" && !validLiveActivityIcon(la.TrailingIcon) {
		return fmt.Errorf("nativeui: invalid liveActivity trailingIcon %q", la.TrailingIcon)
	}
	return nil
}

func validLiveActivityIcon(icon string) bool {
	switch icon {
	case "add", "app", "bars", "bell", "call", "chat", "check", "clock", "dot", "message", "pause", "person", "play", "sparkle", "stop":
		return true
	default:
		return false
	}
}

func validateScreenLocalization(loc *ScreenLocalization) error {
	if loc == nil {
		return nil
	}
	if loc.Locale != "" && !validLocaleTag(loc.Locale) {
		return errors.New("nativeui: invalid localization locale")
	}
	if loc.Direction != "" && loc.Direction != "ltr" && loc.Direction != "rtl" {
		return errors.New("nativeui: invalid localization direction")
	}
	if len(loc.Strings) > 64 {
		return errors.New("nativeui: too many localization strings")
	}
	for k, v := range loc.Strings {
		if k == "" || !validLocalizationKey(k) {
			return fmt.Errorf("nativeui: invalid localization key %q", k)
		}
		if !uitext.Plain(v, 240) {
			return fmt.Errorf("nativeui: invalid localization value for %q", k)
		}
	}
	return nil
}

func validLocaleTag(tag string) bool {
	if len(tag) == 0 || len(tag) > 35 {
		return false
	}
	if !(tag[0] >= 'a' && tag[0] <= 'z' || tag[0] >= 'A' && tag[0] <= 'Z') {
		return false
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validLocalizationKey(key string) bool {
	if len(key) == 0 || len(key) > 64 {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func validateComposerHeader(screen Screen, actions map[string]Handle, compIDs map[string]bool, viewNodeCount *int) error {
	composer := screen.Composer
	if composer.Header != nil {
		if err := validateViewTreeWithCount(*composer.Header, actions, compIDs, viewNodeCount); err != nil {
			return definitionPart("composer", fmt.Errorf("nativeui: invalid composer header: %w", err))
		}
		if viewReferencesAction(*composer.Header, composer.Action) {
			return definitionPart("composer", errors.New("nativeui: composer header action cannot be the composer send action"))
		}
		if screen.List != nil && screen.List.ReorderAction != "" && viewReferencesAction(*composer.Header, screen.List.ReorderAction) {
			return definitionPart("composer", errors.New("nativeui: composer header action cannot be the list reorder action"))
		}
		if screen.FileDropAction != "" && viewReferencesAction(*composer.Header, screen.FileDropAction) {
			return definitionPart("composer", errors.New("nativeui: composer header action cannot be the file drop action"))
		}
	}
	return nil
}

func validateScreenMedia(screen Screen) error {
	if (screen.List != nil || screen.Table != nil) && len(screen.Attachments) != 0 {
		return definitionPart("attachments", errors.New("nativeui: file attachments require form or text content"))
	}
	if err := validateAttachments(screen.Attachments); err != nil {
		return definitionPart("attachments", err)
	}
	if (screen.List != nil || screen.Table != nil) && len(screen.Images) != 0 {
		return definitionPart("images", errors.New("nativeui: image previews require form or text content"))
	}
	if err := validateImages(screen.Images); err != nil {
		return definitionPart("images", err)
	}
	return nil
}

func validateScreenList(screen Screen, actions map[string]Handle) error {
	if err := validateList(*screen.List, actions); err != nil {
		return definitionPart("list", err)
	}
	if screen.List.ReorderAction != "" {
		for _, key := range []string{"row", "moveBefore", "moveAfter"} {
			if _, exists := screen.Values[key]; exists {
				return definitionPart("list", errors.New("nativeui: reserved list reorder value"))
			}
		}
	}
	return nil
}

func validateScreenForm(form *Form) error {
	if form.Style != "" && form.Style != "document" {
		return definitionPart("form", errors.New("nativeui: unsupported form style"))
	}
	keys := make(map[string]bool)
	if err := validateFields(form.Fields, keys, true); err != nil {
		return definitionPart("form", err)
	}
	if len(keys) == 0 {
		return definitionPart("form", errors.New("nativeui: empty form"))
	}
	return nil
}

func validateScreenPreview(screen Screen) error {
	if screen.FilePreview != nil {
		if err := validateFilePreview(*screen.FilePreview); err != nil {
			return definitionPart("file-preview", err)
		}
	}
	if progress := screen.Progress; progress != nil {
		if strings.TrimSpace(progress.Label) == "" || !uitext.Plain(progress.Label, 256) || progress.Max <= 0 || progress.Value < 0 || progress.Value > progress.Max {
			return definitionPart("progress", errors.New("nativeui: progress needs a plain label and a value between zero and a positive maximum"))
		}
	}
	if screen.Video != nil {
		if err := validateVideo(*screen.Video); err != nil {
			return definitionPart("video", err)
		}
	}
	return nil
}

func validateScreenActions(screen Screen, actions map[string]Handle) error {
	seen := make(map[string]bool)
	var shortcuts map[string]string
	for _, action := range screen.Actions {
		if err := validateScreenAction(screen, actions, action, seen); err != nil {
			return err
		}
		if action.Shortcut != "" {
			if err := validateShortcut(action.Shortcut); err != nil {
				return definitionPart("actions", fmt.Errorf("nativeui: action %q: %w", action.ID, err))
			}
			if id, exists := shortcuts[action.Shortcut]; exists {
				return definitionPart("actions", fmt.Errorf("nativeui: actions %q and %q both use shortcut %q", id, action.ID, action.Shortcut))
			}
			if shortcuts == nil {
				shortcuts = make(map[string]string)
			}
			shortcuts[action.Shortcut] = action.ID
		}
		seen[action.ID] = true
	}
	if screen.FileDropAction != "" && !seen[screen.FileDropAction] {
		return definitionPart("file-drop", errors.New("nativeui: file drop requires a declared screen action"))
	}
	if err := validateAppMenu(screen.AppMenu, seen); err != nil {
		return definitionPart("app-menu", err)
	}
	if err := validateNotificationAreaMenu(screen.NotificationAreaMenu, seen); err != nil {
		return definitionPart("notification-area-menu", err)
	}
	return nil
}

func validateScreenAction(screen Screen, actions map[string]Handle, action Action, seen map[string]bool) error {
	if !behavior.SafeToken(action.ID) || action.Label == "" || seen[action.ID] {
		return definitionPart("actions", errors.New("nativeui: undeclared or duplicate screen action"))
	}
	if action.WindowRoute != "" {
		if actions[action.ID] != nil || action.Commit || action.ID == screen.FileDropAction {
			return definitionPart("actions", errors.New("nativeui: a window action cannot run a handler, commit or accept file drops"))
		}
	} else if actions[action.ID] == nil {
		return definitionPart("actions", errors.New("nativeui: undeclared or duplicate screen action"))
	}
	if screen.List != nil && action.ID == screen.List.ReorderAction {
		return definitionPart("actions", errors.New("nativeui: list reorder action cannot be a screen action"))
	}
	if action.Icon != "" && knownIcon(action.Icon) == "" {
		return definitionPart("actions", errors.New("nativeui: unsupported action icon"))
	}
	if action.ID == screen.FileDropAction && action.Commit {
		return definitionPart("file-drop", errors.New("nativeui: file drop action cannot commit"))
	}
	return nil
}

func validateContentKind(screen Screen) error {
	content := 0
	for _, present := range []bool{
		screen.List != nil, screen.Table != nil, screen.Form != nil,
		screen.Text != "", screen.RichText != nil, screen.View != nil, screen.FilePreview != nil,
	} {
		if present {
			content++
		}
	}
	if content == 0 && (len(screen.Components) != 0 || screen.Progress != nil || screen.Video != nil) {
		content++
	}
	if content != 1 || screen.Title == "" {
		return errors.New("nativeui: screen requires a title and one content kind")
	}
	return nil
}
