package app

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
	"github.com/tinkerbench-studio/secretferry/internal/source/onepassword"
	"github.com/tinkerbench-studio/secretferry/internal/sshkey"
	"github.com/tinkerbench-studio/secretferry/internal/target/github"
)

func chooseDeployKey(cfg *config.Config, opts *options) (config.DeployKey, error) {
	if len(cfg.DeployKeys) == 0 {
		return config.DeployKey{}, ferry.Errorf("%s declares no deploy keys. Add \"deployKeys\" to it (see the README).", cfg.Path)
	}
	names := strings.Join(cfg.DeployKeyNames(), ", ")
	if opts.key == "" {
		return config.DeployKey{}, ferry.Errorf("deploy-key needs --key <name>; the deploy keys are %s.", names)
	}
	key, ok := cfg.DeployKey(opts.key)
	if !ok {
		// Not quoted, like every word the user typed that is not yet known to be a name.
		return config.DeployKey{}, ferry.Errorf("There is no such deploy key; the deploy keys are %s.", names)
	}
	return key, nil
}

func connectGitHub(env Env, repository string) (*github.Repo, error) {
	token, err := githubToken(env)
	if err != nil {
		return nil, err
	}
	return githubRepo(env, token, repository), nil
}

func githubToken(env Env) (string, error) {
	token, from, err := github.ResolveToken(env.Getenv, env.GHToken)
	if err != nil {
		return "", err
	}
	if from == github.FromCLI {
		_, _ = io.WriteString(env.Stderr, "Using the token from `gh auth token`.\n")
	}
	return token, nil
}

func githubRepo(env Env, token, repository string) *github.Repo {
	repo := github.New(token, repository)
	if env.HTTP != nil {
		repo.HTTP = env.HTTP
	}
	if env.GitHubURL != "" {
		repo.BaseURL = env.GitHubURL
	}
	return repo
}

func accessName(write bool) string {
	if write {
		return "read and write"
	}
	return "read only"
}

// usesItem says whether the deploy key is taken from its 1Password item. It is opted into as
// for a secret (--source 1password, the configuration's "source", or --auto-generate, which
// saves what is made there), and a key that names its item always uses it. Without any of
// these a key is made in memory. A private key is never read from a prompt or standard input.
func usesItem(cfg *config.Config, key config.DeployKey, opts *options) (bool, error) {
	if opts.source != "" && opts.source != config.SourceOnePassword {
		return false, ferry.Errorf("deploy-key reads a key only from 1Password: --source %s, or no --source.", config.SourceOnePassword)
	}
	return chooseSource(cfg, opts) == config.SourceOnePassword || opts.autoGenerate || key.OnePasswordItem != "", nil
}

// itemKey is the pair held by the 1Password item of this title. If there is none and generate
// is set, 1Password generates one first, and it is read back like any
// other. made says an item was created, also when what follows failed.
func itemKey(vault *onepassword.Client, title string, generate bool) (pair sshkey.Pair, made bool, err error) {
	id, found, err := vault.FindSSHKey(title)
	if err != nil {
		return pair, false, err
	}
	if !found {
		if !generate {
			return pair, false, ferry.Errorf("The %s vault has no SSH Key item titled '%s'. Add it in 1Password, or run with --auto-generate to have one generated.", vault.Vault, title)
		}
		if err := vault.GenerateSSHKey(title); err != nil {
			return pair, false, err
		}
		made = true
		if id, found, err = vault.FindSSHKey(title); err != nil {
			return pair, made, err
		}
		if !found {
			return pair, made, ferry.Errorf("The new 1Password item '%s' could not be read back.", title)
		}
	}
	private, err := vault.PrivateKey(id)
	if err != nil {
		return pair, made, err
	}
	public, err := vault.PublicKey(id)
	if err != nil {
		return pair, made, err
	}
	pair, err = sshkey.FromPrivate(private)
	if err != nil {
		return sshkey.Pair{}, made, ferry.Errorf("The private key in the 1Password item '%s' cannot be used: %v.", title, err)
	}
	// --check goes by the item's public key, so it has to be the private key's.
	if !sshkey.SamePublic(public, pair.Public) {
		return sshkey.Pair{}, made, ferry.Errorf("The public and private keys in the 1Password item '%s' do not match.", title)
	}
	return pair, made, nil
}

