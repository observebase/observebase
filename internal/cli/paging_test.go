package cli

import (
	"strconv"
	"testing"
)

func TestNumberedPages(t *testing.T) {
	t.Parallel()
	row := `{"id":"` + id1 + `","title":"Checkout","latest_version":3,"view_count":7,"updated_at":"` + at1 + `","updated_by":{"name":"Ada"},"folder":{"title":"Shop"}}`
	header := "ID\tTITLE\tVERSION\tVIEWS\tUPDATED\tUPDATED BY\tFOLDER"
	line := id1 + "\tCheckout\t3\t7\t2026-01-02T03:04Z\tAda\tShop"
	page := func(total int, next string) string {
		return `{"dashboards":[` + row + `],"next_cursor":` + next + `,"total_count":` + strconv.Itoa(total) + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "--page turns into an offset of whole pages",
			args:  []string{"dashboards", "list", "--page", "3", "--limit", "2"},
			calls: []call{{req: "GET dashboards?limit=2&offset=4", reply: page(5, "null")}},
			out:   tab(header, line),
			err:   "Page 3 of 3 (5 total)\n",
		},
		{
			name:  "the first page needs no offset flag and is named",
			args:  []string{"dashboards", "list", "--limit", "2"},
			calls: []call{{req: "GET dashboards?limit=2", reply: page(5, `"n"`)}},
			out:   tab(header, line),
			err:   "Page 1 of 3 (5 total). Next: --page 2.\n",
		},
		{
			name:  "a total that fills a page exactly has no extra page",
			args:  []string{"dashboards", "list", "--limit", "2"},
			calls: []call{{req: "GET dashboards?limit=2", reply: page(4, `"n"`)}},
			out:   tab(header, line),
			err:   "Page 1 of 2 (4 total). Next: --page 2.\n",
		},
		{
			name:  "no rows still count as one page",
			args:  []string{"dashboards", "list"},
			calls: []call{{req: "GET dashboards?limit=50", reply: `{"dashboards":[],"next_cursor":null,"total_count":0}`}},
			out:   tab(header),
			err:   "Page 1 of 1 (0 total)\n",
		},
		{
			name:  "a cursor read keeps the hint to read on",
			args:  []string{"dashboards", "list", "--limit", "1", "--cursor", "c1"},
			calls: []call{{req: "GET dashboards?cursor=c1&limit=1", reply: page(5, `"c2"`)}},
			out:   tab(header, line),
			err:   "Showing 1 of 5. More: --cursor c2, or --all for every page.\n",
		},
		{
			name:  "the last cursor page prints no footer",
			args:  []string{"dashboards", "list", "--cursor", "c1"},
			calls: []call{{req: "GET dashboards?cursor=c1&limit=50", reply: page(5, "null")}},
			out:   tab(header, line),
		},
		{
			name: "--all prints no page footer",
			args: []string{"dashboards", "list", "--all"},
			calls: []call{
				{req: "GET dashboards?limit=50", reply: page(2, `"c2"`)},
				{req: "GET dashboards?cursor=c2&limit=50", reply: page(2, "null")},
			},
			out: tab(header, line, line),
		},
		{
			name:  "--json stays the raw answer with no footer",
			args:  []string{"dashboards", "list", "--page", "2", "--json"},
			calls: []call{{req: "GET dashboards?limit=50&offset=50", reply: page(80, "null")}},
			out:   "{reply:0}\n",
		},
		{name: "--page cannot meet --cursor", args: []string{"dashboards", "list", "--page", "2", "--cursor", "c"}, code: 2, err: "--page counts from the first row, so it cannot be combined with --cursor or --all\n"},
		{name: "--page cannot meet --all", args: []string{"dashboards", "list", "--page", "2", "--all"}, code: 2, err: "--page counts from the first row, so it cannot be combined with --cursor or --all\n"},
		{name: "--page 0 is refused", args: []string{"dashboards", "list", "--page", "0"}, code: 2, err: "--page must be 1 or more\n"},
		{name: "users list checks its own --page beside invites", args: []string{"users", "list", "--page", "0"}, code: 2, err: "--page must be 1 or more\n"},
		{name: "members list checks its own --page beside superusers", args: []string{"members", "list", "w1", "--page", "2", "--cursor", "c"}, code: 2, err: "--page counts from the first row, so it cannot be combined with --cursor or --all\n"},
		{name: "a page past the offset limit is refused", args: []string{"dashboards", "list", "--page", "2002"}, code: 2, err: "--page can be at most 2001 at --limit 50\n"},
		{
			name:  "a page past the last one says so",
			args:  []string{"dashboards", "list", "--page", "5", "--limit", "20"},
			calls: []call{{req: "GET dashboards?limit=20&offset=80", reply: `{"dashboards":[],"next_cursor":null,"total_count":30}`}},
			out:   tab(header),
			err:   "Page 5 is past the last page, 2 (30 total).\n",
		},
		{name: "a negative --page is refused", args: []string{"dashboards", "list", "--page", "-2"}, code: 2, err: "--page must be 1 or more\n"},
		{name: "--page cannot meet --follow", args: []string{"audit", "search", "--follow", "--page", "2"}, code: 2, err: "--follow prints the events recorded from now on, so it cannot be combined with --all, --cursor, --page, --limit, --from or --to\n"},
		{
			name:  "a webhook's deliveries page by their own default size",
			args:  []string{"webhooks", "deliveries", id1, "--page", "2"},
			calls: []call{{req: "GET webhooks/" + id1 + "/deliveries?limit=20&offset=20", reply: `{"deliveries":[],"next_cursor":null,"total_count":30}`}},
			err:   "No deliveries yet\n",
		},
	})
}
