package audit

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	KeyFileSetting = "OBSERVEBASE_EE_AUDIT_KEY_FILE"
	maxKeyFile     = 64 << 10
	keyIDBytes     = 8
)

var (
	ErrNoKey = errors.New("no audit key file is set, so nothing can be signed or verified")

	errKeyUnreadable = errors.New("the key file cannot be read")
)

type Keys struct {
	signer  ed25519.PrivateKey
	trusted map[string]ed25519.PublicKey
}

func ReadKeys(lookup func(string) (string, bool)) (*Keys, error) {
	path, _ := lookup(KeyFileSetting)
	if path = strings.TrimSpace(path); path == "" {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxKeyFile {
		return nil, errKeyUnreadable
	}
	content, err := os.ReadFile(path) //nolint:gosec // the operator names this path in the server's own environment
	if err != nil {
		return nil, errKeyUnreadable
	}
	return ParseKeys(content)
}

func ParseKeys(content []byte) (*Keys, error) {
	keys := &Keys{trusted: map[string]ed25519.PublicKey{}}
	for block, rest := pem.Decode(content); block != nil; block, rest = pem.Decode(rest) {
		public, err := keys.add(block)
		if err != nil {
			return nil, err
		}
		keys.trusted[keyID(public)] = public
	}
	if len(keys.trusted) == 0 {
		return nil, errors.New("the key file holds no PEM key")
	}
	return keys, nil
}

func (k *Keys) add(block *pem.Block) (ed25519.PublicKey, error) {
	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		private, ok := parsed.(ed25519.PrivateKey)
		if err != nil || !ok {
			return nil, errors.New("the private key in the key file is not an Ed25519 key")
		}
		if k.signer != nil {
			return nil, errors.New("the key file holds more than one private key; keep only the public key of an older one")
		}
		k.signer = private
		return private.Public().(ed25519.PublicKey), nil
	case "PUBLIC KEY":
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		public, ok := parsed.(ed25519.PublicKey)
		if err != nil || !ok {
			return nil, errors.New("a public key in the key file is not an Ed25519 key")
		}
		return public, nil
	}
	return nil, fmt.Errorf("the key file holds a %q block; it takes PRIVATE KEY and PUBLIC KEY", block.Type)
}

func (k *Keys) Signs() bool { return k != nil && k.signer != nil }

func (k *Keys) sign(c *Checkpoint) {
	c.KeyID = keyID(k.signer.Public().(ed25519.PublicKey))
	c.Signature = ed25519.Sign(k.signer, c.message())
}

func (k *Keys) knows(id string) bool {
	_, known := k.trusted[id]
	return known
}

func (k *Keys) signed(c Checkpoint) bool {
	public, known := k.trusted[c.KeyID]
	return known && ed25519.Verify(public, c.message(), c.Signature)
}

func keyID(public ed25519.PublicKey) string {
	sum := sha256.Sum256(public)
	return hex.EncodeToString(sum[:keyIDBytes])
}
