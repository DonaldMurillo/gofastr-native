package nativeui

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateComposerEdit(composer *Composer) error {
	edit := composer.Edit
	if edit == nil {
		return nil
	}
	if strings.TrimSpace(edit.ID) == "" || !uitext.Plain(edit.ID, 128) {
		return errors.New("nativeui: composer edit requires a plain id of at most 128 bytes")
	}
	if len(edit.Content) > MaxComposerEditParts {
		return fmt.Errorf("nativeui: composer edit allows at most %d parts", MaxComposerEditParts)
	}
	for _, part := range edit.Content {
		if part.Text == "" || !uitext.Multiline(part.Text, 4*MaxComposerLength) {
			return errors.New("nativeui: invalid composer edit text")
		}
		if part.TokenLabel != "" && (strings.TrimSpace(part.TokenLabel) == "" || !uitext.Plain(part.TokenLabel, 96)) {
			return errors.New("nativeui: invalid composer edit tokenLabel")
		}
		if part.Tint != "" && !validHexColorRGB(part.Tint) {
			return fmt.Errorf("nativeui: invalid composer edit tint %q", part.Tint)
		}
	}
	if utf8.RuneCountInString(edit.Text()) > composer.MaxLength {
		return fmt.Errorf("nativeui: composer edit exceeds maxLength %d", composer.MaxLength)
	}
	return nil
}

func cloneComposerActions(in []ComposerAction) []ComposerAction {
	if len(in) == 0 {
		return nil
	}
	out := make([]ComposerAction, len(in))
	for i, act := range in {
		if act.Dictate != nil {
			d := *act.Dictate
			if d.Policy == "" {
				d.Policy = speech.PreferOnDevice
			}
			act.Dictate = &d
		}
		if len(act.Menu) > 0 {
			menu := make([]ComposerMenuItem, len(act.Menu))
			for j, item := range act.Menu {
				item.Values = maps.Clone(item.Values)
				menu[j] = item
			}
			act.Menu = menu
		}
		out[i] = act
	}
	return out
}

func validComposerTriggerPrefix(prefix string) bool {
	if len(prefix) < 1 || len(prefix) > 2 {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		if prefix[i] < 0x21 || prefix[i] > 0x7e {
			return false
		}
	}
	return true
}

func validateComposerTriggerAction(kind, action string, screen Screen, composer *Composer, actions map[string]Handle) error {
	if !behavior.SafeToken(action) || actions[action] == nil {
		return fmt.Errorf("nativeui: composer trigger %s %q requires a declared route action", kind, action)
	}
	if action == composer.Action {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the composer send action", kind, action)
	}
	if screen.List != nil && action == screen.List.ReorderAction {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the list reorder action", kind, action)
	}
	if screen.FileDropAction != "" && action == screen.FileDropAction {
		return fmt.Errorf("nativeui: composer trigger %s %q cannot be the file drop action", kind, action)
	}
	return nil
}

func validateComposerTriggers(screen Screen, composer *Composer, actions map[string]Handle) error {
	if len(composer.Triggers) > MaxComposerTriggers {
		return fmt.Errorf("nativeui: composer triggers allows at most %d triggers", MaxComposerTriggers)
	}
	seenPrefixes := make(map[string]bool, len(composer.Triggers))
	totalItems := 0
	for _, trig := range composer.Triggers {
		if !validComposerTriggerPrefix(trig.Prefix) {
			return fmt.Errorf("nativeui: invalid composer trigger prefix %q", trig.Prefix)
		}
		if seenPrefixes[trig.Prefix] {
			return fmt.Errorf("nativeui: duplicate composer trigger prefix %q", trig.Prefix)
		}
		seenPrefixes[trig.Prefix] = true
		if trig.Label != "" && !uitext.Plain(trig.Label, 64) {
			return fmt.Errorf("nativeui: invalid composer trigger label for %q", trig.Prefix)
		}
		switch trig.Presentation {
		case "", "popover", "sheet", "action":
		default:
			return fmt.Errorf("nativeui: unsupported composer trigger presentation %q for %q", trig.Presentation, trig.Prefix)
		}
		if trig.Presentation == "action" && trig.Action == "" {
			return fmt.Errorf("nativeui: composer trigger %q with action presentation requires action", trig.Prefix)
		}
		if trig.Action != "" {
			if err := validateComposerTriggerAction("action", trig.Action, screen, composer, actions); err != nil {
				return err
			}
		}
		if trig.QueryAction != "" {
			if err := validateComposerTriggerAction("queryAction", trig.QueryAction, screen, composer, actions); err != nil {
				return err
			}
		}
		if len(trig.Items) > MaxComposerTriggerItems {
			return fmt.Errorf("nativeui: composer trigger %q allows at most %d items", trig.Prefix, MaxComposerTriggerItems)
		}
		totalItems += len(trig.Items)
		if totalItems > MaxComposerTotalTriggerItems {
			return fmt.Errorf("nativeui: composer triggers allow at most %d total items", MaxComposerTotalTriggerItems)
		}
		seenItems := make(map[string]bool, len(trig.Items))
		for _, item := range trig.Items {
			if !behavior.SafeToken(item.ID) || seenItems[item.ID] {
				return fmt.Errorf("nativeui: invalid or duplicate composer trigger item id %q on %q", item.ID, trig.Prefix)
			}
			seenItems[item.ID] = true
			if strings.TrimSpace(item.Label) == "" || !uitext.Plain(item.Label, 128) {
				return fmt.Errorf("nativeui: invalid composer trigger item label for %q", item.ID)
			}
			if item.Subtitle != "" && !uitext.Plain(item.Subtitle, 160) {
				return fmt.Errorf("nativeui: invalid composer trigger item subtitle for %q", item.ID)
			}
			if item.Badge != "" && !uitext.Plain(item.Badge, 32) {
				return fmt.Errorf("nativeui: invalid composer trigger item badge for %q", item.ID)
			}
			if item.Icon != "" && knownIcon(item.Icon) == "" {
				return fmt.Errorf("nativeui: unsupported icon %q on composer trigger item %q", item.Icon, item.ID)
			}
			if item.Tint != "" && !validHexColorRGB(item.Tint) {
				return fmt.Errorf("nativeui: invalid tint %q on composer trigger item %q", item.Tint, item.ID)
			}
			if item.Keywords != "" && !uitext.Plain(item.Keywords, 160) {
				return fmt.Errorf("nativeui: invalid composer trigger item keywords for %q", item.ID)
			}
			if item.InsertText != "" && !uitext.Multiline(item.InsertText, 512) {
				return fmt.Errorf("nativeui: invalid composer trigger item insertText for %q", item.ID)
			}
			if item.TokenLabel != "" && (strings.TrimSpace(item.TokenLabel) == "" || !uitext.Plain(item.TokenLabel, 96)) {
				return fmt.Errorf("nativeui: invalid composer trigger item tokenLabel for %q", item.ID)
			}
			if item.Action != "" {
				if err := validateComposerTriggerAction("item action", item.Action, screen, composer, actions); err != nil {
					return err
				}
			}
			if len(item.Values) > 0 {
				if err := validateActionValues(item.Values); err != nil {
					return fmt.Errorf("nativeui: invalid composer trigger item values for %q: %w", item.ID, err)
				}
				for k, v := range item.Values {
					if k == "row" || k == "_csrf" || k == "_gfw_selection" || !utf8.ValidString(v) {
						return fmt.Errorf("nativeui: invalid composer trigger item value %q for %q", k, item.ID)
					}
				}
			}
		}
	}
	return nil
}
