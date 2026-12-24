import { QueryClientProvider } from "@tanstack/react-query"
import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import type { DashboardSearch } from "@/dashboards/search"
import type { Dashboard, Variable } from "@/spec"
import { problem, serveApi } from "@/test/api-routes"
import { must } from "@/test/must"
import { renderWithProviders, testQueryClient } from "@/test/render"

import { PublicLinksSection } from "./public-links-section"
import {
  expiryDraft,
  expiryFor,
  frozenSelections,
  frozenValuesText,
  linkStatus,
  modeLabel,
} from "./public-links"
import {
  PublicLinkUnavailable,
  PublicLoadError,
  PublicPage,
  type SetPublicSearch,
} from "./public-page"
import { PublicPageSkeleton } from "./public-page-skeleton"
import {
  isLinkGoneError,
  publicDashboardQuery,
  useLinkGone,
  type PublicDashboard,
} from "./queries"
import { availableOnPublicLink, viewerMayChoose, viewerVars } from "./supported"

const dashboardId = "11111111-1111-4111-8111-111111111111"
const route = { path: "/", url: "/" }

const env: Variable = { name: "env", type: "custom", options: ["prod", "dev"] }
const region: Variable = { name: "region", type: "constant", value: "eu" }
const team: Variable = { name: "team", type: "textbox" }

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("supported", () => {
  it.each([
    ["timeseries", true],
    ["text", true],
    ["dashlist", false],
    ["news", false],
    ["geomap", false],
  ])("a %s panel is available on a public link: %s", (type, available) => {
    expect(availableOnPublicLink(type)).toBe(available)
  })

  it.each([
    ["free", env, true],
    ["frozen", env, false],
    ["free", team, false],
  ] as const)(
    "in %s mode a viewer may choose some variables",
    (mode, variable, may) => {
      expect(viewerMayChoose(mode, variable)).toBe(may)
    }
  )

  it("takes the viewer's values only for variables they may choose", () => {
    expect(
      viewerVars(
        "free",
        [env, team],
        { env: ["prod"], team: ["a"] },
        { env: ["dev"], team: ["b"], other: ["x"] }
      )
    ).toEqual({ env: ["dev"], team: ["a"] })
    expect(
      viewerVars("frozen", [env], { env: ["prod"] }, { env: ["dev"] })
    ).toEqual({
      env: ["prod"],
    })
  })
})

describe("public links", () => {
  const now = new Date(2026, 11, 4, 12).getTime()

  it.each([
    ["none", "", { ok: true, expiresAt: null }],
    [
      "1d",
      "",
      { ok: true, expiresAt: new Date(now + 86_400_000).toISOString() },
    ],
    [
      "30d",
      "",
      { ok: true, expiresAt: new Date(now + 30 * 86_400_000).toISOString() },
    ],
    ["date", "", { ok: false, problem: "Choose a date." }],
    ["date", "2026-02-30", { ok: false, problem: "Choose a date." }],
    [
      "date",
      "2026-12-03",
      { ok: false, problem: "Choose today or a later date." },
    ],
    [
      "date",
      "2026-12-04",
      { ok: true, expiresAt: new Date(2026, 11, 5).toISOString() },
    ],
  ] as const)("expiry %s %s", (choice, date, expiry) => {
    expect(expiryFor(choice, date, now)).toEqual(expiry)
  })

  it("starts a change of expiry from the link's own last day", () => {
    expect(expiryDraft(null)).toEqual({ choice: "none", date: "" })
    expect(expiryDraft(new Date(2026, 11, 5).toISOString())).toEqual({
      choice: "date",
      date: "2026-12-04",
    })
    expect(expiryDraft(new Date(2026, 11, 5, 9, 30).toISOString())).toEqual({
      choice: "date",
      date: "2026-12-05",
    })
  })

  it.each([
    [null, null],
    ["expired", "Expired"],
    ["user_scoped", "Not usable: uses the viewer's identity"],
  ] as const)("describes a link that cannot be used: %s", (reason, text) => {
    expect(linkStatus({ unusable_reason: reason })).toBe(text)
  })

  it("names the variables mode", () => {
    expect(modeLabel("frozen")).toBe("Frozen variables")
    expect(modeLabel("free")).toBe("Free variables")
  })

  it("freezes only non-empty values of the dashboard's variables", () => {
    expect(
      frozenSelections([env, team], { env: ["prod"], team: [], gone: ["x"] })
    ).toEqual({ env: ["prod"] })
    expect(frozenSelections(undefined, { env: ["prod"] })).toEqual({})
  })

  it.each<
    [
      { variables: "free" | "frozen"; selections: Record<string, string[]> },
      string | null,
    ]
  >([
    [{ variables: "free", selections: {} }, null],
    [
      { variables: "frozen", selections: {} },
      "Uses the dashboard's default values",
    ],
    [
      {
        variables: "frozen",
        selections: { env: ["prod", "dev"], team: ["a"] },
      },
      "env: prod, dev; team: a",
    ],
  ])("lists the frozen values", (link, text) => {
    expect(frozenValuesText(link)).toBe(text)
  })
})

