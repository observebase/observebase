package revisions

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	stepWriteTimeout = 2 * time.Second
	maxStepToolRunes = 64
)

type Steps struct {
	db     *db.DB
	logger *slog.Logger
}

func NewSteps(database *db.DB, logger *slog.Logger) *Steps {
	return &Steps{db: database, logger: logger}
}

func (s *Steps) RecordStep(ctx context.Context, req Request, st Step) {
	if !validPhase(st.Phase) || (st.Status != "ok" && st.Status != "error") || req.Attempt < 1 {
		return
	}
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return
	}
	st.Tool = cleanStepText(st.Tool, maxStepToolRunes)
	st.Message = cleanStepMessage(st.Message, MaxStepMessageRunes)
	st.Attempt = req.Attempt
	st.At = st.At.UTC()
	st.DurationMS = max(st.DurationMS, 0)
	st.Query = cleanStepQuery(st.Query)
	columns, err := stepEventOf(st)
	if err != nil {
		s.logger.WarnContext(ctx, "record agent request step", logattrs.Failure("agent_step_encode_failed", err, slog.String("agent_request_id", req.ID), slog.String("tool", st.Tool))...)
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, stepWriteTimeout)
	defer cancel()
	q := s.db.Queries()
	written, err := q.AppendRunStep(writeCtx, dbsqlc.AppendRunStepParams{
		ID: id, ClaimEpoch: httpapi.Int32(req.ClaimEpoch), Tool: columns.tool, Status: columns.status, Data: columns.data,
	})
	if err == nil && written > 0 {
		err = events.NotifyRunChanged(writeCtx, q, id.String())
	}
	if err != nil {
		s.logger.WarnContext(ctx, "record agent request step", logattrs.Failure("agent_step_record_failed", err, slog.String("agent_request_id", req.ID), slog.String("tool", st.Tool))...)
	}
}

func validPhase(phase string) bool {
	switch phase {
	case "discover", "lint", "query", "save", "write", "repair", "ledger", "stage":
		return true
	}
	return false
}

func validText(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

func cleanStepText(s string, maxRunes int) string {
	s = validText(s)
	if r := []rune(s); len(r) > maxRunes {
		return string(r[:maxRunes])
	}
	return s
}

func cleanStepMessage(s string, maxRunes int) string {
	s = validText(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	const ellipsis = "..."
	if maxRunes <= len(ellipsis) {
		return string(r[:maxRunes])
	}
	keep := maxRunes - len(ellipsis)
	cut := string(r[:keep])
	if r[keep] != ' ' {
		if i := strings.LastIndexByte(cut, ' '); i > len(cut)/2 {
			cut = cut[:i]
		}
	}
	return strings.TrimRight(cut, " ,;:.") + ellipsis
}
