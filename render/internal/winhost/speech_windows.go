package winhost

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

const (
	clsctxInprocServer = 0x1
	clsctxLocalServer  = 0x4
	clsctxSpeech       = clsctxInprocServer | clsctxLocalServer

	rpcEChangedMode = syscall.Errno(0x80010106)
	spcatVoices     = `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Speech\Voices`

	localeNameMaxLength    = 85
	localeAllowNeutralName = 0x08000000

	// ISpVoice vtable slots from the Windows SDK sapi53.h.
	spVoiceSetVoice      = 18
	spVoiceGetVoice      = 19
	spVoiceSpeak         = 20
	spVoiceWaitUntilDone = 32

	// ISpDataKey, ISpObjectToken, and ISpObjectTokenCategory vtable slots.
	spDataKeyGetStringValue = 6
	spDataKeyOpenKey        = 9
	spCategorySetID         = 15
	spCategoryEnumTokens    = 18
	spTokenGetID            = 16

	// IEnumSpObjectTokens vtable slots.
	spEnumItem     = 7
	spEnumGetCount = 8
)

var (
	speechOle32            = windows.NewLazySystemDLL("ole32.dll")
	speechCoCreateInstance = speechOle32.NewProc("CoCreateInstance")
	speechCoTaskMemFree    = speechOle32.NewProc("CoTaskMemFree")
	speechKernel32         = windows.NewLazySystemDLL("kernel32.dll")
	speechLCIDToLocaleName = speechKernel32.NewProc("LCIDToLocaleName")

	clsidSpVoice               = windows.GUID{Data1: 0x96749377, Data2: 0x3391, Data3: 0x11d2, Data4: [8]byte{0x9e, 0xe3, 0x00, 0xc0, 0x4f, 0x79, 0x73, 0x96}}
	iidSpVoice                 = windows.GUID{Data1: 0x6c44df74, Data2: 0x72b9, Data3: 0x4992, Data4: [8]byte{0xa1, 0xec, 0xef, 0x99, 0x6e, 0x04, 0x22, 0xd4}}
	clsidSpObjectTokenCategory = windows.GUID{Data1: 0xa910187f, Data2: 0x0c7a, Data3: 0x45ac, Data4: [8]byte{0x92, 0xcc, 0x59, 0xed, 0xaf, 0xb7, 0x7b, 0x53}}
	iidSpObjectTokenCategory   = windows.GUID{Data1: 0x2d3d3845, Data2: 0x39af, Data3: 0x4850, Data4: [8]byte{0xbb, 0xf9, 0x40, 0xb4, 0x97, 0x80, 0x01, 0x1d}}
)

// SpeechAvailable probes SAPI5 ISpVoice and default voice availability without
// prompting or speaking.
func SpeechAvailable() bool {
	return withSpeechCOM(func() error {
		voice, err := createSpVoice()
		if err != nil {
			return err
		}
		defer voice.release()
		var token *speechCOM
		if err := voice.call("ISpVoice.GetVoice", spVoiceGetVoice, uintptr(unsafe.Pointer(&token))); err != nil || token == nil {
			return ErrSpeechUnavailable
		}
		token.release()
		return nil
	}) == nil
}

// SpeakText speaks one validated text-to-speech request using Windows SAPI5
// ISpVoice on the calling goroutine's locked COM thread.
func SpeakText(ctx context.Context, request speech.Request) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if request.Operation != speech.Speak {
		return ErrSpeechUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return withSpeechCOM(func() error {
		return runSpeech(ctx, request, openSAPISpeechEngine)
	})
}

// SpeechSpeaker returns a DesktopServices.SpeakText handler that runs SAPI5
// synthesis off the UI thread, cancels when either the utterance context or the
// window's lifetime context ends, and posts outcomes back on the UI thread.
func SpeechSpeaker(lifetime context.Context, workers *sync.WaitGroup, post func(func())) func(context.Context, speech.Request, func(nativeui.ServiceResult)) {
	return func(ctx context.Context, request speech.Request, answer func(nativeui.ServiceResult)) {
		runCtx, cancel := context.WithCancel(ctx)
		stop := func() bool { return false }
		if lifetime != nil {
			stop = context.AfterFunc(lifetime, cancel)
		}
		if workers != nil {
			workers.Add(1)
		}
		go func() {
			if workers != nil {
				defer workers.Done()
			}
			defer stop()
			defer cancel()
			outcome := SpeechOutcome(SpeakText(runCtx, request))
			if post != nil {
				post(func() { answer(outcome) })
				return
			}
			answer(outcome)
		}()
	}
}

