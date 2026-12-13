//go:build windows || darwin || linux

package desktop

import (
	"image"

	"github.com/hajimehoshi/ebiten/v2"
)

const previewTextureLimit = 16

type previewTexture struct {
	image *ebiten.Image
	seen  uint64
}

// Decode only when a preview scrolls into view. A refresh replaces the
// pointers for changed snapshots. Release textures that stop appearing.
type previewTextures struct {
	frame uint64
	items map[mediaImage]previewTexture
}

func (p *previewTextures) get(view mediaImage) *ebiten.Image {
	item, found := p.items[view]
	if !found {
		if len(p.items) == previewTextureLimit {
			var oldest mediaImage
			for key, item := range p.items {
				if oldest == (mediaImage{}) || item.seen < p.items[oldest].seen {
					oldest = key
				}
			}
			p.release(oldest)
		}
		if source, err := view.decode(); err == nil {
			item.image = ebiten.NewImageFromImage(source)
		}
		if p.items == nil {
			p.items = map[mediaImage]previewTexture{}
		}
	}
	item.seen = p.frame
	p.items[view] = item
	return item.image
}

func (p *previewTextures) releaseHidden() {
	for key, item := range p.items {
		if item.seen != p.frame {
			p.release(key)
		}
	}
}

func (p *previewTextures) release(key mediaImage) {
	if img := p.items[key].image; img != nil {
		img.Deallocate()
	}
	delete(p.items, key)
}

func (p *previewTextures) releaseAll() {
	for key, item := range p.items {
		if item.image != nil {
			item.image.Deallocate()
		}
		delete(p.items, key)
	}
}

func (w *gpuWindow) drawMediaCard(p gpuPainter, box image.Rectangle, card mediaCard, focused bool) {
	outline := border
	if focused {
		outline = accent
	}
	p.fill(box, outline)
	p.fill(box.Inset(1), control)
	if card.image != (mediaImage{}) {
		caption := image.Rect(box.Min.X, box.Max.Y-28, box.Max.X, box.Max.Y)
		p.label(caption, card.title, w.paintTheme.small, textColor, 12)
		body := image.Rect(box.Min.X, box.Min.Y, box.Max.X, caption.Min.Y).Inset(6)
		if body.Empty() {
			return
		}
		if texture := w.previews.get(card.image); texture != nil {
			p.drawPreview(body, texture)
		} else {
			p.label(body, "Image preview is unavailable.", w.paintTheme.body, textColor, 8)
		}
		return
	}
	text := box.Inset(8)
	if shape, ok := iconShapeFor(card.icon); ok && text.Dx() >= 52 {
		icon := image.Rect(text.Min.X, text.Min.Y, text.Min.X+28, text.Max.Y)
		p.drawIcon(box, iconBox(icon), shape, muted)
		text.Min.X = icon.Max.X + 6
	}
	middle := text.Min.Y + text.Dy()/2
	p.label(image.Rect(text.Min.X, text.Min.Y, text.Max.X, middle), card.title, w.paintTheme.heading, textColor, 0)
	p.label(image.Rect(text.Min.X, middle, text.Max.X, text.Max.Y), card.detail, w.paintTheme.small, muted, 0)
}

func (p gpuPainter) drawPreview(box image.Rectangle, img *ebiten.Image) {
	box = p.rect(box)
	visible := box.Intersect(p.screen.Bounds())
	if visible.Empty() {
		return
	}
	size := img.Bounds().Size()
	scale := min(float64(box.Dx())/float64(size.X), float64(box.Dy())/float64(size.Y), 1)
	x := float64(box.Min.X) + (float64(box.Dx())-scale*float64(size.X))/2
	y := float64(box.Min.Y) + (float64(box.Dy())-scale*float64(size.Y))/2
	opts := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	opts.GeoM.Scale(scale, scale)
	opts.GeoM.Translate(x, y)
	p.screen.SubImage(visible).(*ebiten.Image).DrawImage(img, opts)
}
