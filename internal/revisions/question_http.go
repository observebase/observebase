package revisions

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

const maxAnswerBody = 64 << 10

type QuestionView struct {
	ID         string           `json:"id"`
	RunID      string           `json:"run_id"`
	Thread     *AskingThread    `json:"thread"`
	State      QuestionState    `json:"state"`
	Questions  []Question       `json:"questions"`
	Answers    []QuestionAnswer `json:"answers"`
	Reply      *string          `json:"reply"`
	AnsweredBy *AnsweredBy      `json:"answered_by"`
	AskedAt    string           `json:"asked_at"`
	ExpiresAt  string           `json:"expires_at"`
	SettledAt  *string          `json:"settled_at"`
	CanAnswer  bool             `json:"can_answer"`
}

type AnsweredBy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (a Asked) View(reader auth.Principal) *QuestionView {
	view := &QuestionView{
		ID: a.ID.String(), RunID: a.RunID.String(), Thread: a.Thread, State: a.State, Questions: a.Questions, Answers: a.Answers,
		AskedAt: httpapi.FormatTime(a.AskedAt), ExpiresAt: httpapi.FormatTime(a.ExpiresAt),
		CanAnswer: a.State == QuestionOpen && sameActor(a.Requester, reader),
	}
	if a.Answers == nil {
		view.Answers = []QuestionAnswer{}
	}
	if a.Reply != "" {
		view.Reply = &a.Reply
	}
	if !a.SettledAt.IsZero() {
		settled := httpapi.FormatTime(a.SettledAt)
		view.SettledAt = &settled
	}
	if a.AnsweredByID.Valid {
		view.AnsweredBy = &AnsweredBy{ID: a.AnsweredByID.String(), Name: a.AnsweredByName}
	}
	return view
}

func (s *Service) latestQuestion(ctx context.Context, row Run, reader auth.Principal) (*QuestionView, error) {
	asked, err := AskedByRun(ctx, s.db.Queries(), row.ID)
	if err != nil || len(asked) == 0 {
		return nil, err
	}
	return asked[len(asked)-1].View(reader), nil
}

type answerQuestionsRequest struct {
	Answers []QuestionAnswer `json:"answers"`
}

func (h *ObservebaseHandler) answerQuestions(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req answerQuestionsRequest
	if !httpapi.DecodeBody(c, &req, maxAnswerBody) {
		return
	}
	row, err := h.service.AnswerQuestions(c.Request.Context(), id, httpapi.Caller(c), req.Answers)
	if err != nil {
		h.failBuild(c, "answer the question of an agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	h.replyRequest(c, http.StatusOK, row, false)
}
