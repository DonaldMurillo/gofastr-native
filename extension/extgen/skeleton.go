package extgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

const skeletonHeader = "// Adapter skeleton from gofastr-native extension gen. Edit it freely: gen\n// writes it only when the file does not exist.\n"

// skeletons returns a starting adapter for each language the manifest has a
// factory for.
func (g *generator) skeletons(manifest extension.Manifest, languages []Language) ([]File, error) {
	kind := manifest.EffectiveKind()
	if kind != extension.ServiceKind && kind != extension.ComponentKind {
		return nil, fmt.Errorf("extgen: adapter skeletons support service and component extensions, not %s", kind)
	}
	input := "Request"
	if kind == extension.ComponentKind {
		input = "Props"
	}
	typed := g.pkg.has(input)
	var files []File
	for _, language := range languages {
		switch language {
		case Swift:
			if manifest.IOS.Factory == "" {
				return nil, fmt.Errorf("extgen: %s has no iOS factory for a Swift skeleton", extension.ManifestName)
			}
			files = append(files, File{Name: manifest.IOS.Factory + ".swift", Language: Swift, Skeleton: true, Content: []byte(g.swiftSkeleton(manifest, kind, input, typed))})
		case Java:
			if manifest.Android == nil {
				return nil, fmt.Errorf("extgen: %s has no Android factory for a Java skeleton", extension.ManifestName)
			}
			class := manifest.Android.Factory[strings.LastIndexByte(manifest.Android.Factory, '.')+1:]
			files = append(files, File{Name: class + ".java", Language: Java, Skeleton: true, Content: []byte(g.javaSkeleton(manifest, kind, class, input, typed))})
		}
	}
	return files, nil
}

func (g *generator) swiftSkeleton(manifest extension.Manifest, kind extension.Kind, input string, typed bool) string {
	factory := manifest.IOS.Factory
	qualified := g.namespace + "." + input
	var b strings.Builder
	b.WriteString(skeletonHeader)
	b.WriteString("\n#if canImport(UIKit)\nimport UIKit\n\n")
	if kind == extension.ServiceKind {
		fmt.Fprintf(&b, "enum %s: MobileServiceExtensionFactory {\n", factory)
		fmt.Fprintf(&b, "    static let name = %s\n\n", strconv.Quote(manifest.Name))
		b.WriteString("    static func capabilities() -> [String: String] {\n        [name: \"available\"]\n    }\n\n")
		b.WriteString("    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void) {\n")
		if typed {
			fmt.Fprintf(&b, "        let request: %s\n", qualified)
			fmt.Fprintf(&b, "        do {\n            request = try %s.decode(%s.self, from: payload)\n", g.namespace, qualified)
			b.WriteString("        } catch {\n            respond(.failed(\"The request is not valid.\"))\n            return\n        }\n")
			b.WriteString("        _ = request\n")
		}
		b.WriteString("        // Do the device work, then respond once with the result, for example:\n")
		if g.pkg.has("Result") {
			fmt.Fprintf(&b, "        // respond(.completed(try %s.encode(%s.Result(...))))\n", g.namespace, g.namespace)
		} else {
			b.WriteString("        // respond(.completed(\"{}\"))\n")
		}
		b.WriteString("        respond(.unsupported(nil))\n    }\n}\n")
	} else {
		view := factory + "View"
		fmt.Fprintf(&b, "enum %s: MobileComponentExtensionFactory {\n", factory)
		fmt.Fprintf(&b, "    static let name = %s\n\n", strconv.Quote(manifest.Name))
		b.WriteString("    static func capabilities() -> [String: String] {\n        [name: \"available\"]\n    }\n\n")
		b.WriteString("    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {\n")
		fmt.Fprintf(&b, "        let component = %s()\n", view)
		b.WriteString("        try component.update(payload: payload, emit: emit)\n        return component\n    }\n}\n\n")
		fmt.Fprintf(&b, "final class %s: MobileComponentExtensionView {\n", view)
		b.WriteString("    let view = UIView()\n\n")
		b.WriteString("    func update(payload: String, emit: @escaping (String) -> Void) throws {\n")
		if typed {
			fmt.Fprintf(&b, "        let props = try %s.decode(%s.self, from: payload)\n", g.namespace, qualified)
			b.WriteString("        // Apply props to view.\n        _ = props\n")
		} else {
			b.WriteString("        // Decode payload and apply it to view.\n")
		}
		b.WriteString("    }\n\n    func dispose() {}\n}\n")
	}
	b.WriteString("#endif\n")
	return b.String()
}

