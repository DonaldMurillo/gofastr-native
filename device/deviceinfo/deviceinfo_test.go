package deviceinfo

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRequestPolicy(t *testing.T) {
	for _, operation := range []Operation{ReadInfo, ReadBattery, ReadThermal, ReadLocale} {
		if err := (Request{Operation: operation}).Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, operation := range []Operation{"", "status", "subscribe", ObserveBattery, ObserveThermal, ObserveLocale} {
		if (Request{Operation: operation}).Validate() == nil {
			t.Fatalf("accepted %q", operation)
		}
	}
}

func TestThermalResultPolicy(t *testing.T) {
	request := Request{ReadThermal}
	for _, pressure := range []ThermalPressure{ThermalUnknown, ThermalNone, ThermalLight,
		ThermalModerate, ThermalSevere, ThermalCritical, ThermalEmergency, ThermalShutdown} {
		result := Result{Thermal: &Thermal{Pressure: pressure}}
		wire, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Result
		if err := json.Unmarshal(wire, &decoded); err != nil {
			t.Fatal(err)
		}
		if err := request.Accept(decoded); err != nil || decoded.Thermal.Pressure != pressure {
			t.Fatalf("thermal result %s: %v", wire, err)
		}
	}
	for _, result := range []Result{
		{}, {Thermal: &Thermal{}}, {Thermal: &Thermal{Pressure: "hot"}},
		{Thermal: &Thermal{Pressure: ThermalNone}, Info: &Info{}},
		{Thermal: &Thermal{Pressure: ThermalNone}, Battery: &Battery{}},
	} {
		if request.Accept(result) == nil {
			t.Fatalf("accepted invalid thermal result: %+v", result)
		}
	}
}

func TestResultPolicy(t *testing.T) {
	info := Info{Platform: "android", Manufacturer: "Google", Model: "Pixel", OSVersion: "14", APILevel: 34, Locale: "en-US"}
	battery := Battery{State: UnknownState, PowerSource: UnknownSource}
	for _, test := range []struct {
		request Request
		result  Result
	}{
		{Request{ReadInfo}, Result{Info: &info}},
		{Request{ReadInfo}, Result{Info: &Info{Platform: "ios", Locale: "zh-Hant-TW"}}},
		{Request{ReadInfo}, Result{Info: &Info{Platform: "windows", Manufacturer: "Contoso", Model: "Workstation", OSVersion: "10.0.22631", Locale: "en-US", AppVersion: "1.0.0"}}},
		{Request{ReadInfo}, Result{Info: &Info{Platform: "windows", Locale: "und"}}},
		{Request{ReadBattery}, Result{Battery: &battery}},
		{Request{ReadBattery}, Result{Battery: &Battery{State: UnknownState, PowerSource: AC}}},
		{Request{ReadBattery}, Result{Battery: &Battery{LevelKnown: true, Level: 100, State: Full, PowerSource: AC}}},
	} {
		if err := test.request.Accept(test.result); err != nil {
			t.Fatal(err)
		}
	}
	for _, op := range []Operation{ReadInfo, ReadBattery, "invalid"} {
		for _, result := range []Result{{}, {Info: &info, Battery: &battery}} {
			if (Request{op}).Accept(result) == nil {
				t.Fatalf("accepted %s %+v", op, result)
			}
		}
	}
	if (Request{ReadInfo}).Accept(Result{Battery: &battery}) == nil || (Request{ReadBattery}).Accept(Result{Info: &info}) == nil {
		t.Fatal("accepted wrong snapshot")
	}
	for _, mutate := range []func(*Info){
		func(i *Info) { i.Platform = "web" }, func(i *Info) { i.APILevel = -1 }, func(i *Info) { i.Platform = "ios" },
		func(i *Info) { i.Platform = "windows" },
		func(i *Info) { i.Model = "bad\nmodel" }, func(i *Info) { i.AppVersion = strings.Repeat("a", 129) },
		func(i *Info) { i.Locale = "" }, func(i *Info) { i.Locale = "en_US" }, func(i *Info) { i.Manufacturer = "\x00" },
	} {
		bad := info
		mutate(&bad)
		if (Request{ReadInfo}).Accept(Result{Info: &bad}) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	for _, bad := range []Battery{
		{Level: -1, State: UnknownState, PowerSource: None}, {LevelKnown: true, Level: 101, State: Full, PowerSource: AC},
		{Level: 42, State: Charging, PowerSource: USB}, {State: "", PowerSource: None}, {State: Discharging, PowerSource: "solar"},
	} {
		if (Request{ReadBattery}).Accept(Result{Battery: &bad}) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	for _, state := range []State{Charging, Discharging, Full, NotCharging, UnknownState} {
		for _, source := range []PowerSource{AC, USB, Wireless, None, UnknownSource} {
			if err := (Request{ReadBattery}).Accept(Result{Battery: &Battery{LevelKnown: true, State: state, PowerSource: source}}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestWirePreservesZeroAndFalse(t *testing.T) {
	encoded, _ := json.Marshal(Result{Battery: &Battery{State: UnknownState, PowerSource: None}})
	if string(encoded) != `{"battery":{"levelKnown":false,"level":0,"state":"unknown","powerSource":"none","powerSave":false}}` {
		t.Fatal(string(encoded))
	}
	var decoded Result
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if err := (Request{ReadBattery}).Accept(decoded); err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(Info{Platform: "ios", Locale: "en"})
	if !strings.Contains(string(encoded), `"apiLevel":0`) || !strings.Contains(string(encoded), `"appVersion":""`) {
		t.Fatal(string(encoded))
	}
}

func TestLocaleSnapshot(t *testing.T) {
	request := Request{Operation: ReadLocale}
	for _, snapshot := range []Locale{
		{LanguageTag: "zh-Hant-TW", TimeZone: "America/Argentina/Buenos_Aires"},
		{LanguageTag: "en-US-u-ca-gregory", TimeZone: "Etc/GMT+5"},
		{LanguageTag: "x-private", TimeZone: "GMT+05:30"},
		{LanguageTag: "und", TimeZone: "UTC"},
		{LanguageTag: "fr-CA"},
		{LanguageTag: "und"},
	} {
		if err := request.Accept(Result{Locale: &snapshot}); err != nil {
			t.Errorf("rejected %+v: %v", snapshot, err)
		}
	}
	for _, snapshot := range []Locale{
		{}, {LanguageTag: "en_US", TimeZone: "UTC"}, {LanguageTag: "en-"}, {LanguageTag: "x"},
		{LanguageTag: "en" + strings.Repeat("-abcd", 26)},
		{LanguageTag: "en", TimeZone: "Etc/Unknown"}, {LanguageTag: "en", TimeZone: "../UTC"},
		{LanguageTag: "en", TimeZone: "America//New_York"}, {LanguageTag: "en", TimeZone: "UTC\n"},
		{LanguageTag: "en", TimeZone: "GMT+24:00"}, {LanguageTag: "en", TimeZone: strings.Repeat("a", 129)},
	} {
		if request.Accept(Result{Locale: &snapshot}) == nil {
			t.Errorf("accepted %+v", snapshot)
		}
	}
	unknown := Locale{LanguageTag: "und"}
	for _, result := range []Result{{}, {Info: &Info{}}, {Locale: &unknown, Battery: &Battery{}}} {
		if request.Accept(result) == nil {
			t.Errorf("accepted mismatched result %+v", result)
		}
	}
	if (Request{Operation: ReadInfo}).Accept(Result{Locale: &unknown}) == nil {
		t.Fatal("accepted locale snapshot as device info")
	}
	encoded, err := json.Marshal(Result{Locale: &unknown})
	if err != nil || string(encoded) != `{"locale":{"languageTag":"und","timeZone":""}}` {
		t.Fatalf("unknown locale snapshot = %s, %v", encoded, err)
	}
}
