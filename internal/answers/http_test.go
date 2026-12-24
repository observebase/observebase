package answers_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/search"
)

type envelope struct {
	Finding     map[string]any  `json:"finding"`
	Folder      *map[string]any `json:"folder"`
	Permissions map[string]bool `json:"permissions"`
}

func TestReadingAnAnswerFollowsWhoAskedAndWhereItIsKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	w.superuser(t, "root")
	w.user(t, "admin", auth.RoleAdmin)
	w.user(t, "other", auth.RoleEditor)
	unsaved := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi)})
	saved := w.save(t, w.user(t, "ed", auth.RoleEditor), answers.SaveInput{FolderID: w.general})
	for _, tc := range []struct {
		name, as, id string
		status       int
		link         string
	}{
		{"the requester reads the unsaved answer", "vi", unsaved.ID, 200, ""},
		{"a superuser reads the unsaved answer", "root", unsaved.ID, 200, ""},
		{"an admin gets the unknown 404", "admin", unsaved.ID, 404, ""},
		{"anyone else gets the unknown 404", "other", unsaved.ID, 404, ""},
		{"a viewer reads a saved answer in a folder they see", "vi", saved.ID, 200, `</api/v1/observations/` + saved.ObservationID + `>; rel="successor-version"`},
		{"an unknown id", "vi", unknownID, 404, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := w.api.do(t, tc.as, "GET", "/api/v1/runs/"+tc.id+"/answer")
			if tc.status == 404 {
				wantError(t, rec, 404, "not_found", "finding not found")
				return
			}
			wantStatus(t, rec, tc.status)
			if got := rec.Header().Get("Link"); got != tc.link {
				t.Errorf("Link = %q, want %q", got, tc.link)
			}
		})
	}
}

func TestAnUnsavedAnswerHasNoFolderAndGrantsNothingButReading(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	f := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi), Evidence: evidence(t, 1)})

	got := decode[envelope](t, w.api.do(t, "vi", "GET", "/api/v1/runs/"+f.ID+"/answer"))

	if got.Folder != nil || len(got.Permissions) != 4 || got.Permissions["edit"] || got.Permissions["comment"] || got.Permissions["manage"] || got.Permissions["create"] {
		t.Errorf("folder %v permissions %v", got.Folder, got.Permissions)
	}
	if got.Finding["observation_id"] != nil || got.Finding["url"] != nil || got.Finding["agent_request_id"] != f.AgentRequestID {
		t.Errorf("finding = %v", got.Finding)
	}
	windows, _ := got.Finding["evidence_windows"].([]any)
	if len(windows) != 1 || windows[0].(map[string]any)["own"] != false || windows[0].(map[string]any)["from"] != "2026-11-20T10:00:00Z" {
		t.Errorf("evidence_windows = %v", got.Finding["evidence_windows"])
	}
}

func TestASavedAnswerReadsItsFolderAndPermissionsFromItsObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	shop := foldertest.Open(t, w.db, "Shop")
	f := w.save(t, ed, answers.SaveInput{FolderID: shop})

	got := decode[envelope](t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"))

	if got.Folder == nil || (*got.Folder)["title"] != "Shop" || !got.Permissions["edit"] {
		t.Errorf("folder %v permissions %v", got.Folder, got.Permissions)
	}
	if got.Finding["url"] != "https://observebase.example.com/o/"+f.ObservationID || got.Finding["folder_id"] != shop.String() {
		t.Errorf("finding = %v", got.Finding)
	}
}

func TestAnAnswerAskedOnADashboardNamesItOnlyWhileTheReaderCanViewIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.superuser(t, "admin")
	vi := w.user(t, "vi", auth.RoleViewer, "sre")
	board := w.dashboard(t, admin, foldertest.Restricted(t, w.db, "SRE", "sre"), "Payments")
	f := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi), AskDashboardID: board})

	got := decode[envelope](t, w.api.do(t, "vi", "GET", "/api/v1/runs/"+f.ID+"/answer"))
	if ask, _ := got.Finding["ask_on"].(map[string]any); ask["dashboard_id"] != board.String() || ask["title"] != "Payments" {
		t.Fatalf("ask_on = %v", got.Finding["ask_on"])
	}

	foldertest.Move(t, w.db, board, foldertest.Restricted(t, w.db, "DB", "dba"))

	got = decode[envelope](t, w.api.do(t, "vi", "GET", "/api/v1/runs/"+f.ID+"/answer"))
	if got.Finding["ask_on"] != nil {
		t.Errorf("ask_on = %v, want null once the dashboard is hidden", got.Finding["ask_on"])
	}
	if got := decode[envelope](t, w.api.do(t, "admin", "GET", "/api/v1/runs/"+f.ID+"/answer")); got.Finding["ask_on"] == nil {
		t.Error("an admin lost ask_on")
	}
}

