// Package sshkey makes and reads SSH key pairs in memory, so a private key never touches a
// file or another program's command line on its way to where it is kept.
package sshkey

import (
	"bytes"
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

// FromPrivate is the pair of a private key in PEM, OpenSSH's format or PKCS #8, without a
// passphrase. The pair's private half is rewritten in OpenSSH's format with LF line endings.
func FromPrivate(private string) (Pair, error) {
	key, err := ssh.ParseRawPrivateKey([]byte(strings.ReplaceAll(private, "\r", "") + "\n"))
	if err != nil {
		// The parser's error is not quoted: it came from reading the key.
		return Pair{}, ferry.Errorf("it is not a private key this can read, without a passphrase")
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return Pair{}, ferry.Errorf("it is not a kind of SSH key this can use")
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return Pair{}, ferry.Errorf("could not encode the SSH key")
	}
	return Pair{
		Private: string(pem.EncodeToMemory(block)),
		Public:  strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
	}, nil
}

// SamePublic reports whether two authorized_keys lines hold the same public key, whatever
// their comments. A line that does not parse matches nothing.
func SamePublic(a, b string) bool {
	x, _, _, _, errA := ssh.ParseAuthorizedKey([]byte(a))
	y, _, _, _, errB := ssh.ParseAuthorizedKey([]byte(b))
	return errA == nil && errB == nil && bytes.Equal(x.Marshal(), y.Marshal())
}
