package nativeui

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateScreen(screen Screen, actions map[string]Handle) error {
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
	content := 0
	if screen.List != nil {
		content++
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
	}
	if screen.Table != nil {
		content++
		if err := validateTable(*screen.Table); err != nil {
			return definitionPart("table", err)
		}
	}
	if screen.Form != nil {
		content++
		if screen.Form.Style != "" && screen.Form.Style != "document" {
			return definitionPart("form", errors.New("nativeui: unsupported form style"))
		}
		keys := make(map[string]bool)
		if err := validateFields(screen.Form.Fields, keys, true); err != nil {
			return definitionPart("form", err)
		}
		if len(keys) == 0 {
			return definitionPart("form", errors.New("nativeui: empty form"))
		}
	}
	if screen.Text != "" {
		content++
	}
	if screen.RichText != nil {
		content++
		if err := screen.RichText.validate(); err != nil {
			return definitionPart("rich-text", err)
		}
	}
	if screen.Theme != nil {
		if err := validateScreenTheme(*screen.Theme); err != nil {
			return definitionPart("theme", err)
		}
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
		content++
		if err := validateViewTreeWithCount(*screen.View, actions, compIDs, &viewNodeCount); err != nil {
			return definitionPart("view", err)
		}
	}
	if screen.FilePreview != nil {
		content++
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
	if content == 0 && (len(screen.Components) != 0 || screen.Progress != nil || screen.Video != nil) {
		content++
	}
	if content != 1 || screen.Title == "" {
		return errors.New("nativeui: screen requires a title and one content kind")
	}
	seen := make(map[string]bool)
	var shortcuts map[string]string
	for _, action := range screen.Actions {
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
	if err := validateScrollTo(screen.ScrollTo); err != nil {
		return definitionPart("scroll-to", err)
	}
	if err := validateLoadEarlier(screen, actions); err != nil {
		return definitionPart("load-earlier", err)
	}
	if composer := screen.Composer; composer != nil {
		if !behavior.SafeToken(composer.Action) || actions[composer.Action] == nil {
			return definitionPart("composer", errors.New("nativeui: composer requires a declared route action"))
		}
		if !behavior.SafeToken(composer.ValueKey) || composer.ValueKey == "row" || composer.ValueKey == "_csrf" || composer.ValueKey == "_gfw_selection" || composer.ValueKey == ComposerEditValueKey {
			return definitionPart("composer", errors.New("nativeui: invalid composer value key"))
		}
		if strings.TrimSpace(composer.SendLabel) == "" || !uitext.Plain(composer.SendLabel, 64) {
			return definitionPart("composer", errors.New("nativeui: invalid composer send label"))
		}
		if composer.Placeholder != "" && !uitext.Plain(composer.Placeholder, 256) {
			return definitionPart("composer", errors.New("nativeui: invalid composer placeholder"))
		}
		if composer.MaxLength < 0 || composer.MaxLength > MaxComposerLength {
			return definitionPart("composer", fmt.Errorf("nativeui: composer maxLength must be 0..%d", MaxComposerLength))
		}
		if screen.List != nil && composer.Action == screen.List.ReorderAction {
			return definitionPart("composer", errors.New("nativeui: composer action cannot be the list reorder action"))
		}
		if screen.FileDropAction != "" && composer.Action == screen.FileDropAction {
			return definitionPart("composer", errors.New("nativeui: composer action cannot be the file drop action"))
		}
		if len(composer.LeadingActions) > MaxComposerActions {
			return definitionPart("composer", fmt.Errorf("nativeui: composer leadingActions allows at most %d actions", MaxComposerActions))
		}
		if len(composer.TrailingActions) > MaxComposerActions {
			return definitionPart("composer", fmt.Errorf("nativeui: composer trailingActions allows at most %d actions", MaxComposerActions))
		}
		if err := validateComposerTriggers(screen, composer, actions); err != nil {
			return definitionPart("composer", err)
		}
		if err := validateComposerEdit(composer); err != nil {
			return definitionPart("composer", err)
		}
		triggerPrefixes := make(map[string]bool, len(composer.Triggers))
		for _, trig := range composer.Triggers {
			triggerPrefixes[trig.Prefix] = true
		}
		composerActionIDs := map[string]bool{composer.Action: true}
		for _, list := range [][]ComposerAction{composer.LeadingActions, composer.TrailingActions} {
			for _, act := range list {
				if !behavior.SafeToken(act.ID) {
					return definitionPart("composer", fmt.Errorf("nativeui: invalid composer action id %q", act.ID))
				}
				if composerActionIDs[act.ID] {
					return definitionPart("composer", fmt.Errorf("nativeui: duplicate composer action %q", act.ID))
				}
				if strings.TrimSpace(act.Label) == "" || !uitext.Plain(act.Label, 64) {
					return definitionPart("composer", fmt.Errorf("nativeui: invalid composer action label for %q", act.ID))
				}
				if act.Icon != "" && knownIcon(act.Icon) == "" {
					return definitionPart("composer", fmt.Errorf("nativeui: unsupported icon %q on composer action %q", act.Icon, act.ID))
				}
				modeCount := 0
				if act.Dictate != nil {
					modeCount++
				}
				if act.ActivateTrigger != "" {
					modeCount++
				}
				if len(act.Menu) > 0 {
					modeCount++
				}
				if modeCount > 1 {
					return definitionPart("composer", fmt.Errorf("nativeui: composer action %q may set at most one of dictate, activateTrigger, or menu", act.ID))
				}
				switch {
				case act.Dictate != nil:
					policy := act.Dictate.Policy
					if policy == "" {
						policy = speech.PreferOnDevice
					}
					if err := (speech.Request{
						Operation: speech.Recognize,
						Policy:    policy,
						Language:  act.Dictate.Language,
					}).Validate(); err != nil {
						return definitionPart("composer", fmt.Errorf("nativeui: invalid composer dictation on %q: %w", act.ID, err))
					}
				case act.ActivateTrigger != "":
					if !triggerPrefixes[act.ActivateTrigger] {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q references unknown trigger %q", act.ID, act.ActivateTrigger))
					}
				case len(act.Menu) > 0:
					if len(act.Menu) > MaxComposerMenuItems {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q menu allows at most %d items", act.ID, MaxComposerMenuItems))
					}
					seenMenu := make(map[string]bool, len(act.Menu))
					for _, item := range act.Menu {
						if !behavior.SafeToken(item.ID) || seenMenu[item.ID] {
							return definitionPart("composer", fmt.Errorf("nativeui: invalid or duplicate composer menu item id %q on %q", item.ID, act.ID))
						}
						seenMenu[item.ID] = true
						if strings.TrimSpace(item.Label) == "" || !uitext.Plain(item.Label, 64) {
							return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item label for %q", item.ID))
						}
						if item.Icon != "" && knownIcon(item.Icon) == "" {
							return definitionPart("composer", fmt.Errorf("nativeui: unsupported icon %q on composer menu item %q", item.Icon, item.ID))
						}
						hasAction := item.Action != ""
						hasTrigger := item.ActivateTrigger != ""
						if hasAction == hasTrigger {
							return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q must set either action or activateTrigger", item.ID))
						}
						if hasAction {
							if err := validateComposerTriggerAction("menu item action", item.Action, screen, composer, actions); err != nil {
								return definitionPart("composer", err)
							}
							if len(item.Values) > 0 {
								if err := validateActionValues(item.Values); err != nil {
									return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item values for %q: %w", item.ID, err))
								}
								for k, v := range item.Values {
									if k == "row" || k == "_csrf" || k == "_gfw_selection" || !utf8.ValidString(v) {
										return definitionPart("composer", fmt.Errorf("nativeui: invalid composer menu item value %q for %q", k, item.ID))
									}
								}
							}
						} else {
							if !triggerPrefixes[item.ActivateTrigger] {
								return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q references unknown trigger %q", item.ID, item.ActivateTrigger))
							}
							if len(item.Values) > 0 {
								return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q with activateTrigger cannot set values", item.ID))
							}
						}
					}
				default:
					if actions[act.ID] == nil {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q requires a declared route action", act.ID))
					}
					if screen.List != nil && act.ID == screen.List.ReorderAction {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q cannot be the list reorder action", act.ID))
					}
					if screen.FileDropAction != "" && act.ID == screen.FileDropAction {
						return definitionPart("composer", fmt.Errorf("nativeui: composer action %q cannot be the file drop action", act.ID))
					}
				}
				composerActionIDs[act.ID] = true
			}
		}
		if composer.Header != nil {
			if err := validateViewTreeWithCount(*composer.Header, actions, compIDs, &viewNodeCount); err != nil {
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
	}
	return nil
}
