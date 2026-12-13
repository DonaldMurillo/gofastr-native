package desktop

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// maxSecondaryWindows caps the number of open or opening secondary GPU windows,
// matching the AppKit and GTK 4 multi-window hosts. The initial route continues
// to identify a window after it navigates to another screen.
const maxSecondaryWindows = 8

type gpuWindowSessions struct {
	routes  map[string]uintptr
	stop    func() error
	stopped bool
}

// controllerApp wraps app so the primary controller starts Go once while
// deferring App.Stop until the last open window has disconnected.
func (s *gpuWindowSessions) controllerApp(app nativeframe.App) nativeframe.App {
	stop := app.Stop
	app.Stop = func() error {
		s.stop = stop
		return nil
	}
	return app
}

// stopApp runs the deferred App.Stop once after every window has closed.
func (s *gpuWindowSessions) stopApp() error {
	if s.stopped || s.stop == nil {
		return nil
	}
	s.stopped = true
	return s.stop()
}

// reserve validates a literal WindowRoute, reuses an open or opening window for
// that route, or reserves a new slot up to maxSecondaryWindows.
func (s *gpuWindowSessions) reserve(route string, id uintptr) (uintptr, error) {
	if !validWindowRoute(route) {
		return 0, errors.New("That window route is invalid.")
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

func (s *gpuWindowSessions) release(route string) {
	delete(s.routes, route)
}

func (s *gpuWindowSessions) count() int {
	return len(s.routes)
}

// validWindowRoute rejects malformed or parameterized routes locally in
// addition to nativeui's route validation.
func validWindowRoute(route string) bool {
	if !strings.HasPrefix(route, "/") || len(route) > 4096 || !utf8.ValidString(route) ||
		strings.ContainsAny(route, "?#\\{}%") || strings.Contains(route, "//") ||
		strings.IndexFunc(route, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(route, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}
