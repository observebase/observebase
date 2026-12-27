package transcript

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/observebase/observebase/internal/objects"
)

func Fit(in RunInput, total int) RunInput {
	out := copied(in)
	capFixedFields(&out)
	trimDefinition(&out)
	trimSubject(&out)
	trimCause(&out)
	for _, l := range cutOrder {
		cutLayer(&out, l, budgets[l])
	}
	for _, l := range cutOrder {
		excess := Size(out) - total
		if excess <= 0 {
			break
		}
		cutLayer(&out, l, max(0, LayerSize(out, l)-excess))
	}
	return out
}

func Size(in RunInput) int {
	n := 0
	for l := range budgets {
		n += LayerSize(in, l)
	}
	return n
}

func LayerSize(in RunInput, l Layer) int {
	ls := in.Layers
	switch l {
	case LayerDefinition:
		return definitionSize(ls.Definition)
	case LayerSubject:
		if ls.Subject == nil {
			return 0
		}
		return cardSize(*ls.Subject)
	case LayerCause:
		return causeSize(ls.Cause)
	case LayerThread:
		return messagesSize(ls.Thread)
	case LayerChat:
		return chatSize(ls.Chat)
	case LayerSiblings:
		n := 0
		for _, d := range ls.Siblings {
			n += digestSize(d)
		}
		return n
	case LayerReferences:
		n := 0
		for _, c := range ls.References {
			n += cardSize(c)
		}
		return n
	case LayerNotes:
		n := 0
		for _, note := range ls.Notes {
			n += noteSize(note)
		}
		return n
	case LayerChanges:
		n := 0
		for _, line := range ls.Changes {
			n += len(line) + lineFraming
		}
		return n
	}
	return 0
}

