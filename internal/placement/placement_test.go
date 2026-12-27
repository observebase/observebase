package placement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/pkg/spec"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

type fakeDS struct{}

func (fakeDS) Type() string                      { return "loki" }
func (fakeDS) CheckHealth(context.Context) error { return nil }
func (fakeDS) Close() error                      { return nil }
func (fakeDS) Discover(context.Context, datasource.DiscoverRequest) (*datasource.Catalog, error) {
	return nil, nil
}
func (fakeDS) Lint(context.Context, string) ([]datasource.Diagnostic, error) { return nil, nil }
func (fakeDS) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return nil, nil
}
func (fakeDS) QueryRange(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return nil, nil
}
func (fakeDS) QueryInstant(context.Context, datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return nil, nil
}

type world struct {
	t       *testing.T
	d       *dbtest.Database
	q       *dbsqlc.Queries
	guard   *Guard
	general pgtype.UUID
	vault   pgtype.UUID
	owner   string
}

func newWorld(t *testing.T) *world {
	d := dbtest.New(t)
	reg, err := datasource.NewRegistry(slog.Default(),
		datasource.Instance{UID: "filed", Datasource: fakeDS{}, Audience: datasource.AudienceAdmins},
		datasource.Instance{UID: "overridden", Datasource: fakeDS{}, Audience: datasource.AudienceAdmins},
		datasource.Instance{UID: "open", Datasource: fakeDS{}},
	)
	if err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `INSERT INTO datasources (uid, type, name, config, audience, workspace_id) VALUES ('audit', 'loki', 'Audit', '{}', 'admins', '00000000-0000-0000-0000-000000000001'), ('overridden', 'loki', 'O', '{}', 'everyone', '00000000-0000-0000-0000-000000000001')`)
	w := &world{t: t, d: d, q: d.Queries(), guard: New(reg), vault: foldertest.AdminsOnly(t, d, "Vault")}
	w.general = w.uuid(`SELECT id FROM folders WHERE general`)
	w.owner = w.text(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', 'o', 'o@example.com', 'Owen') RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'editor' FROM u) SELECT id::text FROM u`)
	return w
}

