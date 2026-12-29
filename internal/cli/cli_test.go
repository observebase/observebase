package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"text/tabwriter"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/api/apitest"
)

const (
	testKey = "obk_test-secret-key"
	id1     = "11111111-1111-4111-8111-111111111111"
	id2     = "22222222-2222-4222-8222-222222222222"
	id3     = "33333333-3333-4333-8333-333333333333"
	id4     = "44444444-4444-4444-8444-444444444444"
	at1     = "2026-01-02T03:04:05Z"
)

type call struct {
	req       string
	body      string
	status    int
	reply     string
	draft     string
	header    map[string]string
	sent      map[string]string
	loose     bool
	asUser    bool
	unordered bool
	maybe     bool
	hangup    bool
	cut       bool
	interrupt bool
}

type cliCase struct {
	name     string
	args     []string
	stdin    string
	calls    []call
	code     int
	out      string
	err      string
	bare     bool
	files    map[string]string
	env      map[string]string
	want     map[string]string
	terminal bool
	columns  uint16
}

var contractRouter = sync.OnceValues(func() (routers.Router, error) {
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))
	doc, err := apitest.Document(context.Background())
	if err != nil {
		return nil, err
	}
	return legacy.NewRouter(doc)
})

type fakeServer struct {
	t       *testing.T
	srv     *httptest.Server
	dir     string
	mu      sync.Mutex
	calls   []call
	served  int
	replies []string
}

