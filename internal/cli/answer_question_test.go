package cli

import "testing"

func TestAnswerQuestion(t *testing.T) {
	t.Parallel()
	options := `"options":[{"label":"Production","description":"Customers","recommended":true},{"label":"Staging","description":"Tests","recommended":false}]`
	question := func(state string) string {
		return request(`,"status":"running","state":"input_required","question":{"id":"` + id2 + `","run_id":"` + id1 + `","state":"` + state + `","questions":[` +
			`{"label":"Where","question":"Which environment?",` + options + `,"multiple":false},{"label":"Also","question":"Which others?",` + options + `,"multiple":true},{"label":"When","question":"Which window?",` + options + `,"multiple":false}],` +
			`"answers":[],"reply":null,"answered_by":null,"asked_at":"` + at1 + `","expires_at":"` + at1 + `","settled_at":null,"can_answer":true}`)
	}
	read := call{req: "GET runs/" + id1, reply: question("open")}
	post := "POST runs/" + id1 + "/question/answer"
	runCases(t, []cliCase{
		{
			name:  "answer-question sends labels, several labels, words and what is left to the agent",
			args:  []string{"answer-question", id1, "--answer", "Staging", "--answer", "Production, Staging", "--answer", "since 10:00, roughly", "--json"},
			calls: []call{read, {req: post, reply: request(`,"state":"queued"`), body: `{"answers":[{"choices":["Staging"]},{"choices":["Production","Staging"]},{"text":"since 10:00, roughly"}]}`}},
			out:   "{reply:1}\n",
		},
		{
			name:  "answer-question leaves the rest to the agent",
			args:  []string{"answer-question", id1, "--answer", "Staging", "--decide-for-me", "--json"},
			calls: []call{read, {req: post, reply: request(`,"state":"queued"`), body: `{"answers":[{"choices":["Staging"]},{"decide_for_me":true},{"decide_for_me":true}]}`}},
			out:   "{reply:1}\n",
		},
		{name: "answer-question needs every answer", args: []string{"answer-question", id1, "--answer", "Staging"}, calls: []call{read}, code: 2, err: "the agent asked 3 questions and you gave 1 answers; add --decide-for-me to leave the rest to the agent\n"},
		{name: "answer-question needs an answer", args: []string{"answer-question", id1}, code: 2, err: "give --answer for each question, or --decide-for-me\n"},
		{name: "answer-question refuses a bad id", args: []string{"answer-question", "x", "--decide-for-me"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "answer-question of a run that waits for nothing says so", args: []string{"answer-question", id1, "--decide-for-me"}, calls: []call{{req: "GET runs/" + id1, reply: question("answered")}}, code: 1, err: "run " + id1 + " waits for no answer\n"},
		{name: "answer-question by another user is refused", args: []string{"answer-question", id1, "--decide-for-me"}, calls: []call{read, {req: post, body: `{"answers":[{"decide_for_me":true},{"decide_for_me":true},{"decide_for_me":true}]}`, status: 403, reply: `{"error":"no","code":"forbidden"}`}}, code: 1, err: "only the user who started run " + id1 + " can answer its question\n"},
		{name: "answer-question that came too late says so", args: []string{"answer-question", id1, "--decide-for-me"}, calls: []call{read, {req: post, body: `{"answers":[{"decide_for_me":true},{"decide_for_me":true},{"decide_for_me":true}]}`, status: 409, reply: `{"error":"no","code":"question_settled"}`}}, code: 1, err: "run " + id1 + " waits for no answer\n"},
	})
}
