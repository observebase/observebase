import {
  adoptPreferences,
  settledChanges,
  type PreferenceChange,
  type StoredPreferences,
} from "@/lib/preferences"

const nothingChosen: StoredPreferences = { time_zone: null, model: null }

export function havePreferences(stored: Partial<StoredPreferences> = {}) {
  adoptPreferences({ ...nothingChosen, ...stored }, settledChanges())
}

export function preferencesRoute() {
  let stored = nothingChosen
  return async (request: { body?: unknown } | Request) => {
    const change: unknown =
      request instanceof Request ? await request.clone().json() : request.body
    stored = { ...stored, ...(change as PreferenceChange) }
    return stored
  }
}
