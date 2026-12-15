// Package extgen generates Swift and Java wire types from the Go structs an
// extension library already uses for its payloads, so adapters decode the
// same JSON the Go side encodes without hand-copied structs.
//
// Generate reads one Go package directory with go/parser; it does not build
// or import the package. It starts from Config.Types, or from every struct
// whose doc comment has a "//gofastr:extgen" line, or, when no struct has
// one, from every exported struct. Structs those reference in the same
// package are included.
//
// Field types map as follows:
//
//	Go                Swift            Java
//	string            String           String
//	bool              Bool             boolean
//	int, int64        Int, Int64       long
//	int32             Int32            int
//	float32, float64  Float, Double    float, double
//	[]T               [T]              List<T>
//	map[string]T      [String: T]      Map<String, T>
//	*T                T?               boxed T, null when absent
//	struct S          S                S
//
// Named types in the package with one of these as underlying type, such as
// "type Operation string", map as that type. Any other type (channels,
// functions, interfaces, []byte, fixed arrays, unsigned integers, types
// from other packages, embedded or anonymous structs) is an error that
// names the field.
//
// A field is optional (Swift Optional, Java boxed and nullable) when it is a
// pointer or its json tag has omitempty or omitzero. A required slice or map
// decodes a missing or null value as empty, matching Go's encoding of a nil
// slice or map.
package extgen

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Directive marks a struct for generation when Config.Types is empty.
const Directive = "//gofastr:extgen"

// Language selects a generated source language.
type Language string

const (
	Swift Language = "swift"
	Java  Language = "java"
)

// Config describes one generation run.
type Config struct {
	// Dir is the Go package directory.
	Dir string
	// Types lists the root struct names. Empty means every struct with a
	// Directive line in its doc comment, or every exported struct if none has.
	Types []string
	// Languages defaults to Swift and Java.
	Languages []Language
	// Namespace names the Swift enum and the Java class that hold the
	// generated types. It defaults to the Go package name in UpperCamelCase
	// followed by "Wire", such as WalletWire.
	Namespace string
	// JavaPackage defaults to the package of the manifest's Android factory,
	// or dev.gofastr.nativeui when there is no manifest or the factory is a
	// simple class name.
	JavaPackage string
	// Skeleton also returns adapter skeletons for a service or component
	// extension. It needs a manifest in Dir. The skeleton decodes Request
	// (service) or Props (component) when the package defines it.
	Skeleton bool
}

// File is one generated source file.
type File struct {
	// Name is the file name relative to the output directory.
	Name     string
	Language Language
	Content  []byte
	// Skeleton marks a starting point for hand-written code: write it only
	// when the file does not exist, and never compare it in a check.
	Skeleton bool
}

