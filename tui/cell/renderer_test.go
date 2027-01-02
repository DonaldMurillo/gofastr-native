package cell_test

import (
	"bytes"
	"image"
	"image/color"
	"math/rand/v2"
	"strconv"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
	"github.com/DonaldMurillo/gofastr-native/tui/uni"
	"github.com/DonaldMurillo/gofastr-native/tui/vt"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

var graphemes = []struct {
	text  string
	width int
}{
	{"a", 1}, {"b", 1}, {"Z", 1}, {" ", 1}, {" ", 1}, {" ", 1}, {"é", 1}, {"é", 1},
	{"界", 2}, {"中", 2}, {"🙂", 2}, {"-", 1}, {"│", 1},
	{"🇯", 1}, {"🇵", 1}, {"🇯🇵", 2},
}

var styles = []cell.Style{
	{},
	{},
	{Fg: cell.Red},
	{Bg: cell.RGB(10, 20, 200)},
	{Fg: cell.BrightGreen, Bg: cell.Indexed(3)},
	{Attrs: cell.Bold},
	{Attrs: cell.Bold | cell.Dim},
	{Attrs: cell.Dim, Fg: cell.Indexed(200)},
	{Attrs: cell.Italic, Underline: cell.UnderlineCurly, UnderlineColor: cell.RGB(255, 0, 0)},
	{Underline: cell.UnderlineSingle},
	{Attrs: cell.Reverse},
	{Attrs: cell.Strike | cell.Overline},
	{Link: "https://example.com/a", Fg: cell.Blue},
	{Link: "https://example.com/b", Underline: cell.UnderlineSingle},
	{Bg: cell.RGB(30, 30, 30)},
}

func mutate(rng *rand.Rand, b *cell.Buffer) {
	switch rng.IntN(12) {
	case 0:
		b.Clear()
	case 1, 2:
		x, y := rng.IntN(b.Width()), rng.IntN(b.Height())
		b.Fill(x, y, 1+rng.IntN(b.Width()), 1+rng.IntN(b.Height()), styles[rng.IntN(len(styles))])
	}
	for n := rng.IntN(b.Width()*b.Height()/3 + 2); n > 0; n-- {
		g := graphemes[rng.IntN(len(graphemes))]
		b.Set(rng.IntN(b.Width()), rng.IntN(b.Height()), g.text, g.width, styles[rng.IntN(len(styles))])
	}
}

func erasable(s cell.Style) bool {
	return s.Attrs&(cell.Reverse|cell.Strike|cell.Overline) == 0 && s.Underline == cell.UnderlineNone && s.Link == ""
}

func equivalent(got, want cell.Cell) bool {
	if got.Text != want.Text || got.Width != want.Width {
		return false
	}
	if want.Text == " " && erasable(want.Style) && erasable(got.Style) {
		return got.Style.Bg == want.Style.Bg
	}
	return got.Style == want.Style
}

func check(t *testing.T, screen *vt.Screen, back *cell.Buffer, cursor cell.Cursor, context string) {
	t.Helper()
	mustErrIf(t, len(screen.Errors) > 0, "%s: emulator errors: %q", context, screen.Errors)
	mustErrIf(t, screen.Scrolls > 0, "%s: output scrolled the screen %d times", context, screen.Scrolls)
	for y := 0; y < back.Height(); y++ {
		for x := 0; x < back.Width(); x++ {
			if got, want := screen.Cell(x, y), back.At(x, y); !equivalent(got, want) {
				t.Fatalf("%s: cell %d,%d\n got %#v\nwant %#v\nscreen:\n%s", context, x, y, got, want, screen.Text())
			}
		}
	}
	mustErrIf(t, screen.CursorVisible != cursor.Visible, "%s: cursor visible %v, want %v", context, screen.CursorVisible, cursor.Visible)
	if cursor.Visible && (screen.X != cursor.X || screen.Y != cursor.Y) {
		t.Fatalf("%s: cursor at %d,%d, want %d,%d", context, screen.X, screen.Y, cursor.X, cursor.Y)
	}
}

func TestRendererMatchesEmulator(t *testing.T) {
	trials := 400
	if testing.Short() {
		trials = 60
	}
	for trial := range trials {
		rng := rand.New(rand.NewPCG(uint64(trial), 0x5eed))
		w, h := 1+rng.IntN(40), 1+rng.IntN(12)
		options := cell.Options{Colors: cell.ColorTrue, SyncOutput: rng.IntN(2) == 0, StyledUnderline: true, Hyperlinks: true}
		renderer := cell.NewRenderer(w, h, options)
		screen := vt.New(w, h)
		screen.Write([]byte("\x1b[?7l\x1b[?2027h"))
		back := cell.NewBuffer(w, h)
		for frame := range 30 {
			if rng.IntN(20) == 0 {
				w, h = 1+rng.IntN(40), 1+rng.IntN(12)
				back.Resize(w, h)
				screen.Resize(w, h)
			}
			if rng.IntN(25) == 0 {
				renderer.Invalidate()
			}
			mutate(rng, back)
			cursor := cell.Cursor{X: rng.IntN(w), Y: rng.IntN(h), Visible: rng.IntN(3) == 0}
			screen.Write(renderer.Render(back, cursor))
			check(t, screen, back, cursor, "trial "+strconv.Itoa(trial)+" frame "+strconv.Itoa(frame))
		}
	}
}

func TestRendererKeepsAdjacentRegionalIndicatorsSeparate(t *testing.T) {
	back := cell.NewBuffer(4, 1)
	back.Set(0, 0, "🇯", 1, cell.Style{})
	back.Set(1, 0, "🇵", 1, cell.Style{})
	renderer := cell.NewRenderer(4, 1, cell.Options{})
	screen := vt.New(4, 1)
	screen.Write([]byte("\x1b[?7l\x1b[?2027h"))
	screen.Write(renderer.Render(back, cell.Cursor{}))
	check(t, screen, back, cell.Cursor{}, "separate Set calls")
}

func TestRendererKeepsIndependentGraphemesSeparate(t *testing.T) {
	for _, pair := range [][2]string{{"ᄀ", "ᅡ"}, {"👩‍", "👩"}, {"a", "ा"}, {"🇯", "🇵"}} {
		t.Run(pair[0]+"/"+pair[1], func(t *testing.T) {
			back := cell.NewBuffer(12, 1)
			renderer := cell.NewRenderer(12, 1, cell.Options{})
			screen := vt.New(12, 1)
			screen.Write([]byte("\x1b[?7l\x1b[?2027h"))
			for _, x := range []int{0, 3, 1, 6} {
				back.Clear()
				back.Set(x, 0, pair[0], uni.Graphemes.Width(pair[0]), cell.Style{})
				next := x + uni.Graphemes.Width(pair[0])
				back.Set(next, 0, pair[1], uni.Graphemes.Width(pair[1]), cell.Style{})
				screen.Write(renderer.Render(back, cell.Cursor{}))
				check(t, screen, back, cell.Cursor{}, "independent clusters")
			}
		})
	}
}

func TestStandaloneZeroWidthCellUsesReplacement(t *testing.T) {
	for _, text := range []string{"\u0301", "\u200d", "\ufe0f"} {
		t.Run(text, func(t *testing.T) {
			back := cell.NewBuffer(4, 1)
			back.Set(0, 0, "a", 1, cell.Style{})
			if n := back.Set(1, 0, text, 0, cell.Style{}); n != 0 {
				t.Fatalf("zero-width write used %d cells", n)
			}
			back.Set(1, 0, text, 1, cell.Style{})
			if got := back.At(1, 0).Text; got != cell.Replacement {
				t.Fatalf("standalone zero-width text = %q", got)
			}
			renderer := cell.NewRenderer(4, 1, cell.Options{})
			screen := vt.New(4, 1)
			screen.Write([]byte("\x1b[?7l\x1b[?2027h"))
			screen.Write(renderer.Render(back, cell.Cursor{}))
			check(t, screen, back, cell.Cursor{}, "zero-width cell after base")
		})
	}
}

func TestRendererGraphemeBoundariesAllocateNothing(t *testing.T) {
	back := cell.NewBuffer(6, 1)
	back.Set(0, 0, "🇯", 1, cell.Style{})
	back.Set(1, 0, "🇵", 1, cell.Style{})
	renderer := cell.NewRenderer(6, 1, cell.Options{})
	if allocs := testing.AllocsPerRun(100, func() {
		renderer.Invalidate()
		renderer.Render(back, cell.Cursor{})
	}); allocs != 0 {
		t.Fatalf("renderer allocated %g times", allocs)
	}
}

func TestUnchangedFrameWritesNothing(t *testing.T) {
	back := cell.NewBuffer(80, 24)
	back.Set(3, 3, "x", 1, cell.Style{Fg: cell.Red})
	renderer := cell.NewRenderer(80, 24, cell.Options{Colors: cell.ColorTrue})
	cursor := cell.Cursor{X: 5, Y: 5, Visible: true}
	renderer.Render(back, cursor)
	if out := renderer.Render(back, cursor); len(out) != 0 {
		t.Fatalf("unchanged frame wrote %q", out)
	}
}

func TestInvalidateRestoresCursorVisibility(t *testing.T) {
	for _, visible := range []bool{false, true} {
		back := cell.NewBuffer(4, 1)
		renderer := cell.NewRenderer(4, 1, cell.Options{})
		screen := vt.New(4, 1)
		cursor := cell.Cursor{Visible: visible}
		screen.Write(renderer.Render(back, cursor))
		if visible {
			screen.Write([]byte("\x1b[?25l"))
		} else {
			screen.Write([]byte("\x1b[?25h"))
		}
		renderer.Invalidate()
		screen.Write(renderer.Render(back, cursor))
		check(t, screen, back, cursor, "external cursor change")
	}
}

func TestSmallChangeWritesLittle(t *testing.T) {
	back := cell.NewBuffer(200, 60)
	for y := range 60 {
		for x := range 200 {
			back.Set(x, y, "a", 1, cell.Style{})
		}
	}
	renderer := cell.NewRenderer(200, 60, cell.Options{Colors: cell.ColorTrue})
	renderer.Render(back, cell.Cursor{})
	back.Set(120, 40, "b", 1, cell.Style{Fg: cell.Red})
	out := renderer.Render(back, cell.Cursor{})
	mustErrIf(t, len(out) > 20, "one changed cell wrote %d bytes: %q", len(out), out)
}

func TestBlankRunsUseErase(t *testing.T) {
	back := cell.NewBuffer(100, 1)
	for x := range 100 {
		back.Set(x, 0, "a", 1, cell.Style{})
	}
	renderer := cell.NewRenderer(100, 1, cell.Options{})
	renderer.Render(back, cell.Cursor{})
	back.Clear()
	out := renderer.Render(back, cell.Cursor{})
	mustErrIf(t, !bytes.Contains(out, []byte("\x1b[K")) || len(out) > 16, "clearing a row wrote %q", out)
}

func TestNoColorKeepsAttributes(t *testing.T) {
	back := cell.NewBuffer(4, 1)
	back.Set(0, 0, "a", 1, cell.Style{Fg: cell.RGB(1, 2, 3), Bg: cell.Red, Attrs: cell.Bold})
	renderer := cell.NewRenderer(4, 1, cell.Options{Colors: cell.ColorNone})
	screen := vt.New(4, 1)
	screen.Write(renderer.Render(back, cell.Cursor{}))
	got := screen.Cell(0, 0).Style
	mustErrIf(t, got.Fg != cell.Default || got.Bg != cell.Default || got.Attrs != cell.Bold, "NO_COLOR style = %#v", got)
}

func TestDowngrade(t *testing.T) {
	tests := []struct {
		in   cell.Color
		mode cell.ColorMode
		want cell.Color
	}{
		{cell.RGB(255, 0, 0), cell.Color256, cell.Indexed(196)},
		{cell.RGB(128, 128, 128), cell.Color256, cell.Indexed(244)},
		{cell.RGB(250, 0, 0), cell.Color16, cell.BrightRed},
		{cell.Indexed(196), cell.Color16, cell.BrightRed},
		{cell.Indexed(4), cell.Color16, cell.Blue},
		{cell.RGB(1, 2, 3), cell.ColorTrue, cell.RGB(1, 2, 3)},
		{cell.Red, cell.ColorNone, cell.Default},
	}
	for _, test := range tests {
		if got := test.in.Downgrade(test.mode); got != test.want {
			t.Errorf("Downgrade(%#x, %d) = %#x, want %#x", test.in, test.mode, got, test.want)
		}
	}
}

func TestControlTextNeverReachesTheTerminal(t *testing.T) {
	back := cell.NewBuffer(10, 1)
	back.Set(0, 0, "\x1b[2J", 1, cell.Style{})
	back.Set(1, 0, "\x9b", 1, cell.Style{})
	back.Set(2, 0, "a\nb", 1, cell.Style{})
	back.Set(3, 0, "ok", 1, cell.Style{Link: "https://x.example/\x1b]8;;evil\x07"})
	renderer := cell.NewRenderer(10, 1, cell.Options{Hyperlinks: true})
	out := renderer.Render(back, cell.Cursor{})
	mustErrIf(t, bytes.Count(out, []byte("\x1b[2J")) != 1 || bytes.ContainsAny(out, "\n\x07") || bytes.Contains(out, []byte{0x9b}), "control text reached output: %q", out)
	for x, want := range []string{cell.Replacement, cell.Replacement, cell.Replacement, "ok"} {
		if got := back.At(x, 0).Text; got != want {
			t.Fatalf("cell %d = %q, want %q", x, got, want)
		}
	}
	mustErrIf(t, !bytes.Contains(out, []byte("\x1b]8;;https://x.example/]8;;evil\x1b\\")), "link was not sanitized: %q", out)
}

func TestWideCellRepair(t *testing.T) {
	b := cell.NewBuffer(4, 1)
	b.Set(0, 0, "界", 2, cell.Style{})
	b.Set(1, 0, "x", 1, cell.Style{})
	if got := b.At(0, 0); got.Text != " " || got.Width != 1 {
		t.Fatalf("overwriting a right half left %#v", got)
	}
	b.Set(2, 0, "中", 2, cell.Style{})
	b.Set(2, 0, "y", 1, cell.Style{})
	if got := b.At(3, 0); got.Text != " " || got.Width != 1 {
		t.Fatalf("overwriting a left half left %#v", got)
	}
	if n := b.Set(3, 0, "界", 2, cell.Style{}); n != 1 || b.At(3, 0).Text != " " {
		t.Fatalf("wide cell in the last column: n=%d cell=%#v", n, b.At(3, 0))
	}
}

func BenchmarkRenderFullFrame(b *testing.B) {
	back := cell.NewBuffer(250, 80)
	alt := cell.NewBuffer(250, 80)
	for y := range 80 {
		for x := range 250 {
			back.Set(x, y, "a", 1, cell.Style{Fg: cell.RGB(uint8(x), uint8(y), 9)})
			alt.Set(x, y, "b", 1, cell.Style{Bg: cell.RGB(uint8(y), 3, uint8(x))})
		}
	}
	renderer := cell.NewRenderer(250, 80, cell.Options{Colors: cell.ColorTrue, SyncOutput: true})
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if i%2 == 0 {
			renderer.Render(back, cell.Cursor{})
		} else {
			renderer.Render(alt, cell.Cursor{})
		}
	}
}

