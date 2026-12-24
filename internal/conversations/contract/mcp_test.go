package contract

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type toolResult struct {
	isError bool
	text    string
	value   map[string]any
}

func (s *stack) mcp(token, method string, params any) map[string]any {
	s.t.Helper()
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		s.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, s.base+"/mcp", bytes.NewReader(raw))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		s.t.Fatalf("MCP %s = %d %s", method, resp.StatusCode, body)
	}
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(bytes.NewReader(body))
		sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				body = []byte(data)
			}
		}
	}
	out := map[string]any{}
	if err := json.Unmarshal(body, &out); err != nil {
		s.t.Fatalf("MCP %s body %q: %v", method, body, err)
	}
	if e, ok := out["error"]; ok {
		s.t.Fatalf("MCP %s error %v", method, e)
	}
	res, _ := out["result"].(map[string]any)
	return res
}

func (s *stack) tool(token, name string, args map[string]any) toolResult {
	s.t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res := s.mcp(token, "tools/call", map[string]any{"name": name, "arguments": args})
	out := toolResult{}
	out.isError, _ = res["isError"].(bool)
	if content, ok := res["content"].([]any); ok && len(content) > 0 {
		if c, ok := content[0].(map[string]any); ok {
			out.text, _ = c["text"].(string)
		}
	}
	if sc, ok := res["structuredContent"].(map[string]any); ok {
		out.value = sc
	} else {
		_ = json.Unmarshal([]byte(out.text), &out.value)
	}
	return out
}

func (s *stack) mustTool(token, name string, args map[string]any) map[string]any {
	s.t.Helper()
	r := s.tool(token, name, args)
	if r.isError {
		s.t.Fatalf("%s(%v) failed: %s", name, args, r.text)
	}
	return r.value
}

func (s *stack) toolNames(token string) []string {
	s.t.Helper()
	res := s.mcp(token, "tools/list", map[string]any{})
	var names []string
	for _, t := range res["tools"].([]any) {
		names = append(names, t.(map[string]any)["name"].(string))
	}
	return names
}
