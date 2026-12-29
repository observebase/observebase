import type { BriefReason } from "../protocol"

export type Reason = "" | BriefReason | "no_result"

const seedSentences: Record<Exclude<Reason, "">, string> = {
  restart: "The server restarted while you worked.",
  output_limit:
    "Your last answer was cut off at the output limit. Save one panel per call, and check only what that panel needs.",
  pending:
    "You answered without a tool call, but the build has fewer panels than you planned. Add the rest one per save, or resend planned_panels with the number you built, then finish.",
  call_timeout:
    "Your last call ran past the time limit for one model call. Keep each answer short: save one panel per call, and check only what that panel needs.",
  continue:
    "Your earlier run stopped before it finished, and the user asked you to continue it from the build above.",
  draft:
    "The build above holds your user's unsaved changes from their earlier requests on this dashboard. Keep those changes, make the change they ask for now on top of them, and do not undo or redo the earlier ones.",
  renewed:
    "Your session was renewed to keep it short; the build above holds every panel you saved.",
  conflict:
    "Someone saved a new version while you worked; your build was discarded. Make the change again on the dashboard above.",
  no_finding:
    "You answered without a tool call. Call save_answer now with your answer and the evidence you checked; your text alone is not saved. If you made something the user asked for, the finding names it and links it.",
  no_result:
    "You answered without a tool call, and your text is not shown to anyone. Call save_result now, once for each source, with the best query you ran on it. A query that found nothing is saved too.",
  no_answer:
    "Your answer is not kept once the run ends. Call save_answer with it, or save a panel. If you made something the user asked for, the finding names it and links it.",
  saved:
    "Your earlier session was lost after it saved the version above. The dashboard is done: do not save it again. Do only what the request still asks for, such as a message or a link, and check first that it is not there already. If nothing is left, answer with one short sentence and no tool call.",
  answered:
    "You stopped to ask the user a question, and your earlier conversation could not be kept. The question and what came of it are above; go on from there with what you found so far. Time passed while you waited, so read fresh data where the answer depends on what is true now.",
}

const continueWithoutBuild =
  "Your earlier run stopped before it finished, and the user asked you to continue it with what you found so far."

function sentenceOf(reason: Reason): string {
  return reason === "" ? "" : seedSentences[reason]
}

function heading(reason: Reason): string {
  return reason === "renewed" ||
    reason === "output_limit" ||
    reason === "call_timeout" ||
    reason === "pending"
    ? "Why your conversation was shortened: "
    : "Why this is a new session: "
}

export type Seed = {
  progress: { panels: number; planned_panels: number } | null
  reason: Reason
  note: string
}

function continueNote(note: string): string {
  return note === "" ? "" : "The user's note for this run: " + note + "\n"
}

export function buildSection(sd: Seed): string {
  const p = sd.progress ?? { panels: 0, planned_panels: 0 }
  let out = "\n<build>\n"
  out +=
    "You are building this dashboard. Your saves so far are in the build above; do not redo them.\n"
  out +=
    p.planned_panels > 0
      ? `Panels built: ${p.panels} of ${p.planned_panels}.\n`
      : `The build holds ${p.panels} panels.\n`
  const sentence = sentenceOf(sd.reason)
  if (sentence !== "") {
    out += heading(sd.reason) + sentence + "\n"
  }
  out += continueNote(sd.note)
  out +=
    "Continue with the next panel, one panel per save, and set finish: true on the last one. If nothing is missing, answer with one short sentence and no tool call.\n"
  return out + "</build>"
}

export function seedNote(sd: Seed): string {
  let out = ""
  const sentence =
    sd.reason === "continue" ? continueWithoutBuild : sentenceOf(sd.reason)
  if (sentence !== "") {
    out += "\n" + heading(sd.reason) + sentence
  }
  if (sd.note !== "") {
    out += "\n" + continueNote(sd.note)
  }
  return out
}
