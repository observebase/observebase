import { afterEach, describe, expect, it, vi } from "vitest"

import { everythingOffered } from "@/api/me"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { testQueryClient } from "@/test/render"

import { headingInPhoneBar, phoneTitle } from "./phone-title"
import { holdOrder, keepOrder } from "./held-order"
import { initials } from "./initials"
import {
  countLabel,
  isNavItemActive,
  subNavState,
  unreadBadge,
  visibleNavItems,
  type NavItem,
} from "./nav"
import {
  paletteGroups,
  serverEntry,
  type PaletteSource,
  type SearchResult,
} from "./palette-items"
import { hasMoreBelow } from "./scroll-with-more-cue"
import { sidebarShortcut } from "./sidebar-shortcut"
import {
  clampSidebarWidth,
  keyboardWidth,
  parseStoredWidth,
  sidebarDefaultWidth,
  sidebarMaxWidth,
  sidebarMinWidth,
} from "./sidebar-width"
import { storedRows, storeRows } from "./sub-nav"

afterEach(() => {
  localStorage.clear()
})

const result = (partial: Partial<SearchResult>): SearchResult =>
  fixture(componentSchemas.SearchResult, {
    id: "0a1b2c3d-0000-4000-8000-0000000000a1",
    title: "Checkout latency",
    snippet: [],
    url: null,
    folder: null,
    target: null,
    thread_id: null,
    updated_at: "2026-12-01T10:00:00Z",
    ...partial,
  })

describe("visibleNavItems", () => {
  it("shows a Viewer the main pages, Trash and Settings only", () => {
    expect(
      visibleNavItems("viewer", everythingOffered).map((item) => item.label)
    ).toEqual([
      "Home",
      "Alerts",
      "Observations",
      "Services",
      "Dashboards",
      "Metrics",
      "Logs",
      "Traces",
      "Agent Studio",
      "Knowledge Base",
      "Trash",
      "Settings",
    ])
  })

  it("leaves out Agent Studio while the server offers none", () => {
    const labels = visibleNavItems("admin", {
      ...everythingOffered,
      studio: false,
    }).map((item) => item.label)
    expect(labels).not.toContain("Agent Studio")
    expect(labels).toContain("Settings")
  })

  it("shows Editors the action requests while the server offers MCP sources", () => {
    const labels = (mcp_sources: boolean) =>
      visibleNavItems("editor", { ...everythingOffered, mcp_sources }).map(
        (item) => item.label
      )
    expect(labels(true)).toContain("Action requests")
    expect(labels(false)).not.toContain("Action requests")
  })

  it("shows an Admin the pages to manage too", () => {
    expect(
      visibleNavItems("admin", everythingOffered).filter(
        (item) => item.group === "manage"
      )
    ).toHaveLength(6)
  })
})

describe("isNavItemActive", () => {
  it.each([
    ["/", "/", true],
    ["/", "/chats", true],
    ["/", "/chats/c1", true],
    ["/", "/logs", false],
    ["/traces", "/t/abc", true],
    ["/observations", "/o/abc", true],
    ["/dashboards", "/import", true],
    ["/logs", "/logs/loki", true],
    ["/logs", "/logsy", false],
    ["/audit", "/logs/observebase-audit", true],
    ["/logs", "/logs/observebase-audit", false],
  ] as const)("treats %s as active on %s: %s", (to, pathname, active) => {
    expect(isNavItemActive(to, pathname)).toBe(active)
  })
})

describe("subNavState", () => {
  const logs: NavItem = {
    to: "/logs",
    label: "Logs",
    group: "explore",
    minRole: "viewer",
  }
  const rows = [{ id: "loki", paths: ["/logs/loki"] }]

  it("marks the parent as holding the current row", () => {
    expect(subNavState(logs, rows, "/logs/loki")).toEqual({
      parent: "contains-current",
      currentId: "loki",
    })
  })

  it("marks the parent itself when no row matches", () => {
    expect(subNavState(logs, rows, "/logs/other")).toEqual({
      parent: "current",
      currentId: null,
    })
    expect(subNavState(logs, rows, "/traces")).toEqual({
      parent: "none",
      currentId: null,
    })
  })
})

