package localzone

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>

static CFDataRef gofastr_zone(char *name, CFIndex size, int *offset) {
	CFTimeZoneRef zone = CFTimeZoneCopySystem();
	if (!zone) return NULL;
	if (!CFStringGetCString(CFTimeZoneGetName(zone), name, size, kCFStringEncodingUTF8)) name[0] = 0;
	*offset = (int)CFTimeZoneGetSecondsFromGMT(zone, CFAbsoluteTimeGetCurrent());
	CFDataRef rules = CFTimeZoneGetData(zone);
	if (rules) CFRetain(rules);
	CFRelease(zone);
	return rules;
}

static const void *gofastr_bytes(CFDataRef data) { return CFDataGetBytePtr(data); }
static int gofastr_length(CFDataRef data) { return (int)CFDataGetLength(data); }
static int gofastr_missing(CFDataRef data) { return data == NULL; }
static void gofastr_release(CFDataRef data) { CFRelease(data); }
*/
import "C"

import (
	"time"
	"unsafe"
)

func init() {
	var name [128]C.char
	var offset C.int
	var rules []byte
	data := C.gofastr_zone(&name[0], C.CFIndex(len(name)), &offset)
	if C.gofastr_missing(data) == 0 {
		rules = C.GoBytes(unsafe.Pointer(C.gofastr_bytes(data)), C.gofastr_length(data))
		C.gofastr_release(data)
	}
	time.Local = resolve(C.GoString(&name[0]), rules, int(offset))
}
