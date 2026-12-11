package simtest

import (
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestMobileHistoryWaitsForDurableDraft(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "History draft", "Saved body")
			if err != nil {
				t.Fatal(err)
			}
			check := deviceBrowserCheck(t, ctx)
			t.Cleanup(func() {
				if t.Failed() {
					var diagnostic string
					_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`JSON.stringify({commands: window.__historyCommands, leave: window.__historyLeave, state: history.state, editor: document.querySelector('[data-gfw-screen]')?.dataset.gfwEditor})`), &diagnostic))
					t.Log(diagnostic)
				}
			})
			check(chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
				chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`"]`)), waitForFileScreen("/notes/"+note.ID),
				chromedp.Evaluate[chromedp.Void](`(() => {
					window.__historyRoot = document.querySelector('[data-gfw-screen]');
					window.__historyOriginal = window.__simPort.onmessage;
					window.__historyCommands = [];
					window.__simPort.onmessage = event => {
						const message = JSON.parse(event.data);
						if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
							const command = JSON.parse(atob(message.body || ''));
							window.__historyCommands.push(command.kind);
							if (command.kind === 'leave') window.__historyLeave = command;
							if (command.kind === 'leave' && command.choice === 'keep' && !window.__releaseHistory) {
								window.__heldHistoryCheckpoint = event;
								return;
							}
						}
						window.__historyOriginal(event);
					};
					const body = document.querySelector('textarea[name="body"]');
					body.value = 'Durable history draft';
					body.dispatchEvent(new Event('input', { bubbles: true }));
					history.back();
				})()`),
				chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Poll[chromedp.Void](`!!window.__heldHistoryCheckpoint && document.querySelector('[data-gfw-screen]') === window.__historyRoot`, chromedp.WithPollingTimeout(2*time.Second)),
				chromedp.Evaluate[chromedp.Void](`window.__releaseHistory = true; window.__historyOriginal(window.__heldHistoryCheckpoint)`),
				waitForFileScreen("/notes"), chromedp.Evaluate[chromedp.Void](`sessionStorage.clear(); history.forward()`),
				waitForFileScreen("/notes/"+note.ID),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Durable history draft'`))
			check(
				chromedp.Evaluate[chromedp.Void](`window.__historyRoot = document.querySelector('[data-gfw-screen]'); history.back()`),
				chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="cancel"]`)),
				chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="cancel"]`)),
				chromedp.Poll[chromedp.Void](`!document.querySelector('dialog') && document.querySelector('[data-gfw-screen]') === window.__historyRoot`))
			check(
				chromedp.Evaluate[chromedp.Void](`window.__releaseHistory = false; window.__heldHistoryCheckpoint = null; history.back()`),
				chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Poll[chromedp.Void](`!!window.__heldHistoryCheckpoint`),
				setMobileField(`textarea[name="body"]`, "Newer history draft"),
				chromedp.Evaluate[chromedp.Void](`window.__releaseHistory = true; window.__historyOriginal(window.__heldHistoryCheckpoint)`),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-form]').dataset.gfwError === 'true' && document.querySelector('[data-gfw-screen]') === window.__historyRoot && document.querySelector('textarea[name="body"]').value === 'Newer history draft'`))
			check(
				chromedp.Evaluate[chromedp.Void](`history.back()`),
				chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				waitForFileScreen("/notes"))
			var commands []string
			check(keep(chromedp.Evaluate[[]string](`window.__simPort.onmessage = window.__historyOriginal; window.__historyCommands`), &commands))
			for _, command := range commands {
				if command == "action" || command == "respond" || command == "service-result" || command == "file-result" {
					t.Fatalf("history leave replayed a mutation: %v", commands)
				}
			}
			persisted, err := service.Get(userContext, note.ID)
			if err != nil || persisted.Body != "Saved body" {
				t.Fatalf("keeping a history draft saved the note: %+v, %v", persisted, err)
			}
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestMobileBackgroundCheckpointSurvivesReload(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Background draft", "Saved body")
			if err != nil {
				t.Fatal(err)
			}
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
				chromedp.Evaluate[chromedp.Void](`(() => {
					const body = document.querySelector('textarea[name="body"]');
					body.value = 'Background checkpoint before debounce';
					body.dispatchEvent(new Event('input', { bubbles: true }));
					Object.defineProperty(document, 'hidden', { configurable: true, value: true });
					document.dispatchEvent(new Event('visibilitychange'));
				})()`),
				chromedp.Poll[chromedp.Void](`(() => { const editor = JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor || '{}'); return editor.revision === 1 && editor.dirty && editor.draftStored; })()`),
				chromedp.Evaluate[chromedp.Void](`sessionStorage.clear(); document.querySelector('[data-gfw-form]').dispatchEvent(new CustomEvent('gofastr:formresult', { bubbles: true, detail: { ok: true } }))`),
				chromedp.Reload(), waitForFileScreen("/notes/"+note.ID),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Background checkpoint before debounce'`))
			persisted, err := service.Get(userContext, note.ID)
			if err != nil || persisted.Body != "Saved body" {
				t.Fatalf("backgrounding saved the note instead of its draft: %+v, %v", persisted, err)
			}
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestMobileBackgroundCheckpointWaitsForDiscard(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Discard checkpoint", "Saved body")
			if err != nil {
				t.Fatal(err)
			}
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
				chromedp.Evaluate[chromedp.Void](`(() => {
					window.confirm = () => true;
					window.__discardOriginal = window.__simPort.onmessage;
					window.__discardCommands = [];
					window.__simPort.onmessage = event => {
						const message = JSON.parse(event.data);
						if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
							const command = JSON.parse(atob(message.body || ''));
							window.__discardCommands.push(command);
							if (command.kind === 'leave' && command.choice === 'discard' && !window.__releaseDiscard) {
								window.__heldDiscard = event;
								return;
							}
						}
						window.__discardOriginal(event);
					};
					const body = document.querySelector('textarea[name="body"]');
					body.value = 'Do not resurrect this discarded buffer';
					body.dispatchEvent(new Event('input', { bubbles: true }));
					document.querySelector('[data-gfw-discard]').click();
				})()`),
				chromedp.Poll[chromedp.Void](`!!window.__heldDiscard`),
				chromedp.Evaluate[chromedp.Void](`Object.defineProperty(document, 'hidden', { configurable: true, value: true }); document.dispatchEvent(new Event('visibilitychange'))`),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-form]').getAttribute('aria-busy') === 'true'`))
			var earlyCheckpoints int
			check(keep(chromedp.Evaluate[int](`window.__discardCommands.filter(command => command.kind === 'checkpoint').length`), &earlyCheckpoints))
			if earlyCheckpoints != 0 {
				t.Fatalf("background checkpoint overtook discard: %d", earlyCheckpoints)
			}
			check(chromedp.Evaluate[chromedp.Void](`window.__releaseDiscard = true; window.__discardOriginal(window.__heldDiscard)`),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Saved body' && !document.querySelector('[data-gfw-form]').hasAttribute('aria-busy')`),
				chromedp.Poll[chromedp.Void](`window.__discardCommands.some(command => command.kind === 'checkpoint' && command.values.body === 'Saved body')`),
				chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).dirty === false`),
				chromedp.Evaluate[chromedp.Void](`sessionStorage.clear()`), chromedp.Reload(), waitForFileScreen("/notes/"+note.ID),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Saved body'`))
			persisted, err := service.Get(userContext, note.ID)
			if err != nil || persisted.Body != "Saved body" {
				t.Fatalf("discard/background changed saved data: %+v, %v", persisted, err)
			}
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestRetainedCollectionRecoversReadWithoutReplayingActions(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Retained collection", "Saved content must not change")
			if err != nil {
				t.Fatal(err)
			}
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
				chromedp.Click(chromedp.CSS(`[data-gfw-selection-toggle]`)),
				chromedp.Click(chromedp.CSS(`[data-gfw-select="`+note.ID+`"]`)),
				chromedp.Evaluate[chromedp.Void](`(() => {
					window.__recoveryCommands = [];
					window.__retainedRoot = document.querySelector('[data-gfw-screen]');
					window.__retainedInstance = window.__retainedRoot.dataset.gfwInstance;
					window.__recoveryOriginal = window.__simPort.onmessage;
					window.__retireOnce = true;
					window.__simPort.onmessage = event => {
						const message = JSON.parse(event.data);
						if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
							const command = JSON.parse(atob(message.body || ''));
							window.__recoveryCommands.push({ kind: command.kind, route: command.route });
							if (command.kind === 'watch' && window.__retireOnce) {
								window.__retireOnce = false;
								const headers = { 'Content-Type': 'application/json', 'X-GoFastr-Mobile-Protocol': '1' };
								const csrf = window.__retainedRoot.querySelector('[name="_csrf"]');
								if (csrf) headers['X-CSRF-Token'] = csrf.value;
								const request = body => window.__gofastr_transport(new Request(new URL('/_mobile/actions', location.href), {
									method: 'POST', headers, body: JSON.stringify({ version: 1, connection: command.connection, ...body })
								})).then(reply => reply.json());
								void request({ kind: 'open', route: '/settings', values: {} }).then(reply => {
									window.__retiredReply = reply;
									if (reply.instance) return request({ kind: 'close', instance: reply.instance });
								}).catch(error => { window.__retirementError = error.message; });
								}
							}
						window.__recoveryOriginal(event);
					};
					document.dispatchEvent(new Event('visibilitychange'));
				})()`),
				chromedp.Poll[chromedp.Void](`window.__retiredReply?.instance && !window.__retiredReply.error`),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwInstance !== window.__retainedInstance && ['idle', 'watching'].includes(window.__retainedRoot.dataset.gfwLiveState)`),
				chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelector('[data-gfw-screen]') === window.__retainedRoot && document.querySelector('[data-gfw-select="%s"]').checked`, note.ID)))
			type tracedCommand struct {
				Kind  string `json:"kind"`
				Route string `json:"route"`
			}
			var commands []tracedCommand
			check(keep(chromedp.Evaluate[[]tracedCommand](`window.__simPort.onmessage = window.__recoveryOriginal; window.__recoveryCommands`), &commands))
			reopenedCollection := false
			for _, command := range commands {
				switch command.Kind {
				case "open-collection":
					reopenedCollection = true
					continue
				case "watch", "close":
					continue
				case "open":
					if command.Route == "/settings" {
						continue // The fixture opens settings to retire the list instance.
					}
				}
				t.Fatalf("read recovery issued %q for route %q: %+v", command.Kind, command.Route, commands)
			}
			if !reopenedCollection {
				t.Fatalf("read recovery did not open a replacement collection: %+v", commands)
			}
			persisted, err := service.Get(userContext, note.ID)
			if err != nil || persisted.Title != note.Title || persisted.Body != note.Body {
				t.Fatalf("read recovery changed the saved note: %+v, %v", persisted, err)
			}
			assertDeviceTraffic(t, traffic)
		})
	}
}
