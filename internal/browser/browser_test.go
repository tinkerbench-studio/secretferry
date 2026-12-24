package browser

import (
	"slices"
	"testing"
)

func TestCommandPassesTheAddressAsOneArgument(t *testing.T) {
	const address = "https://example.com/new?a=1&b=$(x)"
	desktop := func(k string) string { return map[string]string{"DISPLAY": ":0"}[k] }
	wayland := func(k string) string { return map[string]string{"WAYLAND_DISPLAY": "wayland-0"}[k] }
	none := func(string) string { return "" }
	for name, c := range map[string]struct {
		goos   string
		getenv func(string) string
		want   []string
	}{
		"mac":     {"darwin", none, []string{"open", address}},
		"windows": {"windows", none, []string{"rundll32", "url.dll,FileProtocolHandler", address}},
		"x11":     {"linux", desktop, []string{"xdg-open", address}},
		"wayland": {"linux", wayland, []string{"xdg-open", address}},
	} {
		t.Run(name, func(t *testing.T) {
			program, args, err := command(c.goos, c.getenv, address)
			if err != nil || !slices.Equal(append([]string{program}, args...), c.want) {
				t.Errorf("command = %q %q, %v; want %q", program, args, err, c.want)
			}
		})
	}
	if program, _, err := command("linux", none, address); err == nil {
		t.Errorf("with no desktop it would run %q", program)
	}
}
