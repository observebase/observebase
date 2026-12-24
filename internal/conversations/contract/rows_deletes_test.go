package contract

import (
	"net/http"
	"sync"
	"testing"
)

func TestDeletingAThreadRootNeverDeadlocksWithItsReplies(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	const rounds, writers = 6, 4
	for round := range rounds {
		seed := id(w.openThread(w.ada, "dashboard:"+dash, "first", "everyone").json(t), "thread", "id")
		quoted := id(w.replyTo(w.ada, seed, "quote me", "everyone").json(t), "message", "id")
		var wg sync.WaitGroup
		check := func(what string, r reply, ok ...int) {
			for _, s := range ok {
				if r.status == s {
					return
				}
			}
			t.Errorf("round %d: %s = %s", round, what, statusText(r))
		}
		for range writers {
			wg.Add(3)
			go func() {
				defer wg.Done()
				check("reply", w.replyTo(w.bea, seed, "racing", "everyone"), http.StatusCreated, http.StatusNotFound)
			}()
			go func() {
				defer wg.Done()
				r := w.as(w.bea, "POST", "/threads/"+seed+"/messages", map[string]any{"body": "quoting", "to": "everyone", "reply_to_id": quoted})
				check("quote", r, http.StatusCreated, http.StatusNotFound, http.StatusUnprocessableEntity)
			}()
			go func() {
				defer wg.Done()
				check("resolve", w.as(w.bea, "POST", "/threads/"+seed+"/resolve", nil), http.StatusOK, http.StatusNotFound, http.StatusConflict)
			}()
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			check("delete the quoted reply", w.as(w.ada, "DELETE", "/messages/"+quoted, nil), http.StatusNoContent, http.StatusNotFound, http.StatusConflict, http.StatusForbidden)
		}()
		go func() {
			defer wg.Done()
			check("delete the thread", w.as(w.cy, "DELETE", "/messages/"+seed, nil), http.StatusNoContent, http.StatusNotFound)
		}()
		wg.Wait()
	}
}

func TestDeletingASubjectKeepsTheThreadMapInStep(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	note := id(w.want(w.ada, "POST", "/annotations", map[string]any{"dashboard_id": dash, "text": "deploy", "time_from": "2026-12-01T10:00:00Z"}, 201), "id")
	onNote := id(w.openThread(w.ada, "annotation:"+note, "why this deploy?", "everyone").json(t), "thread", "id")
	w.replyTo(w.bea, onNote, "it fixed checkout", "everyone")
	kept := id(w.openThread(w.ada, "dashboard:"+dash, "still here", "everyone").json(t), "thread", "id")
	w.want(w.ada, "DELETE", "/annotations/"+note, nil, 204)
	if got := w.one(`SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, onNote); got != int64(0) {
		t.Errorf("messages of the deleted annotation's thread = %v, want 0", got)
	}
	if got := w.one(`SELECT count(*) FROM messages WHERE id = $1`, kept); got != int64(1) {
		t.Errorf("the dashboard's own thread root = %v messages, want 1", got)
	}
	obs := w.observation(w.ada, "Checkout incident")
	w.openThread(w.ada, "observation:"+obs, "page talk", "everyone")
	w.want(w.ada, "DELETE", "/observations/"+obs, nil, 204)
	w.want(w.ada, "DELETE", "/dashboards/"+dash, nil, 204)
	if got := w.one(`SELECT count(*) FROM messages WHERE id = $1`, kept); got != int64(1) {
		t.Errorf("the trashed dashboard's thread root = %v messages, want 1", got)
	}
	w.want(w.ada, "DELETE", "/trash/observation/"+obs, nil, 204)
	w.want(w.ada, "DELETE", "/trash/dashboard/"+dash, nil, 204)
	if got := w.one(`SELECT count(*) FROM messages WHERE id = $1`, kept); got != int64(0) {
		t.Errorf("the deleted dashboard's thread root = %v messages, want 0", got)
	}
}
