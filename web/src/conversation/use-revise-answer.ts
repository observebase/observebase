import { ApiError, problemText, type ProblemTexts } from "@/api/errors"

import { starterNote } from "@/dashboards/permissions"
import type { Place } from "./delivery"
import { planRevise, type Subject } from "./send-plan"
import { useDeliver, type SentResult } from "./use-composer"

type RevisionAsked = boolean | string

const reviseProblems: ProblemTexts = {
  codes: { provisioned: starterNote },
  fallback: "The change could not be asked for. Try again.",
}

export function useReviseAnswer({
  subject,
  place,
  revised,
  answerId,
  onSent,
}: {
  subject: Subject | null
  place: Place
  revised: Subject | null
  answerId: string
  onSent?: (sent: SentResult) => Promise<void>
}) {
  const { deliver, pending } = useDeliver(subject)

  async function revise(): Promise<RevisionAsked> {
    const plan = planRevise(place, revised, answerId, crypto.randomUUID())
    if ("error" in plan) return plan.error || problemText(null, reviseProblems)
    let sent: SentResult
    try {
      sent = await deliver(plan)
    } catch (error) {
      if (error instanceof ApiError && error.code === "already_applied") {
        return true
      }
      return problemText(error, reviseProblems)
    }
    await onSent?.(sent)
    return true
  }

  return { revise, pending }
}
