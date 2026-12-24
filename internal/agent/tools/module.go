package tools

import (
	"context"
	"maps"
	"slices"
)

var moduleTools = map[string]bool{
	nameDraftAgent:      true,
	nameDraftQuery:      true,
	nameClaimDraft:      true,
	nameFinishDraft:     true,
	nameClaimModelList:  true,
	nameFinishModelList: true,
	nameListModels:      true,
}

var publicLinkTools = map[string]bool{
	nameCreatePublicLink: true,
	nameListPublicLinks:  true,
}

type toolSwitch struct {
	tools map[string]bool
	on    func(context.Context) bool
}

func (r *Registry) switches() []toolSwitch {
	return []toolSwitch{
		{moduleTools, r.deps.BuiltinAgent},
		{publicLinkTools, r.deps.PublicLinksOn},
		{mcpSourceTools, r.deps.MCPSourcesOn},
	}
}

func (s toolSwitch) off(ctx context.Context) bool { return s.on != nil && !s.on(ctx) }

func (r *Registry) SwitchedOff(ctx context.Context) map[string]bool {
	off := map[string]bool{}
	for _, s := range r.switches() {
		if s.off(ctx) {
			maps.Copy(off, s.tools)
		}
	}
	return off
}

func (r *Registry) switchedOff(ctx context.Context, name string) bool {
	return slices.ContainsFunc(r.switches(), func(s toolSwitch) bool { return s.tools[name] && s.off(ctx) })
}

func (t Tool) Module() bool { return moduleTools[t.Name] }
