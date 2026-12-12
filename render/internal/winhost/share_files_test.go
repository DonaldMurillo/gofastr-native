package winhost

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestValidShareFilenames(t *testing.T) {
	for _, want := range []struct {
		valid bool
		names []string
	}{
		{true, []string{"summary.txt", "Plan 1.PDF", ".env", "com10.txt", "auxiliary.txt", "Caf\u00e9.txt"}},
		{false, []string{"", ".", "..", "../a.txt", "..\\a.txt", "C:a.txt", "<a>", "a|b", "a?", "a*", "a\"b", "a\x00b", "a\nb", "a\xff",
			" leading.txt", "trailing.txt ", "trailing.", "CON", "prn.txt", "Aux .txt", "nul.pdf", "conin$", "ConOut$.csv",
			"COM1", "lpt9.txt", "LPT\u00b9.dat", "COM\u00b2.txt", "lpt\u00b3"}},
	} {
		for _, name := range want.names {
			if validShareFilenames([]files.Document{{Name: name}}) != want.valid {
				t.Errorf("validShareFilenames(%q) != %t", name, want.valid)
			}
		}
	}
}

func TestShareFilesPruneExpiredCopies(t *testing.T) {
	temp := t.TempDir()
	doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("test")}
	old, _, err := stageShareFiles(temp, []files.Document{doc})
	if err != nil {
		t.Fatal(err)
	}
	root := old.root.Name()
	expired := filepath.Join(root, old.name)
	old.unpin()
	old.root.Close()
	unrelated := filepath.Join(root, "unrelated")
	if err := os.Mkdir(unrelated, 0700); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-2 * shareFileLifetime)
	for _, dir := range []string{expired, unrelated} {
		if err := os.Chtimes(dir, then, then); err != nil {
			t.Fatal(err)
		}
	}

	staged, paths, err := stageShareFiles(temp, []files.Document{doc})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("staging left expired copies: %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("staging pruned an unrelated directory: %v", err)
	}
	if err := os.Chtimes(filepath.Join(root, staged.name), then, then); err != nil {
		t.Fatal(err)
	}
	retireStagedShare(staged, true)
	pruneStagedShares(staged.root, time.Now())
	got, err := os.ReadFile(paths[0])
	if err != nil || string(got) != "test" {
		t.Fatalf("handoff did not retain the staged file: %q, %v", got, err)
	}
	pruneStagedShares(staged.root, time.Now().Add(2*shareFileLifetime))
	if _, err := os.Stat(filepath.Join(staged.root.Name(), staged.name)); !os.IsNotExist(err) {
		t.Fatalf("expired copies remained: %v", err)
	}
}

func TestShareFilesRemoveCancelledAndPartiallyStagedCopies(t *testing.T) {
	temp := t.TempDir()
	doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("test")}
	staged, _, err := stageShareFiles(temp, []files.Document{doc})
	if err != nil {
		t.Fatal(err)
	}
	retireStagedShare(staged, false)
	if _, err := os.Stat(filepath.Join(staged.root.Name(), staged.name)); !os.IsNotExist(err) {
		t.Fatalf("cancelled share left a staged directory: %v", err)
	}

	// The second document fails validation after the first was staged.
	_, _, err = stageShareFiles(temp, []files.Document{doc, {Name: ""}})
	if err == nil {
		t.Fatal("expected the second staging write to fail")
	}
	entries, err := os.ReadDir(staged.root.Name())
	if err != nil || len(entries) != 0 {
		t.Fatalf("partially staged share remained: %v, %v", entries, err)
	}
}
