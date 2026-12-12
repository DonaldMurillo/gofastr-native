// Package deviceinfo describes device information, battery, thermal and locale snapshots.
package deviceinfo

import (
	"errors"
	"regexp"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type Operation string

const (
	ReadInfo    Operation = "info"
	ReadBattery Operation = "battery"
	ReadLocale  Operation = "locale"
	ReadThermal Operation = "thermal"
)

// ObserveBattery identifies battery subscription support in renderer contracts.
// Subscribe through nativeui.AppEvents. Use ReadBattery for a one-shot Request.
const ObserveBattery = "observe-battery"

// ObserveLocale identifies locale and time zone subscription support in renderer
// contracts. Subscribe through nativeui.AppEvents. Use ReadLocale for a one-shot Request.
const ObserveLocale = "observe-locale"

// ObserveThermal identifies thermal subscription support in renderer contracts.
// Subscribe through nativeui.AppEvents. Use ReadThermal for a one-shot Request.
const ObserveThermal = "observe-thermal"

type Request struct {
	Operation Operation `json:"operation"`
}

type Info struct {
	Platform     string `json:"platform"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	OSVersion    string `json:"osVersion"`
	APILevel     int    `json:"apiLevel"`
	Locale       string `json:"locale"`
	AppVersion   string `json:"appVersion"`
}

type State string

const (
	Charging     State = "charging"
	Discharging  State = "discharging"
	Full         State = "full"
	NotCharging  State = "not_charging"
	UnknownState State = "unknown"
)

type PowerSource string

const (
	AC            PowerSource = "ac"
	USB           PowerSource = "usb"
	Wireless      PowerSource = "wireless"
	None          PowerSource = "none"
	UnknownSource PowerSource = "unknown"
)

type Battery struct {
	LevelKnown  bool        `json:"levelKnown"`
	Level       int         `json:"level"`
	State       State       `json:"state"`
	PowerSource PowerSource `json:"powerSource"`
	PowerSave   bool        `json:"powerSave"`
}

// Locale is the primary language of the activity and the system time zone.
// LanguageTag is a BCP 47 tag ("und" when unknown). TimeZone is a zone ID
// such as "America/New_York" or "GMT+05:30", or empty when unknown.
type Locale struct {
	LanguageTag string `json:"languageTag"`
	TimeZone    string `json:"timeZone"`
}

// ThermalPressure describes the device's overall thermal throttling status.
type ThermalPressure string

const (
	ThermalUnknown   ThermalPressure = "unknown"
	ThermalNone      ThermalPressure = "none"
	ThermalLight     ThermalPressure = "light"
	ThermalModerate  ThermalPressure = "moderate"
	ThermalSevere    ThermalPressure = "severe"
	ThermalCritical  ThermalPressure = "critical"
	ThermalEmergency ThermalPressure = "emergency"
	ThermalShutdown  ThermalPressure = "shutdown"
)

type Thermal struct {
	Pressure ThermalPressure `json:"pressure"`
}

type Result struct {
	Info    *Info    `json:"info,omitempty"`
	Battery *Battery `json:"battery,omitempty"`
	Locale  *Locale  `json:"locale,omitempty"`
	Thermal *Thermal `json:"thermal,omitempty"`
}

var localePattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)
var privateLanguageTagPattern = regexp.MustCompile(`^[xX](-[A-Za-z0-9]{1,8})+$`)
var timeZonePattern = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_.+-]*(/[A-Za-z][A-Za-z0-9_.+-]*)*|GMT[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func (request Request) Validate() error {
	switch request.Operation {
	case ReadInfo, ReadBattery, ReadThermal, ReadLocale:
		return nil
	default:
		return errors.New("deviceinfo: unknown operation")
	}
}

func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if (request.Operation == ReadInfo) != (result.Info != nil) ||
		(request.Operation == ReadBattery) != (result.Battery != nil) ||
		(request.Operation == ReadThermal) != (result.Thermal != nil) ||
		(request.Operation == ReadLocale) != (result.Locale != nil) {
		return errors.New("deviceinfo: result must match the requested snapshot")
	}
	if info := result.Info; info != nil {
		for _, value := range []string{info.Platform, info.Manufacturer, info.Model, info.OSVersion, info.Locale, info.AppVersion} {
			if !uitext.Plain(value, 128) {
				return errors.New("deviceinfo: invalid info text")
			}
		}
		if (info.Platform != "android" && info.Platform != "ios" && info.Platform != "windows") || info.APILevel < 0 || (info.Platform != "android" && info.APILevel != 0) || !localePattern.MatchString(info.Locale) {
			return errors.New("deviceinfo: invalid platform, API level or locale")
		}
	}
	if battery := result.Battery; battery != nil {
		if battery.Level < 0 || battery.Level > 100 || (!battery.LevelKnown && battery.Level != 0) {
			return errors.New("deviceinfo: invalid battery level")
		}
		switch battery.State {
		case Charging, Discharging, Full, NotCharging, UnknownState:
		default:
			return errors.New("deviceinfo: invalid battery state")
		}
		switch battery.PowerSource {
		case AC, USB, Wireless, None, UnknownSource:
		default:
			return errors.New("deviceinfo: invalid power source")
		}
	}
	if locale := result.Locale; locale != nil {
		if len(locale.LanguageTag) > 128 || !(localePattern.MatchString(locale.LanguageTag) || privateLanguageTagPattern.MatchString(locale.LanguageTag)) {
			return errors.New("deviceinfo: invalid language tag")
		}
		if zone := locale.TimeZone; zone != "" && (len(zone) > 128 || zone == "Etc/Unknown" || !timeZonePattern.MatchString(zone)) {
			return errors.New("deviceinfo: invalid time zone ID")
		}
	}
	if thermal := result.Thermal; thermal != nil {
		switch thermal.Pressure {
		case ThermalUnknown, ThermalNone, ThermalLight, ThermalModerate,
			ThermalSevere, ThermalCritical, ThermalEmergency, ThermalShutdown:
		default:
			return errors.New("deviceinfo: invalid thermal pressure")
		}
	}
	return nil
}
