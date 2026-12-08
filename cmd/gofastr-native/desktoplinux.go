package main

import "fmt"

// buildLinux builds the app for --platform linux.
func buildLinux(r *runner, a app, dir string) (string, error) {
	return "", fmt.Errorf("--platform linux: %w", errDesktopNotBuilt)
}

// runLinux starts a Linux build on this computer.
func runLinux(r *runner, a app, artifact string, opts runOpts) error {
	return fmt.Errorf("--platform linux: %w", errDesktopNotBuilt)
}
