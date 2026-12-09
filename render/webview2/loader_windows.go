package webview2

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The WebView2 Runtime is found the way Microsoft's WebView2Loader.dll
// finds it: Edge Update records the installed runtime's folder under
// ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5} (the stable channel),
// for every user in HKLM or for one user in HKCU. That folder holds the
// client DLL, whose CreateWebViewEnvironmentWithOptionsInternal export
// is what the loader's CreateCoreWebView2EnvironmentWithOptions calls.
// Calling it directly means no loader DLL ships with the app.

// errNoRuntime reports that no WebView2 Runtime is installed.
var errNoRuntime = errors.New("the Microsoft Edge WebView2 Runtime is not installed")

// minimumRuntime is the oldest runtime the host accepts: the first stable
// WebView2 release, which has every interface the host requires.
const minimumRuntime = "86.0.616.0"

const runtimeClientState = `Software\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`

// runtimeDLL returns the installed runtime's client DLL.
func runtimeDLL() (string, error) {
	arch := map[string]string{"amd64": "x64", "arm64": "arm64", "386": "x86"}[runtime.GOARCH]
	if arch == "" {
		return "", fmt.Errorf("webview2: no WebView2 Runtime for %s", runtime.GOARCH)
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, runtimeClientState, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		folder, _, err := k.GetStringValue("EBWebView")
		k.Close()
		if err != nil || folder == "" || !filepath.IsAbs(folder) {
			continue
		}
		dll := filepath.Join(folder, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
		if _, err := os.Stat(dll); err == nil {
			return dll, nil
		}
	}
	return "", errNoRuntime
}

// createEnvironment starts creating the WebView2 environment with its user
// data in dataDir. done runs on this thread with the environment, or an
// error, once the browser process is up.
func createEnvironment(dataDir string, done func(env uintptr, err error)) error {
	path, err := runtimeDLL()
	if err != nil {
		return err
	}
	dll, err := windows.LoadDLL(path)
	if err != nil {
		return fmt.Errorf("webview2: load %s: %w", filepath.Base(path), err)
	}
	create, err := dll.FindProc("CreateWebViewEnvironmentWithOptionsInternal")
	if err != nil {
		return fmt.Errorf("webview2: the installed WebView2 Runtime has no environment entry point: %w", err)
	}
	completed := newHandler(func(hr, env uintptr) uintptr {
		if failed(hr) {
			done(0, hresult("create the WebView2 environment", hr))
			return 0
		}
		call(env, slotAddRef)
		done(env, nil)
		return 0
	})
	folder := wide(dataDir)
	const checkRunningInstance, installedRuntime = 1, 0
	hr, _, _ := create.Call(checkRunningInstance, installedRuntime,
		uintptr(unsafe.Pointer(folder)), uintptr(unsafe.Pointer(defaultOptions)), completed)
	runtime.KeepAlive(folder)
	return hresult("create the WebView2 environment", hr)
}
