package audit

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/observebase/observebase/pkg/extension"
)

const (
	databaseSetting = "OBSERVEBASE_DATABASE_URL"

	exitIntact  = 0
	exitFailed  = 1
	exitChanged = 2

	usage = `Usage: observebase-ee audit verify [--checkpoint NUMBER:HASH]

Checks the tamper-evident audit record against the audit events in the database
and names the first event that was edited, inserted or deleted.
It reads OBSERVEBASE_DATABASE_URL and OBSERVEBASE_EE_AUDIT_KEY_FILE, or their keys
in the settings file that OBSERVEBASE_CONFIG_FILE names. A key file with only
public keys is enough.

Exit codes: 0 the record is intact, 1 the check could not run, 2 something changed.
`
)

func Command(ctx context.Context, args []string, environment func(string) (string, bool), out, problems io.Writer) int {
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(problems, format+"\n", a...)
		return exitFailed
	}
	if len(args) == 0 || args[0] != "verify" {
		return fail("%s", usage)
	}
	flags := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	flags.SetOutput(problems)
	flags.Usage = func() { _, _ = io.WriteString(problems, usage) }
	given := flags.String("checkpoint", "", "")
	if err := flags.Parse(args[1:]); err != nil {
		return exitFailed
	}
	if flags.NArg() > 0 {
		return fail("%s", usage)
	}
	var saved *SavedCheckpoint
	if *given != "" {
		parsed, err := ParseSavedCheckpoint(*given)
		if err != nil {
			return fail("%s", err)
		}
		saved = &parsed
	}
	databaseURL, lookup, err := extension.CommandSettings(environment)
	if err != nil {
		return fail("%s", err)
	}
	keys, err := ReadKeys(lookup)
	if err != nil {
		return fail("%s: %s", KeyFileSetting, err)
	}
	if keys == nil {
		return fail("set %s to a file that holds the public key of the record", KeyFileSetting)
	}
	if databaseURL == "" {
		return fail("set %s to the server's database", databaseSetting)
	}
	database, trail, err := extension.OpenAuditTrail(ctx, databaseURL)
	if err != nil {
		return fail("cannot connect to the database in %s", databaseSetting)
	}
	defer database.Close()
	report, err := NewRecord(database, trail, keys, slog.New(slog.DiscardHandler)).Verify(ctx, saved)
	if err != nil {
		return fail("the check stopped: %s", err)
	}
	return printReport(out, report)
}

func printReport(out io.Writer, r Report) int {
	line := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format+"\n", a...) }
	line("events checked: %d", r.Events)
	line("checkpoints checked: %d", r.Checkpoints)
	line("events dropped by retention: %d", r.Dropped)
	line("events not recorded yet: %d", r.Unrecorded)
	for _, p := range r.Late {
		until := "now, nothing has been signed since"
		if !p.open() {
			until = stamp(p.To)
		}
		line("recorded late: from %s to %s", stamp(p.From), until)
	}
	if r.Latest != nil {
		line("latest checkpoint: %s signed at %s", r.Latest.Saved(), stamp(r.Latest.SignedAt))
	}
	switch {
	case r.Problem != nil:
		line("CHANGED: %s", r.Problem)
		return exitChanged
	case r.Latest == nil:
		line("the record is empty: nothing has been signed yet")
		return exitFailed
	}
	line("the record is intact")
	return exitIntact
}
