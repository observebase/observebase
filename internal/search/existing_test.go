package search

import (
	"context"
	"net/url"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
)

func (e *env) indexed(id string, version int, t queryterms.Terms) {
	e.t.Helper()
	uid, err := db.ParseUUID(id)
	if err != nil {
		e.t.Fatal(err)
	}
	subject := termsindex.Subject{Dashboard: uid}
	if version == 0 {
		subject = termsindex.Subject{Observation: uid}
	}
	if err := termsindex.Write(e.t.Context(), e.d.Queries(), subject, version, t); err != nil {
		e.t.Fatal(err)
	}
}

func nodeTerms(panels int) queryterms.Terms {
	return queryterms.Terms{
		DatasourceUIDs: []string{"prom"}, DatasourceTypes: []string{"prometheus"}, DataPanels: panels,
		Metrics:        []string{"node_cpu_seconds_total", "node_load1", "node_memory_MemFree_bytes", "node_network_receive_bytes_total", "node_filesystem_size_bytes"},
		MetricPrefixes: []string{"node"},
		Services:       []string{"checkout"},
	}
}

func TestExistingFindsWhatAlreadyCoversTheAskWhereTheCallerMayLook(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	ed := e.users["Ed"]
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)

	full := e.dashboard("Node Exporter Full", "")
	e.indexed(full, 1, nodeTerms(40))
	host := e.dashboard("Host overview", "")
	e.indexed(host, 1, nodeTerms(6))
	hidden := e.dashboard("Node Exporter Secret", foldertest.Restricted(t, e.d, "Hidden", "nobody").String())
	e.indexed(hidden, 1, nodeTerms(40))
	e.dashboard("Billing", "")
	obs := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, summary, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Node exporter outage', 'node exporter was down', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)
	e.indexed(obs, 0, nodeTerms(0))

	got, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "create a node exporter dashboard", DatasourceTypes: []string{"prometheus"}}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range got.Matches {
		ids = append(ids, m.ID+" "+string(m.Grade))
	}
	want := []string{full + " same", obs + " related", host + " related"}
	if got.Verdict != GradeSame || !slices.Equal(ids, want) {
		t.Fatalf("verdict %s matches %v, want %v", got.Verdict, ids, want)
	}
	first := got.Matches[0]
	if first.Title != "Node Exporter Full" || first.URL != "https://observebase.example.com/d/"+full+"/node-exporter-full" || first.Folder.Title != "General" || first.Owner != "Seed" || first.ChangedBy != "Seed" || first.ChangedAt.IsZero() {
		t.Errorf("first match = %+v", first)
	}
	if got.Checked != (Checked{Dashboards: 3, Observations: 1, NotIndexed: 1}) {
		t.Errorf("checked = %+v", got.Checked)
	}

	byMetric, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{MetricNames: []string{"node_cpu_seconds_total", "node_load1", "node_memory_MemFree_bytes"}}, Kinds: []Kind{KindDashboard, KindAnnotation}})
	if err != nil {
		t.Fatal(err)
	}
	if byMetric.Verdict != GradeSame || len(byMetric.Matches) != 2 || byMetric.Matches[0].Kind != KindDashboard {
		t.Errorf("by metric = %+v", byMetric)
	}
	if reasons := byMetric.Matches[0].Why; len(reasons) == 0 || reasons[0].Signal != "metrics" {
		t.Errorf("reasons = %+v", reasons)
	}

	conflict, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "node exporter", DatasourceTypes: []string{"clickhouse"}}, Kinds: []Kind{KindDashboard}})
	if err != nil {
		t.Fatal(err)
	}
	if conflict.Verdict != GradeRelated {
		t.Errorf("a datasource that never meets caps the verdict at related: %+v", conflict)
	}

	none, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "kubernetes pods restarting"}})
	if err != nil || none.Verdict != GradeNone || len(none.Matches) != 0 {
		t.Errorf("unrelated = %+v %v", none, err)
	}
	empty, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "create a dashboard"}})
	if err != nil || empty.Verdict != GradeNone || empty.Matches == nil || empty.Checked.Dashboards != 3 {
		t.Errorf("an ask with no signal = %+v %v", empty, err)
	}
	noKinds, err := svc.Existing(t.Context(), ed, ExistingRequest{AskInput: AskInput{Text: "node exporter"}, Kinds: []Kind{KindComment}})
	if err != nil || len(noKinds.Matches) != 0 {
		t.Errorf("a kind with nothing to find = %+v %v", noKinds, err)
	}
	if _, err := svc.Existing(t.Context(), auth.Principal{}, ExistingRequest{AskInput: AskInput{Text: "node"}}); err == nil {
		t.Error("an unknown caller is refused")
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := svc.Existing(gone, ed, ExistingRequest{AskInput: AskInput{Text: "node"}}); err == nil {
		t.Error("a cancelled request is not answered")
	}
}

