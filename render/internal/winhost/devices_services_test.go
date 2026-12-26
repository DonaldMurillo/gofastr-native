package winhost

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestBuildDeviceInfo(t *testing.T) {
	info := buildDeviceInfo(windowsInfoSource{
		Version:      windowsVersion{Major: 10, Minor: 0, Build: 22631},
		Manufacturer: "  Contoso Hardware\nInc. ",
		Model:        "Workstation\x00Pro",
		Locale:       "en-US",
		AppVersion:   "v1.2.3",
	})
	mustErrf(t, (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(deviceinfo.Result{Info: &info}), "contract rejected info %+v", info)
	mustErrIf(t, info.Platform != "windows" || info.APILevel != 0 || info.OSVersion != "10.0.22631" || info.Manufacturer != "Contoso HardwareInc." || info.Model != "WorkstationPro" ||
		info.Locale != "en-US" || info.AppVersion != "v1.2.3",
		"unexpected info: %+v", info)
	sanitized := buildDeviceInfo(windowsInfoSource{
		Manufacturer: "To be filled by O.E.M.",
		Model:        "System Product Name",
		Locale:       "en_US",
		AppVersion:   strings.Repeat("é", 80),
	})
	mustErrf(t, (deviceinfo.Request{Operation: deviceinfo.ReadInfo}).Accept(deviceinfo.Result{Info: &sanitized}), "contract rejected sanitized info %+v", sanitized)
	mustErrIf(t, sanitized.Manufacturer != "" || sanitized.Model != "" || sanitized.Locale != "und" || len(sanitized.AppVersion) > 128, "unexpected sanitized info: %+v", sanitized)
}

func TestBuildBattery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status powerStatus
		want   deviceinfo.Battery
	}{
		{
			name:   "desktop without battery on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x80, BatteryLifePercent: 255, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "desktop without battery even with bogus percent",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x80, BatteryLifePercent: 100, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop charging on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x08 | 0x01, BatteryLifePercent: 72, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 72, State: deviceinfo.Charging, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop discharging with battery saver",
			status: powerStatus{ACLineStatus: 0, BatteryFlag: 0x02, BatteryLifePercent: 18, SystemStatusFlag: 1},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 18, State: deviceinfo.Discharging, PowerSource: deviceinfo.None, PowerSave: true},
		},
		{
			name:   "laptop full on AC",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x01, BatteryLifePercent: 100, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 100, State: deviceinfo.Full, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "laptop plugged in not charging below full",
			status: powerStatus{ACLineStatus: 1, BatteryFlag: 0x01, BatteryLifePercent: 80, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: true, Level: 80, State: deviceinfo.NotCharging, PowerSource: deviceinfo.AC, PowerSave: false},
		},
		{
			name:   "unknown power status",
			status: powerStatus{ACLineStatus: 255, BatteryFlag: 255, BatteryLifePercent: 255, SystemStatusFlag: 0},
			want:   deviceinfo.Battery{LevelKnown: false, Level: 0, State: deviceinfo.UnknownState, PowerSource: deviceinfo.UnknownSource, PowerSave: false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildBattery(tc.status)
			mustErrIf(t, got != tc.want, "buildBattery = %+v, want %+v", got, tc.want)
			mustErrf(t, (deviceinfo.Request{Operation: deviceinfo.ReadBattery}).Accept(deviceinfo.Result{Battery: &got}), "contract rejected battery %+v", got)
		})
	}
	failed := batteryResult(powerStatus{}, false)
	mustErrIf(t, failed.Status != nativeui.EffectFailed || failed.DeviceInfo != nil, "failed battery read = %+v", failed)
}