func BenchmarkRenderOneCellChange(b *testing.B) {
	back := cell.NewBuffer(250, 80)
	renderer := cell.NewRenderer(250, 80, cell.Options{Colors: cell.ColorTrue})
	renderer.Render(back, cell.Cursor{})
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		back.Set(i%250, 40, string(rune('a'+i%26)), 1, cell.Style{})
		renderer.Render(back, cell.Cursor{})
	}
}

func TestRendererWritesNonASCIIRowsWithoutExtraMoves(t *testing.T) {
	b := cell.NewBuffer(80, 1)
	for x := 0; x < 80; x++ {
		b.Set(x, 0, "─", 1, cell.Style{})
	}
	r := cell.NewRenderer(80, 1, cell.Options{})
	out := string(r.Render(b, cell.Cursor{}))
	if n := bytes.Count([]byte(out), []byte("─")); n != 80 {
		t.Fatalf("%d of 80 cells written", n)
	}
	if n := bytes.Count([]byte(out), []byte("H")); n > 2 {
		t.Fatalf("%d cursor positions for one row of box drawing:\n%q", n, out)
	}
}

func testImage() *cell.Image {
	pixels := image.NewNRGBA(image.Rect(0, 0, 40, 80))
	for row := 0; row < 80; row++ {
		for col := 0; col < 40; col++ {
			pixels.SetNRGBA(col, row, color.NRGBA{R: uint8(col * 6), G: uint8(row * 3), B: 127, A: 255})
		}
	}
	return cell.NewImage(pixels)
}

