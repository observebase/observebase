import { screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import { observebaseKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import {
  EvidenceRailContext,
  RunEvidenceContext,
} from "@/runs/evidence-context"
import { Toaster } from "@/components/ui/sonner"
import type { Answer } from "@/answers/queries"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import {
  created,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import { AnswerCard, EvidenceInSheet, evidenceChipText } from "./answer-card"
import { useRevisionsAsked } from "./revisions-asked"
import { pageOf } from "@/test/paged"

const panel = showPanelResult.structuredContent.panel
const data = showPanelResult.structuredContent.data

function finding(patch: Partially<Answer> = {}): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    observation_id: null,
    title: "Checkout errors",
    markdown: "Checkout fails since the deploy.",
    from: "2026-11-25T14:00:00Z",
    to: "2026-11-25T15:00:00Z",
    suggested_change: null,
    ...patch,
  })
}

const twoPanels = finding({
  evidence: [
    { ...panel, id: "E1", title: "Error rate" },
    { ...panel, id: "E2", title: "Latency" },
  ],
  claims: [
    {
      text: "Errors rose after the deploy.",
      figures: [],
      evidence: ["E1"],
      inferred: false,
    },
  ],
})

const evidenceRoutes = {
  "GET /datasources": pageOf("datasources", []),
  "GET /runs/f1/answer/panels/E1/data": data,
  "GET /runs/f1/answer/panels/E2/data": data,
}

function request(
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    status: "succeeded",
    state: "succeeded",
    from: "2026-11-25T14:00:00Z",
    to: "2026-11-25T15:00:00Z",
    as_of: null,
    allowed_actions: ["rerun"],
    ...patch,
  })
}

function dashboard(provisioned: boolean, edit: boolean) {
  return fixture(componentSchemas.DashboardWithVersion, {
    dashboard: {
      id: "d1",
      provisioned,
      permissions: { comment: edit, edit, manage: false, create: false },
    },
  })
}

beforeEach(() => {
  useRevisionsAsked.setState({ findingIds: new Set() })
})

async function openMenu(user: { click: (element: Element) => Promise<void> }) {
  await user.click(screen.getByRole("button", { name: "Answer actions" }))
}

