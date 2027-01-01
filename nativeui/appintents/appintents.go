// Package appintents declares iOS App Intents, Siri Shortcuts, App Enums,
// Spotlight-backed App Entities, and iOS 18+ Control Center / Action Button
// Controls in Go. Foreground shortcuts open a validated local screen;
// background intents invoke a declared route action and return a spoken dialog.
package appintents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// ParameterType selects the Swift AppIntent @Parameter representation.
type ParameterType string

const (
	ParamString ParameterType = "string"
	ParamBool   ParameterType = "bool"
	ParamInt    ParameterType = "int"
	ParamEnum   ParameterType = "enum"
	ParamEntity ParameterType = "entity"
)

// IntentMode chooses whether running an intent opens the UI or runs headlessly.
type IntentMode string

const (
	ModeOpen       IntentMode = "open"
	ModeBackground IntentMode = "background"
)

// ControlKind chooses the iOS 18+ ControlWidget presentation.
type ControlKind string

const (
	ControlButton ControlKind = "button"
	ControlToggle ControlKind = "toggle"
)

// Shortcuts is the ordered set of shortcuts published by one app.
type Shortcuts []Intent

// Manifest declares shortcuts together with optional AppEnums, AppEntities
// (backed by Spotlight/App Group items), and iOS 18+ ControlWidgets.
type Manifest struct {
	Shortcuts Shortcuts
	Enums     []Enum
	Entities  []Entity
	Controls  []Control
}

// Enum describes a finite Swift AppEnum parameter type.
type Enum struct {
	ID    string
	Title string
	Cases []EnumCase
}

// EnumCase is one value of an Enum.
type EnumCase struct {
	ID          string
	Title       string
	SystemImage string
}

// Entity describes a Swift AppEntity backed by Spotlight / App Group records
// published under the matching domain ID.
type Entity struct {
	ID               string
	Title            string
	PluralTitle      string
	Description      string
	SystemImage      string
	DefaultRoute     string
	SpotlightIndexed bool
}

// Control describes an iOS 18+ Control Center, Lock Screen, or Action Button control.
type Control struct {
	ID          string
	Kind        ControlKind
	Title       string
	DisplayName string
	Description string
	SystemImage string
	ValueLabel  string
	IntentID    string
	TargetRoute string
	StateKey    string
}

// Intent describes an AppIntent and its AppShortcut. Keep ID stable across
// releases. Each phrase must include {app} once for Siri's application name
// and may include at most one {$paramID} reference to an enum or entity parameter.
type Intent struct {
	ID               string
	Title            string
	ShortTitle       string // defaults to Title
	Description      string
	SystemImage      string // SF Symbol, defaults to "app"
	Phrases          []string
	Parameters       []Parameter
	TargetRoute      string     // fixed local path, optionally with fixed query values
	Mode             IntentMode // "" or "open" (default) or "background"
	Action           string     // required declared route action token when Mode == "background"
	Dialog           string     // optional Siri spoken/visual confirmation template
	ParameterSummary string     // optional Shortcuts summary sentence using {paramID}
}

// Parameter is collected by Siri or Shortcuts. ID is its key in Request.Values.
// Required parameters are prompted for when absent; optional ones may be omitted.
type Parameter struct {
	ID       string
	Title    string
	Optional bool
	Type     ParameterType
	EnumID   string
	EntityID string
	Default  string
}

// Resolution is the validated outcome of an intent invocation.
type Resolution struct {
	Mode   IntentMode        `json:"mode"`
	Route  string            `json:"route"`
	Action string            `json:"action,omitempty"`
	Values map[string]string `json:"values,omitempty"`
	Dialog string            `json:"dialog,omitempty"`
}

// Write emits the declarations for --ios-app-intents. Call it with os.Stdout
// in a Go main package separate from the app's mobile entry points.
func (s Shortcuts) Write(w io.Writer) error {
	if err := s.Validate(); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(s)
}

// Write emits a full Manifest (shortcuts, enums, entities, and controls) for --ios-app-intents.
func (m Manifest) Write(w io.Writer) error {
	if err := m.Validate(); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(m)
}

