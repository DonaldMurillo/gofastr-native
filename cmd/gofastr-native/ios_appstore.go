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
)

// iosBuildMetadata holds the Xcode and SDK version keys Apple requires in
// Info.plist for App Store and TestFlight uploads.
type iosBuildMetadata struct {
	Compiler        string // DTCompiler
	PlatformBuild   string // DTPlatformBuild
	PlatformVersion string // DTPlatformVersion
	SDKBuild        string // DTSDKBuild
	SDKName         string // DTSDKName
	Xcode           string // DTXcode
	XcodeBuild      string // DTXcodeBuild
	MachineOSBuild  string // BuildMachineOSBuild
}

const iosDTCompiler = "com.apple.compilers.llvm.clang.1_0"

// parseXcodeVersion extracts DTXcode (4-digit version, e.g. "2720" for 27.2)
// and DTXcodeBuild (e.g. "27B52") from `xcodebuild -version` output.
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
	major, err := strconv.Atoi(parts[0])
	if err != nil || major < 1 || major > 99 {
		return "", "", fmt.Errorf("unexpected Xcode major version %q", verLine)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 || minor > 9 {
		return "", "", fmt.Errorf("unexpected Xcode minor version %q", verLine)
	}
	patch := 0
	if len(parts) == 3 {
		patch, err = strconv.Atoi(parts[2])
		if err != nil || patch < 0 || patch > 9 {
			return "", "", fmt.Errorf("unexpected Xcode patch version %q", verLine)
		}
	}
	return fmt.Sprintf("%02d%d%d", major, minor, patch), buildLine, nil
}

// resolveIOSBuildMetadata reads the local Xcode, SDK, and macOS build versions
// for Info.plist DT* metadata. In a dry run it records the read-only probes
// and returns placeholder strings.
func resolveIOSBuildMetadata(r *runner, sdk string) (iosBuildMetadata, error) {
	xcodeOut, err := r.output("read Xcode version for Info.plist metadata", "Xcode 16.0\nBuild version 16A000", "xcodebuild", "-version")
	if err != nil {
		return iosBuildMetadata{}, err
	}
	sdkVer, err := r.output("read iOS SDK version", "<sdk-version>", "xcrun", "--sdk", sdk, "--show-sdk-version")
	if err != nil {
		return iosBuildMetadata{}, err
	}
	sdkBuild, err := r.output("read iOS SDK build version", "<sdk-build>", "xcrun", "--sdk", sdk, "--show-sdk-build-version")
	if err != nil {
		return iosBuildMetadata{}, err
	}
	platVer, err := r.output("read iOS platform version", "<platform-version>", "xcrun", "--sdk", sdk, "--show-sdk-platform-version")
	if err != nil {
		return iosBuildMetadata{}, err
	}
	osBuild, err := r.output("read macOS build version", "<os-build>", "sw_vers", "-buildVersion")
	if err != nil {
		return iosBuildMetadata{}, err
	}
	if r.dryRun {
		return iosBuildMetadata{
			Compiler:        iosDTCompiler,
			PlatformBuild:   "<sdk-build>",
			PlatformVersion: "<platform-version>",
			SDKBuild:        "<sdk-build>",
			SDKName:         sdk + "<sdk-version>",
			Xcode:           "<xcode>",
			XcodeBuild:      "<xcode-build>",
			MachineOSBuild:  "<os-build>",
		}, nil
	}
	dtXcode, dtXcodeBuild, err := parseXcodeVersion(xcodeOut)
	if err != nil {
		return iosBuildMetadata{}, err
	}
	sdkVer = strings.TrimSpace(sdkVer)
	sdkBuild = strings.TrimSpace(sdkBuild)
	platVer = strings.TrimSpace(platVer)
	osBuild = strings.TrimSpace(osBuild)
	if sdkVer == "" || sdkBuild == "" || platVer == "" {
		return iosBuildMetadata{}, errors.New("xcrun returned empty iOS SDK version metadata")
	}
	return iosBuildMetadata{
		Compiler:        iosDTCompiler,
		PlatformBuild:   sdkBuild,
		PlatformVersion: platVer,
		SDKBuild:        sdkBuild,
		SDKName:         sdk + sdkVer,
		Xcode:           dtXcode,
		XcodeBuild:      dtXcodeBuild,
		MachineOSBuild:  osBuild,
	}, nil
}

// checkIOSIcon verifies that path is a square, fully opaque PNG at least
// 1024x1024 pixels wide (App Store Connect rejects icons with transparency or
// smaller marketing sizes) and returns its absolute path.
func checkIOSIcon(path string) (string, error) {
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", fmt.Errorf("--icon: %w", err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return "", fmt.Errorf("--icon must be a regular file under 16 MB")
	}
	img, err := png.Decode(f)
	if err != nil {
		return "", fmt.Errorf("--icon %s: not a PNG: %v", path, err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w != h || w < 1024 {
		return "", fmt.Errorf("--icon %s is %dx%d; iOS requires a square PNG at least 1024x1024 pixels", path, w, h)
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
			_, _, _, a := img.At(x, y).RGBA()
			if a != 0xffff {
				return false
			}
		}
	}
	return true
}

