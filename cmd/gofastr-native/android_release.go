package main

import (
	"archive/zip"
	"bufio"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/cmdflags"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
)

// The Android release path. Passwords never appear in an argument, the
// runner environment, a file or the output: every tool reads them from the
// owner's environment variables (apksigner env:NAME, keytool and jarsigner
// -storepass:env NAME).

// keystoreCert is the public half of the owner's release key.
type keystoreCert struct {
	sha256  string // lowercase hex of the DER certificate, as apksigner prints it
	subject string
	expires time.Time
}

func parseKeystoreListing(listing []byte, now time.Time) (keystoreCert, error) {
	if !strings.Contains(string(listing), "PrivateKeyEntry") {
		return keystoreCert{}, errors.New("the alias is not a private key entry (keytool -list shows no PrivateKeyEntry)")
	}
	for rest := listing; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return keystoreCert{}, errors.New("keytool -list printed no certificate for the alias")
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return keystoreCert{}, fmt.Errorf("read the signing certificate: %w", err)
		}
		if cert.Subject.CommonName == "Android Debug" {
			return keystoreCert{}, errors.New("the key is an Android debug key (CN=Android Debug); a release needs your own upload key")
		}
		if !now.Before(cert.NotAfter) {
			return keystoreCert{}, fmt.Errorf("the signing certificate expired on %s", cert.NotAfter.UTC().Format("2006-01-02"))
		}
		if now.Before(cert.NotBefore) {
			return keystoreCert{}, fmt.Errorf("the signing certificate is not valid until %s", cert.NotBefore.UTC().Format("2006-01-02"))
		}
		return keystoreCert{sha256: projectfs.BytesSHA256(cert.Raw), subject: cert.Subject.String(), expires: cert.NotAfter}, nil
	}
}

func preflightKeystore(r *runner, sdk androidSDK, s androidSigning, now time.Time) (keystoreCert, error) {
	listing, err := r.outputBytes("check the release key (keytool reads the password from $"+s.storePassEnv+")", nil,
		sdk.keytool, "-list", "-rfc", "-keystore", s.keystore, "-alias", s.alias, "-storepass:env", s.storePassEnv)
	if err != nil {
		return keystoreCert{}, fmt.Errorf("%w\n    (check --keystore, --key-alias and the password in $%s)", err, s.storePassEnv)
	}
	if r.dryRun {
		fmt.Fprintln(r.out, "    NOT CHECKED: signing secret presence, key alias and certificate (dry run)")
		return keystoreCert{}, nil
	}
	return parseKeystoreListing(listing, now)
}

type badging struct {
	pkg, versionCode, versionName, targetSDK string
	nativeCode                               []string
	debuggable                               bool
}

var (
	badgingAttr      = regexp.MustCompile(`(\w+)='([^']*)'`)
	signerDigestLine = regexp.MustCompile(`^(?:V[0-9.]+ )?Signer(?: #\d+| \([^)]*\))?:? certificate SHA-256 digest: *([0-9A-Fa-f]+)$`)
)

func parseBadging(text string) badging {
	var b badging
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "package:"):
			for _, m := range badgingAttr.FindAllStringSubmatch(line, -1) {
				switch m[1] {
				case "name":
					b.pkg = m[2]
				case "versionCode":
					b.versionCode = m[2]
				case "versionName":
					b.versionName = m[2]
				}
			}
		case strings.HasPrefix(line, "targetSdkVersion:"):
			b.targetSDK = strings.Trim(strings.TrimPrefix(line, "targetSdkVersion:"), "'")
		case strings.HasPrefix(line, "native-code:"):
			for _, field := range strings.Fields(strings.TrimPrefix(line, "native-code:")) {
				b.nativeCode = append(b.nativeCode, strings.Trim(field, "'"))
			}
		case strings.HasPrefix(line, "application-debuggable"):
			b.debuggable = true
		}
	}
	return b
}