func (w *world) row(query string, args []any, into ...any) {
	w.t.Helper()
	conn, err := pgx.Connect(w.t.Context(), w.d.URL())
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if err := conn.QueryRow(w.t.Context(), query, args...).Scan(into...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

func (w *world) uuid(query string, args ...any) pgtype.UUID {
	var id pgtype.UUID
	w.row(query, args, &id)
	return id
}

func (w *world) text(query string, args ...any) string {
	var s string
	w.row(query, args, &s)
	return s
}

func reads(uid string) string { return `{"panels":[{"title":"p","datasource":"` + uid + `"}]}` }

func (w *world) dashboard(title string, folder pgtype.UUID, spec string) pgtype.UUID {
	id := w.uuid(`INSERT INTO dashboards (workspace_id, title, folder_id, latest_version, created_by_kind, created_by_id, created_by_name, created_via) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 1, 'user', gen_random_uuid(), 'x', 'direct') RETURNING id`, title, folder)
	w.d.Exec(w.t, `INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, $2, 's', 'user', gen_random_uuid(), 'x')`, id, spec)
	return id
}

func (w *world) observation(title string, folder pgtype.UUID, block string) pgtype.UUID {
	id := w.uuid(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', gen_random_uuid(), 'x') RETURNING id`, folder, title)
	if block != "" {
		w.d.Exec(w.t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'panel', 0, $2, 'user', gen_random_uuid(), 'x')`, id, block)
	}
	return id
}

func (w *world) run(field string, subject pgtype.UUID, state string, restricted bool) pgtype.UUID {
	intent, kind, dashboard := "ask", "ask", pgtype.UUID{}
	if field == "dashboard_id" {
		intent, kind, dashboard = "apply", "revise", subject
	}
	id := w.uuid(`INSERT INTO runs (workspace_id, intent, kind, requested_by_kind, requested_by_id, requested_by_name, origin, state, read_restricted, dashboard_id, input)
VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', $3, 'Owen', 'user', $4::text, $5, $6, '{"prompt": "what happened in the audit log"}') RETURNING id`, intent, kind, w.owner, state, restricted, dashboard)
	if field == "observation_id" {
		w.d.Exec(w.t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'block', 'observation', $2, '{}')`, id, subject)
		w.d.Exec(w.t, `UPDATE runs SET observation_id = $2 WHERE id = $1`, id, subject)
	}
	return id
}

func TestRestrictedReadsTheStoredAudienceBeforeTheFile(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	cases := []struct {
		refs []string
		want string
	}{
		{nil, ""},
		{[]string{"open", "unknown"}, ""},
		{[]string{"open", "audit", "filed"}, "audit"},
		{[]string{"overridden"}, ""},
		{[]string{"filed"}, "filed"},
	}
	for _, c := range cases {
		ds, found, err := w.guard.Restricted(t.Context(), w.q, c.refs)
		if err != nil || ds != c.want || found != (c.want != "") {
			t.Errorf("Restricted(%v) = %q %v %v", c.refs, ds, found, err)
		}
	}
	if ds, found, err := (*Guard)(nil).Restricted(t.Context(), w.q, []string{"filed"}); found || ds != "" || err != nil {
		t.Errorf("a guard without a registry restricts a file datasource: %q %v", ds, err)
	}
	uids, err := w.guard.adminsOnlyUIDs(t.Context(), w.q)
	if err != nil || strings.Join(uids, ",") != "audit,filed,overridden" {
		t.Errorf("admins only uids = %v, %v", uids, err)
	}
}

func TestSavingOrMovingAdminsOnlyDataNeedsAnAdminsOnlyFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	unknown := w.uuid(`SELECT gen_random_uuid()`)
	var restricted *folders.RestrictedContentError
	if err := w.guard.Save(ctx, w.q, folders.ContentSavedSearch, w.general, []string{"audit"}); !errors.As(err, &restricted) || !strings.HasPrefix(err.Error(), "this saved search reads the datasource \"audit\"") {
		t.Errorf("save into General: %v", err)
	}
	if err := w.guard.Save(ctx, w.q, folders.ContentSavedSearch, unknown, []string{"audit"}); !errors.As(err, &restricted) {
		t.Errorf("save into a folder that is gone: %v", err)
	}
	if err := w.guard.Move(ctx, w.q, folders.ContentDashboard, w.vault, []string{"audit"}); err != nil {
		t.Errorf("move into the vault: %v", err)
	}
	if err := w.guard.Save(ctx, w.q, folders.ContentDashboard, w.general, []string{"open"}); err != nil {
		t.Errorf("open data in General: %v", err)
	}
	shared := w.dashboard("Shared", w.general, reads("open"))
	if err := w.guard.SaveProposal(ctx, w.q, shared, []string{"audit"}); !errors.As(err, &restricted) || !strings.HasPrefix(err.Error(), "this proposal reads") {
		t.Errorf("a proposal on a shared dashboard: %v", err)
	}
	if err := w.guard.SaveProposal(ctx, w.q, unknown, []string{"audit"}); err != nil {
		t.Errorf("a proposal on a deleted dashboard: %v", err)
	}
}

func TestMovingADashboardOutOfAdminsOnlyFoldersNamesWhatKeepsItThere(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: w.owner, Role: auth.RoleAdmin})
	stranger := auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: w.text(`SELECT gen_random_uuid()::text`), Role: auth.RoleEditor})
	audit := w.dashboard("Audit", w.vault, reads("audit"))
	if err := w.guard.MoveDashboard(admin, w.q, audit, w.general); err == nil || err.Error() != `this dashboard reads the datasource "audit", which only Admins can query, so it can only move to another folder only Admins can read` {
		t.Errorf("move the audit dashboard: %v", err)
	}
	if ds, err := w.guard.DashboardDatasource(admin, w.q, audit); ds != "audit" || err != nil {
		t.Errorf("DashboardDatasource = %q, %v", ds, err)
	}

	linked := w.dashboard("Linked", w.general, reads("open"))
	w.d.Exec(t, `INSERT INTO public_links (workspace_id, dashboard_id, token_hash, display_prefix, variables, created_by_kind, created_by_id) VALUES ('00000000-0000-0000-0000-000000000001', $1, sha256('x'), 'abc', 'frozen', 'user', gen_random_uuid())`, linked)
	if err := w.guard.MoveDashboard(admin, w.q, linked, w.vault); !errors.Is(err, folders.ErrLinkedMove) {
		t.Errorf("a linked dashboard into the vault: %v", err)
	}

	kept := w.dashboard("Kept", w.vault, reads("open"))
	run := w.run("dashboard_id", kept, "succeeded", true)
	err := w.guard.MoveDashboard(admin, w.q, kept, w.general)
	if !errors.Is(err, folders.ErrRestrictedAnswer) || !strings.Contains(err.Error(), `the answer to "what happened in the audit log" (run `+run.String()+`)`) {
		t.Errorf("an Admin moving a dashboard holding a kept answer: %v", err)
	}
	if err := w.guard.MoveDashboard(stranger, w.q, kept, w.general); err == nil || !strings.Contains(err.Error(), "holds an answer that read") {
		t.Errorf("a stranger is told whose answer it is: %v", err)
	}
	if err := w.guard.MoveDashboard(admin, w.q, kept, w.vault); err != nil {
		t.Errorf("a move between Admins-only folders: %v", err)
	}

	busy := w.dashboard("Busy", w.vault, reads("open"))
	w.run("dashboard_id", busy, "running", false)
	if err := w.guard.MoveDashboard(admin, w.q, busy, w.general); folders.RestrictedAnswerReason(err) != folders.ConfinedRunInFlight {
		t.Errorf("a dashboard with a run in flight: %v", err)
	}
	if err := w.guard.MoveDashboard(admin, w.q, w.uuid(`SELECT gen_random_uuid()`), w.general); err != nil {
		t.Errorf("a dashboard that is gone: %v", err)
	}
	w.d.Exec(t, `UPDATE dashboard_versions SET spec = '{"panels":"x"}' WHERE dashboard_id = $1`, busy)
	w.d.Exec(t, `DELETE FROM runs`)
	if err := w.guard.MoveDashboard(admin, w.q, busy, w.general); err == nil || !strings.Contains(err.Error(), "decode dashboard") {
		t.Errorf("an undecodable spec: %v", err)
	}
	if _, err := w.guard.DashboardDatasource(admin, w.q, busy); err == nil {
		t.Error("DashboardDatasource decodes a bad spec")
	}
}

func TestMovingAnObservationReadsItsPanelsAndSnapshots(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: w.owner, Role: auth.RoleViewer})
	panel := w.observation("Panel", w.vault, `{"panel":{"datasource":"audit"},"variables":[]}`)
	snapshot := w.observation("Snapshot", w.vault, "")
	w.d.Exec(t, `INSERT INTO snapshots (workspace_id, observation_id, panel, query, frames, time_from, time_to, created_by_kind, created_by_id, created_by_name, datasource_uids)
VALUES ('00000000-0000-0000-0000-000000000001', $1, '{"title":"s"}', '[{"datasource":"open"}]', '{}', now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'x', '{filed}')`, snapshot)
	removed := w.observation("Removed", w.vault, "")
	w.d.Exec(t, `INSERT INTO observation_block_versions (workspace_id, observation_id, block_id, version, kind, state, body, position, width, agent_text, author_kind, author_id, author_name)
VALUES ('00000000-0000-0000-0000-000000000001', $1, gen_random_uuid(), 1, 'panel', 'live', '{"panel":{"datasource":"audit"},"variables":[]}', 0, 'full', false, 'user', gen_random_uuid(), 'x')`, removed)
	suggested := w.observation("Suggested", w.vault, "")
	w.d.Exec(t, `INSERT INTO observation_suggestions (workspace_id, observation_id, block_id, base_version, kind, action, body, agent_text, author_kind, author_id, author_name)
VALUES ('00000000-0000-0000-0000-000000000001', $1, gen_random_uuid(), 1, 'panel', 'replace', '{"panel":{"datasource":"audit"},"variables":[]}', false, 'user', gen_random_uuid(), 'x')`, suggested)
	if census, err := w.guard.FolderCensus(ctx, w.q, w.vault); err != nil || census.Shared != 4 {
		t.Errorf("FolderCensus = %+v, %v, want the panel, the snapshot, the removed panel and the suggested panel", census, err)
	}
	for id, want := range map[pgtype.UUID]string{panel: "audit", snapshot: "filed", removed: "audit", suggested: "audit"} {
		if ds, err := w.guard.ObservationDatasource(ctx, w.q, id); ds != want || err != nil {
			t.Errorf("ObservationDatasource = %q, %v", ds, err)
		}
		if err := w.guard.MoveObservation(ctx, w.q, id, w.general); err == nil || !strings.HasPrefix(err.Error(), `this observation reads the datasource "`+want+`"`) {
			t.Errorf("move out of the vault: %v", err)
		}
	}
	kept := w.observation("Kept", w.vault, "")
	run := w.run("observation_id", kept, "succeeded", true)
	err := w.guard.MoveObservation(ctx, w.q, kept, w.general)
	if !errors.Is(err, folders.ErrRestrictedAnswer) || !strings.Contains(err.Error(), "(run "+run.String()+")") {
		t.Errorf("the requester moving an observation holding their kept answer: %v", err)
	}
	if c, err := ObservationConfinement(ctx, w.q, kept); c != folders.ConfinedPermanent || err != nil {
		t.Errorf("ObservationConfinement = %q, %v", c, err)
	}
	if c, err := ObservationConfinement(ctx, w.q, w.uuid(`SELECT gen_random_uuid()`)); c != folders.NotConfined || err != nil {
		t.Errorf("a deleted observation's confinement = %q, %v", c, err)
	}
	if err := w.guard.MoveObservation(ctx, w.q, w.observation("Free", w.general, ""), w.vault); err != nil {
		t.Errorf("a free observation into the vault: %v", err)
	}
	for _, body := range []string{`{"panel":5}`, `[]`} {
		bad := w.observation("Bad", w.vault, "")
		w.d.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, position, body, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'panel', 0, '{}', 'user', gen_random_uuid(), 'x')`, bad)
		w.d.Exec(t, `ALTER TABLE observation_blocks DROP CONSTRAINT IF EXISTS observation_blocks_body_check`)
		w.d.Exec(t, `UPDATE observation_blocks SET body = $2 WHERE observation_id = $1`, bad, body)
		if _, err := w.guard.ObservationDatasource(ctx, w.q, bad); err == nil {
			t.Errorf("a panel block %s decodes", body)
		}
	}
	if _, err := SnapshotRefs([]byte(`{}`), []byte(`{}`), nil); err == nil {
		t.Error("snapshot queries that are not a list decode")
	}
	if _, err := SnapshotRefs([]byte(`[]`), []byte(`[]`), nil); err == nil {
		t.Error("a snapshot panel that is not an object decodes")
	}
	refs, err := SnapshotRefs([]byte(`{"datasource":"a"}`), []byte(`[{"datasource":"b"}]`), []string{"a", "c"})
	if err != nil || strings.Join(refs, ",") != "a,b,c" {
		t.Errorf("SnapshotRefs = %v, %v", refs, err)
	}
}

func TestARunThatReadAdminsOnlyDataWritesOnlyWhereAdminsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	kept := w.run("chat_id", pgtype.UUID{}, "running", true)
	free := w.run("chat_id", pgtype.UUID{}, "running", false)
	shared := w.dashboard("Shared", w.general, reads("open"))
	vaulted := w.dashboard("Vaulted", w.vault, reads("open"))
	gone := w.uuid(`SELECT gen_random_uuid()`)
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"free run in General", Answer(ctx, w.q, free, w.general), nil},
		{"kept run in General", Answer(ctx, w.q, kept, w.general), folders.ErrRestrictedAnswer},
		{"kept run in the vault", Answer(ctx, w.q, kept, w.vault), nil},
		{"kept run in a folder that is gone", Answer(ctx, w.q, kept, gone), folders.ErrRestrictedAnswer},
		{"kept run on a shared dashboard", AnswerOnDashboard(ctx, w.q, kept, shared), folders.ErrRestrictedAnswer},
		{"kept run on a vaulted dashboard", AnswerOnDashboard(ctx, w.q, kept, vaulted), nil},
		{"free run on a shared dashboard", AnswerOnDashboard(ctx, w.q, free, shared), nil},
		{"no finding", AppliedAnswer(ctx, w.q, pgtype.UUID{}, shared), nil},
		{"unknown finding", AppliedAnswer(ctx, w.q, gone, shared), nil},
		{"actor without a run", RunWrite(ctx, w.q, actor.Actor{}, w.general), nil},
		{"actor in a kept run", RunWrite(ctx, w.q, actor.Actor{RunID: kept.String()}, w.general), folders.ErrRestrictedAnswer},
		{"context in a kept run", RunWriteOnDashboard(actor.WithRun(ctx, kept.String()), w.q, actor.Actor{}, shared), folders.ErrRestrictedAnswer},
		{"dashboard write without a run", RunWriteOnDashboard(ctx, w.q, actor.Actor{}, shared), nil},
	}
	finding := w.uuid(`INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, 't', 'm', now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'x') RETURNING id`, kept)
	cases = append(cases, struct {
		name string
		err  error
		want error
	}{"applied kept finding", AppliedAnswer(ctx, w.q, finding, shared), folders.ErrRestrictedAnswer})
	for _, c := range cases {
		if !errors.Is(c.err, c.want) || (c.want == nil && c.err != nil) {
			t.Errorf("%s: %v", c.name, c.err)
		}
	}
	if err := RunWrite(ctx, w.q, actor.Actor{RunID: "nope"}, w.general); err == nil {
		t.Error("a malformed run id writes")
	}
	if err := RunWriteOnDashboard(ctx, w.q, actor.Actor{RunID: "nope"}, shared); err == nil {
		t.Error("a malformed run id writes on a dashboard")
	}
}

