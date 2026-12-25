package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/pkg/spec"
)

func board(title string, panels ...string) []byte {
	parts := make([]string, len(panels))
	for i, p := range panels {
		id, content, _ := strings.Cut(p, "=")
		parts[i] = fmt.Sprintf(`{"id":%q,"type":"text","title":%q,"gridPos":{"x":0,"y":%d,"w":12,"h":4},"content":%q}`, id, strings.ToUpper(id), i*4, content)
	}
	return []byte(`{"specVersion":"0","title":"` + title + `","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(parts, ",") + `]}`)
}

type closures struct {
	mu   sync.Mutex
	seen []proposals.Closure
	err  error
}

func (c *closures) Closed(_ context.Context, _ auth.Principal, cl proposals.Closure) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, cl)
	return c.err
}

type summaryJSON struct {
	ID             string                 `json:"id"`
	DashboardID    string                 `json:"dashboard_id"`
	State          string                 `json:"state"`
	Title          string                 `json:"title"`
	Revision       int                    `json:"revision"`
	BaseVersion    int                    `json:"base_version"`
	Summary        string                 `json:"summary"`
	Awaits         string                 `json:"awaits"`
	ClosedBy       *struct{ Name string } `json:"closed_by"`
	CloseReason    *string                `json:"close_reason"`
	MergedVersion  *int                   `json:"merged_version"`
	Behind         bool                   `json:"behind"`
	LatestVersion  int                    `json:"latest_version"`
	AllowedActions []string               `json:"allowed_actions"`
	Author         struct{ Kind, ID, Name string }
	Actor          struct{ Label string }
}

type proposalJSON struct {
	summaryJSON
	Spec          spec.Dashboard          `json:"spec"`
	Changes       []spec.UnitChange       `json:"changes"`
	Conflicts     []spec.Conflict         `json:"conflicts"`
	Mergeability  *string                 `json:"mergeability"`
	TargetVersion *int                    `json:"target_version"`
	PanelCounts   proposals.PanelCounts   `json:"panel_counts"`
	PanelChanges  []proposals.PanelChange `json:"panel_changes"`
	WaitingFor    *struct {
		Kind string `json:"kind"`
		User *struct{ Kind, ID, Name string }
	} `json:"waiting_for"`
	QueryCheck *struct {
		CheckedPanels  int `json:"checked_panels"`
		PanelsWithData int `json:"panels_with_data"`
	} `json:"query_check"`
}

type env struct {
	*world
	api       *client
	svc       *proposals.Service
	logs      *logtest.Capture
	closed    *closures
	editor    auth.Principal
	commenter auth.Principal
	viewer    auth.Principal
	admin     auth.Principal
	board     pgtype.UUID
	users     map[string]auth.Principal
}

func newEnv(t *testing.T) *env {
	t.Helper()
	w := newWorld(t)
	logger, logs := logtest.New()
	e := &env{world: w, logs: logs, closed: &closures{}, users: map[string]auth.Principal{}}
	e.svc = proposals.New(w.db.DB, w.access, w.dash, knowledge.New(w.db.DB, w.access), logger)
	w.dash.SetProposer(e.svc.Propose)
	e.svc.OnClosed(e.closed)
	e.editor = w.user(t, "ed", auth.RoleEditor)
	e.commenter = w.user(t, "cy", auth.RoleCommenter)
	e.viewer = w.user(t, "vi", auth.RoleViewer)
	e.admin = w.user(t, "root", auth.RoleAdmin)
	e.svc.LoadPrincipalsWith(func(_ context.Context, _ auth.PrincipalKind, id string) (auth.Principal, error) {
		for _, p := range e.users {
			if p.ID == id {
				return p, nil
			}
		}
		return auth.Principal{}, auth.ErrPrincipalGone
	})
	d, _, err := w.dash.Create(ctxAs(t, e.editor), e.editor, w.general, board("Checkout", "a=one", "b=two"), "")
	if err != nil {
		t.Fatal(err)
	}
	e.board = w.uuid(t, `SELECT $1::uuid`, d.ID)
	e.api = newClient(proposals.NewHandler(e.svc, w.access.RequireDashboard(folders.NeedView), logger).Register)
	for name, p := range map[string]auth.Principal{"editor": e.editor, "commenter": e.commenter, "viewer": e.viewer, "admin": e.admin} {
		e.api.as(name, p)
		e.users[name] = p
	}
	return e
}

func (e *env) propose(t *testing.T, by auth.Principal, parent int, summary string, panels ...string) dashboards.ProposalRef {
	t.Helper()
	res, err := e.dash.Save(ctxAs(t, by), by, dashboards.SaveInput{DashboardID: e.board, Parent: parent, Spec: board("Checkout", panels...), Summary: summary, ProposeIfNeeded: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Proposal == nil {
		t.Fatalf("the save was not proposed: %+v", res)
	}
	return *res.Proposal
}

func (e *env) save(t *testing.T, parent int, panels ...string) {
	t.Helper()
	if _, err := e.dash.Save(ctxAs(t, e.editor), e.editor, dashboards.SaveInput{DashboardID: e.board, Parent: parent, Spec: board("Checkout", panels...), Summary: "Edit"}); err != nil {
		var invalid *dashboards.InvalidSpecError
		if errors.As(err, &invalid) {
			t.Fatalf("%+v", invalid.Issues)
		}
		t.Fatal(err)
	}
}

func (e *env) get(t *testing.T, as, id string) proposalJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodGet, "/api/v1/proposals/"+id, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[proposalJSON](t, rec)
}

func TestACommentersSaveOpensAProposalAndTheirNextSaveFoldsIntoIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.propose(t, e.commenter, 1, "Reword a", "a=uno", "b=two")
	if !first.Opened || first.Revision != 1 || first.Awaits != dashboards.AwaitsEditors {
		t.Errorf("first = %+v", first)
	}
	second := e.propose(t, e.commenter, 1, "Reword a and b", "a=uno", "b=dos")
	if second.Opened || second.ID != first.ID || second.Revision != 2 {
		t.Errorf("second = %+v", second)
	}
	if n := e.count(t, `SELECT count(*) FROM proposals WHERE dashboard_id = $1`, e.board); n != 1 {
		t.Errorf("proposals = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboard_versions WHERE dashboard_id = $1`, e.board); n != 1 {
		t.Errorf("a proposal saves no version: %d", n)
	}
	for typ, n := range map[string]int{"proposal.opened": 1, "proposal.updated": 1} {
		if got := e.count(t, `SELECT count(*) FROM activity WHERE type = $1 AND target_id = $2`, typ, first.ID); got != n {
			t.Errorf("%s = %d", typ, got)
		}
	}
	p := e.get(t, "commenter", first.ID)
	if p.State != "open" || p.Title != "Reword a and b" || p.Revision != 2 || p.BaseVersion != 1 || p.Behind || p.LatestVersion != 1 ||
		p.Mergeability == nil || *p.Mergeability != "current" || p.TargetVersion == nil || *p.TargetVersion != 2 ||
		p.PanelCounts != (proposals.PanelCounts{Changed: 2}) || len(p.PanelChanges) != 2 || p.PanelChanges[0].Fields[0] != "content" ||
		strings.Join(p.AllowedActions, ",") != "update,discard" || p.Author.ID != e.commenter.ID || p.QueryCheck == nil || p.QueryCheck.CheckedPanels != 0 {
		raw, _ := json.Marshal(p)
		t.Errorf("proposal = %s", raw)
	}
	if p.WaitingFor == nil || p.WaitingFor.Kind != "editors" || p.WaitingFor.User == nil || p.WaitingFor.User.ID != e.editor.ID {
		t.Errorf("waiting_for = %+v", p.WaitingFor)
	}
	if got := e.get(t, "editor", first.ID); strings.Join(got.AllowedActions, ",") != "merge,discard" {
		t.Errorf("editor actions = %v", got.AllowedActions)
	}
	if got := e.get(t, "viewer", first.ID); len(got.AllowedActions) != 0 {
		t.Errorf("viewer actions = %v", got.AllowedActions)
	}
}

