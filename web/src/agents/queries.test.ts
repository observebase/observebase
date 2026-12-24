import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import { serve } from "@/test/web-app"

import { connectedQuery, runTakingAccountsQuery } from "./queries"

const pages = 12

const stats = {
  runs: 0,
  failed: 0,
  cost_usd: 0,
  unpriced_runs: 0,
  median_queue_wait_seconds: 0,
}

function pageIndex(cursor: string | null) {
  return cursor === null ? 0 : Number(cursor)
}

function nextCursor(index: number) {
  return index + 1 < pages ? String(index + 1) : null
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("agent reads that take every page", () => {
  it("follows more than ten pages of connected agents", async () => {
    serve({
      "GET /agents/connected": (request: { search: URLSearchParams }) => {
        const index = pageIndex(request.search.get("cursor"))
        return fixture(componentSchemas.AgentConnectedList, {
          connected: [
            {
              grant_id: `grant-${index}`,
              client_name: "Claude Code",
              mode: "direct",
              presence: "listening",
              writes_7d: 0,
              last_7_days: stats,
            },
          ],
          next_cursor: nextCursor(index),
          total_count: pages,
        })
      },
    })
    const rows = await testQueryClient().query(connectedQuery())
    expect(rows).toHaveLength(pages)
  })

  it("follows more than ten pages of run-taking service accounts", async () => {
    serve({
      "GET /agents/service-accounts": (request: {
        search: URLSearchParams
      }) => {
        const index = pageIndex(request.search.get("cursor"))
        return fixture(componentSchemas.AgentServiceAccountList, {
          service_accounts: [
            {
              id: `0a1b2c3d-0000-4000-8000-${String(index).padStart(12, "0")}`,
              name: `bot-${index}`,
              presence: "offline",
              last_seen_at: null,
              last_7_days: stats,
            },
          ],
          next_cursor: nextCursor(index),
          total_count: pages,
        })
      },
    })
    const rows = await testQueryClient().query(runTakingAccountsQuery())
    expect(rows).toHaveLength(pages)
  })
})
