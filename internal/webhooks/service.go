package webhooks

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/paging"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

type Deps struct {
	DB         *db.DB
	Activity   *activity.Store
	Principals Principals
	Domains    egress.Allowlist
	Private    egress.PrivateTargets
	Sender     Sender
	Key        sealed.Sealer
	Logger     *slog.Logger
}

type Service struct {
	db         *db.DB
	activity   *activity.Store
	source     source
	principals Principals
	domains    egress.Allowlist
	mayReach   func(context.Context, string, egress.Saving) (bool, error)
	sender     Sender
	key        sealed.Sealer
	logger     *slog.Logger
}

func NewService(d Deps) *Service {
	return &Service{db: d.DB, activity: d.Activity, source: source{store: d.Activity}, principals: d.Principals, domains: d.Domains, mayReach: d.Private.Grant, sender: d.Sender, key: sealed.OrUnset(d.Key), logger: d.Logger}
}

type Input struct {
	Name         string
	URL          string
	Format       string
	EventTypes   []string
	AssignedTo   string
	AllowPrivate bool
}

type Patch struct {
	Name         *string
	URL          *string
	Format       *string
	EventTypes   *[]string
	AssignedTo   *string
	AllowPrivate *bool
	Enabled      *bool
	Owner        *string
}

type Created struct {
	Webhook Webhook
	Secret  string
}

type Delivery struct {
	ID          int64
	DeliveryID  string
	EventType   string
	ActivitySeq *int64
	AttemptedAt time.Time
	DurationMs  int
	StatusCode  *int
	Outcome     string
	ErrorCode   string
}

func deliveryOf(row dbsqlc.WebhookDelivery) Delivery {
	d := Delivery{
		ID:          row.ID,
		DeliveryID:  row.DeliveryID,
		EventType:   row.EventType,
		AttemptedAt: row.AttemptedAt.Time.UTC(),
		DurationMs:  int(row.DurationMs),
		Outcome:     row.Outcome,
		ErrorCode:   row.ErrorCode.String,
	}
	if row.ActivitySeq.Valid {
		d.ActivitySeq = &row.ActivitySeq.Int64
	}
	if row.StatusCode.Valid {
		status := int(row.StatusCode.Int32)
		d.StatusCode = &status
	}
	return d
}

func deliveryParams(webhookID pgtype.UUID, deliveryID, eventType string, activitySeq pgtype.Int8, a attempt) dbsqlc.InsertWebhookDeliveryParams {
	return dbsqlc.InsertWebhookDeliveryParams{
		WebhookID:   webhookID,
		DeliveryID:  deliveryID,
		EventType:   eventType,
		ActivitySeq: activitySeq,
		DurationMs:  httpapi.Int32(int(min(a.duration.Milliseconds(), 1<<30))),
		StatusCode:  pgtype.Int4{Int32: httpapi.Int32(a.status), Valid: a.status > 0},
		Outcome:     a.outcome,
		ErrorCode:   pgtype.Text{String: a.errorCode, Valid: a.errorCode != ""},
	}
}

func newID() pgtype.UUID {
	var id pgtype.UUID
	_, _ = rand.Read(id.Bytes[:])
	id.Bytes[6] = id.Bytes[6]&0x0f | 0x40
	id.Bytes[8] = id.Bytes[8]&0x3f | 0x80
	id.Valid = true
	return id
}

func owner(by auth.Principal) (kind string, id pgtype.UUID, err error) {
	id, err = db.ParseUUID(by.ID)
	if err != nil {
		return "", pgtype.UUID{}, fmt.Errorf("webhook owner id: %w", err)
	}
	return string(by.Kind), id, nil
}

func (s *Service) checkHost(ctx context.Context, host string) error {
	list, err := s.domains.Allowed(ctx)
	if err != nil {
		return fmt.Errorf("read outbound allowlist: %w", err)
	}
	if !list.Allows(host) {
		return &egress.HostError{Host: host, Err: egress.ErrNotAllowed}
	}
	return nil
}

