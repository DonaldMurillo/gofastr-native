//go:build windows || darwin || linux

package desktop

import (
	"image"
	"testing"
)

func TestSingleLineInputCentersItsText(t *testing.T) {
	var s scene
	if err := s.set(VStack(8,
		TextInput("title", Field{Label: "Title", Change: func(string) {}}),
		TextArea("body", Field{Label: "Body", Change: func(string) {}}).Height(140),
	)); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(600, 400))
	input, _ := s.find("title")
	edit, clip := input.editBox(), input.textClip()
	if above, below := clip.Min.Y-edit.Min.Y, edit.Max.Y-clip.Max.Y; clip.Dy() != textLineHeight || above-below > 1 || below-above > 1 {
		t.Fatalf("input text line %v is not centered in its box %v", clip, edit)
	}
	area, _ := s.find("body")
	if got, want := area.textClip().Min.Y, area.editBox().Min.Y+4; got != want {
		t.Fatalf("text area starts its text at %d, want the top of the box at %d", got, want)
	}
}
