// Package buildhistory keeps a local record of the apps gofastr-native
// built: one JSON line per successful build or run, in the user's config
// directory. It holds paths, identifiers and signing metadata, never file
// contents, keys or passwords.
package buildhistory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Env names the environment variable that overrides the history file's
// path. The value "off" turns the history off.
const Env = "GOFASTR_NATIVE_HISTORY"

const (
	// maxFile is the size at which Append trims the file to keep records.
	maxFile = 2 << 20
	keep    = 1000
	// maxRead bounds what Load reads.
	maxRead = 8 << 20
)

// Record is one successful build.
type Record struct {
	Time time.Time `json:"time"`
	// Command is build or run.
	Command string `json:"command"`
	// Platform is the --platform value: ios-sim, ios-device, android-emu or
	// android-device.
	Platform string `json:"platform"`
	// Profile is debug or release.
	Profile string `json:"profile"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Build   int    `json:"build"`
	// Artifact is the absolute path of the .app, .ipa, .apk or .aab.
	Artifact string `json:"artifact"`
	// App is the absolute path of the installable .app for an iOS build,
	// which sits next to an .ipa.
	App    string `json:"app,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	// Stamp is the modification time of the installable when it was
	// recorded (see Stamp). A later build of the same app replaces the
	// files at the same path, and the stamp tells the two apart.
	Stamp time.Time `json:"stamp,omitzero"`
	// Device is the --device a run installed on, when one was named.
	Device  string   `json:"device,omitempty"`
	Signing *Signing `json:"signing,omitempty"`
}

// Signing is what a device build was signed with.
type Signing struct {
	Team        string    `json:"team,omitempty"`
	ProfileName string    `json:"profileName,omitempty"`
	ProfileUUID string    `json:"profileUuid,omitempty"`
	ProfileKind string    `json:"profileKind,omitempty"`
	Expiry      time.Time `json:"expiry,omitzero"`
	// Devices are the UDIDs the provisioning profile allows.
	Devices []string `json:"devices,omitempty"`
}

// DefaultPath returns the history file: $GOFASTR_NATIVE_HISTORY, or
// gofastr-native/builds.jsonl in the user's config directory. It returns
// "" when the variable is "off".
func DefaultPath() (string, error) {
	if v := os.Getenv(Env); v != "" {
		if strings.EqualFold(v, "off") {
			return "", nil
		}
		return v, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gofastr-native", "builds.jsonl"), nil
}

// Append adds r to the history at path, creating the file (0600) and its
// directory (0700). Past 2 MiB it keeps the newest records, at most 1,000
// and 1 MiB.
func Append(path string, r Record) error {
	if path == "" {
		return nil
	}
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	info, serr := f.Stat()
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if serr == nil && info.Size() > maxFile {
		return trim(path)
	}
	return nil
}

func trim(path string) error {
	records, err := Load(path)
	if err != nil {
		return err
	}
	// Keep the newest records that fit in half the limit, so the next
	// appends do not trim again at once.
	var lines [][]byte
	size := 0
	for _, r := range records {
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if len(lines) == keep || size+len(line)+1 > maxFile/2 {
			break
		}
		lines = append(lines, line)
		size += len(line) + 1
	}
	var buf bytes.Buffer
	for i := len(lines) - 1; i >= 0; i-- {
		buf.Write(append(lines[i], '\n'))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load reads the history at path, newest first. A missing file is an
// empty history; lines that do not parse are skipped.
func Load(path string) ([]Record, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxRead {
		if _, err := f.Seek(info.Size()-maxRead, io.SeekStart); err != nil {
			return nil, err
		}
	}
	var records []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.ID != "" {
			records = append(records, r)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].Time.After(records[j].Time) })
	return records, nil
}

// Installable is the path a device install takes: the .app for iOS, the
// APK for Android. It is empty for an App Bundle, which no device installs.
func (r Record) Installable() string {
	if r.App != "" {
		return r.App
	}
	switch strings.ToLower(filepath.Ext(r.Artifact)) {
	case ".app", ".apk":
		return r.Artifact
	}
	return ""
}

// Covers reports whether the build's provisioning profile lets it run on
// the device with this UDID: an enterprise profile covers every device,
// others only the ones they list. Builds without signing details
// (simulator, Android) cover none.
func (s *Signing) Covers(udid string) bool {
	if s == nil || udid == "" {
		return false
	}
	if s.ProfileKind == "enterprise" {
		return true
	}
	for _, d := range s.Devices {
		if d == udid {
			return true
		}
	}
	return false
}

// Stamp returns the modification time that identifies one build of an
// installable: Info.plist inside an .app bundle, which every build
// rewrites, or the file itself.
func Stamp(installable string) (time.Time, error) {
	path := installable
	if strings.EqualFold(filepath.Ext(strings.TrimRight(installable, "/")), ".app") {
		path = filepath.Join(installable, "Info.plist")
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime().UTC(), nil
}

// Current reports whether the installable still holds the recorded build:
// it exists and, when the record has a stamp, has not been rebuilt since.
// Records without a stamp are taken as current.
func (r Record) Current() (bool, error) {
	path := r.Installable()
	if path == "" {
		return false, nil
	}
	stamp, err := Stamp(path)
	if err != nil {
		return false, err
	}
	return r.Stamp.IsZero() || stamp.Equal(r.Stamp), nil
}
