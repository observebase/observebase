import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ListSearch } from "@/dashboards/list-filters"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import {
  asRole,
  problem,
  renderApp,
  renderPage,
  serve,
  type Routes,
} from "@/test/web-app"

import { importForDashboardQuery, myImportsQuery } from "./record-queries"
import { RepairQueue } from "./repair/repair-page"
import {
  anyActive,
  outcomeLines,
  repairAllReason,
  repairState,
  placeholdersText,
  unverifiedText,
  type RepairItem,
} from "./repair/repair-state"

const grafana = JSON.stringify({
  title: "Checkout",
  panels: [{ type: "graph" }],
})

const summary = {
  format: "classic" as const,
  title: "Checkout",
  uid: "abc",
  schema_version: 39,
  bytes: 2000,
  panels: 2,
  rows: 0,
  variables: 1,
}

const report = fixture(componentSchemas.ImportReport, {
  counts: { total: 2, imported: 1, partial: 0, placeholder: 1, unverified: 0 },
  panels: [
    {
      panel_id: "p1",
      title: "Latency",
      type: "timeseries",
      source_type: "graph",
      row: null,
      status: "imported",
    },
    {
      panel_id: "p2",
      title: "World map",
      type: "placeholder",
      source_type: "geomap",
      row: null,
      status: "placeholder",
      reasons: ["geomap is not supported"],
    },
  ],
  notes: [],
  blocks: [
    {
      kind: "panel",
      path: "panels[0]",
      title: "Latency",
      source_type: "graph",
      panel_id: "p1",
      outcome: null,
      reason: null,
      options: [
        {
          path: "options.legend",
          outcome: "mapped",
          spec: ["options.legend"],
          reason: null,
        },
        { path: "options.tooltip", outcome: "default", spec: [], reason: null },
      ],
      implicit: 1,
      omitted: 2,
      blocks: [],
    },
    {
      kind: "panel",
      path: "panels[1]",
      title: "World map",
      source_type: "geomap",
      panel_id: "p2",
      outcome: "reported",
      reason: "Not supported",
      options: [],
      implicit: 0,
      omitted: 0,
      blocks: [],
    },
  ],
})

const prom = {
  key: "prom",
  name: "Prometheus",
  type: "prometheus",
  kind: "prometheus",
  panels: 2,
  match: "prometheus",
  matched_by: "only" as const,
  candidates: ["prometheus"],
}

const preview = fixture(componentSchemas.ImportPreview, {
  summary,
  datasources: [prom],
  existing: null,
  ready: true,
  report,
  spec: null,
})

const payments = fixture(componentSchemas.Folder, {
  id: "f1",
  title: "Payments",
  general: false,
  personal: false,
  permissions: { manage: true, edit: true, comment: true, create: true },
})

const imported = fixture(componentSchemas.ImportedDashboard, {
  dashboard: {
    id: "d1",
    title: "Checkout",
    folder: { id: "f1", title: "Payments", general: false, personal: false },
  },
  version: { version: 1 },
  import: { datasources: [prom], report },
  folder_note: "Filed where the export said.",
  warning: "One panel needs a look.",
})

function importApp(routes: Routes = {}, role: "admin" | "editor" = "admin") {
  return renderApp("/import", {
    principal: asRole(role),
    routes: {
      "GET /folders": { folders: [payments] },
      "POST /imports/preview": () => Response.json(preview),
      ...routes,
    },
  })
}

