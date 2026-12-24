package edition

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/observebase/observebase/ee/audit"
	"github.com/observebase/observebase/ee/licensing"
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
		Name: "enterprise", Configure: e.configure, Migrations: []extension.MigrationSet{licensing.Migrations(), audit.Migrations()}, Web: web(), Start: e.start, License: e.license,
	}
}

type enterprise struct {
	trust    licensing.Trust
	licenses *licensing.Service
	enabled  licensing.Enabled
	keys     *audit.Keys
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
	parts := extension.Parts{
		API:  []extension.Registrar{licensing.NewHandler(e.licenses, env.Workspaces, e.enabled)},
		Jobs: []extension.Job{{Name: "license_clock", Every: licensing.ClockInterval, Run: e.licenses.RecordClock}},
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
	return parts, nil
}
