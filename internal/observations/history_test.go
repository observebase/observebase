package observations_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/origin"
)

type historyJSON struct {
	Versions []struct {
		BlockID   string         `json:"block_id"`
		Version   int            `json:"version"`
		Kind      string         `json:"kind"`
		State     string         `json:"state"`
		Body      map[string]any `json:"body"`
		Position  int            `json:"position"`
		Width     string         `json:"width"`
		AgentText bool           `json:"agent_text"`
		Removed   bool           `json:"removed"`
		Author    struct {
			Name  string  `json:"name"`
			RunID *string `json:"run_id"`
		} `json:"author"`
		CreatedAt string `json:"created_at"`
	} `json:"versions"`
	UpdatedAt  string  `json:"updated_at"`
	NextCursor *string `json:"next_cursor"`
}

func (w *world) history(t *testing.T, as, observation, query string) historyJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+observation+"/history"+query, "")
	wantStatus(t, rec, http.StatusOK)
	return decode[historyJSON](t, rec)
}

func (h historyJSON) lines() string {
	out := make([]string, len(h.Versions))
	for i, v := range h.Versions {
		text := v.Kind
		if markdown, ok := v.Body["markdown"].(string); ok {
			text = markdown
		}
		out[i] = fmt.Sprintf("%d %s by %s", v.Version, text, v.Author.Name)
		if v.Removed {
			out[i] += " removed"
		}
	}
	return strings.Join(out, ", ")
}

func (w *world) age(t *testing.T, observation, interval string) {
	t.Helper()
	w.db.Exec(t, `UPDATE observation_block_versions SET created_at = created_at - $2::interval WHERE observation_id = $1`, observation, interval)
}

func (w *world) edit(t *testing.T, as string, block blockJSON, markdown string) blockJSON {
	t.Helper()
	rec := w.api.do(t, as, http.MethodPatch, "/api/v1/blocks/"+block.ID, fmt.Sprintf(`{"version":%d,"body":{"markdown":%q}}`, block.Version, markdown))
	wantStatus(t, rec, http.StatusOK)
	return decode[blockEnvelope](t, rec).Block
}

func (w *world) drop(t *testing.T, as string, block blockJSON) {
	t.Helper()
	wantStatus(t, w.api.do(t, as, http.MethodDelete, fmt.Sprintf("/api/v1/blocks/%s?version=%d", block.ID, block.Version), ""), http.StatusNoContent)
}

func markdownChange(version int, markdown string) observations.BlockChange {
	body, _ := json.Marshal(map[string]string{"markdown": markdown})
	return observations.BlockChange{Version: version, Body: body}
}

func TestOneAuthorsEditsWithinFiveMinutesAreOneVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "eve", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Edits", textBlock("a"), textBlock("z"))
	block := w.blocks(t, "ed", o.ID)[0]
	only := func(want string) {
		t.Helper()
		got := w.text(t, `SELECT string_agg(version || ' ' || (body->>'markdown') || ' ' || author_name, ', ' ORDER BY version) FROM observation_block_versions WHERE block_id = $1`, block.ID)
		if got != want {
			t.Errorf("versions = %s, want %s", got, want)
		}
	}
	block = w.edit(t, "ed", block, "ab")
	block = w.edit(t, "ed", block, "abc")
	only("1 abc ed")
	w.age(t, o.ID, "4 minutes")
	block = w.edit(t, "ed", block, "abcd")
	only("1 abcd ed")
	w.age(t, o.ID, "2 minutes")
	block = w.edit(t, "ed", block, "abcde")
	only("1 abcd ed, 5 abcde ed")
	block = w.edit(t, "eve", block, "eve's")
	block = w.edit(t, "ed", block, "mine")
	only("1 abcd ed, 5 abcde ed, 6 eve's eve, 7 mine ed")
	for _, change := range []string{`"position":1`, `"width":"half"`, `"body":{"markdown":"mine"}`} {
		wantStatus(t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+block.ID, fmt.Sprintf(`{"version":%d,%s}`, block.Version, change)), http.StatusOK)
		block.Version++
	}
	wantStatus(t, w.api.do(t, "ed", http.MethodPut, "/api/v1/observations/"+o.ID+"/layout", `{"blocks":[{"id":"`+block.ID+`","width":"full"}]}`), http.StatusOK)
	only("1 abcd ed, 5 abcde ed, 6 eve's eve, 7 mine ed")
	if n := w.count(t, `SELECT count(*) FROM observation_block_versions WHERE observation_id = $1`, o.ID); n != 5 {
		t.Errorf("the observation has %d versions, want 5", n)
	}
}