func TestACopyOfAKeptAnswerGoesOnlyWhereAdminsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	kept := w.dashboard("Kept", w.vault, reads("open"))
	w.d.Exec(t, `UPDATE dashboards SET copied_restricted_answer = true WHERE id = $1`, kept)
	free := w.dashboard("Free", w.general, reads("open"))
	obs := w.observation("Obs", w.vault, "")
	w.d.Exec(t, `UPDATE observations SET copied_restricted_answer = true WHERE id = $1`, obs)
	gone := w.uuid(`SELECT gen_random_uuid()`)
	cases := []struct {
		from   Copied
		folder pgtype.UUID
		held   bool
		err    bool
	}{
		{Copied{Kind: folders.ContentDashboard, ID: kept}, w.vault, true, false},
		{Copied{Kind: folders.ContentDashboard, ID: kept}, w.general, false, true},
		{Copied{Kind: folders.ContentDashboard, ID: kept}, gone, false, true},
		{Copied{Kind: folders.ContentDashboard, ID: free}, w.general, false, false},
		{Copied{Kind: folders.ContentObservation, ID: obs}, w.general, false, true},
		{Copied{Kind: folders.ContentDashboard}, w.general, false, false},
	}
	for _, c := range cases {
		held, err := Copy(ctx, w.q, c.from, c.folder)
		if held != c.held || (err != nil) != c.err || err != nil && !errors.Is(err, folders.ErrRestrictedAnswer) {
			t.Errorf("Copy(%+v) = %v, %v", c.from, held, err)
		}
	}
	if held, err := CopyOnDashboard(ctx, w.q, Copied{Kind: folders.ContentObservation, ID: obs}, kept); !held || err != nil {
		t.Errorf("onto a vaulted dashboard = %v, %v", held, err)
	}
	if held, err := CopyOnDashboard(ctx, w.q, Copied{Kind: folders.ContentObservation, ID: obs}, free); held || err == nil {
		t.Errorf("onto a shared dashboard = %v, %v", held, err)
	}
	if held, err := CopyOnDashboard(ctx, w.q, Copied{Kind: folders.ContentObservation}, free); held || err != nil {
		t.Errorf("nothing copied = %v, %v", held, err)
	}

	row, err := w.stored(ctx, w.run("dashboard_id", kept, "queued", false))
	if err != nil {
		t.Fatal(err)
	}
	inherited, err := InheritRestricted(ctx, w.q, sourceOf(row))
	if err != nil || !inherited || w.text(`SELECT read_restricted::text FROM runs WHERE id = $1`, row.ID) != "true" {
		t.Errorf("a run on a dashboard holding a kept answer = %v, %v", inherited, err)
	}
	again, err := InheritRestricted(ctx, w.q, RunSource{ID: row.ID, ReadRestricted: true})
	if err != nil || !again {
		t.Errorf("an already restricted run: %v", err)
	}
	clean, err := w.stored(ctx, w.run("observation_id", w.observation("Clean", w.general, ""), "queued", false))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := InheritRestricted(ctx, w.q, sourceOf(clean)); got || err != nil {
		t.Errorf("a clean run inherits %v, %v", got, err)
	}
}