// Parse accepts either a legacy Shortcuts JSON array or a Manifest JSON object.
func Parse(data []byte) (Manifest, error) {
	if !utf8.Valid(data) || len(data) > 512<<10 {
		return Manifest{}, errors.New("appintents: expected UTF-8 declarations up to 512 KiB")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return Manifest{}, errors.New("appintents: empty declarations")
	}
	var m Manifest
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if trimmed[0] == '[' {
		if err := decoder.Decode(&m.Shortcuts); err != nil {
			return Manifest{}, err
		}
	} else {
		if err := decoder.Decode(&m); err != nil {
			return Manifest{}, err
		}
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Manifest{}, errors.New("appintents: expected only declarations on stdout")
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Validate checks source metadata, unique identities and routing constraints.
func (s Shortcuts) Validate() error {
	return (Manifest{Shortcuts: s}).Validate()
}

// Validate checks every shortcut, enum, entity, and control declaration.
func (m Manifest) Validate() error {
	if len(m.Shortcuts) == 0 && len(m.Controls) == 0 {
		return errors.New("appintents: declare 1 to 10 shortcuts")
	}
	if len(m.Shortcuts) > 10 {
		return errors.New("appintents: declare 1 to 10 shortcuts")
	}
	if len(m.Enums) > 10 || len(m.Entities) > 10 || len(m.Controls) > 8 {
		return errors.New("appintents: exceeded max enums (10), entities (10), or controls (8)")
	}
	enums, err := validateEnums(m.Enums)
	if err != nil {
		return err
	}
	entities, err := validateEntities(m.Entities)
	if err != nil {
		return err
	}
	ids, phrases := map[string]Intent{}, map[string]bool{}
	for index, intent := range m.Shortcuts {
		if !validID(intent.ID) {
			return fmt.Errorf("appintents: invalid or duplicate ID at shortcut %d", index+1)
		}
		if _, dup := ids[intent.ID]; dup {
			return fmt.Errorf("appintents: invalid or duplicate ID at shortcut %d", index+1)
		}
		if err := intent.validate(phrases, enums, entities); err != nil {
			return fmt.Errorf("appintents: %s: %w", intent.ID, err)
		}
		ids[intent.ID] = intent
	}
	return validateControls(m.Controls, ids)
}

func validateEnums(list []Enum) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for _, e := range list {
		if !validID(e.ID) || out[e.ID] != nil || !label(e.Title) || len(e.Cases) == 0 || len(e.Cases) > 32 {
			return nil, fmt.Errorf("appintents: invalid enum %q", e.ID)
		}
		cases := map[string]bool{}
		for _, c := range e.Cases {
			if !validID(c.ID) || cases[c.ID] || !label(c.Title) || (c.SystemImage != "" && !validSymbol(c.SystemImage)) {
				return nil, fmt.Errorf("appintents: invalid enum case %q in %q", c.ID, e.ID)
			}
			cases[c.ID] = true
		}
		out[e.ID] = cases
	}
	return out, nil
}

func validateEntities(list []Entity) (map[string]Entity, error) {
	out := map[string]Entity{}
	for _, e := range list {
		if !validID(e.ID) || !label(e.Title) || (e.PluralTitle != "" && !label(e.PluralTitle)) || !uitext.Plain(e.Description, 512) {
			return nil, fmt.Errorf("appintents: invalid entity %q", e.ID)
		}
		if _, dup := out[e.ID]; dup {
			return nil, fmt.Errorf("appintents: duplicate entity %q", e.ID)
		}
		if e.SystemImage != "" && !validSymbol(e.SystemImage) {
			return nil, fmt.Errorf("appintents: invalid entity symbol %q", e.ID)
		}
		if e.DefaultRoute != "" && !uitext.LocalRoute(e.DefaultRoute) {
			return nil, fmt.Errorf("appintents: invalid entity default route %q", e.ID)
		}
		out[e.ID] = e
	}
	return out, nil
}

func validateControls(list []Control, intents map[string]Intent) error {
	seen := map[string]bool{}
	for _, c := range list {
		if err := validateControl(c, seen, intents); err != nil {
			return err
		}
		seen[c.ID] = true
	}
	return nil
}

func validateControl(c Control, seen map[string]bool, intents map[string]Intent) error {
	if !validID(c.ID) || seen[c.ID] || !label(c.Title) || (c.DisplayName != "" && !label(c.DisplayName)) || !uitext.Plain(c.Description, 512) {
		return fmt.Errorf("appintents: invalid control %q", c.ID)
	}
	if c.ValueLabel != "" && !label(c.ValueLabel) {
		return fmt.Errorf("appintents: invalid control value label %q", c.ID)
	}
	if c.SystemImage != "" && !validSymbol(c.SystemImage) {
		return fmt.Errorf("appintents: invalid control symbol %q", c.ID)
	}
	if err := validateControlKind(c); err != nil {
		return err
	}
	if c.TargetRoute != "" && !uitext.LocalRoute(c.TargetRoute) {
		return fmt.Errorf("appintents: invalid control target route %q", c.ID)
	}
	return validateControlIntentRef(c, intents)
}

func validateControlKind(c Control) error {
	switch c.Kind {
	case ControlButton:
		if c.StateKey != "" {
			return fmt.Errorf("appintents: button control %q cannot set StateKey", c.ID)
		}
		if (c.IntentID == "") == (c.TargetRoute == "") {
			return fmt.Errorf("appintents: button control %q requires either IntentID or TargetRoute", c.ID)
		}
	case ControlToggle:
		if !validID(c.StateKey) {
			return fmt.Errorf("appintents: toggle control %q requires a valid StateKey", c.ID)
		}
	default:
		return fmt.Errorf("appintents: invalid control kind %q", c.Kind)
	}
	return nil
}

func validateControlIntentRef(c Control, intents map[string]Intent) error {
	if c.IntentID == "" {
		return nil
	}
	intent, ok := intents[c.IntentID]
	if !ok {
		return fmt.Errorf("appintents: control %q references unknown intent %q", c.ID, c.IntentID)
	}
	if c.Kind == ControlButton && intent.effectiveMode() == ModeBackground {
		return fmt.Errorf("appintents: button control %q cannot target background intent %q", c.ID, c.IntentID)
	}
	for _, p := range intent.Parameters {
		if !p.Optional {
			return fmt.Errorf("appintents: control %q cannot target intent %q with required parameter %q", c.ID, c.IntentID, p.ID)
		}
	}
	return nil
}

func validID(id string) bool    { return len(id) <= 64 && behavior.SafeToken(id) }
func validSymbol(s string) bool { return validID(s) && !strings.ContainsAny(s, ":-") }
func label(s string) bool       { return strings.TrimSpace(s) != "" && uitext.Plain(s, 128) }
func (p Parameter) kind() ParameterType {
	if p.Type == "" {
		return ParamString
	}
	return p.Type
}
func (i Intent) effectiveMode() IntentMode {
	if i.Mode == "" {
		return ModeOpen
	}
	return i.Mode
}

func (i Intent) validate(phrases map[string]bool, enums map[string]map[string]bool, entities map[string]Entity) error {
	if !label(i.Title) || i.ShortTitle != "" && !label(i.ShortTitle) || !uitext.Plain(i.Description, 512) {
		return errors.New("invalid title, short title or description")
	}
	if i.SystemImage != "" && !validSymbol(i.SystemImage) {
		return errors.New("invalid system image")
	}
	switch i.effectiveMode() {
	case ModeOpen:
		if i.Action != "" {
			return errors.New("open intent cannot specify a background action")
		}
	case ModeBackground:
		if !validID(i.Action) {
			return errors.New("background intent requires a valid Action token")
		}
	default:
		return errors.New("invalid intent mode")
	}
	if err := i.validateTarget(enums, entities); err != nil {
		return err
	}
	paramByID := map[string]Parameter{}
	for _, p := range i.Parameters {
		paramByID[p.ID] = p
	}
	if err := validateTemplate(i.Dialog, 256, true, paramByID); err != nil {
		return fmt.Errorf("invalid dialog: %w", err)
	}
	if err := validateTemplate(i.ParameterSummary, 256, false, paramByID); err != nil {
		return fmt.Errorf("invalid parameter summary: %w", err)
	}
	if len(i.Phrases) == 0 || len(i.Phrases) > 10 {
		return errors.New("provide 1 to 10 phrases")
	}
	for _, phrase := range i.Phrases {
		if err := validatePhrase(phrase, paramByID); err != nil {
			return err
		}
		key := strings.ToLower(strings.TrimSpace(phrase))
		if phrases[key] {
			return errors.New("duplicate phrase")
		}
		phrases[key] = true
	}
	return nil
}

func validatePhrase(phrase string, params map[string]Parameter) error {
	if !uitext.Plain(phrase, 256) {
		return errors.New("each phrase needs exactly one {app} placeholder")
	}
	appCount, paramCount := 0, 0
	for rest := phrase; rest != ""; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			if strings.ContainsRune(rest, '}') {
				return errors.New("each phrase needs exactly one {app} placeholder")
			}
			break
		}
		if strings.ContainsRune(rest[:open], '}') {
			return errors.New("each phrase needs exactly one {app} placeholder")
		}
		closeIdx := strings.IndexByte(rest[open+1:], '}')
		if closeIdx < 0 {
			return errors.New("each phrase needs exactly one {app} placeholder")
		}
		token := rest[open+1 : open+1+closeIdx]
		if token == "app" {
			appCount++
		} else if strings.HasPrefix(token, "$") {
			p, ok := params[token[1:]]
			if !ok || (p.kind() != ParamEnum && p.kind() != ParamEntity) {
				return errors.New("phrase parameter placeholder must reference a declared enum or entity parameter")
			}
			paramCount++
		} else {
			return errors.New("each phrase needs exactly one {app} placeholder")
		}
		rest = rest[open+closeIdx+2:]
	}
	if appCount != 1 || paramCount > 1 {
		return errors.New("each phrase needs exactly one {app} placeholder")
	}
	return nil
}