func newFake(t *testing.T, dir string, calls []call) *fakeServer {
	t.Helper()
	f := &fakeServer{t: t, dir: dir, calls: withDraftReads(calls)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

const draftID = "0198b3f0-0000-7000-8000-0000000000d1"

func withDraftReads(calls []call) []call {
	var all []call
	for _, c := range calls {
		if c.draft == "" {
			all = append(all, c)
			continue
		}
		result := "query"
		if strings.HasPrefix(c.req, "POST custom-agents/") {
			result = "agent"
		}
		read := call{req: "GET drafts/" + draftID, asUser: c.asUser, reply: `{"id":"` + draftID + `","kind":"` + result + `","state":"succeeded","` + result + `":` + c.draft + `}`}
		c.status, c.reply, c.draft = http.StatusAccepted, `{"id":"`+draftID+`","kind":"`+result+`","state":"queued"}`, ""
		all = append(all, c, read)
	}
	return all
}

func (f *fakeServer) expand(s string) string {
	return strings.NewReplacer("{server}", f.srv.URL, "{host}", f.srv.Listener.Addr().String(), "{dir}", f.dir).Replace(s)
}

func (f *fakeServer) interrupt(w http.ResponseWriter, r *http.Request, status int, reply []byte) {
	if len(reply) > 0 {
		w.WriteHeader(status)
		_, _ = bytes.NewReader(reply).WriteTo(w)
		_ = http.NewResponseController(w).Flush()
	}
	self, err := os.FindProcess(os.Getpid())
	if err == nil {
		err = self.Signal(os.Interrupt)
	}
	if err != nil {
		f.t.Errorf("interrupt: %v", err)
		return
	}
	<-r.Context().Done()
}

func (f *fakeServer) target(c call) string {
	method, target, _ := strings.Cut(f.expand(c.req), " ")
	if !strings.HasPrefix(target, "/") {
		target = "/api/v1/" + target
	}
	return method + " " + target
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	got := r.Method + " " + r.URL.RequestURI()
	if strings.HasPrefix(got, "GET /api/v1/runs/") && strings.HasSuffix(got, "/events") {
		http.Error(w, `{"error":"page not found","code":"not_found"}`, http.StatusNotFound)
		return
	}
	f.mu.Lock()
	index := f.served
	f.served++
	for i := index; i < len(f.calls) && f.calls[index].unordered && f.calls[i].unordered; i++ {
		if f.target(f.calls[i]) == got {
			f.calls[index], f.calls[i] = f.calls[i], f.calls[index]
			break
		}
	}
	f.mu.Unlock()
	if index >= len(f.calls) {
		f.t.Errorf("unexpected request %d: %s %s", index, got, body)
		http.Error(w, `{"error":"unexpected","code":"unexpected"}`, http.StatusTeapot)
		return
	}
	c := f.calls[index]
	if want := f.target(c); c.req != "*" && got != want {
		f.t.Errorf("request %d: got %s, want %s", index, got, want)
	}
	credential := testKey
	if c.asUser {
		credential = userTestToken
	}
	if r.Header.Get("Authorization") != "Bearer "+credential && strings.Contains(r.URL.Path, "/api/v1/") {
		f.t.Errorf("request %d: Authorization %q", index, r.Header.Get("Authorization"))
	}
	if !strings.HasPrefix(r.Header.Get("User-Agent"), "observebase/") {
		f.t.Errorf("request %d: User-Agent %q", index, r.Header.Get("User-Agent"))
	}
	if c.req != "*" {
		f.checkBody(index, c, body)
	}
	for k, v := range c.sent {
		if got := r.Header.Get(k); got != v {
			f.t.Errorf("request %d header %s: got %q, want %q", index, k, got, v)
		}
	}
	if c.hangup || c.cut {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			f.t.Errorf("request %d: hijack: %v", index, err)
			return
		}
		if c.cut {
			reply := f.expand(c.reply)
			_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d Cut\r\nContent-Length: %d\r\n\r\n%s", cmp.Or(c.status, http.StatusOK), len(reply)+1, reply)
		}
		_ = conn.Close()
		return
	}
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	reply := []byte(f.expand(c.reply))
	contentType := "application/json"
	if bytes.HasPrefix(reply, []byte("event:")) || bytes.HasPrefix(reply, []byte("id:")) || bytes.HasPrefix(reply, []byte(":")) || bytes.HasPrefix(reply, []byte("data:")) || bytes.HasPrefix(reply, []byte("retry:")) {
		contentType = "text/event-stream"
	}
	w.Header().Set("Content-Type", contentType)
	for k, v := range c.header {
		w.Header().Set(k, f.expand(v))
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/") && !c.loose {
		reply = f.checkContract(index, r, body, status, w.Header(), reply)
	}
	f.mu.Lock()
	f.replies = append(f.replies, string(reply))
	f.mu.Unlock()
	if c.interrupt {
		f.interrupt(w, r, status, reply)
		return
	}
	w.WriteHeader(status)
	_, _ = bytes.NewReader(reply).WriteTo(w)
}

func (f *fakeServer) checkBody(index int, c call, body []byte) {
	want := f.expand(c.body)
	switch {
	case want == "" && len(body) == 0:
	case want == "" || len(body) == 0:
		f.t.Errorf("request %d body: got %s, want %s", index, body, want)
	default:
		var g, w any
		if err := json.Unmarshal(body, &g); err != nil {
			f.t.Errorf("request %d body is not JSON: %s", index, body)
			return
		}
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			f.t.Fatalf("request %d: the wanted body is not JSON: %v", index, err)
		}
		if !reflect.DeepEqual(g, w) {
			f.t.Errorf("request %d body:\n got %s\nwant %s", index, body, want)
		}
	}
}

