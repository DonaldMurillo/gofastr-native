package tui

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// coreCapabilities is the baseline capability set used if a legacy runtime
// rejects newer optional capabilities during hello negotiation.
var coreCapabilities = map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation:   nativeui.SupportAvailable,
	nativeui.CapabilityEditor:       nativeui.SupportAvailable,
	nativeui.CapabilityDrafts:       nativeui.SupportAvailable,
	nativeui.CapabilitySheets:       nativeui.SupportAvailable,
	nativeui.CapabilityAnnouncement: nativeui.SupportAvailable,
	nativeui.CapabilityPresentation: nativeui.SupportAvailable,
}

// minimalCapabilities is the smallest valid nativeui protocol hello.
var minimalCapabilities = map[nativeui.Capability]nativeui.Support{
	nativeui.CapabilityNavigation: nativeui.SupportAvailable,
	nativeui.CapabilityEditor:     nativeui.SupportAvailable,
}

// protocolBridge wraps App.Command and App.Stop to provide legacy hello
// downgrade, negotiated contract tracking, and clean connection disconnect.
type protocolBridge struct {
	raw             App
	restoreTerminal func()
	reportPanic     func(any)

	mu           sync.Mutex
	connection   string
	contract     *nativeui.Contract
	lastHello    *nativeui.Hello
	attempts     int
	disconnected bool
}

func newProtocolBridge(raw App) *protocolBridge {
	if raw.Command == nil && raw.Handle != nil {
		handle := raw.Handle
		raw.Command = func(payload string) (string, error) {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			reply := handle(context.Background(), cmd)
			encoded, err := json.Marshal(reply)
			if err != nil {
				return "", err
			}
			return string(encoded), nil
		}
	}
	return &protocolBridge{raw: raw}
}

// app returns a wrapped App whose Command and Stop route through the bridge.
func (b *protocolBridge) app() App {
	wrapped := b.raw
	wrapped.Command = b.command
	wrapped.Handle = nil
	wrapped.Stop = b.stop
	return wrapped
}

// Connection returns the negotiated connection identifier, or "".
func (b *protocolBridge) Connection() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connection
}

// Contract returns a copy of the negotiated contract, if hello succeeded.
func (b *protocolBridge) Contract() (nativeui.Contract, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.contract == nil {
		return nativeui.Contract{}, false
	}
	c := *b.contract
	c.Capabilities = maps.Clone(c.Capabilities)
	if len(c.Operations) > 0 {
		ops := make(map[nativeui.Capability][]string, len(c.Operations))
		for k, v := range c.Operations {
			ops[k] = append([]string(nil), v...)
		}
		c.Operations = ops
	}
	return c, true
}

// LastHello returns a copy of the accepted (or last attempted) hello payload.
func (b *protocolBridge) LastHello() *nativeui.Hello {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lastHello == nil {
		return nil
	}
	cp := *b.lastHello
	cp.Capabilities = maps.Clone(cp.Capabilities)
	if len(cp.Operations) > 0 {
		ops := make(map[nativeui.Capability][]string, len(cp.Operations))
		for k, v := range cp.Operations {
			ops[k] = append([]string(nil), v...)
		}
		cp.Operations = ops
	}
	return &cp
}

// HelloAttempts reports how many hello attempts were made during negotiation.
func (b *protocolBridge) HelloAttempts() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.attempts
}

func (b *protocolBridge) command(payload string) (reply string, err error) {
	// Run restores the terminal before propagating worker panics. Hand the
	// failure to the loop before nativeframe treats it as a command error.
	if b.reportPanic != nil {
		defer func() {
			if failure := recover(); failure != nil {
				b.reportPanic(failure)
				err = errors.New("tui: command interrupted")
			}
		}()
	}
	var cmd nativeui.Command
	if err := json.Unmarshal([]byte(payload), &cmd); err != nil || cmd.Kind != "hello" || cmd.Hello == nil {
		return b.raw.Command(payload)
	}
	return b.negotiateHello(cmd)
}

func (b *protocolBridge) negotiateHello(initial nativeui.Command) (string, error) {
	candidates := helloCandidates(*initial.Hello)
	var lastRaw string
	var lastErr error
	attempts := 0

	for _, candidate := range candidates {
		attempts++
		attempt := initial
		h := candidate
		attempt.Hello = &h
		encoded, err := json.Marshal(attempt)
		if err != nil {
			return "", err
		}
		raw, callErr := b.raw.Command(string(encoded))
		lastRaw, lastErr = raw, callErr
		if callErr != nil {
			b.recordHello(candidate, attempts, nil, "")
			return raw, callErr
		}
		var reply nativeui.Reply
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			b.recordHello(candidate, attempts, nil, "")
			return raw, nil
		}
		if reply.Error == nil {
			b.recordHello(candidate, attempts, reply.Contract, reply.Connection)
			return raw, nil
		}
		if candidate.Renderer == RendererName && reply.Error.Code == "protocol" && reply.Error.Message == "nativeui: unknown renderer" {
			b.recordHello(candidate, attempts, nil, "")
			return raw, errors.New("The app's runtime does not recognize the tui renderer. Rebuild the app with a nativeui runtime that supports tui.")
		}
		if !shouldDowngradeHello(reply.Error) {
			b.recordHello(candidate, attempts, nil, "")
			return raw, nil
		}
	}
	b.recordHello(candidates[len(candidates)-1], attempts, nil, "")
	return lastRaw, lastErr
}

