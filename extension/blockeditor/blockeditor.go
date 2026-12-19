// Package blockeditor provides a compiled Notion-like block rich-text editor
// component with Markdown round-tripping across UIKit, native Android, and
// mobile WebView.
//
// Applications build a Document with a stable ID, optional title/metadata,
// Markdown body, and optional Go-owned SaveSession (obtained from
// RegisterSave), then pass it to Block to obtain a keyed extension.Component:
//
//	session, closeSave, err := blockeditor.RegisterSave("doc-1", func(ctx context.Context, req blockeditor.SaveRequest) error {
//		return store.Save(ctx, req.DocumentID, req.Title, req.Markdown)
//	})
//	defer closeSave()
//
//	doc := blockeditor.Document{
//		ID:          "doc-1",
//		Title:       "Project Notes",
//		Markdown:    "# Overview\n\n- [ ] Ship v1",
//		SaveSession: session,
//	}
//	comp, err := blockeditor.Block("editor", doc, nil)
//
// Renderers never receive raw save URLs, HTTP headers, or credentials. Native
// UIKit and Android adapters deliver saves to Go through blockeditorbind, and
// the WebView adapter posts same-origin JSON to WebViewHandler at WebViewPath.
// Renderers preserve active editing state when the same Document.ID refreshes
// and adapt automatically to the host platform's Light and Dark appearance.
package blockeditor

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Name is the compiled component capability.
const Name = "gofastr.blockeditor/v1"

// Supported block kinds.
const (
	KindHeading1  = "heading1"
	KindHeading2  = "heading2"
	KindHeading3  = "heading3"
	KindParagraph = "paragraph"
	KindTodo      = "todo"
	KindBullet    = "bullet"
	KindNumbered  = "numbered"
	KindQuote     = "quote"
	KindCode      = "code"
	KindCallout   = "callout"
	KindDivider   = "divider"
)

// Validation limits enforced by Validate, ValidateBlocks, and Save.
const (
	MaxIDBytes           = 128
	MaxTitleBytes        = 512
	MaxSubtitleBytes     = 512
	MaxBadgeBytes        = 64
	MaxPlaceholderBytes  = 256
	MaxMarkdownBytes     = 1024 * 1024
	MaxBlocks            = 2000
	MaxBlockTextBytes    = 64 * 1024
	MaxLanguageBytes     = 64
	MaxDestinationRoute  = 4096
	MaxDestinations      = 200
	MaxSaveErrorBytes    = 256
	MaxActiveSaveSession = 64
)

// Document configures one block-editor component instance.
type Document struct {
	ID          string `json:"id"`
	Title       string `json:"title,omitempty"`
	Subtitle    string `json:"subtitle,omitempty"`
	Badge       string `json:"badge,omitempty"`
	Markdown    string `json:"markdown,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	SaveSession string `json:"saveSession,omitempty"`
}

// ContentBlock is one structured block produced by ParseMarkdown and consumed
// by RenderMarkdown. The constructor for extension.Component is Block.
type ContentBlock struct {
	ID       string `json:"id,omitempty"`
	Kind     string `json:"kind"`
	Text     string `json:"text,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Language string `json:"language,omitempty"`
}

//go:embed gofastr-native.extension.json *.swift *.java blockeditor.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Definition returns the compiled extension definition for registration with
// nativeui.NewWithExtensions.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:          manifest,
		Assets:            assets,
		ValidateComponent: validate,
	}
}

// Block validates doc and destinations and freezes them into a keyed rendering
// component.
func Block(id string, doc Document, destinations map[string]string) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("blockeditor: invalid component identity")
	}
	if err := Validate(doc); err != nil {
		return extension.Component{}, err
	}
	if err := checkDestinations(destinations); err != nil {
		return extension.Component{}, err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("blockeditor: payload exceeds component limit")
	}
	return extension.Component{
		ID:           id,
		Name:         Name,
		Payload:      string(data),
		Destinations: maps.Clone(destinations),
	}, nil
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("blockeditor: invalid component identity")
	}
	var doc Document
	if err := extension.DecodeComponent(component.Payload, &doc); err != nil {
		return err
	}
	if err := Validate(doc); err != nil {
		return err
	}
	return checkDestinations(component.Destinations)
}