func TestBuildLocaleAndTimeZone(t *testing.T) {
	t.Run("ICU mapping with region", func(t *testing.T) {
		var seen []string
		got := buildLocale("en-CA", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, DaylightBias: -60, Mode: timeZoneIDDaylight, Valid: true,
		}, func(winID, region string) string {
			seen = append(seen, winID+"@"+region)
			if winID == "Eastern Standard Time" && region == "CA" {
				return "America/Toronto"
			}
			return ""
		})
		mustErrIf(t, got.LanguageTag != "en-CA" || got.TimeZone != "America/Toronto", "locale = %+v, seen = %v", got, seen)
		mustErr(t, (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &got}))
	})
	t.Run("ICU fallback to default region", func(t *testing.T) {
		got := buildLocale("zh-Hant-TW", timeZoneReading{
			KeyName: "Taipei Standard Time", Bias: -480, Mode: timeZoneIDStandard, Valid: true,
		}, func(winID, region string) string {
			if region == "" {
				return "Asia/Taipei"
			}
			return "Etc/Unknown"
		})
		mustErrIf(t, got.LanguageTag != "zh-Hant-TW" || got.TimeZone != "Asia/Taipei", "locale = %+v", got)
	})
	t.Run("GMT offset fallback when ICU unavailable", func(t *testing.T) {
		est := buildLocale("en-US", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, StandardBias: 0, DaylightBias: -60, Mode: timeZoneIDStandard, Valid: true,
		}, nil)
		mustErrIf(t, est.TimeZone != "GMT-05:00", "standard offset = %+v", est)
		edt := buildLocale("en-US", timeZoneReading{
			KeyName: "Eastern Standard Time", Bias: 300, StandardBias: 0, DaylightBias: -60, Mode: timeZoneIDDaylight, Valid: true,
		}, nil)
		mustErrIf(t, edt.TimeZone != "GMT-04:00", "daylight offset = %+v", edt)
		ist := buildLocale("en-IN", timeZoneReading{
			KeyName: "India Standard Time", Bias: -330, Mode: timeZoneIDUnknown, Valid: true,
		}, nil)
		mustErrIf(t, ist.TimeZone != "GMT+05:30", "half-hour offset = %+v", ist)
		for _, sample := range []deviceinfo.Locale{est, edt, ist} {
			mustErrf(t, (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &sample}), "contract rejected %+v", sample)
		}
	})
	t.Run("unknown locale and invalid timezone", func(t *testing.T) {
		got := buildLocale("", timeZoneReading{Mode: timeZoneIDInvalid, Valid: true}, nil)
		mustErrIf(t, got.LanguageTag != "und" || got.TimeZone != "", "unknown locale = %+v", got)
		mustErr(t, (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &got}))
		outOfRange := buildLocale("x-custom", timeZoneReading{Bias: 24 * 60, Mode: timeZoneIDStandard, Valid: true}, nil)
		mustErrIf(t, outOfRange.LanguageTag != "x-custom" || outOfRange.TimeZone != "", "out-of-range timezone = %+v", outOfRange)
		mustErr(t, (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &outOfRange}))
		unread := buildLocale("en-US", timeZoneReading{}, nil)
		mustErrIf(t, unread.LanguageTag != "en-US" || unread.TimeZone != "", "failed timezone read = %+v, want empty TimeZone", unread)
		mustErr(t, (deviceinfo.Request{Operation: deviceinfo.ReadLocale}).Accept(deviceinfo.Result{Locale: &unread}))
	})
}

func TestKeepAwakeFlagsAndOwnerScoping(t *testing.T) {
	if got := keepAwakeFlags(true); got != esContinuous|esDisplayRequired|esSystemRequired {
		t.Fatalf("enabled flags = 0x%x", got)
	}
	if got := keepAwakeFlags(false); got != esContinuous {
		t.Fatalf("release flags = 0x%x", got)
	}
	var calls []uint32
	succeed := true
	record := func(flags uint32) uint32 {
		calls = append(calls, flags)
		if !succeed {
			return 0
		}
		return esContinuous
	}
	var nilGroup *KeepAwakeGroup
	mustErrIf(t, nilGroup.Bind(func(use func(uintptr)) { use(1) })(true) || NewKeepAwakeGroupWith(record).Bind(nil)(true) ||
		NewKeepAwakeGroupWith(nil).Bind(func(use func(uintptr)) { use(1) })(true),
		"nil group or callbacks succeeded")
	group := NewKeepAwakeGroupWith(record)
	var hwnd uintptr
	owner := group.Bind(func(use func(uintptr)) { use(hwnd) })
	mustErrIf(t, owner(true) || len(calls) != 0, "enabling without a live owner HWND succeeded or called Win32: calls=%#x", calls)
	hwnd = 42
	mustErrIf(t, !owner(true) || !owner(true), "enabling with a live owner failed")
	mustErrIf(t, !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired}), "execution state calls after enable = %#x", calls)
	other := group.Bind(func(use func(uintptr)) { use(0) })
	mustErrIf(t, !other(false), "releasing an inactive owner failed")
	mustErrIf(t, !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired}), "inactive owner release cleared thread state: calls=%#x", calls)
	succeed = false
	hwnd = 0
	mustErrIf(t, owner(false), "zero return from SetThreadExecutionState(release) reported success")
	succeed = true
	mustErrIf(t, !owner(false) || !owner(false), "releasing without an HWND failed")
	mustErrIf(t, !slices.Equal(calls, []uint32{esContinuous | esDisplayRequired | esSystemRequired, esContinuous, esContinuous}), "execution state calls = %#x", calls)
	mustErrIf(t, NewKeepAwakeGroupWith(func(uint32) uint32 { return 0 }).Bind(func(use func(uintptr)) { use(42) })(true),
		"zero return from SetThreadExecutionState(enable) reported success")
}

func TestKeepAwakeGroupCloseRetriesOutstandingRelease(t *testing.T) {
	state := esContinuous
	failRelease := false
	group := NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		if flags == esContinuous && failRelease {
			return 0
		}
		previous := state
		state = flags
		return previous
	})
	owner := group.Bind(func(use func(uintptr)) { use(1) })
	mustErrIf(t, !owner(true), "enabling keep-awake failed")
	failRelease = true
	mustErrIf(t, owner(false) || group.Close() || state == esContinuous, "failed releases cleared thread state: %#x", state)
	failRelease = false
	mustErrIf(t, !group.Close() || state != esContinuous, "closing the group left thread state active: %#x", state)
	mustErrIf(t, owner(true) || !owner(false) || state != esContinuous, "closed group changed thread state: %#x", state)
}