func (f *fakeServer) checkContract(index int, r *http.Request, body []byte, status int, header http.Header, reply []byte) []byte {
	router, err := contractRouter()
	if err != nil {
		f.t.Fatal(err)
	}
	clone := r.Clone(r.Context())
	clone.Body = io.NopCloser(bytes.NewReader(body))
	route, params, err := api.FindRoute(router, clone)
	if err != nil {
		f.t.Errorf("request %d %s %s: no documented operation", index, r.Method, r.URL.Path)
		return reply
	}
	options := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true, SkipSettingDefaults: true}
	input := &openapi3filter.RequestValidationInput{Request: clone, PathParams: params, Route: route, Options: options}
	if err := openapi3filter.ValidateRequest(r.Context(), input); err != nil {
		f.t.Errorf("request %d %s %s breaks the document: %v", index, r.Method, r.URL.Path, err)
	}
	documented := map[string]bool{}
	for _, list := range []openapi3.Parameters{route.PathItem.Parameters, route.Operation.Parameters} {
		for _, p := range list {
			if p.Value.In == "query" {
				documented[p.Value.Name] = true
			}
		}
	}
	for name := range r.URL.Query() {
		if !documented[name] && !strings.HasPrefix(name, "var-") {
			f.t.Errorf("request %d %s %s: undocumented query parameter %q", index, r.Method, r.URL.Path, name)
		}
	}
	if header.Get("Content-Type") == "text/event-stream" {
		return reply
	}
	if response := route.Operation.Responses.Status(status); response != nil && response.Value != nil {
		for name, ref := range response.Value.Headers {
			if ref.Value.Required && header.Get(name) == "" {
				header.Set(name, fmt.Sprint(example(ref.Value.Schema.Value)))
			}
		}
	}
	if response := route.Operation.Responses.Status(status); response != nil && response.Value != nil && len(reply) > 0 {
		if media := response.Value.Content.Get("application/json"); media != nil && media.Schema != nil {
			var value any
			if err := json.Unmarshal(reply, &value); err != nil {
				f.t.Fatalf("reply %d is not JSON: %v", index, err)
			}
			reply, _ = json.Marshal(complete(media.Schema.Value, value))
		}
	}
	responseInput := &openapi3filter.ResponseValidationInput{RequestValidationInput: input, Status: status, Header: header, Options: options}
	responseInput.SetBodyBytes(reply)
	if err := openapi3filter.ValidateResponse(r.Context(), responseInput); err != nil {
		var schemaErr *openapi3.SchemaError
		if errors.As(err, &schemaErr) {
			message := "/" + strings.Join(schemaErr.JSONPointer(), "/") + ": " + schemaErr.Reason
			for inner := schemaErr; errors.As(inner.Origin, &inner); {
				message += "; " + strings.Join(inner.JSONPointer(), "/") + ": " + inner.Reason
			}
			err = errors.New(message)
		}
		f.t.Errorf("reply %d to %s %s breaks the document: %v\n%s", index, r.Method, r.URL.Path, err, reply)
	}
	return reply
}

func complete(schema *openapi3.Schema, value any) any {
	if schema == nil {
		return value
	}
	if variants := slices.Concat(schema.OneOf, schema.AnyOf); len(variants) > 0 {
		return complete(pickVariant(variants, value), value)
	}
	if _, isObject := value.(map[string]any); len(schema.AllOf) > 0 && !isObject {
		return value
	}
	if len(schema.AllOf) > 0 {
		merged := map[string]any{}
		for _, part := range schema.AllOf {
			if done, ok := complete(part.Value, value).(map[string]any); ok {
				maps.Copy(merged, done)
			}
		}
		return merged
	}
	switch v := value.(type) {
	case map[string]any:
		if !schema.Type.Is(openapi3.TypeObject) && len(schema.Properties) == 0 {
			return v
		}
		done := map[string]any{}
		for _, name := range schema.Required {
			if prop := schema.Properties[name]; prop != nil {
				done[name] = example(prop.Value)
			}
		}
		for name, item := range v {
			if prop := schema.Properties[name]; prop != nil {
				done[name] = complete(prop.Value, item)
			} else if extra := schema.AdditionalProperties.Schema; extra != nil {
				done[name] = complete(extra.Value, item)
			} else {
				done[name] = item
			}
		}
		return done
	case []any:
		if schema.Items == nil {
			return v
		}
		done := make([]any, len(v))
		for i, item := range v {
			done[i] = complete(schema.Items.Value, item)
		}
		return done
	}
	return value
}

func pickVariant(variants openapi3.SchemaRefs, value any) *openapi3.Schema {
	object, isObject := value.(map[string]any)
	for _, variant := range variants {
		s := variant.Value
		if len(s.AllOf) > 0 || len(s.OneOf) > 0 {
			return s
		}
		switch {
		case isObject && (s.Type.Is(openapi3.TypeObject) || len(s.Properties) > 0):
			fits := true
			for name, item := range object {
				prop := s.Properties[name]
				if prop == nil && s.AdditionalProperties.Schema == nil {
					fits = false
				}
				if prop != nil && len(prop.Value.Enum) > 0 && !slices.Contains(prop.Value.Enum, item) {
					fits = false
				}
			}
			if fits {
				return s
			}
		case !isObject && value != nil && s.VisitJSON(value) == nil:
			return s
		}
	}
	return variants[0].Value
}