describe("badges", () => {
  it.each([
    [null, null],
    [0, null],
    [-1, null],
    [7, "7"],
    [99, "99"],
    [100, "99+"],
  ])("labels %s unread as %s", (count, label) => {
    expect(unreadBadge(count)).toBe(label)
  })

  it.each([
    [0, false, null],
    [3, false, "3"],
    [5, true, "5+"],
  ])("labels %s shown (more: %s) as %s", (shown, more, label) => {
    expect(countLabel(shown, more)).toBe(label)
  })
})

describe("sidebar width", () => {
  it.each([
    [Number.NaN, sidebarDefaultWidth],
    [Number.POSITIVE_INFINITY, sidebarDefaultWidth],
    [10, sidebarMinWidth],
    [1000, sidebarMaxWidth],
    [250.6, 251],
  ])("clamps %s to %s", (width, clamped) => {
    expect(clampSidebarWidth(width)).toBe(clamped)
  })

  it.each([
    [null, sidebarDefaultWidth],
    ["wide", sidebarDefaultWidth],
    ["-5", sidebarDefaultWidth],
    ["300", 300],
    ["900", sidebarMaxWidth],
  ])("reads the stored width %j as %s", (raw, width) => {
    expect(parseStoredWidth(raw)).toBe(width)
  })

  it.each([
    ["ArrowLeft", false, 240],
    ["ArrowRight", false, 256],
    ["ArrowLeft", true, 208],
    ["ArrowRight", true, 288],
    ["Home", false, sidebarMinWidth],
    ["End", false, sidebarMaxWidth],
    ["Enter", false, sidebarDefaultWidth],
    ["a", false, null],
  ])("moves 248 px by %s (shift %s) to %s", (key, shift, width) => {
    expect(keyboardWidth(248, key, shift)).toBe(width)
  })
})

describe("sidebarShortcut", () => {
  it.each([
    [
      { phone: true, forced: false, collapsed: false, sheetOpen: false },
      "none",
    ],
    [
      { phone: false, forced: true, collapsed: false, sheetOpen: false },
      "open-sheet",
    ],
    [{ phone: false, forced: true, collapsed: false, sheetOpen: true }, "none"],
    [
      { phone: false, forced: false, collapsed: true, sheetOpen: false },
      "expand",
    ],
    [
      { phone: false, forced: false, collapsed: false, sheetOpen: false },
      "collapse",
    ],
  ])("answers %j with %s", (state, action) => {
    expect(sidebarShortcut(state)).toBe(action)
  })
})

describe("stored sidebar rows", () => {
  it("remembers how many rows each list had", () => {
    expect(storedRows("logs")).toBe(0)
    storeRows("logs", 3)
    storeRows("traces", 2)
    expect(storedRows("logs")).toBe(3)
    expect(storedRows("traces")).toBe(2)
  })

  it.each(['{"logs":-2}', '{"logs":1.5}', '{"logs":"3"}', "[1]", "nonsense"])(
    "ignores a stored value of %s",
    (stored) => {
      localStorage.setItem("observebase-sidebar-rows", stored)
      expect(storedRows("logs")).toBe(0)
    }
  )
})

describe("hasMoreBelow", () => {
  it.each([
    [{ scrollTop: 0, clientHeight: 100, scrollHeight: 100 }, false],
    [{ scrollTop: 0, clientHeight: 100, scrollHeight: 101 }, false],
    [{ scrollTop: 0, clientHeight: 100, scrollHeight: 150 }, true],
    [{ scrollTop: 50, clientHeight: 100, scrollHeight: 150 }, false],
  ])("answers %j with %s", (element, more) => {
    expect(hasMoreBelow(element)).toBe(more)
  })
})

describe("initials", () => {
  it.each([
    ["Ada Lovelace", "", "AL"],
    ["ada", "", "AD"],
    ["", "grace.hopper@example.com", "GH"],
    ["  ", "linus@example.com", "LI"],
    ["", "", "?"],
  ])("shortens %j <%s> to %s", (name, email, short) => {
    expect(initials(name, email)).toBe(short)
  })
})

