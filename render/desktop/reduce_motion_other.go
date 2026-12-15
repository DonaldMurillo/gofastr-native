//go:build !windows && !darwin

package desktop

import (
	"os/exec"
	"strings"
	"sync"
	"time"
)

// reduceMotionCache keeps the desktop's animation setting for a few
// seconds, so starting many sequences does not run gsettings for each.
var reduceMotionCache struct {
	sync.Mutex
	at     time.Time
	reduce bool
}

// platformReduceMotion reports whether the GNOME-compatible desktop
// setting org.gnome.desktop.interface enable-animations is off. Without
// gsettings, motion is not reduced.
func platformReduceMotion() bool {
	reduceMotionCache.Lock()
	defer reduceMotionCache.Unlock()
	if !reduceMotionCache.at.IsZero() && time.Since(reduceMotionCache.at) < 5*time.Second {
		return reduceMotionCache.reduce
	}
	reduceMotionCache.at = time.Now()
	reduceMotionCache.reduce = false
	path, err := exec.LookPath("gsettings")
	if err != nil {
		return false
	}
	out, err := exec.Command(path, "get", "org.gnome.desktop.interface", "enable-animations").Output()
	reduceMotionCache.reduce = err == nil && strings.TrimSpace(string(out)) == "false"
	return reduceMotionCache.reduce
}
