import { screen, waitFor } from "@testing-library/react"
import { expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { RunWaitSelect } from "./run-wait-select"

it("changes how long runs wait for an outside agent", async () => {
  const listed = fixture(componentSchemas.AgentsOverview, {
    agents: [
      { id: "a1", kind: "mcp", grant_id: "g1", run_wait_hours: 24 },
      { id: "a2", kind: "mcp", grant_id: "g2", run_wait_hours: 4 },
    ],
    total_count: 2,
  })
  const { sent } = fakeApi({
    "GET /agents": listed,
    "PATCH /agents/a1": new Response(null, { status: 204 }),
  })
  const { user } = await renderSignedIn(
    <RunWaitSelect
      kind="mcp"
      name="Claude Code"
      matches={(row) => row.grant_id === "g1"}
    />
  )
  const select = await screen.findByRole("combobox", {
    name: "How long runs wait for Claude Code",
  })
  expect(select).toHaveTextContent("Waits a day")
  await user.click(select)
  await user.click(await screen.findByRole("option", { name: "Waits 3 days" }))
  await waitFor(() => {
    expect(sent("PATCH", "/agents/a1")[0]?.body).toEqual({
      run_wait_hours: 72,
    })
  })
})