func validateTemplate(text string, limit int, allowApp bool, params map[string]Parameter) error {
	if text == "" {
		return nil
	}
	if !uitext.Plain(text, limit) {
		return errors.New("must be plain text")
	}
	for rest := text; rest != ""; {
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			if strings.ContainsRune(rest, '}') {
				return errors.New("unmatched brace")
			}
			break
		}
		if strings.ContainsRune(rest[:open], '}') {
			return errors.New("unmatched brace")
		}
		closeIdx := strings.IndexByte(rest[open+1:], '}')
		if closeIdx < 0 {
			return errors.New("unmatched brace")
		}
		token := rest[open+1 : open+1+closeIdx]
		if token == "app" && allowApp {
		} else if _, ok := params[token]; !ok {
			return fmt.Errorf("unknown placeholder {%s}", token)
		}
		rest = rest[open+closeIdx+2:]
	}
	return nil
}

func (i Intent) validateTarget(enums map[string]map[string]bool, entities map[string]Entity) error {
	if !uitext.LocalRoute(i.TargetRoute) || len(i.Parameters) > 10 {
		return errors.New("invalid local target route or too many parameters")
	}
	_, raw, _ := strings.Cut(i.TargetRoute, "?")
	query, err := url.ParseQuery(raw)
	if err != nil || len(query)+len(i.Parameters) > 128 {
		return errors.New("invalid target query")
	}
	for key, values := range query {
		if !behavior.SafeToken(key) || key == "row" || len(values) != 1 {
			return errors.New("invalid or duplicate query key")
		}
	}
	for _, p := range i.Parameters {
		if !validID(p.ID) || p.ID == "row" || !label(p.Title) || query.Has(p.ID) {
			return errors.New("invalid parameter or duplicate query key")
		}
		if err := validateParamType(p, enums, entities); err != nil {
			return err
		}
		query.Set(p.ID, "")
	}
	return nil
}

