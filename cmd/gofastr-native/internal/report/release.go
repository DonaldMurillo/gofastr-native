package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

const (
	ProfileDebug   = "debug"
	ProfileRelease = "release"
	MaxBuildNumber = 2100000000
	ReportName     = "release-report.json"
	BundletoolEnv  = "GOFASTR_BUNDLETOOL"
)

func NormalizePlatform(p string) string {
	if p == "android" || p == "android-device" {
		return "android-emu"
	}
	return p
}

type reportCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // PASS, FAIL, NOT RUN
	Detail string `json:"detail,omitempty"`
}

type ReportArtifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type ReportAndroid struct {
	SignerCertificateSHA256 string `json:"signerCertificateSha256"`
	MinSDK                  int    `json:"minSdk"`
	TargetSDK               int    `json:"targetSdk"`
}

type ReportIOSProfile struct {
	Bundle string `json:"bundle"`
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Expiry string `json:"expiry"`
}

type ReportIOS struct {
	TeamID          string                    `json:"teamId"`
	CertificateSHA1 string                    `json:"certificateSha1"`
	MinimumOS       string                    `json:"minimumOs"`
	Profiles        []ReportIOSProfile        `json:"profiles"`
	Entitlements    map[string]map[string]any `json:"entitlements"`
}

type ReleaseReport struct {
	Schema       int              `json:"schema"`
	GeneratedAt  string           `json:"generatedAt"`
	Platform     string           `json:"platform"`
	Profile      string           `json:"profile"`
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Version      string           `json:"version"`
	BuildNumber  int              `json:"buildNumber"`
	Renderer     string           `json:"renderer"`
	HostTemplate bool             `json:"callerHostTemplate,omitempty"`
	ABIs         []string         `json:"abis,omitempty"`
	Features     []string         `json:"features"`
	Artifacts    []ReportArtifact `json:"artifacts"`
	Android      *ReportAndroid   `json:"android,omitempty"`
	IOS          *ReportIOS       `json:"ios,omitempty"`
	Checks       []reportCheck    `json:"checks"`
}

func (rep *ReleaseReport) Check(name string, err error, detail string) {
	c := reportCheck{Name: name, Status: "PASS", Detail: detail}
	if err != nil {
		c.Status, c.Detail = "FAIL", err.Error()
	}
	rep.Checks = append(rep.Checks, c)
}

func (rep *ReleaseReport) NotRun(name, why string) {
	rep.Checks = append(rep.Checks, reportCheck{Name: name, Status: "NOT RUN", Detail: why})
}

func (rep *ReleaseReport) AddArtifact(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	rep.Artifacts = append(rep.Artifacts, ReportArtifact{Name: filepath.Base(path), SHA256: hex.EncodeToString(h.Sum(nil)), Bytes: n})
	return nil
}

func (rep *ReleaseReport) Write(dir string, now time.Time) error {
	rep.GeneratedAt = now.UTC().Format(time.RFC3339)
	for _, c := range rep.Checks {
		if c.Status == "FAIL" {
			return fmt.Errorf("release check %q failed: %s", c.Name, c.Detail)
		}
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return projectfs.WriteOwnerOnly(filepath.Join(dir, ReportName), append(b, '\n'))
}

func (rep *ReleaseReport) PrintChecks(w io.Writer) {
	fmt.Fprintln(w, "\nRelease checks:")
	for _, c := range rep.Checks {
		if c.Detail != "" {
			fmt.Fprintf(w, "  %s: %s (%s)\n", c.Status, c.Name, c.Detail)
		} else {
			fmt.Fprintf(w, "  %s: %s\n", c.Status, c.Name)
		}
	}
}