// writeOpaque1024PNG reads an opaque square PNG >= 1024x1024 and writes a
// 1024x1024 24-bit RGB PNG (no alpha channel) suitable for AppIcon.appiconset.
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
	if w == target {
		for y := 0; y < target; y++ {
			for x := 0; x < target; x++ {
				r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				if a != 0xffff {
					return fmt.Errorf("icon %s has transparent pixels; iOS App Store icons must be fully opaque", srcPath)
				}
				dst.SetRGBA(x, y, color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(bl >> 8), A: 0xff})
			}
		}
	} else {
		// Area-average downsample for icons larger than 1024x1024.
		for dy := 0; dy < target; dy++ {
			sy0 := dy * h / target
			sy1 := (dy + 1) * h / target
			if sy1 <= sy0 {
				sy1 = sy0 + 1
			}
			for dx := 0; dx < target; dx++ {
				sx0 := dx * w / target
				sx1 := (dx + 1) * w / target
				if sx1 <= sx0 {
					sx1 = sx0 + 1
				}
				var sr, sg, sb, count uint64
				for sy := sy0; sy < sy1; sy++ {
					for sx := sx0; sx < sx1; sx++ {
						r, g, bl, a := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
						if a != 0xffff {
							return fmt.Errorf("icon %s has transparent pixels; iOS App Store icons must be fully opaque", srcPath)
						}
						sr += uint64(r >> 8)
						sg += uint64(g >> 8)
						sb += uint64(bl >> 8)
						count++
					}
				}
				dst.SetRGBA(dx, dy, color.RGBA{
					R: uint8((sr + count/2) / count),
					G: uint8((sg + count/2) / count),
					B: uint8((sb + count/2) / count),
					A: 0xff,
				})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	return writeOwnerOnly(dstPath, buf.Bytes())
}

// addIOSIcon builds Assets.car and legacy icon PNGs with xcrun actool from
// a.Icon and merges actool's partial Info.plist into appDir/Info.plist.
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
		rootJSON := []byte("{\"info\":{\"author\":\"xcode\",\"version\":1}}\n")
		if err := writeOwnerOnly(filepath.Join(xcassets, "Contents.json"), rootJSON); err != nil {
			return err
		}
		appIconJSON := []byte(`{
  "images": [
    {
      "filename": "AppIcon-1024.png",
      "idiom": "universal",
      "platform": "ios",
      "size": "1024x1024"
    }
  ],
  "info": {
    "author": "xcode",
    "version": 1
  }
}
`)
		if err := writeOwnerOnly(filepath.Join(iconset, "Contents.json"), appIconJSON); err != nil {
			return err
		}
		return writeOpaque1024PNG(a.Icon, filepath.Join(iconset, "AppIcon-1024.png"))
	}); err != nil {
		return err
	}
	if err := r.run("compile the iOS app icon asset catalog", "xcrun", "actool",
		xcassets,
		"--compile", appDir,
		"--platform", t.sdk,
		"--minimum-deployment-target", a.MinOS,
		"--app-icon", "AppIcon",
		"--output-partial-info-plist", partialPlist,
		"--target-device", "iphone",
		"--target-device", "ipad",
		"--output-format", "human-readable-text",
	); err != nil {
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
		return writeOwnerOnly(infoPath, merged)
	})
}

// mergePlistDict appends top-level entries from partialXML's <dict> into
// baseXML's top-level <dict>, skipping any key already present in baseXML.
func mergePlistDict(baseXML, partialXML []byte) ([]byte, error) {
	baseRoot, err := plistRoot(baseXML)
	if err != nil {
		return nil, fmt.Errorf("base Info.plist: %w", err)
	}
	partialRoot, err := plistRoot(partialXML)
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
		key := partialRoot.Children[i].Text
		if baseRoot.field(key).XMLName.Local != "" {
			return nil, fmt.Errorf("partial Info.plist duplicates existing Info.plist key %q", key)
		}
	}
	openIdx := bytes.Index(partialXML, []byte("<dict>"))
	closeIdx := bytes.LastIndex(partialXML, []byte("</dict>"))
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
	if _, err := plistRoot(merged); err != nil {
		return nil, fmt.Errorf("merged Info.plist invalid: %w", err)
	}
	return merged, nil
}

// checkIOSPrivacyManifest verifies that path is a readable XML plist
// dictionary under 1 MB and returns its absolute path.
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
	if _, err := plistRoot(content); err != nil {
		return "", fmt.Errorf("--ios-privacy-manifest %s: %w", path, err)
	}
	return resolved, nil
}