func TestAnEditorMergesAProposalAsOneNewVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "Reword a", "a=uno", "b=two")
	path := "/api/v1/proposals/" + ref.ID
	wantError(t, e.api.do(t, "commenter", http.MethodPost, path+"/merge", `{"revision":1}`), 403, "forbidden_role", "your role does not allow this")
	wantError(t, e.api.do(t, "editor", http.MethodPost, path+"/merge", `{"revision":1}`, "X-Mode", "propose"), 403, "propose_mode", "")
	rec := e.api.do(t, "editor", http.MethodPost, path+"/merge", `{"revision":2}`)
	got := decode[map[string]any](t, rec)
	if rec.Code != 409 || got["code"] != "proposal_changed" || got["revision"] != float64(1) {
		t.Errorf("stale revision = %d %s", rec.Code, rec.Body)
	}
	rec = e.api.do(t, "editor", http.MethodPost, path+"/merge", `{"revision":1}`)
	wantStatus(t, rec, http.StatusOK)
	merged := decode[summaryJSON](t, rec)
	if merged.State != "merged" || merged.MergedVersion == nil || *merged.MergedVersion != 2 || merged.ClosedBy == nil || merged.ClosedBy.Name != "ed" || len(merged.AllowedActions) != 0 {
		t.Errorf("merged = %s", rec.Body)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/v1/dashboards/"+e.board.String()+"/versions/2" {
		t.Errorf("location = %q", loc)
	}
	if n := e.count(t, `SELECT count(*) FROM dashboard_versions WHERE dashboard_id = $1 AND version = 2 AND spec->'panels'->0->>'content' = 'uno'`, e.board); n != 1 {
		t.Errorf("merged versions = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM activity WHERE type = 'proposal.merged' AND target_id = $1 AND (data->>'version')::int = 2`, ref.ID); n != 1 {
		t.Errorf("merge activity = %d", n)
	}
	if len(e.closed.seen) != 1 || e.closed.seen[0].State != proposals.StateMerged || *e.closed.seen[0].Version != 2 {
		t.Errorf("closures = %+v", e.closed.seen)
	}
	rec = e.api.do(t, "editor", http.MethodPost, path+"/merge", `{"revision":1}`)
	refusal := decode[map[string]any](t, rec)
	if rec.Code != 409 || refusal["code"] != "invalid_transition" || refusal["state"] != "merged" {
		t.Errorf("second merge = %d %s", rec.Code, rec.Body)
	}
	p := e.get(t, "viewer", ref.ID)
	if p.Mergeability != nil || p.TargetVersion == nil || *p.TargetVersion != 2 || p.WaitingFor != nil {
		t.Errorf("merged proposal = %+v", p)
	}
}

