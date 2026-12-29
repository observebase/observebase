package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	inboxExcerptRunes = 200
	repairQuestion    = "a panel repair"
)

type objectRef struct {
	kind string
	id   string
}

type inboxData struct {
	Object      *struct{ Kind, ID string } `json:"object"`
	MessageID   string                     `json:"message_id"`
	Observation string                     `json:"observation_id"`
	Text        string                     `json:"text"`
}

func dataOf(e Event) inboxData {
	var d inboxData
	_ = json.Unmarshal(e.Data, &d)
	return d
}

func subjectOf(e Event) objectRef {
	d := dataOf(e)
	switch e.TargetKind {
	case "thread", "access_request":
		if d.Object != nil && d.Object.Kind != "annotation" && d.Object.Kind != "finding" {
			return objectRef{d.Object.Kind, d.Object.ID}
		}
	case "dashboard", "observation", "proposal":
		return objectRef{e.TargetKind, e.TargetID}
	case "custom_agent":
		return objectRef{"observation", d.Observation}
	}
	if e.DashboardID != "" {
		return objectRef{"dashboard", e.DashboardID}
	}
	return objectRef{}
}

func uuidsOf(ids map[string]bool) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for id := range ids {
		if u, err := db.ParseUUID(id); err == nil {
			out = append(out, u)
		}
	}
	return out
}

func quotesRun(item InboxItem) bool {
	return item.Reason == ReasonRunFailed || item.Reason == ReasonQuestion
}

type inboxTexts struct {
	titles    map[objectRef]string
	bodies    map[string]string
	questions map[string]string
	prompts   map[string]string
	asked     map[string]string
	subjects  map[string]objectRef
	failures  map[string]string
	closes    map[string]string
	notes     map[string]string
	sources   map[string]string
	waiting   map[string]string
}

func (t inboxTexts) subjectOf(item InboxItem) objectRef {
	if ref, ok := t.subjects[item.TargetID]; ok && quotesRun(item) {
		return ref
	}
	return subjectOf(item.Event)
}

func (t inboxTexts) runQuestion(run string) string {
	if repairprompt.Is(t.prompts[run]) {
		return repairQuestion
	}
	text := t.prompts[run]
	if message, ok := t.asked[run]; ok {
		text = t.bodies[message]
	}
	return usertext.ShortTitle(plainMentions(text))
}

func (t inboxTexts) excerptOf(item InboxItem) string {
	switch {
	case item.Type == TypeThreadMentioned || item.Type == TypeThreadReplied:
		return Excerpt(t.bodies[dataOf(item.Event).MessageID], inboxExcerptRunes)
	case item.Reason == ReasonQuestion:
		first, _, _ := strings.Cut(t.waiting[item.TargetID], "\n")
		return Excerpt(first, inboxExcerptRunes)
	case quotesRun(item):
		return Excerpt(t.failures[item.TargetID], inboxExcerptRunes)
	case item.Reason == ReasonProposalClosed:
		return Excerpt(t.closes[item.TargetID], inboxExcerptRunes)
	case item.Reason == ReasonAccessRequest, item.Reason == ReasonDatasourceAccess:
		return Excerpt(t.notes[item.TargetID], inboxExcerptRunes)
	case item.Reason == ReasonCustomAgentWake, item.Reason == ReasonCustomAgentFound:
		return Excerpt(dataOf(item.Event).Text, inboxExcerptRunes)
	}
	return ""
}

type inboxPlace struct {
	chat   string
	thread string
}

func (s *Store) inboxPlaces(ctx context.Context, a folders.Audience, items []InboxItem) (map[string]inboxPlace, error) {
	threads, runs := map[string]bool{}, map[string]bool{}
	for _, item := range items {
		switch item.Type {
		case TypeThreadMentioned, TypeThreadReplied:
			threads[item.TargetID] = true
		case TypeRunFailed, TypeRunSucceeded, TypeRunInputRequested:
			runs[item.TargetID] = true
		}
	}
	rows, err := s.db.Queries().InboxPlaces(ctx, dbsqlc.InboxPlacesParams{ThreadIds: uuidsOf(threads), RunIds: uuidsOf(runs), ReaderID: a.ReaderID})
	if err != nil {
		return nil, fmt.Errorf("list inbox places: %w", err)
	}
	places := make(map[string]inboxPlace, len(rows))
	for _, r := range rows {
		place := inboxPlace{chat: r.ConversationID.String()}
		if r.ThreadID.Valid {
			place.thread = r.ThreadID.String()
		}
		places[r.ID.String()] = place
	}
	return places, nil
}

func (s *Store) describeInbox(ctx context.Context, a folders.Audience, items []InboxItem) error {
	places, err := s.inboxPlaces(ctx, a, items)
	if err != nil {
		return err
	}
	texts, err := s.loadInboxTexts(ctx, a, items)
	if err != nil {
		return err
	}
	for i := range items {
		item := &items[i]
		item.TargetTitle = texts.titles[texts.subjectOf(*item)]
		if item.Reason == ReasonDatasourceAccess {
			item.TargetTitle = texts.sources[item.TargetID]
		}
		item.Excerpt = texts.excerptOf(*item)
		item.ChatID, item.ThreadID = places[item.TargetID].chat, places[item.TargetID].thread
		switch {
		case item.Type == TypeThreadReplied:
			item.Question = usertext.ShortTitle(plainMentions(texts.questions[dataOf(item.Event).MessageID]))
		case quotesRun(*item):
			item.Question = texts.runQuestion(item.TargetID)
		}
	}
	return nil
}

type inboxRefs struct {
	byKind   map[string]map[string]bool
	messages map[string]bool
	runs     map[string]bool
	closed   map[string]bool
	requests map[string]bool
	reads    map[string]bool
	waiting  map[string]bool
}

