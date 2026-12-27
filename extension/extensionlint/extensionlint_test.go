package extensionlint_test

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func mutated(t *testing.T, file, old, new string) extension.Definition {
	t.Helper()
	definition := media.Definition()
	copied := fstest.MapFS{}
	err := fs.WalkDir(definition.Assets.(fs.FS), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := definition.Assets.ReadFile(path)
		if path == file {
			mustErrIf(t, !strings.Contains(string(content), old), "%s does not contain %q", file, old)
			content = []byte(strings.Replace(string(content), old, new, 1))
		}
		copied[path] = &fstest.MapFile{Data: content}
		return err
	})
	mustErr(t, err)
	definition.Assets = copied
	return definition
}

func TestStaticFindsFactoryMistakes(t *testing.T) {
	clean := media.Definition()
	if problems := extensionlint.Errors(extensionlint.Static(clean.Manifest, clean.Assets)); len(problems) != 0 {
		t.Fatal(problems)
	}
	for _, c := range []struct{ file, old, new, want string }{
		{"GofastrMedia.swift", "GofastrMediaComponent: MobileComponentExtensionFactory", "Renamed: MobileComponentExtensionFactory", "no Swift type GofastrMediaComponent"},
		{"GofastrMediaComponent.java", "implements Extensions.ComponentFactory", "implements Extensions.FileFactory", "no public class GofastrMediaComponent implementing Extensions.ComponentFactory"},
		{"GofastrMediaComponent.java", "package dev.gofastr.nativeui;", "package com.example.other;", "outside package dev.gofastr.nativeui"},
		{"GofastrMediaComponent.java", "capabilities(ExtensionHost host)", "capabilities(GofastrActivity host)", "adapter API 2 passes ExtensionHost"},
	} {
		definition := mutated(t, c.file, c.old, c.new)
		problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets))
		if len(problems) == 0 || !strings.Contains(problems[0].String(), c.want) {
			t.Errorf("%s: got %v, want %q", c.new, problems, c.want)
		}
	}
	core := clean.Manifest
	core.Kind = extension.FileKind
	core.Capabilities = []string{core.Name, "scanner/v1"}
	if problems := extensionlint.Static(core, clean.Assets); len(problems) == 0 {
		t.Error("a file extension claiming scanner/v1 passed")
	}
	old := clean.Manifest
	old.API = 0
	if problems := extensionlint.Static(old, clean.Assets); len(problems) != 1 || !strings.Contains(problems[0].Message, "adapter API 1") {
		t.Errorf("API 1 manifest: %v", problems)
	}
}

func TestRegistrationRunsTheWebViewModule(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if _, err := extensionlint.Registration(context.Background(), media.Definition().Manifest, media.Definition().Assets); !errors.Is(err, extensionlint.ErrNoNode) {
			t.Fatal(err)
		}
		t.Skip("node is not installed")
	}
	if problems, err := extensionlint.Registration(context.Background(), media.Definition().Manifest, media.Definition().Assets); err != nil || len(problems) != 0 {
		t.Fatal(problems, err)
	}
	for _, c := range []struct{ old, new, want string }{
		{"const name = 'gofastr.media/v1'", "const name = 'gofastr.media2/v1'", `registered the name "gofastr.media2/v1", but the manifest name is "gofastr.media/v1"`},
		{"capabilities: () => ({ [name]: 'available' }), mount }", "capabilities: () => ({ [name]: 'available' }), draw: mount }", "no mount() method"},
	} {
		definition := mutated(t, "media.js", c.old, c.new)
		problems, err := extensionlint.Registration(context.Background(), definition.Manifest, definition.Assets)
		if err != nil || len(problems) != 1 || problems[0].Warning || !strings.Contains(problems[0].Message, c.want) || !strings.Contains(problems[0].Message, "gofastr extension gofastr.media/v1 (media.js)") {
			t.Errorf("%s: %v %v", c.new, problems, err)
		}
	}
}

func TestStaticReadsDeclarationsNotComments(t *testing.T) {
	definition := mutated(t, "GofastrMedia.swift", "GofastrMediaComponent: MobileComponentExtensionFactory", "GofastrMediaComponent {}\nextension GofastrMediaComponent: MobileComponentExtensionFactory")
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) != 0 {
		t.Errorf("extension conformance rejected: %v", problems)
	}
	definition = mutated(t, "GofastrMediaComponent.java", "public final class GofastrMediaComponent implements Extensions.ComponentFactory", "// public final class GofastrMediaComponent implements Extensions.ComponentFactory\nfinal class Other implements Extensions.ComponentFactory")
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) == 0 {
		t.Error("a commented-out Java declaration counted")
	}
}