describe("held order", () => {
  it("puts arrivals first and keeps known items where they were", () => {
    const items = [{ id: "c" }, { id: "a" }, { id: "new" }, { id: "b" }]
    expect(keepOrder(["a", "b", "c"], items).map((item) => item.id)).toEqual([
      "new",
      "a",
      "b",
      "c",
    ])
  })

  it("holds the order per query client", () => {
    const client = testQueryClient()
    expect(
      holdOrder(client, [{ id: "a" }, { id: "b" }]).map((item) => item.id)
    ).toEqual(["a", "b"])
    expect(
      holdOrder(client, [{ id: "b" }, { id: "a" }]).map((item) => item.id)
    ).toEqual(["a", "b"])
    expect(
      holdOrder(testQueryClient(), [{ id: "b" }, { id: "a" }]).map(
        (item) => item.id
      )
    ).toEqual(["b", "a"])
  })
})

describe("phone title", () => {
  it.each([
    ["/", [{ label: "Home" }], undefined, { kind: "wordmark" }],
    ["/logs", [], undefined, { kind: "wordmark" }],
    ["/logs", [{ label: "Logs" }], undefined, { kind: "text", label: "Logs" }],
    ["/", [], "Checkout", { kind: "text", label: "Checkout" }],
  ])(
    "titles %s with crumbs %j and override %s",
    (pathname, crumbs, override, title) => {
      expect(phoneTitle(pathname, crumbs, override)).toEqual(title)
    }
  )

  it("puts the heading in the phone bar only when the last crumb repeats it", () => {
    expect(headingInPhoneBar("Logs", [{ label: "Logs" }])).toBe(true)
    expect(headingInPhoneBar("Logs", [{ label: "Traces" }])).toBe(false)
    expect(headingInPhoneBar("Logs", [])).toBe(false)
  })
})

describe("serverEntry", () => {
  it("keeps a dashboard's id and folder", () => {
    expect(
      serverEntry(
        result({
          kind: "dashboard",
          folder: {
            id: "0a1b2c3d-0000-4000-8000-0000000000f1",
            title: "Payments",
          },
        }),
        "http://example.com/d/0a1b2c3d-0000-4000-8000-0000000000a1/checkout?from=now-1h"
      )
    ).toEqual({
      kind: "dashboard",
      id: "0a1b2c3d-0000-4000-8000-0000000000a1",
      label: "Checkout latency",
      secondary: [{ text: "Payments", match: false }],
      path: "/d/0a1b2c3d-0000-4000-8000-0000000000a1/checkout?from=now-1h",
    })
  })

  it("links an observation to its own page whatever the address", () => {
    const entry = serverEntry(
      result({
        kind: "observation",
        snippet: [{ text: "**p99** rose", match: false }],
      }),
      "/elsewhere"
    )
    expect(entry.path).toBe("/o/0a1b2c3d-0000-4000-8000-0000000000a1")
    expect(entry.secondary).toEqual([{ text: "p99 rose", match: false }])
  })

  it.each([
    [
      "comment",
      "comment:0a1b2c3d-0000-4000-8000-0000000000a1",
      "Comment on Checkout latency",
    ],
    [
      "annotation",
      "annotation:0a1b2c3d-0000-4000-8000-0000000000a1",
      "Checkout latency",
    ],
    [
      "saved_search",
      "saved_search:0a1b2c3d-0000-4000-8000-0000000000a1",
      "Checkout latency",
    ],
  ] as const)("labels a %s result", (kind, id, label) => {
    const entry = serverEntry(result({ kind }), "/d/x#comment")
    expect(entry).toMatchObject({ kind, id, label, path: "/d/x" })
  })

  it("drops the workspace base the server puts on an address", async () => {
    history.replaceState(null, "", "/w/payments/search")
    vi.resetModules()
    try {
      const palette = await import("./palette-items")
      expect(
        palette.serverEntry(
          result({ kind: "dashboard" }),
          "/w/payments/d/x/checkout?from=now-1h"
        ).path
      ).toBe("/d/x/checkout?from=now-1h")
    } finally {
      history.replaceState(null, "", "/")
    }
  })
})

