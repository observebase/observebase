package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/pkg/spec"
)

func TestAMeasurePlansItsQueryStepAndCondition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in     measureInput
		window time.Duration
		want   string
	}{
		{measureInput{Stat: statFirstTime, Query: "q"}, time.Hour, "first_time and last_time need where, such as == 0"},
		{measureInput{Stat: statMax, Query: "q", Where: "== 0"}, time.Hour, "where goes only with first_time and last_time"},
		{measureInput{Stat: statMax, Query: "up", Step: "5x"}, time.Hour, "step must be a number and a unit, such as 15s, 1m or 5m"},
		{measureInput{Stat: statMax, Query: "up", Step: "1s"}, 24 * time.Hour, "the window holds more than 11000 steps of 1s; pass a longer step or a shorter window"},
		{measureInput{Stat: statMax, Query: ` up{job="a"} `}, time.Hour, `max_over_time(up{job="a"}[3600s]) every sample false`},
		{measureInput{Stat: statAvg, Query: "sum(up)"}, time.Hour, "avg_over_time((sum(up))[3600s:60s]) every 60s false"},
		{measureInput{Stat: statMin, Query: "up", Step: "2h"}, time.Hour, "min_over_time((up)[3600s:7200s]) every 7200s false"},
		{measureInput{Stat: statLastTime, Query: "q", Where: " <= 0.5 "}, time.Hour, "max_over_time((timestamp(q) and ((q) <= 0.5))[3600s:15s]) every 15s true"},
		{measureInput{Stat: statFirstTime, Query: "q", Where: "==-1", Step: "1m"}, time.Hour, "min_over_time((timestamp(q) and ((q) == -1))[3600s:60s]) every 60s true"},
		{measureInput{Stat: statFirstTime, Query: "q", Where: "~ 1"}, time.Hour, "where must be a comparison with a number, such as == 0, > 100 or <= 0.5"},
	} {
		plan, problem := planMeasure(tc.in, tc.window)
		got := problem
		if problem == "" {
			got = fmt.Sprintf("%s %s %v", plan.query, plan.sampled, plan.times)
		}
		if got != tc.want {
			t.Errorf("%+v:\n got %s\nwant %s", tc.in, got, tc.want)
		}
	}
}

