package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/transcript"
)

type proposalWorld struct {
	t        *testing.T
	d        *dbtest.Database
	access   *folders.Access
	notes    *observations.Service
	findings *answers.Service
	runs     *revisions.Service
	desk     *revisions.RunDesk
	routes   http.Handler
	users    knownUsers
	folder   pgtype.UUID
	agent    pgtype.UUID
	notebook pgtype.UUID
}

func (w *proposalWorld) uuid(query string, args ...any) pgtype.UUID {
	w.t.Helper()
	var raw string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), query, args...).Scan(&raw); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *proposalWorld) user(name string, role auth.Role) auth.Principal {
	w.t.Helper()
	id := w.uuid(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role))
	who := auth.Principal{Kind: auth.KindUser, ID: id.String(), Name: name, Role: role}
	w.users[who.ID] = who
	return who
}

func newProposalWorld(t *testing.T) (*proposalWorld, auth.Principal) {
	t.Helper()
	d, logger := dbtest.New(t), slog.New(slog.DiscardHandler)
	w := &proposalWorld{t: t, d: d, access: folders.NewAccess(d.DB), users: knownUsers{}}
	w.notes = observations.New(d.DB, w.access, nil, links.Base{}, logger)
	var err error
	if w.findings, err = answers.New(d.DB, w.access, nil, w.notes, logger); err != nil {
		t.Fatal(err)
	}
	w.runs = revisions.NewService(d.DB, logger, revisions.WithAccess(w.access))
	options := revisions.ObservebaseOptions{
		Finding:            findingOfRequest(w.findings, func(context.Context, answers.Answer) string { return "" }),
		ProposeAnswer:      proposeAnswerOf(w.findings, w.notes),
		ObservationVisible: w.notes.Visible,
	}
	w.desk = revisions.NewRunDesk(w.runs, options)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	revisions.NewObservebaseHandler(w.runs, options).Register(auth.NewRoutes(engine.Group("", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), w.users[c.GetHeader("X-User")]))
	})))
	w.routes = engine

	owner := w.user("Olga", auth.RoleEditor)
	w.folder = foldertest.Open(t, d, "Payments")
	agents := studio.New(studio.Config{
		DB: d.DB, Access: w.access, Observations: w.notes, Tools: allowAnyTool{}, Principals: w.users, Runs: noRuns{},
		DatasourceReadable: func(context.Context, auth.Principal, string) bool { return true },
		Choice:             func(context.Context, *string, *string) (string, error) { return "", nil },
		Priced:             func(context.Context, *string) (bool, error) { return true, nil },
		Logger:             logger,
	})
	made, err := agents.Create(t.Context(), owner, studio.Input{Name: "Checkout", Instructions: "Watch checkout for errors.", ObservationFolderID: w.folder})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.agent.Scan(made.ID), w.notebook.Scan(made.ObservationID)); err != nil {
		t.Fatal(err)
	}
	return w, owner
}

func (w *proposalWorld) question(by auth.Principal) pgtype.UUID {
	w.t.Helper()
	chat := w.uuid(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ('00000000-0000-0000-0000-000000000001', 'home', 'private', 'user', $1) RETURNING id`, by.ID)
	run := w.uuid(`INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, agent_id)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{}', 'user', $1, $2, 'user', $3) RETURNING id`, by.ID, by.Name, w.agent)
	w.d.Exec(w.t, `INSERT INTO messages (id, workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ($1, '00000000-0000-0000-0000-000000000001', $2, 'user', $3, $4, 'my private question')`, run, chat, by.ID, by.Name)
	w.d.Exec(w.t, `UPDATE runs SET conversation_id = $1, message_id = $2, state = 'succeeded' WHERE id = $2`, chat, run)
	return run
}