func TestRegistrationSeparatesMissingBrowserAPIsFromMistakes(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	browserOnly := mutated(t, "media.js", "const name = 'gofastr.media/v1';", "const name = 'gofastr.media/v1'; new IntersectionObserver(() => {});")
	if problems, _ := extensionlint.Registration(context.Background(), browserOnly.Manifest, browserOnly.Assets); len(problems) != 1 || !problems[0].Warning {
		t.Errorf("missing browser API: %v", problems)
	}
	stubbed := mutated(t, "media.js", "const name = 'gofastr.media/v1';", "const name = 'gofastr.media/v1'; class Probe extends HTMLElement {} window.addEventListener('x', () => {});")
	if problems, _ := extensionlint.Registration(context.Background(), stubbed.Manifest, stubbed.Assets); len(problems) != 0 {
		t.Errorf("stubbed browser APIs: %v", problems)
	}
	broken := mutated(t, "media.js", "const name = 'gofastr.media/v1';", "const name = ;")
	if problems, _ := extensionlint.Registration(context.Background(), broken.Manifest, broken.Assets); len(problems) != 1 || problems[0].Warning || !strings.Contains(problems[0].Message, "does not parse") {
		t.Errorf("syntax error: %v", problems)
	}
}

func kotlinLibrary(t *testing.T, kind, factory, source string) (extension.Manifest, fstest.MapFS) {
	t.Helper()
	content := `{"name":"example.ktx/v1","api":2,"kind":"` + kind + `","capabilities":["example.ktx/v1"],"android":{"factory":"` + factory + `","sources":["Factory.kt","Helper.java"]}}`
	manifest, err := extension.ParseManifest([]byte(content))
	mustErr(t, err)
	return manifest, fstest.MapFS{
		extension.ManifestName: {Data: []byte(content)},
		"Factory.kt":           {Data: []byte(source)},
		"Helper.java":          {Data: []byte("package com.example.ktx;\nfinal class Helper {}\n")},
	}
}

func TestStaticAcceptsKotlinFactories(t *testing.T) {
	for name, test := range map[string]struct{ kind, factory, source string }{
		"service": {"service", "com.example.ktx.KtxService", `package com.example.ktx

import dev.gofastr.nativeui.ExtensionHost
import dev.gofastr.nativeui.Extensions

class KtxService : Extensions.ServiceFactory {
    override fun capabilities(host: ExtensionHost) = mapOf(NAME to "available")
}
`},
		"component with empty constructor and annotations": {"component", "com.example.ktx.KtxComponent", `package com.example.ktx;
@Suppress("unused")
final class KtxComponent() : Extensions.ComponentFactory {
}
`},
		"imported interface": {"service", "com.example.ktx.KtxAction", `package com.example.ktx
import dev.gofastr.nativeui.Extensions.ActionServiceFactory
open class KtxAction : ActionServiceFactory, AutoCloseable {
}
`},
		"file in the renderer package": {"file", "KtxFile", `package dev.gofastr.nativeui
public class KtxFile constructor() : Extensions.FileFactory {
}
`},
	} {
		t.Run(name, func(t *testing.T) {
			manifest, assets := kotlinLibrary(t, test.kind, test.factory, test.source)
			if problems := extensionlint.Errors(extensionlint.Static(manifest, assets)); len(problems) != 0 {
				t.Fatal(problems)
			}
		})
	}
}

func TestStaticFindsKotlinFactoryMistakes(t *testing.T) {
	for name, test := range map[string]struct{ factory, source, want string }{
		"wrong package":         {"com.example.ktx.KtxService", "package com.example.other\nclass KtxService : Extensions.ServiceFactory {}\n", "outside package com.example.ktx"},
		"object":                {"com.example.ktx.KtxService", "package com.example.ktx\nobject KtxService : Extensions.ServiceFactory {}\n", "declare a public class (not an object)"},
		"constructor arguments": {"com.example.ktx.KtxService", "package com.example.ktx\nclass KtxService(val name: String) : Extensions.ServiceFactory {}\n", "constructor takes no arguments"},
		"private class":         {"com.example.ktx.KtxService", "package com.example.ktx\nprivate class KtxService : Extensions.ServiceFactory {}\n", "constructor takes no arguments"},
		"wrong interface":       {"com.example.ktx.KtxService", "package com.example.ktx\nclass KtxService : Extensions.ComponentFactory {}\n", "no public class KtxService implementing Extensions.ServiceFactory"},
		"commented out":         {"com.example.ktx.KtxService", "package com.example.ktx\n// class KtxService : Extensions.ServiceFactory {}\n", "no public class KtxService"},
		"activity host":         {"com.example.ktx.KtxService", "package com.example.ktx\nclass KtxService : Extensions.ServiceFactory {\n fun capabilities(host: GofastrActivity) = mapOf<String, String>()\n}\n", "adapter API 2 passes ExtensionHost"},
	} {
		t.Run(name, func(t *testing.T) {
			manifest, assets := kotlinLibrary(t, "service", test.factory, test.source)
			problems := extensionlint.Errors(extensionlint.Static(manifest, assets))
			if len(problems) == 0 || !strings.Contains(problems[0].String(), test.want) {
				t.Fatalf("got %v, want %q", problems, test.want)
			}
		})
	}
}
