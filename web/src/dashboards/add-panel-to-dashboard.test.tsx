import { createRef } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { Toaster } from "sonner"
import { describe, expect, it, vi } from "vitest"

import type { Dashboard } from "@/spec"
import { PanelHostContext } from "@/shell/side-panel"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
} from "@/test/dashboard-app"
import { renderWithProviders } from "@/test/render"

import { AddPanelToDashboard } from "./add-panel-to-dashboard"

const spec: Dashboard = {
  specVersion: "0",
  title: "Shop",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "logs",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 24, h: 3 },
      content: "x",
    },
  ],
}

function listed(id: string, title: string, edit: boolean) {
  return {
    id,
    title,
    tags: [],
    folder: { id: "f1", title: "Payments" },
    permissions: { edit },
  }
}

type Routes = Parameters<typeof fakeServer>[0]

function folder(id: string, title: string, personal: boolean) {
  return {
    id,
    title,
    personal,
    own: personal,
    general: false,
    permissions: {
      comment: personal,
      edit: personal,
      manage: false,
      create: personal,
    },
  }
}

function add(routes: Routes = {}) {
  const server = fakeServer({
    "GET /dashboards": {
      dashboards: [listed("d1", "Shop", true), listed("d2", "Locked", false)],
      next_cursor: null,
    },
    "GET /dashboards/{id}": envelopeFixture(spec, { id: "d1" }),
    "GET /folders": {
      folders: [
        folder("mine", "My Dashboards", true),
        folder("f1", "Payments", false),
      ],
    },
    ...routes,
  })
  const onClose = vi.fn()
  const app = renderWithProviders(
    <PanelHostContext value={document.body}>
      <AddPanelToDashboard
        idBase="logs"
        defaultTitle="Logs"
        summary="Add a logs panel"
        panelFor={({ id, y, title }) => ({
          id,
          type: "logs",
          title,
          gridPos: { x: 0, y, w: 24, h: 8 },
          datasource: "loki",
          queries: [{ query: '{app="shop"}' }],
        })}
        onClose={onClose}
        trigger={createRef()}
      />
      <Toaster />
    </PanelHostContext>,
    { route: { path: "/logs", url: "/logs" } }
  )
  return { ...app, server, onClose }
}

async function choose(user: ReturnType<typeof add>["user"], title = "Errors") {
  await user.click(await screen.findByRole("radio", { name: /^Shop/ }))
  const name = screen.getByLabelText("Panel title")
  await user.clear(name)
  await user.type(name, title)
  await user.click(screen.getByRole("button", { name: "Add panel" }))
}