func TestAProposalBehindTheLatestVersionMergesCleanlyOrAsksForChoices(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "Reword a", "a=uno", "b=two")
	e.save(t, 1, "a=one", "b=zwei")
	p := e.get(t, "editor", ref.ID)
	if !p.Behind || *p.Mergeability != "behind_clean" || len(p.Conflicts) != 0 || *p.TargetVersion != 3 {
		t.Errorf("clean = %+v", p)
	}
	e.save(t, 2, "a=eins", "b=zwei")
	p = e.get(t, "editor", ref.ID)
	if *p.Mergeability != "behind_conflicting" || len(p.Conflicts) != 1 || p.Conflicts[0].ID != "a" {
		t.Errorf("conflicting = %+v", p)
	}
	path := "/api/v1/proposals/" + ref.ID + "/merge"
	rec := e.api.do(t, "editor", http.MethodPost, path, `{"revision":1}`)
	if got := decode[map[string]any](t, rec); rec.Code != 409 || got["code"] != "version_conflict" {
		t.Errorf("merge without a choice = %d %s", rec.Code, rec.Body)
	}
	wantStatus(t, e.api.do(t, "editor", http.MethodPost, path, `{"revision":1,"choices":[{"kind":"panel","id":"a","take":"theirs"}]}`), http.StatusOK)
	if n := e.count(t, `SELECT count(*) FROM dashboard_versions WHERE dashboard_id = $1 AND version = 4 AND spec->'panels'->0->>'content' = 'uno' AND spec->'panels'->1->>'content' = 'zwei'`, e.board); n != 1 {
		t.Errorf("merged versions = %d", n)
	}
}

