package observations_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/observations"
)

type acceptedJSON struct {
	Suggestion observations.SuggestionJSON `json:"suggestion"`
	Block      *blockJSON                  `json:"block"`
}

func (w *world) accept(t *testing.T, as string, s observations.SuggestionJSON) acceptedJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, suggestionPath(s, "accept"), "")
	wantStatus(t, rec, http.StatusOK)
	return decode[acceptedJSON](t, rec)
}

func (w *world) suggesters(t *testing.T, as, observation string) string {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+observation+"/history", "")
	wantStatus(t, rec, http.StatusOK)
	history := decode[observations.HistoryJSON](t, rec)
	lines := make([]string, len(history.Versions))
	for i, v := range history.Versions {
		lines[i] = fmt.Sprintf("%d %s", v.Version, v.Author.Name)
		if v.SuggestedBy != nil {
			lines[i] += " from " + v.SuggestedBy.Name
		}
	}
	return strings.Join(lines, ", ")
}

func TestAcceptingAChangeEditsTheBlockOnceAndNamesBothPeople(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "cy", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"))
	block := w.edit(t, "ed", w.blocks(t, "ed", o.ID)[0], "one, edited")
	change := w.suggest(t, "co", block, replacing(2, "better"))
	events := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1`, o.ID)

	wantError(t, w.api.do(t, "cy", http.MethodPost, suggestionPath(change, "accept"), ""), 403, "forbidden_role", "")
	accepted := w.accept(t, "ed", change)
	if s := accepted.Suggestion; s.State != "accepted" || s.OutOfDate || s.DecidedBy == nil || s.DecidedBy.Name != "ed" || len(s.AllowedActions) != 0 {
		t.Errorf("the accepted suggestion = %+v", s)
	}
	if b := accepted.Block; b == nil || b.Body["markdown"] != "better" || b.Version != 3 || b.AgentText {
		t.Errorf("the changed block = %+v", b)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE target_id = $1`, o.ID); n != events+1 {
		t.Errorf("accepting left %d events, want 1", n-events)
	}
	event := w.text(t, `SELECT type || data::text FROM activity WHERE target_id = $1 ORDER BY seq DESC LIMIT 1`, o.ID)
	if !strings.HasPrefix(event, "observation.block_updated") || strings.Contains(event, "better") {
		t.Errorf("the event = %s", event)
	}
	audited := w.db.AuditEvents(t, "observation.change_accept")
	if len(audited) != 1 || audited[0].Data["suggestion_id"] != change.ID || len(w.db.AuditEvents(t, "observation.block_update")) != 1 {
		t.Errorf("audit = %+v", audited)
	}

	w.edit(t, "ed", *accepted.Block, "better still")
	if got := w.suggesters(t, "ed", o.ID); got != "4 ed, 3 ed from co, 1 ed, 1 ed" {
		t.Errorf("history = %s", got)
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(change, "accept"), ""), 409, "invalid_transition", "")

	w.db.Exec(t, `DELETE FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE name = 'co')`)
	w.db.Exec(t, `DELETE FROM users WHERE name = 'co'`)
	if got := w.suggesters(t, "ed", o.ID); got != "4 ed, 3 ed from co, 1 ed, 1 ed" {
		t.Errorf("history once the suggester's account is gone = %s", got)
	}
}

