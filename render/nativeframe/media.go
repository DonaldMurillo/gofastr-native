package nativeframe

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// MediaView is a group of shared attachment controls. Keys name approved
// navigation targets in the controller's latest screen snapshot.
type MediaView struct {
	Key     string
	Files   []MediaFileView
	Images  []MediaImageView
	Preview *MediaPreviewView
}

type MediaFileView struct {
	Key, Name, Detail string
	Icon              nativeui.Icon
	Linked            bool
}

type MediaImageView struct {
	Key     string
	Picture nativeui.Image
	Linked  bool
}

type MediaPreviewView struct {
	File                         MediaFileView
	Caption, Title, Text, Notice string
	PDF                          *files.Document
}

type screenMedia struct {
	groups  []MediaView
	targets map[string]string
	omitted bool
}

func (r Renderer) mapMedia(screen nativeui.Screen) screenMedia {
	var result screenMedia
	if r.MediaComponent == "" {
		result.omitted = len(screen.Components)+len(screen.Images)+len(screen.Attachments) != 0 || screen.FilePreview != nil
		return result
	}
	pdfPreview := r.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable
	if len(screen.Images)+len(screen.Attachments) != 0 || screen.FilePreview != nil {
		result.add(screen.Route, "screen", nativeui.Media{Images: screen.Images, Attachments: screen.Attachments, Preview: screen.FilePreview}, nil, pdfPreview)
	}
	for _, component := range screen.Components {
		var content nativeui.Media
		if component.Name != r.MediaComponent || extension.DecodeComponent(component.Payload, &content) != nil || content.Validate() != nil {
			result.omitted = true
			continue
		}
		result.add(screen.Route, "component/"+component.ID, content, component.Destinations, pdfPreview)
	}
	return result
}

func (m *screenMedia) add(route, group string, content nativeui.Media, events map[string]string, pdfPreview bool) {
	view := MediaView{Key: group}
	link := func(key, event, destination string) bool {
		if group != "screen" {
			destination = events[event]
		}
		if destination == "" || destination == route {
			return false
		}
		if m.targets == nil {
			m.targets = map[string]string{}
		}
		m.targets[key] = destination
		return true
	}
	for i, preview := range content.Images {
		key := group + "/image/" + preview.ID
		view.Images = append(view.Images, MediaImageView{Key: key, Picture: preview,
			Linked: link(key, "image."+strconv.Itoa(i), preview.Destination)})
	}
	for i, attachment := range content.Attachments {
		key := group + "/file/" + attachment.ID
		// A preview already gives the name and metadata of its own file.
		// Some components also include that file to provide playback bytes.
		if content.Preview != nil && attachment.ID == content.Preview.File.ID && attachment.Destination == content.Preview.File.Destination {
			continue
		}
		view.Files = append(view.Files, mediaFile(key, attachment, link(key, "file."+strconv.Itoa(i), attachment.Destination)))
	}
	if preview := content.Preview; preview != nil {
		key := group + "/preview"
		view.Preview = &MediaPreviewView{
			File:    mediaFile(key, preview.File, link(key, "preview", preview.File.Destination)),
			Caption: preview.Caption, Title: firstNonEmpty(preview.PreviewTitle, "Text preview"), Text: preview.Text,
		}
		if pdfPreview && preview.PDF != nil {
			view.Preview.PDF = preview.PDF
		} else if strings.HasPrefix(preview.File.MediaType, "audio/") {
			view.Preview.Notice = "Audio playback is unavailable in this window."
		} else if preview.Text == "" && len(view.Images) == 0 {
			view.Preview.Notice = "No preview is available for this file."
		}
	}
	m.groups = append(m.groups, view)
}

func mediaFile(key string, file nativeui.Attachment, linked bool) MediaFileView {
	return MediaFileView{Key: key, Name: file.Name, Detail: nativeui.FileDescription(file.MediaType, file.Size), Icon: nativeui.FileIcon(file.MediaType), Linked: linked}
}

// OpenMedia opens an attachment in a sheet over the current editor or list.
// Inside a sheet it pushes onto that sheet's stack. The caller supplies the
// displayed screen's identity and an item key, never a route.
func (c *Controller) OpenMedia(level int, pane, key string) {
	s := c.at(level)
	if s == nil || c.busy || c.asking || c.sheetAt >= 0 && level < c.sheetAt ||
		pane != fmt.Sprint(s.serial) || c.renderer.blocked(s.screen) != "" {
		return
	}
	destination := s.media.targets[key]
	if destination == "" {
		return
	}
	open := func() {
		c.apply(nativeui.Response{Result: nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: destination}}}, s)
	}
	if s.editor != nil && (s.editor.Pending || s.editor.Unknown) {
		c.notify(s, "Resolve the pending or unconfirmed save before opening this attachment.")
		return
	}
	if !s.dirty() {
		open()
		return
	}
	s.stopCheckpoint()
	revision := s.revision
	c.begin("")
	c.send(s, "checkpoint", nil, func(reply nativeui.Reply, err error) {
		if s.closed {
			c.finish("")
			return
		}
		if s.revision != revision {
			c.notify(s, "You kept typing. Open the attachment again when ready.")
			c.finish("")
			return
		}
		if err != nil || reply.Error != nil || reply.Editor == nil || reply.Editor.Pending || reply.Editor.Unknown || reply.Editor.Dirty && !reply.Editor.DraftStored {
			c.notify(s, "Save your changes before opening this attachment. The draft could not be kept.")
			c.finish("")
			return
		}
		s.editor, s.changed = reply.Editor, false
		open()
	})
}

func (c *Controller) refreshMedia(s *session, done func()) {
	// Some older bindings understand only the original commands. A failed
	// read leaves the current media and the editor alone.
	c.command(nativeui.Command{Kind: "render-media", Instance: s.instance}, func(reply nativeui.Reply, err error) {
		if err == nil && reply.Error == nil && reply.Screen != nil && reply.Screen.Route == s.screen.Route && !s.closed {
			s.media = c.renderer.mapMedia(*reply.Screen)
			s.screen.Progress = reply.Screen.Progress
		}
		done()
	})
}
