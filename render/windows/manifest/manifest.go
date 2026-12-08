// Package manifest links the application manifest that render/windows
// needs into a Windows executable: common controls version 6 and
// per-monitor DPI awareness. Import it for its side effect from the main
// package:
//
//	import _ "github.com/DonaldMurillo/gofastr-native/render/windows/manifest"
//
// The rsrc_windows_*.syso files beside this one hold windows.Manifest as
// resource RT_MANIFEST 1, one COFF object per architecture. The Go linker
// links .syso files from every package in a build. Regenerate them after
// changing the manifest:
//
//	go test ./render/windows -run TestManifestObjects -update
package manifest
