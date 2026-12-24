import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { EvidenceToggleLabel } from "./evidence-rail"

function toggle(evidence: number | null) {
  render(
    <button type="button">
      <EvidenceToggleLabel evidence={evidence} />
    </button>
  )
}

describe("EvidenceToggleLabel", () => {
  it("shows how much evidence the shown run has", () => {
    toggle(2)
    expect(screen.getByRole("button")).toHaveTextContent(/^Evidence ?2$/)
  })

  it("shows a count of zero", () => {
    toggle(0)
    expect(screen.getByRole("button")).toHaveTextContent(/^Evidence ?0$/)
  })

  it("shows no count before a run is shown", () => {
    toggle(null)
    expect(screen.getByRole("button")).toHaveTextContent(/^Evidence$/)
  })
})
