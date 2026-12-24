import { QueryClient } from "@tanstack/react-query"
import { expect, it } from "vitest"

import { envelopeFixture } from "@/test/fake-server"
import { fakeApi } from "@/test/signed-in"

import { latestDashboardQuery } from "../queries"
import { useDeletedDashboards } from "./deleted-store"

it("forgets that a dashboard was deleted once it loads again", async () => {
  fakeApi({
    "GET /dashboards/dash1": envelopeFixture(
      {
        specVersion: "0",
        title: "Checkout",
        time: { from: "now-1h", to: "now" },
        panels: [],
      },
      { id: "dash1" }
    ),
  })
  useDeletedDashboards.setState({
    deletedBy: { dash1: "Bo", dash2: "Cy" },
    heldDrafts: {},
  })
  const queryClient = new QueryClient()
  await queryClient.query(latestDashboardQuery(queryClient, "dash1"))
  expect(useDeletedDashboards.getState().deletedBy).toEqual({ dash2: "Cy" })
})
