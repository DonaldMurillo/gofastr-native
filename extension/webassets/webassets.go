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

// ScriptThrew starts the reason when the adapter script itself threw while
// loading, rather than registering itself incorrectly.
const ScriptThrew = "the adapter script threw while loading: "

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
	// The adapter script runs inside the inner function, so every wrapper
	// name it could see is prefixed to stay out of its way.
	wrapped := fmt.Sprintf(`(() => {
  const __gfn_library = %[1]s, __gfn_collection = %[2]s, __gfn_method = %[3]s, __gfn_declared = %[4]s;
  const __gfn_fail = reason => { throw new Error(%[6]s + __gfn_library + ' (' + %[7]s + '): ' + reason); };
  const __gfn_definitions = window[__gfn_collection] ||= [];
  const __gfn_before = __gfn_definitions.length;
  try {
    (() => {
%[5]s
    })();
  } catch (error) {
    __gfn_fail(%[9]s + (error && error.message || error));
  }
  if (__gfn_definitions.length !== __gfn_before + 1) __gfn_fail('the script must push exactly one definition into window.' + __gfn_collection + '; it pushed ' + (__gfn_definitions.length - __gfn_before));
  const __gfn_adapter = __gfn_definitions[__gfn_before];
  if (__gfn_adapter?.name !== __gfn_library) __gfn_fail('the adapter registered the name ' + JSON.stringify(__gfn_adapter?.name) + ', but the manifest name is ' + JSON.stringify(__gfn_library));
  if (typeof __gfn_adapter[__gfn_method] !== 'function') __gfn_fail('the adapter has no ' + __gfn_method + '() method, which this kind of extension needs');
  if (typeof __gfn_adapter.capabilities !== 'function') __gfn_fail('the adapter has no capabilities() method');
  if (__gfn_definitions.slice(0, __gfn_before).some(item => item.name === __gfn_library)) __gfn_fail('another adapter already registered this name');
  const __gfn_capabilities = __gfn_adapter.capabilities.bind(__gfn_adapter);
  __gfn_adapter.capabilities = () => {
    const facts = __gfn_capabilities();
    const keys = facts && typeof facts === 'object' ? Object.keys(facts) : [];
    const missing = __gfn_declared.filter(key => !keys.includes(key)), extra = keys.filter(key => !__gfn_declared.includes(key));
    if (missing.length || extra.length) __gfn_fail('capabilities() must report exactly ' + __gfn_declared.join(', ') + (missing.length ? '; missing ' + missing.join(', ') : '') + (extra.length ? '; not in the manifest: ' + extra.join(', ') : ''));
    const bad = __gfn_declared.find(key => !['available', 'fallback', 'unavailable'].includes(facts[key]));
    if (bad !== undefined) __gfn_fail('capabilities() reports ' + JSON.stringify(facts[bad]) + ' for ' + bad + '; use "available", "fallback" or "unavailable"');
    return facts;
  };
  __gfn_adapter.capabilities();
  ((window.__gofastr ||= {}).loadedModules ||= {})[%[8]s] = true;
})();`, strconv.Quote(definition.Manifest.Name), strconv.Quote(collection[0]), strconv.Quote(collection[1]), capabilities, content,
		strconv.Quote(RegistrationError), strconv.Quote(definition.Manifest.WebView.Script), strconv.Quote(name), strconv.Quote(ScriptThrew))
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
