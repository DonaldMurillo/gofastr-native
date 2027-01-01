package nativeui

import (
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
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

func (c *Composer) imagePasteFor(contract Contract) *ComposerImagePaste {
	if c.ImagePaste == nil || c.Disabled || c.Edit != nil || contract.Renderer != "uikit" ||
		contract.OperationSupport(CapabilityClipboard, sharing.ClipboardReadFiles) != SupportAvailable {
		return nil
	}
	paste := *c.ImagePaste
	paste.Values = maps.Clone(paste.Values)
	return &paste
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

func validateComposerRouteAction(kind, action string, screen Screen, actions map[string]Handle) error {
	if !behavior.SafeToken(action) || actions[action] == nil {
		return fmt.Errorf("nativeui: composer %s %q requires a declared route action", kind, action)
	}
	if action == screen.Composer.Action {
		return fmt.Errorf("nativeui: composer %s %q cannot be the composer send action", kind, action)
	}
	if screen.List != nil && action == screen.List.ReorderAction {
		return fmt.Errorf("nativeui: composer %s %q cannot be the list reorder action", kind, action)
	}
	if screen.FileDropAction != "" && action == screen.FileDropAction {
		return fmt.Errorf("nativeui: composer %s %q cannot be the file drop action", kind, action)
	}
	return nil
}

func validateComposerValues(kind, id string, values map[string]string) error {
	if err := validateActionValues(values); err != nil {
		return fmt.Errorf("nativeui: invalid composer %s values for %q: %w", kind, id, err)
	}
	for k, v := range values {
		if k == "row" || k == "_csrf" || k == "_gfw_selection" || !utf8.ValidString(v) {
			return fmt.Errorf("nativeui: invalid composer %s value %q for %q", kind, k, id)
		}
	}
	return nil
}

func validateComposerImagePaste(screen Screen, actions map[string]Handle, paste *ComposerImagePaste) error {
	if !screen.Composer.Multiline {
		return errors.New("nativeui: composer image paste requires multiline input")
	}
	if err := validateComposerRouteAction("image paste action", paste.Action, screen, actions); err != nil {
		return err
	}
	for _, action := range screen.Actions {
		if action.ID == paste.Action && action.Commit {
			return errors.New("nativeui: composer image paste requires a non-committing action")
		}
	}
	return validateComposerValues("image paste", paste.Action, paste.Values)
}

func validateComposerTriggers(screen Screen, composer *Composer, actions map[string]Handle) error {
	if len(composer.Triggers) > MaxComposerTriggers {
		return fmt.Errorf("nativeui: composer triggers allows at most %d triggers", MaxComposerTriggers)
	}
	seenPrefixes := make(map[string]bool, len(composer.Triggers))
	totalItems := 0
	for _, trig := range composer.Triggers {
		if err := validateComposerTrigger(screen, actions, trig, seenPrefixes); err != nil {
			return err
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
			if err := validateTriggerItemLabel(item); err != nil {
				return err
			}
			if err := validateTriggerItemAction(screen, actions, item); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateComposerTrigger(screen Screen, actions map[string]Handle, trig ComposerTrigger, seenPrefixes map[string]bool) error {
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
		if err := validateComposerRouteAction("trigger action", trig.Action, screen, actions); err != nil {
			return err
		}
	}
	if trig.QueryAction != "" {
		if err := validateComposerRouteAction("trigger queryAction", trig.QueryAction, screen, actions); err != nil {
			return err
		}
	}
	if len(trig.Items) > MaxComposerTriggerItems {
		return fmt.Errorf("nativeui: composer trigger %q allows at most %d items", trig.Prefix, MaxComposerTriggerItems)
	}
	return nil
}

func validateTriggerItemLabel(item ComposerTriggerItem) error {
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
	return nil
}

func validateTriggerItemAction(screen Screen, actions map[string]Handle, item ComposerTriggerItem) error {
	if item.Action != "" {
		if err := validateComposerRouteAction("trigger item action", item.Action, screen, actions); err != nil {
			return err
		}
	}
	return validateComposerValues("trigger item", item.ID, item.Values)
}

func (screen Screen) composerDraftKey() string {
	if screen.Composer == nil {
		return ""
	}
	return screen.Composer.DraftKey
}

func changedComposer() *ActionError {
	return commandFailure("conflict", "The message destination changed. Reopen this screen before sending.")
}

func (c *Composer) validDraftText(text string) bool {
	return uitext.Multiline(text, 4*MaxComposerLength) && utf8.RuneCountInString(text) <= c.MaxLength
}

func (c *Composer) supportsPersistence(contract Contract) bool {
	return c.PersistDraft && contract.Renderer == "uikit" && contract.OperationSupport(CapabilityDrafts, "composer") == SupportAvailable
}

func validateComposerDraft(screen Screen) error {
	composer := screen.Composer
	if composer.DraftKey != "" && !behavior.SafeToken(composer.DraftKey) {
		return errors.New("nativeui: invalid composer draft key")
	}
	if composer.PersistDraft && (composer.DraftKey == "" || screen.Protection != nil) {
		return errors.New("nativeui: persistent composer drafts require a draft key and an unprotected screen")
	}
	if (composer.InitialText != "" || composer.PersistDraft) && (!composer.Multiline || !composer.validDraftText(composer.InitialText)) {
		return errors.New("nativeui: composer drafts require multiline text within maxLength")
	}
	return nil
}

func validateComposerConfig(screen Screen, actions map[string]Handle) error {
	composer := screen.Composer
	if !behavior.SafeToken(composer.Action) || actions[composer.Action] == nil {
		return definitionPart("composer", errors.New("nativeui: composer requires a declared route action"))
	}
	if !behavior.SafeToken(composer.ValueKey) || composer.ValueKey == "row" || composer.ValueKey == "_csrf" || composer.ValueKey == "_gfw_selection" || composer.ValueKey == ComposerEditValueKey || composer.ValueKey == ComposerDraftValueKey {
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
	if err := validateComposerDraft(screen); err != nil {
		return definitionPart("composer", err)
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
	if composer.ImagePaste != nil {
		if err := validateComposerImagePaste(screen, actions, composer.ImagePaste); err != nil {
			return definitionPart("composer", err)
		}
	}
	if err := validateComposerTriggers(screen, composer, actions); err != nil {
		return definitionPart("composer", err)
	}
	if err := validateComposerEdit(composer); err != nil {
		return definitionPart("composer", err)
	}
	return nil
}

func validateComposerActions(screen Screen, actions map[string]Handle) error {
	composer := screen.Composer
	triggerPrefixes := make(map[string]bool, len(composer.Triggers))
	for _, trig := range composer.Triggers {
		triggerPrefixes[trig.Prefix] = true
	}
	composerActionIDs := map[string]bool{composer.Action: true}
	for _, list := range [][]ComposerAction{composer.LeadingActions, composer.TrailingActions} {
		for _, act := range list {
			if err := validateComposerAction(act, composerActionIDs); err != nil {
				return err
			}
			if err := validateComposerMode(screen, actions, act, triggerPrefixes); err != nil {
				return err
			}
			composerActionIDs[act.ID] = true
		}
	}
	return nil
}

func validateComposerAction(act ComposerAction, composerActionIDs map[string]bool) error {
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
	return nil
}

func validateComposerMode(screen Screen, actions map[string]Handle, act ComposerAction, triggerPrefixes map[string]bool) error {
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
		return validateComposerMenu(screen, actions, act, triggerPrefixes)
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
	return nil
}

func validateComposerMenu(screen Screen, actions map[string]Handle, act ComposerAction, triggerPrefixes map[string]bool) error {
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
		if err := validateComposerMenuItem(screen, actions, item, triggerPrefixes); err != nil {
			return err
		}
	}
	return nil
}

func validateComposerMenuItem(screen Screen, actions map[string]Handle, item ComposerMenuItem, triggerPrefixes map[string]bool) error {
	hasAction := item.Action != ""
	hasTrigger := item.ActivateTrigger != ""
	if hasAction == hasTrigger {
		return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q must set either action or activateTrigger", item.ID))
	}
	if hasAction {
		if err := validateComposerRouteAction("menu item action", item.Action, screen, actions); err != nil {
			return definitionPart("composer", err)
		}
		if err := validateComposerValues("menu item", item.ID, item.Values); err != nil {
			return definitionPart("composer", err)
		}
	} else {
		if !triggerPrefixes[item.ActivateTrigger] {
			return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q references unknown trigger %q", item.ID, item.ActivateTrigger))
		}
		if len(item.Values) > 0 {
			return definitionPart("composer", fmt.Errorf("nativeui: composer menu item %q with activateTrigger cannot set values", item.ID))
		}
	}
	return nil
}
