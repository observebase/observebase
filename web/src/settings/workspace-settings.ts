import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { type ProblemTexts, unwrap } from "@/api/errors"
import {
  instanceKeys,
  meKeys,
  myWorkspaceKeys,
  workspaceSettingsKeys,
} from "@/api/keys"
import type { paths } from "@/api/schema.gen"

export type WorkspaceSettings =
  paths["/workspace/settings"]["get"]["responses"][200]["content"]["application/json"]

export type SettingEntry = WorkspaceSettings["settings"][number]
type SettingKey = SettingEntry["key"]

export function workspaceSettingsQuery() {
  return queryOptions({
    queryKey: workspaceSettingsKeys.detail(),
    queryFn: ({ signal }) =>
      api.GET("/workspace/settings", { signal }).then(unwrap),
  })
}

export type SettingsChange = {
  name: string | null
  settings: Record<string, string | null>
}

export function useSaveWorkspaceSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (change: SettingsChange) => {
      if (Object.keys(change.settings).length > 0) {
        await api
          .PATCH("/workspace/settings", { body: { settings: change.settings } })
          .then(unwrap)
      }
      if (change.name !== null) {
        await api
          .PATCH("/workspace", { body: { name: change.name } })
          .then(unwrap)
      }
    },
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: workspaceSettingsKeys.detail(),
        }),
        queryClient.invalidateQueries({ queryKey: instanceKeys.info() }),
        queryClient.invalidateQueries({ queryKey: meKeys.current() }),
        queryClient.invalidateQueries({ queryKey: myWorkspaceKeys.list() }),
      ]),
  })
}

export const workspaceSettingsProblems: ProblemTexts = {
  codes: {
    set_by_environment: "That setting is set by the server. Change it there.",
    over_limit: "The daily spend is above the limit set for this workspace.",
  },
}

export type FieldId =
  "name" | "retention" | "dailySpend" | "runSpend" | "modelCalls" | "runTimeout"

export type Form = Record<FieldId, string>

export type FieldState = {
  value: string
  locked: boolean
  environment: string | null
}

const settingKeys: Record<Exclude<FieldId, "name">, SettingKey> = {
  retention: "activity_retention",
  dailySpend: "agent_daily_max_cost_usd",
  runSpend: "agent_run_max_cost_usd",
  modelCalls: "agent_run_max_model_calls",
  runTimeout: "agent_run_timeout",
}

const fieldIds: readonly FieldId[] = [
  "name",
  "retention",
  "dailySpend",
  "runSpend",
  "modelCalls",
  "runTimeout",
]

export type FormPart = "general" | "agents" | "runs"

export const partFields: Record<FormPart, readonly FieldId[]> = {
  general: ["name", "retention"],
  agents: ["dailySpend", "runSpend", "modelCalls", "runTimeout"],
  runs: ["runTimeout"],
}

const modelCallsRange = { min: 20, max: 2000 }
const retentionDaysRange = { min: 1, max: 3650 }
const runSpendCeiling = 10000
const dailySpendCeiling = 1000000

const secondsOf: Record<string, number> = { h: 3600, m: 60, s: 1 }

export function durationSeconds(text: string): number | null {
  const value = text.trim()
  if (value === "0") return 0
  const parts = [...value.matchAll(/(\d+(?:\.\d+)?)(h|m|s)/g)]
  if (parts.length === 0 || parts.map((part) => part[0]).join("") !== value) {
    return null
  }
  return parts.reduce(
    (total, [, amount, unit]) =>
      total + Number(amount) * (secondsOf[unit ?? "s"] ?? 0),
    0
  )
}

function wholeUnits(text: string, seconds: number): string | null {
  const total = durationSeconds(text)
  if (total === null || total % seconds !== 0) return null
  return String(total / seconds)
}

function shownValue(
  id: Exclude<FieldId, "name">,
  value: string
): string | null {
  switch (id) {
    case "retention":
      return wholeUnits(value, 86400)
    case "runTimeout": {
      const minutes = wholeUnits(value, 60)
      return minutes === "0" ? "" : minutes
    }
    default:
      return value === "0" ? "" : value
  }
}

