package main

import (
	"errors"
	"fmt"
)

// Desktop platforms render the same nativeui screens as the phone
// platforms, with a renderer native to each desktop operating system. See
// docs/design/desktop-renderers.md. Each platform's build and run live in
// their own file (desktopmac.go, desktopwin.go, desktoplinux.go), so work
// on one does not touch the others.

// desktopPlatform reports whether p is a desktop --platform.
func desktopPlatform(p string) bool {
	return p == "macos" || p == "windows" || p == "linux"
}

// errDesktopNotBuilt is returned by a desktop platform whose build has not
// been written yet.
var errDesktopNotBuilt = errors.New("not built yet; see docs/design/desktop-renderers.md")

// phoneOnlyFlags are build flags that configure phone services a desktop
// build does not have.
var phoneOnlyFlags = []string{
	"location", "location-usage", "android-geofences", "android-background-location", "android-steps", "calendar", "calendar-usage", "contacts", "camera-usage", "microphone-usage",
	"photo-library-usage", "speech-usage",
	"url-scheme", "app-link-hosts", "receive-shares", "secure-storage", "biometric-usage", "widgets",
	"android-oauth-redirect-uri", "android-passkeys-rp-id", "ios-passkeys-rp-id", "android-document-scan", "android-background-audio", "picture-in-picture", "android-health-rationale",
	"sign-in-with-apple", "background-refresh", "push", "app-group", "push-config", "push-libraries",
	"ios-privacy-manifest", "ios-non-exempt-encryption",
	"arcore-aar", "android-map-config", "android-background-jobs", "play-billing-config", "play-billing-libraries", "network-status", "host-template", "device",
}

// phoneOnlyFlag names the first phone-only flag given, or "".
func (f *buildFlags) phoneOnlyFlag() string {
	for _, name := range phoneOnlyFlags {
		if f.given(name) {
			return name
		}
	}
	return ""
}

// buildDesktop builds the app for a desktop platform and returns the
// artifact's path.
func buildDesktop(r *runner, a app, platform, dir string) (string, error) {
	if a.Renderer == "gpu" {
		return buildGPU(r, a, platform, dir)
	}
	switch platform {
	case "macos":
		return buildMacOS(r, a, dir)
	case "windows":
		return buildWindows(r, a, dir)
	case "linux":
		return buildLinux(r, a, dir)
	}
	return "", fmt.Errorf("unknown desktop platform %q", platform)
}

// runDesktop starts a built desktop app on this computer.
func runDesktop(r *runner, a app, platform, artifact string, opts runOpts) error {
	switch platform {
	case "macos":
		return runMacOS(r, a, artifact, opts)
	case "windows":
		return runWindows(r, a, artifact, opts)
	case "linux":
		return runLinux(r, a, artifact, opts)
	}
	return fmt.Errorf("unknown desktop platform %q", platform)
}
