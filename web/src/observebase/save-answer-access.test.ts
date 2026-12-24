import { describe, expect, it } from "vitest"

import { maySaveAnswer } from "./save-answer-access"

const ada = { id: "ada", role: "editor" } as const
const root = { id: "root", role: "superuser" } as const

function asked(dashboardId: string | null, readOnly = false) {
  return {
    requested_by: { kind: "user" as const, id: "ada", name: "Ada", email: "" },
    dashboard_id: dashboardId,
    read_only: readOnly,
  }
}

describe("maySaveAnswer", () => {
  it("lets the one who asked save, unless the run is read-only to them", () => {
    expect(maySaveAnswer(asked(null), ada)).toBe(true)
    expect(maySaveAnswer(asked(null, true), ada)).toBe(false)
  })

  it("lets a Superuser save only an answer about a dashboard, and nobody else", () => {
    expect(maySaveAnswer(asked("d1", true), root)).toBe(true)
    expect(maySaveAnswer(asked(null, true), root)).toBe(false)
    expect(maySaveAnswer(asked("d1"), { id: "grace", role: "editor" })).toBe(
      false
    )
  })
})
