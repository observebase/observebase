package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	mcplib "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/runsession"
)

func TestARefusalAlwaysCarriesACodeAndAMessageAndNeverError(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`not json`:                              `not json`,
		`null`:                                  `null`,
		`{"code":"not_found","message":"gone"}`: `{"code":"not_found","message":"gone"}`,
		`{"error":"boom"}`:                      `{"code":"tool_error","message":"boom"}`,
		`{"code":"busy"}`:                       `{"code":"busy","message":"the call was refused with code busy; the other fields say why"}`,
		`{"code":"c","error":"e","latest":3}`:   `{"code":"c","latest":3,"message":"e"}`,
		`{"code":5,"message":"  "}`:             `{"code":"tool_error","message":"the call was refused with code tool_error; the other fields say why"}`,
	} {
		if got := string(uniformRefusal([]byte(in))); got != want {
			t.Errorf("uniformRefusal(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestAClientLabelRoundTripsAndAForgedOneNamesNoClient(t *testing.T) {
	t.Parallel()
	for _, apps := range []bool{false, true} {
		label := clientLabel("Claude Code", apps)
		if got := parseLabel(label); got.client != "Claude Code" || got.apps != apps {
			t.Errorf("parseLabel(%q) = %+v", label, got)
		}
	}
	nonce := strings.Repeat("ab", nonceBytes)
	name := base64.RawURLEncoding.EncodeToString([]byte("x"))
	for _, forged := range []string{
		"",
		"so1." + nonce,
		"so2." + nonce + "." + name,
		"so1." + strings.ToUpper(nonce) + "." + name,
		"so1." + nonce[2:] + "." + name,
		"so1." + nonce + "." + name + ".app",
		"so1." + nonce + "." + name + ".ui.x",
		"so1." + nonce + ".!!",
		"so1." + nonce + "." + strings.Repeat("A", maxLabelBytes),
	} {
		if got := parseLabel(forged); got != (parsedLabel{}) {
			t.Errorf("parseLabel(%.40q) = %+v", forged, got)
		}
	}
}

func TestOnlyTheSchemeAndHostOfThePublicURLAreAnAllowedOrigin(t *testing.T) {
	t.Parallel()
	public := &handler{origin: &url.URL{Scheme: "https", Host: "observebase.example"}}
	plain := &handler{origin: &url.URL{Scheme: "http", Host: "localhost:80"}}
	odd := &handler{origin: &url.URL{Scheme: "ws", Host: "observebase.example"}}
	for _, tc := range []struct {
		h      *handler
		origin string
		want   bool
	}{
		{public, "", true},
		{public, "https://observebase.example", true},
		{public, "HTTPS://OBSERVEBASE.EXAMPLE:443", true},
		{public, "http://observebase.example", false},
		{public, "https://observebase.example:8443", false},
		{public, "https://observebase.example/", false},
		{public, "https://observebase.example?x=1", false},
		{public, "https://u@observebase.example", false},
		{public, "://bad", false},
		{plain, "http://localhost", true},
		{odd, "ws://observebase.example", true},
		{&handler{}, "https://observebase.example", false},
		{&handler{}, "", true},
	} {
		if got := tc.h.originAllowed(tc.origin); got != tc.want {
			t.Errorf("%v allows %q = %v", tc.h.origin, tc.origin, got)
		}
	}
}

func TestOnlyALoopbackPeerWithoutForwardingHeadersIsLoopback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		addr, forwarded string
		want            bool
	}{
		{"127.0.0.1:1", "", true},
		{"[::1]:1", "", true},
		{"[::ffff:127.0.0.1]:1", "", true},
		{"127.0.0.1:1", "Forwarded", false},
		{"127.0.0.1:1", "X-Real-Ip", false},
		{"192.0.2.1:1", "", false},
		{"pipe", "", false},
	} {
		r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		r.RemoteAddr = tc.addr
		if tc.forwarded != "" {
			r.Header.Set(tc.forwarded, "x")
		}
		if got := isLoopbackPeer(r); got != tc.want {
			t.Errorf("%s with %q = %v", tc.addr, tc.forwarded, got)
		}
	}
}

func TestBodyReadersFindOnlyWhatTheirMessageSays(t *testing.T) {
	t.Parallel()
	initialize := func(caps string) string {
		return `{"method":"initialize","params":{"clientInfo":{"name":" Claude\u0000Code "},"capabilities":` + caps + `}}`
	}
	draws := `{"extensions":{"` + appsExtension + `":{"mimeTypes":["` + panelMIME + `"]}}}`
	for _, tc := range []struct {
		body              string
		client            string
		onInit, perCall   bool
		claimPoll, cursor bool
	}{
		{body: initialize(draws), client: "ClaudeCode", onInit: true},
		{body: initialize(`{}`), client: "ClaudeCode"},
		{body: `{"method":"tools/call","params":{"name":"x","_meta":{"` + mcplib.MetaKeyClientCapabilities + `":` + draws + `}}}`, perCall: true},
		{body: `{"method":"tools/call","params":{"name":"x","_meta":{"` + mcplib.MetaKeyClientCapabilities + `":"` + appsExtension + `"}}}`},
		{body: `{"method":"initialize","params":` + appsExtension},
		{body: `{"method":"ping","params":{"clientInfo":{"name":"initialize"}}}`},
		{body: `{"method":"tools/call","params":{"name":"claim_run"}}`, claimPoll: true},
		{body: `{"method":"tools/list","params":{"name":"claim_run"}}`},
		{body: `{"method":"tools/list","params":{"cursor":"x"}}`, cursor: true},
		{body: `{"method":"tools/call","params":{"arguments":{"cursor":"x"}}}`},
		{body: `{"method":5,"params":{"cursor":"x"}}`},
		{body: `{"method":"prompts/list","params":["cursor"]}`},
		{body: `"cursor"`},
	} {
		b := []byte(tc.body)
		got := announcedApps(b)
		if initializeClient(b) != tc.client || got.appsOnInitialize != tc.onInit || got.appsPerRequest != tc.perCall || isClaimPoll(b) != tc.claimPoll {
			t.Errorf("%s: client %q, apps %+v, claim poll %v", tc.body, initializeClient(b), got, isClaimPoll(b))
		}
		if stripped := string(withoutListCursor(b)); (stripped != tc.body) != tc.cursor || tc.cursor && strings.Contains(stripped, "cursor") {
			t.Errorf("%s: without the list cursor = %s", tc.body, stripped)
		}
	}
}

