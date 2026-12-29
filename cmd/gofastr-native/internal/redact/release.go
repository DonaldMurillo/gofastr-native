package redact

import (
	"bytes"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
)

// redactWriter replaces secret values in everything a release build
// prints. The tools never echo passwords; this is the backstop.
//
// Child processes write in arbitrary chunks, so a secret can arrive split
// across Write calls. The writer holds back only the bytes that could still
// be the start of a secret, plus up to longest-1 bytes of already decided
// context so an occurrence that began in an earlier chunk is still found.
// Every byte covered by any occurrence of any secret, overlapping ones
// included, is replaced; each covered run prints as one "[redacted]".
// Call Flush when the output ends to release the held-back tail.
// It is safe for concurrent use by a command's stdout and stderr.
type redactWriter struct {
	mu      sync.Mutex
	w       io.Writer
	Secrets []string // nonempty, distinct, longest first
	maxLen  int
	Buf     []byte // context (already decided) followed by undecided bytes
	decided int    // buf[:decided] is context that was already written
	inRun   bool   // the last decided byte was redacted
}

const redactedMark = "[redacted]"

func NewRedactWriter(w io.Writer, secrets []string) *redactWriter {
	rw := &redactWriter{w: w, Secrets: normalizeSecrets(secrets)}
	for _, s := range rw.Secrets {
		rw.maxLen = max(rw.maxLen, len(s))
	}
	return rw
}

func normalizeSecrets(secrets []string) []string {
	var out []string
	for _, s := range secrets {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

func (w *redactWriter) Write(p []byte) (int, error) {
	if len(w.Secrets) == 0 {
		return w.w.Write(p)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Buf = append(w.Buf, p...)
	if err := w.emit(false); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *redactWriter) Flush() error {
	if len(w.Secrets) == 0 {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.emit(true)
}

func (w *redactWriter) emit(final bool) error {
	hold := len(w.Buf)
	if !final {
		hold = holdFrom(w.Buf, w.decided, w.Secrets)
	}
	var out []byte
	out, w.inRun = redactRange(nil, w.Buf, w.decided, hold, w.Secrets, w.inRun)
	// Keep longest-1 bytes of decided context before the undecided tail.
	start := max(0, hold-(w.maxLen-1))
	w.Buf = append(w.Buf[:0], w.Buf[start:]...)
	w.decided = hold - start
	if len(out) == 0 {
		return nil
	}
	_, err := w.w.Write(out)
	return err
}

// holdFrom returns the first index at or after from where buf's remainder
// is a proper prefix of some secret: those bytes could still become one.
func holdFrom(buf []byte, from int, secrets []string) int {
	for j := max(from, len(buf)-len(secrets[0])+1); j < len(buf); j++ {
		rest := buf[j:]
		for _, s := range secrets {
			if len(rest) < len(s) && strings.HasPrefix(s, string(rest)) {
				return j
			}
		}
	}
	return len(buf)
}

// redactRange appends buf[from:to] to dst with every byte that any secret
// occurrence in buf covers replaced. inRun says whether the byte before
// from was redacted, so a run split across calls prints one marker.
func redactRange(dst, buf []byte, from, to int, secrets []string, inRun bool) ([]byte, bool) {
	if from >= to {
		return dst, inRun
	}
	covered := make([]bool, to-from)
	for _, s := range secrets {
		for i := 0; i+len(s) <= len(buf); {
			k := bytes.Index(buf[i:], []byte(s))
			if k < 0 {
				break
			}
			start := i + k
			for p := max(start, from); p < min(start+len(s), to); p++ {
				covered[p-from] = true
			}
			i = start + 1
		}
	}
	for p := from; p < to; p++ {
		if covered[p-from] {
			if !inRun {
				dst = append(dst, redactedMark...)
			}
			inRun = true
			continue
		}
		dst = append(dst, buf[p])
		inRun = false
	}
	return dst, inRun
}

func redactString(s string, secrets []string) (string, bool) {
	secrets = normalizeSecrets(secrets)
	if !slices.ContainsFunc(secrets, func(secret string) bool { return strings.Contains(s, secret) }) {
		return s, false
	}
	out, _ := redactRange(nil, []byte(s), 0, len(s), secrets, false)
	return string(out), true
}

func SecretValues(names ...string) []string {
	var values []string
	for _, name := range names {
		if v := os.Getenv(name); v != "" && !slices.Contains(values, v) {
			values = append(values, v)
		}
	}
	return values
}

// redactedError is an error whose text had a secret removed. It answers
// errors.Is for the original chain (so context.Canceled still maps to
// exit 130) but has no Unwrap, so errors.As cannot reach the original text.
type RedactedError struct {
	msg  string
	orig error
}

func (e *RedactedError) Error() string { return e.msg }

func (e *RedactedError) Is(target error) bool { return errors.Is(e.orig, target) }

func RedactError(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	msg, changed := redactString(err.Error(), secrets)
	if !changed {
		return err
	}
	return &RedactedError{msg: msg, orig: err}
}
