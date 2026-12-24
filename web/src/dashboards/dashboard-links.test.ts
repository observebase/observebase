import { expect, it, vi } from "vitest"

import { anchorProps } from "./dashboard-links"

vi.hoisted(() => {
  history.replaceState(null, "", "/w/payments/d/1")
})

it("adds the workspace base to a root path and never twice", () => {
  for (const href of ["/d/2", "/w/payments/d/2"]) {
    expect(anchorProps({ title: "Next", href, newTab: false }).href).toBe(
      "/w/payments/d/2"
    )
  }
})
