package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/observebase/observebase/ee/licensing"
)

const usage = `usage:
  observebase-license key    -id ID [-trial] -kms-key KMS_KEY
  observebase-license issue  -key ID -kms-key KMS_KEY -customer NAME -accounts N
                             -features workspaces -starts YYYY-MM-DD -ends YYYY-MM-DD -out FILE
  observebase-license show   FILE

KMS_KEY is the ID, ARN or alias of an ML_DSA_87 key in AWS KMS.
key prints the entry for ee/licensing/keys.json, and the private key never leaves AWS KMS`

type issuer struct {
	trust licensing.Trust
	now   func() time.Time
	out   io.Writer
	aws   awsCommand
}

func (i issuer) run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "key":
		return i.key(ctx, args[1:])
	case "issue":
		return i.issue(ctx, args[1:])
	case "show":
		return i.show(args[1:])
	}
	return errors.New(usage)
}

func newFlags(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func parse(flags *flag.FlagSet, args []string) error {
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	var missing []string
	flags.VisitAll(func(f *flag.Flag) {
		if f.Value.String() == "" {
			missing = append(missing, "-"+f.Name)
		}
	})
	if flags.NArg() > 0 || len(missing) > 0 {
		return fmt.Errorf("missing %s, or an argument too many\n%s", strings.Join(missing, " "), usage)
	}
	return nil
}

type shownLicense struct {
	licensing.License
	Trial bool `json:"trial"`
}

func (i issuer) print(value any) error {
	if err := json.MarshalWrite(i.out, value, jsontext.WithIndent("  ")); err != nil {
		return err
	}
	_, err := fmt.Fprintln(i.out)
	return err
}

func (i issuer) key(ctx context.Context, args []string) error {
	flags := newFlags("key")
	id, trial, kmsName := flags.String("id", "", ""), flags.Bool("trial", false, ""), flags.String("kms-key", "", "")
	if err := parse(flags, args); err != nil {
		return err
	}
	public, err := kmsKey{i.aws, *kmsName}.public(ctx)
	if err != nil {
		return err
	}
	return i.print(licensing.KeyEntry{ID: *id, Trial: *trial, PublicKey: public.Bytes()})
}

func (i issuer) issue(ctx context.Context, args []string) error {
	flags := newFlags("issue")
	keyID, kmsName := flags.String("key", "", ""), flags.String("kms-key", "", "")
	customer, accounts := flags.String("customer", "", ""), flags.Int("accounts", 0, "")
	features, out := flags.String("features", "", ""), flags.String("out", "", "")
	starts, ends := flags.String("starts", "", ""), flags.String("ends", "", "")
	if err := parse(flags, args); err != nil {
		return err
	}
	order := licensing.Order{Customer: *customer, Accounts: *accounts}
	for name := range strings.SplitSeq(*features, ",") {
		order.Features = append(order.Features, licensing.Feature(strings.TrimSpace(name)))
	}
	var startErr, endErr error
	order.StartsAt, startErr = time.Parse(time.DateOnly, *starts)
	order.EndsAt, endErr = time.Parse(time.DateOnly, *ends)
	if err := errors.Join(startErr, endErr); err != nil {
		return err
	}
	l, file, err := i.trust.Issue(ctx, *keyID, kmsKey{i.aws, *kmsName}, order, i.now())
	if err != nil {
		return err
	}
	if err := writeNew(*out, file); err != nil {
		return err
	}
	return i.print(shownLicense{l, l.Trial})
}

func writeNew(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the person who issues the license names this path
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Close())
}

func (i issuer) show(args []string) error {
	if len(args) != 1 {
		return errors.New(usage)
	}
	file, err := os.ReadFile(args[0]) //nolint:gosec // the person who checks a license names this path
	if err != nil {
		return err
	}
	l, err := i.trust.Open(file)
	if err != nil {
		return err
	}
	return i.print(shownLicense{l, l.Trial})
}