func (w *world) stored(ctx context.Context, id pgtype.UUID) (dbsqlc.Run, error) {
	rows, err := w.q.GetRuns(ctx, []pgtype.UUID{id})
	if err != nil || len(rows) != 1 {
		return dbsqlc.Run{}, fmt.Errorf("read run %v: %d rows, %w", id, len(rows), err)
	}
	return rows[0].Run, nil
}

func sourceOf(row dbsqlc.Run) RunSource {
	return RunSource{ID: row.ID, DashboardID: row.DashboardID, ObservationID: row.ObservationID, SubjectObservationID: row.SubjectObservationID, ReadRestricted: row.ReadRestricted}
}

func TestACensusFindsEveryHolderOfAnAdminsOnlyDatasource(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	personal := w.uuid(`SELECT id FROM folders WHERE owner_id = $1`, w.owner)
	shared := foldertest.Open(t, w.d, "Shared")
	w.dashboard("Dash", shared, reads("audit"))
	w.dashboard("Mine", personal, reads("audit"))
	w.dashboard("Clean", shared, reads("open"))
	w.dashboard("Vaulted", w.vault, reads("audit"))
	proposal := w.uuid(`INSERT INTO proposals (workspace_id, dashboard_id, title, author_kind, author_id, author_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Prop', 'user', gen_random_uuid(), 'x') RETURNING id`, w.dashboard("Base", shared, reads("open")))
	w.d.Exec(t, `INSERT INTO proposal_revisions (workspace_id, proposal_id, revision, base_version, spec, summary) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 1, $2, 's'), ('00000000-0000-0000-0000-000000000001', $1, 2, 1, $2, 's')`, proposal, reads("audit"))
	w.observation("Obs", shared, `{"panel":{"datasource":"audit"}}`)
	saved := w.uuid(`INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'logs', 'Search', 'audit', 'q', 'now-1h', 'now', $1, 'user', gen_random_uuid(), 'x') RETURNING id`, shared)

	census, err := SharedCensus(ctx, w.q, "audit")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, h := range census.Listed {
		listed = append(listed, string(h.Kind)+":"+h.Title+":"+h.FolderTitle+":"+h.Datasource)
	}
	want := "saved_search:Search:Shared:audit dashboard:Dash:Shared:audit proposal:Prop:Shared:audit observation:Obs:Shared:audit"
	if strings.Join(listed, " ") != want || census.Shared != 4 || census.Personal != 1 || census.Unlisted() != 0 || !census.Held() {
		t.Errorf("census = %v shared %d personal %d", listed, census.Shared, census.Personal)
	}
	err = CheckFileAudiences(ctx, w.q, []string{"filed", "audit"})
	var misplaced *MisplacedError
	if !errors.As(err, &misplaced) || misplaced.Datasource != "audit" ||
		!strings.HasPrefix(err.Error(), `the datasources file makes "audit" Admins only, but 5 dashboards, proposals, observations or saved searches outside folders only Admins can read use it: saved search `+saved.String()+` "Search" in folder "Shared";`) ||
		!strings.HasSuffix(err.Error(), ` 1 in users' My Dashboards, which only its owner can move; move them into a folder only Admins can read while the datasource is still everyone, or keep audience: everyone in the file`) {
		t.Errorf("CheckFileAudiences = %v", err)
	}
	if err := CheckFileAudiences(ctx, w.q, []string{"filed"}); err != nil {
		t.Errorf("a datasource nobody uses: %v", err)
	}
	exposed, err := ExposedAppDatasources(ctx, w.q, []string{"overridden"})
	if err != nil || len(exposed) != 1 || exposed[0] != (Exposure{Datasource: "audit", Shared: 4, Personal: 1}) {
		t.Errorf("exposed = %+v, %v", exposed, err)
	}
	if exposed, err := ExposedAppDatasources(ctx, w.q, []string{"audit"}); err != nil || len(exposed) != 0 {
		t.Errorf("a file datasource is reported as exposed: %+v %v", exposed, err)
	}

	folder, err := w.guard.FolderCensus(ctx, w.q, shared)
	if err != nil || folder.Shared != 4 || len(folder.Listed) != 4 {
		t.Errorf("folder census = %+v, %v", folder, err)
	}
	if _, err := New(nil).FolderCensus(ctx, w.q, shared); err != nil {
		t.Errorf("a guard without a registry: %v", err)
	}
	open := w.guard.OpeningGuard()
	err = open(ctx, w.q, dbsqlc.Folder{ID: shared})
	var restricted *folders.RestrictedContentError
	if !errors.As(err, &restricted) || restricted.Datasource != "audit" || len(restricted.Items) != 4 || !strings.HasPrefix(err.Error(), "4 items in this folder") {
		t.Errorf("opening a folder with holders: %v", err)
	}

	quiet := foldertest.Open(t, w.d, "Quiet")
	if err := open(ctx, w.q, dbsqlc.Folder{ID: quiet}); err != nil {
		t.Errorf("opening an empty folder: %v", err)
	}
	keptDash := w.dashboard("Kept", quiet, reads("open"))
	w.run("dashboard_id", keptDash, "running", false)
	if err := open(ctx, w.q, dbsqlc.Folder{ID: quiet}); folders.RestrictedAnswerReason(err) != folders.ConfinedRunInFlight || !strings.Contains(err.Error(), `"Kept"`) {
		t.Errorf("opening a folder with a run in flight: %v", err)
	}
	w.run("dashboard_id", keptDash, "succeeded", true)
	if err := open(ctx, w.q, dbsqlc.Folder{ID: quiet}); folders.RestrictedAnswerReason(err) != folders.ConfinedPermanent || !errors.Is(err, folders.ErrRestrictedAnswer) {
		t.Errorf("opening a folder holding a kept answer: %v", err)
	}
}

