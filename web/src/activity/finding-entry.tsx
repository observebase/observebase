import { placeInRecord } from "@/chat/answer-place"
import { RecordedAnswer } from "@/chat/recorded-answer"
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
      <RecordedAnswer
        finding={entry.finding}
        from="from activity"
        runId={entry.finding.agent_request_id}
        at={placeInRecord()}
      />
    </EntryFrame>
  )
}
