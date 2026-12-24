package transcript

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/origin"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

const workspaceID = "00000000-0000-0000-0000-000000000001"

type changesEnv struct {
	d      *dbtest.Database
	store  *activity.Store
	ada    auth.Principal
	one    pgtype.UUID
	two    pgtype.UUID
	reader folders.Audience
}

func newChangesEnv(t *testing.T) *changesEnv {
	d := dbtest.New(t)
	e := &changesEnv{d: d, store: activity.NewStore(d.DB, folders.NewAccess(d.DB))}
	var id string
	err := d.SQLDB(t).QueryRowContext(t.Context(), `WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'Ada', 'ada@example.com', 'Ada') RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'editor' FROM u) SELECT id::text FROM u`, workspaceID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	e.ada = auth.Principal{Kind: auth.KindUser, ID: id, Name: "Ada", Role: auth.RoleEditor}
	e.one = foldertest.Open(t, d, "Checkout")
	e.two = foldertest.Open(t, d, "Payments")
	e.reader = e.audience(t, e.one, e.two)
	return e
}

func (e *changesEnv) audience(t *testing.T, visible ...pgtype.UUID) folders.Audience {
	id, err := db.ParseUUID(e.ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	return folders.Audience{Folders: visible, ReaderKind: string(e.ada.Kind), ReaderID: id}
}

func (e *changesEnv) dashboard(t *testing.T, folder pgtype.UUID, title string) pgtype.UUID {
	var id pgtype.UUID
	err := e.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO dashboards (workspace_id, folder_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via)
VALUES ($1, $2, $3, 1, 'user', $4, 'Ada', 'direct') RETURNING id`, workspaceID, folder, title, e.ada.ID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *changesEnv) observation(t *testing.T, folder pgtype.UUID, title string) pgtype.UUID {
	var id pgtype.UUID
	err := e.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ($1, $2, $3, 'user', $4, 'Ada') RETURNING id`, workspaceID, folder, title, e.ada.ID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *changesEnv) by() actor.Actor {
	return actor.Of(e.ada, origin.Origin{Kind: origin.Web}, "")
}

func (e *changesEnv) changed(t *testing.T, dash pgtype.UUID, title string) {
	t.Helper()
	e.append(t, e.d.DB, activity.Entry{Type: activity.TypeDashboardVersionCreated, TargetID: dash, Owner: activity.OnDashboard(dash), Actor: e.by(), Data: map[string]any{"title": title}})
}

func (e *changesEnv) append(t *testing.T, d *db.DB, entry activity.Entry) {
	t.Helper()
	err := d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := activity.Append(t.Context(), q, entry, nil)
		return err
	})
	if err != nil {
		t.Fatalf("append %s: %v", entry.Type, err)
	}
}

func (e *changesEnv) read(t *testing.T, reader folders.Audience, scope Scope, from activity.Position, budget int) Summary {
	t.Helper()
	s, err := Changes(t.Context(), e.store, reader, scope, from, time.Now(), budget)
	if err != nil {
		t.Fatalf("changes: %v", err)
	}
	return s
}

func titles(s Summary) []string {
	var out []string
	for _, g := range s.Groups {
		for _, o := range g.Objects {
			out = append(out, o.Title)
		}
	}
	return out
}

func sameTitles(got []string, want ...string) bool {
	return strings.Join(got, "|") == strings.Join(want, "|")
}

const roomy = 100000

func scoped(read ...pgtype.UUID) Scope { return Scope{Folders: read, Scoped: true} }

func TestAChangeTheRequesterCannotReadNeverAppears(t *testing.T) {
	e := newChangesEnv(t)
	mine := e.dashboard(t, e.one, "Checkout latency")
	theirs := e.dashboard(t, e.two, "Payments errors")
	e.changed(t, mine, "Checkout latency")
	e.changed(t, theirs, "Payments errors")

	both := scoped(e.one, e.two)
	if got := titles(e.read(t, e.audience(t, e.one), both, activity.Position{}, roomy)); !sameTitles(got, "Checkout latency") {
		t.Errorf("a requester who sees one folder got %v, want only its change", got)
	}
	if got := titles(e.read(t, e.audience(t), both, activity.Position{}, roomy)); len(got) != 0 {
		t.Errorf("a requester who sees no folder got %v", got)
	}
}

