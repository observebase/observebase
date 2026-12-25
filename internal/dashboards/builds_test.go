package dashboards

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/pkg/spec"
)

func (e *env) run(by auth.Principal, dashboard pgtype.UUID, base int) pgtype.UUID {
	e.t.Helper()
	if !dashboard.Valid {
		return uid(e.t, e.scalar(`INSERT INTO runs (workspace_id, kind, intent, input, state, claim_epoch, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'build', 'ask', '{"prompt": "build it", "origin": "web"}', 'running', 1, 'user', 'user', $1, $2) RETURNING id::text`, by.ID, by.Name))
	}
	return uid(e.t, e.scalar(`INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, claim_epoch, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, '{"prompt": "change it"}', $2::int, 'running', 1, 'user', 'user', $3, $4) RETURNING id::text`, dashboard, base, by.ID, by.Name))
}

func (e *env) saveBuild(by auth.Principal, in BuildSave) Build {
	e.t.Helper()
	if in.ClaimEpoch == 0 {
		in.ClaimEpoch = 1
	}
	b, err := e.svc.SaveBuild(e.ctx(by), by, in)
	if err != nil {
		e.t.Fatalf("save build: %v", err)
	}
	return b
}

func planned(n int) *int { return &n }

func (e *env) keepDraft(by auth.Principal, request pgtype.UUID) Commit {
	e.t.Helper()
	commit, err := e.svc.CommitBuild(e.ctx(by), by, request, 1)
	if err != nil || commit.Draft == nil || commit.Version.Number != 0 {
		e.t.Fatalf("a revision build kept as a draft = %+v %v", commit, err)
	}
	e.finish(request, "succeeded")
	return commit
}

func (e *env) finish(request pgtype.UUID, state string) {
	e.d.Exec(e.t, `UPDATE runs SET state = $2, failure_code = CASE WHEN $2 = 'failed' THEN 'timeout' END WHERE id = $1`, request, state)
}