func TestAcceptingARemovalTakesTheBlockOffThePageAndItCanComeBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"))
	block := w.blocks(t, "ed", o.ID)[0]
	removal, other := w.suggest(t, "co", block, suggestedRemoval(1)), w.suggest(t, "co", block, replacing(1, "x"))

	if accepted := w.accept(t, "ed", removal); accepted.Block != nil || accepted.Suggestion.State != "accepted" {
		t.Errorf("accepted = %+v", accepted)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "two@0" {
		t.Errorf("blocks = %s", got)
	}
	if got := w.suggesters(t, "ed", o.ID); got != "2 ed from co, 1 ed, 1 ed" {
		t.Errorf("history = %s", got)
	}
	if got := w.text(t, `SELECT type FROM activity WHERE target_id = $1 ORDER BY seq DESC LIMIT 1`, o.ID); got != "observation.block_removed" {
		t.Errorf("the event = %s", got)
	}
	refusedOutOfDate := func(when string) {
		t.Helper()
		wantError(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(other, "accept"), ""), 409, "version_conflict", "")
		listed := w.openSuggestions(t, "ed", o.ID)
		if len(listed) != 1 || listed[0].ID != other.ID || !listed[0].OutOfDate || !slices.Equal(listed[0].AllowedActions, []string{"reject"}) {
			t.Errorf("%s the other suggestion = %+v", when, listed)
		}
	}
	refusedOutOfDate("without its block")
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+block.ID+"/restore", `{"version":2,"to_version":1}`), http.StatusOK)
	refusedOutOfDate("with its block back")
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one@0,two@1" {
		t.Errorf("blocks = %s", got)
	}
	wantStatus(t, w.api.do(t, "co", http.MethodPost, suggestionPath(other, "withdraw"), ""), http.StatusOK)
}

func TestAnOutdatedChangeIsRefusedAndNothingChanges(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"))
	w.age(t, o.ID, "1 hour")
	then := w.history(t, "ed", o.ID, "").Versions[0].CreatedAt
	block := w.edit(t, "ed", w.blocks(t, "ed", o.ID)[0], "edited")
	change, removal := w.suggest(t, "co", block, replacing(2, "better")), w.suggest(t, "co", block, suggestedRemoval(2))

	body, _ := json.Marshal(map[string]string{"at": then, "updated_at": w.history(t, "ed", o.ID, "").UpdatedAt})
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o.ID+"/history/restore", string(body)), http.StatusOK)
	state := func() string {
		return w.text(t, `SELECT (SELECT string_agg(b::text, ',') FROM observation_blocks b) || (SELECT count(*) FROM observation_block_versions) || (SELECT count(*) FROM activity) || (SELECT updated_at FROM observations WHERE id = $1)`, o.ID)
	}
	before := state()
	for _, s := range []observations.SuggestionJSON{change, removal} {
		rec := w.api.do(t, "ed", http.MethodPost, suggestionPath(s, "accept"), "")
		wantError(t, rec, 409, "version_conflict", "")
		if current := decode[struct {
			Current blockJSON `json:"current"`
		}](t, rec).Current; current.Body["markdown"] != "one" || current.Version != 3 {
			t.Errorf("the current block = %+v", current)
		}
	}
	if state() != before {
		t.Error("a refused suggestion changed the page")
	}
	for _, s := range w.openSuggestions(t, "ed", o.ID) {
		if !s.OutOfDate || s.State != "open" {
			t.Errorf("after the page was restored = %+v", s)
		}
	}
}