func (s *Service) grant(ctx context.Context, by auth.Principal, host string, allowPrivate bool, saving egress.Saving) (bool, error) {
	if !allowPrivate {
		return false, nil
	}
	saving.BySuperuser = by.Superuser()
	return s.mayReach(ctx, host, saving)
}

func (s *Service) lockAllowedHost(ctx context.Context, q *dbsqlc.Queries, host string) error {
	if err := egress.LockAllowlist(ctx, q); err != nil {
		return err
	}
	return s.checkHost(ctx, host)
}

type cleanedInput struct {
	name, address, host, format string
	types                       []string
	assignedTo                  pgtype.Text
}

func cleanInput(in Input) (cleanedInput, error) {
	name, err := cleanName(in.Name)
	if err != nil {
		return cleanedInput{}, err
	}
	address, host, err := cleanURL(in.URL, in.AllowPrivate)
	if err != nil {
		return cleanedInput{}, err
	}
	format, err := cleanFormat(cmp.Or(in.Format, FormatGeneric))
	if err != nil {
		return cleanedInput{}, err
	}
	types, err := cleanEventTypes(in.EventTypes)
	if err != nil {
		return cleanedInput{}, err
	}
	assignedTo, err := optionalAssignedTo(in.AssignedTo)
	if err != nil {
		return cleanedInput{}, err
	}
	return cleanedInput{name: name, address: address, host: host, format: format, types: types, assignedTo: assignedTo}, nil
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in Input) (Created, error) {
	clean, err := cleanInput(in)
	if err != nil {
		return Created{}, err
	}
	if !s.key.Set() {
		return Created{}, ErrNoSecretKey
	}
	ownerKind, ownerID, err := owner(by)
	if err != nil {
		return Created{}, err
	}
	granted, err := s.grant(ctx, by, clean.host, in.AllowPrivate, egress.Saving{})
	if err != nil {
		return Created{}, err
	}
	secret, err := newSecret()
	if err != nil {
		return Created{}, err
	}
	id := newID()
	ciphertext, err := sealSecret(ctx, s.key, id, secret)
	if err != nil {
		return Created{}, err
	}
	var created Webhook
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := s.lockAllowedHost(ctx, q, clean.host); err != nil {
			return err
		}
		if err := checkAssignedExists(ctx, q, clean.assignedTo); err != nil {
			return err
		}
		if err := checkRoom(ctx, q); err != nil {
			return err
		}
		seq, err := recordCreated(ctx, q, by, id, recordedWebhook{Name: clean.name, Host: clean.host, EventTypes: clean.types, AssignedTo: clean.assignedTo.String, AllowPrivate: in.AllowPrivate})
		if err != nil {
			return err
		}
		xid, err := q.ActivityXid(ctx, seq)
		if err != nil {
			return err
		}
		if _, err := q.InsertWebhook(ctx, dbsqlc.InsertWebhookParams{
			ID: id, Name: clean.name, Url: clean.address, Format: clean.format, SecretCiphertext: ciphertext, EventTypes: clean.types, AssignedTo: clean.assignedTo, AllowPrivate: in.AllowPrivate, PrivateGranted: granted,
			OwnerKind: ownerKind, OwnerID: ownerID,
			CursorXid: xid, CursorSeq: seq,
		}); err != nil {
			return err
		}
		created, err = view(ctx, q, id)
		return err
	})
	if err != nil {
		return Created{}, wrapStore("create webhook", err)
	}
	s.logger.InfoContext(ctx, "webhook created", slog.String("webhook_id", created.ID), slog.String("actor_id", by.ID))
	return Created{Webhook: created, Secret: secret}, nil
}

func checkRoom(ctx context.Context, q *dbsqlc.Queries) error {
	if err := q.LockWebhooks(ctx, workspace.LockKey(ctx, "webhooks")); err != nil {
		return err
	}
	count, err := q.CountWebhooks(ctx)
	if err != nil {
		return err
	}
	if count >= maxWebhooks {
		return ErrTooMany
	}
	return nil
}

func view(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Webhook, error) {
	row, err := q.GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if err != nil {
		return Webhook{}, err
	}
	return webhookOf(row), nil
}