func checkDestinations(destinations map[string]string) error {
	if len(destinations) > MaxDestinations {
		return fmt.Errorf("blockeditor: expected at most %d destinations", MaxDestinations)
	}
	for key, route := range destinations {
		if !behavior.SafeToken(key) {
			return fmt.Errorf("blockeditor: invalid destination key %q", key)
		}
		if route == "" || len(route) > MaxDestinationRoute {
			return fmt.Errorf("blockeditor: invalid destination route for %q", key)
		}
	}
	return nil
}

// Validate checks a Document against the size and field rules every renderer
// relies on.
func Validate(doc Document) error {
	if !behavior.SafeToken(doc.ID) || len(doc.ID) > MaxIDBytes {
		return errors.New("blockeditor: invalid document id")
	}
	if !plainLine(doc.Title, MaxTitleBytes) {
		return errors.New("blockeditor: invalid title")
	}
	if !plainLine(doc.Subtitle, MaxSubtitleBytes) {
		return errors.New("blockeditor: invalid subtitle")
	}
	if !plainLine(doc.Badge, MaxBadgeBytes) {
		return errors.New("blockeditor: invalid badge")
	}
	if !plainLine(doc.Placeholder, MaxPlaceholderBytes) {
		return errors.New("blockeditor: invalid placeholder")
	}
	if !validText(doc.Markdown, MaxMarkdownBytes) {
		return errors.New("blockeditor: invalid markdown")
	}
	if len(parseMarkdownLimited(doc.Markdown, MaxBlocks+1)) > MaxBlocks {
		return fmt.Errorf("blockeditor: markdown exceeds maximum of %d blocks", MaxBlocks)
	}
	if doc.SaveSession != "" && !validSaveSession(doc.SaveSession) {
		return errors.New("blockeditor: invalid saveSession")
	}
	return nil
}

// ValidateBlock checks one ContentBlock against the extension's schema rules.
func ValidateBlock(b ContentBlock) error {
	if b.ID != "" && (!behavior.SafeToken(b.ID) || len(b.ID) > MaxIDBytes) {
		return errors.New("blockeditor: invalid block id")
	}
	if !ValidKind(b.Kind) {
		return fmt.Errorf("blockeditor: unknown block kind %q", b.Kind)
	}
	if !validText(b.Text, MaxBlockTextBytes) {
		return errors.New("blockeditor: invalid block text")
	}
	if b.Checked && b.Kind != KindTodo {
		return errors.New("blockeditor: checked applies only to todo blocks")
	}
	if b.Language != "" {
		if b.Kind != KindCode {
			return errors.New("blockeditor: language applies only to code blocks")
		}
		if !plainLine(b.Language, MaxLanguageBytes) || strings.ContainsRune(b.Language, '`') {
			return errors.New("blockeditor: invalid code language")
		}
	}
	if b.Kind == KindDivider && b.Text != "" {
		return errors.New("blockeditor: divider block must not carry text")
	}
	return nil
}

// ValidateBlocks validates a slice of blocks and rejects oversized lists or
// duplicate non-empty IDs.
func ValidateBlocks(blocks []ContentBlock) error {
	if len(blocks) > MaxBlocks {
		return fmt.Errorf("blockeditor: expected at most %d blocks", MaxBlocks)
	}
	seen := make(map[string]struct{}, len(blocks))
	for i, b := range blocks {
		if err := ValidateBlock(b); err != nil {
			return fmt.Errorf("block %d: %w", i, err)
		}
		if b.ID != "" {
			if _, dup := seen[b.ID]; dup {
				return fmt.Errorf("blockeditor: duplicate block id %q", b.ID)
			}
			seen[b.ID] = struct{}{}
		}
	}
	return nil
}

