// Package kotlintoolchain finds a Kotlin compiler for compiled extension
// sources without Gradle.
//
// It prefers a kotlinc named by GOFASTR_KOTLINC or found on PATH. Otherwise
// it runs the pinned kotlin-compiler-embeddable jar (Apache-2.0) and its
// runtime dependencies, including trove4j (LGPL-2.1), with the JDK's java.
// The build verifies the SHA-256 of each pinned Maven Central jar. The
// compiler and its dependencies stay on the build machine. The app contains
// only the pinned kotlin-stdlib (Apache-2.0) from this toolchain.
package kotlintoolchain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Version is the pinned Kotlin compiler and standard library version.
const Version = "2.1.21"

// EnvCompiler names a kotlinc executable to use instead of the pinned jars.
const EnvCompiler = "GOFASTR_KOTLINC"

// EnvCache names the directory holding the pinned jars. It defaults to
// gofastr-native/kotlin-<Version> under the user cache directory.
const EnvCache = "GOFASTR_NATIVE_KOTLIN_CACHE"

// mavenCentral is Google's Maven Central mirror; files are checked against
// the pinned hashes, which match Maven Central's published checksums.
const mavenCentral = "https://maven-central.storage-download.googleapis.com/maven2/"

// Artifact is one pinned jar.
type Artifact struct {
	Group, Name, Version, SHA256 string
}

// File is the artifact's file name in the cache directory.
func (artifact Artifact) File() string {
	return artifact.Group + "_" + artifact.Name + "-" + artifact.Version + ".jar"
}

// URL is the artifact's Maven Central address.
func (artifact Artifact) URL() string {
	return artifact.url(mavenCentral)
}

func (artifact Artifact) url(base string) string {
	return base + strings.ReplaceAll(artifact.Group, ".", "/") + "/" + artifact.Name + "/" + artifact.Version + "/" + artifact.Name + "-" + artifact.Version + ".jar"
}

// Stdlib is the Kotlin standard library every Kotlin extension needs at
// compile time and in the app's dex.
var Stdlib = Artifact{"org.jetbrains.kotlin", "kotlin-stdlib", Version, "263bdc679e1f62012db7b091796279b6d71cf36f4797a98ff1ace05835f201c8"}

// Compiler is org.jetbrains.kotlin:kotlin-compiler-embeddable with the
// runtime dependencies named by its POM, including LGPL-2.1 trove4j.
var Compiler = []Artifact{
	{"org.jetbrains.kotlin", "kotlin-compiler-embeddable", Version, "67a2e3673765f097725608cc7c843b0d8fdd94bd9af41327211361614aa57d49"},
	Stdlib,
	{"org.jetbrains.kotlin", "kotlin-script-runtime", Version, "d8221f445854f30ac92c248d543609e0ecb5d85bb5ba34c043684b013cb5b897"},
	{"org.jetbrains.kotlin", "kotlin-reflect", "1.6.10", "3277ac102ae17aad10a55abec75ff5696c8d109790396434b496e75087854203"},
	{"org.jetbrains.kotlin", "kotlin-daemon-embeddable", Version, "9401effd82de8606df3289308a275cc1d3573768665ca5edd09dc319c71715f4"},
	{"org.jetbrains.intellij.deps", "trove4j", "1.0.20200330", "c5fd725bffab51846bf3c77db1383c60aaaebfe1b7fe2f00d23fe1b7df0a439d"},
	{"org.jetbrains.kotlinx", "kotlinx-coroutines-core-jvm", "1.8.0", "9860906a1937490bf5f3b06d2f0e10ef451e65b95b269f22daf68a3d1f5065c5"},
	{"org.jetbrains", "annotations", "13.0", "ace2a10dc8e2d5fd34925ecac03e4988b2c0f851650c94b8cef49ba1bd111478"},
}

// Dir returns the cache directory for the pinned jars.
func Dir(getenv func(string) string) (string, error) {
	if dir := getenv(EnvCache); dir != "" {
		return filepath.Abs(dir)
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("kotlin toolchain: no user cache directory; set %s: %w", EnvCache, err)
	}
	return filepath.Join(base, "gofastr-native", "kotlin-"+Version), nil
}

// Verify checks that dir holds artifact with its pinned SHA-256.
func Verify(dir string, artifact Artifact) error {
	content, err := os.ReadFile(filepath.Join(dir, artifact.File()))
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(content); hex.EncodeToString(sum[:]) != artifact.SHA256 {
		return fmt.Errorf("%s does not match the pinned SHA-256", filepath.Join(dir, artifact.File()))
	}
	return nil
}

