package desktop

import (
	"testing"
	"unsafe"
)

func TestWindowsGPUSecureTextProviderWithholdsValue(t *testing.T) {
	w, _ := newIMETestWindow(t, func() Node {
		return TextInput("sample", Field{Label: "Sample", Value: "secret fixture", secure: true, Change: func(string) {}})
	})
	provider := accNewTestProvider(w.accDefaultActions())
	provider.Publish(w.scene.accSnapshot())
	object := provider.objs[accID("sample", -1)]
	if object == nil {
		t.Fatal("the secure field is absent from UI Automation")
	}
	var flag, property accVariant
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropIsPassword, unsafe.Pointer(&flag))
	accCbSimpleProp(unsafe.Pointer(&object.simple), accPropValue, unsafe.Pointer(&property))
	var value uintptr
	if flag != accVarBool(true) || property.VT != 0 || accCbValueValue(unsafe.Pointer(&object.value), unsafe.Pointer(&value)) != accHRNotSupported || value != 0 {
		t.Fatal("the UI Automation provider exposed a password value")
	}
}
