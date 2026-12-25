package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/proposals"
)

const (
	nameListKnowledge    = "list_knowledge"
	nameGetKnowledge     = "get_knowledge"
	nameSuggestKnowledge = "suggest_knowledge"

	codeTooManySuggestions = "too_many_suggestions"
	codeKnowledgeChanged   = "knowledge_changed"

	defaultListKnowledge = 20
	maxListKnowledge     = 50
	maxKnowledgeBytes    = 64 << 10

	descListKnowledge    = "List the workspace's knowledge, newest change first: runbooks that say how to handle a problem, and lessons from past investigations. A person wrote or approved every entry. Narrow it with words, service and kind; every word must be in the entry, so pass one or two. Read one with get_knowledge. Page with next_cursor."
	descGetKnowledge     = "Read one runbook or lesson whole by its id. It is what people knew when it was last changed, not evidence about now: check what it says against live data, and cite its title when you use it."
	descSuggestKnowledge = "Suggest a new runbook or lesson, or a change to one. It opens a proposal, and other runs read the result only after a person merges it. For a change, pass knowledge_id, the version you read and only the fields that change; when an entry already covers the problem, change it instead of adding another. Suggest only what will help with the same problem next time and that you checked, such as a cause you proved, how to tell it from others and what fixed it; leave out secrets, personal data and figures that were true only then. Look with list_knowledge first."

	schemaListKnowledge = `{"type":"object","properties":{` +
		`"words":{"type":"string","maxLength":200,"description":"Words that the title, the services or the text must hold, such as connection pool."},` +
		`"service":{"type":"string","maxLength":200,"description":"Only entries about this service, named as in list_services."},` +
		`"kind":{"type":"string","enum":["runbook","lesson"],"description":"Only this kind."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":50,"description":"Entries per page. Default 20."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"additionalProperties":false}`

	schemaGetKnowledge = `{"type":"object","properties":{"id":{"type":"string","format":"uuid","description":"The entry's id, from list_knowledge."}},"required":["id"],"additionalProperties":false}`

	schemaSuggestKnowledge = `{"type":"object","properties":{` +
		`"knowledge_id":{"type":"string","format":"uuid","description":"The entry to change. Leave it out for a new entry."},` +
		`"version":{"type":"integer","minimum":1,"description":"The entry's version from get_knowledge. Only with knowledge_id."},` +
		`"kind":{"type":"string","enum":["runbook","lesson"],"description":"runbook for steps to follow, lesson for something learned. A new entry needs it."},` +
		`"title":{"type":"string","minLength":1,"maxLength":120,"description":"One line that names the problem, such as Checkout fails when the payment flag is on. A new entry needs it."},` +
		`"body":{"type":"string","minLength":1,"maxLength":8000,"description":"Markdown: how to recognize it, the cause, how to check it and what to do. A new entry needs it."},` +
		`"services":{"type":"array","maxItems":10,"items":{"type":"string","minLength":1,"maxLength":200},"description":"The services it is about, named as in list_services."},` +
		`"summary":{"type":"string","maxLength":200,"description":"One line for the reviewer: why this is worth keeping."}},` +
		`"additionalProperties":false}`
)

var errKnowledgeNotConfigured = errors.New("knowledge is not configured")

func init() { registerEntries((*Registry).knowledgeEntries) }

func (r *Registry) knowledgeEntries() []entry {
	return []entry{
		{Tool{Name: nameListKnowledge, Description: descListKnowledge, InputSchema: json.RawMessage(schemaListKnowledge), ReadOnly: true, MinRole: auth.RoleViewer}, r.listKnowledge},
		{Tool{Name: nameGetKnowledge, Description: descGetKnowledge, InputSchema: json.RawMessage(schemaGetKnowledge), ReadOnly: true, MinRole: auth.RoleViewer}, r.getKnowledge},
		{Tool{Name: nameSuggestKnowledge, Description: descSuggestKnowledge, InputSchema: json.RawMessage(schemaSuggestKnowledge), MinRole: auth.RoleViewer}, r.suggestKnowledge},
	}
}

type knowledgeOut struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title"`
	Services  []string `json:"services"`
	Version   int      `json:"version"`
	FromFile  bool     `json:"from_file"`
	Author    string   `json:"author"`
	UpdatedAt string   `json:"updated_at"`
	Body      string   `json:"body,omitempty"`
}

type knowledgeListOut struct {
	Knowledge  []knowledgeOut `json:"knowledge"`
	NextCursor *string        `json:"next_cursor"`
}

