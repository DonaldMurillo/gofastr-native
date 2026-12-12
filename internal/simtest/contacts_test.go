package simtest

import (
	"context"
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
	assertDeviceTraffic(t, traffic)
}
