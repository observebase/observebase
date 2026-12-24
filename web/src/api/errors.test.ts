import { describe, expect, it, vi } from "vitest"

import {
  ApiError,
  failedQueryText,
  isRetryable,
  loadProblemText,
  NetworkError,
  problemText,
  resendOnceOffline,
  sentence,
  toApiError,
  unreachableText,
  unwrap,
} from "./errors"
import { isTransient, issueLines } from "./issues"
import { createQueryClient } from "./query-client"

function response(status: number, headers: Record<string, string> = {}) {
  return new Response(null, { status, headers })
}

describe("toApiError", () => {
  it("reads the error, code, issues, conflicts and versions of a body", () => {
    const error = toApiError(response(409, { "Retry-After": "3" }), {
      error: "conflict",
      code: "version_conflict",
      latest_version: 7,
      ref: "A",
      requested_at: "2026-01-01T00:00:00Z",
      issues: [
        { path: "/panels/0", code: "invalid", message: "bad" },
        { path: 1 },
      ],
      conflicts: [
        { kind: "panel", id: "p1", reason: "both_changed", message: "both" },
        { kind: "nope" },
      ],
    })
    expect(error).toMatchObject({
      name: "ApiError",
      status: 409,
      code: "version_conflict",
      message: "conflict",
      latestVersion: 7,
      retryAfterMs: 3000,
      ref: "A",
      requestedAt: "2026-01-01T00:00:00Z",
      issues: [{ path: "/panels/0", code: "invalid", message: "bad" }],
      conflicts: [
        { kind: "panel", id: "p1", reason: "both_changed", message: "both" },
      ],
    })
  })

  it.each([
    [null, "unknown", "Request failed (500)"],
    ["text", "unknown", "Request failed (500)"],
    [{ error: "", code: "" }, "unknown", "Request failed (500)"],
    [{ error: "boom", issues: "x", latest_version: 1.5 }, "unknown", "boom"],
  ])("falls back for the body %j", (body, code, message) => {
    const error = toApiError(response(500), body)
    expect(error).toMatchObject({
      code,
      message,
      issues: [],
      conflicts: [],
      latestVersion: undefined,
    })
  })

  it.each([
    [
      { needed_access: "edit", folder_title: "Payments" },
      "No; it needs Edit on Payments",
    ],
    [{ needed_access: "manage" }, "No; it needs Manage on the folder"],
    [{ needed_role: "admin" }, "No; it needs the Admin role"],
    [{}, "No"],
  ])("says what a role refusal needs: %j", (fields, message) => {
    const error = toApiError(response(403), {
      error: "No",
      code: "forbidden_role",
      ...fields,
    })
    expect(error.message).toBe(message)
  })

  it("names what is needed only on a role refusal", () => {
    expect(
      toApiError(response(403), {
        error: "No",
        code: "forbidden",
        needed_role: "admin",
      }).message
    ).toBe("No")
  })

  it.each([
    ["", undefined],
    ["soon", undefined],
    ["-1", undefined],
    ["0", 0],
    ["120", 120_000],
  ])("reads Retry-After %j as %j ms", (header, ms) => {
    expect(
      toApiError(response(503, { "Retry-After": header }), {}).retryAfterMs
    ).toBe(ms)
  })
})

describe("unwrap", () => {
  it("returns the data of a success and throws the error of a failure", () => {
    expect(unwrap({ data: 1, response: response(200) })).toBe(1)
    expect(() =>
      unwrap({
        error: { error: "gone", code: "not_found" },
        response: response(404),
      })
    ).toThrow(new ApiError(404, "not_found", "gone"))
  })
})

describe("problemText", () => {
  const notFound = new ApiError(404, "not_found", "dashboard not found")

  it.each<[unknown, Parameters<typeof problemText>[1], string]>([
    [new NetworkError("x"), {}, unreachableText],
    [new Error("x"), {}, "Something went wrong. Try again."],
    ["x", { fallback: "Could not save." }, "Could not save."],
    [notFound, {}, "Dashboard not found."],
    [
      notFound,
      { notFound: "This dashboard was deleted." },
      "This dashboard was deleted.",
    ],
    [notFound, { codes: { not_found: "Gone." } }, "Gone."],
    [
      notFound,
      { codes: { not_found: (error) => `Status ${error.status}.` } },
      "Status 404.",
    ],
    [new ApiError(500, "toString", ""), {}, "Something went wrong. Try again."],
    [
      new ApiError(
        502,
        "unexpected_response",
        "Unexpected response from GET /x"
      ),
      {},
      "The server sent a response this page does not understand. Reload the page and try again.",
    ],
  ])("words %s with %j as %j", (error, texts, text) => {
    expect(problemText(error, texts)).toBe(text)
  })

  it("words a load problem with the defaults", () => {
    expect(
      loadProblemText(new ApiError(500, "internal", "database down"))
    ).toBe("Database down.")
  })
})

