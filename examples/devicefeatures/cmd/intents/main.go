// Command intents declares the devicefeatures example's iOS App Intents,
// Siri Shortcuts, App Enums, Spotlight-indexed App Entities, and iOS 18+
// Control Center / Lock Screen / Action Button Controls.
package main

import (
	"log"
	"os"

	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

func main() {
	manifest := appintents.Manifest{
		Enums: []appintents.Enum{
			{
				ID:    "priority",
				Title: "Priority",
				Cases: []appintents.EnumCase{
					{ID: "low", Title: "Low", SystemImage: "arrow.down"},
					{ID: "normal", Title: "Normal", SystemImage: "minus"},
					{ID: "high", Title: "High", SystemImage: "exclamationmark.circle"},
				},
			},
		},
		Entities: []appintents.Entity{
			{
				ID:               "task",
				Title:            "Task",
				PluralTitle:      "Tasks",
				Description:      "Tasks indexed through device/spotlight.",
				SystemImage:      "checkmark.circle",
				DefaultRoute:     "/features/surfaces",
				SpotlightIndexed: true,
			},
		},
		Shortcuts: appintents.Shortcuts{
			{
				ID:               "quick-add",
				Title:            "Quick Add Task",
				ShortTitle:       "Quick Add",
				Description:      "Add a task in the background and confirm through Siri.",
				SystemImage:      "plus.circle",
				Mode:             appintents.ModeBackground,
				Action:           "quick_add",
				TargetRoute:      "/features/surfaces",
				Dialog:           "Added {title} ({priority}) in {app}.",
				ParameterSummary: "Add {title} with {priority} priority",
				Phrases: []string{
					"Add a {$priority} task in {app}",
					"Quick add a task in {app}",
				},
				Parameters: []appintents.Parameter{
					{ID: "title", Title: "Title"},
					{ID: "priority", Title: "Priority", Type: appintents.ParamEnum, EnumID: "priority", Default: "normal"},
					{ID: "urgent", Title: "Urgent", Type: appintents.ParamBool, Optional: true},
					{ID: "parent", Title: "Related Task", Type: appintents.ParamEntity, EntityID: "task", Optional: true},
				},
			},
			{
				ID:          "open-surfaces",
				Title:       "Open System Surfaces",
				ShortTitle:  "Surfaces",
				Description: "Open the widgets, quick actions, and Live Activity demo.",
				SystemImage: "sparkles",
				Phrases:     []string{"Open system surfaces in {app}"},
				TargetRoute: "/features/surfaces",
			},
		},
		Controls: []appintents.Control{
			{
				ID:          "open-surfaces-btn",
				Kind:        appintents.ControlButton,
				Title:       "System Surfaces",
				DisplayName: "Open Surfaces",
				Description: "Jump directly to the system surfaces screen.",
				SystemImage: "sparkles",
				IntentID:    "open-surfaces",
			},
			{
				ID:          "focus-toggle",
				Kind:        appintents.ControlToggle,
				Title:       "Focus Mode",
				DisplayName: "Focus Toggle",
				Description: "Toggle shared Focus Mode state from Control Center or Action Button.",
				SystemImage: "moon.fill",
				ValueLabel:  "Focusing",
				StateKey:    "focus_mode",
				TargetRoute: "/features/surfaces",
			},
		},
	}
	if err := manifest.Write(os.Stdout); err != nil {
		log.Fatal(err)
	}
}
