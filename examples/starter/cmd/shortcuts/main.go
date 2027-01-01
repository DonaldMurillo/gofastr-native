// Command shortcuts declares the starter's optional iOS App Shortcuts.
package main

import (
	"log"
	"os"

	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

func main() {
	shortcuts := appintents.Shortcuts{
		{
			ID: "new-item", Title: "Create Item", ShortTitle: "New Item",
			Description: "Open a draft for review.", SystemImage: "plus.circle",
			Phrases:     []string{"Create an item in {app}", "Add a to-do in {app}"},
			Parameters:  []appintents.Parameter{{ID: "title", Title: "Title"}},
			TargetRoute: "/items/new",
		},
		{
			ID: "items", Title: "Open Items", SystemImage: "list.bullet",
			Phrases: []string{"Show my items in {app}"}, TargetRoute: "/items",
		},
	}
	if err := shortcuts.Write(os.Stdout); err != nil {
		log.Fatal(err)
	}
}
