// Package app is the command line: it parses arguments, reads the project's
// configuration and runs one command against the source and the target. It
// holds every decision about what the commands do; main only wires it to the
// process.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/tinkerbench-studio/secretferry/internal/browser"
	"github.com/tinkerbench-studio/secretferry/internal/config"
	"github.com/tinkerbench-studio/secretferry/internal/ferry"
	"github.com/tinkerbench-studio/secretferry/internal/prompt"
	"github.com/tinkerbench-studio/secretferry/internal/source/onepassword"
	"github.com/tinkerbench-studio/secretferry/internal/target/cloudflare"
	"github.com/tinkerbench-studio/secretferry/internal/target/github"
	"github.com/tinkerbench-studio/secretferry/internal/update"
	"github.com/tinkerbench-studio/secretferry/internal/value"
)

// Env is everything the commands touch outside themselves, so a test can
// replace each of it.
type Env struct {
	Stdin io.Reader
	// StdinIsTerminal says whether standard input is a person at a terminal, which is
	// what lets `config add-secret` ask questions. Nil means no.
	StdinIsTerminal func() bool
	Stdout          io.Writer
	Stderr          io.Writer
	Getenv          func(string) string
	Getwd           func() (string, error)
	// HTTP and BaseURL point the Cloudflare client somewhere else; empty means the real API.
	HTTP    *http.Client
	BaseURL string
	// OP runs the 1Password CLI.
	OP onepassword.Runner
	// WranglerToken is the optional fallback for a token.
	WranglerToken func() (string, error)
	// GHToken is the fallback for a GitHub token; GitHubURL points the GitHub client
	// somewhere else, and empty means the real API.
	GHToken   func() (string, error)
	GitHubURL string
	// ReadValue reads a value at the prompt or from standard input; nil uses the terminal.
	ReadValue func(promptText string) (string, error)
	// Random is where generated values come from; nil means crypto/rand.
	Random  io.Reader
	Version string
	// Environ is this process's environment, and Exec runs a command with one, for `run`.
	Environ func() []string
	Exec    func(ctx context.Context, argv, variables []string) (int, error)
	// OpenURL opens the page that makes an entry's value (config.Kind.CreatePage) in the
	// browser before the value is asked for; nil means none is opened.
	OpenURL func(address string) error
	// Update checks for a newer release and installs it; nil means no check and no upgrade.
	Update *update.Client
	// OutputIsTerminal says whether standard output and error both reach a person. Nil means no.
	OutputIsTerminal func() bool
}

// DefaultEnv is the real process.
func DefaultEnv(version string) Env {
	return Env{
		Stdin:           os.Stdin,
		StdinIsTerminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) },
		Stdout:          os.Stdout,
		Stderr:          os.Stderr,
		Getenv:          os.Getenv,
		Getwd:           os.Getwd,
		HTTP:            &http.Client{Timeout: httpTimeout},
		OP:              onepassword.ExecRunner(),
		WranglerToken:   cloudflare.WranglerAuthToken,
		GHToken:         github.CLIAuthToken,
		Version:         version,
		Environ:         os.Environ,
		Exec:            execCommand,
		OpenURL:         browser.Open,
		Update: &update.Client{
			BaseURL:    update.Releases,
			HTTP:       &http.Client{},
			GOOS:       runtime.GOOS,
			GOARCH:     runtime.GOARCH,
			CacheDir:   os.UserCacheDir,
			Executable: os.Executable,
			Now:        time.Now,
		},
		OutputIsTerminal: func() bool {
			return term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
		},
	}
}

const valueHint = "The value is never an argument: it is read from a prompt or standard input."

// Run executes one command line (without the program name) and returns the exit code.
func Run(args []string, env Env) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(env.Stdout, overview())
		return 2
	}
	switch args[0] {
	case "-h", "--help":
		_, _ = fmt.Fprintln(env.Stdout, overview())
		return 0
	case "help":
		text, ok := helpFor(args[1:])
		if !ok {
			// The words are not quoted: they may be the value itself.
			_, _ = fmt.Fprintln(env.Stderr, "There is no help for that. Run `secretferry --help` for the commands.")
			return 1
		}
		_, _ = fmt.Fprintln(env.Stdout, text)
		return 0
	case "version", "--version":
		if len(args) > 1 && (args[1] == "-h" || args[1] == "--help") {
			d, _ := docFor("version")
			_, _ = fmt.Fprintln(env.Stdout, commandHelp(d))
			return 0
		}
		_, _ = fmt.Fprintf(env.Stdout, "secretferry %s\n", env.Version)
		offerUpgrade(context.Background(), env)
		return 0
	}

	lines, err := dispatch(context.Background(), args, env)
	if len(lines) > 0 {
		_, _ = fmt.Fprintln(env.Stdout, strings.Join(lines, "\n"))
	}
	if errors.Is(err, errHelp) {
		return 0
	}
	var status exitStatus
	if errors.As(err, &status) {
		return int(status)
	}
	if err != nil {
		var known *ferry.Error
		if errors.As(err, &known) {
			_, _ = fmt.Fprintln(env.Stderr, known.Error())
		} else {
			// Anything unexpected is shown as a bare fact; it carries no value.
			_, _ = fmt.Fprintln(env.Stderr, "secretferry: an unexpected error stopped the command.")
		}
		return 1
	}
	// The config commands need no network, upgrade has just made its own check, and after run
	// the last word is the command's.
	if args[0] != "config" && args[0] != "upgrade" && args[0] != "run" {
		offerUpgrade(context.Background(), env)
	}
	return 0
}

