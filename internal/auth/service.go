package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/singleflight"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/workspace"
)

var ErrPrincipalGone = errors.New("principal no longer exists")

type Config struct {
	PublicURL           *url.URL
	IssuerURL           string
	InternalURL         *url.URL
	ClientID            string
	ClientSecret        string
	SessionTTL          time.Duration
	CLISessionTTL       time.Duration
	AllowedEmailDomains []string
	AllowAnyEmailDomain bool
	ProviderName        string
	RolePolicy          RolePolicy
	Version             string
	Multi               bool
	Served              *workspace.Served
	Share               func(total int) int
	BuiltinAgent        func(context.Context) bool
	Features            func(context.Context) Features
	Dial                egress.DialFunc
}

type Features struct {
	PublicLinks bool `json:"public_links"`
	MCPServer   bool `json:"mcp_server"`
	Webhooks    bool `json:"webhooks"`
	MCPSources  bool `json:"mcp_sources"`
}

type Service struct {
	cfg       Config
	queries   *dbsqlc.Queries
	database  *db.DB
	changes   ChangeLog
	guardRole RoleGuard
	sso       SignInProvider

	auditorOffered bool
	logger         *slog.Logger
	client         *http.Client
	csrf           *http.CrossOriginProtection
	secureCookies  bool
	sessionCookie  string
	loginCookie    string
	lastWorkspace  string
	loginLimit     *ratelimit.Window
	keyMissLimit   *ratelimit.Window
	links          links.Base

	cliBrowserCookie string
	cliTokenLimit    *ratelimit.Window

	providerMu   sync.Mutex
	discovery    singleflight.Group
	oidcProvider *oidc.Provider
	groupsScope  bool
}

func New(cfg Config, queries *dbsqlc.Queries, logger *slog.Logger) (*Service, error) {
	issuer, err := url.Parse(cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("parse issuer url: %w", err)
	}
	if cfg.PublicURL == nil {
		return nil, errors.New("public url is required")
	}
	csrf := http.NewCrossOriginProtection()
	if err := csrf.AddTrustedOrigin(cfg.PublicURL.Scheme + "://" + cfg.PublicURL.Host); err != nil {
		return nil, fmt.Errorf("trust public origin: %w", err)
	}
	secure := SecureCookies(cfg.PublicURL)
	s := &Service{
		cfg:           cfg,
		queries:       queries,
		changes:       unrecorded{},
		guardRole:     allowRoles,
		logger:        logger,
		client:        newBackChannelClient(issuer, cfg.InternalURL, cfg.Dial),
		csrf:          csrf,
		secureCookies: secure,
		sessionCookie: CookieName("observebase_session", secure),
		loginCookie:   CookieName("observebase_login", secure),
		lastWorkspace: CookieName(lastWorkspaceCookie, secure),
		loginLimit:    ratelimit.NewShared(loginsPerAddressPerMinute, time.Minute, cfg.Share),
		keyMissLimit:  ratelimit.NewShared(keyMissesPerAddressPerMinute, time.Minute, cfg.Share),
		links:         links.NewBase(cfg.PublicURL, cfg.Served, cfg.Multi),

		cliBrowserCookie: CookieName(cliBrowserCookieBase, secure),
		cliTokenLimit:    ratelimit.NewShared(cliTokensPerAddressPerMinute, time.Minute, cfg.Share),
	}
	return s, nil
}

func (s *Service) Mount(api *gin.RouterGroup) Routes {
	authRoutes := api.Group("/auth", noStore)
	authRoutes.GET("/login", s.login)
	authRoutes.GET("/callback", s.callback)
	s.mountSSO(authRoutes)
	authRoutes.POST("/link", s.useSignInLink)
	authRoutes.POST("/logout", s.logout)
	authRoutes.GET("/session", s.session)
	authRoutes.GET("/cli/authorize", s.cliAuthorize)
	authRoutes.POST("/cli/token", s.cliExchange)
	cliRequests := NewRoutes(authRoutes.Group("/cli/requests", s.requireBrowser))
	cliRequests.GET("/:id", RoleSignedIn, BrowserOnly, s.cliRequest)
	cliRequests.POST("/:id/approve", RoleSignedIn, BrowserOnly, s.approveCLILogin)
	cliRequests.POST("/:id/deny", RoleSignedIn, BrowserOnly, s.denyCLILogin)

	authenticated := NewRoutes(api.Group("", s.require))
	authenticated.GET("/me", RoleSignedIn, Read, s.me)
	authenticated.PATCH("/me/preferences", RoleViewer, Write, RequireUser, s.setPreferences)
	authenticated.GET("/instance", RoleSignedIn, Read, s.instance)
	authenticated.GET("/me/workspaces", RoleSignedIn, Read, s.myWorkspaces)
	authenticated.GET("/me/cli-sessions", RoleSignedIn, Read, RequireUser, s.listCLISessions)
	authenticated.DELETE("/me/cli-sessions/:id", RoleSignedIn, Read, RequireUser, s.endCLISession)
	browserSessions := NewRoutes(api.Group("/me/sessions", s.requireOwnBrowser))
	browserSessions.GET("", RoleSignedIn, BrowserOnly, s.listBrowserSessions)
	browserSessions.DELETE("", RoleSignedIn, BrowserOnly, s.endOtherBrowserSessions)
	browserSessions.DELETE("/:id", RoleSignedIn, BrowserOnly, s.endBrowserSession)
	s.mountServiceAccounts(authenticated)
	return authenticated
}

