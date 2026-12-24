package revisions

import (
	"context"
	"log/slog"
	"strings"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

func LinkEvidence(steps []Step, evidence []EvidenceQuery) bool {
	changed := false
	for i := range steps {
		q := steps[i].Query
		if q == nil || q.EvidenceID != "" || steps[i].Status != "ok" {
			continue
		}
		for _, e := range evidence {
			if e.PanelID != "" && e.DatasourceUID == q.DatasourceUID && sameQueryText(e.Text, q.Text) {
				q.EvidenceID = e.PanelID
				changed = true
				break
			}
		}
	}
	return changed
}

func sameQueryText(a, b string) bool {
	a, b = queryKey(a), queryKey(b)
	return a != "" && a == b
}

func queryKey(text string) string {
	return strings.Join(strings.Fields(cleanStepText(text, MaxStepQueryRunes)), " ")
}

func cleanStepQuery(q *StepQuery) *StepQuery {
	if q == nil {
		return nil
	}
	out := *q
	out.DatasourceUID = cleanStepText(out.DatasourceUID, maxStepToolRunes)
	out.DatasourceName = cleanStepText(out.DatasourceName, maxStepToolRunes)
	out.Text = cleanStepText(out.Text, MaxStepQueryRunes)
	out.Rows, out.Series, out.Points = max(out.Rows, 0), max(out.Series, 0), max(out.Points, 0)
	out.EvidenceID = cleanStepText(out.EvidenceID, maxStepToolRunes)
	return &out
}

func (s *Steps) LinkEvidence(ctx context.Context, req Request, evidence []EvidenceQuery) {
	if len(evidence) == 0 {
		return
	}
	id, err := db.ParseUUID(req.ID)
	if err != nil {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, stepWriteTimeout)
	defer cancel()
	epoch := httpapi.Int32(req.ClaimEpoch)
	err = s.db.InTx(writeCtx, func(q *dbsqlc.Queries) error {
		rows, err := q.ListRunStepsForUpdate(writeCtx, dbsqlc.ListRunStepsForUpdateParams{ID: id, ClaimEpoch: epoch})
		if err != nil {
			return err
		}
		steps := make([]Step, len(rows))
		for i, row := range rows {
			if steps[i], err = (Event{Tool: row.Tool.String, Status: row.Status.String, Data: row.Data, At: row.At.Time}).Step(); err != nil {
				return err
			}
		}
		if !LinkEvidence(steps, evidence) {
			return nil
		}
		for i, row := range rows {
			if steps[i].Query == nil || steps[i].Query.EvidenceID == "" {
				continue
			}
			columns, err := stepEventOf(steps[i])
			if err != nil {
				return err
			}
			if _, err := q.SetRunStepData(writeCtx, dbsqlc.SetRunStepDataParams{ID: id, Seq: row.Seq, At: row.At, ClaimEpoch: epoch, Data: columns.data}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.logger.WarnContext(ctx, "link agent request steps to evidence", logattrs.Failure("agent_step_link_failed", err, slog.String("agent_request_id", req.ID))...)
	}
}
