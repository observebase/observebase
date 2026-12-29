package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
)

const (
	CodeToolNotAllowed = "tool_not_allowed"

	maxNamedTools = 20
)

var alwaysAllowed = []string{nameSaveAnswer, nameNoteHypotheses, nameListMoreTools, nameReact, nameUnreact, nameWhatsChanged, nameGetKnowledge, nameChangeKind, nameStartThreads, nameAskPerson}

var mcpSourceTools = map[string]bool{nameListMCPSources: true, nameFindMCPTools: true, nameCallMCPTool: true, nameProposeAction: true, nameGetActionRequest: true}

func (run Run) forCustomAgent() bool { return run.CustomAgent != "" }

func (run Run) titleSource(answer string) string {
	if run.forCustomAgent() {
		return answers.FirstLine(answer)
	}
	return run.Prompt
}

func (t Tool) OnAllowlist(run Run) bool {
	return !run.forCustomAgent() || slices.Contains(alwaysAllowed, t.Name) || slices.Contains(run.Tools, t.Name) || t.readsItsChat(run)
}

func (t Tool) readsItsChat(run Run) bool {
	return t.Name == nameGetRun && run.ChatID != ""
}

func (r *Registry) notOnAllowlist(t Tool, run Run) Result {
	listed := run.Tools
	more := ""
	if len(listed) > maxNamedTools {
		listed, more = listed[:maxNamedTools], fmt.Sprintf(" and %d more", len(run.Tools)-maxNamedTools)
	}
	names := "no tool of its own"
	if len(listed) > 0 {
		names = strings.Join(listed, ", ") + more
	}
	res := toolError(CodeToolNotAllowed, fmt.Sprintf("%s is not on this custom agent's tool list; it may call %s, besides %s. Say in the finding what a missing tool would have told you instead of working around it.",
		t.Name, names, strings.Join(alwaysAllowed, ", ")))
	res.Step = "Refused " + t.Name + ": not on the custom agent's tool list"
	return res
}

func withFolderScope(ctx context.Context, run Run, inRun bool) context.Context {
	if !inRun || len(run.Folders) == 0 {
		return ctx
	}
	readable := slices.Concat(run.Folders, run.WriteFolders)
	return folders.WithScope(ctx, readable)
}

type AllowableTool struct {
	Name        string
	Description string
}

func (r *Registry) refusalFor(ctx context.Context, owner auth.Principal, t Tool) string {
	switch {
	case !t.OfferedIn(ModeInvestigate), t.ChangesKind, t.StartsThreads, t.AsksPerson:
		return t.Name + " is not a tool an investigation can use"
	case !owner.Role.AtLeast(t.MinRole):
		return fmt.Sprintf("%s needs the role %s and its owner's role is %s", t.Name, t.MinRole, owner.Role)
	case t.UserOnly && owner.Kind != auth.KindUser:
		return t.Name + " needs a user as the owner, and this owner is a service account"
	case mcpSourceTools[t.Name] && r.switchedOff(ctx, t.Name):
		return t.Name + " reaches MCP sources, and they are turned off"
	case mcpSourceTools[t.Name] && !r.ownerReadsASource(ctx, owner):
		return t.Name + " reaches MCP sources, and no source is open to its owner"
	}
	return ""
}

func (r *Registry) ownerReadsASource(ctx context.Context, owner auth.Principal) bool {
	if r.deps.MCPSources == nil {
		return false
	}
	offers, err := r.deps.MCPSources.Offers(datasource.WithAccess(ctx, datasource.Access{By: owner}))
	return err == nil && len(offers) > 0
}

func (r *Registry) CheckAllowlist(ctx context.Context, owner auth.Principal, names []string) error {
	for _, name := range names {
		e, ok := r.entries[name]
		switch {
		case !ok:
			return fmt.Errorf("unknown tool %q", clip(name, maxStepNameBytes))
		case slices.Contains(alwaysAllowed, name):
			continue
		}
		if why := r.refusalFor(ctx, owner, e.tool); why != "" {
			return fmt.Errorf("%s", why)
		}
	}
	return nil
}

func (r *Registry) AllowableTools(ctx context.Context, owner auth.Principal) []AllowableTool {
	var out []AllowableTool
	for _, t := range r.tools {
		if slices.Contains(alwaysAllowed, t.Name) || r.refusalFor(ctx, owner, t) != "" {
			continue
		}
		out = append(out, AllowableTool{Name: t.Name, Description: firstSentence(t.Description)})
	}
	return out
}

func firstSentence(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if i := strings.Index(line, ". "); i > 0 {
		return line[:i+1]
	}
	return line
}