func TestAnAnswerThatPointsToWhatExistsShowsItAsItIsNowAndOnlyToWhoCanView(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.superuser(t, "admin")
	vi := w.user(t, "vi", auth.RoleViewer, "sre")
	shared := w.dashboard(t, admin, w.general, "Node Exporter Full")
	hidden := w.dashboard(t, admin, foldertest.Restricted(t, w.db, "SRE", "sre"), "Node Exporter Secret")
	notes := w.observation(t, admin, w.general, "Node outage")
	why := []search.Why{{Signal: "title", Words: []string{"node", "exporter"}}}
	f := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi), Existing: []answers.ExistingItem{
		{Kind: search.KindDashboard, ID: shared.String(), Grade: search.GradeSame, Why: why},
		{Kind: search.KindObservation, ID: notes.String(), Grade: search.GradeRelated},
		{Kind: search.KindDashboard, ID: hidden.String(), Grade: search.GradeRelated},
	}})
	existing := func(as string) []any {
		t.Helper()
		got := decode[envelope](t, w.api.do(t, as, "GET", "/api/v1/runs/"+f.ID+"/answer"))
		list, _ := got.Finding["existing"].([]any)
		return list
	}

	list := existing("vi")
	if len(list) != 3 {
		t.Fatalf("existing = %v", list)
	}
	first := list[0].(map[string]any)
	if first["id"] != shared.String() || first["title"] != "Node Exporter Full" || first["grade"] != "same" || first["owner"] == "" || first["changed_at"] == "" ||
		first["url"] != "https://observebase.example.com/d/"+shared.String()+"/node-exporter-full" || first["folder"].(map[string]any)["title"] != "General" || len(first["why"].([]any)) != 1 {
		t.Errorf("first = %v", first)
	}
	if second := list[1].(map[string]any); second["kind"] != "observation" || second["grade"] != "related" || len(second["why"].([]any)) != 0 {
		t.Errorf("second = %v", second)
	}

	w.exec(t, `UPDATE dashboards SET title = 'Hosts' WHERE id = $1`, shared)
	foldertest.Move(t, w.db, hidden, foldertest.Restricted(t, w.db, "DB", "dba"))
	list = existing("vi")
	if len(list) != 2 || list[0].(map[string]any)["title"] != "Hosts" {
		t.Errorf("after a rename and a move, existing = %v", list)
	}
	if len(existing("admin")) != 3 {
		t.Error("an admin lost an item")
	}
}

type failingResolver struct{}

func (failingResolver) Resolve(context.Context, auth.Principal, []search.Ref) ([]search.Match, error) {
	return nil, errors.New("the search is down")
}

func TestAnAnswerStillLoadsWhenItsExistingMatchesCannotBeResolved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	shared := w.dashboard(t, ed, w.general, "Node Exporter Full")
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: w.chatRun(t, ed), Existing: []answers.ExistingItem{{Kind: search.KindDashboard, ID: shared.String(), Grade: search.GradeSame}}})
	w.svc.ResolveExistingWith(failingResolver{})

	got := decode[envelope](t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"))
	if list, _ := got.Finding["existing"].([]any); got.Finding["id"] != f.ID || len(list) != 0 {
		t.Errorf("finding = %v", got.Finding)
	}
}