type keepAwakeTestSurface struct {
	services nativeframe.DesktopServices
}

func (s *keepAwakeTestSurface) Changed() {}

func (s *keepAwakeTestSurface) Alert(string) {}

func (s *keepAwakeTestSurface) Ask(nativeframe.LeavePrompt, func(string)) {}

func (s *keepAwakeTestSurface) After(time.Duration, func()) func() { return func() {} }

func (s *keepAwakeTestSurface) Present(nativeframe.PresentView, func(string, []string)) {
}

func (s *keepAwakeTestSurface) DesktopServices() nativeframe.DesktopServices { return s.services }

func TestKeepAwakeGroupSharedAcrossControllers(t *testing.T) {
	var outcomes []nativeui.ServiceResult
	makeRoute := func(path, title string) nativeui.Route {
		return nativeui.Route{
			Path: path,
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title: title, Text: title,
					Actions: []nativeui.Action{{ID: "awake", Label: "Keep awake"}, {ID: "sleep", Label: "Allow sleep"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
				},
				"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "awake", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{"awake": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{Announcement: outcome.Message}, nil
			}},
		}
	}
	uiApp, err := nativeui.New("/", makeRoute("/", "Primary"), makeRoute("/secondary", "Secondary"))
	mustErr(t, err)
	rt, err := nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
	mustErr(t, err)
	app := nativeframe.App{
		Name:    "KeepAwake",
		ID:      "dev.example.keepawake",
		Start:   func(string) error { return nil },
		Stop:    func() error { return nil },
		Root:    func() string { return uiApp.Root() },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	renderer := nativeframe.Renderer{
		Name: "win32", Label: "Win32",
		Capabilities: map[nativeui.Capability]nativeui.Support{
			nativeui.CapabilityNavigation:       nativeui.SupportAvailable,
			nativeui.CapabilityEditor:           nativeui.SupportAvailable,
			nativeui.CapabilityDrafts:           nativeui.SupportAvailable,
			nativeui.CapabilityAnnouncement:     nativeui.SupportAvailable,
			nativeui.CapabilityPresentation:     nativeui.SupportAvailable,
			nativeui.CapabilitySheets:           nativeui.SupportAvailable,
			nativeui.CapabilityLive:             nativeui.SupportAvailable,
			nativeui.CapabilitySecondaryWindows: nativeui.SupportAvailable,
		},
	}
	inline := func(work func() func()) { work()() }
	const (
		enableFlags  = esContinuous | esDisplayRequired | esSystemRequired
		releaseFlags = esContinuous
	)
	var calls []uint32
	threadState := releaseFlags
	failRelease := false
	group := NewKeepAwakeGroupWith(func(flags uint32) uint32 {
		calls = append(calls, flags)
		if flags == releaseFlags && failRelease {
			return 0
		}
		previous := threadState
		threadState = flags
		return previous
	})
	hwndA := uintptr(100)
	surfaceA := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndA) }),
	}}
	ctrlA := nativeframe.NewController(renderer, app, surfaceA, inline)
	ctrlA.Start(t.TempDir())
	hwndB := uintptr(200)
	surfaceB := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndB) }),
	}}
	ctrlB := nativeframe.NewController(renderer, app, surfaceB, inline)
	var connectErr error
	ctrlB.Connect("/secondary", func(err error) { connectErr = err })
	mustErrf(t, connectErr, "Connect secondary")
	ctrlA.Action(0, "awake")
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags}), "after enable on A: calls = %#x, want [%#x]", calls, enableFlags)
	ctrlB.Action(0, "awake")
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags}), "after enable on B: calls = %#x, want [%#x]", calls, enableFlags)
	hwndB = 0
	ctrlB.ReleaseKeepAwake()
	mustErr(t, ctrlB.Shutdown())
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags}), "after closing B while A stays awake: calls = %#x, want [%#x]", calls, enableFlags)
	ctrlA.Action(0, "sleep")
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags, releaseFlags}), "after releasing A: calls = %#x, want [%#x %#x]", calls, enableFlags, releaseFlags)
	hwndB2 := uintptr(201)
	surfaceB2 := &keepAwakeTestSurface{services: nativeframe.DesktopServices{
		KeepAwake: group.Bind(func(use func(uintptr)) { use(hwndB2) }),
	}}
	ctrlB2 := nativeframe.NewController(renderer, app, surfaceB2, inline)
	ctrlB2.Connect("/secondary", func(err error) { connectErr = err })
	mustErrf(t, connectErr, "Connect second secondary")
	ctrlB2.Action(0, "awake")
	ctrlA.Action(0, "awake")
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags}), "after re-enabling B2 and A: calls = %#x", calls)
	ctrlA.SetWindowVisible(false)
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags}), "hiding A cleared B2's active keep-awake: calls = %#x", calls)
	hwndB2 = 0
	failRelease = true
	ctrlB2.ReleaseKeepAwake()
	mustErrIf(t, !slices.Equal(calls, []uint32{enableFlags, releaseFlags, enableFlags, releaseFlags}) || threadState != enableFlags,
		"failed automatic release: calls = %#x, thread state = %#x", calls, threadState)
	failRelease = false
	mustErr(t, ctrlB2.Shutdown())
	want := []uint32{enableFlags, releaseFlags, enableFlags, releaseFlags, releaseFlags}
	mustErrIf(t, !slices.Equal(calls, want) || threadState != releaseFlags, "shutdown did not retry B2's failed release: calls = %#x, thread state = %#x", calls, threadState)
	hwndA = 0
	mustErr(t, ctrlA.Shutdown())
	mustErrIf(t, !slices.Equal(calls, want), "Shutdown of inactive A added an extra call: calls = %#x", calls)
	for i, outcome := range outcomes {
		mustErrIf(t, outcome.Status != nativeui.EffectCompleted, "outcome[%d] = %+v, want completed", i, outcome)
	}
}

