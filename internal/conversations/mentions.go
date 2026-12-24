package conversations

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
)

const (
	MaxMentions   = 20
	AgentObserver = "observer"

	observerHandle        = "@" + AgentObserver
	maxNameRunes          = 256
	mentionUser           = "user"
	mentionAgent          = "agent"
	mentionMCP            = "mcp"
	mentionServiceAccount = "service_account"
	mentionA2A            = "a2a"
	mentionCustom         = "custom"
	mentionAgentRow       = "agent_row"
)

var mentionToken = regexp.MustCompile(`@\[([^\]\n]*)\]\((user|mcp|service_account|agent):([0-9a-fA-F-]{36})\)`)

type Mention struct {
	UserID           pgtype.UUID
	Agent            string
	GrantID          pgtype.UUID
	ServiceAccountID pgtype.UUID
	A2AAgentID       pgtype.UUID
	CustomAgentID    pgtype.UUID
	AgentRowID       pgtype.UUID
	Name             string
}

func (m Mention) Kind() string {
	switch {
	case m.Agent != "":
		return mentionAgent
	case m.GrantID.Valid:
		return mentionMCP
	case m.ServiceAccountID.Valid:
		return mentionServiceAccount
	case m.A2AAgentID.Valid:
		return mentionA2A
	case m.CustomAgentID.Valid:
		return mentionCustom
	case m.AgentRowID.Valid:
		return mentionAgentRow
	}
	return mentionUser
}

func (m Mention) RefID() string {
	switch {
	case m.Agent != "":
		return m.Agent
	case m.GrantID.Valid:
		return m.GrantID.String()
	case m.ServiceAccountID.Valid:
		return m.ServiceAccountID.String()
	case m.A2AAgentID.Valid:
		return m.A2AAgentID.String()
	case m.CustomAgentID.Valid:
		return m.CustomAgentID.String()
	case m.AgentRowID.Valid:
		return m.AgentRowID.String()
	}
	return m.UserID.String()
}

func (m Mention) isAgent() bool {
	return m.Kind() != mentionUser
}

type Mentions []Mention

func (ms Mentions) Agents() []Mention {
	var agents []Mention
	for _, m := range ms {
		if m.isAgent() {
			agents = append(agents, m)
		}
	}
	return agents
}

type tokenAt struct {
	start, end int
	mention    Mention
}

func tokensOf(body string) []tokenAt {
	var tokens []tokenAt
	for _, loc := range mentionToken.FindAllStringSubmatchIndex(body, -1) {
		id, err := db.ParseUUID(body[loc[6]:loc[7]])
		if err != nil {
			continue
		}
		m := Mention{Name: body[loc[2]:loc[3]]}
		switch body[loc[4]:loc[5]] {
		case mentionMCP:
			m.GrantID = id
		case mentionServiceAccount:
			m.ServiceAccountID = id
		case mentionAgent:
			m.AgentRowID = id
		default:
			m.UserID = id
		}
		tokens = append(tokens, tokenAt{start: loc[0], end: loc[1], mention: m})
	}
	return tokens
}

func maskTokens(body string, tokens []tokenAt) string {
	masked := []byte(body)
	for _, t := range tokens {
		for i := t.start; i < t.end; i++ {
			masked[i] = ' '
		}
	}
	return string(masked)
}

func ParseMentions(body string) (Mentions, error) {
	var mentions Mentions
	seen := map[string]bool{}
	add := func(m Mention) {
		if key := m.Kind() + ":" + m.RefID(); !seen[key] {
			seen[key] = true
			mentions = append(mentions, m)
		}
	}
	tokens := tokensOf(body)
	handles := handleSpans(maskTokens(body, tokens))
	if len(tokens)+len(handles) > MaxMentions {
		return nil, &InvalidInputError{Code: CodeTooManyMentions, Message: "a comment can contain at most 20 mentions, counting a repeated one each time; remove some mentions"}
	}
	for _, t := range tokens {
		add(t.mention)
	}
	if len(handles) > 0 {
		add(Mention{Agent: AgentObserver, Name: AgentObserver})
	}
	return mentions, nil
}

func withoutMention(body string, target Mention, rows agentRows) string {
	tokens := tokensOf(body)
	var cuts [][2]int
	if target.Kind() == mentionAgent {
		cuts = handleSpans(maskTokens(body, tokens))
	}
	for _, t := range tokens {
		token := t.mention
		if resolved, ok := rows[token.AgentRowID]; ok && token.AgentRowID.Valid {
			token = resolved
		}
		if token.Kind() == target.Kind() && token.RefID() == target.RefID() {
			cuts = append(cuts, [2]int{t.start, t.end})
		}
	}
	slices.SortFunc(cuts, func(a, b [2]int) int { return cmp.Compare(a[0], b[0]) })
	var out strings.Builder
	at := 0
	for _, c := range cuts {
		out.WriteString(body[at:c[0]])
		at = c[1]
	}
	out.WriteString(body[at:])
	return strings.TrimSpace(out.String())
}

func handleSpans(text string) [][2]int {
	var spans [][2]int
	for offset := 0; ; {
		at := strings.Index(text[offset:], observerHandle)
		if at < 0 {
			return spans
		}
		start := offset + at
		end := start + len(observerHandle)
		if wordBoundaryBefore(text[:start]) && wordBoundaryAfter(text[end:]) {
			spans = append(spans, [2]int{start, end})
		}
		offset = end
	}
}

func wordBoundaryBefore(prefix string) bool {
	r, _ := utf8.DecodeLastRuneInString(prefix)
	return prefix == "" || !isHandleRune(r)
}

func wordBoundaryAfter(suffix string) bool {
	r, _ := utf8.DecodeRuneInString(suffix)
	return suffix == "" || !isHandleRune(r)
}

func isHandleRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

func capName(name string) string {
	if r := []rune(name); len(r) > maxNameRunes {
		return string(r[:maxNameRunes])
	}
	return name
}

func withoutMentionSyntax(text string) string {
	text = mentionToken.ReplaceAllString(text, "$1")
	spans := handleSpans(text)
	for i := len(spans) - 1; i >= 0; i-- {
		text = text[:spans[i][0]] + text[spans[i][0]+1:]
	}
	return text
}
