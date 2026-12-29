package tools

import "testing"

func TestACustomAgentsAnswerIsNotNamedAfterThePrivateQuestion(t *testing.T) {
	t.Parallel()
	answer := "The error rate was 4.67%.\n\nMore."
	for _, tc := range []struct {
		name, agent, want string
	}{
		{"a custom agent", "a1", "The error rate was 4.67%."},
		{"Observer", "", "what was the error rate?"},
	} {
		run := Run{CustomAgent: tc.agent, Prompt: "what was the error rate?"}
		if got := run.titleSource(answer); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
