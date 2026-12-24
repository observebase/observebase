package secretkeys

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/sealed"
)

const (
	installKeyFile   = "secret-key"
	installKeyBytes  = 32
	readableByOthers = 0o007

	setTheKey = "set OBSERVEBASE_SECRET_KEY to that key, or OBSERVEBASE_DATA_DIR to the folder that holds it"
)

type InstallKeyError struct {
	reason string
	cause  error
}

func (e *InstallKeyError) Error() string { return e.reason }
func (e *InstallKeyError) Unwrap() error { return e.cause }

func Open(ctx context.Context, database *db.DB, configured sealed.Key, dataDir string, logger *slog.Logger) (*Keyring, error) {
	if configured.Set() {
		return New(database, configured, logger), nil
	}
	dir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("find the data folder: %w", err)
	}
	path := filepath.Join(dir, installKeyFile)
	var ring *Keyring
	err = database.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockWorkspaceSecretKeys(ctx); err != nil {
			return err
		}
		stored, err := q.ListWorkspaceSecretKeys(ctx)
		if err != nil {
			return err
		}
		key, err := readInstallKey(path)
		if errors.Is(err, fs.ErrNotExist) {
			if len(stored) > 0 {
				return &InstallKeyError{reason: "this database holds secrets sealed with a key that " + path + " does not hold; " + setTheKey}
			}
			key, err = makeInstallKey(dir, path)
			if err == nil {
				logger.WarnContext(ctx, "made a secret key; back this file up apart from the database backups, because stored credentials cannot be read without it", slog.String("path", path))
			}
		}
		if err != nil {
			return err
		}
		ring = New(database, key, logger)
		for _, row := range stored {
			if row.State != stateActive {
				continue
			}
			if _, err := ring.unwrap(row.WorkspaceID, row.Version, row.SealedKey); err != nil {
				return &InstallKeyError{reason: "this database holds secrets sealed with another key than the one in " + path + "; " + setTheKey, cause: err}
			}
		}
		_, err = ring.ensureActive(ctx, q)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("open the install's secret key: %w", err)
	}
	return ring, nil
}

func readInstallKey(path string) (sealed.Key, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the path is operator configuration
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		return nil, &InstallKeyError{reason: "the secret key file cannot be read: " + err.Error(), cause: err}
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, &InstallKeyError{reason: "the secret key file cannot be read: " + err.Error(), cause: err}
	}
	if info.Mode().Perm()&readableByOthers != 0 {
		return nil, &InstallKeyError{reason: "every user on this machine can open " + path + "; run chmod 600 on it"}
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) < installKeyBytes {
		return nil, &InstallKeyError{reason: fmt.Sprintf("%s does not hold a key of at least %d bytes written as hex", path, installKeyBytes)}
	}
	return key, nil
}

func makeInstallKey(dir, path string) (sealed.Key, error) {
	key := make([]byte, installKeyBytes)
	_, _ = rand.Read(key)
	if err := writeInstallKey(dir, path, hex.EncodeToString(key)+"\n"); err != nil {
		return nil, &InstallKeyError{
			reason: "OBSERVEBASE_SECRET_KEY is not set and a new key cannot be kept: " + err.Error() + "; set OBSERVEBASE_DATA_DIR to a folder this server can write to, or set OBSERVEBASE_SECRET_KEY",
			cause:  err,
		}
	}
	return key, nil
}

func writeInstallKey(dir, path, content string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the path is operator configuration
	if err != nil {
		return err
	}
	_, err = f.WriteString(content)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return syncFolder(dir)
}

func syncFolder(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // the path is operator configuration
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
