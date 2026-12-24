package audit

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
)

type ProblemKind string

const (
	EventEdited       ProblemKind = "event_edited"
	EventInserted     ProblemKind = "event_inserted"
	EventMissing      ProblemKind = "event_missing"
	RecordChanged     ProblemKind = "record_changed"
	KeyUnknown        ProblemKind = "key_unknown"
	CheckpointMissing ProblemKind = "checkpoint_missing"
)

type Problem struct {
	Kind       ProblemKind
	Checkpoint int64
	EventID    uuid.UUID
	OccurredAt time.Time
}

func (p Problem) String() string {
	event := fmt.Sprintf("event %s of %s", p.EventID, stamp(p.OccurredAt))
	switch p.Kind {
	case EventEdited:
		return event + " was edited after it was recorded"
	case EventInserted:
		return event + " was inserted among events that were already recorded"
	case EventMissing:
		return event + " was deleted, and retention doesn't explain it"
	case KeyUnknown:
		return fmt.Sprintf("checkpoint %d was signed with a key that the key file doesn't hold", p.Checkpoint)
	case CheckpointMissing:
		return fmt.Sprintf("the saved checkpoint %d is gone from the record or has another hash", p.Checkpoint)
	case RecordChanged:
		detail := fmt.Sprintf("the record itself was changed at checkpoint %d", p.Checkpoint)
		if p.EventID != uuid.Nil {
			detail += "; the first difference is at " + event
		}
		return detail
	}
	return string(p.Kind)
}

type Period struct {
	From time.Time
	To   time.Time
}

func (p Period) open() bool { return p.To.IsZero() }

func withPeriod(periods []Period, p Period) []Period {
	for len(periods) > 0 {
		last := periods[len(periods)-1]
		if last.To.Before(p.From) {
			break
		}
		if last.From.Before(p.From) {
			p.From = last.From
		}
		periods = periods[:len(periods)-1]
	}
	return append(periods, p)
}

type Report struct {
	Events        int64
	Checkpoints   int64
	Dropped       int64
	DroppedBefore time.Time
	Unrecorded    int
	Late          []Period
	Latest        *Checkpoint
	Problem       *Problem
}

type SavedCheckpoint struct {
	Number int64
	Hash   Hash
}

func (c Checkpoint) Saved() string { return fmt.Sprintf("%d:%s", c.Number, c.Hash) }

func ParseSavedCheckpoint(s string) (SavedCheckpoint, error) {
	number, digest, _ := strings.Cut(strings.TrimSpace(s), ":")
	n, err := strconv.ParseInt(number, 10, 64)
	raw, hexErr := hex.DecodeString(digest)
	if err != nil || hexErr != nil || n < 1 || len(raw) != len(Hash{}) {
		return SavedCheckpoint{}, errors.New("a saved checkpoint is its number, a colon and its hash of 64 hexadecimal digits")
	}
	return SavedCheckpoint{Number: n, Hash: Hash(raw)}, nil
}

type pager[T any] struct {
	fetch func(last *T) ([]T, error)
	page  []T
	last  *T
	ended bool
}

func (p *pager[T]) peek() (*T, error) {
	if len(p.page) == 0 && !p.ended {
		page, err := p.fetch(p.last)
		if err != nil {
			return nil, err
		}
		p.page, p.ended = page, len(page) == 0
	}
	if p.ended {
		return nil, nil
	}
	return &p.page[0], nil
}

func (p *pager[T]) take() {
	p.last, p.page = &p.page[0], p.page[1:]
}

type verification struct {
	*Record
	ctx         context.Context
	checkpoints *pager[Checkpoint]
	links       *pager[link]
	events      *pager[extension.AuditEvent]
	report      Report
	first       *Problem
}

func (r *Record) Verify(ctx context.Context, saved *SavedCheckpoint) (Report, error) {
	if r.keys == nil {
		return Report{}, ErrNoKey
	}
	latest, found, err := only(read(ctx, r.db, scanCheckpoint, selectCheckpoints+` ORDER BY number DESC LIMIT 1`))
	if err != nil {
		return Report{}, err
	}
	v := &verification{Record: r, ctx: ctx}
	if found {
		v.report.Latest = &latest
		if v.report.Problem, err = v.run(latest); err != nil {
			return Report{}, err
		}
	}
	if v.report.Problem == nil && saved != nil {
		if v.report.Problem, err = v.compare(*saved); err != nil {
			return Report{}, err
		}
	}
	return v.report, nil
}

func (v *verification) compare(saved SavedCheckpoint) (*Problem, error) {
	held, found, err := only(read(v.ctx, v.db, scanCheckpoint, selectCheckpoints+` WHERE number = $1`, saved.Number))
	if err != nil || found && held.Hash == saved.Hash {
		return nil, err
	}
	return &Problem{Kind: CheckpointMissing, Checkpoint: saved.Number}, nil
}

