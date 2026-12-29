package devwatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// errStopDev ends the loop for a condition a rebuild cannot fix, such as
// a signing mismatch that requires restoring a key or changing the app ID.
var ErrStopDev = errors.New("dev stopped")

// devLoop schedules rebuilds. It has no file system, clock, or process
// access of its own, so the coalescing rules are tested with fakes:
//
//   - a change starts a settle period; it ends after settle with no
//     further change, or after maxSettle, so a file touched constantly
//     cannot starve builds;
//   - the snapshot taken just before a build is the new baseline, so any
//     number of edits during that build cause exactly one follow-up build;
//   - nothing interrupts a running build except ctx (Ctrl+C);
//   - a failed iteration is reported and the loop keeps watching.
type DevLoop struct {
	Poll, Settle, MaxSettle time.Duration
	Now                     func() time.Time
	Sleep                   func(context.Context, time.Duration) error
	Scan                    func() map[string]Stamp
	// build runs one iteration. Its error is printed, except errStopDev,
	// which ends the loop.
	Build func(context.Context) error
	// refresh, if set, recomputes the watch set after an iteration and
	// carries the build-start snapshot over to it.
	Refresh func(base map[string]Stamp) map[string]Stamp
	Out     io.Writer
}

func (l *DevLoop) Run(ctx context.Context) error {
	base := l.Scan()
	if err := l.iterate(ctx, &base); err != nil {
		return err
	}
	for {
		current := l.Scan()
		if SameFingerprint(current, base) {
			if err := l.Sleep(ctx, l.Poll); err != nil {
				return err
			}
			continue
		}
		start := l.Now()
		quietSince, last := start, current
		for l.Now().Sub(quietSince) < l.Settle && l.Now().Sub(start) < l.MaxSettle {
			if err := l.Sleep(ctx, l.Poll); err != nil {
				return err
			}
			if next := l.Scan(); !SameFingerprint(next, last) {
				last, quietSince = next, l.Now()
			}
		}
		next := l.Scan()
		fmt.Fprintf(l.Out, "\nchanged: %s\n", strings.Join(ChangedPaths(base, next, 5), ", "))
		base = next
		if err := l.iterate(ctx, &base); err != nil {
			return err
		}
	}
}

func (l *DevLoop) iterate(ctx context.Context, base *map[string]Stamp) error {
	err := l.Build(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ErrStopDev) {
		return err
	}
	if err != nil {
		fmt.Fprintf(l.Out, "\n%v\n", err)
	}
	if l.Refresh != nil {
		*base = l.Refresh(*base)
	}
	fmt.Fprintln(l.Out, "\nwatching for changes (Ctrl+C stops)")
	return nil
}

func SleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