func checkBadging(b badging, a app) error {
	var problems []string
	for _, c := range []cmdflags.CheckRule{
		{Bad: b.pkg != a.ID, Msg: fmt.Sprintf("package %q, want %q", b.pkg, a.ID)},
		{Bad: b.versionCode != strconv.Itoa(a.VersionCode), Msg: fmt.Sprintf("versionCode %q, want %d", b.versionCode, a.VersionCode)},
		{Bad: b.versionName != a.Version, Msg: fmt.Sprintf("versionName %q, want %q", b.versionName, a.Version)},
		{Bad: !sameSet(b.nativeCode, a.ABIs), Msg: fmt.Sprintf("native-code %v, want %v", b.nativeCode, a.ABIs)},
		{Bad: b.debuggable, Msg: "the APK is debuggable"},
	} {
		if c.Bad {
			problems = append(problems, c.Msg)
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func parseSignerDigests(text string) []string {
	var digests []string
	for _, line := range strings.Split(text, "\n") {
		if m := signerDigestLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			if d := strings.ToLower(m[1]); !slices.Contains(digests, d) {
				digests = append(digests, d)
			}
		}
	}
	return digests
}

func sameSet(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	g, w := slices.Clone(got), slices.Clone(want)
	sort.Strings(g)
	sort.Strings(w)
	return slices.Equal(g, w)
}

func checkAARABIs(jniDir string, abis []string) error {
	entries, err := os.ReadDir(jniDir)
	if err != nil {
		return err
	}
	var got []string
	for _, e := range entries {
		if e.IsDir() {
			got = append(got, e.Name())
		}
	}
	if !sameSet(got, abis) {
		return fmt.Errorf("gomobile wrote native libraries for %v, want %v", got, abis)
	}
	return nil
}

func buildToolsMajor(sdk androidSDK) int {
	major, _, _ := strings.Cut(filepath.Base(sdk.buildTools), ".")
	n, _ := strconv.Atoi(major)
	return n
}

type androidReleaseInputs struct {
	work, manifest, dexFile, jniDir string
	resourceArgs                    []string
}

func aapt2LinkArgs(sdk androidSDK, a app, manifest, output string, resourceArgs []string, proto bool) []string {
	args := []string{"link"}
	if proto {
		args = append(args, "--proto-format")
	}
	args = append(args, "-o", output, "--manifest", manifest, "-I", sdk.androidJar,
		"--min-sdk-version", strconv.Itoa(a.MinSDK), "--target-sdk-version", strconv.Itoa(a.TargetSDK),
		"--version-code", strconv.Itoa(a.VersionCode), "--version-name", a.Version)
	return append(args, resourceArgs...)
}

func (o releaseOptions) androidPlatform() string {
	if o.phone {
		return "android-device"
	}
	return "android-emu"
}

func releaseAndroid(r *runner, sdk androidSDK, a app, o releaseOptions, out string, in androidReleaseInputs, cert keystoreCert) (string, error) {
	rep := newReleaseReport(a, o.androidPlatform())
	rep.Android = &report.ReportAndroid{SignerCertificateSHA256: cert.sha256, MinSDK: a.MinSDK, TargetSDK: a.TargetSDK}
	rep.Check("release key is not the debug key and has not expired", nil, "expires "+cert.expires.UTC().Format("2006-01-02"))
	var primary string
	if o.apk {
		apk, err := releaseAndroidAPK(r, sdk, a, o, out, in, cert, rep)
		if err != nil {
			return "", err
		}
		primary = apk
	}
	if o.aab {
		aab, err := releaseAndroidAAB(r, sdk, a, o, out, in, rep)
		if err != nil {
			return "", err
		}
		if primary == "" {
			primary = aab
		}
	}
	rep.NotRun("ARM64 hardware launch", "install the APK on an owner test phone")
	if o.aab {
		rep.NotRun("Play Console internal-track upload and pre-launch review", "owner uploads manually; gofastr-native never uploads")
	}
	if err := r.do("write "+report.ReportName, func() error {
		rep.PrintChecks(r.out)
		return rep.Write(out, time.Now())
	}); err != nil {
		return "", err
	}
	return primary, nil
}

func moveVerifiedArtifact(r *runner, label, src, dst string, rep *report.ReleaseReport) (string, error) {
	if err := r.do("move the verified "+label+" to "+dst, func() error {
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		return rep.AddArtifact(dst)
	}); err != nil {
		return "", err
	}
	return dst, nil
}

func releaseAndroidAPK(r *runner, sdk androidSDK, a app, o releaseOptions, out string, in androidReleaseInputs, cert keystoreCert, rep *report.ReleaseReport) (string, error) {
	dir := filepath.Join(in.work, "android")
	base, unsigned, aligned, signed := filepath.Join(dir, "base.apk"), filepath.Join(dir, "unsigned.apk"), filepath.Join(dir, "aligned.apk"), filepath.Join(dir, "signed.apk")
	if err := r.run("link the manifest into a base APK", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, in.manifest, base, in.resourceArgs, false)...); err != nil {
		return "", err
	}
	if err := r.do("add classes.dex and the native libraries", func() error {
		return addToAPK(base, unsigned, in.dexFile, in.jniDir)
	}); err != nil {
		return "", err
	}
	pageAlign := buildToolsMajor(sdk) >= 35 || r.dryRun
	alignArgs := []string{"-p", "-f", "4", unsigned, aligned}
	if pageAlign {
		alignArgs = []string{"-P", "16", "-f", "4", unsigned, aligned}
	}
	if err := r.run("align the APK", sdk.tool("zipalign"), alignArgs...); err != nil {
		return "", err
	}
	s := o.android
	if err := r.do("clear the previous signed APK", func() error { return removeIfExists(signed) }); err != nil {
		return "", err
	}
	if err := r.run("sign the APK with the release key", sdk.tool("apksigner"), "sign",
		"--ks", s.keystore, "--ks-key-alias", s.alias, "--ks-pass", "env:"+s.storePassEnv, "--key-pass", "env:"+s.keyPassEnv,
		"--out", signed, aligned); err != nil {
		return "", err
	}
	if pageAlign {
		if err := r.run("check zip and 16 KiB page alignment", sdk.tool("zipalign"), "-c", "-P", "16", "-v", "4", signed); err != nil {
			return "", err
		}
		rep.Check("zipalign -c -P 16 4", nil, "")
	} else {
		rep.NotRun("zipalign -c -P 16 4", "build-tools "+filepath.Base(sdk.buildTools)+" predates -P; install build-tools 35 or newer")
	}
	verify, err := r.output("verify the APK signature", "", sdk.tool("apksigner"), "verify", "--print-certs", "-Werr", signed)
	if err != nil {
		return "", err
	}
	if !r.dryRun {
		if digests := parseSignerDigests(verify); len(digests) != 1 || digests[0] != cert.sha256 {
			return "", fmt.Errorf("apksigner reports signer digests %v, want the release key %s; apksigner printed:\n%s", digests, cert.sha256, verify)
		}
	}
	rep.Check("apksigner verify --print-certs -Werr; signer is the release key", nil, "")
	dump, err := r.output("read the APK's package, version, ABIs and debuggable flag", "", sdk.tool("aapt2"), "dump", "badging", signed)
	if err != nil {
		return "", err
	}
	if !r.dryRun {
		b := parseBadging(dump)
		if err := checkBadging(b, a); err != nil {
			return "", fmt.Errorf("aapt2 dump badging: %w", err)
		}
		if b.targetSDK != "" {
			rep.Android.TargetSDK, _ = strconv.Atoi(b.targetSDK)
		}
	}
	rep.Check("aapt2 badging: package, versionCode, versionName, native-code, not debuggable", nil, strings.Join(a.ABIs, ","))
	return moveVerifiedArtifact(r, "APK", signed, filepath.Join(out, a.Exe+".apk"), rep)
}

func releaseAndroidAAB(r *runner, sdk androidSDK, a app, o releaseOptions, out string, in androidReleaseInputs, rep *report.ReleaseReport) (string, error) {
	dir := filepath.Join(in.work, "android")
	java, jarsigner := jdkTool("java"), jdkTool("jarsigner")
	if java == "" || jarsigner == "" {
		if !r.dryRun {
			return "", errors.New("a JDK with java and jarsigner is required to build and sign an app bundle")
		}
		java, jarsigner = "java", "jarsigner"
	}
	proto, module, config := filepath.Join(dir, "proto.apk"), filepath.Join(dir, "base.zip"), filepath.Join(dir, "BundleConfig.json")
	if err := r.run("link the manifest and resources in protobuf format", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, in.manifest, proto, in.resourceArgs, true)...); err != nil {
		return "", err
	}
	if err := r.do("assemble the base bundle module", func() error {
		return buildBundleModule(proto, in.dexFile, in.jniDir, a.ABIs, module)
	}); err != nil {
		return "", err
	}
	if err := r.do("write BundleConfig.json (uncompressed, 16 KiB-aligned native libraries)", func() error {
		return projectfs.WriteOwnerOnly(config, []byte(bundleConfigJSON))
	}); err != nil {
		return "", err
	}
	unsigned, signed := filepath.Join(dir, "unsigned.aab"), filepath.Join(dir, "signed.aab")
	if err := r.do("clear the previous bundle", func() error {
		return errors.Join(removeIfExists(unsigned), removeIfExists(signed))
	}); err != nil {
		return "", err
	}
	bt := []string{"-jar", o.bundletool}
	if err := r.run("build the app bundle with the owner-supplied bundletool", java,
		append(bt, "build-bundle", "--modules="+module, "--config="+config, "--output="+unsigned)...); err != nil {
		return "", err
	}
	s := o.android
	if err := r.run("sign the bundle with the release key", jarsigner,
		"-keystore", s.keystore, "-storepass:env", s.storePassEnv, "-keypass:env", s.keyPassEnv,
		"-signedjar", signed, unsigned, s.alias); err != nil {
		return "", err
	}
	verified, err := r.output("verify the bundle's JAR signature", "", jarsigner, "-verify", signed)
	if err != nil {
		return "", err
	}
	if !r.dryRun && !strings.Contains(verified, "jar verified.") {
		return "", fmt.Errorf("jarsigner -verify did not report \"jar verified.\":\n%s", verified)
	}
	rep.Check("jarsigner -verify", nil, "")
	if err := r.run("validate the bundle", java, append(bt, "validate", "--bundle="+signed)...); err != nil {
		return "", err
	}
	rep.Check("bundletool validate", nil, "")
	dumped, err := r.output("read the bundle config", "", java, append(bt, "dump", "config", "--bundle="+signed)...)
	if err != nil {
		return "", err
	}
	if !r.dryRun && !strings.Contains(dumped, "PAGE_ALIGNMENT_16K") {
		return "", errors.New("bundletool dump config shows no PAGE_ALIGNMENT_16K: this bundletool ignored the 16 KiB native-library alignment")
	}
	rep.Check("bundle config keeps PAGE_ALIGNMENT_16K", nil, "")
	return moveVerifiedArtifact(r, "bundle", signed, filepath.Join(out, a.Exe+".aab"), rep)
}

