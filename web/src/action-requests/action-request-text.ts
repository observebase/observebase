import type { ProblemTexts } from "@/api/errors"
import type { StatusTone } from "@/components/status-label"
import { failureText } from "@/datasources/mcp-sources/problems"

import type { ActionRequest } from "./queries"

type State = ActionRequest["state"]

export const stateViews: Record<State, { tone: StatusTone; label: string }> = {
  waiting: { tone: "warning", label: "Waiting for approval" },
  running: { tone: "running", label: "Running" },
  succeeded: { tone: "ok", label: "Done" },
  failed: { tone: "critical", label: "Failed" },
  unknown: { tone: "warning", label: "No answer" },
  rejected: { tone: "none", label: "Rejected" },
  expired: { tone: "none", label: "Expired" },
}

const actionFailures: Record<string, string> = {
  refused: "The server refused the call, so it did not run",
  tool_error: "The server answered that the call failed",
  server_stopped: "Observebase stopped while the call was running",
}

export function outcomeText({
  state,
  failure,
}: Pick<ActionRequest, "state" | "failure">): string | null {
  switch (state) {
    case "waiting":
      return "Nothing has been sent to the server yet."
    case "running":
      return "The call was approved and is being sent once."
    case "succeeded":
      return null
    case "failed":
      return failure === null
        ? "The call failed."
        : `${actionFailures[failure] ?? failureText(failure)}.`
    case "unknown":
      return "The call was sent and no answer came back, so it may have run. Check the system it acts on. Observebase never sends it again."
    case "rejected":
    case "expired":
      return "Nothing was sent to the server."
  }
}

export const decisionProblems: ProblemTexts = {
  codes: {
    invalid_transition: "Someone already decided this request, or it expired.",
    action_changed:
      "This request is not the one you were shown. Read it again before you decide.",
    action_stale:
      "The source or the tool changed since this was requested, so it cannot run. Reject it and ask the agent for a new request.",
    forbidden: "You cannot decide this request.",
  },
  notFound: "This request does not exist or you cannot see it.",
}
