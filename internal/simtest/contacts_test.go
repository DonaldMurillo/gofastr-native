package simtest

import (
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func TestNotesContactsPickerWebView(t *testing.T) {
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Contact picker fixture", "Saved text")
	if err != nil {
		t.Fatal(err)
	}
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

	// Deliver input after the completion has left the editor, before its reply.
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
				const command = JSON.parse(atob(message.body));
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

	// Race both completion reads, then let the input checkpoint finish before recovery.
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

	// Once displayed, removing the contact is an ordinary edit. Replay the
	// completion against that checkpoint and reopen without the session backup.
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
	ctx, service, userContext, traffic := deviceNotesBrowser(t, mobileui.IOS)
	note, err := service.Save(userContext, "", "Large contact draft", strings.Repeat("x", 550000))
	if err != nil {
		t.Fatal(err)
	}
	check := deviceBrowserCheck(t, ctx)
	check(chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
		_, err := cdp.Call(ctx, tab, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: `
			window.__gofastrDeviceServices = {
				capabilities: async () => ({'contacts/v1':'available'}),
				perform: async () => ({status:'completed', contacts:{contacts:[{id:'one', givenName:'Ada'}]}})
			};`})
		return err
	}), chromedp.Navigate(origin+"/notes/"+note.ID), waitForFileScreen("/notes/"+note.ID))
	check(clickMobileAction("Pick contact"), chromedp.WaitVisible(chromedp.CSS("[data-gfw-service-perform]")),
		chromedp.Click(chromedp.CSS("[data-gfw-service-perform]")),
		chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-status][aria-live=assertive]')?.textContent.includes('could not be safely stored')`),
		chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-service]') &&
			document.querySelector('textarea[name=body]').value === 'x'.repeat(550000) + '\nAda'`))
	check(chromedp.Evaluate[chromedp.Void](`document.querySelector('textarea[name=body]').select()`),
		chromedp.KeyEvent("y"),
		chromedp.Poll[chromedp.Void](`document.querySelector('textarea[name=body]').value === 'y' &&
			JSON.parse(document.querySelector('[data-gfw-screen]').dataset.gfwEditor).draftStored`))
	assertDeviceTraffic(t, traffic)
}
