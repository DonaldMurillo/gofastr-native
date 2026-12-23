package localzone

/*
#include <sys/system_properties.h>
#include <time.h>

static int gofastr_zone(char name[PROP_VALUE_MAX]) {
	time_t now = time(NULL);
	struct tm local;
	__system_property_get("persist.sys.timezone", name);
	return localtime_r(&now, &local) ? (int)local.tm_gmtoff : 0;
}
*/
import "C"

import "time"

func init() {
	var name [C.PROP_VALUE_MAX]C.char
	offset := C.gofastr_zone(&name[0])
	time.Local = resolve(C.GoString(&name[0]), nil, int(offset))
}