func (g *generator) javaSkeleton(manifest extension.Manifest, kind extension.Kind, class, input string, typed bool) string {
	var b strings.Builder
	b.WriteString(skeletonHeader)
	fmt.Fprintf(&b, "\npackage %s;\n\n", g.javaPackage)
	imports := []string{"dev.gofastr.nativeui.ExtensionHost", "dev.gofastr.nativeui.Extensions", "java.util.Collections", "java.util.Map", "java.util.function.Consumer", "org.json.JSONObject"}
	if kind == extension.ComponentKind {
		imports = append([]string{"android.view.View", "android.widget.FrameLayout"}, imports...)
	}
	for _, imported := range imports {
		fmt.Fprintf(&b, "import %s;\n", imported)
	}
	if kind == extension.ServiceKind {
		fmt.Fprintf(&b, "\npublic final class %s implements Extensions.ServiceFactory {\n", class)
	} else {
		fmt.Fprintf(&b, "\npublic final class %s implements Extensions.ComponentFactory {\n", class)
	}
	fmt.Fprintf(&b, "    static final String NAME = %s;\n\n", strconv.Quote(manifest.Name))
	b.WriteString("    @Override\n    public Map<String, String> capabilities(ExtensionHost host) {\n        return Collections.singletonMap(NAME, \"available\");\n    }\n\n")
	if kind == extension.ServiceKind {
		b.WriteString("    @Override\n    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception {\n")
		if typed {
			fmt.Fprintf(&b, "        %s.%s typed = %s.%s.fromJSON(request);\n", g.namespace, input, g.namespace, input)
		}
		b.WriteString("        // Do the device work, then deliver one result, for example:\n")
		if g.pkg.has("Result") {
			fmt.Fprintf(&b, "        // result.accept(new JSONObject().put(\"status\", \"completed\").put(\"result\", value.toJSON()));\n")
		} else {
			b.WriteString("        // result.accept(new JSONObject().put(\"status\", \"completed\").put(\"result\", new JSONObject()));\n")
		}
		b.WriteString("        result.accept(new JSONObject().put(\"status\", \"unsupported\"));\n    }\n}\n")
		return b.String()
	}
	b.WriteString("    @Override\n    public Extensions.Component mount(ExtensionHost host, JSONObject payload, Consumer<String> emit) throws Exception {\n")
	b.WriteString("        FrameLayout view = new FrameLayout(host.activity());\n")
	b.WriteString("        Extensions.Component component = new Extensions.Component() {\n")
	b.WriteString("            @Override\n            public View view() {\n                return view;\n            }\n\n")
	b.WriteString("            @Override\n            public void update(JSONObject next, Consumer<String> nextEmit) throws Exception {\n")
	if typed {
		fmt.Fprintf(&b, "                %s.%s props = %s.%s.fromJSON(next);\n", g.namespace, input, g.namespace, input)
		b.WriteString("                // Apply props to view.\n")
	} else {
		b.WriteString("                // Decode next and apply it to view.\n")
	}
	b.WriteString("            }\n\n")
	b.WriteString("            @Override\n            public void suspend() {}\n\n")
	b.WriteString("            @Override\n            public void dispose() {}\n        };\n")
	b.WriteString("        component.update(payload, emit);\n        return component;\n    }\n}\n")
	return b.String()
}