func copied(in RunInput) RunInput {
	out := in
	ls := &out.Layers
	if ls.Subject != nil {
		c := *ls.Subject
		c.Links = nonNil(slices.Clone(c.Links))
		ls.Subject = &c
	}
	ls.Cause.Refs = nonNil(slices.Clone(ls.Cause.Refs))
	if ls.Cause.Wake != nil {
		w := *ls.Cause.Wake
		ls.Cause.Wake = &w
	}
	ls.Thread = nonNil(slices.Clone(ls.Thread))
	if ls.Chat.Root != nil {
		r := *ls.Chat.Root
		ls.Chat.Root = &r
	}
	ls.Chat.Digests = nonNil(slices.Clone(ls.Chat.Digests))
	ls.Chat.Messages = nonNil(slices.Clone(ls.Chat.Messages))
	ls.Siblings = nonNil(slices.Clone(ls.Siblings))
	ls.References = nonNil(slices.Clone(ls.References))
	for i := range ls.References {
		ls.References[i].Links = nonNil(slices.Clone(ls.References[i].Links))
	}
	ls.Notes = nonNil(slices.Clone(ls.Notes))
	ls.Changes = nonNil(slices.Clone(ls.Changes))
	return out
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func trimFields(budget, fixed int, fields ...*string) int {
	trimmed := 0
	for _, f := range fields {
		own := 0
		for _, g := range fields {
			own += len(*g)
		}
		over := fixed + own - budget
		if over <= 0 {
			break
		}
		cut := objects.Cut(*f, max(0, len(*f)-over))
		if cut != *f {
			trimmed++
		}
		*f = cut
	}
	return trimmed
}

func capped(most int, s *string) int {
	cut := objects.Cut(*s, most)
	if cut == *s {
		return 0
	}
	*s = cut
	return 1
}

func capFixedFields(in *RunInput) {
	in.LeftOut.Definition += capped(maxName, &in.Layers.Definition.Name)
	c := &in.Layers.Cause
	if w := c.Wake; w != nil {
		in.LeftOut.Cause += capped(maxWakeTrigger, &w.Trigger) + capped(maxWakeRule, &w.Rule) + capped(maxWakeValue, &w.Value)
	}
	if anchorSize(c.Pointer.Anchor) > maxAnchor {
		c.Pointer.Anchor = nil
		in.LeftOut.Cause++
	}
}

func trimDefinition(in *RunInput) {
	d := &in.Layers.Definition
	fixed := definitionSize(*d) - len(d.Instructions) - len(d.Scope)
	in.LeftOut.Definition += trimFields(budgets[LayerDefinition], fixed, &d.Instructions, &d.Scope)
}

func trimSubject(in *RunInput) {
	c := in.Layers.Subject
	if c == nil {
		return
	}
	budget := budgets[LayerSubject]
	reserve := min(len(c.Title)+len(c.Text), budget/2)
	fixed := cardSize(*c) - len(c.Title) - len(c.Text) - refsSize(c.Links)
	for refsSize(c.Links) > budget-reserve-fixed && len(c.Links) > 0 {
		c.Links = c.Links[:len(c.Links)-1]
		in.LeftOut.Subject++
	}
	in.LeftOut.Subject += trimFields(budget, fixed+refsSize(c.Links), &c.Text, &c.Title)
}

func trimCause(in *RunInput) {
	c := &in.Layers.Cause
	budget := budgets[LayerCause]
	reserve := min(len(c.Message.Body), budget/2)
	fixed := causeSize(*c) - len(c.Message.Body) - len(c.ContinueNote) - refsSize(c.Refs)
	for refsSize(c.Refs) > budget-reserve-fixed && len(c.Refs) > 0 {
		c.Refs = c.Refs[:len(c.Refs)-1]
		in.LeftOut.Cause++
	}
	in.LeftOut.Cause += trimFields(budget, fixed+refsSize(c.Refs), &c.ContinueNote, &c.Message.Body)
}

func cutLayer(in *RunInput, l Layer, budget int) {
	ls := &in.Layers
	switch l {
	case LayerThread:
		ls.Thread, in.LeftOut.Thread = cutThread(ls.Thread, budget, in.LeftOut.Thread)
	case LayerChat:
		in.LeftOut.Chat += cutChat(&ls.Chat, budget)
	case LayerSiblings:
		for LayerSize(*in, l) > budget && len(ls.Siblings) > 0 {
			ls.Siblings = ls.Siblings[:len(ls.Siblings)-1]
			in.LeftOut.Siblings++
		}
	case LayerReferences:
		for LayerSize(*in, l) > budget && len(ls.References) > 0 {
			ls.References = ls.References[:len(ls.References)-1]
			in.LeftOut.References++
		}
	case LayerNotes:
		kept := cutNotes(ls.Notes, budget)
		in.LeftOut.Notes += len(ls.Notes) - len(kept)
		ls.Notes = kept
	case LayerChanges:
		for LayerSize(*in, l) > budget && len(ls.Changes) > 0 {
			ls.Changes = ls.Changes[:len(ls.Changes)-1]
			in.LeftOut.Changes++
		}
	}
}

func cutNotes(newestFirst []Note, budget int) []Note {
	kept := []Note{}
	for _, note := range newestFirst {
		size := noteSize(note)
		if size > budget {
			continue
		}
		budget -= size
		kept = append(kept, note)
	}
	return kept
}

func cutThread(messages []Message, budget, leftOut int) ([]Message, int) {
	for i := range messages {
		if messagesSize(messages) <= budget {
			break
		}
		if m := &messages[i]; !m.Digested && m.Digest != "" {
			m.Body, m.Digested, m.Reactions = m.Digest, true, ""
		}
	}
	for messagesSize(messages) > budget && len(messages) > 0 {
		messages = messages[1:]
		leftOut++
	}
	return messages, leftOut
}

func cutChat(c *Chat, budget int) int {
	dropped := 0
	for chatSize(*c) > budget {
		switch {
		case len(c.Messages) > 0:
			c.Messages = c.Messages[1:]
		case len(c.Digests) > 0:
			c.Digests = c.Digests[1:]
		case c.Root != nil:
			c.Root = nil
		default:
			return dropped
		}
		dropped++
	}
	return dropped
}

func messagesSize(ms []Message) int {
	n := 0
	for _, m := range ms {
		n += messageSize(m)
	}
	return n
}

func messageSize(m Message) int {
	n := len(m.ID) + len(m.Author) + len(m.Body) + len(m.Reactions) + messageFraming
	if m.Reactions != "" {
		n += reactionsFraming
	}
	if m.Digested {
		n += digestedFraming
	}
	return n
}

func noteSize(n Note) int {
	return len(n.ID) + len(n.ObservationID) + len(n.Kind) + len(n.Title) + len(n.Text) + noteFraming
}

func digestSize(d Digest) int {
	return len(d.ThreadID) + len(d.Text) + len(d.State) + len(d.ResultKind) + len(d.Title) + len(d.LeadingCause) + len(d.FirstLine) + len(d.RunID) + len(d.Step) + digestFraming
}

func chatSize(c Chat) int {
	n := messagesSize(c.Messages)
	if c.Root != nil {
		n += messageSize(*c.Root)
	}
	for _, d := range c.Digests {
		n += digestSize(d)
	}
	return n
}

func refsSize(refs []Ref) int {
	n := 0
	for _, r := range refs {
		n += len(r.Kind) + len(r.ID) + len(r.ParentID) + len(r.Name) + len(r.From) + len(r.To) + len(r.Language) + len(r.Query) + refFraming
	}
	return n
}

func cardSize(c Card) int {
	return len(c.Kind) + len(c.ID) + len(c.Parent) + len(c.Title) + len(c.Text) + refsSize(c.Links) + cardFraming
}

func definitionSize(d Definition) int {
	return len(d.Kind) + len(d.Name) + len(d.Instructions) + len(d.Scope) + definitionFraming
}

func causeSize(c Cause) int {
	n := len(c.Message.Body) + len(c.ContinueNote) + refsSize(c.Refs) + anchorSize(c.Pointer.Anchor)
	if c.Wake != nil {
		n += len(c.Wake.Trigger) + len(c.Wake.Rule) + len(c.Wake.Value) + wakeFraming
	}
	return n
}

func anchorSize(raw json.RawMessage) int {
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return len(raw)
	}
	return compact.Len()
}
