package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	RefusalUnsupportedTarget = "mention_target_unsupported"
	RefusalAgentUnavailable  = "agent_unavailable"
	RefusalForbidden         = "forbidden_role"
	RefusalTooManyRuns       = "too_many_runs"
	RefusalUserStarts        = "investigation_user_only"
	RefusalNotYourAgent      = "agent_not_yours"

	triggerMention = "mention"

	actionThreadAgentSet audit.Action = "thread.agent_set"
)

type StartedRun struct {
	ID           string
	Status       string
	AssignedKind string
}

type RunRefusal struct {
	Code    string
	Message string
}

func ParseTo(s string) (To, error) {
	switch to := To(s); to {
	case ToAuto, ToAgent, ToEveryone:
		return to, nil
	}
	return ToAuto, &InvalidInputError{Code: CodeInvalidTo, Message: "to must be agent or everyone"}
}

type Sent struct {
	Thread   Thread
	Message  Message
	Run      *StartedRun
	Refusal  *RunRefusal
	To       To
	Replayed bool
}

type Asks struct {
	service *Service
	queue   *revisions.Service
}

func NewAsks(service *Service, queue *revisions.Service) *Asks {
	return &Asks{service: service, queue: queue}
}

func (a *Asks) OpenThread(ctx context.Context, by auth.Principal, in OpenInput, to To) (Sent, error) {
	sc, err := a.service.scopeOf(ctx, by, in.Target)
	if err != nil {
		return Sent{}, err
	}
	req := a.newAsk(ctx, by, sc, to)
	if err := req.precheck(threadAgent{}, in.Body); err != nil {
		return Sent{}, err
	}
	w, err := a.service.open(ctx, by, sc, in, req.options())
	if err != nil {
		return Sent{}, err
	}
	return req.sent(w), nil
}

func (a *Asks) Reply(ctx context.Context, by auth.Principal, threadID pgtype.UUID, in ReplyInput, to To) (Sent, error) {
	row, sc, err := a.service.writableThread(ctx, by, threadID)
	if err != nil {
		return Sent{}, err
	}
	req := a.newAsk(ctx, by, sc, to)
	if err := req.precheck(threadOf(row, nil, rights{}).recipientState(), in.Body); err != nil {
		return Sent{}, err
	}
	if req.agentOff {
		place, err := a.service.db.Queries().GetMessagePlace(ctx, row.ID)
		if err != nil {
			return Sent{}, fmt.Errorf("read the thread's chat: %w", err)
		}
		if err := a.endAskingWhileOff(ctx, by, place.ConversationID, row.ID); err != nil && !errors.Is(err, revisions.ErrUnavailable) {
			return Sent{}, err
		}
	}
	w, err := a.service.reply(ctx, by, row, sc, in, req.options())
	if err != nil {
		return Sent{}, err
	}
	return req.sent(w), nil
}

type ask struct {
	asks      *Asks
	ctx       context.Context
	by        auth.Principal
	sc        scope
	to        To
	checked   bool
	checkErr  error
	agentOff  bool
	denied    *RunRefusal
	refusal   *RunRefusal
	queuedRun *StartedRun
	asked     bool
	prepared  preparedRun
}

type preparedRun struct {
	agent  revisions.Assignee
	may    bool
	ctx    context.Context
	refuse error
}

func (p preparedRun) reach(agent revisions.Assignee) reach {
	if p.agent == agent && !p.may {
		return reachNotYours
	}
	return reachable
}

func (p preparedRun) contextFor(ctx context.Context, agent revisions.Assignee) (context.Context, error) {
	if agent.Kind != revisions.AssignA2A && agent.Kind != assignCustom {
		return ctx, nil
	}
	if p.agent != agent {
		return nil, errThreadsAgentMoved
	}
	return p.ctx, p.refuse
}

var errThreadsAgentMoved = &revisions.AgentRefusal{Code: RefusalAgentUnavailable, Message: "this thread got another agent while your message was sent; the message was saved without a run, so ask again"}

