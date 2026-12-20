package desktop

import (
	"image"
	"math"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestEveryIconParsesInsideItsGrid(t *testing.T) {
	icons := []Icon{IconBack, IconMore, IconAdd, IconCompose, IconInfo, IconShare, IconFile, IconPhoto,
		IconAudio, IconNotes, IconSettings, IconRefresh, IconDevice, IconBuild}
	if len(iconFiles) != len(icons) {
		t.Fatalf("%d icon files for %d icons", len(iconFiles), len(icons))
	}
	for _, icon := range icons {
		shape, ok := iconShapeFor(icon)
		if !ok {
			_, err := loadIcons()
			t.Fatalf("icon %q has no outline: %v", icon, err)
		}
		if shape[0].kind != 'M' {
			t.Errorf("icon %q starts with %q, not a move", icon, shape[0].kind)
		}
		for _, op := range shape {
			n := map[byte]int{'M': 1, 'L': 1, 'C': 3, 'Z': 0}[op.kind]
			for _, p := range op.pts[:n] {
				// Round caps and curve controls may reach a little past
				// the outline, but never off the 24-unit grid.
				if p.x < 0 || p.y < 0 || p.x > iconGrid || p.y > iconGrid || math.IsNaN(p.x) || math.IsNaN(p.y) {
					t.Errorf("icon %q has a point off its grid: %+v", icon, p)
				}
			}
		}
	}
	if _, ok := iconShapeFor("no-such-icon"); ok {
		t.Error("an unknown icon has an outline")
	}
	if _, ok := iconShapeFor(""); ok {
		t.Error("no icon has an outline")
	}
}

func TestScreenIconsCoverNativeUIIcons(t *testing.T) {
	want := map[nativeui.Icon]Icon{
		nativeui.IconAdd:      IconAdd,
		nativeui.IconCompose:  IconCompose,
		nativeui.IconInfo:     IconInfo,
		nativeui.IconShare:    IconShare,
		nativeui.IconFile:     IconFile,
		nativeui.IconPhoto:    IconPhoto,
		nativeui.IconAudio:    IconAudio,
		nativeui.IconNotes:    IconNotes,
		nativeui.IconSettings: IconSettings,
		nativeui.IconRefresh:  IconRefresh,
		nativeui.IconDevice:   IconDevice,
		nativeui.IconBuild:    IconBuild,
	}
	if len(screenIcons) != len(want) {
		t.Fatalf("screenIcons maps %d icons, want %d", len(screenIcons), len(want))
	}
	for from, to := range want {
		if screenIcons[from] != to {
			t.Errorf("nativeui icon %q maps to %q, want %q", from, screenIcons[from], to)
		}
		if _, ok := iconShapeFor(screenIcons[from]); !ok {
			t.Errorf("nativeui icon %q has no outline", from)
		}
	}
}

func near(a, b iconPoint) bool { return math.Abs(a.x-b.x) < 1e-6 && math.Abs(a.y-b.y) < 1e-6 }

func TestIconPathData(t *testing.T) {
	parse := func(d string) iconShape {
		t.Helper()
		shape, err := parseIcon([]byte(`<svg viewBox="0 0 24 24"><path d="` + d + `"/></svg>`))
		if err != nil {
			t.Fatalf("%q: %v", d, err)
		}
		return shape
	}
	// A half circle drawn clockwise from the left passes through the top.
	arc := parse("M2 12a10 10 0 0 1 20 0")
	if len(arc) != 3 || arc[1].kind != 'C' || arc[2].kind != 'C' {
		t.Fatalf("half circle = %+v, want a move and two quarter curves", arc)
	}
	if !near(arc[1].pts[2], iconPoint{12, 2}) || !near(arc[2].pts[2], iconPoint{22, 12}) {
		t.Fatalf("half circle runs through %+v to %+v", arc[1].pts[2], arc[2].pts[2])
	}
	// Relative moves continue as lines; H, V and Z close the outline.
	box := parse("m1 1 2 0h2v2H1z")
	kinds := ""
	for _, op := range box {
		kinds += string(op.kind)
	}
	if kinds != "MLLLLZ" || !near(box[1].pts[0], iconPoint{3, 1}) || !near(box[2].pts[0], iconPoint{5, 1}) ||
		!near(box[3].pts[0], iconPoint{5, 3}) || !near(box[4].pts[0], iconPoint{1, 3}) {
		t.Fatalf("relative path = %+v", box)
	}
	// Arc flags may run into the next number, and numbers into each
	// other: ".5.5" is two numbers.
	flags := parse("M10 10a.5.5 0 011 1")
	if end := flags[len(flags)-1].pts[2]; !near(end, iconPoint{11, 11}) {
		t.Fatalf("compact arc ends at %+v", end)
	}
	if _, err := parseIcon([]byte(`<svg><path d="M1 1 X"/></svg>`)); err == nil {
		t.Fatal("an unknown path command was accepted")
	}
	if _, err := parseIcon([]byte(`<svg><ellipse cx="1"/></svg>`)); err == nil {
		t.Fatal("an unsupported element was accepted")
	}
}

func TestIconMenuOpensFromItsRightEdge(t *testing.T) {
	var s scene
	menu := Menu{Label: "More", Icon: IconMore, Items: []MenuItem{
		{Label: "Share this list with someone", Action: func() {}},
		{Label: "Fail", Action: func() {}},
	}}
	if err := s.set(HStack(8, Node{}, MenuButton("right", menu).Width(iconButtonWidth), Node{}.Width(100))); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(600, 400))
	item, _ := s.find("right")
	control := item.controlBox()
	want := buttonWidth(menu.Items[0].Label)
	for i := range menu.Items {
		box := item.menuBox(i)
		if box.Max.X != control.Max.X || box.Dx() != want {
			t.Fatalf("entry %d = %v, want %d wide ending at the button's right edge %d", i, box, want, control.Max.X)
		}
	}
	// A button near the window's left edge keeps its menu inside the
	// window.
	if err := s.set(HStack(8, MenuButton("left", menu).Width(iconButtonWidth), Node{})); err != nil {
		t.Fatal(err)
	}
	s.layout(image.Pt(600, 400))
	item, _ = s.find("left")
	if box := item.menuBox(0); box.Min.X != 0 || box.Dx() != want {
		t.Fatalf("entry = %v, want it inside the window and %d wide", box, want)
	}
}
