package tools

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func moduleToolNames(r *Registry) []string {
	return toolNames(r.List(), Tool.Module)
}

func TestTheModuleToolsAreListedUnlessTheBuiltInAgentIsOff(t *testing.T) {
	t.Parallel()
	want := []string{nameClaimDraft, nameClaimModelList, nameDraftAgent, nameDraftQuery, nameFinishDraft, nameFinishModelList, nameListModels}
	if got := moduleToolNames(New(Deps{})); !slices.Equal(got, want) {
		t.Errorf("on: module tools = %v, want %v", got, want)
	}
	off := New(Deps{BuiltinAgentOff: true})
	if got := moduleToolNames(off); len(got) != 0 {
		t.Errorf("off: module tools = %v", got)
	}
	if len(off.List()) == 0 {
		t.Error("off: the core tools are gone too")
	}
}

func TestAModuleToolIsUnknownWhenTheBuiltInAgentIsOff(t *testing.T) {
	t.Parallel()
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	res, err := New(Deps{BuiltinAgentOff: true}).Call(ctx, nameListModels, json.RawMessage(`{}`))
	if err != nil || errorOf(t, res).Code != codeUnknownTool {
		t.Errorf("got %+v, %v", res, err)
	}
}

func TestNoWordingPointsAtAModuleToolWhenTheBuiltInAgentIsOff(t *testing.T) {
	t.Parallel()
	off := New(Deps{BuiltinAgentOff: true})
	for _, tl := range off.List() {
		for surface, text := range map[string]string{"description": tl.Description, "schema": string(tl.InputSchema), "agent description": tl.AgentDescription, "agent schema": string(tl.AgentInputSchema)} {
			for name := range moduleTools {
				if strings.Contains(text, name) {
					t.Errorf("%s %s names %s", tl.Name, surface, name)
				}
			}
		}
	}
	for name := range moduleTools {
		if strings.Contains(off.ServerInstructions(), name) {
			t.Errorf("the server instructions name %s", name)
		}
	}
	if !strings.Contains(New(Deps{}).ServerInstructions(), nameDraftQuery) {
		t.Error("on: the server instructions lost draft_query")
	}
	for _, tool := range []string{nameSaveSearch, nameUpdateSavedSearch, nameStartRun} {
		on, off := toolByName(t, New(Deps{}), tool), toolByName(t, off, tool)
		if on.Description == off.Description && string(on.InputSchema) == string(off.InputSchema) {
			t.Errorf("%s reads the same with the agent on and off", tool)
		}
	}
}

func TestAModuleToolIsUnknownInAWorkspaceWhereTheBuiltInAgentIsOffAndKnownWhereItIsOn(t *testing.T) {
	t.Parallel()
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	for _, on := range []bool{false, true} {
		reg := New(Deps{BuiltinAgent: func(context.Context) bool { return on }})
		if got := reg.SwitchedOff(ctx)[nameListModels]; got == on {
			t.Errorf("on=%v: list_models switched off = %v", on, got)
		}
		res, err := reg.Call(ctx, nameListModels, json.RawMessage(`{}`))
		unknown := err == nil && res.IsError && errorOf(t, res).Code == codeUnknownTool
		if unknown == on {
			t.Errorf("on=%v: list_models unknown = %v (%+v, %v)", on, unknown, res, err)
		}
	}
	if off := (New(Deps{})).SwitchedOff(ctx); len(off) != 0 {
		t.Errorf("a registry with no switch turns off %v", off)
	}
}

func TestAFeaturesToolsAreUnknownOnlyWhileThatFeatureIsOff(t *testing.T) {
	t.Parallel()
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	off, on := func(context.Context) bool { return false }, func(context.Context) bool { return true }
	publicLinks, sources := []string{nameCreatePublicLink, nameListPublicLinks}, []string{nameCallMCPTool, nameFindMCPTools, nameGetActionRequest, nameListMCPSources, nameProposeAction}
	for name, tc := range map[string]struct {
		deps Deps
		gone []string
	}{
		"both on":          {Deps{PublicLinksOn: on, MCPSourcesOn: on}, nil},
		"public links off": {Deps{PublicLinksOn: off, MCPSourcesOn: on}, publicLinks},
		"MCP sources off":  {Deps{PublicLinksOn: on, MCPSourcesOn: off}, sources},
	} {
		reg := New(tc.deps)
		if got := slices.Sorted(maps.Keys(reg.SwitchedOff(ctx))); !slices.Equal(got, tc.gone) {
			t.Errorf("%s: switched off = %v, want %v", name, got, tc.gone)
		}
		for _, tool := range tc.gone {
			if res, err := reg.Call(ctx, tool, json.RawMessage(`{}`)); err != nil || errorOf(t, res).Code != codeUnknownTool {
				t.Errorf("%s: %s = %+v, %v", name, tool, res, err)
			}
		}
	}
}
