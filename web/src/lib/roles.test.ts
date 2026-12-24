import { describe, expect, it } from "vitest"

import { roleAtLeast, roleLabels, roles } from "./roles"

describe("roles", () => {
  it("puts a Superuser above every member role", () => {
    for (const role of roles) {
      expect(roleAtLeast("superuser", role)).toBe(true)
      expect(roleAtLeast(role, "superuser")).toBe(false)
    }
    expect(roleAtLeast("superuser", "superuser")).toBe(true)
    expect(roleAtLeast("editor", "admin")).toBe(false)
    expect(roleAtLeast("admin", "editor")).toBe(true)
  })

  it("never offers Superuser as a member role, and names it", () => {
    expect(roles).not.toContain("superuser")
    expect(roleLabels.superuser).toBe("Superuser")
  })
})
