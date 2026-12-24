import { describe, expect, it } from "vitest"

import { signInAction, signInMessage } from "./sign-in-problem"

describe("signInAction", () => {
  it("offers no sign-in where the server has none, only how to get in", () => {
    expect(signInAction("sign_in_off")).toEqual({
      kind: "docs",
      label: "Read how to sign in",
      href: "https://docs.observebase.com/get-started/install#sign-in-without-an-identity-provider",
    })
  })

  it("asks for another account when this one cannot sign in", () => {
    expect(signInAction("account_deactivated")).toEqual({
      kind: "sign-in",
      label: "Sign in with another account",
    })
    expect(signInAction("email_not_allowed").label).toBe(
      "Sign in with another account"
    )
  })

  it("keeps Sign in for a problem a retry can fix", () => {
    expect(signInAction(undefined)).toEqual({
      kind: "sign-in",
      label: "Sign in",
    })
    expect(signInAction("unavailable").label).toBe("Sign in")
  })
})

describe("signInMessage", () => {
  it("words a known code and falls back for an unknown one", () => {
    expect(signInMessage("access_denied")).toBe("Sign-in was cancelled.")
    expect(signInMessage("groups_left_out")).toContain("Ask an Admin")
    expect(signInMessage("toString")).toBe("Sign-in failed. Try again.")
  })
})
