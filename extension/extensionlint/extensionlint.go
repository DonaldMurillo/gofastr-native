// Package extensionlint checks a compiled extension library without building
// an app: its manifest, adapter API version, core capability use, the Swift
// and Android (Java or Kotlin) factory declarations and, when Node is
// installed, the WebView registration. The gofastr-native CLI's extension
// check and the extensiontest helper both use it.
//
// It reads source text; it does not compile Swift, Java or Kotlin. A clean
// result is not evidence that an adapter works on a device.
//
// Registration runs the library's JavaScript in Node with your privileges. A
// minimal window is not a sandbox: check only libraries you would build into
// an app anyway, since their adapters run with the app's privileges too.
package extensionlint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// Problem is one finding. Asset names the file it concerns, if any.
type Problem struct {
	Asset   string
	Message string
	// Warning marks a finding that does not stop a build.
	Warning bool
}

func (problem Problem) String() string {
	level := "error"
	if problem.Warning {
		level = "warning"
	}
	if problem.Asset == "" {
		return level + ": " + problem.Message
	}
	return level + ": " + problem.Asset + ": " + problem.Message
}

// Errors returns the problems that are not warnings.
func Errors(problems []Problem) []Problem {
	var result []Problem
	for _, problem := range problems {
		if !problem.Warning {
			result = append(result, problem)
		}
	}
	return result
}

// ErrNoNode reports that the WebView registration check was skipped.
var ErrNoNode = errors.New("extensionlint: node is not on PATH; WebView registration NOT CHECKED")

var swiftProtocols = map[extension.Kind]string{
	extension.FileKind:      "MobileFileExtensionFactory",
	extension.ComponentKind: "MobileComponentExtensionFactory",
	extension.ServiceKind:   "MobileServiceExtensionFactory",
}

var javaInterfaces = map[extension.Kind]string{
	extension.FileKind:      "FileFactory",
	extension.ComponentKind: "ComponentFactory",
	extension.ServiceKind:   "ServiceFactory",
}

// Static runs every check that needs no external tool.
func Static(manifest extension.Manifest, assets fs.ReadFileFS) []Problem {
	var problems []Problem
	if err := manifest.Validate(); err != nil {
		return []Problem{{Asset: extension.ManifestName, Message: err.Error()}}
	}
	if err := nativeui.CheckCoreCapabilities(manifest); err != nil {
		problems = append(problems, Problem{Asset: extension.ManifestName, Message: err.Error()})
	}
	kind := manifest.EffectiveKind()
	if manifest.HasIOS() {
		protocol := swiftProtocols[kind]
		declaration := regexp.MustCompile(`\b(enum|struct|class|actor|extension)\s+` + regexp.QuoteMeta(manifest.IOS.Factory) + `\s*:[^{]*\b` + protocol + `\b`)
		found, named := false, false
		for _, source := range manifest.IOS.Sources {
			content, err := assets.ReadFile(source)
			if err != nil {
				problems = append(problems, Problem{Asset: source, Message: "missing: " + err.Error()})
				continue
			}
			code := stripComments(content)
			found = found || declaration.Match(code)
			named = named || bytes.Contains(code, []byte(`"`+manifest.Name+`"`))
		}
		if !found {
			problems = append(problems, Problem{Asset: strings.Join(manifest.IOS.Sources, ", "), Message: fmt.Sprintf("no Swift type %s conforming to %s; the manifest's ios.factory must name it", manifest.IOS.Factory, protocol)})
		}
		if !named {
			problems = append(problems, Problem{Asset: strings.Join(manifest.IOS.Sources, ", "), Message: fmt.Sprintf("the Swift sources never mention %q; the factory's static name must equal the manifest name", manifest.Name), Warning: true})
		}
	}
	if manifest.Android != nil {
		problems = append(problems, androidFactory(manifest, kind, assets)...)
	}
	return problems
}

