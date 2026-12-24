import { QueryClient } from "@tanstack/react-query"
import { describe, expect, it, vi } from "vitest"

import { auditDatasourceUid } from "@/audit/audit-source"
import type { HeldRole } from "@/lib/roles"

import { logsSourceCrumbs, prefetchLogsSource } from "./source-route-data"

describe("logsSourceCrumbs", () => {
  it("places the audit datasource under Audit and any other under Logs", () => {
    expect(
      logsSourceCrumbs({ datasourceUid: auditDatasourceUid }).map(
        (crumb) => crumb.label
      )
    ).toEqual(["Audit", "Log", "Explorer"])
    expect(logsSourceCrumbs({ datasourceUid: "loki" })).toEqual([
      { label: "Logs", to: "/logs" },
    ])
  })
})

describe("prefetchLogsSource", () => {
  function prefetches(role: HeldRole, uid: string) {
    const queryClient = new QueryClient()
    const query = vi
      .spyOn(queryClient, "query")
      .mockRejectedValue(new Error("offline"))
    prefetchLogsSource(queryClient, role, uid)
    return query.mock.calls.length
  }

  it("prefetches nothing for someone who may not read the audit log", () => {
    expect(prefetches("editor", auditDatasourceUid)).toBe(0)
  })

  it("prefetches the datasources and the agent for everyone else", () => {
    expect(prefetches("admin", auditDatasourceUid)).toBe(2)
    expect(prefetches("viewer", "loki")).toBe(2)
  })
})
