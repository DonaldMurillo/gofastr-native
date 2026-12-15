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
		case Kotlin:
			if manifest.Android == nil {
				return nil, fmt.Errorf("extgen: %s has no Android factory for a Kotlin skeleton", extension.ManifestName)
			}
			class := manifest.Android.Factory[strings.LastIndexByte(manifest.Android.Factory, '.')+1:]
			files = append(files, File{Name: class + ".kt", Language: Kotlin, Skeleton: true, Content: []byte(g.kotlinSkeleton(manifest, kind, class, input, typed))})
		}
	}
	return files, nil
}

func (g *generator) swiftSkeleton(manifest extension.Manifest, kind extension.Kind, input string, typed bool) string {
	factory := manifest.IOS.Factory
	qualified := g.namespace + "." + input
	var b strings.Builder
	b.WriteString(skeletonHeader)
	if kind == extension.ServiceKind {
		b.WriteString("\n#if canImport(UIKit)\nimport UIKit\n\n")
		fmt.Fprintf(&b, "enum %s: MobileAsyncServiceExtensionFactory {\n", factory)
		fmt.Fprintf(&b, "    static let name = %s\n\n", strconv.Quote(manifest.Name))
		b.WriteString("    static func capabilities() -> [String: String] {\n        [name: \"available\"]\n    }\n\n")
		b.WriteString("    /// Runs on the main actor. Throwing MobileServiceExtensionError settles with its\n")
		b.WriteString("    /// outcome; cancellation settles as cancelled; any other error fails the request.\n")
		b.WriteString("    static func performAsync(payload: String, presenter: UIViewController?,\n")
		b.WriteString("                             context: MobileServiceExtensionContext) async throws -> MobileServiceExtensionResult {\n")
		if typed {
			fmt.Fprintf(&b, "        let request = try %s.decode(%s.self, from: payload)\n", g.namespace, qualified)
			b.WriteString("        _ = request\n")
		}
		b.WriteString("        // Do the device work, then return one outcome, for example:\n")
		if g.pkg.has("Result") {
			fmt.Fprintf(&b, "        // return try .completed(encodable: %s.Result(...))\n", g.namespace)
		} else {
			b.WriteString("        // return .completed(\"{}\")\n")
		}
		b.WriteString("        return .unsupported(\"Not implemented yet.\")\n    }\n}\n#endif\n")
		return b.String()
	}
	if typed {
		view := factory + "View"
		b.WriteString("\n#if canImport(UIKit)\nimport SwiftUI\nimport UIKit\n\n")
		fmt.Fprintf(&b, "enum %s: MobileComponentExtensionFactory {\n", factory)
		fmt.Fprintf(&b, "    static let name = %s\n\n", strconv.Quote(manifest.Name))
		b.WriteString("    static func capabilities() -> [String: String] {\n        [name: \"available\"]\n    }\n\n")
		b.WriteString("    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {\n")
		fmt.Fprintf(&b, "        try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: %s, context) in\n", qualified)
		fmt.Fprintf(&b, "            %s(props: props, context: context)\n        }\n    }\n}\n\n", view)
		fmt.Fprintf(&b, "struct %s: View {\n", view)
		fmt.Fprintf(&b, "    let props: %s\n", qualified)
		b.WriteString("    let context: MobileSwiftUIComponentContext\n\n")
		b.WriteString("    var body: some View {\n")
		b.WriteString("        // Lay out props; call context.emit(\"key\") for an event key the manifest declares.\n")
		b.WriteString("        Text(String(describing: props))\n    }\n}\n#endif\n")
		return b.String()
	}
	view := factory + "View"
	b.WriteString("\n#if canImport(UIKit)\nimport UIKit\n\n")
	fmt.Fprintf(&b, "enum %s: MobileComponentExtensionFactory {\n", factory)
	fmt.Fprintf(&b, "    static let name = %s\n\n", strconv.Quote(manifest.Name))
	b.WriteString("    static func capabilities() -> [String: String] {\n        [name: \"available\"]\n    }\n\n")
	b.WriteString("    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {\n")
	fmt.Fprintf(&b, "        let component = %s()\n", view)
	b.WriteString("        try component.update(payload: payload, emit: emit)\n        return component\n    }\n}\n\n")
	fmt.Fprintf(&b, "final class %s: MobileComponentExtensionView {\n", view)
	b.WriteString("    let view = UIView()\n\n")
	b.WriteString("    func update(payload: String, emit: @escaping (String) -> Void) throws {\n")
	b.WriteString("        // Decode payload and apply it to view.\n")
	b.WriteString("    }\n\n    func dispose() {}\n}\n#endif\n")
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
		b.WriteString("        // Do the device work, then deliver one result on the main thread, for example:\n")
		if g.pkg.has("Result") {
			fmt.Fprintf(&b, "        // result.accept(Extensions.ServiceResults.completed(value.toJSON()));\n")
		} else {
			b.WriteString("        // result.accept(Extensions.ServiceResults.completed(new JSONObject()));\n")
		}
		b.WriteString("        result.accept(Extensions.ServiceResults.unsupported(\"Not implemented yet.\"));\n    }\n}\n")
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

func (g *generator) kotlinSkeleton(manifest extension.Manifest, kind extension.Kind, class, input string, typed bool) string {
	var b strings.Builder
	b.WriteString(skeletonHeader)
	fmt.Fprintf(&b, "\npackage %s\n\n", g.javaPackage)
	imports := []string{"dev.gofastr.nativeui.ExtensionHost", "dev.gofastr.nativeui.Extensions", "java.util.function.Consumer", "org.json.JSONObject"}
	if kind == extension.ComponentKind {
		imports = append([]string{"android.view.View", "android.widget.FrameLayout"}, imports...)
	}
	for _, imported := range imports {
		fmt.Fprintf(&b, "import %s\n", imported)
	}
	qualified := g.namespace + "." + input
	if kind == extension.ServiceKind {
		fmt.Fprintf(&b, "\nclass %s : Extensions.ServiceFactory {\n", class)
		b.WriteString("    override fun capabilities(host: ExtensionHost): Map<String, String> = mapOf(NAME to \"available\")\n\n")
		b.WriteString("    override fun perform(host: ExtensionHost, request: JSONObject, result: Consumer<JSONObject>) {\n")
		if typed {
			fmt.Fprintf(&b, "        @Suppress(\"UNUSED_VARIABLE\")\n        val typed = %s.fromJSON(request)\n", qualified)
		}
		b.WriteString("        // Do the device work, then deliver one result on the main thread, for example:\n")
		if g.pkg.has("Result") {
			fmt.Fprintf(&b, "        // result.accept(Extensions.ServiceResults.completed(%s.Result(...).toJSON()))\n", g.namespace)
		} else {
			b.WriteString("        // result.accept(Extensions.ServiceResults.completed(JSONObject()))\n")
		}
		b.WriteString("        result.accept(Extensions.ServiceResults.unsupported(\"Not implemented yet.\"))\n    }\n\n")
	} else {
		component := strings.TrimSuffix(class, "Factory") + "Component"
		if component == class {
			component = class + "Component"
		}
		fmt.Fprintf(&b, "\nclass %s : Extensions.ComponentFactory {\n", class)
		b.WriteString("    override fun capabilities(host: ExtensionHost): Map<String, String> = mapOf(NAME to \"available\")\n\n")
		b.WriteString("    override fun mount(host: ExtensionHost, payload: JSONObject, emit: Consumer<String>): Extensions.Component {\n")
		fmt.Fprintf(&b, "        val component = %s(FrameLayout(host.activity()))\n", component)
		b.WriteString("        component.update(payload, emit)\n        return component\n    }\n\n")
		fmt.Fprintf(&b, "    private class %s(private val root: FrameLayout) : Extensions.Component {\n", component)
		b.WriteString("        override fun view(): View = root\n\n")
		b.WriteString("        override fun update(payload: JSONObject, emit: Consumer<String>) {\n")
		if typed {
			fmt.Fprintf(&b, "            @Suppress(\"UNUSED_VARIABLE\")\n            val props = %s.fromJSON(payload)\n", qualified)
			b.WriteString("            // Apply props to root; call emit.accept(\"key\") for an event key the manifest declares.\n")
		} else {
			b.WriteString("            // Decode payload and apply it to root.\n")
		}
		b.WriteString("        }\n\n        override fun suspend() {}\n\n        override fun dispose() {}\n    }\n\n")
	}
	fmt.Fprintf(&b, "    companion object {\n        const val NAME = %s\n    }\n}\n", javaString(manifest.Name))
	return b.String()
}