describe("adding a panel to a dashboard", () => {
  it("lists only dashboards the user can edit and appends the panel to the latest version", async () => {
    const { server, user, onClose } = add({
      "POST /dashboards/{id}/versions": json(
        {
          ...envelopeFixture(spec, { id: "d1", version: 4 }),
          outcome: "created",
        },
        201
      ),
    })
    expect(await screen.findByText("Shop")).toBeInTheDocument()
    expect(screen.queryByText("Locked")).toBeNull()
    expect(screen.getByRole("button", { name: "Add panel" })).toHaveAttribute(
      "aria-disabled",
      "true"
    )
    await choose(user)
    expect(
      await screen.findByText("Added the panel to Shop")
    ).toBeInTheDocument()
    expect(onClose).toHaveBeenCalled()
    expect(
      server.calls("POST", "/dashboards/d1/versions")[0]?.body
    ).toMatchObject({
      summary: "Add a logs panel",
      parent_version: 3,
      spec: {
        panels: [
          { id: "logs" },
          { id: "logs-2", title: "Errors", gridPos: { y: 3 } },
        ],
      },
    })
  })

  it("says when the panel became a proposal", async () => {
    const { user } = add({
      "POST /dashboards/{id}/versions": json(
        { outcome: "proposed", proposal_id: "p1", revision: 2, opened: false },
        202
      ),
    })
    await choose(user)
    expect(
      await screen.findByText("Added to your open proposal (revision 2)")
    ).toBeInTheDocument()
  })

  it.each([
    [
      problem(409, "version_conflict", { latest_version: 5 }),
      /Someone saved this dashboard a moment ago/,
    ],
    [problem(403, "forbidden"), /You cannot edit this dashboard/],
    [
      json(
        {
          error: "bad",
          code: "invalid_spec",
          issues: [
            {
              path: "/panels/1",
              code: "query_failed",
              message: "parse failed",
            },
          ],
        },
        422
      ),
      /parse failed/,
    ],
  ])("explains a refused save %#", async (answer, text) => {
    const { user, onClose } = add({ "POST /dashboards/{id}/versions": answer })
    await choose(user)
    expect(await screen.findByText(text)).toBeInTheDocument()
    expect(onClose).not.toHaveBeenCalled()
  })

  it("searches and says when nothing editable matches", async () => {
    const { server, user } = add({
      "GET /dashboards": (request) => ({
        dashboards: request.search.includes("q=zz")
          ? []
          : [listed("d1", "Shop", true)],
        next_cursor: null,
      }),
    })
    await user.type(await screen.findByLabelText("Search dashboards"), "zz")
    expect(
      await screen.findByText("No dashboard you can edit matches.")
    ).toBeInTheDocument()
    expect(server.calls("GET", "/dashboards").at(-1)?.search).toBe(
      "?q=zz&limit=50"
    )
  })

  it("adds the panel to a new dashboard in My Dashboards in one request", async () => {
    const { server, user, onClose } = add({
      "GET /dashboards": { dashboards: [], next_cursor: null },
      "POST /dashboards": json(
        envelopeFixture({ ...spec, title: "Checkout errors" }, { id: "d9" }),
        201
      ),
    })
    expect(screen.queryByText("No dashboard you can edit matches.")).toBeNull()
    await user.click(
      await screen.findByRole("radio", {
        name: "New dashboard in My Dashboards",
      })
    )
    const name = screen.getByLabelText("Dashboard title")
    expect(name).toHaveValue("Logs")
    await user.clear(name)
    await user.type(name, "Checkout errors")
    await user.click(screen.getByRole("button", { name: "Add panel" }))
    expect(
      await screen.findByText(
        "Created Checkout errors in My Dashboards with the panel"
      )
    ).toBeInTheDocument()
    expect(onClose).toHaveBeenCalled()
    expect(server.calls("POST", "/dashboards")).toHaveLength(1)
    expect(server.calls("POST", "/dashboards")[0]?.body).toMatchObject({
      folder_id: "mine",
      spec: {
        title: "Checkout errors",
        panels: [{ id: "logs", title: "Logs", gridPos: { y: 0 } }],
      },
    })
  })

  it("keeps the panel open with the reason when the new dashboard is refused", async () => {
    const { server, user, onClose } = add({
      "GET /dashboards": { dashboards: [], next_cursor: null },
      "POST /dashboards": problem(403, "forbidden"),
    })
    await user.click(
      await screen.findByRole("radio", {
        name: "New dashboard in My Dashboards",
      })
    )
    await user.click(screen.getByRole("button", { name: "Add panel" }))
    expect(
      await screen.findByText(/You cannot edit this dashboard/)
    ).toBeInTheDocument()
    expect(onClose).not.toHaveBeenCalled()
    expect(server.calls("GET", "/dashboards/{id}")).toHaveLength(0)
  })

  it("retries a failed list", async () => {
    let failures = 0
    add({
      "GET /dashboards": () =>
        failures++ === 0
          ? problem(500, "internal")
          : { dashboards: [listed("d1", "Shop", true)], next_cursor: null },
    })
    const alert = await screen.findByRole("alert")
    await waitFor(() =>
      expect(
        within(alert).getByRole("button", { name: "Retry" })
      ).toBeInTheDocument()
    )
    within(alert).getByRole("button", { name: "Retry" }).click()
    expect(await screen.findByText("Shop")).toBeInTheDocument()
  })
})