// Generate parses cfg.Dir and returns the generated files, sorted by name.
func Generate(cfg Config) ([]File, error) {
	languages := cfg.Languages
	if len(languages) == 0 {
		languages = []Language{Swift, Java}
	}
	for _, language := range languages {
		if language != Swift && language != Java {
			return nil, fmt.Errorf("extgen: unknown language %q; use swift or java", language)
		}
	}
	pkg, err := load(cfg.Dir, cfg.Types)
	if err != nil {
		return nil, err
	}
	manifest, hasManifest, err := readManifest(cfg.Dir)
	if err != nil {
		return nil, err
	}
	namespace := cfg.Namespace
	if namespace == "" {
		namespace = upperCamel(pkg.name) + "Wire"
	}
	if !namespacePattern.MatchString(namespace) || reservedTypeNames[namespace] {
		return nil, fmt.Errorf("extgen: namespace %q must be an UpperCamelCase identifier that is not a Swift or Java built-in type", namespace)
	}
	for _, s := range pkg.structs {
		if s.name == namespace {
			return nil, fmt.Errorf("extgen: namespace %q has the same name as a generated type; pass another namespace", namespace)
		}
	}
	javaPackage := cfg.JavaPackage
	if javaPackage == "" {
		javaPackage = "dev.gofastr.nativeui"
		if hasManifest && manifest.Android != nil {
			if index := strings.LastIndexByte(manifest.Android.Factory, '.'); index > 0 {
				javaPackage = manifest.Android.Factory[:index]
			}
		}
	}
	if !javaPackagePattern.MatchString(javaPackage) {
		return nil, fmt.Errorf("extgen: invalid Java package %q", javaPackage)
	}
	g := &generator{pkg: pkg, namespace: namespace, javaPackage: javaPackage}
	var files []File
	for _, language := range languages {
		switch language {
		case Swift:
			files = append(files, File{Name: namespace + ".swift", Language: Swift, Content: g.swift()})
		case Java:
			files = append(files, File{Name: namespace + ".java", Language: Java, Content: g.java()})
		}
	}
	if cfg.Skeleton {
		if !hasManifest {
			return nil, fmt.Errorf("extgen: adapter skeletons need %s in %s", extension.ManifestName, cfg.Dir)
		}
		skeletons, err := g.skeletons(manifest, languages)
		if err != nil {
			return nil, err
		}
		for _, skeleton := range skeletons {
			for _, file := range files {
				if file.Name == skeleton.Name {
					return nil, fmt.Errorf("extgen: adapter skeleton %s has the same name as the generated types; pass another namespace", skeleton.Name)
				}
			}
		}
		files = append(files, skeletons...)
	}
	sort.Slice(files, func(first, second int) bool { return files[first].Name < files[second].Name })
	return files, nil
}

func readManifest(dir string) (extension.Manifest, bool, error) {
	content, err := os.ReadFile(filepath.Join(dir, extension.ManifestName))
	if errors.Is(err, os.ErrNotExist) {
		return extension.Manifest{}, false, nil
	}
	if err != nil {
		return extension.Manifest{}, false, err
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		return manifest, false, fmt.Errorf("extgen: %s: %w", extension.ManifestName, err)
	}
	return manifest, true, nil
}

var (
	namespacePattern   = regexp.MustCompile(`^[A-Z][A-Za-z0-9]{0,63}$`)
	javaPackagePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}(\.[a-z][a-z0-9_]{0,39}){0,7}$`)
	// jsonKeyPattern holds the characters encoding/json accepts in a tag
	// name; it uses the Go field name for any other tag.
	jsonKeyPattern = regexp.MustCompile(`^[A-Za-z0-9!#$%&()*+\-./:;<=>?@\[\]^_{|}~ ]+$`)
)

// reservedTypeNames are names a generated type may not take, because the
// generated Swift or Java refers to the built-in type of that name.
var reservedTypeNames = map[string]bool{
	"Any": true, "Array": true, "Bool": true, "Boolean": true, "Codable": true, "CodingKey": true, "CodingKeys": true,
	"Data": true, "Decodable": true, "Decoder": true, "Dictionary": true, "Double": true, "Encodable": true,
	"Encoder": true, "Equatable": true, "Float": true, "Int": true, "Int32": true, "Int64": true, "Integer": true,
	"Iterator": true, "JSONArray": true, "JSONDecoder": true, "JSONEncoder": true, "JSONException": true,
	"JSONObject": true, "LinkedHashMap": true, "ArrayList": true, "List": true, "Long": true, "Map": true,
	"Number": true, "Object": true, "Optional": true, "Self": true, "String": true, "Type": true, "UTF8": true,
}

type kind int

const (
	kString kind = iota
	kBool
	kInt
	kInt32
	kInt64
	kFloat32
	kFloat64
	kList
	kMap
	kStruct
)

// typeRef is a resolved field type.
type typeRef struct {
	kind     kind
	elem     *typeRef // kList, kMap
	name     string   // kStruct
	nullable bool     // reached through a pointer
}

type field struct {
	goName   string
	key      string
	ref      *typeRef
	optional bool
}

type structType struct {
	name   string
	fields []field
}

type pkgModel struct {
	name    string
	structs []*structType // sorted by name
}

