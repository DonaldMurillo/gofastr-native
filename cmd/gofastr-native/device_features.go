package main

import (
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

func validateDeviceFeatures(a app, platform string) error {
	isAndroid, isIOS := strings.HasPrefix(platform, "android"), platform == "ios-sim" || platform == "ios-device"
	notAndroidNative := a.Renderer != "native" || !isAndroid
	notIOSNative := a.Renderer != "native" || !isIOS
	if (a.PlayBillingConfig == "") != (a.PlayBillingLibs == "") {
		return errors.New("--play-billing-config and --play-billing-libraries are used together")
	}
	for _, c := range []struct {
		on   bool
		name string
	}{
		{len(a.AndroidBackgroundJobs) > 0, "--android-background-jobs"},
		{a.PlayBillingConfig != "", "Play Billing"},
		{a.AndroidMapConfig != "", "--android-map-config"},
		{a.HealthRationale != "", "--android-health-rationale"},
		{a.AndroidBackgroundAudio, "--android-background-audio"},
		{a.AndroidScreenShare, "--android-screen-share"},
		{a.PictureInPicture, "--picture-in-picture"},
		{a.ARCoreAAR != "", "--arcore-aar"},
		{a.BluetoothLE, "--bluetooth-le"},
		{a.AndroidNFC, "--android-nfc"},
		{a.AndroidSteps, "--android-steps"},
		{a.Contacts, "--contacts"},
	} {
		if c.on && notAndroidNative {
			return errors.New(c.name + " requires Android and --renderer native")
		}
	}
	if a.AndroidDocumentScan && (notAndroidNative || a.CameraUsage == "") {
		return errors.New("--android-document-scan requires native Android with camera access enabled")
	}
	if a.NetworkStatus && platform != "android-emu" {
		return errors.New("--network-status requires Android")
	}
	for _, c := range []struct {
		on   bool
		flag string
	}{{a.AndroidGeofences, "--android-geofences"}, {a.AndroidBackgroundLocation, "--android-background-location"}} {
		if !c.on {
			continue
		}
		if notAndroidNative {
			return errors.New(c.flag + " requires Android and --renderer native")
		}
		if !a.Location || strings.TrimSpace(a.LocationUsage) == "" {
			return errors.New(c.flag + " requires --location and nonempty --location-usage")
		}
	}
	return firstCheckErr(
		checkRule{(a.Location || a.LocationUsage != "") && !isIOS && !isAndroid, "--location is supported only on iOS and Android"},
		checkRule{(a.Location || a.LocationUsage != "") && a.Renderer != "native" && !(a.Renderer == "webview" && isIOS), "location flags require --renderer native"},
		checkRule{!uitext.Plain(a.LocationUsage, 512), "--location-usage must be at most 512 UTF-8 bytes without control characters"},
		checkRule{a.LocationUsage != "" && !a.Location, "--location-usage requires --location"},
		checkRule{a.Location && strings.HasPrefix(platform, "ios") && strings.TrimSpace(a.LocationUsage) == "", "iOS location requires --location-usage for when-in-use authorization"},
		checkRule{a.SignInWithApple && notIOSNative, "--sign-in-with-apple requires the native iOS renderer"},
		checkRule{len(a.IOSPasskeysRPIDs) > 0 && notIOSNative, "--ios-passkeys-rp-id requires the native iOS renderer"},
		checkRule{a.Push && notIOSNative, "--push requires the iOS native renderer"},
		checkRule{a.Calendar && a.Renderer != "native" && !(a.Renderer == "webview" && isIOS), "--calendar requires --renderer native on this platform"},
		checkRule{(a.ReceiveShares || a.SecureStorage || a.Widgets || a.BackgroundRefresh || a.AppGroup != "" || a.BiometricUsage != "") && a.Renderer != "native", "device feature flags require --renderer native"},
		checkRule{a.Calendar && (strings.TrimSpace(a.CalendarUsage) == "" || !uitext.Plain(a.CalendarUsage, 512)), "--calendar requires a plain nonempty --calendar-usage of at most 512 bytes"},
		checkRule{a.BackgroundRefresh && !strings.HasPrefix(platform, "ios") && !isAndroid, "--background-refresh is available on iOS and Android only"},
		checkRule{(a.PushConfig == "") != (a.PushLibraries == ""), "--push-config and --push-libraries are used together"},
		checkRule{a.PushConfig != "" && a.Renderer != "native", "push notifications require --renderer native"},
		checkRule{a.PushConfig != "" && strings.HasPrefix(platform, "ios"), "--push-config and --push-libraries enable Android FCM push; iOS uses --push"},
		checkRule{a.Widgets && a.URLScheme == "", "--widgets requires --url-scheme for widget navigation"},
		checkRule{a.AppGroup != "" && (!strings.HasPrefix(a.AppGroup, "group.") || len(a.AppGroup) > 200 || !appIDRe.MatchString(a.AppGroup)), "--app-group must be a reverse-DNS identifier starting with group."},
		checkRule{platform == "ios-sim" && (a.ReceiveShares || a.Widgets) && a.AppGroup == "", "iOS share and widget extensions require --app-group"},
		checkRule{!uitext.Plain(a.BiometricUsage, 512), "--biometric-usage must be at most 512 UTF-8 bytes without control characters"},
		checkRule{a.BiometricUsage != "" && !a.SecureStorage, "--biometric-usage requires --secure-storage"},
		checkRule{platform == "ios-sim" && a.SecureStorage && a.BiometricUsage == "", "iOS secure storage requires --biometric-usage for Face ID authentication"},
	)
}
