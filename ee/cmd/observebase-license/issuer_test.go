package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
)

type fakeKMS map[string]crypto.Signer

func newFakeKMS(t *testing.T, license crypto.Signer) fakeKMS {
	t.Helper()
	kms := fakeKMS{"alias/license": license, "alias/other": licensetest.NewIssuer(t).Key}
	for alias, params := range map[string]mldsa.Parameters{"alias/ml-dsa-44": mldsa.MLDSA44(), "alias/ml-dsa-65": mldsa.MLDSA65()} {
		key, err := mldsa.GenerateKey(params)
		if err != nil {
			t.Fatal(err)
		}
		kms[alias] = key
	}
	_, ed25519Key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	kms["alias/ed25519"], kms["alias/rsa"] = ed25519Key, rsaKey
	return kms
}

var otherKMSKeys = []string{"alias/ml-dsa-44", "alias/ml-dsa-65", "alias/ed25519", "alias/rsa", "alias/missing"}

func (f fakeKMS) run(_ context.Context, args ...string) ([]byte, error) {
	flag := func(name string) string {
		for _, arg := range args {
			if value, ok := strings.CutPrefix(arg, "--"+name+"="); ok {
				return value
			}
		}
		return ""
	}
	key, ok := f[flag("key-id")]
	if !ok || args[0] != "kms" || flag("output") != "text" {
		return nil, errors.New("NotFoundException")
	}
	var answer []byte
	var err error
	switch args[1] {
	case "sign":
		message, decodeErr := base64.StdEncoding.DecodeString(flag("message"))
		_, signsMLDSA := key.(*mldsa.PrivateKey)
		if decodeErr != nil || len(message) > 4096 || flag("message-type") != "RAW" || !signsMLDSA || flag("signing-algorithm") != "ML_DSA_SHAKE_256" || flag("query") != "Signature" {
			return nil, errors.New("InvalidKeyUsageException")
		}
		answer, err = key.Sign(nil, message, crypto.Hash(0))
	case "get-public-key":
		answer, err = x509.MarshalPKIXPublicKey(key.Public())
	}
	return []byte(base64.StdEncoding.EncodeToString(answer) + "\n"), err
}

func newIssuer(t *testing.T) (issuer, *bytes.Buffer) {
	t.Helper()
	keys := licensetest.NewIssuer(t)
	var out bytes.Buffer
	return issuer{trust: keys.Trust, now: time.Now, out: &out, aws: newFakeKMS(t, keys.Key).run}, &out
}

func issueArgs(out string, changes ...string) []string {
	args := []string{
		"issue", "-key", licensetest.KeyID, "-kms-key", "alias/license",
		"-customer", "Acme", "-accounts", "25", "-features", "workspaces", "-starts", "2027-01-01", "-ends", "2028-01-01", "-out", out,
	}
	return append(args, changes...)
}

func TestALicenseIsIssuedThenShown(t *testing.T) {
	t.Parallel()
	i, out := newIssuer(t)
	path := filepath.Join(t.TempDir(), "acme.json")
	if err := i.run(t.Context(), issueArgs(path)); err != nil {
		t.Fatal(err)
	}
	issued := out.String()
	out.Reset()
	if err := i.run(t.Context(), []string{"show", path}); err != nil || out.String() != issued || !strings.Contains(issued, `"customer": "Acme"`) || !strings.Contains(issued, `"trial": false`) {
		t.Errorf("issued %s and showed %s, %v", issued, out, err)
	}
	if err := i.run(t.Context(), issueArgs(path)); !errors.Is(err, os.ErrExist) {
		t.Errorf("a second license took the place of the first: %v", err)
	}
}

func TestAnOrderThatIsNotCompleteLeavesNoFile(t *testing.T) {
	t.Parallel()
	i, _ := newIssuer(t)
	path := filepath.Join(t.TempDir(), "acme.json")
	for name, args := range map[string][]string{
		"no command":           nil,
		"another command":      {"sign"},
		"nothing to show":      {"show"},
		"a missing file":       {"show", path},
		"missing flags":        {"issue"},
		"an unknown flag":      issueArgs(path, "-force"),
		"an argument too many": issueArgs(path, "more"),
		"an empty customer":    issueArgs(path, "-customer", ""),
		"no accounts":          issueArgs(path, "-accounts", "0"),
		"a malformed date":     issueArgs(path, "-ends", "2028"),
		"an unknown feature":   issueArgs(path, "-features", "workspaces,other"),
		"no KMS key":           issueArgs(path, "-kms-key", ""),
	} {
		if err := i.run(t.Context(), args); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file was written: %v", err)
	}
}

func TestTheWrongKMSKeyOrAGarbledAnswerLeavesNoFile(t *testing.T) {
	t.Parallel()
	i, _ := newIssuer(t)
	path := filepath.Join(t.TempDir(), "acme.json")
	for _, alias := range append(otherKMSKeys, "alias/other") {
		if err := i.run(t.Context(), issueArgs(path, "-kms-key", alias)); err == nil {
			t.Errorf("a license was issued with %s", alias)
		}
	}
	for _, answer := range []string{"", "None\n", "not base64\n", "AAAA\n"} {
		i.aws = func(context.Context, ...string) ([]byte, error) { return []byte(answer), nil }
		if err := i.run(t.Context(), issueArgs(path)); err == nil {
			t.Errorf("a license was issued with the signature %q", answer)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file was written: %v", err)
	}
}

func TestTheKeyEntryHoldsThePublicKey(t *testing.T) {
	t.Parallel()
	i, out := newIssuer(t)
	if err := i.run(t.Context(), []string{"key", "-id", "2027-a", "-trial", "-kms-key", "alias/license"}); err != nil {
		t.Fatal(err)
	}
	var entry licensing.KeyEntry
	public := i.trust.Keys[licensetest.KeyID].Public
	if err := json.Unmarshal(out.Bytes(), &entry); err != nil || entry.ID != "2027-a" || !entry.Trial || !bytes.Equal(entry.PublicKey, public.Bytes()) {
		t.Errorf("printed %s, %v", out, err)
	}
	out.Reset()
	for _, alias := range otherKMSKeys {
		if err := i.run(t.Context(), []string{"key", "-id", "2027-a", "-kms-key", alias}); err == nil || out.Len() > 0 {
			t.Errorf("%s printed %s, %v", alias, out, err)
		}
	}
	if err := i.run(t.Context(), []string{"key"}); err == nil {
		t.Error("a key without flags was accepted")
	}
}
