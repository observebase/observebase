package conversations_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	benchFolders = 30
	benchTurns   = 60
)

func (w *world) benchFolders(b *testing.B) {
	b.Helper()
	for i := range benchFolders {
		if _, err := w.db.Queries().CreateFolder(b.Context(), dbsqlc.CreateFolderParams{Title: fmt.Sprintf("Team %d", i)}); err != nil {
			b.Fatal(err)
		}
	}
}

func (w *world) benchGet(b *testing.B, as, target string) {
	b.Helper()
	before := w.db.Statements()
	b.ReportAllocs()
	size := 0
	for b.Loop() {
		rec := w.api.do(b, as, http.MethodGet, target, "")
		if rec.Code != http.StatusOK {
			b.Fatalf("GET %s = %d %s", target, rec.Code, rec.Body)
		}
		size = rec.Body.Len()
	}
	w.db.ReportStatements(b, before)
	b.ReportMetric(float64(size), "resp-bytes/op")
}

func BenchmarkThreadListWithAnswers(b *testing.B) {
	for _, n := range []int{1, 20, 100} {
		b.Run(fmt.Sprintf("answers=%d", n), func(b *testing.B) { benchThreadList(b, n) })
	}
}

func benchThreadList(b *testing.B, threads int) {
	w := newWorld(b, true)
	w.benchFolders(b)
	ed := w.user(b, "ed", auth.RoleEditor)
	board := w.dashboard(b, ed, w.general, "Checkout")
	for i := range threads {
		thread, run := w.asked(b, "ed", board, fmt.Sprintf("@observer why did checkout fail %d", i))
		w.exec(b, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
		if _, _, err := w.answers.Save(ctxAs(b, ed), ed, answers.SaveInput{AgentRequestID: run, AskDashboardID: board, Title: fmt.Sprintf("Cause %d", i), Markdown: "The cache is cold.", From: from, To: to}); err != nil {
			b.Fatal(err)
		}
		w.ended(b, run)
		w.reply(b, "ed", thread, `{"body":"Thanks, that matches the deploy."}`)
	}
	list := "/api/v1/threads?limit=500&target=dashboard:" + board.String()
	page := decode[page](b, w.api.do(b, "ed", http.MethodGet, list, ""))
	answered := 0
	for _, m := range page.Messages {
		if m.Answer != nil {
			answered++
		}
	}
	if len(page.Threads) != threads || answered != threads {
		b.Fatalf("the list holds %d threads and %d answers, want %d of each", len(page.Threads), answered, threads)
	}

	w.benchGet(b, "ed", list)
}

func BenchmarkChatMessagesPage(b *testing.B) {
	w := newWorld(b, true)
	w.benchFolders(b)
	ada := w.user(b, "ada", auth.RoleEditor)
	var chat *string
	for i := range benchTurns {
		req := revisions.StartRequest{Prompt: new(fmt.Sprintf("Why is checkout slow at %d?", i)), ChatID: chat}
		if chat == nil {
			req.NewChat = new(true)
		}
		run, err := w.queue.Start(ctxAs(b, ada), ada, req)
		if err != nil {
			b.Fatal(err)
		}
		chat = new(run.ChatID.String())
		w.exec(b, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, run.ID)
	}

	w.benchGet(b, "ada", "/api/v1/chats/"+*chat+"/messages")
}
