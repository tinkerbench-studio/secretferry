package onepassword

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// FindSSHKey returns the id of the SSH Key item with exactly this title. found is false only
// when the vault was listed and has none, so that a failure to look is never taken for an
// absent item, which would have a second one made. With more than one of the title, found is
// true and err says so.
func (c *Client) FindSSHKey(title string) (id string, found bool, err error) {
	out, runErr := c.Run([]string{"item", "list", "--vault", c.Vault, "--categories", "SSH Key", "--format", "json"}, "")
	if runErr != nil {
		if errors.Is(runErr, ErrNotInstalled) {
			return "", false, runErr
		}
		return "", false, ferry.Errorf("The 1Password CLI could not list the items in the %s vault: is `op` signed in?", c.Vault)
	}
	var items []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	// op prints nothing, not [], for some empty lists.
	if strings.TrimSpace(out) != "" {
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			return "", false, ferry.Errorf("The 1Password CLI's list of items is not the JSON expected.")
		}
	}
	for _, item := range items {
		if item.Title != title {
			continue
		}
		if found {
			return "", true, ferry.Errorf("The %s vault has more than one SSH Key item titled '%s'; leave one.", c.Vault, title)
		}
		id, found = item.ID, true
	}
	return id, found, nil
}

// PublicKey is an SSH Key item's public key. It does not ask for the private one.
func (c *Client) PublicKey(id string) (string, error) {
	return c.sshField([]string{"item", "get", id, "--vault", c.Vault, "--fields", "label=public key"})
}

// PrivateKey is an SSH Key item's private key, in whatever form op prints it. It is a secret.
func (c *Client) PrivateKey(id string) (string, error) {
	return c.sshField([]string{"item", "get", id, "--vault", c.Vault, "--fields", "label=private key", "--reveal"})
}

func (c *Client) sshField(args []string) (string, error) {
	out, err := c.Run(args, "")
	if err != nil {
		if errors.Is(err, ErrNotInstalled) {
			return "", err
		}
		return "", ferry.Errorf("The 1Password CLI could not read the SSH key: is `op` signed in?")
	}
	return unquote(strings.TrimRight(out, "\r\n")), nil
}

// GenerateSSHKey has 1Password make an ed25519 key as a new SSH Key item. The key is made
// there, so no private key is sent to op.
func (c *Client) GenerateSSHKey(title string) error {
	_, err := c.Run([]string{"item", "create", "--category", "ssh", "--title", title, "--vault", c.Vault, "--ssh-generate-key", "ed25519"}, "")
	if err != nil {
		if errors.Is(err, ErrNotInstalled) {
			return err
		}
		return ferry.Errorf("The 1Password CLI could not make the SSH key item: is `op` signed in, with write access to the vault?")
	}
	return nil
}
