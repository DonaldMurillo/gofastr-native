package nearby_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNearbyPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"NearbyPolicy.java", filepath.Join("testdata", "NearbyPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile NearbyPolicy.java and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.NearbyPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run NearbyPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidNearbyAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	extensions, err := renderandroid.Sources.ReadFile("Extensions.java")
	if err != nil {
		t.Fatal(err)
	}
	extensionsFile := filepath.Join(classes, "Extensions.java")
	if err := os.WriteFile(extensionsFile, extensions, 0o600); err != nil {
		t.Fatal(err)
	}
	stubs, err := filepath.Glob(filepath.Join("testdata", "android", "*.java"))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GofastrNearby.java", "NearbyPolicy.java", extensionsFile, filepath.Join("testdata", "GofastrNearbyTest.java")}
	if output, err := exec.Command(javac, append(args, stubs...)...).CombinedOutput(); err != nil {
		t.Fatalf("compile nearby adapter JVM fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"queued-cancel", "stop-confirmation", "async-stop-failure", "discovery-stop-failure", "late-registration",
		"lost-service", "subscription-retry", "expired-action", "screen-departure"} {
		t.Run(name, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GofastrNearbyTest", name).CombinedOutput(); err != nil {
				t.Fatalf("run nearby adapter JVM fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidNearbyForegroundScopeWiring(t *testing.T) {
	t.Parallel()
	for source, checks := range map[string][]string{
		"Services.java": {
			"boolean admitted = admittedAction && foreground && !disposed;",
			"admitted ? host.foregroundExtensionScope(owner) : null",
			`((Extensions.ScopedServiceFactory)factory).perform(host, payload, extensionScope, completion);`,
		},
		"GofastrActivity.java": {
			"owner != current || current.retired || !orientationForeground(current)",
			"if(current != frame) endForegroundScreen();",
			"if (!topResumed) endForegroundScreen();",
			"foreground=false;\n        main.removeCallbacks(geofenceMaintenance);\n        endForegroundScreen();",
			"destroyed=true; stopWatch();\n        statusBar.clearOverride();\n        endExtensionScope();",
			"foregroundGeneration++;\n        statusBar.clearOverride();\n        endExtensionScope();",
			"if (previous != null) previous.end();",
			"apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE",
			"boolean admittedAction = f==current && actionGeneration==foregroundGeneration;",
		},
	} {
		body, err := renderandroid.Sources.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, check := range checks {
			if !strings.Contains(strings.ReplaceAll(string(body), "\r\n", "\n"), check) {
				t.Errorf("%s missing foreground scope wiring %q", source, check)
			}
		}
	}
}

func TestAndroidNearbyCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	tmp := t.TempDir()
	rendererDir := filepath.Join(tmp, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range entries {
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
	sources = append(sources, "NearbyPolicy.java", "GofastrNearby.java")
	classes := filepath.Join(tmp, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrNearby.java against Android SDK: %v\n%s", err, output)
	}
	for _, class := range []string{"GofastrNearby", "NearbyPolicy", "NearbyPolicy$Controller", "NearbyPolicy$IdGenerator"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", class+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", class, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			roots = append(roots, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		bestAPI := 0
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil && api >= 33 && api > bestAPI {
				candidate := filepath.Join(root, "platforms", entry.Name(), "android.jar")
				if _, err := os.Stat(candidate); err == nil {
					bestAPI = api
				}
			}
		}
		if bestAPI > 0 {
			return filepath.Join(root, "platforms", "android-"+strconv.Itoa(bestAPI), "android.jar")
		}
	}
	return ""
}