func (b *protocolBridge) recordHello(h nativeui.Hello, attempts int, contract *nativeui.Contract, conn string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := h
	cp.Capabilities = maps.Clone(h.Capabilities)
	if len(h.Operations) > 0 {
		ops := make(map[nativeui.Capability][]string, len(h.Operations))
		for k, v := range h.Operations {
			ops[k] = append([]string(nil), v...)
		}
		cp.Operations = ops
	}
	b.lastHello = &cp
	b.attempts = attempts
	if conn != "" {
		b.connection = conn
		b.disconnected = false
	}
	if contract != nil {
		cc := *contract
		cc.Capabilities = maps.Clone(contract.Capabilities)
		if len(contract.Operations) > 0 {
			ops := make(map[nativeui.Capability][]string, len(contract.Operations))
			for k, v := range contract.Operations {
				ops[k] = append([]string(nil), v...)
			}
			cc.Operations = ops
		}
		b.contract = &cc
	}
}

// shouldDowngradeHello reports whether a hello error indicates a legacy peer
// that rejected operation details or newer capabilities (as opposed to an
// incompatible protocol version or unknown renderer).
func shouldDowngradeHello(err *nativeui.ActionError) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Message)
	if strings.Contains(msg, "incompatible") || strings.Contains(msg, "unknown renderer") {
		return false
	}
	return err.Code == "protocol" || err.Code == "invalid_request" ||
		strings.Contains(msg, "operation") || strings.Contains(msg, "capability")
}

// helloCandidates builds the ordered downgrade sequence for hello negotiation.
func helloCandidates(full nativeui.Hello) []nativeui.Hello {
	var list []nativeui.Hello
	add := func(h nativeui.Hello) {
		for _, existing := range list {
			if helloEqual(existing, h) {
				return
			}
		}
		list = append(list, h)
	}

	add(cloneHello(full))

	// Step 1: drop Operations (and capabilities gated on explicit operations,
	// such as clipboard/v1, so a legacy peer never assumes unsupported ops).
	if len(full.Operations) > 0 {
		noOps := cloneHello(full)
		for capName := range noOps.Operations {
			delete(noOps.Capabilities, capName)
		}
		noOps.Operations = nil
		add(noOps)
	}

	// Step 2: baseline core capabilities without extended widget capabilities.
	core := cloneHello(full)
	core.Operations = nil
	core.Capabilities = intersectCapabilities(full.Capabilities, coreCapabilities)
	add(core)

	// Step 3: minimal navigation + editor contract.
	minimal := cloneHello(full)
	minimal.Operations = nil
	minimal.Capabilities = intersectCapabilities(full.Capabilities, minimalCapabilities)
	add(minimal)

	return list
}

func cloneHello(h nativeui.Hello) nativeui.Hello {
	cp := h
	cp.Capabilities = maps.Clone(h.Capabilities)
	if len(h.Operations) > 0 {
		cp.Operations = make(map[nativeui.Capability][]string, len(h.Operations))
		for k, v := range h.Operations {
			cp.Operations[k] = append([]string(nil), v...)
		}
	}
	if len(h.Components) > 0 {
		cp.Components = append([]string(nil), h.Components...)
	}
	return cp
}

func intersectCapabilities(have, allowed map[nativeui.Capability]nativeui.Support) map[nativeui.Capability]nativeui.Support {
	out := make(map[nativeui.Capability]nativeui.Support, len(allowed))
	for k, v := range allowed {
		if support, ok := have[k]; ok {
			out[k] = support
		} else {
			out[k] = v
		}
	}
	return out
}

func helloEqual(a, b nativeui.Hello) bool {
	if a.Minimum != b.Minimum || a.Maximum != b.Maximum || a.Renderer != b.Renderer {
		return false
	}
	if !maps.Equal(a.Capabilities, b.Capabilities) {
		return false
	}
	if len(a.Operations) != len(b.Operations) {
		return false
	}
	for k, va := range a.Operations {
		vb, ok := b.Operations[k]
		if !ok || len(va) != len(vb) {
			return false
		}
		for i := range va {
			if va[i] != vb[i] {
				return false
			}
		}
	}
	return true
}

// Disconnect sends a single clean disconnect command for the active connection.
func (b *protocolBridge) Disconnect() error {
	b.mu.Lock()
	if b.disconnected || b.connection == "" {
		b.mu.Unlock()
		return nil
	}
	conn := b.connection
	b.disconnected = true
	b.mu.Unlock()

	payload, err := json.Marshal(nativeui.Command{
		Version:    nativeui.ProtocolVersion,
		Kind:       "disconnect",
		Connection: conn,
	})
	if err != nil {
		return err
	}
	raw, err := b.raw.Command(string(payload))
	if err != nil {
		return err
	}
	var reply nativeui.Reply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		return err
	}
	if reply.Error != nil {
		return errors.New(reply.Error.Message)
	}
	return nil
}

func (b *protocolBridge) stop() (err error) {
	disconnectReturned := false
	defer func() {
		if !disconnectReturned && b.restoreTerminal != nil {
			b.restoreTerminal()
		}
		err = errors.Join(err, b.raw.Stop())
	}()
	err = b.Disconnect()
	disconnectReturned = true
	return err
}
