package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/sharecmd"
	"github.com/DonaldMurillo/gofastr-native/internal/buildhistory"
)

// recordBuild adds a successful build or run to the local build history
// that the gofastr-devices window reads. A failure to record is a warning:
// the build itself succeeded.
func recordBuild(sub, platform string, a app, artifact, device string, warn io.Writer) {
	path, err := buildhistory.DefaultPath()
	if err != nil || path == "" {
		return
	}
	rec, err := historyRecord(sub, platform, a, artifact, device, time.Now())
	if err == nil {
		err = buildhistory.Append(path, rec)
	}
	if err != nil {
		fmt.Fprintf(warn, "gofastr-native: build history not updated (%s): %v\n", buildhistory.Env, err)
	}
}

func historyRecord(sub, platform string, a app, artifact, device string, now time.Time) (buildhistory.Record, error) {
	abs, err := filepath.Abs(artifact)
	if err != nil {
		return buildhistory.Record{}, err
	}
	rec := buildhistory.Record{
		Time: now.UTC(), Command: sub, Platform: platform, Profile: a.Profile,
		ID: a.ID, Name: a.Name, Version: a.Version, Build: a.VersionCode,
		Artifact: abs, Device: device,
	}
	if rec.Profile == "" {
		rec.Profile = "debug"
	}
	if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() {
		if rec.SHA256, err = sharecmd.FileSHA256(abs); err != nil {
			return buildhistory.Record{}, err
		}
		rec.Bytes = info.Size()
	}
	if platform == "ios-device" {
		rec.App = filepath.Join(filepath.Dir(abs), a.Exe+".app")
		rec.Signing = embeddedSigning(rec.App)
	}
	if path := rec.Installable(); path != "" {
		rec.Stamp, _ = buildhistory.Stamp(path)
	}
	return rec, nil
}

// embeddedSigning reads the provisioning profile signed into an iOS app:
// its team, name, kind, expiry and device list. It returns nil when the
// profile cannot be read; the history entry then has no signing details.
func embeddedSigning(app string) *buildhistory.Signing {
	out, err := exec.Command("security", "cms", "-D", "-i", filepath.Join(app, "embedded.mobileprovision")).Output()
	if err != nil {
		return nil
	}
	return signingFromProfile(out)
}

func signingFromProfile(content []byte) *buildhistory.Signing {
	p, err := provision.ParseProvisioningProfile(content)
	if err != nil {
		return nil
	}
	s := &buildhistory.Signing{ProfileName: p.Name, ProfileUUID: p.UUID, ProfileKind: p.Kind(), Expiry: p.Expiry.UTC(), Devices: p.Devices}
	if len(p.TeamIDs) > 0 {
		s.Team = p.TeamIDs[0]
	}
	return s
}