func (r *ask) prepare(agent revisions.Assignee) error {
	may, err := r.asks.service.mayRun(r.ctx, r.by, agent)
	if err != nil {
		return err
	}
	r.prepared = preparedRun{agent: agent, may: may, ctx: r.ctx}
	if !may {
		return nil
	}
	switch agent.Kind {
	case revisions.AssignA2A:
		r.prepared.ctx, r.prepared.refuse = r.asks.service.withA2AScope(r.ctx, r.by, agent.ID)
	case assignCustom:
		r.prepared.ctx, r.prepared.refuse = r.withSavedScope(agent.ID)
	}
	return nil
}

func (r *ask) withSavedScope(agent pgtype.UUID) (context.Context, error) {
	scope, err := r.asks.service.askRunScope(r.ctx, r.by, agent)
	if err != nil {
		return r.ctx, err
	}
	return r.asks.queue.WithAskedAgent(revisions.WithPickedAgent(r.ctx, agent), scope)
}

func (a *Asks) newAsk(ctx context.Context, by auth.Principal, sc scope, to To) *ask {
	return &ask{asks: a, ctx: ctx, by: by, sc: sc, to: to}
}

func (r *ask) precheck(state threadAgent, body string) error {
	mentions, _, err := r.mentionsOf(r.asks.service.db.Queries(), body)
	if err != nil {
		return err
	}
	recipient, err := recipientOf(state, mentions, r.to, r.asks.queue.BuiltIn(r.ctx))
	r.agentOff = recipient.Unavailable
	if err != nil || recipient.Agent == nil {
		return err
	}
	if _, err := r.runAllowed(); err != nil {
		return err
	}
	return r.prepare(*recipient.Agent)
}

func (r *ask) options() writeOptions {
	return writeOptions{hook: r.hook, lockForRun: r.sc.target.Kind == KindObservation}
}

func (r *ask) sent(w written) Sent {
	out := Sent{Thread: w.thread, Message: w.message, Run: r.queuedRun, Refusal: r.refusal, To: ToEveryone, Replayed: w.replayed}
	if w.replayed {
		out.Run, out.Refusal = w.message.Run, w.refusal
	}
	if r.asked || out.Run != nil || out.Refusal != nil {
		out.To = ToAgent
	}
	return out
}

func storedRefusal(row threadMessage) *RunRefusal {
	if row.RunRefusalCode == "" {
		return nil
	}
	return &RunRefusal{Code: row.RunRefusalCode, Message: row.RunRefusalMessage}
}

func (r *ask) storeRefusal(q *dbsqlc.Queries, message Message) error {
	if r.refusal == nil {
		return nil
	}
	id, err := db.ParseUUID(message.ID)
	if err != nil {
		return fmt.Errorf("message id: %w", err)
	}
	if err := q.SetMessageRefusalRef(r.ctx, dbsqlc.SetMessageRefusalRefParams{ID: id, Code: r.refusal.Code, Message: r.refusal.Message}); err != nil {
		return fmt.Errorf("store the run refusal: %w", err)
	}
	return nil
}

func (r *ask) runAllowed() (*RunRefusal, error) {
	if r.checked {
		return r.denied, r.checkErr
	}
	r.checked = true
	var target revisions.RunTarget
	switch r.sc.target.Kind {
	case KindDashboard:
		target = revisions.RunTarget{Intent: revisions.IntentAsk, DashboardID: r.sc.target.ID}
	case KindObservation:
		target = revisions.RunTarget{Intent: revisions.IntentAsk, ObservationID: r.sc.target.ID}
	default:
		r.denied = &RunRefusal{Code: RefusalUnsupportedTarget, Message: "agents can be asked from dashboard and observation threads"}
		return r.denied, nil
	}
	err := r.asks.queue.CheckRun(r.ctx, target, r.by)
	if errors.Is(err, revisions.ErrForbidden) || errors.Is(err, folders.ErrForbidden) {
		r.denied = &RunRefusal{Code: RefusalForbidden, Message: err.Error()}
		return r.denied, nil
	}
	r.checkErr = err
	return nil, err
}

