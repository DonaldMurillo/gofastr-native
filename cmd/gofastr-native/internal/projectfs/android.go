package projectfs

import (
	"os"
	"runtime"
)

func ExecutableName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func IsDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

func FileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }
