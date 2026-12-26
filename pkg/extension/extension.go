package extension

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/actionrequests"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/users"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

type (
	Routes     = auth.Routes
	Registrar  = server.Registrar
	Mount      = server.Mount
	Check      = server.Check
	Role       = auth.Role
	RoleSource = auth.RoleSource
	Class      = auth.Class
	Principal  = auth.Principal
	RoleGrant  = auth.RoleGrant
	RoleGuard  = auth.RoleGuard

	ActionPolicy = actionrequests.Policy
	ActionCall   = actionrequests.Call
	ActionRule   = actionrequests.Rule

	SignInProvider = auth.SignInProvider
	SignInAttempt  = auth.SignInAttempt
	SignInIdentity = auth.SignInIdentity

	ProvisionedUser    = auth.ProvisionedUser
	ProvisionedAccount = auth.ProvisionedAccount

	RoleRefusedError = auth.RoleRefusedError

	DatasourceGrants = datasource.Grants

	DB = db.DB
	Tx = db.Tx

	MigrationSet = db.MigrationSet
)

const (
	RoleViewer           = auth.RoleViewer
	RoleCommenter        = auth.RoleCommenter
	RoleEditor           = auth.RoleEditor
	RoleAdmin            = auth.RoleAdmin
	RoleAuditor          = auth.RoleAuditor
	RoleInstallManager   = auth.RoleInstallManager
	RoleInstallSuperuser = auth.RoleInstallSuperuser
)

const (
	Read        = auth.Read
	Write       = auth.Write
	BrowserOnly = auth.BrowserOnly
)

const MaxActionApprovers = actionrequests.MaxApprovers

const SignInCallbackPath = auth.SignInCallbackPath

func RequireUser(c *gin.Context) { auth.RequireUser(c) }

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	return auth.FromContext(ctx)
}

type AuditChange struct {
	Action     string
	TargetKind string
	TargetID   string
	TargetName string
	Data       map[string]any
}

func RecordChange(ctx context.Context, tx Tx, c AuditChange) error {
	return audit.Record(ctx, tx.Queries, audit.Event{
		Action: audit.Action(c.Action), Target: audit.Target{Kind: c.TargetKind, ID: c.TargetID, Name: c.TargetName}, Data: c.Data,
	})
}

type Edition struct {
	MultiWorkspace bool
}

type ConfigureEnv struct {
	Lookup func(string) (string, bool)
	DB     *DB
	Logger *slog.Logger
}

type Set struct {
	Name       string
	Configure  func(ctx context.Context, env ConfigureEnv) (Edition, error)
	Migrations []MigrationSet
	Web        fs.FS
	Start      func(ctx context.Context, env Env) (Parts, error)
	License    func(ctx context.Context, env ConfigureEnv) ([]string, error)
}

func (s Set) Validate() error {
	var errs []error
	if s.Name == "" && (s.Configure != nil || s.Start != nil || s.License != nil || s.Web != nil || len(s.Migrations) > 0) {
		errs = append(errs, errors.New("an extension with settings, migrations, web pages or parts needs a name"))
	}
	errs = append(errs, db.ValidateMigrationSets(s.Migrations))
	return errors.Join(errs...)
}

type Env struct {
	Logger       *slog.Logger
	DB           *DB
	ServerID     string
	PublicURL    *url.URL
	Workspaces   *workspaces.Service
	InstallAudit Registrar
	Usage        Usage
	Provisioning Provisioning
	UserGroups   UserGroups
	AuditTrail   AuditTrail
}

type (
	AuditPosition = filter.Position
	AuditEvent    = trail.CommittedEvent
)

const MaxAuditEvents = trail.MaxCommitted

type AuditTrail interface {
	Since(ctx context.Context, after AuditPosition, limit int) ([]AuditEvent, error)
	Between(ctx context.Context, after, last AuditPosition, limit int) ([]AuditEvent, error)
	Retention() time.Duration
}

func OpenAuditTrail(ctx context.Context, databaseURL string) (*DB, AuditTrail, error) {
	database, err := db.Open(ctx, db.Config{URL: databaseURL}, slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, nil, err
	}
	return database, trail.NewCommitted(database, 0), nil
}

func CommandSettings(environment func(string) (string, bool)) (databaseURL string, lookup func(string) (string, bool), err error) {
	return config.EditionCommand(environment)
}

type Usage interface {
	ActiveAccounts(ctx context.Context) (int, error)
}

type Provisioning interface {
	Deactivate(ctx context.Context, by Principal, userID uuid.UUID) error
	Reactivate(ctx context.Context, by Principal, userID uuid.UUID) error
	Create(ctx context.Context, by Principal, user ProvisionedUser) (uuid.UUID, error)
	Update(ctx context.Context, by Principal, userID uuid.UUID, user ProvisionedUser) error
	Find(ctx context.Context, issuer, subject string) (uuid.UUID, error)
	Accounts(ctx context.Context, issuer string, userIDs []uuid.UUID) ([]ProvisionedAccount, error)
}