// runCheckDeployKey compares the public key in the deploy key's 1Password item with the
// repository's deploy key. It writes nothing and never asks for the private key.
func runCheckDeployKey(ctx context.Context, env Env, cfg *config.Config, key config.DeployKey) ([]string, error) {
	title := cfg.DeployKeyItemTitle(key)
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return nil, err
	}
	repo, err := connectGitHub(env, key.Repository)
	if err != nil {
		return nil, err
	}
	all, err := repo.DeployKeys(ctx)
	if err != nil {
		return nil, err
	}
	id, found, err := vault.FindSSHKey(title)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ferry.Errorf("The %s vault has no SSH Key item titled '%s'.", vault.Vault, title)
	}
	public, err := vault.PublicKey(id)
	if err != nil {
		return nil, err
	}
	item := fmt.Sprintf("the 1Password item '%s' in the %s vault", title, vault.Vault)
	var match *github.DeployKey
	titled := 0
	for i, k := range all {
		if k.Title == key.Title {
			titled++
		}
		if sshkey.SamePublic(k.Key, public) {
			match = &all[i]
		}
	}
	switch {
	case match == nil && titled == 0:
		return nil, ferry.Errorf("No match: %s has no deploy key titled %q, and none with the key in %s.", key.Repository, key.Title, item)
	case match == nil:
		return nil, ferry.Errorf("No match: the deploy key titled %q on %s is not the key in %s.", key.Title, key.Repository, item)
	case match.Title != key.Title:
		return nil, ferry.Errorf("No match: the key in %s is the deploy key %q on %s, not one titled %q.", item, match.Title, key.Repository, key.Title)
	case match.ReadOnly == key.Write:
		return nil, ferry.Errorf("The deploy key %q on %s is the key in %s, but it is %s and the configuration says %s.", key.Title, key.Repository, item, accessName(!match.ReadOnly), accessName(key.Write))
	}
	if titled > 1 {
		return nil, ferry.Errorf("No match: %s has the key in %s, and also %d other deploy key(s) titled %q that are not it. Delete those on GitHub, or run deploy-key with --replace --source 1password, which deletes them.", key.Repository, item, titled-1, key.Title)
	}
	return []string{
		fmt.Sprintf("The deploy key %q on %s matches %s (%s).", key.Title, key.Repository, item, accessName(key.Write)),
		fmt.Sprintf("The secret %s is not checked: GitHub never shows its value.", key.Secret),
	}, nil
}

// unusedItem is for a --replace that makes its key in memory. A key that was opted into 1Password
// by a flag alone is marked only by its item, so the vault is asked, where there is one, and an
// item with the key's title stops the run, as the new key would leave it holding the old one.
// A vault that cannot be read does not stop it, since such a run does not otherwise use
// 1Password: the line returned says the item was not looked for.
func unusedItem(env Env, cfg *config.Config, title string) (string, error) {
	if cfg.OnePassword.Vault == "" {
		return "", nil
	}
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return "", err
	}
	_, found, err := vault.FindSSHKey(title)
	// The errors name the vault and the title, which come from the configuration.
	if err != nil && found {
		return "", ferry.Errorf("Nothing was changed. %s", printable(err.Error()))
	}
	if err != nil {
		return fmt.Sprintf("1Password was not checked for an item of this key: %s If '%s' is one, it does not hold the new key.", printable(err.Error()), printable(title)), nil
	}
	if found {
		return "", ferry.Errorf("Nothing was changed: the %s vault has an SSH Key item titled '%s', and a new key would leave it holding the old one. Add --source 1password to use the key in the item, or rename or archive the item to make a key that is not kept in 1Password.", printable(vault.Vault), printable(title))
	}
	return "", nil
}

