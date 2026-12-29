package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
)

type iosBuildMetadata struct {
	Compiler, PlatformBuild, PlatformVersion, SDKBuild, SDKName, Xcode, XcodeBuild, MachineOSBuild string
}

const iosDTCompiler = "com.apple.compilers.llvm.clang.1_0"

func parseXcodeVersion(output string) (dtXcode, dtXcodeBuild string, err error) {
	var verLine, buildLine string
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "Xcode "); ok {
			verLine = strings.TrimSpace(rest)
		} else if rest, ok := strings.CutPrefix(line, "Build version "); ok {
			buildLine = strings.TrimSpace(rest)
		}
	}
	if verLine == "" || buildLine == "" {
		return "", "", fmt.Errorf("unexpected xcodebuild -version output: %q", strings.TrimSpace(output))
	}
	parts := strings.Split(verLine, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return "", "", fmt.Errorf("unexpected Xcode version %q", verLine)
	}
	var nums [3]int
	for i, spec := range []struct {
		label  string
		lo, hi int
	}{{"major", 1, 99}, {"minor", 0, 9}, {"patch", 0, 9}} {
		if i >= len(parts) {
			break
		}
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < spec.lo || n > spec.hi {
			return "", "", fmt.Errorf("unexpected Xcode %s version %q", spec.label, verLine)
		}
		nums[i] = n
	}
	return fmt.Sprintf("%02d%d%d", nums[0], nums[1], nums[2]), buildLine, nil
}

func resolveIOSBuildMetadata(r *runner, sdk string) (iosBuildMetadata, error) {
	var xcodeOut, sdkVer, sdkBuild, platVer, osBuild string
	for _, probe := range []struct {
		dst                    *string
		desc, placeholder, cmd string
		args                   []string
	}{
		{&xcodeOut, "read Xcode version for Info.plist metadata", "Xcode 16.0\nBuild version 16A000", "xcodebuild", []string{"-version"}},
		{&sdkVer, "read iOS SDK version", "<sdk-version>", "xcrun", []string{"--sdk", sdk, "--show-sdk-version"}},
		{&sdkBuild, "read iOS SDK build version", "<sdk-build>", "xcrun", []string{"--sdk", sdk, "--show-sdk-build-version"}},
		{&platVer, "read iOS platform version", "<platform-version>", "xcrun", []string{"--sdk", sdk, "--show-sdk-platform-version"}},
		{&osBuild, "read macOS build version", "<os-build>", "sw_vers", []string{"-buildVersion"}},
	} {
		out, err := r.output(probe.desc, probe.placeholder, probe.cmd, probe.args...)
		if err != nil {
			return iosBuildMetadata{}, err
		}
		*probe.dst = strings.TrimSpace(out)
	}
	if r.dryRun {
		return iosBuildMetadata{
			Compiler: iosDTCompiler, PlatformBuild: "<sdk-build>", PlatformVersion: "<platform-version>",
			SDKBuild: "<sdk-build>", SDKName: sdk + "<sdk-version>", Xcode: "<xcode>", XcodeBuild: "<xcode-build>", MachineOSBuild: "<os-build>",
		}, nil
	}
	dtXcode, dtXcodeBuild, err := parseXcodeVersion(xcodeOut)
	if err != nil {
		return iosBuildMetadata{}, err
	}
	if sdkVer == "" || sdkBuild == "" || platVer == "" {
		return iosBuildMetadata{}, errors.New("xcrun returned empty iOS SDK version metadata")
	}
	return iosBuildMetadata{
		Compiler: iosDTCompiler, PlatformBuild: sdkBuild, PlatformVersion: platVer,
		SDKBuild: sdkBuild, SDKName: sdk + sdkVer, Xcode: dtXcode, XcodeBuild: dtXcodeBuild, MachineOSBuild: osBuild,
	}, nil
}

func checkIOSIcon(path string) (string, error) {
	resolved, f, err := openIconFile(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return "", fmt.Errorf("--icon %s: not a PNG: %v", path, err)
	}
	if b := img.Bounds(); b.Dx() != b.Dy() || b.Dx() < 1024 {
		return "", fmt.Errorf("--icon %s is %dx%d; iOS requires a square PNG at least 1024x1024 pixels", path, b.Dx(), b.Dy())
	}
	if !imageIsOpaque(img) {
		return "", fmt.Errorf("--icon %s has transparent pixels; iOS App Store icons must be fully opaque", path)
	}
	return resolved, nil
}

