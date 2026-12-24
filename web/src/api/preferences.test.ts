import { toast } from "sonner"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { agentZone, modelPreference } from "@/lib/preferences"
import { havePreferences, preferencesRoute } from "@/test/preferences"
import { fakeApi, problem } from "@/test/signed-in"

import { savePreferences } from "./preferences"

const route = "PATCH /me/preferences"

beforeEach(() => havePreferences())
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

it("shows a choice at once and sends the ones made meanwhile together", async () => {
  const api = fakeApi({ [route]: preferencesRoute() })
  const saving = savePreferences({ time_zone: "Asia/Tokyo" })
  expect(agentZone(undefined)).toBe("Asia/Tokyo")
  for (const effort of ["low", "medium", "high"]) {
    void savePreferences({ model: { model: "m1", effort } })
  }
  await saving
  expect(api.requests.map((request) => request.body)).toEqual([
    { time_zone: "Asia/Tokyo" },
    { model: { model: "m1", effort: "high" } },
  ])
  expect(agentZone(undefined)).toBe("Asia/Tokyo")
  expect(modelPreference()).toEqual({ model: "m1", effort: "high" })
})

it("goes back to the stored choice and says so when the save fails", async () => {
  const failed = vi.spyOn(toast, "error")
  havePreferences({ time_zone: "UTC" })
  fakeApi({ [route]: problem(500, "internal") })
  await savePreferences({ time_zone: "Asia/Tokyo" })
  expect(agentZone(undefined)).toBe("UTC")
  expect(failed).toHaveBeenCalledOnce()

  fakeApi({ [route]: preferencesRoute() })
  await savePreferences({ time_zone: "Asia/Tokyo" })
  expect(agentZone(undefined)).toBe("Asia/Tokyo")
})