func wrapStore(action string, err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrTooMany), errors.Is(err, ErrNothingToSkip), errors.Is(err, ErrBusy), errors.Is(err, ErrChanged), errors.Is(err, context.Canceled):
		return err
	}
	return fmt.Errorf("%s: %w", action, err)
}

func (s *Service) Page(ctx context.Context, w paging.Window) ([]Webhook, int, error) {
	q := s.db.Queries()
	lim, offset := db.LimitOffset(w)
	rows, err := q.ListWebhooks(ctx, dbsqlc.ListWebhooksParams{Lim: lim, RowOffset: offset})
	if err != nil {
		return nil, 0, fmt.Errorf("list webhooks: %w", err)
	}
	total, err := q.CountWebhooks(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("count webhooks: %w", err)
	}
	out := make([]Webhook, 0, len(rows))
	for _, r := range rows {
		w := webhookOf(dbsqlc.GetWebhookRow(r))
		if w.ConsecutiveFailures > 0 {
			w.Waiting = s.waiting(ctx, watching{ownerKind: r.OwnerKind, ownerID: r.OwnerID.String(), types: r.EventTypes, assignedTo: r.AssignedTo, from: w.at})
		}
		out = append(out, w)
	}
	return out, int(total), nil
}

type watching struct {
	ownerKind, ownerID string
	types              []string
	assignedTo         pgtype.Text
	from               cursor
}

var pendingPages = 50

func (s *Service) pending(ctx context.Context, w watching, limit int) (kept []activity.Event, capped bool, err error) {
	owner, err := s.principals.Principal(ctx, auth.PrincipalKind(w.ownerKind), w.ownerID)
	if err != nil {
		return nil, false, err
	}
	audience, err := s.source.audience(ctx, owner)
	if err != nil {
		return nil, false, err
	}
	readSize := limit
	if w.assignedTo.Valid {
		readSize = max(limit, pageSize)
	}
	from := w.from
	for pages := 0; len(kept) < limit; pages++ {
		if pages == pendingPages {
			return kept, true, nil
		}
		page, to, err := s.source.unexpired(ctx, audience, w.types, time.Now(), from, readSize)
		if err != nil {
			return nil, false, err
		}
		matching, err := keepAssigned(ctx, s.db.Queries(), w.assignedTo, page)
		if err != nil {
			return nil, false, err
		}
		kept = append(kept, matching...)
		if len(page) < readSize {
			break
		}
		from = to
	}
	return kept[:min(len(kept), limit)], false, nil
}

func (s *Service) waiting(ctx context.Context, w watching) *Waiting {
	page, capped, err := s.pending(ctx, w, maxWaitingCount+1)
	if err != nil {
		return nil
	}
	return &Waiting{Count: min(len(page), maxWaitingCount), More: len(page) > maxWaitingCount || capped}
}

func skipRefusal(row dbsqlc.Webhook, leased bool) error {
	switch {
	case stateOf(!row.DisabledAt.Valid, int(row.ConsecutiveFailures)) != StateRetrying:
		return ErrNothingToSkip
	case leased:
		return ErrBusy
	}
	return nil
}

