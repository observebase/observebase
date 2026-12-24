package activity

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	defaultInboxLimit = 50
	maxInboxLimit     = 100
	maxReadBodyBytes  = 1 << 10
	inboxSessionText  = "the inbox belongs to a signed-in user; service-account keys have none"
)

type InboxItemJSON struct {
	EventJSON
	Reason      *string `json:"reason"`
	Unread      bool    `json:"unread"`
	State       string  `json:"state"`
	TargetTitle *string `json:"target_title"`
	Excerpt     *string `json:"excerpt"`
	Question    *string `json:"question"`
	ChatID      *string `json:"chat_id"`
	ThreadID    *string `json:"thread_id"`
}

type InboxJSON struct {
	Items       []InboxItemJSON `json:"items"`
	NextCursor  *string         `json:"next_cursor"`
	UnreadCount int             `json:"unread_count"`
}

func InboxJSONOf(page InboxPage) InboxJSON {
	body := InboxJSON{Items: make([]InboxItemJSON, 0, len(page.Items)), UnreadCount: page.UnreadCount}
	for _, item := range page.Items {
		body.Items = append(body.Items, InboxItemJSON{
			EventJSON:   JSONOf(item.Event),
			Reason:      httpapi.OptionalString(string(item.Reason)),
			Unread:      item.Unread,
			State:       string(item.State()),
			TargetTitle: httpapi.OptionalString(item.TargetTitle),
			Excerpt:     httpapi.OptionalString(item.Excerpt),
			Question:    httpapi.OptionalString(item.Question),
			ChatID:      httpapi.OptionalString(item.ChatID),
			ThreadID:    httpapi.OptionalString(item.ThreadID),
		})
	}
	if page.Next != "" {
		body.NextCursor = &page.Next
	}
	return body
}

type markReadRequest struct {
	Seq *int64 `json:"seq"`
}

func (h *Handler) registerInbox(api auth.Routes) {
	api.GET("/inbox", auth.RoleViewer, auth.Read, requireSession, h.inbox)
	api.POST("/inbox/read", auth.RoleViewer, auth.Write, requireSession, h.markRead)
	api.PUT("/inbox/items/:seq", auth.RoleViewer, auth.Write, requireSession, h.setItemUnread)
}

func requireSession(c *gin.Context) {
	if httpapi.Caller(c).Kind != auth.KindUser {
		httpapi.AbortError(c, http.StatusForbidden, "user_session_required", inboxSessionText)
		return
	}
	c.Next()
}

func inboxLimit(c *gin.Context) (int, bool) {
	raw, present := c.GetQuery("limit")
	if !present {
		return defaultInboxLimit, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxInboxLimit || strconv.Itoa(n) != raw {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_limit", "limit must be an integer from 1 to "+strconv.Itoa(maxInboxLimit))
		return 0, false
	}
	return n, true
}

func (h *Handler) inbox(c *gin.Context) {
	view := ViewForYou
	if raw, present := c.GetQuery("view"); present {
		parsed, ok := ParseView(raw)
		if !ok {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_view", "view must be for_you, everything, proposals or mentions")
			return
		}
		view = parsed
	}
	triage := TriageOpen
	if raw, present := c.GetQuery("filter"); present {
		parsed, ok := ParseTriage(raw)
		if !ok {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_filter", "filter must be open, unread or done")
			return
		}
		triage = parsed
	}
	limit, ok := inboxLimit(c)
	if !ok {
		return
	}
	cursor := c.Query("cursor")
	if cursor != "" {
		if _, err := decodeCursor(cursor); err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_cursor", "cursor is not valid")
			return
		}
	}
	page, err := h.store.Inbox(c.Request.Context(), httpapi.Caller(c), view, triage, cursor, limit)
	if err != nil {
		h.fail(c, "list inbox", err)
		return
	}
	body := InboxJSONOf(page)
	c.JSON(http.StatusOK, body)
}

func (h *Handler) markRead(c *gin.Context) {
	var body markReadRequest
	if !httpapi.DecodeBody(c, &body, maxReadBodyBytes) {
		return
	}
	if body.Seq == nil || *body.Seq < 1 {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "seq must be a positive integer")
		return
	}
	err := h.store.MarkRead(c.Request.Context(), httpapi.Caller(c), *body.Seq)
	if errors.Is(err, ErrUnknownSeq) {
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "unknown_seq", "no activity has that seq")
		return
	}
	if err != nil {
		h.fail(c, "mark inbox read", err)
		return
	}
	c.Status(http.StatusNoContent)
}

type itemStateRequest struct {
	Unread *bool `json:"unread"`
	Done   *bool `json:"done"`
}

func (h *Handler) setItemUnread(c *gin.Context) {
	seq, err := strconv.ParseInt(c.Param("seq"), 10, 64)
	if err != nil || seq < 1 {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "seq must be a positive integer")
		return
	}
	var body itemStateRequest
	if !httpapi.DecodeBody(c, &body, maxReadBodyBytes) {
		return
	}
	if (body.Unread == nil) == (body.Done == nil) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "send exactly one of unread and done, each true or false")
		return
	}
	if body.Done != nil {
		err = h.store.SetItemDone(c.Request.Context(), httpapi.Caller(c), seq, *body.Done)
	} else {
		err = h.store.SetItemUnread(c.Request.Context(), httpapi.Caller(c), seq, *body.Unread)
	}
	if errors.Is(err, ErrUnknownSeq) {
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "unknown_seq", "no activity has that seq")
		return
	}
	if err != nil {
		h.fail(c, "set inbox item state", err)
		return
	}
	c.Status(http.StatusNoContent)
}
