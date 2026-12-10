package nativeui

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MenuGroup is a top-level group in a native app menu. Renderers without an
// app menu can ignore it. Labels are plain text.
type MenuGroup struct {
	Label   string      `json:"label"`
	Entries []MenuEntry `json:"entries"`
}

// MenuEntry displays a label and invokes an action declared on the same screen.
type MenuEntry struct {
	ActionID string `json:"actionId"`
	Label    string `json:"label"`
}

const maxMenuEntries = 32

func validateAppMenu(groups []MenuGroup, declared map[string]bool) error {
	if len(groups) > 16 {
		return errors.New("nativeui: too many app menu groups")
	}
	labels, actions := make(map[string]bool), make(map[string]bool)
	for _, group := range groups {
		label := strings.TrimSpace(group.Label)
		if !validMenuLabel(group.Label) || labels[label] || len(group.Entries) == 0 || len(group.Entries) > maxMenuEntries {
			return errors.New("nativeui: invalid or duplicate app menu group")
		}
		labels[label] = true
		if !validMenuEntries(group.Entries, declared, actions) {
			return errors.New("nativeui: invalid, undeclared, or duplicate app menu entry")
		}
	}
	return nil
}

func validateNotificationAreaMenu(entries []MenuEntry, declared map[string]bool) error {
	if len(entries) > maxMenuEntries {
		return errors.New("nativeui: too many notification-area menu entries")
	}
	if len(entries) > 0 && !validMenuEntries(entries, declared, make(map[string]bool)) {
		return errors.New("nativeui: invalid, undeclared, or duplicate notification-area menu entry")
	}
	return nil
}

func validMenuEntries(entries []MenuEntry, declared, seen map[string]bool) bool {
	for _, entry := range entries {
		if !validMenuLabel(entry.Label) || !declared[entry.ActionID] || seen[entry.ActionID] {
			return false
		}
		seen[entry.ActionID] = true
	}
	return true
}

func validMenuLabel(label string) bool {
	return utf8.ValidString(label) && strings.TrimSpace(label) != "" &&
		strings.IndexFunc(label, unicode.IsControl) < 0
}
