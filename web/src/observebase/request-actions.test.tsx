import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { Toaster } from "@/components/ui/sonner"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  failing,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import type { ObservebaseRequest } from "./queries"
import {
  CancelRequestButton,
  ConcludeButton,
  ConcludeStoppedButton,
  ContinueBuildButton,
  ContinueButton,
  RerunControl,
  ResumeButton,
  RunStopButton,
  StepRerunButton,
  StopRequestButton,
} from "./request-actions"

function run(patch: Partially<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "investigate",
    state: "running",
    status: "running",
    conclude_requested_at: null,
    ...patch,
  })
}

const answer = (patch: Partially<ObservebaseRequest> = {}, status = 200) =>
  respond(status, { request: run({ id: "r2", ...patch }) })

function show(ui: React.ReactNode) {
  return renderSignedIn(
    <>
      <Toaster />
      {ui}
    </>
  )
}

describe("run controls", () => {
  it("renders nothing the server does not allow", async () => {
    fakeApi({})
    const none = run({ allowed_actions: [], can_cancel: false })
    const onDone = vi.fn()
    await show(
      <>
        <ConcludeButton request={none} />
        <ConcludeStoppedButton request={none} onConcluded={onDone} />
        <ContinueButton request={none} onContinued={onDone} />
        <ResumeButton request={none} onResumed={onDone} />
        <RerunControl request={none} admin onRerun={onDone} />
        <StepRerunButton
          request={none}
          label="Ask again"
          window={{ label: "Last hour", from: "a", to: "b" }}
          onRerun={onDone}
        />
        <CancelRequestButton request={none} />
        <RunStopButton request={none} />
        <ContinueBuildButton request={none} onContinued={onDone} />
        <ContinueBuildButton
          request={run({ kind: "build", allowed_actions: ["conclude"] })}
          onContinued={onDone}
        />
        <ContinueButton
          request={run({ kind: "build", allowed_actions: ["continue"] })}
          onContinued={onDone}
        />
      </>
    )
    expect(screen.queryByRole("button")).not.toBeInTheDocument()
  })

  it("asks a running investigation to conclude and then shows it concluding", async () => {
    const api = fakeApi({
      "POST /runs/r1/conclude": answer({ conclude_requested_at: "now" }),
    })
    const { user } = await show(
      <ConcludeButton request={run({ allowed_actions: ["conclude"] })} />
    )
    await user.click(screen.getByRole("button", { name: "Conclude now" }))
    expect(
      await screen.findByRole("button", { name: "Concluding" })
    ).toBeDisabled()
    expect(api.sent("POST", "/runs/r1/conclude")).toHaveLength(1)
  })

  it("shows a concluding run that was already asked", async () => {
    fakeApi({})
    await show(<ConcludeButton request={run({ conclude_requested_at: "x" })} />)
    expect(screen.getByRole("button", { name: "Concluding" })).toBeDisabled()
  })

  it.each([
    [
      "Conclude with what it has",
      "POST /runs/r1/conclude",
      201,
      (onDone: () => void) => (
        <ConcludeStoppedButton
          request={run({ allowed_actions: ["conclude"] })}
          onConcluded={onDone}
        />
      ),
    ],
    [
      "Continue",
      "POST /runs/r1/continue",
      201,
      (onDone: () => void) => (
        <ContinueButton
          request={run({ allowed_actions: ["continue"] })}
          onContinued={onDone}
        />
      ),
    ],
    [
      "Resume",
      "POST /runs/r1/resume",
      201,
      (onDone: () => void) => (
        <ResumeButton
          request={run({ allowed_actions: ["resume"] })}
          onResumed={onDone}
        />
      ),
    ],
    [
      "Ask again",
      "POST /runs/r1/rerun",
      202,
      (onDone: () => void) => (
        <StepRerunButton
          request={run({ allowed_actions: ["rerun"], scope: null })}
          label="Ask again"
          window={{
            label: "Last hour",
            from: "2026-01-01T00:00:00Z",
            to: "2026-01-01T01:00:00Z",
          }}
          quiet
          onRerun={onDone}
        />
      ),
    ],
  ])(
    "hands the next run to the caller after %s",
    async (name, route, status, ui) => {
      const api = fakeApi({ [route]: answer({}, status) })
      const onDone = vi.fn()
      const { user } = await show(ui(onDone))
      await user.click(screen.getByRole("button", { name }))
      await waitFor(() => expect(onDone).toHaveBeenCalled())
      expect(onDone.mock.calls[0]?.[0]).toMatchObject({ id: "r2" })
      const [method = "", path = ""] = route.split(" ")
      expect(api.sent(method, path)).toHaveLength(1)
    }
  )

  it("continues an investigation without naming a number of calls", async () => {
    const api = fakeApi({ "POST /runs/r1/continue": answer({}, 201) })
    const { user } = await show(
      <ContinueButton
        request={run({ allowed_actions: ["continue"] })}
        onContinued={vi.fn()}
      />
    )
    await user.click(screen.getByRole("button"))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/continue")).toMatchObject([
        { body: undefined },
      ])
    )
  })

  it.each([
    [
      "Conclude now",
      "POST /runs/r1/conclude",
      problem(409, "not_concludable"),
      "The investigation is no longer running.",
      <ConcludeButton
        key="c"
        request={run({ allowed_actions: ["conclude"] })}
      />,
    ],
    [
      "Conclude with what it has",
      "POST /runs/r1/conclude",
      failing,
      "The investigation could not conclude.",
      <ConcludeStoppedButton
        key="s"
        request={run({ allowed_actions: ["conclude"] })}
        onConcluded={vi.fn()}
      />,
    ],
    [
      "Continue",
      "POST /runs/r1/continue",
      problem(403, "forbidden_role"),
      "Only an Admin can continue a replay.",
      <ContinueButton
        key="m"
        request={run({ allowed_actions: ["continue"] })}
        onContinued={vi.fn()}
      />,
    ],
    [
      "Resume",
      "POST /runs/r1/resume",
      problem(409, "not_continuable"),
      "This investigation can no longer be continued.",
      <ResumeButton
        key="r"
        request={run({ allowed_actions: ["resume"] })}
        onResumed={vi.fn()}
      />,
    ],
    [
      "Ask again",
      "POST /runs/r1/rerun",
      failing,
      "The question could not be asked again.",
      <StepRerunButton
        key="a"
        request={run({ allowed_actions: ["rerun"] })}
        label="Ask again"
        window={{ label: "Last hour", from: "a", to: "b" }}
        onRerun={vi.fn()}
      />,
    ],
    [
      "Cancel run",
      "POST /runs/r1/cancel",
      problem(403, "forbidden"),
      "Only the user who asked or a Superuser can do this.",
      <CancelRequestButton key="x" request={run({ can_cancel: true })} />,
    ],
  ])("toasts why %s was refused", async (name, route, refusal, text, ui) => {
    fakeApi({ [route]: refusal })
    const { user } = await show(ui)
    await user.click(screen.getByRole("button", { name }))
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("says nothing when the run to cancel already finished", async () => {
    const api = fakeApi({
      "POST /runs/r1/cancel": problem(409, "request_finished"),
    })
    const { user } = await show(
      <CancelRequestButton request={run({ can_cancel: true })} />
    )
    await user.click(screen.getByRole("button", { name: "Cancel run" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    )
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Cancel run" })).toBeEnabled()
    )
    expect(screen.queryByText("The run already finished.")).toBeNull()
  })

  it("cancels and stops a run while it can be canceled", async () => {
    const api = fakeApi({
      "POST /runs/r1/cancel": answer({ id: "r1", state: "canceling" }),
    })
    const { user } = await show(
      <>
        <CancelRequestButton request={run({ can_cancel: true })} />
        <RunStopButton request={run({ can_cancel: true })} />
      </>
    )
    await user.click(screen.getByRole("button", { name: "Cancel run" }))
    await user.click(screen.getByRole("button", { name: "Stop" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(2)
    )
  })

  it("shows a canceling run as already stopping", async () => {
    fakeApi({})
    await show(
      <>
        <CancelRequestButton
          request={run({ can_cancel: true, state: "canceling" })}
        />
        <RunStopButton
          request={run({ can_cancel: true, state: "canceling" })}
        />
      </>
    )
    expect(screen.getByRole("button", { name: "Canceling" })).toBeDisabled()
    expect(screen.getByRole("button", { name: "Stopping" })).toBeDisabled()
  })

  it.each(["icon", "text"] as const)(
    "stops a run it reads by id, as an %s button",
    async (variant) => {
      let stopped = false
      const api = fakeApi({
        "GET /runs/r1": () => answer({ id: "r1", can_cancel: !stopped }),
        "POST /runs/r1/cancel": () => {
          stopped = true
          return answer({ id: "r1", can_cancel: false })
        },
      })
      const { user } = await show(
        <StopRequestButton requestId="r1" variant={variant} />
      )
      await user.click(
        await screen.findByRole("button", {
          name: variant === "icon" ? "Stop the run" : "Stop",
        })
      )
      await waitFor(() =>
        expect(screen.queryByRole("button")).not.toBeInTheDocument()
      )
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    }
  )

  it("opens an Admin's own copy after re-running someone else's question", async () => {
    const theirs = { kind: "user" as const, id: "ada", name: "Ada", email: "" }
    const admins = { ...theirs, id: "root", name: "Root" }
    fakeApi({ "POST /runs/r1/rerun": answer({ requested_by: admins }, 202) })
    const onRerun = vi.fn()
    const { user, router } = await show(
      <StepRerunButton
        request={run({ allowed_actions: ["rerun"], requested_by: theirs })}
        label="Re-run"
        window={{ label: "Last hour", from: "a", to: "b" }}
        onRerun={onRerun}
      />
    )
    await user.click(screen.getByRole("button", { name: "Re-run" }))
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/r2"))
    expect(onRerun).not.toHaveBeenCalled()
  })

  it("re-runs a question over a chosen window", async () => {
    const api = fakeApi({ "POST /runs/r1/rerun": answer({}, 202) })
    const onRerun = vi.fn()
    const { user } = await show(
      <RerunControl
        request={run({ allowed_actions: ["rerun"], as_of: null })}
        admin={false}
        onRerun={onRerun}
      />
    )
    await user.click(screen.getByRole("button", { name: "Re-run" }))
    await user.click(screen.getByRole("button", { name: "Last 6h" }))
    await user.click(screen.getByRole("button", { name: "Re-run" }))
    await waitFor(() => expect(onRerun).toHaveBeenCalled())
    expect(api.sent("POST", "/runs/r1/rerun")[0]?.body).toMatchObject({
      from: "now-6h",
      to: "now",
    })
    expect(screen.getByRole("button", { name: "Re-run" })).toHaveAttribute(
      "aria-expanded",
      "false"
    )
  })

  it("closes the re-run form on Cancel", async () => {
    fakeApi({})
    const { user } = await show(
      <RerunControl
        request={run({ allowed_actions: ["rerun"] })}
        admin={false}
        onRerun={vi.fn()}
      />
    )
    await user.click(screen.getByRole("button", { name: "Re-run" }))
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.getByRole("button", { name: "Re-run" })).toHaveAttribute(
      "aria-expanded",
      "false"
    )
  })

  it("continues a stopped build with a note for the agent", async () => {
    const api = fakeApi({ "POST /runs/r1/continue": answer({}, 201) })
    const onContinued = vi.fn()
    const { user } = await show(
      <ContinueBuildButton
        request={run({ kind: "build", allowed_actions: ["continue"] })}
        onContinued={onContinued}
      />
    )
    await user.click(screen.getByRole("button", { name: "Continue" }))
    await user.type(
      screen.getByLabelText("Note for the agent (optional)"),
      "  add latency  "
    )
    await user.click(screen.getByRole("button", { name: "Continue build" }))
    await waitFor(() => expect(onContinued).toHaveBeenCalled())
    expect(api.sent("POST", "/runs/r1/continue")[0]?.body).toEqual({
      note: "add latency",
    })
    expect(
      screen.queryByLabelText("Note for the agent (optional)")
    ).not.toBeInTheDocument()
  })

  it("refuses an over-long note and explains a refused continue", async () => {
    fakeApi({ "POST /runs/r1/continue": problem(409, "not_continuable") })
    const { user } = await show(
      <ContinueBuildButton
        request={run({ kind: "build", allowed_actions: ["continue"] })}
        onContinued={vi.fn()}
      />
    )
    await user.click(screen.getByRole("button", { name: "Continue" }))
    const note = screen.getByLabelText("Note for the agent (optional)")
    await user.click(note)
    await user.paste("x".repeat(4001))
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Use at most 4000 characters."
    )
    expect(
      screen.getByRole("button", { name: "Continue build" })
    ).toBeDisabled()

    await user.clear(note)
    await user.click(screen.getByRole("button", { name: "Continue build" }))
    expect(
      await screen.findByText("This build can no longer be continued.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(
      screen.queryByLabelText("Note for the agent (optional)")
    ).not.toBeInTheDocument()
  })
})
