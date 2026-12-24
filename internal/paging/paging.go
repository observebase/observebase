package paging

import (
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
)

const (
	MaxLimit  = 250
	MaxOffset = 100_000

	offsetCursorPrefix = "o:"
)

type Invalid string

func (e Invalid) Error() string { return string(e) }

type Request struct {
	Limit  int
	Offset int
	Cursor string
}

type Page struct {
	NextCursor *string `json:"next_cursor"`
	TotalCount int     `json:"total_count"`
}

func NewPage(nextCursor string, totalCount int) Page {
	page := Page{TotalCount: totalCount}
	if nextCursor != "" {
		page.NextCursor = &nextCursor
	}
	return page
}

func Limit(query url.Values, fallback, ceiling int) (int, error) {
	raw, present := first(query, "limit")
	if !present {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > ceiling || strconv.Itoa(n) != raw {
		return 0, Invalid("limit must be an integer from 1 to " + strconv.Itoa(ceiling))
	}
	return n, nil
}

func Offset(query url.Values, ceiling int) (int, error) {
	raw, present := first(query, "offset")
	if !present {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > ceiling || strconv.Itoa(n) != raw {
		return 0, Invalid("offset must be an integer from 0 to " + strconv.Itoa(ceiling))
	}
	return n, nil
}

func Parse(query url.Values, fallback, ceiling int) (Request, error) {
	limit, err := Limit(query, fallback, ceiling)
	if err != nil {
		return Request{}, err
	}
	offset, err := Offset(query, MaxOffset)
	if err != nil {
		return Request{}, err
	}
	_, hasCursor := query["cursor"]
	_, hasOffset := query["offset"]
	if hasCursor && hasOffset {
		return Request{}, Invalid("use cursor or offset, not both")
	}
	return Request{Limit: limit, Offset: offset, Cursor: query.Get("cursor")}, nil
}

func first(query url.Values, name string) (string, bool) {
	values, present := query[name]
	if !present || len(values) == 0 {
		return "", false
	}
	return values[0], true
}

type Window struct {
	Start int
	Limit int
}

func WindowOf(req Request) (Window, error) {
	if req.Cursor == "" {
		return Window{Start: req.Offset, Limit: req.Limit}, nil
	}
	start, ok := decodeOffsetCursor(req.Cursor)
	if !ok {
		return Window{}, Invalid("cursor is not valid")
	}
	return Window{Start: start, Limit: req.Limit}, nil
}

func (w Window) Page(total int) Page {
	if w.Start+w.Limit >= total || w.Start+w.Limit > MaxOffset {
		return NewPage("", total)
	}
	return NewPage(encodeOffsetCursor(w.Start+w.Limit), total)
}

func Slice[T any](rows []T, w Window) []T {
	if w.Start >= len(rows) {
		return []T{}
	}
	return rows[w.Start:min(len(rows), w.Start+w.Limit)]
}

func encodeOffsetCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(offsetCursorPrefix + strconv.Itoa(offset)))
}

func decodeOffsetCursor(raw string) (int, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, false
	}
	digits, found := strings.CutPrefix(string(decoded), offsetCursorPrefix)
	if !found {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 || n > MaxOffset || strconv.Itoa(n) != digits {
		return 0, false
	}
	return n, true
}