func (p *pkgModel) has(name string) bool {
	return slices.ContainsFunc(p.structs, func(s *structType) bool { return s.name == name })
}

type loader struct {
	fset    *token.FileSet
	specs   map[string]*ast.TypeSpec
	marked  []string
	done    map[string]*structType
	queue   []string
	pending map[string]bool
}

// load parses the package's non-test Go files and resolves the root structs
// and every struct they reach.
func load(dir string, roots []string) (*pkgModel, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	l := &loader{fset: token.NewFileSet(), specs: map[string]*ast.TypeSpec{}, done: map[string]*structType{}, pending: map[string]bool{}}
	pkgName := ""
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(l.fset, filepath.Join(dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if pkgName == "" {
			pkgName = file.Name.Name
		} else if file.Name.Name != pkgName {
			return nil, fmt.Errorf("extgen: %s has packages %s and %s", dir, pkgName, file.Name.Name)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				typeSpec := spec.(*ast.TypeSpec)
				if _, duplicate := l.specs[typeSpec.Name.Name]; duplicate {
					return nil, fmt.Errorf("extgen: type %s is declared more than once (build-tagged variants are not supported)", typeSpec.Name.Name)
				}
				l.specs[typeSpec.Name.Name] = typeSpec
				doc := typeSpec.Doc
				if doc == nil && len(gen.Specs) == 1 {
					doc = gen.Doc
				}
				if _, isStruct := typeSpec.Type.(*ast.StructType); isStruct && hasDirective(doc) {
					l.marked = append(l.marked, typeSpec.Name.Name)
				}
			}
		}
	}
	if pkgName == "" {
		return nil, fmt.Errorf("extgen: no Go files in %s", dir)
	}
	switch {
	case len(roots) > 0:
	case len(l.marked) > 0:
		roots = l.marked
	default:
		for name, spec := range l.specs {
			if _, isStruct := spec.Type.(*ast.StructType); isStruct && ast.IsExported(name) {
				roots = append(roots, name)
			}
		}
		if len(roots) == 0 {
			return nil, fmt.Errorf("extgen: package %s has no exported structs", pkgName)
		}
	}
	roots = slices.Clone(roots)
	slices.Sort(roots)
	for _, root := range roots {
		spec, exists := l.specs[root]
		if !exists {
			return nil, fmt.Errorf("extgen: package %s has no type %s", pkgName, root)
		}
		if _, isStruct := spec.Type.(*ast.StructType); !isStruct {
			return nil, fmt.Errorf("extgen: %s is not a struct type", root)
		}
		l.enqueue(root)
	}
	for len(l.queue) > 0 {
		name := l.queue[0]
		l.queue = l.queue[1:]
		s, err := l.structType(name)
		if err != nil {
			return nil, err
		}
		l.done[name] = s
	}
	model := &pkgModel{name: pkgName}
	for _, s := range l.done {
		model.structs = append(model.structs, s)
	}
	sort.Slice(model.structs, func(first, second int) bool { return model.structs[first].name < model.structs[second].name })
	if err := checkCycles(model); err != nil {
		return nil, err
	}
	return model, nil
}

func hasDirective(doc *ast.CommentGroup) bool {
	if doc == nil {
		return false
	}
	for _, comment := range doc.List {
		if strings.TrimSpace(comment.Text) == Directive {
			return true
		}
	}
	return false
}

func (l *loader) enqueue(name string) {
	if !l.pending[name] {
		l.pending[name] = true
		l.queue = append(l.queue, name)
	}
}

