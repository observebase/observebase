package app

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/a2adispatch"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/scheduler"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

const codeAgentOff = "agent_off"

const schedulesEvery = 10 * time.Second

type agentModule struct {
	on          bool
	workspaceOn func(context.Context) bool
}

func newAgentModule(cfg config.Config) agentModule { return agentModule{on: cfg.BuiltinAgent} }

func (m agentModule) inWorkspaces(settings *workspacesettings.Store) agentModule {
	m.workspaceOn = func(ctx context.Context) bool {
		current, err := settings.For(ctx)
		return err == nil && current.BuiltinAgent
	}
	return m
}

func (m agentModule) settingsOptions() []workspacesettings.Option {
	if m.on {
		return nil
	}
	return []workspacesettings.Option{workspacesettings.WithBuiltinAgentOffForInstall()}
}

func (m agentModule) enabled(ctx context.Context) bool {
	return m.on && (m.workspaceOn == nil || m.workspaceOn(ctx))
}

func (m agentModule) checkModel(cfg config.Config, logger *slog.Logger) (bool, error) {
	if !m.on {
		logger.Info("the built-in agent is off")
		return false, nil
	}
	return checkModel(cfg, logger)
}

func (m agentModule) withBuiltInAgent(runtimeStarted bool, models catalogue.Source, opts []revisions.Option, logger *slog.Logger) []revisions.Option {
	if !m.on {
		return opts
	}
	offered := offersAModel(models, logger)
	return withBuiltInAgent(models, opts, func(ctx context.Context) bool {
		return runtimeStarted && m.enabled(ctx) && offered(ctx)
	})
}

func (m agentModule) registerTriggerJobs(jobs *scheduler.Scheduler, served workspace.Set, triggers, schedules func(context.Context) error) {
	if m.on {
		jobs.Register("custom_agent_triggers", time.Minute, scheduler.PerWorkspace(served, triggers))
		jobs.Register("custom_agent_schedules", schedulesEvery, scheduler.PerWorkspace(served, schedules))
	}
}

func (m agentModule) registerA2ADispatch(jobs *scheduler.Scheduler, served workspace.Set, d *a2adispatch.Dispatcher) {
	if m.on {
		jobs.Register(a2adispatch.Job, a2adispatch.Every, d.InEveryWorkspace(served))
	}
}

func (m agentModule) pushMounts(ctx context.Context, d *a2adispatch.Dispatcher, served workspace.Set) []server.Mount {
	if !m.on {
		return nil
	}
	return []server.Mount{{Path: a2adispatch.PushRoute, Handler: d.Pushes(ctx, served)}}
}

func (m agentModule) registerA2APushJob(jobs *scheduler.Scheduler, served workspace.Set, deliver func(context.Context) error) {
	if m.on {
		jobs.Register(a2aPushJob, time.Minute, scheduler.PerWorkspace(served, deliver))
	}
}

func (m agentModule) routes(h server.Registrar) server.Registrar {
	return refusedRoutes{h, func(c *gin.Context) {
		if !m.enabled(c.Request.Context()) {
			refuseAgentOff(c)
		}
	}}
}

func (m agentModule) modelListRoute(h server.Registrar) server.Registrar {
	return refusedRoutes{h, func(c *gin.Context) {
		if !m.enabled(c.Request.Context()) {
			refuseModelList(c)
		}
	}}
}

type refusedRoutes struct {
	server.Registrar
	refuse gin.HandlerFunc
}

func (r refusedRoutes) Register(api auth.Routes) {
	r.Registrar.Register(api.Group("", r.refuse))
}

func refuseAgentOff(c *gin.Context) {
	httpapi.AbortError(c, http.StatusNotFound, codeAgentOff, "the built-in agent is off on this server")
}

func refuseModelList(c *gin.Context) {
	if c.Request.Method == http.MethodGet && strings.HasSuffix(c.FullPath(), "/models") {
		refuseAgentOff(c)
	}
}