type reach int

const (
	reachable reach = iota
	reachNotYours
	reachGone
)

func (r *ask) reachOf(q *dbsqlc.Queries, agent revisions.Assignee) (reach, error) {
	switch agent.Kind {
	case revisions.AssignMCP:
		live, err := q.AgentGrantIsLive(r.ctx, agent.ID)
		if err != nil {
			return reachGone, fmt.Errorf("read the thread's agent: %w", err)
		}
		if !live {
			return reachGone, nil
		}
		userID, parseErr := db.ParseUUID(r.by.ID)
		if r.by.Kind != auth.KindUser || parseErr != nil {
			return reachNotYours, nil
		}
		_, err = q.MentionableGrant(r.ctx, dbsqlc.MentionableGrantParams{ID: agent.ID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return reachNotYours, nil
		}
		if err != nil {
			return reachGone, fmt.Errorf("read the thread's agent: %w", err)
		}
	case revisions.AssignServiceAccount:
		_, err := q.MentionableServiceAccount(r.ctx, agent.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return reachGone, nil
		}
		if err != nil {
			return reachGone, fmt.Errorf("read the thread's agent: %w", err)
		}
	case revisions.AssignA2A:
		return r.a2aReach(q, agent)
	case assignCustom:
		return r.savedReach(q, agent)
	}
	return reachable, nil
}

func (r *ask) a2aReach(q *dbsqlc.Queries, agent revisions.Assignee) (reach, error) {
	row, err := q.MentionableAgentRow(r.ctx, agent.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !row.A2a {
		return reachGone, nil
	}
	if err != nil {
		return reachGone, fmt.Errorf("read the thread's agent: %w", err)
	}
	return r.prepared.reach(agent), nil
}

func notYourAgentMessage(agent revisions.Assignee) string {
	switch agent.Kind {
	case revisions.AssignA2A:
		return "this thread's agent is an A2A agent you may not run; mention your own agent or @observer to ask, the message was saved without a run"
	case assignCustom:
		return "this thread's agent is a custom agent you may not run now; mention your own agent or @observer to ask, the message was saved without a run"
	}
	return "this thread's agent is someone else's connected agent; mention your own agent or @observer to ask, the message was saved without a run"
}

func (r *ask) hook(q *dbsqlc.Queries, thread Thread, message Message) error {
	if err := r.startOrRefuse(q, thread, message); err != nil {
		return err
	}
	return r.storeRefusal(q, message)
}

func (r *ask) startOrRefuse(q *dbsqlc.Queries, thread Thread, message Message) error {
	state := thread.recipientState()
	mentions, rows, err := r.mentionsOf(q, message.Body)
	if err != nil {
		return err
	}
	recipient, err := recipientOf(state, mentions, r.to, r.asks.queue.BuiltIn(r.ctx))
	if err != nil {
		return err
	}
	if recipient.Unavailable {
		r.asked = true
		denied, err := r.runAllowed()
		if err != nil {
			return err
		}
		r.refusal = denied
		if denied == nil {
			r.refusal = &RunRefusal{Code: RefusalAgentUnavailable, Message: revisions.ErrUnavailable.Error()}
		}
		return nil
	}
	if recipient.Agent == nil {
		return r.setSticky(q, thread, state, recipient)
	}
	r.asked = true
	if len(mentions.Agents()) == 0 {
		if stopped, err := r.stopsAtUnreachableAgent(q, thread, *recipient.Agent); stopped || err != nil {
			return err
		}
	}
	if err := r.setSticky(q, thread, state, recipient); err != nil {
		return err
	}
	denied, err := r.runAllowed()
	if err != nil || denied != nil {
		r.refusal = denied
		return err
	}
	return r.answerOrEnqueue(q, thread, message, *recipient.Agent, promptOf(message.Body, mentions.Agents(), rows))
}

func (r *ask) answerOrEnqueue(q *dbsqlc.Queries, thread Thread, message Message, agent revisions.Assignee, prompt string) error {
	if answered, err := r.answerAsked(q, message, agent, prompt); answered || err != nil {
		return err
	}
	row, err := r.enqueue(q, thread, message, agent, prompt)
	if refusal := startRefusal(err); refusal != nil {
		r.refusal = refusal
		return nil
	}
	if err != nil {
		return err
	}
	r.queuedRun = &StartedRun{ID: row.ID.String(), Status: row.Status, AssignedKind: row.AssignedKind}
	return nil
}

func (r *ask) stopsAtUnreachableAgent(q *dbsqlc.Queries, thread Thread, agent revisions.Assignee) (bool, error) {
	reached, err := r.reachOf(q, agent)
	switch {
	case err != nil:
		return true, err
	case reached == reachGone:
		r.refusal = &RunRefusal{Code: RefusalAgentUnavailable, Message: revisions.ErrAssigneeUnavailable.Error()}
		return true, r.writeSticky(q, thread, nil, false)
	case reached == reachNotYours:
		r.refusal = &RunRefusal{Code: RefusalNotYourAgent, Message: notYourAgentMessage(agent)}
		return true, nil
	}
	return false, nil
}

func (r *ask) setSticky(q *dbsqlc.Queries, thread Thread, state threadAgent, recipient Recipient) error {
	switch recipient.Sticky {
	case stickyOff:
		if !state.allows(AgentTurnOff) {
			return nil
		}
		if state.Agent != nil && state.Agent.Kind != revisions.AssignBuiltin && !state.Agent.ID.Valid {
			return r.writeSticky(q, thread, nil, false)
		}
		return r.writeSticky(q, thread, state.Agent, true)
	case stickyFollow:
		if state.Agent != nil && *state.Agent == *recipient.Agent && !state.Off {
			return nil
		}
		return r.writeSticky(q, thread, recipient.Agent, false)
	}
	return nil
}

func (r *ask) writeSticky(q *dbsqlc.Queries, thread Thread, agent *revisions.Assignee, off bool) error {
	threadID, err := db.ParseUUID(thread.ID)
	if err != nil {
		return fmt.Errorf("thread id: %w", err)
	}
	params := dbsqlc.SetThreadRootAgentParams{ID: threadID, AgentOff: off}
	if agent != nil {
		params.AgentKind = pgtype.Text{String: string(agent.Kind), Valid: true}
		params.AgentID = agent.ID
	}
	if err := writeAgent(r.ctx, q, params); err != nil {
		return fmt.Errorf("set the thread's agent: %w", err)
	}
	cols, err := actorOf(r.ctx, r.by).Columns()
	if err != nil {
		return err
	}
	target := audit.Target{Kind: "thread", ID: thread.ID}
	switch r.sc.target.Kind {
	case KindDashboard:
		target.DashboardID = uuid.NullUUID{UUID: r.sc.target.ID.Bytes, Valid: true}
	case KindObservation:
		target.ObservationID = uuid.NullUUID{UUID: r.sc.target.ID.Bytes, Valid: true}
	}
	return audit.Record(r.ctx, q, audit.Event{Action: actionThreadAgentSet, Target: target, Thread: uuid.NullUUID{UUID: threadID.Bytes, Valid: true}, By: cols.AuditBy()})
}

func promptOf(body string, agents []Mention, rows agentRows) string {
	if len(agents) != 1 {
		return body
	}
	if cut := withoutMention(body, agents[0], rows); cut != "" {
		return cut
	}
	return body
}

func startRefusal(err error) *RunRefusal {
	if errors.Is(err, errA2AUnavailable) || errors.Is(err, revisions.ErrAssigneeUnavailable) {
		return &RunRefusal{Code: RefusalAgentUnavailable, Message: revisions.ErrAssigneeUnavailable.Error()}
	}
	var refusal *revisions.AgentRefusal
	if errors.As(err, &refusal) {
		return &RunRefusal{Code: refusal.Code, Message: refusal.Message}
	}
	if code, ok := revisions.ChoiceCode(err); ok {
		return &RunRefusal{Code: code, Message: err.Error()}
	}
	return capRefusal(err)
}

func capRefusal(err error) *RunRefusal {
	if errors.Is(err, revisions.ErrTooManyRevisions) || errors.Is(err, revisions.ErrTooManyRequests) || errors.Is(err, revisions.ErrAgentBusy) {
		return &RunRefusal{Code: RefusalTooManyRuns, Message: err.Error()}
	}
	return nil
}

func (r *ask) enqueue(q *dbsqlc.Queries, thread Thread, message Message, agent revisions.Assignee, prompt string) (revisions.Run, error) {
	ctx, err := r.prepared.contextFor(r.ctx, agent)
	if err != nil {
		return revisions.Run{}, err
	}
	asked, err := askedIn(thread, message)
	if err != nil {
		return revisions.Run{}, err
	}
	place, err := placeOfAsk(r.ctx, q, asked)
	if err != nil {
		return revisions.Run{}, err
	}
	if agent.Kind == assignCustom {
		agent = revisions.Assignee{Kind: revisions.AssignBuiltin}
	}
	params := revisions.InvestigateParams{
		Prompt:          prompt,
		By:              r.by,
		Assignee:        agent,
		Trigger:         triggerMention,
		ThreadMessageID: asked.message,
		Point:           asked.point,
		Ask:             true,
		Place:           place,
	}
	switch thread.Target.Kind {
	case KindDashboard:
		params.DashboardID, params.PanelID = thread.Target.ID, thread.PanelID
	case KindObservation:
		params.ObservationID = thread.Target.ID
	default:
		return revisions.Run{}, fmt.Errorf("start a run on a %s thread", thread.Target.Kind)
	}
	return r.asks.queue.EnqueueAssignedInvestigate(ctx, q, params)
}

func placeOfAsk(ctx context.Context, q *dbsqlc.Queries, asked askContext) (revisions.ThreadPlace, error) {
	home, err := homeOf(ctx, q, asked.thread)
	if err != nil {
		return revisions.ThreadPlace{}, err
	}
	return revisions.ThreadPlace{Conversation: home.conversation, Message: asked.message, Thread: home.root}, nil
}

type askContext struct {
	thread, message pgtype.UUID
	point           revisions.Point
}

func askedIn(thread Thread, message Message) (askContext, error) {
	threadID, err := db.ParseUUID(thread.ID)
	if err != nil {
		return askContext{}, fmt.Errorf("thread id: %w", err)
	}
	messageID, err := db.ParseUUID(message.ID)
	if err != nil {
		return askContext{}, fmt.Errorf("message id: %w", err)
	}
	point, err := pointOfMessage(thread, message)
	if err != nil {
		return askContext{}, err
	}
	return askContext{thread: threadID, message: messageID, point: point}, nil
}

func pointOfMessage(thread Thread, message Message) (revisions.Point, error) {
	var point revisions.Point
	blockID := thread.BlockID
	if message.BlockID != "" {
		blockID = message.BlockID
	}
	if thread.Anchor != nil && blockID == thread.BlockID {
		raw, err := json.Marshal(thread.Anchor)
		if err != nil {
			return point, fmt.Errorf("encode anchor: %w", err)
		}
		point.Anchor = raw
	}
	if blockID != "" {
		id, err := db.ParseUUID(blockID)
		if err != nil {
			return point, fmt.Errorf("block id: %w", err)
		}
		point.BlockID = id
	}
	return point, nil
}
