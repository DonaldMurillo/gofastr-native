package mobilehost

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type bridgeIOSService struct {
	ServiceID string                   `json:"serviceId"`
	Service   *nativeui.ServiceRequest `json:"service,omitempty"`
}

func iosServiceCommand(origin string, in BridgeRequest, header http.Header, body []byte, response *FetchResponse) *bridgeIOSService {
	actionURL := strings.TrimRight(origin, "/") + "/_mobile/actions"
	if in.Navigate || in.Method != http.MethodPost || in.URL != actionURL || response.URL != actionURL ||
		response.Redirected || response.Status != http.StatusOK || header.Get("X-GoFastr-Mobile-Protocol") != "1" {
		return nil
	}
	var command struct {
		Version   int    `json:"version"`
		Kind      string `json:"kind"`
		RequestID string `json:"requestId"`
		ServiceID string `json:"serviceId"`
	}
	if err := json.Unmarshal(body, &command); err != nil || command.Version != nativeui.ProtocolVersion || command.RequestID == "" {
		return nil
	}
	switch command.Kind {
	case "service-result":
		// Once a trusted document submits settlement, it can never reuse the
		// same admission, even if the result is rejected.
		if command.ServiceID != "" {
			return &bridgeIOSService{ServiceID: command.ServiceID}
		}
	case "complete":
		var reply nativeui.Reply
		if err := json.Unmarshal(response.Body, &reply); err != nil || reply.Version != nativeui.ProtocolVersion ||
			reply.Error != nil || reply.RequestID != command.RequestID || reply.ServiceID == "" ||
			reply.Response == nil || reply.Response.Service == nil {
			return nil
		}
		service := reply.Response.Service
		if err := service.Validate(); err != nil {
			return nil
		}
		if !isIOSWebViewBridgedService(service) {
			return nil
		}
		return &bridgeIOSService{ServiceID: reply.ServiceID, Service: service}
	}
	return nil
}

func isIOSWebViewBridgedService(service *nativeui.ServiceRequest) bool {
	return service.Browser != nil ||
		service.Calendar != nil ||
		service.Location != nil ||
		service.Network != nil ||
		service.DeviceInfo != nil ||
		service.Notification != nil ||
		service.Share != nil ||
		service.Clipboard != nil ||
		service.Contacts != nil ||
		service.Audio != nil
}