func TestAnAgentsEditIsApartFromTheEditsOfThePersonItActsFor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Agents", textBlock("person"))
	block := id(t, w.blocks(t, "ed", o.ID)[0].ID)
	run := w.run(t, ed, nil, "tidy up")
	ctx := ctxAs(t, ed)
	update := func(ctx context.Context, version int, markdown string, run pgtype.UUID) {
		t.Helper()
		change := markdownChange(version, markdown)
		change.RunID = run
		if _, err := w.svc.UpdateBlock(ctx, ed, block, change); err != nil {
			t.Fatal(err)
		}
	}
	update(ctx, 1, "run one", run)
	update(ctx, 2, "run two", run)
	update(ctx, 3, "person again", pgtype.UUID{})
	update(origin.With(ctx, origin.Origin{Kind: origin.MCP, Client: "cursor"}), 4, "client", pgtype.UUID{})
	history := w.history(t, "ed", o.ID, "")
	if got := history.lines(); got != "5 client by ed, 4 person again by ed, 3 run two by ed, 2 run one by ed, 1 person by ed" {
		t.Errorf("history = %s", got)
	}
	if by := history.Versions[2].Author.RunID; by == nil || *by != run.String() || !history.Versions[2].AgentText || history.Versions[4].AgentText {
		t.Errorf("the versions of the run and of the person = %+v, %+v", history.Versions[2], history.Versions[4])
	}
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+block.String()+"/restore", `{"version":5,"to_version":1}`)
	wantStatus(t, rec, http.StatusOK)
	if b := decode[blockEnvelope](t, rec).Block; b.Body["markdown"] != "person" || b.AgentText || b.Version != 6 {
		t.Errorf("the undone block = %+v", b)
	}
}

func TestTheHistoryIsReadAPageAtATimeByWhoeverSeesTheObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Read", textBlock("base"))
	base := w.blocks(t, "ed", o.ID)[0]
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"secret ask"}}`)
	asked = w.edit(t, "ed", asked, "secret edit")
	wantStatus(t, w.api.do(t, "co", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/discard", ""), http.StatusNoContent)
	w.drop(t, "ed", base)

	all := "2 base by ed removed, 3 secret edit by co removed, 2 secret edit by ed, 1 secret ask by co, 1 base by ed"
	for as, want := range map[string]string{"ed": all, "co": all, "vi": "2 base by ed removed, 1 base by ed"} {
		if got := w.history(t, as, o.ID, "").lines(); got != want {
			t.Errorf("%s reads %s, want %s", as, got, want)
		}
	}
	first := w.history(t, "vi", o.ID, "?limit=1")
	if first.lines() != "2 base by ed removed" || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	if second := w.history(t, "vi", o.ID, "?limit=1&cursor="+*first.NextCursor); second.lines() != "1 base by ed" || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}

	private := w.create(t, ed, pgtype.UUID{}, "Private", textBlock("mine"))
	hidden := w.blocks(t, "ed", private.ID)[0].ID
	path := "/api/v1/observations/"
	for _, c := range []struct{ method, target, body string }{
		{http.MethodGet, path + private.ID + "/history", ""},
		{http.MethodGet, path + unknownID + "/history", ""},
		{http.MethodPost, path + private.ID + "/history/restore", `{"at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`},
		{http.MethodPost, path + unknownID + "/history/restore", `{"at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`},
		{http.MethodPost, "/api/v1/blocks/" + hidden + "/restore", `{"version":1,"to_version":1}`},
		{http.MethodPost, "/api/v1/blocks/" + unknownID + "/restore", `{"version":1,"to_version":1}`},
	} {
		wantError(t, w.api.do(t, "vi", c.method, c.target, c.body), 404, "not_found", "observation not found")
	}
	for _, c := range []struct{ method, target, body string }{
		{http.MethodGet, path + "x/history", ""},
		{http.MethodGet, path + o.ID + "/history?limit=0", ""},
		{http.MethodGet, path + o.ID + "/history?cursor=x", ""},
		{http.MethodPost, path + "x/history/restore", `{}`},
		{http.MethodPost, path + o.ID + "/history/restore", `{`},
		{http.MethodPost, path + o.ID + "/history/restore", `{"at":"2026-01-01T00:00:00Z"}`},
		{http.MethodPost, "/api/v1/blocks/x/restore", `{}`},
		{http.MethodPost, "/api/v1/blocks/" + base.ID + "/restore", `{`},
		{http.MethodPost, "/api/v1/blocks/" + base.ID + "/restore", `{"version":1}`},
	} {
		wantError(t, w.api.do(t, "ed", c.method, c.target, c.body), 400, "invalid_request", "")
	}
}

