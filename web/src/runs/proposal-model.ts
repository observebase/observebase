import type { components } from "@/api/schema.gen"

type Proposal = components["schemas"]["Proposal"]

function waitingName(proposal: Pick<Proposal, "waiting_for">): string {
  const user = proposal.waiting_for?.user ?? null
  return user === null ? "an editor" : user.name
}

export function waitingStatus(
  proposal: Pick<Proposal, "state" | "waiting_for">
): string | null {
  if (proposal.state !== "open" || proposal.waiting_for?.kind !== "editors") {
    return null
  }
  return `Waiting for ${waitingName(proposal)}`
}

export function applyLabel(proposal: Pick<Proposal, "target_version">): string {
  return proposal.target_version === null
    ? "Apply"
    : `Apply as version ${proposal.target_version}`
}

export type ApplyState =
  | { kind: "apply"; label: string }
  | { kind: "review" }
  | { kind: "closed"; text: string }

export function applyState(
  proposal: Pick<
    Proposal,
    | "state"
    | "merged_version"
    | "allowed_actions"
    | "target_version"
    | "mergeability"
  >
): ApplyState {
  switch (proposal.state) {
    case "merged":
      return {
        kind: "closed",
        text:
          proposal.merged_version === null
            ? "Applied"
            : `Applied as version ${proposal.merged_version}`,
      }
    case "discarded":
      return { kind: "closed", text: "Discarded" }
    case "open":
      if (!proposal.allowed_actions.includes("merge")) {
        return { kind: "closed", text: "Waiting for an Editor" }
      }
      return applyHint(proposal) === null
        ? { kind: "apply", label: applyLabel(proposal) }
        : { kind: "review" }
  }
}

export function applyHint(
  proposal: Pick<Proposal, "mergeability">
): string | null {
  switch (proposal.mergeability) {
    case "behind_conflicting":
      return "The dashboard changed since this proposal. Open the proposal to choose what to keep."
    case "blocked":
      return "The dashboard changed in a way this proposal cannot merge onto. Ask for the change again."
    default:
      return null
  }
}
