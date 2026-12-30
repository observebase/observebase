package runresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

var (
	ErrLimit   = errors.New("the run already holds as many result cards as it may")
	ErrRunLost = errors.New("the run no longer belongs to this attempt")
	ErrSame    = errors.New("the run already holds a result card of this query over this window")
)

type Store struct {
	db *db.DB
}

func NewStore(database *db.DB) *Store {
	return &Store{db: database}
}

func (s *Store) Save(ctx context.Context, run pgtype.UUID, claimEpoch int, limit int32, in Body) (Body, error) {
	checked, err := Check(in)
	if err != nil {
		return Body{}, err
	}
	encoded, err := Encode(checked)
	if err != nil {
		return Body{}, fmt.Errorf("encode a result card: %w", err)
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := insertCard(ctx, q, run, claimEpoch, limit, checked, encoded); err != nil {
			return err
		}
		return audit.RecordCall(ctx, q, audit.Event{Datasource: checked.DatasourceUID})
	})
	if err != nil {
		return Body{}, err
	}
	return checked, nil
}

func insertCard(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID, claimEpoch int, limit int32, card Body, encoded []byte) error {
	if _, err := q.LockRunForResult(ctx, dbsqlc.LockRunForResultParams{RunID: run, ClaimEpoch: httpapi.Int32(claimEpoch)}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunLost
		}
		return fmt.Errorf("lock a run for a result card: %w", err)
	}
	held, err := q.CountRunResults(ctx, run)
	if err != nil {
		return fmt.Errorf("count the result cards of a run: %w", err)
	}
	if held >= int64(limit) {
		return ErrLimit
	}
	same, err := q.RunHasSameResult(ctx, dbsqlc.RunHasSameResultParams{
		RunID: run, Signal: card.Signal, DatasourceUid: card.DatasourceUID, Query: card.Query, WindowFrom: card.From, WindowTo: card.To,
	})
	if err != nil {
		return fmt.Errorf("look for a result card of the same query: %w", err)
	}
	if same {
		return ErrSame
	}
	if _, err := q.InsertRunResult(ctx, dbsqlc.InsertRunResultParams{RunID: run, Body: encoded}); err != nil {
		return fmt.Errorf("save a result card: %w", err)
	}
	return nil
}

func (s *Store) List(ctx context.Context, run pgtype.UUID) ([]Body, error) {
	rows, err := s.db.Queries().ListRunResults(ctx, run)
	if err != nil {
		return nil, fmt.Errorf("list the result cards of a run: %w", err)
	}
	out := make([]Body, len(rows))
	for i, raw := range rows {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			return nil, fmt.Errorf("decode a result card: %w", err)
		}
	}
	return out, nil
}