func TestAnUnsavedAnswerOnADashboardIsReadOnlyWhileTheRequesterCanViewIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	ed := w.user(t, "ed", auth.RoleEditor, "sre")
	board := w.dashboard(t, admin, foldertest.Restricted(t, w.db, "SRE", "sre"), "Payments")
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: w.run(t, ed, board), DashboardID: board})

	wantStatus(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"), 200)
	foldertest.Move(t, w.db, board, foldertest.Restricted(t, w.db, "DB", "dba"))

	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"), 404, "not_found", "finding not found")
	if got, found, err := w.svc.ForRequest(ctxAs(t, ed), ed, id(t, f.AgentRequestID)); err != nil || found || got.ID != "" {
		t.Errorf("ForRequest = %+v %v %v, want not found", got, found, err)
	}
}

func TestAnAnswerSharedInAThreadIsReadByThoseWhoReadTheThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	reader := w.user(t, "reader", auth.RoleViewer)
	run := w.chatRun(t, vi)
	f := w.save(t, vi, answers.SaveInput{AgentRequestID: run})
	obs := w.observation(t, w.user(t, "ed", auth.RoleEditor), w.general, "Thread home")
	message := w.sharedThreadMessage(t, obs, vi.ID, "vi")
	w.exec(t, `UPDATE runs SET input = input || jsonb_build_object('thread_message_id', $1::uuid) WHERE id = $2`, message, run)

	wantStatus(t, w.api.do(t, "reader", "GET", "/api/v1/runs/"+f.ID+"/answer"), 404)

	var mu sync.Mutex
	var asked []pgtype.UUID
	w.svc.ReadThreadsWith(func(_ context.Context, by auth.Principal, messageIDs []pgtype.UUID) (map[pgtype.UUID]bool, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, messageIDs...)
		if by.ID != reader.ID {
			return nil, errors.New("cannot read the thread")
		}
		return map[pgtype.UUID]bool{message: true}, nil
	})

	wantStatus(t, w.api.do(t, "reader", "GET", "/api/v1/runs/"+f.ID+"/answer"), 200)
	w.user(t, "stranger", auth.RoleViewer)
	wantStatus(t, w.api.do(t, "stranger", "GET", "/api/v1/runs/"+f.ID+"/answer"), 404)
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || asked[0] != message {
		t.Errorf("thread reads = %v, want the share message twice", asked)
	}
}

func TestASavedAnswerWhoseObservationIsHiddenStaysReadableThroughItsThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.user(t, "admin", auth.RoleAdmin)
	reader := w.user(t, "reader", auth.RoleViewer)
	run := w.run(t, admin, nil)
	hidden := w.observation(t, admin, foldertest.AdminsOnly(t, w.db, "Admins"), "Hidden")
	w.exec(t, `WITH n AS (UPDATE runs SET last_output_seq = last_output_seq + 1, observation_id = coalesce(observation_id, $1) WHERE id = $2 RETURNING workspace_id, id, last_output_seq)
		INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body) SELECT workspace_id, id, last_output_seq, 'block', 'observation', $1, '{}' FROM n`, hidden, run)
	f := w.save(t, admin, answers.SaveInput{AgentRequestID: run})
	message := w.sharedThreadMessage(t, hidden, admin.ID, "admin")
	w.exec(t, `UPDATE runs SET input = input || jsonb_build_object('thread_message_id', $1::uuid) WHERE id = $2`, message, run)
	w.svc.ReadThreadsWith(func(context.Context, auth.Principal, []pgtype.UUID) (map[pgtype.UUID]bool, error) {
		return map[pgtype.UUID]bool{message: true}, nil
	})

	got, err := w.svc.Get(ctxAs(t, reader), reader, id(t, f.ID))

	if err != nil || got.ObservationID != "" || got.FolderID != "" || got.Folder != nil || !got.Abilities.View || got.Abilities.Comment {
		t.Fatalf("got %+v %v, want the answer without its hidden observation", got, err)
	}
	if got.SavableBy(reader) {
		t.Error("a reader who did not ask may save the answer")
	}
}

