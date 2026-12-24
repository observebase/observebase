package tools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
)

const (
	nameSaveRunAnswer = "save_run_answer"

	codeNoAnswer = "no_answer"

	descSaveRunAnswer = "Save the answer of a run as an observation: a plain question asked in chat or in a comment is answered in the chat only, and this files that answer as an observation, with its text and evidence, in the folder of the dashboard it was about, else in your default folder. Only the one who asked may, or a Superuser when the answer is about a dashboard. An answer whose run read data only Admins can query, such as the audit trail, is saved in the folder of the dashboard or observation it was about when only Admins can read that folder, else in the built-in Audit folder, and is refused with restricted_answer when neither is one only Admins can read. Returns the observation id, url and outcome: created, or unchanged with replayed true for a repeat call."

	schemaSaveRunAnswer = `{"type":"object","properties":{"run_id":{"type":"string","format":"uuid","description":"The run whose answer to save: the id of the request, from get_run or the chat url."}},"required":["run_id"],"additionalProperties":false}`
)

type runAnswerSavedOut struct {
	ObservationID string `json:"observation_id"`
	URL           string `json:"url"`
	Replayed      bool   `json:"replayed"`
	Outcome       string `json:"outcome"`
}

func init() { registerEntries((*Registry).runAnswerEntries) }

func (r *Registry) runAnswerEntries() []entry {
	return []entry{
		{Tool{Name: nameSaveRunAnswer, Description: descSaveRunAnswer, InputSchema: json.RawMessage(schemaSaveRunAnswer), MinRole: auth.RoleViewer}, r.saveRunAnswer},
	}
}

func (r *Registry) saveRunAnswer(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Findings == nil {
		return Result{}, errFindingsNotConfigured
	}
	var in struct {
		RunID string `json:"run_id"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.RunID)
	if err != nil {
		return invalid("run_id must be a UUID"), nil
	}
	principal, _ := auth.FromContext(ctx)
	f, outcome, err := r.deps.Findings.SaveAsObservation(ctx, principal, id)
	switch {
	case errors.Is(err, answers.ErrNotFound):
		return toolError(codeNoAnswer, "the run has no answer you can save"), nil
	case errors.Is(err, answers.ErrRequesterOnly):
		return toolError(codeForbiddenRole, "only the one who asked can save the answer, or a Superuser when it is about a dashboard"), nil
	case errors.Is(err, folders.ErrForbidden), errors.Is(err, folders.ErrNoAccess):
		return toolError(codeForbiddenRole, roleDeniedMessage), nil
	}
	if res, ok := restrictedRefusal(ctx, err); ok {
		return res, nil
	}
	if err != nil {
		return Result{}, err
	}
	message := "Saved the answer of run " + in.RunID + " as observation " + f.ObservationID
	if outcome == answers.SaveUnchanged {
		message = "The answer of run " + in.RunID + " is already saved as observation " + f.ObservationID
	}
	res := success(message, runAnswerSavedOut{ObservationID: f.ObservationID, URL: links.Observation(r.deps.Links.For(ctx), f.ObservationID), Replayed: outcome == answers.SaveUnchanged, Outcome: string(outcome)})
	res.Created = []string{f.ObservationID}
	return res, nil
}