describe("isLinkGoneError", () => {
  const gone = new ApiError(404, "not_found", "gone")
  it.each([
    [["public", "t", "panel"], gone, true],
    [["public", "t"], gone, false],
    [["public", "u", "panel"], gone, false],
    [
      ["public", "t", "panel"],
      new ApiError(404, "panel_not_found", "x"),
      false,
    ],
    [["public", "t", "panel"], new ApiError(500, "not_found", "x"), false],
    ["public", gone, false],
  ])("decides whether %j means the link is gone", (key, error, isGone) => {
    expect(isLinkGoneError(key, "t", error)).toBe(isGone)
  })

  it("flags the link gone when a later public request answers not found", async () => {
    const queryClient = testQueryClient()
    const { result } = renderHook(() => useLinkGone("t"), {
      wrapper: ({ children }) => (
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      ),
    })
    expect(result.current).toBe(false)
    await act(() =>
      queryClient
        .query({
          queryKey: ["public", "t", "panel", "p1"],
          queryFn: () => Promise.reject(new ApiError(404, "not_found", "gone")),
        })
        .catch(() => undefined)
    )
    expect(result.current).toBe(true)
  })
})

describe("PublicLinksSection", () => {
  function link(partial: object) {
    return {
      id: "l1",
      prefix: "pl_abc",
      label: "",
      variables: "free",
      selections: {},
      expires_at: null,
      created_by: { kind: "user", id: "u1", name: "Ada" },
      created_at: "2026-11-01T00:00:00Z",
      last_viewed_at: null,
      expired: false,
      usable: true,
      unusable_reason: null,
      state: "active",
      ...partial,
    }
  }

  it("creates a frozen link with the selected values and shows its address once", async () => {
    const api = serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: { public_links: [] },
      [`POST /dashboards/${dashboardId}/public-links`]: {
        link: link({}),
        token: "secret",
        url: "https://o.io/p/secret",
      },
    })
    const { user } = renderWithProviders(
      <PublicLinksSection
        dashboardId={dashboardId}
        variables={[env, team]}
        vars={{ env: ["prod"], team: [] }}
      />
    )
    expect(await screen.findByText("No public link yet")).toBeInTheDocument()
    await user.type(screen.getByRole("textbox", { name: "Label" }), " Board ")
    await user.click(screen.getByRole("button", { name: "Create public link" }))
    expect(
      await screen.findByRole("textbox", { name: "Public link" })
    ).toHaveValue("https://o.io/p/secret")
    expect(
      screen.getByText("Copy it now. It is not shown again.")
    ).toBeInTheDocument()
    expect(screen.getByRole("textbox", { name: "Label" })).toHaveValue("")
    expect(
      api.calls("POST", `/dashboards/${dashboardId}/public-links`)[0]?.body
    ).toEqual({
      label: "Board",
      variables: "frozen",
      selections: { env: ["prod"] },
      expires_at: null,
    })
  })

  it("creates a free link on a chosen date and refuses a missing date", async () => {
    const api = serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: { public_links: [] },
      [`POST /dashboards/${dashboardId}/public-links`]: problem(
        403,
        "admins_only_folder",
        "The dashboard is in an Admins-only folder."
      ),
    })
    const { user } = renderWithProviders(
      <PublicLinksSection
        dashboardId={dashboardId}
        variables={[env]}
        vars={{}}
      />
    )
    await user.click(screen.getByRole("combobox", { name: "Variables" }))
    await user.click(
      await screen.findByRole("option", { name: "Free: viewers choose" })
    )
    await user.click(screen.getByRole("combobox", { name: "Expires" }))
    await user.click(await screen.findByRole("option", { name: "On a date" }))
    await user.click(screen.getByRole("button", { name: "Create public link" }))
    expect(screen.getByText("Choose a date.")).toBeInTheDocument()
    expect(
      api.calls("POST", `/dashboards/${dashboardId}/public-links`)
    ).toHaveLength(0)

    await user.type(screen.getByLabelText("Stops working after"), "2999-01-02")
    await user.click(screen.getByRole("button", { name: "Create public link" }))
    expect(
      await screen.findByText("The dashboard is in an Admins-only folder.")
    ).toBeInTheDocument()
    expect(
      api.calls("POST", `/dashboards/${dashboardId}/public-links`)[0]?.body
    ).toEqual({
      variables: "free",
      selections: {},
      expires_at: new Date(2999, 0, 3).toISOString(),
    })
  })

  it("lists links with their state and revokes one after confirming", async () => {
    let links = [
      link({
        label: "Board",
        variables: "frozen",
        selections: { env: ["prod"] },
        expires_at: "2026-12-31T00:00:00Z",
        unusable_reason: "restricted_datasource",
        last_viewed_at: "2026-12-01T00:00:00Z",
      }),
    ]
    const api = serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: () => ({
        public_links: links,
      }),
      [`DELETE /dashboards/${dashboardId}/public-links/l1`]: () => {
        links = []
        return null
      },
    })
    const { user } = renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    expect(await screen.findByText("Board")).toBeInTheDocument()
    expect(screen.getByText("Frozen variables")).toBeInTheDocument()
    expect(screen.getByText("env: prod")).toBeInTheDocument()
    expect(screen.getByText(/Expires/)).toBeInTheDocument()
    expect(
      screen.getByText("Not usable: reads a datasource only Admins can query")
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "Revoke public link pl_abc" })
    )
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Revoke link" })
    )
    expect(await screen.findByText("No public link yet")).toBeInTheDocument()
    expect(
      api.calls("DELETE", `/dashboards/${dashboardId}/public-links/l1`)
    ).toHaveLength(1)
  })

  it("clears the new link's address when that link is revoked, not another", async () => {
    let links = [link({ id: "l0", prefix: "pl_old" })]
    serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: () => ({
        public_links: links,
      }),
      [`POST /dashboards/${dashboardId}/public-links`]: () => {
        links = [link({}), ...links]
        return { link: link({}), token: "secret", url: "https://o.io/p/secret" }
      },
      [`DELETE /dashboards/${dashboardId}/public-links/l0`]: () => {
        links = links.filter((item) => item.id !== "l0")
        return null
      },
      [`DELETE /dashboards/${dashboardId}/public-links/l1`]: () => {
        links = links.filter((item) => item.id !== "l1")
        return null
      },
    })
    const { user } = renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    await user.click(
      await screen.findByRole("button", { name: "Create public link" })
    )
    const address = await screen.findByRole("textbox", { name: "Public link" })

    async function revoke(prefix: string) {
      await user.click(
        await screen.findByRole("button", {
          name: `Revoke public link ${prefix}`,
        })
      )
      const dialog = await screen.findByRole("alertdialog")
      await user.click(
        within(dialog).getByRole("button", { name: "Revoke link" })
      )
      await waitFor(() =>
        expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
      )
    }

    await revoke("pl_old")
    expect(address).toBeInTheDocument()
    await revoke("pl_abc")
    expect(await screen.findByText("No public link yet")).toBeInTheDocument()
    expect(screen.queryByRole("textbox", { name: "Public link" })).toBeNull()
    expect(screen.queryByText("Copy it now. It is not shown again.")).toBeNull()
  })

  it("changes when a link expires, starting from its current expiry", async () => {
    const api = serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: {
        public_links: [link({ expires_at: null })],
      },
      [`PATCH /dashboards/${dashboardId}/public-links/l1`]: link({
        expires_at: new Date(2999, 0, 3).toISOString(),
      }),
    })
    const { user } = renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    await user.click(
      await screen.findByRole("button", {
        name: "Change when public link pl_abc expires",
      })
    )
    const dialog = await screen.findByRole("dialog", {
      name: "Change when this link expires",
    })
    expect(
      within(dialog).getByRole("combobox", { name: "Expires" })
    ).toHaveTextContent("No expiry")
    await user.click(within(dialog).getByRole("combobox", { name: "Expires" }))
    await user.click(await screen.findByRole("option", { name: "On a date" }))
    await user.type(
      within(dialog).getByLabelText("Stops working after"),
      "2999-01-02"
    )
    await user.click(
      within(dialog).getByRole("button", { name: "Save expiry" })
    )
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(
      api.calls("PATCH", `/dashboards/${dashboardId}/public-links/l1`)[0]?.body
    ).toEqual({ expires_at: new Date(2999, 0, 3).toISOString() })
  })

  it("keeps the expiry dialog open with the server's reason", async () => {
    serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: {
        public_links: [link({ expires_at: null })],
      },
      [`PATCH /dashboards/${dashboardId}/public-links/l1`]: problem(
        422,
        "too_many_links",
        "Too many links."
      ),
    })
    const { user } = renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    await user.click(
      await screen.findByRole("button", {
        name: "Change when public link pl_abc expires",
      })
    )
    const dialog = await screen.findByRole("dialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Save expiry" })
    )
    expect(
      await within(dialog).findByText(/already has 20 working public links/)
    ).toBeInTheDocument()
  })

  it("keeps the dialog open with the problem when revoking fails, and closes on a link already gone", async () => {
    let status = 500
    serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: {
        public_links: [link({})],
      },
      [`DELETE /dashboards/${dashboardId}/public-links/l1`]: () =>
        problem(
          status,
          status === 404 ? "not_found" : "internal",
          "Server broke."
        ),
    })
    const { user } = renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    await user.click(
      await screen.findByRole("button", { name: "Revoke public link pl_abc" })
    )
    await user.click(await screen.findByRole("button", { name: "Revoke link" }))
    expect(await screen.findByText("Server broke.")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )

    status = 404
    await user.click(
      screen.getByRole("button", { name: "Revoke public link pl_abc" })
    )
    expect(screen.queryByText("Server broke.")).not.toBeInTheDocument()
    await user.click(await screen.findByRole("button", { name: "Revoke link" }))
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    )
  })

  it("offers a retry when the links cannot load", async () => {
    serveApi({
      [`GET /dashboards/${dashboardId}/public-links`]: problem(500, "internal"),
    })
    renderWithProviders(
      <PublicLinksSection dashboardId={dashboardId} variables={[]} vars={{}} />
    )
    expect(screen.getByText("Loading public links")).toBeInTheDocument()
    expect(
      await screen.findByText("Could not load public links")
    ).toBeInTheDocument()
  })
})

