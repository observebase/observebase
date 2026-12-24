import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { useLayoutStore } from "@/dashboards/edit/layout-store"
import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
  setEditorText,
} from "@/test/dashboard-app"

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "s1",
      type: "timeseries",
      title: "Errors",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT count() FROM errors" }],
    },
    {
      id: "t1",
      type: "text",
      title: "Notes",
      gridPos: { x: 12, y: 0, w: 12, h: 4 },
      content: "Read me",
    },
  ],
}

const datasources = {
  datasources: [
    { uid: "prom", name: "Prometheus", type: "prometheus" },
    { uid: "ch", name: "ClickHouse", type: "clickhouse" },
  ],
}

function saved(version: number) {
  return { ...envelopeFixture(spec, { version }), outcome: "created" }
}

type Options = {
  role?: "commenter" | "editor"
  panel?: string
  routes?: Parameters<typeof fakeServer>[0]
}

function edit(options: Options = {}) {
  const role = options.role ?? "editor"
  const server = fakeServer({
    "GET /auth/session": session(role),
    "GET /dashboards/{id}": envelopeFixture(spec, { role }),
    "GET /datasources": datasources,
    "POST /datasources/{uid}/lint": { diagnostics: [] },
    "POST /datasources/{uid}/preview": {
      frames: [{ fields: [{ name: "v", type: "number", values: [1] }] }],
    },
    ...options.routes,
  })
  const app = renderRoute(
    `/d/dash1/checkout?panel=${options.panel ?? "s1"}&edit=query`
  )
  return { ...app, server }
}

async function saveButton(name: RegExp | string = /^Save as version/) {
  const button = await screen.findByRole("button", { name })
  await waitFor(() =>
    expect(button).not.toHaveAttribute("aria-disabled", "true")
  )
  return button
}

afterEach(() => {
  useLayoutStore.getState().end()
  localStorage.clear()
})

