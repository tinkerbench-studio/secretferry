package app

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// watch records what standard error held each time the value was read, and each time something
// was sent to a target.
func watch(h *harness) (reads, sends *[]string) {
	reads, sends = new([]string), new([]string)
	saw := func(list *[]string) { *list = append(*list, h.stderr.String()) }

	read := h.env.ReadValue
	h.env.ReadValue = func(prompt string) (string, error) { saw(reads); return read(prompt) }
	stdin := h.env.Stdin
	h.env.Stdin = readerFunc(func(p []byte) (int, error) { saw(reads); return stdin.Read(p) })
	op := h.env.OP
	h.env.OP = func(args []string, in string) (string, error) { saw(reads); return op(args, in) }
	h.env.HTTP = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			saw(sends)
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	return reads, sends
}

// inChildOf writes the configuration to a directory and makes the harness work two below it, so
// that the file is found by walking up. It returns the file's path.
func inChildOf(h *harness, configuration string) string {
	h.t.Helper()
	parent := h.t.TempDir()
	path := filepath.Join(parent, config.FileName)
	child := filepath.Join(parent, "a", "b")
	if err := os.WriteFile(path, []byte(configuration), 0o600); err != nil {
		h.t.Fatal(err)
	}
	if err := os.MkdirAll(child, 0o700); err != nil {
		h.t.Fatal(err)
	}
	h.env.Getwd = func() (string, error) { return child, nil }
	return path
}

func TestSetAndRotateSayWhereAValueGoesBeforeReadingIt(t *testing.T) {
	cloudflareConfig, err := os.ReadFile(example)
	if err != nil {
		t.Fatal(err)
	}
	targets := []struct{ name, configuration, value, says string }{
		{envName, githubOnly, ghValue, "Destination of acme-release-token: GitHub repository acme/widgets, store actions, environment release, secret RELEASE_TOKEN.\n"},
		{depName, githubOnly, ghValue, "Destination of acme-packages-token: GitHub repository acme/widgets, store dependabot, secret PACKAGES_TOKEN.\n"},
		{vendorKey, string(cloudflareConfig), vendorValue, "Destination of acme-sandbox-01-vendor-api-key: Cloudflare Secrets Store.\n"},
	}
	for _, target := range targets {
		for _, command := range []string{"set", "rotate"} {
			for _, source := range []string{"prompt", "stdin", "1password"} {
				for _, found := range []string{"--config", "parent directory"} {
					t.Run(target.name+" "+command+" "+source+" "+found, func(t *testing.T) {
						var h *harness
						if target.configuration == githubOnly {
							var g *testfake.GitHub
							h, g = targetHarness(t, githubOnly)
							if command == "rotate" {
								g.Secrets[envSecret], g.Dependabot[depSecret] = "old", "old"
							}
						} else {
							h = newHarness(t, testfake.Options{})
							if command == "rotate" {
								h.answer = target.value
								if code := h.run("set", "--name", target.name); code != 0 {
									t.Fatalf("setting it first: %q", h.stderr.String())
								}
							}
						}
						h.answer = target.value
						h.env.Stdin = strings.NewReader(target.value)
						h.items["secretferry - "+target.name] = target.value

						args := []string{command, "--name", target.name, "--source", source}
						if command == "rotate" {
							args = append(args, "--confirm", target.name)
						}
						path := h.config
						if found == "--config" {
							if path == "" {
								path = example
							}
							args = append(args, "--config", path)
						} else {
							path = inChildOf(h, target.configuration)
						}
						reads, sends := watch(h)
						h.stdout.Reset()
						h.stderr.Reset()
						if code := Run(args, h.env); code != 0 {
							t.Fatalf("exit %d, stderr %q", code, h.stderr.String())
						}

						want := target.says + "Configuration: " + path + "\n"
						for what, seen := range map[string][]string{"read": *reads, "send": *sends} {
							if len(seen) == 0 {
								t.Fatalf("no %s was seen", what)
							}
							if !strings.HasPrefix(seen[0], want) {
								t.Errorf("at the first %s, stderr was %q, want it to start %q", what, seen[0], want)
							}
						}
						h.assertNeverShown(target.value)
					})
				}
			}
		}
	}
}

func TestTheDestinationLinesEscapeWhatATerminalWouldActOn(t *testing.T) {
	// U+009B starts a terminal control sequence, and U+202E reverses the text after it.
	for _, odd := range []string{"a\u009b2Jb", "a\u202eb", "a\nb", "a\x1bb", "a\x9bb"} {
		if got := printable(odd); strings.ContainsAny(got, "\u009b\u202e\n\x1b") || !utf8.ValidString(got) {
			t.Errorf("printable(%q) = %q", odd, got)
		}
	}
	if got := printable("/work/my project/é"); got != "/work/my project/é" {
		t.Errorf("an ordinary path changed: %q", got)
	}

	path := "/work/odd\ndir/" + config.FileName
	s := &githubSecret{target: config.Target{Repository: "acme/widgets", Store: config.StoreActions, Environment: "release\u202e", Secret: envSecret}}
	var stderr strings.Builder
	announce(Env{Stderr: &stderr}, &config.Config{Path: path}, envName, s)
	if out := stderr.String(); strings.Contains(out, "\u202e") || strings.Count(out, "\n") != 2 {
		t.Errorf("stderr %q", out)
	}
}

// A name comes from the file's template, so it can hold what a terminal acts on. With --secret the
// person never types it, and it is printed just before the value is read.
func TestANameWithControlCharactersIsEscapedBeforeTheValueIsRead(t *testing.T) {
	const name = "acme-packages-token\r\x1b[2K\u202e"
	odd := strings.Replace(githubOnly, `"name": "acme-packages-token"`, `"name": "acme-packages-token\r\u001b[2K\u202e"`, 1)
	for _, command := range []string{"set", "rotate"} {
		t.Run(command, func(t *testing.T) {
			h, g := targetHarness(t, odd)
			h.answer = ghValue
			args := []string{command, "--secret", "packages-token"}
			if command == "rotate" {
				g.Dependabot[depSecret] = "old"
				args = append(args, "--confirm", name)
			}
			h.ok(args...)
			before := h.stderr.String() + h.lastPrompt
			if strings.ContainsAny(before, "\r\x1b\u202e") {
				t.Errorf("unescaped before the value was read: %q", before)
			}
			for what, text := range map[string]string{"destination": h.stderr.String(), "prompt": h.lastPrompt} {
				if !strings.Contains(text, printable(name)) {
					t.Errorf("the %s does not name the secret: %q", what, text)
				}
			}
		})
	}
}
