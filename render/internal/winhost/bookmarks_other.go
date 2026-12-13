//go:build !windows

package winhost

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// BookmarksAvailable reports whether this OS implements persistent document bookmarks.
func BookmarksAvailable() bool { return false }

// CanAddBookmark reports false on non-Windows targets.
func CanAddBookmark(string) bool { return false }

// CreateBookmark reports unsupported on non-Windows targets.
func CreateBookmark(context.Context, string, string, files.PickBookmark) nativeui.FileResult {
	return nativeui.FileResult{Status: nativeui.EffectUnsupported}
}

// ListBookmarks reports unsupported on non-Windows targets.
func ListBookmarks(context.Context, string) nativeui.FileResult {
	return nativeui.FileResult{Status: nativeui.EffectUnsupported}
}

// ReopenBookmark reports unsupported on non-Windows targets.
func ReopenBookmark(context.Context, string, string, string, files.ReopenBookmark) nativeui.FileResult {
	return nativeui.FileResult{Status: nativeui.EffectUnsupported}
}

// ForgetBookmark reports unsupported on non-Windows targets.
func ForgetBookmark(context.Context, string, files.ForgetBookmark) nativeui.FileResult {
	return nativeui.FileResult{Status: nativeui.EffectUnsupported}
}