func TestARemovedBlockReturnsUnderItsOldIDWhereItWas(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "eve", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Restore", textBlock("one"), textBlock("two"), textBlock("three"))
	block := w.edit(t, "eve", w.blocks(t, "ed", o.ID)[1], "two, changed")
	w.drop(t, "eve", block)
	if removal := w.history(t, "vi", o.ID, "").Versions[0]; !removal.Removed || removal.Position != 1 || removal.Width != "full" {
		t.Errorf("the removal = %+v", removal)
	}
	path := "/api/v1/blocks/" + block.ID + "/restore"
	wantError(t, w.api.do(t, "vi", http.MethodPost, path, `{"version":3,"to_version":1}`), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":2,"to_version":1}`), 409, "version_conflict", "the page changed since you read its history")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":3,"to_version":3}`), 422, "invalid_block", "")
	for _, missing := range []string{"0", "9", "3000000000"} {
		wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":3,"to_version":`+missing+`}`), 404, "not_found", "block version not found")
	}
	rec := w.api.do(t, "eve", http.MethodPost, path, `{"version":3,"to_version":1}`)
	wantStatus(t, rec, http.StatusOK)
	back := decode[blockEnvelope](t, rec).Block
	if back.ID != block.ID || back.Version != 4 || back.State != "live" || back.CreatedBy.Name != "ed" {
		t.Errorf("the restored block = %+v", back)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "one@0,two@1,three@2" {
		t.Errorf("blocks = %s", got)
	}
	stale := w.api.do(t, "ed", http.MethodPost, path, `{"version":3,"to_version":2}`)
	wantError(t, stale, 409, "version_conflict", "the block changed since you read it")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":4,"to_version":1}`), 400, "invalid_request", "nothing to update")
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":4,"to_version":2}`), http.StatusOK)
	history := w.history(t, "vi", o.ID, "").lines()
	if !strings.HasPrefix(history, "5 two, changed by ed, 4 two by eve, 3 two, changed by eve removed, 2 two, changed by eve, ") {
		t.Errorf("history = %s", history)
	}
	event := w.text(t, `SELECT string_agg(DISTINCT data::text, '|') FROM activity WHERE target_id = $1 AND type = 'observation.version_restored'`, o.ID)
	if event != fmt.Sprintf(`{"title": "Restore", "block_id": "%s", "block_kind": "text"}`, block.ID) {
		t.Errorf("the restore is recorded as %s", event)
	}
}

func TestASnapshotCanReturn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Snapshots", panelBlock(errorsPanel))
	panel := w.blocks(t, "ed", o.ID)[0]
	snapshot := w.addBlock(t, "ed", o.ID, `{"kind":"snapshot","from_block_id":"`+panel.ID+`"}`)
	w.drop(t, "ed", snapshot)
	rec := w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+snapshot.ID+"/restore", `{"version":2,"to_version":1}`)
	wantStatus(t, rec, http.StatusOK)
	if back := decode[blockEnvelope](t, rec).Block; back.SnapshotID == nil || *back.SnapshotID != *snapshot.SnapshotID {
		t.Errorf("the restored snapshot = %+v", back)
	}
}

func TestOnlyItsFirstAuthorBringsADiscardedRequestBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Asked", textBlock("base"))
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"look"}}`)
	wantStatus(t, w.api.do(t, "co", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/discard", ""), http.StatusNoContent)
	path := "/api/v1/blocks/" + asked.ID + "/restore"
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, `{"version":2,"to_version":1}`), 403, "forbidden_role", "")
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "base@0" {
		t.Errorf("blocks after the refusal = %s", got)
	}
	w.user(t, "co", auth.RoleEditor)
	rec := w.api.do(t, "co", http.MethodPost, path, `{"version":2,"to_version":1}`)
	wantStatus(t, rec, http.StatusOK)
	if back := decode[blockEnvelope](t, rec).Block; back.State != "requested" || back.CreatedBy.Name != "co" {
		t.Errorf("the restored request = %+v", back)
	}
}

func TestARestoreNeverPutsRequestedTextOnThePage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Asked")
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"rude"}}`)
	block := w.edit(t, "ed", asked, "polite")
	path := "/api/v1/blocks/" + block.ID
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+"/keep", `{"version":2}`), http.StatusOK)
	refusal := "this version was only requested and never kept; restore a version from after the block was kept"
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/restore", `{"version":3,"to_version":1}`), 422, "invalid_block", refusal)
	if got := w.history(t, "vi", o.ID, "").lines(); got != "3 polite by ed" {
		t.Errorf("a Viewer reads %s", got)
	}
	block.Version = 3
	w.drop(t, "ed", block)
	wantError(t, w.api.do(t, "ed", http.MethodPost, path+"/restore", `{"version":4,"to_version":1}`), 422, "invalid_block", refusal)
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path+"/restore", `{"version":4,"to_version":3}`), http.StatusOK)
}