func TestNetworkProbeStatus(t *testing.T) {
	wifi := networkInterface{Type: ifTypeIEEE80211, PhysicalMedium: ndisMediumNative80211}
	failure := errors.New("unavailable")
	for _, test := range []struct {
		name         string
		connectivity uint32
		connErr      error
		route        networkInterface
		routeErr     error
		cost         uint32
		costErr      error
		want         network.Result
		wantErr      bool
	}{
		{name: "disconnected", connectivity: 0, route: wifi, cost: nlmCostVariable, want: network.Result{Transport: "none"}},
		{name: "no traffic only", connectivity: 0x1 | 0x2, route: wifi, want: network.Result{Transport: "none"}},
		{name: "internet over wifi", connectivity: nlmIPv4Internet | nlmIPv6LocalNetwork, route: wifi, cost: 0x1,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "IPv4 internet only", connectivity: nlmIPv4Internet, route: wifi, cost: 0x1,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "IPv6 internet only", connectivity: nlmIPv6Internet, route: networkInterface{Type: ifTypeEthernet}, cost: 0x1,
			want: network.Result{Connected: true, Transport: "ethernet", Validated: true}},
		{name: "IPv4 local network only", connectivity: nlmIPv4LocalNetwork, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv6 local network only", connectivity: nlmIPv6LocalNetwork, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv4 subnet only", connectivity: nlmIPv4Subnet, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "IPv6 subnet only", connectivity: nlmIPv6Subnet, route: networkInterface{Type: ifTypeEthernet},
			want: network.Result{Connected: true, Transport: "ethernet"}},
		{name: "fixed cost", connectivity: nlmIPv4Internet, route: networkInterface{Type: ifTypeWWANPP}, cost: nlmCostFixed,
			want: network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true}},
		{name: "roaming", connectivity: nlmIPv4Internet, route: networkInterface{Type: ifTypeWWANPP2}, cost: 0x1 | nlmCostRoaming,
			want: network.Result{Connected: true, Transport: "cellular", Metered: true, Validated: true}},
		{name: "over data limit", connectivity: nlmIPv4Internet, route: wifi, cost: nlmCostVariable | nlmCostOverDataLimit,
			want: network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}},
		{name: "over data limit alone", connectivity: nlmIPv4Internet, route: wifi, cost: nlmCostOverDataLimit,
			want: network.Result{Connected: true, Transport: "wifi", Metered: true, Validated: true}},
		{name: "congested is unmetered", connectivity: nlmIPv4Internet, route: wifi, cost: 0x1 | 0x20000,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "route unknown", connectivity: nlmIPv4Internet, routeErr: failure, cost: nlmCostVariable,
			want: network.Result{Connected: true, Transport: "other", Metered: true, Validated: true}},
		{name: "cost unknown", connectivity: nlmIPv4Internet, route: wifi, costErr: failure,
			want: network.Result{Connected: true, Transport: "wifi", Validated: true}},
		{name: "connectivity failure", connErr: failure, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var routed, costed bool
			probe := networkProbe{
				connectivity: func() (uint32, error) { return test.connectivity, test.connErr },
				route:        func() (networkInterface, error) { routed = true; return test.route, test.routeErr },
				cost:         func() (uint32, error) { costed = true; return test.cost, test.costErr },
			}
			got, err := probe.status()
			mustErrIf(t, (err != nil) != test.wantErr || got != test.want, "status() = %+v, %v; want %+v, error %v", got, err, test.want, test.wantErr)
			if err != nil {
				return
			}
			mustErrf(t, (network.Request{Operation: network.Status}).Accept(got), "contract rejected %+v", got)
			mustErrIf(t, !got.Connected && (routed || costed), "a disconnected snapshot looked up the route or cost")
		})
	}
}

