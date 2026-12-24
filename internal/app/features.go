package app

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

type featureSwitch struct {
	settings *workspacesettings.Store
	of       func(config.Features) bool
}

type featureSwitches struct {
	settings    *workspacesettings.Store
	publicLinks featureSwitch
	mcpServer   featureSwitch
	webhooks    featureSwitch
	mcpSources  featureSwitch
}

func newFeatureSwitches(settings *workspacesettings.Store) featureSwitches {
	return featureSwitches{
		settings:    settings,
		publicLinks: featureSwitch{settings, func(f config.Features) bool { return f.PublicLinks }},
		mcpServer:   featureSwitch{settings, func(f config.Features) bool { return f.MCPServer }},
		webhooks:    featureSwitch{settings, func(f config.Features) bool { return f.Webhooks }},
		mcpSources:  featureSwitch{settings, func(f config.Features) bool { return f.MCPSources }},
	}
}

func (f featureSwitches) offered(ctx context.Context) auth.Features {
	return auth.Features(featuresIn(ctx, f.settings))
}

func featuresIn(ctx context.Context, settings *workspacesettings.Store) config.Features {
	current, err := settings.For(ctx)
	if err != nil {
		return config.Features{}
	}
	return current.Features
}

func (s featureSwitch) on(ctx context.Context) bool { return s.of(featuresIn(ctx, s.settings)) }

func (s featureSwitch) onAnywhere(served workspace.Set) func(context.Context) bool {
	return func(ctx context.Context) bool {
		for _, w := range served.All() {
			if s.on(workspace.With(ctx, w)) {
				return true
			}
		}
		return false
	}
}

func (s featureSwitch) refuse(c *gin.Context) {
	if !s.on(c.Request.Context()) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "not found")
	}
}

func (s featureSwitch) routes(h server.Registrar) server.Registrar { return refusedRoutes{h, s.refuse} }

type refusedPublicRoutes struct {
	server.PublicRegistrar
	refuse gin.HandlerFunc
}

func (r refusedPublicRoutes) RegisterPublic(public *gin.RouterGroup) {
	r.PublicRegistrar.RegisterPublic(public.Group("", r.refuse))
}

func (s featureSwitch) publicRoutes(h server.PublicRegistrar) server.PublicRegistrar {
	return refusedPublicRoutes{h, s.refuse}
}

func jobWhile(on func(context.Context) bool, run func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if !on(ctx) {
			return nil
		}
		return run(ctx)
	}
}

func mountsWhile(on func(context.Context) bool, mounts []server.Mount) []server.Mount {
	for i, m := range mounts {
		mounts[i].Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !on(r.Context()) {
				server.WriteNotFound(w)
				return
			}
			m.Handler.ServeHTTP(w, r)
		})
	}
	return mounts
}
