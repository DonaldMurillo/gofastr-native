package main

import (
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateDeviceFeatures(a app, platform string) error {
	if len(a.AndroidBackgroundJobs) > 0 && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-background-jobs requires Android and --renderer native")
	}
	if (a.PlayBillingConfig == "") != (a.PlayBillingLibs == "") {
		return errors.New("--play-billing-config and --play-billing-libraries are used together")
	}
	if a.PlayBillingConfig != "" && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("Play Billing requires Android and --renderer native")
	}
	if a.AndroidMapConfig != "" && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-map-config requires Android and --renderer native")
	}
	if a.HealthRationale != "" && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-health-rationale requires Android and --renderer native")
	}
	if a.AndroidDocumentScan && (a.Renderer != "native" || !strings.HasPrefix(platform, "android") || a.CameraUsage == "") {
		return errors.New("--android-document-scan requires native Android with camera access enabled")
	}
	if a.AndroidBackgroundAudio && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-background-audio requires Android and --renderer native")
	}
	if a.PictureInPicture && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--picture-in-picture requires Android and --renderer native")
	}
	if a.ARCoreAAR != "" && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--arcore-aar requires Android and --renderer native")
	}
	if a.BluetoothLE && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--bluetooth-le requires Android and --renderer native")
	}
	if a.AndroidNFC && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-nfc requires Android and --renderer native")
	}
	if a.AndroidSteps && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--android-steps requires Android and --renderer native")
	}
	if a.Contacts && (a.Renderer != "native" || !strings.HasPrefix(platform, "android")) {
		return errors.New("--contacts requires Android and --renderer native")
	}
	if a.NetworkStatus && platform != "android-emu" {
		return errors.New("--network-status requires Android")
	}
	if a.AndroidGeofences {
		if a.Renderer != "native" || !strings.HasPrefix(platform, "android") {
			return errors.New("--android-geofences requires Android and --renderer native")
		}
		if !a.Location || strings.TrimSpace(a.LocationUsage) == "" {
			return errors.New("--android-geofences requires --location and nonempty --location-usage")
		}
	}
	if a.AndroidBackgroundLocation {
		if a.Renderer != "native" || !strings.HasPrefix(platform, "android") {
			return errors.New("--android-background-location requires Android and --renderer native")
		}
		if !a.Location || strings.TrimSpace(a.LocationUsage) == "" {
			return errors.New("--android-background-location requires --location and nonempty --location-usage")
		}
	}
	if a.Location || a.LocationUsage != "" {
		iosPlatform := platform == "ios-sim" || platform == "ios-device"
		if !iosPlatform && !strings.HasPrefix(platform, "android") {
			return errors.New("--location is supported only on iOS and Android")
		}
		if a.Renderer != "native" && !(a.Renderer == "webview" && iosPlatform) {
			return errors.New("location flags require --renderer native")
		}
	}
	if !uitext.Plain(a.LocationUsage, 512) {
		return errors.New("--location-usage must be at most 512 UTF-8 bytes without control characters")
	}
	if a.LocationUsage != "" && !a.Location {
		return errors.New("--location-usage requires --location")
	}
	if a.Location && strings.HasPrefix(platform, "ios") && strings.TrimSpace(a.LocationUsage) == "" {
		return errors.New("iOS location requires --location-usage for when-in-use authorization")
	}
	if a.SignInWithApple && (a.Renderer != "native" || platform != "ios-sim" && platform != "ios-device") {
		return errors.New("--sign-in-with-apple requires the native iOS renderer")
	}
	if len(a.IOSPasskeysRPIDs) > 0 && (a.Renderer != "native" || platform != "ios-sim" && platform != "ios-device") {
		return errors.New("--ios-passkeys-rp-id requires the native iOS renderer")
	}
	if a.Push && (a.Renderer != "native" || platform != "ios-sim" && platform != "ios-device") {
		return errors.New("--push requires the iOS native renderer")
	}
	if a.Calendar && a.Renderer != "native" && !(a.Renderer == "webview" && (platform == "ios-sim" || platform == "ios-device")) {
		return errors.New("--calendar requires --renderer native on this platform")
	}
	if (a.ReceiveShares || a.SecureStorage || a.Widgets || a.BackgroundRefresh || a.AppGroup != "" || a.BiometricUsage != "") && a.Renderer != "native" {
		return errors.New("device feature flags require --renderer native")
	}
	if a.Calendar && (strings.TrimSpace(a.CalendarUsage) == "" || !uitext.Plain(a.CalendarUsage, 512)) {
		return errors.New("--calendar requires a plain nonempty --calendar-usage of at most 512 bytes")
	}
	if a.BackgroundRefresh && !strings.HasPrefix(platform, "ios") && !strings.HasPrefix(platform, "android") {
		return errors.New("--background-refresh is available on iOS and Android only")
	}
	if (a.PushConfig == "") != (a.PushLibraries == "") {
		return errors.New("--push-config and --push-libraries are used together")
	}
	if a.PushConfig != "" && a.Renderer != "native" {
		return errors.New("push notifications require --renderer native")
	}
	if a.PushConfig != "" && strings.HasPrefix(platform, "ios") {
		return errors.New("--push-config and --push-libraries enable Android FCM push; iOS uses --push")
	}
	if a.Widgets && a.URLScheme == "" {
		return errors.New("--widgets requires --url-scheme for widget navigation")
	}
	if a.AppGroup != "" && (!strings.HasPrefix(a.AppGroup, "group.") || len(a.AppGroup) > 200 || !appIDRe.MatchString(a.AppGroup)) {
		return errors.New("--app-group must be a reverse-DNS identifier starting with group.")
	}
	if platform == "ios-sim" && (a.ReceiveShares || a.Widgets) && a.AppGroup == "" {
		return errors.New("iOS share and widget extensions require --app-group")
	}
	if !uitext.Plain(a.BiometricUsage, 512) {
		return errors.New("--biometric-usage must be at most 512 UTF-8 bytes without control characters")
	}
	if a.BiometricUsage != "" && !a.SecureStorage {
		return errors.New("--biometric-usage requires --secure-storage")
	}
	if platform == "ios-sim" && a.SecureStorage && a.BiometricUsage == "" {
		return errors.New("iOS secure storage requires --biometric-usage for Face ID authentication")
	}
	return nil
}
