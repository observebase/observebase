package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	signInLinkTimeout     = 30 * time.Second
	maxSessionAnswerBytes = 64 << 10
)

func SignInLink(ctx context.Context, args []string, lookup func(string) (string, bool), stdout, stderr io.Writer) int {
	link, err := makeSignInLink(ctx, args, lookup)
	if err != nil {
		slog.New(slog.NewTextHandler(stderr, nil)).Error("no sign-in link was made", ExitAttrs(err)...)
		return 1
	}
	purpose := "Open this link to sign in."
	if link.Setup {
		purpose = "No account exists yet. Open this link to make the first Admin."
	}
	_, _ = fmt.Fprintf(stdout, "%s It works once, until %s.\n\n  %s\n", purpose, link.ExpiresAt.Local().Format(time.RFC1123), link.URL)
	return 0
}

func makeSignInLink(ctx context.Context, args []string, lookup func(string) (string, bool)) (auth.SignInLink, error) {
	if len(args) > 1 {
		return auth.SignInLink{}, described("invalid_arguments", errors.New("usage: observebase-server sign-in-link [EMAIL or USER_ID]"))
	}
	cfg, err := config.Load(lookup)
	if err != nil {
		return auth.SignInLink{}, described("invalid_config", err)
	}
	ctx, cancel := context.WithTimeout(workspace.With(ctx, workspace.Default()), signInLinkTimeout)
	defer cancel()
	quiet := slog.New(slog.DiscardHandler)
	database, err := db.Open(ctx, db.Config{URL: cfg.DatabaseURL, DirectURL: cfg.DatabaseDirectURL}, quiet)
	if err != nil {
		return auth.SignInLink{}, databaseExit(cfg, err)
	}
	defer database.Close()
	if err := database.CheckMigrations(ctx); err != nil {
		if errors.Is(err, db.ErrMigrationsPending) {
			err = errors.New("the database is not migrated to this version; start the server first")
			return auth.SignInLink{}, described("migrations_pending", err)
		}
		return auth.SignInLink{}, databaseExit(cfg, err)
	}
	service, err := newAuthService(ctx, cfg, database.Queries(), nil, false, nil, nil, nil, nil, quiet)
	if err != nil {
		return auth.SignInLink{}, err
	}
	if providerOfRunningServer(ctx, cfg.HTTPAddr) {
		return auth.SignInLink{}, described("sign_in_link_refused", auth.ErrProviderSignsIn)
	}
	asked := ""
	if len(args) == 1 {
		asked = args[0]
	}
	link, err := service.SignInLinkFor(ctx, asked)
	var unknown *auth.UnknownLinkAdminError
	if errors.Is(err, auth.ErrProviderSignsIn) || errors.As(err, &unknown) {
		return auth.SignInLink{}, described("sign_in_link_refused", err)
	}
	if err != nil {
		return auth.SignInLink{}, withheld("sign_in_link_failed", err)
	}
	return link, nil
}

func providerOfRunningServer(ctx context.Context, listenAddr string) bool {
	target, err := localURL(listenAddr, "/api/v1/auth/session")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false
	}
	resp, err := healthcheckClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()
	var session struct {
		SignInOff *bool `json:"sign_in_off"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxSessionAnswerBytes)).Decode(&session)
	return err == nil && session.SignInOff != nil && !*session.SignInOff
}

func logSetupLink(ctx context.Context, service *auth.Service, logger *slog.Logger) {
	link, made, err := service.SetupLink(ctx)
	switch {
	case err != nil:
		logger.WarnContext(ctx, "setup link not made", logattrs.Failure("setup_link_failed", err)...)
	case made:
		logger.WarnContext(ctx, "no account exists yet; open the setup link to make the first Admin", slog.String("setup_link", link.URL), slog.Time("expires_at", link.ExpiresAt))
	}
}
