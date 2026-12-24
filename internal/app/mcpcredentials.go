package app

import (
	"context"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/harness"
	"github.com/observebase/observebase/internal/mcpauth"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/server/mcp"
	"github.com/observebase/observebase/internal/workspace"
)

type mcpCredentials struct {
	keys       *auth.Service
	runs       *claims.Service
	oauth      *mcpauth.Server
	supervisor *harness.Supervisor
}

func (m mcpCredentials) observebaseAgent(ctx context.Context, header string) (mcp.Credential, bool, bool) {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, harness.TokenPrefix) {
		return mcp.Credential{}, false, false
	}
	if _, named := workspace.Named(ctx); named || m.supervisor == nil || !m.supervisor.Authenticate(token) {
		return mcp.Credential{}, false, true
	}
	builtIn := m.runs.BuiltIn()
	return mcp.Credential{Claimer: &builtIn, Loopback: true, ClaimOnly: true}, true, true
}

func (m mcpCredentials) Authenticate(ctx context.Context, header string) (mcp.Credential, bool, error) {
	if cred, ok, claimed := m.observebaseAgent(ctx, header); claimed {
		return cred, ok, nil
	}
	if p, ok, err := m.keys.BearerPrincipal(ctx, header); err != nil || ok {
		cred := mcp.Credential{Principal: p}
		if ok && p.Kind == auth.KindServiceAccount {
			cred.Claimer = &claims.Claimer{Kind: revisions.AssignServiceAccount, ID: p.ID}
		}
		return cred, ok, err
	}
	if run, ok, err := m.runs.Authenticate(ctx, header); err != nil || ok {
		return mcp.Credential{Principal: run.Request.RequestedBy, Run: &run.Request, Agent: run.Agent, Mode: run.Mode, Workspace: &run.Workspace}, ok, err
	}
	access, ok, err := m.oauth.Authenticate(ctx, header)
	if err != nil || !ok {
		return mcp.Credential{}, ok, err
	}
	claimer := &claims.Claimer{Kind: revisions.AssignMCP, ID: access.GrantID, User: access.Principal.ID, Client: access.Client}
	return mcp.Credential{Principal: access.Principal, OAuth: true, Client: access.Client, Claimer: claimer, Mode: access.Mode, Workspace: &access.Workspace}, true, nil
}