describe("sentence", () => {
  it.each([
    ["query failed", "Query failed."],
    ["Done!  ", "Done!"],
    ["Why?", "Why?"],
    ["   ", ""],
  ])("makes %j a sentence", (text, result) => {
    expect(sentence(text)).toBe(result)
  })
})

describe("failedQueryText", () => {
  it("names the query that failed when the error has a ref", () => {
    expect(
      failedQueryText(
        new ApiError(
          400,
          "bad_query",
          "Parse error",
          [],
          undefined,
          undefined,
          "B"
        )
      )
    ).toBe("Query B failed: parse error")
    expect(failedQueryText(new ApiError(400, "bad_query", "Parse error"))).toBe(
      "Parse error"
    )
  })
})

describe("isRetryable", () => {
  it.each([
    [new NetworkError("x"), true],
    [new ApiError(503, "unavailable", ""), true],
    [new ApiError(429, "rate_limited", "", [], undefined, 30_000), true],
    [new ApiError(429, "rate_limited", "", [], undefined, 30_001), false],
    [new ApiError(504, "query_timeout", ""), false],
    [new ApiError(500, "internal", ""), false],
    [new Error("x"), false],
  ])("isRetryable(%s) is %s", (error, retryable) => {
    expect(isRetryable(error)).toBe(retryable)
  })
})

describe("resendOnceOffline", () => {
  it("sends again once after a network error when the send has a client id", async () => {
    const send = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new NetworkError("offline"))
      .mockResolvedValueOnce("ok")
    await expect(resendOnceOffline("c1", send)).resolves.toBe("ok")
    expect(send).toHaveBeenCalledTimes(2)
  })

  it.each([
    [undefined, new NetworkError("offline")],
    ["c1", new ApiError(500, "internal", "x")],
  ])(
    "does not send again with client id %j after %s",
    async (clientId, error) => {
      const send = vi.fn(() => Promise.reject(error))
      await expect(resendOnceOffline(clientId, send)).rejects.toBe(error)
      expect(send).toHaveBeenCalledOnce()
    }
  )
})

describe("issueLines", () => {
  it("words each issue once, with fixed words for transient and unknown datasource issues", () => {
    expect(
      issueLines([
        { path: "a", code: "invalid", message: "Panel A is broken" },
        { path: "b", code: "query_timeout", message: "x" },
        { path: "c", code: "internal", message: "y" },
        { path: "d", code: "unknown_datasource", message: "z" },
      ])
    ).toEqual([
      "Panel A is broken",
      "This version could not be checked right now. Try again later.",
      "A datasource this version uses is not configured anymore.",
    ])
    expect(issueLines([])).toEqual(["The saved Spec is no longer valid."])
    expect(
      issueLines(
        [{ path: "", code: "datasource_unavailable", message: "" }],
        "Later.",
        "Gone."
      )
    ).toEqual(["Later."])
    expect(isTransient({ path: "", code: "invalid", message: "" })).toBe(false)
  })
})

describe("createQueryClient", () => {
  const defaults = createQueryClient().getDefaultOptions()
  const retry = defaults.queries?.retry
  const retryDelay = defaults.queries?.retryDelay

  it("retries a retryable failure twice at most", () => {
    if (typeof retry !== "function") throw new Error("expected a retry rule")
    expect(retry(0, new NetworkError("x"))).toBe(true)
    expect(retry(2, new NetworkError("x"))).toBe(false)
    expect(retry(0, new ApiError(400, "bad", "x"))).toBe(false)
  })

  it("waits as the server asks, capped, or backs off", () => {
    if (typeof retryDelay !== "function")
      throw new Error("expected a delay rule")
    expect(retryDelay(1, new ApiError(429, "x", "", [], undefined, 5000))).toBe(
      5000
    )
    expect(
      retryDelay(1, new ApiError(429, "x", "", [], undefined, 90_000))
    ).toBe(30_000)
    expect(retryDelay(1, new NetworkError("x"))).toBe(2000)
    expect(retryDelay(5, new NetworkError("x"))).toBe(8000)
    expect(defaults.mutations?.retry).toBe(false)
  })
})
