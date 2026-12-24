package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	a2aserve "github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
)

type pushHosts domains.List

func (p pushHosts) Allowed(context.Context) (domains.List, error) { return domains.List(p), nil }

func TestThePushPosterSaysWhichFailuresCanNeverBeDelivered(t *testing.T) {
	t.Parallel()
	pattern, err := domains.ParsePattern("hooks.example")
	if err != nil {
		t.Fatal(err)
	}
	poster := a2aPoster{client: egresstest.NewClient(t, pushHosts{pattern}, http.NotFoundHandler(), "hooks.example", "other.example")}
	header := http.Header{inbound.NotificationTokenHeader: {"tok"}}
	for _, url := range []string{"https://other.example/a", "https://hooks.example/a", "::"} {
		if _, err := poster.Post(t.Context(), url, header, nil); !errors.Is(err, inbound.ErrUndeliverable) {
			t.Errorf("%s: %v", url, err)
		}
	}
}

type onePush struct {
	push inbound.Push
	done bool
}

func (o *onePush) Due(context.Context) ([]inbound.Push, error) { return []inbound.Push{o.push}, nil }

func (o *onePush) Done(context.Context, inbound.Push) error {
	o.done = true
	return nil
}

func TestAPushReachesItsReceiverWithItsCredentialsAndFollowsNoRedirect(t *testing.T) {
	t.Parallel()
	pattern, err := domains.ParsePattern("hooks.example")
	if err != nil {
		t.Fatal(err)
	}
	var seen []http.Header
	status := http.StatusOK
	poster := a2aPoster{client: egresstest.NewPublicClient(t, pushHosts{pattern}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Clone())
		w.Header().Set("Location", "https://hooks.example/elsewhere")
		w.WriteHeader(status)
	}), "hooks.example")}
	now := time.Now()
	push := &onePush{push: inbound.Push{
		Run:        inbound.Run{ID: "0190a0a0-0000-7000-8000-000000000001", State: "succeeded"},
		Config:     a2aserve.PushConfig{URL: "https://hooks.example/a", Token: "tok", Scheme: "Bearer", Credentials: "s3cret"},
		FinishedAt: now,
	}}
	logger, logs := logtest.New()
	deliver := inbound.Deliver(push, poster, func() time.Time { return now }, logger)
	if err := deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0].Get("Authorization") != "Bearer s3cret" || seen[0].Get(inbound.NotificationTokenHeader) != "tok" || !push.done {
		t.Fatalf("the receiver saw %v, done %v, logs %s", seen, push.done, logs)
	}
	status = http.StatusTemporaryRedirect
	if err := deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 {
		t.Errorf("a redirect was followed: %d requests", len(seen))
	}
}

func TestAPushHostIsTheUrlsHostName(t *testing.T) {
	t.Parallel()
	if pushHost("https://hooks.example:8443/a?b=c") != "hooks.example" || pushHost("::") != "" {
		t.Error("pushHost")
	}
}

type pushWorld struct {
	d     *dbtest.Database
	tasks a2aRuns
	ctx   context.Context
	ada   context.Context
	logs  *logtest.Capture
}