func validateParamType(p Parameter, enums map[string]map[string]bool, entities map[string]Entity) error {
	switch p.kind() {
	case ParamString, ParamBool, ParamInt:
		return validateScalarParam(p)
	case ParamEnum:
		return validateEnumParam(p, enums)
	case ParamEntity:
		return validateEntityParam(p, entities)
	default:
		return fmt.Errorf("unsupported parameter type %q", p.Type)
	}
}

func validateScalarParam(p Parameter) error {
	if p.EnumID != "" || p.EntityID != "" {
		return fmt.Errorf("%s parameter cannot set EnumID or EntityID", p.kind())
	}
	if p.Default == "" {
		return nil
	}
	switch p.kind() {
	case ParamString:
		if !uitext.Plain(p.Default, 256) {
			return errors.New("invalid string default")
		}
	case ParamBool:
		if p.Default != "true" && p.Default != "false" {
			return errors.New("bool default must be true or false")
		}
	case ParamInt:
		if _, err := strconv.ParseInt(p.Default, 10, 64); err != nil {
			return errors.New("invalid int default")
		}
	}
	return nil
}

func validateEnumParam(p Parameter, enums map[string]map[string]bool) error {
	if p.EntityID != "" || !validID(p.EnumID) {
		return errors.New("enum parameter requires valid EnumID")
	}
	if enums == nil {
		return nil
	}
	cases, ok := enums[p.EnumID]
	if !ok {
		return fmt.Errorf("unknown enum %q", p.EnumID)
	}
	if p.Default != "" && !cases[p.Default] {
		return fmt.Errorf("unknown enum default %q", p.Default)
	}
	return nil
}

