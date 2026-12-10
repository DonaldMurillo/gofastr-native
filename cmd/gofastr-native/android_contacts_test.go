package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/contacts"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidContactsPicker(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidContactsPicker.java"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(fixture)
	for _, class := range []string{"Contacts", "JSON"} {
		data, err := renderandroid.Sources.ReadFile(class + ".java")
		if err != nil {
			t.Fatal(err)
		}
		// Only substitute the Android/JSON environment. Run the production
		// picker, result parser and settlement logic on the JVM.
		body := strings.TrimPrefix(string(data), "\ufeff")
		start := strings.Index(body, "final class "+class+" {")
		if start < 0 {
			t.Fatalf("missing %s class", class)
		}
		source = strings.Replace(source, "// "+class+"_SOURCE", "static "+body[start:], 1)
	}
	path := filepath.Join(t.TempDir(), "AndroidContactsPicker.java")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd := exec.Command(java, "-Dfile.encoding=UTF-8", path)
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("contact picker fixture: %v\nstdout:\n%s\nstderr:\n%s", err, output, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	requests := []contacts.Request{
		{Fields: []contacts.Field{contacts.Email}},
		{Multiple: true, Fields: []contacts.Field{contacts.Phone, contacts.Email, contacts.Postal, contacts.Organization}},
		{Multiple: true},
	}
	if len(lines) != len(requests) {
		t.Fatalf("got %d wire results, want %d", len(lines), len(requests))
	}
	for i, line := range lines {
		var result nativeui.ServiceResult
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode result %d: %v", i, err)
		}
		if result.Status != nativeui.EffectCompleted {
			t.Fatalf("result %d: got status %q", i, result.Status)
		}
		if err := requests[i].Accept(result.Contacts); err != nil {
			t.Fatalf("invalid contacts/v1 result %d: %v", i, err)
		}
	}
}
