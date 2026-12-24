import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import {
  apiBaseOf,
  appPath,
  base,
  baseOf,
  inWorkspace,
  leavesBase,
  routerPath,
  workspaceKey,
} from "./workspace-base"

describe("baseOf", () => {
  it("reads a workspace base from the first two segments", () => {
    expect(baseOf("/w/payments")).toBe("/w/payments")
    expect(baseOf("/w/payments/")).toBe("/w/payments")
    expect(baseOf("/w/payments/d/1/checkout")).toBe("/w/payments")
    expect(baseOf("/w/team-a2/api/v1")).toBe("/w/team-a2")
  })

  it("gives no base to a root path", () => {
    expect(baseOf("/")).toBe("")
    expect(baseOf("/d/1")).toBe("")
    expect(baseOf("/web/payments")).toBe("")
    expect(baseOf("/w")).toBe("")
    expect(baseOf("/w/")).toBe("")
  })

  it("gives no base to a slug the server would refuse", () => {
    expect(baseOf("/w/Payments/")).toBe("")
    expect(baseOf("/w/pay_ments/")).toBe("")
    expect(baseOf("/w/-payments/")).toBe("")
    expect(baseOf("/w/payments-/")).toBe("")
    expect(baseOf("/w/pay--ments/")).toBe("")
    expect(baseOf("/w/pay%2Fments/")).toBe("")
    expect(baseOf(`/w/${"a".repeat(63)}/`)).toBe(`/w/${"a".repeat(63)}`)
    expect(baseOf(`/w/${"a".repeat(64)}/`)).toBe("")
  })

  it("reads no base from the test page's address", () => {
    expect(base).toBe("")
  })
})

describe("apiBaseOf", () => {
  it("puts the API under the base", () => {
    expect(apiBaseOf("")).toBe("/api/v1")
    expect(apiBaseOf("/w/payments")).toBe("/w/payments/api/v1")
  })
})

describe("appPath", () => {
  it("puts a root path under the base", () => {
    expect(appPath("/d/1", "/w/payments")).toBe("/w/payments/d/1")
    expect(appPath("", "/w/payments")).toBe("/w/payments")
  })

  it("never adds the base twice", () => {
    expect(appPath("/w/payments/d/1", "/w/payments")).toBe("/w/payments/d/1")
    expect(appPath("/w/other/d/1", "/w/payments")).toBe("/w/other/d/1")
  })

  it("changes nothing without a base", () => {
    expect(appPath("/d/1", "")).toBe("/d/1")
  })
})

describe("workspaceKey", () => {
  it("adds the slug only inside a workspace", () => {
    expect(workspaceKey("observebase-import-folder", "payments")).toBe(
      "observebase-import-folder:payments"
    )
    expect(workspaceKey("observebase-import-folder", "")).toBe(
      "observebase-import-folder"
    )
    expect(workspaceKey("observebase-import-folder")).toBe(
      "observebase-import-folder"
    )
  })
})

describe("leavesBase", () => {
  it("is true only for a path under another workspace's base", () => {
    expect(leavesBase("/w/other/d/1", "/w/payments")).toBe(true)
    expect(leavesBase("/w/payments/", "")).toBe(true)
    expect(leavesBase("/w/payments/d/1", "/w/payments")).toBe(false)
    expect(leavesBase("/d/1", "/w/payments")).toBe(false)
    expect(leavesBase("/d/1", "")).toBe(false)
  })
})

describe("inWorkspace", () => {
  it("puts a root-relative link under the base", () => {
    expect(inWorkspace("/d/1/checkout?from=now-1h#p", "/w/payments")).toBe(
      "/w/payments/d/1/checkout?from=now-1h#p"
    )
  })

  it("keeps a link that already names a workspace", () => {
    expect(inWorkspace("/w/other/d/1", "/w/payments")).toBe("/w/other/d/1")
    expect(inWorkspace("/w/payments/d/1#p", "/w/payments")).toBe(
      "/w/payments/d/1#p"
    )
  })

  it("keeps links that are not root-relative", () => {
    for (const href of [
      "https://example.com/d/1",
      "//example.com/d/1",
      "/\\example.com",
      "mailto:ops@example.com",
      "d/1",
      "#panel",
    ]) {
      expect(inWorkspace(href, "/w/payments")).toBe(href)
    }
  })

  it("changes nothing without a base", () => {
    expect(inWorkspace("/d/1", "")).toBe("/d/1")
  })
})

describe("routerPath", () => {
  it("strips the origin, the current base and the hash", () => {
    expect(
      routerPath(`${location.origin}/w/payments/d/1?from=now-1h`, "/w/payments")
    ).toBe("/d/1?from=now-1h")
    expect(routerPath("/w/payments", "/w/payments")).toBe("/")
    expect(routerPath("/d/1#x", "/w/payments")).toBe("/d/1")
  })

  it("keeps another workspace's base", () => {
    expect(routerPath("/w/other/d/1", "/w/payments")).toBe("/w/other/d/1")
  })

  it("leaves a path without the base alone", () => {
    expect(routerPath("/d/1?from=now-1h", "/w/payments")).toBe(
      "/d/1?from=now-1h"
    )
  })

  it("strips only the origin without a base", () => {
    expect(routerPath(`${location.origin}/o/7`, "")).toBe("/o/7")
  })
})

describe("in a workspace", () => {
  let workspace: typeof import("./workspace-base")

  beforeEach(async () => {
    history.replaceState(null, "", "/w/payments/d/1")
    vi.resetModules()
    workspace = await import("./workspace-base")
  })

  afterEach(() => {
    history.replaceState(null, "", "/")
  })

  it("adds the page's base once to every kind of address", () => {
    for (const path of ["/d/2", "/w/payments/d/2"]) {
      expect(workspace.appPath(path)).toBe("/w/payments/d/2")
      expect(workspace.inWorkspace(path)).toBe("/w/payments/d/2")
      expect(workspace.routerPath(path)).toBe("/d/2")
    }
  })

  it("keys remembered values by the page's slug", () => {
    expect(workspace.workspaceKey("observebase-trace-logs-datasource")).toBe(
      "observebase-trace-logs-datasource:payments"
    )
  })
})