// addIOSPrivacyManifest writes PrivacyInfo.xcprivacy into bundleDir, either
// copying the caller's --ios-privacy-manifest or rendering the default runtime
// manifest declaring UserDefaults, FileTimestamp, and SystemBootTime reasons.
func addIOSPrivacyManifest(r *runner, a app, bundleDir string) error {
	dst := filepath.Join(bundleDir, "PrivacyInfo.xcprivacy")
	if a.IOSPrivacyManifest != "" {
		return r.do("copy PrivacyInfo.xcprivacy into "+filepath.Base(bundleDir), func() error {
			content, err := os.ReadFile(a.IOSPrivacyManifest)
			if err != nil {
				return err
			}
			if _, err := plistRoot(content); err != nil {
				return fmt.Errorf("PrivacyInfo.xcprivacy: %w", err)
			}
			return writeOwnerOnly(dst, content)
		})
	}
	return r.do("write PrivacyInfo.xcprivacy into "+filepath.Base(bundleDir), func() error {
		return writeRendered("templates/ios/PrivacyInfo.xcprivacy.tmpl", dst, a)
	})
}

// verifyAppStoreBundle checks the App Store packaging requirements on the
// assembled .app bundle: compiled Assets.car, PrivacyInfo.xcprivacy, icon
// entries, DT* Xcode/SDK metadata, export-compliance flag, and iPad
// multitasking orientations.
func verifyAppStoreBundle(appDir string, rep *releaseReport) error {
	record := func(name string, err error, detail string) error {
		if rep != nil {
			rep.check(name, err, detail)
		}
		return err
	}
	assetsPath := filepath.Join(appDir, "Assets.car")
	info, err := os.Stat(assetsPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		if err == nil {
			err = errors.New("Assets.car is empty or not a regular file")
		}
		return record("App Store asset catalog (Assets.car)", err, "")
	}
	_ = record("App Store asset catalog (Assets.car)", nil, fmt.Sprintf("%d bytes", info.Size()))

	privacyPath := filepath.Join(appDir, "PrivacyInfo.xcprivacy")
	privacyBytes, err := os.ReadFile(privacyPath)
	if err != nil {
		return record("App Store privacy manifest (PrivacyInfo.xcprivacy)", err, "")
	}
	privacyRoot, err := plistRoot(privacyBytes)
	if err != nil {
		return record("App Store privacy manifest (PrivacyInfo.xcprivacy)", err, "")
	}
	if privacyRoot.field("NSPrivacyAccessedAPITypes").XMLName.Local != "array" {
		return record("App Store privacy manifest (PrivacyInfo.xcprivacy)", errors.New("PrivacyInfo.xcprivacy lacks NSPrivacyAccessedAPITypes array"), "")
	}
	_ = record("App Store privacy manifest (PrivacyInfo.xcprivacy)", nil, "valid plist")

	plistBytes, err := os.ReadFile(filepath.Join(appDir, "Info.plist"))
	if err != nil {
		return record("App Store Info.plist metadata", err, "")
	}
	root, err := plistRoot(plistBytes)
	if err != nil {
		return record("App Store Info.plist metadata", err, "")
	}
	var missing []string
	for _, key := range []string{
		"CFBundleIconName",
		"DTCompiler",
		"DTPlatformBuild",
		"DTPlatformName",
		"DTPlatformVersion",
		"DTSDKBuild",
		"DTSDKName",
		"DTXcode",
		"DTXcodeBuild",
	} {
		if strings.TrimSpace(root.field(key).Text) == "" {
			missing = append(missing, key)
		}
	}
	if root.field("CFBundleIcons").XMLName.Local != "dict" {
		missing = append(missing, "CFBundleIcons")
	}
	enc := root.field("ITSAppUsesNonExemptEncryption").XMLName.Local
	if enc != "true" && enc != "false" {
		missing = append(missing, "ITSAppUsesNonExemptEncryption")
	}
	ipadOrientations := root.field("UISupportedInterfaceOrientations~ipad").strings()
	if len(ipadOrientations) < 4 {
		missing = append(missing, "UISupportedInterfaceOrientations~ipad")
	}
	if len(missing) > 0 {
		return record("App Store Info.plist metadata", fmt.Errorf("Info.plist missing required App Store keys: %s", strings.Join(missing, ", ")), "")
	}
	summary, _ := json.Marshal(map[string]string{
		"sdk":   strings.TrimSpace(root.field("DTSDKName").Text),
		"xcode": strings.TrimSpace(root.field("DTXcode").Text),
		"icon":  strings.TrimSpace(root.field("CFBundleIconName").Text),
	})
	_ = record("App Store Info.plist metadata", nil, string(summary))
	return nil
}
