package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/observebase/observebase/internal/paging"
)

const (
	defaultPageSize = 50
	maxAllPages     = 1000

	maxDashboardPage   = 200
	maxObservationPage = 100
	maxSavedSearchPage = 100
	maxProposalPage    = 100
	maxKnowledgePage   = 200
	maxRequestPage     = 100
	maxThreadPage      = 500
	maxAnnotationPage  = 500
	maxAlertPage       = 200
	maxTimelinePage    = 200
	maxUsersPage       = 250
	maxTrashPage       = 100

	maxListPage = 250
)

type pageOptions struct {
	limit     int
	maxLimit  int
	cursor    string
	all       bool
	page      int
	pageFlags []*pflag.FlagSet
}

func addPageFlags(cmd *cobra.Command, opts *pageOptions, maxLimit int) {
	opts.maxLimit = maxLimit
	if opts.limit == 0 {
		opts.limit = defaultPageSize
	}
	cmd.Flags().IntVar(&opts.limit, "limit", opts.limit, fmt.Sprintf("rows per page, 1 to %d", maxLimit))
	cmd.Flags().StringVar(&opts.cursor, "cursor", "", "continue from the next_cursor a page ended with")
	cmd.Flags().BoolVar(&opts.all, "all", false, "read every page and print them as one list")
}

func addNumberedPageFlags(cmd *cobra.Command, opts *pageOptions, maxLimit int) {
	addPageFlags(cmd, opts, maxLimit)
	flags := cmd.Flags()
	flags.IntVar(&opts.page, "page", 0, "page number from 1, counted in --limit rows; cannot be combined with --cursor or --all")
	opts.pageFlags = append(opts.pageFlags, flags)
}

func (o pageOptions) pageGiven() bool {
	for _, flags := range o.pageFlags {
		if flags.Changed("page") {
			return true
		}
	}
	return false
}

func (o pageOptions) query() url.Values {
	query := url.Values{"limit": {strconv.Itoa(o.limit)}}
	if o.cursor != "" {
		query.Set("cursor", o.cursor)
	}
	if o.page > 0 {
		query.Set("offset", strconv.Itoa((o.page-1)*o.limit))
	}
	return query
}

func (o pageOptions) check() error {
	if o.limit < 1 || (o.maxLimit > 0 && o.limit > o.maxLimit) {
		return usagef("--limit must be 1 to %d", o.maxLimit)
	}
	if o.all && o.cursor != "" {
		return usagef("--all reads every page from the start, so it cannot be combined with --cursor")
	}
	if o.pageGiven() {
		if o.page < 1 {
			return usagef("--page must be 1 or more")
		}
		if o.cursor != "" || o.all {
			return usagef("--page counts from the first row, so it cannot be combined with --cursor or --all")
		}
		if last := paging.MaxOffset/o.limit + 1; o.page > last {
			return usagef("--page can be at most %d at --limit %d", last, o.limit)
		}
	}
	return nil
}

func (o pageOptions) footer(out *output, shown int, total *int, next *string) {
	if total == nil || o.limit < 1 || o.all || o.cursor != "" {
		pageFooter(out, shown, total, next)
		return
	}
	page, pages := max(o.page, 1), max(1, (*total+o.limit-1)/o.limit)
	switch {
	case *total > 0 && page > pages:
		out.notice("Page %d is past the last page, %d (%d total).", page, pages, *total)
	case page < pages:
		out.notice("Page %d of %d (%d total). Next: --page %d.", page, pages, *total, page+1)
	case next != nil && *next != "":
		pageFooter(out, shown, total, next)
	default:
		out.notice("Page %d of %d (%d total)", page, pages, *total)
	}
}

func (c *client) getEveryPage(ctx context.Context, path string) ([]byte, error) {
	return c.getPages(ctx, path, url.Values{"limit": {strconv.Itoa(maxListPage)}}, true)
}

func (c *client) getPages(ctx context.Context, path string, query url.Values, all bool) ([]byte, error) {
	data, err := c.get(ctx, path, query)
	if err != nil || !all {
		return data, err
	}
	merged, seen := data, map[string]bool{}
	for page := 1; ; page++ {
		next, err := nextCursor(merged)
		if err != nil {
			return nil, err
		}
		if next == "" {
			return merged, nil
		}
		if seen[next] || page >= maxAllPages {
			return nil, errors.New("the server kept answering with more pages; use --cursor to read them one at a time")
		}
		seen[next] = true
		query.Set("cursor", next)
		more, err := c.get(ctx, path, query)
		if err != nil {
			return nil, err
		}
		if merged, err = appendPage(merged, more); err != nil {
			return nil, err
		}
	}
}

func nextCursor(page []byte) (string, error) {
	fields, err := decode[map[string]json.RawMessage](page)
	if err != nil {
		return "", err
	}
	var next *string
	if raw, found := fields["next_cursor"]; found && json.Unmarshal(raw, &next) != nil {
		return "", errors.New("the server sent a next_cursor the CLI cannot read; check that the CLI and the server versions match")
	}
	if next == nil {
		return "", nil
	}
	return *next, nil
}

func appendPage(base, more []byte) ([]byte, error) {
	baseFields, err := decode[map[string]json.RawMessage](base)
	if err != nil {
		return nil, err
	}
	moreFields, err := decode[map[string]json.RawMessage](more)
	if err != nil {
		return nil, err
	}
	for key, raw := range moreFields {
		if key == "warnings" {
			continue
		}
		var rows []json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			continue
		}
		var have []json.RawMessage
		if json.Unmarshal(baseFields[key], &have) != nil {
			continue
		}
		joined, err := json.Marshal(append(have, rows...))
		if err != nil {
			return nil, err
		}
		baseFields[key] = joined
	}
	baseFields["next_cursor"] = moreFields["next_cursor"]
	return json.Marshal(baseFields)
}

func pageFooter(out *output, shown int, total *int, next *string) {
	if next == nil || *next == "" {
		return
	}
	if total != nil {
		out.notice("Showing %d of %d. More: --cursor %s, or --all for every page.", shown, *total, text(*next))
		return
	}
	out.notice("Showing %d, and more exist. More: --cursor %s, or --all for every page.", shown, text(*next))
}
