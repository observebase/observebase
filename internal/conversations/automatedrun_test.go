package conversations_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const resultText = "checkout p99 is 912 ms"

type agentChatBody struct {
	NextCursor *string `json:"next_cursor"`
	TotalCount *int    `json:"total_count"`
	Messages   []struct {
		ID        string           `json:"id"`
		ChatID    string           `json:"chat_id"`
		Kind      string           `json:"kind"`
		Body      string           `json:"body"`
		CreatedAt string           `json:"created_at"`
		Actor     actorOut         `json:"actor"`
		Context   []map[string]any `json:"context"`
		Wake      map[string]any   `json:"wake"`
		RunNow    bool             `json:"run_now"`
		Run       map[string]any   `json:"run"`
		Thread    map[string]any   `json:"thread"`
		Reactions []map[string]any `json:"reactions"`
		Automated *struct {
			Trigger      string  `json:"trigger"`
			State        *string `json:"state"`
			ResultHidden bool    `json:"result_hidden"`
		} `json:"automated"`
	} `json:"messages"`
}

func (b agentChatBody) ids() []string {
	out := make([]string, len(b.Messages))
	for i, m := range b.Messages {
		out[i] = m.ID
	}
	return out
}

type watched struct {
	w                        *world
	agent, feed, observation pgtype.UUID
}

func (w *world) watched(t *testing.T, owner auth.Principal, folder pgtype.UUID) watched {
	t.Helper()
	observation := w.observation(t, owner, folder, "Watcher")
	agent, feed := w.customAgent(t, "Watcher", owner, observation)
	return watched{w: w, agent: agent, feed: feed, observation: observation}
}

func (a watched) run(t *testing.T, kind, refs string, minute int) (message, run pgtype.UUID) {
	t.Helper()
	at := fmt.Sprintf("2026-12-01T10:%02d:00Z", minute)
	message = a.w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs, digest, last_reply_at, created_at)
VALUES (`+workspaceLiteral+`, $1, $2, 'agent', $3, 'Watcher', $4, $5, jsonb_build_object('v', 1, 'root', $4::text), $6, $6) RETURNING id`, a.feed, kind, a.agent, resultText, refs, at)
	run = a.w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, observation_id, input)
SELECT `+workspaceLiteral+`, $1, $2, $2, 'ask', 'ask', 'user', a.owner_id, 'Ada', 'user', 'succeeded', a.id, $4, '{"prompt":"look"}' FROM agents a WHERE a.id = $3 RETURNING id`, a.feed, message, a.agent, a.observation)
	a.w.exec(t, `UPDATE messages SET run_id = $1 WHERE id = $2`, run, message)
	a.w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, run_id) VALUES (`+workspaceLiteral+`, $1, $2, 'run', 'agent', $3, 'Watcher', $4, $5)`, a.feed, message, a.agent, resultText, run)
	return message, run
}

func (a watched) scheduled(t *testing.T, minute int) (message, run pgtype.UUID) {
	t.Helper()
	return a.run(t, "wake", `{"wake":{"trigger_id":"0190a5c0-0000-7000-8000-0000000000d1","trigger_kind":"schedule","trigger_text":"every day where team=`+resultText+`","value":"`+resultText+`"}}`, minute)
}

func (a watched) chatOf(t *testing.T, by auth.Principal) string {
	t.Helper()
	return a.w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, owner_kind, owner_id, responder_id) VALUES (`+workspaceLiteral+`, 'agent', $1, 'private', 'user', $2, $1) RETURNING id`, a.agent, id(t, by.ID)).String()
}