func TestAScopedAgentSeesOnlyChangesInItsOwnReadAndWriteFolders(t *testing.T) {
	e := newChangesEnv(t)
	third := foldertest.Open(t, e.d, "Infra")
	e.reader = e.audience(t, e.one, e.two, third)
	e.changed(t, e.dashboard(t, e.one, "Checkout latency"), "Checkout latency")
	e.changed(t, e.dashboard(t, e.two, "Payments errors"), "Payments errors")
	e.changed(t, e.dashboard(t, third, "Nodes"), "Nodes")

	if got := titles(e.read(t, e.reader, scoped(e.two), activity.Position{}, roomy)); !sameTitles(got, "Payments errors") {
		t.Errorf("an agent scoped to Payments got %v", got)
	}
	withWrite := Scope{Folders: []pgtype.UUID{e.one}, WriteFolders: []pgtype.UUID{third}, Scoped: true}
	if got := titles(e.read(t, e.reader, withWrite, activity.Position{}, roomy)); !sameTitles(got, "Checkout latency", "Nodes") {
		t.Errorf("an agent that reads Checkout and writes Infra got %v", got)
	}
	if got := titles(e.read(t, e.reader, Scope{Scoped: true}, activity.Position{}, roomy)); len(got) != 0 {
		t.Errorf("a scoped agent with no folder got %v", got)
	}
}

func TestAnUnscopedAgentSeesEverythingTheRequesterSees(t *testing.T) {
	e := newChangesEnv(t)
	e.changed(t, e.dashboard(t, e.one, "Checkout latency"), "Checkout latency")
	e.changed(t, e.dashboard(t, e.two, "Payments errors"), "Payments errors")
	hidden := foldertest.Open(t, e.d, "Hidden")
	e.changed(t, e.dashboard(t, hidden, "Secret"), "Secret")

	if got := titles(e.read(t, e.reader, Scope{}, activity.Position{}, roomy)); !sameTitles(got, "Checkout latency", "Payments errors") {
		t.Errorf("an unscoped agent got %v, want both folders the requester sees and not the hidden one", got)
	}
}

func TestAChangeWithNoFolderOrForAdminsOnlyIsNeverShownEvenToItsActor(t *testing.T) {
	e := newChangesEnv(t)
	e.append(t, e.d.DB, activity.Entry{Type: activity.TypeObservationCreated, TargetID: e.observation(t, e.one, "Redis failover"), Owner: activity.General(), Actor: e.by(), Data: map[string]any{"title": "Loose"}})
	e.append(t, e.d.DB, activity.Entry{Type: activity.TypeWebhookCreated, TargetID: e.dashboard(t, e.one, "x"), Actor: e.by(), Data: map[string]any{"title": "Hook"}})
	admin := e.reader
	admin.Admin = true

	if s := e.read(t, admin, scoped(e.one), activity.Position{}, roomy); len(s.Groups) != 0 {
		t.Errorf("got %v, want nothing", s.Groups)
	}
}

func TestTwoReadsInARowShowEachChangeOnce(t *testing.T) {
	e := newChangesEnv(t)
	agent := scoped(e.one)
	dash := e.dashboard(t, e.one, "Checkout latency")
	e.changed(t, dash, "Checkout latency")

	first := e.read(t, e.reader, agent, activity.Position{}, roomy)
	if !sameTitles(titles(first), "Checkout latency") || first.Held || first.Cut {
		t.Fatalf("first read = %+v", first)
	}
	second := e.read(t, e.reader, agent, first.Position, roomy)
	if len(second.Groups) != 0 || second.Position != first.Position {
		t.Fatalf("second read = %+v, want nothing and the same position", second)
	}
	e.changed(t, dash, "Checkout latency")
	third := e.read(t, e.reader, agent, second.Position, roomy)
	if len(third.Groups) != 1 || third.Groups[0].Objects[0].Events != 1 {
		t.Fatalf("third read = %+v, want only the new change", third)
	}
}

