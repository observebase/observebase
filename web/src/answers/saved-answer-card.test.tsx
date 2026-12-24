import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import { fixture, type Partially } from "@/test/api-fixtures"
import { created, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { SavedAnswerCard } from "./saved-answer-card"
import type { Answer } from "./queries"

const evidence = {
  ...showPanelResult.structuredContent.panel,
  id: "E1",
  title: "Checkout errors",
}

function finding(patch: Partially<Answer> = {}): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    title: "Checkout errors",
    markdown: "Checkout fails since the deploy.",
    from: "2026-11-25T14:00:00Z",
    to: "2026-11-25T15:00:00Z",
    ...patch,
  })
}

const datasources = {
  datasources: [
    fixture(componentSchemas.DatasourceStatus, {
      uid: "fake",
      type: "prometheus",
      name: "Prometheus",
    }),
  ],
}

const observation = (pinned: boolean, canPin = true) =>
  fixture(componentSchemas.ObservationEnvelope, {
    observation: {
      id: "o1",
      dashboard_id: "d1",
      pinned,
      can_pin: canPin,
    },
  })

describe("SavedAnswerCard", () => {
  it("renders agent markdown without raw HTML or unsafe links", async () => {
    fakeApi({})
    await renderSignedIn(
      <SavedAnswerCard
        finding={finding({
          agent_request_id: null,
          markdown:
            'Use <b>bold</b> <img src="x" onerror="alert(1)"> and [run](javascript:alert(1)) or [docs](https://example.test/docs) `rate()` ![chart](https://example.test/c.png) ![](https://example.test/d.png)\n\n<script>alert(1)</script>',
        })}
        showOpenLink={false}
      />
    )

    const docs = await screen.findByRole("link", { name: "docs" })
    expect(docs).toHaveAttribute("href", "https://example.test/docs")
    expect(screen.getByText("rate()").tagName).toBe("CODE")
    expect(screen.getByRole("link", { name: "chart" })).toHaveAttribute(
      "href",
      "https://example.test/c.png"
    )
    expect(
      screen.getByRole("link", { name: "https://example.test/d.png" })
    ).toBeInTheDocument()
    expect(document.querySelector("b, img, script")).toBeNull()
    expect(
      screen.queryByRole("link", { name: "run" })?.getAttribute("href") ?? ""
    ).not.toMatch(/javascript/i)
  })

  it("shows claims, folds the evidence open and reads its data from the finding", async () => {
    const api = fakeApi({
      "GET /datasources": datasources,
      "GET /runs/f1/answer/panels/E1/data":
        showPanelResult.structuredContent.data,
    })
    const { user } = await renderSignedIn(
      <SavedAnswerCard
        finding={finding({
          evidence: [evidence, { ...evidence, id: "E2", title: "Latency" }],
          claims: [
            {
              text: "Errors rose to 8 per second.",
              figures: [],
              evidence: ["E2"],
              inferred: false,
            },
          ],
        })}
        showOpenLink={false}
      />
    )

    expect(
      await screen.findByText(/Errors rose to 8 per second/)
    ).toBeInTheDocument()
    const toggle = screen.getByRole("button", { expanded: false, name: /2/ })
    await user.click(toggle)
    expect(toggle).toHaveAttribute("aria-expanded", "true")
    await waitFor(() =>
      expect(
        api.sent("GET", "/runs/f1/answer/panels/E1/data")
      ).not.toHaveLength(0)
    )
    expect(
      await screen.findByRole("link", { name: "Open in Explore" })
    ).toHaveAttribute("href", expect.stringContaining("/explore"))

    await user.click(screen.getByRole("button", { name: "Answer actions" }))
    await user.click(
      await screen.findByRole("menuitem", {
        name: "Show the answer as written",
      })
    )
    const written = screen.getByRole("region", {
      name: "The answer as written",
    })
    expect(
      await within(written).findByText("Checkout fails since the deploy.")
    ).toBeInTheDocument()
  })

  it("lays out a root cause with its strength, ruled out ideas, gaps and next steps", async () => {
    fakeApi({})
    await renderSignedIn(
      <SavedAnswerCard
        finding={finding({
          root_cause: {
            component: "checkout",
            kind: "deploy",
            summary: "The 14:02 deploy broke checkout.",
          },
          strength: 2,
          hypotheses: [
            {
              text: "Deploy",
              status: "confirmed",
              evidence: [],
              detail: "Errors start with the rollout.",
            },
            {
              text: "Database saturation",
              status: "ruled_out",
              evidence: [],
              detail: null,
            },
          ],
          not_checked: [
            {
              name: "Tempo",
              datasource: null,
              reason: "no_access",
              note: null,
            },
          ],
          reads_refused: 1,
          next_steps: ["Roll back", "Add a canary"],
        })}
        showOpenLink={false}
      />
    )

    const finding_ = screen.getByLabelText("Saved answer")
    expect(finding_).toHaveTextContent("The 14:02 deploy broke checkout.")
    expect(finding_).toHaveTextContent("Confirmed by 2 reads")
    expect(finding_).toHaveTextContent("Errors start with the rollout.")
    expect(finding_).toHaveTextContent("Database saturation")
    expect(finding_).toHaveTextContent("Tempo (no access)")
    expect(within(finding_).getByText("Next steps")).toBeInTheDocument()
    expect(within(finding_).getAllByRole("listitem")).toHaveLength(2)
  })

  it("pins a saved finding's observation to its dashboard and opens the observation", async () => {
    const api = fakeApi({
      "GET /observations/o1": observation(false),
      "POST /observations/o1/pin": created({
        dashboard_id: "d1",
        annotation_id: "a1",
      }),
    })
    const { user } = await renderSignedIn(
      <SavedAnswerCard
        finding={finding({ observation_id: "o1" })}
        showOpenLink
      />
    )

    expect(
      screen.getByRole("link", { name: "Open observation" })
    ).toHaveAttribute("href", "/o/o1")
    await user.click(
      await screen.findByRole("button", { name: "Pin to dashboard" })
    )
    expect(await screen.findByText("Pinned to the dashboard")).toBeVisible()
    expect(screen.getByRole("link", { name: "Open dashboard" })).toBeVisible()
    expect(api.sent("POST", "/observations/o1/pin")).toHaveLength(1)
  })

  it.each([
    [observation(true), "Pinned to the dashboard"],
    [observation(false, false), null],
  ])("shows the pin state it is given %#", async (envelope, text) => {
    const api = fakeApi({ "GET /observations/o1": envelope })
    await renderSignedIn(
      <SavedAnswerCard
        finding={finding({ observation_id: "o1" })}
        showOpenLink={false}
      />
    )
    await waitFor(() =>
      expect(api.sent("GET", "/observations/o1")).toHaveLength(1)
    )
    if (text === null) {
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: "Pin to dashboard" })
        ).not.toBeInTheDocument()
      )
    } else {
      expect(await screen.findByText(text)).toBeInTheDocument()
    }
  })

  it("makes a dashboard from the evidence and opens it with the chat", async () => {
    const saved = fixture(componentSchemas.DashboardWithVersion, {
      dashboard: { id: "d9", title: "Checkout" },
    })
    const api = fakeApi({
      "GET /observations/o1": observation(false),
      "GET /datasources": datasources,
      "POST /runs/f1/answer/dashboard": created(saved),
    })
    const { user, router } = await renderSignedIn(
      <SavedAnswerCard
        finding={finding({ observation_id: "o1", evidence: [evidence] })}
        chatId="c1"
        showOpenLink={false}
      />
    )

    await user.click(screen.getByRole("button", { name: "Make a dashboard" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/d/d9/checkout")
    )
    expect(router.state.location.search).toEqual({ tab: "chat", chat: "c1" })
    expect(api.sent("POST", "/runs/f1/answer/dashboard")).toHaveLength(1)
  })

  it("creates an observation from a chat answer", async () => {
    const api = fakeApi({
      "POST /runs/r1/observation": created({
        observation_id: "o7",
        url: "/o/o7",
        replayed: false,
        outcome: "created",
      }),
    })
    const { user, router } = await renderSignedIn(
      <SavedAnswerCard
        finding={finding({
          root_cause: { component: "x", kind: "deploy", summary: "A deploy." },
        })}
        showOpenLink={false}
        canSave
      />
    )
    await user.click(screen.getByRole("button", { name: "Create observation" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/o/o7"))
    expect(api.sent("POST", "/runs/r1/observation")).toHaveLength(1)
  })

  it.each([
    [() => Promise.resolve(), "Copied the answer"],
    [() => Promise.reject(new Error("denied")), "Could not copy the answer"],
  ])("copies the answer as written %#", async (write, text) => {
    fakeApi({})
    const { Toaster } = await import("@/components/ui/sonner")
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <SavedAnswerCard finding={finding()} showOpenLink={false} />
      </>
    )
    const writeText = vi.fn(write)
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    })
    await user.click(screen.getByRole("button", { name: "Answer actions" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Copy answer" })
    )
    expect(writeText).toHaveBeenCalledWith("Checkout fails since the deploy.")
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("shows a refused dashboard as a toast", async () => {
    fakeApi({
      "GET /observations/o1": observation(false),
      "GET /datasources": datasources,
      "POST /runs/f1/answer/dashboard": problem(
        403,
        "forbidden",
        "not allowed"
      ),
    })
    const { Toaster } = await import("@/components/ui/sonner")
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <SavedAnswerCard
          finding={finding({ observation_id: "o1", evidence: [evidence] })}
          chatId={undefined}
          showOpenLink={false}
        />
      </>
    )
    await user.click(screen.getByRole("button", { name: "Make a dashboard" }))
    expect(await screen.findByText("Not allowed.")).toBeInTheDocument()
  })
})