type UserGroup = users.UserGroup

type UserGroups interface {
	Create(ctx context.Context, by Principal, name string) (uuid.UUID, error)
	Rename(ctx context.Context, by Principal, groupID uuid.UUID, name string) error
	Delete(ctx context.Context, by Principal, groupID uuid.UUID) error
	SetMembers(ctx context.Context, by Principal, groupID uuid.UUID, add, remove []uuid.UUID) error
	List(ctx context.Context, groupIDs []uuid.UUID) ([]UserGroup, error)
}

var (
	ErrNoGroup       = users.ErrNoGroup
	ErrGroupExists   = users.ErrGroupExists
	ErrGroupName     = users.ErrGroupName
	ErrTooManyGroups = users.ErrTooManyGroups

	ErrNoUser         = auth.ErrNoUser
	ErrLastAdmin      = auth.ErrLastAdmin
	ErrDeactivateSelf = auth.ErrDeactivateSelf
	ErrSuperuser      = users.ErrSuperuser

	ErrUserExists      = auth.ErrUserExists
	ErrNoFirstUser     = auth.ErrNoFirstUser
	ErrAdminIdentity   = auth.ErrAdminIdentity
	ErrIdentityRefused = auth.ErrIdentityRefused
)

type Job struct {
	Name  string
	Every time.Duration
	Run   func(context.Context) error
}

type Loop struct {
	Name string
	Run  func(context.Context)
}

type Parts struct {
	API       []Registrar
	Mounts    []Mount
	Jobs      []Job
	Loops     []Loop
	Readiness []Check
	RoleGuard RoleGuard
	SignIn    SignInProvider
	Auditor   bool

	DatasourceGrants DatasourceGrants
	ActionPolicy     ActionPolicy
}

func (p Parts) Validate() error {
	var errs []error
	for i, r := range p.API {
		if r == nil {
			errs = append(errs, fmt.Errorf("API registrar %d is nil", i))
		}
	}
	errs = append(errs, validateMounts(p.Mounts)...)
	errs = append(errs, validateJobs(p.Jobs)...)
	errs = append(errs, validateLoops(p.Loops)...)
	errs = append(errs, validateChecks(p.Readiness)...)
	return errors.Join(errs...)
}

func validateMounts(mounts []Mount) []error {
	var errs []error
	seen := map[string]bool{}
	for _, m := range mounts {
		switch {
		case !strings.HasPrefix(m.Path, "/"):
			errs = append(errs, fmt.Errorf("mount path %q must start with /", m.Path))
		case m.Path == "/api" || strings.HasPrefix(m.Path, "/api/"):
			errs = append(errs, fmt.Errorf("mount path %q is under /api, where every route goes through the auth wrappers", m.Path))
		case m.Path == "/*rest" || strings.ContainsAny(strings.TrimSuffix(m.Path, "/*rest"), ":*"):
			errs = append(errs, fmt.Errorf("mount path %q has a wildcard segment other than a last /*rest", m.Path))
		case seen[m.Path]:
			errs = append(errs, fmt.Errorf("mount path %q is listed twice", m.Path))
		}
		if m.Handler == nil {
			errs = append(errs, fmt.Errorf("mount %q has no handler", m.Path))
		}
		seen[m.Path] = true
	}
	return errs
}

func validateJobs(jobs []Job) []error {
	var errs []error
	seen := map[string]bool{}
	for _, j := range jobs {
		switch {
		case j.Name == "":
			errs = append(errs, errors.New("a job has no name"))
		case seen[j.Name]:
			errs = append(errs, fmt.Errorf("job %q is listed twice", j.Name))
		}
		if j.Every < time.Second || j.Every%time.Second != 0 {
			errs = append(errs, fmt.Errorf("job %q must run every whole number of seconds", j.Name))
		}
		if j.Run == nil {
			errs = append(errs, fmt.Errorf("job %q has no function", j.Name))
		}
		seen[j.Name] = true
	}
	return errs
}

func validateLoops(loops []Loop) []error {
	var errs []error
	for _, l := range loops {
		if l.Name == "" {
			errs = append(errs, errors.New("a background loop has no name"))
		}
		if l.Run == nil {
			errs = append(errs, fmt.Errorf("background loop %q has no function", l.Name))
		}
	}
	return errs
}

func validateChecks(checks []Check) []error {
	var errs []error
	seen := map[string]bool{}
	for _, c := range checks {
		switch {
		case c.Name == "":
			errs = append(errs, errors.New("a readiness check has no name"))
		case seen[c.Name]:
			errs = append(errs, fmt.Errorf("readiness check %q is listed twice", c.Name))
		}
		if c.Run == nil {
			errs = append(errs, fmt.Errorf("readiness check %q has no function", c.Name))
		}
		seen[c.Name] = true
	}
	return errs
}
