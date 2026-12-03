# Plugins

A plugin adds a whole feature to an app built with Go screens (`nativeui`):
its own screens, actions on screens it does not own, middleware around every
action, start and stop hooks, and the native code it needs. An app adds a
plugin with one line, and a plugin is an ordinary Go module, so it can live in
your repository or anyone else's.

Plugins are compiled into the app. Phones cannot load code at run time: Go's
`plugin` package does not work on iOS or Android, and both app stores forbid
downloading executable code. A plugin's native Swift, Java and JavaScript come
from the [extensions](extension-api.md) it selects, and the build compiles
them because the plugin imports them.

For a gofastr web app hosted in the WebView (see
[WebView hosting](webview-hosting.md)), use gofastr's own
`framework.Plugin`. This page is about apps whose screens are defined in Go.

## Add a plugin to an app

An app made by `gofastr-native init` lists its plugins in `screens/plugins.go`:

```go
var Plugins = []nativeui.Plugin{
	feedback.New(feedback.Options{AttachTo: "/items"}),
}
```

Any other app builds with `nativeui.Build` and calls `App.Start` and
`App.Stop` from its bind package's `Start` and `Stop`:

```go
app, err := nativeui.Build(nativeui.Config{
	Root:       "/items",
	Routes:     routes,
	Extensions: []extension.Definition{media.Definition()},
	Plugins:    []nativeui.Plugin{feedback.New(feedback.Options{AttachTo: "/items"})},
})
```

`Build` fails, naming both owners, when two parts claim the same route,
action or continuation, when a plugin attaches to a route that does not
exist, when a plugin is registered twice, when a dependency is missing or
cyclic, and when two parts select different definitions of one extension.
Selecting the same extension from several places is fine.

## Write a plugin

```sh
gofastr-native plugin init --name example.feedback --out ./feedback
go mod tidy
go test ./feedback
```

The module must require gofastr-native. The generated package has a working
plugin and a test that runs it inside an app through `nativeuitest`.

A plugin has a name and an `Init` that declares what it contributes:

```go
type Plugin interface {
	Name() string
	Init(*nativeui.Builder) error
}
```

| Builder call | Hooks into |
|---|---|
| `Routes(routes...)` | New screens, with their actions and continuations. Plugin routes come after the app's own, in plugin order. |
| `Extend(path, RouteExtension{...})` | A route someone else registered: add `Actions`, `Presentations`, `Files` and `Services` handlers, and `Decorate` its rendered screen (add toolbar actions, components or text). An ID the route already has is a conflict. |
| `Extend(nativeui.AllRoutes, RouteExtension{Decorate: ...})` | Decorate every screen. It cannot add handlers. |
| `UseAction(func(ActionInfo, Handle) Handle)` | Wrap every action in the app, the app's and other plugins'. `ActionInfo` names the route, the action and its owner. The first registered middleware is the outermost. |
| `Extensions(definitions...)` | Select compiled native extensions: file pickers, components and device services, with their Swift, Java and JavaScript. |
| `OnStart(func(ctx) error)`, `OnStop(...)` | Run when the host calls `App.Start` and `App.Stop`. Starts run in dependency order and stops in reverse. If a start fails, the plugins already started are stopped. |

A decorator that adds an action must also add its handler with `Extend` on
the same route, and a component it adds needs its extension selected; the
screen fails to render otherwise, as the route's own screen would.

To run after other plugins, implement `PluginDependencies`:

```go
func (*plugin) Requires() []string { return []string{"example.accounts"} }
```

Plugins initialise and start in dependency order, and otherwise in the order
the app lists them.

## Test a plugin

The generated test builds a small app around the plugin and drives it with
`nativeui/nativeuitest`, through the same protocol a renderer uses:

```go
app, err := nativeui.Build(nativeui.Config{Root: "/home", Routes: []nativeui.Route{home},
	Plugins: []nativeui.Plugin{New(Options{AttachTo: "/home"})}})
session := nativeuitest.Open(t, app, "/home", "android")
reply := session.Action(OpenAction, nil)
```

For a plugin that brings native code, also run
`gofastr-native extension check --pkg ./yourapp --java` in an app that uses it:
it finds the plugin's extensions through the import graph.

## What a plugin cannot do

- Change the renderers themselves. Native behaviour comes through
  [extensions](extension-api.md): components, file pickers and device
  services.
- Replace another part's route, action or continuation. Conflicts fail at
  build time rather than one silently winning.
- Wrap screen rendering of routes it does not decorate, or wrap presentation,
  file and service continuations with middleware. Only actions have
  middleware.
- Load or update code after the app is installed.