func TestNetworkTransport(t *testing.T) {
	for _, test := range []struct {
		route networkInterface
		want  string
	}{
		{networkInterface{Type: ifTypeIEEE80211}, "wifi"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumNative80211}, "wifi"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumWirelessLAN}, "wifi"},
		{networkInterface{Type: ifTypeWWANPP}, "cellular"},
		{networkInterface{Type: ifTypeWWANPP2}, "cellular"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: ndisMediumWirelessWAN}, "cellular"},
		{networkInterface{Type: ifTypePPP, PhysicalMedium: ndisMediumWirelessWAN}, "cellular"},
		{networkInterface{Type: ifTypePPP}, "vpn"},
		{networkInterface{Type: ifTypeTunnel}, "vpn"},
		{networkInterface{Type: ifTypePropVirtual}, "vpn"},
		{networkInterface{Type: ifTypeEthernet, PhysicalMedium: 14}, "ethernet"},
		{networkInterface{Type: 24}, "other"},
		{networkInterface{}, "other"},
	} {
		if got := networkTransport(test.route); got != test.want {
			t.Errorf("networkTransport(%+v) = %q, want %q", test.route, got, test.want)
		}
	}
}

func TestNetworkServiceAnswersOnceThroughPost(t *testing.T) {
	posted := make(chan func(), 2)
	post := func(apply func()) { posted <- apply }
	want := network.Result{Connected: true, Transport: "ethernet", Validated: true}
	reads := 0
	service := networkService(post, func() (network.Result, error) { reads++; return want, nil }, time.Minute)
	var answers []network.Result
	service(func(result network.Result, err error) {
		mustErrLogIf(t, err != nil, "answer error: %v", err)
		answers = append(answers, result)
	})
	mustErrIf(t, len(answers) != 0, "the service answered before posting to the window thread")
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("the service never posted its answer")
	}
	select {
	case <-posted:
		t.Fatal("the service posted twice")
	case <-time.After(50 * time.Millisecond):
	}
	mustErrIf(t, reads != 1 || len(answers) != 1 || answers[0] != want, "reads %d, answers %+v", reads, answers)
}

func TestNetworkServiceReturnsOffThread(t *testing.T) {
	posted := make(chan func(), 2)
	started := make(chan struct{})
	release := make(chan struct{})
	service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
		close(started)
		<-release
		return network.Result{Connected: true, Transport: "ethernet", Validated: true}, nil
	}, 5*time.Second)
	returned := make(chan struct{})
	var got network.Result
	go func() {
		service(func(result network.Result, err error) {
			mustErrLogIf(t, err != nil, "unexpected error: %v", err)
			got = result
		})
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("networkService blocked the caller while the read was in flight")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("networkService never started the read goroutine")
	}
	close(release)
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("networkService never posted after read completed")
	}
	mustErrIf(t, !got.Connected || got.Transport != "ethernet", "unexpected result: %+v", got)
}

func TestNetworkServiceTimesOut(t *testing.T) {
	baseline := runtime.NumGoroutine()
	const runs = 8
	for i := range runs {
		posted := make(chan func(), 2)
		release := make(chan struct{})
		finished := make(chan struct{})
		service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
			defer close(finished)
			<-release
			return network.Result{Connected: true, Transport: "wifi"}, nil
		}, 10*time.Millisecond)
		var got error
		answers := 0
		service(func(_ network.Result, err error) { answers++; got = err })
		select {
		case apply := <-posted:
			apply()
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatalf("run %d: a stuck read never timed out", i)
		}
		close(release)
		<-finished
		if i == 0 {
			select {
			case <-posted:
				t.Fatal("a late read posted a second answer")
			case <-time.After(50 * time.Millisecond):
			}
		}
		mustErrIf(t, answers != 1 || !errors.Is(got, errNetworkTimeout), "run %d: answers %d, error %v", i, answers, got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		runtime.Gosched()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed-out reads leaked goroutines: baseline %d, now %d", baseline, runtime.NumGoroutine())
}

func TestNetworkServiceForwardsErrorOnce(t *testing.T) {
	posted := make(chan func(), 2)
	wantErr := errors.New("network: COM HRESULT 0x80004005")
	service := networkService(func(apply func()) { posted <- apply }, func() (network.Result, error) {
		return network.Result{Connected: true, Transport: "wifi"}, wantErr
	}, time.Minute)
	var gotErr error
	answers := 0
	service(func(_ network.Result, err error) { answers++; gotErr = err })
	select {
	case apply := <-posted:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("error snapshot never posted")
	}
	select {
	case <-posted:
		t.Fatal("error snapshot posted twice")
	case <-time.After(50 * time.Millisecond):
	}
	mustErrIf(t, answers != 1 || !errors.Is(gotErr, wantErr), "answers %d, error %v", answers, gotErr)
}

type fakeSpeechEngine struct {
	mu            sync.Mutex
	voices        []speechVoiceInfo
	voicesErr     error
	selectErr     error
	speakErr      error
	waitErr       error
	selectedVoice int
	voiceSelected bool
	spokenText    string
	spokenFlags   uint32
	speakCalls    int
	purgeFlags    uint32
	purgeCalls    int
	closed        bool
	waitSteps     int
	onWait        func(step int)
}

func (f *fakeSpeechEngine) Voices() ([]speechVoiceInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.voices), f.voicesErr
}

func (f *fakeSpeechEngine) SelectVoice(index int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.selectErr != nil {
		return f.selectErr
	}
	f.selectedVoice = index
	f.voiceSelected = true
	return nil
}

