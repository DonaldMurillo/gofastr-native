package windows

import (
	"fmt"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type uiaObject struct{ vtable *[58]uintptr }

const (
	uiaRelease     = 2
	uiaFromHandle  = 6
	uiaPattern     = 16
	uiaControlType = 21
	uiaName        = 23
	uiaFocusable   = 27
	uiaInvoke      = 3
	uiaValue       = 4
	uiaReadOnly    = 5
	uiaInvokeID    = 10000
	uiaValueID     = 10002
	uiaButton      = 50000
	uiaEdit        = 50004
	uiaImage       = 50006
)

var freeBSTR = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysFreeString")

func (object *uiaObject) call(method int, args ...uintptr) error {
	result := syscallN(object.vtable[method], append([]uintptr{uintptr(unsafe.Pointer(object))}, args...)...)
	if method != uiaRelease && int32(result) < 0 {
		return fmt.Errorf("UI Automation method %d returned %#08x", method, uint32(result))
	}
	return nil
}

func (object *uiaObject) string(method int) (string, error) {
	var value *uint16
	if err := object.call(method, uintptr(unsafe.Pointer(&value))); err != nil {
		return "", err
	}
	defer freeBSTR.Call(uintptr(unsafe.Pointer(value)))
	return windows.UTF16PtrToString(value), nil
}

func (object *uiaObject) number(method int) (int32, error) {
	var value int32
	err := object.call(method, uintptr(unsafe.Pointer(&value)))
	return value, err
}

func (object *uiaObject) check(name string, kind, focusable int32) error {
	gotName, err := object.string(uiaName)
	if err != nil {
		return err
	}
	gotKind, err := object.number(uiaControlType)
	if err != nil {
		return err
	}
	gotFocusable, err := object.number(uiaFocusable)
	if err != nil {
		return err
	}
	if gotName != name || gotKind != kind || gotFocusable != focusable {
		return fmt.Errorf("UI Automation reported name %q, type %d, focusable %d. Want %q, %d, %d", gotName, gotKind, gotFocusable, name, kind, focusable)
	}
	return nil
}

func (object *uiaObject) pattern(id uintptr) (*uiaObject, error) {
	var pattern *uiaObject
	err := object.call(uiaPattern, id, uintptr(unsafe.Pointer(&pattern)))
	if err == nil && pattern == nil {
		err = fmt.Errorf("UI Automation pattern %d is missing", id)
	}
	return pattern, err
}

// A native UI Automation client runs in a separate apartment while the
// window pumps messages. The client binds to the real Win32 providers.
func checkControlUIA(t *testing.T, w *window, hwnd uintptr, check func(*uiaObject) error) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		hr, _, _ := coInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
		if int32(hr) < 0 {
			result <- fmt.Errorf("initialize UI Automation client: %#08x", uint32(hr))
			return
		}
		defer coUninitialize.Call()
		clsid, _ := windows.GUIDFromString("{ff48dba4-60ef-4201-aa87-54103eef594e}") // CUIAutomation
		iid, _ := windows.GUIDFromString("{30cbe57d-d9d0-452a-ab13-7ac5ac4825ee}")   // IUIAutomation
		var client *uiaObject
		hr, _, _ = coCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&client)))
		if int32(hr) < 0 {
			result <- fmt.Errorf("create UI Automation client: %#08x", uint32(hr))
			return
		}
		defer client.call(uiaRelease)
		var element *uiaObject
		if err := client.call(uiaFromHandle, hwnd, uintptr(unsafe.Pointer(&element))); err != nil {
			result <- err
			return
		}
		defer element.call(uiaRelease)
		result <- check(element)
	}()
	var failure error
	waitFor(t, w, func() bool {
		select {
		case failure = <-result:
			return true
		default:
			return false
		}
	})
	if failure != nil {
		t.Fatal(failure)
	}
}

func assertPassivePhotoUIA(t *testing.T, w *window, hwnd uintptr) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error { return el.check("A green park", uiaImage, 0) })
}

func assertReadOnlyMediaUIA(t *testing.T, w *window, hwnd uintptr) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error {
		if err := el.check("Markdown source", uiaEdit, 1); err != nil {
			return err
		}
		value, err := el.pattern(uiaValueID)
		if err != nil {
			return err
		}
		defer value.call(uiaRelease)
		readOnly, err := value.number(uiaReadOnly)
		if err != nil {
			return err
		}
		text, err := value.string(uiaValue)
		if err != nil {
			return err
		}
		if readOnly == 0 || text != "# Agenda\r\n<em>Plain text</em>" {
			return fmt.Errorf("UI Automation reported read-only %d and text %q", readOnly, text)
		}
		return nil
	})
}

func assertAndInvokeMediaUIA(t *testing.T, w *window, hwnd uintptr, name string) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error {
		if err := el.check(name, uiaButton, 1); err != nil {
			return err
		}
		invoke, err := el.pattern(uiaInvokeID)
		if err != nil {
			return err
		}
		defer invoke.call(uiaRelease)
		return invoke.call(uiaInvoke)
	})
}
