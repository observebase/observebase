package inboundmcp

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

func TestASourceThatDiscoversOnlyOlderProtocolVersionsStillConnects(t *testing.T) {
	up := newUpstream()
	up.set(standardTools()...)
	methods := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &message); err != nil {
				t.Error(err)
			}
			methods = append(methods, message.Method)
		}
		if message.Method == "server/discover" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(message.ID) + `,"result":{"resultType":"complete","supportedVersions":["2025-11-25","2025-06-18"],"capabilities":{"tools":{}}}}`))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.Host = "tools.example"
		up.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	connector := MCPConnector{Trip: http.DefaultTransport, Version: "test"}
	target := Target{URL: srv.URL + "/mcp", Header: "X-Api-Key", Secret: datasource.NewSecret(apiKey)}

	found, err := connector.Tools(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(found, func(f Found) bool { return f.Name == "read_logs" }) {
		t.Errorf("found %v, want read_logs among them", found)
	}
	methods = nil
	called, err := connector.Call(t.Context(), target, "write_note", nil, map[string]any{"text": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `echo {"text":"x"}`; called.Text != want {
		t.Errorf("the call answered %q, want %q", called.Text, want)
	}
	if want := []string{"server/discover", "initialize", "notifications/initialized", "tools/call"}; !slices.Equal(methods, want) {
		t.Errorf("one call sent %v, want %v", methods, want)
	}
}
