import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { editor, fakeApi, renderSignedIn, respond } from "@/test/signed-in"

import { TurnFailure } from "./turn-failure"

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

function turn(request: ObservebaseRequest) {
  return (
    <>
      <Toaster />
      <TurnFailure request={request} onRetried={() => undefined} />
    </>
  )
}

describe("TurnFailure", () => {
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
    fakeApi({
      "POST /runs/r1/retry": respond(202, { request: run({ id: "r2" }) }),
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

    await user.click(screen.getByRole("button", { name: "Try again" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/r2"))
  })

  it("links a failed run to the run that continued it", async () => {
    const failed = run({
      status: "failed",
      state: "failed",
      failure_code: "budget_exhausted",
      continued_by: "r7",
      retried_by: "r8",
    })
    fakeApi({})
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
    fakeApi({})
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
    fakeApi({})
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
    fakeApi({})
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
      fakeApi({})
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
})
