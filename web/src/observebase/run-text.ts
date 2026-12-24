import * as z from "zod/mini"

import { parsePayload } from "@/lib/parse"

const maxCharacters = 2_000

type StreamedText = { epoch: number; end: number; text: string | null }

const textFrame = z.object({
  claim_epoch: z.number(),
  end: z.number(),
  text: z.nullable(z.string()),
})

const deltaFrame = z.object({
  claim_epoch: z.number(),
  start: z.number(),
  end: z.number(),
  text: z.string(),
})

const changeFrame = z.object({ claim_epoch: z.number() })

const streamed = new Map<string, StreamedText>()

export function startText(runId: string, data: string) {
  const frame = parsePayload(textFrame, data, null)
  if (frame === null) return
  const { claim_epoch: epoch, end, text } = frame
  streamed.set(runId, { epoch, end, text })
}

export function addText(runId: string, data: string): "added" | "gap" {
  const frame = parsePayload(deltaFrame, data, null)
  const have = streamed.get(runId)
  if (frame === null || have === undefined) return "gap"
  const { claim_epoch: epoch, start, end } = frame
  const starts = epoch > have.epoch && start === 0
  if (!starts && (epoch !== have.epoch || start !== have.end)) {
    streamed.delete(runId)
    return "gap"
  }
  const text = starts ? frame.text : (have.text ?? "") + frame.text
  streamed.set(runId, { epoch, end, text: lastCharacters(text) })
  return "added"
}

export function noteAttempt(runId: string, data: string) {
  const frame = parsePayload(changeFrame, data, null)
  const have = streamed.get(runId)
  if (frame === null || have === undefined) return
  if (frame.claim_epoch <= have.epoch) return
  streamed.set(runId, {
    epoch: frame.claim_epoch,
    end: 0,
    text: have.text === null ? null : "",
  })
}

export function forgetText(runId: string) {
  streamed.delete(runId)
}

export function isStreamed(runId: string): boolean {
  return streamed.has(runId)
}

export function streamedText(runId: string): string | null {
  return streamed.get(runId)?.text ?? null
}

function lastCharacters(text: string): string {
  if (text.length <= maxCharacters) return text
  return Array.from(text).slice(-maxCharacters).join("")
}