function fieldOf(workspace: WorkspaceSettings, id: FieldId): FieldState {
  if (id === "name") {
    return { value: workspace.name, locked: false, environment: null }
  }
  const entry = workspace.settings.find(
    (candidate) => candidate.key === settingKeys[id]
  )
  if (entry === undefined) return { value: "", locked: true, environment: null }
  const fromEnvironment = entry.source === "environment"
  const shown = shownValue(id, entry.value)
  return {
    value: shown ?? entry.value,
    locked: fromEnvironment || shown === null,
    environment: fromEnvironment ? entry.environment : null,
  }
}

export function fieldsOf(
  workspace: WorkspaceSettings
): Record<FieldId, FieldState> {
  return {
    name: fieldOf(workspace, "name"),
    retention: fieldOf(workspace, "retention"),
    dailySpend: fieldOf(workspace, "dailySpend"),
    runSpend: fieldOf(workspace, "runSpend"),
    modelCalls: fieldOf(workspace, "modelCalls"),
    runTimeout: fieldOf(workspace, "runTimeout"),
  }
}

export function formOf(workspace: WorkspaceSettings): Form {
  const fields = fieldsOf(workspace)
  return {
    name: fields.name.value,
    retention: fields.retention.value,
    dailySpend: fields.dailySpend.value,
    runSpend: fields.runSpend.value,
    modelCalls: fields.modelCalls.value,
    runTimeout: fields.runTimeout.value,
  }
}

function isWhole(text: string): boolean {
  return /^\d+$/.test(text)
}

function isAmount(text: string): boolean {
  return /^\d+(\.\d+)?$/.test(text)
}

function fieldProblem(
  workspace: WorkspaceSettings,
  id: FieldId,
  raw: string
): string | null {
  const text = raw.trim()
  if (id === "name") {
    if (text === "") return "Enter a name."
    return text.length > 80 ? "Use at most 80 characters." : null
  }
  if (text === "") return null
  switch (id) {
    case "retention":
      return isWhole(text) &&
        Number(text) >= retentionDaysRange.min &&
        Number(text) <= retentionDaysRange.max
        ? null
        : `Enter whole days from ${retentionDaysRange.min} to ${retentionDaysRange.max}.`
    case "dailySpend": {
      if (!isAmount(text) || Number(text) > dailySpendCeiling) {
        return "Enter an amount in dollars, like 50 or 2.5."
      }
      const cap = workspace.limits.daily_spend_usd
      return cap > 0 && Number(text) > cap
        ? `At most $${cap}, the daily spend limit set for this workspace.`
        : null
    }
    case "runSpend":
      return isAmount(text) && Number(text) <= runSpendCeiling
        ? null
        : "Enter an amount in dollars, like 2 or 0.5."
    case "modelCalls":
      return isWhole(text) &&
        Number(text) >= modelCallsRange.min &&
        Number(text) <= modelCallsRange.max
        ? null
        : `Enter a whole number from ${modelCallsRange.min} to ${modelCallsRange.max}.`
    case "runTimeout":
      return isWhole(text) && Number(text) >= 1
        ? null
        : "Enter whole minutes, at least 1."
  }
}

export function problemsOf(
  workspace: WorkspaceSettings,
  form: Form,
  ids: readonly FieldId[] = fieldIds
): Partial<Record<FieldId, string>> {
  const fields = fieldsOf(workspace)
  const out: Partial<Record<FieldId, string>> = {}
  for (const id of ids) {
    if (fields[id].locked) continue
    const problem = fieldProblem(workspace, id, form[id])
    if (problem !== null) out[id] = problem
  }
  return out
}

function wireValue(id: Exclude<FieldId, "name">, text: string): string | null {
  if (text === "") return null
  switch (id) {
    case "retention":
      return `${Number(text) * 24}h`
    case "runTimeout":
      return `${Number(text)}m`
    default:
      return text
  }
}

export function changeOf(
  workspace: WorkspaceSettings,
  form: Form,
  ids: readonly FieldId[] = fieldIds
): SettingsChange | null {
  const fields = fieldsOf(workspace)
  const settings: Record<string, string | null> = {}
  let name: string | null = null
  for (const id of ids) {
    const field = fields[id]
    const text = form[id].trim()
    if (field.locked || text === field.value.trim()) continue
    if (id === "name") name = text
    else settings[settingKeys[id]] = wireValue(id, text)
  }
  return name === null && Object.keys(settings).length === 0
    ? null
    : { name, settings }
}