func validateEntityParam(p Parameter, entities map[string]Entity) error {
	if p.EnumID != "" || !validID(p.EntityID) || p.Default != "" {
		return errors.New("entity parameter requires valid EntityID and no default")
	}
	if entities != nil {
		if _, ok := entities[p.EntityID]; !ok {
			return fmt.Errorf("unknown entity %q", p.EntityID)
		}
	}
	return nil
}

// Route encodes only declared values into the destination's query.
// Values never select a path, action or other parameter.
func (i Intent) Route(values map[string]string) (string, error) {
	res, err := i.Resolve(values, "")
	if err != nil {
		return "", err
	}
	return res.Route, nil
}

// Resolve validates typed parameter inputs and produces either a foreground
// route or a background action dispatch payload with an optional Siri dialog.
func (i Intent) Resolve(values map[string]string, appName string) (Resolution, error) {
	if err := i.validateTarget(nil, nil); err != nil {
		return Resolution{}, err
	}
	query := url.Values{}
	resolvedValues := map[string]string{}
	for _, p := range i.Parameters {
		value, ok := values[p.ID]
		if !ok {
			if p.Optional {
				continue
			}
			if p.Default != "" {
				value = p.Default
			} else {
				return Resolution{}, fmt.Errorf("appintents: missing or invalid %s", p.ID)
			}
		}
		if err := validateParamValue(p, value); err != nil {
			return Resolution{}, fmt.Errorf("appintents: missing or invalid %s", p.ID)
		}
		query.Set(p.ID, value)
		resolvedValues[p.ID] = value
	}
	for k := range values {
		if _, known := resolvedValues[k]; !known {
			return Resolution{}, errors.New("appintents: unknown parameter")
		}
	}
	route := i.TargetRoute
	if len(query) != 0 {
		separator := "?"
		if strings.Contains(route, "?") {
			separator = "&"
		}
		route += separator + query.Encode()
	}
	if !uitext.LocalRoute(route) {
		return Resolution{}, errors.New("appintents: invalid or oversized destination")
	}
	res := Resolution{
		Mode:   i.effectiveMode(),
		Route:  route,
		Action: i.Action,
		Values: resolvedValues,
	}
	if i.Dialog != "" {
		dialog := renderDialog(i.Dialog, appName, resolvedValues)
		if uitext.Plain(dialog, 512) {
			res.Dialog = dialog
		}
	}
	return res, nil
}

func validateParamValue(p Parameter, value string) error {
	switch p.kind() {
	case ParamString:
		if !uitext.Plain(value, 2048) || !p.Optional && strings.TrimSpace(value) == "" {
			return errors.New("invalid string")
		}
	case ParamBool:
		if value != "true" && value != "false" {
			return errors.New("invalid bool")
		}
	case ParamInt:
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return errors.New("invalid int")
		}
	case ParamEnum, ParamEntity:
		if !validID(value) {
			return errors.New("invalid token")
		}
	default:
		return errors.New("unsupported type")
	}
	return nil
}

func renderDialog(tmpl, appName string, values map[string]string) string {
	replacements := make([]string, 0, len(values)*2+2)
	if appName != "" && uitext.Plain(appName, 128) {
		replacements = append(replacements, "{app}", appName)
	}
	for k, v := range values {
		replacements = append(replacements, "{"+k+"}", v)
	}
	return strings.NewReplacer(replacements...).Replace(tmpl)
}
