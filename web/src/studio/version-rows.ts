import * as z from "zod/mini"

import { componentSchemas } from "@/api/schema.zod.gen"

import { itemsDiff, type Mark } from "./change-rows"
import { modelText } from "./draft-edit"
import type { CustomAgentVersion } from "./queries"
import { limitText } from "./state"
import { kindText, triggerSentence } from "./trigger-text"

type Definition = NonNullable<CustomAgentVersion["after"]>
type DefinitionTrigger = Definition["triggers"][number]

export type VersionRow = { mark: Mark; text: string }

export type Names = {
  datasource: (uid: string) => string
  folder: (id: string) => string
  user: (id: string) => string
  team: (id: string) => string
  models: readonly { id: string; label: string }[]
}

function triggerText(trigger: DefinitionTrigger, names: Names): string {
  const request = z.safeParse(
    componentSchemas.CreateCustomAgentTriggerRequest,
    {
      kind: trigger.kind,
      [trigger.kind]: trigger.filter,
    }
  )
  return request.success
    ? triggerSentence(request.data, names.folder)
    : kindText[trigger.kind]
}

function listRows(
  field: string,
  before: readonly string[],
  after: readonly string[],
  label: (key: string) => string
): VersionRow[] {
  return itemsDiff(before, after).flatMap((item) =>
    item.status === "kept"
      ? []
      : [
          {
            mark: item.status === "added" ? ("+" as const) : ("-" as const),
            text: `${field}: ${label(item.key)}`,
          },
        ]
  )
}

function keyed(kind: string, ids: readonly string[]): string[] {
  return ids.map((id) => `${kind}:${id}`)
}

function keyLabel(
  kinds: Record<string, (id: string) => string>
): (key: string) => string {
  return (key) => {
    const at = key.indexOf(":")
    return kinds[key.slice(0, at)]?.(key.slice(at + 1)) ?? key
  }
}

export function versionRows(
  before: Definition,
  after: Definition,
  names: Names
): VersionRow[] {
  const rows: VersionRow[] = []
  if (before.name !== after.name) {
    rows.push({ mark: "~", text: `Name: ${before.name} to ${after.name}` })
  }
  if (before.instructions !== after.instructions) {
    rows.push({ mark: "~", text: "Instructions changed" })
  }
  rows.push(
    ...listRows(
      "Reads",
      [
        ...keyed("datasource", before.datasource_uids),
        ...keyed("folder", before.folder_ids),
      ],
      [
        ...keyed("datasource", after.datasource_uids),
        ...keyed("folder", after.folder_ids),
      ],
      keyLabel({ datasource: names.datasource, folder: names.folder })
    ),
    ...listRows("Tools", before.tools, after.tools, (key) => key),
    ...listRows(
      "Tell",
      [
        ...keyed("user", before.tell_user_ids),
        ...keyed("team", before.tell_team_ids),
      ],
      [
        ...keyed("user", after.tell_user_ids),
        ...keyed("team", after.tell_team_ids),
      ],
      keyLabel({ user: names.user, team: names.team })
    )
  )
  if (before.model !== after.model || before.effort !== after.effort) {
    rows.push({
      mark: "~",
      text: `Model: ${modelText(before, names.models)} to ${modelText(after, names.models)}`,
    })
  }
  if (before.cost_cap_usd !== after.cost_cap_usd) {
    rows.push({
      mark: "~",
      text: `Budget per run: ${limitText(before.cost_cap_usd)} to ${limitText(after.cost_cap_usd)}`,
    })
  }
  if (before.monthly_cap_usd !== after.monthly_cap_usd) {
    rows.push({
      mark: "~",
      text: `Budget per month: ${limitText(before.monthly_cap_usd)} to ${limitText(after.monthly_cap_usd)}`,
    })
  }
  const had = new Set(before.triggers.map((trigger) => trigger.id))
  const has = new Set(after.triggers.map((trigger) => trigger.id))
  for (const trigger of after.triggers) {
    if (!had.has(trigger.id)) {
      rows.push({ mark: "+", text: `Wakes on: ${triggerText(trigger, names)}` })
    }
  }
  for (const trigger of before.triggers) {
    if (!has.has(trigger.id)) {
      rows.push({ mark: "-", text: `Wakes on: ${triggerText(trigger, names)}` })
    }
  }
  return rows
}
