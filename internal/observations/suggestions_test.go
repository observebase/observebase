package observations_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/observations"
)

type suggestionEnvelope struct {
	Suggestion observations.SuggestionJSON `json:"suggestion"`
}

type suggestionList struct {
	Suggestions []observations.SuggestionJSON `json:"suggestions"`
}

func replacing(version int, markdown string) string {
	return fmt.Sprintf(`{"version":%d,"action":"replace","body":{"markdown":%q}}`, version, markdown)
}

func suggestedRemoval(version int) string {
	return fmt.Sprintf(`{"version":%d,"action":"remove"}`, version)
}

func (w *world) suggest(t *testing.T, as string, block blockJSON, body string) observations.SuggestionJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPost, "/api/v1/blocks/"+block.ID+"/suggestions", body)
	wantStatus(t, rec, http.StatusCreated)
	return decode[suggestionEnvelope](t, rec).Suggestion
}

func (w *world) openSuggestions(t *testing.T, as, observation string) []observations.SuggestionJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+observation+"/suggestions", "")
	wantStatus(t, rec, http.StatusOK)
	return decode[suggestionList](t, rec).Suggestions
}

func suggestionPath(s observations.SuggestionJSON, action string) string {
	return "/api/v1/suggestions/" + s.ID + "/" + action
}

func TestACommenterSuggestsAndTheBlockStaysAsItIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"))
	blocks := w.blocks(t, "ed", o.ID)
	updated := w.text(t, `SELECT updated_at::text FROM observations WHERE id = $1`, o.ID)

	wantError(t, w.api.do(t, "vi", http.MethodPost, "/api/v1/blocks/"+blocks[0].ID+"/suggestions", replacing(1, "one, better")), 403, "forbidden_role", "")
	change := w.suggest(t, "co", blocks[0], replacing(1, "one, better"))
	if change.State != "open" || change.Author.Name != "co" || change.AgentText || change.OutOfDate || change.BaseVersion != 1 || strings.Join(change.AllowedActions, ",") != "withdraw" {
		t.Errorf("the suggestion = %+v", change)
	}
	w.suggest(t, "co", blocks[1], suggestedRemoval(1))
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one@0,two@1" {
		t.Errorf("blocks = %s", got)
	}
	if now := w.text(t, `SELECT updated_at::text FROM observations WHERE id = $1`, o.ID); now != updated {
		t.Error("a suggestion counts as a change of the page")
	}
	for as, want := range map[string]string{"ed": "accept,reject", "co": "withdraw", "vi": ""} {
		listed := w.openSuggestions(t, as, o.ID)
		if len(listed) != 2 || listed[0].ID != change.ID || !strings.Contains(string(listed[0].Body), "one, better") || listed[1].Action != "remove" || string(listed[1].Body) != "null" {
			t.Fatalf("%s lists %+v", as, listed)
		}
		if got := strings.Join(listed[0].AllowedActions, ","); got != want {
			t.Errorf("%s may %s, want %s", as, got, want)
		}
	}
	event := w.text(t, `SELECT data::text FROM activity WHERE target_id = $1 AND type = 'observation.change_suggested' ORDER BY seq LIMIT 1`, o.ID)
	if strings.Contains(event, "better") || !strings.Contains(event, change.ID) {
		t.Errorf("the event = %s", event)
	}
}

func TestASuggestionThatCannotBeMadeIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "cy", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), panelBlock(errorsPanel))
	blocks := w.blocks(t, "ed", o.ID)
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"asked"}}`)
	private := w.create(t, ed, pgtype.UUID{}, "Private", textBlock("mine"))
	hidden := w.blocks(t, "ed", private.ID)[0].ID
	for _, c := range []struct {
		as, block, body string
		status          int
		code            string
	}{
		{"co", hidden, replacing(1, "x"), 404, "not_found"},
		{"co", unknownID, replacing(1, "x"), 404, "not_found"},
		{"cy", asked.ID, replacing(1, "x"), 404, "not_found"},
		{"co", asked.ID, replacing(1, "x"), 409, "invalid_transition"},
		{"ed", asked.ID, replacing(1, "x"), 409, "invalid_transition"},
		{"co", blocks[0].ID, replacing(2, "x"), 409, "version_conflict"},
		{"co", blocks[0].ID, replacing(1, "one"), 400, "invalid_request"},
		{"co", blocks[1].ID, `{"version":1,"action":"replace","body":{"panel":` + errorsPanel + `}}`, 400, "invalid_request"},
		{"co", blocks[1].ID, replacing(1, "x"), 422, "invalid_block"},
		{"co", blocks[0].ID, `{"version":1,"action":"replace"}`, 422, "invalid_block"},
		{"co", blocks[0].ID, `{"version":1,"action":"remove","body":{"markdown":"x"}}`, 422, "invalid_block"},
		{"co", blocks[0].ID, `{"version":1,"action":"keep"}`, 422, "invalid_block"},
		{"co", blocks[0].ID, `{"action":"remove"}`, 400, "invalid_request"},
		{"co", blocks[0].ID, `{`, 400, "invalid_request"},
		{"co", "x", suggestedRemoval(1), 400, "invalid_request"},
		{"co", blocks[0].ID, replacing(1, strings.Repeat("x", 128<<10)), 413, "too_large"},
	} {
		wantError(t, w.api.do(t, c.as, http.MethodPost, "/api/v1/blocks/"+c.block+"/suggestions", c.body), c.status, c.code, "")
	}
	for _, observation := range []string{private.ID, unknownID} {
		wantError(t, w.api.do(t, "co", http.MethodGet, "/api/v1/observations/"+observation+"/suggestions", ""), 404, "not_found", "observation not found")
	}
	wantError(t, w.api.do(t, "co", http.MethodGet, "/api/v1/observations/x/suggestions", ""), 400, "invalid_request", "")
	if n := w.count(t, `SELECT count(*) FROM observation_suggestions`); n != 0 {
		t.Errorf("%d refused suggestions were kept", n)
	}

	w.suggest(t, "co", blocks[0], `{"version":1,"action":"remove","body":null}`)
	w.db.Exec(t, `INSERT INTO observation_suggestions (workspace_id, observation_id, block_id, base_version, kind, action, agent_text, author_kind, author_id, author_name)
		SELECT workspace_id, observation_id, block_id, base_version, kind, action, agent_text, author_kind, author_id, author_name FROM observation_suggestions, generate_series(1, 99)`)
	wantError(t, w.api.do(t, "co", http.MethodPost, "/api/v1/blocks/"+blocks[0].ID+"/suggestions", suggestedRemoval(1)), 422, "too_many_suggestions", "")
}

func TestAnEditorRejectsAndAnAuthorWithdraws(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "cy", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"))
	block := w.blocks(t, "ed", o.ID)[0]
	first, second := w.suggest(t, "co", block, replacing(1, "a")), w.suggest(t, "co", block, replacing(1, "b"))

	wantError(t, w.api.do(t, "cy", http.MethodPost, suggestionPath(first, "reject"), ""), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "cy", http.MethodPost, suggestionPath(first, "withdraw"), ""), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(first, "withdraw"), ""), 409, "invalid_transition", "")

	rec := w.api.do(t, "ed", http.MethodPost, suggestionPath(first, "reject"), "")
	wantStatus(t, rec, http.StatusOK)
	if s := decode[suggestionEnvelope](t, rec).Suggestion; s.State != "rejected" || s.DecidedBy == nil || s.DecidedBy.Name != "ed" || s.DecidedAt == nil || len(s.AllowedActions) != 0 {
		t.Errorf("rejected = %+v", s)
	}
	rec = w.api.do(t, "co", http.MethodPost, suggestionPath(second, "withdraw"), "")
	wantStatus(t, rec, http.StatusOK)
	if s := decode[suggestionEnvelope](t, rec).Suggestion; s.State != "withdrawn" {
		t.Errorf("withdrawn = %+v", s)
	}
	for _, action := range []string{"reject", "withdraw"} {
		wantError(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(first, action), ""), 409, "invalid_transition", "")
	}
	if got := w.openSuggestions(t, "ed", o.ID); len(got) != 0 {
		t.Errorf("closed suggestions are still listed: %+v", got)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one@0" {
		t.Errorf("blocks = %s", got)
	}
	events := w.text(t, `SELECT string_agg(type, ',' ORDER BY seq) FROM activity WHERE target_id = $1 AND type LIKE 'observation.change_%'`, o.ID)
	if events != "observation.change_suggested,observation.change_suggested,observation.change_rejected,observation.change_withdrawn" {
		t.Errorf("events = %s", events)
	}
}

func TestAnAgentsSuggestionIsMarkedAndItsPanelIsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.key(t, "bot", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", panelBlock(errorsPanel), textBlock("one"))
	blocks := w.blocks(t, "ed", o.ID)
	better := `{"version":1,"action":"replace","body":{"panel":` + strings.Replace(errorsPanel, "Errors", "Faults", 1) + `}}`
	if s := w.suggest(t, "bot", blocks[0], better); !s.AgentText || s.BlockKind != "panel" {
		t.Errorf("the key's suggestion = %+v", s)
	}
	w.suggest(t, "bot", blocks[1], replacing(1, "two"))
	if w.checker.calls != 1 {
		t.Errorf("%d panels were run, want 1", w.checker.calls)
	}
}

func TestASuggestedAnswerFromAdminOnlyDataStaysWithAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Kept", textBlock("base"))
	block := id(t, w.blocks(t, "ed", o.ID)[0].ID)
	run := w.run(t, ed, nil, "who signed in")
	change := observations.ChangeSuggestion{Version: 1, Action: observations.SuggestReplace, Body: textBlock("answer").Body, RunID: run}
	made, err := w.svc.SuggestChange(ctxAs(t, ed), ed, block, change)
	if err != nil || !made.AgentText || made.Author.RunID != run.String() {
		t.Fatalf("the run's suggestion = %+v, %v", made, err)
	}
	holds := func() bool {
		return w.text(t, `SELECT observation_holds_restricted_answer($1)::text`, o.ID) == "true"
	}
	if holds() {
		t.Error("a suggestion anyone may read keeps its observation with Admins")
	}
	w.db.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run)
	if !holds() {
		t.Error("a suggestion from Admin-only data does not keep its observation with Admins")
	}
	if _, err := w.svc.SuggestChange(ctxAs(t, ed), ed, block, change); !errors.Is(err, folders.ErrRestrictedAnswer) {
		t.Errorf("a run that read Admin-only data suggests on a shared page: %v", err)
	}
	w.db.Exec(t, `DELETE FROM runs WHERE id = $1`, run)
	if !holds() {
		t.Error("deleting the run frees a suggestion that still holds its answer")
	}
}

func TestASuggestionReachesTheInboxOfThePagesCreatorWhileItCanBeAccepted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	eve := w.user(t, "eve", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"))
	block := w.blocks(t, "ed", o.ID)[0]
	reason := func(reader auth.Principal, s observations.SuggestionJSON) string {
		t.Helper()
		return w.text(t, `SELECT coalesce(inbox_reason(a, $1::uuid, ARRAY[$2::uuid], 'repair'), 'none') FROM activity a WHERE type = 'observation.change_suggested' AND data->>'suggestion_id' = $3`, reader.ID, w.general, s.ID)
	}
	rejected, stale := w.suggest(t, "co", block, replacing(1, "a")), w.suggest(t, "co", block, replacing(1, "b"))
	own := w.suggest(t, "ed", block, replacing(1, "c"))
	if got := reason(ed, stale); got != "suggested_change" {
		t.Errorf("the creator's reason = %s", got)
	}
	if got := reason(eve, stale) + " " + reason(ed, own); got != "none none" {
		t.Errorf("another editor and the creator's own suggestion = %s", got)
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, suggestionPath(rejected, "reject"), ""), http.StatusOK)
	w.edit(t, "ed", block, "one, edited")
	if got := reason(ed, rejected) + " " + reason(ed, stale); got != "none none" {
		t.Errorf("a rejected and an outdated suggestion = %s", got)
	}
}
