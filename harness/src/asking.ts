import { escapeTags } from "./brief/runinput"
import type { RunTools } from "./mcp"
import type { BriefAnswer, ModelSettings, RunBrief } from "./protocol"
import { packConversation, unpackConversation } from "./session/saved"
import type { Session, ToolCall, ToolResult } from "./session/types"

export const askPersonTool = "ask_person"

type Asked = RunBrief["request"]["questions"][number]

export const timePassedNote =
  "Time passed while you waited, so read fresh data where the answer depends on what is true now."
const withdrawnNote =
  "Nobody answered: the question was withdrawn. Go on without the answer, and state in the result what you assumed."
const decideNote =
  "Where the user lets you decide, choose, and state in the result what you assumed."

export function asksPerson(calls: readonly ToolCall[]): boolean {
  return calls.length === 1 && calls[0]?.name === askPersonTool
}

export function waitedText(seconds: number): string {
  const units: Array<[number, string]> = [
    [86_400, "day"],
    [3_600, "hour"],
    [60, "minute"],
  ]
  for (const [size, unit] of units) {
    const n = Math.floor(seconds / size)
    if (n > 0) {
      return `${n} ${unit}${n === 1 ? "" : "s"}`
    }
  }
  return "less than a minute"
}

function notesOf(asked: Asked): string {
  if (asked.state !== "answered") {
    return `${withdrawnNote} ${timePassedNote}`
  }
  return asked.answers.some((a) => a.decide_for_me)
    ? `${decideNote} ${timePassedNote}`
    : timePassedNote
}

export function answerContent(asked: Asked, now: Date): string {
  return JSON.stringify({
    state: asked.state,
    ...(asked.answered_by == null ? {} : { answered_by: asked.answered_by }),
    waited: waitedText(asked.waited_seconds),
    now: now.toISOString(),
    questions: asked.questions.map((q, i) => ({
      label: q.label,
      question: q.question,
      ...(asked.answers[i] === undefined ? {} : { answer: asked.answers[i] }),
    })),
    ...(asked.reply == null ? {} : { reply: asked.reply }),
    note: notesOf(asked),
  })
}

export function questionsNote(questions: readonly Asked[]): string {
  if (questions.length === 0) {
    return ""
  }
  const lines = questions.flatMap((asked) => {
    const said = asked.questions.map((q, i) => {
      const a = asked.answers[i]
      const words =
        a === undefined
          ? ""
          : a.decide_for_me
            ? "decide for me"
            : [...a.choices, ...(a.text === "" ? [] : [a.text])].join(", ")
      return `- ${q.question}${words === "" ? "" : ` Answer: ${words}`}`
    })
    if (asked.state !== "answered") {
      return [...said, "  Nobody answered; the question was withdrawn."]
    }
    const by = `  Answered by ${asked.answered_by ?? "the user"} after ${waitedText(asked.waited_seconds)}.`
    return asked.reply == null
      ? [...said, by]
      : [...said, `  Reply: ${asked.reply}`, by]
  })
  return [
    `Questions this run asked the user, oldest first. Do not ask them again. ${decideNote}`,
    ...lines.map(escapeTags),
  ].join("\n")
}

export function carrying(
  tools: RunTools,
  conversation: string | undefined
): RunTools {
  return conversation === undefined
    ? tools
    : {
        listTools: (...args) => tools.listTools(...args),
        callTool: (name, args, turn, timeoutMs, signal, hints, codeRun) =>
          tools.callTool(
            name,
            args,
            turn,
            timeoutMs,
            signal,
            hints,
            codeRun,
            conversation
          ),
        close: () => tools.close(),
      }
}

export async function conversationToKeep(
  model: ModelSettings,
  session: Session,
  shorten: () => Promise<void>
): Promise<string | undefined> {
  const whole = packConversation(model, session.save())
  if (whole !== undefined) {
    return whole
  }
  await shorten()
  return packConversation(model, session.save())
}

export function resumed(
  model: ModelSettings,
  session: Session,
  answer: BriefAnswer,
  now: Date
): ToolResult[] | undefined {
  const asked = answer.brief?.request.questions.at(-1)
  if (
    answer.reason !== "answered" ||
    answer.resume == null ||
    asked === undefined
  ) {
    return undefined
  }
  const state = unpackConversation(model, answer.resume.conversation)
  const pending = state === undefined ? undefined : session.restore(state)
  if (pending === undefined) {
    return undefined
  }
  return [
    {
      callId: pending.id,
      content: answerContent(asked, now),
      isError: false,
      prunable: false,
    },
  ]
}
