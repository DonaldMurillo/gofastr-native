package webview

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/chromedp/chromedp"
)

func TestWebViewComposerBrowserInlineSubmit(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	var mu sync.Mutex
	messages := []string{"Welcome"}
	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			body := strings.Join(messages, "\n")
			count := len(messages)
			mu.Unlock()
			return nativeui.Screen{
				Title: "Launch",
				Text:  body,
				Composer: &nativeui.Composer{
					Action:      "send",
					Placeholder: "Message #launch",
					AutoScroll:  true,
					// A changing limit proves refreshes resync maxlength.
					MaxLength: 100 + count,
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				text := strings.TrimSpace(req.Values["body"])
				if text == "reject" {
					return nativeui.Result{}, &nativeui.ActionError{Code: "validation", Message: "Rejected message."}
				}
				mu.Lock()
				messages = append(messages, text)
				mu.Unlock()
				return nativeui.Result{Announcement: "Message sent"}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	if err := session.Navigate("/chat"); err != nil {
		t.Fatal(err)
	}
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	err = chromedp.Do(session.Context(),
		poll(`document.querySelector('[data-gfw-instance]') && document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput = document.querySelector('[data-gfw-composer-input]');
			window.composerInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			window.composerInput.value = 'Hello browser composer';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		poll(`document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('Hello browser composer') &&
			window.composerInput === document.querySelector('[data-gfw-composer-input]') &&
			window.composerInput.value === '' &&
			window.composerInstance === document.querySelector('[data-gfw-instance]').dataset.gfwInstance &&
			document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInitialMaxLength = window.composerInput.maxLength;
			window.composerInput.value = '<b>bold</b><img src=x onerror="window.composerXSS=1">';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		// Refreshed Screen.Text is set as text, never parsed as markup.
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('<b>bold</b>') &&
			window.composerInput.value === '' &&
			document.querySelector('[data-gfw-text] b, [data-gfw-text] img') === null &&
			window.composerXSS === undefined &&
			window.composerInput.maxLength === 103`),
		// While an IME composition is open, Send must not submit.
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.dispatchEvent(new CompositionEvent('compositionstart', { bubbles: true, data: '' }));
			window.composerInput.value = 'mid composition';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		poll(`document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		chromedp.Sleep(400*time.Millisecond),
		poll(`window.composerInput.value === 'mid composition' &&
			!document.querySelector('[data-gfw-text]')?.textContent.includes('mid composition')`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.dispatchEvent(new CompositionEvent('compositionend', { bubbles: true, data: 'mid composition' }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-text]')?.textContent.includes('mid composition') &&
			window.composerInput.value === ''`),
		chromedp.Evaluate[chromedp.Void](`(() => {
			window.composerInput.value = 'reject';
			window.composerInput.dispatchEvent(new Event('input', { bubbles: true }));
		})()`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(`document.querySelector('[data-gfw-status]')?.textContent.includes('Rejected message.') &&
			window.composerInput.value === 'reject' &&
			document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
	)
	if err != nil {
		t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
	}
	if len(session.Errors()) != 0 {
		t.Fatalf("unexpected browser errors: %v", session.Errors())
	}
}

func TestWebViewComposerBrowserEdit(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	var mu sync.Mutex
	message, editing := "[spec.pdf](/files/9) today", ""
	set := func(id string) nativeui.Handle {
		return func(context.Context, nativeui.Request) (nativeui.Result, error) {
			mu.Lock()
			defer mu.Unlock()
			editing = id
			return nativeui.Result{}, nil
		}
	}
	app, err := nativeui.New("/chat", nativeui.Route{
		Path: "/chat",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			mu.Lock()
			defer mu.Unlock()
			header := nativeui.HStack(8,
				nativeui.ButtonNode("Edit", "edit", nil), nativeui.ButtonNode("Cancel", "cancel", nil),
				nativeui.ButtonNode("Edit another", "edit-another", nil), nativeui.ButtonNode("Refresh", "refresh", nil))
			composer := &nativeui.Composer{Action: "send", Multiline: true, Header: &header}
			switch editing {
			case "m4":
				composer.Edit = &nativeui.ComposerEdit{ID: "m4", Content: []nativeui.ComposerInsert{{Text: "[spec.pdf](/files/9)", TokenLabel: "spec.pdf"}, {Text: " today"}}}
			case "m5":
				composer.Edit = &nativeui.ComposerEdit{ID: "m5", Content: []nativeui.ComposerInsert{{Text: "another message"}}}
			}
			return nativeui.Screen{Title: "Launch", Text: message, Composer: composer}, nil
		},
		Actions: map[string]nativeui.Handle{
			"edit": set("m4"), "cancel": set(""), "edit-another": set("m5"),
			"refresh": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				defer mu.Unlock()
				message += " (refreshed)"
				return nativeui.Result{}, nil
			},
			"send": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				mu.Lock()
				defer mu.Unlock()
				if req.Values[nativeui.ComposerEditValueKey] == "m4" {
					message = req.Values["body"]
				} else {
					message += " | New: " + req.Values["body"]
				}
				return nativeui.Result{}, nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	if err := session.Navigate("/chat"); err != nil {
		t.Fatal(err)
	}
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	const input = `document.querySelector('[data-gfw-composer-input]')`
	const displayedText = `document.querySelector('[data-gfw-text]')?.textContent`
	typed := func(text string) chromedp.Action[chromedp.Void] {
		return chromedp.Evaluate[chromedp.Void](`(() => { const i = ` + input + `; i.value = ` + strconv.Quote(text) + `; i.dispatchEvent(new Event('input', { bubbles: true })); })()`)
	}
	press := func(action string) chromedp.Action[chromedp.Void] {
		return chromedp.Click(chromedp.CSS(`[data-gfw-view-action="` + action + `"]`))
	}
	err = chromedp.Do(session.Context(),
		poll(`document.querySelector('[data-gfw-instance]') && document.querySelector('[data-gfw-composer-send]')?.disabled === true`),
		typed("my draft"),
		press("edit"),
		poll(input+`.value === 'spec.pdf today' && document.querySelectorAll('[data-gfw-composer-token]').length === 1 && document.activeElement === `+input),
		typed("work in progress"),
		press("refresh"),
		poll(displayedText+` === '[spec.pdf](/files/9) today (refreshed)' && `+input+`.value === 'work in progress'`),
		press("edit-another"),
		poll(input+`.value === 'another message'`),
		press("cancel"),
		poll(input+`.value === 'my draft' && document.querySelectorAll('[data-gfw-composer-token]').length === 0`),
		press("edit"),
		poll(input+`.value === 'spec.pdf today' && document.querySelector('[data-gfw-composer-send]')?.disabled === false`),
		typed("spec.pdf tomorrow"),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow' && `+input+`.value === 'my draft'`),
		press("refresh"),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow (refreshed)' && `+input+`.value === 'my draft'`),
		chromedp.Click(chromedp.CSS(`[data-gfw-composer-send]`)),
		poll(displayedText+` === '[spec.pdf](/files/9) tomorrow (refreshed) | New: my draft' && `+input+`.value === ''`),
	)
	if err != nil {
		t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
	}
	if len(session.Errors()) != 0 {
		t.Fatalf("unexpected browser errors: %v", session.Errors())
	}
}
