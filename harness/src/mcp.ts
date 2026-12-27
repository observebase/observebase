import { z, ZodError } from "zod"
import {
  McpError,
  McpHttpError,
  connectionClosed,
  requestTimeout,
} from "./mcp/errors"
import { McpSession } from "./mcp/session"
import {
  type BriefAnswer,
  type BriefInput,
  type CallHints,
  type ClaimAnswer,
  type ClaimDraftAnswer,
  type ClaimModelListAnswer,
  type FinishAnswer,
  type FinishDraftAnswer,
  type FinishDraftInput,
  type FinishModelListAnswer,
  type FinishModelListInput,
  type FinishInput,
  type ReleaseAnswer,
  type ReleaseInput,
  type ReportAnswer,
  type ReportInput,
  type RunMeta,
  type RunSessionOffer,
  type TurnMeta,
  briefAnswer,
  briefInput,
  callMetaKey,
  codeRunMetaKey,
  conversationMetaKey,
  claimAnswer,
  claimDraftAnswer,
  claimModelListAnswer,
  claimInput,
  finishAnswer,
  finishDraftAnswer,
  finishDraftInput,
  finishModelListAnswer,
  finishModelListInput,
  finishInput,
  noRunMeta,
  parseToolError,
  releaseAnswer,
  releaseInput,
  reportAnswer,
  ToolError,
  reportInput,
  runMeta,
  runMetaKey,
  turnMetaKey,
} from "./protocol"
import type { ToolSpec } from "./session/types"
import { version } from "./version"

export const claimTimeoutMs = 60_000
export const draftTurnTimeoutMs = 75_000
export const reportTimeoutMs = 10_000
export const startReadTimeoutMs = 30_000
export const maxTimeoutsInRow = 3

export type ToolReply = {
  content: string
  isError: boolean
  structured: unknown
  meta: RunMeta
}

export interface RunTools {
  listTools(timeoutMs: number, signal?: AbortSignal): Promise<ToolSpec[]>
  callTool(
    name: string,
    args: Record<string, unknown>,
    turn: TurnMeta | undefined,
    timeoutMs: number,
    signal?: AbortSignal,
    hints?: CallHints,
    codeRun?: string,
    conversation?: string
  ): Promise<ToolReply>
  close(): Promise<void>
}

export interface ClaimApi {
  claimRun(waitSeconds: number, signal?: AbortSignal): Promise<ClaimAnswer>
  getRunBrief(input: BriefInput, signal?: AbortSignal): Promise<BriefAnswer>
  reportRun(input: ReportInput, signal?: AbortSignal): Promise<ReportAnswer>
  finishRun(input: FinishInput, signal?: AbortSignal): Promise<FinishAnswer>
  releaseRun(input: ReleaseInput, signal?: AbortSignal): Promise<ReleaseAnswer>
  openRun(session: RunSessionOffer): RunTools
}

export interface DraftApi {
  claimDraft(
    waitSeconds: number,
    signal?: AbortSignal
  ): Promise<ClaimDraftAnswer>
  finishDraft(
    input: FinishDraftInput,
    signal?: AbortSignal
  ): Promise<FinishDraftAnswer>
}

export interface ModelListApi {
  claimModelList(
    waitSeconds: number,
    signal?: AbortSignal
  ): Promise<ClaimModelListAnswer>
  finishModelList(
    input: FinishModelListInput,
    signal?: AbortSignal
  ): Promise<FinishModelListAnswer>
}

export class ProtocolError extends Error {
  constructor(message: string) {
    super(message)
    this.name = "ProtocolError"
  }
}

function parseJson(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return undefined
  }
}

const textBlock = z.object({ type: z.literal("text"), text: z.string() })

function isRequestTimeout(error: unknown): boolean {
  return error instanceof McpError && error.code === requestTimeout
}

function isTransportFailure(error: unknown, signal?: AbortSignal): boolean {
  if (signal?.aborted) {
    return false
  }
  if (error instanceof McpError) {
    return error.code === requestTimeout || error.code === connectionClosed
  }
  return true
}

