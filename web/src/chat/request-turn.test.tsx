import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import type { Answer } from "@/answers/queries"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  editor,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import { RequestTurn, workingText } from "./request-turn"

const started = "2026-11-25T14:00:00Z"
const finished = "2026-11-25T14:01:05Z"

function run(patch: Partially<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "build",
    title: "Checkout health",
    prompt: "Build a checkout dashboard",
    intent: "ask",
    investigation: false,
    base_version: null,
    comment_id: null,
    panel_id: null,
    dashboard_id: null,
    chat_id: "c1",
    status: "succeeded",
    state: "succeeded",
    result_kind: "none",
    result_version: null,
    allowed_actions: [],
    build: null,
    build_saved_at: null,
    steps: [],
    live_text: null,
    usage: null,
    error: null,
    failure_code: null,
    continues_id: null,
    continued_by: null,
    retried_by: null,
    continue_note: null,
    proposal_id: null,
    queue_position: null,
    can_cancel: false,
    read_only: false,
    redacted: false,
    finding: null,
    settled: null,
    subject_observation_id: null,
    conclude_requested_at: null,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    created_at: started,
    started_at: started,
    finished_at: finished,
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    scope: null,
    ...patch,
  })
}

function step(patch: Partially<ObservebaseRequest["steps"][number]> = {}) {
  return fixture(componentSchemas.AgentStep, {
    at: started,
    phase: "query",
    tool: "query",
    status: "ok",
    message: "Queried the error rate",
    duration_ms: 1200,
    ...patch,
  })
}

function finding(patch: Partially<Answer> = {}): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    observation_id: null,
    title: "Checkout errors",
    markdown: "Checkout fails since the deploy.",
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    suggested_change: null,
    ask_on: null,
    claims: [
      {
        text: "Errors rose after the 14:02 deploy.",
        figures: [],
        evidence: [],
        inferred: true,
      },
    ],
    ...patch,
  })
}

const spec = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "a",
      type: "timeseries",
      title: "Error rate",
      gridPos: { x: 0, y: 0, w: 12, h: 8 },
      datasource: { uid: "prom" },
      queries: [{ refId: "A", expr: "up" }],
    },
  ],
}

function turn(
  request: ObservebaseRequest,
  props: Partial<Parameters<typeof RequestTurn>[0]> = {}
) {
  return (
    <>
      <Toaster />
      <RequestTurn
        summary={request}
        loadSteps
        onRetried={() => undefined}
        {...props}
      />
    </>
  )
}