func inboxRefsOf(items []InboxItem) inboxRefs {
	refs := inboxRefs{
		byKind:   map[string]map[string]bool{"dashboard": {}, "observation": {}, "proposal": {}},
		messages: map[string]bool{},
		runs:     map[string]bool{},
		closed:   map[string]bool{},
		requests: map[string]bool{},
		reads:    map[string]bool{},
		waiting:  map[string]bool{},
	}
	for _, item := range items {
		if ref := subjectOf(item.Event); refs.byKind[ref.kind] != nil {
			refs.byKind[ref.kind][ref.id] = true
		}
		if id := dataOf(item.Event).MessageID; id != "" && (item.Type == TypeThreadMentioned || item.Type == TypeThreadReplied) {
			refs.messages[id] = true
		}
		if quotesRun(item) {
			refs.runs[item.TargetID] = true
		}
		if item.Reason == ReasonQuestion {
			refs.waiting[item.TargetID] = true
		}
		if item.Reason == ReasonProposalClosed {
			refs.closed[item.TargetID] = true
		}
		if item.Reason == ReasonAccessRequest {
			refs.requests[item.TargetID] = true
		}
		if item.Reason == ReasonDatasourceAccess {
			refs.reads[item.TargetID] = true
		}
	}
	return refs
}

func (t inboxTexts) addRuns(rows []dbsqlc.InboxRunTextsRow, refs inboxRefs) {
	for _, r := range rows {
		id := r.ID.String()
		t.failures[id] = r.Error
		t.prompts[id] = r.Prompt
		switch {
		case r.ThreadMessageID.Valid:
			t.asked[id] = r.ThreadMessageID.String()
			refs.messages[r.ThreadMessageID.String()] = true
		case r.Trigger == "mention":
			t.asked[id] = ""
		}
		switch {
		case r.DashboardID.Valid:
			t.subjects[id] = objectRef{"dashboard", r.DashboardID.String()}
		case r.SubjectObservationID.Valid:
			t.subjects[id] = objectRef{"observation", r.SubjectObservationID.String()}
		case r.ObservationID.Valid:
			t.subjects[id] = objectRef{"observation", r.ObservationID.String()}
		}
		if ref, ok := t.subjects[id]; ok {
			refs.byKind[ref.kind][ref.id] = true
		}
	}
}

func (t inboxTexts) addThreads(rows []dbsqlc.InboxThreadTextsRow) {
	for _, r := range rows {
		id := r.ID.String()
		t.bodies[id] = r.Body
		if r.Answer.Valid {
			t.bodies[id] = usertext.FirstLine(r.Answer.String)
		}
		if r.Question.Valid {
			t.questions[id] = r.Question.String
		}
	}
}

func (s *Store) loadInboxTexts(ctx context.Context, a folders.Audience, items []InboxItem) (inboxTexts, error) {
	q := s.db.Queries()
	refs := inboxRefsOf(items)
	byKind, messages, runs, closed := refs.byKind, refs.messages, refs.runs, refs.closed
	texts := inboxTexts{titles: map[objectRef]string{}, bodies: map[string]string{}, questions: map[string]string{}, prompts: map[string]string{}, asked: map[string]string{}, subjects: map[string]objectRef{}, failures: map[string]string{}, closes: map[string]string{}, notes: map[string]string{}, sources: map[string]string{}, waiting: map[string]string{}}
	runRows, err := q.InboxRunTexts(ctx, uuidsOf(runs))
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox runs: %w", err)
	}
	texts.addRuns(runRows, refs)
	titleRows, err := q.InboxObjectTitles(ctx, dbsqlc.InboxObjectTitlesParams{
		DashboardIds:   uuidsOf(byKind["dashboard"]),
		ObservationIds: uuidsOf(byKind["observation"]),
		ProposalIds:    uuidsOf(byKind["proposal"]),
		ReadsPrivate:   a.ReadsPrivate,
		Folders:        visibleFolders(a),
	})
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox titles: %w", err)
	}
	for _, r := range titleRows {
		texts.titles[objectRef{r.Kind, r.ID.String()}] = r.Title
	}
	threadRows, err := q.InboxThreadTexts(ctx, dbsqlc.InboxThreadTextsParams{Ids: uuidsOf(messages), ReadsPrivate: a.ReadsPrivate, Folders: visibleFolders(a)})
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox thread texts: %w", err)
	}
	texts.addThreads(threadRows)
	questionRows, err := q.InboxAgentQuestions(ctx, dbsqlc.InboxAgentQuestionsParams{RunIds: uuidsOf(refs.waiting), ReaderID: a.ReaderID, ReadsPrivate: a.ReadsPrivate, Folders: visibleFolders(a)})
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox questions: %w", err)
	}
	for _, r := range questionRows {
		texts.waiting[r.RunID.String()] = r.Body
	}
	closeRows, err := q.InboxProposalCloseReasons(ctx, uuidsOf(closed))
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox proposal close reasons: %w", err)
	}
	for _, r := range closeRows {
		texts.closes[r.ID.String()] = r.CloseReason
	}
	noteRows, err := q.InboxAccessRequestNotes(ctx, uuidsOf(refs.requests))
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox access request notes: %w", err)
	}
	for _, r := range noteRows {
		texts.notes[r.ID.String()] = r.Note
	}
	readRows, err := q.InboxDatasourceAccessTexts(ctx, uuidsOf(refs.reads))
	if err != nil {
		return inboxTexts{}, fmt.Errorf("list inbox datasource access requests: %w", err)
	}
	for _, r := range readRows {
		texts.notes[r.ID.String()] = r.Note
		texts.sources[r.ID.String()] = r.DatasourceName
	}
	return texts, nil
}