func imageIsOpaque(img image.Image) bool {
	if op, ok := img.(interface{ Opaque() bool }); ok && op.Opaque() {
		return true
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

func writeOpaque1024PNG(srcPath, dstPath string) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	img, err := png.Decode(f)
	f.Close()
	if err != nil {
		return err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w != h || w < 1024 {
		return fmt.Errorf("icon %s is %dx%d; want square >= 1024x1024", srcPath, w, h)
	}
	const target = 1024
	dst := image.NewRGBA(image.Rect(0, 0, target, target))
	for dy := 0; dy < target; dy++ {
		sy0, sy1 := dy*h/target, max((dy+1)*h/target, dy*h/target+1)
		for dx := 0; dx < target; dx++ {
			sx0, sx1 := dx*w/target, max((dx+1)*w/target, dx*w/target+1)
			var sr, sg, sb, count uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					r, g, bl, a := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					if a != 0xffff {
						return fmt.Errorf("icon %s has transparent pixels; iOS App Store icons must be fully opaque", srcPath)
					}
					sr, sg, sb, count = sr+uint64(r>>8), sg+uint64(g>>8), sb+uint64(bl>>8), count+1
				}
			}
			dst.SetRGBA(dx, dy, color.RGBA{R: uint8((sr + count/2) / count), G: uint8((sg + count/2) / count), B: uint8((sb + count/2) / count), A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return err
	}
	return writeSource(dstPath, buf.Bytes())
}

func addIOSIcon(r *runner, a app, work, appDir string, t iosTarget) error {
	if a.Icon == "" {
		return nil
	}
	xcassets := filepath.Join(work, "ios-assets", "Assets.xcassets")
	iconset := filepath.Join(xcassets, "AppIcon.appiconset")
	partialPlist := filepath.Join(work, "ios-assets", "actool-partial-info.plist")
	if err := r.do("prepare iOS AppIcon asset catalog", func() error {
		if err := os.RemoveAll(xcassets); err != nil {
			return err
		}
		if err := os.MkdirAll(iconset, 0o700); err != nil {
			return err
		}
		if err := projectfs.WriteOwnerOnly(filepath.Join(xcassets, "Contents.json"), []byte("{\"info\":{\"author\":\"xcode\",\"version\":1}}\n")); err != nil {
			return err
		}
		appIconJSON := []byte("{\n  \"images\": [\n    {\n      \"filename\": \"AppIcon-1024.png\",\n      \"idiom\": \"universal\",\n      \"platform\": \"ios\",\n      \"size\": \"1024x1024\"\n    }\n  ],\n  \"info\": {\n    \"author\": \"xcode\",\n    \"version\": 1\n  }\n}\n")
		if err := projectfs.WriteOwnerOnly(filepath.Join(iconset, "Contents.json"), appIconJSON); err != nil {
			return err
		}
		return writeOpaque1024PNG(a.Icon, filepath.Join(iconset, "AppIcon-1024.png"))
	}); err != nil {
		return err
	}
	if err := r.run("compile the iOS app icon asset catalog", "xcrun", "actool",
		xcassets, "--compile", appDir, "--platform", t.sdk, "--minimum-deployment-target", a.MinOS,
		"--app-icon", "AppIcon", "--output-partial-info-plist", partialPlist,
		"--target-device", "iphone", "--target-device", "ipad", "--output-format", "human-readable-text"); err != nil {
		return err
	}
	return r.do("merge actool icon entries into Info.plist", func() error {
		infoPath := filepath.Join(appDir, "Info.plist")
		base, err := os.ReadFile(infoPath)
		if err != nil {
			return err
		}
		partial, err := os.ReadFile(partialPlist)
		if err != nil {
			return err
		}
		merged, err := mergePlistDict(base, partial)
		if err != nil {
			return err
		}
		return projectfs.WriteOwnerOnly(infoPath, merged)
	})
}

func mergePlistDict(baseXML, partialXML []byte) ([]byte, error) {
	baseRoot, err := provision.PlistRoot(baseXML)
	if err != nil {
		return nil, fmt.Errorf("base Info.plist: %w", err)
	}
	partialRoot, err := provision.PlistRoot(partialXML)
	if err != nil {
		return nil, fmt.Errorf("partial Info.plist: %w", err)
	}
	if len(partialRoot.Children) == 0 {
		return baseXML, nil
	}
	for i := 0; i+1 < len(partialRoot.Children); i += 2 {
		if partialRoot.Children[i].XMLName.Local != "key" {
			return nil, errors.New("partial Info.plist has malformed dictionary")
		}
		if key := partialRoot.Children[i].Text; baseRoot.Field(key).XMLName.Local != "" {
			return nil, fmt.Errorf("partial Info.plist duplicates existing Info.plist key %q", key)
		}
	}
	openIdx, closeIdx := bytes.Index(partialXML, []byte("<dict>")), bytes.LastIndex(partialXML, []byte("</dict>"))
	if openIdx < 0 || closeIdx <= openIdx {
		return nil, errors.New("partial Info.plist lacks a <dict> block")
	}
	inner := bytes.TrimSpace(partialXML[openIdx+len("<dict>") : closeIdx])
	if len(inner) == 0 {
		return baseXML, nil
	}
	baseClose := bytes.LastIndex(baseXML, []byte("</dict>"))
	if baseClose < 0 {
		return nil, errors.New("base Info.plist lacks closing </dict>")
	}
	var out bytes.Buffer
	out.Write(baseXML[:baseClose])
	if baseClose > 0 && baseXML[baseClose-1] != '\n' {
		out.WriteByte('\n')
	}
	out.WriteByte('\t')
	out.Write(inner)
	out.WriteByte('\n')
	out.Write(baseXML[baseClose:])
	merged := out.Bytes()
	if _, err := provision.PlistRoot(merged); err != nil {
		return nil, fmt.Errorf("merged Info.plist invalid: %w", err)
	}
	return merged, nil
}

func checkIOSPrivacyManifest(path string) (string, error) {
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("--ios-privacy-manifest: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return "", errors.New("--ios-privacy-manifest must be a readable regular file under 1 MB")
	}
	content, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("--ios-privacy-manifest: %w", err)
	}
	if _, err := provision.PlistRoot(content); err != nil {
		return "", fmt.Errorf("--ios-privacy-manifest %s: %w", path, err)
	}
	return resolved, nil
}

func addIOSPrivacyManifest(r *runner, a app, bundleDir string) error {
	dst := filepath.Join(bundleDir, "PrivacyInfo.xcprivacy")
	if a.IOSPrivacyManifest != "" {
		return r.do("copy PrivacyInfo.xcprivacy into "+filepath.Base(bundleDir), func() error {
			content, err := os.ReadFile(a.IOSPrivacyManifest)
			if err != nil {
				return err
			}
			if _, err := provision.PlistRoot(content); err != nil {
				return fmt.Errorf("PrivacyInfo.xcprivacy: %w", err)
			}
			return projectfs.WriteOwnerOnly(dst, content)
		})
	}
	return r.do("write PrivacyInfo.xcprivacy into "+filepath.Base(bundleDir), func() error {
		return writeRendered("templates/ios/PrivacyInfo.xcprivacy.tmpl", dst, a)
	})
}

func verifyAppStoreBundle(appDir string, rep *report.ReleaseReport) error {
	record := func(name string, err error, detail string) error {
		if rep != nil {
			rep.Check(name, err, detail)
		}
		return err
	}
	readPlist := func(file string) (provision.ProvisioningNode, error) {
		b, err := os.ReadFile(filepath.Join(appDir, file))
		if err != nil {
			return provision.ProvisioningNode{}, err
		}
		return provision.PlistRoot(b)
	}
	info, err := os.Stat(filepath.Join(appDir, "Assets.car"))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		if err == nil {
			err = errors.New("Assets.car is empty or not a regular file")
		}
		return record("App Store asset catalog (Assets.car)", err, "")
	}
	_ = record("App Store asset catalog (Assets.car)", nil, fmt.Sprintf("%d bytes", info.Size()))

	privacyRoot, err := readPlist("PrivacyInfo.xcprivacy")
	if err != nil {
		return record("App Store privacy manifest (PrivacyInfo.xcprivacy)", err, "")
	}
	if privacyRoot.Field("NSPrivacyAccessedAPITypes").XMLName.Local != "array" {
		return record("App Store privacy manifest (PrivacyInfo.xcprivacy)", errors.New("PrivacyInfo.xcprivacy lacks NSPrivacyAccessedAPITypes array"), "")
	}
	_ = record("App Store privacy manifest (PrivacyInfo.xcprivacy)", nil, "valid plist")

	root, err := readPlist("Info.plist")
	if err != nil {
		return record("App Store Info.plist metadata", err, "")
	}
	var missing []string
	for _, key := range []string{"CFBundleIconName", "DTCompiler", "DTPlatformBuild", "DTPlatformName", "DTPlatformVersion", "DTSDKBuild", "DTSDKName", "DTXcode", "DTXcodeBuild"} {
		if strings.TrimSpace(root.Field(key).Text) == "" {
			missing = append(missing, key)
		}
	}
	if root.Field("CFBundleIcons").XMLName.Local != "dict" {
		missing = append(missing, "CFBundleIcons")
	}
	if enc := root.Field("ITSAppUsesNonExemptEncryption").XMLName.Local; enc != "true" && enc != "false" {
		missing = append(missing, "ITSAppUsesNonExemptEncryption")
	}
	if len(root.Field("UISupportedInterfaceOrientations~ipad").Strings()) < 4 {
		missing = append(missing, "UISupportedInterfaceOrientations~ipad")
	}
	if len(missing) > 0 {
		return record("App Store Info.plist metadata", fmt.Errorf("Info.plist missing required App Store keys: %s", strings.Join(missing, ", ")), "")
	}
	summary, _ := json.Marshal(map[string]string{
		"sdk":   strings.TrimSpace(root.Field("DTSDKName").Text),
		"xcode": strings.TrimSpace(root.Field("DTXcode").Text),
		"icon":  strings.TrimSpace(root.Field("CFBundleIconName").Text),
	})
	return record("App Store Info.plist metadata", nil, string(summary))
}
