import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { ExistingMatches, type ExistingMatch } from "./existing-matches"

function match(patch: Partial<ExistingMatch> = {}): ExistingMatch {
  return fixture(componentSchemas.FindingExisting, {
    kind: "dashboard",
    id: "d1",
    title: "Node Exporter Full",
    url: "https://observebase.example.com/d/d1/node-exporter-full",
    folder: { id: "f1", title: "Hosts" },
    owner: "Asha",
    changed_at: "2026-11-25T14:00:00Z",
    changed_by: "Ravi",
    grade: "same",
    why: [],
    ...patch,
  })
}

const ranWith = {
  chat_id: "r1",
  model: "anthropic/sonnet",
  effort: "high",
  scope: fixture(componentSchemas.Scope, {
    from: "now-6h",
    to: "now",
    time_zone: "Asia/Kolkata",
    as_of: null,
    datasource_uids: ["prom"],
    services: ["checkout"],
  }),
}

describe("ExistingMatches", () => {
  it("lists what exists with its folder, owner and last change", async () => {
    fakeApi({})
    await renderSignedIn(
      <ExistingMatches
        matches={[
          match(),
          match({
            kind: "observation",
            id: "o1",
            title: "Node outage",
            grade: "related",
            changed_by: "",
          }),
        ]}
        prompt="Build a node dashboard"
        request={ranWith}
      />
    )
    expect(
      await screen.findByText("This already exists, so nothing new was built.")
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Node Exporter Full" })
    ).toHaveAttribute("href", "/d/d1/node-exporter-full")
    expect(screen.getByRole("link", { name: "Node outage" })).toHaveAttribute(
      "href",
      "/o/o1"
    )
    expect(screen.getAllByText(/Hosts, Asha, changed/)).toHaveLength(2)
    expect(screen.getByText(/by Ravi/)).toBeVisible()
    expect(screen.getByText(/Observation, covers part of it/)).toBeVisible()
  })

  it("says something close exists when nothing covers the whole request", async () => {
    fakeApi({})
    await renderSignedIn(
      <ExistingMatches
        matches={[match({ grade: "related" })]}
        prompt={null}
        request={ranWith}
      />
    )
    expect(
      await screen.findByText(
        "Something close already exists, so nothing new was built."
      )
    ).toBeVisible()
    expect(
      screen.queryByRole("button", { name: "Build a new one anyway" })
    ).toBeNull()
  })

  it.each([
    [
      "the dashboard that covers it",
      true,
      "Open dashboard",
      "/d/d1/node-exporter-full",
    ],
    ["the first one when none covers it", false, "Open observation", "/o/o1"],
  ])("has one main button that opens %s", async (_, covered, name, href) => {
    fakeApi({})
    const outage = match({
      kind: "observation",
      id: "o1",
      title: "Node outage",
      grade: "related",
    })
    await renderSignedIn(
      <ExistingMatches
        matches={covered ? [outage, match()] : [outage]}
        prompt={null}
        request={ranWith}
      />
    )
    const open = await screen.findAllByRole("link", { name: /^Open / })
    expect(open).toHaveLength(1)
    expect(open[0]).toHaveAccessibleName(name)
    expect(open[0]).toHaveAttribute("href", href)
  })

  it("renders nothing without matches", async () => {
    fakeApi({})
    const { container } = await renderSignedIn(
      <ExistingMatches matches={[]} prompt="x" request={ranWith} />
    )
    expect(container.textContent).toBe("")
  })

  it("builds a new one anyway by sending the same words with build_new", async () => {
    const api = fakeApi({
      "POST /runs": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r9",
          chat_id: null,
        }),
      },
    })
    const { user, router } = await renderSignedIn(
      <ExistingMatches
        matches={[match()]}
        prompt="Build a node dashboard"
        request={ranWith}
      />
    )
    await user.click(
      await screen.findByRole("button", { name: "Build a new one anyway" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/r9")
    )
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "Build a node dashboard",
      kind: "ask",
      build_new: true,
      chat_id: "r1",
      model: "anthropic/sonnet",
      effort: "high",
      datasource_uids: ["prom"],
      services: ["checkout"],
      from: "now-6h",
      to: "now",
    })
  })
})
