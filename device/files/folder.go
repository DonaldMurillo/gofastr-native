package files

import (
	"errors"
	"path"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	// MaxFolderFiles is the largest selection supported by FolderPick.
	MaxFolderFiles = MaxPickedFiles
	// MaxFolderDepth is the deepest subdirectory level walked when Recursive
	// is true (0 is the selected folder itself).
	MaxFolderDepth = 4
	// MaxFolderFileBytes is the largest per-file byte budget accepted by FolderPick.
	MaxFolderFileBytes = 64 << 20
	// MaxFolderTotalBytes is the largest combined byte budget accepted by FolderPick.
	MaxFolderTotalBytes = 256 << 20
)

// FolderPick imports bounded regular files from a user-chosen folder as a set
// of private snapshots. MaxBytes caps each snapshot and MaxTotalBytes caps
// their combined size. Extensions are optional lowercase suffixes including
// their leading dot. When Recursive is false, only direct regular files are
// imported; when Recursive is true, subdirectories up to MaxFolderDepth levels
// deep are walked and imported names are sanitized POSIX relative paths.
type FolderPick struct {
	Title         string   `json:"title"`
	Extensions    []string `json:"extensions,omitempty"`
	MaxFiles      int      `json:"maxFiles"`
	MaxBytes      int64    `json:"maxBytes"`
	MaxTotalBytes int64    `json:"maxTotalBytes"`
	Recursive     bool     `json:"recursive,omitempty"`
}

// Validate checks the bounded folder picker policy.
func (pick FolderPick) Validate() error {
	if strings.TrimSpace(pick.Title) == "" || !uitext.Plain(pick.Title, 200) {
		return errors.New("files: invalid folder picker title")
	}
	if pick.MaxFiles < 1 || pick.MaxFiles > MaxFolderFiles ||
		pick.MaxBytes < 1 || pick.MaxBytes > MaxFolderFileBytes ||
		pick.MaxTotalBytes < pick.MaxBytes || pick.MaxTotalBytes > MaxFolderTotalBytes {
		return errors.New("files: invalid folder picker limits")
	}
	if err := validatePicker(pick.Title, pick.Extensions); err != nil {
		return err
	}
	for _, extension := range pick.Extensions {
		if !uitext.Plain(extension, 16) || extension != strings.ToLower(extension) {
			return errors.New("files: folder picker extensions must be lowercase")
		}
	}
	return nil
}

// Accept checks each imported file's sanitized name, media type, and extension
// against the request before the bridge opens a snapshot.
func (pick FolderPick) Accept(name, mediaType string) error {
	if pick.Recursive {
		if err := validateRelativePath(name, MaxFolderDepth); err != nil {
			return err
		}
	} else {
		if !uitext.Plain(name, 200) || strings.ContainsRune(name, ':') {
			return errors.New("files: a plain filename is required")
		}
		if err := validateName(name); err != nil {
			return err
		}
	}
	if err := validateMediaType(mediaType); err != nil {
		return err
	}
	return acceptExtension(pick.Extensions, path.Base(name))
}

func validateRelativePath(rel string, maxDepth int) error {
	if rel == "" || !uitext.Plain(rel, 200) {
		return errors.New("files: a bounded relative path is required")
	}
	if strings.HasPrefix(rel, "/") || strings.HasSuffix(rel, "/") || strings.Contains(rel, "\\") || strings.Contains(rel, "//") {
		return errors.New("files: a sanitized relative POSIX path is required")
	}
	segments := strings.Split(rel, "/")
	if len(segments) == 0 || len(segments)-1 > maxDepth {
		return errors.New("files: relative path exceeds maximum folder depth")
	}
	for _, segment := range segments {
		if strings.ContainsRune(segment, ':') {
			return errors.New("files: a sanitized relative POSIX path is required")
		}
		if err := validateName(segment); err != nil {
			return err
		}
	}
	if path.Clean(rel) != rel {
		return errors.New("files: a sanitized relative POSIX path is required")
	}
	return nil
}
