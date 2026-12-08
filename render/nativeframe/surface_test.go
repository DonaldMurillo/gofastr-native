package nativeframe

import (
	"errors"
	"time"
)

// recorder is a Surface that keeps what the controller asked for. Prompts
// are answered with answer; timers wait for fire.
type recorder struct {
	changes int
	alerts  []string
	prompts []LeavePrompt
	answer  string
	timers  []*fakeTimer
	// presented are the presentations shown; choose answers each one,
	// or cancels with "" when nil.
	// asking runs while a leave prompt is open, as window messages do
	// in its modal loop.
	asking    func()
	presented []PresentView
	choose    func(PresentView) (string, []string)
}

func (r *recorder) Present(view PresentView, answer func(string, []string)) {
	r.presented = append(r.presented, view)
	if r.choose == nil {
		answer("", nil)
		return
	}
	answer(r.choose(view))
}

type fakeTimer struct {
	delay time.Duration
	run   func()
	done  bool
}

func (r *recorder) Changed()             { r.changes++ }
func (r *recorder) Alert(message string) { r.alerts = append(r.alerts, message) }

func (r *recorder) Ask(prompt LeavePrompt, answer func(string)) {
	r.prompts = append(r.prompts, prompt)
	if r.asking != nil {
		r.asking()
	}
	answer(r.answer)
}

func (r *recorder) After(delay time.Duration, run func()) func() {
	timer := &fakeTimer{delay: delay, run: run}
	r.timers = append(r.timers, timer)
	return func() { timer.done = true }
}

// pending counts timers that have neither run nor been cancelled.
func (r *recorder) pending() int {
	n := 0
	for _, timer := range r.timers {
		if !timer.done {
			n++
		}
	}
	return n
}

// fire runs every pending timer.
func (r *recorder) fire() {
	for _, timer := range r.timers {
		if !timer.done {
			timer.done = true
			timer.run()
		}
	}
}

// inline runs backend work at once, on the caller's goroutine.
func inline(work func() func()) { work()() }

var errStart = errors.New("disk full")
