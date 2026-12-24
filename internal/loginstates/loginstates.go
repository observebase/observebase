package loginstates

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	KindOIDC  = "oidc"
	KindOAuth = "oauth"
	KindCLI   = "cli"
	KindLink  = "link"

	hashBytes      = 32
	maxRedirectURI = 2048
	maxState       = 1024
)

var (
	ErrInvalid = errors.New("invalid login state")

	codeChallenge = regexp.MustCompile("^[A-Za-z0-9_-]{43}$")
)

type Draft struct {
	Kind          string
	StateHash     []byte
	ClientID      string
	UserID        pgtype.UUID
	RedirectURI   string
	CodeChallenge string
	BrowserHash   []byte
	State         string
}

func (d Draft) Check() error {
	switch d.Kind {
	case KindOIDC:
		return refuse(len(d.StateHash) != hashBytes, "an oidc state needs a 32 byte state hash")
	case KindLink:
		return refuse(len(d.StateHash) != hashBytes, "a sign-in link needs a 32 byte state hash")
	case KindOAuth:
		if d.ClientID == "" {
			return refuse(true, "an oauth request needs a client")
		}
	case KindCLI:
		if !d.UserID.Valid {
			return refuse(true, "a cli sign-in needs a user")
		}
	default:
		return refuse(true, "the kind is not oidc, oauth, cli or link")
	}
	switch {
	case len(d.RedirectURI) < 1 || len(d.RedirectURI) > maxRedirectURI:
		return refuse(true, "the redirect uri is 1 to 2048 characters")
	case !codeChallenge.MatchString(d.CodeChallenge):
		return refuse(true, "the code challenge is not 43 url-safe characters")
	case len(d.BrowserHash) != hashBytes:
		return refuse(true, "the browser hash is not 32 bytes")
	case len(d.State) > maxState:
		return refuse(true, "the state is longer than 1024 characters")
	}
	return nil
}

func refuse(refused bool, reason string) error {
	if !refused {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrInvalid, reason)
}

func PruneJob(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		var removed int64
		err := database.InOwnerTx(ctx, func(q *dbsqlc.Queries) error {
			var err error
			removed, err = q.DeleteExpiredLoginStates(ctx)
			return err
		})
		if err != nil {
			return fmt.Errorf("prune login states: %w", err)
		}
		slog.InfoContext(ctx, "login state prune finished", slog.Int64("removed", removed))
		return nil
	}
}
