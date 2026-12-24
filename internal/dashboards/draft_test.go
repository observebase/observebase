package dashboards

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/health/repairprompt"
)

type draftEnvelope struct {
	Version struct {
		Number int `json:"version"`
	} `json:"version"`
	Draft *struct {
		RunID         string   `json:"run_id"`
		Saves         int      `json:"saves"`
		BaseVersion   int      `json:"base_version"`
		Summary       string   `json:"summary"`
		PanelsChanged []string `json:"panels_changed"`
		CanSave       *string  `json:"can_save"`
	} `json:"draft"`
}

func (e *env) followUp(by auth.Principal, dashboard pgtype.UUID, base int) (pgtype.UUID, pgtype.UUID) {
	e.t.Helper()
	run := e.run(by, dashboard, base)
	from, err := e.d.Queries().TakeDraftBuild(e.ctx(by), run)
	if err != nil {
		return run, pgtype.UUID{}
	}
	return run, from
}

func (e *env) drafted(by auth.Principal, request, dashboard pgtype.UUID, base int, raw string) {
	e.t.Helper()
	build, found, err := e.svc.Build(e.ctx(by), request)
	in := BuildSave{RequestID: request, DashboardID: dashboard, BaseVersion: base, Spec: []byte(raw)}
	if err != nil {
		e.t.Fatal(err)
	}
	if found {
		rev := build.Revision()
		in.BaseVersion, in.Expected = build.BaseVersion, &rev
	}
	e.saveBuild(by, in)
	e.keepDraft(by, request)
}

func (e *env) draftOn(as string, dashboard pgtype.UUID) draftEnvelope {
	e.t.Helper()
	return decode[draftEnvelope](e.t, e.do(as, "GET", "/"+dashboard.String(), ""), http.StatusOK)
}

