import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { dataPanel } from "@/test/panel-frames"
import { panelData } from "@/test/panel-render"
import { testQueryClient } from "@/test/render"
import { fakeApi, problem } from "@/test/signed-in"

import { missingPanelMessage } from "./panel-json"
import {
  blockPreviewQuery,
  describeSuggestionError,
  previewQuery,
  storedBlockPanel,
  suggestionQuery,
} from "./queries"

const panel = dataPanel("timeseries", {
  id: "p1",
  datasource: "${ds}",
  gridPos: { x: 0, y: 0, w: 12, h: 8 },
})

describe("panel editor requests", () => {
  it.each<[unknown, string]>([
    ["boom", "The request failed. Try again."],
    [
      new ApiError(429, "too_many_suggestions", "x"),
      "You already have 2 suggestions running. Wait for one to finish.",
    ],
    [
      new ApiError(429, "agent_busy", "x"),
      "The agent is busy. Try again in a minute.",
    ],
    [new ApiError(503, "agent_unavailable", "x"), "No model is connected."],
    [
      new ApiError(422, "invalid_spec", "x"),
      "Your draft is not valid yet. Fix it before asking the agent.",
    ],
    [new ApiError(422, "unknown_panel", "x"), missingPanelMessage],
    [new ApiError(429, "rate_limited", "slow down"), "Slow down."],
    [new ApiError(503, "internal", "down"), "Down."],
    [new ApiError(422, "other", "bad"), "Bad."],
  ])("explains a suggestion failure %#", (error, text) => {
    expect(describeSuggestionError(error)).toBe(text)
  })

  it("stores a block's panel without its id and place", () => {
    expect(storedBlockPanel(panel)).not.toHaveProperty("id")
    expect(storedBlockPanel(panel)).not.toHaveProperty("gridPos")
    expect(storedBlockPanel(panel)).toMatchObject({ type: "timeseries" })
  })

  it.each([
    [
      {
        from: "now-1h",
        to: "now",
        timezone: "browser",
        maxDataPoints: 300,
      },
      {
        from: "now-1h",
        to: "now",
        tz: Intl.DateTimeFormat().resolvedOptions().timeZone,
        max_data_points: 300,
      },
    ],
    [{}, {}],
  ])("previews a block's panel with %j", async (range, sent) => {
    const api = fakeApi({
      "POST /observations/o1/blocks/preview": panelData([]),
    })
    await testQueryClient().query(
      blockPreviewQuery({
        observationId: "o1",
        blockId: "b1",
        version: 2,
        panel,
        selections: { ds: ["prom"] },
        ...range,
      })
    )
    const body = api.sent("POST", "/observations/o1/blocks/preview")[0]?.body
    expect(body).toEqual({
      block_id: "b1",
      panel: storedBlockPanel(panel),
      variables: { ds: ["prom"] },
      ...sent,
    })
  })

  it("previews a new block without its id", async () => {
    const api = fakeApi({
      "POST /observations/o1/blocks/preview": panelData([]),
    })
    await testQueryClient().query(
      blockPreviewQuery({
        observationId: "o1",
        blockId: null,
        version: 2,
        panel,
        selections: {},
      })
    )
    expect(
      api.sent("POST", "/observations/o1/blocks/preview")[0]?.body
    ).not.toHaveProperty("block_id")
  })

  it("previews a dashboard panel on its resolved datasource", async () => {
    const api = fakeApi({ "POST /datasources/prom/preview": panelData([]) })
    await testQueryClient().query(
      previewQuery({
        dashboardId: "d1",
        version: 3,
        panel,
        selections: { ds: ["prom"] },
        from: "now-6h",
        to: "now",
        maxDataPoints: 100,
      })
    )
    expect(
      api.sent("POST", "/datasources/prom/preview")[0]?.body
    ).toMatchObject({ from: "now-6h", to: "now", max_data_points: 100 })
  })

  it("polls a suggestion until it finishes or fails for good", () => {
    const { refetchInterval } = suggestionQuery("d1", "s1")
    if (typeof refetchInterval !== "function") throw new Error("no interval")
    const state = (patch: object) =>
      ({
        state: { data: undefined, status: "pending", error: null, ...patch },
      }) as Parameters<typeof refetchInterval>[0]
    expect(refetchInterval(state({}))).toBe(1000)
    expect(refetchInterval(state({ data: { status: "succeeded" } }))).toBe(
      false
    )
    expect(refetchInterval(state({ data: { status: "failed" } }))).toBe(false)
    expect(
      refetchInterval(
        state({ status: "error", error: new ApiError(404, "not_found", "x") })
      )
    ).toBe(false)
    expect(
      refetchInterval(
        state({ status: "error", error: new ApiError(503, "unavailable", "x") })
      )
    ).toBe(1000)
  })

  it("reads a suggestion and retries it only while it may come back", async () => {
    fakeApi({
      "GET /dashboards/d1/suggestions/s1": problem(404, "not_found"),
    })
    const query = suggestionQuery("d1", "s1")
    await expect(testQueryClient().query(query)).rejects.toBeInstanceOf(
      ApiError
    )
    const retry = query.retry
    if (typeof retry !== "function") throw new Error("no retry")
    expect(retry(0, new ApiError(503, "unavailable", "x"))).toBe(true)
    expect(retry(3, new ApiError(503, "unavailable", "x"))).toBe(false)
  })
})
