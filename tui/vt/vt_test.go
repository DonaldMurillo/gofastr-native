package vt

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/tui/cell"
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

func TestRepliesToQueries(t *testing.T) {
	s := New(10, 2)
	s.Write([]byte("\x1b[?2026h\x1b[?2026$p\x1b[?2027$p\x1b[?9999$p\x1b[c"))
	want := "\x1b[?2026;1$y\x1b[?2027;2$y\x1b[?9999;0$y\x1b[?62;22c"
	mustErrIf(t, string(s.Replies) != want, "replies %q, want %q", s.Replies, want)
	mustErrIf(t, len(s.Errors) > 0, "errors %q", s.Errors)
}

func TestGraphemeClusterMode(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		cells  []string // cell texts from column 0, "" for a continuation
		cursor int
	}{
		{"flag", "🇯🇵x", []string{"🇯🇵", "", "x"}, 3},
		{"zwj family", "👨‍👩‍👧x", []string{"👨‍👩‍👧", "", "x"}, 3},
		{"vs16 widens", "❤️x", []string{"❤️", "", "x"}, 3},
		{"combining", "éx", []string{"é", "x"}, 2},
		{"three regional indicators", "🇯🇵🇯", []string{"🇯🇵", "", "🇯"}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New(10, 1)
			s.Write([]byte("\x1b[?2027h" + tt.text))
			for x, want := range tt.cells {
				if got := s.Cell(x, 0).Text; got != want {
					t.Errorf("cell %d = %q, want %q", x, got, want)
				}
			}
			mustErrLogIf(t, s.X != tt.cursor, "cursor at %d, want %d", s.X, tt.cursor)
			mustErrLogIf(t, len(s.Errors) > 0, "errors %q", s.Errors)
		})
	}
}

func TestCodepointModeAdvancesPerCodepoint(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("👨‍👩x🇯🇵"))
	if s.X != 7 || s.Cell(0, 0).Text != "👨‍" || s.Cell(2, 0).Text != "👩" || s.Cell(4, 0).Text != "x" {
		t.Fatalf("line %q, cursor %d", s.Line(0), s.X)
	}
}

func TestClusterDoesNotJoinAcrossCursorMoves(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("\x1b[?2027h🇯\x1b[1;6H🇵"))
	if s.Cell(0, 0).Text != "🇯" || s.Cell(5, 0).Text != "🇵" {
		t.Fatalf("line %q", s.Line(0))
	}
}

func TestClusterDoesNotJoinAcrossExplicitPosition(t *testing.T) {
	for _, position := range []string{"\x1b[1;2H", "\x1b[2G", "\x1b[D\x1b[C", "\r\x1b[C"} {
		t.Run(position, func(t *testing.T) {
			s := New(10, 1)
			s.Write([]byte("\x1b[?2027h🇯" + position + "🇵"))
			if s.Cell(0, 0).Text != "🇯" || s.Cell(1, 0).Text != "🇵" || len(s.Errors) != 0 {
				t.Fatalf("explicit position joined cells: %q, errors %q", s.Line(0), s.Errors)
			}
		})
	}
}

func TestWideningClusterRepairsOverlappedWideCell(t *testing.T) {
	s := New(6, 1)
	s.Write([]byte("\x1b[?2027h\x1b[1;2H界\x1b[H🇯🇵\x1b[1;3Hx"))
	if s.Cell(0, 0).Text != "🇯🇵" || s.Cell(1, 0).Width != 0 || s.Cell(2, 0).Text != "x" {
		t.Fatalf("overlap damaged flag: %q", s.Line(0))
	}
}

func TestUnansweredQueriesAreIgnored(t *testing.T) {
	s := New(10, 1)
	s.Write([]byte("\x1b[?u\x1b]10;?\x1b\\\x1b]11;?\x07\x1b[>0q"))
	mustErrIf(t, len(s.Errors) > 0 || len(s.Replies) > 0, "errors %q, replies %q", s.Errors, s.Replies)
}

func TestImageVTKitty(t *testing.T) {
	screen := New(20, 10)
	screen.Write([]byte("\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"))
	mustErrIf(t, string(screen.Replies) != "\x1b_Gi=31;OK\x1b\\", "reply %q", screen.Replies)
	data := base64.StdEncoding.EncodeToString([]byte{255, 0, 0, 255, 0, 255, 0, 255})
	screen.Write([]byte("\x1b_Ga=t,t=d,f=32,s=2,v=1,i=9,m=1;" + data[:8] + "\x1b\\"))
	screen.Write([]byte("\x1b_Gm=0;" + data[8:] + "\x1b\\"))
	if screen.Images[9].Width != 2 || screen.Images[9].Height != 1 {
		t.Fatalf("images %v", screen.Images)
	}
	screen.Write([]byte("\x1b[3;4H\x1b_Ga=p,i=9,p=7,c=4,r=2,x=1,y=0,w=1,h=1,C=1\x1b\\"))
	mustErrIf(t, len(screen.Errors) != 0 || len(screen.Placements) != 1 || screen.Placements[0].Rect != image.Rect(3, 2, 7, 4) || screen.Placements[0].Crop != image.Rect(1, 0, 2, 1),
		"placement %v errors %v", screen.Placements, screen.Errors)
	screen.Write([]byte("\x1b_Ga=d,d=i,i=9,p=7\x1b\\"))
	mustErrIf(t, len(screen.Placements) != 0 || len(screen.Images) != 1, "placement-only delete lost data")
	screen.Write([]byte("\x1b_Ga=d,d=I,i=9\x1b\\"))
	mustErrIf(t, len(screen.Images) != 0, "data delete failed")
}