// ValidKind reports whether kind is one of the 11 supported block kinds.
func ValidKind(kind string) bool {
	switch kind {
	case KindHeading1, KindHeading2, KindHeading3, KindParagraph,
		KindTodo, KindBullet, KindNumbered,
		KindQuote, KindCode, KindCallout, KindDivider:
		return true
	default:
		return false
	}
}

// ParseMarkdown parses Markdown text into a flat slice of ContentBlocks.
// Empty or whitespace-only input returns nil.
func ParseMarkdown(raw string) []ContentBlock {
	return parseMarkdownLimited(raw, 0)
}

func parseMarkdownLimited(raw string, limit int) []ContentBlock {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var blocks []ContentBlock
	for i := 0; i < len(lines); {
		if limit > 0 && len(blocks) >= limit {
			break
		}
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++
			continue
		}

		// Fenced code block (supports dynamic backtick fence lengths >= 3)
		if fenceLen, lang, ok := parseOpeningFence(trimmed); ok {
			i++
			var codeLines []string
			for i < len(lines) {
				if isClosingFence(strings.TrimSpace(lines[i]), fenceLen) {
					i++
					break
				}
				codeLines = append(codeLines, lines[i])
				i++
			}
			blocks = append(blocks, ContentBlock{
				Kind:     KindCode,
				Text:     strings.Join(codeLines, "\n"),
				Language: lang,
			})
			continue
		}

		// Divider
		if trimmed == "---" || trimmed == "***" || trimmed == "___" {
			blocks = append(blocks, ContentBlock{Kind: KindDivider})
			i++
			continue
		}

		// Headings (including empty headings)
		if after, ok := strings.CutPrefix(trimmed, "### "); ok {
			blocks = append(blocks, ContentBlock{Kind: KindHeading3, Text: after})
			i++
			continue
		}
		if trimmed == "###" {
			blocks = append(blocks, ContentBlock{Kind: KindHeading3})
			i++
			continue
		}
		if after, ok := strings.CutPrefix(trimmed, "## "); ok {
			blocks = append(blocks, ContentBlock{Kind: KindHeading2, Text: after})
			i++
			continue
		}
		if trimmed == "##" {
			blocks = append(blocks, ContentBlock{Kind: KindHeading2})
			i++
			continue
		}
		if after, ok := strings.CutPrefix(trimmed, "# "); ok {
			blocks = append(blocks, ContentBlock{Kind: KindHeading1, Text: after})
			i++
			continue
		}
		if trimmed == "#" {
			blocks = append(blocks, ContentBlock{Kind: KindHeading1})
			i++
			continue
		}

		// Todo checklist
		if todo, ok := parseTodoLine(trimmed); ok {
			blocks = append(blocks, todo)
			i++
			continue
		}

		// Bullet list
		if after, ok := cutBulletPrefix(trimmed); ok {
			blocks = append(blocks, ContentBlock{Kind: KindBullet, Text: after})
			i++
			continue
		}

		// Numbered list
		if after, ok := stripNumberedPrefix(trimmed); ok {
			blocks = append(blocks, ContentBlock{Kind: KindNumbered, Text: after})
			i++
			continue
		}

		// Quote or Callout (group consecutive '>' lines)
		if strings.HasPrefix(trimmed, ">") {
			var quoteLines []string
			for i < len(lines) {
				qt := strings.TrimSpace(lines[i])
				if after, ok := strings.CutPrefix(qt, "> "); ok {
					quoteLines = append(quoteLines, after)
					i++
				} else if qt == ">" {
					quoteLines = append(quoteLines, "")
					i++
				} else if after, ok := strings.CutPrefix(qt, ">"); ok {
					quoteLines = append(quoteLines, after)
					i++
				} else {
					break
				}
			}
			if calloutText, isCallout := parseCalloutLines(quoteLines); isCallout {
				blocks = append(blocks, ContentBlock{Kind: KindCallout, Text: calloutText})
			} else {
				blocks = append(blocks, ContentBlock{Kind: KindQuote, Text: strings.Join(quoteLines, "\n")})
			}
			continue
		}

		// Paragraph (group consecutive plain lines)
		paraLines := []string{line}
		i++
		for i < len(lines) {
			next := lines[i]
			nt := strings.TrimSpace(next)
			if nt == "" || isBlockStarter(nt) {
				break
			}
			paraLines = append(paraLines, next)
			i++
		}
		blocks = append(blocks, ContentBlock{Kind: KindParagraph, Text: strings.Join(paraLines, "\n")})
	}

	return blocks
}