// runDeployKey makes a key pair, or takes the one in the deploy key's 1Password item, registers the public half as a deploy key and sets the
// private half as an environment secret, and only then deletes the keys it replaces: those
// with the same title. A run that fails part-way leaves whatever key the secret holds in
// place, and running it again with --replace finishes the job. Without an item the private
// half is made in memory and goes nowhere but into the secret.
func runDeployKey(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	key, err := chooseDeployKey(cfg, opts)
	if err != nil {
		return nil, err
	}
	fromItem, err := usesItem(cfg, key, opts)
	if err != nil {
		return nil, err
	}
	if opts.check {
		if opts.replace || opts.autoGenerate {
			return nil, ferry.Errorf("--check changes nothing: give it without --replace or --auto-generate.")
		}
		return runCheckDeployKey(ctx, env, cfg, key)
	}
	var vault *onepassword.Client
	title := cfg.DeployKeyItemTitle(key)
	if fromItem {
		if vault, err = vaultClient(env, cfg); err != nil {
			return nil, err
		}
	}
	repo, err := connectGitHub(env, key.Repository)
	if err != nil {
		return nil, err
	}

	// Everything that can be checked is, before anything changes.
	sealing, err := repo.SealingKey(ctx, key.Environment)
	if err != nil {
		return nil, err
	}
	secretSet, err := repo.HasSecret(ctx, key.Environment, key.Secret)
	if err != nil {
		return nil, err
	}
	all, err := repo.DeployKeys(ctx)
	if err != nil {
		return nil, err
	}
	var old []github.DeployKey
	for _, k := range all {
		if k.Title == key.Title {
			old = append(old, k)
		}
	}
	where := fmt.Sprintf("the secret %s in the %s environment of %s", key.Secret, key.Environment, key.Repository)
	if !opts.replace {
		var there []string
		if secretSet {
			there = append(there, where+" is already set")
		}
		if len(old) > 0 {
			there = append(there, fmt.Sprintf("%s already has a deploy key titled %q", key.Repository, key.Title))
		}
		if len(there) > 0 {
			next := "To make a new key, set the secret to it"
			if fromItem {
				// The item's key is used as it is, so no new one is promised.
				next = "To set the secret to the key in the 1Password item, add that key to the repository if it is not there"
			}
			return nil, ferry.Errorf("Nothing was changed: %s. %s and then delete any other deploy key with that title, run this again with --replace and the same flags.", strings.Join(there, ", and "), next)
		}
	}

	var pair sshkey.Pair
	var lines []string
	if vault == nil {
		if opts.replace {
			unchecked, err := unusedItem(env, cfg, title)
			if err != nil {
				return nil, err
			}
			if unchecked != "" {
				lines = append(lines, unchecked)
			}
		}
		if pair, err = sshkey.Ed25519(env.Random); err != nil {
			return nil, err
		}
	} else {
		var made bool
		pair, made, err = itemKey(vault, title, opts.autoGenerate)
		if made {
			lines = append(lines, fmt.Sprintf("1Password generated a key as '%s' in the %s vault.", title, vault.Vault))
		}
		if err != nil {
			return lines, err
		}
		// Said outright, because --replace otherwise reads as making a new key.
		if !made {
			lines = append(lines, fmt.Sprintf("No new key was made: using the one already in the 1Password item '%s' in the %s vault. For a new key, change the key in that item, or rename or archive it and run with --auto-generate.", title, vault.Vault))
		}
	}

	// An item's key may be on the repository already, which GitHub would refuse to add again.
	registered := false
	for _, k := range all {
		if !sshkey.SamePublic(k.Key, pair.Public) {
			continue
		}
		if k.Title != key.Title {
			return lines, ferry.Errorf("Nothing was changed on GitHub: the key in '%s' is already the deploy key %q on %s. Delete that one, or set \"title\" to it.", title, k.Title, key.Repository)
		}
		if k.ReadOnly == key.Write {
			return lines, ferry.Errorf("Nothing was changed on GitHub: the key in '%s' is already a deploy key there, but %s. Delete it on GitHub, then run this with --replace and the same flags.", title, accessName(!k.ReadOnly))
		}
		registered = true
		old = slices.DeleteFunc(old, func(o github.DeployKey) bool { return o.ID == k.ID })
	}
	if registered {
		lines = append(lines, fmt.Sprintf("The key in '%s' is already the deploy key %q on %s (%s).", title, key.Title, key.Repository, accessName(key.Write)))
	} else {
		if err := repo.AddDeployKey(ctx, key.Title, pair.Public, !key.Write); err != nil {
			// The repository's own keys were looked at above, so a key in use is somewhere else.
			if vault != nil && github.KeyInUse(err) {
				return lines, ferry.Errorf("%v The key in the 1Password item '%s' is in use somewhere else on GitHub, so %s cannot take it: the secret and the older deploy keys are as they were. Remove it from where it is, or use another key: change the key in that item, or rename or archive it and run with --auto-generate.", err, title, key.Repository)
			}
			if vault != nil {
				return lines, ferry.Errorf("%v The key in the 1Password item '%s' was not added to %s: the secret and the older deploy keys are as they were. Run this again with --replace and the same flags.", err, title, key.Repository)
			}
			return lines, err
		}
		lines = append(lines, fmt.Sprintf("Added the deploy key %q to %s (%s).", key.Title, key.Repository, accessName(key.Write)))
	}

	// The new key is not deleted if this fails: a request that got no answer may still have
	// set the secret.
	if err := repo.SetSecret(ctx, key.Environment, key.Secret, pair.Private, sealing); err != nil {
		if vault != nil {
			return lines, ferry.Errorf("%v No older deploy key was deleted. Run this again with --replace and the same flags.", err)
		}
		return lines, ferry.Errorf("%v No older deploy key was deleted. Run this again with --replace.", err)
	}
	lines = append(lines, fmt.Sprintf("Set %s.", where))

	for i, k := range old {
		if err := repo.DeleteDeployKey(ctx, k.ID); err != nil {
			if vault != nil {
				return lines, ferry.Errorf("%v The secret holds the key in the 1Password item '%s', but %d older deploy key(s) titled %q are still there. Run this again with --replace and the same flags, or delete them on GitHub.", err, title, len(old)-i, key.Title)
			}
			return lines, ferry.Errorf("%v The secret holds the new key, but %d older deploy key(s) titled %q are still there. Run this again with --replace, or delete them on GitHub.", err, len(old)-i, key.Title)
		}
	}
	if len(old) > 0 {
		lines = append(lines, fmt.Sprintf("Deleted %d older deploy key(s) with that title.", len(old)))
	} else if secretSet && !registered {
		lines = append(lines, "No older deploy key had that title. If the secret held a key registered under another one, delete that key on GitHub.")
	}
	if vault != nil {
		return append(lines, fmt.Sprintf("The 1Password item '%s' is the copy of the private key. To change the key, change the key in that item and run this with --replace --source 1password.", title)), nil
	}
	return append(lines, "The only copy of the private key is that secret, which GitHub does not show again. To replace it, run this with --replace."), nil
}