describe("RequestTurn", () => {
  it("shows a running build with its panels so far and the agent's words as plain text", async () => {
    const live = run({
      status: "running",
      state: "running",
      finished_at: null,
      build: { saves: 1, panels: 1, planned_panels: 3, title: "Checkout" },
      steps: [step(), step({ status: "error", message: "Query failed" })],
      live_text: 'Looking at <b>errors</b> <img src=x onerror="alert(1)">',
    })
    fakeApi({
      "GET /runs/r1": { request: live },
      "GET /runs/r1/build": {
        build: fixture(componentSchemas.AgentBuild, {
          request_id: "r1",
          saves: 1,
          panels: 1,
          planned_panels: 3,
          spec,
        }),
      },
    })
    await renderSignedIn(turn(live))

    const section = screen.getByRole("region", { name: /^Request / })
    expect(section).toHaveAttribute("aria-busy", "true")
    expect(
      await screen.findByRole("link", { name: "Open build" })
    ).toHaveAttribute("href", "/b/r1")
    expect(
      await screen.findByText(
        'Looking at <b>errors</b> <img src=x onerror="alert(1)">'
      )
    ).toBeInTheDocument()
    expect(section.querySelector("b, img")).toBeNull()
    expect(
      within(section).getByRole("list", { name: "Progress" })
    ).toBeInTheDocument()
  })

  it("links a finished build to the version it saved", async () => {
    const done = run({
      dashboard_id: "d1",
      result_kind: "version",
      result_version: 2,
      steps: [step()],
    })
    fakeApi({
      "GET /runs/r1": { request: done },
      "GET /dashboards/d1/versions/2": fixture(
        componentSchemas.DashboardWithVersion,
        {
          dashboard: { id: "d1", title: "Checkout" },
          version: { version: 2, spec },
        }
      ),
    })
    const { user } = await renderSignedIn(turn(done))

    expect(await screen.findByText(/Saved as version 2/)).toBeInTheDocument()
    expect(screen.getByText(/^1 panel/)).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Open dashboard" })
    ).toHaveAttribute("href", expect.stringContaining("/d/d1"))
    const details = screen.getByRole("group")
    await user.click(
      within(details).getByText(/1 step/, { selector: "summary" })
    )
    expect(
      await screen.findByText(/Queried the error rate/)
    ).toBeInTheDocument()
  })

  it("offers to add the panels a saved part of a build is missing", async () => {
    const partial = run({
      status: "failed",
      state: "failed",
      dashboard_id: "d1",
      result_kind: "partial_version",
      result_version: 3,
      build_saved_at: finished,
      failure_code: "run_timeout",
    })
    const api = fakeApi({
      "GET /runs/r1": { request: partial },
      "GET /dashboards/d1/versions/3": fixture(
        componentSchemas.DashboardWithVersion,
        {
          dashboard: { id: "d1", title: "Checkout" },
          version: { version: 3, spec, summary: "Saved 1 of 4 panels" },
        }
      ),
      "POST /runs": { request: run({ id: "r2" }) },
    })
    const { user, router } = await renderSignedIn(turn(partial))
    expect(
      screen.getByText("You saved what was built as version 3.")
    ).toBeVisible()
    expect(
      await screen.findByText(
        /^1 of 4 panels.*, saved before the run finished$/
      )
    ).toBeVisible()
    await user.click(
      screen.getByRole("button", { name: "Add the missing panels" })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/c1")
    )
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      kind: "revise",
      dashboard_id: "d1",
      prompt: expect.stringMatching(
        /^Add the panels that are still missing/
      ) as string,
    })
  })

  it("explains a failed build and tries it again in a new run", async () => {
    const failed = run({
      status: "failed",
      state: "failed",
      dashboard_id: null,
      build: { saves: 1, panels: 1, planned_panels: 3, title: "Checkout" },
      failure_code: "run_timeout",
      error: "context deadline exceeded",
      allowed_actions: ["retry", "keep_build"],
      steps: [step(), step()],
    })
    const api = fakeApi({
      "GET /runs/r1": { request: failed },
      "GET /runs/r1/build": {
        build: fixture(componentSchemas.AgentBuild, {
          request_id: "r1",
          saves: 1,
          spec,
        }),
      },
      "POST /runs/r1/retry": respond(202, { request: run({ id: "r2" }) }),
      "POST /runs/r1/build/save": problem(409, "version_conflict"),
    })
    const { user, router } = await renderSignedIn(turn(failed))

    const alert = await screen.findByText(
      /The run reached the server's time limit after step 2/
    )
    expect(alert).toBeVisible()
    expect(screen.getByText("The dashboard could not be built.")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Details" }))
    expect(screen.getByText("Context deadline exceeded.")).toBeVisible()
    expect(screen.getByText("Code run_timeout")).toBeVisible()

    await user.click(
      screen.getByRole("button", { name: "Save what was built" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/build/save")).toHaveLength(1)
    )

    await user.click(screen.getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/r2"))
  })

  it("links a failed run to the run that continued it", async () => {
    const failed = run({
      status: "failed",
      state: "failed",
      failure_code: "budget_exhausted",
      continued_by: "r7",
      retried_by: "r8",
    })
    fakeApi({ "GET /runs/r1": { request: failed } })
    await renderSignedIn(turn(failed))
    expect(
      await screen.findByRole("link", { name: "Continued in a new run" })
    ).toHaveAttribute("href", "/c/r7")
    expect(
      screen.getByRole("link", { name: "Tried again in a new run" })
    ).toHaveAttribute("href", "/c/r8")
  })

  it.each([
    [{ kind: "user" as const, id: editor.id, name: "Ada" }, "You"],
    [{ kind: "user" as const, id: "u-root", name: "Root" }, "Root"],
    [{ kind: "user" as const, id: "u-root", name: "" }, "Someone else"],
  ])("says who stopped the run: %j", async (canceledBy, who) => {
    const stopped = run({
      status: "failed",
      state: "canceled",
      failure_code: "canceled",
      canceled_by: canceledBy,
    })
    fakeApi({ "GET /runs/r1": { request: stopped } })
    await renderSignedIn(turn(stopped))
    expect(await screen.findByText(`${who} stopped this run.`)).toBeVisible()
  })

  it("names no one when the server does not say who stopped the run", async () => {
    const stopped = run({
      status: "failed",
      state: "canceled",
      failure_code: "canceled",
      canceled_by: null,
    })
    fakeApi({ "GET /runs/r1": { request: stopped } })
    await renderSignedIn(turn(stopped))
    expect(await screen.findByText("This run was stopped.")).toBeVisible()
  })

  it("links an admin to the spend limit that stopped a run", async () => {
    const limited = run({
      status: "failed",
      state: "failed",
      failure_code: "daily_spend_limit",
      daily_spend_limit_usd: 10,
    })
    fakeApi({ "GET /runs/r1": { request: limited } })
    await renderSignedIn(turn(limited), {
      principal: { ...editor, role: "admin" },
    })
    expect(
      await screen.findByText(/daily agent spend limit \(\$10\.00\)/)
    ).toBeVisible()
    expect(screen.getByRole("link", { name: "Open settings" })).toHaveAttribute(
      "href",
      "/settings#agents-and-models"
    )
  })

  it.each([
    [
      "an environment provider",
      "claude-sonnet-5-5",
      "admin",
      /Replace the key in the server's OBSERVEBASE_LLM_\* environment, then try again\./,
      null,
    ],
    [
      "an added provider",
      "prov-k3m2x7qa/gpt-5",
      "admin",
      /Replace the key in Settings > Agents and models, then try again\./,
      "/settings#agents-and-models",
    ],
    [
      "an added provider seen by a user who is not an admin",
      "prov-k3m2x7qa/gpt-5",
      "editor",
      /Ask an admin to replace the key in Settings > Agents and models, then try again\./,
      null,
    ],
    [
      "a run with no recorded model",
      null,
      "admin",
      /Replace the key in Settings > Agents and models, or the server's OBSERVEBASE_LLM_\* environment, then try again\./,
      "/settings#agents-and-models",
    ],
    [
      "a run with no recorded model seen by a user who is not an admin",
      null,
      "editor",
      /Ask an admin to replace the key in Settings > Agents and models, or the server's OBSERVEBASE_LLM_\* environment, then try again\./,
      null,
    ],
  ] as const)(
    "names the refused key of %s and offers no Resume",
    async (_name, model, role, next, settings) => {
      const refused = run({
        kind: "investigate",
        investigation: true,
        status: "failed",
        state: "failed",
        model,
        failure_code: "provider_auth",
        error:
          "the model provider refused the server's API key; it may have expired or been revoked",
        allowed_actions: ["retry"],
        steps: [step({ status: "error" }), step({ status: "error" })],
      })
      fakeApi({ "GET /runs/r1": { request: refused } })
      await renderSignedIn(turn(refused), {
        principal: { ...editor, role },
      })
      expect(
        await screen.findByText(
          /The model provider refused the server's API key; it may have expired or been revoked\./
        )
      ).toBeVisible()
      expect(screen.getByText(next)).toBeVisible()
      expect(screen.queryByText(/The model returned an error/)).toBeNull()
      expect(screen.queryByRole("button", { name: "Resume" })).toBeNull()
      expect(screen.queryByRole("button", { name: "Details" })).toBeNull()
      expect(screen.getByRole("button", { name: "Try again" })).toBeVisible()
      const link = screen.queryByRole("link", { name: "Open settings" })
      if (settings === null) {
        expect(link).toBeNull()
      } else {
        expect(link).toHaveAttribute("href", settings)
      }
    }
  )

  it("renders a chat-only answer from the run, not from an observation", async () => {
    const answered = run({
      kind: "build",
      result_kind: "answer",
      finding: finding(),
      steps: [step()],
    })
    const api = fakeApi({ "GET /runs/r1": { request: answered } })
    await renderSignedIn(turn(answered))
    expect(
      await screen.findByText("Errors rose after the 14:02 deploy.")
    ).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Create observation" })
    ).toBeVisible()
    expect(api.requests.map((request) => request.path)).not.toContain(
      "/observations/"
    )
    expect(
      api.requests.every((request) => !request.path.startsWith("/observations"))
    ).toBe(true)
  })

  it("shows what already exists under the answer of a request for a new dashboard", async () => {
    const answered = run({
      kind: "build",
      result_kind: "answer",
      finding: finding({
        existing: [
          fixture(componentSchemas.FindingExisting, {
            kind: "dashboard",
            id: "d1",
            title: "Node Exporter Full",
            grade: "same",
          }),
        ],
      }),
      steps: [step()],
    })
    fakeApi({ "GET /runs/r1": { request: answered } })
    await renderSignedIn(turn(answered))
    expect(
      await screen.findByRole("link", { name: "Node Exporter Full" })
    ).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Build a new one anyway" })
    ).toBeVisible()
  })

  it("says a finished ask found nothing it can show", async () => {
    const none = run({
      kind: "investigate",
      result_kind: "none",
      investigation: true,
      steps: [step()],
    })
    fakeApi({ "GET /runs/r1": { request: none } })
    await renderSignedIn(turn(none))
    expect(
      await screen.findByText("The run finished without an answer.")
    ).toBeVisible()
  })

  it("follows a running investigation step by step", async () => {
    const investigating = run({
      kind: "investigate",
      investigation: true,
      status: "running",
      state: "running",
      finished_at: null,
      can_cancel: true,
      allowed_actions: ["cancel", "conclude"],
      live_text: "First line\n\nChecking the <script>deploy</script> log\n",
      steps: [
        step(),
        step({ phase: "ledger", tool: "ledger", message: "H1 opened" }),
      ],
      usage: fixture(componentSchemas.AgentUsage, {
        stage: "test",
        hypotheses: [],
        cost_usd: 0.42,
      }),
    })
    fakeApi({ "GET /runs/r1": { request: investigating } })
    await renderSignedIn(turn(investigating))
    expect(
      await screen.findByText("Checking the <script>deploy</script> log")
    ).toBeVisible()
    expect(document.querySelector("section script")).toBeNull()
    expect(screen.getByRole("button", { name: /Conclude/ })).toBeVisible()
    expect(screen.getByText("Last steps")).toBeVisible()
  })

  it("shows the call that a run asked to have approved", async () => {
    const asked = run({
      kind: "investigate",
      investigation: true,
      result_kind: "observation",
      finding: finding({ observation_id: "o1" }),
      steps: [step({ tool: "propose_action", message: "Asked for approval" })],
    })
    fakeApi({
      "GET /runs/r1": { request: asked },
      "GET /action-requests": {
        action_requests: [
          fixture(componentSchemas.ActionRequest, {
            id: "0a1b2c3d-0000-4000-8000-0000000000a1",
            state: "waiting",
            tool: "restart_pod",
            source: {
              uid: "ops",
              name: "Cluster tools",
              host: "ops.example.com",
            },
            arguments: "{}",
            requested_by: { kind: "user", id: editor.id, name: editor.name },
            allowed_actions: ["approve", "reject"],
          }),
        ],
        next_cursor: null,
      },
    })
    await renderSignedIn(turn(asked))
    expect(
      await screen.findByRole("region", { name: "restart_pod" })
    ).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Approve and run" })
    ).toBeEnabled()
  })

  it("opens the steps of a finished investigation and copies its id", async () => {
    const done = run({
      kind: "investigate",
      investigation: true,
      result_kind: "observation",
      finding: finding({ observation_id: "o1" }),
      steps: [step()],
    })
    fakeApi({
      "GET /runs/r1": { request: done },
      "GET /observations/o1": fixture(componentSchemas.ObservationEnvelope, {
        observation: { id: "o1", pinned: false, can_pin: true },
      }),
    })
    const { user } = await renderSignedIn(turn(done))
    const steps = await screen.findByRole("button", { name: "Steps" })
    await user.click(steps)
    expect(steps).toHaveAttribute("aria-expanded", "true")

    const writeText = vi.fn(() => Promise.resolve())
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    })
    await user.click(screen.getByRole("button", { name: "Run actions" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Copy request ID" })
    )
    expect(writeText).toHaveBeenCalledWith("r1")
    expect(await screen.findByText("Request ID copied.")).toBeInTheDocument()
  })

  it("edits the request of a finished ask", async () => {
    const done = run({
      kind: "build",
      result_kind: "answer",
      finding: finding(),
      steps: [step()],
    })
    fakeApi({ "GET /runs/r1": { request: done } })
    const { user } = await renderSignedIn(
      turn(done, {
        edit: {
          chatId: "c1",
          subject: null,
          disabled: false,
          onSent: () => undefined,
        },
      })
    )
    await user.click(await screen.findByRole("button", { name: "Run actions" }))
    await user.click(
      await screen.findByRole("menuitem", { name: "Edit the request" })
    )
    expect(screen.getByRole("textbox")).toHaveValue(
      "Build a checkout dashboard"
    )
  })

  it("says progress stopped when the run can no longer be read", async () => {
    const running = run({
      status: "running",
      state: "running",
      finished_at: null,
    })
    fakeApi({ "GET /runs/r1": problem(403, "forbidden", "not allowed") })
    await renderSignedIn(turn(running))
    expect(
      await screen.findByText(/Progress stopped updating\. Not allowed\./)
    ).toBeVisible()
  })

  it("shows a queued build's place in line", async () => {
    const queued = run({
      status: "queued",
      state: "queued",
      started_at: null,
      finished_at: null,
      queue_position: 2,
    })
    fakeApi({ "GET /runs/r1": { request: queued } })
    await renderSignedIn(turn(queued))
    expect(await screen.findByText("Queued, position 2")).toBeInTheDocument()
  })

  it("names the outside agent a queued run waits for", async () => {
    const waiting = run({
      status: "queued",
      state: "queued",
      started_at: null,
      finished_at: null,
      waits_until: "2026-11-22T10:00:00Z",
      assigned_to: { kind: "a2a", id: "a1", name: "Pager bot" },
    })
    fakeApi({ "GET /runs/r1": { request: waiting } })
    await renderSignedIn(turn(waiting))
    expect(
      (await screen.findAllByText("Waiting for Pager bot")).length
    ).toBeGreaterThan(0)
  })

  it("marks a request sent from the dashboard and one that continues another", async () => {
    const continued = run({
      intent: "apply",
      base_version: 3,
      comment_id: "m1",
      dashboard_id: "d1",
      continues_id: "r0",
      continue_note: "More panels please",
      result_kind: "proposal",
      proposal_id: "p1",
      status: "succeeded",
    })
    fakeApi({
      "GET /runs/r1": { request: continued },
      "GET /proposals/p1": problem(404, "not_found"),
    })
    await renderSignedIn(turn(continued))
    expect(screen.getByText("Sent from the dashboard")).toBeVisible()
    expect(screen.getByText("Continues an earlier run")).toBeVisible()
    expect(screen.getByText("More panels please")).toBeVisible()
  })
})