func dispatch(ctx context.Context, args []string, env Env) ([]string, error) {
	command, rest := args[0], args[1:]
	if command == "config" {
		return dispatchConfig(rest, env)
	}
	if command == "upgrade" {
		if len(rest) == 1 && (rest[0] == "-h" || rest[0] == "--help") {
			d, _ := docFor(command)
			return []string{commandHelp(d)}, errHelp
		}
		if len(rest) > 0 {
			// Not quoted, like every unexpected word.
			return nil, ferry.Errorf("upgrade takes no options. %s", valueHint)
		}
		return nil, runUpgrade(ctx, env)
	}
	allowed, ok := commandFlags[command]
	if !ok {
		// The word is not quoted: it may be the value itself.
		return nil, ferry.Errorf("Unknown command. The commands are set, rotate, run, list, check, provision, deploy-key, config, upgrade and version. Run `secretferry --help` for what each does. %s", valueHint)
	}
	opts, err := parseOptions(command, rest, allowed)
	if errors.Is(err, errHelp) {
		d, _ := docFor(command)
		return []string{commandHelp(d)}, errHelp
	}
	if err != nil {
		return nil, err
	}
	cfg, err := loadConfig(opts.config, env)
	if err != nil {
		return nil, err
	}
	if command != "list" && command != "deploy-key" {
		if err := requireSecrets(cfg); err != nil {
			return nil, err
		}
	}

	switch command {
	case "set":
		return runSet(ctx, env, cfg, opts)
	case "rotate":
		return runRotate(ctx, env, cfg, opts)
	case "run":
		return runRun(ctx, env, cfg, opts)
	case "list":
		return runList(ctx, env, cfg)
	case "check":
		return runCheck(ctx, env, cfg)
	case "deploy-key":
		return runDeployKey(ctx, env, cfg, opts)
	default:
		return runProvision(ctx, env, cfg, opts)
	}
}

// configPath is --config, else the nearest secretferry.json.
func configPath(path string, env Env) (string, error) {
	if path != "" {
		return path, nil
	}
	dir, err := env.Getwd()
	if err != nil {
		return "", ferry.Errorf("could not find the working directory")
	}
	return config.Find(dir)
}

func loadConfig(path string, env Env) (*config.Config, error) {
	path, err := configPath(path, env)
	if err != nil {
		return nil, err
	}
	return config.Load(path)
}

// requireSecrets refuses a command that acts on a declared secret when the file declares none.
func requireSecrets(cfg *config.Config) error {
	if len(cfg.Kinds) > 0 {
		return nil
	}
	return ferry.Errorf("%s declares no secrets yet. Add one with `secretferry config add-secret` (see the README).", cfg.Path)
}

func connect(ctx context.Context, env Env, cfg *config.Config) (*cloudflare.Store, error) {
	creds, err := cloudflare.ResolveCredentials(cfg.Cloudflare.AccountID, env.Getenv, env.WranglerToken)
	if err != nil {
		return nil, err
	}
	if creds.TokenFrom == "wrangler auth token" {
		_, _ = io.WriteString(env.Stderr, "Using the token from `wrangler auth token`.\n")
	}
	client := cloudflare.New(creds, cfg.Cloudflare.Scopes)
	if env.HTTP != nil {
		client.HTTP = env.HTTP
	}
	if env.BaseURL != "" {
		client.BaseURL = env.BaseURL
	}
	return client.Store(ctx)
}

func vaultClient(env Env, cfg *config.Config) (*onepassword.Client, error) {
	if cfg.OnePassword.Vault == "" {
		return nil, ferry.Errorf("onePassword.vault is not set in %s, and this command reads or writes 1Password.", cfg.Path)
	}
	return &onepassword.Client{Vault: cfg.OnePassword.Vault, Run: env.OP}, nil
}