async function chooseFile(
  user: ReturnType<typeof importApp>["user"],
  text = grafana,
  name = "checkout.json"
) {
  await screen.findByRole("heading", { name: "Import from Grafana", level: 1 })
  await user.upload(
    screen.getByLabelText("Grafana dashboard file"),
    new File([text], name, { type: "application/json" })
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("Import page", () => {
  it("previews a Grafana file and imports it", async () => {
    const { user, calls } = importApp({
      "POST /imports": () => Response.json(imported, { status: 201 }),
    })
    await chooseFile(user)
    expect(await screen.findByText("checkout.json")).toBeInTheDocument()
    expect(
      await screen.findByText(
        "2 KB · Grafana schema 39 · 2 panels · 1 variable"
      )
    ).toBeInTheDocument()
    expect(calls("POST", "/imports/preview")[0]?.body).toEqual({
      json: grafana,
    })
    const datasources = await screen.findByRole("grid", { name: "Datasources" })
    expect(within(datasources).getByText("Prometheus")).toBeInTheDocument()
    const tabs = screen.getByRole("tablist", { name: "Filter panels" })
    expect(
      within(tabs)
        .getAllByRole("tab")
        .map((tab) => tab.textContent)
    ).toEqual(["All2", "Needs a look1", "Partial0", "Placeholders1"])
    expect(
      within(tabs).getByRole("tab", { name: "Needs a look 1" })
    ).toHaveAttribute("aria-selected", "true")
    expect(screen.getByRole("tabpanel")).toHaveAccessibleName("Needs a look 1")
    expect(screen.getByText("World map")).toBeInTheDocument()
    expect(screen.getByText("geomap is not supported")).toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "Import as new dashboard" })
    )
    expect(
      await screen.findByText("Imported as Checkout, version 1")
    ).toBeInTheDocument()
    expect(screen.getByText("In folder Payments.")).toBeInTheDocument()
    expect(screen.getByText("Filed where the export said.")).toBeInTheDocument()
    expect(screen.getByText("One panel needs a look.")).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Open dashboard" })
    ).toHaveAttribute("href", "/d/d1/checkout")
    expect(
      screen.getByRole("link", { name: "Open the repair queue" })
    ).toBeInTheDocument()
    expect(calls("POST", "/imports")[0]?.body).toEqual({ json: grafana })
    expect(localStorage.getItem("observebase-import-folder")).toBe("Payments")
    await user.click(screen.getByRole("button", { name: "Import another" }))
    expect(
      await screen.findByText(
        /Drop a Grafana dashboard or an exported Spec JSON file here/
      )
    ).toBeInTheDocument()
  })

  it("keeps every filter count a pill with an edge on the track, and an empty filter selectable", async () => {
    const { user } = importApp()
    await chooseFile(user)
    const tabs = await screen.findByRole("tablist", { name: "Filter panels" })
    const partial = within(tabs).getByRole("tab", { name: "Partial 0" })
    const selected = within(tabs).getByRole("tab", { name: "Needs a look 1" })
    const other = within(tabs).getByRole("tab", { name: "Placeholders 1" })
    expect(within(partial).getByText("0")).toHaveClass("rounded-full")
    for (const tab of [selected, other]) {
      expect(within(tab).getByText("1")).toHaveClass(
        "bg-background",
        "border-border"
      )
    }
    await user.click(partial)
    expect(partial).toHaveAttribute("aria-selected", "true")
    expect(screen.getByText("Nothing in this group.")).toBeInTheDocument()
  })

  it("pages a long report in the browser through the numbered pager", async () => {
    const panels = Array.from({ length: 120 }, (_, index) => ({
      panel_id: `p${index}`,
      title: `Panel ${String(index).padStart(3, "0")}`,
      type: "timeseries",
      source_type: "graph",
      row: null,
      status: "imported" as const,
    }))
    const long = fixture(componentSchemas.ImportReport, {
      counts: {
        total: 120,
        imported: 120,
        partial: 0,
        placeholder: 0,
        unverified: 0,
      },
      panels,
      notes: [],
      blocks: [],
    })
    const { user } = importApp({
      "POST /imports/preview": () =>
        Response.json({ ...preview, report: long }),
    })
    await chooseFile(user)
    expect(await screen.findByText("Panel 000")).toBeInTheDocument()
    expect(screen.queryByText("Panel 050")).not.toBeInTheDocument()
    expect(screen.getByText("1-50 of 120 panels")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(await screen.findByText("Panel 050")).toBeInTheDocument()
    expect(screen.queryByText("Panel 000")).not.toBeInTheDocument()
    expect(screen.getByText("51-100 of 120 panels")).toBeInTheDocument()
    await user.click(screen.getByRole("combobox", { name: "Rows per page" }))
    await user.click(
      await screen.findByRole("option", { name: "100 per page" })
    )
    expect(await screen.findByText("1-100 of 120 panels")).toBeInTheDocument()
  })

  it("moves between report filters with the arrow keys and shows every option", async () => {
    const { user } = importApp()
    await chooseFile(user)
    const tabs = await screen.findByRole("tablist", { name: "Filter panels" })
    const attention = within(tabs).getByRole("tab", { name: "Needs a look 1" })
    attention.focus()
    await user.keyboard("{ArrowRight}")
    const partial = within(tabs).getByRole("tab", { name: "Partial 0" })
    expect(partial).toHaveAttribute("aria-selected", "true")
    expect(partial).toHaveFocus()
    expect(screen.getByText("Nothing in this group.")).toBeInTheDocument()
    await user.keyboard("{End}")
    expect(
      within(tabs).getByRole("tab", { name: "Placeholders 1" })
    ).toHaveFocus()
    expect(screen.getByText("World map")).toBeInTheDocument()
    expect(screen.queryByText("Latency")).not.toBeInTheDocument()
    await user.keyboard("{ArrowRight}")
    expect(within(tabs).getByRole("tab", { name: "All 2" })).toHaveFocus()
    expect(screen.getByText("Latency")).toBeInTheDocument()
    await user.keyboard("{ArrowLeft}{Home}")
    expect(within(tabs).getByRole("tab", { name: "All 2" })).toHaveAttribute(
      "aria-selected",
      "true"
    )
    await user.click(
      screen.getByRole("button", { name: "Show every option, block by block" })
    )
    await user.click(screen.getByRole("button", { name: /^Latency/ }))
    expect(screen.getByText("options.legend")).toBeInTheDocument()
    expect(screen.getByText("→ options.legend")).toBeInTheDocument()
    expect(
      screen.getByText("2 more options are not listed")
    ).toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "1 option needs no setting" })
    )
    expect(screen.getByText("options.tooltip")).toBeInTheDocument()
    expect(screen.getByText("Not imported")).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Hide every option" }))
    expect(screen.queryByText("options.legend")).not.toBeInTheDocument()
  })

  it("imports into the chosen folder", async () => {
    const { user, calls } = importApp({
      "POST /imports": () => Response.json(imported, { status: 201 }),
    })
    await chooseFile(user)
    await screen.findByRole("grid", { name: "Datasources" })
    expect(screen.getByRole("combobox", { name: "Folder" })).toHaveTextContent(
      "Automatic"
    )
    await user.click(screen.getByRole("combobox", { name: "Folder" }))
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    await user.click(
      screen.getByRole("button", { name: "Import as new dashboard" })
    )
    await screen.findByText("Imported as Checkout, version 1")
    expect(calls("POST", "/imports")[0]?.body).toEqual({
      json: grafana,
      folder: "Payments",
    })
  })

  it("says when folders cannot be loaded", async () => {
    const { user } = importApp({ "GET /folders": problem(500, "internal") })
    await chooseFile(user)
    expect(
      await screen.findByText(
        "Could not load your folders, so only Automatic is offered."
      )
    ).toBeInTheDocument()
  })

  it("asks for a datasource before importing and sends the choice", async () => {
    const unmatched = {
      ...prom,
      match: null,
      matched_by: null,
      candidates: ["prom-a", "prom-b"],
    }
    const { user, calls } = importApp({
      "POST /imports/preview": (request: { body: unknown }) =>
        Response.json({
          ...preview,
          datasources: [
            {
              ...unmatched,
              match: JSON.stringify(request.body).includes("prom-b")
                ? "prom-b"
                : null,
            },
          ],
          ready: JSON.stringify(request.body).includes("prom-b"),
        }),
      "POST /imports": () => Response.json(imported, { status: 201 }),
    })
    await chooseFile(user)
    expect(
      await screen.findByText("Choose a datasource for prom.")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Import as new dashboard" })
    ).toBeDisabled()
    await user.click(
      await screen.findByRole("combobox", { name: "Datasource for prom" })
    )
    await user.click(
      await screen.findByRole("option", { name: "prom-b (Prometheus)" })
    )
    await waitFor(() => {
      expect(
        screen.getByRole("button", { name: "Import as new dashboard" })
      ).toBeEnabled()
    })
    expect(calls("POST", "/imports/preview").at(-1)?.body).toEqual({
      json: grafana,
      mapping: { prom: "prom-b" },
    })
    await user.click(
      screen.getByRole("button", { name: "Import as new dashboard" })
    )
    await screen.findByText("Imported as Checkout, version 1")
    expect(calls("POST", "/imports")[0]?.body).toEqual({
      json: grafana,
      mapping: { prom: "prom-b" },
    })
  })

  it("says why datasources without a match become placeholders", async () => {
    const { user } = importApp({
      "POST /imports/preview": () =>
        Response.json({
          ...preview,
          datasources: [
            {
              ...prom,
              key: "tempo",
              name: null,
              type: "tempo",
              kind: "tempo",
              match: null,
              candidates: [],
            },
            {
              ...prom,
              key: "zabbix",
              name: "Zabbix",
              type: "zabbix",
              kind: null,
              match: null,
              candidates: [],
            },
          ],
          ready: false,
        }),
    })
    await chooseFile(user)
    expect(
      await screen.findByText(
        "No Tempo datasource configured, shown as placeholders"
      )
    ).toBeInTheDocument()
    expect(
      screen.getByText("Not supported yet, shown as placeholders")
    ).toBeInTheDocument()
    expect(
      screen.getByText("Some datasources are not configured.")
    ).toBeInTheDocument()
  })

  it("offers to update a dashboard imported before", async () => {
    const { user, calls } = importApp({
      "POST /imports/preview": () =>
        Response.json({
          ...preview,
          existing: {
            dashboard_id: "d1",
            title: "Checkout",
            version: 3,
            can_update: true,
          },
        }),
      "POST /imports": () => Response.json(imported, { status: 201 }),
    })
    await chooseFile(user)
    expect(await screen.findByText(/Already imported as/)).toHaveTextContent(
      "Already imported as Checkout (version 3)"
    )
    expect(screen.getByText(/Already imported as/)).not.toHaveTextContent(
      "you cannot edit it"
    )
    await user.click(screen.getByRole("button", { name: "Update Checkout" }))
    await screen.findByText("Imported as Checkout, version 1")
    expect(calls("POST", "/imports")[0]?.body).toEqual({
      json: grafana,
      update_dashboard: "d1",
    })
  })

  it("says a dashboard the user cannot edit is copied", async () => {
    const { user } = importApp({
      "POST /imports/preview": () =>
        Response.json({
          ...preview,
          existing: {
            dashboard_id: "d1",
            title: "Checkout",
            version: 3,
            can_update: false,
          },
        }),
    })
    await chooseFile(user)
    expect(await screen.findByText(/Already imported as/)).toHaveTextContent(
      "Already imported as Checkout (version 3) - you cannot edit it"
    )
    expect(
      screen.queryByRole("button", { name: "Update Checkout" })
    ).not.toBeInTheDocument()
  })

  it("says why an import failed", async () => {
    const { user } = importApp({
      "POST /imports": () => problem(429, "too_many_imports", "Busy"),
    })
    await chooseFile(user)
    await screen.findByRole("grid", { name: "Datasources" })
    await user.click(
      screen.getByRole("button", { name: "Import as new dashboard" })
    )
    expect(
      await screen.findByText(
        "Another import is still running. Try again in a moment."
      )
    ).toBeInTheDocument()
  })

  it("shows the server's reason a file is not a dashboard", async () => {
    const { user } = importApp({
      "POST /imports/preview": () =>
        problem(
          422,
          "not_a_dashboard",
          "This JSON is not a Grafana dashboard."
        ),
    })
    await chooseFile(user)
    expect(
      await screen.findByText("This JSON is not a Grafana dashboard.")
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Try again" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Import as new dashboard" })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("heading", { name: "Folder" })
    ).not.toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Cancel" })).toBeInTheDocument()
  })

  it("leaves out the datasource card for a dashboard without datasources", async () => {
    const { user } = importApp({
      "POST /imports/preview": () =>
        Response.json({
          ...preview,
          datasources: [{ ...prom, kind: null, panels: 0, candidates: [] }],
        }),
    })
    await chooseFile(user)
    expect(
      await screen.findByRole("button", { name: "Import as new dashboard" })
    ).toBeEnabled()
    expect(
      screen.queryByRole("heading", { name: "Datasources" })
    ).not.toBeInTheDocument()
  })

  it("offers a retry when the preview fails", async () => {
    let fail = true
    const { user } = importApp({
      "POST /imports/preview": () =>
        fail ? problem(500, "internal", "Down") : Response.json(preview),
    })
    await chooseFile(user)
    await user.click(await screen.findByRole("button", { name: "Try again" }))
    fail = false
    await user.click(await screen.findByRole("button", { name: "Try again" }))
    expect(
      await screen.findByRole("grid", { name: "Datasources" })
    ).toBeInTheDocument()
  })

  it("keeps the folder card and the Import button while the preview can be retried", async () => {
    const { user } = importApp({
      "POST /imports/preview": () =>
        problem(503, "unavailable", "Try again shortly"),
    })
    await chooseFile(user)
    expect(
      await screen.findByRole("button", { name: "Try again" })
    ).toBeInTheDocument()
    expect(screen.getByRole("heading", { name: "Folder" })).toBeInTheDocument()
    expect(
      screen.getByRole("button", { name: "Import as new dashboard" })
    ).toBeDisabled()
  })

  it("creates a dashboard from an exported Spec as it is", async () => {
    const spec = {
      specVersion: "0",
      title: "Shop",
      panels: [{ type: "stat" }],
      variables: [],
    }
    const created = fixture(componentSchemas.DashboardWithVersion, {
      dashboard: {
        id: "d2",
        title: "Shop",
        folder: {
          id: "f1",
          title: "Payments",
          general: false,
          personal: false,
        },
      },
      version: { version: 1 },
    })
    const { user, calls } = importApp({
      "POST /dashboards": () => Response.json(created, { status: 201 }),
    })
    await chooseFile(user, JSON.stringify(spec), "shop.json")
    expect(
      await screen.findByRole("heading", {
        name: "Import a dashboard",
        level: 1,
      })
    ).toBeInTheDocument()
    expect(
      screen.getByText("ObserveSpec dashboard · 1 panel · 0 variables")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("combobox", { name: "Folder" }))
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    await user.click(screen.getByRole("button", { name: "Create dashboard" }))
    expect(
      await screen.findByText("Created as Shop, version 1")
    ).toBeInTheDocument()
    expect(calls("POST", "/dashboards")[0]?.body).toEqual({
      spec,
      folder_id: "f1",
    })
    expect(calls("POST", "/imports/preview")).toHaveLength(0)
  })

  it("says why a Spec could not be created", async () => {
    const spec = { specVersion: "0", panels: [] }
    const { user } = importApp({
      "POST /dashboards": () => problem(403, "forbidden"),
    })
    await chooseFile(user, JSON.stringify(spec), "shop.json")
    await user.click(
      await screen.findByRole("button", { name: "Create dashboard" })
    )
    expect(
      await screen.findByText("You cannot create dashboards in this folder.")
    ).toBeInTheDocument()
  })

  it("previews pasted JSON", async () => {
    const { user, calls } = importApp({}, "editor")
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(screen.getByRole("button", { name: "Paste JSON" }))
    const box = screen.getByRole("textbox", { name: "Grafana dashboard JSON" })
    expect(screen.getByRole("button", { name: "Preview" })).toBeDisabled()
    await user.click(box)
    await user.paste(grafana)
    await user.click(screen.getByRole("button", { name: "Preview" }))
    expect(await screen.findByText("Pasted JSON")).toBeInTheDocument()
    await waitFor(() => {
      expect(calls("POST", "/imports/preview")[0]?.body).toEqual({
        json: grafana,
      })
    })
  })

  it("keeps pasted JSON that does not parse open with the error above it", async () => {
    const { user, calls } = importApp(
      {
        "POST /imports/preview": () =>
          problem(
            422,
            "invalid_json",
            "this is not valid JSON: unexpected text at line 1, column 15"
          ),
      },
      "editor"
    )
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(screen.getByRole("button", { name: "Paste JSON" }))
    await user.click(
      screen.getByRole("textbox", { name: "Grafana dashboard JSON" })
    )
    await user.paste('{"title": "x",}')
    await user.click(screen.getByRole("button", { name: "Preview" }))
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent(/not valid JSON/)
    const box = screen.getByRole("textbox", { name: "Grafana dashboard JSON" })
    expect(box).toHaveValue('{"title": "x",}')
    expect(
      alert.compareDocumentPosition(box) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.getByRole("button", { name: "Choose a file" })).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Paste JSON" }))
    expect(
      screen.getByRole("textbox", { name: "Grafana dashboard JSON" })
    ).toHaveValue('{"title": "x",}')
    expect(calls("POST", "/imports/preview")).toHaveLength(1)
  })

  it("closes the paste box with Escape or Cancel", async () => {
    const { user } = importApp()
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(
      screen.getByRole("button", { name: "Paste JSON or a link" })
    )
    await user.type(
      screen.getByRole("textbox", { name: "Grafana dashboard link or JSON" }),
      "x{Escape}"
    )
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument()
    await user.click(
      screen.getByRole("button", { name: "Paste JSON or a link" })
    )
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument()
  })

  it("fetches a pasted Grafana link for an Admin", async () => {
    const { user, calls } = importApp({
      "POST /grafana/link": () =>
        Response.json({ title: "Linked", json: grafana }),
    })
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(
      screen.getByRole("button", { name: "Paste JSON or a link" })
    )
    await user.type(
      screen.getByRole("textbox", { name: "Grafana dashboard link or JSON" }),
      " https://grafana.example.com/d/abc "
    )
    await user.click(screen.getByRole("button", { name: "Preview" }))
    expect(await screen.findByText("Linked")).toBeInTheDocument()
    expect(calls("POST", "/grafana/link")[0]?.body).toEqual({
      url: "https://grafana.example.com/d/abc",
    })
  })

  it("says why a link cannot be fetched", async () => {
    const { user } = importApp({
      "POST /grafana/link": () => problem(502, "grafana_unavailable"),
    })
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(
      screen.getByRole("button", { name: "Paste JSON or a link" })
    )
    await user.type(
      screen.getByRole("textbox", { name: "Grafana dashboard link or JSON" }),
      "https://grafana.example.com/d/abc"
    )
    await user.click(screen.getByRole("button", { name: "Preview" }))
    expect(
      await screen.findByText(
        "Grafana did not answer. Try again, or paste the JSON."
      )
    ).toBeInTheDocument()
  })

  it("tells a non-Admin that links need an Admin", async () => {
    const { user, calls } = importApp({}, "editor")
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    await user.click(screen.getByRole("button", { name: "Paste JSON" }))
    await user.type(
      screen.getByRole("textbox", { name: "Grafana dashboard JSON" }),
      "https://grafana.example.com/d/abc"
    )
    await user.click(screen.getByRole("button", { name: "Preview" }))
    expect(
      await screen.findByText(
        "Only Admins can import from a link, through a Grafana connection. Paste the dashboard's JSON instead."
      )
    ).toBeInTheDocument()
    expect(calls("POST", "/grafana/link")).toHaveLength(0)
  })

  it("refuses a file over the import limit without sending it", async () => {
    const { user, calls } = importApp()
    await chooseFile(user, `{"x":"${"a".repeat(8 * 1024 * 1024)}"}`)
    expect(
      await screen.findByText(
        "This file is larger than 8 MiB, the import limit."
      )
    ).toBeInTheDocument()
    expect(calls("POST", "/imports/preview")).toHaveLength(0)
  })

  it("takes JSON pasted anywhere on the page", async () => {
    const { calls } = importApp()
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    const event = new Event("paste", { bubbles: true })
    Object.defineProperty(event, "clipboardData", {
      value: {
        getData: (type: string) => (type === "text/plain" ? grafana : ""),
      },
    })
    window.dispatchEvent(event)
    expect(await screen.findByText("Pasted JSON")).toBeInTheDocument()
    await waitFor(() => {
      expect(calls("POST", "/imports/preview")).toHaveLength(1)
    })
  })

  it("takes a file dropped anywhere on the page", async () => {
    importApp()
    await screen.findByRole("heading", {
      name: "Import from Grafana",
      level: 1,
    })
    const file = new File([grafana], "dropped.json", {
      type: "application/json",
    })
    const dataTransfer = { types: ["Files"], files: [file] }
    fireEvent.dragEnter(window, { dataTransfer })
    await waitFor(() => {
      expect(document.querySelector("[data-dragging]")).not.toBeNull()
    })
    fireEvent.dragOver(window, { dataTransfer })
    fireEvent.dragLeave(window, { dataTransfer })
    await waitFor(() => {
      expect(document.querySelector("[data-dragging]")).toBeNull()
    })
    fireEvent.drop(window, { dataTransfer })
    expect(await screen.findByText("dropped.json")).toBeInTheDocument()
  })
})