export function isRetryable(error: unknown): boolean {
  if (
    error instanceof ToolError ||
    error instanceof ProtocolError ||
    error instanceof ZodError
  ) {
    return false
  }
  if (error instanceof McpHttpError) {
    const { status } = error
    return status === 404 || status === 408 || status === 429 || status >= 500
  }
  return isTransportFailure(error)
}

function closeOnceOpen(attempt: Promise<McpSession>): Promise<void> {
  return attempt.then(
    (session) => {
      session.close()
    },
    () => undefined
  )
}

export class McpClient implements RunTools {
  private readonly url: URL
  private readonly token: string
  private connection: Promise<McpSession> | undefined
  private timeoutsInRow = 0

  constructor(url: URL, token: string) {
    this.url = url
    this.token = token
  }

  private connect(): Promise<McpSession> {
    if (this.connection === undefined) {
      const attempt = McpSession.open(this.url, this.token, {
        name: "observebase-harness",
        version,
      })
      this.connection = attempt
      attempt.catch(() => {
        if (this.connection === attempt) {
          this.connection = undefined
        }
      })
    }
    return this.connection
  }

  private drop(attempt: Promise<McpSession>): void {
    if (this.connection === attempt) {
      this.connection = undefined
      this.timeoutsInRow = 0
      void closeOnceOpen(attempt)
    }
  }

  private shouldDrop(error: unknown): boolean {
    if (!isRequestTimeout(error)) {
      return true
    }
    this.timeoutsInRow += 1
    return this.timeoutsInRow >= maxTimeoutsInRow
  }

  private async use<T>(
    run: (session: McpSession) => Promise<T>,
    signal?: AbortSignal
  ): Promise<T> {
    const attempt = this.connect()
    try {
      const result = await run(await attempt)
      this.timeoutsInRow = 0
      return result
    } catch (error) {
      if (isTransportFailure(error, signal) && this.shouldDrop(error)) {
        this.drop(attempt)
      }
      throw error
    }
  }

  async listTools(
    timeoutMs: number,
    signal?: AbortSignal
  ): Promise<ToolSpec[]> {
    const specs: ToolSpec[] = []
    let cursor: string | undefined
    do {
      const page = await this.use(
        (session) => session.listTools(cursor, { timeoutMs, signal }),
        signal
      )
      for (const tool of page.tools) {
        specs.push({
          name: tool.name,
          description: tool.description ?? "",
          inputSchema: tool.inputSchema,
          ...(tool.annotations?.readOnlyHint === undefined
            ? {}
            : { readOnly: tool.annotations.readOnlyHint }),
          ...(tool.outputSchema === undefined
            ? {}
            : { outputSchema: tool.outputSchema }),
        })
      }
      cursor = page.nextCursor
    } while (cursor !== undefined)
    return specs
  }

  async callTool(
    name: string,
    args: Record<string, unknown>,
    turn: TurnMeta | undefined,
    timeoutMs: number,
    signal?: AbortSignal,
    hints?: CallHints,
    codeRun?: string,
    conversation?: string
  ): Promise<ToolReply> {
    const sent: Record<string, unknown> = {}
    if (turn !== undefined) {
      sent[turnMetaKey] = turn
    }
    if (hints !== undefined) {
      sent[callMetaKey] = hints
    }
    if (codeRun !== undefined) {
      sent[codeRunMetaKey] = codeRun
    }
    if (conversation !== undefined) {
      sent[conversationMetaKey] = conversation
    }
    const result = await this.use(
      (session) =>
        session.callTool(
          {
            name,
            arguments: args,
            ...(Object.keys(sent).length === 0 ? {} : { _meta: sent }),
          },
          { timeoutMs, signal }
        ),
      signal
    )
    const content = result.content
      .map((block) => {
        const text = textBlock.safeParse(block)
        return text.success ? text.data.text : ""
      })
      .join("")
    const meta = runMeta.safeParse(result._meta?.[runMetaKey])
    return {
      content,
      isError: result.isError === true,
      structured: result.structuredContent,
      meta: meta.success ? meta.data : noRunMeta,
    }
  }

