package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameStartThreads = "start_threads"

	codeThreadsRefused = "threads_refused"

	descStartThreads = "Start 1 to 4 threads in this chat, each a run of its own with a title and a request, for work that takes long, so that the chat stays free. A thread works with this run's access, agent, datasources and requester, and does not see this run's reads, so its request says everything it needs. When the user wants a new or empty thread and names no job, start one thread without a request: it opens empty below your reply, and the user writes its first message. Its result comes to the chat as a message when it ends, so do not wait for it: end this run without more text. The user reads message as your reply, with the threads below it. Either all the threads start or none does."

	schemaStartThreads = `{"type":"object","properties":{` +
		`"threads":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{` +
		`"title":{"type":"string","minLength":1,"maxLength":80,"description":"Three to eight words naming the job, such as Checkout errors since 14:00."},` +
		`"request":{"type":"string","minLength":1,"maxLength":4000,"description":"The whole job in plain words, with the services, times and facts it needs. Left out only to open one empty thread, by itself."}` +
		`},"required":["title"],"additionalProperties":false}},` +
		`"message":{"type":"string","minLength":1,"maxLength":600,"description":"Your reply to the user, one to three sentences: that you are starting the threads, what each is to find out or make, and what it looks at first."}` +
		`},"required":["threads","message"],"additionalProperties":false}`
)

var errRunThreadsNotConfigured = errors.New("run threads are not configured")

type RunThreads interface {
	StartThreads(ctx context.Context, by auth.Principal, id pgtype.UUID, claimEpoch int32, asked []revisions.ThreadRequest) ([]revisions.StartedThread, error)
	ChatRun(ctx context.Context, chat, run pgtype.UUID) (revisions.ChatRun, error)
}

func init() { registerEntries((*Registry).startThreadsEntries) }

func (r *Registry) startThreadsEntries() []entry {
	return []entry{
		{Tool{Name: nameStartThreads, Description: descStartThreads, InputSchema: json.RawMessage(schemaStartThreads), AgentOnly: true, StartsThreads: true, MinRole: auth.RoleViewer}, r.startThreads},
	}
}

type startedThreadOut struct {
	ThreadID string `json:"thread_id"`
	RunID    string `json:"run_id"`
	Title    string `json:"title"`
}

func (r *Registry) startThreads(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		Threads []struct {
			Title   string `json:"title"`
			Request string `json:"request"`
		} `json:"threads"`
		Message string `json:"message"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	run, _ := RunFrom(ctx)
	switch {
	case !run.StartsThreads:
		return toolError(codeNotInThisRun, "only a run in the main chat starts threads; do the work in this run"), nil
	case r.deps.RunThreads == nil:
		return Result{}, errRunThreadsNotConfigured
	}
	id, err := db.ParseUUID(run.RequestID)
	if err != nil {
		return Result{}, err
	}
	asked := make([]revisions.ThreadRequest, len(in.Threads))
	for i, thread := range in.Threads {
		asked[i] = revisions.ThreadRequest{Title: thread.Title, Request: thread.Request}
	}
	by, _ := auth.FromContext(ctx)
	started, err := r.deps.RunThreads.StartThreads(ctx, by, id, httpapi.Int32(run.ClaimEpoch), asked)
	if err != nil {
		return threadsRefusal(err)
	}
	if len(started) == 0 {
		return success("Your reply opens an empty thread", map[string]any{"threads": []startedThreadOut{}}), nil
	}
	out := make([]startedThreadOut, len(started))
	for i, thread := range started {
		out[i] = startedThreadOut{ThreadID: thread.ThreadID.String(), RunID: thread.RunID.String(), Title: thread.Title}
	}
	return success("Started "+plural(len(out), "thread", "threads"), map[string]any{"threads": out}), nil
}

var threadRefusals = []error{
	revisions.ErrCannotStartThreads, revisions.ErrForbidden, revisions.ErrDashboardNotFound, revisions.ErrObservationNotFound,
	revisions.ErrTooManyInvestigations, revisions.ErrTooManyRequests, revisions.ErrAgentBusy, revisions.ErrAssigneeUnavailable, revisions.ErrUnavailable, folders.ErrProvisioned,
}

func threadsRefusal(err error) (Result, error) {
	var room *revisions.ThreadRoomError
	var refusal *revisions.AgentRefusal
	var invalidStart *revisions.StartError
	switch {
	case errors.As(err, &invalidStart):
		return invalid("%s", invalidStart.Error()), nil
	case errors.As(err, &room), errors.As(err, &refusal), slices.ContainsFunc(threadRefusals, func(target error) bool { return errors.Is(err, target) }):
		return toolError(codeThreadsRefused, err.Error()+"; do what you can in this run and say what you could not do"), nil
	}
	return Result{}, err
}