describe("paletteGroups", () => {
  const dashboards = Array.from({ length: 10 }, (_, index) => ({
    id: `dash-${index}`,
    title: `Service ${index}`,
  }))
  const sources: PaletteSource[] = [
    { explore: "logs", uid: "loki", name: "Loki", type: "loki" },
    { explore: "traces", uid: "tempo", name: "Tempo", type: "tempo" },
    { explore: "metrics", uid: "prom", name: "Prometheus", type: "prometheus" },
  ]

  function labels(
    query: string,
    results: SearchResult[] = [],
    recent: { id: string; title: string }[] = []
  ) {
    return paletteGroups(
      query,
      dashboards,
      results,
      "viewer",
      everythingOffered,
      sources,
      recent
    ).map(
      (group) => [group.value, group.items.map((item) => item.label)] as const
    )
  }

  it("lists pages, a few dashboards, recent observations and actions before typing", () => {
    const groups = Object.fromEntries(
      labels("", [], [{ id: "o1", title: "Slow checkout" }])
    )
    expect(groups.Pages).toContain("Inbox")
    expect(groups.Pages).not.toContain("Users")
    expect(groups.Dashboards).toHaveLength(8)
    expect(groups.Sources).toBeUndefined()
    expect(groups["Recent observations"]).toEqual(["Slow checkout"])
    expect(groups.Actions).toEqual([
      "New observation",
      "Ask Observer",
      "Import a dashboard",
    ])
    expect(groups.Help).toEqual(["Help and docs", "Keyboard shortcuts"])
    expect(groups.Account).toEqual(["Switch theme", "Sign out"])
    expect(groups.Search).toBeUndefined()
  })

  it("lists Agent Studio as a page only while the server offers it", () => {
    const pages = (studio: boolean) =>
      paletteGroups(
        "studio",
        dashboards,
        [],
        "viewer",
        { ...everythingOffered, studio },
        sources
      )
        .find((group) => group.value === "Pages")
        ?.items.map((item) => item.label) ?? []
    expect(pages(true)).toEqual(["Agent Studio"])
    expect(pages(false)).toEqual([])
  })

  it("filters by the query and adds server results and a search-all entry", () => {
    const results = [
      result({
        kind: "dashboard",
        id: "dash-1",
        title: "Service 1",
        url: "/d/dash-1",
      }),
      result({
        kind: "dashboard",
        id: "0a1b2c3d-0000-4000-8000-0000000000d9",
        title: "Other service",
        url: "/d/other",
      }),
      result({ kind: "observation", title: "Service outage", url: "/o/x" }),
      result({ kind: "annotation", title: "Service deploy", url: null }),
    ]
    expect(labels(" Service ", results)).toEqual([
      ["Pages", ["Services"]],
      [
        "Dashboards",
        [...dashboards.map((dashboard) => dashboard.title), "Other service"],
      ],
      ["Observations", ["Service outage"]],
      ["Search", ['See all results for "Service"']],
    ])
  })

  it("matches sources by name, page or language", () => {
    expect(Object.fromEntries(labels("tempo")).Sources).toEqual(["Tempo"])
    const [entry] = must(
      paletteGroups("prom", [], [], "admin", everythingOffered, sources).find(
        (group) => group.value === "Sources"
      )
    ).items
    expect(entry).toMatchObject({
      kind: "source",
      secondary: "Metrics, PromQL",
      path: "/explore/metrics/prom",
      type: "prometheus",
    })
  })

  it("shows no server results for a one-letter query", () => {
    const groups = Object.fromEntries(
      labels("o", [result({ kind: "observation", title: "o", url: "/o/x" })])
    )
    expect(groups.Observations).toBeUndefined()
    expect(groups.Search).toBeUndefined()
  })
})
