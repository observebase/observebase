import { planSend, type Planned, type Subject } from "@/conversation/send-plan"

import type { RunKind } from "./run-record"

export type EditedRun = { kind: RunKind; dashboardId: string | null }

export function editedRunPlan(
  run: EditedRun,
  prompt: string,
  chatId: string,
  subject: Subject | null,
  clientId: string
): Planned {
  const body = prompt.trim()
  if (body === "") return { error: "Write the request first." }
  if (run.kind === "Revise" && run.dashboardId !== null) {
    return {
      via: "chat.turn",
      input: {
        kind: "revise",
        prompt: body,
        dashboardId: run.dashboardId,
        chatId,
        clientId,
      },
      opens: "same",
    }
  }
  return planSend(
    { kind: "chat", chatId },
    subject,
    { to: "agent", visibleTo: "me" },
    {
      body,
      clientId,
      command: run.kind === "Investigate" ? "investigate" : null,
    }
  )
}
