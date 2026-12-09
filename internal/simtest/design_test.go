package simtest

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notes"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesapp"
	"github.com/DonaldMurillo/gofastr-native/render/webview/mobileui"
	"github.com/DonaldMurillo/gofastr/core/handler"
	"github.com/DonaldMurillo/gofastr/framework/localapp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/chromedp"
)

func TestNotesVisualHierarchyWebView(t *testing.T) {
	for _, platform := range []mobileui.Platform{mobileui.IOS, mobileui.Android} {
		t.Run(string(platform), func(t *testing.T) {
			app, directory, host := screensHost(t, platform)
			photo := image.NewRGBA(image.Rect(0, 0, 800, 480))
			draw.Draw(photo, photo.Bounds(), &image.Uniform{C: color.RGBA{R: 165, G: 188, B: 187, A: 255}}, image.Point{}, draw.Src)
			draw.Draw(photo, image.Rect(0, 300, 800, 480), &image.Uniform{C: color.RGBA{R: 88, G: 117, B: 100, A: 255}}, image.Point{}, draw.Src)
			var photoBytes bytes.Buffer
			if err := jpeg.Encode(&photoBytes, photo, &jpeg.Options{Quality: 85}); err != nil {
				t.Fatal(err)
			}
			user, err := localapp.LoadOrMint(directory)
			if err != nil {
				t.Fatal(err)
			}
			userContext := handler.SetUser(context.Background(), user)
			service := notesapp.Service(app)
			note, err := service.SaveDetails(userContext, "", "A little space for good ideas", "A quiet place to think, collect, and make things.\n\nKeep the writing simple. Everything else can wait.", notes.Details{Pinned: true, Tag: "ideas"})
			if err != nil {
				t.Fatal(err)
			}
			collection, err := service.Collection(userContext, notes.Query{Page: 1})
			if err != nil || len(collection.Notes) != 1 || collection.Notes[0].Body == "" || !collection.Notes[0].Pinned {
				row, _ := app.MustCrudHandler("notes").GetOne(userContext, note.ID, nil)
				t.Fatalf("collection must retain visual preview metadata: %+v, %v; source=%+v", collection, err, row)
			}
			if _, err := service.Save(userContext, "", "Weekend wandering", "The bookshop on the corner. A long walk home. Coffee with no plans."); err != nil {
				t.Fatal(err)
			}
			store, err := files.NewStore(filepath.Join(directory, "mobile-files"))
			if err != nil {
				t.Fatal(err)
			}
			file, err := store.Put(userContext, note.ID, files.Document{Name: "Thoughts for later.md", MediaType: "text/markdown", Data: []byte("# Thoughts for later\n\nGood ideas need a little room to grow.")})
			if err != nil {
				t.Fatal(err)
			}
			photoFile, err := store.Put(userContext, note.ID, files.Document{Name: "A quiet afternoon.jpg", MediaType: "image/jpeg", Data: photoBytes.Bytes()})
			if err != nil {
				t.Fatal(err)
			}
			for _, scheme := range []string{"light", "dark"} {
				t.Run(scheme, func(t *testing.T) {
					ctx, traffic := mobileScreensBrowser(t, host, platform == mobileui.Android)
					check := deviceBrowserCheck(t, ctx)
					shot := func(name string) chromedp.Action[chromedp.Void] {
						return chromedp.Func(func(ctx context.Context, tab *chromedp.Target) error {
							var photoRect []float64
							if strings.HasPrefix(name, "photo-detail-") {
								var err error
								if photoRect, err = chromedp.Evaluate[[]float64](`(async () => {
									const photo = document.querySelector('[data-gfw-file-preview] img');
									await photo.decode();
									await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
									const rect = photo.getBoundingClientRect();
									return [rect.x, rect.y, rect.width, rect.height, innerWidth];
								})()`, chromedp.EvalAwaitPromise)(ctx, tab); err != nil {
									return err
								}
							}
							pixels, err := chromedp.CaptureScreenshot()(ctx, tab)
							if err != nil {
								return err
							}
							if len(photoRect) != 0 {
								preview, err := png.Decode(bytes.NewReader(pixels))
								if err != nil {
									return err
								}
								scale := float64(preview.Bounds().Dx()) / photoRect[4]
								point := image.Pt(int((photoRect[0]+photoRect[2]/2)*scale), int((photoRect[1]+photoRect[3]/4)*scale))
								actual := color.NRGBAModel.Convert(preview.At(point.X, point.Y)).(color.NRGBA)
								if photoRect[2] < 100 || photoRect[3] < 100 || actual.R < 157 || actual.R > 173 || actual.G < 180 || actual.G > 196 || actual.B < 179 || actual.B > 195 {
									return fmt.Errorf("photo must be painted in the detail preview: rect=%v, pixel=%v", photoRect, actual)
								}
							}
							return os.WriteFile(filepath.Join(shotsDir(t), string(platform)+"-design-"+name+".png"), pixels, 0600)
						})
					}
					check(command(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{{Name: "prefers-color-scheme", Value: scheme}}}),
						chromedp.Navigate(origin+"/notes"), waitForFileScreen("/notes"),
						chromedp.Poll[chromedp.Void](`!document.querySelector('[data-gfw-filters]').open && document.body.innerText.includes('Pinned')`), shot("list-"+scheme))
					check(chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`"]`)), waitForFileScreen("/notes/"+note.ID),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-form-style="document"]') && !document.querySelector('[data-gfw-details]').open && !document.body.innerText.includes('text/markdown') && document.body.innerText.includes('Markdown')`),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-image] img')?.naturalWidth === 512`),
						shot("editor-"+scheme),
						chromedp.Click(chromedp.CSS(`[data-gfw-details] > summary`)), chromedp.WaitVisible(chromedp.CSS(`input[name="pinned"]`)),
						command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 320, Height: 844, DeviceScaleFactor: 3, Mobile: true}), chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = '200%'`),
						chromedp.Poll[chromedp.Void](`document.documentElement.scrollWidth <= innerWidth + 1 && document.querySelector('.gfm-back').getBoundingClientRect().right + 4 <= document.querySelector('.gfm-nav > .gfm-nav-actions').getBoundingClientRect().left`),
						chromedp.Poll[chromedp.Void](`Array.from(document.querySelectorAll('.gfw-detail-fields .gfw-field')).every(field => { const label = field.querySelector('label').getBoundingClientRect(); const control = field.querySelector('.gfw-input').getBoundingClientRect(); return label.bottom <= control.top + 1 || label.right + 4 <= control.left; })`),
						chromedp.Evaluate[chromedp.Void](`document.querySelector('[data-gfw-details]').scrollIntoView({block: 'center'})`), shot("large-text-"+scheme),
						command(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: 390, Height: 844, DeviceScaleFactor: 3, Mobile: true}), chromedp.Evaluate[chromedp.Void](`document.documentElement.style.fontSize = ''`))
					check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)), waitForFileScreen("/files"),
						chromedp.Poll[chromedp.Void](`!document.querySelector('a.gfm-back') && document.body.innerText.includes('Thoughts for later.md') && document.body.innerText.includes('A little space for good ideas')`), shot("files-"+scheme),
						chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`/files/`+file.Handle+`"]`)), waitForFileScreen("/notes/"+note.ID+"/files/"+file.Handle),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] h1')?.textContent === 'Thoughts for later.md' && document.querySelector('[data-gfw-file-preview] pre')?.textContent.includes('Good ideas need a little room to grow.')`), shot("file-detail-"+scheme))
					check(chromedp.Click(chromedp.CSS(`[data-gfw-tab="files"]`)), waitForFileScreen("/files"),
						chromedp.Click(chromedp.CSS(`a[href="/notes/`+note.ID+`/files/`+photoFile.Handle+`"]`)), waitForFileScreen("/notes/"+note.ID+"/files/"+photoFile.Handle),
						chromedp.Poll[chromedp.Void](`document.querySelector('[data-gfw-file-preview] img')?.naturalWidth === 800`), shot("photo-detail-"+scheme))
					assertDeviceTraffic(t, traffic)
				})
			}
		})
	}
}