func TestImageVTInline(t *testing.T) {
	screen := New(20, 10)
	screen.Write([]byte("\x1b[3;4H\x1bP0;1;0q\"1;1;20;40#1;2;100;0;0#1!20~-$\x1b\\"))
	mustErrIf(t, len(screen.Errors) != 0 || len(screen.Placements) != 1 || screen.Placements[0].Protocol != cell.ImageSixel || screen.Placements[0].Rect != image.Rect(3, 2, 5, 4),
		"sixel %v errors %v", screen.Placements, screen.Errors)
	screen.Write([]byte("\x1b[3;4HX"))
	mustErrIf(t, len(screen.Placements) != 0, "text did not erase inline placement")
	var encoded bytes.Buffer
	mustErr(t, png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 20, 40))))
	screen.Write([]byte("\x1b[4;5H\x1b]1337;File=inline=1;width=2;height=2;preserveAspectRatio=0;doNotMoveCursor=1:" + base64.StdEncoding.EncodeToString(encoded.Bytes()) + "\a"))
	mustErrIf(t, len(screen.Errors) != 0 || len(screen.Placements) != 1 || screen.Placements[0].Protocol != cell.ImageITerm || screen.Placements[0].Rect != image.Rect(4, 3, 6, 5),
		"inline %v errors %v", screen.Placements, screen.Errors)
}

func TestImageVTMalformed(t *testing.T) {
	for _, sequence := range []string{
		"\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;bad\x1b\\",
		"\x1b_Ga=t,i=1,f=100;not-base64\x1b\\",
		"\x1b_Ga=t,i=1,f=100;AAAA\x1b\\",
		"\x1b_Ga=p,i=123,c=2,r=3\x1b\\",
		"\x1b_Ga=pp,i=1\x1b\\",
		"\x1b_Gm=0;AAAA\x1b\\",
		"\x1bP0;1;0q\"1;1;0;4?\x1b\\",
		"\x1bP0;1;0q!0?\x1b\\",
		"\x1b]1337;File=inline=1;width=2;height=2:bad\a",
	} {
		screen := New(20, 10)
		screen.Write([]byte(sequence))
		mustErrLogIf(t, len(screen.Errors) == 0, "accepted malformed %q", sequence)
	}
}

func TestImageVTScreenIsolation(t *testing.T) {
	screen := New(20, 10)
	screen.Write([]byte("\x1b_Ga=t,t=d,f=24,s=1,v=1,i=1;AAAA\x1b\\\x1b_Ga=p,i=1,p=1,c=2,r=2\x1b\\"))
	screen.Write([]byte("\x1b[?1049h"))
	mustErrIf(t, len(screen.Images) != 0 || len(screen.Placements) != 0, "main graphics leaked into alt screen")
	screen.Write([]byte("\x1b[?1049l"))
	mustErrIf(t, len(screen.Images) != 1 || len(screen.Placements) != 1 || len(screen.Errors) != 0, "main graphics lost %+v %v", screen.Images, screen.Errors)
}

func TestImageVTDeleteByCell(t *testing.T) {
	screen := New(20, 10)
	screen.Write([]byte("\x1b_Ga=t,i=9,t=d,f=24,s=1,v=1;AAAA\x1b\\\x1b_Ga=p,i=9,p=1,c=2,r=2,C=1\x1b\\\x1b[3;4H\x1b_Ga=p,i=9,p=2,c=2,r=2,C=1\x1b\\"))
	screen.Write([]byte("\x1b_Ga=d,d=p,x=1,y=1\x1b\\"))
	mustErrIf(t, len(screen.Placements) != 1 || screen.Placements[0].ID != 2 || len(screen.Images) != 1, "delete by cell: %+v %+v", screen.Placements, screen.Images)
	screen.Write([]byte("\x1b_Ga=d,d=I,i=9,p=7\x1b\\"))
	mustErrIf(t, len(screen.Images) != 1, "unused placement delete freed a referenced image")
	screen.Write([]byte("\x1b_Ga=d,d=P,x=4,y=3\x1b\\"))
	mustErrIf(t, len(screen.Placements) != 0 || len(screen.Images) != 0 || len(screen.Errors) != 0, "delete data by cell: %+v %+v %v", screen.Placements, screen.Images, screen.Errors)
}
