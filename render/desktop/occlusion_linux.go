package desktop

// watchOcclusion does nothing on Linux. X11 sends an Expose event when a
// covered part of the window is shown again, and the event wakes
// Ebitengine's wait for events, which then presents a frame, so the
// window needs no separate wake as it does on macOS.
func watchOcclusion(func()) {}
