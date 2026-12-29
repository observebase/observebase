import { createRef, useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { must } from "@/panels/must"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  created,
  editor,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { defaultView, type ObservationListView } from "./list-view"
import { NewObservationPanel } from "./new-observation-panel"
import { ObservationList } from "./observation-list"
import type { Observation } from "./queries"
import { pageOf } from "@/test/paged"

const actor = {
  kind: "user" as const,
  id: editor.id,
  name: "Grace",
  origin: "web" as const,
  run_id: null,
  client: null,
  label: "Grace",
}

function observation(
  id: string,
  patch: Partially<Observation> = {}
): Observation {
  return fixture(componentSchemas.Observation, {
    id,
    folder_id: "f1",
    title: `Observation ${id}`,
    state: "open",
    created_by: actor,
    updated_at: "2026-11-25T09:00:00Z",
    allowed_actions: ["resolve", "delete"],
    ...patch,
  })
}

function envelope(item: Observation) {
  return fixture(componentSchemas.ObservationEnvelope, {
    observation: item,
    folder: { id: "f1", title: "Payments", general: false, personal: false },
  })
}

function folder(id: string, patch: object = {}) {
  return fixture(componentSchemas.Folder, {
    id,
    title: id === "f1" ? "Payments" : "Mine",
    general: false,
    personal: false,
    permissions: { comment: true, edit: true, manage: false, create: true },
    ...patch,
  })
}

const folders = { folders: [folder("f1"), folder("f2", { personal: true })] }

function list(observations: Observation[], total = observations.length) {
  return { observations, next_cursor: null, total_count: total }
}

function render(view: Partial<ObservationListView> = {}, creating = false) {
  const onChange = vi.fn()
  return {
    onChange,
    ui: (
      <>
        <Toaster />
        <ObservationList
          view={{ ...defaultView, ...view }}
          creating={creating}
          onChange={onChange}
        />
      </>
    ),
  }
}

describe("ObservationList", () => {
  it("lists observations with their folder, state and opener", async () => {
    const api = fakeApi({
      "GET /observations": list([
        observation("o1"),
        observation("o2", { state: "resolved", folder_id: "gone" }),
      ]),
      "GET /folders": folders,
    })
    const { ui } = render({ q: "slow", mine: true })
    await renderSignedIn(ui)
    expect(
      await screen.findByRole("link", { name: "Observation o1" })
    ).toHaveAttribute("href", "/o/o1")
    expect(screen.getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      "/f/f1"
    )
    expect(screen.getAllByText("Resolved")).toHaveLength(2)
    expect(screen.getAllByText("Grace")).toHaveLength(2)
    expect(screen.getByText("1-2 of 2 observations")).toBeVisible()
    expect(
      Object.fromEntries(must(api.sent("GET", "/observations")[0]).search)
    ).toEqual({
      limit: "50",
      offset: "0",
      sort: "updated",
      order: "desc",
      state: "open",
      q: "slow",
      created_by: "me",
    })
  })

  it("changes the filters, the search and the sort", async () => {
    fakeApi({
      "GET /observations": list([observation("o1")]),
      "GET /folders": folders,
    })
    const { ui, onChange } = render({ page: 2 })
    const { user } = await renderSignedIn(ui)
    await screen.findByRole("link", { name: "Observation o1" })

    await user.click(screen.getByRole("tab", { name: "Resolved" }))
    expect(onChange).toHaveBeenLastCalledWith(
      { ...defaultView, state: "resolved" },
      false
    )
    await user.click(screen.getByRole("button", { name: "Opened by me" }))
    expect(onChange).toHaveBeenLastCalledWith(
      { ...defaultView, mine: true },
      false
    )
    await user.click(
      screen.getByRole("combobox", { name: "Sort observations" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Title A to Z" })
    )
    expect(onChange).toHaveBeenLastCalledWith(
      { ...defaultView, sort: "title", order: "asc" },
      false
    )
    await user.type(
      screen.getByRole("textbox", { name: "Search observations by title" }),
      " checkout "
    )
    await waitFor(() =>
      expect(onChange).toHaveBeenLastCalledWith(
        { ...defaultView, q: "checkout" },
        false
      )
    )
    await user.click(screen.getByRole("button", { name: "New observation" }))
    expect(onChange).toHaveBeenLastCalledWith({ ...defaultView, page: 2 }, true)
  })

  it("keeps what is typed when the search lands, and follows a cleared one", async () => {
    fakeApi({ "GET /observations": list([]), "GET /folders": folders })
    function Page() {
      const [view, setView] = useState(defaultView)
      return <ObservationList view={view} creating={false} onChange={setView} />
    }
    const { user } = await renderSignedIn(<Page />)
    const search = screen.getByRole("textbox", {
      name: "Search observations by title",
    })
    await user.type(search, "checkout ")
    const clear = await screen.findByRole("button", { name: "Clear filters" })
    expect(search).toHaveValue("checkout ")
    await user.click(clear)
    expect(search).toHaveValue("")
  })

  it("reorders the rows when the sort changes", async () => {
    const beta = observation("o1", { title: "Beta" })
    const alpha = observation("o2", { title: "Alpha" })
    fakeApi({
      "GET /observations": ({ search }: { search: URLSearchParams }) =>
        list(search.get("sort") === "title" ? [alpha, beta] : [beta, alpha]),
      "GET /folders": folders,
    })
    function Sorted() {
      const [view, setView] = useState(defaultView)
      return (
        <ObservationList
          view={view}
          creating={false}
          onChange={(next) => setView(next)}
        />
      )
    }
    const { user } = await renderSignedIn(<Sorted />)
    await screen.findByRole("link", { name: "Beta" })
    const titles = () =>
      screen
        .getAllByRole("link", { name: /^(Alpha|Beta)$/ })
        .map((link) => link.textContent)
    expect(titles()).toEqual(["Beta", "Alpha"])

    await user.click(
      screen.getByRole("combobox", { name: "Sort observations" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Title A to Z" })
    )
    await waitFor(() => expect(titles()).toEqual(["Alpha", "Beta"]))
  })

  it("invites a first observation", async () => {
    fakeApi({ "GET /observations": list([]), "GET /folders": folders })
    await renderSignedIn(render().ui)
    expect(await screen.findByText("No observations yet")).toBeVisible()
  })

  it("clears filters that match nothing", async () => {
    fakeApi({ "GET /observations": list([]), "GET /folders": folders })
    const { ui, onChange } = render({ state: "all", q: "x" })
    const { user } = await renderSignedIn(ui)
    expect(
      await screen.findByText("No observations match these filters.")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Clear filters" }))
    expect(onChange).toHaveBeenCalledWith(defaultView, false)
  })

  it("says a resolved tab with nothing in it is empty without offering to clear filters", async () => {
    fakeApi({ "GET /observations": list([]), "GET /folders": folders })
    await renderSignedIn(render({ state: "resolved" }).ui)
    expect(
      await screen.findByText("No resolved observations yet.")
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: "Clear filters" })).toBeNull()
  })

  it("retries a list or folders that could not load", async () => {
    let calls = 0
    let folderCalls = 0
    fakeApi({
      "GET /observations": () =>
        ++calls === 1 ? problem(500, "internal") : list([observation("o1")]),
      "GET /folders": () =>
        ++folderCalls === 1 ? problem(500, "internal") : folders,
    })
    const { user } = await renderSignedIn(render().ui)
    expect(await screen.findByText("Could not load observations")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("Could not load folders")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByRole("link", { name: "Payments" })).toBeVisible()
  })

  it("resolves the selected observations with one summary, reporting the ones that fail", async () => {
    const api = fakeApi({
      "GET /observations": list([
        observation("o1"),
        observation("o2"),
        observation("o3", { allowed_actions: [] }),
      ]),
      "GET /folders": folders,
      "POST /observations/o1/resolve": envelope(
        observation("o1", { state: "resolved" })
      ),
      "POST /observations/o2/resolve": problem(403, "forbidden"),
    })
    const { user } = await renderSignedIn(render().ui)
    await user.click(
      await screen.findByRole("checkbox", {
        name: "Select every observation on this page",
      })
    )
    const bar = screen.getByRole("group", { name: "Selected observations" })
    expect(bar).toHaveTextContent("3 selected")
    await user.click(within(bar).getByRole("button", { name: "Resolve 2" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Resolve 2 observations",
    })
    await user.type(
      within(dialog).getByRole("textbox", { name: "Summary" }),
      "Rolled back"
    )
    await user.click(within(dialog).getByRole("button", { name: "Resolve 2" }))
    expect(
      await within(dialog).findByText(/^One observation could not be resolved/)
    ).toBeVisible()
    expect(api.sent("POST", "/observations/o1/resolve")[0]?.body).toEqual({
      summary: "Rolled back",
    })
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    expect(
      screen.getByRole("group", { name: "Selected observations" })
    ).toHaveTextContent("2 selected")
    await user.click(screen.getByRole("button", { name: "Clear selection" }))
    expect(
      screen.queryByRole("group", { name: "Selected observations" })
    ).toBeNull()
  })

  it("deletes the selected observations", async () => {
    const api = fakeApi({
      "GET /observations": list([observation("o1"), observation("o2")]),
      "GET /folders": folders,
      "DELETE /observations/o1": undefined,
      "DELETE /observations/o2": undefined,
      "POST /observations/o1/restore": envelope(observation("o1")),
      "POST /observations/o2/restore": envelope(observation("o2")),
    })
    const { user } = await renderSignedIn(render().ui)
    await user.click(
      await screen.findByRole("checkbox", { name: "Select Observation o1" })
    )
    await user.click(
      screen.getByRole("checkbox", { name: "Select Observation o2" })
    )
    await user.click(screen.getByRole("button", { name: "Delete 2" }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete 2 observations?",
    })
    await user.click(
      within(dialog).getByRole("button", { name: "Delete observations" })
    )
    expect(
      await screen.findByText("Moved 2 observations to the trash")
    ).toBeInTheDocument()
    expect(api.sent("DELETE", "/observations/o2")).toHaveLength(1)
    await user.click(screen.getByRole("button", { name: "Undo" }))
    expect(
      await screen.findByText("Restored 2 observations")
    ).toBeInTheDocument()
    expect(api.sent("POST", "/observations/o1/restore")).toHaveLength(1)
    expect(api.sent("POST", "/observations/o2/restore")).toHaveLength(1)
  })

  it("resolves, reopens and deletes one row from its menu", async () => {
    const api = fakeApi({
      "GET /observations": list([
        observation("o1", { allowed_actions: ["reopen"], state: "resolved" }),
        observation("o2"),
      ]),
      "GET /folders": folders,
      "POST /observations/o1/reopen": problem(
        409,
        "invalid_transition",
        "it is already open"
      ),
      "POST /observations/o2/resolve": envelope(
        observation("o2", { state: "resolved" })
      ),
      "DELETE /observations/o2": undefined,
    })
    const { user } = await renderSignedIn(render().ui)
    await user.click(
      await screen.findByRole("button", { name: "Actions for Observation o1" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Reopen" }))
    expect(await screen.findByText("it is already open")).toBeInTheDocument()

    await user.click(
      screen.getByRole("button", { name: "Actions for Observation o2" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Resolve" }))
    const dialog = await screen.findByRole("dialog", {
      name: "Resolve this observation",
    })
    await user.type(
      within(dialog).getByRole("textbox", { name: "Summary" }),
      "Done"
    )
    await user.click(within(dialog).getByRole("button", { name: "Resolve" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(api.sent("POST", "/observations/o2/resolve")).toHaveLength(1)

    await user.click(
      screen.getByRole("button", { name: "Actions for Observation o2" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }))
    const confirm = await screen.findByRole("alertdialog", {
      name: "Delete this observation?",
    })
    await user.click(
      within(confirm).getByRole("button", { name: "Delete observation" })
    )
    expect(
      await screen.findByText("Moved the observation to the trash")
    ).toBeInTheDocument()
  })

  it("pages through a long list and changes the page size", async () => {
    fakeApi({
      "GET /observations": list([observation("o101")], 120),
      "GET /folders": folders,
    })
    const { ui } = render({ page: 3 })
    const { user, router } = await renderSignedIn(ui)
    expect(await screen.findByText("101-120 of 120 observations")).toBeVisible()
    expect(screen.getByRole("link", { name: "Page 3" })).toHaveAttribute(
      "aria-current",
      "page"
    )
    expect(screen.getByRole("link", { name: "Previous page" })).toHaveAttribute(
      "href",
      expect.stringContaining("page=2")
    )
    expect(screen.getByRole("link", { name: "Next page" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    await waitFor(() =>
      expect(router.state.location.search).toEqual({ page_size: "100" })
    )
  })

  it("moves back to the last page when the page asked for is past it", async () => {
    fakeApi({ "GET /observations": list([], 125), "GET /folders": folders })
    const { ui, onChange } = render({ page: 9 })
    await renderSignedIn(ui)
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith({ ...defaultView, page: 3 }, false)
    )
  })

  it("creates an observation in a chosen folder from its panel", async () => {
    const api = fakeApi({
      "GET /observations": list([]),
      "GET /folders": folders,
      "POST /observations": created(envelope(observation("o9"))),
      "GET /observations/o9": envelope(observation("o9")),
    })
    const { ui, onChange } = render({}, true)
    const { user, router } = await renderSignedIn(ui)
    const panel = await screen.findByRole("complementary", {
      name: "New observation",
    })
    await user.click(within(panel).getByRole("button", { name: "Create" }))
    expect(
      within(panel).getByRole("textbox", { name: "Title" })
    ).toHaveAttribute("aria-invalid", "true")
    await user.type(
      within(panel).getByRole("textbox", { name: "Title" }),
      "Checkout errors"
    )
    await user.click(within(panel).getByRole("combobox", { name: "Folder" }))
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    await user.click(within(panel).getByRole("button", { name: "Create" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/o/o9"))
    expect(api.sent("POST", "/observations")[0]?.body).toEqual({
      title: "Checkout errors",
      folder_id: "f1",
    })
    await user.click(within(panel).getByRole("button", { name: "Cancel" }))
    expect(onChange).toHaveBeenLastCalledWith(defaultView, false)
  })
})

describe("NewObservationPanel", () => {
  const origin = window.location.origin

  it("turns links in the first note into blocks and asks the agent to start", async () => {
    const note = [
      "Checkout errors since noon.",
      `${origin}/logs/loki?q=%7Bjob%3D%22api%22%7D&f=level%3Aerror`,
      `${origin}/t/0af7651916cd43dd8448eb211c80319c?ds=ch`,
      `${origin}/d/d1/checkout?panel=missing`,
    ].join("\n")
    const api = fakeApi({
      "GET /folders": folders,
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /datasources": pageOf("datasources", [
        fixture(componentSchemas.DatasourceStatus, {
          uid: "loki",
          type: "loki",
          name: "Loki",
        }),
        fixture(componentSchemas.DatasourceStatus, {
          uid: "ch",
          type: "clickhouse",
          name: "ClickHouse",
        }),
      ]),
      "GET /dashboards/d1": fixture(componentSchemas.DashboardWithVersion, {
        dashboard: { id: "d1", title: "Checkout" },
        version: { spec: { title: "Checkout", panels: [] } },
      }),
      "POST /observations": created(envelope(observation("o9"))),
      "GET /observations/o9": envelope(observation("o9")),
      "POST /observations/o9/blocks": (sent: { body: unknown }) =>
        JSON.stringify(sent.body).includes("SELECT")
          ? problem(422, "invalid", "panel is too big")
          : created({
              block: fixture(componentSchemas.ObservationBlock, { id: "b9" }),
            }),
      "POST /runs": {
        request: fixture(componentSchemas.AgentRequest, { id: "r1" }),
      },
    })
    const { user, router } = await renderSignedIn(
      <>
        <Toaster />
        <NewObservationPanel
          withNote
          withAgentStart
          onClose={vi.fn()}
          trigger={createRef()}
        />
      </>
    )
    const panel = await screen.findByRole("complementary", {
      name: "New observation",
    })
    await user.type(
      within(panel).getByRole("textbox", { name: "Title" }),
      "Checkout errors"
    )
    await user.click(
      within(panel).getByRole("textbox", { name: "First note (optional)" })
    )
    await user.paste(note)
    await user.click(
      await within(panel).findByRole("switch", {
        name: "Ask Observer to start",
      })
    )
    await user.click(within(panel).getByRole("button", { name: "Create" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/o/o9"))

    expect(api.sent("POST", "/observations")[0]?.body).toEqual({
      title: "Checkout errors",
      first_block: { kind: "text", body: { markdown: note } },
    })
    const blocks = api
      .sent("POST", "/observations/o9/blocks")
      .map((sent) => sent.body)
    expect(blocks).toHaveLength(2)
    expect(JSON.stringify(blocks[1])).toContain("SELECT TraceId")
    expect(
      await screen.findByText(
        "2 links in the note could not be added as blocks."
      )
    ).toBeInTheDocument()
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: note,
      kind: "investigate",
    })
  })

  it("says when the observation was made but the agent did not start", async () => {
    fakeApi({
      "GET /folders": { folders: [] },
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "POST /observations": created(envelope(observation("o9"))),
      "GET /observations/o9": envelope(observation("o9")),
      "POST /runs": problem(429, "too_many_requests", "too many runs"),
    })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <NewObservationPanel
          withNote
          withAgentStart
          onClose={vi.fn()}
          trigger={createRef()}
        />
      </>
    )
    expect(await screen.findByText("Default folder")).toBeInTheDocument()
    await user.type(
      screen.getByRole("textbox", { name: "Title" }),
      "Checkout errors"
    )
    await user.click(
      await screen.findByRole("switch", { name: "Ask Observer to start" })
    )
    await user.click(screen.getByRole("button", { name: "Create" }))
    expect(
      await screen.findByText(
        /^The observation was created, but Observer did not start\./
      )
    ).toBeInTheDocument()
  })

  it("reports an observation that could not be created", async () => {
    fakeApi({
      "GET /folders": {
        folders: [folder("g", { general: true, title: "General" })],
      },
      "POST /observations": problem(403, "forbidden", "no access"),
    })
    const { user } = await renderSignedIn(
      <NewObservationPanel onClose={vi.fn()} trigger={createRef()} />
    )
    expect(await screen.findByText("General (default)")).toBeInTheDocument()
    await user.type(
      screen.getByRole("textbox", { name: "Title" }),
      "Checkout errors"
    )
    await user.click(screen.getByRole("button", { name: "Create" }))
    expect(await screen.findByText("No access.")).toBeVisible()
  })
})