func TestExistingGradesAnObservationWithDataPanelsAsTheSame(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	obs := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, summary, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Node exporter outage', 'node exporter was down', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)
	e.indexed(obs, 0, nodeTerms(2))

	got, err := svc.Existing(t.Context(), e.users["Ed"], ExistingRequest{AskInput: AskInput{Text: "node exporter outage"}})
	if err != nil || got.Verdict != GradeSame || len(got.Matches) != 1 || got.Matches[0].Kind != KindObservation || got.Matches[0].ID != obs {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestExistingOrdersByGradeThenScoreThenRecencyThenID(t *testing.T) {
	t.Parallel()
	older := Match{ID: "a", Grade: GradeRelated, Score: 1}
	newer := Match{ID: "b", Grade: GradeRelated, Score: 1, ChangedAt: older.ChangedAt.AddDate(0, 0, 1)}
	tied := Match{ID: "c", Grade: GradeRelated, Score: 1, ChangedAt: newer.ChangedAt}
	better := Match{ID: "d", Grade: GradeRelated, Score: 2}
	same := Match{ID: "e", Grade: GradeSame, Score: 0}
	got := []Match{tied, older, better, newer, same}
	slices.SortFunc(got, compareMatches)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if want := []string{"e", "d", "b", "c", "a"}; !slices.Equal(ids, want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
}

func TestExistingReportsAFailedStatementWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	for name, sabotage := range map[string]string{
		"the count":      `ALTER TABLE query_terms RENAME TO query_terms_gone`,
		"the candidates": `DROP FUNCTION any_words_query(text[], text)`,
	} {
		e := newEnv(t)
		e.d.Exec(t, sabotage)
		svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
		if got, err := svc.Existing(t.Context(), e.users["Ed"], ExistingRequest{AskInput: AskInput{Text: "node exporter"}}); err == nil || got.Matches != nil {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

func TestResolveFillsWhatItIsNowAndLeavesOutWhatTheCallerCannotSee(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	open := e.dashboard("Node Exporter Full", "")
	hidden := e.dashboard("Node Exporter Secret", foldertest.Restricted(t, e.d, "Hidden", "nobody").String())
	obs := e.scalar(`INSERT INTO observations (workspace_id, folder_id, title, summary, created_by_kind, created_by_id, created_by_name) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'Node exporter outage', 'down', 'user', gen_random_uuid(), 'Ed') RETURNING id::text`, general)

	refs := []Ref{{KindDashboard, open}, {KindDashboard, hidden}, {KindObservation, obs}, {KindDashboard, "not-a-uuid"}, {KindComment, open}}
	got, err := svc.Resolve(t.Context(), e.users["Ed"], refs)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, m := range got {
		titles = append(titles, m.Title)
		if m.URL == "" || m.Folder.Title != "General" || m.Owner == "" || m.ChangedAt.IsZero() {
			t.Errorf("unresolved match %+v", m)
		}
	}
	slices.Sort(titles)
	if want := []string{"Node Exporter Full", "Node exporter outage"}; !slices.Equal(titles, want) {
		t.Errorf("resolved %v, want %v", titles, want)
	}
	if none, err := svc.Resolve(t.Context(), e.users["Ed"], nil); err != nil || none != nil {
		t.Errorf("no refs = %v, %v", none, err)
	}
}

func TestExistingAnswersAtMostFiveMatchesAndSkipsWhatOnlyMentionsOneWord(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	for _, title := range []string{"Node Exporter A", "Node Exporter B", "Node Exporter C", "Node Exporter D", "Node Exporter E", "Node Exporter F", "Node Exporter G"} {
		e.indexed(e.dashboard(title, ""), 1, nodeTerms(40))
	}
	e.dashboard("Billing", "")

	got, err := svc.Existing(t.Context(), e.users["Ed"], ExistingRequest{AskInput: AskInput{Text: "node exporter"}})
	if err != nil || len(got.Matches) != MaxExistingMatches {
		t.Fatalf("matches = %d, %v", len(got.Matches), err)
	}
	one, err := svc.Existing(t.Context(), e.users["Ed"], ExistingRequest{AskInput: AskInput{Text: "checkout"}})
	if err != nil || one.Verdict != GradeNone || len(one.Matches) != 0 {
		t.Errorf("a body word alone = %+v, %v", one, err)
	}
}

func TestExistingAndResolveRefuseACallerWithoutAValidIdentity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	nobody := auth.Principal{ID: "not-a-uuid", Role: auth.RoleEditor, Kind: auth.KindUser}
	if _, err := svc.Existing(t.Context(), nobody, ExistingRequest{AskInput: AskInput{Text: "node"}}); err == nil {
		t.Error("Existing answered for a caller with no identity")
	}
	if _, err := svc.Resolve(t.Context(), nobody, []Ref{{KindDashboard, e.dashboard("Node", "")}}); err == nil {
		t.Error("Resolve answered for a caller with no identity")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := svc.Resolve(cancelled, e.users["Ed"], []Ref{{KindDashboard, e.dashboard("Node 2", "")}}); err == nil {
		t.Error("Resolve answered on a cancelled context")
	}
}

func TestResolveReportsAFailedStatement(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := New(e.d.DB, folders.NewAccess(e.d.DB), links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false))
	id := e.dashboard("Node", "")
	e.d.Exec(t, `ALTER TABLE query_terms RENAME TO query_terms_gone`)
	e.d.Exec(t, `ALTER TABLE observations RENAME TO observations_gone`)
	e.d.Exec(t, `ALTER VIEW live_observations RENAME TO live_observations_gone`)
	if got, err := svc.Resolve(t.Context(), e.users["Ed"], []Ref{{KindDashboard, id}}); err == nil || got != nil {
		t.Errorf("%v %v", got, err)
	}
}
