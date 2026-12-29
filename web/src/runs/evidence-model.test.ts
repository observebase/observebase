import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { dataPanel } from "@/test/panel-frames"

import { datasourceNames, evidenceItems } from "./claims-model"
import { firstQueryText, shownSidebarWidth } from "./evidence-model"
import { sameWindow } from "./step-model"

describe("evidence", () => {
  it("labels each item and gives it its own window or the answer's", () => {
    const items = evidenceItems(
      fixture(componentSchemas.Finding, {
        from: "2026-12-01T10:00:00Z",
        to: "2026-12-01T11:00:00Z",
        evidence: [{ id: "evidence-3", title: "Errors" }, { title: "" }],
        evidence_windows: [
          { panel_id: "evidence-3", from: "a", to: "b", own: true },
        ],
      })
    )
    expect(items).toEqual([
      {
        id: "evidence-3",
        label: "E3",
        title: "Errors",
        from: "a",
        to: "b",
        own: true,
      },
      {
        id: "evidence-2",
        label: "E2",
        title: "Evidence 2",
        from: "2026-12-01T10:00:00Z",
        to: "2026-12-01T11:00:00Z",
        own: false,
      },
    ])
  })

  it("names datasources from what was and was not checked", () => {
    const names = datasourceNames(
      {
        checked_datasources: [
          { uid: "a", name: "Prom" },
          { uid: "b", name: null },
        ],
        not_checked: [
          {
            name: "c",
            datasource: "c",
            datasource_name: "Loki",
            reason: "no_access",
            note: null,
          },
        ],
      },
      new Map([["b", "Fallback"]])
    )
    expect([...names]).toEqual([
      ["b", "Fallback"],
      ["a", "Prom"],
      ["c", "Loki"],
    ])
  })

  it("copies the first shown query of a panel", () => {
    const panel = dataPanel("timeseries", {
      queries: [{ query: "hidden", hide: true }, { query: " rate(x[5m]) " }],
    })
    expect(firstQueryText(panel)).toBe(" rate(x[5m]) ")
    expect(
      firstQueryText(dataPanel("timeseries", { queries: [{ query: "  " }] }))
    ).toBeNull()
  })

  it("counts a folded sidebar as narrow", () => {
    const open = { width: 240, collapsed: false, folded: false }
    expect(shownSidebarWidth(open)).toBe(240)
    expect(shownSidebarWidth({ ...open, collapsed: true })).toBeLessThan(240)
    expect(shownSidebarWidth({ ...open, folded: true })).toBeLessThan(240)
  })

  it("re-runs over the same relative or fixed window", () => {
    const hour = { from: "2026-12-01T10:00:00Z", to: "2026-12-01T11:00:00Z" }
    expect(
      sameWindow({ ...hour, scope: { from: "now-1h", to: "now" } })
    ).toEqual({ label: "", from: "now-1h", to: "now" })
    expect(sameWindow(hour)).toEqual({
      label: "",
      from: String(Date.parse(hour.from)),
      to: String(Date.parse(hour.to)),
    })
    expect(sameWindow({ from: null, to: null })).toBeNull()
  })
})