func TestEveryBlockChangeMovesTheTimeThatAPageRestoreChecks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Times", textBlock("one"))
	seen := w.history(t, "ed", o.ID, "").UpdatedAt
	moved := func(change string) {
		t.Helper()
		now := w.history(t, "ed", o.ID, "").UpdatedAt
		if now == seen {
			t.Errorf("%s leaves updated_at at %s", change, now)
		}
		seen = now
	}
	asked := w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"two"}}`)
	moved("adding")
	asked = w.edit(t, "ed", asked, "two, changed")
	moved("editing")
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+asked.ID+"/keep", fmt.Sprintf(`{"version":%d}`, asked.Version)), http.StatusOK)
	moved("keeping")
	asked.Version++
	w.drop(t, "ed", asked)
	moved("removing")

	w.db.Exec(t, `UPDATE observations SET updated_at = '2026-11-01T10:00:00.123457Z' WHERE id = $1`, o.ID)
	at := w.history(t, "ed", o.ID, "").Versions[1].CreatedAt
	path := "/api/v1/observations/" + o.ID + "/history/restore"
	restore := func(updated string) string { return fmt.Sprintf(`{"at":%q,"updated_at":%q}`, at, updated) }
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, restore("2026-11-01T10:00:00.123456Z")), 409, "version_conflict", "")
	read := w.history(t, "ed", o.ID, "").UpdatedAt
	if read != "2026-11-01T10:00:00.123457Z" {
		t.Errorf("updated_at is read as %s", read)
	}
	answers := make(chan int, 2)
	for range cap(answers) {
		go func() { answers <- w.api.do(t, "ed", http.MethodPost, path, restore(read)).Code }()
	}
	if codes := []int{<-answers, <-answers}; codes[0]+codes[1] != http.StatusOK+http.StatusConflict {
		t.Errorf("two restores at once answer %v, want one to pass and one to conflict", codes)
	}
}

func TestThePageReturnsToAPointInTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o := w.create(t, ed, w.general, "Page", textBlock("one"), textBlock("two"), textBlock("three"), textBlock("four"))
	w.age(t, o.ID, "1 hour")
	then := w.history(t, "ed", o.ID, "").Versions[0].CreatedAt
	blocks := w.blocks(t, "ed", o.ID)
	w.edit(t, "ed", blocks[0], "one, changed")
	w.drop(t, "ed", blocks[1])
	w.drop(t, "ed", blocks[2])
	w.addBlock(t, "ed", o.ID, `{"kind":"text","body":{"markdown":"new"},"position":0}`)
	w.addBlock(t, "co", o.ID, `{"kind":"text","body":{"markdown":"asked"}}`)
	changed := "new@0,one, changed@1,four@2,asked@3"
	if got := kinds(w.blocks(t, "ed", o.ID)); got != changed {
		t.Fatalf("blocks = %s", got)
	}

	path := "/api/v1/observations/" + o.ID + "/history/restore"
	restore := func(at, updated string) string {
		return fmt.Sprintf(`{"at":%q,"updated_at":%q}`, at, updated)
	}
	latest := w.history(t, "ed", o.ID, "")
	wantError(t, w.api.do(t, "co", http.MethodPost, path, restore(then, latest.UpdatedAt)), 403, "forbidden_role", "")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, restore(then, then)), 409, "version_conflict", "the page changed since you read its history")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, restore("2020-01-01T00:00:00Z", latest.UpdatedAt)), 422, "invalid_range", "at is before the first version of this page")
	wantError(t, w.api.do(t, "ed", http.MethodPost, path, restore(latest.UpdatedAt, latest.UpdatedAt)), 400, "invalid_request", "nothing to update")
	rec := w.api.do(t, "ed", http.MethodPost, path, restore(then, latest.UpdatedAt))
	wantStatus(t, rec, http.StatusOK)
	restored := decode[envelopeJSON](t, rec).Observation.Blocks
	if got := kinds(restored); got != "one@0,two@1,three@2,four@3,asked@4" {
		t.Errorf("the restored page = %s", got)
	}
	for i := range blocks {
		if restored[i].ID != blocks[i].ID {
			t.Errorf("block %d returned under another id", i)
		}
	}
	if got := w.text(t, `SELECT string_agg(data::text, '|') FROM activity WHERE target_id = $1 AND type = 'observation.version_restored'`, o.ID); got != `{"title": "Page"}` {
		t.Errorf("the restore is recorded as %s", got)
	}

	again := w.history(t, "ed", o.ID, "")
	wantStatus(t, w.api.do(t, "ed", http.MethodPost, path, restore(latest.Versions[0].CreatedAt, again.UpdatedAt)), http.StatusOK)
	if got := kinds(w.blocks(t, "ed", o.ID)); got != changed {
		t.Errorf("the undone restore = %s, want %s", got, changed)
	}
}

func TestARestoredPageHasTheOrderItHad(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	type page map[string]blockJSON
	add := func(t *testing.T, o, markdown string, position int) {
		t.Helper()
		w.addBlock(t, "ed", o, fmt.Sprintf(`{"kind":"text","body":{"markdown":%q},"position":%d}`, markdown, position))
	}
	for name, c := range map[string]struct {
		before func(t *testing.T, o string)
		after  func(t *testing.T, o string, on page)
		want   string
	}{
		"one save removes two blocks from the top down": {
			after: func(t *testing.T, o string, on page) { w.edits(t, "ed", o, removing(on["a"]), removing(on["c"])) },
			want:  "a@0,b@1,c@2,d@3",
		},
		"one save removes two blocks from the bottom up": {
			after: func(t *testing.T, o string, on page) { w.edits(t, "ed", o, removing(on["c"]), removing(on["a"])) },
			want:  "a@0,b@1,c@2,d@3",
		},
		"several saves remove blocks": {
			after: func(t *testing.T, o string, on page) {
				w.drop(t, "ed", on["b"])
				w.edits(t, "ed", o, removing(on["a"]), removing(on["d"]))
				w.drop(t, "ed", on["c"])
			},
			want: "a@0,b@1,c@2,d@3",
		},
		"the page was put together in several saves": {
			before: func(t *testing.T, o string) {
				add(t, o, "x", 0)
				add(t, o, "y", 2)
			},
			after: func(t *testing.T, o string, on page) { w.edits(t, "ed", o, removing(on["a"]), removing(on["y"])) },
			want:  "x@0,a@1,y@2,b@3,c@4,d@5",
		},
		"a block was added above before one was removed": {
			after: func(t *testing.T, o string, on page) {
				add(t, o, "new", 0)
				w.drop(t, "ed", on["b"])
			},
			want: "a@0,b@1,c@2,d@3",
		},
		"a block was removed before one was added above": {
			after: func(t *testing.T, o string, on page) {
				w.drop(t, "ed", on["b"])
				add(t, o, "new", 0)
			},
			want: "a@0,b@1,c@2,d@3",
		},
		"one save adds a block above the one it removes": {
			after: func(t *testing.T, o string, on page) {
				w.edits(t, "ed", o, `{"action":"add","temp_id":"n","kind":"text","position":0,"body":{"markdown":"new"}}`, removing(on["c"]))
			},
			want: "a@0,b@1,c@2,d@3",
		},
		"a block came and went": {
			after: func(t *testing.T, o string, on page) {
				add(t, o, "new", 1)
				w.drop(t, "ed", on["c"])
				w.drop(t, "ed", w.blocks(t, "ed", o)[1])
			},
			want: "a@0,b@1,c@2,d@3",
		},
		"a block moved after one was removed": {
			after: func(t *testing.T, o string, on page) {
				w.drop(t, "ed", on["b"])
				wantStatus(t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+on["d"].ID, `{"version":1,"position":0}`), http.StatusOK)
			},
			want: "d@0,b@1,a@2,c@3",
		},
		"a requested block came between": {
			after: func(t *testing.T, o string, on page) {
				w.addBlock(t, "co", o, `{"kind":"text","body":{"markdown":"asked"},"position":2}`)
				w.edits(t, "ed", o, removing(on["a"]), removing(on["d"]))
			},
			want: "a@0,b@1,asked@2,c@3,d@4",
		},
		"a removal has a place past the end of the page": {
			after: func(t *testing.T, o string, on page) {
				w.drop(t, "ed", on["d"])
				w.db.Exec(t, `UPDATE observation_block_versions SET position = 40 WHERE observation_id = $1 AND removed`, o)
			},
			want: "a@0,b@1,c@2,d@3",
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := w.create(t, ed, w.general, name, textBlock("a"), textBlock("b"), textBlock("c"), textBlock("d")).ID
			if c.before != nil {
				c.before(t, o)
			}
			w.age(t, o, "1 hour")
			on := page{}
			for _, block := range w.blocks(t, "ed", o) {
				on[block.Body["markdown"].(string)] = block
			}
			then := w.history(t, "ed", o, "").Versions[0].CreatedAt
			c.after(t, o, on)
			changed := kinds(w.blocks(t, "ed", o))
			restore := func(at string) string {
				t.Helper()
				body := fmt.Sprintf(`{"at":%q,"updated_at":%q}`, at, w.history(t, "ed", o, "").UpdatedAt)
				wantStatus(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/observations/"+o+"/history/restore", body), http.StatusOK)
				return kinds(w.blocks(t, "ed", o))
			}
			latest := w.history(t, "ed", o, "").Versions[0].CreatedAt
			if got := restore(then); got != c.want {
				t.Errorf("the restored page = %s, want %s", got, c.want)
			}
			if got := restore(latest); got != changed {
				t.Errorf("the undone restore = %s, want %s", got, changed)
			}
		})
	}
}

func TestASaveThatWaitedForAnotherIsLaterInTheHistory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Times", textBlock("a"), textBlock("b"), textBlock("c"))
	blocks := w.blocks(t, "ed", o.ID)
	other, err := w.db.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback() }()
	if _, err := other.ExecContext(t.Context(), `SELECT 1 FROM observations WHERE id = $1 FOR UPDATE`, o.ID); err != nil {
		t.Fatal(err)
	}
	saved := make(chan int, 1)
	go func() {
		saved <- w.sendEdits(t, "ed", o.ID, "", updating(blocks[0], "a, changed"), removing(blocks[1]), addingText("n", blocks[2].ID, "new")).Code
	}()
	for w.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	released := w.text(t, `SELECT clock_timestamp()::text`)
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}
	if code := <-saved; code != http.StatusOK {
		t.Fatalf("the save answers %d", code)
	}
	if n := w.count(t, `SELECT count(*) FROM observation_block_versions WHERE observation_id = $1 AND created_at > $2::timestamptz`, o.ID, released); n != 3 {
		t.Errorf("%d versions are later than the save they waited for, want 3", n)
	}
	if n := w.count(t, `SELECT count(DISTINCT created_at) FROM observation_block_versions WHERE observation_id = $1`, o.ID); n != 2 {
		t.Errorf("two saves have %d times, want 2", n)
	}
}

func TestARemovedAnswerFromAdminOnlyDataStaysWithAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Kept", textBlock("base"))
	run := w.run(t, ed, nil, "who signed in")
	body, _ := json.Marshal(map[string]string{"markdown": "answer"})
	added, err := w.svc.AddBlock(ctxAs(t, ed), ed, id(t, o.ID), observations.BlockInput{Kind: observations.KindText, Body: body, RunID: run})
	if err != nil {
		t.Fatal(err)
	}
	w.drop(t, "ed", blockJSON{ID: added.ID, Version: added.Version})
	holds := func() bool {
		return w.text(t, `SELECT observation_holds_restricted_answer($1)::text`, o.ID) == "true"
	}
	if holds() {
		t.Error("an answer anyone may read keeps its observation with Admins")
	}
	w.db.Exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, run)
	if !holds() {
		t.Error("a removed answer from Admin-only data no longer keeps its observation with Admins")
	}
	wantError(t, w.api.do(t, "ed", http.MethodPost, "/api/v1/blocks/"+added.ID+"/restore", `{"version":2,"to_version":1}`), 409, "restricted_answer", "")
	w.db.Exec(t, `DELETE FROM runs WHERE id = $1`, run)
	if !holds() {
		t.Error("deleting the run frees an answer that is still in the history")
	}
}