func TestATransactionThatCommitsLateAppearsOnceAndNeverBehindTheBookmark(t *testing.T) {
	e := newChangesEnv(t)
	agent := scoped(e.one)
	slow := e.dashboard(t, e.one, "Slow")
	fast := e.dashboard(t, e.one, "Fast")
	before := e.dashboard(t, e.one, "Before")
	e.changed(t, before, "Before")

	inserted, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- e.d.InTx(context.WithoutCancel(t.Context()), func(q *dbsqlc.Queries) error {
			if _, err := activity.Append(t.Context(), q, activity.Entry{Type: activity.TypeDashboardVersionCreated, TargetID: slow, Owner: activity.OnDashboard(slow), Actor: e.by(), Data: map[string]any{"title": "Slow"}}, nil); err != nil {
				return err
			}
			close(inserted)
			<-release
			return nil
		})
	}()
	<-inserted
	e.changed(t, fast, "Fast")

	held := e.read(t, e.reader, agent, activity.Position{}, roomy)
	if !sameTitles(titles(held), "Before") || !held.Held {
		t.Fatalf("while a transaction is open = %v held=%v, want only the change before it, and held", titles(held), held.Held)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after := e.read(t, e.reader, agent, held.Position, roomy)
	if !sameTitles(titles(after), "Slow", "Fast") && !sameTitles(titles(after), "Fast", "Slow") || after.Held {
		t.Fatalf("after it commits = %v held=%v, want both late changes", titles(after), after.Held)
	}
	if again := e.read(t, e.reader, agent, after.Position, roomy); len(again.Groups) != 0 {
		t.Fatalf("a third read showed %v again", titles(again))
	}
}

func TestChangesAreGroupedByKindAndObject(t *testing.T) {
	e := newChangesEnv(t)
	agent := scoped(e.one)
	checkout := e.dashboard(t, e.one, "checkout latency")
	nodes := e.dashboard(t, e.one, "nodes")
	e.changed(t, checkout, "checkout latency")
	e.changed(t, nodes, "nodes")
	e.changed(t, checkout, "checkout latency")
	redis := e.observation(t, e.one, "Redis failover")
	e.append(t, e.d.DB, activity.Entry{Type: activity.TypeObservationCreated, TargetID: redis, Owner: activity.OnObservation(redis), Actor: e.by(), Data: map[string]any{"title": "Redis failover"}})

	s := e.read(t, e.reader, agent, activity.Position{}, roomy)
	want := "2 dashboards changed (checkout latency: 2 changes, nodes: 1 change)\n1 observation changed (Redis failover: 1 change)"
	if s.Text() != want {
		t.Errorf("text =\n%s\nwant\n%s", s.Text(), want)
	}
}

func TestTheBudgetCutsTheSummaryAndTheNextReadContinuesWithoutRepeats(t *testing.T) {
	e := newChangesEnv(t)
	agent := scoped(e.one)
	var names []string
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo"} {
		e.changed(t, e.dashboard(t, e.one, name), name)
		names = append(names, name)
	}

	var seen []string
	at := activity.Position{}
	reads := 0
	for {
		s := e.read(t, e.reader, agent, at, 70)
		if len(s.Text()) > 70 && len(s.Groups[0].Objects) > 1 {
			t.Fatalf("summary of %d bytes is over the budget of 70", len(s.Text()))
		}
		seen = append(seen, titles(s)...)
		at = s.Position
		reads++
		if !s.Cut {
			break
		}
		if reads > 10 {
			t.Fatal("reads never finished")
		}
	}
	if !sameTitles(seen, names...) || reads < 2 {
		t.Errorf("seen %v in %d reads, want each of %v once over several reads", seen, reads, names)
	}
}

func TestABudgetSmallerThanOneLineStillMakesProgress(t *testing.T) {
	e := newChangesEnv(t)
	agent := scoped(e.one)
	e.changed(t, e.dashboard(t, e.one, "alpha"), "alpha")
	e.changed(t, e.dashboard(t, e.one, "bravo"), "bravo")

	first := e.read(t, e.reader, agent, activity.Position{}, 1)
	second := e.read(t, e.reader, agent, first.Position, 1)
	if !sameTitles(titles(first), "alpha") || !first.Cut || !sameTitles(titles(second), "bravo") {
		t.Errorf("reads = %v cut=%v then %v", titles(first), first.Cut, titles(second))
	}
}