func TestAMergeRequestOfTheWrongShapeIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "x", "a=uno", "b=two")
	path := "/api/v1/proposals/" + ref.ID + "/merge"
	many := strings.TrimSuffix(strings.Repeat(`{"kind":"panel","id":"a","take":"ours"},`, 401), ",")
	for body, message := range map[string]string{
		`{}`:             "revision is required and must be a positive 32-bit integer",
		`{"revision":0}`: "revision is required and must be a positive 32-bit integer",
		`{"revision":1,"choices":[` + many + `]}`:                            "choices takes at most 400 items",
		`{"revision":1,"choices":[{"kind":"query","id":"a","take":"ours"}]}`: "a choice's kind must be panel, variable or setting",
		`{"revision":1,"choices":[{"kind":"panel","id":"a","take":"mine"}]}`: "a choice's take must be ours or theirs",
	} {
		wantError(t, e.api.do(t, "editor", http.MethodPost, path, body), 400, "invalid_request", message)
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/nope/merge", `{"revision":1}`), 400, "invalid_request", "id must be a UUID")
}

func TestTheAuthorOrAnEditorDiscardsAProposalWithAReason(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "x", "a=uno", "b=two")
	path := "/api/v1/proposals/" + ref.ID + "/discard"
	wantError(t, e.api.do(t, "viewer", http.MethodPost, path, ""), 403, "forbidden_role", "")
	wantError(t, e.api.do(t, "commenter", http.MethodPost, path, `{"reason":"`+strings.Repeat("r", 501)+`"}`), 400, "invalid_request", "reason must be at most 500 characters")
	wantError(t, e.api.do(t, "commenter", http.MethodPost, path, `{"reason":"a\u0000b"}`), 400, "invalid_request", "reason must not contain the NUL character")
	wantError(t, e.api.do(t, "commenter", http.MethodPost, path, `{"why":"x"}`), 400, "invalid_request", "")
	rec := e.api.do(t, "commenter", http.MethodPost, path, `{"reason":"  not needed  "}`)
	wantStatus(t, rec, http.StatusOK)
	got := decode[summaryJSON](t, rec)
	if got.State != "discarded" || got.CloseReason == nil || *got.CloseReason != "not needed" || got.ClosedBy == nil || got.ClosedBy.Name != "cy" {
		t.Errorf("discarded = %s", rec.Body)
	}
	if len(e.closed.seen) != 1 || e.closed.seen[0].State != proposals.StateDiscarded || e.closed.seen[0].Reason != "not needed" {
		t.Errorf("closures = %+v", e.closed.seen)
	}
	rec = e.api.do(t, "editor", http.MethodPost, path, "")
	if refusal := decode[map[string]any](t, rec); rec.Code != 409 || refusal["code"] != "invalid_transition" || refusal["state"] != "discarded" {
		t.Errorf("second discard = %d %s", rec.Code, rec.Body)
	}
	if p := e.get(t, "viewer", ref.ID); p.TargetVersion != nil {
		t.Errorf("a discarded proposal targets %v", *p.TargetVersion)
	}

	other := e.propose(t, e.commenter, 1, "y", "a=one", "b=dos")
	e.closed.err = errors.New("secret thread failure")
	wantStatus(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/"+other.ID+"/discard", ""), http.StatusOK)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "proposal closure not posted to its discussion"), "proposal_closure_post_failed", "secret thread failure")
}

func TestTheListFiltersByStateAndRunAndPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := e.user(t, "cz", auth.RoleCommenter)
	e.api.as("other", other)
	e.propose(t, e.commenter, 1, "first", "a=uno", "b=two")
	e.propose(t, other, 1, "second", "a=one", "b=dos")
	third := e.propose(t, e.user(t, "cw", auth.RoleCommenter), 1, "third", "a=x", "b=y")
	if _, err := e.svc.Discard(ctxAs(t, e.editor), e.editor, mustUUID(t, third.ID), ""); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/dashboards/" + e.board.String() + "/proposals"
	list := func(query string) []string {
		t.Helper()
		rec := e.api.do(t, "viewer", http.MethodGet, base+query, "")
		wantStatus(t, rec, http.StatusOK)
		var ids []string
		for _, p := range decode[struct{ Proposals []summaryJSON }](t, rec).Proposals {
			ids = append(ids, p.Title)
		}
		return ids
	}
	if got := strings.Join(list(""), ","); got != "second,first" {
		t.Errorf("open = %s", got)
	}
	if got := strings.Join(list("?state=discarded"), ","); got != "third" {
		t.Errorf("discarded = %s", got)
	}
	if got := strings.Join(list("?state=all"), ","); got != "third,second,first" {
		t.Errorf("all = %s", got)
	}
	if got := list("?state=merged"); len(got) != 0 {
		t.Errorf("merged = %v", got)
	}
	if got := list("?run_id=0190a5c0-0000-7000-8000-00000000abcd"); len(got) != 0 {
		t.Errorf("by run = %v", got)
	}
	rec := e.api.do(t, "viewer", http.MethodGet, base+"?state=all&limit=2", "")
	page := decode[struct {
		Proposals  []summaryJSON
		NextCursor *string `json:"next_cursor"`
	}](t, rec)
	if len(page.Proposals) != 2 || page.NextCursor == nil {
		t.Fatalf("first page = %s", rec.Body)
	}
	if got := list("?state=all&limit=2&cursor=" + *page.NextCursor); strings.Join(got, ",") != "first" {
		t.Errorf("second page = %v", got)
	}
	for query, message := range map[string]string{
		"?state=closed": "state must be open, merged, discarded or all",
		"?run_id=x":     "run_id must be a UUID",
		"?cursor=%21":   "invalid cursor",
		"?limit=1000":   "",
	} {
		wantError(t, e.api.do(t, "viewer", http.MethodGet, base+query, ""), 400, "invalid_request", message)
	}
}

func TestAHiddenOrUnknownProposalAnswersNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "x", "a=uno", "b=two")
	secret := foldertest.Restricted(t, e.db, "Secret", "sre")
	foldertest.Move(t, e.db, e.board, secret)
	for _, id := range []string{ref.ID, "0190a5c0-0000-7000-8000-00000000abcd"} {
		wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/proposals/"+id, ""), 404, "not_found", "proposal not found")
		wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/"+id+"/merge", `{"revision":1}`), 404, "not_found", "proposal not found")
		wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/"+id+"/discard", ""), 404, "not_found", "proposal not found")
		wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/"+id+"/discard", `{"reason":"`+strings.Repeat("a", 501)+`"}`), 404, "not_found", "proposal not found")
	}
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/dashboards/"+e.board.String()+"/proposals", ""), 404, "not_found", "dashboard not found")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/proposals/nope", ""), 400, "invalid_request", "id must be a UUID")
	wantError(t, e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/nope/discard", ""), 400, "invalid_request", "id must be a UUID")
	if _, _, err := e.svc.Access(t.Context(), e.editor, mustUUID(t, ref.ID)); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("access = %v", err)
	}
	if _, err := e.svc.PreviewDashboard(t.Context(), e.editor, mustUUID(t, ref.ID)); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("preview = %v", err)
	}
	dash, abilities, err := e.svc.Access(t.Context(), e.admin, mustUUID(t, ref.ID))
	if err != nil || dash != e.board || !abilities.Edit {
		t.Errorf("admin access = %v %+v %v", dash, abilities, err)
	}
	preview, err := e.svc.PreviewDashboard(t.Context(), e.admin, mustUUID(t, ref.ID))
	if err != nil || *preview.Panels[0].Content != "uno" {
		t.Errorf("preview = %+v %v", preview, err)
	}
}

func TestProposeChecksAccessAndTheBaseVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	next, err := spec.Parse(board("Checkout", "a=one"))
	if err != nil {
		t.Fatal(err)
	}
	in := dashboards.ProposeInput{DashboardID: e.board, BaseVersion: 1, Spec: next, Summary: "Drop b", Awaits: dashboards.AwaitsRequester}
	if _, err := e.svc.Propose(ctxAs(t, e.viewer), e.viewer, in); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("viewer = %v", err)
	}
	bad := in
	bad.BaseVersion = 7
	var invalid *dashboards.InvalidInputError
	if _, err := e.svc.Propose(ctxAs(t, e.editor), e.editor, bad); !errors.As(err, &invalid) || invalid.Message != "parent_version is not a version of this dashboard" {
		t.Errorf("bad base = %v", err)
	}
	unknown := in
	unknown.DashboardID = mustUUID(t, "0190a5c0-0000-7000-8000-00000000abcd")
	if _, err := e.svc.Propose(ctxAs(t, e.editor), e.editor, unknown); !errors.Is(err, dashboards.ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
	ref, err := e.svc.Propose(ctxAs(t, e.editor), e.editor, in)
	if err != nil || ref.Awaits != dashboards.AwaitsRequester {
		t.Fatalf("propose = %+v %v", ref, err)
	}
	e.db.Exec(t, `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'dashboard', $1, 'shared')`, e.board)
	e.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, refs, dashboard_id, dashboard_version)
		SELECT c.workspace_id, c.id, 'user', $2::uuid, 'ed', 'keep b', jsonb_build_object('anchor', jsonb_build_object('panel_id', 'b')), c.dashboard_id, 1 FROM conversations c WHERE c.dashboard_id = $1::uuid`, e.board, e.editor.ID)
	p := e.get(t, "editor", ref.ID)
	if p.WaitingFor == nil || p.WaitingFor.Kind != "requester" || p.WaitingFor.User == nil || p.WaitingFor.User.ID != e.editor.ID {
		t.Errorf("waiting_for = %+v", p.WaitingFor)
	}
	if p.PanelCounts != (proposals.PanelCounts{Removed: 1}) || len(p.PanelChanges) != 1 || p.PanelChanges[0].Comments == nil || *p.PanelChanges[0].Comments != 1 {
		t.Errorf("panel changes = %+v %+v", p.PanelCounts, p.PanelChanges)
	}
	if p.Summary != "Drop b" || len(p.Changes) != 1 || p.Changes[0].Change != spec.ChangeRemoved || strings.Join(p.AllowedActions, ",") != "update,merge,discard" {
		t.Errorf("proposal = %+v", p)
	}
}

func TestAProposalWaitsForNoNamedEditorWhenNoneCanEdit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "x", "a=uno", "b=two")
	delete(e.users, "editor")
	p := e.get(t, "viewer", ref.ID)
	if p.WaitingFor == nil || p.WaitingFor.Kind != "editors" || p.WaitingFor.User != nil {
		t.Errorf("waiting_for = %+v", p.WaitingFor)
	}
}

func TestAStoreFailureAnswersInternal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, "x", "a=uno", "b=two")
	e.db.Exec(t, `ALTER TABLE proposal_revisions RENAME TO proposal_revisions_gone`)
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/proposals/"+ref.ID, ""), 500, "internal", "internal error")
	wantError(t, e.api.do(t, "editor", http.MethodGet, "/api/v1/dashboards/"+e.board.String()+"/proposals", ""), 500, "internal", "internal error")
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestALaterSaveFoldsIntoTheOpenProposalRebasedOntoItsNewerVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ref := e.propose(t, e.commenter, 1, strings.Repeat("é", 250), "a=uno", "b=two")
	if title := e.get(t, "viewer", ref.ID).Title; title != strings.Repeat("é", 200) {
		t.Errorf("title runes = %d", len([]rune(title)))
	}
	e.propose(t, e.commenter, 1, "Reword", "a=une", "b=two")
	if p := e.get(t, "viewer", ref.ID); *p.Spec.Panels[0].Content != "une" || p.Revision != 2 {
		t.Errorf("a later change to the same panel wins: %+v", p.Spec.Panels[0])
	}
	e.save(t, 1, "a=one", "b=zwei")
	e.propose(t, e.commenter, 2, "Add c", "a=one", "b=zwei", "c=drei")
	p := e.get(t, "viewer", ref.ID)
	var contents []string
	for _, panel := range p.Spec.Panels {
		contents = append(contents, panel.ID+"="+*panel.Content)
	}
	if strings.Join(contents, ",") != "a=une,b=zwei,c=drei" || p.BaseVersion != 2 || p.Revision != 3 || p.Behind {
		t.Errorf("folded = %v base %d revision %d", contents, p.BaseVersion, p.Revision)
	}
	if p.PanelCounts != (proposals.PanelCounts{Added: 1, Changed: 1}) {
		t.Errorf("counts = %+v", p.PanelCounts)
	}
	_, err := e.svc.Merge(ctxAs(t, e.editor), e.editor, mustUUID(t, ref.ID), 1, nil)
	var changed *proposals.ChangedError
	if !errors.As(err, &changed) || err.Error() != "the proposal has a newer revision 3" {
		t.Errorf("stale merge = %v", err)
	}
}

func TestAMovedPanelCountsAsMoved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	moved := []byte(strings.Replace(string(board("Checkout", "a=one", "b=two")), `"y":4`, `"y":8`, 1))
	res, err := e.dash.Save(ctxAs(t, e.commenter), e.commenter, dashboards.SaveInput{DashboardID: e.board, Parent: 1, Spec: moved, Summary: "Move b", ProposeIfNeeded: true})
	if err != nil {
		t.Fatal(err)
	}
	p := e.get(t, "viewer", res.Proposal.ID)
	if p.PanelCounts != (proposals.PanelCounts{Moved: 1}) || len(p.PanelChanges) != 1 || p.PanelChanges[0].ID != "b" {
		t.Errorf("moved = %+v %+v", p.PanelCounts, p.PanelChanges)
	}
}

func TestADraftProposedTwiceKeepsOneProposalOfItsRunAndIsListedByRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := e.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, state, committed_kind, requested_by_kind, requested_by_id, requested_by_name, origin) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'revise', 'apply', '{"prompt": "reword a"}', 1, 'succeeded', 'draft', 'user', $2, 'cy', 'user') RETURNING id`, e.board, e.commenter.ID)
	propose := func(content string) dashboards.ProposalRef {
		t.Helper()
		next, err := spec.Parse(board("Checkout", "a="+content, "b=two"))
		if err != nil {
			t.Fatal(err)
		}
		ref, err := e.svc.Propose(ctxAs(t, e.commenter), e.commenter, dashboards.ProposeInput{DashboardID: e.board, BaseVersion: 1, Spec: next, Summary: "Reword a", RequestID: run})
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	first, second := propose("uno"), propose("une")
	if !first.Opened || second.ID != first.ID || second.Revision != 2 {
		t.Errorf("refs = %+v %+v", first, second)
	}
	if n := e.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND result_kind = 'proposal'`, run); n != 1 {
		t.Errorf("a proposed draft's run does not read as a proposal")
	}
	mine := e.propose(t, e.commenter, 1, "By hand", "a=one", "b=dos")
	if mine.ID == first.ID {
		t.Error("a user's own save folded into their run's proposal")
	}
	rec := e.api.do(t, "viewer", http.MethodGet, "/api/v1/dashboards/"+e.board.String()+"/proposals?run_id="+run.String(), "")
	got := decode[struct{ Proposals []summaryJSON }](t, rec).Proposals
	if len(got) != 1 || got[0].ID != first.ID || got[0].Actor.Label == "" {
		t.Errorf("by run = %s", rec.Body)
	}
}