// RenderMarkdown serializes ContentBlocks back into canonical Markdown.
func RenderMarkdown(blocks []ContentBlock) string {
	type part struct {
		kind string
		text string
	}
	parts := make([]part, 0, len(blocks))
	numberCounter := 0

	for _, b := range blocks {
		if b.Kind == KindNumbered {
			numberCounter++
		} else {
			numberCounter = 0
		}

		var rendered string
		switch b.Kind {
		case KindParagraph:
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			rendered = b.Text
		case KindHeading1:
			if b.Text == "" {
				rendered = "#"
			} else {
				rendered = "# " + b.Text
			}
		case KindHeading2:
			if b.Text == "" {
				rendered = "##"
			} else {
				rendered = "## " + b.Text
			}
		case KindHeading3:
			if b.Text == "" {
				rendered = "###"
			} else {
				rendered = "### " + b.Text
			}
		case KindTodo:
			prefix := "- [ ]"
			if b.Checked {
				prefix = "- [x]"
			}
			if b.Text != "" {
				rendered = prefix + " " + b.Text
			} else {
				rendered = prefix
			}
		case KindBullet:
			if b.Text == "" {
				rendered = "-"
			} else {
				rendered = "- " + b.Text
			}
		case KindNumbered:
			if b.Text == "" {
				rendered = strconv.Itoa(numberCounter) + "."
			} else {
				rendered = strconv.Itoa(numberCounter) + ". " + b.Text
			}
		case KindQuote:
			lines := strings.Split(b.Text, "\n")
			for i, l := range lines {
				if l == "" {
					lines[i] = ">"
				} else {
					lines[i] = "> " + l
				}
			}
			rendered = strings.Join(lines, "\n")
		case KindCallout:
			if b.Text == "" {
				rendered = "> [!NOTE]"
			} else {
				lines := strings.Split(b.Text, "\n")
				out := make([]string, 0, len(lines)+1)
				out = append(out, "> [!NOTE]")
				for _, l := range lines {
					if l == "" {
						out = append(out, ">")
					} else {
						out = append(out, "> "+l)
					}
				}
				rendered = strings.Join(out, "\n")
			}
		case KindCode:
			fence := codeFence(b.Text)
			open := fence
			if b.Language != "" {
				open += b.Language
			}
			if b.Text == "" {
				rendered = open + "\n" + fence
			} else {
				rendered = open + "\n" + b.Text + "\n" + fence
			}
		case KindDivider:
			rendered = "---"
		default:
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			rendered = b.Text
		}
		parts = append(parts, part{kind: b.Kind, text: rendered})
	}

	var buf strings.Builder
	for i, p := range parts {
		if i > 0 {
			prev := parts[i-1].kind
			if isListKind(prev) && p.kind == prev {
				buf.WriteByte('\n')
			} else {
				buf.WriteString("\n\n")
			}
		}
		buf.WriteString(p.text)
	}
	return strings.TrimSpace(buf.String())
}

func isListKind(kind string) bool {
	return kind == KindTodo || kind == KindBullet || kind == KindNumbered
}

