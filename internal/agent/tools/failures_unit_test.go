package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit/filter"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/pkg/grafana"
	"github.com/observebase/observebase/pkg/spec"
)

var serviceErrors = []error{
	activity.ErrUserOnly, activity.ErrUnknownSeq,
	annotations.ErrForbidden, annotations.ErrInvalidDashboardID, annotations.ErrNotCreator, annotations.ErrNotFound,
	&annotations.InvalidError{Code: "invalid_time", Message: "bad time"},
	claims.ErrInvalidOutcome, claims.ErrNotAWorker, claims.ErrNotYourRun,
	dashboards.ErrFolderNotFound, dashboards.ErrInvalidCursor, dashboards.ErrNotFound, dashboards.ErrBuildChanged, dashboards.ErrInvalidRange,
	&dashboards.ConflictError{Latest: 3}, &dashboards.InvalidInputError{Message: "bad"}, &dashboards.InvalidSpecError{Issues: []spec.Issue{{Path: "/title", Code: "schema", Message: "m"}}},
	&dashboards.ProposalRequiredError{},
	datasource.ErrWithheld, datasource.ErrNotFound, datasource.ErrTimeout, datasource.ErrUnavailable, datasource.ErrInvalidQuery, datasource.ErrLimitExceeded,
	answers.ErrNotFound, answers.ErrRequesterOnly, answers.ErrNoEvidence, answers.ErrFolderNotFound,
	folders.ErrFolderExists, folders.ErrForbidden, folders.ErrGeneralFolder, folders.ErrMoveIntoPersonal, folders.ErrNoAccess, folders.ErrNotFound,
	folders.ErrProvisioned, folders.ErrRestrictedAnswer, folders.ErrLinkedFolder, &folders.InvalidTitleError{Message: "bad title"}, &folders.RestrictedContentError{Datasource: "p"},
	imports.ErrBusy, imports.ErrNotFound, &imports.AlreadyImportedError{}, &imports.UIDMismatchError{}, &imports.UnresolvedError{},
	&grafana.InputError{Code: "invalid_json", Message: "bad json"},
	&lifecycle.Refusal{Machine: "run", State: "done", Action: "cancel", Allowed: []string{"retry"}, Code: "invalid_transition"},
	observations.ErrDashboardNotFound, observations.ErrFolderNotFound, observations.ErrInvalidCursor, observations.ErrNoDashboard, observations.ErrNoPanels,
	observations.ErrNotFound, observations.ErrNothingToUpdate, observations.ErrObservationChanged, observations.ErrPublishPersonal, observations.ErrRCALimit,
	observations.ErrTooManyBlocks, observations.ErrRunInProgress, &observations.ConflictError{}, &observations.InvalidInputError{Code: "invalid_block", Message: "bad block"},
	&observations.PanelFailedError{BlockID: "b", Err: errors.New("x")}, &observations.BlockError{Index: 1, Err: observations.ErrNoPanels}, &observations.RCAUnchangedError{Revision: 2},
	proposals.ErrForbidden, proposals.ErrNotFound, proposals.ErrProposeMode, &proposals.ChangedError{Revision: 4},
	queryproxy.ErrInvalidRequest, queryproxy.ErrUnknownDatasource, queryproxy.ErrUpstreamBusy,
	revisions.ErrAgentBusy, revisions.ErrAnchoredNeedsMine, revisions.ErrAssigneeUnavailable, revisions.ErrDashboardVersionNotFound, revisions.ErrFindingApplied,
	revisions.ErrNoBuild, revisions.ErrNotFound, revisions.ErrTooManyRequests, revisions.ErrTooManyRevisions, revisions.ErrUnavailable, revisions.ErrUnknownPanel,
	revisions.ErrModelNotAllowed, revisions.ErrModelUnpriced, revisions.ErrChatNotFound, revisions.ErrNotConcludable, revisions.ErrForbidden,
	&revisions.StartError{Message: "bad start"},
	savedsearches.ErrFolderNotFound, savedsearches.ErrInvalidCursor, savedsearches.ErrNotFound, savedsearches.ErrNothingToUpdate, &savedsearches.InvalidInputError{Code: "invalid_query", Message: "bad"},
	&search.InvalidQueryError{Message: "bad query"},
	conversations.ErrAnswerNotHere, conversations.ErrNotFound, conversations.ErrTargetNotFound,
	&conversations.InvalidInputError{Code: conversations.CodeInvalidBody, Message: "bad body"},
	&filter.Error{Pos: 2, End: 5, Msg: "unexpected token"}, &trail.InvalidRequest{Msg: "bad"}, &trail.QueryRefused{Msg: "no"}, trail.ErrTimeout, trail.ErrNoLongerAdmin,
	&spec.ValidationError{Issues: []spec.Issue{{Path: "/panels/0", Code: "schema", Message: "m"}}}, &spec.PatchError{Issues: []spec.Issue{{Code: "schema"}}},
	context.DeadlineExceeded,
}

