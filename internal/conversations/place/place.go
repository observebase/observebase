package place

import "errors"

type Kind string

const (
	KindAsk         Kind = "ask"
	KindSearch      Kind = "search"
	KindInvestigate Kind = "investigate"
	KindBuild       Kind = "build"
	KindRevise      Kind = "revise"
)

type Intent string

const (
	IntentAsk     Intent = "ask"
	IntentApply   Intent = "apply"
	IntentSuggest Intent = "suggest"
)

type Origin string

const (
	OriginUser    Origin = "user"
	OriginMention Origin = "mention"
	OriginAgent   Origin = "agent"
	OriginA2A     Origin = "a2a"
	OriginSystem  Origin = "system"
)

type Visibility string

const (
	Private Visibility = "private"
	Shared  Visibility = "shared"
)

var (
	ErrThreadElsewhere = errors.New("the thread belongs to another conversation")
	ErrNoMessage       = errors.New("a thread needs the message it is rooted at")
	ErrNoRule          = errors.New("no placement rule covers this run")
)

type Request struct {
	Kind          Kind
	Intent        Intent
	Origin        Origin
	Visibility    Visibility
	ChatID        string
	MessageID     string
	MessageThread string
	ThreadID      string
	ThreadChatID  string
}

type Place struct {
	Root string
}

func (p Place) Inline() bool { return p.Root == "" }

func For(r Request) (Place, error) {
	if r.ThreadID != "" {
		if r.ThreadChatID != r.ChatID {
			return Place{}, ErrThreadElsewhere
		}
		return Place{Root: r.ThreadID}, nil
	}
	if r.MessageThread != "" {
		return Place{Root: r.MessageThread}, nil
	}
	switch {
	case r.Origin == OriginSystem, r.Origin == OriginAgent, r.Origin == OriginA2A:
		return rootedAt(r.MessageID)
	case r.Origin == OriginMention && r.Visibility == Shared:
		return rootedAt(r.MessageID)
	case r.Visibility == Private && (r.Origin == OriginUser || r.Origin == OriginMention):
		return byRequest(r)
	case r.Origin == OriginUser || r.Origin == OriginMention:
		return byKind(r)
	}
	return Place{}, ErrNoRule
}

func byKind(r Request) (Place, error) {
	switch {
	case r.Kind == KindInvestigate, r.Kind == KindBuild, r.Kind == KindRevise, r.Intent == IntentApply:
		return rootedAt(r.MessageID)
	case r.Kind == KindAsk, r.Kind == KindSearch:
		return Place{}, nil
	}
	return Place{}, ErrNoRule
}

func byRequest(r Request) (Place, error) {
	switch r.Kind {
	case KindAsk, KindSearch, KindInvestigate, KindBuild, KindRevise:
		return Place{}, nil
	}
	return Place{}, ErrNoRule
}

func rootedAt(messageID string) (Place, error) {
	if messageID == "" {
		return Place{}, ErrNoMessage
	}
	return Place{Root: messageID}, nil
}
