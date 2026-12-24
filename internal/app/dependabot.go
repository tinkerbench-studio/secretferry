package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
	"github.com/tinkerbench-studio/secretferry/internal/source/onepassword"
	"github.com/tinkerbench-studio/secretferry/internal/target/github"
	"github.com/tinkerbench-studio/secretferry/internal/value"
)

// newTokenPage is GitHub's page that makes a classic token. No API makes one, so a person does.
const newTokenPage = "https://github.com/settings/tokens/new" //nolint:gosec // an address, not a credential

func chooseDependabotSecret(cfg *config.Config, opts *options) (config.DependabotSecret, error) {
	none := config.DependabotSecret{}
	if len(cfg.DependabotSecrets) == 0 {
		return none, ferry.Errorf("%s declares no Dependabot secrets. Add \"dependabotSecrets\" to it (see the README).", cfg.Path)
	}
	names := strings.Join(cfg.DependabotSecretNames(), ", ")
	if opts.key == "" {
		return none, ferry.Errorf("dependabot-secret needs --key <name>; the Dependabot secrets are %s.", names)
	}
	entry, ok := cfg.DependabotSecret(opts.key)
	if !ok {
		// Not quoted, like every word the user typed that is not yet known to be a name.
		return none, ferry.Errorf("There is no such Dependabot secret; the Dependabot secrets are %s.", names)
	}
	return entry, nil
}

// runDependabotSecret sets one repository's Dependabot secret to a value someone else made: the
// one in its 1Password item, or one typed or piped in, which is saved as that item and read back
// before GitHub is written to.
func runDependabotSecret(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	entry, err := chooseDependabotSecret(cfg, opts)
	if err != nil {
		return nil, err
	}
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return nil, err
	}
	repo, err := connectGitHub(env, entry.Repository)
	if err != nil {
		return nil, ferry.Errorf("%v To set a Dependabot secret the token needs %s.", err, github.DependabotPermission)
	}

	// Everything that can be checked is, before a value is asked for or anything changes.
	sealing, err := repo.DependabotSealingKey(ctx)
	if err != nil {
		return nil, err
	}
	set, err := repo.HasDependabotSecret(ctx, entry.Secret)
	if err != nil {
		return nil, err
	}
	where := fmt.Sprintf("the Dependabot secret %s of %s", entry.Secret, entry.Repository)
	if set && !opts.replace {
		return nil, ferry.Errorf("Nothing was changed: %s is already set. To replace it, run this again with --replace.", where)
	}

	title := cfg.DependabotItemTitle(entry)
	item := fmt.Sprintf("'%s' in the %s vault", title, vault.Vault)
	var v, copied string
	if chooseSource(cfg, opts) == config.SourceOnePassword {
		if v, err = itemValue(vault, title); err != nil {
			return nil, err
		}
		copied = fmt.Sprintf("Its value is the one in %s.", item)
	} else {
		if v, err = saveValue(env, cfg, opts, vault, entry, title); err != nil {
			return nil, err
		}
		copied = fmt.Sprintf("Saved the value as %s and read it back: that item is the copy.", item)
	}

	if err := repo.SetDependabotSecret(ctx, entry.Secret, v, sealing); err != nil {
		return nil, ferry.Errorf("%v The value is in %s: run this again with --source %s.", err, item, config.SourceOnePassword)
	}
	return []string{fmt.Sprintf("Set %s.", where), copied}, nil
}

// itemValue is the value the 1Password item holds.
func itemValue(vault *onepassword.Client, title string) (string, error) {
	raw, found, err := vault.Get(title)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ferry.Errorf("1Password has no item '%s' in the %s vault, or `op` is not signed in.", title, vault.Vault)
	}
	return value.Normalise(raw, github.MaxSecretBytes)
}

// saveValue asks for the value, saves it as a new 1Password item and reads it back. An item that
// is already there is never changed, so it is refused before the value is asked for.
func saveValue(env Env, cfg *config.Config, opts *options, vault *onepassword.Client, entry config.DependabotSecret, title string) (string, error) {
	_, found, err := vault.Get(title)
	if err != nil {
		return "", err
	}
	if found {
		return "", ferry.Errorf("Nothing was changed: the %s vault already has an item '%s', which is never overwritten. To use its value, run this with --source %s. To give a new one, rename or archive that item first, or change its value in 1Password and use --source %s.", vault.Vault, title, config.SourceOnePassword, config.SourceOnePassword)
	}

	var raw string
	if chooseSource(cfg, opts) == config.SourceStdin {
		raw, err = readStdin(env)
	} else {
		if len(entry.Scopes) > 0 && env.StdinIsTerminal != nil && env.StdinIsTerminal() {
			showTokenPage(env, entry)
		}
		raw, err = readValue(env, fmt.Sprintf("Value for %s (typed characters are not shown): ", entry.Secret))
	}
	if err != nil {
		return "", err
	}
	v, err := value.Normalise(raw, github.MaxSecretBytes)
	if err != nil {
		return "", err
	}

	notes := fmt.Sprintf("secretferry dependabot-secret --key %s --source %s", entry.Name, config.SourceOnePassword)
	if err := vault.Create(title, v, notes); err != nil {
		return "", err
	}
	if back, found, err := vault.Get(title); err != nil || !found || back != v {
		return "", ferry.Errorf("The 1Password copy does not match; stopped before GitHub.")
	}
	return v, nil
}

// showTokenPage prints the page that makes a classic token with the entry's scopes, and tries to
// open it. The scopes and the name are held to patterns that need no escaping in an address.
func showTokenPage(env Env, entry config.DependabotSecret) {
	address := newTokenPage + "?scopes=" + strings.Join(entry.Scopes, ",") + "&description=" + entry.Name
	_, _ = fmt.Fprintf(env.Stderr, "Make a classic token, then paste it here:\n%s\n", address)
	if env.OpenBrowser == nil {
		return
	}
	if err := env.OpenBrowser(address); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "The browser could not be opened; open the address yourself.")
	}
}