  async claimTool<S extends z.ZodType>(
    name: string,
    args: Record<string, unknown>,
    answer: S,
    timeoutMs: number,
    signal?: AbortSignal
  ): Promise<z.output<S>> {
    const reply = await this.callTool(name, args, undefined, timeoutMs, signal)
    if (reply.isError) {
      throw parseToolError(reply.content)
    }
    const parsed = answer.safeParse(
      reply.structured ?? parseJson(reply.content)
    )
    if (!parsed.success) {
      throw new ProtocolError(
        `${name} answered a shape the harness cannot read`
      )
    }
    return parsed.data
  }

  async close(): Promise<void> {
    const attempt = this.connection
    this.connection = undefined
    if (attempt !== undefined) {
      await closeOnceOpen(attempt)
    }
  }
}

export class ClaimClient implements ClaimApi, DraftApi, ModelListApi {
  private readonly base: McpClient

  constructor(base: McpClient) {
    this.base = base
  }

  claimDraft(
    waitSeconds: number,
    signal?: AbortSignal
  ): Promise<ClaimDraftAnswer> {
    return this.base.claimTool(
      "claim_draft",
      claimInput.parse({ wait_seconds: waitSeconds }),
      claimDraftAnswer,
      claimTimeoutMs,
      signal
    )
  }

  finishDraft(
    input: FinishDraftInput,
    signal?: AbortSignal
  ): Promise<FinishDraftAnswer> {
    return this.base.claimTool(
      "finish_draft",
      finishDraftInput.parse(input),
      finishDraftAnswer,
      draftTurnTimeoutMs,
      signal
    )
  }

  claimModelList(
    waitSeconds: number,
    signal?: AbortSignal
  ): Promise<ClaimModelListAnswer> {
    return this.base.claimTool(
      "claim_model_list",
      claimInput.parse({ wait_seconds: waitSeconds }),
      claimModelListAnswer,
      claimTimeoutMs,
      signal
    )
  }

  finishModelList(
    input: FinishModelListInput,
    signal?: AbortSignal
  ): Promise<FinishModelListAnswer> {
    return this.base.claimTool(
      "finish_model_list",
      finishModelListInput.parse(input),
      finishModelListAnswer,
      reportTimeoutMs,
      signal
    )
  }

  claimRun(waitSeconds: number, signal?: AbortSignal): Promise<ClaimAnswer> {
    return this.base.claimTool(
      "claim_run",
      claimInput.parse({ wait_seconds: waitSeconds }),
      claimAnswer,
      claimTimeoutMs,
      signal
    )
  }

  getRunBrief(input: BriefInput, signal?: AbortSignal): Promise<BriefAnswer> {
    return this.base.claimTool(
      "get_run_brief",
      briefInput.parse(input),
      briefAnswer,
      startReadTimeoutMs,
      signal
    )
  }

  reportRun(input: ReportInput, signal?: AbortSignal): Promise<ReportAnswer> {
    return this.base.claimTool(
      "report_run",
      reportInput.parse(input),
      reportAnswer,
      reportTimeoutMs,
      signal
    )
  }

  finishRun(input: FinishInput, signal?: AbortSignal): Promise<FinishAnswer> {
    return this.base.claimTool(
      "finish_run",
      finishInput.parse(input),
      finishAnswer,
      reportTimeoutMs,
      signal
    )
  }

  releaseRun(
    input: ReleaseInput,
    signal?: AbortSignal
  ): Promise<ReleaseAnswer> {
    return this.base.claimTool(
      "release_run",
      releaseInput.parse(input),
      releaseAnswer,
      reportTimeoutMs,
      signal
    )
  }

  openRun(session: RunSessionOffer): RunTools {
    return new McpClient(new URL(session.url), session.token)
  }
}
