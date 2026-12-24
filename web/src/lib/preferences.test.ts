import { act, renderHook } from "@testing-library/react"
import { beforeEach, describe, expect, it } from "vitest"

import { havePreferences } from "@/test/preferences"

import {
  adoptPreferences,
  agentZone,
  askZone,
  modelPreference,
  preferredDisplayZone,
  preferredZone,
  settleChange,
  settledChanges,
  showUnsaved,
  storedZone,
  unsavedChange,
  useTimeZone,
} from "./preferences"

const browser = Intl.DateTimeFormat().resolvedOptions().timeZone
const tokyo = { time_zone: "Asia/Tokyo", model: null }

beforeEach(() => havePreferences())

describe("preferences", () => {
  it.each([
    [null, "browser", browser],
    ["UTC", "utc", "UTC"],
    ["Asia/Tokyo", "Asia/Tokyo", "Asia/Tokyo"],
    ["Nowhere/Land", "browser", browser],
  ])("reads the stored zone %j as %j", (stored, zone, told) => {
    havePreferences({ time_zone: stored })
    expect(renderHook(useTimeZone).result.current).toBe(zone)
    expect(agentZone(undefined)).toBe(told)
    expect(askZone(undefined)).toBe(told)
  })

  it.each([
    ["utc", "UTC"],
    ["browser", browser],
    ["Asia/Kolkata", "Asia/Kolkata"],
    ["Not/AZone", browser],
  ])("tells the agent a dashboard's own zone %j first", (zone, told) => {
    havePreferences(tokyo)
    expect(agentZone(zone)).toBe(told)
  })

  it.each([
    ["browser", null, undefined, undefined],
    ["utc", "UTC", "utc", "UTC"],
    ["Asia/Tokyo", "Asia/Tokyo", "Asia/Tokyo", "Asia/Tokyo"],
  ])("stores and draws the choice %j", (zone, stored, preferred, display) => {
    expect(storedZone(zone)).toBe(stored)
    expect(preferredZone(zone)).toBe(preferred)
    expect(preferredDisplayZone(zone)).toBe(display)
  })

  it("shows an unsaved choice over what the server last said", () => {
    const { result } = renderHook(useTimeZone)
    act(() => showUnsaved({ time_zone: "Asia/Tokyo" }))
    act(() => havePreferences({ time_zone: "UTC" }))
    expect(result.current).toBe("Asia/Tokyo")
    act(() => settleChange({ time_zone: "Asia/Tokyo" }))
    expect(result.current).toBe("utc")
  })

  it("keeps a choice made while an earlier one was being saved", () => {
    const first = { model: { model: "m1", effort: null } }
    const second = { model: { model: "m2", effort: null } }
    showUnsaved(first)
    showUnsaved(second)
    settleChange(first, { time_zone: null, ...first })
    expect(modelPreference()).toBe(second.model)
    expect(unsavedChange()).toEqual(second)
    settleChange(second, { time_zone: null, ...second })
    expect(unsavedChange()).toBeNull()
    expect(modelPreference()).toEqual(second.model)
  })

  it("ignores an answer that is missing or older than the last save", () => {
    const asked = settledChanges()
    const saved = { time_zone: "Asia/Tokyo" }
    showUnsaved(saved)
    settleChange(saved, tokyo)
    adoptPreferences({ time_zone: null, model: null }, asked)
    adoptPreferences(undefined, settledChanges())
    expect(agentZone(undefined)).toBe("Asia/Tokyo")
  })
})
