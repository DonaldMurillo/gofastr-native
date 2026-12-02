// Package webassets registers compiled extension assets before GoFastr seals its
// behavior manifest. Applications select definitions separately in nativeui.
package webassets

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"sync"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr/core-ui/registry"
)

var modules sync.Map

// collections names the window array and required method for each kind.
var collections = map[extension.Kind][2]string{
	extension.FileKind:      {"__gofastr_file_extension_definitions", "prepare"},
	extension.ComponentKind: {"__gofastr_component_extension_definitions", "mount"},
	extension.ServiceKind:   {"__gofastr_service_extension_definitions", "perform"},
}

// RegistrationError is the prefix of every error the wrapped module throws
// when an adapter registers itself incorrectly.
const RegistrationError = "gofastr extension "

func source(definition extension.Definition) (string, string, error) {
	if _, err := extension.New(definition); err != nil {
		return "", "", err
	}
	return wrap(definition.Manifest, definition.Assets)
}

func wrap(manifestValue extension.Manifest, assets fs.ReadFileFS) (string, string, error) {
	definition := extension.Definition{Manifest: manifestValue}
	content, err := assets.ReadFile(definition.Manifest.WebView.Script)
	if err != nil {
		return "", "", err
	}
	manifest, _ := json.Marshal(definition.Manifest)
	digest := sha256.Sum256(append(manifest, content...))
	name := fmt.Sprintf("gfn-extension-%x", digest[:16])
	capabilities, _ := json.Marshal(definition.Manifest.Capabilities)
	collection := collections[definition.Manifest.EffectiveKind()]
	wrapped := fmt.Sprintf(`(() => {
  const library = %[1]s, collection = %[2]s, method = %[3]s, declared = %[4]s;
  const fail = reason => { throw new Error(%[6]s + library + ' (' + %[7]s + '): ' + reason); };
  const definitions = window[collection] ||= [];
  const before = definitions.length;
  try {
    (() => {
%[5]s
    })();
  } catch (error) {
    fail('the adapter script threw while loading: ' + (error && error.message || error));
  }
  if (definitions.length !== before + 1) fail('the script must push exactly one definition into window.' + collection + '; it pushed ' + (definitions.length - before));
  const adapter = definitions[before];
  if (adapter?.name !== library) fail('the adapter registered the name ' + JSON.stringify(adapter?.name) + ', but the manifest name is ' + JSON.stringify(library));
  if (typeof adapter[method] !== 'function') fail('the adapter has no ' + method + '() method, which this kind of extension needs');
  if (typeof adapter.capabilities !== 'function') fail('the adapter has no capabilities() method');
  if (definitions.slice(0, before).some(item => item.name === library)) fail('another adapter already registered this name');
  const capabilities = adapter.capabilities.bind(adapter);
  adapter.capabilities = () => {
    const facts = capabilities();
    const keys = facts && typeof facts === 'object' ? Object.keys(facts) : [];
    const missing = declared.filter(key => !keys.includes(key)), extra = keys.filter(key => !declared.includes(key));
    if (missing.length || extra.length) fail('capabilities() must report exactly ' + declared.join(', ') + (missing.length ? '; missing ' + missing.join(', ') : '') + (extra.length ? '; not in the manifest: ' + extra.join(', ') : ''));
    const bad = declared.find(key => !['available', 'fallback', 'unavailable'].includes(facts[key]));
    if (bad !== undefined) fail('capabilities() reports ' + JSON.stringify(facts[bad]) + ' for ' + bad + '; use "available", "fallback" or "unavailable"');
    return facts;
  };
  adapter.capabilities();
  ((window.__gofastr ||= {}).loadedModules ||= {})[%[8]s] = true;
})();`, strconv.Quote(definition.Manifest.Name), strconv.Quote(collection[0]), strconv.Quote(collection[1]), capabilities, content,
		strconv.Quote(RegistrationError), strconv.Quote(definition.Manifest.WebView.Script), strconv.Quote(name))
	return name, wrapped, nil
}

// Script returns the content-addressed module name and the wrapped script the
// WebView loads for a library, without registering it. Tools use it to run
// the registration checks outside a browser.
func Script(manifest extension.Manifest, assets fs.ReadFileFS) (string, string, error) {
	if err := manifest.Validate(); err != nil {
		return "", "", err
	}
	if !manifest.HasWebView() {
		return "", "", errors.New("extension: no WebView adapter")
	}
	return wrap(manifest, assets)
}

// Register belongs in the extension library's package init, never app startup
// after another host has already built its immutable behavior manifest.
//
// A library without a WebView adapter is validated and otherwise ignored.
func Register(definition extension.Definition) {
	if !definition.Manifest.HasWebView() {
		if _, err := extension.New(definition); err != nil {
			panic(err)
		}
		return
	}
	name, wrapped, err := source(definition)
	if err != nil {
		panic(err)
	}
	registry.RegisterBehavior(name, wrapped, registry.OnRequest())
	modules.Store(name, true)
}

// Module resolves an already registered, content-addressed bundled adapter.
func Module(definition extension.Definition) (string, error) {
	name, _, err := source(definition)
	if err != nil {
		return "", err
	}
	if _, exists := modules.Load(name); !exists {
		return "", errors.New("extension: register WebView assets at library package init")
	}
	return name, nil
}
