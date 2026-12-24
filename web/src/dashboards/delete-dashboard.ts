import { ApiError, loadProblemText } from "@/api/errors"

export type DeleteOutcome = { kind: "gone" } | { kind: "problem"; text: string }

export function deleteDescription(versions: number): string {
  return `It moves to the trash for everyone, with its ${versions} ${versions === 1 ? "version" : "versions"}, comments and agent history, and can be restored until the trash deletes it for good, after 30 days by default.`
}

export function deleteOutcome(error: unknown): DeleteOutcome {
  if (error instanceof ApiError) {
    if (error.status === 404) return { kind: "gone" }
    if (error.code === "dashboard_being_created") {
      return {
        kind: "problem",
        text: "The agent is still creating this dashboard. Try again when it finishes.",
      }
    }
  }
  return { kind: "problem", text: loadProblemText(error) }
}

export function neighbourAfterDelete(
  ids: readonly string[],
  deletedId: string
): string | null {
  const index = ids.indexOf(deletedId)
  if (index === -1) return null
  return ids[index + 1] ?? ids[index - 1] ?? null
}