func withSpeechCOM(run func() error) error {
	if err := speechCoCreateInstance.Find(); err != nil {
		return ErrSpeechUnavailable
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
	switch err {
	case nil, syscall.Errno(windows.S_FALSE):
		defer windows.CoUninitialize()
	case rpcEChangedMode:
		// SpVoice and SpObjectTokenCategory have ThreadingModel=Both, so an
		// existing STA apartment can be reused without matching CoUninitialize.
	default:
		return ErrSpeechUnavailable
	}
	return run()
}

type sapiSpeechEngine struct {
	voice     *speechCOM
	defaultID string
	tokens    []*speechCOM
}

func openSAPISpeechEngine() (speechEngine, error) {
	voice, err := createSpVoice()
	if err != nil {
		return nil, err
	}
	var token *speechCOM
	if err := voice.call("ISpVoice.GetVoice", spVoiceGetVoice, uintptr(unsafe.Pointer(&token))); err != nil || token == nil {
		voice.release()
		return nil, ErrSpeechUnavailable
	}
	defaultID := speechTokenID(token)
	token.release()
	return &sapiSpeechEngine{voice: voice, defaultID: defaultID}, nil
}

func (e *sapiSpeechEngine) Voices() ([]speechVoiceInfo, error) {
	e.releaseTokens()
	var category *speechCOM
	hr, _, _ := speechCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidSpObjectTokenCategory)),
		0,
		clsctxSpeech,
		uintptr(unsafe.Pointer(&iidSpObjectTokenCategory)),
		uintptr(unsafe.Pointer(&category)),
	)
	if int32(hr) < 0 || category == nil {
		return nil, mapSpeechCOMError("CoCreateInstance(SpObjectTokenCategory)", uint32(hr))
	}
	defer category.release()

	catID, err := windows.UTF16PtrFromString(spcatVoices)
	if err != nil {
		return nil, err
	}
	if err := category.call("ISpObjectTokenCategory.SetId", spCategorySetID, uintptr(unsafe.Pointer(catID)), 0); err != nil {
		return nil, err
	}
	var enum *speechCOM
	if err := category.call("ISpObjectTokenCategory.EnumTokens", spCategoryEnumTokens, 0, 0, uintptr(unsafe.Pointer(&enum))); err != nil || enum == nil {
		return nil, ErrSpeechUnavailable
	}
	defer enum.release()

	var count uint32
	if err := enum.call("IEnumSpObjectTokens.GetCount", spEnumGetCount, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	voices := make([]speechVoiceInfo, 0, count)
	for i := uint32(0); i < count; i++ {
		var token *speechCOM
		if err := enum.call("IEnumSpObjectTokens.Item", spEnumItem, uintptr(i), uintptr(unsafe.Pointer(&token))); err != nil || token == nil {
			continue
		}
		e.tokens = append(e.tokens, token)
		id := speechTokenID(token)
		voices = append(voices, speechVoiceInfo{
			ID:        id,
			Languages: speechTokenLanguages(token),
			Default:   e.defaultID != "" && id == e.defaultID,
		})
	}
	return voices, nil
}

func (e *sapiSpeechEngine) SelectVoice(index int) error {
	if index < 0 || index >= len(e.tokens) {
		return ErrSpeechLanguageUnsupported
	}
	return e.voice.call("ISpVoice.SetVoice", spVoiceSetVoice, uintptr(unsafe.Pointer(e.tokens[index])))
}

func (e *sapiSpeechEngine) Speak(text string, flags uint32) error {
	utf16Text, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	safeFlags := sanitizeSpeakFlags(flags)
	return e.voice.call("ISpVoice.Speak", spVoiceSpeak, uintptr(unsafe.Pointer(utf16Text)), uintptr(safeFlags), 0)
}