describe("PublicPage", () => {
  class VisibleObserver {
    private readonly callback: (entries: { isIntersecting: boolean }[]) => void
    constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
      this.callback = callback
    }
    observe() {
      queueMicrotask(() => this.callback([{ isIntersecting: true }]))
    }
    unobserve() {}
    disconnect() {}
  }

  beforeEach(() => {
    vi.stubGlobal("IntersectionObserver", VisibleObserver)
    Object.defineProperty(HTMLElement.prototype, "offsetWidth", {
      configurable: true,
      get: () => 1200,
    })
  })

  afterEach(() => {
    Reflect.deleteProperty(HTMLElement.prototype, "offsetWidth")
  })

  const spec = {
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    variables: [env, region],
    panels: [
      {
        id: "s",
        type: "stat",
        title: "Errors",
        gridPos: { x: 0, y: 0, w: 6, h: 4 },
        datasource: "ch",
        queries: [{ query: "SELECT 1" }],
      },
      {
        id: "n",
        type: "news",
        title: "Feed",
        gridPos: { x: 6, y: 0, w: 6, h: 4 },
      },
      {
        id: "t",
        type: "text",
        title: "Notes",
        gridPos: { x: 12, y: 0, w: 6, h: 4 },
        content: "Read me",
      },
    ],
  } as unknown as Dashboard

  function dashboard(variables: "free" | "frozen"): PublicDashboard {
    return {
      dashboard_id: dashboardId,
      title: "Checkout",
      version: 3,
      spec,
      variables,
      selections: { env: ["prod"] },
      expires_at: null,
      datasources: [{ uid: "ch", type: "clickhouse" }],
    }
  }

  const frame = {
    frames: [
      {
        ref: "A",
        fields: [{ name: "count", type: "number", values: [42] }],
      },
    ],
    meta: {
      kind: "instant",
      from: "2026-12-04T11:00:00Z",
      to: "2026-12-04T12:00:00Z",
      step_ms: 0,
      queries: [],
      cached: false,
      executed_at: "2026-12-04T12:00:00Z",
      truncated: false,
      partial: false,
      rows: 1,
    },
  }

  it("renders the shared dashboard with only public requests and frozen values", async () => {
    const api = serveApi({
      "GET /public/tok/panels/s/data": frame,
    })
    const onSearchChange = vi.fn()
    const search: DashboardSearch = { vars: { env: ["dev"] } }
    renderWithProviders(
      <PublicPage
        token="tok"
        dashboard={dashboard("frozen")}
        search={search}
        onSearchChange={onSearchChange}
      />,
      { route }
    )
    expect(
      await screen.findByRole("heading", { name: "Checkout" })
    ).toBeInTheDocument()
    expect(document.title).toBe("Checkout - Observebase")
    expect(screen.getByText("env: prod")).toBeInTheDocument()
    expect(
      await screen.findByText("Not available on a public link")
    ).toBeInTheDocument()
    expect(await screen.findByText("Read me")).toBeInTheDocument()
    await waitFor(() => expect(api.sent.length).toBeGreaterThan(0))
    expect(api.sent.every((call) => call.path.startsWith("/public/tok/"))).toBe(
      true
    )
    expect(api.calls("GET", "/public/tok/panels/s/data")[0]?.search).toContain(
      "var-env=prod"
    )
    expect(
      screen.getByRole("link", { name: "Made with Observebase" })
    ).toHaveAttribute("href", "https://observebase.com")
  })

  it("lets a viewer of a free link choose values and the refresh", async () => {
    serveApi({
      "GET /public/tok/panels/s/data": frame,
      "GET /public/tok/variables/env/values": {
        values: ["prod", "dev"],
        truncated: false,
        cached: false,
      },
    })
    const onSearchChange = vi.fn<SetPublicSearch>()
    const { user, queryClient } = renderWithProviders(
      <PublicPage
        token="tok"
        dashboard={dashboard("free")}
        search={{ vars: {}, refresh: "7m" }}
        onSearchChange={onSearchChange}
      />,
      { route }
    )
    expect(
      await screen.findByRole("heading", { name: "Checkout" })
    ).toBeInTheDocument()
    expect(screen.queryByText("env: prod")).not.toBeInTheDocument()
    const invalidate = vi.spyOn(queryClient, "invalidateQueries")
    await user.click(screen.getByRole("button", { name: "Refresh now" }))
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["public", "tok"] })

    await user.click(screen.getByRole("combobox", { name: "Auto-refresh: 7m" }))
    await user.click(await screen.findByRole("option", { name: "Off" }))
    const [update, options] = must(onSearchChange.mock.calls.at(-1))
    expect(options).toEqual({ replace: true })
    expect(update({ vars: {} })).toEqual({ vars: {}, refresh: "off" })
  })
})

describe("public page states", () => {
  it("says when a link is gone, loading or failed", async () => {
    const onRetry = vi.fn()
    const { user } = renderWithProviders(
      <>
        <PublicLinkUnavailable />
        <PublicPageSkeleton />
        <PublicLoadError
          error={new ApiError(500, "internal", "Boom.")}
          retrying={false}
          onRetry={onRetry}
        />
      </>
    )
    expect(
      screen.getByText("This link has expired or was turned off.")
    ).toBeInTheDocument()
    expect(screen.getByText("Could not load the dashboard")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: /Try again|Retry/ }))
    expect(onRetry).toHaveBeenCalledOnce()
  })

  it("reads the shared dashboard through the public route", async () => {
    serveApi({
      "GET /public/tok": {
        dashboard_id: dashboardId,
        title: "Checkout",
        version: 1,
        spec: {
          specVersion: "0",
          title: "Checkout",
          time: { from: "now-1h", to: "now" },
          panels: [],
        },
        variables: "free",
        selections: {},
        expires_at: null,
        datasources: [],
      },
    })
    const queryClient = testQueryClient()
    const body = await queryClient.query(publicDashboardQuery("tok"))
    expect(body.spec.title).toBe("Checkout")
  })
})
