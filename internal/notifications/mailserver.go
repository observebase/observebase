package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/sealed"
)

const (
	maxCredentialBytes = 1024
	maxFromBytes       = 320
	mailServerKind     = "mail_server"
	uniqueViolation    = "23505"
)

var (
	ErrNoMailServer = errors.New("no mail server is set")
	ErrNoSecretKey  = errors.New("a mail server password needs OBSERVEBASE_SECRET_KEY: set it to 64 hex characters (openssl rand -hex 32) and restart")
	ErrChanged      = errors.New("someone else changed the mail server at the same time; try again")
)

type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

type MailServer struct {
	Host         string
	Port         int
	Security     string
	Username     string
	PasswordSet  bool
	FromAddress  string
	AllowPrivate bool
	UpdatedBy    string
	UpdatedAt    time.Time
}

type MailServerInput struct {
	Host         string
	Port         int
	Security     string
	Username     string
	Password     *string
	FromAddress  string
	AllowPrivate bool
}

func mailServerOf(row dbsqlc.MailServer) MailServer {
	return MailServer{
		Host: row.Host, Port: int(row.Port), Security: row.Security, Username: row.Username.String, PasswordSet: row.PasswordCiphertext != nil,
		FromAddress: row.FromAddress, AllowPrivate: row.AllowPrivate, UpdatedBy: row.UpdatedByName, UpdatedAt: row.UpdatedAt.Time.UTC(),
	}
}

func cleanMailServer(in MailServerInput) (MailServerInput, error) {
	host, err := domains.NormalizeHost(in.Host)
	if err != nil {
		return in, invalid("host: %s", err.Error())
	}
	in.Host = host
	if in.Port < 1 || in.Port > 65535 {
		return in, invalid("port must be 1 to 65535")
	}
	switch in.Security {
	case egress.MailStartTLS, egress.MailTLS, egress.MailPlain:
	default:
		return in, invalid("security must be %s, %s or %s", egress.MailStartTLS, egress.MailTLS, egress.MailPlain)
	}
	if err := checkSignIn(in); err != nil {
		return in, err
	}
	if len(in.FromAddress) > maxFromBytes {
		return in, invalid("from_address can be at most %d characters", maxFromBytes)
	}
	in.FromAddress = strings.TrimSpace(in.FromAddress)
	if _, err := mail.ParseAddress(in.FromAddress); err != nil || strings.ContainsFunc(in.FromAddress, unicode.IsControl) {
		return in, invalid("from_address must be an email address, like alerts@example.com")
	}
	return in, nil
}

func checkSignIn(in MailServerInput) error {
	if len(in.Username) > maxCredentialBytes || strings.ContainsFunc(in.Username, unicode.IsControl) {
		return invalid("username can be at most %d characters without control characters", maxCredentialBytes)
	}
	if in.Password != nil && (*in.Password == "" || len(*in.Password) > maxCredentialBytes) {
		return invalid("password must be 1 to %d characters", maxCredentialBytes)
	}
	switch {
	case in.Username == "" && in.Password != nil:
		return invalid("a password needs a username")
	case in.Username != "" && in.Security == egress.MailPlain:
		return invalid("a username and password need an encrypted connection: set security to %s or %s", egress.MailStartTLS, egress.MailTLS)
	}
	return nil
}

func sameServer(row dbsqlc.MailServer, in MailServerInput) bool {
	return row.Host == in.Host && int(row.Port) == in.Port && row.AllowPrivate == in.AllowPrivate
}

func keepsPassword(row dbsqlc.MailServer, in MailServerInput) bool {
	return sameServer(row, in) && row.Security == in.Security && row.Username.String == in.Username && row.PasswordCiphertext != nil
}

func (s *Service) SecretKeySet() bool { return s.key.Set() }

func (s *Service) MailServer(ctx context.Context) (MailServer, error) {
	row, err := s.db.Queries().GetMailServer(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return MailServer{}, ErrNoMailServer
	}
	if err != nil {
		return MailServer{}, fmt.Errorf("get mail server: %w", err)
	}
	return mailServerOf(row), nil
}

