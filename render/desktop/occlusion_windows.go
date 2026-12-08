package desktop

// watchOcclusion does nothing on Windows, where Ebitengine presents
// frames whether or not the window is covered.
func watchOcclusion(func()) {}
