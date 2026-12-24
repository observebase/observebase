package inboundmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/sealed"
)

const (
	privateURL = "http://tools.internal/mcp"
	fileHeader = "X-Api-Key"
)

func fileSources() []config.MCPSource {
	return []config.MCPSource{
		{UID: "files", Name: "Files", Description: "Internal tools", URL: privateURL, Audience: datasource.AudienceEveryone, SecretHeader: fileHeader, Secret: datasource.NewSecret(apiKey), AllowPrivate: true, Approve: []string{"read_logs", "write_note", "restart_pod", "missing"}},
		{UID: "spare", Name: "Spare", URL: "https://other.example/mcp", Audience: datasource.AudienceAdmins},
	}
}

func (e *env) warnings(msg string) []string {
	e.t.Helper()
	var out []string
	for _, r := range e.logs.Records(e.t) {
		if r["msg"] == msg {
			out = append(out, fmt.Sprintf("%v %v", r["tool"], r["reason"]))
		}
	}
	return out
}

func TestProvisioningKeepsFileSourcesInStepWithTheFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) { o.connect = plainConnector })
	entries := fileSources()
	if err := e.svc.Provision(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	files := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/files", ""), http.StatusOK)
	if !files.Provisioned || !files.Private || !files.SecretSet || files.URL != privateURL || files.State != "unchecked" || *files.SecretHeader != "X-Api-Key" {
		t.Errorf("files = %+v", files)
	}
	row, err := e.svc.row(t.Context(), "files")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := sealed.Key(secretKey).Open(t.Context(), sealed.PurposeMCPSourceSecret, row.ID, row.Secret); err != nil || string(plain) != apiKey || strings.Contains(string(row.Secret), apiKey) {
		t.Errorf("the provisioned secret is not sealed to its row: %v", err)
	}
	refused := `{"error":"this MCP source is defined in the MCP sources file on the server and cannot be changed here","code":"provisioned"}`
	wantBody(t, e.api("Root", http.MethodPatch, "/files", `{"name":"Mine"}`), http.StatusConflict, refused)
	wantBody(t, e.api("Root", http.MethodDelete, "/files", ""), http.StatusConflict, refused)
	created := e.recorded("mcp_source.create")
	if len(created) != 2 || fmt.Sprint(created[0].Data) != "map[audience:everyone host:tools.internal name:Files private:true]" || fmt.Sprint(created[1].Data) != "map[audience:admins host:other.example name:Spare]" {
		t.Errorf("create audit = %+v", created)
	}

	if err := e.svc.Provision(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	if updates := e.recorded("mcp_source.update"); len(updates) != 0 {
		t.Errorf("an unchanged file wrote %+v", updates)
	}

	if _, err := e.outbound.Add(t.Context(), e.users["Root"], mustPattern(t, "tools.internal")); err != nil {
		t.Fatal(err)
	}
	e.up.set(callTools()...)
	if found := e.discover("files"); found.Source.State != "ready" {
		t.Fatalf("discovery = %+v", found)
	}
	before := len(e.tools("files"))
	entries[0].Name, entries[0].Secret = "Files 2", datasource.NewSecret("rotated")
	if err := e.svc.Provision(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	updated := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/files", ""), http.StatusOK)
	if updated.Name != "Files 2" || updated.State != "unchecked" || len(e.tools("files")) != before {
		t.Errorf("after a new name and secret = %+v with %d tools", updated, len(e.tools("files")))
	}
	entries[0].Secret, entries[0].SecretHeader = datasource.Secret{}, ""
	entries[0].URL = "http://tools.internal/v2"
	if err := e.svc.Provision(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	moved := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/files", ""), http.StatusOK)
	if moved.SecretSet || moved.SecretHeader != nil || len(e.tools("files")) != 0 {
		t.Errorf("after a new URL and no secret = %+v with %d tools", moved, len(e.tools("files")))
	}
	updates := e.recorded("mcp_source.update")
	if len(updates) != 2 || fmt.Sprint(updates[0].Data["changes"]) != "map[name:map[from:Files to:Files 2]]" || updates[0].Data["credential_changed"] != true || updates[1].Data["url_changed"] != true {
		t.Errorf("update audit = %+v", updates)
	}

	if err := e.svc.Provision(t.Context(), entries[1:]); err != nil {
		t.Fatal(err)
	}
	if rec := e.api("Root", http.MethodGet, "/files", ""); rec.Code != http.StatusNotFound {
		t.Errorf("a source left out of the file answers %d", rec.Code)
	}
	if deleted := e.recorded("mcp_source.delete"); len(deleted) != 1 || deleted[0].TargetID != "files" {
		t.Errorf("delete audit = %+v", deleted)
	}
	if got := e.scalar(`SELECT string_agg(uid, ',' ORDER BY uid) FROM datasources WHERE kind = 'tools'`); got != "spare" {
		t.Errorf("sources left = %s", got)
	}
}

type lookupFails struct{ sealed.Key }

func (lookupFails) Open(context.Context, string, pgtype.UUID, []byte) ([]byte, error) {
	return nil, fmt.Errorf("%w: connection reset", sealed.ErrKeyLookup)
}

func TestAFailedKeyLookupIsNotTakenForChangedCredentials(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) { o.connect = plainConnector })
	if err := e.svc.Provision(t.Context(), fileSources()); err != nil {
		t.Fatal(err)
	}
	before, err := e.svc.row(t.Context(), "files")
	if err != nil {
		t.Fatal(err)
	}
	e.svc.key = lookupFails{sealed.Key(secretKey)}
	if err := e.svc.Provision(t.Context(), fileSources()); !errors.Is(err, sealed.ErrKeyLookup) {
		t.Errorf("provisioning with a failing lookup = %v", err)
	}
	after, err := e.svc.row(t.Context(), "files")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before.Secret, after.Secret) || !after.UpdatedAt.Time.Equal(before.UpdatedAt.Time) {
		t.Errorf("a failed lookup rewrote the source's secret")
	}
	if _, failure, err := e.svc.open(t.Context(), after); failure != "" || !errors.Is(err, sealed.ErrKeyLookup) {
		t.Errorf("open = %q, %v", failure, err)
	}
}

