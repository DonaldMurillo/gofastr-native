package simtest

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestNotesDeviceServicesProtocolWebView(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Device service fixture", "Saved baseline")
			mustErr(t, err)
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
				_, err := cdp.Call(ctx, tab, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: fmt.Sprintf(`
					window.__deviceRequests = [];
					window.__deviceOutcome = 'completed';
					window.__gofastrDeviceServices = {
						capabilities: async () => Object.fromEntries(['notifications/v1', 'sharing/v1', 'clipboard/v1', 'audio/v1'].map(key => [key, 'available'])),
						perform: async request => {
							window.__deviceRequests.push(JSON.parse(JSON.stringify(request)));
							if (request.audio && window.__deviceOutcome === 'completed') return {
								status: 'completed', durationMillis: 1000,
								file: { name: 'voice-fixture.wav', mediaType: 'audio/wav', data: %s }
							};
							return { status: window.__deviceOutcome, ...(request.notification ? { identifier: request.notification.identifier } : {}) };
						}
					};`, mustJSON(deviceAudioFixture()))})
				return err
			}), chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
				setMobileField(`input[name="title"]`, "Unsaved service title"),
				setMobileField(`textarea[name="body"]`, "Private unsaved text café"),
				setMobileField(`input[name="reminder_date"]`, "2099-12-31"),
				setMobileField(`input[name="reminder_time"]`, "09:30"))
			perform := func(label string) {
				t.Helper()
				check(clickMobileAction(label), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-service-perform]`)), chromedp.Click(chromedp.CSS(`[data-gfw-service-perform]`)),
					chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]')`))
			}
			perform("Share note")
			check(chromedp.Poll[chromedp.Void](`window.__deviceRequests.length === 1 && window.__deviceRequests[0].share.text === 'Unsaved service title\n\nPrivate unsaved text café' && new TextDecoder().decode(Uint8Array.from(atob(window.__deviceRequests[0].share.files[0].data), character => character.charCodeAt(0))) === window.__deviceRequests[0].share.text`))
			perform("Copy note")
			check(chromedp.Poll[chromedp.Void](`window.__deviceRequests.length === 2 && window.__deviceRequests[1].clipboard.text === window.__deviceRequests[0].share.text`),
				chromedp.Evaluate[chromedp.Void](`window.__deviceOutcome = 'denied'`))
			perform("Copy note")
			check(chromedp.Poll[chromedp.Void](`document.body.innerText.includes('Device access denied') && window.__deviceRequests.length === 3`),
				chromedp.Evaluate[chromedp.Void](`window.__deviceOutcome = 'completed'`))
			perform("Schedule reminder")
			check(chromedp.Poll[chromedp.Void](`window.__deviceRequests.length === 4 && window.__deviceRequests[3].notification.date === '2099-12-31' && window.__deviceRequests[3].notification.time === '09:30'`))
			perform("Check reminder status")
			perform("Cancel reminder")
			check(chromedp.Poll[chromedp.Void](`window.__deviceRequests.length === 6 && window.__deviceRequests[4].notification.operation === 'status' && window.__deviceRequests[5].notification.operation === 'cancel' && document.querySelector('textarea[name="body"]').value === 'Private unsaved text café'`))
			perform("Record audio")
			check(chromedp.WaitVisible(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.Click(chromedp.CSS(`dialog[open] [data-cui-confirm-part="accept-danger"]`)),
				chromedp.WaitVisible(chromedp.CSS(`[data-gfw-audio-playback]`)))
			var recordingURL string
			check(keep(chromedp.Location(), &recordingURL), chromedp.Poll[chromedp.Void](`window.__deviceRequests.length === 7 && !!document.querySelector('[data-gfw-audio-playback]').src`))
			check(chromedp.Navigate(recordingURL), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-audio-playback]`)))
			perform("Share file")
			check(chromedp.Poll[chromedp.Void](fmt.Sprintf(`window.__deviceRequests.length === 1 && window.__deviceRequests[0].share.files[0].data === %s && window.__deviceRequests[0].share.files[0].mediaType === 'audio/wav'`, mustJSON(deviceAudioFixture()))),
				chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Private unsaved text café' && document.querySelector('[data-gfw-attachments]').textContent.includes('voice-fixture.wav')`))
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestNotesBrowserReminderUnsupported(t *testing.T) {
	t.Parallel()
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Browser reminder", "Still only note metadata")
	mustErr(t, err)
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
		setMobileField(`input[name="reminder_date"]`, "2099-12-31"), setMobileField(`input[name="reminder_time"]`, "09:30"),
		clickMobileAction("Schedule reminder"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-service]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-service]').textContent.includes('Scheduled reminders are unavailable in a plain browser')`),
		chromedp.Click(chromedp.CSS(`[data-gfw-service-perform]`)),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]') && document.body.innerText.includes('unsupported in this host')`))
	assertDeviceTraffic(t, traffic)
}

