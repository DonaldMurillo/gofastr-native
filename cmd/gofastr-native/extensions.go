package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

type compiledExtension struct {
	manifest   extension.Manifest
	directory  string
	importPath string
}

func discoverExtensions(r *runner, packagePath string) ([]compiledExtension, error) {
	return discoverPlatformExtensions(r, packagePath, "ios")
}

// discoverAllExtensions returns the extensions in either the iOS or Android dependency graph.
func discoverAllExtensions(r *runner, packagePath string) ([]compiledExtension, error) {
	var result []compiledExtension
	seen := map[string]bool{}
	for _, target := range []string{"ios", "android"} {
		definitions, err := discoverGraph(r, packagePath, target)
		if err != nil {
			return nil, err
		}
		for _, d := range definitions {
			if !seen[d.directory] {
				seen[d.directory] = true
				result = append(result, d)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].manifest.Name < result[j].manifest.Name })
	return result, nil
}

func discoverTargetExtensions(r *runner, packagePath, target, desc string) ([]compiledExtension, error) {
	if packagePath == "" || strings.HasPrefix(packagePath, "-") {
		return nil, errors.New("--pkg must name a Go package, not a go list flag")
	}
	probe := *r
	probe.env = append(append([]string(nil), r.env...), "GOOS="+target, "GOARCH=arm64", "CGO_ENABLED=1")
	content, err := probe.outputBytes(desc, nil, "go", "list", "-deps", "-json", packagePath)
	r.step = probe.step
	if err != nil {
		return nil, err
	}
	return discoverExtensionManifests(content)
}

func discoverGraph(r *runner, packagePath, target string) ([]compiledExtension, error) {
	return discoverTargetExtensions(r, packagePath, target, "discover compiled native extensions ("+target+")")
}

// assetDir reads a library's assets through extensionAsset's bounds.
type assetDir string

func (directory assetDir) ReadFile(name string) ([]byte, error) {
	return extensionAsset(string(directory), name, 512*1024)
}

func (directory assetDir) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
}

func discoverPlatformExtensions(r *runner, packagePath, target string) ([]compiledExtension, error) {
	definitions, err := discoverTargetExtensions(r, packagePath, target, "discover compiled native extensions")
	if err != nil || target != "ios" {
		return definitions, err
	}
	kept := definitions[:0]
	for _, d := range definitions {
		if d.manifest.HasIOS() {
			kept = append(kept, d)
		}
	}
	return kept, nil
}

func discoverExtensionManifests(content []byte) ([]compiledExtension, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	var directories []string
	importPaths := map[string]string{}
	for {
		var dep struct{ Dir, ImportPath string }
		if err := decoder.Decode(&dep); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode compiled dependency graph: %w", err)
		}
		if dep.Dir != "" {
			directories = append(directories, dep.Dir)
			importPaths[dep.Dir] = dep.ImportPath
		}
	}
	sort.Strings(directories)
	var result []compiledExtension
	seen, capabilities, factories := map[string]string{}, map[string]string{}, map[string]string{}
	for _, directory := range directories {
		path := filepath.Join(directory, extension.ManifestName)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		raw, err := extensionAsset(directory, extension.ManifestName, extension.MaxPayload)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		manifest, err := extension.ParseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if prev, exists := seen[manifest.Name]; exists {
			return nil, fmt.Errorf("%s: extension identity %q also declared in %s; use distinct versioned names", path, manifest.Name, prev)
		}
		if prev, exists := factories[manifest.IOS.Factory]; exists && manifest.HasIOS() {
			return nil, fmt.Errorf("%s: Swift factory %q also owned by %s; rename one factory and its manifest entry", path, manifest.IOS.Factory, prev)
		}
		if len(result) >= 16 {
			return nil, fmt.Errorf("%s: compiled extension limit is 16; remove unused extension imports", path)
		}
		seen[manifest.Name] = path
		if manifest.HasIOS() {
			factories[manifest.IOS.Factory] = manifest.Name
		}
		for _, capName := range manifest.Capabilities {
			if prev, exists := capabilities[capName]; exists {
				return nil, fmt.Errorf("%s: capability %q also owned by %s; each capability must have one compiled owner", path, capName, prev)
			}
			capabilities[capName] = manifest.Name
		}
		assets := append([]string(nil), manifest.IOS.Sources...)
		if manifest.HasWebView() {
			assets = append(assets, manifest.WebView.Script)
		}
		if manifest.Android != nil {
			assets = append(assets, manifest.Android.Sources...)
		}
		for _, source := range assets {
			if _, err := extensionAsset(directory, source, 512*1024); err != nil {
				return nil, fmt.Errorf("%s: asset %q for %s: %w; bundle a nonempty regular asset (at most 512 KiB) without symlinks", path, source, manifest.Name, err)
			}
		}
		result = append(result, compiledExtension{manifest, directory, importPaths[directory]})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].manifest.Name < result[j].manifest.Name })
	return result, nil
}

