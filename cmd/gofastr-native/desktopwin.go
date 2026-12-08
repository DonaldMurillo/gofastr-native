package main

import "fmt"

// buildWindows builds the app for --platform windows.
func buildWindows(r *runner, a app, dir string) (string, error) {
	return "", fmt.Errorf("--platform windows: %w", errDesktopNotBuilt)
}

// runWindows starts a Windows build on this computer.
func runWindows(r *runner, a app, artifact string, opts runOpts) error {
	return fmt.Errorf("--platform windows: %w", errDesktopNotBuilt)
}
