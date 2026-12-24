import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { actionsFor, withinReach, type UsersScope } from "./user-lifecycle"

const grace = fixture(componentSchemas.User, { id: "grace", name: "Grace" })
const boss = fixture(componentSchemas.User, {
  id: "boss",
  name: "Boss",
  superuser: true,
  superuser_source: "manual",
})
const listed = {
  ...boss,
  id: "listed",
  superuser_source: "admin_emails" as const,
}

const admin: UsersScope = {
  workspace: null,
  installActions: true,
  superuser: false,
}
const superuser: UsersScope = { ...admin, superuser: true }

describe("actionsFor", () => {
  it("keeps a Superuser out of an Admin's reach", () => {
    expect(actionsFor(grace, "me", admin)).toEqual(["deactivate"])
    expect(actionsFor(boss, "me", admin)).toEqual([])
    expect(withinReach(boss, admin)).toBe(false)
    expect(withinReach(boss, superuser)).toBe(true)
  })

  it("lets only a Superuser grant, and revoke only a grant made by hand", () => {
    expect(actionsFor(grace, "me", superuser)).toEqual([
      "grant_superuser",
      "deactivate",
    ])
    expect(actionsFor(boss, "me", superuser)).toEqual([
      "revoke_superuser",
      "deactivate",
    ])
    expect(actionsFor(listed, "me", superuser)).toEqual(["deactivate"])
    expect(actionsFor(boss, "boss", superuser)).toEqual([])
  })
})
