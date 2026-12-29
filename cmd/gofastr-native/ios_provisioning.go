package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

var decodeProvisioningProfile = func(r *runner, profile string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("decoding a provisioning profile needs macOS (security cms)")
	}
	dir, err := os.MkdirTemp("", "gofastr-profile-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	decoded := filepath.Join(dir, "profile.plist")
	if err := r.run("decode "+filepath.Base(profile)+" (read-only)", "security", "cms", "-D", "-i", profile, "-o", decoded); err != nil {
		return nil, err
	}
	return os.ReadFile(decoded)
}

var profileDecoderInjected = false