func assertImageScreen(t *testing.T, screen *vt.Screen, buffer *cell.Buffer, protocol cell.ImageProtocol) {
	t.Helper()
	mustErrIf(t, len(screen.Errors) != 0, "VT errors: %v", screen.Errors)
	if len(screen.Placements) != len(buffer.Images()) {
		t.Fatalf("placements: got %+v want %+v", screen.Placements, buffer.Images())
	}
	for _, wanted := range buffer.Images() {
		found := false
		for _, actual := range screen.Placements {
			if actual.Rect == wanted.Rect && actual.Protocol == protocol {
				if protocol == cell.ImageKitty && (actual.ImageID != wanted.Image.ID || actual.ID != wanted.ID || actual.Crop != wanted.Crop.Sub(wanted.Image.Pixels.Bounds().Min)) {
					continue
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("missing %+v in %+v", wanted, screen.Placements)
		}
	}
	for row := 0; row < buffer.Height(); row++ {
		for col := 0; col < buffer.Width(); col++ {
			wanted := buffer.At(col, row)
			if !wanted.Reserved && screen.Cell(col, row) != wanted {
				t.Fatalf("cell %d,%d: got %+v want %+v", col, row, screen.Cell(col, row), wanted)
			}
		}
	}
}

func TestImageKittyLifecycle(t *testing.T) {
	buffer := cell.NewBuffer(12, 6)
	renderer := cell.NewRenderer(12, 6, cell.Options{Images: cell.ImageKitty, Colors: cell.ColorTrue})
	screen := vt.New(12, 6)
	screen.Autowrap = false
	source := testImage()
	buffer.PlaceImage(source, image.Rect(1, 1, 5, 4), image.Rect(0, 0, 40, 60))
	first := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(first)
	mustErrIf(t, bytes.Count(first, []byte("a=t,")) != 1 || bytes.Count(first, []byte("a=p,")) != 1, "initial output %q", first)
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
	if output := renderer.Render(buffer, cell.Cursor{}); len(output) != 0 {
		t.Fatalf("unchanged output %q", output)
	}
	buffer.Clear()
	buffer.PlaceImage(source, image.Rect(3, 0, 7, 3), image.Rect(5, 10, 35, 70))
	moved := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(moved)
	mustErrIf(t, bytes.Contains(moved, []byte("a=t,")) || bytes.Count(moved, []byte("a=p,")) != 1 || !bytes.Contains(moved, []byte("a=d,d=i,")), "move %q", moved)
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
	renderer.Invalidate()
	repaint := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(repaint)
	mustErrIf(t, !bytes.Contains(repaint, []byte("a=p,")), "Invalidate did not place")
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
	buffer.Clear()
	removed := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(removed)
	mustErrIf(t, !bytes.Contains(removed, []byte("a=d,d=i,")), "missing placement delete")
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
	for frame := 0; frame < 3; frame++ {
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
	}
	mustErrIf(t, len(screen.Images) != 0, "unused data was not freed")
}

func TestImageKittyVersionAndChunks(t *testing.T) {
	buffer := cell.NewBuffer(12, 6)
	renderer := cell.NewRenderer(12, 6, cell.Options{Images: cell.ImageKitty})
	screen := vt.New(12, 6)
	screen.Autowrap = false
	source := testImage()
	pixels := image.NewNRGBA(image.Rect(0, 0, 120, 120))
	random := rand.New(rand.NewPCG(2, 3))
	for index := range pixels.Pix {
		pixels.Pix[index] = uint8(random.IntN(256))
	}
	source.SetPixels(pixels)
	buffer.PlaceImage(source, image.Rect(0, 0, 3, 2), image.Rectangle{})
	buffer.PlaceImage(source, image.Rect(5, 1, 8, 3), image.Rectangle{})
	output := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(output)
	mustErrIf(t, bytes.Count(output, []byte("\x1b_Gq=2,m=")) < 1 || bytes.Count(output, []byte("a=t,")) != 1, "did not chunk/transmit once")
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
	source.SetPixels(testImage().Pixels)
	buffer.Clear()
	buffer.PlaceImage(source, image.Rect(0, 0, 3, 2), image.Rectangle{})
	output = bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(output)
	mustErrIf(t, !bytes.Contains(output, []byte("a=t,")), "version change reused stale pixels")
	assertImageScreen(t, screen, buffer, cell.ImageKitty)
}

func TestImageInlineProtocols(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageSixel, cell.ImageITerm} {
		t.Run(protocol.String(), func(t *testing.T) {
			buffer := cell.NewBuffer(12, 6)
			renderer := cell.NewRenderer(12, 6, cell.Options{Images: protocol, Colors: cell.ColorTrue, CellWidth: 2, CellHeight: 4})
			screen := vt.New(12, 6)
			screen.Autowrap = false
			screen.CellWidth, screen.CellHeight = 2, 4
			source := testImage()
			for frame := 0; frame < 5; frame++ {
				buffer.Clear()
				if frame != 4 {
					buffer.PlaceImage(source, image.Rect(2+frame, 1, 5+frame, 3), image.Rect(4, 8, 16, 40))
				}
				buffer.Set(0, 0, "a", 1, cell.Style{})
				screen.Write(renderer.Render(buffer, cell.Cursor{}))
				assertImageScreen(t, screen, buffer, protocol)
				if frame == 0 {
					if output := renderer.Render(buffer, cell.Cursor{}); len(output) != 0 {
						t.Fatalf("steady output %q", output)
					}
					buffer.Set(11, 0, "b", 1, cell.Style{})
					output := bytes.Clone(renderer.Render(buffer, cell.Cursor{}))
					screen.Write(output)
					mustErrIf(t, bytes.Contains(output, []byte("\x1bP")) || bytes.Contains(output, []byte("1337;File=")), "unrelated text retransmitted image")
				}
				if frame == 2 {
					renderer.Invalidate()
					screen.Write(renderer.Render(buffer, cell.Cursor{}))
					assertImageScreen(t, screen, buffer, protocol)
				}
			}
		})
	}
}

func TestImageRandomFrames(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageKitty, cell.ImageSixel, cell.ImageITerm} {
		t.Run(protocol.String(), func(t *testing.T) {
			buffer := cell.NewBuffer(18, 8)
			source := testImage()
			renderer := cell.NewRenderer(18, 8, cell.Options{Images: protocol, Colors: cell.ColorTrue, CellWidth: 2, CellHeight: 2})
			screen := vt.New(18, 8)
			screen.Autowrap = false
			screen.CellWidth, screen.CellHeight = 2, 2
			random := rand.New(rand.NewPCG(41, 87))
			for frame := 0; frame < 150; frame++ {
				buffer.Clear()
				if frame%5 != 4 {
					buffer.PlaceImage(source, image.Rect(16, 0, 18, 1), image.Rect(0, 0, 40, 40))
				}
				for index := 0; index < 3; index++ {
					if random.IntN(3) == 0 {
						continue
					}
					left, top := random.IntN(15)-2, random.IntN(7)-1
					buffer.PlaceImage(source, image.Rect(left, top, left+4, top+3), image.Rect(2, 4, 38, 76))
				}
				buffer.Set(random.IntN(18), random.IntN(8), "X", 1, cell.Style{})
				if frame%11 == 0 {
					renderer.Invalidate()
				}
				screen.Write(renderer.Render(buffer, cell.Cursor{}))
				assertImageScreen(t, screen, buffer, protocol)
			}
		})
	}
}