func (f *fakeSpeechEngine) Speak(text string, flags uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.speakCalls++
	f.spokenText = text
	f.spokenFlags = flags
	return f.speakErr
}

func (f *fakeSpeechEngine) Purge(flags uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purgeCalls++
	f.purgeFlags = flags
	return nil
}

func (f *fakeSpeechEngine) WaitUntilDone(time.Duration) (bool, error) {
	f.mu.Lock()
	f.waitSteps++
	step := f.waitSteps
	err := f.waitErr
	hook := f.onWait
	f.mu.Unlock()
	if hook != nil {
		hook(step)
	}
	if err != nil {
		return false, err
	}
	return step >= 2, nil
}

func (f *fakeSpeechEngine) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

func TestRunSpeechRejectsInvalidRequestsBeforeOpeningEngine(t *testing.T) {
	opened := 0
	open := func() (speechEngine, error) {
		opened++
		return &fakeSpeechEngine{}, nil
	}
	for _, req := range []speech.Request{
		{},
		{Operation: speech.Speak, Text: ""},
		{Operation: speech.Speak, Text: " \t\n "},
		{Operation: speech.Speak, Text: strings.Repeat("a", speech.MaxTextBytes+1)},
		{Operation: speech.Speak, Text: "hello\x00world"},
		{Operation: speech.Speak, Text: string([]byte{0xff})},
		{Operation: speech.Speak, Text: "Hello", Language: "en_US"},
		{Operation: speech.Speak, Text: "Hello", Language: "en-"},
		{Operation: speech.Speak, Text: "Hello", Language: strings.Repeat("a", 65)},
		{Operation: speech.Recognize},
		{Operation: speech.Speak, Text: "private", Policy: speech.RequireOnDevice},
	} {
		if err := runSpeech(context.Background(), req, open); err == nil {
			t.Errorf("accepted invalid or unsupported request: %+v", req)
		}
	}
	mustErrIf(t, opened != 0, "invalid requests opened engine %d times", opened)
	if err := runSpeech(context.Background(), speech.Request{Operation: speech.Recognize}, open); !errors.Is(err, ErrSpeechUnavailable) {
		t.Fatalf("recognize error = %v, want ErrSpeechUnavailable", err)
	}
}

func TestSanitizeSpeakFlagsAlwaysSetsNotXMLAndAsync(t *testing.T) {
	raw := spfIsXML | spfIsFilename | spfPersistXML | spfParseSAPI | spfParseSSML
	got := sanitizeSpeakFlags(raw)
	mustErrIf(t, got&spfIsNotXML == 0 || got&spfAsync == 0, "sanitized flags %#x missing SPF_IS_NOT_XML or SPF_ASYNC", got)
	mustErrIf(t, got&(spfIsXML|spfIsFilename|spfPersistXML|spfParseSAPI|spfParseSSML) != 0, "sanitized flags %#x retained XML/filename bits", got)
	const ssmlLike = `<speak version="1.0"><voice name="evil">Hello &amp; welcome</voice></speak>`
	engine := &fakeSpeechEngine{}
	err := runSpeech(context.Background(), speech.Request{Operation: speech.Speak, Text: ssmlLike}, func() (speechEngine, error) { return engine, nil })
	mustErr(t, err)
	mustErrIf(t, engine.spokenText != ssmlLike || engine.spokenFlags&spfIsNotXML == 0 || engine.spokenFlags&spfAsync == 0 ||
		engine.spokenFlags&spfIsXML != 0 || engine.spokenFlags&spfIsFilename != 0 || !engine.closed,
		"unexpected speak call: text=%q flags=%#x closed=%t", engine.spokenText, engine.spokenFlags, engine.closed)
}

func TestRunSpeechCancelsAndPurgesActivePlayback(t *testing.T) {
	cancelledCtx, cancelBefore := context.WithCancel(context.Background())
	cancelBefore()
	opened := 0
	if err := runSpeech(cancelledCtx, speech.Request{Operation: speech.Speak, Text: "Hello"}, func() (speechEngine, error) {
		opened++
		return &fakeSpeechEngine{}, nil
	}); !errors.Is(err, context.Canceled) || opened != 0 {
		t.Fatalf("pre-cancelled context returned %v and opened %d times", err, opened)
	}
	ctx, cancel := context.WithCancel(context.Background())
	engine := &fakeSpeechEngine{
		onWait: func(step int) {
			if step == 1 {
				cancel()
			}
		},
	}
	err := runSpeech(ctx, speech.Request{Operation: speech.Speak, Text: "Long announcement"}, func() (speechEngine, error) { return engine, nil })
	mustErrIf(t, !errors.Is(err, context.Canceled), "cancelled speech returned %v, want context.Canceled", err)
	mustErrIf(t, engine.purgeCalls != 1 || engine.purgeFlags&spfPurgeBeforeSpeak == 0 || engine.purgeFlags&spfAsync == 0 || engine.purgeFlags&spfIsNotXML == 0 || !engine.closed,
		"expected immediate purge with SPF_PURGEBEFORESPEAK and close: calls=%d flags=%#x closed=%t", engine.purgeCalls, engine.purgeFlags, engine.closed)
}