func (a watched) question(t *testing.T, chat string, by auth.Principal, body string, minute int) string {
	t.Helper()
	return a.w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, created_at) VALUES (`+workspaceLiteral+`, $1, 'user', $2, $3, $4, $5) RETURNING id`,
		id(t, chat), id(t, by.ID), by.Name, body, fmt.Sprintf("2026-12-01T10:%02d:00Z", minute)).String()
}

func (w *world) agentMessages(t *testing.T, as, chat, query string) agentChatBody {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, messagesOf(chat)+query, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[agentChatBody](t, rec)
}

func TestPagingThroughAnAgentChatReturnsRunsAndQuestionsOnceInTimeOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	a := w.watched(t, ada, w.general)
	chat := a.chatOf(t, ada)
	w.sharedMessage(t, a.feed, ada, "asked in the shared chat before")
	var newestFirst []string
	for minute := range 7 {
		if minute%2 == 0 {
			message, _ := a.scheduled(t, minute)
			newestFirst = append(newestFirst, message.String())
		} else {
			newestFirst = append(newestFirst, a.question(t, chat, ada, "What moved?", minute))
		}
	}
	tied, _ := a.scheduled(t, 6)
	newestFirst = append(newestFirst, tied.String())
	slices.Reverse(newestFirst)
	if newestFirst[0] < newestFirst[1] {
		newestFirst[0], newestFirst[1] = newestFirst[1], newestFirst[0]
	}

	var paged []string
	query := "?limit=3"
	for page := 0; ; page++ {
		got := w.agentMessages(t, "Ada", chat, query)
		if (got.TotalCount != nil) != (page == 0) || page == 0 && *got.TotalCount != len(newestFirst) {
			t.Errorf("page %d total = %v, want %d on the first page only", page, got.TotalCount, len(newestFirst))
		}
		paged = append(paged, got.ids()...)
		if got.NextCursor == nil {
			break
		}
		query = "?limit=3&cursor=" + *got.NextCursor
	}
	if !slices.Equal(paged, newestFirst) {
		t.Errorf("paged = %v\nwant    %v", paged, newestFirst)
	}
}

func TestTwoPeopleSeeTheSameScheduledRunAndNotEachOthersQuestions(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada, grace := w.user(t, "Ada", auth.RoleEditor), w.user(t, "Grace", auth.RoleViewer)
	a := w.watched(t, ada, w.general)
	run, runID := a.scheduled(t, 1)
	for _, p := range []auth.Principal{ada, grace} {
		chat := a.chatOf(t, p)
		own := a.question(t, chat, p, p.Name+" asks", 2)
		got := w.agentMessages(t, p.Name, chat, "")
		if !slices.Equal(got.ids(), []string{own, run.String()}) {
			t.Fatalf("%s reads %v", p.Name, got.ids())
		}
		if m := got.Messages[0]; m.ChatID != chat || m.Automated != nil {
			t.Errorf("%s's own question = %+v", p.Name, m)
		}
		m := got.Messages[1]
		if m.ChatID != a.feed.String() || m.Body != resultText || m.Automated == nil || m.Automated.Trigger != "schedule" || m.Automated.ResultHidden || m.Automated.State == nil || *m.Automated.State != "succeeded" {
			t.Errorf("%s reads the run as %+v", p.Name, m)
		}
		if m.Run["id"] != runID.String() || m.Thread["replies"] != float64(1) || m.Wake["trigger_kind"] != "schedule" {
			t.Errorf("%s reads the run %v, thread %v, wake %v", p.Name, m.Run, m.Thread, m.Wake)
		}
	}
}

func TestAReaderWithoutTheObservationSeesThatARunHappenedAndNothingOfItsResult(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada, bob := w.user(t, "Ada", auth.RoleEditor, "sre"), w.user(t, "Bob", auth.RoleEditor)
	a := w.watched(t, ada, w.restricted(t, "Secret", "sre"))
	scheduled, runID := a.scheduled(t, 1)
	w.exec(t, `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji) VALUES (`+workspaceLiteral+`, $1, 'user', $2, 'Ada', '👍')`, scheduled, id(t, ada.ID))
	manual, _ := a.run(t, "system", `{"run_now":true}`, 2)
	chat := a.chatOf(t, bob)

	rec := w.api.do(t, "Bob", http.MethodGet, messagesOf(chat), "")
	wantStatus(t, rec, http.StatusOK)
	for _, secret := range []string{resultText, runID.String(), "0190a5c0-0000-7000-8000-0000000000d1", "Ada", a.observation.String()} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("Bob's chat carries %q: %s", secret, rec.Body.String())
		}
	}
	got := decode[agentChatBody](t, rec)
	if !slices.Equal(got.ids(), []string{manual.String(), scheduled.String()}) || got.TotalCount == nil || *got.TotalCount != 2 {
		t.Fatalf("Bob reads %+v", got)
	}
	for i, trigger := range []string{"run_now", "schedule"} {
		m := got.Messages[i]
		if m.Automated == nil || m.Automated.Trigger != trigger || !m.Automated.ResultHidden || m.Automated.State == nil || *m.Automated.State != "succeeded" || m.CreatedAt == "" {
			t.Errorf("Bob reads the %s run as %+v", trigger, m)
		}
		if m.Body != "" || m.Run != nil || m.Thread != nil || m.Wake != nil || len(m.Context) != 0 || len(m.Reactions) != 0 || m.RunNow != (trigger == "run_now") {
			t.Errorf("Bob reads more than the trigger, time and state: %+v", m)
		}
	}

	wantError(t, w.api.do(t, "Bob", http.MethodGet, messagesOf(a.feed.String()), ""), http.StatusNotFound, "not_found", "")
	if inThread := w.api.do(t, "Bob", http.MethodGet, messagesOf(chat)+"?thread_id="+scheduled.String(), ""); strings.Contains(inThread.Body.String(), resultText) {
		t.Errorf("the run's thread opens through Bob's own chat: %s", inThread.Body.String())
	}
	if may, err := w.queue.MayReadRuns(ctxAs(t, bob), bob, []pgtype.UUID{runID}); err != nil || may[runID] {
		t.Errorf("Bob may read the run page: %t %v", may[runID], err)
	}
}

func TestAccessToTheObservationIsReadAgainEachTimeTheChatIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada, bob := w.user(t, "Ada", auth.RoleEditor), w.user(t, "Bob", auth.RoleEditor)
	a := w.watched(t, ada, w.general)
	a.scheduled(t, 1)
	chat := a.chatOf(t, bob)
	if m := w.agentMessages(t, "Bob", chat, "").Messages[0]; m.Body != resultText {
		t.Fatalf("Bob reads %+v while the observation is open", m)
	}
	w.exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, w.restricted(t, "Secret", "sre"), a.observation)
	if m := w.agentMessages(t, "Bob", chat, "").Messages[0]; m.Body != "" || !m.Automated.ResultHidden {
		t.Errorf("Bob reads %+v after the observation moved out of reach", m)
	}
}

func TestAReplyToAnAutomatedRunIsRefusedAndTheRunCanBeAskedAboutAsContext(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada, bob := w.user(t, "Ada", auth.RoleEditor, "sre"), w.user(t, "Bob", auth.RoleEditor)
	a := w.watched(t, ada, w.restricted(t, "Secret", "sre"))
	message, run := a.scheduled(t, 1)
	reply := `{"body":"why?","thread_id":"` + message.String() + `"}`
	wantCode(t, w, "Ada", messagesOf(a.chatOf(t, ada)), reply, http.StatusUnprocessableEntity, "chat_not_postable")
	wantCode(t, w, "Bob", messagesOf(a.chatOf(t, bob)), reply, http.StatusNotFound, "not_found")
	wantCode(t, w, "Ada", messagesOf(a.feed.String()), reply, http.StatusUnprocessableEntity, "chat_not_postable")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE body = 'why?'`); n != 0 {
		t.Errorf("the refused replies wrote %d messages", n)
	}

	refs, dropped, err := w.queue.CheckContext(ctxAs(t, ada), ada, []revisions.ContextRef{{Kind: revisions.ContextRun, ID: run.String()}})
	if err != nil || dropped != 0 || len(refs) != 1 || refs[0].ID != run.String() || refs[0].Name == "" {
		t.Errorf("Ada attaches the run as %+v, dropped %d, %v", refs, dropped, err)
	}
	if refs, dropped, err := w.queue.CheckContext(ctxAs(t, bob), bob, []revisions.ContextRef{{Kind: revisions.ContextRun, ID: run.String()}}); err != nil || dropped != 1 || len(refs) != 0 {
		t.Errorf("Bob attaches a run Bob cannot read as %+v, dropped %d, %v", refs, dropped, err)
	}
}

