// Package namedjobs is the app binding fixture for the named job adapter.
package namedjobs

import (
	"context"

	"github.com/DonaldMurillo/gofastr-native/device/jobs"
)

var runner = newRunner()

func newRunner() *jobs.Runner {
	work := func(ctx context.Context) error { return ctx.Err() }
	runner, err := jobs.NewRunner(map[jobs.Name]func(context.Context) error{
		"sync":   work,
		"upload": work,
	})
	if err != nil {
		panic(err)
	}
	return runner
}

func PrepareBackgroundJob(name string, timeoutMillis int64) (*jobs.Run, error) {
	return runner.Prepare(jobs.Name(name), timeoutMillis)
}

func Start(string) error                              { return nil }
func Stop() error                                     { return nil }
func Root() string                                    { return "/" }
func Render(string, string) (string, error)           { return "", nil }
func Command(string) (string, error)                  { return "", nil }
func Dispatch(string, string, string) (string, error) { return "", nil }
