package winhost

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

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
	if opened != 0 {
		t.Fatalf("invalid requests opened engine %d times", opened)
	}
	if err := runSpeech(context.Background(), speech.Request{Operation: speech.Recognize}, open); !errors.Is(err, ErrSpeechUnavailable) {
		t.Fatalf("recognize error = %v, want ErrSpeechUnavailable", err)
	}
}

func TestSanitizeSpeakFlagsAlwaysSetsNotXMLAndAsync(t *testing.T) {
	raw := spfIsXML | spfIsFilename | spfPersistXML | spfParseSAPI | spfParseSSML
	got := sanitizeSpeakFlags(raw)
	if got&spfIsNotXML == 0 || got&spfAsync == 0 {
		t.Fatalf("sanitized flags %#x missing SPF_IS_NOT_XML or SPF_ASYNC", got)
	}
	if got&(spfIsXML|spfIsFilename|spfPersistXML|spfParseSAPI|spfParseSSML) != 0 {
		t.Fatalf("sanitized flags %#x retained XML/filename bits", got)
	}

	const ssmlLike = `<speak version="1.0"><voice name="evil">Hello &amp; welcome</voice></speak>`
	engine := &fakeSpeechEngine{}
	err := runSpeech(context.Background(), speech.Request{Operation: speech.Speak, Text: ssmlLike}, func() (speechEngine, error) {
		return engine, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if engine.spokenText != ssmlLike || engine.spokenFlags&spfIsNotXML == 0 || engine.spokenFlags&spfAsync == 0 ||
		engine.spokenFlags&spfIsXML != 0 || engine.spokenFlags&spfIsFilename != 0 || !engine.closed {
		t.Fatalf("unexpected speak call: text=%q flags=%#x closed=%t", engine.spokenText, engine.spokenFlags, engine.closed)
	}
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
	err := runSpeech(ctx, speech.Request{Operation: speech.Speak, Text: "Long announcement"}, func() (speechEngine, error) {
		return engine, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled speech returned %v, want context.Canceled", err)
	}
	if engine.purgeCalls != 1 || engine.purgeFlags&spfPurgeBeforeSpeak == 0 || engine.purgeFlags&spfAsync == 0 || engine.purgeFlags&spfIsNotXML == 0 || !engine.closed {
		t.Fatalf("expected immediate purge with SPF_PURGEBEFORESPEAK and close: calls=%d flags=%#x closed=%t", engine.purgeCalls, engine.purgeFlags, engine.closed)
	}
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

	// Incompatible script (zh-Hant requested with only zh-CN installed) must not match.
	if idx, ok := matchSpeechVoice("zh-Hant-TW", []speechVoiceInfo{{ID: "zh-cn", Languages: []string{"zh-CN"}}}); ok {
		t.Fatalf("zh-Hant-TW matched incompatible script voice %d", idx)
	}

	engine := &fakeSpeechEngine{voices: voices}
	if err := runSpeech(context.Background(), speech.Request{Operation: speech.Speak, Text: "Bonjour", Language: "fr-CA"}, func() (speechEngine, error) {
		return engine, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !engine.voiceSelected || voices[engine.selectedVoice].ID != "fr-fr" {
		t.Fatalf("selected voice = (%t, %d), want fr-fr", engine.voiceSelected, engine.selectedVoice)
	}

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
	if !slices.Equal(got, want) {
		t.Fatalf("parseSAPILanguageIDs = %x, want %x", got, want)
	}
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
		if outcome.Status != tc.want || outcome.Transcript != "" || outcome.Message == "" {
			t.Errorf("SpeechOutcome(%v) = %+v, want status %s with empty transcript", tc.err, outcome, tc.want)
		}
	}
}