func (s *Service) SkipEvent(ctx context.Context, by auth.Principal, id pgtype.UUID) (skipped Delivery, updated Webhook, err error) {
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		locked, err := q.GetWebhookForSkip(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		row := locked.Webhook
		if err := skipRefusal(row, locked.Leased); err != nil {
			return err
		}
		page, _, err := s.pending(ctx, watching{ownerKind: row.OwnerKind, ownerID: row.OwnerID.String(), types: row.EventTypes, assignedTo: row.AssignedTo, from: cursor{xid: row.CursorXid.Uint64, seq: row.CursorSeq}}, 1)
		if errors.Is(err, auth.ErrPrincipalGone) || (err == nil && len(page) == 0) {
			return ErrNothingToSkip
		}
		if err != nil {
			return err
		}
		e := page[0]
		stored, err := q.InsertWebhookDelivery(ctx, deliveryParams(id, deliveryIDOf(id.String(), e), e.Type,
			pgtype.Int8{Int64: e.Seq, Valid: true}, attempt{outcome: outcomeSkipped, errorCode: errorSkippedByAdmin}))
		if err != nil {
			return err
		}
		at := cursorOf(e)
		if _, err := q.SkipWebhookEvent(ctx, dbsqlc.SkipWebhookEventParams{ID: id, CursorXid: pgtype.Uint64{Uint64: at.xid, Valid: true}, CursorSeq: at.seq}); err != nil {
			return err
		}
		skipped = deliveryOf(stored)
		updated, err = view(ctx, q, id)
		return err
	})
	if err != nil {
		return Delivery{}, Webhook{}, wrapStore("skip webhook event", err)
	}
	s.logger.InfoContext(ctx, "webhook event skipped", slog.String("webhook_id", updated.ID), slog.String("actor_id", by.ID), slog.String("event_type", skipped.EventType))
	return skipped, updated, nil
}

type cleanedPatch struct {
	name, address, host, format string
	types                       []string
	assignedTo                  *pgtype.Text
	allowPrivate, granted       bool
	enabled                     *bool
	takeOwnership               bool
}

func (c *cleanedPatch) setDestination(was destination, p Patch) error {
	if p.AllowPrivate != nil {
		c.allowPrivate = *p.AllowPrivate
	}
	if p.URL == nil && c.allowPrivate == was.allowPrivate {
		return nil
	}
	address := was.url
	if p.URL != nil {
		address = *p.URL
	}
	var err error
	c.address, c.host, err = cleanURL(address, c.allowPrivate)
	return err
}

func cleanPatch(was destination, p Patch) (cleanedPatch, error) {
	c := cleanedPatch{enabled: p.Enabled, allowPrivate: was.allowPrivate}
	var err error
	if p.Owner != nil {
		if *p.Owner != ownerMe {
			return cleanedPatch{}, &InvalidError{Message: `owner can only be "me"`}
		}
		c.takeOwnership = true
	}
	if p.Name != nil {
		if c.name, err = cleanName(*p.Name); err != nil {
			return cleanedPatch{}, err
		}
	}
	if err := c.setDestination(was, p); err != nil {
		return cleanedPatch{}, err
	}
	if p.Format != nil {
		if c.format, err = cleanFormat(*p.Format); err != nil {
			return cleanedPatch{}, err
		}
	}
	if p.EventTypes != nil {
		if c.types, err = cleanEventTypes(*p.EventTypes); err != nil {
			return cleanedPatch{}, err
		}
	}
	if p.AssignedTo != nil {
		assignedTo, err := optionalAssignedTo(*p.AssignedTo)
		if err != nil {
			return cleanedPatch{}, err
		}
		c.assignedTo = &assignedTo
	}
	return c, nil
}

func (c cleanedPatch) rehomes(current dbsqlc.Webhook) bool {
	reenablesOrphan := c.enabled != nil && *c.enabled && current.DisabledReason.String == ReasonOwner
	return c.takeOwnership || reenablesOrphan
}

func destinationOf(w dbsqlc.Webhook) destination {
	return destination{url: w.Url, allowPrivate: w.AllowPrivate, granted: w.PrivateGranted}
}

func (c cleanedPatch) moves(from destination) bool {
	return c.allowPrivate != from.allowPrivate || (c.address != "" && c.address != from.url)
}