func parseTodoLine(trimmed string) (ContentBlock, bool) {
	for _, prefix := range []string{"- [x] ", "- [X] ", "* [x] ", "* [X] "} {
		if after, ok := strings.CutPrefix(trimmed, prefix); ok {
			return ContentBlock{Kind: KindTodo, Text: after, Checked: true}, true
		}
	}
	for _, prefix := range []string{"- [ ] ", "* [ ] "} {
		if after, ok := strings.CutPrefix(trimmed, prefix); ok {
			return ContentBlock{Kind: KindTodo, Text: after, Checked: false}, true
		}
	}
	switch trimmed {
	case "- [x]", "- [X]", "* [x]", "* [X]":
		return ContentBlock{Kind: KindTodo, Checked: true}, true
	case "- [ ]", "* [ ]":
		return ContentBlock{Kind: KindTodo, Checked: false}, true
	}
	return ContentBlock{}, false
}

func parseOpeningFence(trimmed string) (int, string, bool) {
	count := 0
	for count < len(trimmed) && trimmed[count] == '`' {
		count++
	}
	if count < 3 {
		return 0, "", false
	}
	rest := trimmed[count:]
	if strings.ContainsRune(rest, '`') {
		return 0, "", false
	}
	return count, strings.TrimSpace(rest), true
}

func isClosingFence(trimmed string, openLen int) bool {
	if len(trimmed) < openLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != '`' {
			return false
		}
	}
	return true
}

func codeFence(text string) string {
	maxRun := 0
	run := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	fenceLen := 3
	if maxRun+1 > fenceLen {
		fenceLen = maxRun + 1
	}
	return strings.Repeat("`", fenceLen)
}

func cutBulletPrefix(trimmed string) (string, bool) {
	for _, prefix := range []string{"- ", "* ", "• "} {
		if after, ok := strings.CutPrefix(trimmed, prefix); ok {
			return after, true
		}
	}
	switch trimmed {
	case "-", "*", "•":
		return "", true
	}
	return "", false
}

func stripNumberedPrefix(trimmed string) (string, bool) {
	dot := strings.IndexByte(trimmed, '.')
	if dot <= 0 {
		return "", false
	}
	for i := 0; i < dot; i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return "", false
		}
	}
	if dot+1 == len(trimmed) {
		return "", true
	}
	if trimmed[dot+1] != ' ' {
		return "", false
	}
	return trimmed[dot+2:], true
}

func parseCalloutLines(lines []string) (string, bool) {
	if len(lines) == 0 {
		return "", false
	}
	first := strings.TrimSpace(lines[0])
	for _, marker := range []string{"[!NOTE]", "[!CALLOUT]", "[!TIP]", "[!INFO]", "[!IMPORTANT]", "[!WARNING]", "[!CAUTION]"} {
		if first == marker {
			return strings.Join(lines[1:], "\n"), true
		}
		if after, ok := strings.CutPrefix(first, marker+" "); ok {
			rest := append([]string{after}, lines[1:]...)
			return strings.Join(rest, "\n"), true
		}
	}
	return "", false
}

func isBlockStarter(trimmed string) bool {
	if _, _, ok := parseOpeningFence(trimmed); ok {
		return true
	}
	if trimmed == "---" || trimmed == "***" || trimmed == "___" ||
		trimmed == "#" || trimmed == "##" || trimmed == "###" ||
		strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") ||
		strings.HasPrefix(trimmed, ">") {
		return true
	}
	if _, ok := parseTodoLine(trimmed); ok {
		return true
	}
	if _, ok := cutBulletPrefix(trimmed); ok {
		return true
	}
	_, ok := stripNumberedPrefix(trimmed)
	return ok
}

func validSaveSession(session string) bool {
	return strings.HasPrefix(session, "blk-") && len(session) > len("blk-") && behavior.SafeToken(session)
}

func plainLine(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validText(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	return !strings.ContainsRune(value, 0)
}