func TestNotesAudioRecordingBrowser(t *testing.T) {
	t.Parallel()
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS,
		chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	note, err := service.Save(userContext, "", "Browser audio fixture", "Chromium supplies a synthetic microphone.")
	mustErr(t, err)
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
		clickMobileAction("Record audio"), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-audio-record]`)),
		chromedp.Click(chromedp.CSS(`[data-gfw-audio-record]`)),
		chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-audio-stop]') && !document.querySelector('[data-gfw-audio-stop]').hidden && !document.querySelector('[data-gfw-audio-stop]').disabled`),
		chromedp.Evaluate[chromedp.Void](`window.__recordingStarted = performance.now()`),
		chromedp.Poll[chromedp.Void](`performance.now() - window.__recordingStarted > 400`),
		chromedp.Click(chromedp.CSS(`[data-gfw-audio-stop]`)),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-audio-accept]')?.disabled === false`),
		chromedp.Click(chromedp.CSS(`[data-gfw-audio-accept]`)),
		chromedp.WaitVisible(chromedp.CSS(`[data-gfw-audio-playback]`)),
		chromedp.Evaluate[chromedp.Void](`document.querySelector('[data-gfw-audio-playback]').load()`),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-audio-playback]').readyState >= 2 && !document.querySelector('[data-gfw-audio-playback]').error`))
	assertDeviceTraffic(t, traffic)
}

func assertDeviceTraffic(t *testing.T, traffic *stats) {
	t.Helper()
	traffic.mu.Lock()
	defer traffic.mu.Unlock()
	if len(traffic.errs) != 0 {
		t.Fatalf("device bridge errors: %s", strings.Join(traffic.errs, "; "))
	}
}

