package github

import (
	"context"
	"errors"
	"testing"

	"github.com/tinkerbench-studio/secretferry/internal/testfake"
)

func TestSetSecretRemovesCarriageReturnsAndKeepsTheFinalNewline(t *testing.T) {
	g := testfake.NewGitHub("o/r", "release", "t")
	defer g.Server.Close()
	repo := New("t", "o/r")
	repo.BaseURL = g.Server.URL
	sealing, err := repo.SealingKey(context.Background(), "release")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetSecret(context.Background(), "release", "KEY", "first\r\nlast\r\n", sealing); err != nil {
		t.Fatal(err)
	}
	if got := g.Secrets["KEY"]; got != "first\nlast\n" {
		t.Errorf("got %q", got)
	}
}

func TestResolveTokenPrefersTheEnvironment(t *testing.T) {
	cli := func() (string, error) { return "from-cli\n", nil }
	for _, c := range []struct {
		env         map[string]string
		token, from string
	}{
		{map[string]string{"GH_TOKEN": "a", "GITHUB_TOKEN": "b"}, "a", "GH_TOKEN"},
		{map[string]string{"GITHUB_TOKEN": "b"}, "b", "GITHUB_TOKEN"},
		{map[string]string{}, "from-cli", FromCLI},
	} {
		token, from, err := ResolveToken(func(k string) string { return c.env[k] }, cli)
		if err != nil || token != c.token || from != c.from {
			t.Errorf("%v: %q from %q, %v", c.env, token, from, err)
		}
	}
	none := func() (string, error) { return "", errors.New("not signed in") }
	if _, _, err := ResolveToken(func(string) string { return "" }, none); err == nil {
		t.Error("no token is an error")
	}
}
