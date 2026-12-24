import { describe, expect, it } from "vitest"

import {
  agentRunLink,
  askLink,
  chatLink,
  chatPath,
  dashboardLink,
  dashboardPath,
  findingPath,
  folderPath,
  logsLink,
  logsPath,
  logsUrl,
  metricsLink,
  metricsPath,
  observationLink,
  observationPath,
  observationsLink,
  proposalLink,
  proposalPath,
  proposalPreviewLink,
  runLink,
  runPath,
  slugOf,
  chatThreadLink,
  threadPath,
  traceLink,
  tracesLink,
  tracesPath,
  traceUrl,
  traceUrlTemplate,
} from "./links"

describe("slugOf", () => {
  it.each([
    ["Checkout Latency", "checkout-latency"],
    ["  API / p99 (ms)!  ", "api-p99-ms"],
    ["Ünïcode Only", "n-code-only"],
    ["versions", ""],
    ["---", ""],
    ["a".repeat(59) + " b", "a".repeat(59)],
  ])("slugs %j as %j", (title, slug) => {
    expect(slugOf(title)).toBe(slug)
  })
})

describe("dashboard links", () => {
  it("adds the title's slug when it has one", () => {
    expect(dashboardPath("d 1", "Checkout")).toBe("/d/d%201/checkout")
    expect(dashboardPath("d1", "!!!")).toBe("/d/d1")
    expect(dashboardPath("d1")).toBe("/d/d1")
    expect(dashboardLink("d1", "Checkout")).toEqual({
      to: "/d/$dashboardId/{-$slug}",
      params: { dashboardId: "d1", slug: "checkout" },
    })
    expect(dashboardLink("d1").params.slug).toBeUndefined()
  })

  it.each([
    [folderPath("f1"), "/f/f1"],
    [runPath("r1"), "/c/r1"],
    [chatPath("c 1"), "/chats/c%201"],
    [threadPath("c1", "t1"), "/chats/c1/t/t1"],
    [findingPath("x/y"), "/findings/x%2Fy"],
    [observationPath("o1"), "/o/o1"],
    [proposalPath("p1"), "/proposals/p1"],
    [metricsPath("prom"), "/explore/metrics/prom"],
    [logsPath("loki"), "/logs/loki"],
    [tracesPath("tempo"), "/traces/tempo"],
  ])("builds the path %s", (path, expected) => {
    expect(path).toBe(expected)
  })

  it("builds router links", () => {
    expect(askLink("why?")).toEqual({ to: "/ask", search: { prompt: "why?" } })
    expect(askLink("fix", "d1").search).toEqual({
      prompt: "fix",
      dashboard: "d1",
    })
    expect(observationLink("o1").params).toEqual({ observationId: "o1" })
    expect(runLink("r1")).toEqual({
      to: "/c/$requestId",
      params: { requestId: "r1" },
    })
    expect(chatLink("c1")).toEqual({
      to: "/chats/$chatId",
      params: { chatId: "c1" },
    })
    expect(chatThreadLink("c1", "t1").params).toEqual({
      chatId: "c1",
      threadId: "t1",
    })
    expect(agentRunLink("a1", "t1")).toEqual({
      to: "/agents/custom/$customAgentId/runs/$threadId",
      params: { customAgentId: "a1", threadId: "t1" },
    })
    expect(observationsLink()).toEqual({ to: "/observations", search: {} })
    expect(observationsLink({ new: "1" }).search).toEqual({ new: "1" })
    expect(proposalLink("p1").to).toBe("/proposals/$proposalId")
    expect(proposalPreviewLink("p1").to).toBe("/proposals/$proposalId/preview")
    expect(logsLink("loki").search).toEqual({})
    expect(tracesLink("tempo").params).toEqual({ datasourceUid: "tempo" })
    expect(metricsLink("prom").to).toBe("/explore/metrics/$datasourceUid")
    expect(logsUrl("loki", { from: "now-1h" })).toBe("/logs/loki?from=now-1h")
  })
})

describe("trace links", () => {
  it("carries the datasource, range, span and observation", () => {
    expect(traceUrl("abc", "tempo")).toBe("/t/abc?ds=tempo")
    expect(traceUrl("abc", "tempo", { from: "1", to: "2" }, "s1", "o1")).toBe(
      "/t/abc?ds=tempo&from=1&to=2&span=s1&observation=o1"
    )
    expect(traceLink("abc", "tempo", undefined, "s1").search).toEqual({
      ds: "tempo",
      span: "s1",
    })
  })

  it("templates a data link with the trace id and the panel's range", () => {
    expect(traceUrlTemplate("tempo")).toBe(
      "/t/${__value.traceId}?ds=tempo&from=${__from}&to=${__to}"
    )
  })
})
