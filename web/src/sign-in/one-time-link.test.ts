import { describe, expect, it } from "vitest"

import { oneTimeLink } from "./one-time-link"

describe("oneTimeLink", () => {
  it("reads only the two kinds of link the server makes", () => {
    expect(oneTimeLink("setup=obs_a")).toEqual({
      kind: "setup",
      token: "obs_a",
    })
    expect(oneTimeLink("sign_in=obs_b")).toEqual({
      kind: "sign_in",
      token: "obs_b",
    })
    for (const hash of ["", "setup", "setup=", "token=obs_a", "top"]) {
      expect(oneTimeLink(hash)).toBeNull()
    }
  })
})
