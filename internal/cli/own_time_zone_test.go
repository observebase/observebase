package cli

import (
	"bytes"
	"cmp"
	"testing"
)

func TestARunStartedWithAUsersOwnSignInUsesTheTimeZoneTheyChose(t *testing.T) {
	const zone = "Asia/Kolkata"
	me := func(preferences string) call {
		return call{req: "GET me", loose: true, reply: `{"kind":"user","id":"` + id4 + `","name":"Ada","role":"editor"` + preferences + `}`}
	}
	chosen := me(`,"preferences":{"time_zone":"` + zone + `","model":null}`)
	chat := func(scope string) call {
		return call{req: "GET chats/" + id1, loose: true, reply: `{"chat":{"id":"` + id1 + `","scope":` + scope + `},"turns":[]}`}
	}
	run := func(body string) call {
		return call{req: "POST runs", body: body, status: 202, loose: true, reply: `{"request":{"id":"` + id1 + `"}}`}
	}
	posted := func(path, body string) call {
		return call{req: "POST " + path, body: body, status: 201, loose: true, reply: `{"chat_id":"` + id1 + `","message_id":"` + id2 + `","thread":{"id":"` + id2 + `"},"message":{"id":"` + id3 + `"}}`}
	}
	failed := call{req: "GET me", status: 500, reply: `{"error":"internal error","code":"internal"}`}
	missing := call{req: "GET chats/" + id1, status: 404, reply: notFound}
	for _, c := range []struct {
		name, token string
		args        []string
		calls       []call
		code        int
	}{
		{name: "a prompt", args: []string{"--no-wait", "why slow"}, calls: []call{chosen, run(`{"prompt":"why slow","time_zone":"` + zone + `"}`)}},
		{name: "no zone chosen", args: []string{"--no-wait", "why slow"}, calls: []call{me(`,"preferences":{"time_zone":null,"model":null}`), run(`{"prompt":"why slow"}`)}},
		{name: "a server that could not read it", args: []string{"--no-wait", "why slow"}, calls: []call{me(""), run(`{"prompt":"why slow"}`)}},
		{name: "a service-account key", token: testKey, args: []string{"--no-wait", "why slow"}, calls: []call{run(`{"prompt":"why slow"}`)}},
		{name: "a chat whose scope names a zone", args: []string{"--no-wait", "--chat", id1, "why slow"}, calls: []call{chosen, chat(`{"time_zone":"UTC"}`), run(`{"prompt":"why slow","chat_id":"` + id1 + `"}`)}},
		{name: "a chat without a scope", args: []string{"--no-wait", "--chat", id1, "why slow"}, calls: []call{chosen, chat("null"), run(`{"prompt":"why slow","chat_id":"` + id1 + `","time_zone":"` + zone + `"}`)}},
		{name: "a chat post", args: []string{"chats", "post", id1, "hi"}, calls: []call{chosen, chat(`{"time_zone":null}`), posted("chats/"+id1+"/messages", `{"body":"hi","time_zone":"`+zone+`"}`)}},
		{name: "a draft of an agent", args: []string{"agents", "draft", "every night"}, calls: []call{chosen, {req: "POST custom-agents/draft", body: `{"request":"every night","time_zone":"` + zone + `"}`, loose: true, draft: `{"draft":null,"existing":[]}`}}},
		{name: "a chat that is gone", args: []string{"chats", "post", id1, "hi"}, calls: []call{chosen, missing}, code: 1},
		{name: "a reply that asks an agent", args: []string{"threads", "reply", "--to", "agent", id1, "hi"}, calls: []call{chosen, posted("threads/"+id1+"/messages", `{"body":"hi","to":"agent","time_zone":"`+zone+`"}`)}},
		{name: "a reply for everyone", args: []string{"threads", "reply", id1, "hi"}, calls: []call{posted("threads/"+id1+"/messages", `{"body":"hi","to":"everyone"}`)}},
		{name: "a failed read of the choice", args: []string{"--no-wait", "why slow"}, calls: []call{failed}, code: 1},
		{name: "a thread that asks an agent", args: []string{"threads", "open", "--to", "agent", "--on", "dashboard:" + id1, "hi"}, calls: []call{chosen, posted("threads", `{"target":"dashboard:`+id1+`","body":"hi","to":"agent","time_zone":"`+zone+`"}`)}},
		{name: "a failed read before a thread", args: []string{"threads", "open", "--to", "agent", "--on", "dashboard:" + id1, "hi"}, calls: []call{failed}, code: 1},
		{name: "a failed read before a post", args: []string{"chats", "post", id1, "hi"}, calls: []call{failed}, code: 1},
		{name: "a failed read before a draft", args: []string{"agents", "draft", "every night"}, calls: []call{failed}, code: 1},
		{name: "a failed read before a reply", args: []string{"threads", "reply", "--to", "agent", id1, "hi"}, calls: []call{failed}, code: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			token := cmp.Or(c.token, userTestToken)
			calls := c.calls
			if isUserToken(token) {
				calls = append([]call{{req: "GET instance", loose: true, reply: `{"workspace_mode":"single"}`}}, calls...)
			}
			for i := range calls {
				calls[i].asUser = isUserToken(token)
			}
			f := newFake(t, t.TempDir(), calls)
			var shown bytes.Buffer
			if code := Main(append([]string{"--server", f.srv.URL, "--token", token}, c.args...), IO{Out: &shown, Err: &shown}, "test"); code != c.code {
				t.Errorf("exit code %d, want %d: %s", code, c.code, &shown)
			}
			if f.served != len(f.calls) {
				t.Errorf("served %d calls, want %d", f.served, len(f.calls))
			}
		})
	}
}