func TestReadingAnUnsavedAnswerRecordsTheRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.chatRun(t, vi)
	unsaved := w.save(t, vi, answers.SaveInput{AgentRequestID: run})
	saved := w.save(t, ed, answers.SaveInput{FolderID: w.general})
	var mu sync.Mutex
	var reads []pgtype.UUID
	w.svc.RecordAnswerReadsWith(func(_ context.Context, runID pgtype.UUID) {
		mu.Lock()
		reads = append(reads, runID)
		mu.Unlock()
	})

	for _, f := range []answers.Answer{unsaved, saved} {
		if _, err := w.svc.Read(ctxAs(t, vi), vi, id(t, f.ID)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.svc.Read(ctxAs(t, vi), vi, id(t, unknownID)); !errors.Is(err, answers.ErrNotFound) {
		t.Errorf("unknown read err = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reads) != 1 || reads[0] != run {
		t.Errorf("reads = %v, want only the unsaved answer's run", reads)
	}
}

func TestDatasourceNamesComeFromTheReaderOnEveryRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	coverage, err := answers.CheckCoverage([]string{"prom", "loki"}, []answers.NotCheckedInput{{Datasource: "tempo", Reason: answers.NotCheckedUnreachable}})
	if err != nil {
		t.Fatal(err)
	}
	f := w.save(t, ed, answers.SaveInput{FolderID: w.general, Coverage: coverage})
	w.svc.NameDatasourcesWith(func(_ context.Context, by auth.Principal) map[string]string {
		if by.ID != ed.ID {
			return nil
		}
		return map[string]string{"prom": "Prometheus", "tempo": "Tempo", "other": "Other"}
	})

	got := decode[envelope](t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer")).Finding

	checked, _ := got["checked_datasources"].([]any)
	if len(checked) != 2 || checked[0].(map[string]any)["name"] != "Prometheus" || checked[1].(map[string]any)["name"] != nil {
		t.Errorf("checked_datasources = %v", got["checked_datasources"])
	}
	notChecked, _ := got["not_checked"].([]any)
	if len(notChecked) != 1 || notChecked[0].(map[string]any)["datasource_name"] != "Tempo" || notChecked[0].(map[string]any)["name"] != "tempo" {
		t.Errorf("not_checked = %v", got["not_checked"])
	}
	if n := w.count(t, `SELECT count(*) FROM answers WHERE coverage::text LIKE '%Prometheus%'`); n != 0 {
		t.Error("a datasource name was stored")
	}
}

func TestSavingAnAnswerAsADashboardMakesOneFromItsEvidence(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.chatRun(t, ed)
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: run, Title: "Checkout errors", Markdown: "## Pods ran out of memory\n\nmore", Evidence: evidence(t, 2)})

	rec := w.api.do(t, "ed", "POST", "/api/v1/runs/"+f.ID+"/answer/dashboard")

	wantStatus(t, rec, http.StatusCreated)
	got := decode[map[string]any](t, rec)
	dash := got["dashboard"].(map[string]any)
	if rec.Header().Get("Location") != "/api/v1/dashboards/"+dash["id"].(string) || dash["title"] != "Checkout errors" {
		t.Errorf("Location %q dashboard %v", rec.Header().Get("Location"), dash)
	}
	if got := w.text(t, `SELECT spec->>'description' FROM dashboard_versions WHERE dashboard_id = $1`, dash["id"]); got != "Pods ran out of memory" {
		t.Errorf("description = %q", got)
	}
	if got := w.text(t, `SELECT coalesce(c.dashboard_id::text, '') FROM conversations c JOIN runs r ON r.conversation_id = c.id WHERE r.id = $1`, run); got != dash["id"] {
		t.Errorf("chat dashboard = %q, want the made dashboard", got)
	}
}

func TestSavingAnAnswerAsADashboardNeedsEvidenceAndItsReader(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vi := w.user(t, "vi", auth.RoleViewer)
	w.user(t, "admin", auth.RoleAdmin)
	w.user(t, "other", auth.RoleEditor)
	empty := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi)})
	withEvidence := w.save(t, vi, answers.SaveInput{AgentRequestID: w.chatRun(t, vi), Evidence: evidence(t, 1)})
	for _, tc := range []struct {
		name, as, id string
		status       int
		code, msg    string
	}{
		{"no evidence", "vi", empty.ID, 409, "finding_has_no_evidence", answers.ErrNoEvidence.Error()},
		{"someone who cannot read it", "other", withEvidence.ID, 404, "not_found", "finding not found"},
		{"an unknown answer", "vi", unknownID, 404, "not_found", "finding not found"},
		{"a bad id", "vi", "nope", 400, "invalid_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, w.api.do(t, tc.as, "POST", "/api/v1/runs/"+tc.id+"/answer/dashboard"), tc.status, tc.code, tc.msg)
		})
	}
	if n := w.count(t, `SELECT count(*) FROM dashboards`); n != 0 {
		t.Errorf("dashboards = %d, want 0", n)
	}
}