func TestProvisioningRefusesAFileItCannotApplyAndChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.add("mine", "https://tools.example/mine", "")
	many := make([]config.MCPSource, MaxSources)
	for i := range many {
		many[i] = config.MCPSource{UID: fmt.Sprintf("s%02d", i), Name: "S", URL: "https://tools.example/s", Audience: datasource.AudienceEveryone}
	}
	for _, tc := range []struct {
		name    string
		entries []config.MCPSource
		want    error
		message string
	}{
		{"a uid an Admin registered", []config.MCPSource{fileSources()[1], {UID: "mine", Name: "Mine", URL: toolsURL, Audience: datasource.AudienceEveryone}}, ErrUIDTaken, `MCP source "mine": an MCP source with this uid already exists`},
		{"more sources than the limit", many, ErrTooMany, `MCP source "s49": too many MCP sources`},
		{"a plain http URL without allowPrivate", []config.MCPSource{{UID: "web", Name: "Web", URL: privateURL, Audience: datasource.AudienceEveryone}}, nil, `MCP source "web": url: must start with https://`},
		{"a secret without a header", []config.MCPSource{{UID: "web", Name: "Web", URL: toolsURL, Audience: datasource.AudienceEveryone, Secret: datasource.NewSecret("x")}}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := e.svc.Provision(t.Context(), tc.entries)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) || tc.message != "" && err.Error() != tc.message {
				t.Errorf("Provision = %v", err)
			}
			if got := e.scalar(`SELECT string_agg(uid, ',' ORDER BY uid) FROM datasources WHERE kind = 'tools'`); got != "mine" {
				t.Errorf("sources after a refused file = %s", got)
			}
		})
	}
}

