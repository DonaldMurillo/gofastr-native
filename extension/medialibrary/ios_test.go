package medialibrary

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestIOSMediaLibraryCompile(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires Xcode on macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	host, err := filepath.Glob(filepath.Join("..", "..", "render", "ios", "*.swift"))
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit renderer: %v", err)
	}
	args := []string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-module-name", "MediaLibraryChecks",
		"-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"), "-whole-module-optimization",
		"-emit-object", "-o", filepath.Join(dir, "checks.o")}
	args = append(args, host...)
	args = append(args, Definition().Manifest.IOS.Sources...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile media library with UIKit: %v\n%s", err, output)
	}
}

func TestIOSMediaLibraryPolicy(t *testing.T) {
	swift, err := exec.LookPath("swiftc")
	if err != nil || runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Swift policy checks require a macOS or Linux Swift toolchain")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "policy")
	if output, err := exec.Command(swift, "MediaLibraryPolicy.swift", filepath.Join("testdata", "main.swift"), "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift media policy: %v\n%s", err, output)
	}
	pick := Request{Operation: PickMedia, Kind: Mixed, MaxItems: MaxItems, MaxItemBytes: MaxItemBytes, MaxTotalBytes: MaxTotalBytes}
	args := []string{dir}
	for _, req := range []Request{
		pick, {Operation: AccessStatus, Kind: Mixed}, {Operation: ListAlbums, Kind: Video, MaxAlbums: MaxAlbums},
		{Operation: BrowseAlbum, Kind: Photo, AlbumID: validAlbumID, Limit: 1},
		{Operation: BrowseAlbum, Kind: Mixed, AlbumID: validAlbumID, Limit: MaxPageSize, Offset: MaxOffset},
		{Operation: ReadThumbnail, AssetID: validAssetID, MaxDimension: MaxThumbnailDimension, MaxBytes: MaxThumbnailBytes},
		{Operation: Release}, {Operation: Release, AssetID: validAssetID},
	} {
		op, err := Service(req)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, op.Payload)
	}
	output, err := exec.Command(binary, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run Swift media policy: %v\n%s", err, output)
	}
	op, _ := Service(pick)
	if err := Definition().AcceptService(*op, strings.TrimSpace(string(output))); err != nil {
		t.Fatalf("Swift picker result rejected: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "gofastr-medialibrary")); !os.IsNotExist(err) {
		t.Fatalf("snapshot directory survived cleanup: %v", err)
	}
}
