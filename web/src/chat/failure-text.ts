export type FailureText = { meaning: string; next: string }

const retryWithNames =
  "Try again and name the metric, service or table you want."

const texts: Record<string, FailureText> = {
  run_timeout: {
    meaning: "The run reached the server's time limit.",
    next: "Try again with a narrower prompt, or continue the build.",
  },
  call_timeout: {
    meaning: "A model call took too long to answer.",
    next: "Try again.",
  },
  rate_limited: {
    meaning: "The model provider is limiting requests from this server.",
    next: "Wait a minute, then try again.",
  },
  provider_auth: {
    meaning:
      "The model provider refused the server's API key; it may have expired or been revoked.",
    next: "Ask an admin to replace the key, then try again.",
  },
  provider_error: {
    meaning: "The model provider answered with an error.",
    next: "Try again, and ask an admin to check the provider if it keeps failing.",
  },
  output_limit: {
    meaning: "The model's answer was cut off at its output limit.",
    next: "Try again and ask for fewer panels.",
  },
  no_tool_call: {
    meaning: "The agent stopped making progress.",
    next: retryWithNames,
  },
  no_progress: {
    meaning: "The agent stopped making progress.",
    next: retryWithNames,
  },
  nothing_new: {
    meaning: "The run ended because its last reads found nothing new.",
    next: retryWithNames,
  },
  budget_exhausted: {
    meaning: "The run reached the server's cost limit.",
    next: "Save what was built or continue it, or ask an admin about the limit.",
  },
  model_call_limit: {
    meaning: "The run reached the server's limit of model calls.",
    next: "Save what was built or continue it, or ask an admin about the limit.",
  },
  validation_exhausted: {
    meaning: "The agent could not get its queries past the checks.",
    next: retryWithNames,
  },
  restricted_answer: {
    meaning:
      "The run read data only Admins can read, so what it built cannot be saved where users who are not Admins read.",
    next: "Ask again without the audit trail or an Admins-only datasource, or save it in a folder only Admins can read.",
  },
  check_failed: {
    meaning: "The agent could not get its queries past the checks.",
    next: retryWithNames,
  },
  refused: {
    meaning: "The model declined the request.",
    next: "Rephrase the prompt.",
  },
  conflict: {
    meaning: "Someone saved a newer version while the agent worked.",
    next: "Open the dashboard and ask again.",
  },
  canceled: {
    meaning: "The run was canceled.",
    next: "Save what was built, continue it, or try again.",
  },
  question_unanswered: {
    meaning: "Nobody answered the agent's question in 7 days.",
    next: "Ask again.",
  },
  requester_forbidden: {
    meaning: "You no longer have access to this dashboard.",
    next: "Ask an admin for Edit access.",
  },
  requester_gone: {
    meaning: "You no longer have access to this dashboard.",
    next: "Ask an admin for Edit access.",
  },
  agent_deleted: {
    meaning: "The agent was deleted before the run finished.",
    next: "Ask again with another agent.",
  },
  dashboard_deleted: {
    meaning: "The dashboard was deleted before the run finished.",
    next: "Ask again in a new chat.",
  },
  crashed: {
    meaning: "The server stopped while it ran this request.",
    next: "Try again.",
  },
  lease_expired: {
    meaning:
      "The agent stopped responding twice before it finished this request.",
    next: "Try again.",
  },
  agent_unavailable: {
    meaning: "The outside agent did not take this run in time.",
    next: "Check that the agent is connected and asking for work, then try again.",
  },
  agent_off: {
    meaning:
      "An Admin turned the built-in agent off while the run was queued, so it did not start.",
    next: "Ask an Admin to turn it back on in Settings, or ask an outside agent.",
  },
  agent_failed: {
    meaning: "The outside agent said it could not finish the run.",
    next: "Read its message, then try again.",
  },
  a2a_auth_required: {
    meaning:
      "The A2A agent refused this server's credentials or asked for more, so it could not work the run.",
    next: "Ask an Admin to check the agent's credentials in Studio, then try again.",
  },
  call_ceiling: {
    meaning:
      "The investigation used every model call up to its ceiling before it concluded. Its evidence and hypotheses are kept.",
    next: "Continue it, or ask a narrower question.",
  },
  daily_spend_limit: {
    meaning:
      "The daily agent spend limit is reached, so the run did not start.",
    next: "Try again after midnight UTC, or ask an admin to raise the limit.",
  },
  daily_run_limit: {
    meaning:
      "The limit of agent runs for the day is reached, so the run did not start.",
    next: "Try again after midnight UTC, or ask an admin to raise the limit.",
  },
  daily_spend_unread: {
    meaning:
      "The server could not check today's agent limits, so the run did not start.",
    next: "Try again in a minute, and ask an admin to check the server if it keeps failing.",
  },
  too_many_requests: {
    meaning:
      "Your queued follow-up did not start, because too many of your runs were queued or running.",
    next: "Ask it again when one of them ends.",
  },
  no_finding: {
    meaning: "The agent ended without writing an answer.",
    next: "Ask a narrower question, with the service and the time range.",
  },
}