func TestImageInlineRetainedPlacement(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageSixel, cell.ImageITerm} {
		buffer := cell.NewBuffer(12, 6)
		source := testImage()
		renderer := cell.NewRenderer(12, 6, cell.Options{Images: protocol})
		screen := vt.New(12, 6)
		screen.Autowrap = false
		buffer.PlaceImage(source, image.Rect(1, 1, 4, 3), image.Rectangle{})
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
		buffer.Clear()
		buffer.PlaceImage(source, image.Rect(1, 1, 4, 3), image.Rectangle{})
		buffer.PlaceImage(source, image.Rect(6, 1, 9, 3), image.Rectangle{})
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
		assertImageScreen(t, screen, buffer, protocol)
	}
}

func TestImageRasterAreaAverage(t *testing.T) {
	pixels := image.NewNRGBA(image.Rect(7, 9, 9, 11))
	pixels.SetNRGBA(7, 9, color.NRGBA{R: 255, A: 255})
	pixels.SetNRGBA(8, 9, color.NRGBA{G: 255, A: 255})
	pixels.SetNRGBA(7, 10, color.NRGBA{B: 255, A: 255})
	pixels.SetNRGBA(8, 10, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	got := cell.NewImage(pixels).Raster(pixels.Bounds(), 1, 1).NRGBAAt(0, 0)
	mustErrIf(t, got != (color.NRGBA{R: 128, G: 128, B: 128, A: 255}), "average %v", got)
}

func TestImageBufferReservationsAndOverlays(t *testing.T) {
	buffer := cell.NewBuffer(8, 4)
	source := testImage()
	buffer.Set(0, 1, "界", 2, cell.Style{})
	buffer.PlaceImage(source, image.Rect(1, 0, 7, 4), image.Rectangle{})
	mustErrIf(t, buffer.At(0, 1).Text != " " || buffer.At(0, 1).Width != 1, "image did not repair wide edge")
	for row := 0; row < 4; row++ {
		for col := 1; col < 7; col++ {
			mustErrIf(t, !buffer.At(col, row).Reserved, "unreserved image cell")
		}
	}
	buffer.Set(3, 1, "界", 2, cell.Style{})
	mustErrIf(t, buffer.At(3, 1).Reserved || buffer.At(4, 1).Reserved, "text did not release image cells")
	for _, placement := range buffer.Images() {
		mustErrIf(t, placement.Rect.Overlaps(image.Rect(3, 1, 5, 2)), "image overlays text: %+v", placement)
	}
	for _, protocol := range []cell.ImageProtocol{cell.ImageKitty, cell.ImageSixel, cell.ImageITerm} {
		screen := vt.New(8, 4)
		screen.Autowrap = false
		renderer := cell.NewRenderer(8, 4, cell.Options{Images: protocol})
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
		assertImageScreen(t, screen, buffer, protocol)
	}
	buffer.Clear()
	mustErrIf(t, len(buffer.Images()) != 0 || buffer.At(1, 1).Reserved, "Clear did not release image cells")
}

func TestImageResetFreesKitty(t *testing.T) {
	buffer := cell.NewBuffer(8, 4)
	buffer.PlaceImage(testImage(), image.Rect(0, 0, 4, 2), image.Rectangle{})
	renderer := cell.NewRenderer(8, 4, cell.Options{Images: cell.ImageKitty})
	screen := vt.New(8, 4)
	screen.Write(renderer.Render(buffer, cell.Cursor{}))
	screen.Write(renderer.Reset())
	mustErrIf(t, len(screen.Images) != 0 || len(screen.Placements) != 0 || len(screen.Errors) != 0,
		"reset retained graphics: %+v %+v %v", screen.Images, screen.Placements, screen.Errors)
}

func TestImageReservedErasesStaleText(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageKitty, cell.ImageSixel, cell.ImageITerm} {
		buffer := cell.NewBuffer(8, 4)
		renderer := cell.NewRenderer(8, 4, cell.Options{Images: protocol})
		screen := vt.New(8, 4)
		screen.Autowrap = false
		buffer.Set(2, 1, "X", 1, cell.Style{})
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
		buffer.Clear()
		buffer.PlaceImage(testImage(), image.Rect(1, 0, 5, 3), image.Rectangle{})
		screen.Write(renderer.Render(buffer, cell.Cursor{}))
		mustErrIf(t, screen.Cell(2, 1).Text != " ", "%v left stale text behind reserved image cells", protocol)
	}
}