func TestAServiceErrorBecomesACodedRefusalOrIsPassedOn(t *testing.T) {
	t.Parallel()
	r := New(Deps{Logger: slog.New(slog.DiscardHandler)})
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{Kind: auth.KindUser, ID: "u1", Role: auth.RoleEditor})
	inRun := WithRun(ctx, Run{Mode: ModeInvestigate, RequestID: runID})
	passed := func(res Result, err error) (Result, bool) { return res, err == nil }
	mappers := map[string]func(error) (Result, bool){
		"activity":            func(err error) (Result, bool) { return passed(activityFailure(err)) },
		"annotation":          func(err error) (Result, bool) { return passed(annotationFailure(err)) },
		"audit":               func(err error) (Result, bool) { return passed(auditFailure(err)) },
		"claim":               func(err error) (Result, bool) { return passed(claimFailure(ctx, err)) },
		"comment":             func(err error) (Result, bool) { return passed(commentFailure(err)) },
		"inbox":               func(err error) (Result, bool) { return passed(inboxFailure(err)) },
		"search":              func(err error) (Result, bool) { return passed(searchFailure(err)) },
		"suggestion":          func(err error) (Result, bool) { return passed(suggestionFailure(err)) },
		"run":                 func(err error) (Result, bool) { return passed(runFailure(ctx, err)) },
		"save":                func(err error) (Result, bool) { return passed(saveFailure(ctx, err)) },
		"saved search":        func(err error) (Result, bool) { return passed(savedSearchFailure(ctx, err)) },
		"import":              func(err error) (Result, bool) { return passed(r.importFailed(ctx, err)) },
		"observation":         func(err error) (Result, bool) { return passed(r.observationFailure(ctx, "Read", err)) },
		"observation manage":  func(err error) (Result, bool) { return passed(r.observationManageFailure(ctx, "Moved", err)) },
		"observation output":  func(err error) (Result, bool) { return passed(r.observationOutputFailure(ctx, "Pinned", err)) },
		"proposal":            func(err error) (Result, bool) { return passed(r.proposalFailure(ctx, err)) },
		"rca":                 func(err error) (Result, bool) { return passed(r.rcaFailure(ctx, err)) },
		"rca read":            func(err error) (Result, bool) { return passed(r.rcaReadFailure(ctx, "Read", err)) },
		"services":            func(err error) (Result, bool) { return passed(r.servicesFailure("p", err)) },
		"find":                func(err error) (Result, bool) { return passed(findRefusal(findMCPToolsInput{}, err)) },
		"context call":        func(err error) (Result, bool) { return passed(contextCallRefusal(callMCPToolInput{}, err)) },
		"apply":               func(err error) (Result, bool) { return applyRefusal(inRun, err) },
		"observation refusal": func(err error) (Result, bool) { return observationRefusal(inRun, err) },
		"restricted":          func(err error) (Result, bool) { return restrictedRefusal(inRun, err) },
		"folder write":        folderWriteFailure,
		"create folder":       createFolderFailure,
		"datasource":          func(err error) (Result, bool) { return passed(datasourceFailure("Read p", err)) },
	}
	unknown := errors.New("unknown failure")
	for name, mapper := range mappers {
		handled := 0
		for _, err := range append(serviceErrors, unknown) {
			for _, e := range []error{err, fmt.Errorf("wrapped: %w", err)} {
				res, ok := mapper(e)
				switch {
				case ok && !res.IsError:
					t.Errorf("%s(%v) handled it as a success: %+v", name, e, res)
				case ok:
					handled++
				}
			}
		}
		if handled == 0 {
			t.Errorf("%s handled no service error", name)
		}
	}
	res, _ := runFailure(ctx, &lifecycle.Refusal{State: "done", Action: "cancel", Reason: "it finished"})
	if out, _ := res.Content.(invalidTransitionOut); out.Code != codeInvalidTransition || out.AllowedActions == nil || out.Message != "cancel is not allowed while the run is done (it finished)" {
		t.Errorf("a refused transition = %+v", res)
	}
	if res, err := runFailure(ctx, revisions.ErrUnavailable); err != nil || errorOf(t, res).Message != "no model is connected, so the built-in agent cannot run; an Admin adds a provider in Settings, under Agents and models" {
		t.Errorf("unavailable = %+v", res)
	}
	if _, err := runFailure(ctx, unknown); !errors.Is(err, unknown) {
		t.Errorf("an unknown run error is passed on: %v", err)
	}
}
