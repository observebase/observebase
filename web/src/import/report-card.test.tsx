import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { ReportCard } from "./report-card"

function reportOf(count: number) {
  return fixture(componentSchemas.ImportReport, {
    counts: {
      total: count,
      imported: count,
      partial: 0,
      placeholder: 0,
      unverified: 0,
    },
    panels: Array.from({ length: count }, (_, index) => ({
      panel_id: `p${index}`,
      title: `Panel ${String(index).padStart(3, "0")}`,
      type: "timeseries",
      source_type: "graph",
      row: null,
      status: "imported" as const,
    })),
    notes: [],
    blocks: [],
  })
}

describe("ReportCard", () => {
  it("moves back to the last page when a shorter report replaces the one it was paging", async () => {
    const user = userEvent.setup()
    const { rerender } = render(
      <ReportCard report={reportOf(120)} imported={false} busy={false} />
    )
    await user.click(screen.getByRole("button", { name: "Next page" }))
    await user.click(screen.getByRole("button", { name: "Next page" }))
    expect(screen.getByText("101-120 of 120 panels")).toBeInTheDocument()
    rerender(<ReportCard report={reportOf(60)} imported={false} busy={false} />)
    expect(await screen.findByText("51-60 of 60 panels")).toBeInTheDocument()
    expect(screen.queryByText(/has no rows/)).not.toBeInTheDocument()
  })
})