func TestACensusStopsListingAtTwentyAndCountsTheRest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.d.Exec(t, `INSERT INTO saved_searches (workspace_id, kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
SELECT '00000000-0000-0000-0000-000000000001', 'logs', 'S' || n, 'audit', 'q', 'now-1h', 'now', general_folder_id(), 'user', gen_random_uuid(), 'x' FROM generate_series(1, 205) n`)
	census, err := SharedCensus(t.Context(), w.q, "audit")
	if err != nil || census.Shared != 205 || len(census.Listed) != MaxListed || census.Unlisted() != 185 {
		t.Errorf("census = %d listed, %d shared, %v", len(census.Listed), census.Shared, err)
	}
	err = CheckFileAudiences(t.Context(), w.q, []string{"audit"})
	if err == nil || !strings.Contains(err.Error(), " and 185 more;") {
		t.Errorf("a long census: %v", err)
	}
	f := &found{scope: scope{uids: []string{"audit"}, keep: 1, stopAt: 3}}
	if err := scanSavedSearches(t.Context(), w.q, f); err != nil || f.Shared != 3 {
		t.Errorf("a census that stops early counted %d, %v", f.Shared, err)
	}
	refs, err := PanelRefs(json.RawMessage(`{"datasource":"a","queries":[{"datasource":"b"}]}`), nil)
	if err != nil || strings.Join(refs, ",") != "a,b" {
		t.Errorf("PanelRefs = %v, %v", refs, err)
	}
	if _, err := PanelRefs(json.RawMessage(`[]`), nil); err == nil {
		t.Error("a panel that is not an object decodes")
	}
}

