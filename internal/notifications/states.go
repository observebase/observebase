package notifications

import "github.com/observebase/observebase/internal/lifecycle"

const (
	StateWaiting = "waiting"
	StateSent    = "sent"
	StateFailed  = "failed"
)

var States = lifecycle.Derived{Name: "notification", States: []lifecycle.DerivedState{
	{Name: StateWaiting, When: "Not sent yet; after a failed attempt, error_code says why and next_attempt_at says when the server tries again."},
	{Name: StateSent, When: "The mail server accepted it."},
	{Name: StateFailed, When: "The server gave up: the failure was permanent, or 24 hours passed; error_code says why."},
}}
