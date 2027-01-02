package main

import (
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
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
		{a.AndroidLocalNetwork, "--android-local-network"},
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
	return cmdflags.FirstCheckErr(append(a.bluetoothLECheckRules(isIOS, isAndroid),
		cmdflags.CheckRule{Bad: (a.Location || a.LocationUsage != "") && !isIOS && !isAndroid, Msg: "--location is supported only on iOS and Android"},
		cmdflags.CheckRule{Bad: (a.Location || a.LocationUsage != "") && a.Renderer != "native" && !(a.Renderer == "webview" && isIOS), Msg: "location flags require --renderer native"},
		cmdflags.CheckRule{Bad: !uitext.Plain(a.LocationUsage, 512), Msg: "--location-usage must be at most 512 UTF-8 bytes without control characters"},
		cmdflags.CheckRule{Bad: a.LocationUsage != "" && !a.Location, Msg: "--location-usage requires --location"},
		cmdflags.CheckRule{Bad: a.Location && strings.HasPrefix(platform, "ios") && strings.TrimSpace(a.LocationUsage) == "", Msg: "iOS location requires --location-usage for when-in-use authorization"},
		cmdflags.CheckRule{Bad: a.SignInWithApple && notIOSNative, Msg: "--sign-in-with-apple requires the native iOS renderer"},
		cmdflags.CheckRule{Bad: a.iosMotionUsageNeedsIOS(notIOSNative), Msg: "--ios-motion-usage requires iOS and --renderer native"},
		cmdflags.CheckRule{Bad: len(a.IOSPasskeysRPIDs) > 0 && notIOSNative, Msg: "--ios-passkeys-rp-id requires the native iOS renderer"},
		cmdflags.CheckRule{Bad: a.iosBackgroundJobsNeedsIOS(notIOSNative), Msg: "--ios-background-jobs requires the native iOS renderer"},
		cmdflags.CheckRule{Bad: a.iosNFCNeedsNative(notIOSNative), Msg: "--ios-nfc requires the native iOS renderer"},
		cmdflags.CheckRule{Bad: a.iosNFCUsageWithoutFlag(), Msg: "--ios-nfc-usage requires --ios-nfc"},
		cmdflags.CheckRule{Bad: a.iosNFCUsageInvalid(), Msg: "--ios-nfc-usage must be at most 512 UTF-8 bytes without control characters"},
		cmdflags.CheckRule{Bad: a.iosNFCMissingUsage(), Msg: "--ios-nfc requires a plain nonempty --ios-nfc-usage of at most 512 bytes"},
		cmdflags.CheckRule{Bad: a.Push && notIOSNative, Msg: "--push requires the iOS native renderer"},
		cmdflags.CheckRule{Bad: a.liveActivitiesNeedsIOS(notIOSNative), Msg: "--live-activities requires the iOS native renderer"},
		cmdflags.CheckRule{Bad: a.liveActivitiesNeedsScheme(), Msg: "--live-activities requires --url-scheme for Live Activity navigation"},
		cmdflags.CheckRule{Bad: a.Calendar && a.Renderer != "native" && !(a.Renderer == "webview" && isIOS), Msg: "--calendar requires --renderer native on this platform"},
		cmdflags.CheckRule{Bad: (a.ReceiveShares || a.SecureStorage || a.Widgets || a.BackgroundRefresh || a.AppGroup != "" || a.BiometricUsage != "") && a.Renderer != "native", Msg: "device feature flags require --renderer native"},
		cmdflags.CheckRule{Bad: a.Calendar && (strings.TrimSpace(a.CalendarUsage) == "" || !uitext.Plain(a.CalendarUsage, 512)), Msg: "--calendar requires a plain nonempty --calendar-usage of at most 512 bytes"},
		cmdflags.CheckRule{Bad: a.BackgroundRefresh && !strings.HasPrefix(platform, "ios") && !isAndroid, Msg: "--background-refresh is available on iOS and Android only"},
		cmdflags.CheckRule{Bad: (a.PushConfig == "") != (a.PushLibraries == ""), Msg: "--push-config and --push-libraries are used together"},
		cmdflags.CheckRule{Bad: a.PushConfig != "" && a.Renderer != "native", Msg: "push notifications require --renderer native"},
		cmdflags.CheckRule{Bad: a.PushConfig != "" && strings.HasPrefix(platform, "ios"), Msg: "--push-config and --push-libraries enable Android FCM push; iOS uses --push"},
		cmdflags.CheckRule{Bad: a.Widgets && a.URLScheme == "", Msg: "--widgets requires --url-scheme for widget navigation"},
		cmdflags.CheckRule{Bad: a.AppGroup != "" && (!strings.HasPrefix(a.AppGroup, "group.") || len(a.AppGroup) > 200 || !appIDRe.MatchString(a.AppGroup)), Msg: "--app-group must be a reverse-DNS identifier starting with group."},
		cmdflags.CheckRule{Bad: platform == "ios-sim" && (a.ReceiveShares || a.Widgets) && a.AppGroup == "", Msg: "iOS share and widget extensions require --app-group"},
		cmdflags.CheckRule{Bad: !uitext.Plain(a.BiometricUsage, 512), Msg: "--biometric-usage must be at most 512 UTF-8 bytes without control characters"},
		cmdflags.CheckRule{Bad: a.BiometricUsage != "" && !a.SecureStorage, Msg: "--biometric-usage requires --secure-storage"},
		cmdflags.CheckRule{Bad: platform == "ios-sim" && a.SecureStorage && a.BiometricUsage == "", Msg: "iOS secure storage requires --biometric-usage for Face ID authentication"},
	)...)
}

