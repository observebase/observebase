package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/loginstates"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	signInLinkTTL = 30 * time.Minute
	linkIssuer    = "observebase:sign-in-link"

	setupFragment  = "setup"
	signInFragment = "sign_in"

	linkRefusedMessage = "This link was already used, has expired or no longer applies."
)

var (
	errLinkRefused      = errors.New("the sign-in link is used, expired or unknown")
	errLinkEmailInvalid = errors.New("the email address is not valid")

	ErrProviderSignsIn = errors.New("this server has an identity provider, so users sign in with it and not with a link")
)

type UnknownLinkAdminError struct {
	Asked  string
	Admins []string
}

func (e *UnknownLinkAdminError) Error() string {
	switch {
	case len(e.Admins) == 0:
		return "no active Admin has an account on this server"
	case e.Asked == "":
		return "name the Admin to sign in, by email or id: " + strings.Join(e.Admins, ", ")
	}
	return fmt.Sprintf("%q names no single active Admin; the Admins are %s", e.Asked, strings.Join(e.Admins, ", "))
}

type SignInLink struct {
	URL       string
	ExpiresAt time.Time
	Setup     bool
}

func (s *Service) SetupLink(ctx context.Context) (SignInLink, bool, error) {
	if s.signInOn(ctx) {
		return SignInLink{}, false, nil
	}
	taken, err := s.queries.HasUsers(ctx)
	if err != nil || taken {
		return SignInLink{}, false, err
	}
	link, err := s.newSignInLink(ctx, pgtype.UUID{})
	return link, err == nil, err
}

func (s *Service) SignInLinkFor(ctx context.Context, asked string) (SignInLink, error) {
	if s.signInOn(ctx) {
		return SignInLink{}, ErrProviderSignsIn
	}
	if link, made, err := s.SetupLink(ctx); made || err != nil {
		return link, err
	}
	admins, err := s.queries.ListAdminsForLinks(ctx)
	if err != nil {
		return SignInLink{}, err
	}
	named := slices.DeleteFunc(slices.Clone(admins), func(a dbsqlc.ListAdminsForLinksRow) bool {
		return asked != "" && !strings.EqualFold(a.Email, asked) && a.ID.String() != asked
	})
	if len(named) != 1 {
		listed := make([]string, len(admins))
		for i, a := range admins {
			listed[i] = a.Email + " (" + a.ID.String() + ")"
		}
		return SignInLink{}, &UnknownLinkAdminError{Asked: asked, Admins: listed}
	}
	return s.newSignInLink(ctx, named[0].ID)
}

func (s *Service) newSignInLink(ctx context.Context, user pgtype.UUID) (SignInLink, error) {
	token, hash, err := opaquetoken.New(opaquetoken.SignInLinkPrefix)
	if err != nil {
		return SignInLink{}, err
	}
	if err := (loginstates.Draft{Kind: loginstates.KindLink, StateHash: hash}).Check(); err != nil {
		return SignInLink{}, err
	}
	expires, err := s.queries.CreateSignInLink(ctx, dbsqlc.CreateSignInLinkParams{StateHash: hash, UserID: user, TtlSeconds: signInLinkTTL.Seconds()})
	if err != nil {
		return SignInLink{}, err
	}
	fragment := signInFragment
	if !user.Valid {
		fragment = setupFragment
	}
	return SignInLink{URL: s.cfg.PublicURL.String() + "/login#" + fragment + "=" + token, ExpiresAt: expires.Time, Setup: !user.Valid}, nil
}

type linkSignIn struct {
	Token string `json:"token"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Service) useSignInLink(c *gin.Context) {
	ctx := c.Request.Context()
	if err := s.csrf.Check(c.Request); err != nil {
		rejectCrossOrigin(c)
		return
	}
	if !s.loginLimit.Allow(ctx, loginAddress(c)) {
		s.refuseLink(c, http.StatusTooManyRequests, "too_many_sign_ins", "Too many sign-in attempts from your network. Wait a minute and try again.")
		return
	}
	var in linkSignIn
	if !decodeBody(c, &in) {
		return
	}
	token, err := s.signInWithLink(ctx, in)
	switch {
	case errors.Is(err, errLinkRefused), isUniqueViolation(err):
		s.refuseLink(c, http.StatusForbidden, "link_refused", linkRefusedMessage)
	case errors.Is(err, errLinkEmailInvalid):
		s.refuseLink(c, http.StatusBadRequest, "invalid_email", "Enter a full email address, such as you@example.com.")
	case err != nil:
		s.internalError(c, "sign in with a link", err)
	default:
		s.openSession(c, token, map[string]any{"sign_in_link": true})
		c.Status(http.StatusNoContent)
	}
}

func (s *Service) refuseLink(c *gin.Context, status int, code, message string) {
	audit.Conclude(c.Request.Context(), (&loginFailure{code: code}).result())
	abortError(c, status, code, message)
}

func (s *Service) signInWithLink(ctx context.Context, in linkSignIn) (string, error) {
	if s.signInOn(ctx) || !opaquetoken.Shaped(in.Token, opaquetoken.SignInLinkPrefix) {
		return "", errLinkRefused
	}
	token, hash, err := opaquetoken.New("")
	if err != nil {
		return "", err
	}
	var first dbsqlc.UpsertUserRow
	id := linkIdentity(in)
	err = s.inTx(ctx, func(q *dbsqlc.Queries) error {
		user, err := q.ConsumeSignInLink(ctx, opaquetoken.Hash(in.Token))
		if err != nil {
			return refusedWhenGone(err)
		}
		if user.Valid {
			_, err = q.SignInLinkUser(ctx, user)
		} else {
			first, err = s.createFirstAdmin(ctx, q, id)
			user = first.ID
		}
		if err != nil {
			return refusedWhenGone(err)
		}
		return q.CreateSession(ctx, dbsqlc.CreateSessionParams{TokenHash: hash, UserID: user, ExpiresAt: s.sessionExpiry(), FromLink: true})
	})
	if err != nil {
		return "", err
	}
	if first.Inserted && s.cfg.Multi {
		s.joinServedWorkspaces(ctx, first, id)
	}
	return token, nil
}

func refusedWhenGone(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errLinkRefused
	}
	return err
}

func linkIdentity(in linkSignIn) identity {
	return identity{Issuer: linkIssuer, Subject: uuid.NewString(), Email: strings.TrimSpace(in.Email), Name: displayName(strings.TrimSpace(in.Name))}
}

func (s *Service) createFirstAdmin(ctx context.Context, q *dbsqlc.Queries, id identity) (dbsqlc.UpsertUserRow, error) {
	taken, err := q.HasUsers(ctx)
	if err != nil {
		return dbsqlc.UpsertUserRow{}, err
	}
	if taken {
		return dbsqlc.UpsertUserRow{}, errLinkRefused
	}
	if local, domain, found := strings.Cut(id.Email, "@"); emailFailure(id.Email) != nil || !found || local == "" || domain == "" || strings.ContainsAny(domain, "@ ") {
		return dbsqlc.UpsertUserRow{}, errLinkEmailInvalid
	}
	user, err := s.settleUser(ctx, q, id)
	if err == nil && !user.FirstUser {
		return dbsqlc.UpsertUserRow{}, errLinkRefused
	}
	return user, err
}
