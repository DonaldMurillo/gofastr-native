package kotlintoolchain

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchChecksResponseBeforePublishingJar(t *testing.T) {
	const pinned = "pinned artifact contents"
	artifact := Artifact{
		Group: "example.tools", Name: "compiler", Version: "1.0",
		SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(pinned))),
	}
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"bad digest", http.StatusOK, "different contents", "SHA-256"},
		{"HTTP error with matching digest", http.StatusNotFound, pinned, "404 Not Found"},
		{"verified download", http.StatusOK, pinned, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/example/tools/compiler/1.0/compiler-1.0.jar" {
					t.Errorf("unexpected download request: %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			dir := t.TempDir()
			err := fetch(t.Context(), dir, []Artifact{artifact}, io.Discard, server.URL+"/")
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("fetch error = %v, want %q", err, tc.wantErr)
				}
				if len(entries) != 0 {
					t.Errorf("rejected download left files in the cache: %v", entries)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != artifact.File() {
				t.Fatalf("cache entries = %v, want only %s", entries, artifact.File())
			}
			body, err := os.ReadFile(filepath.Join(dir, artifact.File()))
			if err != nil || string(body) != pinned {
				t.Fatalf("published content = %q (%v), want %q", body, err, pinned)
			}
		})
	}
}
