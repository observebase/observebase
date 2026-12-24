package observations_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

func (w *world) request(t *testing.T, run pgtype.UUID) revisions.Run {
	t.Helper()
	row, err := revisions.LoadRun(t.Context(), w.db.Queries(), run)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (w *world) open(t *testing.T, in observations.RunOpen) (pgtype.UUID, error) {
	t.Helper()
	return w.svc.OpenForRun(ctxAs(t, in.By), w.db.Queries(), in)
}

func evidence(t *testing.T, panels ...string) []spec.Panel {
	t.Helper()
	var placed []string
	for i, p := range panels {
		var fields map[string]any
		if err := json.Unmarshal([]byte(p), &fields); err != nil {
			t.Fatal(err)
		}
		fields["id"] = "e" + string(rune('a'+i))
		fields["gridPos"] = map[string]int{"x": 0, "y": i * 4, "w": 12, "h": 4}
		raw, _ := json.Marshal(fields)
		placed = append(placed, string(raw))
	}
	d, err := spec.Parse([]byte(`{"specVersion":"0","title":"e","time":{"from":"now-1h","to":"now"},"panels":[` + strings.Join(placed, ",") + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d.Panels
}

func TestARunOpensItsBlockInTheObservationItWasAskedOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleCommenter)
	vi := w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Asked on", textBlock("first"), textBlock("second"))
	blocks := w.blocks(t, "ed", o.ID)
	run := w.run(t, ed, nil, "why")
	w.db.Exec(t, `UPDATE runs SET input = input || jsonb_build_object('block_id', $2::uuid) WHERE id = $1`, run, blocks[0].ID)
	got, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed, ObservationID: id(t, o.ID), Strict: true})
	if err != nil || got.String() != o.ID {
		t.Fatalf("open = %v %v", got, err)
	}
	after := w.blocks(t, "ed", o.ID)
	if len(after) != 3 || after[1].Kind != "run" || after[1].State != "live" || after[1].Body["run_id"] != run.String() || !after[1].AgentText {
		t.Errorf("blocks = %+v", after)
	}
	asked := w.run(t, co, nil, "and this?")
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, asked), By: co, ObservationID: id(t, o.ID), Strict: true}); err != nil {
		t.Fatal(err)
	}
	if b := w.blocks(t, "co", o.ID); b[len(b)-1].State != "requested" {
		t.Errorf("a commenter's run block = %+v", b[len(b)-1])
	}
	viewerRun := w.run(t, vi, nil, "peek")
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, viewerRun), By: vi, ObservationID: id(t, o.ID), Strict: true}); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("a viewer's strict run = %v", err)
	}
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed, ObservationID: id(t, unknownID), Strict: true}); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("an unknown strict observation = %v", err)
	}
	made, err := w.open(t, observations.RunOpen{Run: w.request(t, viewerRun), By: vi, ObservationID: id(t, o.ID)})
	if err != nil || !made.Valid || made.String() == o.ID {
		t.Fatalf("a viewer's loose run = %v %v", made, err)
	}
	if title := w.text(t, `SELECT title FROM observations WHERE id = $1`, made); title != "peek" {
		t.Errorf("title = %q", title)
	}
}

