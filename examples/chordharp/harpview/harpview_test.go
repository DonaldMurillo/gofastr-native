package harpview

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/extgen"
)

func TestBlockCarriesTheGrid(t *testing.T) {
	block, err := Block("instrument")
	if err != nil {
		t.Fatal(err)
	}
	var c Content
	if err := json.Unmarshal([]byte(block.Payload), &c); err != nil {
		t.Fatal(err)
	}
	if got := [3]string{c.Chords[0][3], c.Chords[1][0], c.Chords[2][8]}; got != [3]string{"C", "Ebm", "B7"} {
		t.Fatalf("grid corners %v", got)
	}
	if c.Kinds[2] != "7th" || c.Patterns[0] != "Rock" {
		t.Fatalf("labels %v %v", c.Kinds, c.Patterns)
	}
}

func TestValidateRejectsOtherShapes(t *testing.T) {
	good, _ := Block("instrument")
	for name, component := range map[string]extension.Component{
		"navigates": {ID: good.ID, Name: Name, Payload: good.Payload, Destinations: map[string]string{"x": "/x"}},
		"short row": {ID: good.ID, Name: Name, Payload: `{"kinds":["a","b","c"],"chords":[["C"],["C"],["C"]],"patterns":["Rock"]}`},
		"bad id":    {ID: "has space", Name: Name, Payload: good.Payload},
	} {
		if validate(component) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDefinitionParses(t *testing.T) {
	d := Definition()
	if d.Manifest.Name != Name || d.Manifest.Android == nil || d.Manifest.Android.Factory != "ChordHarpComponent" {
		t.Fatalf("manifest %+v", d.Manifest)
	}
	if d.Manifest.IOS.Factory != "ChordHarpComponent" {
		t.Fatalf("manifest %+v", d.Manifest)
	}
	for _, source := range append(append([]string(nil), d.Manifest.Android.Sources...), d.Manifest.IOS.Sources...) {
		if _, err := assets.ReadFile(source); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeContract(t *testing.T) {
	extensiontest.Check(t, Definition())
	files, err := extgen.Generate(extgen.Config{Dir: ".", Types: []string{"Content", "Deck", "Snapshot"}, Languages: []extgen.Language{extgen.Swift, extgen.Kotlin}})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		got, err := assets.ReadFile(file.Name)
		if err != nil || !bytes.Equal(got, file.Content) {
			t.Errorf("regenerate %s with go generate ./harpview (read error %v)", file.Name, err)
		}
	}
}

func TestDeckFits(t *testing.T) {
	for _, size := range [][2]float64{{280, 520}, {320, 640}, {390, 720}, {568, 220}, {680, 300}, {779, 350}, {780, 350}, {844, 275}, {768, 920}, {1024, 670}} {
		w, h := size[0], size[1]
		d := Arrange(w, h)
		if (d.Controls["tempo-"].Y == d.Controls["toggle"].Y) != (w >= 780) || d.Transpose != (d.Grid.H > d.Grid.W) {
			t.Errorf("%v: wrong bar or grid orientation", size)
		}
		boxes := []Rect{d.Grid, d.Plate, d.Pattern, d.Tempo, d.Chord, d.Beats}
		for _, id := range []string{"toggle", "latch", "pattern-", "pattern+", "tempo-", "tempo+"} {
			r := d.Controls[id]
			if r.W < 44 || r.H < 44 {
				t.Errorf("%v: small %s target %+v", size, id, r)
			}
			boxes = append(boxes, r)
		}
		const eps = 1e-6
		for i, r := range boxes {
			if !(r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= w+eps && r.Y+r.H <= h+eps) {
				t.Errorf("%v: outside surface %+v", size, r)
			}
			for _, s := range boxes[:i] {
				if r.X+r.W > s.X+eps && s.X+s.W > r.X+eps && r.Y+r.H > s.Y+eps && s.Y+s.H > r.Y+eps {
					t.Errorf("%v: overlapping %+v and %+v", size, r, s)
				}
			}
		}
	}
}
