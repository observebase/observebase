import { SavedAnswerCard } from "@/answers/saved-answer-card"
import { actingLine, markOf } from "@/lib/author"

import { EntryFrame } from "./entry-frame"
import type { TimelineEntry } from "./timeline-model"

type Props = {
  entry: Extract<TimelineEntry, { kind: "finding" }>
}

export function FindingEntry({ entry }: Props) {
  return (
    <EntryFrame
      avatar={markOf(entry.finding.actor)}
      who={entry.finding.actor.label}
      acting={actingLine(entry.finding.actor)}
      verb="found"
      at={entry.at}
    >
      <SavedAnswerCard finding={entry.finding} showOpenLink />
    </EntryFrame>
  )
}