const bundleConfigJSON = `{"optimizations":{"uncompressNativeLibraries":{"enabled":true,"alignment":"PAGE_ALIGNMENT_16K"}}}` + "\n"

func localBundleAPK(r *runner, o releaseOptions, aab string) (string, error) {
	java := cmdflags.FirstNonEmpty(jdkTool("java"), "java")
	dir := filepath.Join(filepath.Dir(aab), "work", "android")
	apks, apk := filepath.Join(dir, "universal.apks"), filepath.Join(dir, "universal.apk")
	if err := r.do("clear the previous universal APK set", func() error { return removeIfExists(apks) }); err != nil {
		return "", err
	}
	if err := r.run("build a universal APK from the bundle (local testing only; bundletool's debug signing)", java,
		"-jar", o.bundletool, "build-apks", "--bundle="+aab, "--output="+apks, "--mode=universal"); err != nil {
		return "", err
	}
	if err := r.do("extract universal.apk", func() error { return extractZipEntry(apks, "universal.apk", apk) }); err != nil {
		return "", err
	}
	return apk, nil
}

func extractZipEntry(archive, name, dst string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		w, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, io.LimitReader(rc, 1<<30)); err != nil {
			w.Close()
			return err
		}
		return w.Close()
	}
	return fmt.Errorf("%s has no %s", archive, name)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func runAndroidProfile(r *runner, a app, artifact string, opts runOpts, o releaseOptions) error {
	if strings.HasSuffix(artifact, ".aab") {
		apk, err := localBundleAPK(r, o, artifact)
		if err != nil {
			return err
		}
		artifact = apk
	}
	return runAndroid(r, a, artifact, opts)
}
