import type { components } from "@/api/schema.gen"

import type { EvidenceItem } from "./claims-model"

type Finding = components["schemas"]["Finding"]
type Pin = components["schemas"]["EvidencePin"]

export function pinsOf(
  pins: readonly Pin[],
  requestId: string,
  evidenceId?: string
): Pin[] {
  return pins.filter(
    (pin) =>
      pin.request_id === requestId &&
      (evidenceId === undefined || pin.evidence_id === evidenceId)
  )
}

export function latestPin(pins: readonly Pin[], requestId: string): Pin | null {
  return pinsOf(pins, requestId).at(-1) ?? null
}

export function pinDay(iso: string, now: Date, zone?: string): string {
  const at = new Date(iso)
  const options: Intl.DateTimeFormatOptions = {
    day: "numeric",
    month: "short",
    ...(zone === undefined ? {} : { timeZone: zone }),
  }
  const year = new Intl.DateTimeFormat("en-GB", {
    year: "numeric",
    ...(zone === undefined ? {} : { timeZone: zone }),
  })
  const sameYear = year.format(at) === year.format(now)
  return new Intl.DateTimeFormat("en-GB", {
    ...options,
    ...(sameYear ? {} : { year: "numeric" }),
  }).format(at)
}

export function pinnedLabel(pin: Pin, items: readonly EvidenceItem[]): string {
  return items.find((item) => item.id === pin.evidence_id)?.label ?? "Evidence"
}

export function leadEvidence(
  finding: Pick<Finding, "causes">,
  items: readonly EvidenceItem[]
): EvidenceItem | null {
  if (items.length === 1) return items[0] ?? null
  const cited = (finding.causes ?? []).flatMap(
    (cause) => cause.evidence.panels
  )[0]
  return items.find((item) => item.id === cited) ?? null
}

export type PinnedEntry = {
  pin: Pin
  item: EvidenceItem | null
}

export function pinnedEntries(
  pins: readonly Pin[],
  itemsOf: (requestId: string) => readonly EvidenceItem[] | undefined
): PinnedEntry[] {
  return [...pins].reverse().map((pin) => ({
    pin,
    item:
      itemsOf(pin.request_id)?.find((item) => item.id === pin.evidence_id) ??
      null,
  }))
}
