import * as z from "zod/mini"

import { componentSchemas } from "@/api/schema.zod.gen"

import { pickKey } from "./draft-edit"
import type { CustomAgentDraft } from "./queries"
import type { CreateTrigger } from "./triggers"

type Change = NonNullable<CustomAgentDraft["change"]>
export type ChangeRow = Change["rows"][number]

export type Mark = "+" | "-" | "~"

type ItemStatus = "kept" | "added" | "removed"

export type Item = { key: string; status: ItemStatus }

export type RowValue =
  | { field: "name" | "instructions"; text: string }
  | { field: "reads" | "tools" | "tell"; items: Item[] }
  | { field: "model"; model: string | null; effort: string | null }
  | { field: "budget"; costCapUsd: number | null; monthlyCapUsd: number | null }
  | { field: "trigger"; trigger: CreateTrigger }

const names = z.array(z.string())
const text = z.string()
const reads = z.object({ datasource_uids: names, folder_ids: names })
const tell = z.object({ user_ids: names, team_ids: names })
const model = z.object({
  model: z.nullable(z.string()),
  effort: z.nullable(z.string()),
})
const budget = z.object({
  cost_cap_usd: z.nullable(z.number()),
  monthly_cap_usd: z.nullable(z.number()),
})

export const rowMark: Record<ChangeRow["state"], Mark> = {
  added: "+",
  removed: "-",
  changed: "~",
}

export const rowLabel: Record<ChangeRow["field"], string> = {
  name: "Name",
  instructions: "Instructions",
  reads: "Reads",
  tools: "Tools",
  tell: "Tell",
  model: "Model",
  budget: "Budget",
  trigger: "Wakes on",
}

export function itemsDiff(
  before: readonly string[],
  after: readonly string[]
): Item[] {
  const beforeKeys = new Set(before)
  const afterKeys = new Set(after)
  return [
    ...after.map((key) => ({
      key,
      status: beforeKeys.has(key) ? ("kept" as const) : ("added" as const),
    })),
    ...before
      .filter((key) => !afterKeys.has(key))
      .map((key) => ({ key, status: "removed" as const })),
  ]
}

function readKeys(value: z.infer<typeof reads>): string[] {
  return [
    ...value.datasource_uids.map((uid) => pickKey("datasource", uid)),
    ...value.folder_ids.map((id) => pickKey("folder", id)),
  ]
}

function tellKeys(value: z.infer<typeof tell>): string[] {
  return [
    ...value.user_ids.map((id) => pickKey("user", id)),
    ...value.team_ids.map((id) => pickKey("team", id)),
  ]
}

function parsed<T>(schema: z.ZodMiniType<T>, value: unknown): T | null {
  const result = z.safeParse(schema, value)
  return result.success ? result.data : null
}

export function rowValue(row: ChangeRow): RowValue | null {
  switch (row.field) {
    case "name":
    case "instructions": {
      const after = parsed(text, row.after)
      return after === null ? null : { field: row.field, text: after }
    }
    case "reads": {
      const before = parsed(reads, row.before)
      const after = parsed(reads, row.after)
      if (before === null || after === null) return null
      return {
        field: "reads",
        items: itemsDiff(readKeys(before), readKeys(after)),
      }
    }
    case "tools": {
      const before = parsed(names, row.before)
      const after = parsed(names, row.after)
      if (before === null || after === null) return null
      return { field: "tools", items: itemsDiff(before, after) }
    }
    case "tell": {
      const before = parsed(tell, row.before)
      const after = parsed(tell, row.after)
      if (before === null || after === null) return null
      return {
        field: "tell",
        items: itemsDiff(tellKeys(before), tellKeys(after)),
      }
    }
    case "model": {
      const after = parsed(model, row.after)
      return after === null ? null : { field: "model", ...after }
    }
    case "budget": {
      const after = parsed(budget, row.after)
      return after === null
        ? null
        : {
            field: "budget",
            costCapUsd: after.cost_cap_usd,
            monthlyCapUsd: after.monthly_cap_usd,
          }
    }
    case "trigger": {
      const trigger = parsed(
        componentSchemas.CreateCustomAgentTriggerRequest,
        row.state === "removed" ? row.before : row.after
      )
      return trigger === null ? null : { field: "trigger", trigger }
    }
  }
}

function keptRow(
  field: ChangeRow["field"],
  value: unknown,
  triggerIndex: number | null = null
): ChangeRow {
  return {
    field,
    state: "changed",
    before: value,
    after: value,
    trigger_id: null,
    trigger_index: triggerIndex,
  }
}

export function unchangedRows(
  draft: CustomAgentDraft,
  rows: readonly ChangeRow[]
): ChangeRow[] {
  const moved = new Set(rows.map((row) => row.field))
  const added = new Set(
    rows.flatMap((row) =>
      row.field === "trigger" && row.trigger_index !== null
        ? [row.trigger_index]
        : []
    )
  )
  const fields: [ChangeRow["field"], unknown][] = [
    ["name", draft.name],
    ["instructions", draft.instructions],
    [
      "reads",
      { datasource_uids: draft.datasource_uids, folder_ids: draft.folder_ids },
    ],
    ["tools", draft.tools],
    ["tell", { user_ids: draft.tell_user_ids, team_ids: draft.tell_team_ids }],
    ["model", { model: draft.model, effort: draft.effort }],
    [
      "budget",
      {
        cost_cap_usd: draft.cost_cap_usd,
        monthly_cap_usd: draft.monthly_cap_usd,
      },
    ],
  ]
  return [
    ...fields
      .filter(([field]) => !moved.has(field))
      .map(([field, value]) => keptRow(field, value)),
    ...draft.triggers.flatMap((trigger, index) =>
      added.has(index) ? [] : [keptRow("trigger", trigger, index)]
    ),
  ]
}