func (c cleanedPatch) apply(current dbsqlc.Webhook, ownerKind string, ownerID pgtype.UUID, now time.Time) dbsqlc.UpdateWebhookParams {
	params := dbsqlc.UpdateWebhookParams{
		Name: cmp.Or(c.name, current.Name), Url: cmp.Or(c.address, current.Url), Format: cmp.Or(c.format, current.Format), EventTypes: current.EventTypes, AssignedTo: current.AssignedTo,
		AllowPrivate: c.allowPrivate, PrivateGranted: c.granted,
		OwnerKind: current.OwnerKind, OwnerID: current.OwnerID,
		ConsecutiveFailures: current.ConsecutiveFailures, DisabledAt: current.DisabledAt, DisabledReason: current.DisabledReason,
	}
	if c.rehomes(current) {
		params.OwnerKind, params.OwnerID = ownerKind, ownerID
	}
	if c.types != nil {
		params.EventTypes = c.types
	}
	if c.assignedTo != nil {
		params.AssignedTo = *c.assignedTo
	}
	if !slices.Equal(params.EventTypes, current.EventTypes) || params.AssignedTo != current.AssignedTo {
		params.DropsLease = true
	}
	enables := c.enabled != nil && *c.enabled
	if enables || c.moves(destinationOf(current)) {
		params.ConsecutiveFailures, params.DueNow = 0, true
		params.DropsLease = true
	}
	if enables {
		params.DisabledAt, params.DisabledReason = pgtype.Timestamptz{}, pgtype.Text{}
	}
	if c.enabled != nil && !*c.enabled && !current.DisabledAt.Valid {
		params.DisabledAt = pgtype.Timestamptz{Time: now, Valid: true}
		params.DisabledReason = pgtype.Text{String: ReasonManual, Valid: true}
	}
	return params
}

func (s *Service) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, p Patch) (Webhook, error) {
	ownerKind, ownerID, err := owner(by)
	if err != nil {
		return Webhook{}, err
	}
	read, err := s.db.Queries().GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("get webhook: %w", err)
	}
	was := destination{url: read.Url, allowPrivate: read.AllowPrivate, granted: read.PrivateGranted}
	cleaned, err := cleanPatch(was, p)
	if err != nil {
		return Webhook{}, err
	}
	cleaned.granted, err = s.grant(ctx, by, hostOf(cmp.Or(cleaned.address, was.url)), cleaned.allowPrivate, egress.Saving{SameAddress: !cleaned.moves(was), Granted: was.granted})
	if err != nil {
		return Webhook{}, err
	}
	var updated Webhook
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if cleaned.host != "" {
			if err := s.lockAllowedHost(ctx, q, cleaned.host); err != nil {
				return err
			}
		}
		current, err := lockUnchanged(ctx, q, id, was)
		if err != nil {
			return err
		}
		params := cleaned.apply(current, ownerKind, ownerID, time.Now())
		params.ID = id
		if params.AssignedTo != current.AssignedTo {
			if err := checkAssignedExists(ctx, q, params.AssignedTo); err != nil {
				return err
			}
		}
		row, err := q.UpdateWebhook(ctx, params)
		if err != nil {
			return err
		}
		updated, err = view(ctx, q, id)
		if err != nil {
			return err
		}
		return recordUpdate(ctx, q, by, current, row)
	})
	if err != nil {
		return Webhook{}, wrapStore("update webhook", err)
	}
	s.logger.InfoContext(ctx, "webhook updated", slog.String("webhook_id", updated.ID), slog.String("actor_id", by.ID))
	return updated, nil
}

func lockUnchanged(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, was destination) (dbsqlc.Webhook, error) {
	current, err := q.GetWebhookForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return current, ErrNotFound
	}
	if err != nil {
		return current, err
	}
	if destinationOf(current) != was {
		return current, ErrChanged
	}
	return current, nil
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		current, err := q.GetWebhookForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.DeleteWebhook(ctx, id); err != nil {
			return err
		}
		return record(ctx, q, by, activity.TypeWebhookDeleted, id, recordedWebhook{Name: current.Name, Host: hostOf(current.Url)})
	})
	if err != nil {
		return wrapStore("delete webhook", err)
	}
	s.logger.InfoContext(ctx, "webhook deleted", slog.String("webhook_id", id.String()), slog.String("actor_id", by.ID))
	return nil
}

