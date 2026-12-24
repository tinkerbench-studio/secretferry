// Package sshkey makes SSH key pairs in memory, so a private key never touches a
// file or another program's command line on its way to where it is kept.
package sshkey

import (
	"crypto/ed25519"
	"encoding/pem"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/tinkerbench-studio/secretferry/internal/ferry"
)

// Pair is an SSH key pair.
type Pair struct {
	// Private is in OpenSSH's format, with LF line endings and the final newline that
	// OpenSSH needs to load it. It is a secret: never print it or put it in an error.
	Private string
	// Public is the authorized_keys line, without a newline.
	Public string
}

// Ed25519 makes a new key pair from random; nil means crypto/rand. It has no passphrase,
// since it is for a machine to use.
func Ed25519(random io.Reader) (Pair, error) {
	public, private, err := ed25519.GenerateKey(random)
	if err != nil {
		return Pair{}, ferry.Errorf("could not make an SSH key")
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return Pair{}, ferry.Errorf("could not encode the SSH key")
	}
	sshPublic, err := ssh.NewPublicKey(public)
	if err != nil {
		return Pair{}, ferry.Errorf("could not encode the SSH public key")
	}
	return Pair{
		Private: string(pem.EncodeToMemory(block)),
		Public:  strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPublic))),
	}, nil
}
