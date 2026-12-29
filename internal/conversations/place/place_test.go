package place

import (
	"errors"
	"testing"
)

func TestFor(t *testing.T) {
	tests := []struct {
		name    string
		req     Request
		want    Place
		wantErr error
	}{
		{
			name: "a user's ask in a private chat answers inline",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{},
		},
		{
			name: "a search in a private chat answers inline",
			req:  Request{Kind: KindSearch, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{},
		},
		{
			name: "a suggest ask in a private chat answers inline",
			req:  Request{Kind: KindAsk, Intent: IntentSuggest, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{},
		},
		{
			name: "an investigation in a private chat answers in a new thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "build answers in a new thread rooted at the message",
			req:  Request{Kind: KindBuild, Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "a revise in a private chat answers in a new thread",
			req:  Request{Kind: KindRevise, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "an apply in a private chat answers in a new thread",
			req:  Request{Kind: KindAsk, Intent: IntentApply, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "a mention in a shared chat answers in a new thread",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginMention, Visibility: Shared, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "a mention in a private chat that asks answers inline",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginMention, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{},
		},
		{
			name: "a mention in a private chat that investigates answers in a new thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginMention, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "a mention in a private chat that applies answers in a new thread",
			req:  Request{Kind: KindAsk, Intent: IntentApply, Origin: OriginMention, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "a mention written in a thread answers in that thread",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginMention, Visibility: Shared, ChatID: "c", MessageID: "m2", MessageThread: "t"},
			want: Place{Root: "t"},
		},
		{
			name: "a reply in a thread answers in that thread",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m2", MessageThread: "t"},
			want: Place{Root: "t"},
		},
		{
			name: "an investigate written in a thread answers in that thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c", MessageID: "m2", MessageThread: "t"},
			want: Place{Root: "t"},
		},
		{
			name: "a wake answers in a thread at its root",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginSystem, Visibility: Shared, ChatID: "c", MessageID: "wake"},
			want: Place{Root: "wake"},
		},
		{
			name: "a run now answers in a thread at its root",
			req:  Request{Kind: KindBuild, Intent: IntentApply, Origin: OriginSystem, Visibility: Shared, ChatID: "c", MessageID: "now"},
			want: Place{Root: "now"},
		},
		{
			name: "start_run answers in a new thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginAgent, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "an A2A run answers in a new thread",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginA2A, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "start_run names a thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginAgent, Visibility: Private, ChatID: "c", MessageID: "m", ThreadID: "t", ThreadChatID: "c"},
			want: Place{Root: "t"},
		},
		{
			name: "an explicit thread wins over the thread the message was written in",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m", MessageThread: "t1", ThreadID: "t2", ThreadChatID: "c"},
			want: Place{Root: "t2"},
		},
		{
			name: "an explicit thread wins over inline",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m", ThreadID: "t", ThreadChatID: "c"},
			want: Place{Root: "t"},
		},
		{
			name:    "an explicit thread in another conversation is refused",
			req:     Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginAgent, Visibility: Private, ChatID: "c", MessageID: "m", ThreadID: "t", ThreadChatID: "other"},
			wantErr: ErrThreadElsewhere,
		},
		{
			name:    "a thread rooted at a missing message is refused",
			req:     Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginAgent, Visibility: Private, ChatID: "c"},
			wantErr: ErrNoMessage,
		},
		{
			name: "a user's ask in a shared chat answers inline",
			req:  Request{Kind: KindAsk, Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c", MessageID: "m"},
			want: Place{},
		},
		{
			name:    "a user's run of an unknown kind has no rule",
			req:     Request{Kind: "dream", Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c", MessageID: "m"},
			wantErr: ErrNoRule,
		},
		{
			name: "a build in a private chat answers in a new thread",
			req:  Request{Kind: KindBuild, Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name: "an investigation in a shared chat answers in a new thread",
			req:  Request{Kind: KindInvestigate, Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c", MessageID: "m"},
			want: Place{Root: "m"},
		},
		{
			name:    "a shared build with no message is refused",
			req:     Request{Kind: KindBuild, Intent: IntentAsk, Origin: OriginUser, Visibility: Shared, ChatID: "c"},
			wantErr: ErrNoMessage,
		},
		{
			name:    "a user's private run of an unknown kind has no rule",
			req:     Request{Kind: "dream", Intent: IntentAsk, Origin: OriginUser, Visibility: Private, ChatID: "c", MessageID: "m"},
			wantErr: ErrNoRule,
		},
		{
			name:    "an unknown origin has no rule",
			req:     Request{Kind: KindAsk, Intent: IntentAsk, Origin: "carrier-pigeon", Visibility: Private, ChatID: "c", MessageID: "m"},
			wantErr: ErrNoRule,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := For(tt.req)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("For() error = %v, want %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("For() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInline(t *testing.T) {
	if !(Place{}).Inline() {
		t.Fatal("the zero Place must be inline")
	}
	if (Place{Root: "m"}).Inline() {
		t.Fatal("a Place with a root must be a thread")
	}
}
