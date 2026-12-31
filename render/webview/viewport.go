package webview

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// viewportCookie carries the window size viewport.js last reported, so a
// page loaded or navigated to after a resize renders for that size. The
// action endpoint does not read it: commands carry their own viewport.
const viewportCookie = "gfw_viewport"

// requestViewport reads the viewport cookie, "<width>x<height>x<scale>x<device>"
// or "<width>x<height>x<scale>x<device>x<tbHeight>x<tbLeading>x<tbTrailing>".
// A missing, oversized or malformed cookie is ignored.
func requestViewport(request *http.Request) (nativeui.Viewport, bool) {
	if request == nil {
		return nativeui.Viewport{}, false
	}
	cookie, err := request.Cookie(viewportCookie)
	if err != nil || len(cookie.Value) > 96 {
		return nativeui.Viewport{}, false
	}
	parts := strings.Split(cookie.Value, "x")
	if len(parts) != 4 && len(parts) != 7 {
		return nativeui.Viewport{}, false
	}
	width, widthErr := strconv.Atoi(parts[0])
	height, heightErr := strconv.Atoi(parts[1])
	scale, scaleErr := strconv.ParseFloat(parts[2], 64)
	if widthErr != nil || heightErr != nil || scaleErr != nil || width <= 0 || height <= 0 {
		return nativeui.Viewport{}, false
	}
	raw := nativeui.Viewport{Width: float64(width), Height: float64(height), Scale: scale, DeviceClass: parts[3]}
	if len(parts) == 7 {
		tbHeight, hErr := strconv.Atoi(parts[4])
		tbLeading, lErr := strconv.Atoi(parts[5])
		tbTrailing, tErr := strconv.Atoi(parts[6])
		if hErr != nil || lErr != nil || tErr != nil || tbHeight < 0 || tbLeading < 0 || tbTrailing < 0 {
			return nativeui.Viewport{}, false
		}
		raw.Titlebar = nativeui.TitlebarInsets{Height: float64(tbHeight), Leading: float64(tbLeading), Trailing: float64(tbTrailing)}
	}
	viewport, err := nativeui.NormalizeViewport(raw)
	if err != nil {
		return nativeui.Viewport{}, false
	}
	return viewport, true
}
