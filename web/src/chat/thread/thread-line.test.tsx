import type { ComponentProps } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn } from "@/test/signed-in"
import { request } from "@/test/thread-fixtures"

import { ThreadLine } from "./thread-line"

afterEach(() => vi.restoreAllMocks())

function line(props: Partial<ComponentProps<typeof ThreadLine>> = {}) {
  return (
    <>
      <ThreadLine
        threadId="m1"
        title="Slow checkout"
        label="Open thread: Slow checkout"
        state="working"
        words={null}
        open={false}
        trigger={<button type="button" />}
        runId="r1"
        {...props}
      />
      <button type="button">After</button>
    </>
  )
}

const running = request({
  state: "running",
  status: "running",
  started_at: new Date(Date.now() - 240_000).toISOString(),
  finished_at: null,
  can_cancel: true,
  usage: fixture(componentSchemas.AgentUsage, { cost_usd: 0.31 }),
})

describe("ThreadLine", () => {
  it("shows the step, time, cost and Stop of a working thread on focus", async () => {
    const api = fakeApi({
      "GET /runs/r1": { request: running },
      "POST /runs/r1/cancel": { request: { ...running, state: "canceling" } },
    })
    const { user } = await renderSignedIn(line())
    const trigger = screen.getByRole("button", {
      name: "Open thread: Slow checkout",
    })
    expect(trigger).toHaveAccessibleDescription("Working")
    await user.tab()
    expect(trigger).toHaveFocus()
    const about = await screen.findByRole("group", {
      name: "About Slow checkout",
    })
    expect(
      await within(about).findByText("Queried checkout 5xx rate by route")
    ).toBeVisible()
    expect(within(about).getByText(/^4 min.* · \$0\.31 so far$/)).toBeVisible()
    await user.tab()
    expect(within(about).getByRole("button", { name: "Stop" })).toHaveFocus()
    await user.keyboard("{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    )
  })

  it("closes the details when focus moves on", async () => {
    fakeApi({ "GET /runs/r1": { request: running } })
    const { user } = await renderSignedIn(line())
    await user.tab()
    await screen.findByRole("button", { name: "Stop" })
    await user.tab()
    await user.tab()
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus()
    await waitFor(() => expect(screen.queryByRole("group")).toBeNull())
  })

  it("tells how a finished run went when pointed at", async () => {
    fakeApi({ "GET /runs/r1": { request: request() } })
    const { user } = await renderSignedIn(
      line({ state: "done", note: "3 replies" })
    )
    await user.hover(screen.getByRole("button", { name: /^Open thread/ }))
    expect(
      await screen.findByText("Investigated for 2 min 10 s · 1 step")
    ).toBeVisible()
    expect(screen.getByText("3 replies")).toBeVisible()
    expect(screen.queryByRole("button", { name: "Stop" })).toBeNull()
  })

  it("marks the open thread, and offers nothing to press without a trigger", async () => {
    fakeApi({ "GET /runs/r1": { request: request() } })
    const { rerender } = await renderSignedIn(line({ open: true }))
    expect(
      screen.getByRole("button", { name: /^Open thread/ })
    ).toHaveAttribute("aria-current", "true")
    rerender(line({ trigger: null, words: "Failed", state: "failed" }))
    expect(screen.queryByRole("button", { name: /^Open thread/ })).toBeNull()
    expect(screen.getByText("Failed")).toBeVisible()
  })
})
