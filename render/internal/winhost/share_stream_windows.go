package winhost

import (
	"context"
	"os"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// ShareStreamOptions configures StreamFileSharer. Zero values use os.TempDir
// and the Windows Share UI.
type ShareStreamOptions struct {
	TempDir string
	Workers *sync.WaitGroup
	// Present overrides the Windows Share UI handoff in tests. It runs on the
	// owner's thread after chunked staging completes and receives the staged
	// file paths. Calling answer releases and removes the staged directory.
	Present func(ctx context.Context, owner uintptr, title, text string, paths []string, answer func(nativeui.EffectStatus))
}

// StreamFileSharer builds DesktopServices.ShareStreamFiles using chunked
// private staging off the UI thread and either the Windows Share UI or
// opts.Present.
func StreamFileSharer(
	windowCtx context.Context,
	withOwner func(func(uintptr)),
	post func(func()),
	opts ShareStreamOptions,
) func(context.Context, sharing.Request, func(nativeui.EffectStatus)) {
	deliver := post
	if deliver == nil {
		deliver = func(fn func()) { fn() }
	}
	return func(ctx context.Context, request sharing.Request, answer func(nativeui.EffectStatus)) {
		if len(request.StreamFiles) == 0 || request.Validate() != nil || !validStreamShareFilenames(request.StreamFiles) {
			answer(nativeui.EffectFailed)
			return
		}
		opCtx, cancelOp := deriveStreamShareContext(windowCtx, ctx)
		if opCtx.Err() != nil {
			cancelOp()
			answer(nativeui.EffectCancelled)
			return
		}
		var once sync.Once
		settle := func(status nativeui.EffectStatus) {
			once.Do(func() {
				cancelOp()
				answer(status)
			})
		}
		tempDir := opts.TempDir
		if tempDir == "" {
			tempDir = os.TempDir()
		}
		run := func() {
			staged, paths, err := stageStreamShareFiles(opCtx, tempDir, request.StreamFiles)
			if err != nil {
				status := nativeui.EffectFailed
				if opCtx.Err() != nil {
					status = nativeui.EffectCancelled
				}
				deliver(func() { settle(status) })
				return
			}
			var mu sync.Mutex
			owned := staged
			take := func() *stagedShare {
				mu.Lock()
				defer mu.Unlock()
				cur := owned
				owned = nil
				return cur
			}
			// Guarantee staging cleanup even if window teardown drops the
			// posted UI callback after cancellation.
			stopCleanup := context.AfterFunc(opCtx, func() {
				if cur := take(); cur != nil {
					retireStagedShare(cur, false)
				}
			})
			deliver(func() {
				stopCleanup()
				cur := take()
				if cur == nil || opCtx.Err() != nil {
					retireStagedShare(cur, false)
					settle(nativeui.EffectCancelled)
					return
				}
				if opts.Present != nil {
					var releaseOnce sync.Once
					release := func() {
						releaseOnce.Do(func() {
							retireStagedShare(cur, false)
						})
					}
					stopPresentCleanup := context.AfterFunc(opCtx, release)
					called := false
					withOwner(func(hwnd uintptr) {
						called = true
						opts.Present(opCtx, hwnd, request.Title, request.Text, paths, func(status nativeui.EffectStatus) {
							stopPresentCleanup()
							release()
							if opCtx.Err() != nil {
								status = nativeui.EffectCancelled
							}
							deliver(func() { settle(status) })
						})
					})
					if !called {
						stopPresentCleanup()
						release()
						settle(nativeui.EffectCancelled)
					}
					return
				}
				status := nativeui.EffectFailed
				handed := false
				withOwner(func(hwnd uintptr) {
					handed = true
					status = showStagedShare(opCtx, hwnd, request.Title, request.Text, cur, paths, func(outcome nativeui.EffectStatus) {
						deliver(func() { settle(outcome) })
					})
				})
				if !handed {
					retireStagedShare(cur, false)
					settle(nativeui.EffectCancelled)
					return
				}
				if status != "" {
					settle(status)
				}
			})
		}
		if opts.Workers != nil {
			opts.Workers.Add(1)
			go func() {
				defer opts.Workers.Done()
				run()
			}()
			return
		}
		go run()
	}
}

func deriveStreamShareContext(windowCtx, opCtx context.Context) (context.Context, context.CancelFunc) {
	base := windowCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	var stop func() bool
	if opCtx != nil {
		stop = context.AfterFunc(opCtx, cancel)
		if opCtx.Err() != nil {
			cancel()
		}
	}
	return ctx, func() {
		if stop != nil {
			stop()
		}
		cancel()
	}
}