func (e *changesEnv) bookmark(t *testing.T, age string) activity.Position {
	t.Helper()
	e.changed(t, e.dashboard(t, e.one, "anchor"), "anchor")
	head, _, err := e.store.Start(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE activity SET created_at = now() - $1::interval WHERE seq = $2`, age, head.Seq())
	return head
}

func (e *changesEnv) aged(t *testing.T, title, age string) {
	t.Helper()
	e.changed(t, e.dashboard(t, e.one, title), title)
	e.d.Exec(t, `UPDATE activity SET created_at = now() - $1::interval WHERE data->>'title' = $2`, age, title)
}

func TestAFirstRunReadsOnlyTheLastSevenDays(t *testing.T) {
	e := newChangesEnv(t)
	e.aged(t, "ancient", "40 days")
	e.aged(t, "old", "10 days")
	e.aged(t, "recent", "2 days")

	if got := titles(e.read(t, e.reader, scoped(e.one), activity.Position{}, roomy)); !sameTitles(got, "recent") {
		t.Errorf("first run = %v, want only the last 7 days", got)
	}
}

func TestABookmarkOlderThanThirtyDaysReadsOnlyTheLastSevenDays(t *testing.T) {
	e := newChangesEnv(t)
	bookmark := e.bookmark(t, "40 days")
	e.aged(t, "old", "10 days")
	e.aged(t, "recent", "2 days")

	if got := titles(e.read(t, e.reader, scoped(e.one), bookmark, roomy)); !sameTitles(got, "recent") {
		t.Errorf("a 40 day old bookmark = %v, want only the last 7 days", got)
	}
}

func TestABookmarkWhoseRowWasPrunedReadsOnlyTheLastSevenDays(t *testing.T) {
	e := newChangesEnv(t)
	e.aged(t, "old", "10 days")
	e.aged(t, "recent", "2 days")

	if got := titles(e.read(t, e.reader, scoped(e.one), activity.At(1, 999999), roomy)); !sameTitles(got, "recent") {
		t.Errorf("a bookmark with no row = %v, want only the last 7 days", got)
	}
}

func TestABookmarkWithinThirtyDaysReadsEverythingSinceIt(t *testing.T) {
	e := newChangesEnv(t)
	bookmark := e.bookmark(t, "12 days")
	e.aged(t, "old", "10 days")
	e.aged(t, "recent", "2 days")

	if got := titles(e.read(t, e.reader, scoped(e.one), bookmark, roomy)); !sameTitles(got, "old", "recent") {
		t.Errorf("a 12 day old bookmark = %v, want both changes", got)
	}
}

func TestAnErrorFromTheLogIsReturned(t *testing.T) {
	e := newChangesEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Changes(ctx, e.store, e.reader, Scope{}, activity.Position{}, time.Now(), roomy); err == nil {
		t.Error("a canceled read returned no error")
	}
}

func TestCountPluralizesNounsEndingInSibilants(t *testing.T) {
	for _, c := range []struct {
		n    int
		noun string
		want string
	}{{1, "dashboard", "1 dashboard"}, {2, "dashboard", "2 dashboards"}, {2, "saved search", "2 saved searches"}, {2, "access", "2 accesses"}, {3, "box", "3 boxes"}, {0, "change", "0 changes"}} {
		if got := count(c.n, c.noun); got != c.want {
			t.Errorf("count(%d, %q) = %q, want %q", c.n, c.noun, got, c.want)
		}
	}
}

func TestAnObjectWithNoTitleOrIDIsNamedUnnamed(t *testing.T) {
	if got := (Object{}).label(); got != "unnamed" {
		t.Errorf("label = %q", got)
	}
	if got := (Object{ID: "abc"}).label(); got != "abc" {
		t.Errorf("label = %q", got)
	}
}
