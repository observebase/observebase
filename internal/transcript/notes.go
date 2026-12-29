package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type NoteReads interface {
	GetAgentNotebook(ctx context.Context, agentID pgtype.UUID) (dbsqlc.GetAgentNotebookRow, error)
	ListAgentNotes(ctx context.Context, observationID pgtype.UUID) ([]dbsqlc.ListAgentNotesRow, error)
}

type NotesRequest struct {
	AgentID      pgtype.UUID
	Asked        bool
	WriteFolders []pgtype.UUID
}

type notebook struct {
	dbsqlc.GetAgentNotebookRow
	keptWithAdmins bool
}

func openNotebook(ctx context.Context, q NoteReads, req NotesRequest, levels folders.Levels) (notebook, bool, error) {
	row, err := q.GetAgentNotebook(ctx, req.AgentID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return notebook{}, false, nil
	case err != nil:
		return notebook{}, false, fmt.Errorf("read the agent's observation: %w", err)
	}
	readElsewhere := !slices.Contains(req.WriteFolders, row.FolderID)
	return notebook{row, row.AdminsOnly && readElsewhere}, !req.Asked || levels.Of(row.FolderID).View, nil
}

func ReadNotes(ctx context.Context, q NoteReads, req NotesRequest, levels folders.Levels) ([]Note, int, error) {
	notebook, readable, err := openNotebook(ctx, q, req, levels)
	if err != nil {
		return nil, 0, err
	}
	if !readable {
		return []Note{}, 0, nil
	}
	rows, err := q.ListAgentNotes(ctx, notebook.ID)
	if err != nil {
		return nil, 0, fmt.Errorf("read the agent's notes: %w", err)
	}
	if notebook.keptWithAdmins {
		return []Note{}, len(rows), nil
	}
	notes := make([]Note, len(rows))
	for i, row := range rows {
		notes[i] = noteOf(notebook.ID, row)
	}
	return notes, 0, nil
}

func noteOf(observation pgtype.UUID, row dbsqlc.ListAgentNotesRow) Note {
	note := Note{ID: uuidText(row.ID), ObservationID: uuidText(observation), Kind: row.Kind, WrittenAt: row.UpdatedAt.Time.UTC()}
	switch row.Kind {
	case "run":
		note.Title, note.Text = row.AnswerTitle, row.AnswerMarkdown
	case "text":
		var body struct {
			Markdown string `json:"markdown"`
		}
		_ = json.Unmarshal(row.Body, &body)
		note.Text = body.Markdown
	default:
		var panel struct {
			Title       string `json:"title"`
			Description string `json:"description"`
		}
		_ = json.Unmarshal(row.Panel, &panel)
		note.Title, note.Text = panel.Title, panel.Description
	}
	return note
}
