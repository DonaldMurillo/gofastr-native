package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidReminderManifest(t *testing.T) {
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"SCHEDULE_EXACT_ALARM", "USE_EXACT_ALARM"} {
		if bytes.Contains(manifest, []byte(forbidden)) {
			t.Errorf("reminder manifest requests %s", forbidden)
		}
	}
}

func TestAndroidReminderProvider(t *testing.T) {
	receiver, err := renderandroid.Sources.ReadFile("ReminderReceiver.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/ReminderProviderFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the production receiver and permission dispatch against controlled
	// clocks, alarm and notification managers. The SDK check compiles the real types.
	_, receiverBody, found := strings.Cut(string(receiver), "public final class ReminderReceiver")
	if !found {
		t.Fatal("missing Android reminder receiver")
	}
	source := strings.Replace(string(fixture), "    // Receiver", "    static final class ReminderReceiver"+receiverBody, 1)
	source = strings.Replace(source, "    // Service", androidJavaSection(t, string(services), "    private void notification(", "    private void push("), 1)
	source = strings.Replace(source, "        // Permission result", androidJavaSection(t, string(services), "        if((code!=CAMERA", "\n    }"), 1)
	runAndroidJavaFixture(t, "ReminderProviderFixture", source)
}
