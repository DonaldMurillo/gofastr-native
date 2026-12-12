package mobilehost

import (
	"encoding/json"
	"net/http"

	"github.com/DonaldMurillo/gofastr-native/device/browser"
	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/notifications"
	"github.com/DonaldMurillo/gofastr-native/device/settings"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

type bridgeSnapshot struct {
	Document     string                 `json:"document"`
	ServiceID    string                 `json:"serviceId"`
	Operation    string                 `json:"operation,omitempty"`
	Notification *notifications.Request `json:"notification,omitempty"`
	Clipboard    *sharing.Clipboard     `json:"clipboard,omitempty"`
	Share        *sharing.Request       `json:"share,omitempty"`
	OpenURL      *links.Open            `json:"openURL,omitempty"`
	Browser      *browser.Request       `json:"browser,omitempty"`
	AppSettings  *settings.Request      `json:"appSettings,omitempty"`
}

func androidSnapshotCommand(in BridgeRequest, header http.Header, body []byte, response *FetchResponse) *bridgeSnapshot {
	const actionURL = DefaultOrigin + "/_mobile/actions"
	if in.Navigate || len(in.AndroidSnapshotDocument) != 36 || in.Method != http.MethodPost || in.URL != actionURL || response.URL != actionURL ||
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
		// Once a trusted document submits settlement, it can never use the
		// same admission for another read, even if the result is rejected.
		if command.ServiceID != "" {
			return &bridgeSnapshot{Document: in.AndroidSnapshotDocument, ServiceID: command.ServiceID}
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
		snapshot := &bridgeSnapshot{Document: in.AndroidSnapshotDocument, ServiceID: reply.ServiceID}
		switch {
		case service.Network != nil && service.Network.Operation == network.Status:
			snapshot.Operation = "network-status"
		case service.DeviceInfo != nil && service.DeviceInfo.Operation == deviceinfo.ReadInfo:
			snapshot.Operation = "device-info"
		case service.DeviceInfo != nil && service.DeviceInfo.Operation == deviceinfo.ReadBattery:
			snapshot.Operation = "battery"
		case service.DeviceInfo != nil && service.DeviceInfo.Operation == deviceinfo.ReadLocale:
			snapshot.Operation = "locale"
		case service.DeviceInfo != nil && service.DeviceInfo.Operation == deviceinfo.ReadThermal:
			snapshot.Operation = "thermal"
		case service.Contacts != nil && !service.Contacts.Multiple &&
			len(service.Contacts.Fields) == 1 && service.Contacts.Fields[0] == contacts.Phone:
			snapshot.Operation = "contact-phone"
		case service.Notification != nil && (service.Notification.Operation == notifications.Status ||
			service.Notification.Operation == notifications.Schedule || service.Notification.Operation == notifications.Cancel):
			snapshot.Operation = "reminder-" + service.Notification.Operation
			snapshot.Notification = service.Notification
		case service.Clipboard != nil && service.Clipboard.Operation == sharing.ClipboardRead:
			snapshot.Operation = "clipboard-read"
			snapshot.Clipboard = service.Clipboard
		case service.Clipboard != nil && (service.Clipboard.Operation == "" || service.Clipboard.Operation == sharing.ClipboardWrite):
			snapshot.Operation = "clipboard-write"
			snapshot.Clipboard = service.Clipboard
		case service.Share != nil && len(service.Share.Files) == 0 && service.Share.Text != "":
			snapshot.Operation = "share-text"
			snapshot.Share = service.Share
		case service.OpenURL != nil:
			snapshot.Operation = "open-url"
			snapshot.OpenURL = service.OpenURL
		case service.Browser != nil:
			snapshot.Operation = "browser-open"
			snapshot.Browser = service.Browser
		case service.AppSettings != nil && service.AppSettings.Operation == settings.OpenApp:
			snapshot.Operation = "app-settings-open"
			snapshot.AppSettings = service.AppSettings
		default:
			return nil
		}
		return snapshot
	}
	return nil
}
