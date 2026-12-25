package proposals_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/pkg/spec"
)

func ptr[T any](v T) *T { return &v }

var newLesson = proposals.SuggestInput{Summary: "It came back twice", Fields: knowledge.Fields{
	Kind: ptr(knowledge.KindLesson), Title: ptr("Pool is full"), Body: ptr("Raise the limit."), Services: ptr([]string{"checkout"}),
}}

func actions(p proposals.KnowledgeProposal) string {
	names := make([]string, len(p.AllowedActions))
	for i, a := range p.AllowedActions {
		names[i] = string(a)
	}
	return strings.Join(names, ",")
}

func (e *env) suggest(t *testing.T, by auth.Principal, in proposals.SuggestInput) proposals.KnowledgeProposal {
	t.Helper()
	p, err := e.svc.Suggest(ctxAs(t, by), by, in)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) mergeKnowledge(t *testing.T, p proposals.KnowledgeProposal, choices ...spec.Choice) proposals.KnowledgeProposal {
	t.Helper()
	merged, err := e.svc.MergeKnowledge(ctxAs(t, e.editor), e.editor, e.uuid(t, `SELECT $1::uuid`, p.ID), p.Revision, choices)
	if err != nil {
		t.Fatal(err)
	}
	return merged
}

func (e *env) change(t *testing.T, entry string, fields knowledge.Fields) proposals.SuggestInput {
	t.Helper()
	return proposals.SuggestInput{KnowledgeID: e.uuid(t, `SELECT $1::uuid`, entry), Version: 1, Fields: fields}
}

func TestAMergedSuggestionBecomesAnEntry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.suggest(t, e.commenter, newLesson)
	if p.KnowledgeID != "" || p.Base != nil || p.Title != "Pool is full" || p.Summary != "It came back twice" || actions(p) != "update,discard" {
		t.Fatalf("suggested = %+v", p)
	}
	if n := e.count(t, `SELECT count(*) FROM knowledge`); n != 0 {
		t.Fatalf("a suggestion made %d entries", n)
	}
	if _, err := e.svc.MergeKnowledge(ctxAs(t, e.commenter), e.commenter, e.uuid(t, `SELECT $1::uuid`, p.ID), 1, nil); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("a merge without Edit gave %v", err)
	}
	merged := e.mergeKnowledge(t, p)
	if merged.State != proposals.StateMerged || merged.KnowledgeID == "" || len(merged.AllowedActions) != 0 {
		t.Fatalf("merged = %+v", merged)
	}
	if n := e.count(t, `SELECT count(*) FROM knowledge WHERE id = $1 AND created_by_name = 'cy' AND approved_by_name = 'ed' AND version = 1`, merged.KnowledgeID); n != 1 {
		t.Errorf("the entry does not name its author and who approved it")
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE data::text LIKE '%Pool%' OR data::text LIKE '%Raise%'`); n != 0 {
		t.Errorf("%d activity entries hold the suggested text", n)
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type IN ('proposal.opened', 'proposal.merged', 'knowledge.created')`); n != 3 {
		t.Errorf("%d activity entries, want 3", n)
	}
}

func TestARepeatedSuggestionAddsARevision(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	entry := e.mergeKnowledge(t, e.suggest(t, e.commenter, newLesson)).KnowledgeID
	first := e.suggest(t, e.commenter, e.change(t, entry, knowledge.Fields{Body: ptr("Raise it to 50.")}))
	second := e.suggest(t, e.commenter, e.change(t, entry, knowledge.Fields{Title: ptr("Pool runs out")}))
	if second.ID != first.ID || second.Revision != 2 || second.Entry.Body != "Raise it to 50." || strings.Join(second.Changed, ",") != "title,body" || second.Base == nil || second.Base.Title != "Pool is full" {
		t.Fatalf("second = %+v", second)
	}
	if other := e.suggest(t, e.editor, e.change(t, entry, knowledge.Fields{Kind: ptr(knowledge.KindRunbook)})); other.ID == first.ID {
		t.Errorf("another author's suggestion joined %+v", other)
	}
	var invalid *knowledge.InvalidError
	if _, err := e.svc.Suggest(ctxAs(t, e.commenter), e.commenter, e.change(t, entry, knowledge.Fields{Title: ptr("Pool is full"), Body: ptr("Raise the limit.")})); !errors.As(err, &invalid) {
		t.Errorf("a suggestion that changes nothing gave %v", err)
	}
	for state, want := range map[string]int{"": 2, proposals.StateFilterAll: 3} {
		if page, err := e.svc.ListKnowledge(ctxAs(t, e.viewer), e.viewer, proposals.KnowledgeQuery{State: state, Limit: 10}); err != nil || len(page.Items) != want {
			t.Errorf("state %q lists %d, %v", state, len(page.Items), err)
		}
	}
	if page, err := e.svc.List(ctxAs(t, e.viewer), e.viewer, proposals.ListQuery{DashboardID: e.board, State: proposals.StateFilterAll}); err != nil || len(page.Items) != 0 {
		t.Errorf("a dashboard lists suggestions on knowledge: %+v, %v", page, err)
	}
}

func TestAMergeKeepsWhatOthersChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	entries := knowledge.New(e.db.DB, e.access)
	entry := e.mergeKnowledge(t, e.suggest(t, e.commenter, newLesson)).KnowledgeID
	p := e.suggest(t, e.commenter, e.change(t, entry, knowledge.Fields{Body: ptr("Theirs"), Services: ptr([]string{"checkout", "payments"})}))
	id := e.uuid(t, `SELECT $1::uuid`, entry)
	if _, err := entries.Update(ctxAs(t, e.editor), e.editor, id, 1, knowledge.Fields{Title: ptr("Pool runs out"), Body: ptr("Ours")}); err != nil {
		t.Fatal(err)
	}
	var stale *knowledge.ChangedError
	if _, err := e.svc.Suggest(ctxAs(t, e.commenter), e.commenter, e.change(t, entry, knowledge.Fields{Body: ptr("x")})); !errors.As(err, &stale) {
		t.Errorf("a suggestion on an old version gave %v", err)
	}
	var conflict *proposals.ConflictError
	if _, err := e.svc.MergeKnowledge(ctxAs(t, e.editor), e.editor, e.uuid(t, `SELECT $1::uuid`, p.ID), 1, nil); !errors.As(err, &conflict) || strings.Join(conflict.Fields, ",") != "body" {
		t.Fatalf("a merge without a choice gave %v", err)
	}
	e.mergeKnowledge(t, p, spec.Choice{Kind: proposals.UnitField, ID: knowledge.FieldBody, Take: spec.SideOurs})
	got, err := entries.Get(ctxAs(t, e.viewer), e.viewer, id)
	if err != nil || got.Title != "Pool runs out" || got.Body != "Ours" || strings.Join(got.Services, ",") != "checkout,payments" || got.Version != 3 {
		t.Errorf("entry = %+v, %v", got, err)
	}
}

func TestADiscardedSuggestionKeepsItsReason(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.suggest(t, e.commenter, newLesson)
	id := e.uuid(t, `SELECT $1::uuid`, p.ID)
	if _, err := e.svc.DiscardKnowledge(ctxAs(t, e.viewer), e.viewer, id, ""); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("a viewer's discard gave %v", err)
	}
	if got, err := e.svc.DiscardKnowledge(ctxAs(t, e.editor), e.editor, id, "We know this"); err != nil || got.State != proposals.StateDiscarded || got.CloseReason == nil || *got.CloseReason != "We know this" {
		t.Errorf("discarded = %+v, %v", got, err)
	}
}

func TestNoAgentMergesKnowledge(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.suggest(t, e.editor, newLesson)
	if actions(p) != "update,merge,discard" {
		t.Fatalf("the author who edits may %v", p.AllowedActions)
	}
	id := e.uuid(t, `SELECT $1::uuid`, p.ID)
	ctx := ctxAs(t, e.editor)
	account := e.editor
	account.Kind = auth.KindServiceAccount
	if _, err := e.svc.MergeKnowledge(actor.WithRun(ctx, "0190a5c0-0000-7000-8000-000000000001"), e.editor, id, 1, nil); !errors.Is(err, knowledge.ErrPersonOnly) {
		t.Errorf("a run's merge gave %v", err)
	}
	if _, err := e.svc.MergeKnowledge(origin.With(ctx, origin.Origin{Kind: origin.MCP}), e.editor, id, 1, nil); !errors.Is(err, knowledge.ErrPersonOnly) {
		t.Errorf("an MCP client's merge gave %v", err)
	}
	if _, err := e.svc.MergeKnowledge(ctx, account, id, 1, nil); !errors.Is(err, knowledge.ErrPersonOnly) {
		t.Errorf("a service account's merge gave %v", err)
	}
	if _, err := e.svc.Merge(ctx, e.editor, id, 1, nil); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("a dashboard merge gave %v", err)
	}
}

func TestAtMost200SuggestionsWait(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.db.Exec(t, `INSERT INTO proposals (workspace_id, subject_kind, title, author_kind, author_id, author_name, awaits)
		SELECT '00000000-0000-0000-0000-000000000001', 'knowledge', 'S', 'user', $1::uuid, 'cy', 'editors' FROM generate_series(1, 200)`, e.commenter.ID)
	if _, err := e.svc.Suggest(ctxAs(t, e.commenter), e.commenter, newLesson); !errors.Is(err, proposals.ErrTooManySuggestions) {
		t.Errorf("suggestion 201 gave %v", err)
	}
}

func TestASuggestionIsHiddenWithoutTheGeneralFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.suggest(t, e.editor, newLesson)
	id := e.uuid(t, `SELECT $1::uuid`, p.ID)
	r := objects.New(e.svc.Objects()...)
	ref := objects.Ref{Kind: "proposal", ID: p.ID}
	if card, err := r.Card(ctxAs(t, e.viewer), e.viewer, ref, 0); err != nil || card.Title != "Pool is full" || !strings.Contains(card.Text, "add a lesson, open") {
		t.Errorf("card = %+v, %v", card, err)
	}
	ctx := folders.WithScope(ctxAs(t, e.editor), nil)
	if _, err := e.svc.GetKnowledge(ctx, e.editor, id); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("get gave %v", err)
	}
	if _, err := r.Card(ctx, e.editor, ref, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("card gave %v", err)
	}
	if page, err := e.svc.ListKnowledge(ctx, e.editor, proposals.KnowledgeQuery{Limit: 10}); err != nil || len(page.Items) != 0 {
		t.Errorf("list gave %+v, %v", page, err)
	}
	if _, _, err := e.svc.Access(ctxAs(t, e.editor), e.editor, id); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("a discussion on it gave %v", err)
	}
}
