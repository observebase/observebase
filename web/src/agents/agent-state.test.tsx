import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { AgentStateLabel } from "./agent-state"

function dot(text: string) {
  const label = screen.getByText(text)
  return label.previousElementSibling?.getAttribute("data-status")
}

describe("AgentStateLabel", () => {
  it.each([
    ["active", "Active", "ok"],
    ["paused", "Paused", "none"],
    ["paused_budget", "Paused: budget spent", "warning"],
    ["paused_admin", "Paused by an Admin", "none"],
    ["stopped_lost_access", "Stopped: owner lost access", "critical"],
    ["unreachable", "Unreachable", "warning"],
  ] as const)("draws %s as %s with a %s dot", (state, text, tone) => {
    render(<AgentStateLabel state={state} working={false} />)
    expect(dot(text)).toBe(tone)
  })

  it("shows an active agent that is working as Running", () => {
    render(<AgentStateLabel state="active" working />)
    expect(dot("Running")).toBe("running")
  })

  it("keeps a held agent's state while it works", () => {
    render(<AgentStateLabel state="paused_admin" working />)
    expect(dot("Paused by an Admin")).toBe("none")
  })
})
