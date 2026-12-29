package conversations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

type answeredRun struct {
	name string
	run  pgtype.UUID
}

type answerPage struct {
	w       *world
	ed      auth.Principal
	board   pgtype.UUID
	thread  pgtype.UUID
	answers []answeredRun
}

func (w *world) answerPage(t testing.TB, ed auth.Principal) *answerPage {
	t.Helper()
	board := w.dashboard(t, ed, w.general, "Checkout")
	root := w.open(t, ed.Name, `{"target":"dashboard:`+board.String()+`","body":"Why is checkout slow?"}`)
	return &answerPage{w: w, ed: ed, board: board, thread: id(t, root.Thread.ID)}
}

func (p *answerPage) list() string {
	return "/api/v1/threads?limit=500&target=dashboard:" + p.board.String()
}

func (p *answerPage) answered(t testing.TB, name string, in answers.SaveInput, set string, args ...any) pgtype.UUID {
	t.Helper()
	w := p.w
	run := w.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES (`+workspaceLiteral+`, $1, 'ask', 'ask', jsonb_build_object('prompt', 'why', 'thread_message_id', $5::uuid), $2, $3, $4, 'user') RETURNING id`, p.board, string(p.ed.Kind), p.ed.ID, p.ed.Name, p.thread)
	in.AgentRequestID, in.Title, in.Markdown, in.From, in.To = run, name, "The cache is cold.", from, to
	if _, _, err := w.answers.Save(ctxAs(t, p.ed), p.ed, in); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, run_id)
		SELECT workspace_id, conversation_id, id, 'run', author_kind, author_id, author_name, 'done', $2 FROM messages WHERE id = $1`, p.thread, run)
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, run)
	if set != "" {
		w.exec(t, `UPDATE runs SET `+set+` WHERE id = $1`, append([]any{run}, args...)...)
	}
	p.answers = append(p.answers, answeredRun{name: name, run: run})
	return run
}

func (p *answerPage) privateChat(t testing.TB) pgtype.UUID {
	t.Helper()
	return p.w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES (`+workspaceLiteral+`, 'home', 'private', 'user', $1) RETURNING id`, p.ed.ID)
}

func (p *answerPage) sharedFromAPrivateChat(t testing.TB, name string, thread pgtype.UUID) pgtype.UUID {
	t.Helper()
	message := p.w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body)
		SELECT workspace_id, conversation_id, id, author_kind, author_id, author_name, 'look' FROM messages WHERE id = $1 RETURNING id`, thread)
	return p.answered(t, name, answers.SaveInput{}, `dashboard_id = NULL, conversation_id = $2, input = input || jsonb_build_object('thread_message_id', $3::uuid)`, p.privateChat(t), message)
}

