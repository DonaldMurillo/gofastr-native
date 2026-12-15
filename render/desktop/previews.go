package desktop

import (
	"image"

	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

type mediaCard struct {
	title, detail string
	icon          Icon
	image         mediaImage
}

// mediaImage is also the texture cache key. A new snapshot or PDF page gets
// a new key, so replacing a preview releases its previous texture.
type mediaImage struct {
	photo *nativeframe.MediaImageView
	page  *pdfPage
}

func (m mediaImage) decode() (image.Image, error) {
	if m.page != nil {
		return m.page.bitmap, nil
	}
	return m.photo.Picture.Decode()
}

func (c mediaCard) label() string {
	if c.detail != "" {
		return c.title + ", " + c.detail
	}
	return c.title
}

func (w *screens) mediaNodes(p nativeframe.PaneView) []Node {
	// A component mounted in a view's slot draws there, not below.
	slotted := map[string]bool{}
	for _, id := range viewSlotIDs(p.View) {
		slotted["component/"+id] = true
	}
	var nodes []Node
	for _, group := range p.Media {
		if !slotted[group.Key] {
			nodes = append(nodes, w.mediaGroupNodes(p, group)...)
		}
	}
	return nodes
}

// mediaGroupNodes draws one group of shared media controls.
func (w *screens) mediaGroupNodes(p nativeframe.PaneView, group nativeframe.MediaView) []Node {
	var nodes []Node
	card := func(id string, content mediaCard, linked bool, height int) Node {
		key := paneKey(p) + "-media/" + id
		node := Node{kind: mediaNode, key: key}
		if linked {
			node = PushButton(key, Button{Label: content.label(), Press: func() { w.controller.OpenMedia(p.Level, p.Key, id) }})
		}
		node.card = &content
		return node.Height(height)
	}
	file := func(f nativeframe.MediaFileView) Node {
		return card(f.Key, mediaCard{title: f.Name, detail: f.Detail, icon: screenIcons[f.Icon]}, f.Linked, 58)
	}
	height := 156
	if preview := group.Preview; preview != nil {
		nodes = append(nodes, file(preview.File))
		if preview.Caption != "" {
			nodes = append(nodes, Paragraph(preview.Caption).Height(22*paragraphLines(preview.Caption, 50)))
		}
		height = 300
	}
	for i := range group.Images {
		preview := &group.Images[i]
		nodes = append(nodes, card(preview.Key, mediaCard{title: preview.Picture.Alt, image: mediaImage{photo: preview}}, preview.Linked, height))
	}
	for _, attachment := range group.Files {
		nodes = append(nodes, file(attachment))
	}
	if preview := group.Preview; preview != nil {
		if preview.PDF != nil {
			nodes = append(nodes, w.pdfNodes(p, preview)...)
		}
		if preview.Notice != "" {
			nodes = append(nodes, Paragraph(preview.Notice).Height(44))
		}
		if preview.Text != "" {
			nodes = append(nodes, TextArea(paneKey(p)+"-media/"+group.Key+"/text", Field{
				Label: preview.Title, Value: preview.Text, ReadOnly: true,
			}).Height(max(108, min(260, 24*paragraphLines(preview.Text, 56)+34))))
		}
	}
	return nodes
}