// Missing lists the artifacts dir does not hold with their pinned hashes.
func Missing(dir string, artifacts []Artifact) []Artifact {
	var missing []Artifact
	for _, artifact := range artifacts {
		if Verify(dir, artifact) != nil {
			missing = append(missing, artifact)
		}
	}
	return missing
}

// Fetch downloads every artifact dir does not already hold, checks its
// SHA-256 and writes it. It prints one "download" line per file to log.
func Fetch(ctx context.Context, dir string, artifacts []Artifact, log io.Writer) error {
	return fetch(ctx, dir, artifacts, log, mavenCentral)
}

func fetch(ctx context.Context, dir string, artifacts []Artifact, log io.Writer, baseURL string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	for _, artifact := range Missing(dir, artifacts) {
		address := artifact.url(baseURL)
		fmt.Fprintln(log, "download", address)
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 128<<20))
		response.Body.Close()
		if err != nil {
			return err
		}
		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("download %s: %s", address, response.Status)
		}
		if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != artifact.SHA256 {
			return fmt.Errorf("download %s: SHA-256 does not match the pinned value", address)
		}
		temporary, err := os.CreateTemp(dir, ".download-*")
		if err != nil {
			return err
		}
		_, writeErr := temporary.Write(body)
		closeErr := temporary.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			os.Remove(temporary.Name())
			return err
		}
		if err := os.Rename(temporary.Name(), filepath.Join(dir, artifact.File())); err != nil {
			os.Remove(temporary.Name())
			return err
		}
	}
	return nil
}

// Toolchain is a resolved Kotlin compiler.
type Toolchain struct {
	// Command starts the compiler: a kotlinc path, or java with the pinned
	// jars and the compiler's main class.
	Command []string
	// Stdlib is the pinned kotlin-stdlib jar.
	Stdlib string
	// Source says where the compiler came from: GOFASTR_KOTLINC, PATH or
	// the pinned jars.
	Source string
}

// Lookup holds what Find needs from the environment; tests replace it.
type Lookup struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
	// Java is the JDK's java executable, used to run the pinned jars.
	Java string
}

// Find resolves the compiler from dir, the pinned jar directory. It returns
// the artifacts that must be fetched first when no kotlinc is available or
// the pinned stdlib is missing.
func Find(dir string, lookup Lookup) (Toolchain, []Artifact, error) {
	toolchain := Toolchain{Stdlib: filepath.Join(dir, Stdlib.File())}
	kotlinc := lookup.Getenv(EnvCompiler)
	if kotlinc != "" {
		if info, err := os.Stat(kotlinc); err != nil || info.IsDir() {
			return toolchain, nil, fmt.Errorf("%s=%s is not a kotlinc executable", EnvCompiler, kotlinc)
		}
		toolchain.Command, toolchain.Source = []string{kotlinc}, EnvCompiler
	} else if path, err := lookup.LookPath(executable("kotlinc")); err == nil {
		toolchain.Command, toolchain.Source = []string{path}, "PATH"
	}
	if toolchain.Command != nil {
		return toolchain, Missing(dir, []Artifact{Stdlib}), nil
	}
	if lookup.Java == "" {
		return toolchain, nil, errors.New("kotlin toolchain: the pinned Kotlin compiler needs a JDK (java on PATH or under $JAVA_HOME), or install kotlinc")
	}
	var classpath []string
	for _, artifact := range Compiler {
		classpath = append(classpath, filepath.Join(dir, artifact.File()))
	}
	toolchain.Command = []string{lookup.Java, "-Xmx1g", "-cp", strings.Join(classpath, string(os.PathListSeparator)), "org.jetbrains.kotlin.cli.jvm.K2JVMCompiler"}
	toolchain.Source = "pinned Kotlin " + Version
	return toolchain, Missing(dir, Compiler), nil
}

// Options are the compiler arguments a build varies.
type Options struct {
	// Classpath lists jars and class directories Kotlin compiles against.
	// The pinned stdlib is added.
	Classpath []string
	// Android drops the JDK's own classes; android.jar on Classpath
	// supplies java.* instead, as Android builds do.
	Android bool
	// Warnings keeps compiler warnings; builds hide them like javac -nowarn.
	Warnings bool
}

// Args returns the compiler arguments that compile sources (Kotlin, and
// Java for Kotlin to resolve) into out. Run them after Command.
func (toolchain Toolchain) Args(out string, sources []string, options Options) []string {
	args := []string{"-no-stdlib", "-no-reflect", "-jvm-target", "11", "-d", out,
		"-classpath", strings.Join(append(append([]string(nil), options.Classpath...), toolchain.Stdlib), string(os.PathListSeparator))}
	if options.Android {
		args = append(args, "-no-jdk")
	}
	if !options.Warnings {
		args = append(args, "-nowarn")
	}
	return append(args, sources...)
}

func executable(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".bat"
	}
	return name
}
