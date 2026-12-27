package transcript

import (
	"fmt"
	"slices"
	"strings"
)

const (
	threadLead      = "The request was asked in this thread (earlier messages, oldest first):"
	threadAfterLead = "Posted in this thread after the request (oldest first):"
)

func ThreadContext(in RunInput) string {
	var parts []string
	if chat := chatContext(in.Layers.Chat, in.LeftOut.Chat); chat != "" {
		parts = append(parts, chat)
	}
	if thread := threadContext(in.Layers.Thread, in.Layers.Cause.Message, in.LeftOut.Thread); thread != "" {
		parts = append(parts, thread)
	}
	return strings.Join(parts, "\n\n")
}

func threadContext(thread []Message, cause Message, leftOut int) string {
	messages := slices.DeleteFunc(slices.Clone(thread), func(m Message) bool { return m.ID == cause.ID })
	earlier, later := messages, []Message(nil)
	if at := slices.IndexFunc(messages, func(m Message) bool { return m.CreatedAt.After(cause.CreatedAt) }); at >= 0 && !cause.CreatedAt.IsZero() {
		earlier, later = messages[:at], messages[at:]
	}
	var parts []string
	if len(earlier) > 0 || leftOut > 0 {
		more := ""
		if leftOut > 0 {
			more = fmt.Sprintf("\n\n... %d earlier messages left out", leftOut)
		}
		parts = append(parts, messageLines(threadLead, earlier)+more)
	}
	if len(later) > 0 {
		parts = append(parts, messageLines(threadAfterLead, later))
	}
	return strings.Join(parts, "\n\n")
}

func chatContext(c Chat, leftOut int) string {
	var parts []string
	if c.Root != nil {
		parts = append(parts, "The thread is on this message in the chat:\n"+messageLine(*c.Root))
	}
	if len(c.Digests) > 0 {
		lines := make([]string, len(c.Digests))
		for i, d := range c.Digests {
			lines[i] = digestLine(d)
		}
		parts = append(parts, "Other threads in this chat:\n"+strings.Join(lines, "\n"))
	}
	if len(c.Messages) > 0 {
		parts = append(parts, messageLines("Earlier in this chat (oldest first):", c.Messages))
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.Join(parts, "\n\n")
	if leftOut > 0 {
		text += fmt.Sprintf("\n- ... and %d more entries left out", leftOut)
	}
	return text
}

func messageLines(lead string, messages []Message) string {
	lines := make([]string, 0, len(messages)+1)
	lines = append(lines, lead)
	for _, m := range messages {
		lines = append(lines, messageLine(m))
	}
	return strings.Join(lines, "\n\n")
}

func messageLine(m Message) string {
	shortened := ""
	if m.Digested {
		shortened = " (shortened)"
	}
	line := fmt.Sprintf("[%s] %s%s: %s", m.ID, m.Author, shortened, m.Body)
	if m.Reactions != "" {
		line += "\n(reactions: " + m.Reactions + ")"
	}
	return line
}

func digestLine(d Digest) string {
	var status []string
	for _, s := range []string{d.State, d.ResultKind} {
		if s != "" {
			status = append(status, s)
		}
	}
	line := "- " + d.Text
	if len(status) > 0 {
		line += " [" + strings.Join(status, ", ") + "]"
	}
	if d.Title != "" {
		line += " - " + d.Title
	}
	if d.LeadingCause != "" {
		line += " - leading cause: " + d.LeadingCause
	}
	if d.FirstLine != "" {
		line += " - result: " + d.FirstLine
	}
	if d.Step != "" {
		line += " - latest step: " + d.Step
	}
	line += " (thread " + d.ThreadID
	if d.RunID != "" {
		line += ", run " + d.RunID
	}
	return line + ")"
}

func ThreadContextOf(in *RunInput) *string {
	if in == nil {
		return nil
	}
	text := ThreadContext(*in)
	if text == "" {
		return nil
	}
	return &text
}