func example(schema *openapi3.Schema) any {
	switch {
	case schema.Nullable:
		return nil
	case len(schema.OneOf) > 0:
		return example(schema.OneOf[0].Value)
	case len(schema.AnyOf) > 0:
		return example(schema.AnyOf[0].Value)
	case len(schema.AllOf) > 0 && (schema.AllOf[0].Value.Type.Is(openapi3.TypeObject) || len(schema.AllOf[0].Value.Properties) > 0):
		return complete(schema, map[string]any{})
	case len(schema.AllOf) > 0:
		return example(schema.AllOf[0].Value)
	case len(schema.Enum) > 0:
		return schema.Enum[0]
	case schema.Type.Is(openapi3.TypeObject) || len(schema.Properties) > 0:
		return complete(schema, map[string]any{})
	case schema.Type.Is(openapi3.TypeArray):
		items := make([]any, schema.MinItems)
		for i := range items {
			items[i] = example(schema.Items.Value)
		}
		return items
	case schema.Type.Is(openapi3.TypeBoolean):
		return false
	case schema.Type.Is(openapi3.TypeInteger), schema.Type.Is(openapi3.TypeNumber):
		if schema.Min != nil {
			return *schema.Min
		}
		return 0
	case schema.Format == "uuid":
		return id4
	case schema.Format == "date-time":
		return at1
	case schema.Format == "uri":
		return "https://example.com"
	}
	var b strings.Builder
	for range schema.MinLength {
		b.WriteByte('x')
	}
	return b.String()
}

func runCLI(t *testing.T, c cliCase) {
	t.Helper()
	dir := t.TempDir()
	f := newFake(t, dir, c.calls)
	for name, content := range c.files {
		writeFile(t, filepath.Join(dir, name), f.expand(content))
	}
	for name, value := range c.env {
		t.Setenv(name, f.expand(value))
	}
	args := make([]string, 0, len(c.args)+4)
	if !c.bare {
		args = append(args, "--server", f.srv.URL, "--token", testKey)
	}
	for _, arg := range c.args {
		args = append(args, f.expand(arg))
	}
	var stdout, stderr bytes.Buffer
	out, screen := io.Writer(&stdout), stdout.String
	if c.terminal {
		out, screen = terminalOutput(t, c.columns)
	}
	code := Main(args, IO{In: strings.NewReader(f.expand(c.stdin)), Out: out, Err: &stderr}, "test")
	shown := screen()
	if code != c.code {
		t.Errorf("exit code %d, want %d\nstdout:\n%s\nstderr:\n%s", code, c.code, shown, stderr.String())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	pairs := []string{}
	for i, reply := range f.replies {
		pairs = append(pairs, "{reply:"+strconv.Itoa(i)+"}", reply)
	}
	replies := strings.NewReplacer(pairs...)
	if want := replies.Replace(f.expand(c.out)); shown != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", shown, want)
	}
	if want := replies.Replace(f.expand(c.err)); stderr.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", stderr.String(), want)
	}
	if strings.Contains(shown+stderr.String(), testKey) {
		t.Errorf("the token was printed")
	}
	for name, want := range c.want {
		got, err := fs.ReadFile(os.DirFS(dir), name)
		if err != nil {
			t.Errorf("read %s: %v", name, err)
		}
		if string(got) != replies.Replace(f.expand(want)) {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, f.expand(want))
		}
	}
	if f.served < len(f.calls) && !f.calls[f.served].maybe {
		t.Errorf("served %d of %d requests; next wanted %s", f.served, len(f.calls), f.calls[f.served].req)
	}
}

func runCases(t *testing.T, cases []cliCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.env == nil {
				t.Parallel()
			}
			runCLI(t, c)
		})
	}
}

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "observebase-home")
	if err != nil {
		panic(err)
	}
	for name, value := range map[string]string{"HOME": home, "XDG_CONFIG_HOME": "", "OBSERVEBASE_SERVER": "", "OBSERVEBASE_WORKSPACE": "", "OBSERVEBASE_TOKEN": "", "NO_COLOR": "1"} {
		_ = os.Setenv(name, value)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil { //nolint:gosec // the fake opener must be executable
		t.Fatal(err)
	}
}

func tab(lines ...string) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, line := range lines {
		_, _ = io.WriteString(w, line+"\n")
	}
	_ = w.Flush()
	return b.String()
}