func knowledgeOf(s knowledge.Summary) knowledgeOut {
	return knowledgeOut{ID: s.ID, Kind: s.Kind, Title: s.Title, Services: s.Services, Version: s.Version, FromFile: s.SourcePath != "" && !s.SourceGone, Author: s.Author.LongLabel(), UpdatedAt: httpapi.FormatTime(s.UpdatedAt)}
}

func (r *Registry) listKnowledge(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Knowledge == nil {
		return Result{}, errKnowledgeNotConfigured
	}
	var in struct {
		Words   string `json:"words"`
		Service string `json:"service"`
		Kind    string `json:"kind"`
		Limit   *int   `json:"limit"`
		Cursor  string `json:"cursor"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	limit, res, ok := boundedInt(in.Limit, defaultListKnowledge, 1, maxListKnowledge, "limit")
	if !ok {
		return res, nil
	}
	if in.Kind != "" && !knowledge.ValidKind(in.Kind) {
		return invalid("kind must be runbook or lesson"), nil
	}
	for field, value := range map[string]string{"words": in.Words, "service": in.Service, "cursor": in.Cursor} {
		if res, ok := checkLength(field, value, maxNameBytes); !ok {
			return res, nil
		}
	}
	after, ok := httpapi.DecodeTimeCursor(in.Cursor)
	if !ok {
		return invalid("cursor is not valid"), nil
	}
	principal, _ := auth.FromContext(ctx)
	q := knowledge.ListQuery{Words: in.Words, Service: in.Service, Kind: in.Kind, After: after, Limit: limit}
	for {
		page, err := r.deps.Knowledge.List(ctx, principal, q)
		if err != nil {
			return Result{}, err
		}
		out := knowledgeListOut{Knowledge: make([]knowledgeOut, 0, len(page.Entries))}
		for _, s := range page.Entries {
			out.Knowledge = append(out.Knowledge, knowledgeOf(s))
		}
		if page.Next != nil {
			next := httpapi.EncodeTimeCursor(page.Next.Time, page.Next.ID.String())
			out.NextCursor = &next
		}
		kept, cut := fit(out.Knowledge, listBudget)
		if !cut || len(out.Knowledge) == 1 {
			return success("Listed "+plural(len(out.Knowledge), "knowledge entry", "knowledge entries"), out), nil
		}
		q.Limit = max(len(kept), 1)
	}
}

func (r *Registry) getKnowledge(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Knowledge == nil {
		return Result{}, errKnowledgeNotConfigured
	}
	var in struct {
		ID string `json:"id"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ID)
	if err != nil {
		return invalid("id must be a knowledge id from list_knowledge"), nil
	}
	principal, _ := auth.FromContext(ctx)
	entry, err := r.deps.Knowledge.Get(ctx, principal, id)
	if res, ok := knowledgeFailure(err); ok {
		return res, nil
	}
	if err != nil {
		return Result{}, err
	}
	out := knowledgeOf(entry.Summary)
	out.Body = entry.Body
	return success("Read knowledge "+entry.ID, out), nil
}

func (r *Registry) suggestKnowledge(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Proposals == nil {
		return Result{}, errProposalsNotConfigured
	}
	var req proposals.SuggestRequest
	if res, ok := decodeInput(input, &req); !ok {
		return res, nil
	}
	in, ok := req.Input()
	if !ok {
		return invalid(proposals.SuggestTargetMessage), nil
	}
	principal, _ := auth.FromContext(ctx)
	proposal, err := r.deps.Proposals.Suggest(ctx, principal, in)
	if err != nil {
		return r.proposalFailure(ctx, err)
	}
	res := success("Suggested knowledge in proposal "+proposal.ID, proposals.NewKnowledgeSummaryJSON(proposal))
	res.Created = []string{proposal.ID}
	return res, nil
}

func knowledgeFailure(err error) (Result, bool) {
	var bad *knowledge.InvalidError
	var changed *knowledge.ChangedError
	switch {
	case errors.As(err, &bad):
		return invalid("%s", bad.Error()), true
	case errors.As(err, &changed):
		return toolError(codeKnowledgeChanged, changed.Error()), true
	case errors.Is(err, knowledge.ErrNotFound):
		return toolError(codeNotFound, err.Error()), true
	case errors.Is(err, knowledge.ErrProvisioned):
		return toolError(folders.CodeProvisioned, err.Error()), true
	case errors.Is(err, knowledge.ErrPersonOnly):
		return toolError(codeForbiddenRole, "only a signed-in user can merge a change to knowledge, in the app or the CLI"), true
	}
	return Result{}, false
}
