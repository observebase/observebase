import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"

import { useExportStore } from "./export-store"

const toBlob = vi.hoisted(() => vi.fn<() => Promise<Blob | null>>())
vi.mock("html-to-image", () => ({ toBlob }))

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  variables: [{ name: "env", type: "custom", options: ["prod", "staging"] }],
  panels: [
    {
      id: "s1",
      type: "stat",
      title: "Errors in $env",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 1" }],
    },
    {
      id: "r1",
      type: "row",
      title: "Extra",
      collapsed: true,
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [
        {
          id: "t1",
          type: "text",
          title: "Notes",
          gridPos: { x: 0, y: 5, w: 12, h: 3 },
          content: "Hidden notes",
        },
      ],
    },
  ],
}

function open() {
  fakeServer({
    "GET /auth/session": session("viewer"),
    "GET /dashboards/{id}": envelopeFixture(spec, { role: "viewer" }),
    "GET /dashboards/{id}/versions/{v}/panels/{p}/data": {
      frames: [{ fields: [{ name: "v", type: "number", values: [7] }] }],
    },
  })
  return renderRoute("/d/dash1/checkout")
}

async function exportAs(user: ReturnType<typeof open>["user"], item: string) {
  await user.click(await screen.findByRole("button", { name: /^More/ }))
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

afterEach(() => {
  useExportStore.getState().finish()
  vi.restoreAllMocks()
})

describe("exporting a dashboard", () => {
  it("lays every panel out on a sheet, prints when they have loaded and goes back", async () => {
    const print = vi.fn()
    vi.stubGlobal("print", print)
    const { user } = open()
    await screen.findByText("Errors in prod")
    await exportAs(user, "Print or save as PDF")
    expect(
      await screen.findByRole("heading", { name: "Checkout" })
    ).toBeInTheDocument()
    expect(screen.getByText("env: prod")).toBeInTheDocument()
    expect(await screen.findByText("Hidden notes")).toBeInTheDocument()
    await waitFor(() => expect(print).toHaveBeenCalledOnce())
    expect(screen.getByRole("status")).toHaveTextContent("Ready to print.")
    await user.click(
      screen.getByRole("button", { name: "Print or save as PDF" })
    )
    expect(print).toHaveBeenCalledTimes(2)
    window.dispatchEvent(new Event("afterprint"))
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "Back to dashboard" })
      ).toBeNull()
    )
  })

  it.each([
    [new Blob(["png"]), "Saved checkout-v3.png"] as const,
    [
      null,
      "The dashboard could not be drawn as an image. Try Print or save as PDF.",
    ],
  ])("downloads the sheet as an image %#", async (blob, message) => {
    toBlob.mockResolvedValue(blob)
    vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:x")
    vi.spyOn(URL, "revokeObjectURL").mockReturnValue()
    const downloads: string[] = []
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement
    ) {
      downloads.push(this.download)
    })
    const { user } = open()
    await screen.findByText("Errors in prod")
    await exportAs(user, "Download as image")
    expect(await screen.findByText(message)).toBeInTheDocument()
    await waitFor(() => expect(useExportStore.getState().mode).toBeNull())
    expect(downloads).toEqual(blob === null ? [] : ["checkout-v3.png"])
  })

  it("returns to the dashboard from the sheet", async () => {
    vi.stubGlobal("print", vi.fn())
    const { user } = open()
    await exportAs(user, "Print or save as PDF")
    const back = await screen.findByRole("button", {
      name: "Back to dashboard",
    })
    await user.click(back)
    expect(
      await screen.findByRole("button", { name: /^More/ })
    ).toBeInTheDocument()
    expect(within(document.body).queryByText("Ready to print.")).toBeNull()
  })
})