func readValue(env Env, promptText string) (string, error) {
	if env.ReadValue != nil {
		return env.ReadValue(promptText)
	}
	return prompt.ReadValue(promptText, env.Stdin, env.Stderr)
}

// oneName resolves --name or --secret to exactly one name.
func oneName(cfg *config.Config, opts *options, command string) (string, *config.Kind, error) {
	names, err := resolveNames(cfg, opts, command)
	if err != nil {
		return "", nil, err
	}
	if len(names) != 1 {
		return "", nil, ferry.Errorf("%s acts on one secret at a time, and this names %d.", command, len(names))
	}
	kind, _, _ := cfg.Match(names[0])
	return names[0], kind, nil
}

func resolveNames(cfg *config.Config, opts *options, command string) ([]string, error) {
	if len(opts.names) > 0 && opts.secret != "" {
		return nil, ferry.Errorf("Give --name or --secret, not both.")
	}
	if len(opts.names) > 0 {
		for _, name := range opts.names {
			if _, _, ok := cfg.Match(name); !ok {
				// Not quoted, like every word the user typed that is not yet known to be a name.
				return nil, ferry.Errorf("That is not a name the configuration produces. A name is %s.", cfg.Forms())
			}
		}
		return opts.names, nil
	}
	if opts.secret == "" {
		return nil, ferry.Errorf("%s needs --name (a name is %s), or --secret <kind> (%s) with --param for each placeholder. %s",
			command, cfg.Forms(), strings.Join(cfg.KindNames(), ", "), valueHint)
	}
	kind, ok := cfg.Kind(opts.secret)
	if !ok {
		return nil, ferry.Errorf("There is no such secret kind; the kinds are %s.", strings.Join(cfg.KindNames(), ", "))
	}
	return kind.Names(opts.params)
}

// chooseSource is the --source flag, else the configuration's source, else the prompt.
func chooseSource(cfg *config.Config, opts *options) string {
	if opts.source != "" {
		return opts.source
	}
	return cfg.Source
}

// given is what the chosen source came to.
type given struct {
	raw string
	// absent is set, in place of a value, when the source had none to give: a blank answer or blank
	// standard input, or no 1Password item. It holds the message to show if nothing is made instead.
	absent error
	// saved says that this run saved the value, typed at the prompt, as its 1Password item. It is
	// empty when it did not.
	saved string
}

// obtain returns the value to write to dest, from the source the command line or configuration chose.
func obtain(env Env, cfg *config.Config, opts *options, kind *config.Kind, name string, dest destination) (given, error) {
	switch chooseSource(cfg, opts) {
	case config.SourceOnePassword:
		return fromItem(env, cfg, kind, name, dest)
	case config.SourceStdin:
		raw, err := prompt.ReadStdin(env.Stdin, env.Stderr)
		if err != nil {
			return given{}, err
		}
		return blankIsAbsent(raw), nil
	default:
		hint := ""
		if opts.autoGenerate && kind.Generate != "" && cfg.OnePassword.Vault != "" {
			hint = "; Enter to have secretferry make one"
		}
		offerCreatePage(env, kind)
		raw, err := readValue(env, fmt.Sprintf("Value for %s (typed characters are not shown%s): ", printable(name), hint))
		if err != nil {
			return given{}, err
		}
		return blankIsAbsent(raw), nil
	}
}

