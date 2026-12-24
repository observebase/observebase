import { onlineManager } from "@tanstack/react-query"
import { afterEach, describe, expect, it } from "vitest"

import { ApiError, NetworkError, unreachableText } from "@/api/errors"

import {
  exploreErrorText,
  offlineText,
  retryHelps,
  shownError,
  timedOut,
  waitsOffline,
} from "./explore"

const unavailable = new ApiError(
  502,
  "datasource_unavailable",
  "datasource unavailable: connection failed"
)

afterEach(() => onlineManager.setOnline(true))

describe("a paused query", () => {
  it("shows the failure it is waiting to retry while the browser is online", () => {
    const paused = {
      error: null,
      failureReason: unavailable,
      fetchStatus: "paused" as const,
    }
    expect(waitsOffline(paused)).toBe(false)
    expect(shownError(paused)).toBe(unavailable)
  })

  it("waits for the connection only when the browser is offline", () => {
    onlineManager.setOnline(false)
    const paused = {
      error: null,
      failureReason: null,
      fetchStatus: "paused" as const,
    }
    expect(waitsOffline(paused)).toBe(true)
    expect(shownError(paused)).toBeNull()
  })

  it("shows no failure while a retry is running", () => {
    expect(
      shownError({
        error: null,
        failureReason: unavailable,
        fetchStatus: "fetching",
      })
    ).toBeNull()
  })
})

describe("explore error text", () => {
  it("names the source that did not answer", () => {
    expect(exploreErrorText(unavailable, "Elasticsearch")).toBe(
      "Elasticsearch did not answer (connection failed)."
    )
  })

  it("blames the connection only when the browser is offline", () => {
    const error = new NetworkError("fetch failed")
    expect(exploreErrorText(error)).toBe(unreachableText)
    onlineManager.setOnline(false)
    expect(exploreErrorText(error)).toBe(offlineText)
  })

  it("offers a retry only where one can help", () => {
    expect(retryHelps(unavailable)).toBe(true)
    expect(retryHelps(new ApiError(504, "query_timeout", "timed out"))).toBe(
      true
    )
    expect(retryHelps(new ApiError(400, "query_invalid", "bad"))).toBe(false)
    expect(timedOut(new ApiError(504, "query_timeout", "timed out"))).toBe(true)
    expect(timedOut(unavailable)).toBe(false)
  })
})
