import type { LanguageModelV4Message } from "@ai-sdk/provider"
import { SessionError, type ToolCall, type ToolResult } from "../types"
import {
  keptBytes,
  cutResult,
  prunedResult,
  utf8Bytes,
  type PruneMessage,
  type Pruner,
  type Weighed,
} from "./compact"

export const errorResultLabel = "ERROR: "

export type ErrorStyle = "flag" | "label"

type ToolMessage = Extract<LanguageModelV4Message, { role: "tool" }>

type ToolResultPart = Extract<
  ToolMessage["content"][number],
  { type: "tool-result" }
>

type AssistantParts = Extract<
  LanguageModelV4Message,
  { role: "assistant" }
>["content"]

export function checkResults(
  provider: string,
  ended: boolean,
  pending: string[],
  results: ToolResult[]
): void {
  if (ended) {
    throw new SessionError(
      `${provider} session: the previous turn made no tool calls, so the session has ended`
    )
  }
  if (results.length !== pending.length) {
    throw new SessionError(
      `${provider} session: got ${results.length} tool results for ${pending.length} tool calls`
    )
  }
  for (const [i, result] of results.entries()) {
    if (result.callId !== pending[i]) {
      throw new SessionError(
        `${provider} session: tool result ${i} answers ${JSON.stringify(result.callId)}, want ${JSON.stringify(pending[i])}`
      )
    }
  }
}

export function userMessage(text: string): LanguageModelV4Message {
  return { role: "user", content: [{ type: "text", text }] }
}

function toolResultPart(
  style: ErrorStyle,
  toolName: string,
  result: ToolResult
): ToolResultPart {
  const output =
    style === "flag"
      ? {
          type: result.isError ? ("error-text" as const) : ("text" as const),
          value: result.content,
        }
      : {
          type: "text" as const,
          value: result.isError
            ? errorResultLabel + result.content
            : result.content,
        }
  return {
    type: "tool-result",
    toolCallId: result.callId,
    toolName,
    output,
  }
}

export function toolMessage(
  style: ErrorStyle,
  calls: ToolCall[],
  results: ToolResult[]
): ToolMessage {
  const names = new Map(calls.map((call) => [call.id, call.name]))
  return {
    role: "tool",
    content: results.map((result) =>
      toolResultPart(style, names.get(result.callId) ?? "", result)
    ),
  }
}

export function assistantMessage(
  parts: AssistantParts,
  refusal = ""
): LanguageModelV4Message {
  return refusal === ""
    ? { role: "assistant", content: parts }
    : {
        role: "assistant",
        content: parts,
        providerOptions: { openaiCompatible: { refusal } },
      }
}

function resultParts(message: LanguageModelV4Message): ToolResultPart[] {
  if (message.role !== "tool") {
    return []
  }
  return message.content.filter(
    (part): part is ToolResultPart => part.type === "tool-result"
  )
}

function resultText(part: ToolResultPart): string {
  const output = part.output
  switch (output.type) {
    case "text":
    case "error-text":
      return output.value
    case "execution-denied":
      return output.reason ?? ""
    default:
      return JSON.stringify(output.value)
  }
}

function withResultText(part: ToolResultPart, text: string): ToolResultPart {
  const type = part.output.type === "error-text" ? "error-text" : "text"
  return { ...part, output: { type, value: text } }
}

function assistantParts(message: LanguageModelV4Message): AssistantParts {
  return message.role === "assistant" ? message.content : []
}

export function messageBytes(
  message: LanguageModelV4Message,
  resultBytes: number
): number {
  switch (message.role) {
    case "tool":
      return resultParts(message).reduce(
        (total, part) =>
          total + keptBytes(utf8Bytes(resultText(part)), resultBytes),
        0
      )
    case "assistant":
      return assistantParts(message).reduce((total, part) => {
        if (part.type === "text") {
          return total + utf8Bytes(part.text)
        }
        if (part.type === "tool-call") {
          return total + utf8Bytes(JSON.stringify(part.input))
        }
        return total
      }, 0)
    case "user":
      return message.content.reduce(
        (total, part) =>
          part.type === "text" ? total + utf8Bytes(part.text) : total,
        0
      )
    default:
      return 0
  }
}

export function weigh(
  messages: LanguageModelV4Message[],
  resultBytes: number
): Weighed[] {
  return messages.map((message) => ({
    assistant: message.role === "assistant",
    bytes: messageBytes(message, resultBytes),
  }))
}

export function pruneView(messages: LanguageModelV4Message[]): PruneMessage[] {
  return messages.map((message) => ({
    assistant: message.role === "assistant",
    results: resultParts(message).map((part) => ({
      id: part.toolCallId,
      bytes: utf8Bytes(resultText(part)),
    })),
  }))
}

function stubbed(style: ErrorStyle, part: ToolResultPart): ToolResultPart {
  const labelled =
    style === "label" && resultText(part).startsWith(errorResultLabel)
  return withResultText(
    part,
    labelled ? errorResultLabel + prunedResult : prunedResult
  )
}

export function withStubs(
  messages: LanguageModelV4Message[],
  boundary: number,
  pruner: Pruner,
  style: ErrorStyle
): LanguageModelV4Message[] {
  if (boundary === 0) {
    return messages
  }
  return messages.map((message, i) => {
    if (
      i >= boundary ||
      message.role !== "tool" ||
      !resultParts(message).some((part) => pruner.prunable(part.toolCallId))
    ) {
      return message
    }
    return {
      ...message,
      content: message.content.map((part) =>
        part.type === "tool-result" && pruner.prunable(part.toolCallId)
          ? stubbed(style, part)
          : part
      ),
    }
  })
}

export function cutToolResults(
  message: LanguageModelV4Message,
  limit: number
): LanguageModelV4Message {
  if (message.role !== "tool") {
    return message
  }
  return {
    ...message,
    content: message.content.map((part) =>
      part.type === "tool-result"
        ? withResultText(part, cutResult(resultText(part), limit))
        : part
    ),
  }
}

export function withoutReasoning(
  message: LanguageModelV4Message
): LanguageModelV4Message {
  if (message.role !== "assistant") {
    return message
  }
  return {
    ...message,
    content: message.content.filter((part) => part.type !== "reasoning"),
  }
}

export function endsInPlainAnswer(messages: LanguageModelV4Message[]): boolean {
  const last = messages.at(-1)
  return (
    last !== undefined &&
    last.role === "assistant" &&
    !assistantParts(last).some((part) => part.type === "tool-call")
  )
}

export function isAssistant(message: LanguageModelV4Message): boolean {
  return message.role === "assistant"
}