// fromItem is obtain for the 1password source. An item that is there is used as it is and never
// changed. When the vault has none and the secret has no generate form, a person at a terminal is
// asked for the value, which is saved as the item and read back before the caller writes anything.
func fromItem(env Env, cfg *config.Config, kind *config.Kind, name string, dest destination) (given, error) {
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return given{}, err
	}
	title := cfg.ItemTitle(name)
	password, found, err := readItem(vault, title)
	if err != nil {
		return given{}, err
	}
	if found {
		return blankIsAbsent(password), nil
	}
	missing := fmt.Sprintf("1Password has no item '%s' in the %s vault.", title, vault.Vault)
	if kind.Generate != "" {
		return given{absent: ferry.Errorf("%s", missing)}, nil
	}
	if env.StdinIsTerminal == nil || !env.StdinIsTerminal() {
		return given{absent: ferry.Errorf("%s Run this at a terminal to be asked for the value and have it saved there.", missing)}, nil
	}

	offerCreatePage(env, kind)
	raw, err := readValue(env, fmt.Sprintf("%s\nValue for %s, to save as that item (typed characters are not shown; Enter to stop): ", printable(missing), printable(name)))
	if err != nil {
		return given{}, err
	}
	if strings.TrimSpace(raw) == "" {
		return given{absent: ferry.Errorf("%s No value was given, so nothing was saved.", missing)}, nil
	}
	// Refused before it is saved, so that a mistyped value does not become the copy.
	v, err := checkedValue(raw, kind, dest.maxBytes())
	if err != nil {
		return given{}, err
	}
	// The prompt can stay open for minutes, so the vault is listed again before saving.
	there, err := vault.Has(title)
	if err != nil {
		return given{}, err
	}
	if there {
		return given{}, ferry.Errorf("The %s vault now has an item '%s', added while the value was asked for, so nothing was saved. Run this again to use that item.", vault.Vault, title)
	}
	if err := vault.Create(title, v, itemNotes(kind, name)); err != nil {
		return given{}, err
	}
	if back, _, err := vault.Get(title); err != nil || back != v {
		return given{}, ferry.Errorf("The 1Password copy does not match; stopped before %s. Correct or remove the item '%s' in the %s vault before running this again.", dest.holder(), title, vault.Vault)
	}
	return given{raw: v, saved: fmt.Sprintf("Saved the value as '%s' in the %s vault, then read it back.", title, vault.Vault)}, nil
}

// itemNotes is the command that uses an item, kept in its notes.
func itemNotes(kind *config.Kind, name string) string {
	if kind.Target != nil && kind.Target.Type == config.TargetEnv {
		return fmt.Sprintf("secretferry run --name %s -- <command>", name)
	}
	return fmt.Sprintf("secretferry set --name %s --source 1password", name)
}

// readItem is vault.Get for a caller that makes an item when there is none. A failed read does not
// say why, so the vault is then listed: found is false, with no error, only when the list has no
// such title, so that a second item is never made.
func readItem(vault *onepassword.Client, title string) (password string, found bool, err error) {
	password, found, err = vault.Get(title)
	if err != nil || found {
		return password, found, err
	}
	there, err := vault.Has(title)
	if err != nil {
		return "", false, err
	}
	if there {
		return "", false, ferry.Errorf("The %s vault has an item '%s', but `op` could not read its password: it may have no password field, or more than one item may have that title.", vault.Vault, title)
	}
	return "", false, nil
}

// keptLine is for a write that failed after the value was saved in 1Password.
func keptLine(saved string) []string {
	if saved == "" {
		return nil
	}
	return []string{saved + " The item is still there, and running this again uses it."}
}

// offerCreatePage sends the person who is about to be prompted to the page where the value is
// made. It does nothing when the kind names none, or when standard input is not a terminal, as
// then nobody is prompted. The address is printed first, so a browser that does not open costs
// a copy and paste and not the run.
func offerCreatePage(env Env, kind *config.Kind) {
	page := kind.CreatePage()
	if page == "" || env.StdinIsTerminal == nil || !env.StdinIsTerminal() {
		return
	}
	_, _ = fmt.Fprintf(env.Stderr, "Make the value here: %s\n", page)
	if env.OpenURL == nil {
		return
	}
	if err := env.OpenURL(page); err != nil {
		_, _ = io.WriteString(env.Stderr, "Could not open a browser; open that address yourself.\n")
	}
}

// blankIsAbsent says a value that is only whitespace was not given.
func blankIsAbsent(raw string) given {
	if strings.TrimSpace(raw) == "" {
		return given{absent: ferry.Errorf("The value is empty.")}
	}
	return given{raw: raw}
}

// backup is what finding or making a secret's 1Password copy came to.
type backup struct {
	value   string
	existed bool // the item was already there
	created bool // this run made the value and saved the item
}

// backedUpValue returns the value the secret's 1Password item holds. If there is no item, it makes
// a value in the kind's generate form and saves it as one. Either way it reads the item back and
// stops unless the copy matches, and refuses a value the kind's rule rejects, so what the caller
// goes on to send to holder, which never shows it again, has a copy that is known to read back.
// label, if any, begins the messages.
func backedUpValue(env Env, cfg *config.Config, vault *onepassword.Client, kind *config.Kind, name, label, holder string) (backup, error) {
	prefix := ""
	if label != "" {
		prefix = label + " "
	}
	title := cfg.ItemTitle(name)

	v, found, err := readItem(vault, title)
	if err != nil {
		return backup{}, err
	}
	b := backup{value: v, existed: found}
	if !found {
		if kind.Generate == "" {
			return b, ferry.Errorf("%s1Password has no item '%s', and %q has no \"generate\" in the configuration, so there is nothing to make.", prefix, title, kind.Kind)
		}
		if b.value, err = value.Generate(kind.Generate, env.Random); err != nil {
			return b, err
		}
		notes := fmt.Sprintf("secretferry set --name %s --source 1password", name)
		if err := vault.Create(title, b.value, notes); err != nil {
			return b, err
		}
		b.created = true
	}

	if back, _, err := vault.Get(title); err != nil || back != b.value {
		return b, ferry.Errorf("%sThe 1Password copy does not match; stopped before %s.", prefix, holder)
	}
	if err := kind.Rule.Check(b.value); err != nil {
		return b, ferry.Errorf("%sThe value in 1Password is not acceptable for %s: %v", prefix, name, err)
	}
	return b, nil
}

