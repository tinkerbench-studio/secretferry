package sshkey

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestEd25519MakesAPairThatBelongsTogether(t *testing.T) {
	pair, err := Ed25519(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(pair.Private))
	if err != nil {
		t.Fatal("the private key does not parse")
	}
	if got := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))); got != pair.Public {
		t.Errorf("the public half is not the private key's")
	}
	if !strings.HasPrefix(pair.Public, "ssh-ed25519 ") || strings.ContainsAny(pair.Public, "\r\n") {
		t.Errorf("public key %q", pair.Public)
	}
	if strings.Contains(pair.Private, "\r") || !strings.HasSuffix(pair.Private, "-----END OPENSSH PRIVATE KEY-----\n") {
		t.Errorf("the private key needs LF line endings and a final newline")
	}
	other, err := Ed25519(nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.Public == pair.Public {
		t.Error("two keys are the same")
	}
}

// OpenSSH is what loads the key in a workflow. The key here is made for this test and thrown away.
func TestOpenSSHLoadsTheKey(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	pair, err := Ed25519(nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte(pair.Private), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(keygen, "-y", "-P", "", "-f", path).Output() //nolint:gosec // fixed arguments and the test's own file
	if err != nil {
		t.Fatalf("ssh-keygen could not load the key: %v", err)
	}
	if !strings.HasPrefix(string(out), pair.Public) {
		t.Errorf("ssh-keygen read a different public key")
	}
}

func TestFromPrivateKeepsTheKeyAndSamePublicIgnoresComments(t *testing.T) {
	pair, err := Ed25519(nil)
	if err != nil {
		t.Fatal(err)
	}
	again, err := FromPrivate(strings.ReplaceAll(pair.Private, "\n", "\r\n"))
	if err != nil || again.Public != pair.Public || strings.Contains(again.Private, "\r") {
		t.Fatalf("FromPrivate: %v", err)
	}
	if !SamePublic(pair.Public+" a comment", again.Public) || SamePublic("nonsense", "nonsense") {
		t.Error("SamePublic")
	}
}
