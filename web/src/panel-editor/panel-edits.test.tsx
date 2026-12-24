import { fireEvent, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { useLayoutStore } from "@/dashboards/edit/layout-store"
import type { Dashboard, DataPanel } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
  setEditorText,
} from "@/test/dashboard-app"

const chart: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "ch",
  queries: [
    { query: "SELECT 1", ref: "A" },
    { query: "SELECT 2", ref: "B" },
  ],
}

function specWith(panel: DataPanel): Dashboard {
  return {
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    variables: [
      { name: "source", type: "datasource", datasourceType: "clickhouse" },
    ],
    panels: [panel],
  }
}

async function edit(panel: DataPanel = chart) {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelopeFixture(specWith(panel)),
    "GET /datasources": {
      datasources: [
        { uid: "ch", name: "House", type: "clickhouse" },
        { uid: "ch2", name: "Second", type: "clickhouse" },
      ],
    },
    "POST /datasources/{uid}/lint": { diagnostics: [] },
    "POST /datasources/{uid}/preview": {
      frames: [{ fields: [{ name: "v", type: "number", values: [1] }] }],
    },
    "POST /dashboards/{id}/panels": {
      ...envelopeFixture(specWith(panel), { version: 4 }),
      outcome: "created",
    },
  })
  const { user } = renderRoute("/d/dash1/checkout?panel=s1&edit=query")
  await screen.findByRole("textbox", { name: "Query A" })
  return {
    user,
    choose: async (label: string, option: string) => {
      await user.click(await screen.findByRole("combobox", { name: label }))
      await user.click(await screen.findByRole("option", { name: option }))
    },
    save: async () => {
      const button = await screen.findByRole("button", {
        name: /^Save as version/,
      })
      await waitFor(() =>
        expect(button).not.toHaveAttribute("aria-disabled", "true")
      )
      await user.click(button)
    },
    savedPanel: async () => {
      const sent = () => server.calls("POST", "/dashboards/dash1/panels")
      await waitFor(() => expect(sent()).toHaveLength(1))
      const body = sent()[0]?.body as { upsert: DataPanel[] }
      return body.upsert[0]
    },
  }
}

afterEach(() => {
  useLayoutStore.getState().end()
  localStorage.clear()
})

describe("the datasource of a query", () => {
  it("is the panel's until one is chosen, and can go back to it", async () => {
    const { choose, save, savedPanel } = await edit({
      ...chart,
      queries: [
        { query: "SELECT 1", ref: "A" },
        { query: "SELECT 2", ref: "B", datasource: "ch2" },
      ],
    })
    expect(
      screen.getByRole("combobox", { name: "Datasource for query A" })
    ).toHaveTextContent("Panel datasource (House)")
    await choose("Datasource for query A", "$source (variable, ClickHouse)")
    await choose("Datasource for query B", "Panel datasource (House)")
    await save()
    expect((await savedPanel())?.queries).toEqual([
      { query: "SELECT 1", ref: "A", datasource: "${source}" },
      { query: "SELECT 2", ref: "B" },
    ])
  })

  it("keeps showing one that is no longer there", async () => {
    await edit({ ...chart, datasource: "gone" })
    expect(
      screen.getByRole("combobox", { name: "Datasource for query A" })
    ).toHaveTextContent("Panel datasource (gone)")
  })
})

describe("editing a panel as JSON", () => {
  it("says what is wrong with it and where", async () => {
    const { user } = await edit()
    await user.click(screen.getByRole("radio", { name: "JSON" }))
    await screen.findByRole("textbox", { name: "Panel JSON" })
    await setEditorText(
      "Panel JSON",
      JSON.stringify({ ...chart, decimals: "two" })
    )
    const issue = (await screen.findByText("/decimals")).closest("li")
    expect(issue).toHaveTextContent(/^\/decimals: \S+/)
  })

  it("applies an edit made just before switching back", async () => {
    const { user, save, savedPanel } = await edit()
    await user.click(screen.getByRole("radio", { name: "JSON" }))
    await screen.findByRole("textbox", { name: "Panel JSON" })
    await setEditorText(
      "Panel JSON",
      JSON.stringify({ ...chart, title: "From JSON" })
    )
    fireEvent.click(screen.getByRole("radio", { name: "Editor" }))
    expect(await screen.findByLabelText("Title")).toHaveValue("From JSON")
    await save()
    expect(await savedPanel()).toMatchObject({ title: "From JSON" })
  })
})
