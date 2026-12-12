package webview

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/browsersim"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/chromedp/chromedp"
)

func TestWebViewRefreshFromGoScreenSnapshots(t *testing.T) {
	if browsersim.Browser("") == "" {
		t.Skip("no Chromium found; set SIM_CHROME")
	}
	progress := nativeui.Progress{Label: "Copying", Value: 1, Max: 2}
	var noticeStep, editorStep, listStep, tableStep atomic.Int32
	advance := func(step *atomic.Int32) map[string]nativeui.Handle {
		return map[string]nativeui.Handle{"advance": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			step.Add(1)
			return nativeui.Result{}, nil
		}}
	}
	actions := []nativeui.Action{{ID: "advance", Label: "Advance", Primary: true}}
	app, err := nativeui.New("/notice",
		nativeui.Route{Path: "/notice", Actions: advance(&noticeStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Copy files", Actions: actions}
			switch step := noticeStep.Load(); step {
			case 0:
				screen.Progress = &progress
				screen.RichText = nativeui.RichText{{Text: "Preparing files."}}
			case 1:
				screen.RichText = nativeui.RichText{{Text: "Waiting for files."}}
			case 2:
				screen.Progress = &progress
			default:
				screen.Text = "Copy complete."
				if step >= 4 {
					screen.Progress = &progress
				}
				if step >= 5 {
					screen.Text = "Files ready."
					screen.Actions = nil
				}
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/edit", Actions: advance(&editorStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Edit note", Actions: actions, Form: &nativeui.Form{Fields: []nativeui.Field{
				{Key: "note", Kind: "text", Label: "Note", Value: "Saved note"},
			}}}
			if editorStep.Load() == 1 {
				screen.Progress = &progress
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/items", Actions: advance(&listStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Items", LargeTitle: true, List: &nativeui.List{}}
			if listStep.Load() == 0 {
				screen.List.Rows = []nativeui.Row{{ID: "item", Title: "Before", Destination: "/edit"}}
				screen.Actions = actions
			} else {
				screen.List.Rows = []nativeui.Row{{ID: "item", Title: "After", Destination: "/edit"}}
			}
			return screen, nil
		}},
		nativeui.Route{Path: "/stock", Actions: advance(&tableStep), Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			screen := nativeui.Screen{Title: "Stock", LargeTitle: true, Actions: actions, Table: &nativeui.Table{
				Columns: []nativeui.TableColumn{{ID: "item", Label: "Item", Sort: nativeui.TableSortText}},
				Rows:    []nativeui.TableRow{{ID: "box", Cells: []string{"Box"}}},
			}}
			switch tableStep.Load() {
			case 1:
				screen.Table.Rows[0].Cells[0] = "Updated box"
			case 2:
				screen.Title = "Stock ready"
				screen.Actions = []nativeui.Action{{ID: "advance", Label: "Finish", Primary: true}}
			case 3:
				screen.Table, screen.Actions, screen.Text = nil, nil, "Stock complete."
			}
			return screen, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer, err := New(app, mobileui.IOS)
	if err != nil {
		t.Fatal(err)
	}
	session := openWebViewBrowser(t, renderer, mobileui.IOS)
	poll := func(expression string) chromedp.Action[chromedp.Void] {
		return chromedp.Poll[chromedp.Void](expression, chromedp.WithPollingTimeout(5*time.Second))
	}
	check := func(t *testing.T, path string, actions ...chromedp.Action[chromedp.Void]) {
		t.Helper()
		if err := session.Navigate(path); err != nil {
			t.Fatal(err)
		}
		if err := chromedp.Do(session.Context(), append([]chromedp.Action[chromedp.Void]{poll("document.querySelector('[data-gfw-instance]')")}, actions...)...); err != nil {
			t.Fatalf("%v, browser errors %v, requests %v", err, session.Errors(), session.Requests())
		}
	}
	click := func() chromedp.Action[chromedp.Void] {
		return chromedp.Click(chromedp.CSS(`button[form="gfw-form"][value="advance"]`))
	}
	const progressVisible = `document.querySelector('[data-gfw-progress]:not([hidden]) progress')?.value === 1`
	const progressHidden = `!document.querySelector('[data-gfw-progress]:not([hidden])')`
	t.Run("read-only", func(t *testing.T) {
		check(t, "/notice",
			poll(progressVisible),
			click(), poll(progressHidden+` && document.querySelector('[data-gfw-rich-text]')?.textContent === 'Waiting for files.'`),
			click(), poll(progressVisible+` && !document.querySelector('[data-gfw-rich-text]') &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(progressHidden+` && document.querySelector('.gfw-text')?.textContent === 'Copy complete.' &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(progressVisible),
			click(), poll(`document.querySelector('.gfw-text')?.textContent === 'Files ready.' &&
				!document.querySelector('button[form="gfw-form"][value="advance"]') &&
				document.querySelector('[data-gfw-instance]')`),
		)
	})
	t.Run("editor", func(t *testing.T) {
		const sameEditor = ` && window.noteField === document.querySelector('[data-gfw-field="note"]') &&
			window.noteField.value === 'Unsaved note' &&
			window.noteInstance === document.querySelector('[data-gfw-instance]').dataset.gfwInstance`
		check(t, "/edit",
			poll(progressHidden),
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.noteField = document.querySelector('[data-gfw-field="note"]');
				window.noteInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
				window.noteField.value = 'Unsaved note';
				window.noteField.dispatchEvent(new Event('input', { bubbles: true }));
			})()`),
			click(), poll(progressVisible+sameEditor),
			click(), poll(progressHidden+sameEditor),
		)
	})
	t.Run("collection", func(t *testing.T) {
		check(t, "/items",
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.listForm = document.querySelector('[data-gfw-form]');
				window.listInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			})()`),
			click(), poll(`document.querySelector('[data-gfw-row="item"] h2')?.textContent === 'After' &&
				document.querySelector('[data-gfw-instance]').dataset.gfwInstance !== window.listInstance`),
			chromedp.Evaluate[chromedp.Void](`(() => {
				if (document.querySelector('button[form="gfw-form"][value="advance"]')) throw new Error('Advance is still visible');
				if (window.listForm !== document.querySelector('[data-gfw-form]')) throw new Error('Collection form was replaced');
				if (JSON.parse(document.querySelector('[data-gfw-config]').dataset.gfwConfig).defaultAction) throw new Error('Advance remains the default action');
			})()`),
		)
	})
	t.Run("table", func(t *testing.T) {
		check(t, "/stock",
			chromedp.Click(chromedp.CSS(`[data-gfw-table-sort="item"]`)),
			chromedp.Evaluate[chromedp.Void](`(() => {
				window.stockForm = document.querySelector('[data-gfw-form]');
				window.stockInstance = document.querySelector('[data-gfw-instance]').dataset.gfwInstance;
			})()`),
			click(), poll(`document.querySelector('[data-gfw-table-row="box"]')?.textContent.includes('Updated box') &&
				document.querySelector('[data-gfw-instance]').dataset.gfwInstance !== window.stockInstance &&
				window.stockForm === document.querySelector('[data-gfw-form]') &&
				document.querySelector('[data-gfw-table-col="item"]').getAttribute('aria-sort') === 'ascending'`),
			click(), poll(`document.querySelector('h1')?.textContent.trim() === 'Stock ready' &&
				document.querySelector('button[form="gfw-form"][value="advance"]')?.textContent.trim() === 'Finish' &&
				window.stockForm !== document.querySelector('[data-gfw-form]') &&
				document.querySelector('[data-gfw-instance]')`),
			click(), poll(`document.querySelector('.gfw-text')?.textContent === 'Stock complete.' &&
				!document.querySelector('[data-gfw-table-content]') &&
				!document.querySelector('button[form="gfw-form"][value="advance"]') &&
				document.querySelector('[data-gfw-instance]')`),
		)
	})
}
