import { isRecord } from "@/lib/parse"

export const draftJobId = "0a1b2c3d-0000-4000-8000-0000000000f1"

type Asked = { body?: unknown }

export function draftJob(patch: Record<string, unknown> = {}) {
  return {
    id: draftJobId,
    kind: "query",
    state: "queued",
    request: "",
    created_at: "2026-12-04T10:00:00Z",
    finished_at: null,
    ...patch,
  }
}

async function finishedWith(
  result: unknown,
  job: Record<string, unknown>
): Promise<Response> {
  const body: unknown =
    result instanceof Response ? await result.clone().json() : result
  const done = { ...job, finished_at: "2026-12-04T10:00:09Z" }
  return Response.json(
    result instanceof Response && !result.ok
      ? { ...done, state: "failed", failure: body }
      : { ...done, state: "succeeded", [String(job.kind)]: body }
  )
}

export function drafting(path: string, result: unknown) {
  const kind = path.startsWith("/datasources/") ? "query" : "agent"
  let job = draftJob({ kind })
  let written: Promise<unknown> = Promise.resolve(undefined)
  return {
    [`POST ${path}`]: (asked: Asked) => {
      const body = isRecord(asked.body) ? asked.body : {}
      job = draftJob({ kind, request: body.request ?? body.question })
      written = Promise.resolve(
        typeof result === "function"
          ? (result as (asked: Asked) => unknown)(asked)
          : result
      )
      return Response.json(job, { status: 202 })
    },
    [`GET /drafts/${draftJobId}`]: async () => finishedWith(await written, job),
    [`DELETE /drafts/${draftJobId}`]: undefined,
  }
}