func panelByID(d *spec.Dashboard, id string) spec.Panel {
	for _, p := range d.Panels {
		if p.ID == id {
			return p
		}
	}
	return spec.Panel{}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOnlyTheRequesterAndASuperuserReadABuild(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pat := e.user("Pat", auth.RoleEditor)
	ada := e.user("Ada", auth.RoleAdmin)
	root := e.user("Root", auth.RoleAdmin)
	root.Role = auth.RoleSuperuser
	ed := e.user("Ed", auth.RoleEditor)
	reads := func(who auth.Principal, request pgtype.UUID) error {
		_, err := e.svc.ViewBuild(e.ctx(who), who, request)
		return err
	}

	personal, _ := e.create(pat, pgtype.UUID{}, board("Mine", "up"))
	inPersonal := e.run(pat, personal, 1)
	e.saveBuild(pat, BuildSave{RequestID: inPersonal, DashboardID: personal, BaseVersion: 1, Spec: []byte(board("Mine", "up", "rate"))})
	shared, _ := e.create(pat, e.general, board("Shared", "up"))
	inShared := e.run(pat, shared, 1)
	e.saveBuild(pat, BuildSave{RequestID: inShared, DashboardID: shared, BaseVersion: 1, Spec: []byte(board("Shared", "up", "rate"))})
	fresh := e.run(pat, pgtype.UUID{}, 0)
	e.saveBuild(pat, BuildSave{RequestID: fresh, FolderID: e.general, Spec: []byte(board("New", "up"))})

	for _, c := range []struct {
		name    string
		who     auth.Principal
		request pgtype.UUID
		reads   bool
	}{
		{"the requester reads their build in their personal folder", pat, inPersonal, true},
		{"an Admin does not read a build in someone's personal folder", ada, inPersonal, false},
		{"another editor does not read it", ed, inPersonal, false},
		{"a Superuser reads a build in someone's personal folder", root, inPersonal, true},
		{"an Admin does not read someone else's revision of a dashboard they can view", ada, inShared, false},
		{"a Superuser reads a revision of a dashboard", root, inShared, true},
		{"another editor reads no one else's build", ed, inShared, false},
		{"an Admin does not read someone else's new dashboard's build", ada, fresh, false},
		{"a Superuser reads a new dashboard's build", root, fresh, true},
		{"another editor does not read a new dashboard's build", ed, fresh, false},
	} {
		err := reads(c.who, c.request)
		if c.reads && err != nil || !c.reads && (!errors.Is(err, ErrBuildNotFound) || errors.Is(err, ErrNoBuild)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, _, err := e.svc.Move(e.ctx(ada), ada, shared, foldertest.AdminsOnly(t, e.d, "Audit")); err != nil {
		t.Fatal(err)
	}
	if err := reads(pat, inShared); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("the requester reads a revision of a dashboard they can no longer view: %v", err)
	}
	if err := reads(root, inShared); err != nil {
		t.Errorf("a Superuser reads the build: %v", err)
	}
	if err := reads(ada, uid(t, "0190a0b0-0000-7000-8000-000000000009")); !errors.Is(err, ErrNoBuild) {
		t.Errorf("an unknown request = %v", err)
	}
	b, err := e.svc.ViewBuild(e.ctx(pat), pat, fresh)
	if err != nil || b.Spec.Title != "New" || b.origin.Kind != "web" || b.Progress() != (BuildProgress{Panels: 1}) {
		t.Errorf("view = %+v %v", b, err)
	}
}

func TestANewDashboardsBuildIsFencedThenCommittedAsItsFirstVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	request := e.run(ed, pgtype.UUID{}, 0)
	first := e.saveBuild(ed, BuildSave{RequestID: request, FolderID: e.general, Spec: []byte(board("Build", "up")), PlannedPanels: planned(3)})
	if first.Saves != 1 || first.Summary != defaultCreateSummary || first.FolderID != e.general || first.Progress().Pending() != 2 {
		t.Errorf("first save = %+v", first)
	}
	full := strings.Replace(board("Build", "up", "rate"), `]}`, `]},{"id":"p3","type":"timeseries","title":"Traffic","gridPos":{"x":0,"y":4,"w":24,"h":8},"datasource":"prom","queries":[{"query":"a"},{"query":"b"}]}`, 1)
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: request, ClaimEpoch: 1, FolderID: e.general, Spec: []byte(full), Expected: &BuildRevision{}}); !errors.Is(err, ErrBuildChanged) {
		t.Errorf("a save derived from no build = %v", err)
	}
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: request, ClaimEpoch: 2, FolderID: e.general, Spec: []byte(full)}); !errors.Is(err, ErrBuildLost) {
		t.Errorf("a save from an older claim = %v", err)
	}
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: request, ClaimEpoch: 1, FolderID: e.general, Spec: []byte(full), PlannedPanels: planned(0)}); !errors.As(err, new(*InvalidSpecError)) {
		t.Errorf("planned_panels 0 = %v", err)
	}
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: request, ClaimEpoch: 1, FolderID: e.general, Spec: []byte(board("Build", "up", "fail"))}); !errors.As(err, new(*InvalidSpecError)) {
		t.Errorf("a failing panel = %v", err)
	}
	e.up.take()
	rev := first.Revision()
	second := e.saveBuild(ed, BuildSave{RequestID: request, FolderID: e.general, Spec: []byte(full), Expected: &rev})
	if ran := e.up.take(); second.Saves != 2 || second.PlannedPanels != 3 || !reflect.DeepEqual(ran, []string{"a", "b", "rate"}) {
		t.Errorf("second save = %+v ran %v", second, ran)
	}

	e.d.Exec(t, `INSERT INTO proposals (workspace_id, subject_kind, title, author_kind, author_id, author_name, run_id)
		SELECT workspace_id, 'knowledge', 'Lesson', 'user', $2::uuid, 'ed', id FROM runs WHERE id = $1`, request, ed.ID)
	commit, err := e.svc.CommitBuild(ctx, ed, request, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ran := e.up.take(); len(ran) != 0 || commit.Replayed || commit.Version.Number != 1 || commit.Version.Summary != `Built the dashboard with 3 panels: "Panel 1", "Traffic" and "Panel 2".` {
		t.Errorf("commit = %+v ran %v", commit.Version.VersionMeta, ran)
	}
	closed := commit.Version.Spec
	if p1, p2, p3 := panelByID(closed, "p1"), panelByID(closed, "p2"), panelByID(closed, "p3"); p1.GridPos.W != 12 || p2.GridPos != (spec.GridPos{X: 12, Y: 0, W: 12, H: 4}) || p3.Display == nil || p3.Display.Legend != "right" {
		t.Errorf("closed lines = %+v %+v %+v", p1.GridPos, p2.GridPos, p3.Display)
	}
	if got := e.scalar(`SELECT committed_kind || ' ' || committed_version FROM runs WHERE id = $1`, request); got != "version 1" {
		t.Errorf("marker = %s", got)
	}
	again, err := e.svc.CommitBuild(ctx, ed, request, 1)
	if err != nil || !again.Replayed || again.Dashboard.ID != commit.Dashboard.ID {
		t.Errorf("a repeated commit = %+v %v", again, err)
	}
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: request, ClaimEpoch: 1, FolderID: e.general, Spec: []byte(full)}); !errors.Is(err, ErrBuildLost) {
		t.Errorf("a save after the commit = %v", err)
	}
	if _, err := e.svc.CommitBuild(ctx, ed, e.run(ed, pgtype.UUID{}, 0), 1); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("committing a run with no build = %v", err)
	}
	if _, err := e.svc.SaveBuild(ctx, ed, BuildSave{RequestID: e.run(ed, pgtype.UUID{}, 0), ClaimEpoch: 1, FolderID: foldertest.AdminsOnly(t, e.d, "Audit"), Spec: []byte(full)}); err == nil {
		t.Error("an editor builds in an admins-only folder")
	}
}

