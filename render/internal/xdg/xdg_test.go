package xdg

import "testing"

func TestDir(t *testing.T) {
	cases := []struct {
		id, xdg, home, want string
		fails               bool
	}{
		{id: "dev.gofastr.notes", xdg: "/data", home: "/home/you", want: "/data/dev.gofastr.notes"},
		{id: "dev.gofastr.notes", xdg: "", home: "/home/you", want: "/home/you/.local/share/dev.gofastr.notes"},
		{id: "dev.gofastr.notes", xdg: "relative", home: "/home/you", want: "/home/you/.local/share/dev.gofastr.notes"},
		{id: "../x", xdg: "/data", home: "/home/you", fails: true},
		{id: "..", xdg: "/data", home: "/home/you", fails: true},
		{id: "", xdg: "/data", home: "/home/you", fails: true},
		{id: "dev.gofastr.notes", xdg: "", home: "", fails: true},
	}
	for _, c := range cases {
		got, err := Dir(c.id, c.xdg, c.home)
		if (err != nil) != c.fails || (!c.fails && got != c.want) {
			t.Errorf("Dir(%q, %q, %q) = %q, %v", c.id, c.xdg, c.home, got, err)
		}
	}
}