func TestTheAnswerIsNamedOnlyToASuperuserOrItsRequester(t *testing.T) {
	t.Parallel()
	requester := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	run := answerRun{RequesterOf: "user", RequesterID: requester}
	cases := []struct {
		caller auth.Principal
		known  bool
		want   bool
	}{
		{auth.Principal{Role: auth.RoleSuperuser}, true, true},
		{auth.Principal{Role: auth.RoleAdmin}, true, false},
		{auth.Principal{Kind: auth.KindUser, ID: requester.String()}, true, true},
		{auth.Principal{Kind: auth.KindServiceAccount, ID: requester.String()}, true, false},
		{auth.Principal{Role: auth.RoleSuperuser}, false, false},
	}
	for _, c := range cases {
		if got := mayNameAnswer(c.caller, c.known, run); got != c.want {
			t.Errorf("mayNameAnswer(%+v, %v) = %v", c.caller, c.known, got)
		}
	}
	if ref, err := answerRef(t.Context(), run, pgx.ErrNoRows); ref != (folders.AnswerRef{}) || err != nil {
		t.Errorf("no run = %+v, %v", ref, err)
	}
	if _, err := answerRef(t.Context(), run, errors.New("boom")); err == nil {
		t.Error("a failing read is hidden")
	}
}

func TestPlacementReportsAFailingRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	dash := w.dashboard("Dash", w.general, reads("audit"))
	obs := w.observation("Obs", w.general, `{"panel":{"datasource":"audit"}}`)
	run := w.run("dashboard_id", dash, "succeeded", true)
	finding := w.uuid(`INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, 't', 'm', now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'x') RETURNING id`, run)
	w.d.Exec(t, `ALTER TABLE snapshots RENAME TO gone_snapshots`)
	if _, err := w.guard.ObservationDatasource(ctx, w.q, obs); err == nil {
		t.Error("a failing snapshot read")
	}
	w.d.Exec(t, `ALTER TABLE proposals RENAME TO gone_proposals`)
	for name, err := range map[string]error{
		"dashboard specs": w.guard.MoveDashboard(ctx, w.q, dash, w.vault),
		"census":          CheckFileAudiences(ctx, w.q, []string{"audit"}),
	} {
		if err == nil {
			t.Errorf("%s: a failing read is hidden", name)
		}
	}
	w.d.Exec(t, `ALTER TABLE observation_blocks RENAME TO gone_blocks`)
	if _, err := w.guard.ObservationDatasource(ctx, w.q, obs); err == nil {
		t.Error("a failing panel read")
	}
	w.d.Exec(t, `ALTER TABLE saved_searches RENAME TO gone_saved`)
	if _, err := SharedCensus(ctx, w.q, "audit"); err == nil {
		t.Error("a failing saved search scan")
	}
	w.d.Exec(t, `ALTER TABLE answers RENAME TO gone_answers`)
	if err := AppliedAnswer(ctx, w.q, finding, dash); err == nil {
		t.Error("a failing finding read")
	}
	w.d.Exec(t, `ALTER TABLE datasources RENAME TO gone_datasources`)
	if _, _, err := w.guard.Restricted(ctx, w.q, []string{"audit"}); err == nil {
		t.Error("a failing audience read")
	}
	if _, err := ExposedAppDatasources(ctx, w.q, nil); err == nil {
		t.Error("a failing Admins-only list")
	}
	if _, err := w.guard.FolderCensus(ctx, w.q, w.general); err == nil {
		t.Error("a failing folder census")
	}
}

func TestDatasourceTypesAreKnownWhoeverAsks(t *testing.T) {
	t.Parallel()
	reg, err := datasource.NewRegistry(slog.Default(),
		datasource.Instance{UID: "filed", Datasource: fakeDS{}, Audience: datasource.AudienceAdmins},
	)
	if err != nil {
		t.Fatal(err)
	}
	typeOf := New(reg).DatasourceTypes(t.Context())
	if got, ok := typeOf("filed"); !ok || got != spec.Loki {
		t.Errorf("filed = %q %v, want loki", got, ok)
	}
	if _, ok := typeOf("missing"); ok {
		t.Error("an unknown uid has a type")
	}
	if _, ok := New(nil).DatasourceTypes(t.Context())("filed"); ok {
		t.Error("a guard without a registry knows a type")
	}
}
