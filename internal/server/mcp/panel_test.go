package mcp

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/auth"
)

func announcing(mime string) func(*mcplib.InitializeRequest) {
	return func(r *mcplib.InitializeRequest) {
		r.Params.Capabilities.Extensions = map[string]any{appsExtension: map[string]any{"mimeTypes": []string{mime}}}
	}
}

var auditChart = map[string]any{"datasource": "observebase-audit", "query": "*", "type": "table"}

func drawn(t *testing.T, res *mcplib.CallToolResult) bool {
	t.Helper()
	got := body(t, res)
	if res.IsError || got["open_url"] == nil {
		t.Fatalf("show_panel = %v %v", res.IsError, got)
	}
	_, app := got["panel"]
	return app
}

func resourceURI(tool mcplib.Tool) any {
	if tool.Meta == nil {
		return nil
	}
	ui, _ := tool.Meta.AdditionalFields["ui"].(map[string]any)
	return ui["resourceUri"]
}

func TestShowPanelSendsTheAppOnlyToAClientThatAnnouncedIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{panel: []byte(panelHTML)})
	_, key := w.key("bot", auth.RoleAdmin, false)
	plain, apps, wrong := w.connect(key, nil), w.connect(key, announcing(panelMIME)), w.connect(key, announcing("text/html"))

	if uri := resourceURI(apps.names()["show_panel"]); uri != panelURI {
		t.Errorf("an apps client sees show_panel with resource %v", uri)
	}
	for name, s := range map[string]*session{"plain": plain, "wrong mime": wrong} {
		if uri := resourceURI(s.names()["show_panel"]); uri != nil {
			t.Errorf("a %s client sees the resource %v", name, uri)
		}
		if drawn(t, s.call("show_panel", auditChart, nil)) {
			t.Errorf("a %s client was sent the app", name)
		}
	}
	if !drawn(t, apps.call("show_panel", auditChart, nil)) {
		t.Error("the announcing client was not sent the app")
	}
	perRequest := w.raw(raw{header: "Bearer " + key, body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"show_panel",` +
		`"arguments":{"datasource":"observebase-audit","query":"*","type":"table"},` +
		`"_meta":{"` + mcplib.MetaKeyClientCapabilities + `":{"extensions":{"` + appsExtension + `":{"mimeTypes":["` + panelMIME + `"]}}}}}}`})
	result, _ := readAll(t, perRequest)["result"].(map[string]any)
	if structured, _ := result["structuredContent"].(map[string]any); structured["panel"] == nil {
		t.Errorf("per-request capabilities did not draw the app: %v", result)
	}
	if refused := apps.call("show_panel", map[string]any{}, nil); !refused.IsError || body(t, refused)["code"] != "invalid_request" {
		t.Errorf("a refused show_panel = %v", body(t, refused))
	}
	read := mcplib.ReadResourceRequest{}
	read.Params.URI = panelURI
	got, err := apps.c.ReadResource(t.Context(), read)
	if err != nil || len(got.Contents) != 1 {
		t.Fatalf("read resource = %+v, %v", got, err)
	}
	if c, ok := got.Contents[0].(mcplib.TextResourceContents); !ok || c.Text != panelHTML || c.MIMEType != panelMIME || c.URI != panelURI {
		t.Errorf("resource = %+v", got.Contents[0])
	}
}

func TestWithoutABuiltPanelAnAnnouncingClientSeesAnOrdinaryTool(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	_, key := w.key("bot", auth.RoleAdmin, false)
	apps := w.connect(key, announcing(panelMIME))

	if uri := resourceURI(apps.names()["show_panel"]); uri != nil {
		t.Errorf("show_panel carries %v", uri)
	}
	if drawn(t, apps.call("show_panel", auditChart, nil)) {
		t.Error("the app was sent without a built panel")
	}
	if _, err := apps.c.ListResources(t.Context(), mcplib.ListResourcesRequest{}); err == nil {
		t.Error("the server offers resources without a built panel")
	}
}

func TestTheEmbeddedPanelIsTheBuiltOne(t *testing.T) {
	t.Parallel()
	onDisk, err := os.ReadFile("panelapp/panel.html")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if embedded := BuiltPanel(); !bytes.Equal(embedded, onDisk) {
		t.Fatalf("the server embeds %d bytes, but panelapp/panel.html holds %d", len(embedded), len(onDisk))
	}
	built, err := os.ReadFile("../../../web/dist-panel/panel.html")
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("OBSERVEBASE_REQUIRE_BUILT_PANEL") != "1" {
		t.Skip("the web app is not built; make build writes web/dist-panel/panel.html and internal/server/mcp/panelapp/panel.html")
	}
	if err != nil {
		t.Fatalf("OBSERVEBASE_REQUIRE_BUILT_PANEL is set but the built panel is missing: %v", err)
	}
	embedded := BuiltPanel()
	if len(embedded) == 0 || !bytes.Equal(embedded, built) {
		t.Fatalf("the server embeds %d bytes of panelapp/panel.html, but the build wrote %d; build the web app before the server", len(embedded), len(built))
	}
	for _, check := range []struct {
		pattern string
		want    int
	}{
		{`<script type="module">`, 1},
		{`<script[^>]*\bsrc=`, 0},
		{`<link[^>]*rel="stylesheet"`, 0},
		{`<div id="root"></div>`, 1},
	} {
		if n := len(regexp.MustCompile(check.pattern).FindAllIndex(embedded, -1)); n != check.want {
			t.Errorf("the embedded panel has %d of %s, want %d: it must be one self-contained file", n, check.pattern, check.want)
		}
	}
}

func TestAClientThatInitializesIsNamedAndDrawnThroughItsSessionLabel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{panel: []byte(panelHTML)})
	_, key := w.key("bot", auth.RoleAdmin, false)
	initialize := func(caps string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"Zed","version":"1"},"capabilities":` + caps + `}}`
	}
	label := func(caps string) string {
		res := w.raw(raw{header: "Bearer " + key, body: initialize(caps)})
		if res.StatusCode != http.StatusOK {
			t.Fatalf("initialize = %d %s", res.StatusCode, res.body)
		}
		return res.Header.Get(mcpserver.HeaderKeySessionID)
	}
	apps, plain := label(`{"extensions":{"`+appsExtension+`":{"mimeTypes":["`+panelMIME+`"]}}}`), label(`{}`)
	if !strings.HasSuffix(apps, ".ui") || strings.HasSuffix(plain, ".ui") || parseLabel(plain).client != "Zed" {
		t.Fatalf("labels = %q, %q", apps, plain)
	}
	call := func(label, name, args string) map[string]any {
		res := w.raw(raw{header: "Bearer " + key, extra: http.Header{mcpserver.HeaderKeySessionID: {label}},
			body: `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`})
		result, _ := readAll(t, res)["result"].(map[string]any)
		structured, _ := result["structuredContent"].(map[string]any)
		return structured
	}
	chart := `{"datasource":"observebase-audit","query":"*","type":"table"}`
	for _, tc := range []struct {
		label string
		draws bool
	}{{apps, true}, {plain, false}, {apps[:len(apps)-1], false}} {
		if _, drawn := call(tc.label, "show_panel", chart)["panel"]; drawn != tc.draws {
			t.Errorf("show_panel with label %q drew the app: %v", tc.label, drawn)
		}
	}
	for _, l := range []string{plain, "so1.forged.WmVk"} {
		dashboard := `{"spec":` + strings.Replace(textSpec, "Notes", l, 1) + `,"folder_id":"` + w.general.String() + `"}`
		if got := call(l, "create_dashboard", dashboard); got == nil {
			t.Fatalf("create_dashboard with label %q failed", l)
		}
	}
	rows, err := w.d.SQLDB(t).QueryContext(t.Context(), `SELECT coalesce(origin_client, '') FROM activity WHERE type = 'dashboard.created' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var clients []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
	}
	if strings.Join(clients, ",") != "Zed," {
		t.Errorf("dashboards created by clients %q", clients)
	}
}
