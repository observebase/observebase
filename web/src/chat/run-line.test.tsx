import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn, respond } from "@/test/signed-in"

import { LiveRun } from "./run-line"

function run(patch: Partially<ObservebaseRequest>): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "investigate",
    state: "running",
    status: "running",
    conclude_requested_at: null,
    can_cancel: true,
    ...patch,
  })
}

function show(request: ObservebaseRequest, stoppable = true) {
  fakeApi({ "GET /runs/r1": respond(200, { request }) })
  return renderSignedIn(<LiveRun request={request} stoppable={stoppable} />)
}

const buttons = () =>
  screen.queryAllByRole("button").map((button) => button.textContent)

describe("LiveRun", () => {
  it("offers Conclude beside Stop when the server allows it", async () => {
    await show(run({ allowed_actions: ["conclude"] }))
    expect(buttons()).toEqual(["Conclude now", "Stop"])
  })

  it("keeps Conclude when the composer holds the Stop button", async () => {
    await show(run({ allowed_actions: ["conclude"] }), false)
    expect(buttons()).toEqual(["Conclude now"])
  })

  it("offers only Stop when the run can't conclude", async () => {
    await show(run({ allowed_actions: [] }))
    expect(buttons()).toEqual(["Stop"])
  })
})
