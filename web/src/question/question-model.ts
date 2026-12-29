import { dayLabel } from "@/activity/day-label"
import type { components } from "@/api/schema.gen"
import { clockTime } from "@/chat/message-model"

export type RunQuestion = components["schemas"]["RunQuestion"]
export type QuestionItem = RunQuestion["questions"][number]
export type QuestionAnswer = components["schemas"]["QuestionAnswer"]

export function waitingWords(
  question: Pick<RunQuestion, "state" | "can_answer"> | null | undefined
): string {
  return question?.state === "open" && question.can_answer
    ? "Waiting on you"
    : "Waiting for an answer"
}

export type Draft = {
  picked: readonly string[]
  text: string
  typed: boolean
  decided: boolean
}

export const emptyDraft: Draft = {
  picked: [],
  text: "",
  typed: false,
  decided: false,
}

export const maxAnswerLength = 2000

export const decideWords = "Decide for me"

export function withPick(
  item: QuestionItem,
  draft: Draft,
  label: string
): Draft {
  if (!item.multiple) {
    return { ...draft, picked: [label], typed: false, decided: false }
  }
  const picked = draft.picked.includes(label)
    ? draft.picked.filter((each) => each !== label)
    : [...draft.picked, label]
  return { ...draft, picked, decided: false }
}

export function withText(
  item: QuestionItem,
  draft: Draft,
  text: string
): Draft {
  return {
    picked: item.multiple ? draft.picked : [],
    text,
    typed: true,
    decided: false,
  }
}

export function withTyped(
  item: QuestionItem,
  draft: Draft,
  typed: boolean
): Draft {
  return {
    ...draft,
    picked: item.multiple ? draft.picked : [],
    typed,
    decided: false,
  }
}

export function answerOf(
  item: QuestionItem,
  draft: Draft
): QuestionAnswer | null {
  if (draft.decided) return { decide_for_me: true }
  const picked = new Set(draft.picked)
  const choices = item.options
    .map((option) => option.label)
    .filter((label) => picked.has(label))
  const text = draft.typed ? draft.text.trim() : ""
  if (choices.length === 0 && text === "") return null
  return {
    ...(choices.length === 0 ? {} : { choices }),
    ...(text === "" ? {} : { text }),
  }
}

function answerText(answer: QuestionAnswer | undefined): string {
  if (answer === undefined) return "No answer"
  if (answer.decide_for_me === true) return decideWords
  return [...(answer.choices ?? []), answer.text ?? ""]
    .filter((part) => part !== "")
    .join(", ")
}

export type AnswerRow = { label: string; answer: string }

export function answerRows(question: RunQuestion): AnswerRow[] {
  if (question.answers.length === 0) {
    return question.reply === null
      ? []
      : [{ label: "", answer: question.reply }]
  }
  return question.questions.map((item, index) => ({
    label: item.label,
    answer: answerText(question.answers[index]),
  }))
}

export function optionsText(item: QuestionItem): string {
  return `${item.options.map((option) => option.label).join(", ")}, or another answer`
}

export function settledAtText(iso: string, now: number): string {
  const day = dayLabel(iso, now)
  const at = clockTime(iso)
  return day === "Today" ? at : `${day}, ${at}`
}

const dayMs = 86_400_000

export function expiredText(
  question: Pick<RunQuestion, "asked_at" | "expires_at">
): string {
  const days = Math.round(
    (Date.parse(question.expires_at) - Date.parse(question.asked_at)) / dayMs
  )
  if (!(days >= 1)) return "Ended without an answer."
  return `Ended after ${days} ${days === 1 ? "day" : "days"} without an answer.`
}

export const withdrawnText =
  "Closed without an answer: the run was stopped or told to finish."

export function questionText(question: RunQuestion): string {
  return question.questions
    .map((item) => `${item.question}\n${optionsText(item)}`)
    .join("\n\n")
}