func (l *loader) structType(name string) (*structType, error) {
	spec := l.specs[name]
	if spec.TypeParams != nil {
		return nil, fmt.Errorf("extgen: %s: generic types are not supported", name)
	}
	if reservedTypeNames[name] {
		return nil, fmt.Errorf("extgen: %s: the name clashes with a Swift or Java built-in type; rename the Go type", name)
	}
	node := spec.Type.(*ast.StructType)
	s := &structType{name: name}
	keys, properties := map[string]bool{}, map[string]string{}
	for _, astField := range node.Fields.List {
		tag := ""
		if astField.Tag != nil {
			unquoted, err := strconv.Unquote(astField.Tag.Value)
			if err != nil {
				return nil, fmt.Errorf("extgen: %s: invalid struct tag %s", name, astField.Tag.Value)
			}
			tag = reflect.StructTag(unquoted).Get("json")
		}
		if len(astField.Names) == 0 {
			if tag == "-" {
				continue
			}
			return nil, fmt.Errorf("extgen: %s: embedded field %s is not supported; give it a field name", name, exprString(astField.Type))
		}
		for _, ident := range astField.Names {
			if !ident.IsExported() || tag == "-" {
				continue
			}
			where := name + "." + ident.Name
			key, options, _ := strings.Cut(tag, ",")
			if key == "" || !jsonKeyPattern.MatchString(key) {
				key = ident.Name
			}
			optional := false
			for _, option := range strings.Split(options, ",") {
				switch option {
				case "omitempty", "omitzero":
					optional = true
				case "string":
					return nil, fmt.Errorf("extgen: %s: the json \",string\" option is not supported", where)
				}
			}
			ref, err := l.resolve(astField.Type, where, map[string]bool{})
			if err != nil {
				return nil, err
			}
			if ref.nullable {
				optional = true
			}
			if keys[key] {
				return nil, fmt.Errorf("extgen: %s: json key %q is used twice", where, key)
			}
			keys[key] = true
			property := lowerCamel(ident.Name)
			if other, taken := properties[property]; taken {
				return nil, fmt.Errorf("extgen: %s: fields %s and %s both map to property %s", name, other, ident.Name, property)
			}
			properties[property] = ident.Name
			s.fields = append(s.fields, field{goName: ident.Name, key: key, ref: ref, optional: optional})
		}
	}
	return s, nil
}

// resolve maps a field type expression. seen guards named non-struct types
// that refer to themselves.
func (l *loader) resolve(expr ast.Expr, where string, seen map[string]bool) (*typeRef, error) {
	switch node := expr.(type) {
	case *ast.ParenExpr:
		return l.resolve(node.X, where, seen)
	case *ast.Ident:
		if spec, local := l.specs[node.Name]; local {
			if _, isStruct := spec.Type.(*ast.StructType); isStruct {
				if spec.TypeParams != nil {
					return nil, fmt.Errorf("extgen: %s: generic type %s is not supported", where, node.Name)
				}
				l.enqueue(node.Name)
				return &typeRef{kind: kStruct, name: node.Name}, nil
			}
			if seen[node.Name] {
				return nil, fmt.Errorf("extgen: %s: type %s refers to itself", where, node.Name)
			}
			seen[node.Name] = true
			if spec.TypeParams != nil {
				return nil, fmt.Errorf("extgen: %s: generic type %s is not supported", where, node.Name)
			}
			return l.resolve(spec.Type, where+" ("+node.Name+")", seen)
		}
		switch node.Name {
		case "string":
			return &typeRef{kind: kString}, nil
		case "bool":
			return &typeRef{kind: kBool}, nil
		case "int":
			return &typeRef{kind: kInt}, nil
		case "int32":
			return &typeRef{kind: kInt32}, nil
		case "int64":
			return &typeRef{kind: kInt64}, nil
		case "float32":
			return &typeRef{kind: kFloat32}, nil
		case "float64":
			return &typeRef{kind: kFloat64}, nil
		case "any":
			return nil, fmt.Errorf("extgen: %s: any is not supported; use a named struct", where)
		}
		return nil, fmt.Errorf("extgen: %s: type %s is not supported; use string, bool, int, int32, int64, float32, float64, a slice, map[string]T, a pointer or a struct in this package", where, node.Name)
	case *ast.StarExpr:
		ref, err := l.resolve(node.X, where, seen)
		if err != nil {
			return nil, err
		}
		copied := *ref
		copied.nullable = true
		return &copied, nil
	case *ast.ArrayType:
		if node.Len != nil {
			return nil, fmt.Errorf("extgen: %s: fixed-size arrays are not supported; use a slice", where)
		}
		if ident, ok := node.Elt.(*ast.Ident); ok && (ident.Name == "byte" || ident.Name == "uint8") && l.specs[ident.Name] == nil {
			return nil, fmt.Errorf("extgen: %s: []byte is not supported; use a base64 string field", where)
		}
		elem, err := l.resolve(node.Elt, where+"[]", copySeen(seen))
		if err != nil {
			return nil, err
		}
		return &typeRef{kind: kList, elem: elem}, nil
	case *ast.MapType:
		key, err := l.resolve(node.Key, where+" key", copySeen(seen))
		if err != nil || key.kind != kString || key.nullable {
			return nil, fmt.Errorf("extgen: %s: map keys must be strings", where)
		}
		elem, err := l.resolve(node.Value, where+"[key]", copySeen(seen))
		if err != nil {
			return nil, err
		}
		return &typeRef{kind: kMap, elem: elem}, nil
	case *ast.SelectorExpr:
		return nil, fmt.Errorf("extgen: %s: type %s from another package is not supported; declare the wire shape in this package", where, exprString(node))
	case *ast.InterfaceType:
		return nil, fmt.Errorf("extgen: %s: interface types are not supported; use a named struct", where)
	case *ast.ChanType:
		return nil, fmt.Errorf("extgen: %s: channels are not supported", where)
	case *ast.FuncType:
		return nil, fmt.Errorf("extgen: %s: functions are not supported", where)
	case *ast.StructType:
		return nil, fmt.Errorf("extgen: %s: anonymous structs are not supported; declare a named struct", where)
	case *ast.IndexExpr, *ast.IndexListExpr:
		return nil, fmt.Errorf("extgen: %s: generic types are not supported", where)
	}
	return nil, fmt.Errorf("extgen: %s: type %s is not supported", where, exprString(expr))
}

