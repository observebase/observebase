import { describe, expect, it } from "vitest"

import { managedBySuperusers } from "./reach"

describe("managedBySuperusers", () => {
  it("keeps a Superuser account out of an Admin's reach only", () => {
    expect(managedBySuperusers({ role: "superuser" }, "admin")).toBe(true)
    expect(managedBySuperusers({ role: "superuser" }, "superuser")).toBe(false)
    expect(managedBySuperusers({ role: "admin" }, "admin")).toBe(false)
  })
})
