package mcp

import (
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

func (w *world) board(by auth.Principal) string {
	w.t.Helper()
	d, _, err := w.dash.Create(datasource.WithAccess(auth.WithPrincipal(w.t.Context(), by), datasource.Access{By: by}), by, w.general, []byte(textSpec), "")
	if err != nil {
		w.t.Fatal(err)
	}
	return d.ID
}

func (w *world) calls(tool string) int {
	w.t.Helper()
	return w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_id = $1`, tool)
}

func TestAnAgentsWriteIsRecordedWhileTheAuditWriterIsStuck(t *testing.T) {
	w := newWorld(t, options{audit: true, stuck: true})
	ed := w.user("ed", auth.RoleEditor)
	_, token := w.oauthGrant(ed, "Cursor", "direct")
	board := w.board(ed)
	s := w.connect(token, nil)
	for name, action := range map[string]string{"pin_dashboard": "agent.tool_call", "set_home_dashboard": "home_dashboard.set"} {
		if res := s.call(name, map[string]any{"dashboard_id": board}, nil); res.IsError {
			t.Fatalf("%s = %s", name, text(res))
		}
		if n := w.count(`SELECT count(*) FROM audit_events WHERE action = $1 AND tool = $2`, action, name); n != 1 {
			t.Errorf("%s left %d %s records, want 1", name, n, action)
		}
	}
	if res := s.call("create_folder", map[string]any{"title": "Team"}, nil); res.IsError {
		t.Fatalf("create_folder = %s", text(res))
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'folder.create' AND tool = 'create_folder' AND origin = 'mcp' AND origin_client = 'Cursor'`); n != 1 {
		t.Errorf("create_folder left %d folder.create records, want 1", n)
	}
	if n := w.calls("list_folders"); n != 0 {
		t.Errorf("%d reads were written by a stuck writer", n)
	}
}

func TestAWriteIsRecordedOnceWithItsTool(t *testing.T) {
	w := newWorld(t, options{audit: true})
	ed := w.user("ed", auth.RoleEditor)
	_, token := w.oauthGrant(ed, "Cursor", "direct")
	s := w.connect(token, nil)
	if res := s.call("pin_dashboard", map[string]any{"dashboard_id": w.board(ed)}, nil); res.IsError {
		t.Fatalf("pin_dashboard = %s", text(res))
	}
	if res := s.call("pin_dashboard", map[string]any{"dashboard_id": "8f6a0d0c-7c0e-4f5c-9d33-2f1b8b8f0d11"}, nil); !res.IsError {
		t.Fatalf("pinning an unknown dashboard = %s", text(res))
	}
	s.call("list_folders", map[string]any{}, nil)
	w.flush()
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_id = 'pin_dashboard' AND outcome = 'success'`); n != 1 {
		t.Errorf("a pin was recorded %d times", n)
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_id = 'pin_dashboard' AND outcome = 'failed' AND reason = 'not_found'`); n != 1 {
		t.Errorf("a refused pin was recorded %d times", n)
	}
	if n := w.calls("list_folders"); n != 1 {
		t.Errorf("a read was recorded %d times", n)
	}
}

func TestAClaimedRunIsRecordedAndAnEmptyPollIsNot(t *testing.T) {
	w := newWorld(t, options{audit: true})
	ed := w.user("ed", auth.RoleEditor)
	grantID, token := w.oauthGrant(ed, "Cursor", "direct")
	w.d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'Connected', 'user', 1, $1::uuid, 'mcp')`, grantID)
	_, idle := w.key("idle", auth.RoleViewer, false)
	worker, stranger := w.connect(token, nil), w.connect(idle, nil)
	for range 3 {
		if res := worker.call("claim_run", map[string]any{"wait_seconds": 0}, nil); res.IsError {
			t.Fatalf("an empty poll = %s", text(res))
		}
		if res := stranger.call("claim_run", map[string]any{"wait_seconds": 0}, nil); !res.IsError {
			t.Fatalf("a claim by a key that takes no runs = %s", text(res))
		}
	}
	run := w.start(ed, "Errors by service")
	w.d.Exec(t, `UPDATE runs SET agent_id = (SELECT id FROM agents WHERE grant_id = $2::uuid) WHERE id = $1`, run, grantID)
	claimed := body(t, worker.call("claim_run", map[string]any{"wait_seconds": 0}, nil))
	held, _ := claimed["run"].(map[string]any)
	if held["id"] != run {
		t.Fatalf("claim_run = %v", claimed)
	}
	attempt := map[string]any{"run_id": run, "attempt": held["attempt"]}
	for range 3 {
		if res := worker.call("report_run", attempt, nil); res.IsError {
			t.Fatalf("report_run = %s", text(res))
		}
	}
	if res := worker.call("finish_run", map[string]any{"run_id": run, "attempt": held["attempt"], "outcome": "failed", "message": "no data"}, nil); res.IsError {
		t.Fatalf("finish_run = %s", text(res))
	}
	w.flush()
	for _, tc := range []struct {
		what, where string
	}{
		{"the claim", `action = 'run.start' AND target_id = '` + run + `' AND agent_name = 'Cursor'`},
		{"the end", `action = 'run.finish' AND target_id = '` + run + `'`},
		{"the refused claims", `action = 'agent.tool_call' AND target_id = 'claim_run' AND reason = 'not_a_worker'`},
	} {
		if n := w.count(`SELECT count(*) FROM audit_events WHERE ` + tc.where); n != 1 {
			t.Errorf("%s left %d records, want 1", tc.what, n)
		}
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action LIKE 'run.%' OR action LIKE 'agent.%'`); n != 4 {
		t.Errorf("%d records in all, want the queued run, its claim, its end and one refusal", n)
	}
}
