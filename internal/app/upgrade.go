package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
	"github.com/tinkerbench-studio/secretferry/internal/update"
)

// noUpdateCheck turns the automatic check off when it is set to anything.
const noUpdateCheck = "SECRETFERRY_NO_UPDATE_CHECK"

// atTerminal says whether a person can see a question and answer it. All three
// streams must be a terminal, so a pipe or a script is never stopped to ask.
func atTerminal(env Env) bool {
	return env.StdinIsTerminal != nil && env.StdinIsTerminal() &&
		env.OutputIsTerminal != nil && env.OutputIsTerminal()
}

// offerUpgrade runs after a command has succeeded. It is silent unless there is
// a newer release, and nothing that goes wrong in it, Ctrl-C included, changes
// the command's result.
func offerUpgrade(ctx context.Context, env Env) {
	u := env.Update
	if u == nil || !update.Released(env.Version) || env.Getenv(noUpdateCheck) != "" || !atTerminal(env) || !u.Due() {
		return
	}
	// The command has already succeeded: an interrupt from here on means no upgrade.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	latest, err := u.Latest(ctx)
	if err != nil || !update.Newer(latest, env.Version) {
		return
	}
	_, _ = fmt.Fprintln(env.Stderr)
	if !confirmUpgrade(ctx, env, latest) {
		_, _ = fmt.Fprintln(env.Stderr, "Not upgraded. Run `secretferry upgrade` when you want to.")
		return
	}
	if err := upgradeTo(ctx, env, latest); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err.Error())
	}
}

// runUpgrade is `secretferry upgrade`: the same check, made now, which says what
// it found.
func runUpgrade(ctx context.Context, env Env) error {
	if env.Update == nil || !update.Released(env.Version) {
		return ferry.Errorf("This build has no release version, so it cannot upgrade itself. Install a release (see the README).")
	}
	latest, err := env.Update.Latest(ctx)
	if err != nil {
		return err
	}
	if !update.Newer(latest, env.Version) {
		_, _ = fmt.Fprintf(env.Stdout, "secretferry %s is up to date: the latest release is %s.\n", env.Version, latest)
		return nil
	}
	if !atTerminal(env) {
		return ferry.Errorf("secretferry %s is available (you have %s). Upgrading asks you to confirm, so run `secretferry upgrade` in a terminal, or run the install script.", latest, env.Version)
	}
	if !confirmUpgrade(ctx, env, latest) {
		_, _ = fmt.Fprintln(env.Stderr, "Not upgraded.")
		return nil
	}
	return upgradeTo(ctx, env, latest)
}

// confirmUpgrade asks, and takes only a yes for a yes. A cancelled ctx is a no.
func confirmUpgrade(ctx context.Context, env Env, latest string) bool {
	_, _ = fmt.Fprintf(env.Stderr, "secretferry %s is available (you have %s). Upgrade now? [y/N] ", latest, env.Version)
	answered := make(chan string, 1)
	go func() { answered <- readLine(env) }()
	select {
	case <-ctx.Done():
		_, _ = fmt.Fprintln(env.Stderr)
		return false
	case line := <-answered:
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes"
	}
}

// readLine reads one byte at a time: nothing past the line is taken from the
// terminal.
func readLine(env Env) string {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := env.Stdin.Read(b)
		if n > 0 {
			if b[0] == '\n' {
				return string(line)
			}
			line = append(line, b[0])
		}
		if err != nil {
			_, _ = fmt.Fprintln(env.Stderr)
			return string(line)
		}
	}
}

func upgradeTo(ctx context.Context, env Env, latest string) error {
	_, _ = fmt.Fprintf(env.Stderr, "Downloading secretferry %s.\n", latest)
	path, err := env.Update.Upgrade(ctx, latest)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Stderr, "Upgraded %s to %s.\n", path, latest)
	return nil
}
