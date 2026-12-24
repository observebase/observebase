package main

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type awsCommand func(ctx context.Context, args ...string) ([]byte, error)

func runAWS(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "aws", args...) //nolint:gosec // the program is fixed, and the arguments go to it without a shell
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("the AWS CLI is not installed; install version 2 and sign in to the account that holds the signing keys")
	}
	if err != nil {
		return nil, fmt.Errorf("aws %s: %w: %s", args[1], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

type kmsKey struct {
	aws  awsCommand
	name string
}

func (k kmsKey) call(ctx context.Context, operation, field string, args ...string) ([]byte, error) {
	args = append([]string{"kms", operation, "--key-id=" + k.name, "--query=" + field, "--output=text"}, args...)
	out, err := k.aws(ctx, args...)
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
}

func (k kmsKey) Sign(ctx context.Context, message []byte) ([]byte, error) {
	return k.call(ctx, "sign", "Signature", "--message="+base64.StdEncoding.EncodeToString(message), "--message-type=RAW", "--signing-algorithm=ML_DSA_SHAKE_256")
}

func (k kmsKey) public(ctx context.Context) (*mldsa.PublicKey, error) {
	der, err := k.call(ctx, "get-public-key", "PublicKey")
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	public, ok := parsed.(*mldsa.PublicKey)
	if !ok || public.Parameters() != mldsa.MLDSA87() {
		return nil, errors.New("the KMS key must have the key spec ML_DSA_87")
	}
	return public, nil
}