describe("AnswerCard", () => {
  it("leads with a chart, shows the rest of the evidence open and shows the answer as written", async () => {
    const api = fakeApi(evidenceRoutes)
    const { user } = await renderSignedIn(
      <AnswerCard finding={twoPanels} requestId="r1" canSave={false} menu />
    )

    expect(screen.getByText("Errors rose after the deploy.")).toBeVisible()
    await waitFor(() =>
      expect(api.sent("GET", "/runs/f1/answer/panels/E1/data")).toHaveLength(1)
    )
    await waitFor(() =>
      expect(api.sent("GET", "/runs/f1/answer/panels/E2/data")).toHaveLength(1)
    )
    const toggle = screen.getByRole("button", { name: "2 evidence panels" })
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    await user.click(toggle)
    expect(toggle).toHaveAttribute("aria-expanded", "false")

    await openMenu(user)
    await user.click(
      await screen.findByRole("menuitem", {
        name: /Show the answer as written/,
      })
    )
    const written = screen.getByRole("region", {
      name: "The answer as written",
    })
    expect(
      await within(written).findByText("Checkout fails since the deploy.")
    ).toBeInTheDocument()
    await openMenu(user)
    await user.click(
      await screen.findByRole("menuitem", {
        name: /Hide the answer as written/,
      })
    )
    expect(
      screen.queryByRole("region", { name: "The answer as written" })
    ).toBeNull()
  })

  it("renders an answer without claims as agent text, never as HTML", async () => {
    fakeApi({})
    await renderSignedIn(
      <AnswerCard
        finding={finding({
          markdown:
            'See <script>alert(1)</script><img src=x onerror="alert(1)"> `p99`',
        })}
        requestId="r1"
        canSave={false}
      />
    )
    expect((await screen.findByText("p99")).tagName).toBe("CODE")
    expect(document.querySelector("script, img")).toBeNull()
  })

  it("turns an unsaved answer into an observation and opens it", async () => {
    fakeApi({
      "POST /runs/r1/observation": created({
        observation_id: "o7",
        url: "/o/o7",
        replayed: false,
        outcome: "created",
      }),
    })
    const { user, router } = await renderSignedIn(
      <AnswerCard finding={finding()} requestId="r1" canSave />
    )
    await user.click(screen.getByRole("button", { name: "Create observation" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/o/o7"))
  })

  it("reports an observation that could not be created", async () => {
    fakeApi({
      "POST /runs/r1/observation": problem(403, "forbidden", "not allowed"),
    })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <AnswerCard finding={finding()} requestId="r1" canSave />
      </>
    )
    await user.click(screen.getByRole("button", { name: "Create observation" }))
    expect(await screen.findByText("Not allowed.")).toBeInTheDocument()
  })

  it("links a saved answer to its observation", async () => {
    fakeApi({
      ...evidenceRoutes,
      "GET /observations/o1": fixture(componentSchemas.ObservationEnvelope, {
        observation: { id: "o1", pinned: false, can_pin: true },
      }),
    })
    await renderSignedIn(
      <AnswerCard
        finding={{ ...twoPanels, observation_id: "o1" }}
        requestId="r1"
        canSave
        chatId="c1"
      />
    )
    expect(
      screen.queryByRole("button", { name: "Create observation" })
    ).toBeNull()
    expect(
      screen.getByRole("link", { name: "Open the observation" })
    ).toHaveAttribute("href", "/o/o1")
    expect(
      screen.getByRole("button", { name: "Make a dashboard" })
    ).toBeVisible()
  })

  it.each([
    [() => Promise.resolve(), "Copied the answer"],
    [() => Promise.reject(new Error("denied")), "Could not copy the answer"],
  ])("copies the answer as Markdown %#", async (write, text) => {
    fakeApi({})
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <AnswerCard
          finding={finding()}
          requestId="r1"
          canSave={false}
          menu
          actions={<button type="button">Extra</button>}
        />
      </>
    )
    const writeText = vi.fn(write)
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    })
    await openMenu(user)
    expect(screen.getByRole("button", { name: "Extra" })).toBeInTheDocument()
    await user.click(
      await screen.findByRole("menuitem", { name: /Copy answer/ })
    )
    expect(writeText).toHaveBeenCalledWith("Checkout fails since the deploy.")
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("re-runs the question from the answer", async () => {
    const queryClient = testQueryClient()
    queryClient.setQueryData(observebaseKeys.request("r1"), request())
    const api = fakeApi({
      "POST /runs/r1/rerun": respond(202, {
        request: request({ id: "r2" }),
      }),
    })
    const { user } = await renderSignedIn(
      <AnswerCard finding={finding()} requestId="r1" canSave={false} menu />,
      { queryClient }
    )
    const rerun = screen.getByRole("button", { name: "Re-run" })
    await user.click(rerun)
    expect(rerun).toHaveAttribute("aria-expanded", "true")
    const form = screen.getByRole("form")
    await user.click(within(form).getByRole("button", { name: "Re-run" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/rerun")).toHaveLength(1)
    )
  })

  describe("revising the dashboard", () => {
    const change = finding({ suggested_change: "Add a latency panel" })

    function revise(onRevise: () => Promise<boolean | string>, patch = {}) {
      return {
        onRevise,
        pending: false,
        blocked: null,
        dashboardId: "d1",
        ...patch,
      }
    }

    it("marks the revision asked for once it is sent", async () => {
      fakeApi({ "GET /dashboards/d1": dashboard(false, true) })
      const onRevise = vi.fn(() => Promise.resolve(true))
      const { user } = await renderSignedIn(
        <AnswerCard
          finding={change}
          requestId="r1"
          canSave
          revise={revise(onRevise, { note: "Goes to the proposal." })}
        />
      )
      expect(
        screen.getByText("Suggested change: Add a latency panel")
      ).toBeVisible()
      expect(screen.getByText("Goes to the proposal.")).toBeVisible()
      expect(
        screen.getByRole("button", { name: "Create observation" })
      ).toBeVisible()
      await user.click(
        screen.getByRole("button", { name: "Revise the dashboard" })
      )
      expect(
        await screen.findByRole("button", { name: "Revision asked for" })
      ).toHaveAttribute("aria-disabled", "true")
      expect(
        screen.getByText("The revision was asked for.")
      ).toBeInTheDocument()
      expect(onRevise).toHaveBeenCalledOnce()
    })

    it("shows a refusal when the revision is refused", async () => {
      fakeApi({ "GET /dashboards/d1": dashboard(false, true) })
      const { user } = await renderSignedIn(
        <AnswerCard
          finding={change}
          requestId="r1"
          canSave={false}
          revise={revise(() => Promise.resolve("The agent is off."))}
        />
      )
      await user.click(
        screen.getByRole("button", { name: "Revise the dashboard" })
      )
      expect(await screen.findByRole("alert")).toHaveTextContent(
        "The agent is off."
      )
    })

    it("says why a revision is blocked", async () => {
      fakeApi({ "GET /dashboards/d1": dashboard(false, true) })
      await renderSignedIn(
        <AnswerCard
          finding={change}
          requestId="r1"
          canSave={false}
          revise={revise(() => Promise.resolve(true), {
            blocked: "Turn the agent on.",
          })}
        />
      )
      expect(await screen.findByText("Turn the agent on.")).toBeVisible()
    })

    it("offers a copy of a starter dashboard instead", async () => {
      fakeApi({ "GET /dashboards/d1": dashboard(true, false) })
      await renderSignedIn(
        <AnswerCard
          finding={change}
          requestId="r1"
          canSave={false}
          revise={revise(() => Promise.resolve(true))}
        />
      )
      expect(
        await screen.findByText(/Duplicate it to get a copy you can change/)
      ).toBeVisible()
      expect(
        screen.queryByRole("button", { name: "Revise the dashboard" })
      ).toBeNull()
    })
  })

  it("sends the evidence to the rail when the run's evidence docks there", async () => {
    fakeApi(evidenceRoutes)
    const pick = vi.fn()
    await renderSignedIn(
      <EvidenceRailContext.Provider value={{ routed: true, pick }}>
        <RunEvidenceContext.Provider
          value={{ requestId: "r1", finding: twoPanels, panels: [] }}
        >
          <AnswerCard finding={twoPanels} requestId="r1" canSave={false} />
        </RunEvidenceContext.Provider>
      </EvidenceRailContext.Provider>
    )
    expect(
      screen.queryByRole("button", { name: "2 evidence panels" })
    ).toBeNull()
    screen.getByRole("button", { name: "Evidence 2" }).click()
    expect(pick).toHaveBeenCalledWith("r1", "E1")
  })
})

describe("answer card helpers", () => {
  it.each([
    [1, "1 evidence panel"],
    [3, "3 evidence panels"],
  ])("counts %i evidence panels", (count, text) => {
    expect(evidenceChipText(count)).toBe(text)
  })

  it("shows no sheet button without a routed rail", async () => {
    fakeApi({})
    await renderSignedIn(
      <EvidenceInSheet requestId="r1" count={2} first="E1" />
    )
    expect(screen.queryByRole("button")).toBeNull()
  })
})