func TestARunWithNoObservationOpensOneWhereItsRequesterMayWrite(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	vi := w.user(t, "vi", auth.RoleViewer)
	bot := w.key(t, "bot", auth.RoleEditor)
	ops := foldertest.Open(t, w.db, "Ops")
	board := w.dashboard(t, ed, ops, "Board")
	run := w.run(t, ed, board, strings.Repeat("why is checkout slow ", 3))
	w.db.Exec(t, `UPDATE runs SET input = input || '{"window": {"from": "2026-11-01T09:00:00+00:00", "to": "2026-11-01T10:00:00+00:00"}}' WHERE id = $1`, run)
	made, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed})
	if err != nil {
		t.Fatal(err)
	}
	if folder := w.text(t, `SELECT folder_id::text FROM observations WHERE id = $1`, made); folder != ops.String() {
		t.Errorf("folder = %s, want the dashboard's", folder)
	}
	if n := w.count(t, `SELECT count(*) FROM observations WHERE id = $1 AND time_from IS NOT NULL AND run_id = $2`, made, run); n != 1 {
		t.Error("the run's window and id were not kept")
	}
	viewerRun := w.run(t, vi, board, "?")
	mine, err := w.open(t, observations.RunOpen{Run: w.request(t, viewerRun), By: vi})
	if err != nil {
		t.Fatal(err)
	}
	if title := w.text(t, `SELECT o.title || '|' || f.personal FROM observations o JOIN folders f ON f.id = o.folder_id WHERE o.id = $1`, mine); title != "Investigation|true" {
		t.Errorf("a viewer's run opens %q", title)
	}
	botRun := w.run(t, bot, nil, "bot asks")
	keyed, err := w.open(t, observations.RunOpen{Run: w.request(t, botRun), By: bot})
	if err != nil || w.text(t, `SELECT folder_id::text FROM observations WHERE id = $1`, keyed) != w.general.String() {
		t.Errorf("a key's run = %v %v", keyed, err)
	}
	full := w.create(t, ed, w.general, "Full")
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name)
		SELECT '00000000-0000-0000-0000-000000000001', $1, 'text', 'live', g, 'full', '{"markdown":"m"}', 'user', $2, 'ed' FROM generate_series(0, 99) g`, full.ID, ed.ID)
	if got, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed, ObservationID: id(t, full.ID)}); err != nil || got.Valid {
		t.Errorf("a full observation = %v %v", got, err)
	}
	w.logs.Find(t, "run block not added: the observation is full")
}

func TestAConclusionCopiesNothingIntoTheRunsObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Into")
	run := w.run(t, ed, nil, "why")
	w.runOn(t, run, o.ID)
	if _, err := w.open(t, observations.RunOpen{Run: w.request(t, run), By: ed, ObservationID: id(t, o.ID)}); err != nil {
		t.Fatal(err)
	}
	c := answers.Conclusion{RunID: run, Title: "Root cause", Markdown: "the cache expired", Evidence: evidence(t, errorsPanel), From: time.Now().Add(-time.Hour), To: time.Now()}
	write := func(c answers.Conclusion) (pgtype.UUID, bool, error) {
		var got pgtype.UUID
		var created bool
		err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			var err error
			if got, created, err = w.svc.WriteConclusion(ctxAs(t, ed), q, ed, c); err != nil {
				return err
			}
			return w.svc.HoldAnswer(ctxAs(t, ed), q, ed, run, got)
		})
		return got, created, err
	}
	for range 2 {
		got, created, err := write(c)
		if err != nil || created || got.String() != o.ID {
			t.Fatalf("write = %v %v %v", got, created, err)
		}
		blocks := w.blocks(t, "ed", o.ID)
		if kinds(blocks) != "run@0" {
			t.Fatalf("blocks = %s", kinds(blocks))
		}
		if cites := blocks[0].Body["cites"].([]any); len(cites) != 0 {
			t.Errorf("cites = %v", blocks[0].Body)
		}
	}
	c.Into = id(t, unknownID)
	if _, _, err := write(c); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("into an unknown observation = %v", err)
	}
}

func TestHoldingAnAnswerAddsTheRunBlockUnderTheBlockItWasAskedOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Anchored", textBlock("top"), textBlock("bottom"))
	top := w.blocks(t, "ed", o.ID)[0].ID
	run := w.run(t, ed, nil, "about the top")
	w.db.Exec(t, `UPDATE runs SET input = input || jsonb_build_object('block_id', $2::uuid) WHERE id = $1`, run, top)
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		if _, _, err := w.svc.WriteConclusion(ctxAs(t, ed), q, ed, answers.Conclusion{RunID: run, Into: id(t, o.ID), Title: "Answer", Markdown: "here"}); err != nil {
			return err
		}
		return w.svc.HoldAnswer(ctxAs(t, ed), q, ed, run, id(t, o.ID))
	})
	if err != nil {
		t.Fatal(err)
	}
	blocks := w.blocks(t, "ed", o.ID)
	if got := kinds(blocks); got != "top@0,run@1,bottom@2" {
		t.Fatalf("blocks = %q", got)
	}
	if blocks[1].Body["run_id"] != run.String() {
		t.Errorf("run block = %v", blocks[1].Body)
	}
}

func TestHoldingAnAnswerCopiedBeforeAddsNoRunBlock(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Copied")
	run := w.run(t, ed, nil, "why")
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 0, 'full', '{"markdown":"## Old copy"}', 'user', $2, 'ed', $3)`, o.ID, ed.ID, run)
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return w.svc.HoldAnswer(ctxAs(t, ed), q, ed, run, id(t, o.ID))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(w.blocks(t, "ed", o.ID)); got != "## Old copy@0" {
		t.Errorf("blocks = %q", got)
	}
}

