package edition

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/observebase/observebase/ee/approvals"
	"github.com/observebase/observebase/ee/audit"
	"github.com/observebase/observebase/ee/datasourceaccess"
	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/samlsignin"
	"github.com/observebase/observebase/ee/scim"
	"github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
)

//go:embed all:webdist
var webFiles embed.FS

func Set() extension.Set {
	trust, err := licensing.Shipped()
	if err != nil {
		panic("embedded license keys: " + err.Error())
	}
	return set(trust)
}

func set(trust licensing.Trust) extension.Set {
	e := &enterprise{trust: trust}
	return extension.Set{
		Name: "enterprise", Configure: e.configure, Migrations: []extension.MigrationSet{licensing.Migrations(), audit.Migrations(), datasourceaccess.Migrations(), scim.Migrations(), approvals.Migrations()}, Web: web(), Start: e.start, License: e.license,
	}
}

type enterprise struct {
	trust    licensing.Trust
	licenses *licensing.Service
	enabled  licensing.Enabled
	keys     *audit.Keys

	samlConfigured bool
	saml           *samlsignin.Settings
	scim           *scim.Settings
}

func (e *enterprise) configure(ctx context.Context, env extension.ConfigureEnv) (extension.Edition, error) {
	e.licenses = licensing.New(env.DB, e.trust, env.Logger)
	e.licenses.ReadFile(env.Lookup)
	status, err := e.licenses.Status(ctx)
	if err != nil {
		return extension.Edition{}, err
	}
	e.enabled = status.Enabled()
	if e.enabled.AuditRecord {
		if e.keys, err = audit.ReadKeys(env.Lookup); err != nil {
			env.Logger.ErrorContext(ctx, "audit key file refused", slog.String("setting", audit.KeyFileSetting), slog.String("detail", err.Error()))
			return extension.Edition{}, fmt.Errorf("%s: %w", audit.KeyFileSetting, err)
		}
	}
	e.samlConfigured = samlsignin.Configured(env.Lookup)
	if e.enabled.SAML {
		if e.saml, err = samlsignin.ReadSettings(env.Lookup); err != nil {
			env.Logger.ErrorContext(ctx, "SAML setting refused", slog.String("detail", err.Error()))
			return extension.Edition{}, err
		}
	}
	if e.scim, err = scim.ReadSettings(env.Lookup); err == nil && e.scim != nil && !e.samlConfigured {
		err = scim.ErrNeedsSAML
	}
	if err != nil {
		env.Logger.ErrorContext(ctx, "SCIM setting refused", slog.String("detail", err.Error()))
		return extension.Edition{}, err
	}
	return status.Edition(), nil
}

func (e *enterprise) license(ctx context.Context, env extension.ConfigureEnv) ([]string, error) {
	licenses := licensing.New(env.DB, e.trust, env.Logger)
	licenses.ReadFile(env.Lookup)
	status, err := licenses.Status(ctx)
	if err != nil {
		return nil, err
	}
	return status.Lines(), nil
}

func web() fs.FS {
	dist, err := fs.Sub(webFiles, "webdist")
	if err != nil {
		panic("embedded web assets: " + err.Error())
	}
	return dist
}

func (e *enterprise) start(ctx context.Context, env extension.Env) (extension.Parts, error) {
	if err := e.licenses.Start(ctx, env.Usage); err != nil {
		return extension.Parts{}, err
	}
	rules := approvals.New(env.DB, e.licenses.MayChangeActionApprovals)
	parts := extension.Parts{
		API:          []extension.Registrar{licensing.NewHandler(e.licenses, env.Workspaces, e.enabled), approvals.NewHandler(rules, env.Workspaces)},
		ActionPolicy: rules.Policy,
		Jobs:         []extension.Job{{Name: "license_clock", Every: licensing.ClockInterval, Run: e.licenses.RecordClock}},
	}
	if e.enabled.Workspaces {
		service := workspaces.New(env.DB, env.Workspaces, e.licenses.AdmitWorkspace, env.Logger)
		parts.API = append(parts.API, workspaces.NewHandler(service, env.DB, env.Workspaces), env.InstallAudit)
		parts.Jobs = append(parts.Jobs, extension.Job{Name: "workspace_purge", Every: time.Minute, Run: service.Purge})
		parts.Loops = append(parts.Loops, extension.Loop{Name: "workspace watcher", Run: workspaces.NewWatcher(env.DB, env.Workspaces.Refresh, env.Logger).Run})
	}
	if e.enabled.AuditRecord {
		record := audit.NewRecord(env.DB, env.AuditTrail, e.keys, env.Logger)
		parts.Auditor = true
		parts.API = append(parts.API, audit.NewHandler(record, env.Workspaces))
		if record.On() {
			parts.Jobs = append(parts.Jobs, extension.Job{Name: "audit_record", Every: audit.Interval, Run: record.Extend})
		}
	}
	if err := e.offerSAML(ctx, env, &parts); err != nil {
		return extension.Parts{}, err
	}
	if e.enabled.DatasourceAccess {
		access := datasourceaccess.New(env.DB, e.licenses.AdmitDatasourceAccess)
		parts.API = append(parts.API, datasourceaccess.NewHandler(access, env.Workspaces))
		parts.DatasourceGrants = access.Grants
	}
	e.offerSCIM(ctx, env, &parts)
	return parts, nil
}

func (e *enterprise) offerSAML(ctx context.Context, env extension.Env, parts *extension.Parts) error {
	if !e.samlConfigured {
		return nil
	}
	if !e.enabled.SAML {
		env.Logger.WarnContext(ctx, "SAML sign-in is off, because no license covers it")
		parts.SignIn = samlsignin.NotLicensed{}
		return nil
	}
	provider := samlsignin.New(e.saml, env.PublicURL, env.Logger)
	metadata, err := provider.Metadata()
	if err != nil {
		return err
	}
	if env.PublicURL.Scheme != "https" {
		env.Logger.WarnContext(ctx, "browsers send the sign-in cookie with a SAML answer from another site only over https; set OBSERVEBASE_PUBLIC_URL to an https address")
	}
	parts.SignIn, parts.Mounts = provider, append(parts.Mounts, metadata)
	return nil
}

func (e *enterprise) offerSCIM(ctx context.Context, env extension.Env, parts *extension.Parts) {
	if e.scim == nil {
		return
	}
	provider, on := parts.SignIn.(*samlsignin.Provider)
	if !e.enabled.SCIM || !on {
		env.Logger.WarnContext(ctx, "SCIM is off, because no license covers it together with SAML sign-in")
		return
	}
	parts.Mounts = append(parts.Mounts, scim.NewHandler(e.scim, provider.Issuer(), env.DB, env.Provisioning, env.UserGroups, env.PublicURL, env.Logger).Mount())
}
