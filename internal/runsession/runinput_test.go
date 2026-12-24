package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

type plainCards struct{}

func (plainCards) Card(_ context.Context, _ auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	return objects.Card{Ref: ref, Title: "Shop"}, nil
}

type failingLevels struct{}

func (failingLevels) Levels(context.Context, auth.Principal) (folders.Levels, error) {
	return folders.Levels{}, errors.New("folders are unreadable")
}

func withInput(levels transcript.Levels) func(*Config) {
	return func(c *Config) {
		access := folders.NewAccess(c.DB)
		if levels == nil {
			levels = access
		}
		c.Input = &transcript.Builder{Cards: plainCards{}, Log: activity.NewStore(c.DB, access), Access: levels}
	}
}

func inNewChat(prompt string) revisions.StartRequest {
	yes := true
	return revisions.StartRequest{Prompt: &prompt, NewChat: &yes}
}

func TestABriefCarriesTheRunsInputWhenTheRunAnswersInAChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	ada := w.user("Ada")
	req := w.claimed(ada, inNewChat("Build a checkout dashboard"))
	got, err := w.svc.Brief(t.Context(), req, "")
	if err != nil || got.Brief == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	in := got.Brief.RunInput
	if in == nil || in.Run.ID != req.ID || in.Finish.Result != transcript.ResultAnswer || in.Layers.Cause.Message.Body != "Build a checkout dashboard" {
		t.Fatalf("run input = %+v", in)
	}

	if _, err := w.runs.SubmitSuggestion(t.Context(), w.dashboard(), 1, "p1", "Show it as a gauge", nil, ada); err != nil {
		t.Fatal(err)
	}
	alone := w.claim()
	if got, err := w.svc.Brief(t.Context(), alone, ""); err != nil || got.Brief == nil || got.Brief.RunInput != nil {
		t.Errorf("a suggestion = %+v, %v", got, err)
	}
	if strings.Contains(w.logs.String(), "run_input_unbuilt") {
		t.Errorf("logged %s", w.logs.String())
	}
	keepsTheContract(t, *in)
}

func keepsTheContract(t *testing.T, in transcript.RunInput) {
	t.Helper()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["RunInputV1"].Value.VisitJSON(v); err != nil {
		t.Errorf("the run input breaks the contract: %v", err)
	}
}

func TestAnAdminWhoseRunIsSharedSeesNoAdminOnlyFolderInItsInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	foldertest.AdminsOnly(t, w.d, "Payroll")
	ada := w.user("Ada")
	w.d.Exec(t, `UPDATE workspace_members SET role = 'admin' WHERE user_id = $1`, ada.ID)
	ada.Role = auth.RoleAdmin
	req := w.claimed(ada, revise(w.dashboard()))
	got, err := w.svc.Brief(t.Context(), req, "")
	if err != nil || got.Brief == nil || !got.Brief.Withheld || got.Brief.RunInput == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	in := *got.Brief.RunInput
	if scope := in.Layers.Definition.Scope; strings.Contains(scope, "Payroll") || !strings.Contains(scope, "General") {
		t.Errorf("scope %q", scope)
	}
	if in.Layers.Subject == nil || in.Layers.Subject.Title != "Shop" {
		t.Errorf("subject %+v", in.Layers.Subject)
	}
	keepsTheContract(t, in)
}

func TestABriefWhoseInputCannotBeBuiltCarriesTheRequestAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(failingLevels{}))
	req := w.claimed(w.user("Ada"), inNewChat("Build a checkout dashboard"))
	got, err := w.svc.Brief(t.Context(), req, "")
	if err != nil || got.Brief == nil || got.Brief.RunInput != nil || !strings.Contains(got.Brief.Request.Prompt, "checkout") {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	if !strings.Contains(w.logs.String(), "run_input_unbuilt") {
		t.Errorf("logged %s", w.logs.String())
	}
}

