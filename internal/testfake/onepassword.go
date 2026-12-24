package testfake

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

// SSHItem is an SSH Key item the fake 1Password vault holds.
type SSHItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Public  string `json:"-"`
	Private string `json:"-"`
}

// NewSSHItem makes an ed25519 item. Its private half is PKCS #8, which is what
// `op item get --fields` prints.
func NewSSHItem(title string) *SSHItem {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		panic(err)
	}
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		panic(err)
	}
	return &SSHItem{
		Title:   title,
		Public:  strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic))),
		Private: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	}
}

// OnePassword stands in for the CLI's handling of SSH Key items. It is not checked against
// a real `op`.
type OnePassword struct {
	mu     sync.Mutex
	nextID int

	Items []*SSHItem
	// Calls is each command line, joined with spaces.
	Calls []string
	// Fail fails a command line that contains it.
	Fail string
}

// Add puts an item in the vault.
func (o *OnePassword) Add(item *SSHItem) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.add(item)
}

func (o *OnePassword) add(item *SSHItem) {
	o.nextID++
	item.ID = "item" + strconv.Itoa(o.nextID)
	o.Items = append(o.Items, item)
}

// quoted is a field as `op item get --fields` prints it: as a CSV field when it has to be.
func quoted(value string) string {
	if strings.ContainsAny(value, "\",\n") {
		value = `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
	}
	return value + "\n"
}

// Run is a onepassword.Runner.
func (o *OnePassword) Run(args []string, stdin string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	line := strings.Join(args, " ")
	o.Calls = append(o.Calls, line)
	if stdin != "" || (o.Fail != "" && strings.Contains(line, o.Fail)) {
		return "", errors.New("op failed")
	}
	switch {
	case len(args) > 1 && args[0] == "item" && args[1] == "list":
		out, err := json.Marshal(append([]*SSHItem{}, o.Items...))
		return string(out), err
	case len(args) > 1 && args[0] == "item" && args[1] == "create":
		i := slices.Index(args, "--title")
		if i < 0 || i+1 >= len(args) || !slices.Contains(args, "--ssh-generate-key") {
			return "", errors.New("unexpected op call")
		}
		o.add(NewSSHItem(args[i+1]))
		return "", nil
	case len(args) > 2 && args[0] == "item" && args[1] == "get":
		for _, item := range o.Items {
			if item.ID != args[2] {
				continue
			}
			if slices.Contains(args, "label=public key") {
				return quoted(item.Public), nil
			}
			if slices.Contains(args, "label=private key") && slices.Contains(args, "--reveal") {
				return quoted(item.Private), nil
			}
		}
		return "", errors.New("isn't an item")
	}
	return "", errors.New("unexpected op call")
}
