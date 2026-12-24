import { create } from "zustand"

import type { components } from "@/api/schema.gen"

import { displayZone, isZoneChoice, knownZone, namedZone } from "./time"

export type StoredPreferences = components["schemas"]["Preferences"]
export type StoredChoice = NonNullable<StoredPreferences["model"]>
export type PreferenceChange = Partial<StoredPreferences>

const browserTime = "browser"

const usePreferences = create<{
  stored: StoredPreferences
  unsaved: PreferenceChange
}>(() => ({ stored: { time_zone: null, model: null }, unsaved: {} }))

let settled = 0

export function settledChanges(): number {
  return settled
}

export function adoptPreferences(
  stored: StoredPreferences | undefined,
  settledWhenAsked: number
) {
  if (stored === undefined || settledWhenAsked !== settled) return
  usePreferences.setState({ stored })
}

export function showUnsaved(change: PreferenceChange) {
  usePreferences.setState(({ unsaved }) => ({
    unsaved: { ...unsaved, ...change },
  }))
}

export function unsavedChange(): PreferenceChange | null {
  const { unsaved } = usePreferences.getState()
  return Object.keys(unsaved).length === 0 ? null : unsaved
}

export function settleChange(
  sent: PreferenceChange,
  stored?: StoredPreferences
) {
  settled++
  usePreferences.setState((state) => {
    const unsaved = { ...state.unsaved }
    if (unsaved.time_zone === sent.time_zone) delete unsaved.time_zone
    if (unsaved.model === sent.model) delete unsaved.model
    return { stored: stored ?? state.stored, unsaved }
  })
}

type State = ReturnType<typeof usePreferences.getState>

function zoneIn({ stored, unsaved }: State): string {
  const zone =
    unsaved.time_zone === undefined ? stored.time_zone : unsaved.time_zone
  if (zone === "UTC") return "utc"
  return zone !== null && isZoneChoice(zone) ? zone : browserTime
}

function modelIn({ stored, unsaved }: State): StoredChoice | null {
  return unsaved.model === undefined ? stored.model : unsaved.model
}

export function useTimeZone(): string {
  return usePreferences(zoneIn)
}

export function useModelPreference(): StoredChoice | null {
  return usePreferences(modelIn)
}

export function modelPreference(): StoredChoice | null {
  return modelIn(usePreferences.getState())
}

export function storedZone(zone: string): string | null {
  if (zone === browserTime) return null
  return zone === "utc" ? "UTC" : zone
}

export function preferredZone(zone: string): string | undefined {
  return zone === browserTime ? undefined : zone
}

export function preferredDisplayZone(zone: string): string | undefined {
  return displayZone(undefined, preferredZone(zone))
}

export function agentZone(timezone: string | undefined): string {
  return namedZone(timezone ?? zoneIn(usePreferences.getState()))
}

export function askZone(timezone: string | undefined): string | undefined {
  return knownZone(agentZone(timezone))
}