func newPushWorld(t *testing.T, keyed bool) pushWorld {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	public := &url.URL{Scheme: "https", Host: "observebase.example"}
	principals, err := auth.New(auth.Config{PublicURL: public, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	findings, err := answers.New(d.DB, access, nil, struct{ answers.Observations }{}, logger)
	if err != nil {
		t.Fatal(err)
	}
	ctx := workspace.With(t.Context(), workspace.Default())
	ring := secretkeys.New(d.DB, sealed.Key("0123456789abcdef0123456789abcdef"), logger)
	if keyed {
		if err := ring.Ensure(ctx); err != nil {
			t.Fatal(err)
		}
	}
	runs := revisions.NewService(d.DB, logger, revisions.WithPrincipals(principals), revisions.WithAccess(access), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithConversations(conversations.NewRuns()), revisions.WithClaimSweepEvery(0))
	tasks := a2aRuns{runs: runs, findings: findings, base: links.NewBase(public, nil, false), key: ring, logger: logger}
	user, err := d.Queries().UpsertUser(ctx, dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: "ada", Email: "ada@example.com", Name: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, workspace.DefaultID, user.ID)
	ada := auth.WithPrincipal(ctx, auth.Principal{Kind: auth.KindUser, ID: user.ID.String(), Name: "Ada", Email: user.Email, Role: auth.RoleEditor})
	return pushWorld{d: d, tasks: tasks, ctx: ctx, ada: ada, logs: logs}
}

func TestAFinishedTasksPushIsDueOnceAndOneThatCanNeverBeSentIsDropped(t *testing.T) {
	w := newPushWorld(t, true)
	d, tasks, ctx, ada, logs := w.d, w.tasks, w.ctx, w.ada, w.logs
	start := func(prompt string) inbound.Run {
		t.Helper()
		run, err := tasks.Start(ada, inbound.Start{Prompt: prompt, Skill: inbound.SkillAsk, Push: &a2aserve.PushConfig{ID: "default", URL: "https://hooks.example/" + prompt, Token: "tok"}})
		if err != nil {
			t.Fatal(err)
		}
		d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)
		return run
	}
	sent, unreadable, gone := start("sent"), start("unreadable"), start("gone")
	d.Exec(t, `UPDATE runs SET push_config = '\x00'::bytea WHERE id = $1`, unreadable.ID)
	d.Exec(t, `UPDATE runs SET requested_by_id = gen_random_uuid() WHERE id = $1`, gone.ID)

	due, err := tasks.Due(ctx)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	if p := due[0]; p.Run.ID != sent.ID || p.Run.State != "succeeded" || p.Config.URL != "https://hooks.example/sent" || p.Config.Token != "tok" || p.FinishedAt.IsZero() {
		t.Fatalf("the due push = %+v", p)
	}
	if !strings.Contains(logs.String(), "a2a_push_unreadable") || strings.Contains(logs.String(), "hooks.example") {
		t.Errorf("logs = %s", logs)
	}
	if err := tasks.Done(ctx, inbound.Push{Stored: "elsewhere"}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Errorf("done with a push from elsewhere = %v", err)
	}
	if err := tasks.Done(ctx, due[0]); err != nil {
		t.Fatal(err)
	}
	if left, err := tasks.Due(ctx); err != nil || len(left) != 0 {
		t.Errorf("after delivery = %+v, %v", left, err)
	}
}

func countRuns(t *testing.T, d *dbtest.Database, where string, args ...any) int {
	t.Helper()
	var n int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM runs WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAPushConfigOutlivingItsDeliveryWindowIsClearedWhetherOrNotItCouldBeSent(t *testing.T) {
	w := newPushWorld(t, true)
	run, err := w.tasks.Start(w.ada, inbound.Start{Prompt: "old", Skill: inbound.SkillAsk, Push: &a2aserve.PushConfig{ID: "default", URL: "https://hooks.example/old", Token: "tok"}})
	if err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() - interval '3 hours' WHERE id = $1`, run.ID)
	if countRuns(t, w.d, `id = $1 AND push_config IS NOT NULL`, run.ID) != 1 {
		t.Fatal("the push config was not kept")
	}
	due, err := w.tasks.Due(w.ctx)
	if err != nil || len(due) != 0 {
		t.Fatalf("due = %+v, %v", due, err)
	}
	if countRuns(t, w.d, `id = $1 AND push_config IS NOT NULL`, run.ID) != 0 {
		t.Error("the sealed push config outlived its delivery window")
	}
}

func TestATaskWhosePushConfigCannotBeKeptIsCanceledAndTheCallerToldSo(t *testing.T) {
	w := newPushWorld(t, false)
	_, err := w.tasks.Start(w.ada, inbound.Start{Prompt: "q", Skill: inbound.SkillAsk, Push: &a2aserve.PushConfig{ID: "default", URL: "https://hooks.example/q", Token: "tok"}})
	if err == nil {
		t.Fatal("the caller was told the task started with its push config kept")
	}
	if countRuns(t, w.d, `origin = 'a2a' AND state IN ('canceled', 'canceling')`) != 1 {
		t.Error("the task keeps running with no push config")
	}
}