func (a watched) answered(t *testing.T, owner auth.Principal, minute int) pgtype.UUID {
	t.Helper()
	_, run := a.scheduled(t, minute)
	a.w.exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, observation_id, title, markdown, evidence, time_from, time_to, created_by_kind, created_by_id, created_by_name, observe_worthy)
VALUES (`+workspaceLiteral+`, $1, $1, $2, 'Checkout is slow', $3, '[]', now() - interval '1 hour', now(), 'user', $4, $5, false)`, run, a.observation, resultText, id(t, owner.ID), owner.Name)
	return run
}

func TestTheCardOfARunStaysWithoutAnObservationThatIsOutOfReach(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	a := w.watched(t, ada, w.general)
	run := a.answered(t, ada, 1)
	ref := objects.Ref{Kind: revisions.ContextRun, ID: run.String()}
	kinds := objects.New(w.queue.Objects()...)
	for _, tc := range []struct{ name, hide string }{
		{"hidden", `UPDATE observations SET folder_id = '` + w.restricted(t, "Secret", "sre").String() + `' WHERE id = $1`},
		{"deleted", `UPDATE observations SET folder_id = general_folder_id(), deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = created_by_id, deleted_by_name = 'Ada' WHERE id = $1`},
	} {
		w.exec(t, tc.hide, a.observation)
		card, err := kinds.Card(ctxAs(t, ada), ada, ref, 0)
		if err != nil || card.Title != "Checkout is slow" || !strings.Contains(card.Text, resultText) {
			t.Errorf("the card of a run whose observation is %s = %+v, %v", tc.name, card, err)
		}
		if card.Folder != "" || card.AdminsOnly || slices.ContainsFunc(card.Links, func(l objects.Ref) bool { return l.Kind == revisions.ContextObservation }) {
			t.Errorf("the card names the %s observation: %+v", tc.name, card)
		}
	}
}

func TestARunInAnAdminsOnlyFolderIsLeftOutAndTheOtherReferencesStay(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	root := w.user(t, "Root", auth.RoleAdmin)
	open, secret := w.watched(t, root, w.general), w.observation(t, root, w.general, "Secret")
	kept := open.answered(t, root, 1)
	withheld := open.answered(t, root, 2)
	w.exec(t, `UPDATE runs SET observation_id = $1 WHERE id = $2`, secret, withheld)
	w.exec(t, `UPDATE answers SET observation_id = $1 WHERE run_id = $2`, secret, withheld)
	w.exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2`, foldertest.AdminsOnly(t, w.db, "Admins"), secret)

	inSharedRun := datasource.WithAccess(auth.WithPrincipal(t.Context(), root), datasource.Access{By: root, Audience: datasource.AudienceEveryone})
	named := []transcript.Ref{{Kind: revisions.ContextRun, ID: withheld.String()}, {Kind: revisions.ContextRun, ID: kept.String()}}
	view := transcript.View{Reader: objects.Reader{InRun: true, ReadsAdmins: true}}
	cards, leftOut, err := transcript.References(inSharedRun, objects.New(w.queue.Objects()...), root, named, nil, view)
	if err != nil || leftOut != 1 || len(cards) != 1 || cards[0].ID != kept.String() {
		t.Errorf("references = %+v, %d left out, %v, want only the run of the open folder", cards, leftOut, err)
	}
	w.exec(t, `UPDATE observations SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = created_by_id, deleted_by_name = 'Root' WHERE id = $1`, secret)
	if card, err := objects.New(w.queue.Objects()...).Card(inSharedRun, root, objects.Ref{Kind: revisions.ContextRun, ID: withheld.String()}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("the card with a deleted observation = %+v, %v, want not found", card, err)
	}
}

func TestTheCardOfAnAutomatedRunCarriesItsAnswerAndAPrivateRunHasNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	a := w.watched(t, ada, w.general)
	run := a.answered(t, ada, 1)
	kinds := objects.New(w.queue.Objects()...)
	card, err := kinds.Card(ctxAs(t, ada), ada, objects.Ref{Kind: revisions.ContextRun, ID: run.String()}, 0)
	if err != nil || card.Title != "Checkout is slow" || !strings.Contains(card.Text, resultText) || card.AdminsOnly || card.Folder != w.general.String() {
		t.Errorf("card = %+v, %v", card, err)
	}

	private := w.postTo(t, "Ada", w.ownAgentChat(t, "Ada", a.agent), `{"body":"What moved?"}`, http.StatusCreated)
	if _, err := kinds.Card(ctxAs(t, ada), ada, objects.Ref{Kind: revisions.ContextRun, ID: private.Run.ID}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("a run of a private chat = %v, want not found", err)
	}
}
