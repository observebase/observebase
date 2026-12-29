import {
  ApiError,
  problemText,
  sentence,
  toApiError,
  unwrap,
} from "@/api/errors"
import type { components } from "@/api/schema.gen"
import { isRecord } from "@/lib/parse"

type Block = components["schemas"]["ObservationBlock"]

export type BlockWriteProblem =
  | { kind: "conflict"; current: Block; text: string }
  | { kind: "refused"; text: string }
  | { kind: "invalid"; text: string }
  | { kind: "other"; text: string }

export class BlockVersionConflict extends ApiError {
  readonly current: Block

  constructor(error: ApiError, current: Block) {
    super(error.status, error.code, error.message)
    this.name = "BlockVersionConflict"
    this.current = current
  }
}

export class PageEditRefused extends ApiError {
  readonly change: number
  readonly current: Block | undefined

  constructor(error: ApiError, change: number, current: Block | undefined) {
    super(error.status, error.code, error.message)
    this.name = "PageEditRefused"
    this.change = change
    this.current = current
  }
}

const conflictText =
  "Someone changed this block. The latest is shown; your change was not saved."
const otherText = "The change could not be saved. Try again."

function isBlockShape(value: unknown): value is Block {
  return isRecord(value) && typeof value.id === "string"
}

function currentBlock(body: unknown): Block | undefined {
  if (!isRecord(body)) return undefined
  return isBlockShape(body.current) ? body.current : undefined
}

export function unwrapBlockWrite<T>(result: {
  data?: T
  error?: unknown
  response: Response
}): T {
  if (result.response.status === 409 && result.error !== undefined) {
    const error = toApiError(result.response, result.error)
    const current = currentBlock(result.error)
    if (error.code === "version_conflict" && current !== undefined) {
      throw new BlockVersionConflict(error, current)
    }
  }
  return unwrap(result)
}

export function unwrapPageEdit<T>(result: {
  data?: T
  error?: unknown
  response: Response
}): T {
  const { response, error } = result
  if (isRecord(error) && typeof error.change === "number") {
    throw new PageEditRefused(
      toApiError(response, error),
      error.change,
      currentBlock(error)
    )
  }
  return unwrap(result)
}

export function blockWriteProblem(error: unknown): BlockWriteProblem {
  if (error instanceof BlockVersionConflict) {
    return { kind: "conflict", current: error.current, text: conflictText }
  }
  if (error instanceof ApiError) {
    if (error.code === "invalid_transition") {
      return { kind: "refused", text: sentence(error.message) }
    }
    if (error.status === 422) {
      return { kind: "invalid", text: sentence(error.message) }
    }
  }
  return {
    kind: "other",
    text:
      error instanceof ApiError
        ? otherText
        : problemText(error, { fallback: otherText }),
  }
}

export function observationIsMissing(error: unknown): boolean {
  return (
    error instanceof ApiError && (error.status === 404 || error.status === 400)
  )
}