func TestNotesLivePagingWebView(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			for index := 0; index < 235; index++ {
				if _, err := service.Save(userContext, "", fmt.Sprintf("Paged seed %03d", index), "Owner-scoped repository paging fixture"); err != nil {
					t.Fatal(err)
				}
			}
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
				chromedp.Poll[chromedp.Void](`document.querySelectorAll('a.gfm-row').length === 10 && !!document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
				chromedp.Evaluate[chromedp.Void](`window.__deviceSeen = new Set(Array.from(document.querySelectorAll('a.gfm-row'), row => row.textContent.match(/Paged seed \d+/)?.[0]).filter(Boolean))`))
			for batch := 0; batch < 20; batch++ {
				check(chromedp.WaitVisible(chromedp.CSS(`[data-gfw-load-more]`)),
					chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwLiveState === 'watching'`),
					chromedp.Evaluate[chromedp.Void](`window.__deviceBeforePage = document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
					chromedp.Click(chromedp.CSS(`[data-gfw-load-more]`)),
					chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]').dataset.gfwInstance && document.querySelector('[data-gfw-screen]').dataset.gfwInstance !== window.__deviceBeforePage`),
					chromedp.Evaluate[chromedp.Void](`Array.from(document.querySelectorAll('a.gfm-row'), row => row.textContent.match(/Paged seed \d+/)?.[0]).filter(Boolean).forEach(title => window.__deviceSeen.add(title))`))
			}
			check(chromedp.Poll[chromedp.Void](`window.__deviceSeen.size >= 210`),
				chromedp.Navigate(origin+"/notes?view=active&tag=&order=title&search=&page=1"), waitForFileScreen("/notes?view=active&tag=&order=title&search=&page=1"),
				chromedp.Poll[chromedp.Void](`document.querySelectorAll('a.gfm-row').length === 10 && !!document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
				chromedp.Evaluate[chromedp.Void](`(() => {
					const selected = document.querySelector('[data-gfw-select]');
					selected.click();
					window.__deviceSelected = selected.dataset.gfwSelect;
				})()`),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-select="' + window.__deviceSelected + '"]').checked`))
			check(chromedp.Evaluate[chromedp.Void](`(async () => {
				const send = async command => {
					const response = await window.__gofastr_transport('/_mobile/actions', {
						method: 'POST', headers: { 'Content-Type': 'application/json', 'X-GoFastr-Mobile-Protocol': '1', ...(document.querySelector('[name="_csrf"]') ? { 'X-CSRF-Token': document.querySelector('[name="_csrf"]').value } : {}) },
						body: JSON.stringify({ version: 1, revision: 0, ...command })
					});
					const reply = await response.json();
					if (!response.ok || reply.error) throw new Error(reply.error?.message || 'The independent renderer request failed.');
					return reply;
				};
				const capabilities = Object.fromEntries(['navigation/v1', 'editor/v1', 'drafts/v1', 'presentation/v1', 'files/v1', 'photos/v1', 'sharing/v1', 'clipboard/v1', 'notifications/v1', 'audio/v1', 'live/v1', 'gofastr.media/v1'].map(key => [key, 'available']));
				const { connection } = await send({ kind: 'hello', hello: { minimum: 1, maximum: 1, renderer: 'webview', capabilities } });
				const { instance } = await send({ kind: 'open', connection, route: '/notes/new' });
				const command = { connection, instance, requestId: 'independent-live-save', action: 'save', values: { title: '000 Live added beyond initial snapshot', body: 'An independent renderer command invalidates the visible collection.' } };
				await send({ ...command, kind: 'action' });
				await send({ ...command, kind: 'complete' });
				await send({ kind: 'close', connection, instance, values: {} });
			})()`, chromedp.EvalAwaitPromise),
				chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('a.gfm-row')).some(row => row.textContent.includes('Live added beyond initial snapshot'))`, chromedp.WithPollingTimeout(15*time.Second)),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-select="' + window.__deviceSelected + '"]')?.checked === true`),
				chromedp.WaitVisible(chromedp.CSS(`[data-gfw-live-cancel]`)),
				chromedp.Click(chromedp.CSS(`[data-gfw-live-cancel]`)),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwLiveState === 'cancelled'`),
				chromedp.Evaluate[chromedp.Void](`window.__deviceOriginalPort = window.__simPort.onmessage;
					window.__simPort.onmessage = event => {
						const request = JSON.parse(event.data);
						const raw = typeof request.textBody === 'string' ? request.textBody : atob(request.body || '');
						if (request.method === 'POST' && new URL(request.url).pathname === '/_mobile/actions' && JSON.parse(raw).kind === 'open-collection') {
							window.__simPort.postMessage(JSON.stringify({ id: request.id, error: 'Read outage fixture' }));
						} else window.__deviceOriginalPort(event);
					}`),
				chromedp.Click(chromedp.CSS(`[data-gfw-live-retry]`)),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwLiveState === 'error' && document.querySelector('[data-gfw-live-status]').textContent.includes('Read outage fixture')`),
				chromedp.Evaluate[chromedp.Void](`window.__simPort.onmessage = window.__deviceOriginalPort`),
				chromedp.Click(chromedp.CSS(`[data-gfw-live-retry]`)),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwLiveState === 'watching' && document.querySelector('[data-gfw-select="' + window.__deviceSelected + '"]')?.checked === true`))
			traffic.mu.Lock()
			defer traffic.mu.Unlock()
			mustErrIf(t, len(traffic.errs) != 0, "live collection bridge errors: %v", traffic.errs)
		})
	}
}

func TestNotesLivePagingWindowBoundary(t *testing.T) {
	t.Parallel()
	ctx, service, userContext, _ := deviceNotesBrowser(t, mobileui.Android)
	for index := 0; index < 235; index++ {
		if _, err := service.Save(userContext, "", fmt.Sprintf("Paged seed %03d", index), "Owner-scoped repository paging fixture"); err != nil {
			t.Fatal(err)
		}
	}
	check := deviceBrowserCheck(t, ctx)
	for attempt := 0; attempt < 10; attempt++ {
		check(chromedp.Navigate(origin+"/notes?page=10"), waitForFileScreen("/notes?page=10"),
			chromedp.Poll[chromedp.Void](`document.querySelectorAll('a.gfm-row').length === 100 && !!document.querySelector('[data-gfw-screen]').dataset.gfwInstance`))
		for batch := 0; batch < 2; batch++ {
			check(chromedp.WaitVisible(chromedp.CSS(`[data-gfw-load-more]`)),
				chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-screen]').dataset.gfwLiveState === 'watching'`),
				chromedp.Evaluate[chromedp.Void](`window.__deviceBeforePage = document.querySelector('[data-gfw-screen]').dataset.gfwInstance`),
				chromedp.Click(chromedp.CSS(`[data-gfw-load-more]`)),
				chromedp.Poll[chromedp.Void](`!!document.querySelector('[data-gfw-screen]').dataset.gfwInstance && document.querySelector('[data-gfw-screen]').dataset.gfwInstance !== window.__deviceBeforePage`),
				chromedp.Poll[chromedp.Void](fmt.Sprintf(`document.querySelectorAll('a.gfm-row').length === %d`, (batch+1)*10)))
		}
	}
}