func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func manualRole(stored pgtype.Text) *Role {
	if !stored.Valid {
		return nil
	}
	role, ok := parseMemberRole(stored.String)
	if !ok {
		return nil
	}
	return &role
}

func setMembershipRoleParams(id pgtype.UUID, d RoleDecision) dbsqlc.SetMembershipRoleParams {
	return dbsqlc.SetMembershipRoleParams{
		ID:         id,
		Role:       string(d.Role),
		RoleSource: string(d.Source),
		RoleGroup:  pgtype.Text{String: d.Group, Valid: d.Group != ""},
	}
}

func (s *Service) assignRole(ctx context.Context, q *dbsqlc.Queries, user dbsqlc.UpsertUserRow, groups []string, emailVerified bool) error {
	if !emailVerified && s.cfg.RolePolicy.listsAdmin(user.Email) {
		s.logger.WarnContext(ctx, "admin email signed in unverified", slog.String("user_id", user.ID.String()))
	}
	return s.settleRole(ctx, q, user.ID, RoleInputs{Email: user.Email, EmailTrusted: emailVerified, Groups: groups, FirstUser: user.FirstUser}, !user.Inserted)
}

func (s *Service) userPrincipal(id pgtype.UUID, email, name string, groups []string, member Role, source pgtype.Text) Principal {
	p := Principal{Kind: KindUser, ID: id.String(), Email: email, Name: name, Role: member, Groups: groups, InstallSuperuser: source.Valid}
	if p.InstallSuperuser {
		p.Role = RoleSuperuser
	}
	p.ManagesInstall = p.InstallSuperuser || s.adminManagesInstall(member)
	return p
}

func (s *Service) accountPrincipal(id pgtype.UUID, name string, role Role) Principal {
	return Principal{Kind: KindServiceAccount, ID: id.String(), Name: name, Role: role, ManagesInstall: s.adminManagesInstall(role)}
}

func (s *Service) adminManagesInstall(role Role) bool {
	return !s.cfg.Multi && role.AtLeast(RoleAdmin)
}

func (s *Service) settleInstallSuperuser(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, in InstallSuperuserInputs) error {
	want := ResolveInstallSuperuser(in, s.cfg.RolePolicy)
	if want == in.Current {
		return nil
	}
	return q.SetInstallSuperuserSource(ctx, dbsqlc.SetInstallSuperuserSourceParams{ID: id, Source: pgtype.Text{String: string(want), Valid: want != ""}})
}

func (s *Service) reconcileInstallSuperusers(ctx context.Context) error {
	users, err := s.queries.ListUsersForInstallSuperusers(ctx)
	if err != nil {
		return fmt.Errorf("list users for superusers: %w", err)
	}
	for _, u := range users {
		current := RoleSource(u.InstallSuperuserSource.String)
		in := InstallSuperuserInputs{Email: u.Email, EmailTrusted: current == SourceAdminEmails, FirstUser: u.FirstUser, Current: current}
		if err := s.settleInstallSuperuser(ctx, s.queries, u.ID, in); err != nil {
			return fmt.Errorf("set superuser: %w", err)
		}
	}
	return nil
}

func (s *Service) writeRole(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, decision RoleDecision) error {
	return q.SetMembershipRole(ctx, setMembershipRoleParams(id, decision))
}

func (s *Service) servedWorkspaces(ctx context.Context) []workspace.Workspace {
	if s.cfg.Served != nil {
		return s.cfg.Served.All()
	}
	if w, ok := workspace.From(ctx); ok {
		return []workspace.Workspace{w}
	}
	return []workspace.Workspace{workspace.Default()}
}

func (s *Service) placeOf(ctx context.Context, member bool) Place {
	w, ok := workspace.From(ctx)
	if !ok {
		w = workspace.Default()
	}
	first := w.ID == workspace.Default().ID
	p := Place{Other: !first, NoDefault: s.cfg.Multi && (!first || !member)}
	if s.cfg.Served != nil {
		p.Slug = s.cfg.Served.Slug(w)
	}
	return p
}