const stepRefusals: Record<string, string> = {
  out_of_scope_datasource:
    "This datasource is outside the scope of this chat, so the agent did not read it. Add it to the scope to let the next run read it.",
}

type RefusedStep = { message: string; code?: string | undefined }

export function stepRefusalText(step: string | RefusedStep): string | null {
  const { message, code } =
    typeof step === "string" ? { message: step, code: undefined } : step
  if (code !== undefined) {
    return Object.hasOwn(stepRefusals, code)
      ? (stepRefusals[code] ?? null)
      : null
  }
  const known = Object.keys(stepRefusals).find((each) => message.includes(each))
  return known === undefined ? null : (stepRefusals[known] ?? null)
}

type FailureLink = { label: string; to: "/settings"; hash: string }

const settingsLink: FailureLink = {
  label: "Open settings",
  to: "/settings",
  hash: "agents-and-models",
}

const adminLinks: Record<string, FailureLink> = {
  daily_spend_limit: settingsLink,
  daily_run_limit: settingsLink,
}

const addedProviderModel = /^prov-[a-z2-7]{8}\//

type KeyHome = "settings" | "environment" | "unknown"

function keyHome(model: string | null | undefined): KeyHome {
  if (model == null) return "unknown"
  return addedProviderModel.test(model) ? "settings" : "environment"
}

export function failureAdminLink(
  code: string | null,
  admin: boolean,
  model?: string | null
): FailureLink | null {
  if (!admin || code === null) return null
  if (code === "provider_auth") {
    return keyHome(model) === "environment" ? null : settingsLink
  }
  if (!Object.hasOwn(adminLinks, code)) return null
  return adminLinks[code] ?? null
}

const keyPlaces: Record<KeyHome, string> = {
  settings: "Settings > Agents and models",
  environment: "the server's OBSERVEBASE_LLM_* environment",
  unknown:
    "Settings > Agents and models, or the server's OBSERVEBASE_LLM_* environment",
}

function replaceKeyText(admin: boolean, model: string | null | undefined) {
  const where = keyPlaces[keyHome(model)]
  return admin
    ? `Replace the key in ${where}, then try again.`
    : `Ask an admin to replace the key in ${where}, then try again.`
}

const withoutBuild: Record<string, string> = {
  run_timeout: "Try again with a narrower prompt.",
  budget_exhausted: "Ask an admin about the limit, or try again.",
  model_call_limit: "Ask an admin about the limit, or try again.",
  canceled: "Try again.",
}

export function failureText(
  code: string | null,
  buildLeft = true
): FailureText | null {
  const text =
    code !== null && Object.hasOwn(texts, code) ? texts[code] : undefined
  if (code === null || text === undefined) return null
  const next = Object.hasOwn(withoutBuild, code)
    ? withoutBuild[code]
    : undefined
  if (buildLeft || next === undefined) return text
  return { ...text, next }
}