func extensionAsset(directory, name string, limit int64) ([]byte, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") {
		return nil, errors.New("extension asset path must be package-relative")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readRegularAsset(root, name, limit)
}

// Open through a directory handle so a renamed path cannot redirect the
// read outside it. Reject symlinks even when they point inside the root.
func readRegularAsset(root *os.Root, name string, limit int64) ([]byte, error) {
	if limit <= 0 || limit > 64<<20 {
		return nil, errors.New("invalid asset size limit")
	}
	path, err := filepath.Localize(name)
	if err != nil {
		return nil, err
	}
	for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
		part, err := root.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !part.IsDir() {
			return nil, errors.New("asset directory must not be a symlink")
		}
	}
	info, err := root.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("asset must be a regular file")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("asset changed while opening")
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(content) == 0 || int64(len(content)) > limit {
		return nil, errors.New("asset is empty or exceeds its bound")
	}
	return content, nil
}

func copyIOSExtensions(r *runner, definitions []compiledExtension, directory string) ([]string, error) {
	definitions = append([]compiledExtension(nil), definitions...)
	sort.Slice(definitions, func(i, j int) bool { return definitions[i].manifest.Name < definitions[j].manifest.Name })
	var sources, fileFactories, componentFactories, serviceFactories, guards []string
	for _, d := range definitions {
		switch d.manifest.Kind {
		case extension.ComponentKind:
			componentFactories = append(componentFactories, d.manifest.IOS.Factory+".self")
		case extension.ServiceKind:
			serviceFactories = append(serviceFactories, d.manifest.IOS.Factory+".self")
		default:
			fileFactories = append(fileFactories, d.manifest.IOS.Factory+".self")
		}
		var capabilities []string
		for _, c := range d.manifest.Capabilities {
			capabilities = append(capabilities, strconv.Quote(c))
		}
		guards = append(guards, "        precondition("+d.manifest.IOS.Factory+".name == "+strconv.Quote(d.manifest.Name)+")\n",
			"        precondition(Set("+d.manifest.IOS.Factory+".capabilities().keys) == Set(["+strings.Join(capabilities, ", ")+"]))\n")
		digest := sha256.Sum256([]byte(d.manifest.Name))
		for index, source := range d.manifest.IOS.Sources {
			dst := filepath.Join(directory, fmt.Sprintf("ext-%x-%d.swift", digest[:8], index))
			if err := r.do("copy compiled extension "+d.manifest.Name+" "+source, func() error {
				content, err := extensionAsset(d.directory, source, 512*1024)
				if err != nil {
					return err
				}
				return projectfs.WriteOwnerOnly(dst, content)
			}); err != nil {
				return nil, err
			}
			sources = append(sources, dst)
		}
	}
	catalog := filepath.Join(directory, "GofastrCompiledExtensions.swift")
	if err := r.do("generate the compiled extension factory catalog", func() error {
		return projectfs.WriteOwnerOnly(catalog, []byte("enum GofastrCompiledExtensions {\n    static func install() {\n"+strings.Join(guards, "")+"        MobileFileExtensions.install(["+strings.Join(fileFactories, ", ")+"])\n        MobileComponentExtensions.install(["+strings.Join(componentFactories, ", ")+"])\n        MobileServiceExtensions.install(["+strings.Join(serviceFactories, ", ")+"])\n    }\n}\n"))
	}); err != nil {
		return nil, err
	}
	return append(sources, catalog), nil
}
