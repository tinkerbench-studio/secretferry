package app

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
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
	token, from, err := github.ResolveToken(env.Getenv, env.GHToken)
	if err != nil {
		return nil, err
	}
	if from == github.FromCLI {
		_, _ = io.WriteString(env.Stderr, "Using the token from `gh auth token`.\n")
	}
	repo := github.New(token, repository)
	if env.HTTP != nil {
		repo.HTTP = env.HTTP
	}
	if env.GitHubURL != "" {
		repo.BaseURL = env.GitHubURL
	}
	return repo, nil
}

// runDeployKey makes a key pair, registers the public half as a deploy key and sets the
// private half as an environment secret, and only then deletes the keys it replaces: those
// with the same title. A run that fails part-way leaves whatever key the secret holds in
// place, and running it again with --replace finishes the job. The private half is made in
// memory and goes nowhere but into the secret.
func runDeployKey(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	key, err := chooseDeployKey(cfg, opts)
	if err != nil {
		return nil, err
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
			return nil, ferry.Errorf("Nothing was changed: %s. To make a new key, set the secret to it and then delete the old deploy key with that title, run this again with --replace.", strings.Join(there, ", and "))
		}
	}

	pair, err := sshkey.Ed25519(env.Random)
	if err != nil {
		return nil, err
	}
	if err := repo.AddDeployKey(ctx, key.Title, pair.Public, !key.Write); err != nil {
		return nil, err
	}
	access := "read only"
	if key.Write {
		access = "read and write"
	}
	lines := []string{fmt.Sprintf("Added the deploy key %q to %s (%s).", key.Title, key.Repository, access)}

	// The new key is not deleted if this fails: a request that got no answer may still have
	// set the secret.
	if err := repo.SetSecret(ctx, key.Environment, key.Secret, pair.Private, sealing); err != nil {
		return lines, ferry.Errorf("%v No older deploy key was deleted. Run this again with --replace.", err)
	}
	lines = append(lines, fmt.Sprintf("Set %s.", where))

	for i, k := range old {
		if err := repo.DeleteDeployKey(ctx, k.ID); err != nil {
			return lines, ferry.Errorf("%v The secret holds the new key, but %d older deploy key(s) titled %q are still there. Run this again with --replace, or delete them on GitHub.", err, len(old)-i, key.Title)
		}
	}
	if len(old) > 0 {
		lines = append(lines, fmt.Sprintf("Deleted %d older deploy key(s) with that title.", len(old)))
	} else if secretSet {
		lines = append(lines, "No older deploy key had that title. If the secret held a key registered under another one, delete that key on GitHub.")
	}
	return append(lines, "The only copy of the private key is that secret, which GitHub does not show again. To replace it, run this with --replace."), nil
}
