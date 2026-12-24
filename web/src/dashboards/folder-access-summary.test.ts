import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { accessSummary } from "./folder-groups"

const grace = { kind: "user" as const, id: "grace", name: "Grace" }

describe("accessSummary", () => {
  it("names the owner of someone else's My Dashboards to a Superuser", () => {
    const theirs = fixture(componentSchemas.Folder, {
      personal: true,
      own: false,
      created_by: grace,
    })
    expect(accessSummary({ ...theirs, own: true })).toBe("Only you")
    expect(accessSummary(theirs)).toBe("Only Grace and Superusers")
  })
})
