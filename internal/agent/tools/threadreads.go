package tools

import (
	"context"
	"encoding/json"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

const (
	nameReadThread = "read_thread"

	descReadThread = "Read one thread's messages, oldest first, 50 per page by default, in the shape list_threads returns. thread_id is the thread's id, the id of any of its comments from list_threads, or the id of its root message from read_chat. Page with next_cursor; a page past the last message holds no comments. A thread on something you cannot see answers not_found."

	schemaReadThread = `{"type":"object","properties":{` +
		`"thread_id":{"type":"string","format":"uuid","description":"The thread, or any of its messages."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Messages per page. Default 50."},` +
		`"cursor":{"type":"string","description":"next_cursor from the previous page."}},"required":["thread_id"],"additionalProperties":false}`
)

func init() { registerEntries((*Registry).threadReadEntries) }

func (r *Registry) threadReadEntries() []entry {
	return []entry{
		{Tool{Name: nameReadThread, Description: descReadThread, InputSchema: json.RawMessage(schemaReadThread), ReadOnly: true, MinRole: auth.RoleViewer}, r.readThread},
	}
}

func (r *Registry) readThread(ctx context.Context, input json.RawMessage) (Result, error) {
	principal, res, ok, err := r.commentCaller(ctx)
	if err != nil || !ok {
		return res, err
	}
	var in struct {
		ThreadID string `json:"thread_id"`
		Limit    *int   `json:"limit"`
		Cursor   string `json:"cursor"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, err := db.ParseUUID(in.ThreadID)
	if err != nil {
		return invalid("thread_id must be a UUID"), nil
	}
	limit, res, ok := boundedInt(in.Limit, defaultListComments, 1, maxListComments, "limit")
	if !ok {
		return res, nil
	}
	if res, ok := checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	for {
		page, err := r.deps.Threads.ThreadMessages(ctx, principal, id, limit, in.Cursor)
		if err != nil {
			return commentFailure(err)
		}
		q := commentQuery{byTarget: true, limit: limit}
		if len(page.Threads) > 0 {
			q.target = page.Threads[0].Target
		}
		out, kept, cut := commentPage(q, commentRefs(page), page.Next)
		if !cut {
			return success("Read "+plural(len(out.Comments), "comment", "comments"), out), nil
		}
		limit = max(kept, 1)
	}
}
