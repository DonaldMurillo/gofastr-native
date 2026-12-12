package linux

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Like AppKit, count opening windows against the limit. The initial route
// still identifies a window after it navigates to another screen.
const maxSecondaryWindows = 8

type windowSessions struct {
	routes map[string]uintptr
	stop   func() error
}

// The first controller starts the app. It can disconnect before the other
// controllers, so defer the actual Stop until the application loop exits.
func (s *windowSessions) controllerApp(app App) App {
	stop := app.Stop
	app.Stop = func() error {
		s.stop = stop
		return nil
	}
	return app
}

// nativeui checks that each WindowRoute resolves to a registered literal
// route before exposing the action. Reject malformed targets locally too.
func (s *windowSessions) reserve(route string, id uintptr) (uintptr, error) {
	if !strings.HasPrefix(route, "/") || len(route) > 4096 || !utf8.ValidString(route) ||
		strings.ContainsAny(route, "?#\\{}%") || strings.Contains(route, "//") ||
		strings.IndexFunc(route, unicode.IsControl) >= 0 {
		return 0, errors.New("That window route is invalid.")
	}
	for part := range strings.SplitSeq(route, "/") {
		if part == "." || part == ".." {
			return 0, errors.New("That window route is invalid.")
		}
	}
	if existing := s.routes[route]; existing != 0 {
		return existing, nil
	}
	if len(s.routes) >= maxSecondaryWindows {
		return 0, errors.New("Close an open secondary window first.")
	}
	if s.routes == nil {
		s.routes = make(map[string]uintptr)
	}
	s.routes[route] = id
	return id, nil
}
