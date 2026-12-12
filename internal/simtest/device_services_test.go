package simtest

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
)

func TestNotesDeviceServicesProtocolWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			ctx, service, userContext, traffic := deviceNotesBrowser(t, platform)
			note, err := service.Save(userContext, "", "Device service fixture", "Saved baseline")
			if err != nil {
				t.Fatal(err)
			}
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
				check(clickMobileAction(label), chromedp.WaitVisible(chromedp.CSS(`[data-gfw-service-perform]`)),
					chromedp.Click(chromedp.CSS(`[data-gfw-service-perform]`)),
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
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Browser reminder", "Still only note metadata")
	if err != nil {
		t.Fatal(err)
	}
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
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS,
		chromedp.Flag("use-fake-ui-for-media-stream", true), chromedp.Flag("use-fake-device-for-media-stream", true))
	note, err := service.Save(userContext, "", "Browser audio fixture", "Chromium supplies a synthetic microphone.")
	if err != nil {
		t.Fatal(err)
	}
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
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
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
				// Showing live controls can move the link after a cursor window shrinks.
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
						if (request.method === 'POST' && new URL(request.url).pathname === '/_mobile/actions' && JSON.parse(atob(request.body || '')).kind === 'open-collection') {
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
			if len(traffic.errs) != 0 {
				t.Fatalf("live collection bridge errors: %v", traffic.errs)
			}
		})
	}
}

func TestNotesLivePagingWindowBoundary(t *testing.T) {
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
	if err != nil {
		t.Fatal(err)
	}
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