func (p *answerPage) matrix(t *testing.T) {
	t.Helper()
	w, ed := p.w, p.ed
	secretFolder, vaultFolder := w.restricted(t, "Secret", "sre"), foldertest.AdminsOnly(t, w.db, "Vault")
	root := w.superuser(t, "maker")
	secret, vault := w.dashboard(t, root, secretFolder, "Secret board"), w.dashboard(t, root, vaultFolder, "Vault board")
	trashed, purged := w.dashboard(t, ed, w.general, "Trashed"), w.dashboard(t, ed, w.general, "Purged")
	open := w.observation(t, ed, w.general, "Open observation")
	hidden, kept := w.observation(t, root, secretFolder, "Secret observation"), w.observation(t, root, vaultFolder, "Vault observation")
	secretThread := id(t, w.open(t, root.Name, `{"target":"dashboard:`+secret.String()+`","body":"Private talk"}`).Thread.ID)

	p.answered(t, "on this dashboard", answers.SaveInput{}, "")
	p.answered(t, "of another person", answers.SaveInput{}, `requested_by_id = $2, requested_by_name = 'maker'`, root.ID)
	p.answered(t, "asks on another dashboard", answers.SaveInput{AskDashboardID: trashed}, "")
	asksSecret := p.answered(t, "asks on a restricted dashboard", answers.SaveInput{}, "")
	w.exec(t, `UPDATE answers SET ask_dashboard_id = $2 WHERE run_id = $1`, asksSecret, secret)
	onDashboard := func(name string, dashboard pgtype.UUID) {
		run := p.answered(t, name, answers.SaveInput{}, `dashboard_id = $2`, dashboard)
		w.exec(t, `UPDATE answers SET dashboard_id = $2 WHERE run_id = $1`, run, dashboard)
	}
	inObservation := func(name string, observation pgtype.UUID) {
		run := p.answered(t, name, answers.SaveInput{}, `dashboard_id = NULL, observation_id = $2, kind = 'investigate'`, observation)
		w.exec(t, `UPDATE answers SET observation_id = $2, kept_at = now(), dashboard_id = NULL WHERE run_id = $1`, run, observation)
	}
	onDashboard("on a restricted dashboard", secret)
	onDashboard("on a trashed dashboard", trashed)
	onDashboard("on a purged dashboard", purged)
	inObservation("in an observation", open)
	inObservation("in a restricted observation", hidden)
	p.sharedFromAPrivateChat(t, "shared into this thread", p.thread)
	p.sharedFromAPrivateChat(t, "shared into a restricted thread", secretThread)
	sharedObservation := p.sharedFromAPrivateChat(t, "shared here, in a restricted observation", p.thread)
	w.exec(t, `UPDATE answers SET observation_id = $2, kept_at = now() WHERE run_id = $1`, sharedObservation, hidden)
	p.answered(t, "in a private chat", answers.SaveInput{}, `dashboard_id = NULL, conversation_id = $2, input = input - 'thread_message_id'`, p.privateChat(t))
	p.answered(t, "in a private chat about this dashboard", answers.SaveInput{}, `conversation_id = $2, input = input - 'thread_message_id'`, p.privateChat(t))
	p.answered(t, "of a run that saved a version", answers.SaveInput{}, `result_version = 1`)
	p.answered(t, "of a panel suggestion", answers.SaveInput{}, `intent = 'suggest'`)
	onDashboard("on an Admins only dashboard", vault)
	inObservation("in an Admins only observation", kept)
	p.answered(t, "read restricted data", answers.SaveInput{}, `read_restricted = true`)
	deleted := p.answered(t, "of a deleted run", answers.SaveInput{}, "")
	w.exec(t, `DELETE FROM runs WHERE id = $1`, deleted)
	w.exec(t, `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Seed' WHERE id = $1`, trashed)
	w.exec(t, `DELETE FROM dashboards WHERE id = $1`, purged)
}

func (w *world) oneRunAtATime() *client {
	return newClient(revisions.NewObservebaseHandler(w.queue, revisions.ObservebaseOptions{
		Findings: func(ctx context.Context, by auth.Principal, runs []pgtype.UUID) (map[pgtype.UUID]json.RawMessage, error) {
			read, err := threadAnswers{findings: w.answers}.RunAnswers(ctx, by, runs)
			findings := make(map[pgtype.UUID]json.RawMessage, len(read))
			for run, answer := range read {
				findings[run] = answer.Finding
			}
			return findings, err
		},
	}).Register)
}