func BenchmarkImageSteadyFrame(benchmark *testing.B) {
	buffer := cell.NewBuffer(120, 40)
	source := testImage()
	renderer := cell.NewRenderer(120, 40, cell.Options{Images: cell.ImageKitty})
	buffer.PlaceImage(source, image.Rect(4, 2, 50, 25), image.Rectangle{})
	renderer.Render(buffer, cell.Cursor{})
	benchmark.ReportAllocs()
	benchmark.ResetTimer()
	for index := 0; index < benchmark.N; index++ {
		renderer.Render(buffer, cell.Cursor{})
	}
}

func TestImageSteadyAllocations(t *testing.T) {
	for _, protocol := range []cell.ImageProtocol{cell.ImageNone, cell.ImageKitty, cell.ImageSixel, cell.ImageITerm} {
		buffer := cell.NewBuffer(20, 8)
		if protocol != cell.ImageNone {
			buffer.PlaceImage(testImage(), image.Rect(2, 1, 6, 5), image.Rectangle{})
		}
		renderer := cell.NewRenderer(20, 8, cell.Options{Images: protocol})
		renderer.Render(buffer, cell.Cursor{})
		if allocations := testing.AllocsPerRun(50, func() { renderer.Render(buffer, cell.Cursor{}) }); allocations != 0 {
			t.Fatalf("protocol %v steady allocations %v", protocol, allocations)
		}
	}
}

