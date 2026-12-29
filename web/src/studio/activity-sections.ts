import {
  eventTypeGroups,
  eventTypeLabels,
  wakesAgents,
  type WakingEventType,
} from "@/settings/webhooks/event-types"

export type ActivitySection = {
  key: string
  label: string
  types: WakingEventType[]
}

export function activitySections(
  pinned: readonly WakingEventType[],
  filter: string
): ActivitySection[] {
  const needle = filter.trim().toLowerCase()
  const groups = eventTypeGroups.map((group) => {
    const groupMatches = group.label.toLowerCase().includes(needle)
    return {
      prefix: group.prefix,
      label: group.label,
      types: group.types
        .filter(wakesAgents)
        .filter(
          (type) =>
            groupMatches ||
            type.includes(needle) ||
            eventTypeLabels[type].toLowerCase().includes(needle)
        ),
    }
  })
  const shown = new Set(groups.flatMap((group) => group.types))
  const pinnedTypes = new Set(pinned)
  const chosen = pinned.filter((type) => shown.has(type))
  const sections = groups.map((group) => ({
    key: group.prefix,
    label: group.label,
    types: group.types.filter((type) => !pinnedTypes.has(type)),
  }))
  return [
    { key: "chosen", label: "Chosen", types: chosen },
    ...sections,
  ].filter((section) => section.types.length > 0)
}
