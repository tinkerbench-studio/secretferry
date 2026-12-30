package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// maxVariableBytes is the largest value given to a command: Windows holds no longer variable.
const maxVariableBytes = 32000

// exitStatus is how the command `run` started ended, when that was not with success. It is
// secretferry's own exit status too, and it says nothing: the command has said what it had to.
type exitStatus int

func (s exitStatus) Error() string { return fmt.Sprintf("the command exited with status %d", int(s)) }

// localSecret is a secret with an env target, as fromItem sees where its value is going. It is
// written nowhere, so it has no exists, create or replace of its own.
type localSecret struct {
	destination
	variable string
}

func (localSecret) holder() string { return "the command" }
func (localSecret) maxBytes() int  { return maxVariableBytes }

// runRun gives each named secret to a command, as the environment variable its target names. The
// value is what the secret's 1Password item holds, whatever the configuration's source says: it
// is the only copy there is. Every value is read before the command starts.
func runRun(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	if len(opts.command) == 0 {
		return nil, ferry.Errorf("run needs a command after --, such as: secretferry run --name <name> -- terraform plan")
	}
	if len(opts.names) == 0 {
		return nil, ferry.Errorf("run needs --name, once for each secret the command is given (a name is %s).", cfg.Forms())
	}

	// Every name is checked before 1Password is asked for any of them.
	names, err := resolveNames(cfg, opts, "run")
	if err != nil {
		return nil, err
	}
	kinds := make([]*config.Kind, len(names))
	taken := map[string]bool{}
	for i, name := range names {
		kind, _, _ := cfg.Match(name)
		if kind.Target == nil || kind.Target.Type != config.TargetEnv {
			return nil, ferry.Errorf("%s is not for a command: run takes a secret whose target.type is %q.", name, config.TargetEnv)
		}
		// Windows holds one variable for names that differ only in case.
		variable := strings.ToUpper(kind.Target.Variable)
		if taken[variable] {
			return nil, ferry.Errorf("Two of those secrets are given as %s; name one of them.", kind.Target.Variable)
		}
		taken[variable] = true
		kinds[i] = kind
	}

	variables := env.Environ()
	for i, name := range names {
		kind := kinds[i]
		dest := localSecret{variable: kind.Target.Variable}
		// Said before the value is read, as set says it: a secretferry.json in a parent directory
		// may not be the one that was meant. All of it goes to standard error, which leaves
		// standard output to the command.
		_, _ = fmt.Fprintf(env.Stderr, "Giving %s to the command as %s.\nConfiguration: %s\n", printable(name), dest.variable, printable(cfg.Path))
		got, err := fromItem(env, cfg, kind, name, dest)
		if err != nil {
			return nil, err
		}
		if got.absent != nil {
			return nil, got.absent
		}
		v, err := checkedValue(got.raw, kind, dest.maxBytes())
		if err != nil {
			return nil, err
		}
		if got.saved != "" {
			_, _ = fmt.Fprintln(env.Stderr, got.saved)
		}
		// The last of two variables of one name is the one the command sees.
		variables = append(variables, dest.variable+"="+v)
	}

	status, err := env.Exec(ctx, opts.command, variables)
	if err != nil {
		// Neither the command nor the error is quoted: a word of it may be a secret typed there.
		return nil, ferry.Errorf("The command after -- could not be run: is it installed and on PATH?")
	}
	if status != 0 {
		return nil, exitStatus(status)
	}
	return nil, nil
}

// execCommand runs argv with these variables, on this process's own input and output, and
// returns its exit status. err is set only when it could not be run.
func execCommand(ctx context.Context, argv, variables []string) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // the command the user typed after --
	cmd.Env = variables
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	// An interrupt at the terminal reaches the command too, so it is left to stop as it sees fit
	// and is waited for. A request to terminate reaches only this process, so it is passed on.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-signals:
				if s == syscall.SIGTERM {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()

	err := cmd.Wait()
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		// A command ended by a signal has no status of its own.
		if status := exited.ExitCode(); status > 0 {
			return status, nil
		}
		return 1, nil
	}
	return 0, err
}