func TestAConclusionWithNoObservationCreatesOneWhereItBelongs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	ops := foldertest.Open(t, w.db, "Ops")
	board := w.dashboard(t, ed, ops, "Board")
	run := w.run(t, ed, nil, "why")
	w.db.Exec(t, `UPDATE runs SET input = input || '{"window": {"from": "2026-11-01T09:00:00+00:00", "to": "2026-11-01T10:00:00+00:00"}}' WHERE id = $1`, run)
	write := func(c answers.Conclusion) (pgtype.UUID, bool, error) {
		var id pgtype.UUID
		var created bool
		err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			var err error
			id, created, err = w.svc.WriteConclusion(ctxAs(t, ed), q, ed, c)
			return err
		})
		return id, created, err
	}
	made, created, err := write(answers.Conclusion{RunID: run, DashboardID: board, Title: strings.Repeat("t", 300), Markdown: "m"})
	if err != nil || !created {
		t.Fatalf("write = %v %v", created, err)
	}
	if row := w.text(t, `SELECT folder_id::text || '|' || length(title) || '|' || to_char(time_from AT TIME ZONE 'UTC', 'HH24') FROM observations WHERE id = $1`, made); row != ops.String()+"|200|09" {
		t.Errorf("observation = %s", row)
	}
	if linked := w.text(t, `SELECT observation_id::text FROM runs WHERE id = $1`, run); linked != made.String() {
		t.Errorf("run observation = %s", linked)
	}
	if got := kinds(w.blocks(t, "ed", made.String())); got != "run@0" {
		t.Errorf("blocks = %s", got)
	}
	again, created, err := write(answers.Conclusion{RunID: run, Title: "again", Markdown: "m"})
	if err != nil || created || again != made {
		t.Errorf("the run's observation is reused: %v %v %v", again, created, err)
	}
	plain, created, err := write(answers.Conclusion{FolderID: w.general, Title: " ", Markdown: "m", From: time.Now().Add(-time.Hour), To: time.Now()})
	if err != nil || !created {
		t.Fatal(err)
	}
	if title := w.text(t, `SELECT title FROM observations WHERE id = $1`, plain); title != "Investigation" {
		t.Errorf("title = %q", title)
	}
	if _, _, err := write(answers.Conclusion{FolderID: id(t, unknownID), Title: "t", Markdown: "m"}); !errors.Is(err, answers.ErrFolderNotFound) {
		t.Errorf("unknown folder = %v", err)
	}
}

