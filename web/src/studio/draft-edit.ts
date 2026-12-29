import type { EditCustomAgentDraft, CustomAgentDraft } from "./queries"
import type { CreateTrigger } from "./triggers"

type Model = { id: string; label: string }

export const serverDefaultModel = "Server default"

export function pickKey(kind: string, id: string): string {
  return `${kind}:${id}`
}

function idsOf(keys: readonly string[], kind: string): string[] {
  const prefix = `${kind}:`
  return keys
    .filter((key) => key.startsWith(prefix))
    .map((key) => key.slice(prefix.length))
}

export function readsOf(draft: CustomAgentDraft): string[] {
  return [
    ...draft.datasource_uids.map((uid) => pickKey("datasource", uid)),
    ...draft.folder_ids.map((id) => pickKey("folder", id)),
  ]
}

export function readsEdit(keys: readonly string[]): EditCustomAgentDraft {
  return {
    datasource_uids: idsOf(keys, "datasource"),
    folder_ids: idsOf(keys, "folder"),
  }
}

export function tellOf(draft: CustomAgentDraft): string[] {
  return [
    ...draft.tell_user_ids.map((id) => pickKey("user", id)),
    ...draft.tell_team_ids.map((id) => pickKey("team", id)),
  ]
}

export function tellEdit(keys: readonly string[]): EditCustomAgentDraft {
  return {
    tell_user_ids: idsOf(keys, "user"),
    tell_team_ids: idsOf(keys, "team"),
  }
}

export function sameKeys(a: readonly string[], b: readonly string[]): boolean {
  const known = new Set(b)
  return a.length === b.length && a.every((key) => known.has(key))
}

const maxCostCapUsd = 10000
const maxMonthlyCapUsd = 100000

function limitOf(text: string, most: number): number | null | undefined {
  if (text.trim() === "") return null
  const value = Number(text)
  return Number.isFinite(value) && value > 0 && value <= most
    ? value
    : undefined
}

export function budgetEdit(
  perRun: string,
  perMonth: string
): { edit: EditCustomAgentDraft } | { problem: string } {
  const run = limitOf(perRun, maxCostCapUsd)
  if (run === undefined) {
    return {
      problem: `The budget per run is more than $0 and at most $${maxCostCapUsd}. Leave it empty for no limit.`,
    }
  }
  const month = limitOf(perMonth, maxMonthlyCapUsd)
  if (month === undefined) {
    return {
      problem: `The budget per month is more than $0 and at most $${maxMonthlyCapUsd}. Leave it empty for no limit.`,
    }
  }
  if (run !== null && month !== null && run > month) {
    return {
      problem: "The budget per run cannot be more than the budget per month.",
    }
  }
  return { edit: { cost_cap_usd: run, monthly_cap_usd: month } }
}

export function modelEdit(model: string, effort: string): EditCustomAgentDraft {
  return { model, effort: model === "" ? "" : effort }
}

function capitalized(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function modelText(
  draft: Pick<CustomAgentDraft, "model" | "effort">,
  models: readonly Model[]
): string {
  if (draft.model === null) return serverDefaultModel
  const label = models.find((model) => model.id === draft.model)?.label
  const name = label ?? draft.model
  return draft.effort === null || draft.effort === ""
    ? name
    : `${name} · ${capitalized(draft.effort)}`
}

export function triggerEdit(
  triggers: readonly CreateTrigger[],
  index: number,
  next: CreateTrigger
): EditCustomAgentDraft {
  return { triggers: triggers.map((t, i) => (i === index ? next : t)) }
}

export function draftStatus(
  draft: Pick<CustomAgentDraft, "number" | "edited_by">
): string {
  return `Draft ${draft.number}${draft.edited_by === undefined ? "" : " · edited by you"} · not saved`
}
