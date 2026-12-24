package app

import (
	"html"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The website's Commands page is a copy of the help, so it is held to it.
func TestTheWebsiteShowsEveryCommandsHelp(t *testing.T) {
	page, err := os.ReadFile("../../docs/commands.html")
	if err != nil {
		t.Fatal(err)
	}
	shown := map[string]string{}
	block := regexp.MustCompile(`(?s)<h2 id="([^"]+)">.*?</h2>\s*<div class="code"><pre><code>(.*?)</code></pre>`)
	// A checkout on Windows may end lines with CRLF.
	for _, m := range block.FindAllStringSubmatch(strings.ReplaceAll(string(page), "\r\n", "\n"), -1) {
		shown[m[1]] = html.UnescapeString(m[2])
	}
	want := map[string]string{"overview": overview()}
	for _, d := range commandDocs {
		want[strings.ReplaceAll(d.name, " ", "-")] = commandHelp(d)
	}
	for id, help := range want {
		if shown[id] != help {
			t.Errorf("docs/commands.html, %q: want the help as it is printed:\n%s", id, help)
		}
	}
	for id := range shown {
		if _, ok := want[id]; !ok {
			t.Errorf("docs/commands.html shows %q, which is no command", id)
		}
	}
}
