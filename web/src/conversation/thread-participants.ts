import { markOf, type Actor, type AuthorMarkModel } from "@/lib/author"

export type Participant = { key: string; mark: AuthorMarkModel; label: string }

function participantOf(actor: Actor): Participant {
  const mark = markOf(actor)
  switch (mark.kind) {
    case "observebase-agent":
      return { key: "observebase-agent", mark, label: "Observer" }
    case "custom-agent":
    case "key-agent":
    case "a2a-agent":
    case "alert-rule":
      return {
        key: `agent:${actor.agent?.kind ?? actor.kind}:${actor.agent?.name ?? actor.id}`,
        mark,
        label: actor.agent?.name ?? actor.name,
      }
    case "client-agent":
    case "claude-agent":
      return {
        key: `agent:${actor.id}:${actor.agent?.name ?? ""}`,
        mark,
        label: actor.label,
      }
    case "person":
      return { key: `user:${actor.id}`, mark, label: actor.name }
  }
}

export function threadParticipantsOf(actors: readonly Actor[]): Participant[] {
  const seen = new Map<string, Participant>()
  for (const actor of actors) {
    const participant = participantOf(actor)
    if (!seen.has(participant.key)) seen.set(participant.key, participant)
  }
  return [...seen.values()]
}

export function participantsLabel(
  participants: readonly Pick<Participant, "label">[]
): string {
  return `In this discussion: ${participants.map((item) => item.label).join(", ")}`
}
