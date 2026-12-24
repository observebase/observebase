import { z } from "zod"
import { draftWaitSeconds, sleepFor, type DraftOptions } from "./draft"
import { log } from "./log"
import { aborted } from "./narrow"
import type { ModelListApi } from "./mcp"
import { providerFetch } from "./net/guarded-fetch"
import type {
  FinishModelListInput,
  ModelListFailure,
  ModelListJob,
} from "./protocol"
import { anthropicBaseUrl } from "./session/anthropic"
import { openaiApiRoot } from "./session/openai"

const maxPages = 5
const pageSize = 1000
const maxModels = 1000
const maxBodyBytes = 4 << 20
const anthropicVersion = "2023-06-01"
const initialBackoffMs = 1_000
const maxBackoffMs = 30_000

export type Fetcher = (url: string, init: RequestInit) => Promise<Response>

export type ListedModel = { id: string; label: string }

export type ModelListOptions = DraftOptions & { fetch?: Fetcher }

class ListFailure extends Error {
  readonly failure: ModelListFailure

  constructor(failure: ModelListFailure) {
    super(failure)
    this.name = "ListFailure"
    this.failure = failure
  }
}

const anthropicPage = z.object({
  data: z.array(
    z.object({ id: z.string(), display_name: z.string().optional() })
  ),
  has_more: z.boolean().optional(),
  last_id: z.string().nullish(),
})

const openaiPage = z.object({ data: z.array(z.object({ id: z.string() })) })

function failureOfStatus(status: number): ModelListFailure {
  switch (status) {
    case 401:
      return "unauthorized"
    case 403:
      return "forbidden"
    case 404:
      return "not_found"
    case 429:
      return "rate_limited"
    default:
      return "error"
  }
}

async function boundedText(response: Response): Promise<string> {
  const reader = response.body?.getReader()
  if (reader === undefined) {
    return ""
  }
  const chunks: Uint8Array[] = []
  let size = 0
  for (;;) {
    const { done, value } = await reader.read()
    if (done) {
      break
    }
    size += value.byteLength
    if (size > maxBodyBytes) {
      await reader.cancel()
      throw new ListFailure("bad_response")
    }
    chunks.push(value)
  }
  return new TextDecoder().decode(Buffer.concat(chunks))
}

async function getJson(
  fetcher: Fetcher,
  url: string,
  headers: Record<string, string>,
  signal: AbortSignal
): Promise<unknown> {
  let response: Response
  try {
    response = await fetcher(url, {
      headers: { accept: "application/json", ...headers },
      signal,
    })
  } catch {
    throw new ListFailure(signal.aborted ? "timeout" : "unreachable")
  }
  if (!response.ok) {
    await response.body?.cancel().catch(() => undefined)
    throw new ListFailure(failureOfStatus(response.status))
  }
  try {
    return JSON.parse(await boundedText(response))
  } catch (error) {
    if (error instanceof ListFailure) {
      throw error
    }
    throw new ListFailure(signal.aborted ? "timeout" : "bad_response")
  }
}

function parsedPage<S extends z.ZodType>(
  schema: S,
  value: unknown
): z.output<S> {
  const parsed = schema.safeParse(value)
  if (!parsed.success) {
    throw new ListFailure("bad_response")
  }
  return parsed.data
}

async function anthropicModels(
  job: ModelListJob,
  fetcher: Fetcher,
  signal: AbortSignal
): Promise<ListedModel[]> {
  const root = `${anthropicBaseUrl(job.base_url)}/models?limit=${String(pageSize)}`
  const headers = {
    "x-api-key": job.api_key,
    "anthropic-version": anthropicVersion,
  }
  const models: ListedModel[] = []
  let after = ""
  for (let page = 0; page < maxPages; page++) {
    const url =
      after === "" ? root : `${root}&after_id=${encodeURIComponent(after)}`
    const body = parsedPage(
      anthropicPage,
      await getJson(fetcher, url, headers, signal)
    )
    for (const m of body.data) {
      models.push({ id: m.id, label: m.display_name ?? m.id })
    }
    after = body.last_id ?? ""
    if (body.has_more !== true || after === "" || models.length >= maxModels) {
      break
    }
  }
  return models
}

