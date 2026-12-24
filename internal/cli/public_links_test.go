package cli

import (
	"testing"
	"time"
)

func TestPublicLinks(t *testing.T) {
	t.Parallel()
	link := func(fields string) string {
		return `{"id":"` + id2 + `","prefix":"pub_abcdefgh","label":"Wall","variables":"frozen","selections":{},"expires_at":null,"created_by":{"kind":"user","id":"` + id3 + `","name":"Ada"},"created_at":"` + at1 + `","last_viewed_at":"` + at1 + `","expired":false,"usable":true,"unusable_reason":null,"state":"active"` + fields + `}`
	}
	rcaLink := func(fields string) string {
		return `{"id":"` + id2 + `","revision":2,"prefix":"pub_abcdefgh","expires_at":null,"created_by":{"kind":"service_account","id":"` + id3 + `","name":"bot","origin":"cli","client":null,"run_id":null,"label":"bot"},"created_at":"` + at1 + `","last_viewed_at":null,"expired":false,"state":"active"` + fields + `}`
	}
	created := func(body, url string) string { return `{"link":` + body + `,"token":"pub_secret","url":"` + url + `"}` }
	dashboardLinks := "dashboards/" + id1 + "/public-links"
	rcaLinks := "observations/" + id1 + "/rcas/2/public-links"
	runCases(t, []cliCase{
		{
			name:  "list prints each link with why it does not open",
			args:  []string{"dashboards", "public-links", "list", id1},
			calls: []call{{req: "GET " + dashboardLinks, reply: `{"public_links":[` + link("") + `,` + link(`,"label":"","expires_at":"`+at1+`","last_viewed_at":null,"expired":true,"usable":false,"unusable_reason":"expired","state":"expired"`) + `,` + link(`,"variables":"free","usable":false,"unusable_reason":"user_scoped"`) + `]}`}},
			out: tab("ID\tPREFIX\tLABEL\tVARIABLES\tEXPIRES\tSTATUS\tLAST VIEWED\tCREATED BY",
				id2+"\tpub_abcdefgh\tWall\tfrozen\tnever\tactive\t2026-01-02T03:04Z\tAda",
				id2+"\tpub_abcdefgh\t-\tfrozen\t2026-01-02T03:04Z\texpired\t-\tAda",
				id2+"\tpub_abcdefgh\tWall\tfree\tnever\tnot usable (user_scoped)\t2026-01-02T03:04Z\tAda"),
		},
		{name: "list says when there are none", args: []string{"dashboards", "public-links", "list", id1}, calls: []call{{req: "GET " + dashboardLinks, reply: `{"public_links":[]}`}}, err: "No public links yet\n"},
		{name: "list --json prints the body", args: []string{"--json", "dashboards", "public-links", "list", id1}, calls: []call{{req: "GET " + dashboardLinks, reply: `{"public_links":[]}`}}, out: "{reply:0}\n"},
		{name: "list reports a missing Manage", args: []string{"dashboards", "public-links", "list", id1}, calls: []call{{req: "GET " + dashboardLinks, status: 403, reply: `{"error":"your role does not allow this","code":"forbidden_role","needed_access":"manage"}`}}, code: 1, err: "your role does not allow this (forbidden_role)\nIt needs Manage on the folder, which a key has only as an Admin service account or on a folder its service account created.\n"},
		{name: "list refuses a bad id", args: []string{"dashboards", "public-links", "list", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "dashboards", "public-links", "list", id1}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "create prints the address once on standard output",
			args:  []string{"dashboards", "public-links", "create", id1, "--label", "Wall", "--variables", "free", "--var", "env=prod", "--var", "env=dev", "--expires", "2026-12-01T00:00:00Z"},
			calls: []call{{req: "POST " + dashboardLinks, body: `{"label":"Wall","variables":"free","selections":{"env":["prod","dev"]},"expires_at":"2026-12-01T00:00:00Z"}`, status: 201, reply: created(link(`,"expires_at":"2026-12-01T00:00:00Z"`), "https://observebase.example/p/pub_secret")}},
			out:   "https://observebase.example/p/pub_secret\n",
			err:   "Created public link " + id2 + ", expires 2026-12-01T00:00Z\nThe address is shown only now; copy it. Revoke the link with `observebase dashboards public-links revoke`.\n",
		},
		{
			name:  "create -q still prints the address",
			args:  []string{"-q", "dashboards", "public-links", "create", id1},
			calls: []call{{req: "POST " + dashboardLinks, body: `{"variables":"frozen"}`, status: 201, reply: created(link(""), "https://observebase.example/p/pub_secret")}},
			out:   "https://observebase.example/p/pub_secret\n",
		},
		{
			name:  "create takes an expiry as a span from now",
			args:  []string{"-q", "dashboards", "public-links", "create", id1, "--expires", "7d"},
			calls: []call{{req: "*", status: 201, reply: created(link(""), "https://observebase.example/p/pub_secret")}},
			out:   "https://observebase.example/p/pub_secret\n",
		},
		{name: "create --json prints the body", args: []string{"--json", "dashboards", "public-links", "create", id1}, calls: []call{{req: "POST " + dashboardLinks, body: `{"variables":"frozen"}`, status: 201, reply: created(link(""), "https://observebase.example/p/pub_secret")}}, out: "{reply:0}\n"},
		{name: "create refuses an unknown mode", args: []string{"dashboards", "public-links", "create", id1, "--variables", "open"}, code: 2, err: "--variables must be frozen or free, not \"open\"\n"},
		{name: "create refuses a bad value", args: []string{"dashboards", "public-links", "create", id1, "--var", "env"}, code: 2, err: "--var takes name=value, such as --var service=checkout; repeat it for more values\n"},
		{name: "create refuses a bad expiry", args: []string{"dashboards", "public-links", "create", id1, "--expires", "soon"}, code: 2, err: "--expires \"soon\" is not a time; use a span from now with m, h or d such as 7d, or an RFC 3339 time such as 2026-12-01T00:00:00Z\n"},
		{name: "create refuses a bad id", args: []string{"dashboards", "public-links", "create", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "create reports a personal folder", args: []string{"dashboards", "public-links", "create", id1}, calls: []call{{req: "POST " + dashboardLinks, body: `{"variables":"frozen"}`, status: 409, reply: `{"error":"move it first","code":"personal_folder"}`}}, code: 1, err: "move it first (personal_folder)\n"},
		{name: "create reports an unreadable reply", args: []string{"dashboards", "public-links", "create", id1}, calls: []call{{req: "*", status: 201, reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "update sets a new expiry", args: []string{"dashboards", "public-links", "update", id1, id2, "--expires", "2026-12-01T00:00:00Z"}, calls: []call{{req: "PATCH " + dashboardLinks + "/" + id2, body: `{"expires_at":"2026-12-01T00:00:00Z"}`, reply: link(`,"expires_at":"2026-12-01T00:00:00Z"`)}}, out: "Changed public link " + id2 + ", expires 2026-12-01T00:00Z\n"},
		{name: "update takes never", args: []string{"dashboards", "public-links", "update", id1, id2, "--expires", "never"}, calls: []call{{req: "PATCH " + dashboardLinks + "/" + id2, body: `{"expires_at":null}`, reply: link("")}}, out: "Changed public link " + id2 + ", expires never\n"},
		{name: "update takes a span from now", args: []string{"dashboards", "public-links", "update", id1, id2, "--expires", "7d"}, calls: []call{{req: "*", reply: link("")}}, out: "Changed public link " + id2 + ", expires never\n"},
		{name: "update --json prints the body", args: []string{"--json", "dashboards", "public-links", "update", id1, id2, "--expires", "never"}, calls: []call{{req: "PATCH " + dashboardLinks + "/" + id2, body: `{"expires_at":null}`, reply: link("")}}, out: "{reply:0}\n"},
		{name: "update needs an expiry", args: []string{"dashboards", "public-links", "update", id1, id2}, code: 2, err: "--expires is required; give a span such as 7d, an RFC 3339 time, or never\n"},
		{name: "update refuses a bad expiry", args: []string{"dashboards", "public-links", "update", id1, id2, "--expires", "soon"}, code: 2, err: "--expires \"soon\" is not a time; use a span from now with m, h or d such as 7d, or an RFC 3339 time such as 2026-12-01T00:00:00Z\n"},
		{name: "update refuses a bad link id", args: []string{"dashboards", "public-links", "update", id1, "x", "--expires", "7d"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "update reports a past expiry", args: []string{"dashboards", "public-links", "update", id1, id2, "--expires", "2001-01-01T00:00:00Z"}, calls: []call{{req: "PATCH " + dashboardLinks + "/" + id2, body: `{"expires_at":"2001-01-01T00:00:00Z"}`, status: 422, reply: `{"error":"in the past","code":"invalid_expiry"}`}}, code: 1, err: "in the past (invalid_expiry)\n"},
		{name: "rca update sets a new expiry", args: []string{"o", "rca-links", "update", id1, id2, "--expires", "never"}, calls: []call{{req: "PATCH observations/" + id1 + "/public-links/" + id2, body: `{"expires_at":null}`, reply: rcaLink("")}}, out: "Changed public link " + id2 + ", expires never\n"},
		{name: "revoke revokes it", args: []string{"dashboards", "public-links", "revoke", id1, id2, "--yes"}, calls: []call{{req: "DELETE " + dashboardLinks + "/" + id2, status: 204}}, out: "Revoked public link " + id2 + "\n"},
		{name: "revoke --json prints nothing", args: []string{"--json", "dashboards", "public-links", "revoke", id1, id2, "--yes"}, calls: []call{{req: "DELETE " + dashboardLinks + "/" + id2, status: 204}}},
		{name: "revoke needs --yes", args: []string{"dashboards", "public-links", "revoke", id1, id2}, code: 2, err: "revoking " + id2 + " stops its address for everyone and cannot be undone; rerun with --yes\n"},
		{name: "revoke refuses a bad link id", args: []string{"dashboards", "public-links", "revoke", id1, "x", "--yes"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "revoke refuses a bad dashboard id", args: []string{"dashboards", "public-links", "revoke", "x", id2, "--yes"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "revoke reports a missing link", args: []string{"dashboards", "public-links", "revoke", id1, id2, "--yes"}, calls: []call{{req: "DELETE " + dashboardLinks + "/" + id2, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "revoke takes two ids", args: []string{"dashboards", "public-links", "revoke", id1}, code: 2, err: "observebase dashboards public-links revoke takes one dashboard id and one link id\n"},
		{
			name:  "rca list prints each link of the revision",
			args:  []string{"o", "rca-links", "list", id1, "2"},
			calls: []call{{req: "GET " + rcaLinks, reply: `{"public_links":[` + rcaLink("") + `,` + rcaLink(`,"expires_at":"`+at1+`","expired":true,"state":"expired"`) + `]}`}},
			out: tab("ID\tREVISION\tPREFIX\tEXPIRES\tSTATUS\tLAST VIEWED\tCREATED BY",
				id2+"\t2\tpub_abcdefgh\tnever\tactive\t-\tbot",
				id2+"\t2\tpub_abcdefgh\t2026-01-02T03:04Z\texpired\t-\tbot"),
		},
		{name: "rca list says when there are none", args: []string{"o", "rca-links", "list", id1, "2"}, calls: []call{{req: "GET " + rcaLinks, reply: `{"public_links":[]}`}}, err: "No public links yet\n"},
		{name: "rca list refuses a bad revision", args: []string{"o", "rca-links", "list", id1, "0"}, code: 2, err: "\"0\" is not a revision; a revision is a positive number\n"},
		{name: "rca list refuses a bad id", args: []string{"o", "rca-links", "list", "x", "2"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "rca list reports a missing revision", args: []string{"o", "rca-links", "list", id1, "2"}, calls: []call{{req: "GET " + rcaLinks, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "rca create prints the address once",
			args:  []string{"o", "rca-links", "create", id1, "2", "--expires", "2026-12-01T00:00:00Z"},
			calls: []call{{req: "POST " + rcaLinks, body: `{"expires_at":"2026-12-01T00:00:00Z"}`, status: 201, reply: created(rcaLink(`,"expires_at":"2026-12-01T00:00:00Z"`), "https://observebase.example/rca/pub_secret")}},
			out:   "https://observebase.example/rca/pub_secret\n",
			err:   "Created public link " + id2 + ", expires 2026-12-01T00:00Z\nThe address is shown only now; copy it. Revoke the link with `observebase o rca-links revoke`.\n",
		},
		{name: "rca create sends an empty body without an expiry", args: []string{"-q", "o", "rca-links", "create", id1, "2"}, calls: []call{{req: "POST " + rcaLinks, body: `{}`, status: 201, reply: created(rcaLink(""), "https://observebase.example/rca/pub_secret")}}, out: "https://observebase.example/rca/pub_secret\n"},
		{name: "rca create refuses a bad expiry", args: []string{"o", "rca-links", "create", id1, "2", "--expires", "0d"}, code: 2, err: "--expires \"0d\" is not a time; use a span from now with m, h or d such as 7d, or an RFC 3339 time such as 2026-12-01T00:00:00Z\n"},
		{name: "rca create refuses a bad revision", args: []string{"o", "rca-links", "create", id1, "two"}, code: 2, err: "\"two\" is not a revision; a revision is a positive number\n"},
		{name: "rca create refuses a bad id", args: []string{"o", "rca-links", "create", "x", "2"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "rca create reports a user scoped revision", args: []string{"o", "rca-links", "create", id1, "2"}, calls: []call{{req: "POST " + rcaLinks, body: `{}`, status: 422, reply: `{"error":"depends on the viewer","code":"user_scoped"}`}}, code: 1, err: "depends on the viewer (user_scoped)\n"},
		{name: "rca revoke revokes it", args: []string{"o", "rca-links", "revoke", id1, id2, "--yes"}, calls: []call{{req: "DELETE observations/" + id1 + "/public-links/" + id2, status: 204}}, out: "Revoked public link " + id2 + "\n"},
		{name: "rca revoke needs --yes", args: []string{"o", "rca-links", "revoke", id1, id2}, code: 2, err: "revoking " + id2 + " stops its address for everyone and cannot be undone; rerun with --yes\n"},
		{name: "rca revoke needs a key", bare: true, args: []string{"--server", "{server}", "o", "rca-links", "revoke", id1, id2, "--yes"}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestAnExpiryIsATimeOrASpanFromNow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ raw, want string }{
		{"", ""},
		{" 7d ", "2026-12-11T10:00:00Z"},
		{"12h", "2026-12-04T22:00:00Z"},
		{"30m", "2026-12-04T10:30:00Z"},
		{"2027-01-01T00:00:00Z", "2027-01-01T00:00:00Z"},
	} {
		if got, err := parseExpiry(tc.raw, now); err != nil || got != tc.want {
			t.Errorf("parseExpiry(%q) = %q, %v; want %q", tc.raw, got, err, tc.want)
		}
	}
	for _, raw := range []string{"7", "-1d", "1w", "0h", "tomorrow"} {
		if _, err := parseExpiry(raw, now); err == nil {
			t.Errorf("parseExpiry(%q) was accepted", raw)
		}
	}
}
