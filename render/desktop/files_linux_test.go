//go:build linux

package desktop

import (
	"slices"
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestPortalFilterDBusSignature(t *testing.T) {
	filters := portalFiltersForExtensions([]string{".txt", ".md"})
	if got := dbus.SignatureOf(filters).String(); got != "a(sa(us))" {
		t.Fatalf("filters D-Bus signature = %q, want a(sa(us))", got)
	}
	variant := dbus.MakeVariant(filters)
	if got := variant.Signature().String(); got != "a(sa(us))" {
		t.Fatalf("filters variant signature = %q, want a(sa(us))", got)
	}
}

func TestDecodeDBusPortalResponse(t *testing.T) {
	sig := &dbus.Signal{
		Path: dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1_42/tok"),
		Name: portalRequestInterface + ".Response",
		Body: []any{
			uint32(0),
			map[string]dbus.Variant{
				"uris": dbus.MakeVariant([]string{"file:///tmp/a.txt", "file:///tmp/b.txt"}),
			},
		},
	}
	resp, ok := decodeDBusPortalResponse(sig)
	if !ok || resp.Path != "/org/freedesktop/portal/desktop/request/1_42/tok" ||
		resp.Code != portalResponseSuccess || !resp.HasURIs ||
		!slices.Equal(resp.URIs, []string{"file:///tmp/a.txt", "file:///tmp/b.txt"}) {
		t.Fatalf("unexpected decoded response: %+v (ok=%t)", resp, ok)
	}

	if _, ok := decodeDBusPortalResponse(&dbus.Signal{Name: "other.Signal"}); ok {
		t.Fatal("unrelated signal was decoded")
	}
}