func deviceNotesBrowser(t *testing.T, platform mobileui.Platform, options ...chromedp.ExecAllocatorOption) (context.Context, *notes.Service, context.Context, *stats) {
	t.Helper()
	app, directory, host := screensHost(t, platform)
	user, err := localapp.LoadOrMint(directory)
	mustErr(t, err)
	ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android, options...)
	return ctx, notesapp.Service(app), handler.SetUser(context.Background(), user), traffic
}

func deviceBrowserCheck(t *testing.T, ctx context.Context) func(...chromedp.Action[chromedp.Void]) {
	t.Helper()
	stage := 0
	return func(actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		stage++
		stageContext, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := chromedp.Do(stageContext, actions...); err != nil {
			var body, location, details string
			_ = chromedp.Do(ctx, keep(chromedp.Text(chromedp.CSS("body")), &body), keep(chromedp.Location(), &location),
				keep(chromedp.Evaluate[string](`JSON.stringify({ screens: Array.from(document.querySelectorAll('[data-gfw-screen]'), root => ({ hidden: root.hidden, instance: root.dataset.gfwInstance, route: JSON.parse(root.dataset.gfwConfig || '{}').route })), modules: Object.keys(window.__gofastr?.loadedModules || {}), transport: typeof window.__gofastr_transport, rows: document.querySelectorAll('a.gfm-row').length })`), &details))
			t.Fatalf("device service stage %d: %v\n%s\n%s\n%s", stage, err, location, details, body)
		}
	}
}

func deviceAudioFixture() string {
	return base64.StdEncoding.EncodeToString(fixtures.WAV(8000, 16000).Data)
}

func TestMobileHistoryWaitsForDurableDraft(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "History draft", "Saved body")
			mustErr(t, err)
			check := deviceBrowserCheck(t, ctx)
			t.Cleanup(func() {
				if t.Failed() {
					var diagnostic string
					_ = chromedp.Do(ctx, keep(chromedp.Evaluate[string](`JSON.stringify({commands: window.__historyCommands, leave: window.__historyLeave, state: history.state, editor: document.querySelector('[data-gfw-screen]')?.dataset.gfwEditor})`), &diagnostic))
					t.Log(diagnostic)
				}
			})
			check(chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"), chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`"]`)), waitForFileScreen("/notes/"+note.ID),
				chromedp.Evaluate[chromedp.Void](`(() => {
					window.__historyRoot = document.querySelector('[data-gfw-screen]');
					window.__historyOriginal = window.__simPort.onmessage;
					window.__historyCommands = [];
					window.__simPort.onmessage = event => {
						const message = JSON.parse(event.data);
						if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
							const command = JSON.parse(typeof message.textBody === 'string' ? message.textBody : atob(message.body || ''));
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
				mustErrIf(t, command == "action" || command == "respond" || command == "service-result" || command == "file-result", "history leave replayed a mutation: %v", commands)
			}
			persisted, err := service.Get(userContext, note.ID)
			mustErrIf(t, err != nil || persisted.Body != "Saved body", "keeping a history draft saved the note: %+v, %v", persisted, err)
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestMobileBackgroundCheckpointSurvivesReload(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Background draft", "Saved body")
			mustErr(t, err)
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
			mustErrIf(t, err != nil || persisted.Body != "Saved body", "backgrounding saved the note instead of its draft: %+v, %v", persisted, err)
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestMobileBackgroundCheckpointWaitsForDiscard(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Discard checkpoint", "Saved body")
			mustErr(t, err)
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
				chromedp.Evaluate[chromedp.Void](`(() => {
					window.confirm = () => true;
					window.__discardOriginal = window.__simPort.onmessage;
					window.__discardCommands = [];
					window.__simPort.onmessage = event => {
						const message = JSON.parse(event.data);
						if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
							const command = JSON.parse(typeof message.textBody === 'string' ? message.textBody : atob(message.body || ''));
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
			mustErrIf(t, earlyCheckpoints != 0, "background checkpoint overtook discard: %d", earlyCheckpoints)
			check(chromedp.Evaluate[chromedp.Void](`window.__releaseDiscard = true; window.__discardOriginal(window.__heldDiscard)`),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Saved body' && !document.querySelector('[data-gfw-form]').hasAttribute('aria-busy')`),
				chromedp.Poll[chromedp.Void](`window.__discardCommands.some(command => command.kind === 'checkpoint' && command.values.body === 'Saved body')`),
				chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).dirty === false`),
				chromedp.Evaluate[chromedp.Void](`sessionStorage.clear()`), chromedp.Reload(), waitForFileScreen("/notes/"+note.ID),
				chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name="body"]').value === 'Saved body'`))
			persisted, err := service.Get(userContext, note.ID)
			mustErrIf(t, err != nil || persisted.Body != "Saved body", "discard/background changed saved data: %+v, %v", persisted, err)
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestRetainedCollectionRecoversReadWithoutReplayingActions(t *testing.T) {
	t.Parallel()
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			t.Parallel()
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Retained collection", "Saved content must not change")
			mustErr(t, err)
			check := deviceBrowserCheck(t, ctx)
			check(chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"), chromedp.Click(chromedp.CSS(`[data-gfw-selection-toggle]`)),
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
							const command = JSON.parse(typeof message.textBody === 'string' ? message.textBody : atob(message.body || ''));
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
						continue
					}
				}
				t.Fatalf("read recovery issued %q for route %q: %+v", command.Kind, command.Route, commands)
			}
			mustErrIf(t, !reopenedCollection, "read recovery did not open a replacement collection: %+v", commands)
			persisted, err := service.Get(userContext, note.ID)
			mustErrIf(t, err != nil || persisted.Title != note.Title || persisted.Body != note.Body, "read recovery changed the saved note: %+v, %v", persisted, err)
			assertDeviceTraffic(t, traffic)
		})
	}
}