func TestAnyReaderOfASavedAnswerMakesADashboardFromIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "other", auth.RoleEditor)
	f := w.save(t, ed, answers.SaveInput{FolderID: w.general, Evidence: evidence(t, 1)})

	wantStatus(t, w.api.do(t, "other", "POST", "/api/v1/runs/"+f.ID+"/answer/dashboard"), http.StatusCreated)
}

func TestAFailingStoreAnswersInternalAndLogsNoText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	f := w.save(t, ed, answers.SaveInput{FolderID: w.general})
	w.exec(t, `ALTER TABLE answers RENAME TO answers_gone`)

	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"), 500, "internal", "internal error")

	record := w.logs.Find(t, "get finding")
	w.logs.AssertSafeFailure(t, record, "internal", "does not exist")
	if record["finding_id"] != f.ID || record["principal_id"] != ed.ID {
		t.Errorf("record = %v", record)
	}
}

func TestAnAnswerIsNamedByItsRunAndNotByItsRowID(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	runID := w.chatRun(t, ed)
	run := runID.String()
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: runID, Evidence: evidence(t, 1)})
	if f.ID != run || f.RowID == run || f.RowID == "" {
		t.Fatalf("ID %q RowID %q, want the run %q and a row id of its own", f.ID, f.RowID, run)
	}

	rec := w.api.do(t, "ed", "GET", "/api/v1/runs/"+run+"/answer")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[envelope](t, rec).Finding["id"]; got != run {
		t.Errorf("GET by the run answered id %v, want the run %s", got, run)
	}
	wantStatus(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.RowID+"/answer"), http.StatusNotFound)
}

func TestTheFindingsRoutesAreGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.chatRun(t, ed)
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: run, Evidence: evidence(t, 1)})
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/findings"},
		{"GET", "/api/v1/findings/" + f.ID},
		{"GET", "/api/v1/findings/" + f.RowID},
		{"POST", "/api/v1/findings/" + f.ID + "/dashboard"},
		{"GET", "/api/v1/findings/" + f.ID + "/panels/E1/data"},
	} {
		wantStatus(t, w.api.do(t, "ed", tc.method, tc.path), http.StatusNotFound)
	}
}

func TestAnAnswerWithoutARunKeepsItsOwnIdAndARunWithoutAnAnswerIsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	f := w.save(t, ed, answers.SaveInput{FolderID: foldertest.Open(t, w.db, "Shop")})
	if f.ID != f.RowID {
		t.Fatalf("ID %q RowID %q, want one id", f.ID, f.RowID)
	}
	wantStatus(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+f.ID+"/answer"), http.StatusOK)

	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/runs/"+w.chatRun(t, ed).String()+"/answer"), http.StatusNotFound, "not_found", "finding not found")
}

func TestAnAnswerBecomesADashboardThroughItsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.chatRun(t, ed)
	w.save(t, ed, answers.SaveInput{AgentRequestID: run, Title: "Checkout errors", Markdown: "## Pods ran out of memory", Evidence: evidence(t, 1)})

	rec := w.api.do(t, "ed", "POST", "/api/v1/runs/"+run.String()+"/answer/dashboard")

	wantStatus(t, rec, http.StatusCreated)
	if decode[map[string]any](t, rec)["dashboard"].(map[string]any)["title"] != "Checkout errors" {
		t.Errorf("body %s", rec.Body.String())
	}
}

func (w *world) sharedThreadMessage(t *testing.T, observation pgtype.UUID, author, name string) pgtype.UUID {
	t.Helper()
	conversation := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'observation', $1, 'shared') RETURNING id`, observation)
	return w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'message', 'user', $2, $3, 'see', '{"anchor":{"kind":"text"}}') RETURNING id`, conversation, author, name)
}