func (w *proposalWorld) answered(by auth.Principal) pgtype.UUID {
	w.t.Helper()
	run := w.question(by)
	to := time.Now().UTC()
	_, _, err := w.findings.Save(auth.WithPrincipal(w.t.Context(), by), by, answers.SaveInput{
		AgentRequestID: run, Title: "Pods ran out of memory", Markdown: "The checkout pods hit their limit.", From: to.Add(-time.Hour), To: to,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return run
}

func (w *proposalWorld) propose(by auth.Principal, run pgtype.UUID, status int) map[string]any {
	w.t.Helper()
	req := httptest.NewRequestWithContext(w.t.Context(), http.MethodPost, "/runs/"+run.String()+"/proposal", http.NoBody)
	req.Header.Set("X-User", by.ID)
	rec := httptest.NewRecorder()
	w.routes.ServeHTTP(rec, req)
	if rec.Code != status {
		w.t.Fatalf("%s proposes: %d %s, want %d", by.Name, rec.Code, rec.Body, status)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		w.t.Fatal(err)
	}
	return body
}

func (w *proposalWorld) block(body map[string]any) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(body["block_id"]); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *proposalWorld) wantReaders(when string, run pgtype.UUID, readers map[bool][]auth.Principal) {
	w.t.Helper()
	for reads, people := range readers {
		for _, who := range people {
			raw, pageErr := w.desk.Run(w.t.Context(), run, who, 0)
			_, answerErr := w.findings.Read(w.t.Context(), who, run)
			if (pageErr == nil) != reads || (answerErr == nil) != reads {
				w.t.Errorf("%s: %s reads the run page (%v) and the answer (%v), want %v", when, who.Name, pageErr, answerErr, reads)
				continue
			}
			if !reads {
				if !errors.Is(pageErr, revisions.ErrRequestNotFound) || !errors.Is(answerErr, answers.ErrNotFound) {
					w.t.Errorf("%s: %s gets %v and %v, want both not found", when, who.Name, pageErr, answerErr)
				}
				continue
			}
			var page struct {
				Redacted bool            `json:"redacted"`
				ReadOnly bool            `json:"read_only"`
				Prompt   string          `json:"prompt"`
				ChatID   *string         `json:"chat_id"`
				Finding  json.RawMessage `json:"finding"`
			}
			if err := json.Unmarshal(raw, &page); err != nil {
				w.t.Fatal(err)
			}
			if !page.Redacted || !page.ReadOnly || page.Prompt != "" || page.ChatID != nil || len(page.Finding) < 10 {
				w.t.Errorf("%s: %s reads the page %s, want the answer without the conversation", when, who.Name, raw)
			}
		}
	}
}

func (w *proposalWorld) noted() []transcript.Note {
	w.t.Helper()
	notes, _, err := transcript.ReadNotes(w.t.Context(), w.d.Queries(), transcript.NotesRequest{AgentID: w.agent}, folders.Levels{})
	if err != nil {
		w.t.Fatal(err)
	}
	return notes
}

func TestAProposedAnswerOpensToEditorsAndAKeptOneToEveryReader(t *testing.T) {
	t.Parallel()
	w, owner := newProposalWorld(t)
	editor, asker, other, viewer := w.user("Ed", auth.RoleEditor), w.user("Cora", auth.RoleCommenter), w.user("Carl", auth.RoleCommenter), w.user("Vic", auth.RoleViewer)
	run := w.answered(asker)
	w.wantReaders("before", run, map[bool][]auth.Principal{false: {owner, editor, other, viewer}})

	w.propose(owner, run, http.StatusNotFound)
	first := w.propose(asker, run, http.StatusCreated)
	again := w.propose(asker, run, http.StatusOK)
	if first["state"] != "requested" || first["observation_id"] != w.notebook.String() || again["block_id"] != first["block_id"] || again["replayed"] != true {
		t.Errorf("proposed %v, then %v", first, again)
	}
	w.wantReaders("proposed", run, map[bool][]auth.Principal{true: {owner, editor}, false: {other, viewer}})
	if notes := w.noted(); len(notes) != 0 {
		t.Errorf("a run reads the proposed block: %+v", notes)
	}

	inbox := func(who auth.Principal) []activity.InboxItem {
		t.Helper()
		page, err := activity.NewStore(w.d.DB, w.access).Inbox(t.Context(), who, activity.ViewEverything, activity.TriageUnread, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		return page.Items
	}
	eventually(t, "the proposal in the owner's Inbox", nil, func() bool { return len(inbox(owner)) > 0 })
	if got := inbox(owner); len(got) != 1 || got[0].Reason != activity.ReasonRequestedBlock || got[0].Actor.Name != "Cora" {
		t.Errorf("the owner's Inbox holds %+v, want the proposal by Cora", got)
	}
	if got := inbox(editor); slices.ContainsFunc(got, func(i activity.InboxItem) bool { return i.Reason == activity.ReasonRequestedBlock }) {
		t.Errorf("another editor's Inbox holds %+v", got)
	}

	block := w.block(first)
	var refusal *lifecycle.Refusal
	if _, err := w.notes.KeepBlock(t.Context(), asker, block, 1, pgtype.UUID{}); !errors.As(err, &refusal) {
		t.Errorf("a Commenter keeps the proposed block: %v", err)
	}
	if _, err := w.notes.KeepBlock(t.Context(), editor, block, 1, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	w.wantReaders("kept", run, map[bool][]auth.Principal{true: {owner, editor, other, viewer}})
	if notes := w.noted(); len(notes) != 1 || notes[0].Title != "Pods ran out of memory" || notes[0].Text != "The checkout pods hit their limit." {
		t.Errorf("the next run reads %+v, want the kept answer", notes)
	}

	hidden := foldertest.Restricted(t, w.d, "Secret", "sre")
	w.d.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, hidden, w.notebook)
	w.wantReaders("moved to a restricted folder", run, map[bool][]auth.Principal{false: {editor, other, viewer}})
}

func TestADiscardedProposalClosesTheAnswerAgain(t *testing.T) {
	t.Parallel()
	w, owner := newProposalWorld(t)
	asker := w.user("Cora", auth.RoleCommenter)
	run := w.answered(asker)
	block := w.block(w.propose(asker, run, http.StatusCreated))
	if err := w.notes.DiscardBlock(t.Context(), owner, block, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	w.wantReaders("discarded", run, map[bool][]auth.Principal{false: {owner}})
}

func TestAnEditorsProposalWaitsToBeKeptToo(t *testing.T) {
	t.Parallel()
	w, owner := newProposalWorld(t)
	if got := w.propose(owner, w.answered(owner), http.StatusCreated); got["state"] != "requested" {
		t.Errorf("an Editor's proposal is %v", got)
	}
}

func TestAProposalIsRefusedWithoutAnAnswerOrAccessToTheObservation(t *testing.T) {
	t.Parallel()
	w, _ := newProposalWorld(t)
	asker, viewer := w.user("Cora", auth.RoleCommenter), w.user("Vic", auth.RoleViewer)
	if got := w.propose(asker, w.question(asker), http.StatusConflict); got["code"] != "no_answer" {
		t.Errorf("no answer = %v", got)
	}
	w.propose(viewer, w.answered(viewer), http.StatusForbidden)

	kept := w.answered(asker)
	w.d.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, kept)
	if got := w.propose(asker, kept, http.StatusConflict); got["code"] != folders.CodeRestrictedAnswer {
		t.Errorf("an answer kept with Admins = %v", got)
	}

	run := w.answered(asker)
	w.d.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, foldertest.Restricted(t, w.d, "Secret", "sre"), w.notebook)
	hidden := w.propose(asker, run, http.StatusNotFound)
	w.d.Exec(t, `UPDATE agents SET deleted_at = now() WHERE id = $1`, w.agent)
	if gone := w.propose(asker, run, http.StatusNotFound); gone["error"] != hidden["error"] || gone["code"] != hidden["code"] {
		t.Errorf("a deleted agent answers %v, a hidden observation %v", gone, hidden)
	}
	if n := w.count(`SELECT count(*) FROM observation_blocks`); n != 0 {
		t.Errorf("%d blocks after the refusals", n)
	}
}

func (w *proposalWorld) count(query string) int {
	w.t.Helper()
	var n int
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), query).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
