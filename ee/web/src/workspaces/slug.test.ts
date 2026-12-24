import { describe, expect, it } from "vitest"

import { nameProblem, slugProblem, suggestSlug } from "./slug"

describe("suggestSlug", () => {
  it.each([
    ["Customer support", "customer-support"],
    ["  Payments & Billing!  ", "payments-billing"],
    ["Café Ops", "cafe-ops"],
    ["--Team--42--", "team-42"],
    ["日本", ""],
  ])("turns %j into %j", (name, slug) => {
    expect(suggestSlug(name)).toBe(slug)
  })

  it("keeps a long name within the limit without a trailing hyphen", () => {
    const slug = suggestSlug(`${"a".repeat(62)} b`)
    expect(slug).toBe("a".repeat(62))
    expect(slugProblem(slug)).toBeNull()
  })
})

describe("slugProblem", () => {
  it("accepts what the server accepts", () => {
    expect(slugProblem("payments")).toBeNull()
    expect(slugProblem("team-42")).toBeNull()
    expect(slugProblem("a".repeat(63))).toBeNull()
  })

  it.each([
    ["", "Enter an address."],
    ["a".repeat(64), "Use at most 63 characters."],
    ["Payments", expect.stringContaining("lowercase")],
    ["-payments", expect.stringContaining("lowercase")],
    ["pay--ments", expect.stringContaining("lowercase")],
    ["pay_ments", expect.stringContaining("lowercase")],
  ])("refuses %j", (slug, problem) => {
    expect(slugProblem(slug)).toEqual(problem)
  })
})

describe("nameProblem", () => {
  it("asks for 1 to 80 characters on one line", () => {
    expect(nameProblem("Payments")).toBeNull()
    expect(nameProblem("  ")).toBe("Enter a name.")
    expect(nameProblem("x".repeat(81))).toBe("Use at most 80 characters.")
    expect(nameProblem("a\nb")).toBe("Use one line.")
  })
})
