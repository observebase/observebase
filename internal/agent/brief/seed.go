package brief

import "slices"

type Reason string

const (
	Fresh       Reason = ""
	Restart     Reason = "restart"
	OutputLimit Reason = "output_limit"
	Pending     Reason = "pending"
	Conflict    Reason = "conflict"
	Continue    Reason = "continue"
	Renewed     Reason = "renewed"
	CallTimeout Reason = "call_timeout"
	NoFinding   Reason = "no_finding"
	NoAnswer    Reason = "no_answer"
	Draft       Reason = "draft"
	Saved       Reason = "saved"
	Answered    Reason = "answered"
)

var reasons = []Reason{Restart, OutputLimit, Pending, Conflict, Continue, Renewed, CallTimeout, NoFinding, NoAnswer, Draft}

func ParseReason(s string) (Reason, bool) {
	if s == "" {
		return Fresh, true
	}
	r := Reason(s)
	return r, slices.Contains(reasons, r)
}

func ResumeReason(t Task, carriesDraft bool) Reason {
	switch {
	case t.Attempt != 1:
		return Restart
	case t.Continues:
		return Continue
	case carriesDraft:
		return Draft
	}
	return Restart
}