describe("import records", () => {
  it("lists the user's imports a page at a time", async () => {
    const server = serve({ "GET /imports": { imports: [], next_cursor: null } })
    await testQueryClient().infiniteQuery(myImportsQuery())
    const sent = server.calls("GET", "/imports")[0]
    expect(sent?.search.get("made_by")).toBe("me")
    expect(sent?.search.get("limit")).toBe("20")
    vi.unstubAllGlobals()
  })

  it("reads a dashboard's import only when it has one", async () => {
    const record = fixture(componentSchemas.ImportRecord, {
      dashboard_id: "d1",
    })
    const empty = serve({ "GET /imports": { imports: [], next_cursor: null } })
    expect(
      await testQueryClient().query(importForDashboardQuery("d1"))
    ).toBeNull()
    expect(empty.calls("GET", "/dashboards/d1/import")).toHaveLength(0)
    serve({
      "GET /imports": {
        imports: [fixture(componentSchemas.ImportMeta, { dashboard_id: "d1" })],
        next_cursor: null,
      },
      "GET /dashboards/d1/import": record,
    })
    expect(
      await testQueryClient().query(importForDashboardQuery("d1"))
    ).toMatchObject({ dashboard_id: "d1" })
  })
})

function repairItem(partial: Partial<RepairItem>): RepairItem {
  return fixture(componentSchemas.RepairItem, {
    id: "d1",
    title: "Checkout",
    folder: { id: "f1", title: "Payments", general: false, personal: false },
    unverified_panels: 2,
    unverified_variables: 1,
    placeholder_panels: 0,
    last_import_at: null,
    repair: null,
    ...partial,
  })
}

