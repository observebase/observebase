package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	a2aserve "github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
)

const (
	a2aPushJob    = "a2a_push"
	a2aPushWindow = 2 * time.Hour
	a2aPushBatch  = 100
)

var _ inbound.Pushes = a2aRuns{}

func (a a2aRuns) SetPush(ctx context.Context, cfg a2aserve.PushConfig) error {
	by, row, err := a.task(ctx, cfg.TaskID)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	stored, err := a.key.Seal(ctx, sealed.PurposeA2APushConfig, row.ID, plain)
	if err != nil {
		return fmt.Errorf("seal an A2A push config: %w", err)
	}
	if err := a.runs.SetA2APush(ctx, by, row.ID, stored); err != nil {
		return err
	}
	a.record(ctx, "a2a.push_config", inbound.Run{ID: row.ID.String()}, map[string]any{"host": pushHost(cfg.URL), "deleted": false})
	return nil
}

func (a a2aRuns) Push(ctx context.Context, taskID string) (a2aserve.PushConfig, bool, error) {
	by, row, err := a.task(ctx, taskID)
	if err != nil {
		return a2aserve.PushConfig{}, false, err
	}
	stored, err := a.runs.A2APush(ctx, by, row.ID)
	if err != nil || stored == nil {
		return a2aserve.PushConfig{}, false, err
	}
	plain, err := a.key.Open(ctx, sealed.PurposeA2APushConfig, row.ID, stored)
	if err != nil {
		return a2aserve.PushConfig{}, false, fmt.Errorf("open an A2A push config: %w", err)
	}
	var cfg a2aserve.PushConfig
	if err := json.Unmarshal(plain, &cfg); err != nil {
		return a2aserve.PushConfig{}, false, err
	}
	return cfg, true, nil
}

func (a a2aRuns) DeletePush(ctx context.Context, taskID string) error {
	cfg, found, err := a.Push(ctx, taskID)
	if err != nil || !found {
		return err
	}
	by, row, err := a.task(ctx, taskID)
	if err != nil {
		return err
	}
	if err := a.runs.SetA2APush(ctx, by, row.ID, nil); err != nil {
		return err
	}
	a.record(ctx, "a2a.push_config", inbound.Run{ID: row.ID.String()}, map[string]any{"host": pushHost(cfg.URL), "deleted": true})
	return nil
}

func (a a2aRuns) Due(ctx context.Context) ([]inbound.Push, error) {
	since := time.Now().Add(-a2aPushWindow)
	if _, err := a.runs.ExpireA2APushes(ctx, since); err != nil {
		return nil, err
	}
	due, err := a.runs.DueA2APushes(ctx, since, a2aPushBatch)
	if err != nil {
		return nil, err
	}
	out := make([]inbound.Push, 0, len(due))
	for _, d := range due {
		push, keep, err := a.duePush(ctx, d)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, push)
		}
	}
	return out, nil
}

func (a a2aRuns) duePush(ctx context.Context, d revisions.DuePush) (inbound.Push, bool, error) {
	plain, err := a.key.Open(ctx, sealed.PurposeA2APushConfig, d.RunID, d.Sealed)
	if errors.Is(err, sealed.ErrKeyLookup) {
		return inbound.Push{}, false, nil
	}
	var cfg a2aserve.PushConfig
	if err == nil {
		err = json.Unmarshal(plain, &cfg)
	}
	if err != nil {
		a.logger.WarnContext(ctx, "drop an unreadable A2A push config", logattrs.Failure("a2a_push_unreadable", err)...)
		return inbound.Push{}, false, a.runs.A2APushDone(ctx, d)
	}
	by, row, err := a.runs.DuePushTask(ctx, d)
	if errors.Is(err, auth.ErrPrincipalGone) || errors.Is(err, revisions.ErrNotA2ATask) {
		return inbound.Push{}, false, a.runs.A2APushDone(ctx, d)
	}
	if err != nil {
		return inbound.Push{}, false, err
	}
	run, err := a.runOf(auth.WithPrincipal(ctx, by), by, row, true)
	if err != nil {
		return inbound.Push{}, false, err
	}
	return inbound.Push{Run: run, Config: cfg, FinishedAt: d.FinishedAt, Stored: d}, true, nil
}

func (a a2aRuns) Done(ctx context.Context, p inbound.Push) error {
	d, ok := p.Stored.(revisions.DuePush)
	if !ok {
		return a2a.ErrTaskNotFound
	}
	return a.runs.A2APushDone(ctx, d)
}

type a2aPoster struct {
	client *egress.Client
}

var _ inbound.Poster = a2aPoster{}

func (p a2aPoster) Post(ctx context.Context, url string, header http.Header, body []byte) (int, error) {
	res, err := p.client.Send(ctx, egress.SendRequest{Method: http.MethodPost, URL: url, Header: header, Authorization: header.Get("Authorization"), Body: body})
	for _, permanent := range []error{egress.ErrInvalidURL, egress.ErrNotAllowed, egress.ErrBlockedAddress, egress.ErrRedirected} {
		if errors.Is(err, permanent) {
			return res.Status, fmt.Errorf("%w: %w", inbound.ErrUndeliverable, err)
		}
	}
	return res.Status, err
}

func pushHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return hostOf(u)
}