describe("RequestTurn context", () => {
  it("lists the references the question carried, by the names the server read", async () => {
    const asked = run({
      context: [
        {
          kind: "dashboard",
          id: "d1",
          parent_id: null,
          name: "Checkout",
          from: null,
          to: null,
        },
        {
          kind: "service",
          id: "cart",
          parent_id: "tempo",
          name: "cart",
          from: null,
          to: null,
        },
        {
          kind: "time_range",
          id: null,
          parent_id: null,
          name: "",
          from: "now-6h",
          to: "now",
        },
      ],
    })
    fakeApi({ "GET /runs/r1": { request: asked } })
    await renderSignedIn(turn(asked))
    const list = screen.getByRole("list", {
      name: "Context the question carries",
    })
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(["Checkout", "cart", "now-6h to now"])
    expect(within(list).getByText("Checkout").closest("li")).toHaveAttribute(
      "title",
      "Dashboard: Checkout"
    )
  })

  it("shows nothing for a run with no references", async () => {
    const plain = run()
    fakeApi({ "GET /runs/r1": { request: plain } })
    await renderSignedIn(turn(plain))
    expect(
      screen.queryByRole("list", { name: "Context the question carries" })
    ).toBeNull()
  })
})

describe("workingText", () => {
  it.each([
    [{ dashboard_id: null, build: null }, "Checkout", "Revising Checkout"],
    [{ dashboard_id: "d1", build: null }, undefined, "Revising the dashboard"],
    [{ dashboard_id: null, build: null }, undefined, "Working on your request"],
    [
      {
        dashboard_id: null,
        build: { saves: 0, panels: 0, planned_panels: null, title: null },
      },
      undefined,
      "Building the dashboard",
    ],
  ])("words %j on %s", (request, title, text) => {
    expect(workingText(request as never, title)).toBe(text)
  })
})
