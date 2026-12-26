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

// An upgrade on Windows can leave a file beside the program, so wherever
// upgrading is described says so.
func TestUpgradeDocsNameTheFileLeftOnWindows(t *testing.T) {
	const left = "secretferry.exe.old"
	doc, ok := docFor("upgrade")
	if !ok || !strings.Contains(commandHelp(doc), left) {
		t.Errorf("the upgrade help does not mention %s", left)
	}
	for _, file := range []string{"../../README.md", "../../docs/install.html"} {
		text, err := os.ReadFile(file) //nolint:gosec // a file of this repository
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), left) {
			t.Errorf("%s does not mention %s", file, left)
		}
	}
}

// target.scopes is set by hand, so the README lists the field and shows how it is written.
func TestTheReadmeDocumentsTargetScopes(t *testing.T) {
	text, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| `secrets[].target.scopes` |", `"scopes": ["read:packages"]`, "An entry has `createUrl` or `target.scopes`, not both."} {
		if !strings.Contains(string(text), want) {
			t.Errorf("README.md does not have %s", want)
		}
	}
}
