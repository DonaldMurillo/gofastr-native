package extensionlint_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
)

func kotlinLibrary(t *testing.T, kind, factory, source string) (extension.Manifest, fstest.MapFS) {
	t.Helper()
	content := `{"name":"example.ktx/v1","api":2,"kind":"` + kind + `","capabilities":["example.ktx/v1"],"android":{"factory":"` + factory + `","sources":["Factory.kt","Helper.java"]}}`
	manifest, err := extension.ParseManifest([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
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
