package nativeui

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// validImageSource reports whether source is an image source view/v1
// accepts: a bounded base64 PNG, JPEG, WebP or GIF data URI, "asset:" and a
// bundled asset name, or a bounded HTTPS URL with a host and no credentials.
func validImageSource(source string) bool {
	switch {
	case strings.HasPrefix(source, "data:"):
		if len(source) > maxImageDataBytes {
			return false
		}
		for _, prefix := range imageDataPrefixes {
			if payload, ok := strings.CutPrefix(source, prefix); ok {
				return payload != "" && len(payload)%4 == 0 && validBase64(payload)
			}
		}
		return false
	case strings.HasPrefix(source, "asset:"):
		name := strings.TrimPrefix(source, "asset:")
		return imageAssetName.MatchString(name) && !strings.Contains(name, "..")
	case strings.HasPrefix(source, "https://"):
		if len(source) > maxImageURLBytes || strings.ContainsFunc(source, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("\\\"'<>`", r) }) {
			return false
		}
		u, err := url.Parse(source)
		return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Hostname() != ""
	}
	return false
}

func validBase64(s string) bool {
	padding := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '=':
			padding++
			if i < len(s)-2 {
				return false
			}
		case padding > 0:
			return false
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
		default:
			return false
		}
	}
	return padding <= 2
}

func validateImageNode(node *View) error {
	if node.ImageSource != "" && !validImageSource(node.ImageSource) {
		return errors.New("nativeui: image source must be a bounded data:image URI, asset:<name> or https:// URL")
	}
	switch node.ContentMode {
	case "", "contain", "cover", "fill", "center":
	default:
		return fmt.Errorf("nativeui: unsupported image contentMode %q", node.ContentMode)
	}
	if node.PlaceholderHex != "" && !validHexColor(node.PlaceholderHex) {
		return fmt.Errorf("nativeui: invalid image placeholderHex %q", node.PlaceholderHex)
	}
	return nil
}

func validateViewControlAction(kind, field, action string, actions map[string]Handle) error {
	if action != "" && (!behavior.SafeToken(action) || actions[action] == nil) {
		return fmt.Errorf("nativeui: undeclared view %s %s %q", kind, field, action)
	}
	return nil
}

func validateTextInputNode(node *View, actions map[string]Handle) error {
	if node.MaxLength < 0 || node.MaxLength > maxTextInputBytes {
		return fmt.Errorf("nativeui: text-input maxLength must be 0..%d", maxTextInputBytes)
	}
	valid := uitext.Plain
	if node.Multiline {
		valid = uitext.Multiline
	}
	if !valid(node.Value, maxTextInputBytes) {
		return errors.New("nativeui: invalid text-input value")
	}
	if node.MaxLength > 0 && utf8.RuneCountInString(node.Value) > node.MaxLength {
		return errors.New("nativeui: text-input value exceeds maxLength")
	}
	if node.Placeholder != "" && !uitext.Plain(node.Placeholder, 256) {
		return errors.New("nativeui: invalid text-input placeholder")
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid text-input label")
	}
	if node.Secure && node.Multiline {
		return errors.New("nativeui: a secure text-input cannot be multiline")
	}
	switch node.Keyboard {
	case "", "email", "number", "decimal", "phone", "url", "search":
	default:
		return fmt.Errorf("nativeui: unsupported text-input keyboard %q", node.Keyboard)
	}
	if err := validateViewControlAction("text-input", "action", node.Action, actions); err != nil {
		return err
	}
	if err := validateViewControlAction("text-input", "changeAction", node.ChangeAction, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func validateSliderNode(node *View, actions map[string]Handle) error {
	for _, v := range [4]float64{node.Min, node.Max, node.Step, node.SliderValue} {
		if !validRange(v, -maxSliderMagnitude, maxSliderMagnitude) {
			return errors.New("nativeui: slider numbers must be finite and within ±1e9")
		}
	}
	if node.Max <= node.Min {
		return errors.New("nativeui: slider max must exceed min")
	}
	if node.Step < 0 || node.Step > node.Max-node.Min {
		return errors.New("nativeui: slider step must be 0..max-min")
	}
	if node.SliderValue < node.Min || node.SliderValue > node.Max {
		return errors.New("nativeui: slider value must be within min..max")
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid slider label")
	}
	if err := validateViewControlAction("slider", "action", node.Action, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func validatePickerNode(node *View, actions map[string]Handle) error {
	if len(node.Options) == 0 || len(node.Options) > maxPickerOptions {
		return fmt.Errorf("nativeui: picker requires 1..%d options", maxPickerOptions)
	}
	seen := make(map[string]bool, len(node.Options))
	for _, option := range node.Options {
		if option.Value == "" || !uitext.Plain(option.Value, 256) || seen[option.Value] {
			return fmt.Errorf("nativeui: invalid or duplicate picker option value %q", option.Value)
		}
		if strings.TrimSpace(option.Label) == "" || !uitext.Plain(option.Label, 128) {
			return errors.New("nativeui: picker options need a plain label")
		}
		seen[option.Value] = true
	}
	if node.Selected != "" && !seen[node.Selected] {
		return fmt.Errorf("nativeui: picker selected %q is not an option", node.Selected)
	}
	switch node.PickerStyle {
	case "", "segmented", "menu":
	default:
		return fmt.Errorf("nativeui: unsupported pickerStyle %q", node.PickerStyle)
	}
	if node.Label != "" && !uitext.Plain(node.Label, 256) {
		return errors.New("nativeui: invalid picker label")
	}
	if err := validateViewControlAction("picker", "action", node.Action, actions); err != nil {
		return err
	}
	return validateActionValues(node.Values)
}

func viewVectorAndText(node *View) (vector, text bool) {
	switch node.Kind {
	case ViewVector:
		vector = true
	case ViewText:
		text = strings.TrimSpace(node.Text) != ""
	case ViewBadge, ViewButton, ViewSwitch, ViewTextInput, ViewSlider, ViewPicker:
		text = strings.TrimSpace(node.Label) != ""
	}
	for i := range node.Children {
		childVector, childText := viewVectorAndText(&node.Children[i])
		vector = vector || childVector
		text = text || childText
	}
	return vector, text
}
