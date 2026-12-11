package nativeframe

import (
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// networkStatus settles a one-shot network snapshot request.
func (services DesktopServices) networkStatus(request network.Request, answer func(nativeui.ServiceResult)) {
	if services.NetworkStatus == nil {
		answer(nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Network status is unavailable in this window."})
		return
	}
	services.NetworkStatus(func(result network.Result, err error) { answer(networkOutcome(request, result, err)) })
}

func networkOutcome(request network.Request, result network.Result, err error) nativeui.ServiceResult {
	if err != nil || request.Accept(result) != nil {
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "Could not read the network status."}
	}
	message := "No network connection."
	if result.Connected {
		message = "Connected to a network."
	}
	return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: message, Network: &result}
}