func TestAFollowUpIsKeptAsADraftThatTheNextOneBuildsOnUntilOneSaveWritesBoth(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	eve := e.user("Eve", auth.RoleEditor)
	ctx := e.ctx(ed)
	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))

	first, from := e.followUp(ed, id, 1)
	if from.Valid {
		t.Fatalf("the first follow-up took the draft of %s", from)
	}
	e.saveBuild(ed, BuildSave{RequestID: first, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum"))})
	e.keepDraft(ed, first)
	if got := e.scalar(`SELECT r.result_kind || ' ' || (SELECT count(*) FROM proposals p WHERE p.dashboard_id = $2) || ' ' || d.latest_version FROM runs r, dashboards d WHERE r.id = $1 AND d.id = $2`, first, id); got != "draft 0 1" || len(p.got) != 0 {
		t.Errorf("a follow-up reads %s and proposed %d times, want a draft, no proposal and version 1", got, len(p.got))
	}
	seen := e.draftOn("Ed", id)
	if seen.Version.Number != 1 || seen.Draft == nil || seen.Draft.RunID != first.String() || seen.Draft.BaseVersion != 1 || !slices.Equal(seen.Draft.PanelsChanged, []string{"p3"}) || seen.Draft.CanSave == nil || *seen.Draft.CanSave != "version" {
		t.Fatalf("Ed's dashboard = %+v %+v", seen, seen.Draft)
	}
	if other := e.draftOn("Eve", id); other.Draft != nil {
		t.Errorf("Eve sees Ed's draft %+v", other.Draft)
	}

	second, from := e.followUp(ed, id, 1)
	if from != first {
		t.Fatalf("the second follow-up took the draft of %s, want %s", from, first)
	}
	carried, found, err := e.svc.Build(ctx, second)
	if err != nil || !found || !carried.Unsaved || carried.CarriedFrom != first || carried.BaseVersion != 1 || len(carried.Spec.Panels) != 3 {
		t.Fatalf("the carried draft = %+v %v %v", carried, found, err)
	}
	if got := e.scalar(`SELECT result_kind || ' ' || draft_carried_to FROM runs WHERE id = $1`, first); got != "draft "+second.String() {
		t.Errorf("the run the draft moved from reads %s", got)
	}
	if seen := e.draftOn("Ed", id); seen.Draft != nil {
		t.Errorf("a draft whose run is still working is shown: %+v", seen.Draft)
	}
	e.drafted(ed, second, id, 1, board("Shop", "up", "rate", "sum", "max"))

	theirs, from := e.followUp(eve, id, 1)
	if from.Valid {
		t.Fatalf("Eve's follow-up took Ed's draft")
	}
	e.saveBuild(eve, BuildSave{RequestID: theirs, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "eve"))})
	e.keepDraft(eve, theirs)
	if mine, hers := e.draftOn("Ed", id), e.draftOn("Eve", id); mine.Draft == nil || mine.Draft.RunID != second.String() || hers.Draft == nil || hers.Draft.RunID != theirs.String() {
		t.Fatalf("Ed's draft %+v and Eve's %+v", mine.Draft, hers.Draft)
	}

	if _, err := e.svc.SaveDraft(e.ctx(eve), eve, second); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("Eve saving Ed's draft = %v", err)
	}
	saved, err := e.svc.SaveDraft(ctx, ed, second)
	if err != nil || saved.Replayed || saved.Version.Number != 2 || len(saved.Version.Spec.Panels) != 4 {
		t.Fatalf("the saved draft = %+v %v", saved.Version.VersionMeta, err)
	}
	if got := e.scalar(`SELECT result_kind || ' ' || result_version || ' ' || (build_saved_at IS NULL) FROM runs WHERE id = $1`, second); got != "version 2 true" {
		t.Errorf("the saved run reads %s", got)
	}
	if again, err := e.svc.SaveDraft(ctx, ed, second); err != nil || !again.Replayed || again.Version.Number != 2 {
		t.Errorf("saving twice = %+v %v", again, err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM proposals WHERE dashboard_id = $1`, id); n != "0" || len(p.got) != 0 {
		t.Errorf("%s proposals after two follow-ups and a save", n)
	}
	if seen := e.draftOn("Ed", id); seen.Draft != nil || seen.Version.Number != 2 {
		t.Errorf("Ed's dashboard after the save = %+v", seen)
	}
	if hers := e.draftOn("Eve", id); hers.Draft == nil || hers.Draft.BaseVersion != 1 {
		t.Errorf("Eve's draft after Ed saved = %+v", hers.Draft)
	}
}

func TestSavingADraftMergesOntoANewerVersionOrAnswersAConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))

	clean := e.run(ed, id, 1)
	e.drafted(ed, clean, id, 1, board("Shop", "up", "rate", "sum"))
	if _, err := e.svc.Save(ctx, ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(strings.Replace(board("Shop", "up", "rate"), "Panel 1", "Uptime", 1)), Summary: "rename"}); err != nil {
		t.Fatal(err)
	}
	merged, err := e.svc.SaveDraft(ctx, ed, clean)
	if err != nil || merged.Version.Number != 3 || len(merged.Version.Spec.Panels) != 3 || merged.Version.Spec.Panels[0].Title != "Uptime" {
		t.Fatalf("a draft saved onto a newer version = %+v %v", merged.Version.VersionMeta, err)
	}

	conflicting := e.run(ed, id, 3)
	e.drafted(ed, conflicting, id, 3, board("Shop", "up", "mine", "sum"))
	if _, err := e.svc.Save(ctx, ed, SaveInput{DashboardID: id, Parent: 3, Spec: []byte(board("Shop", "up", "theirs", "sum")), Summary: "theirs"}); err != nil {
		t.Fatal(err)
	}
	var conflict *ConflictError
	if _, err := e.svc.SaveDraft(ctx, ed, conflicting); !errors.As(err, &conflict) || conflict.Latest != 4 || len(conflict.Conflicts) == 0 {
		t.Fatalf("a conflicting draft save = %v", err)
	}
	if build, found, err := e.svc.Build(ctx, conflicting); err != nil || !found || !build.Unsaved {
		t.Errorf("the draft after a conflict = %v %v", found, err)
	}
	if err := e.svc.DiscardDraft(ctx, ed, conflicting); err != nil {
		t.Fatal(err)
	}
	if _, found, err := e.svc.Build(ctx, conflicting); err != nil || found {
		t.Errorf("a discarded draft = %v %v", found, err)
	}
	if got := e.scalar(`SELECT result_kind || ' ' || (result_version IS NULL) FROM runs WHERE id = $1`, conflicting); got != "draft true" {
		t.Errorf("a discarded draft's run reads %s", got)
	}
	if err := e.svc.DiscardDraft(ctx, ed, conflicting); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("discarding twice = %v", err)
	}
}

func TestAProposeOnlyRequesterSavesTheirDraftAsOneProposal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	cora := e.user("Cora", auth.RoleCommenter)
	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	id, _ := e.create(ada, e.general, board("Shop", "up", "rate"))

	run := e.run(cora, id, 1)
	e.drafted(cora, run, id, 1, board("Shop", "up", "rate", "sum"))
	if len(p.got) != 0 {
		t.Fatalf("a follow-up proposed %+v", p.got)
	}
	if seen := e.draftOn("Cora", id); seen.Draft == nil || seen.Draft.CanSave == nil || *seen.Draft.CanSave != "proposal" {
		t.Fatalf("Cora's draft = %+v", seen.Draft)
	}
	if _, err := e.svc.SaveDraft(e.ctx(ada), ada, run); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("an Admin saving Cora's draft = %v", err)
	}
	if _, err := e.svc.ViewBuild(e.ctx(ada), ada, run); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("an Admin reading Cora's draft = %v", err)
	}
	root := e.user("Root", auth.RoleAdmin)
	root.Role = auth.RoleSuperuser
	if build, err := e.svc.ViewBuild(e.ctx(root), root, run); err != nil || !build.Unsaved {
		t.Errorf("a Superuser reading Cora's draft = %v", err)
	}
	if _, err := e.svc.SaveDraft(e.ctx(root), root, run); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("a Superuser saving Cora's draft = %v", err)
	}

	saved, err := e.svc.SaveDraft(e.ctx(cora), cora, run)
	if err != nil || saved.Proposal == nil || saved.Version.Number != 0 || len(p.got) != 1 {
		t.Fatalf("Cora's save = %+v %v", saved, err)
	}
	in := p.got[0]
	if in.Awaits != AwaitsEditors || !in.Checked || !in.Partial || in.BaseVersion != 1 || in.RequestID != run || in.QueryCheck != (QueryCheck{Checked: 1, WithData: 1}) {
		t.Errorf("the proposal = %+v", in)
	}
	if got := e.scalar(`SELECT result_kind || ' ' || d.latest_version FROM runs r, dashboards d WHERE r.id = $1 AND d.id = $2`, run, id); got != "proposal 1" {
		t.Errorf("after the proposal the run and dashboard read %s", got)
	}
	if again, err := e.svc.SaveDraft(e.ctx(cora), cora, run); err != nil || !again.Replayed || again.Proposal == nil || again.Proposal.ID != saved.Proposal.ID || len(p.got) != 1 {
		t.Errorf("saving twice = %+v %v", again, err)
	}
	if seen := e.draftOn("Cora", id); seen.Draft != nil {
		t.Errorf("a proposed draft is still shown: %+v", seen.Draft)
	}
}

func TestADraftIsMovedOnlyFromAFinishedRunOfTheSameRequester(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	first := e.run(ed, id, 1)
	e.saveBuild(ed, BuildSave{RequestID: first, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum"))})
	if _, err := e.svc.CommitBuild(ctx, ed, first, 1); err != nil {
		t.Fatal(err)
	}
	queued := uid(t, e.scalar(`INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, '{"prompt": "and more"}', 1, 'queued', 'user', 'user', $2, $3) RETURNING id::text`, id, ed.ID, ed.Name))
	if _, err := e.d.Queries().TakeDraftBuild(ctx, queued); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("taking the draft of a run still running = %v", err)
	}
	e.finish(first, "succeeded")
	held := e.run(ed, id, 1)
	e.saveBuild(ed, BuildSave{RequestID: held, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up"))})
	if _, err := e.d.Queries().TakeDraftBuild(ctx, held); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a run that already holds a build took a draft: %v", err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM run_drafts WHERE run_id = $1`, first); got != "1" {
		t.Errorf("the draft left its run: %s", got)
	}
	e.finish(held, "failed")
	if from, err := e.d.Queries().TakeDraftBuild(ctx, queued); err != nil || from != first {
		t.Errorf("taking the draft once its run finished = %s %v", from, err)
	}
	e.finish(queued, "canceled")
	retry := uid(t, e.scalar(`INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, origin, requested_by_kind, requested_by_id, requested_by_name, rerun_of)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, '{"prompt": "and more", "retry": true}', 1, 'queued', 'user', 'user', $2, $3, $4) RETURNING id::text`, id, ed.ID, ed.Name, queued))
	if from, err := e.d.Queries().TakeDraftBuild(ctx, retry); err != nil || from != queued {
		t.Errorf("a retry of the canceled follow-up took %s %v, want the draft it held", from, err)
	}
}