func runSet(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	name, kind, err := oneName(cfg, opts, "set")
	if err != nil {
		return nil, err
	}
	dest, err := (&targets{env: env, cfg: cfg}).open(ctx, name)
	if err != nil {
		return nil, err
	}
	// Neither command asks for the value until it knows it will write.
	if exists, err := dest.exists(ctx); err != nil {
		return nil, err
	} else if exists {
		return nil, ferry.Errorf("%s is already set. To replace its value, use rotate.", name)
	}

	announce(env, cfg, name, dest)
	got, err := obtain(env, cfg, opts, kind, name, dest)
	if err != nil {
		return nil, err
	}
	var v string
	var lines []string
	switch {
	case got.absent == nil:
		// A value was given. It is used as it is or refused: never replaced by a made one.
		if v, err = checkedValue(got.raw, kind, dest.maxBytes()); err != nil {
			return nil, err
		}
		lines = []string{
			setLine(name, dest),
			dest.holder() + " does not show a value again, to anyone, so the only copy is the one you made before this ran (a password manager, or the file it was read from).",
		}
		if got.saved != "" {
			lines = []string{
				got.saved,
				setLine(name, dest),
				dest.holder() + " does not show a value again, to anyone, so that 1Password item is the copy.",
			}
		}
	case !opts.autoGenerate:
		return nil, got.absent
	default:
		if v, lines, err = autoGenerated(env, cfg, kind, name, dest); err != nil {
			return nil, err
		}
	}
	if err := dest.create(ctx, v); err != nil {
		return keptLine(got.saved), err
	}
	return lines, nil
}

// announce says where a value is about to go and which configuration says so. set and rotate
// call it before they read the value, so that a file found in a parent directory, or one that
// names another repository, is seen while stopping still sends nothing.
func announce(env Env, cfg *config.Config, name string, dest destination) {
	_, _ = fmt.Fprintf(env.Stderr, "Destination of %s: %s.\nConfiguration: %s\n", printable(name), dest.describe(), printable(cfg.Path))
}

// printable is s as it is, or quoted with escapes when it holds a character that could move the
// cursor, start a new line or reorder the text on a terminal, or a byte that is not UTF-8, which a
// terminal may act on by itself.
func printable(s string) string {
	if !utf8.ValidString(s) || strings.IndexFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

// setLine says a secret was set, and where when that is not Secrets Store.
func setLine(name string, dest destination) string {
	if _, ok := dest.(*githubSecret); ok {
		return fmt.Sprintf("Set %s %s.", name, dest.place())
	}
	return fmt.Sprintf("Set %s.", name)
}

// autoGenerated is the value for a secret that was given none: whatever its 1Password item already
// holds, or a value made in the kind's generate form and saved as that item first. The lines
// say which, and that the item is now the copy.
func autoGenerated(env Env, cfg *config.Config, kind *config.Kind, name string, dest destination) (string, []string, error) {
	if cfg.OnePassword.Vault == "" {
		return "", nil, ferry.Errorf("--auto-generate saves the value it makes in 1Password before setting it, so onePassword.vault must be set in %s.", cfg.Path)
	}
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return "", nil, err
	}
	b, err := backedUpValue(env, cfg, vault, kind, name, "", dest.holder())
	if err != nil {
		return "", nil, err
	}
	title := cfg.ItemTitle(name)
	var made string
	if b.created {
		made = fmt.Sprintf("Made the value (%s) and saved it as '%s' in the %s vault, then read it back.", kind.Generate, title, vault.Vault)
	} else {
		made = fmt.Sprintf("No value was given, so it used the one already saved as '%s' in the %s vault.", title, vault.Vault)
	}
	return b.value, []string{
		made,
		setLine(name, dest),
		dest.holder() + " does not show a value again, to anyone, so that 1Password item is the copy.",
	}, nil
}

