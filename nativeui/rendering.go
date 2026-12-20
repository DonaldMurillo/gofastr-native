package nativeui

import (
	"errors"
	"fmt"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func (app *App) validateRenderingComponents(screen *Screen, actions map[string]Handle) error {
	if len(screen.Components) > 16 {
		return errors.New("nativeui: at most 16 rendering components per screen")
	}
	screen.Requires = append([]Requirement(nil), screen.Requires...)
	seen, size := map[string]bool{}, 0
	for _, component := range screen.Components {
		if seen[component.ID] {
			return errors.New("nativeui: duplicate rendering component identity")
		}
		seen[component.ID] = true
		size += len(component.Payload)
		for key, destination := range component.Destinations {
			size += len(key) + len(destination)
		}
		for key, action := range component.Actions {
			size += len(key) + len(action)
		}
		if size > extension.MaxComponentPayload {
			return errors.New("nativeui: combined rendering component payload exceeds 2 MiB")
		}
		if err := app.extensions.ValidateComponent(component); err != nil {
			return err
		}
		for _, destination := range component.Destinations {
			if _, err := app.Resolve(destination); err != nil {
				return fmt.Errorf("nativeui: invalid component destination: %w", err)
			}
		}
		for _, action := range component.Actions {
			if actions[action] == nil {
				return fmt.Errorf("nativeui: component action %q requires a declared route action", action)
			}
			if screen.List != nil && action == screen.List.ReorderAction {
				return fmt.Errorf("nativeui: component action %q cannot be the list reorder action", action)
			}
			if screen.FileDropAction != "" && action == screen.FileDropAction {
				return fmt.Errorf("nativeui: component action %q cannot be the file drop action", action)
			}
		}
		screen.requireAvailable(Capability(component.Name))
	}
	return nil
}

// requireAvailable adds a strict requirement to the screen's owned slice.
func (screen *Screen) requireAvailable(capability Capability) {
	found := false
	for index := range screen.Requires {
		if screen.Requires[index].Capability == capability {
			screen.Requires[index].AllowFallback = false
			found = true
		}
	}
	if !found {
		screen.Requires = append(screen.Requires, Requirement{Capability: capability})
	}
}