func TestMatchSpeechVoiceAndLanguageSelection(t *testing.T) {
	voices := []speechVoiceInfo{
		{ID: "en-gb", Languages: []string{"en-GB"}},
		{ID: "en-us-alt", Languages: []string{"en-US"}},
		{ID: "en-us-default", Languages: []string{"en-US"}, Default: true},
		{ID: "fr-fr", Languages: []string{"fr-FR"}},
		{ID: "zh-cn", Languages: []string{"zh-CN"}},
		{ID: "zh-tw", Languages: []string{"zh-TW"}},
	}
	for _, tc := range []struct {
		tag    string
		wantID string
		wantOK bool
	}{
		{"en-US", "en-us-default", true},
		{"en-us", "en-us-default", true},
		{"en-GB", "en-gb", true},
		{"en", "en-us-default", true},
		{"en-AU", "en-us-default", true},
		{"fr-CA", "fr-fr", true},
		{"zh-Hans-CN", "zh-cn", true},
		{"zh-Hant-TW", "zh-tw", true},
		{"zh-Hant-HK", "zh-tw", true},
		{"ja-JP", "", false},
	} {
		idx, ok := matchSpeechVoice(tc.tag, voices)
		if ok != tc.wantOK {
			t.Errorf("matchSpeechVoice(%q) ok=%t, want %t", tc.tag, ok, tc.wantOK)
			continue
		}
		if ok && voices[idx].ID != tc.wantID {
			t.Errorf("matchSpeechVoice(%q) = %q, want %q", tc.tag, voices[idx].ID, tc.wantID)
		}
	}
	if idx, ok := matchSpeechVoice("zh-Hant-TW", []speechVoiceInfo{{ID: "zh-cn", Languages: []string{"zh-CN"}}}); ok {
		t.Fatalf("zh-Hant-TW matched incompatible script voice %d", idx)
	}
	engine := &fakeSpeechEngine{voices: voices}
	mustErr(t, runSpeech(context.Background(), speech.Request{Operation: speech.Speak, Text: "Bonjour", Language: "fr-CA"}, func() (speechEngine, error) {
		return engine, nil
	}))
	mustErrIf(t, !engine.voiceSelected || voices[engine.selectedVoice].ID != "fr-fr", "selected voice = (%t, %d), want fr-fr", engine.voiceSelected, engine.selectedVoice)
	unsupported := &fakeSpeechEngine{voices: voices}
	if err := runSpeech(context.Background(), speech.Request{Operation: speech.Speak, Text: "こんにちは", Language: "ja-JP"}, func() (speechEngine, error) {
		return unsupported, nil
	}); !errors.Is(err, ErrSpeechLanguageUnsupported) || unsupported.speakCalls != 0 || !unsupported.closed {
		t.Fatalf("unsupported language returned %v, speakCalls=%d, closed=%t", err, unsupported.speakCalls, unsupported.closed)
	}
}

func TestParseSAPILanguageIDs(t *testing.T) {
	got := parseSAPILanguageIDs(" 409 ; 809 ; ; invalid ; 0 ; 40C ")
	want := []uint32{0x409, 0x809, 0x40c}
	mustErrIf(t, !slices.Equal(got, want), "parseSAPILanguageIDs = %x, want %x", got, want)
}

func TestSpeechErrorAndOutcomeMapping(t *testing.T) {
	if err := mapSpeechCOMError("Speak", 0x800704c7); !errors.Is(err, context.Canceled) {
		t.Fatalf("ERROR_CANCELLED mapped to %v", err)
	}
	for _, hr := range []uint32{0x80040154, 0x80040111, 0x8004503a} {
		if err := mapSpeechCOMError("Create", hr); !errors.Is(err, ErrSpeechUnavailable) {
			t.Fatalf("HRESULT %#08x mapped to %v, want ErrSpeechUnavailable", hr, err)
		}
	}
	if err := mapSpeechCOMError("Speak", 0x80004005); errors.Is(err, ErrSpeechUnavailable) || errors.Is(err, context.Canceled) || err == nil {
		t.Fatalf("E_FAIL mapped unexpectedly to %v", err)
	}
	for _, tc := range []struct {
		err  error
		want nativeui.EffectStatus
	}{
		{nil, nativeui.EffectCompleted},
		{context.Canceled, nativeui.EffectCancelled},
		{context.DeadlineExceeded, nativeui.EffectFailed},
		{ErrSpeechLanguageUnsupported, nativeui.EffectUnsupported},
		{ErrSpeechUnavailable, nativeui.EffectUnsupported},
		{errors.New("audio device busy"), nativeui.EffectFailed},
	} {
		outcome := SpeechOutcome(tc.err)
		mustErrLogIf(t, outcome.Status != tc.want || outcome.Transcript != "" || outcome.Message == "",
			"SpeechOutcome(%v) = %+v, want status %s with empty transcript", tc.err, outcome, tc.want)
	}
}

