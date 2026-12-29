package javacheck

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/androidsdk"
)

// FindAndroidJar locates the highest installed Android SDK platform android.jar
// with API level >= minAPI.
func FindAndroidJar(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
			filepath.Join(home, "AppData", "Local", "Android", "Sdk"),
		)
	}
	jar, api := androidsdk.Highest(roots...)
	if api < minAPI {
		return "", 0
	}
	return jar, api
}
