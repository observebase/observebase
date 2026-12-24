package livetext

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	MaxRunes = 2000

	maxChunkBytes = 3000
)

type Text struct {
	ClaimEpoch int
	End        int64
	Text       string
}

type Store struct {
	db *db.DB
}

func New(database *db.DB) *Store {
	return &Store{db: database}
}

func (s *Store) Append(ctx context.Context, runID string, claimEpoch int, text string) error {
	if text = clean(text); text == "" {
		return nil
	}
	id, err := db.ParseUUID(runID)
	if err != nil {
		return fmt.Errorf("run id: %w", err)
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		end, err := q.AppendRunText(ctx, dbsqlc.AppendRunTextParams{RunID: id, ClaimEpoch: httpapi.Int32(claimEpoch), Text: text, MaxRunes: MaxRunes})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store live text: %w", err)
		}
		start := end - int64(utf8.RuneCountInString(text))
		for _, chunk := range chunks(text) {
			next := start + int64(utf8.RuneCountInString(chunk))
			delta := events.Event{Type: events.TypeRunText, RunID: id.String(), ClaimEpoch: claimEpoch, Start: start, End: next, Text: chunk}
			if err := events.Notify(ctx, q, 0, &delta); err != nil {
				return err
			}
			start = next
		}
		return nil
	})
}

func (s *Store) Read(ctx context.Context, id pgtype.UUID) (Text, bool, error) {
	row, err := s.db.Queries().GetRunText(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Text{}, false, nil
	}
	if err != nil {
		return Text{}, false, fmt.Errorf("read live text: %w", err)
	}
	return Text{ClaimEpoch: int(row.ClaimEpoch), End: row.EndsAt, Text: row.Text}, true, nil
}

func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
}

func chunks(text string) []string {
	var out []string
	for len(text) > maxChunkBytes {
		cut := maxChunkBytes
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		out = append(out, text[:cut])
		text = text[cut:]
	}
	return append(out, text)
}
