import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test"
import {
  isChatModelId,
  listModels,
  modelListLoop,
  type Fetcher,
} from "../src/modellist"
import type { ModelListApi } from "../src/mcp"
import type {
  ClaimModelListAnswer,
  FinishModelListAnswer,
  FinishModelListInput,
  ModelListFailure,
  ModelListJob,
} from "../src/protocol"
import { checkClaimInput } from "./claimSchemas"

let logs: string[] = []
let restoreStderr = () => {}

beforeEach(() => {
  logs = []
  const spy = spyOn(process.stderr, "write").mockImplementation((line) => {
    logs.push(String(line))
    return true
  })
  restoreStderr = () => {
    spy.mockRestore()
  }
})

afterEach(() => {
  restoreStderr()
})

const secret = "sk-test-key-never-logged"

function job(extra: Partial<ModelListJob> = {}): ModelListJob {
  return {
    id: "models-1",
    provider: "anthropic",
    base_url: "",
    private_networks: null,
    api_key: secret,
    timeout_seconds: 20,
    ...extra,
  }
}

type Seen = { url: string; headers: Headers }

function fake(respond: (n: number) => Response | Error) {
  const seen: Seen[] = []
  const fetcher: Fetcher = (input, init) => {
    seen.push({
      url: input,
      headers: new Headers(init.headers),
    })
    const reply = respond(seen.length)
    if (reply instanceof Error) {
      return Promise.reject(reply)
    }
    return Promise.resolve(reply)
  }
  return { fetcher, seen }
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  })
}

const signal = new AbortController().signal

async function listed(
  j: ModelListJob,
  respond: (n: number) => Response | Error
) {
  const { fetcher, seen } = fake(respond)
  const report = await listModels(j, signal, fetcher)
  checkClaimInput("finish_model_list", report)
  return { report, seen }
}

describe("listing an Anthropic provider", () => {
  it("follows the pages and keeps each display name", async () => {
    const { report, seen } = await listed(job(), (n) =>
      n === 1
        ? json({
            data: [{ id: "claude-a", display_name: "Claude A" }, { id: "raw" }],
            has_more: true,
            last_id: "raw",
          })
        : json({
            data: [{ id: "claude-b", display_name: "Claude B" }],
            has_more: false,
            last_id: "claude-b",
          })
    )
    expect(report).toEqual({
      id: "models-1",
      models: [
        { id: "claude-a", label: "Claude A" },
        { id: "raw", label: "raw" },
        { id: "claude-b", label: "Claude B" },
      ],
    })
    expect(seen.map((s) => s.url)).toEqual([
      "https://api.anthropic.com/v1/models?limit=1000",
      "https://api.anthropic.com/v1/models?limit=1000&after_id=raw",
    ])
    expect(seen[0]?.headers.get("x-api-key")).toBe(secret)
    expect(seen[0]?.headers.get("anthropic-version")).toBe("2023-06-01")
  })

  it("calls a gateway's address and stops after five pages", async () => {
    const { report, seen } = await listed(
      job({ base_url: "https://gw.example.com/anthropic/" }),
      (n) =>
        json({
          data: [{ id: `m${String(n)}` }],
          has_more: true,
          last_id: `m${String(n)}`,
        })
    )
    expect(seen).toHaveLength(5)
    expect(seen[0]?.url).toBe(
      "https://gw.example.com/anthropic/v1/models?limit=1000"
    )
    expect(report.models?.length).toBe(5)
  })

  it("stops when a page says there is more but names no last id", async () => {
    const { report, seen } = await listed(job(), () =>
      json({ data: [{ id: "a" }], has_more: true })
    )
    expect(seen).toHaveLength(1)
    expect(report).toEqual({
      id: "models-1",
      models: [{ id: "a", label: "a" }],
    })
  })
})

describe("listing an OpenAI provider", () => {
  it("sends the key as a bearer and uses ids as labels", async () => {
    const { report, seen } = await listed(job({ provider: "openai" }), () =>
      json({ data: [{ id: "gpt-a" }, { id: "gpt-b" }], object: "list" })
    )
    expect(report).toEqual({
      id: "models-1",
      models: [
        { id: "gpt-a", label: "gpt-a" },
        { id: "gpt-b", label: "gpt-b" },
      ],
    })
    expect(seen[0]?.url).toBe("https://api.openai.com/v1/models")
    expect(seen[0]?.headers.get("authorization")).toBe(`Bearer ${secret}`)
  })

  it("leaves out the ids that are not chat models", async () => {
    const ids = [
      "gpt-5",
      "text-embedding-3-small",
      "tts-1",
      "gpt-4o-mini-tts",
      "whisper-1",
      "dall-e-3",
      "gpt-image-1",
      "omni-moderation-latest",
      "gpt-4o-transcribe",
      "babbage-002",
      "davinci-002",
      "llama-3.3-70b",
    ]
    const { report } = await listed(job({ provider: "openai" }), () =>
      json({ data: ids.map((id) => ({ id })) })
    )
    expect(report).toEqual({
      id: "models-1",
      models: [
        { id: "gpt-5", label: "gpt-5" },
        { id: "llama-3.3-70b", label: "llama-3.3-70b" },
      ],
    })
  })

  it("keeps an id that only contains one of those words inside another word", () => {
    expect(isChatModelId("gpt-5")).toBe(true)
    expect(isChatModelId("outts-model")).toBe(true)
    expect(isChatModelId("GPT-4O-MINI-TTS")).toBe(false)
  })

  it("sends no authorization to a compatible address without a key", async () => {
    const { seen } = await listed(
      job({
        provider: "openai",
        base_url: "http://vllm.internal:8000/v1/",
        api_key: "",
      }),
      () => json({ data: [] })
    )
    expect(seen[0]?.url).toBe("http://vllm.internal:8000/v1/models")
    expect(seen[0]?.headers.has("authorization")).toBe(false)
  })
})

