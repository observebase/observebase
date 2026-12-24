import { savePreferences } from "@/api/preferences"
import type { components } from "@/api/schema.gen"
import {
  modelPreference,
  useModelPreference,
  type StoredChoice,
} from "@/lib/preferences"
import { effortName, providerName } from "@/settings/format"
import { useModelCatalogue } from "@/observebase/queries"

type ModelCatalogue = components["schemas"]["ModelCatalogue"]
export type ModelEntry = components["schemas"]["ModelEntry"]

export type ModelChoice = { entry: ModelEntry; effort: string | null }

export type SentChoice = { model?: string; effort?: string }

function effortFor(entry: ModelEntry, wanted: string | null): string | null {
  if (entry.efforts.length === 0) return null
  if (wanted !== null && entry.efforts.includes(wanted)) return wanted
  return entry.default_effort
}

function pickedEntry(
  stored: StoredChoice | null,
  catalogue: ModelCatalogue | undefined
): ModelEntry | undefined {
  if (stored === null) return undefined
  return catalogue?.models.find(
    (entry) => entry.id === stored.model || entry.model === stored.model
  )
}

export function resolveChoice(
  stored: StoredChoice | null,
  catalogue: ModelCatalogue | undefined
): ModelChoice | null {
  const picked = pickedEntry(stored, catalogue)
  const entry =
    picked ??
    catalogue?.models.find((model) => model.id === catalogue.default_model) ??
    catalogue?.models[0]
  if (entry === undefined) return null
  return {
    entry,
    effort: effortFor(
      entry,
      picked === undefined || stored === null ? null : stored.effort
    ),
  }
}

export function choiceText(choice: ModelChoice): string {
  return choice.effort === null
    ? choice.entry.label
    : `${choice.entry.label} · ${effortName(choice.effort)}`
}

export function choiceHidden(catalogue: ModelCatalogue | undefined): boolean {
  const models = catalogue?.models ?? []
  if (models.length === 0) return true
  return models.length === 1 && models[0]?.efforts.length === 0
}

export function sentChoice(
  stored: StoredChoice | null,
  catalogue: ModelCatalogue | undefined
): SentChoice {
  if (stored === null) return {}
  if (catalogue === undefined) {
    return stored.effort === null
      ? { model: stored.model }
      : { model: stored.model, effort: stored.effort }
  }
  const picked = pickedEntry(stored, catalogue)
  if (picked === undefined) return {}
  const effort = effortFor(picked, stored.effort)
  return effort === null ? { model: picked.id } : { model: picked.id, effort }
}

export function withModelChoice<T extends object>(
  input: T,
  sent: SentChoice
): T & SentChoice {
  return { ...input, ...sent }
}

export function choiceAfterModel(
  current: ModelChoice,
  entry: ModelEntry
): StoredChoice {
  return { model: entry.id, effort: effortFor(entry, current.effort) }
}

export function choiceAfterEffort(
  current: ModelChoice,
  effort: string | null
): StoredChoice {
  return { model: current.entry.id, effort }
}

export function providerGroups(
  models: readonly ModelEntry[]
): { provider: string; label: string; models: ModelEntry[] }[] {
  const groups: { provider: string; label: string; models: ModelEntry[] }[] = []
  for (const entry of models) {
    const group = groups.find((one) => one.provider === entry.provider)
    if (group === undefined) {
      groups.push({
        provider: entry.provider,
        label:
          entry.provider_label === ""
            ? providerName(entry.provider)
            : entry.provider_label,
        models: [entry],
      })
    } else {
      group.models.push(entry)
    }
  }
  return groups
}

function save(model: StoredChoice) {
  void savePreferences({ model })
}

export function useModelChoice(): {
  choice: ModelChoice | null
  hidden: boolean
  models: ModelEntry[]
  chooseModel: (entry: ModelEntry) => void
  chooseEffort: (effort: string | null) => void
} {
  const { data: catalogue } = useModelCatalogue()
  const choice = resolveChoice(useModelPreference(), catalogue)
  return {
    choice,
    hidden: choiceHidden(catalogue),
    models: catalogue?.models ?? [],
    chooseModel: (entry) => {
      if (choice !== null) save(choiceAfterModel(choice, entry))
    },
    chooseEffort: (effort) => {
      if (choice !== null) save(choiceAfterEffort(choice, effort))
    },
  }
}

export function useSentChoice(): () => SentChoice {
  const { data: catalogue } = useModelCatalogue()
  return () => sentChoice(modelPreference(), catalogue)
}
