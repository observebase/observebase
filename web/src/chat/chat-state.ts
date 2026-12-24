import type { RequestSummary } from "@/observebase/queries"

export type SavedObservation = { id: string; title: string }

export function savedObservations(
  turns: readonly RequestSummary[]
): SavedObservation[] {
  const found = new Map<string, string>()
  for (const turn of turns) {
    if (
      turn.result_kind === "observation" &&
      turn.observation_id !== null &&
      turn.observation_title !== null
    ) {
      found.set(turn.observation_id, turn.observation_title)
    }
  }
  return [...found].map(([id, title]) => ({ id, title }))
}

export function deleteObservationLabel(observation: SavedObservation): string {
  return `Also delete the observation "${observation.title}"`
}

function removedText(observations: readonly SavedObservation[]): string {
  const names = joinThings(
    observations.map((observation) => `"${observation.title}"`)
  )
  const [subject, their] =
    observations.length === 1
      ? [`The observation ${names} is`, "its"]
      : [`The observations ${names} are`, "their"]
  return `${subject} deleted for everyone, with ${their} blocks, discussion and published RCA revisions, and this cannot be undone.`
}

export function deleteChatText(
  request: RequestSummary,
  removing: ReadonlySet<string> = new Set()
): string {
  const left = "It moves to Archived, where you can bring it back."
  const removed = savedObservations([request]).filter((observation) =>
    removing.has(observation.id)
  )
  if (removed.length > 0) return `${left} ${removedText(removed)}`
  switch (request.result_kind) {
    case "version":
    case "partial_version":
      return `${left} The dashboard it made stays.`
    case "answer":
      return `${left} The answer comes back with it.`
    case "observation":
      return request.observation_title === null
        ? `${left} The answer stays in its observation, which is not deleted.`
        : `${left} The answer stays in the observation "${request.observation_title}", which is not deleted.`
    case "suggestion":
      return `${left} The panel suggestion stays.`
    case "proposal":
      return `${left} The proposal stays.`
    case "draft":
    case "none":
      return `${left} Nothing else is removed.`
  }
}

function savedThings(
  turns: readonly RequestSummary[],
  removing: ReadonlySet<string>
): string[] {
  const dashboards = new Map<string, string>()
  const observations = new Map<string, string>()
  let suggestions = 0
  let proposals = 0
  for (const turn of turns) {
    switch (turn.result_kind) {
      case "version":
      case "partial_version":
        dashboards.set(
          turn.dashboard_id ?? turn.id,
          turn.dashboard_title === null
            ? "a dashboard"
            : `the dashboard "${turn.dashboard_title}"`
        )
        break
      case "observation":
        if (
          turn.observation_id !== null &&
          !removing.has(turn.observation_id)
        ) {
          observations.set(
            turn.observation_id,
            turn.observation_title === null
              ? "an observation"
              : `the observation "${turn.observation_title}"`
          )
        }
        break
      case "suggestion":
        suggestions += 1
        break
      case "proposal":
        proposals += 1
        break
      case "answer":
      case "draft":
      case "none":
        break
    }
  }
  const things = [...dashboards.values(), ...observations.values()]
  if (suggestions > 0) {
    things.push(suggestions === 1 ? "a panel suggestion" : "panel suggestions")
  }
  if (proposals > 0) things.push(proposals === 1 ? "a proposal" : "proposals")
  return things
}

function joinThings(things: readonly string[]): string {
  if (things.length < 2) return things.join("")
  return `${things.slice(0, -1).join(", ")} and ${things[things.length - 1]}`
}

export function deleteTurnsText(
  turns: readonly RequestSummary[],
  removing: ReadonlySet<string> = new Set()
): string {
  const [only] = turns
  if (turns.length === 1 && only !== undefined)
    return deleteChatText(only, removing)
  const left = `All ${turns.length} messages in this chat move to Archived, where you can bring them back.`
  const things = savedThings(turns, removing)
  const removed = savedObservations(turns).filter((observation) =>
    removing.has(observation.id)
  )
  const stays =
    things.length > 0
      ? ` What they saved stays: ${joinThings(things)}.`
      : removed.length === 0
        ? " Nothing else is removed."
        : ""
  return removed.length === 0
    ? `${left}${stays}`
    : `${left}${stays} ${removedText(removed)}`
}

export function titleToEdit(title: string): string {
  return title.replace(/(\.\.\.|\u2026)$/, "")
}

export function alsoRenamed(turns: readonly RequestSummary[]): string | null {
  const [only, ...others] = savedObservations(turns)
  if (only === undefined || others.length > 0) return null
  return `Also renames the observation "${only.title}" when you can edit it.`
}
