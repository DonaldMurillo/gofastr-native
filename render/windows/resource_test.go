package windows

import (
	"bytes"
	"debug/pe"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the manifest resource objects in manifest/")

// TestManifestObjects checks that the committed resource objects hold the
// current Manifest and that each is a COFF object the linker can read: one
// .rsrc section whose data entry is relocated to an image address.
func TestManifestObjects(t *testing.T) {
	for goarch, target := range coffMachines {
		want, err := ManifestResource(goarch, []byte(Manifest))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("manifest", "rsrc_windows_"+goarch+".syso")
		if *update {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update to write it)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date; run go test ./render/windows -run TestManifestObjects -update", path)
		}
		file, err := pe.NewFile(bytes.NewReader(got))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if file.Machine != target.machine || len(file.Sections) != 1 || file.Sections[0].Name != ".rsrc" {
			t.Fatalf("%s: machine %#x, sections %d", path, file.Machine, len(file.Sections))
		}
		section := file.Sections[0]
		if len(section.Relocs) != 1 || section.Relocs[0].VirtualAddress != 72 || section.Relocs[0].Type != target.relocation {
			t.Fatalf("%s: relocations %+v", path, section.Relocs)
		}
		data, err := section.Data()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte("Microsoft.Windows.Common-Controls")) || !bytes.Contains(data, []byte("PerMonitorV2")) {
			t.Errorf("%s: manifest text missing", path)
		}
	}
	if _, err := ManifestResource("mips", nil); err == nil {
		t.Error("ManifestResource accepted an architecture Windows does not run on")
	}
}
