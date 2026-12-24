package agentsview

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type Purpose string

const (
	PurposePrivateResponder Purpose = "private_responder"
	PurposeSharedResponder  Purpose = "shared_responder"
	PurposeCommentAgent     Purpose = "comment_agent"
)

const (
	SubjectHome        = "home"
	SubjectDashboard   = "dashboard"
	SubjectObservation = "observation"
	SubjectProposal    = "proposal"
	SubjectAgent       = "agent"
)

var (
	Purposes        = []Purpose{PurposePrivateResponder, PurposeSharedResponder, PurposeCommentAgent}
	subjectKinds    = []string{SubjectDashboard, SubjectObservation, SubjectProposal, SubjectAgent}
	ErrBadSubject   = errors.New("subject must be home, or dashboard, observation, proposal or agent followed by a colon and an id")
	ErrBadPurpose   = errors.New("purpose must be one of " + strings.Join(purposeNames(), ", "))
	ErrNoSubject    = errors.New("the subject is not there or not readable by the caller")
	ErrSubjectAlone = errors.New("a subject needs a purpose")
)

func purposeNames() []string {
	out := make([]string, len(Purposes))
	for i, p := range Purposes {
		out[i] = string(p)
	}
	return out
}

type Subject struct {
	Kind string
	ID   pgtype.UUID
}

func ParseSubject(raw string) (Subject, error) {
	if raw == SubjectHome {
		return Subject{Kind: SubjectHome}, nil
	}
	kind, id, found := strings.Cut(raw, ":")
	if !found || !slices.Contains(subjectKinds, kind) {
		return Subject{}, ErrBadSubject
	}
	parsed, err := db.ParseUUID(id)
	if err != nil {
		return Subject{}, ErrBadSubject
	}
	return Subject{Kind: kind, ID: parsed}, nil
}

type Choice struct {
	Kinds []string
	Agent pgtype.UUID
}

func (c *Choice) offersObserver() bool {
	return c != nil && slices.Contains(c.Kinds, KindBuiltin)
}

func (h *Handler) Choice(ctx context.Context, caller auth.Principal, subject *Subject, purpose Purpose) (Choice, error) {
	if !slices.Contains(Purposes, purpose) {
		return Choice{}, ErrBadPurpose
	}
	if subject != nil {
		if err := h.canRead(ctx, caller, *subject); err != nil {
			return Choice{}, err
		}
	}
	kinds, err := h.kindsFor(ctx, caller, purpose)
	if err != nil {
		return Choice{}, err
	}
	return Choice{Kinds: kinds}, nil
}

func (h *Handler) MayChoose(ctx context.Context, caller auth.Principal, subject *Subject, purpose Purpose, agent pgtype.UUID) (bool, error) {
	choice, err := h.Choice(ctx, caller, subject, purpose)
	if errors.Is(err, ErrNoSubject) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	choice.Agent = agent
	count, err := h.countParams(ctx, caller, Filter{Choice: &choice})
	if err != nil {
		return false, err
	}
	total, err := h.db.Queries().CountAgents(ctx, count)
	if err != nil {
		return false, fmt.Errorf("count the agents to choose from: %w", err)
	}
	return total > 0, nil
}

func (h *Handler) kindsFor(ctx context.Context, caller auth.Principal, purpose Purpose) ([]string, error) {
	settings, err := h.settings.For(ctx)
	if err != nil {
		return nil, err
	}
	private := purpose == PurposePrivateResponder
	responders := settings.PrivateChatResponders
	kinds := []string{}
	if h.observebase.ModuleOn == nil || h.observebase.ModuleOn(ctx) {
		kinds = append(kinds, KindBuiltin, KindCustom)
	}
	reached := h.observebase.MCPServerOn == nil || h.observebase.MCPServerOn(ctx)
	if reached && (!private || responders.ConnectedAgents) {
		kinds = append(kinds, KindMCP)
	}
	if reached && purpose != PurposeCommentAgent && (!private || responders.ServiceAccounts) {
		kinds = append(kinds, KindServiceAccount)
	}
	if caller.Role.AtLeast(auth.RoleAdmin) && (!private || responders.A2AAgents) {
		kinds = append(kinds, KindA2A)
	}
	return kinds, nil
}

func (h *Handler) canRead(ctx context.Context, caller auth.Principal, subject Subject) error {
	if subject.Kind == SubjectHome {
		return nil
	}
	callerID, err := db.ParseUUID(caller.ID)
	if err != nil {
		return fmt.Errorf("caller id: %w", err)
	}
	levels, err := folders.NewAccess(h.db).Levels(ctx, caller)
	if err != nil && !errors.Is(err, folders.ErrForbidden) {
		return fmt.Errorf("folder access: %w", err)
	}
	viewable, err := h.db.Queries().ChatSubjectViewable(ctx, dbsqlc.ChatSubjectViewableParams{
		Kind: subject.Kind, ID: subject.ID, Folders: levels.Visible(),
		ReaderAdmin: caller.Role.AtLeast(auth.RoleAdmin), ReaderKind: string(caller.Kind), ReaderID: callerID,
	})
	switch {
	case err != nil:
		return fmt.Errorf("check the subject: %w", err)
	case !viewable:
		return ErrNoSubject
	}
	return nil
}

func (h *Handler) defaultAgent(ctx context.Context, choice *Choice) (*string, error) {
	if !choice.offersObserver() {
		return nil, nil
	}
	id, err := h.db.Queries().ObserverAgent(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("find the Observer: %w", err)
	}
	out := id.String()
	return &out, nil
}
