package ios

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/links"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestWebLinksSwiftContracts(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	app, err := nativeui.New("/",
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Root", Text: "Home"}, nil
		}},
		nativeui.Route{Path: "/notes/{id}", Screen: func(_ context.Context, request nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Note " + request.Params["id"], Text: request.Values["tag"] + " note"}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	screens := map[string]string{}
	for _, route := range []string{"/", "/notes/1", "/notes/1?tag=work%20now", "/missing"} {
		encoded, err := app.RenderJSON(t.Context(), route, "{}")
		if route == "/missing" {
			if !errors.Is(err, nativeui.ErrScreenNotFound) {
				t.Fatalf("Go render of %q = %v", route, err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		screens[route] = encoded
	}
	request := nativeui.ServiceRequest{ID: "web", OpenURL: &links.Open{URL: "https://example.org/help?topic=links"}}
	fixture, err := json.Marshal(map[string]any{"request": request, "screens": screens})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "web-links.json")
	if err := os.WriteFile(path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "web-link-checks", "import Foundation\n"+draftDTOs(t)+webLinkChecks,
		"web link checks do not compile", "web link handoff or route admission regression", sources, []string{path})
}

const webLinkChecks = `
@main
enum WebLinkChecks {
    struct Fixture: Decodable {
        let request: MobileServiceRequest
        let screens: [String: String]
    }

    static func main() throws {
        let decoder = JSONDecoder()
        let fixture = try decoder.decode(Fixture.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        try fixture.request.validate()
        for accepted in [false, true] {
            var finishOpen: ((Bool) -> Void)?
            var results: [String] = []
            fixture.request.openURL!.perform(open: { target, callback in
                precondition(target.absoluteString == "https://example.org/help?topic=links" && finishOpen == nil)
                finishOpen = callback
            }, completion: { results.append($0.status) })
            precondition(results.isEmpty, "handoff must wait for the system callback")
            finishOpen!(accepted)
            precondition(results == [accepted ? "completed" : "failed"])
        }
        for url in ["http://localhost:8080/help", "https://127.0.0.1/", "http://[::1]:8080/", "https://xn--bcher-kva.example"] {
            try MobileOpenURLRequest(url: url).validate()
        }
        for url in [
            "/notes/1", "file:///notes/1", "https:///notes/1", "https://user:secret@example.org",
            "https://example.org:", "https://example.org:0", "https://example.org:65536", "https://[a]",
            "https://bad_host.org/", "https://%65xample.org", "https://bücher.example",
            "https://example.org/%xx", "https://example.org/a b", "https://example.org/a\\b",
            "https://example.org/" + String(repeating: "x", count: 2048)
        ] {
            MobileOpenURLRequest(url: url).perform(open: { _, _ in
                preconditionFailure("invalid URL was handed off: \(url)")
            }, completion: { precondition($0.status == "failed") })
        }
        let both = Data(#"{"id":"two","openURL":{"url":"https://example.org"},"browser":{"url":"https://example.org"}}"#.utf8)
        do {
            try decoder.decode(MobileServiceRequest.self, from: both).validate()
            preconditionFailure("request included two effects")
        } catch MobileServiceFailure.invalid {}

        let hosts = ["links.example.org", "xn--bcher-kva.example"]
        func activity(_ url: String?, type: String = NSUserActivityTypeBrowsingWeb) -> NSUserActivity {
            let incoming = NSUserActivity(activityType: type)
            incoming.webpageURL = url.flatMap { URL(string: $0) }
            return incoming
        }
        var lookups: [String] = []
        func lookup(_ route: String) -> Bool {
            lookups.append(route)
            return MobileResponse.routeScreen(from: fixture.screens[route] ?? "", capabilities: [:]) != nil
        }
        let cases = [
            (activity("https://LINKS.example.org:443/notes/1?tag=work%20now#section"), true),
            (activity("http://links.example.org"), true),
            (activity("https://xn--bcher-kva.example/notes/1"), true),
            (activity("https://links.example.org/missing"), false),
            (activity("https://other.example.org/notes/1"), false),
            (activity("https://links.example.org.other.example/notes/1"), false),
            (activity("https://links.example.org./notes/1"), false),
            (activity("https://%6cinks.example.org/notes/1"), false),
            (activity("https://links.example.org:444/notes/1"), false),
            (activity("https://user@links.example.org/notes/1"), false),
            (activity("https://links.example.org//notes/1"), false),
            (activity("https://links.example.org/notes/%2e%2e/1"), false),
            (activity("https://links.example.org/notes%2F1"), false),
            (activity("https://links.example.org/notes/1?tag=%0a"), false),
            (activity("https://links.example.org/notes/1", type: "local.handoff"), false),
            (activity(nil), false)
        ]
        // Connection options contain a collection. Warm delivery sends one activity at a time.
        let cold = cases.map { MobileUniversalLink.open($0.0, allowedHosts: hosts, route: lookup) }
        precondition(cold == cases.map { $0.1 })
        precondition(lookups == ["/notes/1?tag=work%20now", "/", "/notes/1", "/missing"])
        lookups.removeAll()
        for (incoming, expected) in cases {
            precondition(MobileUniversalLink.open(incoming, allowedHosts: hosts, route: lookup) == expected)
        }
        precondition(lookups == ["/notes/1?tag=work%20now", "/", "/notes/1", "/missing"])
        precondition(!MobileUniversalLink.open(cases[0].0, allowedHosts: []) { _ in
            preconditionFailure("an opt-out build attempted to route a link")
        })
    }
}
`
