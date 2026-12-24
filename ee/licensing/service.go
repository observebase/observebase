package licensing

import (
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	ClockInterval = 10 * time.Minute
	readTimeout   = 10 * time.Second
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func Migrations() extension.MigrationSet {
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		panic("embedded license migrations: " + err.Error())
	}
	return extension.MigrationSet{Prefix: "ee_", Files: files}
}

type Service struct {
	db     *extension.DB
	trust  Trust
	logger *slog.Logger
	usage  extension.Usage

	configured  *candidate
	fileProblem *Problem
	fixedTime   *time.Time
}

type candidate struct {
	License
	file   []byte
	digest [32]byte
}

func New(database *extension.DB, trust Trust, logger *slog.Logger) *Service {
	return &Service{db: database, trust: trust, logger: logger}
}

func (s *Service) check(file []byte) (candidate, error) {
	l, payload, err := s.trust.open(file)
	return candidate{License: l, file: file, digest: sha256.Sum256(payload)}, err
}

func (s *Service) ReadFile(lookup func(string) (string, bool)) {
	path, _ := lookup(fileSetting)
	if path = strings.TrimSpace(path); path == "" {
		return
	}
	file, err := readLicenseFile(path)
	if err == nil {
		var c candidate
		if c, err = s.check(file); err == nil {
			s.configured = &c
			return
		}
	}
	if problem, ok := problemOf(err); ok {
		s.fileProblem = inFile(problem)
	}
}

func readLicenseFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fileUnreadable("no file has this path")
	case errors.Is(err, fs.ErrPermission):
		return nil, fileUnreadable("the server may not read it")
	case err != nil:
		return nil, fileUnreadable("the path cannot be opened")
	case !info.Mode().IsRegular():
		return nil, fileUnreadable("the path is not a file")
	}
	f, err := os.Open(path) //nolint:gosec // the operator names this path in the server's own environment
	if err != nil {
		return nil, fileUnreadable("the server may not read it")
	}
	defer func() { _ = f.Close() }()
	file, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fileUnreadable("reading it failed")
	}
	return file, nil
}

type snapshot struct {
	reading  time.Time
	clock    clock
	held     []Held
	rejected *Problem

	accounts  *int
	overSince *time.Time
}

type storedLicense struct {
	File         []byte
	Source       Source
	LoadedAt     time.Time
	RefusedSince *time.Time
}

type storedClock struct {
	Latest  *time.Time
	ReadAt  *time.Time
	Reading time.Time

	OverLimitSince *time.Time
}

const (
	selectClock    = `SELECT latest, read_at, coalesce($1, clock_timestamp()), over_limit_since FROM ee_license_clock`
	selectLicenses = `SELECT file, source, loaded_at, refused_since FROM ee_licenses ORDER BY loaded_at, payload_sha256`
)

func (s *Service) snapshot(ctx context.Context, q workspaces.Rows, clockQuery string) (snapshot, error) {
	rows, err := q.Query(ctx, clockQuery, s.fixedTime)
	if err != nil {
		return snapshot{}, err
	}
	saved, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[storedClock])
	if err != nil {
		return snapshot{}, err
	}
	rows, err = q.Query(ctx, selectLicenses)
	if err != nil {
		return snapshot{}, err
	}
	licenses, err := pgx.CollectRows(rows, pgx.RowToStructByPos[storedLicense])
	if err != nil {
		return snapshot{}, err
	}
	snap := snapshot{reading: saved.Reading, clock: clock{latest: orZero(saved.Latest), readAt: orZero(saved.ReadAt)}, overSince: saved.OverLimitSince}
	for _, l := range licenses {
		c, err := s.check(l.File)
		if problem, ok := problemOf(err); ok {
			snap.rejected = stored(problem)
			continue
		}
		snap.hold(Held{License: c.License, Source: l.Source, LoadedAt: l.LoadedAt, RefusedSince: l.RefusedSince, digest: c.digest, refused: s.trust.Refused[c.ID]})
	}
	return snap, nil
}

func orZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

func (snap *snapshot) hold(h Held) {
	snap.held = append(snap.held, h)
	snap.clock = snap.clock.atLeast(h.IssuedAt)
}

func (snap *snapshot) holds(digest [32]byte) bool {
	return slices.ContainsFunc(snap.held, func(h Held) bool { return h.digest == digest })
}

func (snap *snapshot) usedAccounts() Accounts {
	if snap.accounts == nil {
		return Accounts{}
	}
	return Accounts{InUse: *snap.accounts, OverSince: snap.overSince}
}

func (s *Service) status(snap snapshot) Status {
	fileProblem := s.fileProblem
	if c := s.configured; c != nil && !snap.holds(c.digest) {
		if s.trust.Refused[c.ID] {
			fileProblem = inFile(errRefused)
		} else {
			snap.hold(Held{License: c.License, Source: FromFile, LoadedAt: snap.reading, digest: c.digest})
		}
	}
	now, behind := snap.clock.now(snap.reading)
	status := judge(snap.held, now, snap.usedAccounts())
	if status.Current == nil && snap.rejected != nil {
		status.Notices = append(status.Notices, *snap.rejected)
	}
	if fileProblem != nil {
		status.Notices = append(status.Notices, *fileProblem)
	}
	if behind {
		status.Notices = append(status.Notices, *clockBehind(now))
	}
	return status
}