func (v *verification) run(latest Checkpoint) (*Problem, error) {
	end, found, err := only(read(v.ctx, v.db, scanLink, selectLinks+` WHERE n = $1`, latest.LastLink))
	if err != nil {
		return nil, err
	}
	if !found {
		return &Problem{Kind: RecordChanged, Checkpoint: latest.Number}, nil
	}
	v.checkpoints = &pager[Checkpoint]{fetch: v.checkpointsAfter(latest.Number)}
	v.links = &pager[link]{fetch: v.linksAfter(latest.LastLink)}
	v.events = &pager[extension.AuditEvent]{fetch: v.eventsAfter(end.At)}
	previous := Checkpoint{Hash: emptyChain}
	for previous.Number < latest.Number {
		c, err := v.checkpoints.peek()
		if err != nil {
			return nil, err
		}
		if c == nil || c.Number != previous.Number+1 {
			return &Problem{Kind: RecordChanged, Checkpoint: previous.Number + 1}, nil
		}
		v.checkpoints.take()
		problem, err := v.segment(previous, *c)
		if problem != nil || err != nil {
			return problem, err
		}
		if !c.LateSince.IsZero() {
			v.report.Late = withPeriod(v.report.Late, Period{From: c.LateSince, To: c.SignedAt})
		}
		previous = *c
		v.report.Checkpoints++
	}
	if v.now().Sub(latest.SignedAt) > lateAfter {
		v.report.Late = withPeriod(v.report.Late, Period{From: latest.SignedAt})
	}
	waiting, err := v.trail.Since(v.ctx, end.At, extension.MaxAuditEvents)
	v.report.Unrecorded = len(waiting)
	return nil, err
}

func (v *verification) segment(previous, c Checkpoint) (*Problem, error) {
	if !v.keys.knows(c.KeyID) {
		return &Problem{Kind: KeyUnknown, Checkpoint: c.Number}, nil
	}
	changed := &Problem{Kind: RecordChanged, Checkpoint: c.Number}
	if !v.keys.signed(c) || c.LastLink < previous.LastLink {
		return changed, nil
	}
	v.first = nil
	hash := previous.Hash
	for n := previous.LastLink + 1; n <= c.LastLink; n++ {
		l, err := v.links.peek()
		if err != nil {
			return nil, err
		}
		if l == nil || l.N != n {
			return changed, nil
		}
		v.links.take()
		hash = hash.next(*l)
		if err := v.match(*l); err != nil {
			return nil, err
		}
	}
	if hash != c.Hash {
		if v.first != nil {
			changed.EventID, changed.OccurredAt = v.first.EventID, v.first.OccurredAt
		}
		return changed, nil
	}
	if v.first != nil {
		v.first.Checkpoint = c.Number
	}
	return v.first, nil
}

func (v *verification) match(l link) error {
	for {
		e, err := v.events.peek()
		if err != nil {
			return err
		}
		if e == nil || after(e.At, l.At) {
			return v.absent(l)
		}
		v.events.take()
		if e.At != l.At {
			v.note(EventInserted, e.ID, e.OccurredAt)
			continue
		}
		v.report.Events++
		if !l.holds(*e) {
			v.note(EventEdited, l.EventID, l.OccurredAt)
		}
		return nil
	}
}

func after(a, b extension.AuditPosition) bool {
	return a.Xid > b.Xid || a.Xid == b.Xid && a.Seq > b.Seq
}

func (v *verification) absent(l link) error {
	if v.first != nil {
		return nil
	}
	if !l.OccurredAt.Before(v.report.DroppedBefore) {
		latest, found, err := only(read(v.ctx, v.db, scanCheckpoint, selectCheckpoints+` ORDER BY number DESC LIMIT 1`))
		if err != nil {
			return err
		}
		if found && v.keys.signed(latest) {
			v.report.DroppedBefore = latest.DroppedBefore
		}
	}
	if l.OccurredAt.Before(v.report.DroppedBefore) {
		v.report.Dropped++
		return nil
	}
	v.note(EventMissing, l.EventID, l.OccurredAt)
	return nil
}

func (v *verification) note(kind ProblemKind, event uuid.UUID, at time.Time) {
	if v.first == nil {
		v.first = &Problem{Kind: kind, EventID: event, OccurredAt: at}
	}
}

func (v *verification) checkpointsAfter(last int64) func(*Checkpoint) ([]Checkpoint, error) {
	return func(previous *Checkpoint) ([]Checkpoint, error) {
		var number int64
		if previous != nil {
			number = previous.Number
		}
		return read(v.ctx, v.db, scanCheckpoint, selectCheckpoints+` WHERE number > $1 AND number <= $2 ORDER BY number LIMIT $3`, number, last, extension.MaxAuditEvents)
	}
}

func (v *verification) linksAfter(last int64) func(*link) ([]link, error) {
	return func(previous *link) ([]link, error) {
		var n int64
		if previous != nil {
			n = previous.N
		}
		return read(v.ctx, v.db, scanLink, selectLinks+` WHERE n > $1 AND n <= $2 ORDER BY n LIMIT $3`, n, last, extension.MaxAuditEvents)
	}
}

func (v *verification) eventsAfter(end extension.AuditPosition) func(*extension.AuditEvent) ([]extension.AuditEvent, error) {
	return func(previous *extension.AuditEvent) ([]extension.AuditEvent, error) {
		var from extension.AuditPosition
		if previous != nil {
			from = previous.At
		}
		page, err := v.trail.Between(v.ctx, from, end, extension.MaxAuditEvents)
		if err != nil || len(page) < extension.MaxAuditEvents {
			return page, err
		}
		return withoutSplitPosition(page), nil
	}
}

func withoutSplitPosition(page []extension.AuditEvent) []extension.AuditEvent {
	last := page[len(page)-1].At
	if cut := slices.IndexFunc(page, func(e extension.AuditEvent) bool { return e.At == last }); cut > 0 {
		return page[:cut]
	}
	return page
}