func TestARevisionBuildRebasesIsKeptAsADraftSavedOrIsKeptAfterAStop(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	e.user("Vic", auth.RoleViewer)
	ctx := e.ctx(ed)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	request := e.run(ed, id, 1)
	e.saveBuild(ed, BuildSave{RequestID: request, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum")), PlannedPanels: planned(3)})
	if _, err := e.svc.Save(ctx, ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(strings.Replace(board("Shop", "up", "rate"), "Panel 1", "Uptime", 1)), Summary: "rename"}); err != nil {
		t.Fatal(err)
	}
	onto, rebased, err := e.svc.RebaseBuildOutsideTransactions(ctx, ed, request, 1)
	if err != nil || !rebased || onto != 2 {
		t.Fatalf("rebase = %d %v %v", onto, rebased, err)
	}
	if onto, rebased, err := e.svc.RebaseBuildOutsideTransactions(ctx, ed, request, 1); err != nil || !rebased || onto != 2 {
		t.Errorf("a rebase onto the latest = %d %v %v", onto, rebased, err)
	}
	if kept := e.keepDraft(ed, request); kept.Draft.BaseVersion != 2 {
		t.Errorf("the draft = %+v", kept.Draft)
	}
	if got := e.scalar(`SELECT result_kind || ' ' || (SELECT count(*) FROM proposals p WHERE p.run_id = r.id) FROM runs r WHERE id = $1`, request); got != "draft 0" {
		t.Errorf("a kept draft reads %s, want a draft and no proposal", got)
	}
	saved, err := e.svc.SaveDraft(ctx, ed, request)
	if err != nil || saved.Version.Number != 3 || saved.Version.Summary != `Added "Panel 3".` || saved.Version.Spec.Panels[0].Title != "Uptime" {
		t.Errorf("the saved draft = %+v %v", saved.Version.VersionMeta, err)
	}

	conflicting := e.run(ed, id, 3)
	e.saveBuild(ed, BuildSave{RequestID: conflicting, DashboardID: id, BaseVersion: 3, Spec: []byte(board("Shop", "up", "mine", "sum"))})
	if _, err := e.svc.Save(ctx, ed, SaveInput{DashboardID: id, Parent: 3, Spec: []byte(board("Shop", "up", "theirs", "sum")), Summary: "theirs"}); err != nil {
		t.Fatal(err)
	}
	if onto, rebased, err := e.svc.RebaseBuildOutsideTransactions(ctx, ed, conflicting, 1); err != nil || rebased || onto != 0 {
		t.Errorf("a conflicting rebase = %d %v %v", onto, rebased, err)
	}
	if err := e.svc.DiscardBuild(ctx, conflicting, 1); err != nil {
		t.Fatal(err)
	}
	if _, found, err := e.svc.Build(ctx, conflicting); found || err != nil {
		t.Errorf("a discarded build = %v %v", found, err)
	}
	if onto, rebased, err := e.svc.RebaseBuildOutsideTransactions(ctx, ed, conflicting, 1); err != nil || rebased || onto != 0 {
		t.Errorf("rebasing no build = %d %v %v", onto, rebased, err)
	}

	e.finish(conflicting, "succeeded")
	p := &proposals{e: e}
	e.svc.SetProposer(p.propose)
	drafted := e.run(ed, id, 4)
	e.saveBuild(ed, BuildSave{RequestID: drafted, DashboardID: id, BaseVersion: 4, Spec: []byte(board("Shop", "up", "theirs", "sum", "max"))})
	viaDraft, err := e.svc.CommitBuild(ctx, ed, drafted, 1)
	if err != nil || viaDraft.Draft == nil || len(p.got) != 0 {
		t.Fatalf("a revision kept as a draft = %+v %v %+v", viaDraft, err, p.got)
	}
	again, err := e.svc.CommitBuild(ctx, ed, drafted, 1)
	if err != nil || again.Draft == nil || !again.Replayed || len(p.got) != 0 {
		t.Errorf("a repeated draft commit = %+v %v", again, err)
	}
	if got := e.scalar(`SELECT committed_kind FROM runs WHERE id = $1`, drafted); got != "draft" {
		t.Errorf("marker = %s", got)
	}
	e.finish(drafted, "succeeded")
	if err := e.svc.DiscardDraft(ctx, ed, drafted); err != nil {
		t.Fatal(err)
	}

	e.svc.SetProposer(nil)
	stopped := e.run(ed, id, 4)
	e.saveBuild(ed, BuildSave{RequestID: stopped, DashboardID: id, BaseVersion: 4, Spec: []byte(board("Shop", "up", "theirs", "sum", "stop")), PlannedPanels: planned(6)})
	if _, _, _, err := e.svc.SaveStoppedBuild(ctx, ed, stopped); !errors.Is(err, ErrBuildNotSavable) {
		t.Errorf("keeping a running build = %v", err)
	}
	e.finish(stopped, "failed")
	dash, ver, replayed, err := e.svc.SaveStoppedBuild(ctx, ed, stopped)
	if err != nil || replayed || ver.Number != 5 || ver.Summary != "Saved what the agent built before it stopped: 4 of 6 panels" || dash.Title != "Shop" {
		t.Fatalf("kept = %+v %v %v", ver.VersionMeta, replayed, err)
	}
	if _, ver, replayed, err := e.svc.SaveStoppedBuild(ctx, ed, stopped); err != nil || !replayed || ver.Number != 5 {
		t.Errorf("keeping twice = %v %v", replayed, err)
	}
	none := e.run(ed, id, 5)
	if _, _, _, err := e.svc.SaveStoppedBuild(ctx, ed, none); !errors.Is(err, ErrBuildNotFound) {
		t.Errorf("keeping no build = %v", err)
	}
	e.finish(none, "failed")
	empty := e.run(ed, id, 5)
	e.finish(empty, "failed")
	e.d.Exec(t, `INSERT INTO run_drafts (workspace_id, run_id, kind, dashboard_id, base_version, body) VALUES ('00000000-0000-0000-0000-000000000001', $1::uuid, 'build', $2::uuid, 5, '{"spec":{"specVersion":"0","title":"Shop","time":{"from":"now-1h","to":"now"}},"summary":"x","saves":1}')`, empty, id)
	if _, _, _, err := e.svc.SaveStoppedBuild(ctx, ed, empty); !errors.Is(err, ErrBuildEmpty) {
		t.Errorf("keeping an empty build = %v", err)
	}

	restore := e.run(ed, id, 5)
	v2, err := e.svc.VersionSpec(ctx, id, 2)
	if err != nil {
		t.Fatal(err)
	}
	e.saveBuild(ed, BuildSave{RequestID: restore, DashboardID: id, BaseVersion: 5, Spec: mustJSON(t, v2)})
	e.keepDraft(ed, restore)
	back, err := e.svc.SaveDraft(ctx, ed, restore)
	if err != nil || back.Version.RestoredFrom == nil || *back.Version.RestoredFrom != 2 || !strings.HasPrefix(back.Version.Summary, "Restored version 2 (removed ") {
		t.Errorf("a build that returns to an earlier version = %+v %v", back.Version.VersionMeta, err)
	}

	taller := *back.Version.Spec
	taller.Panels = slices.Clone(taller.Panels)
	taller.Panels[0].GridPos.H = 8
	resized := e.run(ed, id, 6)
	e.saveBuild(ed, BuildSave{RequestID: resized, DashboardID: id, BaseVersion: 6, Spec: mustJSON(t, &taller)})
	e.keepDraft(ed, resized)
	frozen, err := e.svc.SaveDraft(ctx, ed, resized)
	if err != nil || frozen.Version.Spec.Panels[0].Responsive == nil || *frozen.Version.Spec.Panels[0].Responsive || frozen.Version.Summary != `Moved "Uptime".` {
		t.Errorf("a resized panel stops being responsive: %+v %v", frozen.Version.VersionMeta, err)
	}
	late := e.run(ed, id, 7)
	e.saveBuild(ed, BuildSave{RequestID: late, DashboardID: id, BaseVersion: 7, Spec: []byte(board("Late", "up"))})
	if _, err := e.svc.Save(ctx, ed, SaveInput{DashboardID: id, Parent: 7, Spec: []byte(board("Shop", "up")), Summary: "meanwhile"}); err != nil {
		t.Fatal(err)
	}
	e.finish(late, "failed")
	var conflict *ConflictError
	if _, _, _, err := e.svc.SaveStoppedBuild(ctx, ed, late); !errors.As(err, &conflict) || conflict.Latest != 8 {
		t.Errorf("a stopped build behind a newer version = %v", err)
	}
	if _, err := e.svc.SaveBuild(e.ctx(e.users["Vic"]), e.users["Vic"], BuildSave{RequestID: e.run(e.users["Vic"], id, 6), ClaimEpoch: 1, DashboardID: id, BaseVersion: 6, Spec: mustJSON(t, v2)}); err == nil {
		t.Error("a viewer saved a build")
	}
}

func TestARunKeepsOneDraftOutputAndASecondOneIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	request := e.run(ed, pgtype.UUID{}, 0)
	e.saveBuild(ed, BuildSave{RequestID: request, FolderID: e.general, Spec: []byte(board("Build", "up"))})

	_, err := e.d.Queries().InsertAgentRequestBuild(ctx, dbsqlc.InsertAgentRequestBuildParams{
		AgentRequestID: request, Spec: []byte(board("Other", "up")), Summary: "again", PlannedPanels: 1, Panels: 1, ClaimEpoch: 1,
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a second draft for one run = %v, want it refused", err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, request); n != "1" {
		t.Errorf("%s draft outputs, want 1", n)
	}
	if got := e.scalar(`SELECT body #>> '{spec,title}' || ' ' || (body ->> 'saves') FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, request); got != "Build 1" {
		t.Errorf("the draft output holds %q, want the first save", got)
	}
}

func TestDeletingADashboardDeletesTheDraftsOfItsRevisionBuilds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	id, _ := e.create(ed, e.general, board("Shop", "up", "rate"))
	request := e.run(ed, pgtype.UUID{}, 0)
	e.saveBuild(ed, BuildSave{RequestID: request, DashboardID: id, BaseVersion: 1, Spec: []byte(board("Shop", "up", "rate", "sum"))})
	if _, found, err := e.svc.Build(ctx, request); err != nil || !found {
		t.Fatalf("the build before the delete = %v %v", found, err)
	}

	if err := e.svc.Delete(ctx, ed, id); err != nil {
		t.Fatal(err)
	}
	if _, found, err := e.svc.Build(ctx, request); err != nil || found {
		t.Errorf("the build after the dashboard delete = %v %v, want none", found, err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM run_drafts WHERE run_id = $1 AND kind = 'build'`, request); n != "0" {
		t.Errorf("%s draft outputs stayed after the dashboard delete", n)
	}
	states, err := e.d.Queries().ListAgentRequestBuildState(ctx, []pgtype.UUID{request})
	if err != nil || len(states) != 1 || states[0].Held {
		t.Errorf("the build state after the delete = %+v, %v", states, err)
	}
}

func TestANewDashboardsBuildCommitsToTheDefaultFolderWhenItsFolderIsDeleted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ctx := e.ctx(ed)
	temporary := foldertest.Open(t, e.d, "Temporary")
	request := e.run(ed, pgtype.UUID{}, 0)
	e.saveBuild(ed, BuildSave{RequestID: request, FolderID: temporary, Spec: []byte(board("Build", "up"))})
	e.d.Exec(t, `DELETE FROM folders WHERE id = $1`, temporary)

	got, found, err := e.svc.Build(ctx, request)
	if err != nil || !found || got.FolderID.Valid {
		t.Fatalf("the build after its folder was deleted = %+v %v %v, want no folder", got, found, err)
	}
	commit, err := e.svc.CommitBuild(ctx, ed, request, 1)
	if err != nil {
		t.Fatalf("commit after the folder delete: %v", err)
	}
	control := e.run(ed, pgtype.UUID{}, 0)
	e.saveBuild(ed, BuildSave{RequestID: control, Spec: []byte(board("Control", "up"))})
	fallback, err := e.svc.CommitBuild(ctx, ed, control, 1)
	if err != nil {
		t.Fatal(err)
	}
	if commit.Dashboard.Folder.ID != fallback.Dashboard.Folder.ID || commit.Dashboard.Folder.ID == temporary {
		t.Errorf("the dashboard landed in folder %v, want the default folder %v", commit.Dashboard.Folder.ID, fallback.Dashboard.Folder.ID)
	}
}