func TestTheFilesApprovalsGoThroughDiscoveryAndApproveOnlyNewlyOfferedTools(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) { o.connect = plainConnector })
	entries := fileSources()
	if err := e.svc.Provision(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ApproveListed(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	failed := e.logs.Find(t, "MCP source tools not approved from the provisioning file: discovery failed")
	if failed["uid"] != "files" || failed["failure"] != FailureNotAllowed {
		t.Errorf("discovery warning = %v", failed)
	}
	if n := e.scalar(`SELECT count(*)::text FROM mcp_source_tools`); n != "0" {
		t.Errorf("%s tools stored before the host was allowed", n)
	}

	if _, err := e.outbound.Add(t.Context(), e.users["Root"], mustPattern(t, "tools.internal")); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ApproveListed(t.Context(), entries); err != nil {
		t.Fatal(err)
	}
	listed := e.tools("files")
	if listed["read_logs"].State != "approved" || listed["write_note"].State != "approved" || listed["restart_pod"].State != "refused" {
		t.Errorf("tools after the file's approvals = %+v", listed)
	}
	skipped := e.warnings("MCP source tool listed in the provisioning file was not approved")
	if want := []string{"restart_pod The server marks this tool as destructive.", "missing " + skipNotOffered}; !slices.Equal(skipped, want) {
		t.Errorf("skipped = %q", skipped)
	}
	if info := e.logs.Find(t, "MCP source tools approved from the provisioning file"); info["count"] != float64(2) {
		t.Errorf("approved log = %v", info)
	}
	approvals := e.recorded("mcp_source.approve")
	if len(approvals) != 2 || approvals[0].Data["provisioned"] != true || approvals[0].Data["private"] != true || approvals[0].Data["host"] != "tools.internal" {
		t.Errorf("approve audit = %+v", approvals)
	}
	res, err := e.svc.Call(e.as("Vic"), "files", "read_logs", json.RawMessage(`{"query":"x"}`))
	if err != nil || res.Text != `echo {"query":"x"}` {
		t.Errorf("a call to the private source = %+v %v", res, err)
	}
	e.logs.AssertAbsent(t, apiKey)

	e.up.set(readLogs("Read every log line."), plain("fresh", "Something new."))
	e.discover("files")
	entries[0].Approve = []string{"read_logs", "fresh", "write_note"}
	entries = append(entries, config.MCPSource{UID: "absent", Approve: []string{"x"}})
	err = e.svc.ApproveListed(t.Context(), entries)
	if !errors.Is(err, ErrNotFound) || !strings.HasPrefix(err.Error(), `MCP source "absent": `) {
		t.Errorf("ApproveListed with an unknown source = %v", err)
	}
	skipped = e.warnings("MCP source tool listed in the provisioning file was not approved")[2:]
	if want := []string{"read_logs " + skipChanged, "fresh " + skipKnown, "write_note " + skipNotOffered}; !slices.Equal(skipped, want) {
		t.Errorf("skipped = %q", skipped)
	}
	if listed := e.tools("files"); listed["fresh"].State != "offered" || listed["read_logs"].State != "changed" {
		t.Errorf("tools = %+v", listed)
	}
}

func TestListedApprovalsDecideEachNameByTheToolsState(t *testing.T) {
	t.Parallel()
	stored := []Tool{
		{Name: "offered", State: ToolOffered},
		{Name: "known", State: ToolOffered},
		{Name: "approved", State: ToolApproved},
		{Name: "refused", State: ToolRefused, Refusal: "too big"},
		{Name: "changed", State: ToolChanged},
		{Name: "gone", State: ToolGone},
	}
	approve, skipped := listedApprovals(stored, []string{"offered", "known", "approved", "refused", "changed", "gone", "unknown"}, map[string]bool{"known": true})
	if len(approve) != 1 || approve[0].Name != "offered" {
		t.Errorf("approve = %+v", approve)
	}
	want := []skippedTool{{"known", skipKnown}, {"refused", "too big"}, {"changed", skipChanged}, {"gone", skipNotOffered}, {"unknown", skipNotOffered}}
	if !slices.Equal(skipped, want) {
		t.Errorf("skipped = %+v", skipped)
	}
	if got := decidable([]Tool{{Name: "a", State: ToolRefused}, {Name: "b", State: ToolOffered}}); fmt.Sprint(got) != "map[b:true]" {
		t.Errorf("decidable = %v", got)
	}
}