describe("the panel editor", () => {
  it("saves a changed title and query as one panel patch", async () => {
    const { server, user, router } = edit({
      routes: { "POST /dashboards/{id}/panels": saved(4) },
    })
    await screen.findByRole("textbox", { name: "Query A" })
    expect(screen.getByText("No changes")).toBeInTheDocument()
    const title = screen.getByLabelText("Title")
    await user.clear(title)
    await user.type(title, "5xx errors")
    await setEditorText(
      "Query A",
      "SELECT count() FROM errors WHERE code = 500"
    )
    await user.click(await saveButton("Save as version 4"))
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/panels")).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[0]?.body
    ).toMatchObject({
      upsert: [
        {
          id: "s1",
          title: "5xx errors",
          queries: [{ query: "SELECT count() FROM errors WHERE code = 500" }],
        },
      ],
      parent_version: 3,
    })
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("edit")
    )
  })

  it("previews the draft through the datasource preview", async () => {
    const { server } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await setEditorText("Query A", "SELECT 2")
    await waitFor(() =>
      expect(
        server
          .calls("POST", "/datasources/ch/preview")
          .some((request) =>
            JSON.stringify(request.body).includes('"query":"SELECT 2"')
          )
      ).toBe(true)
    )
    expect(
      server.calls("POST", "/datasources/ch/preview").at(-1)?.body
    ).toMatchObject({ dashboard_id: "dash1", version: 3, panel_id: "s1" })
  })

  it("keeps the draft and saves it onto the newer version after a conflict", async () => {
    let latest = envelopeFixture(spec)
    const { server, user } = edit({
      routes: {
        "GET /dashboards/{id}": () => latest,
        "POST /dashboards/{id}/panels": () => {
          if (server.calls("POST", "/dashboards/dash1/panels").length > 1) {
            return saved(6)
          }
          latest = envelopeFixture(
            {
              ...spec,
              panels: spec.panels.map((panel) =>
                panel.id === "s1" ? { ...panel, title: "Failures" } : panel
              ),
            },
            { version: 5 }
          )
          return problem(409, "version_conflict", { latest_version: 5 })
        },
      },
    })
    const title = await screen.findByLabelText("Title")
    await user.type(title, "!")
    await user.click(await saveButton())
    expect(
      await screen.findByText("Someone saved version 5 since you started")
    ).toBeInTheDocument()
    expect(screen.getByLabelText("Title")).toHaveValue("Errors!")
    await user.click(await saveButton("Save my changes as version 6"))
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/panels")).toHaveLength(2)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[1]?.body
    ).toMatchObject({ parent_version: 5, upsert: [{ title: "Errors!" }] })
  })

  it("lists the server's reasons when it rejects the panel", async () => {
    const { user } = edit({
      routes: {
        "POST /dashboards/{id}/panels": json(
          {
            error: "invalid",
            code: "invalid_spec",
            issues: [
              {
                path: "/panels/0/queries/0",
                code: "query_failed",
                message: "parse error: unexpected end",
              },
            ],
          },
          422
        ),
      },
    })
    await user.type(await screen.findByLabelText("Title"), "!")
    await user.click(await saveButton())
    expect(
      await screen.findByText(/parse error: unexpected end/)
    ).toBeInTheDocument()
  })

  it("asks before discarding a changed draft", async () => {
    const { user, router } = edit()
    await user.type(await screen.findByLabelText("Title"), "!")
    await user.click(screen.getByRole("button", { name: "Discard" }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Discard your changes to Errors?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(router.state.location.search).not.toHaveProperty("edit")
    )
  })

  it("adds and removes queries", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("button", { name: "Add query" }))
    expect(
      await screen.findByRole("textbox", { name: "Query B" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Remove query B" }))
    await waitFor(() =>
      expect(screen.queryByRole("textbox", { name: "Query B" })).toBeNull()
    )
  })

  it("switches the panel type and shows that type's options", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("combobox", { name: "Panel type" }))
    await user.click(await screen.findByRole("option", { name: "Stat" }))
    await waitFor(() =>
      expect(
        screen.getByRole("combobox", { name: "Panel type" })
      ).toHaveTextContent("Stat")
    )
    expect(screen.getByText(/1 change|changed/i)).toBeInTheDocument()
  })

  it("asks for the empty query before it previews", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("button", { name: "Add query" }))
    expect(
      await screen.findByText("Write query B to see a preview.")
    ).toBeInTheDocument()
    expect(screen.getByText(/This query is empty\./)).toBeInTheDocument()
  })

  it("shows the real default in the stat graph style select", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("combobox", { name: "Panel type" }))
    await user.click(await screen.findByRole("option", { name: "Stat" }))
    expect(
      await screen.findByRole("combobox", { name: "Graph style" })
    ).toHaveTextContent("Area")
  })

  it("marks the threshold row that holds a bad value", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("button", { name: "Add threshold" }))
    await user.click(screen.getByRole("button", { name: "Add threshold" }))
    const value = await screen.findByRole("textbox", { name: "Critical from" })
    await user.clear(value)
    await user.type(value, "abc")
    expect(value).toHaveAttribute("aria-invalid", "true")
    expect(
      screen.getByRole("textbox", { name: "Warning from" })
    ).not.toHaveAttribute("aria-invalid")
    expect(value).toHaveAccessibleDescription(
      "Values must be numbers that increase from top to bottom."
    )
  })

  it("names the allowed range of a display number only while it is wrong", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("combobox", { name: "Panel type" }))
    await user.click(await screen.findByRole("option", { name: "Stat" }))
    const size = await screen.findByRole("textbox", { name: "Value size" })
    expect(size).not.toHaveAccessibleDescription()
    await user.type(size, "abc")
    expect(size).toHaveAttribute("aria-invalid", "true")
    expect(size).toHaveAccessibleDescription("A whole number from 1 to 200.")
    await user.clear(size)
    await user.type(size, "20")
    expect(size).not.toHaveAttribute("aria-invalid", "true")
    expect(size).not.toHaveAccessibleDescription()
  })

  it("adds a threshold", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("button", { name: "Add threshold" }))
    expect(
      await screen.findByRole("combobox", { name: "Color of threshold 1" })
    ).toBeInTheDocument()
  })

  it("edits the panel as JSON and refuses JSON that is not a panel", async () => {
    const { user } = edit({
      routes: { "POST /dashboards/{id}/panels": saved(4) },
    })
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("radio", { name: "JSON" }))
    await screen.findByRole("textbox", { name: "Panel JSON" })
    await setEditorText("Panel JSON", "{")
    const save = await screen.findByRole("button", { name: /^Save as version/ })
    await waitFor(() => expect(save).toHaveAttribute("aria-disabled", "true"))

    await setEditorText(
      "Panel JSON",
      JSON.stringify({ ...spec.panels[0], title: "From JSON" })
    )
    await user.click(await saveButton())
  })

  it("edits a text panel's content", async () => {
    const { server, user } = edit({
      panel: "t1",
      routes: { "POST /dashboards/{id}/panels": saved(4) },
    })
    const content = await screen.findByLabelText("Content")
    await user.clear(content)
    await user.type(content, "New notes")
    await user.click(await saveButton())
    await waitFor(() =>
      expect(server.calls("POST", "/dashboards/dash1/panels")).toHaveLength(1)
    )
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[0]?.body
    ).toMatchObject({
      upsert: [{ id: "t1", content: "New notes" }],
    })
  })

  it("lets a commenter propose the change instead of saving", async () => {
    const { server, user } = edit({
      role: "commenter",
      routes: {
        "POST /dashboards/{id}/panels": json(
          {
            outcome: "proposed",
            proposal_id: "p1",
            revision: 1,
            opened: true,
          },
          202
        ),
      },
    })
    await user.type(await screen.findByLabelText("Title"), "!")
    await user.click(await saveButton("Propose change"))
    expect(
      (await screen.findAllByText("Proposed for an editor to merge")).length
    ).toBeGreaterThan(0)
    expect(
      server.calls("POST", "/dashboards/dash1/panels")[0]?.body
    ).toMatchObject({
      propose_if_needed: true,
    })
  })

  it("keeps editing after Escape and discards when leaving the page", async () => {
    const { user, router } = edit()
    const title = await screen.findByLabelText("Title")
    await user.type(title, "!")
    await user.keyboard("{Escape}")
    const asked = await screen.findByRole("alertdialog", {
      name: "Discard your changes to Errors?",
    })
    await user.click(
      within(asked).getByRole("button", { name: "Keep editing" })
    )
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
    expect(screen.getByLabelText("Title")).toHaveValue("Errors!")
    act(() => void router.navigate({ to: "/dashboards" }))
    const blocked = await screen.findByRole("alertdialog", {
      name: "Discard your changes to Errors?",
    })
    await user.click(within(blocked).getByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/dashboards")
    )
  })

  it("asks before dropping JSON that does not parse", async () => {
    const { user } = edit()
    await screen.findByRole("textbox", { name: "Query A" })
    await user.click(screen.getByRole("radio", { name: "JSON" }))
    await screen.findByRole("textbox", { name: "Panel JSON" })
    await setEditorText("Panel JSON", "{")
    await user.click(screen.getByRole("radio", { name: "Editor" }))
    const asked = await screen.findByRole("alertdialog", {
      name: "Discard the JSON edits?",
    })
    await user.click(
      within(asked).getByRole("button", { name: "Keep editing" })
    )
    expect(
      screen.getByRole("textbox", { name: "Panel JSON" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("radio", { name: "Editor" }))
    const again = await screen.findByRole("alertdialog", {
      name: "Discard the JSON edits?",
    })
    await user.click(within(again).getByRole("button", { name: /^Discard/ }))
    expect(
      await screen.findByRole("textbox", { name: "Query A" })
    ).toBeInTheDocument()
  })
})