func TestThePageShowsEachAnswerExactlyAsTheRunReadDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	p := w.answerPage(t, ed)
	p.matrix(t)
	single := w.oneRunAtATime()
	callers := []auth.Principal{
		ed, w.user(t, "bo", auth.RoleEditor), w.user(t, "vi", auth.RoleViewer), w.user(t, "sam", auth.RoleViewer, "sre"),
		w.user(t, "ad", auth.RoleAdmin), w.superuser(t, "root"), w.key(t, "key", auth.RoleEditor),
	}
	shownTo := map[string][]string{}
	for _, by := range callers {
		single.as(by.Name, by)
		onPage := map[string]*pageAnswer{}
		rec := w.api.do(t, by.Name, http.MethodGet, p.list(), "")
		wantStatus(t, rec, http.StatusOK)
		for _, m := range decode[struct {
			Messages []struct {
				Actor  actorOut    `json:"actor"`
				Answer *pageAnswer `json:"answer"`
			} `json:"messages"`
		}](t, rec).Messages {
			if m.Answer != nil {
				onPage[m.Answer.name(t)] = m.Answer
			}
		}
		for _, a := range p.answers {
			alone := single.do(t, by.Name, http.MethodGet, "/api/v1/runs/"+a.run.String(), "")
			want, got := "", ""
			if alone.Code != http.StatusOK && alone.Code != http.StatusNotFound {
				t.Fatalf("%s reads the run %s: %d %s", by.Name, a.name, alone.Code, alone.Body)
			}
			if alone.Code == http.StatusOK {
				want = string(decode[struct {
					Request pageAnswer `json:"request"`
				}](t, alone).Request.Finding)
			}
			if shown := onPage[a.name]; shown != nil {
				got = string(shown.Finding)
				f, _, err := w.answers.ForRequest(ctxAs(t, by), by, a.run)
				if err != nil || shown.CanSave != f.SavableBy(by) {
					t.Errorf("%s may save the answer %s: page %v, alone %v, %v", by.Name, a.name, shown.CanSave, f.SavableBy(by), err)
				}
				shownTo[a.name] = append(shownTo[a.name], by.Name)
			}
			if want == "null" {
				want = ""
			}
			if got != want {
				t.Errorf("%s reads the answer %s:\non the page %s\nalone       %s", by.Name, a.name, got, want)
			}
		}
	}
	const everyone = "ed bo vi sam ad root key"
	readers := map[string]string{
		"on this dashboard":                        everyone,
		"of another person":                        everyone,
		"asks on another dashboard":                everyone,
		"asks on a restricted dashboard":           everyone,
		"in an observation":                        everyone,
		"shared into this thread":                  everyone,
		"shared here, in a restricted observation": everyone,
		"in a restricted observation":              "ed sam ad root",
		"shared into a restricted thread":          "ed sam ad root",
		"on a restricted dashboard":                "sam ad root",
		"read restricted data":                     "ed ad root",
		"in an Admins only observation":            "ed ad root",
		"on an Admins only dashboard":              "ad root",
		"in a private chat":                        "ed root",
		"in a private chat about this dashboard":   "ed root",
		"on a purged dashboard":                    "root",
	}
	for _, a := range p.answers {
		if got := strings.Join(shownTo[a.name], " "); got != readers[a.name] {
			t.Errorf("the answer %s is read by %q, want %q", a.name, got, readers[a.name])
		}
	}
}

func TestARunOfAnotherWorkspaceShowsNoAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	p := w.answerPage(t, ed)
	run := p.answered(t, "on this dashboard", answers.SaveInput{}, "")
	away := workspace.With(ctxAs(t, ed), workspace.Workspace{ID: dbtest.SeedWorkspace(t, w.db)})
	for where, c := range map[string]struct {
		ctx  context.Context
		want int
	}{"home": {ctxAs(t, ed), 1}, "away": {away, 0}} {
		for _, by := range []auth.Principal{ed, w.superuser(t, "root "+where)} {
			shown, err := w.queue.ShownAnswers(c.ctx, []pgtype.UUID{run}, by)
			found, foundErr := w.answers.ForRequests(c.ctx, by, []pgtype.UUID{run})
			if err != nil || foundErr != nil || len(shown) != c.want || len(found) != c.want {
				t.Errorf("%s at %s reads %d runs and %d answers, want %d; %v, %v", by.Name, where, len(shown), len(found), c.want, err, foundErr)
			}
		}
	}
}

type pageAnswer struct {
	CanSave bool            `json:"can_save"`
	Finding json.RawMessage `json:"finding"`
}

func (a *pageAnswer) name(t *testing.T) string {
	t.Helper()
	var finding struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(a.Finding, &finding); err != nil {
		t.Fatal(err)
	}
	return finding.Title
}

func TestAPageSendsTheSameStatementsForOneAnswerAndForMany(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	p := w.answerPage(t, ed)
	add := func(i int) {
		p.answered(t, fmt.Sprintf("on this dashboard %d", i), answers.SaveInput{AskDashboardID: p.board}, "")
		p.sharedFromAPrivateChat(t, fmt.Sprintf("shared into this thread %d", i), p.thread)
	}
	sent := func(as string) int64 {
		before := w.db.Statements()
		wantStatus(t, w.api.do(t, as, http.MethodGet, p.list(), ""), http.StatusOK)
		return w.db.Statements() - before
	}
	add(0)
	one := map[string]int64{}
	for _, as := range []string{"ed", "bo", "ad"} {
		sent(as)
		one[as] = sent(as)
	}
	for i := range 9 {
		add(i + 1)
	}
	for as, want := range one {
		if got := sent(as); got != want {
			t.Errorf("%s sends %d statements for a page of ten of each answer, want the %d of a page with one", as, got, want)
		}
	}
}