func runRotate(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	name, kind, err := oneName(cfg, opts, "rotate")
	if err != nil {
		return nil, err
	}
	// A rotation replaces a value the target cannot give back: the name is typed again, so a
	// recalled command line does not rotate a key by itself (it is no guard against pasting
	// the name twice).
	if opts.confirm != name {
		return nil, ferry.Errorf("rotate replaces the value for good: %s Repeat the name as --confirm %s to go on.", kind.Rotation(), name)
	}
	dest, err := (&targets{env: env, cfg: cfg}).open(ctx, name)
	if err != nil {
		return nil, err
	}
	exists, err := dest.exists(ctx)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ferry.Errorf("%s is not set yet. To create it, use set.", name)
	}
	announce(env, cfg, name, dest)
	v, saved, err := finalValue(env, cfg, opts, kind, name, dest)
	if err != nil {
		return nil, err
	}
	if err := dest.replace(ctx, v); err != nil {
		return keptLine(saved), err
	}
	var lines []string
	if saved != "" {
		lines = append(lines, saved)
	}
	return append(lines,
		fmt.Sprintf("Rotated %s.", name),
		"The old value is replaced in place and cannot be read back: anything that depended on it stays unreadable unless the old value was kept.",
	), nil
}

// finalValue is rotate's value: one that was given, and accepted. saved is as in given.
func finalValue(env Env, cfg *config.Config, opts *options, kind *config.Kind, name string, dest destination) (v, saved string, err error) {
	got, err := obtain(env, cfg, opts, kind, name, dest)
	if err != nil {
		return "", "", err
	}
	if got.absent != nil {
		return "", "", got.absent
	}
	v, err = checkedValue(got.raw, kind, dest.maxBytes())
	return v, got.saved, err
}

// checkedValue is a value as given, once it is known to fit the store and the kind's rule.
func checkedValue(raw string, kind *config.Kind, maxBytes int) (string, error) {
	v, err := value.Normalise(raw, maxBytes)
	if err != nil {
		return "", err
	}
	if err := kind.Rule.Check(v); err != nil {
		return "", err
	}
	return v, nil
}

// runList lists Secrets Store's names, then those of each GitHub store a secret's target
// names, under a heading. Only names: neither service shows a value.
func runList(ctx context.Context, env Env, cfg *config.Config) ([]string, error) {
	t := &targets{env: env, cfg: cfg}
	var lines []string
	if cfg.UsesCloudflare() {
		store, err := t.cloudflareStore(ctx)
		if err != nil {
			return nil, err
		}
		if lines, err = store.Names(ctx); err != nil {
			return nil, err
		}
	}
	for _, listing := range githubListings(cfg) {
		names, err := t.githubNames(ctx, listing)
		if err != nil {
			return nil, err
		}
		lines = append(lines, "GitHub "+listing.title()+":")
		if len(names) == 0 {
			lines = append(lines, "  (none)")
		}
		for _, name := range names {
			lines = append(lines, "  "+name)
		}
	}
	return lines, nil
}

// runCheck lists the secrets nothing in the configuration would have let this tool write: in
// Secrets Store those no name template of a secret without a target produces, and in each GitHub
// store those no target or deploy key names.
func runCheck(ctx context.Context, env Env, cfg *config.Config) ([]string, error) {
	t := &targets{env: env, cfg: cfg}
	var lines, failures []string
	if cfg.UsesCloudflare() {
		store, err := t.cloudflareStore(ctx)
		if err != nil {
			return nil, err
		}
		names, err := store.Names(ctx)
		if err != nil {
			return nil, err
		}
		var strays, moved, local []string
		for _, name := range names {
			switch kind, _, ok := cfg.Match(name); {
			case !ok:
				strays = append(strays, name)
			case kind.Target != nil && kind.Target.Type == config.TargetEnv:
				local = append(local, name)
			case kind.Target != nil:
				// Such as the copy left behind when a secret was moved to GitHub.
				moved = append(moved, name)
			}
		}
		if len(strays) == 0 && len(moved) == 0 && len(local) == 0 {
			lines = append(lines, fmt.Sprintf("All %d secrets in the store follow the naming convention.", len(names)))
		}
		if len(strays) > 0 {
			lines = append(lines, "These secrets match no name template in the configuration:")
			for _, stray := range strays {
				lines = append(lines, "  "+stray)
			}
			failures = append(failures, fmt.Sprintf("%d of %d secrets do not follow the naming convention.", len(strays), len(names)))
		}
		if len(moved) > 0 {
			lines = append(lines, "These secrets are in Secrets Store, but the configuration writes them to GitHub:")
			for _, name := range moved {
				lines = append(lines, "  "+name)
			}
			failures = append(failures, fmt.Sprintf("%d of %d secrets in Secrets Store belong to a GitHub target.", len(moved), len(names)))
		}
		if len(local) > 0 {
			lines = append(lines, "These secrets are in Secrets Store, but the configuration keeps them for `secretferry run`:")
			for _, name := range local {
				lines = append(lines, "  "+name)
			}
			failures = append(failures, fmt.Sprintf("%d of %d secrets in Secrets Store belong to an env target.", len(local), len(names)))
		}
	}
	for _, listing := range githubListings(cfg) {
		names, err := t.githubNames(ctx, listing)
		if err != nil {
			return lines, err
		}
		var strays []string
		for _, name := range names {
			if !listing.declared[name] {
				strays = append(strays, name)
			}
		}
		if len(strays) == 0 {
			lines = append(lines, fmt.Sprintf("All %d GitHub %s are in the configuration.", len(names), listing.title()))
			continue
		}
		lines = append(lines, "These GitHub "+listing.title()+" are not in the configuration:")
		for _, stray := range strays {
			lines = append(lines, "  "+stray)
		}
		failures = append(failures, fmt.Sprintf("%d of %d GitHub %s are not in the configuration.", len(strays), len(names), listing.title()))
	}
	if len(failures) > 0 {
		return lines, ferry.Errorf("%s", strings.Join(failures, " "))
	}
	return lines, nil
}