func TestSpeechSpeakerWaitsForCancelledPlaybackToReleaseVoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, cancelFirst := context.WithCancel(t.Context())
		var workers sync.WaitGroup
		var started []string
		var released bool
		releaseVoice := make(chan struct{})
		defer func() {
			cancelFirst()
			close(releaseVoice)
		}()
		speaker := SpeechSpeakerWith(t.Context(), &workers, nil, func(ctx context.Context, request speech.Request) error {
			started = append(started, request.Text)
			if request.Text == "First" {
				<-ctx.Done()
				<-releaseVoice
				return ctx.Err()
			}
			mustErrLogIf(t, !released, "second utterance started before the cancelled voice was released")
			return nil
		})
		firstResult := make(chan nativeui.ServiceResult, 1)
		speaker(first, speech.Request{Operation: speech.Speak, Text: "First"}, func(result nativeui.ServiceResult) { firstResult <- result })
		synctest.Wait()
		mustErrIf(t, len(started) != 1 || started[0] != "First", "first utterance never started: %v", started)
		cancelFirst()
		synctest.Wait()
		secondResult := make(chan nativeui.ServiceResult, 1)
		speaker(t.Context(), speech.Request{Operation: speech.Speak, Text: "Second"}, func(result nativeui.ServiceResult) { secondResult <- result })
		synctest.Wait()
		mustErrIf(t, len(started) != 1, "playback overlapped cancellation cleanup: %v", started)
		released = true
		releaseVoice <- struct{}{}
		workers.Wait()
		if result := <-firstResult; result.Status != nativeui.EffectCancelled {
			t.Fatalf("first result = %+v, want cancelled", result)
		}
		if result := <-secondResult; result.Status != nativeui.EffectCompleted || len(started) != 2 || started[1] != "Second" {
			t.Fatalf("second playback did not finish: started=%v result=%+v", started, result)
		}
	})
}

func TestSpeechSpeakerLifetimeCancelWaitAndPost(t *testing.T) {
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	defer cancelLifetime()
	var workers sync.WaitGroup
	posted := make(chan func(), 1)
	started := make(chan struct{})
	release := make(chan struct{})
	var workerFinished atomic.Bool
	speaker := SpeechSpeakerWith(lifetime, &workers, func(fn func()) {
		posted <- fn
	}, func(ctx context.Context, req speech.Request) error {
		mustErrLogIf(t, req.Text != "Hello", "unexpected request text: %q", req.Text)
		close(started)
		<-ctx.Done()
		<-release
		workerFinished.Store(true)
		return ctx.Err()
	})
	var answered atomic.Bool
	var gotOutcome nativeui.ServiceResult
	speaker(context.Background(), speech.Request{Operation: speech.Speak, Text: "Hello"}, func(outcome nativeui.ServiceResult) {
		gotOutcome = outcome
		answered.Store(true)
	})
	<-started
	waitDone := make(chan struct{})
	go func() {
		workers.Wait()
		close(waitDone)
	}()
	cancelLifetime()
	select {
	case <-waitDone:
		t.Fatal("workers.Wait returned before speech worker finished")
	case <-time.After(30 * time.Millisecond):
	}
	mustErrIf(t, answered.Load(), "answer ran before worker finished and before post drained")
	close(release)
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("workers.Wait did not return after worker finished")
	}
	mustErrIf(t, !workerFinished.Load(), "workers.Wait returned before worker recorded completion")
	mustErrIf(t, answered.Load(), "answer bypassed post")
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("speaker did not post answer callback")
	}
	if !answered.Load() || gotOutcome.Status != nativeui.EffectCancelled || gotOutcome.Transcript != "" {
		t.Fatalf("unexpected posted outcome: answered=%t outcome=%+v", answered.Load(), gotOutcome)
	}
}

func TestSpeechSpeakerPostsSuccessAndSupportsDirectAnswer(t *testing.T) {
	var workers sync.WaitGroup
	posted := make(chan func(), 1)
	speaker := SpeechSpeakerWith(context.Background(), &workers, func(fn func()) {
		posted <- fn
	}, func(_ context.Context, req speech.Request) error {
		if req.Language != "fr-FR" {
			return errors.New("wrong language")
		}
		return nil
	})
	var got nativeui.ServiceResult
	speaker(context.Background(), speech.Request{Operation: speech.Speak, Text: "Bonjour", Language: "fr-FR"}, func(outcome nativeui.ServiceResult) { got = outcome })
	workers.Wait()
	mustErrIf(t, got.Status != "", "answer ran before posted callback executed: %+v", got)
	(<-posted)()
	mustErrIf(t, got.Status != nativeui.EffectCompleted, "posted outcome = %+v, want completed", got)
	done := make(chan nativeui.ServiceResult, 1)
	direct := SpeechSpeakerWith(context.Background(), &workers, nil, func(context.Context, speech.Request) error { return ErrSpeechLanguageUnsupported })
	direct(context.Background(), speech.Request{Operation: speech.Speak, Text: "Test"}, func(outcome nativeui.ServiceResult) { done <- outcome })
	workers.Wait()
	if outcome := <-done; outcome.Status != nativeui.EffectUnsupported {
		t.Fatalf("direct outcome = %+v, want unsupported", outcome)
	}
}