describe("a list that fails", () => {
  const failing: Array<[string, () => Response | Error, ModelListFailure]> = [
    ["a refused key", () => json({}, 401), "unauthorized"],
    ["a key that may not list", () => json({}, 403), "forbidden"],
    ["no list at the address", () => json({}, 404), "not_found"],
    ["rate limiting", () => json({}, 429), "rate_limited"],
    ["a server error", () => json({}, 500), "error"],
    [
      "an unreachable address",
      () => new TypeError("fetch failed"),
      "unreachable",
    ],
    [
      "an answer that is not JSON",
      () => new Response("<html>"),
      "bad_response",
    ],
    [
      "an answer of the wrong shape",
      () => json({ data: "no" }),
      "bad_response",
    ],
    [
      "an answer that is too large",
      () => new Response("x".repeat((4 << 20) + 1)),
      "bad_response",
    ],
  ]
  for (const [name, respond, failure] of failing) {
    it(`reports ${name} as ${failure}`, async () => {
      const { report } = await listed(job(), respond)
      expect(report).toEqual({ id: "models-1", failure })
    })
  }

  it("reports a provider the harness cannot list as an error", async () => {
    const { report, seen } = await listed(job({ provider: "replay" }), () =>
      json({})
    )
    expect(report).toEqual({ id: "models-1", failure: "error" })
    expect(seen).toHaveLength(0)
  })

  it("reports a provider that does not answer in time as a timeout", async () => {
    const hang: Fetcher = (_input, init) =>
      new Promise((_resolve, reject) => {
        init.signal?.addEventListener("abort", () => {
          reject(new Error("aborted"))
        })
      })
    const report = await listModels(job({ timeout_seconds: 0 }), signal, hang)
    expect(report).toEqual({ id: "models-1", failure: "timeout" })
  })
})

class Lists implements ModelListApi {
  readonly finished: FinishModelListInput[] = []
  claims: Array<ClaimModelListAnswer | Error> = []
  readonly stopper = new AbortController()

  claimModelList(): Promise<ClaimModelListAnswer> {
    const next = this.claims.shift()
    if (next === undefined) {
      this.stopper.abort()
      return Promise.resolve({ request: null })
    }
    return next instanceof Error ? Promise.reject(next) : Promise.resolve(next)
  }

  finishModelList(input: FinishModelListInput): Promise<FinishModelListAnswer> {
    checkClaimInput("finish_model_list", input)
    this.finished.push(input)
    return Promise.resolve({ done: true })
  }
}

describe("the model list loop", () => {
  it("answers each request and waits for them before it returns", async () => {
    const lists = new Lists()
    lists.claims = [
      { request: job({ id: "a" }) },
      { request: null },
      { request: job({ id: "b", provider: "openai" }) },
    ]
    await modelListLoop(lists, lists.stopper.signal, {
      fetch: () => Promise.resolve(json({ data: [{ id: "m" }] })),
    })
    expect(lists.finished.map((f) => f.id).sort()).toEqual(["a", "b"])
    expect(logs.join("")).not.toContain(secret)
  })

  it("backs off while claiming fails and logs no key", async () => {
    const lists = new Lists()
    lists.claims = [new Error("down"), new Error("down")]
    const sleeps: number[] = []
    await modelListLoop(lists, lists.stopper.signal, {
      initialBackoffMs: 10,
      sleep: (ms) => {
        sleeps.push(ms)
        return Promise.resolve()
      },
    })
    expect(sleeps).toEqual([10, 20])
    expect(logs.some((l) => l.includes("claim_model_list failed"))).toBe(true)
  })

  it("logs a request whose answer fails to send", async () => {
    const lists = new Lists()
    lists.claims = [{ request: job() }]
    lists.finishModelList = () => Promise.reject(new Error("gone"))
    await modelListLoop(lists, lists.stopper.signal, {
      fetch: () => Promise.resolve(json({ data: [] })),
    })
    expect(logs.some((l) => l.includes('"msg":"model list failed"'))).toBe(true)
    expect(logs.join("")).not.toContain(secret)
  })

  it("stops when claiming fails after shutdown", async () => {
    const lists = new Lists()
    lists.claimModelList = () => {
      lists.stopper.abort()
      return Promise.reject(new Error("aborted"))
    }
    await modelListLoop(lists, lists.stopper.signal)
    expect(logs.some((l) => l.includes("claim_model_list failed"))).toBe(false)
  })
})