func copySeen(seen map[string]bool) map[string]bool {
	copied := make(map[string]bool, len(seen))
	for name := range seen {
		copied[name] = true
	}
	return copied
}

func exprString(expr ast.Expr) string {
	switch node := expr.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		return exprString(node.X) + "." + node.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(node.X)
	}
	return fmt.Sprintf("%T", expr)
}

// checkCycles rejects a struct that contains itself through struct or
// pointer fields: a Swift struct cannot hold its own type. Slices and maps
// break the cycle.
func checkCycles(model *pkgModel) error {
	edges := map[string][]string{}
	for _, s := range model.structs {
		for _, f := range s.fields {
			if f.ref.kind == kStruct {
				edges[s.name] = append(edges[s.name], f.ref.name)
			}
		}
	}
	state := map[string]int{}
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		switch state[name] {
		case 1:
			return fmt.Errorf("extgen: %s contains itself through %s; use a slice for recursive data", name, strings.Join(append(path, name), " -> "))
		case 2:
			return nil
		}
		state[name] = 1
		for _, next := range edges[name] {
			if err := visit(next, append(path, name)); err != nil {
				return err
			}
		}
		state[name] = 2
		return nil
	}
	for _, s := range model.structs {
		if err := visit(s.name, nil); err != nil {
			return err
		}
	}
	return nil
}

// lowerCamel turns a Go field name into a property name: ID -> id,
// TokenJSON -> tokenJSON, HTTPStatus -> httpStatus.
func lowerCamel(name string) string {
	runes := []rune(name)
	upper := 0
	for upper < len(runes) && unicode.IsUpper(runes[upper]) {
		upper++
	}
	switch {
	case upper == 0:
		return name
	case upper == len(runes):
		return strings.ToLower(name)
	case upper > 1 && unicode.IsLower(runes[upper]):
		upper-- // keep the capital that starts the next word
	}
	return strings.ToLower(string(runes[:upper])) + string(runes[upper:])
}

// upperCamel turns a Go package name such as wallet or ble_scan into
// Wallet or BleScan.
func upperCamel(name string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' }) {
		runes := []rune(part)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}
