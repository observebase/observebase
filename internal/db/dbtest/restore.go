package dbtest

import (
	"context"
	"io"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
)

const dumpPath = "/tmp/observebase.dump"

func (d *Database) RestoreInNewCluster(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), setupTimeout)
	defer cancel()
	runIn(ctx, t, postgres, "pg_dump", "--username=observebase", "--format=custom", "--file="+dumpPath, d.name)
	dump, err := postgres.CopyFileFromContainer(ctx, dumpPath)
	if err != nil {
		t.Fatalf("read the dump: %v", err)
	}
	defer func() { _ = dump.Close() }()
	content, err := io.ReadAll(dump)
	if err != nil {
		t.Fatalf("read the dump: %v", err)
	}
	restored, err := runPostgres(ctx)
	testcontainers.CleanupContainer(t, restored)
	if err != nil {
		t.Fatalf("start a second postgres: %v", err)
	}
	if err := restored.CopyToContainer(ctx, content, dumpPath, 0o644); err != nil {
		t.Fatalf("copy the dump: %v", err)
	}
	runIn(ctx, t, restored, "pg_restore", "--username=observebase", "--no-privileges", "--exit-on-error", "--dbname="+adminDB, dumpPath)
	restoredURL, err := restored.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("second postgres connection string: %v", err)
	}
	return restoredURL
}

func runIn(ctx context.Context, t testing.TB, c testcontainers.Container, command ...string) {
	t.Helper()
	code, out, err := c.Exec(ctx, command, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("%s: %v", command[0], err)
	}
	if code != 0 {
		text, _ := io.ReadAll(out)
		t.Fatalf("%s exited with %d: %s", command[0], code, text)
	}
}