func (w *world) chatBookmark(chat string) string {
	w.t.Helper()
	var at string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT coalesce(seen_xid::text || '/' || seen_seq, '') FROM conversations WHERE id = $1`, chat).Scan(&at); err != nil {
		w.t.Fatal(err)
	}
	return at
}

func TestARunThatEndsMovesItsChatsBookmarkToWhatItsBriefSaw(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	ada := w.user("Ada")
	req := w.claimed(ada, inNewChat("Is checkout slow?"))
	got, err := w.svc.Brief(t.Context(), req, "")
	if err != nil || got.Brief.RunInput == nil || got.Brief.RunInput.Seen == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	seen := *got.Brief.RunInput.Seen
	chat := got.Brief.RunInput.Run.Place.ChatID
	if state, _ := w.session(req); state.Seen == nil || *state.Seen != seen || seen.Conversation != chat {
		t.Fatalf("kept %+v, want %+v in chat %s", state.Seen, seen, chat)
	}
	if at := w.chatBookmark(chat); at != "" {
		t.Errorf("a running run moved the bookmark to %s", at)
	}
	w.finish(req, tools.RunFinish{Outcome: "failed"})
	if at, want := w.chatBookmark(chat), fmt.Sprintf("%d/%d", seen.Xid, seen.Seq); at != want {
		t.Errorf("bookmark %s, want %s", at, want)
	}

	canceled := w.claimed(ada, inNewChat("Is cart slow?"))
	got, err = w.svc.Brief(t.Context(), canceled, "")
	if err != nil || got.Brief.RunInput == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	if _, err := w.runs.Cancel(t.Context(), w.id(canceled), ada); err != nil {
		t.Fatal(err)
	}
	if out := w.finish(canceled, tools.RunFinish{Outcome: "failed"}); out.State != "canceled" {
		t.Fatalf("finish = %+v", out)
	}
	if at := w.chatBookmark(got.Brief.RunInput.Run.Place.ChatID); at != "" {
		t.Errorf("a canceled run moved the bookmark to %s", at)
	}
}

func TestABriefShowsTheEarlierChatWhileTheRunStoresNoThreadContext(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	ada := w.user("Ada")
	first := w.claimed(ada, inNewChat("Is checkout slow?"))
	opened, err := w.svc.Brief(t.Context(), first, "")
	if err != nil || opened.Brief == nil || opened.Brief.RunInput == nil {
		t.Fatalf("brief = %+v, %v", opened, err)
	}
	if opened.Brief.Request.ThreadContext != nil {
		t.Errorf("the first turn of a chat has thread context %q", *opened.Brief.Request.ThreadContext)
	}
	chat := opened.Brief.RunInput.Run.Place.ChatID
	w.finish(first, tools.RunFinish{Outcome: "failed"})

	again := w.claimed(ada, revisions.StartRequest{Prompt: str("And the cart?"), ChatID: &chat})
	got, err := w.svc.Brief(t.Context(), again, "")
	if err != nil || got.Brief == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	if text := got.Brief.Request.ThreadContext; text == nil || !strings.Contains(*text, "Is checkout slow?") {
		t.Errorf("thread context = %v", text)
	}
	var stored string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(input->>'thread_context', '-') FROM runs WHERE id = $1`, again.ID).Scan(&stored); err != nil || stored != "-" {
		t.Errorf("the run stored thread_context %q, %v", stored, err)
	}
}

func TestAClaimsInputIsTheInputOfItsBriefAndKeepsWhatItSaw(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	ada := w.user("Ada")
	req := w.claimed(ada, inNewChat("Is checkout slow?"))
	claimed := w.svc.Input(t.Context(), req)
	if claimed == nil || claimed.Seen == nil {
		t.Fatalf("claim input = %+v", claimed)
	}
	if state, _ := w.session(req); state.Seen == nil || *state.Seen != *claimed.Seen {
		t.Errorf("kept %+v, want %+v", state.Seen, claimed.Seen)
	}
	got, err := w.svc.Brief(t.Context(), req, "")
	if err != nil || got.Brief == nil || got.Brief.RunInput == nil {
		t.Fatalf("brief = %+v, %v", got, err)
	}
	sameInputButForWhatChanged(t, claimed, got.Brief.RunInput)
	w.finish(req, tools.RunFinish{Outcome: "failed"})
	briefSeen := got.Brief.RunInput.Seen
	if briefSeen == nil || briefSeen.Xid < claimed.Seen.Xid || briefSeen.Xid == claimed.Seen.Xid && briefSeen.Seq < claimed.Seen.Seq {
		t.Fatalf("the brief saw %+v after the claim saw %+v", briefSeen, claimed.Seen)
	}
	if at, want := w.chatBookmark(claimed.Run.Place.ChatID), fmt.Sprintf("%d/%d", briefSeen.Xid, briefSeen.Seq); at != want {
		t.Errorf("bookmark %s, want %s", at, want)
	}

	if _, err := w.runs.SubmitSuggestion(t.Context(), w.dashboard(), 1, "p1", "Show it as a gauge", nil, ada); err != nil {
		t.Fatal(err)
	}
	if alone := w.svc.Input(t.Context(), w.claim()); alone != nil {
		t.Errorf("a suggestion's claim input = %+v", alone)
	}
}

func TestAClaimWhoseInputCannotBeBuiltCarriesNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(failingLevels{}))
	req := w.claimed(w.user("Ada"), inNewChat("Build a checkout dashboard"))
	if in := w.svc.Input(t.Context(), req); in != nil {
		t.Errorf("claim input = %+v", in)
	}
	if !strings.Contains(w.logs.String(), "run_input_unbuilt") {
		t.Errorf("logged %s", w.logs.String())
	}
}

func TestTheClaimInputOfASharedAdminRunIsThatOfItsBrief(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withInput(nil))
	foldertest.AdminsOnly(t, w.d, "Payroll")
	ada := w.user("Ada")
	w.d.Exec(t, `UPDATE workspace_members SET role = 'admin' WHERE user_id = $1`, ada.ID)
	ada.Role = auth.RoleAdmin
	req := w.claimed(ada, revise(w.dashboard()))
	claimed := w.svc.Input(t.Context(), req)
	got, err := w.svc.Brief(t.Context(), req, "")
	if claimed == nil || err != nil || got.Brief == nil || got.Brief.RunInput == nil {
		t.Fatalf("claim input %+v, brief %+v, %v", claimed, got, err)
	}
	if scope := claimed.Layers.Definition.Scope; strings.Contains(scope, "Payroll") || !strings.Contains(scope, "General") {
		t.Errorf("scope %q", scope)
	}
	sameInputButForWhatChanged(t, claimed, got.Brief.RunInput)
}

func sameInputButForWhatChanged(t *testing.T, claim, brief *transcript.RunInput) {
	t.Helper()
	asRead := func(in *transcript.RunInput) string {
		without := *in
		without.Layers.Changes = nil
		raw, err := json.Marshal(without)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if fromClaim, fromBrief := asRead(claim), asRead(brief); fromClaim != fromBrief {
		t.Errorf("claim input %s\nbrief input %s", fromClaim, fromBrief)
	}
}
