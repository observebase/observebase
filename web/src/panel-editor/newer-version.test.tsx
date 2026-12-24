import { act, screen } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { useLayoutStore } from "@/dashboards/edit/layout-store"
import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"
import { FakeEventSource } from "@/test/fake-event-source"

function specWith(panel: { title: string; content: string }): Dashboard {
  return {
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    panels: [
      {
        id: "t1",
        type: "text",
        gridPos: { x: 0, y: 0, w: 12, h: 4 },
        ...panel,
      },
    ],
  }
}

const notes = { title: "Notes", content: "Read me" }

async function editTitle() {
  let latest = envelopeFixture(specWith(notes))
  fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": () => latest,
    "GET /datasources": { datasources: [] },
  })
  const { user } = renderRoute("/d/dash1/checkout?panel=t1&edit=query")
  const title = await screen.findByLabelText("Title")
  await user.type(title, "!")
  return {
    title,
    someoneSaves: (theirs: typeof notes) => {
      latest = envelopeFixture(specWith(theirs), { version: 5 })
      const stream = FakeEventSource.open().find((source) =>
        source.url.includes("dash1")
      )
      act(() => {
        stream?.emit("ready", { dashboard_id: "dash1", latest_version: 3 })
        stream?.emit("version.created", {
          dashboard_id: "dash1",
          version: 5,
          summary: "",
          author: { name: "Grace" },
        })
      })
    },
  }
}

afterEach(() => {
  useLayoutStore.getState().end()
  localStorage.clear()
})

describe("someone else saving the same panel while it is edited", () => {
  it("names what both changed and whose value will win", async () => {
    const { title, someoneSaves } = await editTitle()
    someoneSaves({ ...notes, title: "Runbook" })
    expect(
      await screen.findByText(/version 5 has "Runbook", yours is "Notes!"/)
    ).toBeInTheDocument()
    expect(title).toHaveValue("Notes!")
  })

  it("says so when nothing overlaps", async () => {
    const { someoneSaves } = await editTitle()
    someoneSaves({ ...notes, content: "Read this" })
    expect(
      await screen.findByText(/Nothing you changed overlaps with it/)
    ).toBeInTheDocument()
    expect(screen.queryByText(/You both changed/)).not.toBeInTheDocument()
  })
})
