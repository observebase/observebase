export type AnswerFacts = {
  proposalId: string | null
  revises: string | null
  savedDashboardId: string | null
  observationId: string | null
  discussedId: string | null
  canSave: boolean
}

export type AnswerButton =
  | { kind: "proposal"; proposalId: string }
  | { kind: "revise"; dashboardId: string }
  | { kind: "dashboard"; dashboardId: string }
  | { kind: "save" }
  | { kind: "saved"; observationId: string }

const mostButtons = 2

function observationButton({
  observationId,
  discussedId,
  canSave,
}: AnswerFacts): AnswerButton | null {
  if (observationId === null) return canSave ? { kind: "save" } : null
  return observationId === discussedId ? null : { kind: "saved", observationId }
}

export function answerButtons(facts: AnswerFacts): AnswerButton[] {
  const { proposalId, revises, savedDashboardId } = facts
  const wanted: (AnswerButton | null)[] = [
    proposalId === null ? null : { kind: "proposal", proposalId },
    revises === null ? null : { kind: "revise", dashboardId: revises },
    savedDashboardId === null
      ? null
      : { kind: "dashboard", dashboardId: savedDashboardId },
    observationButton(facts),
  ]
  return wanted.filter((button) => button !== null).slice(0, mostButtons)
}