func (a app) bluetoothLECheckRules(isIOS, isAndroid bool) []cmdflags.CheckRule {
	return []cmdflags.CheckRule{
		{Bad: (a.BluetoothLE || a.BluetoothUsage != "") && !isIOS && !isAndroid, Msg: "--bluetooth-le is supported only on iOS and Android"},
		{Bad: (a.BluetoothLE || a.BluetoothUsage != "") && a.Renderer != "native", Msg: "--bluetooth-le requires --renderer native"},
		{Bad: !uitext.Plain(a.BluetoothUsage, 512), Msg: "--bluetooth-usage must be at most 512 UTF-8 bytes without control characters"},
		{Bad: a.BluetoothUsage != "" && !a.BluetoothLE, Msg: "--bluetooth-usage requires --bluetooth-le"},
		{Bad: a.BluetoothLE && isIOS && strings.TrimSpace(a.BluetoothUsage) == "", Msg: "iOS Bluetooth LE requires --bluetooth-usage for NSBluetoothAlwaysUsageDescription"},
	}
}

func (a app) hasIOSWidgetExtension() bool { return a.Widgets || a.LiveActivities || a.IOSControls }

func (a app) iosBackgroundJobsNeedsIOS(notIOSNative bool) bool {
	return len(a.IOSBackgroundJobs) > 0 && notIOSNative
}

func (a app) iosMotionUsageNeedsIOS(notIOSNative bool) bool {
	return a.IOSMotionUsage != "" && notIOSNative
}

func (a app) liveActivitiesNeedsIOS(notIOSNative bool) bool { return a.LiveActivities && notIOSNative }

func (a app) liveActivitiesNeedsScheme() bool { return a.LiveActivities && a.URLScheme == "" }

func (a app) iosNFCNeedsNative(notIOSNative bool) bool {
	return (a.IOSNFC || a.IOSNFCUsage != "") && notIOSNative
}

func (a app) iosNFCUsageWithoutFlag() bool { return a.IOSNFCUsage != "" && !a.IOSNFC }

func (a app) iosNFCUsageInvalid() bool { return !uitext.Plain(a.IOSNFCUsage, 512) }

func (a app) iosNFCMissingUsage() bool { return a.IOSNFC && strings.TrimSpace(a.IOSNFCUsage) == "" }
