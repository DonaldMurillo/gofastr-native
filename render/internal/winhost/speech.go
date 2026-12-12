package winhost

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/text/language"
)

const (
	// SAPI5 SPEAKFLAGS values from the Windows SDK sapi.h.
	spfAsync            uint32 = 1 << 0
	spfPurgeBeforeSpeak uint32 = 1 << 1
	spfIsFilename       uint32 = 1 << 2
	spfIsXML            uint32 = 1 << 3
	spfIsNotXML         uint32 = 1 << 4
	spfPersistXML       uint32 = 1 << 5
	spfParseSAPI        uint32 = 1 << 7
	spfParseSSML        uint32 = 1 << 8

	// speakFlags always sets SPF_IS_NOT_XML so raw user or app text is never
	// parsed as SSML/XML, and SPF_ASYNC so cancellation can purge immediately.
	speakFlags uint32 = spfAsync | spfIsNotXML
	purgeFlags uint32 = spfAsync | spfPurgeBeforeSpeak | spfIsNotXML

	speechWaitSlice   = 25 * time.Millisecond
	speechPurgeWait   = 100 * time.Millisecond
	speechMaxDuration = 300 * time.Second
)

var (
	// ErrSpeechUnavailable reports that Windows SAPI5 or a voice is unavailable.
	ErrSpeechUnavailable = errors.New("speech: Windows text-to-speech is unavailable")
	// ErrSpeechLanguageUnsupported reports that no installed voice matches the requested BCP 47 language tag.
	ErrSpeechLanguageUnsupported = errors.New("speech: no installed voice matches the requested language")
)

type speechVoiceInfo struct {
	ID        string
	Languages []string
	Default   bool
}

type speechEngine interface {
	Voices() ([]speechVoiceInfo, error)
	SelectVoice(index int) error
	Speak(text string, flags uint32) error
	Purge(flags uint32) error
	WaitUntilDone(timeout time.Duration) (done bool, err error)
	Close()
}

// sanitizeSpeakFlags ensures raw text is spoken asynchronously and never
// interpreted as SSML/XML or a file path.
func sanitizeSpeakFlags(flags uint32) uint32 {
	flags &^= spfIsXML | spfIsFilename | spfPersistXML | spfParseSAPI | spfParseSSML
	flags |= spfIsNotXML | spfAsync
	return flags
}

// parseSAPILanguageIDs parses the semicolon-separated hex LCID list stored in a
// SAPI5 voice token's Attributes\Language value (for example "409" or "409;809").
func parseSAPILanguageIDs(raw string) []uint32 {
	var lcids []uint32
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		value, err := strconv.ParseUint(part, 16, 32)
		if err != nil || value == 0 {
			continue
		}
		lcids = append(lcids, uint32(value))
	}
	return lcids
}

// matchSpeechVoice selects the best matching installed voice for a validated
// BCP 47 language tag. Exact canonical matches outrank same-script/base-only
// matches, which outrank same-language different-region fallbacks. Ties prefer
// the system default voice, then SAPI enumeration order. Voices with a
// different base language or incompatible script are never matched.
func matchSpeechVoice(requested string, voices []speechVoiceInfo) (int, bool) {
	reqTag, err := language.Parse(requested)
	if err != nil {
		return -1, false
	}
	reqBase, _ := reqTag.Base()
	reqScript, _ := reqTag.Script()
	reqRegion, reqRegionConf := reqTag.Region()

	bestIdx := -1
	bestScore := 0
	for i, voice := range voices {
		voiceScore := 0
		for _, candidate := range voice.Languages {
			candTag, err := language.Parse(candidate)
			if err != nil {
				continue
			}
			candBase, _ := candTag.Base()
			if candBase != reqBase {
				continue
			}
			candScript, _ := candTag.Script()
			if candScript != reqScript {
				continue
			}
			candRegion, candRegionConf := candTag.Region()
			score := 1 // Same base language and compatible script, different region.
			switch {
			case reqRegionConf != language.No && candRegionConf != language.No && reqRegion == candRegion:
				score = 3 // Exact base + script + region match.
			case reqRegionConf == language.No:
				score = 2 // Caller requested language without region.
			}
			if score > voiceScore {
				voiceScore = score
			}
		}
		if voiceScore == 0 {
			continue
		}
		if voiceScore > bestScore || (voiceScore == bestScore && voice.Default && bestIdx >= 0 && !voices[bestIdx].Default) {
			bestScore = voiceScore
			bestIdx = i
		}
	}
	return bestIdx, bestIdx >= 0
}

func mapSpeechCOMError(op string, hr uint32) error {
	switch hr {
	case 0x800704c7: // HRESULT_FROM_WIN32(ERROR_CANCELLED)
		return context.Canceled
	case 0x80040154, 0x80040111, 0x8004503a: // REGDB_E_CLASSNOTREG, CLASS_E_CLASSNOTAVAILABLE, SPERR_NOT_FOUND
		return fmt.Errorf("%w (%s HRESULT %#08x)", ErrSpeechUnavailable, op, hr)
	default:
		return fmt.Errorf("speech: %s HRESULT %#08x", op, hr)
	}
}

func runSpeech(ctx context.Context, request speech.Request, open func() (speechEngine, error)) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if request.Operation != speech.Speak || request.Policy == speech.RequireOnDevice {
		return ErrSpeechUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, speechMaxDuration)
	defer cancel()

	engine, err := open()
	if err != nil {
		return err
	}
	defer engine.Close()

	if err := ctx.Err(); err != nil {
		return err
	}
	if request.Language != "" {
		voices, err := engine.Voices()
		if err != nil {
			return err
		}
		index, ok := matchSpeechVoice(request.Language, voices)
		if !ok {
			return ErrSpeechLanguageUnsupported
		}
		if err := engine.SelectVoice(index); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := engine.Speak(request.Text, sanitizeSpeakFlags(speakFlags)); err != nil {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			_ = engine.Purge(purgeFlags)
			_, _ = engine.WaitUntilDone(speechPurgeWait)
			return err
		}
		done, err := engine.WaitUntilDone(speechWaitSlice)
		if err != nil {
			_ = engine.Purge(purgeFlags)
			return err
		}
		if done {
			if err := ctx.Err(); err != nil {
				return err
			}
			return nil
		}
	}
}

// SpeechOutcome maps a speech synthesis error into the shared ServiceResult contract.
// Synthesis never returns a transcript.
func SpeechOutcome(err error) nativeui.ServiceResult {
	switch {
	case err == nil:
		return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."}
	case errors.Is(err, context.Canceled):
		return nativeui.ServiceResult{Status: nativeui.EffectCancelled, Message: "Speech cancelled."}
	case errors.Is(err, context.DeadlineExceeded):
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The speech operation timed out."}
	case errors.Is(err, ErrSpeechLanguageUnsupported):
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "The text-to-speech engine does not support this language."}
	case errors.Is(err, ErrSpeechUnavailable):
		return nativeui.ServiceResult{Status: nativeui.EffectUnsupported, Message: "Text-to-speech is unavailable."}
	default:
		return nativeui.ServiceResult{Status: nativeui.EffectFailed, Message: "The text-to-speech engine could not speak."}
	}
}