func (s *Service) SetMailServer(ctx context.Context, by auth.Principal, raw MailServerInput) (MailServer, error) {
	in, err := cleanMailServer(raw)
	if err != nil {
		return MailServer{}, err
	}
	was, err := s.db.Queries().GetMailServer(ctx)
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return MailServer{}, fmt.Errorf("get mail server: %w", err)
	}
	if in.Username != "" && in.Password == nil && (!exists || !keepsPassword(was, in)) {
		return MailServer{}, invalid("password is required with a username, and again when the host, port, security, username or allow_private changes")
	}
	draft, err := s.draft(ctx, by, was, in)
	if err != nil {
		return MailServer{}, err
	}
	var row dbsqlc.MailServer
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := egress.LockAllowlist(ctx, q); err != nil {
			return err
		}
		if err := s.checkHost(ctx, in.Host); err != nil {
			return err
		}
		if exists {
			row, err = replaceMailServer(ctx, q, was, draft)
		} else {
			row, err = q.InsertMailServer(ctx, dbsqlc.InsertMailServerParams(draft))
			if isUniqueViolation(err) {
				err = ErrChanged
			}
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: "mail_server.update", Target: mailServerTarget(row), Data: mailServerData(row, in.Password != nil)})
	})
	if err != nil {
		return MailServer{}, wrap("set mail server", err)
	}
	s.logger.InfoContext(ctx, "mail server set", slog.String("actor_id", by.ID))
	return mailServerOf(row), nil
}

func (s *Service) draft(ctx context.Context, by auth.Principal, was dbsqlc.MailServer, in MailServerInput) (dbsqlc.UpdateMailServerParams, error) {
	draft := dbsqlc.UpdateMailServerParams{
		ID: was.ID, Host: in.Host, Port: int32(in.Port), Security: in.Security, //nolint:gosec // checked to be a port
		Username: pgtype.Text{String: in.Username, Valid: in.Username != ""}, PasswordCiphertext: was.PasswordCiphertext,
		FromAddress: in.FromAddress, AllowPrivate: in.AllowPrivate, UpdatedByName: by.Name,
	}
	if !was.ID.Valid {
		draft.ID = pgtype.UUID{Bytes: uuid.New(), Valid: true}
	}
	var err error
	if in.AllowPrivate {
		draft.PrivateGranted, err = s.mayReach(ctx, in.Host, egress.Saving{BySuperuser: by.Superuser(), SameAddress: was.ID.Valid && sameServer(was, in), Granted: was.PrivateGranted})
		if err != nil {
			return draft, err
		}
	}
	switch {
	case in.Username == "":
		draft.PasswordCiphertext = nil
	case in.Password != nil:
		draft.PasswordCiphertext, err = s.key.Seal(ctx, sealed.PurposeMailPassword, draft.ID, []byte(*in.Password))
		if errors.Is(err, sealed.ErrNoKey) {
			return draft, ErrNoSecretKey
		}
		if err != nil {
			return draft, fmt.Errorf("seal mail server password: %w", err)
		}
	}
	return draft, nil
}

func replaceMailServer(ctx context.Context, q *dbsqlc.Queries, was dbsqlc.MailServer, draft dbsqlc.UpdateMailServerParams) (dbsqlc.MailServer, error) {
	current, err := q.GetMailServerForUpdate(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.MailServer{}, ErrChanged
	}
	if err != nil {
		return dbsqlc.MailServer{}, err
	}
	if current.ID != was.ID || !current.UpdatedAt.Time.Equal(was.UpdatedAt.Time) {
		return dbsqlc.MailServer{}, ErrChanged
	}
	return q.UpdateMailServer(ctx, draft)
}

func (s *Service) RemoveMailServer(ctx context.Context, by auth.Principal) error {
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.DeleteMailServer(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoMailServer
		}
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: "mail_server.delete", Target: mailServerTarget(row), Data: mailServerData(row, false)})
	})
	if err != nil {
		return wrap("remove mail server", err)
	}
	s.logger.InfoContext(ctx, "mail server removed", slog.String("actor_id", by.ID))
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}

func (s *Service) checkHost(ctx context.Context, host string) error {
	list, err := s.domains.Allowed(ctx)
	if err != nil {
		return fmt.Errorf("read outbound allowlist: %w", err)
	}
	if !list.Allows(host) {
		return &egress.HostError{Host: host, Err: egress.ErrNotAllowed}
	}
	return nil
}

func mailServerTarget(row dbsqlc.MailServer) audit.Target {
	return audit.Target{Kind: mailServerKind, ID: row.ID.String(), Name: row.Host}
}

func mailServerData(row dbsqlc.MailServer, passwordChanged bool) map[string]any {
	return map[string]any{
		"host": row.Host, "port": row.Port, "security": row.Security, "private": row.AllowPrivate, "from_address": row.FromAddress, "password_changed": passwordChanged,
	}
}
