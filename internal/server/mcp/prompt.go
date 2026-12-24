package mcp

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/agent/prompts"
	"github.com/observebase/observebase/internal/agent/prompts/skill"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	observebasePromptDescription = "Build or change a dashboard, investigate a question, search logs or traces, or answer comments, the way Observebase's own agent works."
	observebaseAskDescription    = "What you want, for example: checkout health by pod, last 6h."
	observebaseKindDescription   = "Optional. build or investigate: return the system text the server's own agent works from for that kind of run, the text a claimed run expects; leave it out for the general guide."
)

const (
	investigatePromptDescription   = "Investigate a question step by step with your own model and Observebase's data: fix the question, list the causes, rule them out, then answer with evidence."
	investigateQuestionDescription = "What to investigate, for example: why did checkout errors rise after 10:00?"
)

func observebasePrompt() mcplib.Prompt {
	return mcplib.NewPrompt(skill.Name,
		mcplib.WithPromptTitle("Observebase"),
		mcplib.WithPromptDescription(observebasePromptDescription),
		mcplib.WithArgument("ask", mcplib.ArgumentDescription(observebaseAskDescription)),
		mcplib.WithArgument("kind", mcplib.ArgumentDescription(observebaseKindDescription)))
}

func (h *handler) observebasePromptHandler() mcpserver.PromptHandlerFunc {
	return func(ctx context.Context, req mcplib.GetPromptRequest) (*mcplib.GetPromptResult, error) {
		attrs, err := h.promptAttrs(ctx, skill.Name)
		if err != nil {
			return nil, err
		}
		kind := strings.TrimSpace(req.Params.Arguments["kind"])
		var text string
		switch kind {
		case "":
			text = skill.Prompt(req.Params.Arguments["ask"])
		case revisions.KindBuild:
			text = prompts.Build(h.types(ctx))
			attrs = append(attrs, slog.String("kind", kind))
		case revisions.KindInvestigate:
			text = prompts.Investigate()
			attrs = append(attrs, slog.String("kind", kind))
		default:
			return nil, errors.New("kind must be build or investigate")
		}
		h.logger.LogAttrs(ctx, slog.LevelInfo, "mcp prompt", attrs...)
		return promptResult(observebasePromptDescription, text), nil
	}
}

func investigatePrompt() mcplib.Prompt {
	return mcplib.NewPrompt(skill.InvestigateName,
		mcplib.WithPromptTitle("Investigate"),
		mcplib.WithPromptDescription(investigatePromptDescription),
		mcplib.WithArgument("question", mcplib.ArgumentDescription(investigateQuestionDescription)))
}

func (h *handler) investigatePromptHandler() mcpserver.PromptHandlerFunc {
	return func(ctx context.Context, req mcplib.GetPromptRequest) (*mcplib.GetPromptResult, error) {
		attrs, err := h.promptAttrs(ctx, skill.InvestigateName)
		if err != nil {
			return nil, err
		}
		h.logger.LogAttrs(ctx, slog.LevelInfo, "mcp prompt", attrs...)
		return promptResult(investigatePromptDescription, skill.Investigate(req.Params.Arguments["question"])), nil
	}
}

func (h *handler) promptAttrs(ctx context.Context, prompt string) ([]slog.Attr, error) {
	principal, ok := auth.FromContext(ctx)
	if !ok {
		h.logger.ErrorContext(ctx, "mcp prompt without principal", slog.String("prompt", prompt))
		return nil, errors.New(internalErrorMsg)
	}
	return []slog.Attr{
		slog.String("prompt", prompt),
		slog.String("principal_kind", string(principal.Kind)),
		slog.String("principal_id", principal.ID),
	}, nil
}

func promptResult(description, text string) *mcplib.GetPromptResult {
	message := mcplib.NewPromptMessage(mcplib.RoleUser, mcplib.NewTextContent(text))
	return mcplib.NewGetPromptResult(description, []mcplib.PromptMessage{message})
}
