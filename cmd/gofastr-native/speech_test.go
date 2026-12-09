package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"strings"
	"testing"
)

func TestSpeechPurposePackaging(t *testing.T) {
	app := nativeApp(t)
	const key = "NSSpeechRecognitionUsageDescription"
	info, err := render("templates/ios/Info.plist.tmpl", app)
	if err != nil || bytes.Contains(info, []byte(key)) {
		t.Fatalf("unexpected default speech purpose: %s, %v", info, err)
	}
	app.MicrophoneUsage = "Capture the utterance."
	app.SpeechUsage = "Transcribe speech & return text."
	info, err = render("templates/ios/Info.plist.tmpl", app)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "speech purposes", info)
	for _, want := range []string{key, "Transcribe speech &amp; return text.", "NSMicrophoneUsageDescription", app.MicrophoneUsage} {
		if !bytes.Contains(info, []byte(want)) {
			t.Errorf("missing %q in plist", want)
		}
	}
}

func TestSpeechPurposeFlags(t *testing.T) {
	for _, tc := range []struct {
		name, platform, renderer, mic, speech, wantErr string
	}{
		{"UIKit", "ios-sim", "native", "Record one utterance.", "Transcribe speech.", ""},
		{"unconfigured", "ios-sim", "native", "", "", ""},
		{"no microphone", "ios-sim", "native", " ", "Transcribe speech.", "--microphone-usage"},
		{"invalid", "ios-sim", "native", "Record.", "bad\npurpose", "--speech-usage must be"},
		{"WebView", "ios-sim", "webview", "Record.", "Transcribe speech.", "--renderer native"},
		{"Android", "android-emu", "native", "Record.", "Transcribe speech.", "requires iOS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{
				"build", "--platform", tc.platform, "--renderer", tc.renderer,
				"--pkg", "../../examples/speech/speechnative", "--dry-run",
				"--microphone-usage", tc.mic, "--speech-usage", tc.speech,
			}, &stdout, &stderr)
			if tc.wantErr == "" && code != 0 {
				t.Fatalf("build refused: %d %s", code, &stderr)
			}
			if tc.wantErr != "" && (code != 2 || !strings.Contains(stderr.String(), tc.wantErr) || stdout.Len() != 0) {
				t.Fatalf("wrong validation: %d %s %s", code, &stdout, &stderr)
			}
		})
	}
}

// TestSpeechUsageFlagReachesInfoPlist checks the flag end to end: a dropped
// resolveApp assignment would silently turn native dictation off.
func TestSpeechUsageFlagReachesInfoPlist(t *testing.T) {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	f := registerBuildFlags(fs)
	if err := fs.Parse([]string{
		"--platform", "ios-sim", "--renderer", "native", "--pkg", "../../examples/speech/speechnative",
		"--microphone-usage", "Record one utterance.", "--speech-usage", " Transcribe speech. ",
	}); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	a, code := f.resolveApp(&runner{ctx: context.Background(), out: io.Discard}, &stderr)
	if code != 0 {
		t.Fatalf("resolveApp: %d %s", code, &stderr)
	}
	if a.SpeechUsage != "Transcribe speech." {
		t.Fatalf("SpeechUsage = %q", a.SpeechUsage)
	}
	info, err := render("templates/ios/Info.plist.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(info, []byte("<key>NSSpeechRecognitionUsageDescription</key>")) || !bytes.Contains(info, []byte("Transcribe speech.")) {
		t.Fatalf("speech purpose missing from Info.plist:\n%s", info)
	}
}
