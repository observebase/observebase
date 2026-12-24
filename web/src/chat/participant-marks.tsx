import { AuthorMark } from "@/components/author-mark"

import { participantMark } from "./chat-rows"
import type { Chat } from "./chats-queries"

export function ParticipantMarks({
  participants,
}: {
  participants: Chat["participants"]
}) {
  if (participants.length === 0) return null
  const names = participants.map((participant) => participant.name).join(", ")
  return (
    <span
      role="img"
      aria-label={`Wrote here: ${names}`}
      title={names}
      className="inline-flex pl-1"
    >
      {participants.map((participant) => (
        <AuthorMark
          key={`${participant.kind}:${participant.id ?? participant.name}`}
          mark={participantMark(participant)}
          size={20}
          className="-ml-1"
        />
      ))}
    </span>
  )
}
