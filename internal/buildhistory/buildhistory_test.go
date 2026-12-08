package buildhistory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func record(id string, at time.Time) Record {
	return Record{Time: at, Command: "build", Platform: "ios-sim", Profile: "debug", ID: id, Name: "App", Version: "1.0", Build: 1,
		Artifact: "/path/to/App.app", SHA256: strings.Repeat("a", 64), Bytes: 10}
}

func TestAppendAndLoadNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "builds.jsonl")
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	for i, id := range []string{"dev.example.one", "dev.example.two", "dev.example.three"} {
		if err := Append(path, record(id, start.Add(time.Duration(i)*time.Minute))); err != nil {
			t.Fatal(err)
		}
	}
	records, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 || records[0].ID != "dev.example.three" || records[2].ID != "dev.example.one" {
		t.Fatalf("%+v", records)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("history mode %v, %v", info.Mode().Perm(), err)
		}
		dir, err := os.Stat(filepath.Dir(path))
		if err != nil || dir.Mode().Perm() != 0o700 {
			t.Fatalf("history directory mode %v, %v", dir.Mode().Perm(), err)
		}
	}
}

func TestLoadSkipsDamageAndMissingFile(t *testing.T) {
	if records, err := Load(filepath.Join(t.TempDir(), "none.jsonl")); err != nil || records != nil {
		t.Fatalf("missing file: %v %v", records, err)
	}
	path := filepath.Join(t.TempDir(), "builds.jsonl")
	good, _ := json.Marshal(record("dev.example.ok", time.Now()))
	content := "not json\n" + string(good) + "\n{\"id\":\"\"}\n{\"truncated\":\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	records, err := Load(path)
	if err != nil || len(records) != 1 || records[0].ID != "dev.example.ok" {
		t.Fatalf("%+v %v", records, err)
	}
}

func TestAppendTrimsToNewest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "builds.jsonl")
	padding := strings.Repeat("x", 2048)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 1100; i++ {
		r := record("dev.example.app", start.Add(time.Duration(i)*time.Second))
		r.Name = padding
		r.Build = i
		if err := Append(path, r); err != nil {
			t.Fatal(err)
		}
	}
	records, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) > keep || records[0].Build != 1099 {
		t.Fatalf("kept %d records, newest build %d", len(records), records[0].Build)
	}
	if info, _ := os.Stat(path); info.Size() > maxFile+int64(len(padding))*200 {
		t.Fatalf("history grew to %d bytes", info.Size())
	}
}

func TestDefaultPath(t *testing.T) {
	t.Setenv(Env, "off")
	if path, err := DefaultPath(); err != nil || path != "" {
		t.Fatalf("off: %q %v", path, err)
	}
	if err := Append("", record("dev.example.app", time.Now())); err != nil {
		t.Fatal("an empty path turns history off, without error")
	}
	t.Setenv(Env, "/path/to/history.jsonl")
	if path, _ := DefaultPath(); path != "/path/to/history.jsonl" {
		t.Fatal(path)
	}
	t.Setenv(Env, "")
	path, err := DefaultPath()
	if err != nil || !strings.HasSuffix(path, filepath.Join("gofastr-native", "builds.jsonl")) {
		t.Fatalf("%q %v", path, err)
	}
}

func TestInstallableAndCovers(t *testing.T) {
	for _, c := range []struct {
		r    Record
		want string
	}{
		{Record{Artifact: "/out/App.ipa", App: "/out/App.app"}, "/out/App.app"},
		{Record{Artifact: "/out/App.app"}, "/out/App.app"},
		{Record{Artifact: "/out/app.apk"}, "/out/app.apk"},
		{Record{Artifact: "/out/app.aab"}, ""},
	} {
		if got := c.r.Installable(); got != c.want {
			t.Errorf("%s: %q, want %q", c.r.Artifact, got, c.want)
		}
	}
	s := &Signing{Devices: []string{"udid-1"}}
	if !s.Covers("udid-1") || s.Covers("udid-2") || s.Covers("") || (*Signing)(nil).Covers("udid-1") {
		t.Fatal("Covers")
	}
	if !(&Signing{ProfileKind: "enterprise"}).Covers("udid-2") {
		t.Fatal("an enterprise profile covers every device")
	}
}