describe("repair queue rules", () => {
  it.each([
    [{}, true, { tone: null, label: null, canRepair: true, reason: null }],
    [
      {},
      false,
      {
        tone: null,
        label: null,
        canRepair: false,
        reason: "No agent is configured",
      },
    ],
    [
      { repair: { id: "r", status: "queued" as const, finished_at: null } },
      true,
      {
        tone: "running",
        label: "Repair queued",
        canRepair: false,
        reason: "A repair is already queued or running",
      },
    ],
    [
      { repair: { id: "r", status: "running" as const, finished_at: null } },
      true,
      {
        tone: "running",
        label: "Repairing",
        canRepair: false,
        reason: "A repair is already queued or running",
      },
    ],
    [
      { repair: { id: "r", status: "succeeded" as const, finished_at: null } },
      true,
      {
        tone: "ok",
        label: "Repair proposed",
        canRepair: true,
        reason: null,
      },
    ],
    [
      {
        repair: { id: "r", status: "failed" as const, finished_at: null },
        unverified_panels: 0,
        unverified_variables: 0,
      },
      true,
      {
        tone: "critical",
        label: "Repair failed",
        canRepair: false,
        reason:
          "Placeholders are replaced by hand; the agent does not edit them",
      },
    ],
  ])("decides whether %j can be repaired", (partial, agent, state) => {
    expect(repairState(repairItem(partial), agent)).toEqual(state)
  })

  it("says why Repair all has nothing to do", () => {
    const handOnly = repairItem({
      unverified_panels: 0,
      unverified_variables: 0,
      placeholder_panels: 1,
    })
    expect(repairAllReason([repairItem({})], 1, false)).toBe(
      "No agent is configured"
    )
    expect(repairAllReason([], 0, true)).toBe(
      "No imported dashboard needs a repair"
    )
    expect(repairAllReason([handOnly], 1, true)).toBe(
      "Nothing in this list is for the agent to repair"
    )
    expect(repairAllReason([handOnly], 60, true)).toBeNull()
    expect(repairAllReason([handOnly, repairItem({})], 2, true)).toBeNull()
  })

  it("knows when a repair is still in flight", () => {
    expect(anyActive([repairItem({})])).toBe(false)
    expect(
      anyActive([
        repairItem({
          repair: fixture(componentSchemas.RepairStatus, { status: "running" }),
        }),
      ])
    ).toBe(true)
  })

  it.each([
    [{ unverified_panels: 0, unverified_variables: 0 }, "None"],
    [{ unverified_panels: 1, unverified_variables: 0 }, "1 panel"],
    [{ unverified_panels: 2, unverified_variables: 1 }, "2 panels, 1 variable"],
    [{ unverified_panels: 0, unverified_variables: 3 }, "3 variables"],
  ])("counts %j", (partial, text) => {
    expect(unverifiedText(repairItem(partial))).toBe(text)
  })

  it.each([
    [{ placeholder_panels: 0 }, "None"],
    [{ placeholder_panels: 1 }, "1 panel"],
    [{ placeholder_panels: 5 }, "5 panels"],
  ])("counts placeholders %j", (partial, text) => {
    expect(placeholdersText(repairItem(partial))).toBe(text)
  })

  it.each([
    [{ queued: [], skipped: [] }, ["No repairs queued"]],
    [{ queued: [{ dashboard_id: "a" }], skipped: [] }, ["Queued 1 repair"]],
    [
      {
        queued: [{ dashboard_id: "a" }, { dashboard_id: "b" }],
        skipped: [{ dashboard_id: "c", reason: "active" as const }],
      },
      [
        "Queued 2 repairs",
        "Skipped 1: already queued or running, or nothing the agent can repair",
      ],
    ],
  ])("announces %j", (outcome, lines) => {
    expect(
      outcomeLines(fixture(componentSchemas.RepairsQueued, outcome))
    ).toEqual(lines)
  })
})