func TestAChatAndItsObservationShareRenames(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "other", auth.RoleEditor)
	vi := w.user(t, "vi", auth.RoleViewer)
	chat := w.run(t, ed, nil, "chat")
	w.chatOf(t, chat)
	o := w.create(t, ed, w.general, "Shared title")
	w.db.Exec(t, `UPDATE observations SET run_id = $2 WHERE id = $1`, o.ID, chat)
	rec := w.api.do(t, "ed", http.MethodPatch, "/api/v1/observations/"+o.ID, `{"title":"Renamed by me"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelopeJSON](t, rec).Observation.ChatRename; got != "renamed" {
		t.Errorf("chat rename = %q", got)
	}
	if title := w.text(t, `SELECT title FROM runs WHERE id = $1`, chat); title != "Renamed by me" {
		t.Errorf("chat title = %q", title)
	}
	rec = w.api.do(t, "other", http.MethodPatch, "/api/v1/observations/"+o.ID, `{"title":"Renamed by other"}`)
	if got := decode[envelopeJSON](t, rec).Observation.ChatRename; got != "kept" {
		t.Errorf("another editor's rename = %q", got)
	}
	for _, c := range []struct {
		by    auth.Principal
		chat  pgtype.UUID
		title string
		want  revisions.SharedTitle
	}{
		{ed, chat, "From the chat", revisions.TitleRenamed},
		{ed, chat, "From the chat", revisions.TitleRenamed},
		{ed, chat, "", revisions.TitleKept},
		{vi, chat, "A viewer's title", revisions.TitleKept},
		{ed, id(t, unknownID), "Nothing", ""},
	} {
		got, err := w.svc.RenameFromChat(ctxAs(t, c.by), c.by, c.chat, c.title)
		if err != nil || got != c.want {
			t.Errorf("rename %q by %s = %q %v, want %q", c.title, c.by.Name, got, err, c.want)
		}
	}
	if title := w.text(t, `SELECT title FROM observations WHERE id = $1`, o.ID); title != "From the chat" {
		t.Errorf("observation title = %q", title)
	}
}

func TestReadersOfABlockGetItsPanelAndDraftsKeepItsVariables(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleCommenter)
	co2 := w.user(t, "co2", auth.RoleCommenter)
	vi := w.user(t, "vi", auth.RoleViewer)
	o := w.create(t, ed, w.general, "Reads", textBlock("t"),
		observations.BlockInput{Kind: observations.KindPanel, Body: json.RawMessage(`{"panel":{"type":"stat","title":"Up","datasource":"prom","queries":[{"query":"vector(1) * $n"}]},"variable_values":{"n":["2"]},"from":"2026-11-01T09:00:00Z","to":"2026-11-01T10:00:00Z"}`)})
	blocks := w.blocks(t, "ed", o.ID)
	text, panel := id(t, blocks[0].ID), id(t, blocks[1].ID)
	d, from, to, err := w.svc.PanelDashboard(ctxAs(t, vi), vi, panel)
	if err != nil || d.Panels[0].ID != "block" || from.Hour() != 9 || to.Hour() != 10 || len(d.Variables) != 1 {
		t.Fatalf("panel dashboard = %+v %v %v %v", d, from, to, err)
	}
	d, folder, err := w.svc.PanelData(ctxAs(t, vi), vi, panel)
	if err != nil || d.Title != "Reads" || !folder.General {
		t.Errorf("panel data = %v %+v %v", d, folder, err)
	}
	if _, _, err := w.svc.PanelData(ctxAs(t, vi), vi, text); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("a text block's data = %v", err)
	}
	if _, _, err := w.svc.PanelData(ctxAs(t, vi), vi, id(t, unknownID)); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("an unknown block's data = %v", err)
	}
	asked, err := w.svc.AddBlock(ctxAs(t, co), co, id(t, o.ID), panelBlock(errorsPanel))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := w.svc.PanelDashboard(ctxAs(t, co2), co2, id(t, asked.ID)); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("another commenter reads a requested panel: %v", err)
	}
	draft, _, err := w.svc.DraftPanelData(ctxAs(t, co), co, id(t, o.ID), panel, json.RawMessage(`{"type":"timeseries","title":"Draft","datasource":"prom","queries":[{"query":"vector(3) * $n"}]}`))
	if err != nil || draft.Panels[0].Title != "Draft" || len(draft.Variables) != 1 {
		t.Errorf("draft = %+v %v", draft, err)
	}
	if _, _, err := w.svc.DraftPanelData(ctxAs(t, co), co, id(t, o.ID), pgtype.UUID{}, json.RawMessage(`{"type":"stat","title":"New","datasource":"prom","queries":[{"query":"vector(1)"}]}`)); err != nil {
		t.Errorf("a draft with no block = %v", err)
	}
	for name, c := range map[string]struct {
		by    auth.Principal
		obs   string
		block pgtype.UUID
		panel string
		want  error
	}{
		"viewer":        {vi, o.ID, pgtype.UUID{}, errorsPanel, folders.ErrForbidden},
		"text block":    {ed, o.ID, text, errorsPanel, observations.ErrNotFound},
		"other block":   {co2, o.ID, id(t, asked.ID), errorsPanel, observations.ErrNotFound},
		"unknown block": {ed, o.ID, id(t, unknownID), errorsPanel, observations.ErrNotFound},
		"unknown":       {ed, unknownID, pgtype.UUID{}, errorsPanel, observations.ErrNotFound},
		"bad panel":     {ed, o.ID, pgtype.UUID{}, `{"type":"text"}`, &observations.InvalidInputError{Code: observations.CodeInvalidPanel}},
	} {
		if _, _, err := w.svc.DraftPanelData(ctxAs(t, c.by), c.by, id(t, c.obs), c.block, json.RawMessage(c.panel)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestPlacementAndVisibilityFollowTheFolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	admin := w.user(t, "root", auth.RoleAdmin)
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	shared := w.create(t, ed, w.general, "Shared")
	hidden := w.create(t, admin, secret, "Hidden")
	if ok, err := w.svc.Visible(ctxAs(t, ed), ed, id(t, shared.ID)); !ok || err != nil {
		t.Errorf("visible = %v %v", ok, err)
	}
	if ok, err := w.svc.Visible(ctxAs(t, ed), ed, id(t, hidden.ID)); ok || err != nil {
		t.Errorf("hidden visible = %v %v", ok, err)
	}
	place, err := w.svc.Access(ctxAs(t, ed), ed, id(t, shared.ID))
	if err != nil || place.Folder != w.general || place.Personal || !place.Abilities.Edit || place.Title != "General" {
		t.Errorf("access = %+v %v", place, err)
	}
	if _, err := w.svc.Access(ctxAs(t, ed), ed, id(t, hidden.ID)); !errors.Is(err, observations.ErrNotFound) {
		t.Errorf("hidden access = %v", err)
	}
	folder, abilities, err := w.svc.Placement(ctxAs(t, admin), admin, id(t, hidden.ID))
	if err != nil || folder.ID != secret || !abilities.Manage {
		t.Errorf("placement = %+v %+v %v", folder, abilities, err)
	}
	if _, _, err := w.svc.Placement(ctxAs(t, ed), ed, id(t, hidden.ID)); !errors.Is(err, answers.ErrNotFound) {
		t.Errorf("hidden placement = %v", err)
	}
	if got := w.svc.URL(t.Context(), shared.ID); got != "https://observebase.example.com/o/"+shared.ID {
		t.Errorf("url = %s", got)
	}
}

func TestTheObservationShowsItsThreadAndAnsweredFindings(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Discussed")
	conversation := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'shared') RETURNING id`, o.ID)
	thread := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'page', 'user', $2, 'ed', '') RETURNING id`, conversation, ed.ID)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $3, 'user', $2, 'ed', 'a')`, conversation, ed.ID, thread)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $3, 'user', $2, 'ed', 'b')`, conversation, ed.ID, thread)
	run := w.run(t, ed, nil, "why")
	w.db.Exec(t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name, observation_id, confidence, impact)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $1, 'f', 'm', now() - interval '1 hour', now(), 'user', $2, 'ed', $3, 'high', 'checkout down')`, run, ed.ID, o.ID)
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 0, 'full', '{"markdown":"answer"}', 'user', $2, 'ed', $3)`, o.ID, ed.ID, run)
	rec := w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+o.ID, "")
	wantStatus(t, rec, http.StatusOK)
	got, _ := decode[map[string]any](t, rec)["observation"].(map[string]any)
	if got["thread_id"] != thread.String() || got["message_count"] != float64(2) {
		t.Errorf("thread = %v %v", got["thread_id"], got["message_count"])
	}
	found, ok := got["findings"].([]any)
	if !ok || len(found) != 1 || found[0].(map[string]any)["run_id"] != run.String() || found[0].(map[string]any)["confidence"] != "high" {
		t.Errorf("findings = %v", got["findings"])
	}
	rec = w.api.do(t, "ed", http.MethodGet, "/api/v1/observations", "")
	if l := decode[listJSON](t, rec); len(l.Observations) != 1 || l.Observations[0].MessageCount != 2 || *l.Observations[0].ThreadID != thread.String() {
		t.Errorf("list = %s", rec.Body)
	}
}

func TestTheEnvelopeNamesTheSharedChatToAnyoneWhoCanReadTheObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "reader", auth.RoleViewer)
	admin := w.user(t, "root", auth.RoleAdmin)
	secret := foldertest.Restricted(t, w.db, "Secret", "sre")
	open := w.create(t, ed, w.general, "Open")
	hidden := w.create(t, admin, secret, "Hidden")
	chatOf := func(o observations.Observation) pgtype.UUID {
		return w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'shared') RETURNING id`, o.ID)
	}
	get := func(as string, o observations.Observation) *httptest.ResponseRecorder {
		return w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID, "")
	}

	rec := get("reader", open)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[map[string]any](t, rec)["chat_id"]; got != nil {
		t.Errorf("chat_id before a chat exists = %v", got)
	}

	chat := chatOf(open)
	hiddenChat := chatOf(hidden)
	w.db.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'ed', 'a')`, chat, ed.ID)
	for _, as := range []string{"reader", "ed"} {
		rec = get(as, open)
		wantStatus(t, rec, http.StatusOK)
		if got := decode[map[string]any](t, rec)["chat_id"]; got != chat.String() {
			t.Errorf("%s chat_id = %v, want %s", as, got, chat)
		}
	}

	rec = get("ed", hidden)
	wantError(t, rec, 404, "not_found", "observation not found")
	if strings.Contains(rec.Body.String(), hiddenChat.String()) {
		t.Errorf("the hidden observation's chat id leaked: %s", rec.Body)
	}
}
