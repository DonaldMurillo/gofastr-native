package transfers_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidTransferPolicyJVM(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	compile := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"TransferPolicy.java",
		filepath.Join("testdata", "TransferPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile TransferPolicy and JVM test: %v\n%s", err, output)
	}
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.TransferPolicyTest")
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run TransferPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidTransfersCompileAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}

	work := t.TempDir()
	rendererDir := filepath.Join(work, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}

	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dst, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dst)
	}
	sources = append(sources, "GofastrTransfers.java", "TransferPolicy.java")

	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	args := append([]string{
		"--release", "11",
		"-encoding", "UTF-8",
		"-classpath", androidJar,
		"-d", classes,
	}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrTransfers + TransferPolicy against Android SDK: %v\n%s", err, output)
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(env); v != "" {
			roots = append(roots, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		var apis []int
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			n, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil {
				apis = append(apis, n)
			}
		}
		sort.Ints(apis)
		for i := len(apis) - 1; i >= 0; i-- {
			jar := filepath.Join(platformsDir, "android-"+strconv.Itoa(apis[i]), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				return jar
			}
		}
	}
	return ""
}
