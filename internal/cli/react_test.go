package cli

import "testing"

func TestReact(t *testing.T) {
	t.Parallel()
	reply := `{"message_id":"` + id3 + `","reactions":[{"emoji":"👀","count":2,"mine":true,"actors":[]},{"emoji":"✅","count":1,"mine":false,"actors":[]}]}`
	runCases(t, []cliCase{
		{name: "react adds a reaction and prints the message's reactions", args: []string{"react", id3, "👀"}, calls: []call{{req: "PUT messages/" + id3 + "/reactions/%F0%9F%91%80", reply: reply}}, out: "Reacted 👀 to message " + id3 + "\n👀 2, ✅ 1\n"},
		{name: "react --remove takes a reaction away", args: []string{"react", "--remove", id3, "👀"}, calls: []call{{req: "DELETE messages/" + id3 + "/reactions/%F0%9F%91%80", reply: `{"message_id":"` + id3 + `","reactions":[]}`}}, out: "Removed 👀 from message " + id3 + "\n"},
		{name: "react -q prints only the reactions", args: []string{"-q", "react", id3, "👀"}, calls: []call{{req: "PUT messages/" + id3 + "/reactions/%F0%9F%91%80", reply: reply}}, out: "👀 2, ✅ 1\n"},
		{name: "react --json prints the body", args: []string{"--json", "react", id3, "👀"}, calls: []call{{req: "PUT messages/" + id3 + "/reactions/%F0%9F%91%80", reply: reply}}, out: "{reply:0}\n"},
		{name: "react refuses a bad id", args: []string{"react", "x", "👀"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "react needs an emoji", args: []string{"react", id3, " "}, code: 2, err: "react needs an emoji\n"},
		{name: "react needs a key", bare: true, args: []string{"--server", "{server}", "react", id3, "👀"}, code: 1, err: msgSignIn + "\n"},
		{name: "react reports a refused emoji", args: []string{"react", id3, "x"}, calls: []call{{req: "PUT messages/" + id3 + "/reactions/x", status: 422, reply: `{"error":"a reaction is one emoji","code":"invalid_emoji"}`}}, code: 1, err: "a reaction is one emoji (invalid_emoji)\n"},
		{name: "react reports an unreadable reply", args: []string{"react", id3, "👀"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
	})
}
