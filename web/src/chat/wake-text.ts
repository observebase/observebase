import { eventTypeLabel } from "@/settings/webhooks/event-types"

const eventSummary = /^([a-z_]+(?:\.[a-z_]+)+) on (.+)$/s
const quotedTitle = /"(?:[^"\\]|\\.)*"/

export function wakeTrigger(kind: string | null | undefined, text: string) {
  return kind === "event" ? eventTypeLabel(text) : text
}

export function wakeValue(kind: string | null | undefined, value: string) {
  if (kind !== "event") return value
  return quotedTitle.exec(value)?.[0] ?? ""
}

export function wakeSummary(kind: string | null | undefined, text: string) {
  const match = kind === "event" ? eventSummary.exec(text) : null
  const [, type, target] = match ?? []
  if (type === undefined || target === undefined) return text
  const label = eventTypeLabel(type)
  if (label === type) return text
  const title = quotedTitle.exec(target)?.[0]
  return title === undefined ? label : `${label}: ${title}`
}