func TestATraceSampleSpreadsOverTheListingAndReadsRareRoutes(t *testing.T) {
	t.Parallel()
	var traces []datasource.TraceSummary
	for i, route := range strings.Split("aabaacaa", "") {
		traces = append(traces, datasource.TraceSummary{ID: fmt.Sprintf("t%d", i), Route: route})
	}
	ids := func(picks []datasource.TraceSummary) string {
		var out []string
		for _, p := range picks {
			out = append(out, p.ID)
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct {
		limit   int
		byRoute bool
		want    string
	}{
		{4, false, "t0 t2 t4 t6"},
		{4, true, "t0 t4 t2 t5"},
		{2, true, "t0 t2"},
		{8, true, "t0 t1 t2 t3 t4 t5 t6 t7"},
	} {
		if got := ids(pickSample(traces, tc.limit, tc.byRoute)); got != tc.want {
			t.Errorf("limit %d by route %v = %s, want %s", tc.limit, tc.byRoute, got, tc.want)
		}
	}
	if got := filterText(traceFilterOf(" api ", "", " GET "), "limit=5"); got != "limit=5 service=api operation=GET" {
		t.Errorf("filterText = %q", got)
	}
}

func TestAnObservationBlockIsCheckedBeforeItIsWritten(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		from, to string
		want     string
	}{
		{"", "", "ok"},
		{"2026-05-01T10:00:00Z", "", "from and to are given together or not at all"},
		{"yesterday", "2026-05-01T10:00:00Z", "from must be an RFC 3339 time"},
		{"2026-05-01T10:00:00Z", "now", "to must be an RFC 3339 time"},
		{"2026-05-01T10:00:00Z", "2026-05-01T10:00:00Z", "from must be before to"},
		{"2024-01-01T00:00:00Z", "2026-05-01T10:00:00Z", "the time range is longer than 400 days"},
		{"2026-05-01T10:00:00Z", "2026-05-01T11:00:00Z", "ok"},
	} {
		w, res, ok := parseWindow(tc.from, tc.to)
		got := "ok"
		if !ok {
			got = messageOf(res)
		}
		if got != tc.want || ok != (w.from != nil) && tc.from != "" {
			t.Errorf("parseWindow(%q, %q) = %q, want %q", tc.from, tc.to, got, tc.want)
		}
	}
	own, _, _ := parseWindow("2026-05-01T10:00:00Z", "2026-05-01T11:00:00Z")
	if from, to := own.bounds(window{}, at); !from.Equal(at.Add(-2*time.Hour)) || !to.Equal(at.Add(-time.Hour)) {
		t.Errorf("own bounds = %v %v", from, to)
	}
	if from, to := (window{}).bounds(own, at); !from.Equal(at.Add(-2*time.Hour)) || !to.Equal(at.Add(-time.Hour)) {
		t.Errorf("fallback bounds = %v %v", from, to)
	}
	if from, to := (window{from: own.from}).bounds(window{}, at); !from.Equal(at.Add(-defaultWindow)) || !to.Equal(at) {
		t.Errorf("default bounds = %v %v", from, to)
	}

	text := func(s string) *string { return &s }
	for _, tc := range []struct {
		markdown *string
		want     string
	}{
		{nil, "markdown is required for a text block"},
		{text(" \n "), "markdown must not be empty"},
		{text(strings.Repeat("x", maxBlockMarkdownRunes+1)), fmt.Sprintf("markdown must be at most %d characters", maxBlockMarkdownRunes)},
		{text("<b>loud</b>"), "the agent cannot write HTML; write Markdown without tags"},
		{text("  **fine**  "), "**fine**"},
	} {
		got, res, ok := blockMarkdown(tc.markdown)
		if !ok {
			got = messageOf(res)
		}
		if got != tc.want {
			t.Errorf("blockMarkdown = %q, want %q", got, tc.want)
		}
	}
	if _, res, ok := blockMarkdown(text("a\x00b")); ok || !strings.Contains(messageOf(res), "markdown") {
		t.Errorf("a control character = %+v", res)
	}

	for _, tc := range []struct {
		fields blockFields
		kind   observations.Kind
		want   string
	}{
		{blockFields{Markdown: text("x")}, observations.KindPanel, "markdown does not go with a panel block; a panel block takes panel, variables, from, to"},
		{blockFields{From: "a", To: "b"}, observations.KindText, "from does not go with a text block; a text block takes markdown"},
		{blockFields{Variables: map[string][]string{"v": {"1"}}}, observations.KindSnapshot, "variables does not go with a snapshot block; a snapshot block takes from_block_id"},
		{blockFields{FromBlockID: "b"}, observations.KindSnapshot, ""},
	} {
		res, ok := foreignFields(tc.fields, tc.kind)
		if got := messageOf(res); got != tc.want || ok != (tc.want == "") {
			t.Errorf("foreignFields(%s) = %q", tc.kind, got)
		}
	}
	for kind, want := range map[observations.Kind]string{"": "kind is required: text, panel or snapshot", "chart": "kind must be text, panel or snapshot", observations.KindText: ""} {
		if res, ok := checkKind(kind); messageOf(res) != want || ok != (want == "") {
			t.Errorf("checkKind(%q) = %+v", kind, res)
		}
	}
}

func TestAPanelCheckRefusalBecomesAnInvalidBlock(t *testing.T) {
	t.Parallel()
	issues := []spec.Issue{{Path: "/panels/0", Code: "schema", Message: "m"}}
	for _, tc := range []struct {
		res  Result
		code string
	}{
		{Result{Content: invalidSpecOut{Code: "invalid_spec", Issues: issues}}, "invalid_spec"},
		{Result{Content: patchRejectedOut{invalidSpecOut: invalidSpecOut{Code: "patch_rejected", Issues: issues}}}, "patch_rejected"},
		{invalid("bad"), "invalid_request"},
	} {
		var invalidInput *observations.InvalidInputError
		if err := refusalOf(tc.res); !errors.As(err, &invalidInput) || invalidInput.Code != tc.code {
			t.Errorf("refusalOf(%+v) = %v", tc.res, err)
		}
	}
	if err := refusalOf(success("done", nil)); err == nil || errors.As(err, new(*observations.InvalidInputError)) {
		t.Errorf("an unreadable refusal = %v", err)
	}
}

func TestRestrictedTitlesAreListedLeftOutOrRefusedByTheRunsAudience(t *testing.T) {
	t.Parallel()
	admin := auth.Principal{Kind: auth.KindUser, ID: "u1", Role: auth.RoleAdmin}
	adminsRead := Run{Access: datasource.Access{By: admin, Audience: datasource.AudienceAdmins}}
	everyoneReads := Run{Access: datasource.Access{By: admin, Audience: datasource.AudienceEveryone}}
	for _, tc := range []struct {
		run            Run
		inRun, include bool
		want           objects.TitleRule
	}{
		{Run{}, false, true, objects.ListEveryTitle},
		{everyoneReads, true, true, objects.RefuseRestrictedTitles},
		{everyoneReads, true, false, objects.ListEveryTitle},
		{adminsRead, true, true, objects.ListRestrictedTitles},
		{adminsRead, true, false, objects.LeaveOutRestrictedTitles},
	} {
		if got := readerOf(tc.run, tc.inRun).TitleRule(tc.include); got != tc.want {
			t.Errorf("readerOf(%+v, %v).TitleRule(%v) = %v", tc.run.Access, tc.inRun, tc.include, got)
		}
	}

	restricted, written, open := uuidOf(t, sweepID), uuidOf(t, "00000000-0000-0000-0000-000000000002"), uuidOf(t, "00000000-0000-0000-0000-000000000003")
	run := adminsRead
	run.DashboardID, run.WriteFolders = "d", []pgtype.UUID{written}
	leave := &restrictedTitles{rule: objects.LeaveOutRestrictedTitles, run: run, adminsOnly: map[pgtype.UUID]bool{restricted: true, written: true}, builtIn: map[string]bool{"b": true}}
	kept := []bool{leave.keep(restricted, "x"), leave.keep(restricted, "d"), leave.keep(restricted, "b"), leave.keep(written, "x"), leave.keep(open, "x"), leave.keepIn(sweepID, "y"), leave.keepAdminsOnly()}
	if fmt.Sprint(kept) != "[false true true true true false false]" || leave.leftOut != 3 || leave.listed {
		t.Errorf("leave out kept %v, left out %d", kept, leave.leftOut)
	}
	leave.restart()
	if leave.leftOut != 0 {
		t.Error("restart clears the count")
	}

	ctx, read := datasource.NotingRestrictedReads(datasource.WithAccess(context.Background(), adminsRead.Access))
	list := &restrictedTitles{rule: objects.ListRestrictedTitles, adminsOnly: leave.adminsOnly}
	list.holds(ctx, open.String())
	if !list.keep(restricted, "x") || !list.keepAdminsOnly() || read() {
		t.Error("listing restricted titles keeps them and notes nothing until done")
	}
	list.done(ctx)
	if !read() {
		t.Error("a listed restricted title is noted as a restricted read")
	}
	ctx, read = datasource.NotingRestrictedReads(datasource.WithAccess(context.Background(), adminsRead.Access))
	list.holds(ctx, sweepID)
	if !read() {
		t.Error("holding a restricted folder is noted as a restricted read")
	}

	r := New(Deps{})
	inRun := func(run Run) context.Context {
		return WithRun(auth.WithPrincipal(context.Background(), admin), run)
	}
	if _, res, ok, err := r.restrictedTitles(inRun(everyoneReads), true); ok || err != nil || !strings.HasPrefix(messageOf(res), "include_restricted is refused here.") {
		t.Errorf("refused = %+v %v", res, err)
	}
	if got, _, ok, err := r.restrictedTitles(context.Background(), true); !ok || err != nil || got.rule != objects.ListEveryTitle {
		t.Errorf("outside a run = %+v %v", got, err)
	}
	if _, _, _, err := r.restrictedTitles(inRun(adminsRead), false); !errors.Is(err, errFoldersNotConfigured) {
		t.Errorf("without folders = %v", err)
	}
}

func TestAPrivateReadInARunIsRefusedUnlessOnlyAdminsReadTheAnswer(t *testing.T) {
	t.Parallel()
	admin := auth.Principal{Kind: auth.KindUser, ID: "u1", Role: auth.RoleAdmin}
	viewer := auth.Principal{Kind: auth.KindUser, ID: "u2", Role: auth.RoleViewer}
	for _, tc := range []struct {
		inRun        bool
		access       datasource.Access
		ok           bool
		private, aud readRule
	}{
		{false, datasource.Access{}, false, readsFreely, readsFreely},
		{true, datasource.Access{System: true}, true, readsFreely, readsFreely},
		{true, datasource.Access{}, false, readsRefused, readsRefused},
		{true, datasource.Access{By: admin, Audience: datasource.AudienceEveryone}, true, readsRefused, readsRefused},
		{true, datasource.Access{By: admin, Audience: datasource.AudienceAdmins}, true, readsAndMarks, readsAndMarks},
		{true, datasource.Access{By: viewer, Audience: datasource.AudienceCaller}, true, readsAndMarks, readsRefused},
	} {
		if p, a := privateReadRule(tc.inRun, tc.access, tc.ok), auditReadRule(tc.inRun, tc.access, tc.ok); p != tc.private || a != tc.aud {
			t.Errorf("%+v: private %v audit %v", tc, p, a)
		}
	}

	base := auth.WithPrincipal(context.Background(), admin)
	run := Run{Mode: ModeInvestigate, RequestID: runID}
	for _, tc := range []struct {
		name    string
		ctx     context.Context
		own     string
		refused bool
		noted   bool
	}{
		{"outside a run", base, "", false, false},
		{"its own run", WithRun(base, run), runID, false, false},
		{"no access", WithRun(base, run), "", true, false},
		{"everyone reads", datasource.WithAccess(WithRun(base, run), datasource.Access{By: admin, Audience: datasource.AudienceEveryone}), "", true, false},
		{"admins read", datasource.WithAccess(WithRun(base, run), datasource.Access{By: admin, Audience: datasource.AudienceAdmins}), "", false, true},
	} {
		ctx, read := datasource.NotingRestrictedReads(tc.ctx)
		res, refused := guardPrivateRead(ctx, tc.own)
		if refused != tc.refused || read() != tc.noted || refused && errorOf(t, res).Code != codePrivateRead {
			t.Errorf("%s: refused %v noted %v %+v", tc.name, refused, read(), res)
		}
	}
}

func uuidOf(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestANamesListingHasALimitARangeAndANoteForAnEmptyScope(t *testing.T) {
	t.Parallel()
	n := func(v int) *int { return &v }
	for _, tc := range []struct {
		limit  *int
		offset int
		want   int
	}{
		{nil, 0, 100},
		{nil, 20, 120},
		{n(0), 0, -1},
		{n(501), 0, 501},
		{n(10), 5, 15},
		{n(500), 5, 500},
	} {
		if got := pagedNamesLimit(tc.limit, tc.offset); got != tc.want {
			t.Errorf("pagedNamesLimit(%v, %d) = %d, want %d", tc.limit, tc.offset, got, tc.want)
		}
	}
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	if rng, _, ok := namesRange(context.Background(), "", ""); !ok || !rng.From.IsZero() {
		t.Errorf("an unpinned default range = %+v", rng)
	}
	if rng, _, ok := namesRange(datasource.WithNow(context.Background(), at), "", ""); !ok || !rng.From.Equal(at.Add(-defaultNamesWindow)) || !rng.To.Equal(at) {
		t.Errorf("a pinned default range = %+v", rng)
	}
	if _, res, ok := namesRange(context.Background(), "now-1h", ""); ok || messageOf(res) != "from and to must be given together" {
		t.Errorf("one bound = %+v", res)
	}
	if got := New(Deps{}).emptyScopeNote(context.Background(), "p", `{job="api"}`, 2); got != `only 2 runtime families match {job="api"}, and runtime families are left out of the list; the selector's labels exist, and naming __name__ in the scope lists them` {
		t.Errorf("emptyScopeNote = %q", got)
	}
	if pluralKeys([]string{"pod"}) != `key "pod" is` || pluralKeys([]string{"a", "b"}) != "keys a, b are" {
		t.Error("pluralKeys")
	}
	if got := selectorKeys(`{__name__=~"x.+", job="a", job!="b", pod="c"}`); fmt.Sprint(got) != "[job pod]" || selectorKeys("{") != nil {
		t.Errorf("selectorKeys = %v", got)
	}
	if described("metrics", "matching", "") != "metrics" || described("metrics", "matching", "up") != "metrics matching up" {
		t.Error("described")
	}
}