func (e *sapiSpeechEngine) Purge(flags uint32) error {
	return e.voice.call("ISpVoice.Speak(purge)", spVoiceSpeak, 0, uintptr(flags), 0)
}

func (e *sapiSpeechEngine) WaitUntilDone(timeout time.Duration) (bool, error) {
	ms := uint32(timeout / time.Millisecond)
	if ms == 0 {
		ms = 1
	}
	hr := e.voice.callRaw(spVoiceWaitUntilDone, uintptr(ms))
	switch hr {
	case 0: // S_OK
		return true, nil
	case 1: // S_FALSE
		return false, nil
	default:
		if int32(hr) < 0 {
			return false, mapSpeechCOMError("ISpVoice.WaitUntilDone", uint32(hr))
		}
		return true, nil
	}
}

func (e *sapiSpeechEngine) Close() {
	e.releaseTokens()
	if e.voice != nil {
		e.voice.release()
		e.voice = nil
	}
}

func (e *sapiSpeechEngine) releaseTokens() {
	for _, token := range e.tokens {
		token.release()
	}
	e.tokens = nil
}

func createSpVoice() (*speechCOM, error) {
	var voice *speechCOM
	hr, _, _ := speechCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidSpVoice)),
		0,
		clsctxSpeech,
		uintptr(unsafe.Pointer(&iidSpVoice)),
		uintptr(unsafe.Pointer(&voice)),
	)
	if int32(hr) < 0 || voice == nil {
		return nil, mapSpeechCOMError("CoCreateInstance(SpVoice)", uint32(hr))
	}
	return voice, nil
}

func speechTokenID(token *speechCOM) string {
	var raw *uint16
	if err := token.call("ISpObjectToken.GetId", spTokenGetID, uintptr(unsafe.Pointer(&raw))); err != nil {
		return ""
	}
	return readCoTaskMemUTF16(raw)
}

func speechTokenLanguages(token *speechCOM) []string {
	attrsName, err := windows.UTF16PtrFromString("Attributes")
	if err != nil {
		return nil
	}
	var attrs *speechCOM
	if err := token.call("ISpObjectToken.OpenKey", spDataKeyOpenKey, uintptr(unsafe.Pointer(attrsName)), uintptr(unsafe.Pointer(&attrs))); err != nil || attrs == nil {
		return nil
	}
	defer attrs.release()

	langName, err := windows.UTF16PtrFromString("Language")
	if err != nil {
		return nil
	}
	var raw *uint16
	if err := attrs.call("ISpDataKey.GetStringValue", spDataKeyGetStringValue, uintptr(unsafe.Pointer(langName)), uintptr(unsafe.Pointer(&raw))); err != nil {
		return nil
	}
	lcids := parseSAPILanguageIDs(readCoTaskMemUTF16(raw))
	tags := make([]string, 0, len(lcids))
	for _, lcid := range lcids {
		if tag := lcidToBCP47(lcid); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func readCoTaskMemUTF16(ptr *uint16) string {
	if ptr == nil {
		return ""
	}
	defer speechCoTaskMemFree.Call(uintptr(unsafe.Pointer(ptr)))
	return windows.UTF16PtrToString(ptr)
}

func lcidToBCP47(lcid uint32) string {
	if speechLCIDToLocaleName.Find() != nil || lcid == 0 {
		return ""
	}
	var buf [localeNameMaxLength]uint16
	n, _, _ := speechLCIDToLocaleName.Call(
		uintptr(lcid),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		localeAllowNeutralName,
	)
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// speechCOM calls IUnknown and SAPI5 COM vtable methods directly.
type speechCOM struct{ vtable *[38]uintptr }

//go:uintptrescapes
func (p *speechCOM) callRaw(slot int, args ...uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(p.vtable[slot], append([]uintptr{uintptr(unsafe.Pointer(p))}, args...)...)
	return hr
}

//go:uintptrescapes
func (p *speechCOM) call(op string, slot int, args ...uintptr) error {
	hr := p.callRaw(slot, args...)
	if int32(hr) < 0 {
		return mapSpeechCOMError(op, uint32(hr))
	}
	return nil
}

func (p *speechCOM) release() {
	if p != nil {
		syscall.SyscallN(p.vtable[2], uintptr(unsafe.Pointer(p)))
	}
}