const notChatModels = [
  "embedding",
  "tts",
  "whisper",
  "dall-e",
  "gpt-image",
  "moderation",
  "transcribe",
  "babbage",
  "davinci",
]

const notChatModelId = new RegExp(
  `(?:^|[^a-z0-9])(?:${notChatModels.join("|")})`
)

export function isChatModelId(id: string): boolean {
  return !notChatModelId.test(id.toLowerCase())
}

async function openaiModels(
  job: ModelListJob,
  fetcher: Fetcher,
  signal: AbortSignal
): Promise<ListedModel[]> {
  const root = (job.base_url === "" ? openaiApiRoot : job.base_url).replace(
    /\/+$/,
    ""
  )
  const headers: Record<string, string> =
    job.api_key === "" ? {} : { authorization: `Bearer ${job.api_key}` }
  const body = parsedPage(
    openaiPage,
    await getJson(fetcher, `${root}/models`, headers, signal)
  )
  return body.data
    .filter((m) => isChatModelId(m.id))
    .map((m) => ({ id: m.id, label: m.id }))
}

export async function listModels(
  job: ModelListJob,
  signal: AbortSignal,
  fetcher: Fetcher = providerFetch(job)
): Promise<FinishModelListInput> {
  const limit = AbortSignal.any([
    signal,
    AbortSignal.timeout(job.timeout_seconds * 1000),
  ])
  try {
    let models: ListedModel[]
    switch (job.provider) {
      case "anthropic":
        models = await anthropicModels(job, fetcher, limit)
        break
      case "openai":
        models = await openaiModels(job, fetcher, limit)
        break
      default:
        throw new ListFailure("error")
    }
    return { id: job.id, models: models.slice(0, maxModels) }
  } catch (error) {
    return {
      id: job.id,
      failure: error instanceof ListFailure ? error.failure : "error",
    }
  }
}

async function answerModelList(
  client: ModelListApi,
  job: ModelListJob,
  signal: AbortSignal,
  fetcher: Fetcher | undefined
): Promise<void> {
  const report = await listModels(job, signal, fetcher)
  await client.finishModelList(report, signal)
  log("debug", "model list answered", {
    request_id: job.id,
    provider: job.provider,
    ok: report.failure === undefined,
  })
}

export async function modelListLoop(
  client: ModelListApi,
  signal: AbortSignal,
  options: ModelListOptions = {}
): Promise<void> {
  const sleep = options.sleep ?? sleepFor
  const start = options.initialBackoffMs ?? initialBackoffMs
  const inFlight = new Set<Promise<void>>()
  let backoff = start
  while (!signal.aborted) {
    let job: ModelListJob | null
    try {
      job = (
        await client.claimModelList(
          options.waitSeconds ?? draftWaitSeconds,
          signal
        )
      ).request
    } catch (error) {
      if (aborted(signal)) {
        break
      }
      log("warn", "claim_model_list failed", {
        backoff_ms: backoff,
        error: error instanceof Error ? error.name : "unknown",
      })
      await sleep(backoff, signal)
      backoff = Math.min(backoff * 2, maxBackoffMs)
      continue
    }
    backoff = start
    if (job === null) {
      continue
    }
    const request = job
    const task: Promise<void> = answerModelList(
      client,
      request,
      signal,
      options.fetch
    )
      .catch((error: unknown) => {
        log("warn", "model list failed", {
          request_id: request.id,
          error: error instanceof Error ? error.name : "unknown",
        })
      })
      .finally(() => inFlight.delete(task))
    inFlight.add(task)
  }
  await Promise.allSettled(inFlight)
}