// runProvision, for each name in order: reuses the 1Password item if an earlier
// run made one (never a second), else makes the key and saves it; reads the
// item back and stops unless it matches; then sets it in its target unless it
// is already there. Every target is opened first, so a token or environment that
// cannot be used stops the run before anything is made or saved. Safe to run again after a failure. It returns lines naming
// outcomes only.
func runProvision(ctx context.Context, env Env, cfg *config.Config, opts *options) ([]string, error) {
	names, err := resolveNames(cfg, opts, "provision")
	if err != nil {
		return nil, err
	}
	vault, err := vaultClient(env, cfg)
	if err != nil {
		return nil, err
	}
	t := &targets{env: env, cfg: cfg}
	destinations := map[string]destination{}
	for _, name := range names {
		if destinations[name], err = t.open(ctx, name); err != nil {
			return nil, err
		}
	}

	var lines []string
	for _, name := range names {
		dest := destinations[name]
		kind, _, _ := cfg.Match(name)
		label := "[" + name + "]"
		title := cfg.ItemTitle(name)

		b, err := backedUpValue(env, cfg, vault, kind, name, label, dest.holder())
		switch {
		case b.created:
			lines = append(lines, fmt.Sprintf("%s saved '%s' in the %s vault.", label, title, vault.Vault))
		case b.existed:
			lines = append(lines, fmt.Sprintf("%s 1Password already has '%s'; using that value.", label, title))
		}
		if err != nil {
			return lines, err
		}
		v := b.value

		if exists, err := dest.exists(ctx); err != nil {
			return lines, err
		} else if exists {
			lines = append(lines, fmt.Sprintf("%s %s is already set %s; nothing to do.", label, name, dest.place()))
			continue
		}
		if err := dest.create(ctx, v); err != nil {
			return lines, err
		}
		lines = append(lines, fmt.Sprintf("%s set %s.", label, dest.place()))
	}
	return append(lines, "Now check: secretferry list"), nil
}

// ---- options ----

type options struct {
	config  string
	names   []string
	secret  string
	params  map[string][]string
	confirm string
	source  string
	account string
	vault   string

	// set
	autoGenerate bool

	// run: what follows --
	command []string

	// deploy-key
	key     string
	replace bool
	check   bool

	// config add-secret
	kind          string
	template      string
	rule          string
	message       string
	generate      string
	rotateWarning string
	patterns      []string
	defaults      []string
}

var commandFlags = map[string][]string{
	"set":       {"config", "name", "secret", "param", "source", "auto-generate"},
	"rotate":    {"config", "name", "secret", "param", "source", "confirm"},
	"list":      {"config"},
	"check":     {"config"},
	"provision": {"config", "name", "secret", "param"},
	"run":       {"config", "name"},

	"deploy-key": {"config", "key", "source", "auto-generate", "replace", "check"},

	"config validate": {"config"},
	"config init":     {"config", "account", "vault"},
	"config add-secret": {
		"config", "kind", "template", "pattern", "rule", "message", "generate", "default", "rotate-warning",
	},
}

type listFlag struct{ values []string }

func (l *listFlag) String() string     { return strings.Join(l.values, ",") }
func (l *listFlag) Set(s string) error { l.values = append(l.values, s); return nil }