func (s *Service) Status(ctx context.Context) (status Status, err error) {
	accounts, err := s.countAccounts(ctx)
	if err != nil {
		return Status{}, err
	}
	err = s.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) error {
		snap, err := s.snapshot(ctx, q, selectClock)
		if err == nil {
			snap.accounts = accounts
			status = s.status(snap)
		}
		return err
	})
	return status, err
}

func (s *Service) Start(ctx context.Context, usage extension.Usage) error {
	s.usage = usage
	err := s.change(ctx, func(tx pgx.Tx, snap *snapshot) error {
		if c := s.configured; c != nil && !snap.holds(c.digest) && !s.trust.Refused[c.ID] {
			return s.store(ctx, tx, snap, *c, FromFile)
		}
		return nil
	})
	if err != nil {
		return err
	}
	status, err := s.Status(ctx)
	if err == nil {
		s.log(ctx, status)
	}
	return err
}

func (s *Service) log(ctx context.Context, status Status) {
	if c := status.Current; c != nil {
		s.logger.InfoContext(ctx, "license in use", slog.String("license_id", c.ID), slog.String("state", string(status.State)), slog.String("ends_at", httpapi.FormatTime(c.EndsAt)))
	} else {
		s.logger.InfoContext(ctx, "no license in use; the server runs as the open edition")
	}
	for _, n := range status.Notices {
		s.logger.WarnContext(ctx, "license problem", slog.String("reason", n.Code), slog.String("detail", n.What), slog.String("fix", n.Fix))
	}
}

func (s *Service) RecordClock(ctx context.Context) error {
	return s.change(ctx, func(pgx.Tx, *snapshot) error { return nil })
}

func (s *Service) change(ctx context.Context, apply func(pgx.Tx, *snapshot) error) error {
	accounts, err := s.countAccounts(ctx)
	if err != nil {
		return err
	}
	return s.db.InOwnerSQL(ctx, func(tx pgx.Tx) error {
		snap, err := s.snapshot(ctx, tx, selectClock+` FOR UPDATE`)
		if err != nil {
			return err
		}
		snap.accounts = accounts
		if err := apply(tx, &snap); err != nil {
			return err
		}
		return record(ctx, tx, snap)
	})
}

func record(ctx context.Context, tx pgx.Tx, snap snapshot) error {
	if len(snap.held) == 0 {
		return nil
	}
	next := snap.clock.advance(snap.reading)
	now, _ := next.now(snap.reading)
	overSince := judge(snap.held, now, snap.usedAccounts()).Accounts.OverSince
	if _, err := tx.Exec(ctx, `UPDATE ee_license_clock SET latest = $1, read_at = $2, over_limit_since = $3`, next.latest, next.readAt, overSince); err != nil {
		return err
	}
	for _, h := range snap.held {
		var since *time.Time
		if h.refused {
			first := notAfter(h.RefusedSince, now)
			since = &first
		}
		if h.RefusedSince == nil && since == nil || h.RefusedSince != nil && since != nil && since.Equal(*h.RefusedSince) {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE ee_licenses SET refused_since = $2 WHERE payload_sha256 = $1`, h.digest[:], since); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) store(ctx context.Context, tx pgx.Tx, snap *snapshot, c candidate, from Source) error {
	_, err := tx.Exec(ctx, `INSERT INTO ee_licenses (payload_sha256, file, source, loaded_at) VALUES ($1, $2, $3, $4)`, c.digest[:], c.file, from, snap.reading)
	if err == nil {
		snap.hold(Held{License: c.License, Source: from, LoadedAt: snap.reading, digest: c.digest})
	}
	return err
}

func (s *Service) Load(ctx context.Context, file []byte) (Status, error) {
	c, err := s.check(file)
	if err != nil {
		return Status{}, err
	}
	err = s.change(ctx, func(tx pgx.Tx, snap *snapshot) error {
		if s.trust.Refused[c.ID] {
			return errRefused
		}
		if snap.holds(c.digest) {
			return nil
		}
		if err := admits(*snap, c.License); err != nil {
			return err
		}
		return s.store(ctx, tx, snap, c, FromUpload)
	})
	if err != nil {
		return Status{}, err
	}
	return s.Status(ctx)
}

func admits(snap snapshot, l License) error {
	now, _ := snap.clock.atLeast(l.IssuedAt).now(snap.reading)
	offered := Held{License: l}
	if offered.state(now) == Ended {
		return ended(l.EndsAt)
	}
	if current, _ := choose(snap.held, now); current != nil && !l.StartsAt.After(now) && !outranks(offered, *current, now) {
		return errOlder
	}
	return nil
}
