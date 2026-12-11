package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension/car"
)

func TestAndroidCarCatalogLifecycle(t *testing.T) {
	sdk, _ := findAndroidSDK(true)
	if _, err := os.Stat(sdk.androidJar); err != nil {
		t.Skip("Android SDK android.jar unavailable")
	}
	java := jdkTool("java")
	if java == "" || exec.Command(sdk.javac, "-version").Run() != nil {
		t.Skip("JDK unavailable")
	}
	carDir := filepath.Join("..", "..", "extension", "car")
	definitions, err := discoverExtensionManifests(toolingGraph(carDir))
	if err != nil || len(definitions) != 1 {
		t.Fatalf("discover car manifest: %v, %d definitions", err, len(definitions))
	}
	dir := t.TempDir()
	application := app{ID: "dev.gofastr.carfixture", Renderer: "native", Extensions: definitions}
	hostSources, err := prepareAndroidHost(&runner{ctx: t.Context(), out: io.Discard}, application, dir)
	if err != nil {
		t.Fatal(err)
	}
	sources := []string{
		filepath.Join("testdata", "AndroidCarCatalogFixture.java"),
		filepath.Join("testdata", "car", "org", "json", "JSONObject.java"),
		filepath.Join("testdata", "car", "org", "json", "JSONArray.java"),
	}
	for _, source := range hostSources {
		switch filepath.Base(source) {
		case "CompiledExtensions.java", "Extensions.java", "ExtensionHost.java", "GofastrCar.java", "CarTemplatePolicy.java":
			sources = append(sources, source)
		}
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-cp", sdk.androidJar, "-d", dir}, sources...)
	if output, err := exec.CommandContext(t.Context(), sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile car catalog fixture: %v\n%s", err, output)
	}
	classpath := strings.Join([]string{dir, sdk.androidJar}, string(os.PathListSeparator))
	for _, scenario := range []string{"stale", "disconnect", "projection-loss", "replacement", "in-flight-replacement", "teardown", "reuse"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			var stderr strings.Builder
			command := exec.CommandContext(ctx, java, "-cp", classpath,
				"dev.gofastr.carfixture.AndroidCarCatalogFixture", scenario)
			command.Stderr = &stderr
			output, err := command.Output()
			if err != nil {
				t.Fatalf("run car catalog fixture: %v\n%s%s", err, output, &stderr)
			}
			if scenario == "projection-loss" {
				status, err := car.Service(car.Request{Operation: car.Status})
				if err != nil {
					t.Fatal(err)
				}
				raw := strings.TrimSpace(string(output))
				if err := car.Definition().AcceptService(*status, raw); err != nil {
					t.Fatalf("Go rejected catalog status %s: %v", raw, err)
				}
			}
		})
	}
}
