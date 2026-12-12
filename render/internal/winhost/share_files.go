package winhost

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

const shareFileLifetime = 15 * time.Minute

// Windows device names remain reserved here with or without an extension,
// including when filename validation runs on a different host.
func validShareFilenames(documents []files.Document) bool {
	for _, document := range documents {
		if !validShareFilename(document.Name) {
			return false
		}
	}
	return true
}

func validShareFilename(name string) bool {
	if name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) ||
		strings.ContainsAny(name, "/\\<>:\"|?*") || name != strings.Trim(name, " ") || strings.HasSuffix(name, ".") {
		return false
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			return false
		}
	}
	return true
}

// Each file gets its own directory so repeated or case-equivalent names keep
// their original spelling without overwriting another document.
func stageShareFiles(temp string, documents []files.Document) (string, []string, error) {
	root := filepath.Join(temp, "gofastr-native-outgoing")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", nil, err
	}
	pruneStagedShares(root, time.Now())
	dir, err := os.MkdirTemp(root, "share-")
	if err != nil {
		return "", nil, err
	}
	var paths []string
	for i, document := range documents {
		folder := filepath.Join(dir, strconv.Itoa(i))
		path := filepath.Join(folder, document.Name)
		err := os.Mkdir(folder, 0700)
		if err == nil {
			err = os.WriteFile(path, document.Data, 0600)
		}
		if err != nil {
			retireStagedShare(dir, false)
			return "", nil, err
		}
		paths = append(paths, path)
	}
	return dir, paths, nil
}

func retireStagedShare(dir string, keep bool) {
	if dir == "" {
		return
	}
	delay := shareFileLifetime
	if !keep {
		if os.RemoveAll(dir) == nil {
			return
		}
		delay = time.Second // Give a cancelled lookup time to release its file handle.
	}
	// A chooser action such as Copy can leave a later reader with the files. The
	// next file share also prunes expired copies if this process exits first.
	now := time.Now()
	_ = os.Chtimes(dir, now, now)
	time.AfterFunc(delay, func() { _ = os.RemoveAll(dir) })
}

func pruneStagedShares(root string, now time.Time) {
	entries, _ := os.ReadDir(root)
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "share-") {
			continue
		}
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) >= shareFileLifetime {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}