// parseOptions reads the flags a command takes. There is no option for the
// value, and an unknown option or a stray word is refused without being quoted,
// since it may be the value itself.
func parseOptions(command string, args []string, allowed []string) (*options, error) {
	set := flag.NewFlagSet(command, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	has := func(name string) bool {
		for _, a := range allowed {
			if a == name {
				return true
			}
		}
		return false
	}
	var names, params, configs, secrets, confirms, sources, accounts, vaults listFlag
	var kinds, templates, patterns, rules, messages, generates, defaults, warnings listFlag
	var keys listFlag
	var autoGenerate, replace, check bool
	if has("config") {
		set.Var(&configs, "config", "")
	}
	if has("name") {
		set.Var(&names, "name", "")
	}
	if has("secret") {
		set.Var(&secrets, "secret", "")
	}
	if has("param") {
		set.Var(&params, "param", "")
	}
	if has("confirm") {
		set.Var(&confirms, "confirm", "")
	}
	if has("source") {
		set.Var(&sources, "source", "")
	}
	if has("auto-generate") {
		set.BoolVar(&autoGenerate, "auto-generate", false, "")
	}
	if has("key") {
		set.Var(&keys, "key", "")
	}
	if has("replace") {
		set.BoolVar(&replace, "replace", false, "")
	}
	if has("check") {
		set.BoolVar(&check, "check", false, "")
	}
	if has("account") {
		set.Var(&accounts, "account", "")
	}
	if has("vault") {
		set.Var(&vaults, "vault", "")
	}
	for flagName, target := range map[string]*listFlag{
		"kind": &kinds, "template": &templates, "pattern": &patterns, "rule": &rules, "message": &messages,
		"generate": &generates, "default": &defaults, "rotate-warning": &warnings,
	} {
		if has(flagName) {
			set.Var(target, flagName, "")
		}
	}

	// What follows -- is the command run starts, with options of its own.
	var after []string
	if command == "run" {
		if i := slices.Index(args, "--"); i >= 0 {
			args, after = args[:i], args[i+1:]
		}
	}
	if err := set.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, errHelp
		}
		return nil, ferry.Errorf("Only --%s are options for %s. %s", strings.Join(allowed, ", --"), command, valueHint)
	}
	if set.NArg() > 0 {
		return nil, ferry.Errorf("Unexpected word. %s", valueHint)
	}

	opts := &options{params: map[string][]string{}, command: after, autoGenerate: autoGenerate, replace: replace, check: check}
	once := func(flagName string, l listFlag) (string, error) {
		if len(l.values) > 1 {
			return "", ferry.Errorf("--%s was given more than once.", flagName)
		}
		if len(l.values) == 1 {
			return l.values[0], nil
		}
		return "", nil
	}
	var err error
	if opts.config, err = once("config", configs); err != nil {
		return nil, err
	}
	if opts.key, err = once("key", keys); err != nil {
		return nil, err
	}
	if opts.secret, err = once("secret", secrets); err != nil {
		return nil, err
	}
	if opts.confirm, err = once("confirm", confirms); err != nil {
		return nil, err
	}
	if opts.source, err = once("source", sources); err != nil {
		return nil, err
	}
	if opts.account, err = once("account", accounts); err != nil {
		return nil, err
	}
	if opts.vault, err = once("vault", vaults); err != nil {
		return nil, err
	}
	for flagName, dest := range map[string]struct {
		from listFlag
		to   *string
	}{
		"kind": {kinds, &opts.kind}, "template": {templates, &opts.template}, "rule": {rules, &opts.rule},
		"message": {messages, &opts.message}, "generate": {generates, &opts.generate},
		"rotate-warning": {warnings, &opts.rotateWarning},
	} {
		if *dest.to, err = once(flagName, dest.from); err != nil {
			return nil, err
		}
	}
	opts.patterns, opts.defaults = patterns.values, defaults.values
	// Not quoted, like every word the user typed that is not yet known to be one of ours.
	if opts.source != "" && !config.ValidSource(opts.source) {
		return nil, ferry.Errorf("That is not a source; the sources are %s.", strings.Join(config.Sources, ", "))
	}
	opts.names = names.values
	if command != "provision" && command != "run" && len(names.values) > 1 {
		return nil, ferry.Errorf("--name was given more than once.")
	}
	for _, p := range params.values {
		key, val, ok := strings.Cut(p, "=")
		if !ok || key == "" || val == "" {
			return nil, ferry.Errorf("--param takes name=value, such as --param env=staging.")
		}
		opts.params[key] = append(opts.params[key], val)
	}
	return opts, nil
}
