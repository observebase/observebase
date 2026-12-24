import { useReducer } from "react"
import { act, screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { fakeServer, json, problem } from "@/test/fake-server"
import { renderWithProviders } from "@/test/render"

import { AskAgent } from "./ask-agent"
import { draftReducer, startDraft, type DraftAction } from "./draft"

type Routes = Parameters<typeof fakeServer>[0]

const panel: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "prom",
  queries: [{ query: "up" }, { query: "down" }],
}

const proposal: DataPanel = {
  ...panel,
  unit: "percent",
  queries: [{ query: 'up{code="500"}', legend: "5xx" }, { query: "down" }],
}

function ask(routes: Routes = {}, blockedReason: string | null = null) {
  const server = fakeServer({
    "GET /agent": { available: true },
    "POST /dashboards/{id}/suggestions": () =>
      json({ suggestion: { id: "g1", status: "queued" } }, 202),
    "GET /dashboards/{id}/suggestions/{sid}": {
      suggestion: { id: "g1", status: "succeeded", panel: { ...proposal } },
    },
    ...routes,
  })
  const held: { draft: unknown; dispatch: (action: DraftAction) => void } = {
    draft: panel,
    dispatch: () => undefined,
  }
  function Form() {
    const [draft, dispatch] = useReducer(draftReducer, startDraft(4, panel))
    held.draft = draft.panel
    held.dispatch = dispatch
    return (
      <AskAgent
        dashboardId="d1"
        version={4}
        draft={draft.panel}
        dispatch={dispatch}
        blockedReason={blockedReason}
      />
    )
  }
  const app = renderWithProviders(<Form />)
  const input = () =>
    screen.findByRole("textbox", { name: /^Ask the agent to change/ })
  return {
    ...app,
    server,
    held,
    input,
    suggest: async (text: string) => {
      await app.user.type(await input(), `${text}{Enter}`)
    },
    card: async () =>
      within(await screen.findByRole("region", { name: "Agent suggestion" })),
  }
}

describe("asking the agent to change a query", () => {
  it("shows what the agent proposes and keeps the edits made while it worked", async () => {
    const { server, user, held, suggest, card } = ask()
    await suggest(" only 5xx ")
    const shown = await card()
    expect(await shown.findByText(/^3 changes: /)).toBeVisible()
    expect(shown.getByText('+ up{code="500"}')).toBeVisible()
    expect(shown.getByText("- up")).toBeVisible()
    expect(shown.getByText('unit: none → "percent"')).toBeVisible()
    expect(shown.getByText('Query A legend: none → "5xx"')).toBeVisible()
    act(() => {
      held.dispatch({ type: "setTitle", title: "Mine" })
      held.dispatch({ type: "setQuery", index: 1, query: "down > 1" })
    })
    await user.click(shown.getByRole("button", { name: "Accept" }))
    expect(held.draft).toEqual({
      ...proposal,
      title: "Mine",
      queries: [proposal.queries[0], { query: "down > 1" }],
    })
    expect(screen.queryByRole("region")).toBeNull()
    expect(screen.getByRole("status")).toHaveTextContent("Save to keep it.")
    expect(server.calls("POST", "/dashboards/d1/suggestions")[0]?.body).toEqual(
      { version: 4, panel_id: "s1", prompt: "only 5xx", panel }
    )
  })

  it("asks for a prompt first, and clears the message on typing", async () => {
    const { server, user, input } = ask()
    await user.click(await screen.findByRole("button", { name: "Suggest" }))
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Describe the change you want first."
    )
    await user.type(await input(), "x")
    expect(screen.queryByRole("alert")).toBeNull()
    expect(server.calls("POST", /suggestions$/)).toHaveLength(0)
  })

  it.each([
    ["the same panel", { ...panel }, "The agent proposed no change."],
    [
      "another panel",
      { ...proposal, id: "s2" },
      "The agent did not return a usable panel.",
    ],
    [
      "something that is no panel",
      { id: "s1" },
      "The agent did not return a usable panel.",
    ],
  ])("offers no Accept for %s", async (_, answer, text) => {
    const { user, suggest, card } = ask({
      "GET /dashboards/{id}/suggestions/{sid}": {
        suggestion: { id: "g1", status: "succeeded", panel: answer },
      },
    })
    await suggest("faster")
    const shown = await card()
    expect(await shown.findByText(text)).toBeVisible()
    expect(shown.queryByRole("button", { name: "Accept" })).toBeNull()
    await user.click(shown.getByRole("button", { name: "Discard" }))
    expect(screen.queryByRole("region")).toBeNull()
  })

  it("says why a suggestion failed and sends the same request again", async () => {
    const { server, user, suggest, card } = ask({
      "GET /dashboards/{id}/suggestions/{sid}": {
        suggestion: {
          id: "g1",
          status: "failed",
          error: "The query did not run.",
          steps: [{ message: "Ran the query", status: "error" }],
        },
      },
    })
    await suggest("faster")
    const shown = await card()
    expect(await shown.findByRole("alert")).toHaveTextContent(
      "The query did not run."
    )
    expect(shown.getByText("Step failed")).toBeInTheDocument()
    await user.click(shown.getByRole("button", { name: "Try again" }))
    await waitFor(() =>
      expect(
        server
          .calls("POST", "/dashboards/d1/suggestions")
          .map((call) => call.body)
      ).toMatchObject([{ prompt: "faster" }, { prompt: "faster" }])
    )
  })

  it.each<[string, Routes, string]>([
    [
      "the request is refused",
      {
        "POST /dashboards/{id}/suggestions": problem(
          429,
          "too_many_suggestions"
        ),
      },
      "You already have 2 suggestions running. Wait for one to finish.",
    ],
    [
      "the suggestion is gone",
      {
        "GET /dashboards/{id}/suggestions/{sid}": problem(404, "not_found"),
      },
      "Not_found problem.",
    ],
  ])("lets the user ask again when %s", async (_, routes, text) => {
    const { suggest } = ask(routes)
    await suggest("faster")
    expect(await screen.findByRole("alert")).toHaveTextContent(text)
    expect(screen.getByRole("button", { name: "Suggest" })).toBeEnabled()
  })

  it("is not offered without a model, and says why while it is blocked", async () => {
    const { unmount, input } = ask({}, "Open the latest version.")
    expect(await input()).toBeDisabled()
    expect(screen.getByText("Open the latest version.")).toBeVisible()
    unmount()
    ask({ "GET /agent": { available: false } })
    await waitFor(() => expect(screen.queryByRole("textbox")).toBeNull())
  })
})
