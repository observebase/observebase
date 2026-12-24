import { describe, expect, it } from "vitest"

import { ApiError, NetworkError } from "@/api/errors"

import { must } from "../must"
import {
  actionOutcome,
  actionProblem,
  actionRequest,
  disabledReason,
  parseActions,
  requestLine,
  withInputs,
  type ActionContext,
} from "./actions"

const context: ActionContext = {
  dashboardId: "d1",
  version: 3,
  latestVersion: 3,
  canRun: true,
}

const noFields = () => null

function only(entry: Record<string, unknown>) {
  return parseActions([entry], noFields)[0]
}

describe("actions", () => {
  it.each([
    [null, "Actions run from the dashboard."],
    [
      { ...context, canRun: false },
      "Running actions needs Edit on this dashboard's folder.",
    ],
    [{ ...context, version: 2 }, "Actions run only on the latest version."],
    [context, null],
  ])("explains why an action cannot run in %o", (given, reason) => {
    expect(disabledReason(given)).toBe(reason)
  })

  it("keeps only actions with a title and an https url", () => {
    expect(
      parseActions(
        [
          "not an action",
          { title: "No url" },
          { title: "Plain http", url: "http://example.com" },
          { title: "", url: "https://example.com" },
          { url: "https://example.com" },
          { title: "Ok", url: "https://Hooks.Example.com:443/run" },
        ],
        noFields
      ).map(({ index, host }) => [index, host])
    ).toEqual([[5, "hooks.example.com"]])
    expect(parseActions("nope", noFields)).toEqual([])
  })

  it("reads method, confirm, color and one click, with defaults", () => {
    expect(only({ title: "Run", url: "https://a.io" })).toMatchObject({
      method: "POST",
      confirm: null,
      color: null,
      oneClick: false,
    })
    expect(
      only({
        title: "Run",
        url: "https://a.io",
        method: "DELETE",
        confirm: "Sure?",
        color: "critical",
        oneClick: true,
      })
    ).toMatchObject({
      method: "DELETE",
      confirm: "Sure?",
      color: "var(--threshold-critical)",
      oneClick: true,
    })
    expect(
      only({ title: "Run", url: "https://a.io", method: "TRACE", color: "" })
    ).toMatchObject({ method: "POST", color: null })
  })

  it("collects the variables, inputs and data fields its templates name", () => {
    const action = must(
      parseActions(
        [
          {
            title: "Restart",
            url: "https://ops.io/$service/${region:raw}/${}/$/${__from}",
            body: '{"pod":"${__data.fields.pod}","n":"${__data.fields.big}","why":"$reason"}',
            query: [{ value: "$env" }, "skip", { value: 3 }],
            headers: [{ value: "${__data.fields.missing}" }],
            variables: [
              { key: "reason", name: "Reason" },
              { key: "reason", name: "Again" },
              { key: "1bad", name: "Bad" },
              { key: "noname", name: "" },
              "nope",
            ],
          },
        ],
        (name) => {
          if (name === "pod") return "web-1"
          if (name === "big") return "x".repeat(1001)
          return null
        }
      )[0]
    )
    expect(action.variables).toEqual(["service", "region", "env"])
    expect(action.inputs).toEqual([{ key: "reason", name: "Reason" }])
    expect(action.fields).toEqual({ pod: "web-1" })
  })

  it("stops reading a template at an unclosed reference", () => {
    expect(
      only({ title: "Run", url: "https://a.io/$first/${second", body: 7 })
        ?.variables
    ).toEqual(["first"])
  })

  it("keeps at most ten inputs and fifty data fields", () => {
    const action = must(
      only({
        title: "Many",
        url: "https://a.io",
        body: Array.from(
          { length: 60 },
          (_, i) => `\${__data.fields.f${String(i)}}`
        ).join(","),
        variables: Array.from({ length: 12 }, (_, i) => ({
          key: `k${String(i)}`,
          name: `Input ${String(i)}`,
        })),
      })
    )
    expect(action.inputs).toHaveLength(10)
    const withValues = must(
      parseActions(
        [
          {
            title: "Many",
            url: "https://a.io",
            body: Array.from(
              { length: 60 },
              (_, i) => `\${__data.fields.f${String(i)}}`
            ).join(","),
          },
        ],
        (name) => name
      )[0]
    )
    expect(Object.keys(withValues.fields)).toHaveLength(50)
  })

  it("builds a request for an element, an override or the panel", () => {
    const action = must(
      only({ title: "Run", url: "https://a.io/$env/$gone/$none" })
    )
    const base = {
      context,
      panelId: "p1",
      value: null,
      action,
      vars: { env: ["prod"], gone: undefined } as never,
      fromMs: 0,
      toMs: 1000,
    }
    expect(actionRequest({ ...base, target: { element: "e1" } })).toMatchObject(
      {
        version: 3,
        panel: "p1",
        element: "e1",
        action: 0,
        variables: { env: ["prod"] },
        from: "1970-01-01T00:00:00.000Z",
        to: "1970-01-01T00:00:01.000Z",
      }
    )
    expect(actionRequest({ ...base, target: { override: 2 } })).toMatchObject({
      override: 2,
    })
    const plain = actionRequest({ ...base, target: { override: null } })
    expect(plain).not.toHaveProperty("override")
    expect(plain).not.toHaveProperty("element")
  })

  it("adds inputs only for an action that asks for them", () => {
    const asks = must(
      only({
        title: "Run",
        url: "https://a.io/$why/$who",
        variables: [
          { key: "why", name: "Why" },
          { key: "who", name: "Who" },
        ],
      })
    )
    const silent = must(only({ title: "Run", url: "https://a.io" }))
    const request = actionRequest({
      context,
      panelId: "p",
      target: { override: null },
      value: null,
      action: asks,
      vars: {},
      fromMs: 0,
      toMs: 0,
    })
    expect(withInputs(request, silent, { why: "x" })).toBe(request)
    expect(withInputs(request, asks, { why: "x" }).inputs).toEqual({
      why: "x",
      who: "",
    })
    expect(requestLine(asks)).toBe("POST to a.io")
  })

  it("words the outcome of a run", () => {
    expect(actionOutcome("Restart", { status: 200, ok: true })).toEqual({
      tone: "success",
      text: "Ran Restart.",
    })
    expect(actionOutcome("Restart", { status: 502, ok: false })).toEqual({
      tone: "error",
      text: "Restart answered 502.",
    })
  })

  it.each([
    [
      new NetworkError("down"),
      "Could not reach Observebase. Check your connection.",
      false,
    ],
    [new Error("boom"), "Could not run this action.", false],
    [
      new ApiError(403, "outbound_domain_not_allowed", "x"),
      "a.io is not allowed on this server.",
      true,
    ],
    [
      new ApiError(409, "stale_version", "x"),
      "The dashboard changed. Reload it to run this action.",
      false,
    ],
    [
      new ApiError(429, "too_many_actions", "x"),
      "Wait for your other actions to finish.",
      false,
    ],
    [new ApiError(502, "action_failed", "x"), "a.io did not answer.", false],
    [
      new ApiError(404, "action_not_found", "x"),
      "This action is no longer in the dashboard.",
      false,
    ],
    [
      new ApiError(400, "action_invalid", "x"),
      "This action cannot be built from the dashboard's current values.",
      false,
    ],
    [
      new ApiError(403, "forbidden_role", "x"),
      "Running actions needs Edit on this dashboard's folder.",
      false,
    ],
    [
      new ApiError(403, "forbidden", "x"),
      "Running actions needs Edit on this dashboard's folder.",
      false,
    ],
    [new ApiError(500, "internal", "x"), "Could not run this action.", false],
  ])("explains %o", (error, text, allowlist) => {
    expect(actionProblem(error, "a.io")).toEqual({ text, allowlist })
  })
})