func (s *Service) RotateSecret(ctx context.Context, by auth.Principal, id pgtype.UUID) (Created, error) {
	if !s.key.Set() {
		return Created{}, ErrNoSecretKey
	}
	secret, err := newSecret()
	if err != nil {
		return Created{}, err
	}
	ciphertext, err := sealSecret(ctx, s.key, id, secret)
	if err != nil {
		return Created{}, err
	}
	var rotated Webhook
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		current, err := q.GetWebhookForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.SetWebhookSecret(ctx, dbsqlc.SetWebhookSecretParams{ID: id, SecretCiphertext: ciphertext}); err != nil {
			return err
		}
		rotated, err = view(ctx, q, id)
		if err != nil {
			return err
		}
		return record(ctx, q, by, activity.TypeWebhookSecretRotated, id, recordedWebhook{Name: current.Name, Host: hostOf(current.Url)})
	})
	if err != nil {
		return Created{}, wrapStore("rotate webhook secret", err)
	}
	s.logger.InfoContext(ctx, "webhook secret rotated", slog.String("webhook_id", rotated.ID), slog.String("actor_id", by.ID))
	return Created{Webhook: rotated, Secret: secret}, nil
}

func (s *Service) Test(ctx context.Context, id pgtype.UUID) (Delivery, error) {
	row, err := s.db.Queries().GetWebhook(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Delivery{}, ErrNotFound
	}
	if err != nil {
		return Delivery{}, fmt.Errorf("get webhook: %w", err)
	}
	secret, err := openSecret(ctx, s.key, id, row.SecretCiphertext)
	if err != nil {
		return Delivery{}, err
	}
	body, deliveryID, err := testPayload(id.String(), row.Format)
	if err != nil {
		return Delivery{}, err
	}
	got, err := deliver(ctx, s.sender, time.Now(), destination{url: row.Url, allowPrivate: row.AllowPrivate, granted: row.PrivateGranted}, secret, deliveryID, typeTest, body)
	if err != nil {
		return Delivery{}, err
	}
	stored, err := s.db.Queries().InsertWebhookDelivery(ctx, deliveryParams(id, deliveryID, typeTest, pgtype.Int8{}, got))
	if db.IsForeignKeyViolation(err) {
		return Delivery{}, ErrNotFound
	}
	if err != nil {
		return Delivery{}, fmt.Errorf("record test delivery: %w", err)
	}
	return deliveryOf(stored), nil
}

type DeliveryListing struct {
	Deliveries []Delivery
	NextCursor string
	Total      int
}

func (s *Service) Deliveries(ctx context.Context, id pgtype.UUID, page httpapi.PageRequest) (DeliveryListing, error) {
	before, err := decodeCursor(page.Cursor)
	if err != nil {
		return DeliveryListing{}, err
	}
	q := s.db.Queries()
	if _, err := q.GetWebhook(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return DeliveryListing{}, ErrNotFound
	} else if err != nil {
		return DeliveryListing{}, fmt.Errorf("get webhook: %w", err)
	}
	rows, err := q.ListWebhookDeliveries(ctx, dbsqlc.ListWebhookDeliveriesParams{
		WebhookID: id, BeforeID: before, RowLimit: httpapi.Int32(page.Limit + 1), RowOffset: httpapi.Int32(page.Offset),
	})
	if err != nil {
		return DeliveryListing{}, fmt.Errorf("list webhook deliveries: %w", err)
	}
	total, err := q.CountWebhookDeliveries(ctx, id)
	if err != nil {
		return DeliveryListing{}, fmt.Errorf("count webhook deliveries: %w", err)
	}
	listing := DeliveryListing{Total: int(total)}
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		listing.NextCursor = encodeCursor(rows[page.Limit-1].ID)
	}
	listing.Deliveries = make([]Delivery, 0, len(rows))
	for _, r := range rows {
		listing.Deliveries = append(listing.Deliveries, deliveryOf(r))
	}
	return listing, nil
}

func encodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeCursor(raw string) (pgtype.Int8, error) {
	if raw == "" {
		return pgtype.Int8{}, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return pgtype.Int8{}, ErrInvalidCursor
	}
	id, err := strconv.ParseInt(string(decoded), 10, 64)
	if err != nil || id < 1 {
		return pgtype.Int8{}, ErrInvalidCursor
	}
	return pgtype.Int8{Int64: id, Valid: true}, nil
}