func TestImageRasterClampsFractionalBounds(t *testing.T) {
	for _, tc := range []struct {
		name             string
		srcW, srcH, w, h int
	}{
		{"tall_21_to_19", 1, 21, 1, 19},
		{"wide_21_to_19", 21, 1, 19, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nrgba := image.NewNRGBA(image.Rect(0, 0, tc.srcW, tc.srcH))
			rgba := image.NewRGBA(image.Rect(0, 0, tc.srcW, tc.srcH))
			for i := 0; i < len(nrgba.Pix); i += 4 {
				nrgba.Pix[i], nrgba.Pix[i+1], nrgba.Pix[i+2], nrgba.Pix[i+3] = 200, 100, 50, 255
				rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3] = 200, 100, 50, 255
			}
			for _, src := range []image.Image{nrgba, rgba} {
				out := cell.NewImage(src).Raster(src.Bounds(), tc.w, tc.h)
				if out.Bounds().Dx() != tc.w || out.Bounds().Dy() != tc.h {
					t.Fatalf("bounds %v, want %dx%d", out.Bounds(), tc.w, tc.h)
				}
				if got := out.NRGBAAt(tc.w-1, tc.h-1); got.A != 255 || got.R != 200 {
					t.Fatalf("last pixel = %+v", got)
				}
			}
		})
	}
}

func TestTwoRenderersShareABuffer(t *testing.T) {
	b := cell.NewBuffer(4, 1)
	first, second := cell.NewRenderer(4, 1, cell.Options{}), cell.NewRenderer(4, 1, cell.Options{})
	first.Render(b, cell.Cursor{})
	second.Render(b, cell.Cursor{})
	for _, text := range []string{"X", "Y"} {
		b.Set(0, 0, text, 1, cell.Style{})
		for i, r := range []*cell.Renderer{first, second} {
			if out := r.Render(b, cell.Cursor{}); !bytes.Contains(out, []byte(text)) {
				t.Errorf("renderer %d missed %q: %q", i+1, text, out)
			}
		}
	}
}
