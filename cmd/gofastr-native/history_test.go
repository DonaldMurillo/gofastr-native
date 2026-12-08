package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
)

func TestHistoryRecordHashesArtifact(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "notes.apk")
	if err := os.WriteFile(apk, []byte("apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.FixedZone("x", 3600))
	a := app{ID: "dev.example.notes", Name: "Notes", Version: "1.2", VersionCode: 3}
	rec, err := historyRecord("run", "android-device", a, apk, "R5CT", now)
	if err != nil {
		t.Fatal(err)
	}
	if rec.SHA256 != sha256Hex("apk") {
		t.Fatalf("sha256 = %q", rec.SHA256)
	}
	if rec.Bytes != 3 || rec.Profile != "debug" || rec.Build != 3 || rec.Device != "R5CT" || !rec.Time.Equal(now) || rec.Time.Location() != time.UTC {
		t.Fatalf("record = %+v", rec)
	}
	if info, _ := os.Stat(apk); !rec.Stamp.Equal(info.ModTime()) {
		t.Fatalf("stamp %v, file %v", rec.Stamp, info.ModTime())
	}
	if rec.Installable() != apk || rec.Signing != nil {
		t.Fatalf("installable %q signing %v", rec.Installable(), rec.Signing)
	}
}

func TestHistoryRecordIOSDeviceApp(t *testing.T) {
	dir := t.TempDir()
	ipa := filepath.Join(dir, "Notes.ipa")
	if err := os.WriteFile(ipa, []byte("ipa"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := app{ID: "dev.example.notes", Name: "Notes", Exe: "Notes", Profile: "release"}
	rec, err := historyRecord("build", "ios-device", a, ipa, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec.App != filepath.Join(dir, "Notes.app") || rec.Installable() != rec.App || rec.Profile != "release" {
		t.Fatalf("record = %+v", rec)
	}
}

func TestSigningFromProfile(t *testing.T) {
	p := newFakeProfile("dev.example.notes")
	s := signingFromProfile(p.xml())
	if s == nil {
		t.Fatal("no signing")
	}
	if s.Team != testTeam || s.ProfileName != p.name || s.ProfileKind == "" || !s.Covers(p.devices[0]) || s.Covers("other") {
		t.Fatalf("signing = %+v", s)
	}
	if !s.Expiry.Equal(p.expiry.UTC().Truncate(time.Second)) {
		t.Fatalf("expiry %v, want %v", s.Expiry, p.expiry)
	}
	if signingFromProfile([]byte("not a plist")) != nil {
		t.Fatal("garbage profile gave signing details")
	}
}

func TestRecordBuildAppendsAndWarns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "builds.jsonl")
	t.Setenv(buildhistory.Env, path)
	var warn strings.Builder
	recordBuild("build", "ios-sim", app{ID: "dev.example.notes", Exe: "Notes"}, filepath.Join(dir, "Notes.app"), "", &warn)
	recs, err := buildhistory.Load(path)
	if err != nil || len(recs) != 1 || recs[0].ID != "dev.example.notes" || warn.Len() != 0 {
		t.Fatalf("recs %+v err %v warn %q", recs, err, warn.String())
	}

	// A history path that cannot be written warns but does not fail.
	t.Setenv(buildhistory.Env, filepath.Join(path, "nested", "builds.jsonl"))
	recordBuild("build", "ios-sim", app{ID: "x"}, dir, "", &warn)
	if !strings.Contains(warn.String(), "build history not updated") {
		t.Fatalf("warn = %q", warn.String())
	}

	t.Setenv(buildhistory.Env, "off")
	warn.Reset()
	recordBuild("build", "ios-sim", app{ID: "x"}, dir, "", &warn)
	if warn.Len() != 0 {
		t.Fatalf("off still wrote: %q", warn.String())
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