// androidFactory finds the Android factory class among the Java and Kotlin
// sources and checks its package and constructor.
func androidFactory(manifest extension.Manifest, kind extension.Kind, assets fs.ReadFileFS) []Problem {
	var problems []Problem
	qualified := extension.JavaClass(manifest.Android.Factory)
	pkg, class := qualified[:strings.LastIndex(qualified, ".")], qualified[strings.LastIndex(qualified, ".")+1:]
	iface := javaInterfaces[kind]
	ifacePattern := iface
	if kind == extension.ServiceKind {
		ifacePattern = `(?:Scoped|Action)?` + iface
	}
	quotedClass, quotedPackage := regexp.QuoteMeta(class), regexp.QuoteMeta(pkg)
	javaPackage := regexp.MustCompile(`(?m)^\s*package\s+` + quotedPackage + `\s*;`)
	javaDeclaration := regexp.MustCompile(`\bpublic\s+(final\s+)?class\s+` + quotedClass + `\b[^{]*\bimplements\b[^{]*\b(Extensions\.)?` + ifacePattern + `\b`)
	kotlinPackage := regexp.MustCompile(`(?m)^\s*package\s+` + quotedPackage + `\s*;?\s*$`)
	// A Kotlin class is public and final by default. The catalog constructs
	// it from Java with no arguments, so it must not be private or
	// protected, and its primary constructor, if written, takes nothing.
	kotlinDeclaration := regexp.MustCompile(`(?m)^[ \t]*(?:@[\w.]+(?:\([^)]*\))?\s+)*(?:(?:public|final|open|internal)\s+)*class\s+` + quotedClass + `(?:\s+public)?(?:\s+constructor)?\s*(?:\(\s*\))?\s*:[^{]*\b(?:Extensions\.)?` + ifacePattern + `\b`)
	kotlinClass := regexp.MustCompile(`\b(?:class|object)\s+` + quotedClass + `\b[^{]*\b(?:Extensions\.)?` + ifacePattern + `\b`)
	found := false
	for _, source := range manifest.Android.Sources {
		content, err := assets.ReadFile(source)
		if err != nil {
			problems = append(problems, Problem{Asset: source, Message: "missing: " + err.Error()})
			continue
		}
		content = stripComments(content)
		if strings.HasSuffix(source, ".kt") {
			switch {
			case kotlinDeclaration.Match(content):
				found = true
				if !kotlinPackage.Match(content) {
					problems = append(problems, Problem{Asset: source, Message: fmt.Sprintf("declares %s outside package %s; the manifest's android.factory is %s", class, pkg, manifest.Android.Factory)})
				}
				if bytes.Contains(content, []byte(": GofastrActivity")) {
					problems = append(problems, Problem{Asset: source, Message: "a factory method takes GofastrActivity; adapter API 2 passes ExtensionHost (see docs/extension-api.md, \"Migrating\")"})
				}
			case kotlinClass.Match(content):
				found = true
				problems = append(problems, Problem{Asset: source, Message: fmt.Sprintf("Kotlin %s cannot be the factory: the catalog calls new %s() from Java, so declare a public class (not an object) whose constructor takes no arguments", class, qualified)})
			}
			continue
		}
		if javaDeclaration.Match(content) {
			found = true
			if !javaPackage.Match(content) {
				problems = append(problems, Problem{Asset: source, Message: fmt.Sprintf("declares %s outside package %s; the manifest's android.factory is %s", class, pkg, manifest.Android.Factory)})
			}
			if bytes.Contains(content, []byte("GofastrActivity host")) {
				problems = append(problems, Problem{Asset: source, Message: "a factory method takes GofastrActivity; adapter API 2 passes ExtensionHost (see docs/extension-api.md, \"Migrating\")"})
			}
		}
	}
	if !found {
		problems = append(problems, Problem{Asset: strings.Join(manifest.Android.Sources, ", "), Message: fmt.Sprintf("no public class %s implementing Extensions.%s; the manifest's android.factory must name it", class, iface)})
	}
	return problems
}