describe("Repair queue", () => {
  function queue(routes: Routes = {}, search: ListSearch = {}) {
    return renderPage(<RepairQueue folderId="f1" search={search} />, {
      routes: {
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
        "GET /repairs": {
          dashboards: [
            repairItem({}),
            repairItem({
              id: "d2",
              title: "Cart",
              unverified_panels: 0,
              unverified_variables: 0,
              placeholder_panels: 2,
            }),
          ],
          next_cursor: null,
          total_count: 2,
        },
        ...routes,
      },
    })
  }

  it("lists dashboards to repair and repairs one", async () => {
    const { user, calls } = queue({
      "POST /repairs": () =>
        Response.json(
          { queued: [{ dashboard_id: "d1", request_id: "r1" }], skipped: [] },
          { status: 202 }
        ),
    })
    const grid = await screen.findByRole("grid", {
      name: "Dashboards to repair",
    })
    expect(
      within(grid).getByRole("link", { name: "Checkout" })
    ).toHaveAttribute("href", "/d/d1/checkout")
    expect(within(grid).getByText("2 panels, 1 variable")).toBeInTheDocument()
    expect(
      within(grid).getAllByText(
        "Placeholders are replaced by hand; the agent does not edit them"
      ).length
    ).toBeGreaterThan(0)
    expect(calls("GET", "/repairs")[0]?.search.get("folder_id")).toBe("f1")
    await user.click(
      within(grid).getAllByRole("button", {
        name: "Repair with the agent",
      })[0] ?? grid
    )
    expect(await screen.findByText("Queued 1 repair")).toBeInTheDocument()
    expect(calls("POST", "/repairs")[0]?.body).toEqual({
      dashboard_ids: ["d1"],
    })
  })

  it("repairs every dashboard after confirming", async () => {
    const { user, calls } = queue({
      "POST /repairs": () =>
        Response.json(
          {
            queued: [{ dashboard_id: "d1", request_id: "r1" }],
            skipped: [{ dashboard_id: "d2", reason: "nothing_to_repair" }],
          },
          { status: 202 }
        ),
    })
    await screen.findByRole("grid", { name: "Dashboards to repair" })
    await user.click(screen.getByRole("button", { name: "Repair all" }))
    const dialog = await screen.findByRole("alertdialog", {
      name: "Queue a repair for every dashboard in this list?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Repair all" }))
    expect(await screen.findByText("Queued 1 repair")).toBeInTheDocument()
    expect(calls("POST", "/repairs")[0]?.body).toEqual({
      all: true,
      folder_id: "f1",
    })
  })

  it("says when a repair is refused", async () => {
    const { user } = queue({
      "POST /repairs": () => problem(503, "agent_unavailable", "No agent"),
    })
    const grid = await screen.findByRole("grid", {
      name: "Dashboards to repair",
    })
    await user.click(
      within(grid).getAllByRole("button", {
        name: "Repair with the agent",
      })[0] ?? grid
    )
    expect(await screen.findByText(/No agent/)).toBeInTheDocument()
  })

  it("warns when no agent is configured", async () => {
    queue({
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: false }),
    })
    expect(
      await screen.findByText("No model is connected.")
    ).toBeInTheDocument()
  })

  it.each([
    [
      { dashboards: [], next_cursor: null, total_count: 0 },
      "No imported dashboard has failing panels or placeholders.",
    ],
    [problem(500, "internal"), "Could not load the repair queue"],
  ])("says what the queue holds", async (answer, text) => {
    queue({ "GET /repairs": answer })
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("pages the queue by offset and counts every dashboard", async () => {
    const { calls } = queue(
      {
        "GET /repairs": {
          dashboards: [repairItem({ id: "d3", title: "Search" })],
          next_cursor: null,
          total_count: 130,
        },
      },
      { page: 3 }
    )
    expect(
      await screen.findByRole("link", { name: "Search" })
    ).toBeInTheDocument()
    expect(
      Object.fromEntries(calls("GET", "/repairs")[0]?.search ?? [])
    ).toMatchObject({ limit: "50", offset: "100", folder_id: "f1" })
    expect(screen.getByText("101-130 of 130 dashboards")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "Previous page" })).toHaveAttribute(
      "href",
      expect.stringContaining("page=2")
    )
  })

  it("says when a page has no dashboards and links to the last one", async () => {
    queue(
      {
        "GET /repairs": { dashboards: [], next_cursor: null, total_count: 60 },
      },
      { page: 9 }
    )
    expect(await screen.findByText("Page 9 has no rows.")).toBeVisible()
    expect(screen.getByRole("link", { name: "Go to page 2" })).toBeVisible()
  })
})
