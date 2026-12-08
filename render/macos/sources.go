// Package macos holds the AppKit renderer for gofastr-native desktop apps
// on macOS. Its Swift sources are compiled into the app by
// `gofastr-native build --platform macos --renderer native`.
package macos

import "embed"

// Sources are the renderer's Swift files.
//
//go:embed *.swift
var Sources embed.FS