const modelCauses: Record<string, string> = {
  rate_limited: "rate limited by the provider",
  provider_error: "the provider answered with an error",
  call_timeout: "the call took too long",
}

const afterStep = new Set([
  "run_timeout",
  "output_limit",
  "no_tool_call",
  "no_progress",
  "nothing_new",
  "validation_exhausted",
  "check_failed",
  "budget_exhausted",
  "model_call_limit",
  "crashed",
  "lease_expired",
])

const stageNames = {
  orient: "Orient",
  hypothesize: "Hypothesize",
  test: "Test",
  conclude: "Conclude",
}

export type Ceiling = {
  calls: number | null
  stage: keyof typeof stageNames | null
  open: readonly string[]
  evidence: number | null
}

export type FailureFacts = {
  code: string | null
  steps: number | null
  lastStepFailed: boolean
  keepsEvidence: boolean
  buildLeft: boolean
  admin: boolean
  ceiling: Ceiling | null
  spendLimitUsd?: number | null | undefined
  model?: string | null | undefined
}

function listed(names: readonly string[]): string {
  if (names.length <= 1) return names.join("")
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`
}

function ceilingText(ceiling: Ceiling | null): string {
  const where =
    ceiling?.calls == null
      ? "Stopped at its call ceiling"
      : `Stopped at the ${ceiling.calls}-call ceiling`
  const stage = ceiling?.stage == null ? "" : ` in ${stageNames[ceiling.stage]}`
  const kept: string[] = []
  const open = ceiling?.open ?? []
  if (open.length > 0) {
    kept.push(`${listed(open)} ${open.length === 1 ? "is" : "are"} still open`)
  }
  if (ceiling?.evidence != null && ceiling.evidence > 0) {
    kept.push(
      ceiling.evidence === 1
        ? "1 piece of evidence is kept"
        : `${ceiling.evidence} pieces of evidence are kept`
    )
  }
  const rest =
    kept.length === 0
      ? "Its evidence and hypotheses are kept."
      : `${kept.join("; ")}.`
  return `${where}${stage}. ${rest}`
}

const dollars = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
})

function spendText(admin: boolean, limitUsd: number | null): string {
  if (!admin) {
    return "The daily agent spend limit is reached. An admin can raise it in Settings, or try again after midnight UTC."
  }
  const limit = limitUsd === null ? "" : ` (${dollars.format(limitUsd)})`
  return `The daily agent spend limit${limit} is reached. An admin can raise it in Settings.`
}

function runLimitText(admin: boolean): string {
  return admin
    ? "The limit of agent runs for the day is reached. An admin can raise it in Settings."
    : "The limit of agent runs for the day is reached. An admin can raise it in Settings, or try again after midnight UTC."
}

export type FailureSentence = { where: string; next: string }

export function failureSentence(facts: FailureFacts): FailureSentence | null {
  const { code, steps } = facts
  if (code === "call_ceiling") {
    return { where: ceilingText(facts.ceiling), next: "" }
  }
  if (code === "daily_spend_limit")
    return {
      where: spendText(facts.admin, facts.spendLimitUsd ?? null),
      next: "",
    }
  if (code === "daily_run_limit") {
    return { where: runLimitText(facts.admin), next: "" }
  }
  const text = failureText(code, facts.buildLeft)
  if (code === null || text === null) return null
  if (code === "provider_auth") {
    return {
      where: text.meaning,
      next: replaceKeyText(facts.admin, facts.model),
    }
  }
  const next = facts.keepsEvidence ? "Evidence so far is kept." : text.next
  const cause = Object.hasOwn(modelCauses, code) ? modelCauses[code] : undefined
  if (steps !== null && cause !== undefined) {
    const step = facts.lastStepFailed && steps > 0 ? steps : steps + 1
    return {
      where: `The model returned an error at step ${step} (${cause}).`,
      next,
    }
  }
  if (steps !== null && steps > 0 && afterStep.has(code)) {
    return {
      where: `${text.meaning.replace(/\.$/, "")} after step ${steps}.`,
      next,
    }
  }
  return { where: text.meaning, next }
}