// Registration runs the WebView adapter's registration in Node with a minimal
// window and reports any problem the WebView would raise at startup. It
// returns ErrNoNode when Node is not installed.
func Registration(ctx context.Context, manifest extension.Manifest, assets fs.ReadFileFS) ([]Problem, error) {
	if !manifest.HasWebView() {
		return nil, nil
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, ErrNoNode
	}
	_, script, err := webassets.Script(manifest, assets)
	if err != nil {
		return []Problem{{Asset: manifest.WebView.Script, Message: err.Error()}}, nil
	}
	directory, err := os.MkdirTemp("", "gofastr-extension-lint-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "module.js")
	if err := os.WriteFile(path, []byte(script), 0o600); err != nil {
		return nil, err
	}
	harness := filepath.Join(directory, "harness.cjs")
	if err := os.WriteFile(harness, []byte(registrationHarness), 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, node, harness, path).CombinedOutput()
	if err == nil {
		return nil, nil
	}
	message := strings.TrimSpace(string(output))
	if match := thrown.FindStringSubmatch(message); match != nil {
		if strings.Contains(match[1], webassets.ScriptThrew) {
			// Node's window is a stub: a browser API it lacks is not the library's mistake.
			return []Problem{{Asset: manifest.WebView.Script, Message: "registration NOT CHECKED: the script needs a browser API that the Node check does not provide: " + match[1], Warning: true}}, nil
		}
		return []Problem{{Asset: manifest.WebView.Script, Message: match[1]}}, nil
	}
	if strings.Contains(message, "SyntaxError") {
		return []Problem{{Asset: manifest.WebView.Script, Message: "the script does not parse: " + syntaxError(message)}}, nil
	}
	return []Problem{{Asset: manifest.WebView.Script, Message: "could not load the script in Node's minimal window, so its registration is NOT CHECKED: " + firstLine(message), Warning: true}}, nil
}

// comments matches // line and /* block */ comments in Swift, Java and Kotlin. It
// ignores comment markers inside string literals, which is close enough for
// finding declarations.
var comments = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)

// stripComments blanks comments so commented-out declarations do not count.
func stripComments(source []byte) []byte {
	return comments.ReplaceAllFunc(source, func(match []byte) []byte { return bytes.Repeat([]byte(" "), len(match)) })
}

// thrown matches the registration error Node prints for an uncaught throw.
var thrown = regexp.MustCompile(`(?m)^Error: (` + regexp.QuoteMeta(webassets.RegistrationError) + `.*)$`)

// syntaxError returns Node's SyntaxError line.
func syntaxError(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "SyntaxError") {
			return strings.TrimSpace(line)
		}
	}
	return firstLine(text)
}

func firstLine(text string) string {
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		return text[:index]
	}
	return text
}

// registrationHarness gives the module a window with the globals an adapter
// typically touches while registering. Mounting and performing are not run.
const registrationHarness = `'use strict';
const fs = require('node:fs');
const vm = require('node:vm');
const element = () => ({ style: {}, dataset: {}, children: [], classList: { add() {}, remove() {}, toggle() {} }, setAttribute() {}, append() {}, appendChild() {}, replaceChildren() {}, addEventListener() {}, removeEventListener() {} });
class HTMLElement {}
const listeners = { addEventListener() {}, removeEventListener() {}, dispatchEvent() { return true; } };
const window = { __gofastr: {}, ...listeners, matchMedia: () => ({ matches: false, ...listeners }), customElements: { define() {}, get() {} }, HTMLElement, requestAnimationFrame: () => 0, cancelAnimationFrame() {} };
const context = vm.createContext({ window, HTMLElement, customElements: window.customElements, document: { createElement: element, createElementNS: element, documentElement: element(), body: element(), ...listeners }, navigator: { userAgent: 'node', mediaDevices: undefined }, File, Blob, TextEncoder, TextDecoder, Uint8Array, Intl, btoa, atob, URL, console, setTimeout, clearTimeout, Promise, queueMicrotask });
window.window = window;
vm.runInContext(fs.readFileSync(process.argv[2], 'utf8'), context, { filename: 'module.js' });
`
