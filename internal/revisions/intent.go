package revisions

import (
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type Intent string

const (
	IntentAsk     Intent = "ask"
	IntentApply   Intent = "apply"
	IntentSuggest Intent = "suggest"
)

type RunShape struct {
	Intent          Intent
	Kind            string
	BaseVersion     pgtype.Int4
	CommentID       pgtype.UUID
	ThreadMessageID pgtype.UUID
	DashboardID     pgtype.UUID
	ObservationID   pgtype.UUID
	SubjectID       pgtype.UUID
	Investigation   bool
	InChat          bool
}

func (r RunShape) Source() Source {
	switch {
	case r.Intent == IntentSuggest:
		return SourceSuggest
	case r.Intent == IntentApply && !r.BaseVersion.Valid:
		return SourceObservebase
	case r.Intent == IntentApply && (r.CommentID.Valid || r.ThreadMessageID.Valid):
		return SourceComment
	case r.Intent == IntentApply:
		return SourcePrompt
	case r.Kind == KindInvestigate:
		return SourceInvestigate
	}
	return SourceObservebase
}

func shapeOfRow(row Run) RunShape {
	return RunShape{
		Intent:          Intent(row.Intent),
		Kind:            row.Kind,
		BaseVersion:     row.Input.BaseVersion,
		CommentID:       row.CommentID,
		ThreadMessageID: row.ThreadMessageID,
		DashboardID:     row.DashboardID,
		ObservationID:   row.ObservationID,
		SubjectID:       row.Input.SubjectObservationID,
		Investigation:   row.Investigation,
		InChat:          row.ChatID.Valid,
	}
}

func SourceOf(row Run) Source {
	return shapeOfRow(row).Source()
}

func listedSource(row ListedRun) Source {
	return listedShape(row).Source()
}

func listedShape(row ListedRun) RunShape {
	return RunShape{
		Intent:          Intent(row.Intent),
		Kind:            row.Kind,
		BaseVersion:     row.Input.BaseVersion,
		CommentID:       row.CommentID,
		ThreadMessageID: row.ThreadMessageID,
		DashboardID:     row.DashboardID,
		ObservationID:   row.ObservationID,
		SubjectID:       row.SubjectObservationID,
		Investigation:   row.Investigation,
		InChat:          row.ChatID.Valid,
	}
}

func listedStanding(row ListedRun, requester, by auth.Principal) standing {
	private := Intent(row.Intent) == IntentAsk && row.ChatID.Valid && (!row.ObservationID.Valid || !row.Investigation)
	return standingOf(requester, by, staysShared(row.DashboardID, row.ObservationID, private))
}

func PrivateAsk(row Run) bool {
	return chatAsk(row) && !row.ObservationID.Valid
}

func AskedPrivately(row Run) bool {
	return chatAsk(row) && !row.Investigation
}

func SharedPrivately(row Run) bool {
	return AskedPrivately(row) || PrivateAsk(row)
}

func chatAsk(row Run) bool {
	return Intent(row.Intent) == IntentAsk && row.ChatID.Valid
}

func InvestigatesWithoutObservation(row Run) bool {
	return row.Kind == KindInvestigate && !row.ObservationID.Valid && !row.Input.SubjectObservationID.Valid && !row.ThreadMessageID.Valid && !row.ChatID.Valid
}
