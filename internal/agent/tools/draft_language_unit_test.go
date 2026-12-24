package tools

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
	"github.com/observebase/observebase/internal/queryproxy"
)

type answeringModel struct{ query string }

func (answeringModel) Available() bool { return true }

func (m answeringModel) Start(context.Context, DraftRequest) (DraftSession, error) { return m, nil }

func (m answeringModel) Next(context.Context, []DraftResult) (DraftTurn, error) {
	input, err := json.Marshal(map[string]string{"query": m.query, "explanation": "Checkout errors."})
	return DraftTurn{Stop: DraftStopToolUse, ToolCalls: []DraftCall{{ID: "c1", Name: nameSubmitQuery, Input: input}}}, err
}

func (answeringModel) Close() {}

type searchServer struct {
	mu       sync.Mutex
	searches []string
}

func (s *searchServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	answer := `{}`
	switch {
	case r.URL.Path == "/":
		answer = `{"version":{"number":"8.19.2"}}`
	case strings.HasSuffix(r.URL.Path, "/_field_caps"):
		answer = `{"indices":["logs-shop"],"fields":{` +
			`"@timestamp":{"date":{"type":"date","searchable":true,"aggregatable":true}},` +
			`"team":{"keyword":{"type":"keyword","searchable":true,"aggregatable":true}},` +
			`"tier":{"keyword":{"type":"keyword","searchable":true,"aggregatable":true}}}}`
	case strings.HasSuffix(r.URL.Path, "/_validate/query"):
		answer = `{"valid":true}`
	case strings.HasSuffix(r.URL.Path, "/_search"):
		s.mu.Lock()
		s.searches = append(s.searches, string(body))
		s.mu.Unlock()
		answer = `{"hits":{"total":{"value":0,"relation":"eq"},"hits":[]}}`
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, answer)
}

func (s *searchServer) sampledAsLucene() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.searches, func(body string) bool { return strings.Contains(body, "query_string") })
}

func TestADraftSaysItIsKQLWhereTheSourceReadsLucene(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, language, answer, want string
		lucene                       bool
	}{
		{"KQL on a Lucene source", elasticsearch.QueryLanguageLucene, "team:checkout and tier:gold", "kql:team:checkout and tier:gold", false},
		{"KQL that already says so", elasticsearch.QueryLanguageLucene, "kql:team:checkout", "kql:team:checkout", false},
		{"Lucene on a Lucene source", elasticsearch.QueryLanguageLucene, "lucene:team:check~1", "lucene:team:check~1", true},
		{"Query DSL on a Lucene source", elasticsearch.QueryLanguageLucene, `{"query":{"match_all":{}}}`, `{"query":{"match_all":{}}}`, false},
		{"KQL on a KQL source", elasticsearch.QueryLanguageKQL, "team:checkout and tier:gold", "team:checkout and tier:gold", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			search := &searchServer{}
			server := httptest.NewServer(search)
			t.Cleanup(server.Close)
			source, err := elasticsearch.New(elasticsearch.Options{Flavor: elasticsearch.Elasticsearch, URL: server.URL, Index: "logs-*", QueryLanguage: tc.language, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			quiet := slog.New(slog.DiscardHandler)
			sources, err := datasource.NewRegistry(quiet, datasource.Instance{UID: "logs", Name: "Logs", Datasource: source})
			if err != nil {
				t.Fatal(err)
			}
			r := New(Deps{Datasources: sources, Runner: queryproxy.NewRunner(sources, quiet), Drafts: answeringModel{query: tc.answer}, Logger: quiet})
			viewer := auth.Principal{Role: auth.RoleViewer}
			ctx := datasource.AccessFor(auth.WithPrincipal(t.Context(), viewer), viewer)

			draft, err := r.WriteQueryDraft(ctx, DraftInput{DatasourceUID: "logs", Question: "checkout errors"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if draft.Query != tc.want || draft.Language != languageKQL {
				t.Errorf("draft = %q in %s, want %q in %s", draft.Query, draft.Language, tc.want, languageKQL)
			}
			if len(search.searches) == 0 || search.sampledAsLucene() != tc.lucene {
				t.Errorf("sampled as Lucene = %v, want %v: %q", search.sampledAsLucene(), tc.lucene, search.searches)
			}
		})
	}
}
