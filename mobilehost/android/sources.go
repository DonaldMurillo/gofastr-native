// Package android embeds the Java services for the Android WebView host.
package android

import "embed"

//go:embed *.java
var Sources embed.FS