func TestNotesContactsPickerWebView(t *testing.T) {
	t.Parallel()
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Contact picker fixture", "Saved text")
	mustErr(t, err)
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := cdp.Call(ctx, tab, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: `
 window.__contactStatus = 'completed';
 window.__contactRequests = [];
 window.__gofastrDeviceServices = {
 capabilities: async () => ({'contacts/v1':'available'}),
 perform: async request => {
 window.__contactRequests.push(request);
 if(window.__contactStatus !== 'completed') return {status:window.__contactStatus};
 const contacts=[{id:'opaque-1',givenName:'Ada',familyName:'Lovelace',phones:[{label:'mobile',value:'+123'}]}];
 if(request.contacts.multiple) contacts.push({id:'opaque-2',givenName:'Grace',familyName:'Hopper',phones:[{label:'work',value:'+456'}]});
 return {status:'completed',contacts:{contacts}};
 }
 };`})
		return err
	}), chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID))
	perform := func(label string) {
		t.Helper()
		check(clickMobileAction(label), chromedp.WaitVisible(chromedp.CSS("[data-gfw-service-perform]")), chromedp.Click(chromedp.CSS("[data-gfw-service-perform]")), chromedp.Poll[chromedp.Void]("!document.querySelector('[data-gfw-service]')"))
	}
	check(chromedp.Poll[chromedp.Void](`!document.querySelector('button[value="calendar"]')`))
	perform("Pick contact")
	check(chromedp.Poll[chromedp.Void]("document.body.innerText.includes('Picked: Ada Lovelace +123') && window.__contactRequests.length === 1 && !window.__contactRequests[0].contacts.multiple"), chromedp.Evaluate[chromedp.Void]("window.__contactStatus='cancelled'"))
	perform("Pick contact")
	check(chromedp.Poll[chromedp.Void]("document.body.innerText.includes('Device action cancelled') && window.__contactRequests.length === 2"),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name=body]').value === 'Saved text\nAda Lovelace +123'`),
		chromedp.Evaluate[chromedp.Void]("window.__contactStatus='completed'"))
	perform("Pick contacts")
	check(chromedp.Poll[chromedp.Void]("document.body.innerText.includes('Picked: Ada Lovelace +123, Grace Hopper +456') && window.__contactRequests[2].contacts.multiple"),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name=body]').value === 'Saved text\nAda Lovelace +123\nAda Lovelace +123\nGrace Hopper +456'`))
	check(chromedp.Evaluate[chromedp.Void](`(() => {
		const send = window.__simPort.onmessage;
		const body = document.querySelector('textarea[name=body]');
		const edit = value => {
			body.value = value;
			body.dispatchEvent(new Event('input', {bubbles: true}));
		};
		edit('First edit');
		edit('Second edit');
		window.__completions = [];
		window.__edits = ['Newer edit'];
		let picked;
		window.__simPort.onmessage = event => {
			const message = JSON.parse(event.data);
			if (message.method === 'POST' && new URL(message.url).pathname === '/_mobile/actions') {
				const command = JSON.parse(typeof message.textBody === 'string' ? message.textBody : atob(message.body || ''));
				if (command.kind === 'service-result') picked = command.requestId;
				if (command.kind === 'complete' && command.requestId === picked) {
					window.__completions.push([command.revision, command.unappliedRevision]);
					window.__picked = command;
					if (window.__edits.length) edit(window.__edits.shift());
				}
			}
			send(event);
		};
	})()`))
	perform("Pick contact")
	check(chromedp.Poll[chromedp.Void](`JSON.stringify(window.__completions) === '[[2,null],[3,2]]' && window.__contactRequests.length === 4 &&
		document.querySelector('textarea[name=body]').value === 'Newer edit\nAda Lovelace +123'`))
	check(chromedp.Evaluate[chromedp.Void](`window.__edits = ['Newer edit 1', 'Newer edit 2']; window.__completions = []`),
		clickMobileAction("Pick contact"), chromedp.WaitVisible(chromedp.CSS("[data-gfw-service-perform]")),
		chromedp.Click(chromedp.CSS("[data-gfw-service-perform]")),
		chromedp.WaitVisible(chromedp.CSS("[data-gfw-service-complete]")),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).values.body.startsWith('Newer edit 2')`),
		chromedp.Click(chromedp.CSS("[data-gfw-service-complete]")),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]')`))
	check(chromedp.Evaluate[chromedp.Void](`(() => {
		const body = document.querySelector('textarea[name=body]').value;
		if (JSON.stringify(window.__completions) !== '[[3,null],[4,3],[5,4]]' ||
			window.__contactRequests.length !== 5 || body !== 'Newer edit 2\nAda Lovelace +123') {
			throw new Error(JSON.stringify({completions: window.__completions, picks: window.__contactRequests.length, body}));
		}
	})()`))
	check(setMobileField("textarea[name=body]", "Newer edit 2"),
		chromedp.Poll[chromedp.Void](`JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).values.body === 'Newer edit 2'`),
		chromedp.Evaluate[chromedp.Void](`(async () => {
			const headers = {'Content-Type': 'application/json', 'X-GoFastr-Mobile-Protocol': '1'};
			const csrf = document.querySelector('[name="_csrf"]');
			if (csrf) headers['X-CSRF-Token'] = csrf.value;
			const command = window.__picked;
			command.revision++;
			delete command.unappliedRevision;
			command.values.body = document.querySelector('textarea[name=body]').value;
			const response = await window.__gofastr_transport('/_mobile/actions', {method: 'POST', headers, body: JSON.stringify(command)});
			const reply = await response.json();
			if (reply.error || reply.draftAppended || reply.editor.values.body !== 'Newer edit 2') throw new Error('Replay restored the deleted contact');
			sessionStorage.clear();
		})()`, chromedp.EvalAwaitPromise),
		chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name=body]').value === 'Newer edit 2'`))
	assertDeviceTraffic(t, traffic)
}

func TestNotesContactsPickerDraftLimitWebView(t *testing.T) {
	t.Parallel()
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Large contact draft", strings.Repeat("x", 550000))
	mustErr(t, err)
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := cdp.Call(ctx, tab, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: `
			window.__gofastrDeviceServices = {
				capabilities: async () => ({'contacts/v1':'available'}),
				perform: async () => ({status:'completed', contacts:{contacts:[{id:'one', givenName:'Ada'}]}})
			};`})
		return err
	}), chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID))
	check(clickMobileAction("Pick contact"), chromedp.WaitVisible(chromedp.CSS("[data-gfw-service-perform]")), chromedp.Click(chromedp.CSS("[data-gfw-service-perform]")),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-status][aria-live=assertive]')?.textContent.includes('could not be safely stored')`),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]') &&
			document.querySelector('textarea[name=body]').value === 'x'.repeat(550000) + '\nAda'`))
	check(chromedp.Evaluate[chromedp.Void](`document.querySelector('textarea[name=body]').select()`), chromedp.KeyEvent("y"),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name=body]').value === 'y' &&
			JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).draftStored`))
	assertDeviceTraffic(t, traffic)
}