func (s *Service) writeOrEnd(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, decision RoleDecision) error {
	if decision.Role == "" {
		return q.DeleteMembership(ctx, id)
	}
	return s.writeRole(ctx, q, id, decision)
}

func (s *Service) settleRole(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, in RoleInputs, record bool) error {
	before, err := q.GetUserForSettle(ctx, id)
	if err != nil {
		return err
	}
	member := before.Role != ""
	in.Manual = manualRole(before.ManualRole)
	in.Place = s.placeOf(ctx, member)
	decision := ResolveRole(in, s.cfg.RolePolicy)
	if decision.Role == "" && !member {
		return nil
	}
	if err := s.writeOrEnd(ctx, q, id, decision); err != nil {
		return err
	}
	if !record || Role(before.Role) == decision.Role {
		return nil
	}
	self := Principal{Kind: KindUser, ID: id.String(), Name: before.Name, Email: before.Email}
	return s.changes.RoleChanged(ctx, q, self, RoleChange{UserID: id, Name: before.Name, From: Role(before.Role), To: decision.Role, Source: decision.Source})
}

func (s *Service) ReconcileRoles(ctx context.Context) error {
	if err := s.reconcileInstallSuperusers(ctx); err != nil {
		return err
	}
	for _, w := range s.servedWorkspaces(ctx) {
		if err := s.reconcileRolesIn(workspace.With(ctx, w)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) reconcileRolesIn(ctx context.Context) error {
	members, err := s.queries.ListUsersForRoles(ctx)
	if err != nil {
		return fmt.Errorf("list users for roles: %w", err)
	}
	changed := 0
	for _, u := range members {
		keepsAdminByEmail := RoleSource(u.RoleSource) == SourceAdminEmails
		in := RoleInputs{Email: u.Email, EmailTrusted: keepsAdminByEmail, Groups: u.Groups, FirstUser: u.FirstUser, Manual: manualRole(u.ManualRole), Place: s.placeOf(ctx, true)}
		want := ResolveRole(in, s.cfg.RolePolicy)
		if u.Role == string(want.Role) && u.RoleSource == string(want.Source) && u.RoleGroup.String == want.Group {
			continue
		}
		if err := s.inTx(ctx, func(q *dbsqlc.Queries) error { return s.settleRole(ctx, q, u.ID, in, true) }); err != nil {
			return fmt.Errorf("set user role: %w", err)
		}
		changed++
	}
	s.logger.InfoContext(ctx, "roles reconciled", slog.Int("changed", changed))
	return nil
}

func (s *Service) joinServedWorkspaces(ctx context.Context, user dbsqlc.UpsertUserRow, id identity) {
	for _, w := range s.servedWorkspaces(ctx) {
		wctx := workspace.With(ctx, w)
		if err := s.inTx(wctx, func(q *dbsqlc.Queries) error { return s.joinWorkspace(wctx, q, user, id) }); err != nil {
			s.logger.WarnContext(wctx, "workspace membership not settled at sign-in", logattrs.Failure("membership_settle_failed", err, slog.String("user_id", user.ID.String()))...)
		}
	}
	s.warnUnknownMappedWorkspaces(ctx, user, id.Groups)
}

func (s *Service) warnUnknownMappedWorkspaces(ctx context.Context, user dbsqlc.UpsertUserRow, groups []string) {
	if s.cfg.Served == nil {
		return
	}
	for _, gr := range s.cfg.RolePolicy.GroupRoles {
		if gr.Workspace == "" || !slices.Contains(groups, gr.Group) {
			continue
		}
		if _, ok := s.cfg.Served.BySlug(gr.Workspace); !ok {
			s.logger.WarnContext(ctx, "group mapping names a workspace this server does not serve; skipped", slog.String("user_id", user.ID.String()), slog.String("workspace_slug", gr.Workspace))
		}
	}
}

func (s *Service) Principal(ctx context.Context, kind PrincipalKind, id string) (Principal, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Principal{}, ErrPrincipalGone
	}
	switch kind {
	case KindUser:
		row, err := s.queries.GetUserPrincipal(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, ErrPrincipalGone
		}
		if err != nil {
			return Principal{}, err
		}
		return s.userPrincipal(uid, row.Email, row.Name, row.Groups, s.memberRole(ctx, id, row.Role), row.InstallSuperuserSource).Delegated(), nil
	case KindServiceAccount:
		row, err := s.queries.GetServiceAccountPrincipal(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return Principal{}, ErrPrincipalGone
		}
		if err != nil {
			return Principal{}, err
		}
		return s.accountPrincipal(uid, row.Name, s.accountRole(ctx, id, row.Role)).Delegated(), nil
	}
	return Principal{}, fmt.Errorf("unknown principal kind %q", kind)
}