func TestCallMetaDecodesOnlyAWellFormedValue(t *testing.T) {
	t.Parallel()
	req := func(meta map[string]any) mcplib.CallToolRequest {
		r := mcplib.CallToolRequest{}
		if meta != nil {
			r.Params.Meta = mcplib.NewMetaFromMap(meta)
		}
		return r
	}
	if metaOf[runsession.Hints](req(nil), callMetaKey) != nil || metaOf[runsession.Hints](req(map[string]any{"other": 1}), callMetaKey) != nil {
		t.Error("absent meta decoded")
	}
	if metaOf[runsession.Hints](req(map[string]any{callMetaKey: map[string]any{"step": 5}}), callMetaKey) != nil {
		t.Error("a mistyped hint decoded")
	}
	if metaOf[runsession.Hints](req(map[string]any{callMetaKey: make(chan int)}), callMetaKey) != nil {
		t.Error("an unencodable hint decoded")
	}
	if got := metaOf[runsession.Hints](req(map[string]any{callMetaKey: map[string]any{"step": "s", "sweep": true}}), callMetaKey); got == nil || *got != (runsession.Hints{Step: "s", Sweep: true}) {
		t.Errorf("hint = %+v", got)
	}
	if _, ok := claimerAsCaller(context.Background()); ok {
		t.Error("a context without a claimer has a caller")
	}
	for _, tc := range []struct {
		in   any
		want string
	}{{nil, `{}`}, {json.RawMessage(`{"a":1}`), `{"a":1}`}, {map[string]int{"b": 2}, `{"b":2}`}} {
		if got, err := rawInput(tc.in); err != nil || string(got) != tc.want {
			t.Errorf("rawInput(%v) = %s, %v", tc.in, got, err)
		}
	}
	if _, err := rawInput(make(chan int)); err == nil {
		t.Error("unencodable arguments were accepted")
	}
}

func TestSlotsCapEachCallerAndTheServer(t *testing.T) {
	t.Parallel()
	s := slots{held: map[string]int{}}
	for range maxInFlight {
		if !s.acquire("a") {
			t.Fatal("a caller was refused below its cap")
		}
	}
	if s.acquire("a") || !s.acquire("b") {
		t.Error("the per-caller cap is not per caller")
	}
	s.release("a")
	if !s.acquire("a") {
		t.Error("a released slot was not reusable")
	}
	for range maxInFlight {
		s.release("a")
	}
	s.release("b")
	if len(s.held) != 0 {
		t.Errorf("held = %v", s.held)
	}
	for range maxTotalInFlight {
		if !s.acquireGlobal() {
			t.Fatal("the server refused below its cap")
		}
	}
	if s.acquireGlobal() {
		t.Error("the server took more than its cap")
	}
	s.releaseGlobal()
	if !s.acquireGlobal() {
		t.Error("a released server slot was not reusable")
	}
}

func TestTheLabelIsSetOnlyOnASuccessfulAnswer(t *testing.T) {
	t.Parallel()
	ok := httptest.NewRecorder()
	lw := &labelWriter{ResponseWriter: ok, label: "so1.x"}
	_, _ = lw.Write([]byte("{}"))
	lw.WriteHeader(http.StatusTeapot)
	lw.Flush()
	refused := httptest.NewRecorder()
	(&labelWriter{ResponseWriter: refused, label: "so1.x"}).WriteHeader(http.StatusBadRequest)
	flushed := httptest.NewRecorder()
	(&labelWriter{ResponseWriter: flushed, label: "so1.y"}).Flush()

	if ok.Code != http.StatusOK || ok.Header().Get(mcpserver.HeaderKeySessionID) != "so1.x" || !ok.Flushed {
		t.Errorf("written = %d %v", ok.Code, ok.Header())
	}
	if refused.Header().Get(mcpserver.HeaderKeySessionID) != "" || flushed.Header().Get(mcpserver.HeaderKeySessionID) != "so1.y" {
		t.Errorf("refused %v, flushed %v", refused.Header(), flushed.Header())
	}
	if lw.Unwrap() != ok {
		t.Error("Unwrap does not return the wrapped writer")
	}
}

func TestOnlyAUserCredentialSeesUserOnlyToolsInAList(t *testing.T) {
	t.Parallel()
	listed := []mcplib.Tool{{Name: "list_inbox"}, {Name: "list_folders"}}
	filter := listableUserTools(nil)
	if got := filter(context.Background(), listed); len(got) != 2 {
		t.Errorf("without a principal = %v", got)
	}
	key := auth.WithPrincipal(context.Background(), auth.Principal{Kind: auth.KindServiceAccount, Role: auth.RoleAdmin})
	if got := filter(key, listed); len(got) != 2 {
		t.Errorf("with no user-only tools = %v", got)
	}
}
