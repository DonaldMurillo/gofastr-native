package main

import "fmt"

// buildMacOS builds the app for --platform macos.
func buildMacOS(r *runner, a app, dir string) (string, error) {
	return "", fmt.Errorf("--platform macos: %w", errDesktopNotBuilt)
}

// runMacOS starts a macOS build on this computer.
func runMacOS(r *runner, a app, artifact string, opts runOpts) error {
	return fmt.Errorf("--platform macos: %w", errDesktopNotBuilt)
}