func TestAnAcceptedAgentTextKeepsItsMarkAndItsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	c := dbtest.AgentCases[slices.IndexFunc(dbtest.AgentCases, func(c dbtest.AgentCase) bool { return c.Kind == "custom" })]
	o := w.create(t, ed, w.general, "Page", textBlock("one"))
	block := w.blocks(t, "ed", o.ID)[0]
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, visibility, observation_id) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', 'shared', $1) RETURNING id`, o.ID)
	asked := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'ed', 'shorter?') RETURNING id`, chat, ed.ID)
	run := w.run(t, ed, nil, "shorter?")
	w.db.Exec(t, `UPDATE runs SET agent_id = $2, input = input || jsonb_build_object('thread_message_id', $3::text) WHERE id = $1`, run, w.db.AgentOfKind(t, ed.ID, c), asked)
	made, err := w.svc.SuggestChange(ctxAs(t, ed), ed, id(t, block.ID), observations.ChangeSuggestion{Version: 1, Action: observations.SuggestReplace, Body: textBlock("short").Body, RunID: run})
	if err != nil || made.ThreadID != asked.String() {
		t.Fatalf("the run's suggestion = %+v, %v", made, err)
	}

	if accepted := w.accept(t, "bo", observations.SuggestionOf(made)); accepted.Block == nil || !accepted.Block.AgentText {
		t.Errorf("accepted = %+v", accepted.Block)
	}
	for as, sees := range map[string]bool{"ed": true, "bo": false} {
		history := decode[struct {
			Versions []struct {
				AgentText   bool    `json:"agent_text"`
				SuggestedBy *byline `json:"suggested_by"`
			} `json:"versions"`
		}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID+"/history", "")).Versions
		if len(history) != 2 || !history[0].AgentText || history[0].SuggestedBy == nil || history[1].SuggestedBy != nil {
			t.Fatalf("%s reads the history %+v", as, history)
		}
		if msg := c.Wrong(sees, history[0].SuggestedBy.read()); msg != "" {
			t.Errorf("%s reads who suggested it: %s", as, msg)
		}
	}
}

func TestASuggestionWithAdminOnlyDataIsTreatedLikeABlockWithIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	admin := w.user(t, "ad", auth.RoleAdmin)
	w.user(t, "vi", auth.RoleViewer)
	w.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, audience, workspace_id) VALUES ('audit', 'prometheus', 'Audit', '{}', 'everyone', '00000000-0000-0000-0000-000000000001')`)
	audience := func(to string) { w.db.Exec(t, `UPDATE datasources SET audience = $1 WHERE uid = 'audit'`, to) }
	secret := `{"panel":` + strings.Replace(errorsPanel, `"prom"`, `"audit"`, 1) + `}`
	o := w.create(t, ed, w.general, "Page", panelBlock(errorsPanel), textBlock("one"))
	blocks := w.blocks(t, "ed", o.ID)
	early := w.suggest(t, "ed", blocks[0], `{"version":1,"action":"replace","body":`+secret+`}`)

	audience("admins")
	edited := w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+blocks[0].ID, `{"version":1,"body":`+secret+`}`)
	wantError(t, edited, 409, "restricted_content", "")
	for path, body := range map[string]string{"/api/v1/blocks/" + blocks[0].ID + "/suggestions": `{"version":1,"action":"replace","body":` + secret + `}`, suggestionPath(early, "accept"): ""} {
		if got := w.api.do(t, "ed", http.MethodPost, path, body); got.Code != edited.Code || got.Body.String() != edited.Body.String() {
			t.Errorf("%s = %d %s, want the answer of an edit: %s", path, got.Code, got.Body, edited.Body)
		}
	}

	run := w.run(t, ed, nil, "who signed in")
	made, err := w.svc.SuggestChange(ctxAs(t, ed), ed, id(t, blocks[1].ID), observations.ChangeSuggestion{Version: 1, Action: observations.SuggestReplace, Body: textBlock("answer").Body, RunID: run})
	if err != nil {
		t.Fatal(err)
	}
	w.db.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run)
	wantError(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(observations.SuggestionOf(made), "accept"), ""), 409, "restricted_answer", "")
	if got := kinds(w.blocks(t, "ed", o.ID)); !strings.HasSuffix(got, "one@1") {
		t.Errorf("blocks = %s", got)
	}

	vault := foldertest.AdminsOnly(t, w.db, "Vault")
	kept := w.create(t, admin, vault, "Kept", panelBlock(errorsPanel))
	keptBlock := w.blocks(t, "ad", kept.ID)[0]
	inVault := w.suggest(t, "ad", keptBlock, `{"version":1,"action":"replace","body":`+secret+`}`)
	for _, target := range []string{"/api/v1/observations/" + kept.ID + "/suggestions", "/api/v1/observations/" + unknownID + "/suggestions"} {
		wantError(t, w.api.do(t, "vi", http.MethodGet, target, ""), 404, "not_found", "observation not found")
	}
	unknown := inVault
	unknown.ID = unknownID
	for _, action := range []string{"accept", "reject", "withdraw"} {
		for _, s := range []observations.SuggestionJSON{inVault, unknown} {
			wantError(t, w.api.do(t, "vi", http.MethodPost, suggestionPath(s, action), ""), 404, "not_found", "observation not found")
		}
	}
	var refused *folders.RestrictedContentError
	if _, err := w.svc.Move(ctxAs(t, admin), admin, id(t, kept.ID), w.general); !errors.As(err, &refused) || refused.Datasource != "audit" {
		t.Errorf("moving a page out of its Admin-only folder with its suggestion: %v", err)
	}
}
