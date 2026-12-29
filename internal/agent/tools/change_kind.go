package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	nameChangeKind = revisions.ChangeKindTool

	codeKindRefused = "kind_refused"

	descChangeKind = "Turn this request into an investigation, a build of a new dashboard or a change of the dashboard it is about, once, before you read data or save anything. The run stops here and starts again as that kind with the same request, so call it alone and write nothing after it. It opens one thread for one job; several independent jobs go to start_threads. In the main chat the work moves into a thread: the user reads message as your reply, with the thread below it. When it is refused, go on and answer the request as a question."

	schemaChangeKind = `{"type":"object","properties":{` +
		`"kind":{"type":"string","enum":["investigate","build","revise"],"description":"investigate finds the cause of something that happened in the systems; build makes a new dashboard; revise changes the dashboard this chat is about."},` +
		`"title":{"type":"string","minLength":1,"maxLength":80,"description":"Three to eight words naming the job, such as Checkout errors since 14:00. Never the user's own words."},` +
		`"message":{"type":"string","minLength":1,"maxLength":600,"description":"Your reply to the user, one or two sentences: that you are starting a thread, what it is to find out or make, and what you will look at first."}` +
		`},"required":["kind","title","message"],"additionalProperties":false}`
)

var errRunKindsNotConfigured = errors.New("run kinds are not configured")

type RunKinds interface {
	ChangeKind(ctx context.Context, by auth.Principal, id pgtype.UUID, claimEpoch int, kind string, opener revisions.ThreadOpener) error
}

func init() { registerEntries((*Registry).changeKindEntries) }

func (r *Registry) changeKindEntries() []entry {
	return []entry{
		{Tool{Name: nameChangeKind, Description: descChangeKind, InputSchema: json.RawMessage(schemaChangeKind), AgentOnly: true, ReadOnly: true, ChangesKind: true, MinRole: auth.RoleViewer}, r.changeKind},
	}
}

type changeKindOut struct {
	Kind string `json:"kind"`
}

func (r *Registry) changeKind(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		Kind    string `json:"kind"`
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	run, _ := RunFrom(ctx)
	switch {
	case len(run.KindChanges) == 0:
		return toolError(codeNotInThisRun, "this run keeps the kind it has; go on with the request as it is"), nil
	case !slices.Contains(run.KindChanges, in.Kind):
		return invalid("kind must be one of %s in this run", strings.Join(run.KindChanges, ", ")), nil
	case r.deps.RunKinds == nil:
		return Result{}, errRunKindsNotConfigured
	}
	id, err := db.ParseUUID(run.RequestID)
	if err != nil {
		return Result{}, err
	}
	by, _ := auth.FromContext(ctx)
	if err := r.deps.RunKinds.ChangeKind(ctx, by, id, run.ClaimEpoch, in.Kind, revisions.ThreadOpener{Title: in.Title, Message: in.Message}); err != nil {
		return kindRefusal(err)
	}
	return success("Changed the kind of the run", changeKindOut{Kind: in.Kind}), nil
}

var kindRefusals = []error{
	revisions.ErrKindSettled, revisions.ErrNoSuchKind, revisions.ErrForbidden, revisions.ErrDashboardNotFound, revisions.ErrObservationNotFound,
	revisions.ErrTooManyInvestigations, revisions.ErrTooManyRevisions, revisions.ErrAgentBusy, folders.ErrProvisioned,
}

func kindRefusal(err error) (Result, error) {
	var invalidOpener *revisions.StartError
	if errors.As(err, &invalidOpener) {
		return invalid("%s", invalidOpener.Error()), nil
	}
	if slices.ContainsFunc(kindRefusals, func(target error) bool { return errors.Is(err, target) }) {
		return toolError(codeKindRefused, err.Error()+"; answer the request as a question and say what you could not do"), nil
	}
	return Result{}, err
}
