import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { AgentStateLabel } from "./agent-state"

function dot(text: string) {
  const label = screen.getByText(text)
  return label.previousElementSibling?.getAttribute("data-status")
}

describe("AgentStateLabel", () => {
  it("shows an active agent that is working as Running", () => {
    render(<AgentStateLabel state="active" working />)
    expect(dot("Running")).toBe("running")
  })

  it("keeps a held agent's state while it works", () => {
    render(<AgentStateLabel state="paused_admin" working />)
    expect(dot("Paused by an Admin")).toBe("none")
  })
})
