package winhost

import (
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/network"
	"golang.org/x/sys/windows"
)

func TestReadNetworkStatusFromWindows(t *testing.T) {
	if !NetworkStatusAvailable() {
		t.Fatal("COM is unavailable on this Windows system")
	}
	result, err := readNetworkStatus()
	if err != nil {
		t.Fatalf("Network List Manager snapshot: %v", err)
	}
	if err := (network.Request{Operation: network.Status}).Accept(result); err != nil {
		t.Fatalf("contract rejected %+v: %v", result, err)
	}
	t.Logf("snapshot: %+v", result)
	if route, err := defaultRouteInterface(); err != nil {
		t.Logf("no default route: %v", err)
	} else if result.Connected && result.Transport != networkTransport(route) {
		t.Errorf("transport %q, default route %+v", result.Transport, route)
	}
}

func TestServicesInstallNetworkStatus(t *testing.T) {
	owner := func(use func(uintptr)) { use(0) }
	if Services(owner, nil).NetworkStatus != nil {
		t.Fatal("network status was installed without a way to post answers")
	}
	posted := make(chan func(), 1)
	services := Services(owner, func(apply func()) { posted <- apply })
	if services.NetworkStatus == nil {
		t.Fatal("network status was not installed")
	}
	var got network.Result
	var gotErr error
	answered := false
	services.NetworkStatus(func(result network.Result, err error) { got, gotErr, answered = result, err, true })
	select {
	case apply := <-posted:
		apply()
	case <-time.After(2 * networkTimeout):
		t.Fatal("the snapshot never posted an answer")
	}
	if !answered || gotErr != nil {
		t.Fatalf("answered %v, error %v", answered, gotErr)
	}
	if err := (network.Request{Operation: network.Status}).Accept(got); err != nil {
		t.Fatalf("contract rejected %+v: %v", got, err)
	}
}

func TestReadNetworkStatusOnSTAThread(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err {
		case nil, syscall.Errno(windows.S_FALSE):
			defer windows.CoUninitialize()
		default:
			done <- err
			return
		}
		result, err := readNetworkStatus()
		if err != nil {
			done <- err
			return
		}
		done <- (network.Request{Operation: network.Status}).Accept(result)
	}()
	if err := <-done; err != nil {
		t.Fatalf("STA thread snapshot failed: %v", err)
	}
}