func TestOnlyAUsersOwnReviseIsKeptAsADraftAndEveryOtherReviseIsProposedAsBefore(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: ed.ID, Name: "ci", Role: auth.RoleEditor}
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	runOf := func(kind, prompt string) pgtype.UUID {
		t.Helper()
		return uid(t, e.scalar(`INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, claim_epoch, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, jsonb_build_object('prompt', $2::text), 1, 'running', 1, 'user', $3, $4, 'x') RETURNING id::text`, id, prompt, kind, ed.ID))
	}
	commit := func(ctx context.Context, by auth.Principal, run pgtype.UUID) Commit {
		t.Helper()
		e.saveBuild(by, BuildSave{RequestID: run, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum"))})
		got, err := e.svc.CommitBuild(ctx, by, run, 1)
		if err != nil {
			t.Fatalf("commit: %v", err)
		}
		e.finish(run, "succeeded")
		return got
	}
	proposed := func(name string, got Commit, run pgtype.UUID, awaits Awaits) {
		t.Helper()
		last := p.got[len(p.got)-1]
		if got.Draft != nil || got.Proposal == nil || last.Awaits != awaits || last.RequestID != run {
			t.Errorf("%s = draft %v proposal %v awaits %v, want a proposal awaiting %v", name, got.Draft, got.Proposal, last.Awaits, awaits)
		}
		if n := e.scalar(`SELECT (count(*) FILTER (WHERE kind = 'build'))::text || ' ' || (SELECT committed_kind FROM runs WHERE id = $1) FROM run_drafts WHERE run_id = $1`, run); n != "0 proposal" {
			t.Errorf("%s leaves %s, want no build and a proposal marker", name, n)
		}
	}

	byKey := runOf(string(auth.KindServiceAccount), "change it")
	proposed("a service account's revise", commit(e.ctx(key), key, byKey), byKey, AwaitsRequester)
	if again, err := e.svc.CommitBuild(e.ctx(key), key, byKey, 1); err != nil || again.Proposal == nil || again.Draft != nil {
		t.Errorf("a repeated proposal commit = %+v %v", again, err)
	}

	inProposeMode := runOf(string(auth.KindUser), "change it")
	proposed("a revise under a propose-mode grant", commit(grantmode.With(e.ctx(ed), grantmode.Propose), ed, inProposeMode), inProposeMode, AwaitsEditors)

	repair := runOf(string(auth.KindUser), repairprompt.Prefix+"\n- panel up fails")
	proposed("a repair the user pressed", commit(e.ctx(ed), ed, repair), repair, AwaitsRequester)
	unverified := runOf(string(auth.KindUser), repairprompt.Unverified)
	proposed("a repair of unverified panels", commit(e.ctx(ed), ed, unverified), unverified, AwaitsRequester)

	own := runOf(string(auth.KindUser), "change it")
	if got := commit(e.ctx(ed), ed, own); got.Draft == nil || got.Proposal != nil {
		t.Errorf("a user's own revise = draft %v proposal %v, want a draft", got.Draft, got.Proposal)
	}
	if len(p.got) != 4 {
		t.Errorf("proposals opened = %d, want 4", len(p.got))
	}
}

func TestAContinuedFollowUpThatEndsBesideTheRequestersDraftIsProposedAndTheDraftStays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))

	stopped := e.run(ed, id, 1)
	e.saveBuild(ed, BuildSave{RequestID: stopped, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "half"))})
	e.finish(stopped, "failed")
	asked, from := e.followUp(ed, id, 1)
	if from.Valid {
		t.Fatalf("the next follow-up took the stopped build of %s", from)
	}
	e.saveBuild(ed, BuildSave{RequestID: asked, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum"))})
	e.keepDraft(ed, asked)

	continued := e.run(ed, id, 1)
	if n, err := e.d.Queries().MoveAgentRequestBuild(ctx, dbsqlc.MoveAgentRequestBuildParams{FromStates: []string{"failed", "canceled"}, FromID: stopped, ToID: continued}); err != nil || n != 1 {
		t.Fatalf("continuing the stopped build moved %d, %v", n, err)
	}
	if _, err := e.d.Queries().TakeDraftBuild(ctx, continued); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a run that holds a build took a draft: %v", err)
	}
	got, err := e.svc.CommitBuild(ctx, ed, continued, 1)
	if err != nil || got.Draft != nil || got.Proposal == nil || len(p.got) != 1 {
		t.Fatalf("the continuation's commit = draft %v proposal %v %v", got.Draft, got.Proposal, err)
	}
	e.finish(continued, "succeeded")
	if n := e.scalar(`SELECT count(*)::text FROM run_drafts WHERE dashboard_id = $1 AND kind = 'build' AND (body ->> 'unsaved')::boolean`, id); n != "1" {
		t.Errorf("Ed holds %s drafts on the dashboard", n)
	}
	if seen := e.draftOn("Ed", id); seen.Draft == nil || seen.Draft.RunID != asked.String() {
		t.Errorf("Ed's draft = %+v, want the one %s kept", seen.Draft, asked)
	}
}
