import { afterAll, beforeAll, describe, expect, it } from "bun:test"
import { mkdtemp, rm } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { connect, createServer, type Server } from "node:net"
import { listModels } from "../src/modellist"
import {
  providerFetch,
  RefusedRequest,
  type Resolve,
} from "../src/net/guarded-fetch"
import { configureProxy, outboundProxy, ProxyFailed } from "../src/net/proxy"
import { createAnthropicSession } from "../src/session/anthropic"
import { createOpenAISession } from "../src/session/openai"
import { CallError } from "../src/session/types"
import { freshEnv, io, settings, start } from "./sdk"

const configured = "https://llm.internal/v1"
const signal = new AbortController().signal

const resolvesTo =
  (...addresses: string[]): Resolve =>
  () =>
    Promise.resolve(
      addresses.map((address) => ({
        address,
        family: address.includes(":") ? 6 : 4,
      }))
    )

async function refusal(work: Promise<unknown>): Promise<string> {
  const error: unknown = await work.then(
    () => undefined,
    (e: unknown) => e
  )
  if (error instanceof RefusedRequest) {
    return error.refusal
  }
  throw new Error(`expected a refusal, got ${String(error)}`)
}

type Seen = { url: string; host: string | null }

const seen: Seen[] = []
let server: Bun.Server<undefined>
let secure: Bun.Server<undefined>
let ca: string[]

async function selfSigned(host: string) {
  const dir = await mkdtemp(join(tmpdir(), "guarded-fetch-"))
  const [key, cert] = [join(dir, "key.pem"), join(dir, "cert.pem")]
  try {
    const made = Bun.spawnSync(
      [
        ["openssl", "req", "-x509", "-nodes", "-days", "2"],
        ["-newkey", "rsa:2048", "-keyout", key, "-out", cert],
        ["-subj", `/CN=${host}`, "-addext", `subjectAltName=DNS:${host}`],
      ].flat()
    )
    if (!made.success) {
      throw new Error(`openssl: ${made.stderr.toString()}`)
    }
    return {
      serverName: host,
      key: await Bun.file(key).text(),
      cert: await Bun.file(cert).text(),
    }
  } finally {
    await rm(dir, { recursive: true })
  }
}

function answer(request: Request): Response {
  seen.push({ url: request.url, host: request.headers.get("host") })
  return new URL(request.url).pathname === "/metadata"
    ? Response.json({ models: [] })
    : new Response(null, {
        status: 307,
        headers: { location: "http://169.254.169.254/latest/meta-data/" },
      })
}

beforeAll(async () => {
  const certificates = await Promise.all(
    ["one.test", "two.test"].map(selfSigned)
  )
  ca = certificates.map(({ cert }) => cert)
  server = Bun.serve({ port: 0, hostname: "127.0.0.1", fetch: answer })
  secure = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    tls: certificates,
    fetch: answer,
  })
})

afterAll(async () => {
  await server.stop(true)
  await secure.stop(true)
})

describe("a provider's address", () => {
  it.each([
    "169.254.169.254",
    "169.254.170.2",
    "::ffff:169.254.169.254",
    "fe80::1%eth0",
    "100.100.100.200",
    "192.0.0.192",
    "168.63.129.16",
    "fd00:ec2::254",
    "fd00:ec2::23",
    "fd20:ce::254",
    "0.0.0.0",
    "::",
    "224.0.0.1",
    "ff02::1",
    "64:ff9b::a9fe:a9fe",
    "64:ff9b::6464:64c8",
  ])("is refused at %s wherever the provider was set", async (address) => {
    for (const baseUrl of ["", configured]) {
      const guarded = providerFetch({ base_url: baseUrl }, resolvesTo(address))
      expect(await refusal(guarded("https://llm.internal/v1/models"))).toBe(
        "blocked_address"
      )
    }
  })

  it.each([
    "127.0.0.1",
    "::1",
    "10.0.0.5",
    "172.16.0.1",
    "192.168.1.1",
    "100.64.0.1",
    "198.18.0.1",
    "fc00::1",
    "64:ff9b::a00:1",
    "::ffff:10.0.0.5",
  ])("is refused at %s when nobody set one", async (address) => {
    const guarded = providerFetch({ base_url: "" }, resolvesTo(address))
    expect(await refusal(guarded("https://api.anthropic.com/v1/models"))).toBe(
      "blocked_address"
    )
  })

  it("may be on this machine or a private network when an Admin set it", async () => {
    const url = `http://localhost:${String(server.port)}/metadata`
    const response = await providerFetch({ base_url: url })(url)
    expect(response.status).toBe(200)
  })

  it.each([
    "http://169.254.169.254/latest/meta-data/",
    "http://2852039166/",
    "http://[::ffff:169.254.169.254]/",
    "http://[fe80::1]/",
    "http://0.0.0.0/",
  ])("is refused when it is written as %s", async (url) => {
    expect(await refusal(providerFetch({ base_url: url })(url))).toBe(
      "blocked_address"
    )
  })
})

describe("a guarded connection", () => {
  it("goes to the address that was checked, whatever the name answers next", async () => {
    let lookups = 0
    const rebinding: Resolve = (host) =>
      resolvesTo(lookups++ === 0 ? "127.0.0.1" : "169.254.169.254")(host)
    const guarded = providerFetch({ base_url: configured }, rebinding)
    const url = `http://llm.internal:${String(server.port)}/metadata`
    seen.length = 0
    expect((await guarded(url)).status).toBe(200)
    expect(lookups).toBe(1)
    expect(seen).toEqual([{ url, host: `llm.internal:${String(server.port)}` }])
    expect(await refusal(guarded(url))).toBe("blocked_address")
    expect(seen).toHaveLength(1)
  })

  it("asks for and checks the certificate of the host name, not of the address", async () => {
    const guarded = providerFetch(
      { base_url: configured },
      resolvesTo("127.0.0.1")
    )
    const call = (host: string, authority: string[] | undefined) =>
      guarded(`https://${host}:${String(secure.port)}/metadata`, {
        ...(authority === undefined ? {} : { tls: { ca: authority } }),
      })
    expect((await call("one.test", ca)).status).toBe(200)
    expect((await call("two.test", ca)).status).toBe(200)
    await expect(call("three.test", ca)).rejects.toMatchObject({
      code: "ERR_TLS_CERT_ALTNAME_INVALID",
    })
    await expect(call("one.test", undefined)).rejects.toThrow(
      "self signed certificate"
    )
  })

  it("skips a refused address and moves on from one that does not answer", async () => {
    const url = `http://llm.internal:${String(server.port)}/metadata`
    const guarded = providerFetch(
      { base_url: configured },
      resolvesTo("169.254.169.254", "::1", "127.0.0.1")
    )
    expect((await guarded(url)).status).toBe(200)
  })

  it("ends with its caller's reason while the name is still being resolved", async () => {
    const controller = new AbortController()
    const guarded = providerFetch(
      { base_url: configured },
      () => new Promise(() => {})
    )
    const work = guarded("https://llm.internal/", { signal: controller.signal })
    controller.abort(new Error("run ended"))
    await expect(work).rejects.toThrow("run ended")
  })
})

describe("a provider a workspace set on a shared server", () => {
  const reaches = async (address: string, networks: string[] | null) => {
    const guarded = providerFetch(
      { base_url: "http://llm.example.com:1", private_networks: networks },
      resolvesTo(address)
    )
    const error: unknown = await guarded("http://llm.example.com:1/").catch(
      (e: unknown) => e
    )
    return !(error instanceof RefusedRequest)
  }

  it("is never called at a private address", async () => {
    for (const address of [
      "127.0.0.1",
      "::1",
      "::ffff:127.0.0.1",
      "64:ff9b::7f00:1",
      "10.0.0.5",
      "100.64.0.1",
      "fd00::1",
    ]) {
      expect(await reaches(address, [])).toBe(false)
    }
  })

  it("is called on a network the operator listed, or once a Superuser saved it", async () => {
    expect(await reaches("127.0.0.1", ["127.0.0.0/8"])).toBe(true)
    expect(await reaches("127.0.0.1", null)).toBe(true)
    expect(await reaches("169.254.169.254", ["0.0.0.0/0"])).toBe(false)
  })
})

describe("a provider behind the outbound proxy", () => {
  const heads: string[] = []
  let proxy: Server
  let proxyUrl: string
  let answerWith: string | undefined

  beforeAll(async () => {
    proxy = createServer((client) => {
      client.on("error", () => undefined)
      client.once("data", (head) => {
        const text = head.toString("latin1")
        heads.push(text)
        if (answerWith !== undefined) {
          client.end(`HTTP/1.1 ${answerWith}\r\nContent-Length: 0\r\n\r\n`)
          return
        }
        const upstream = connect(secure.port ?? 0, "127.0.0.1", () => {
          client.write("HTTP/1.1 200 OK\r\n\r\n")
          client.pipe(upstream).pipe(client)
        })
        upstream.on("error", () => client.destroy())
      })
    })
    await new Promise<void>((resolve) => {
      proxy.listen(0, "127.0.0.1", resolve)
    })
    const bound = proxy.address()
    const port = bound !== null && typeof bound === "object" ? bound.port : 0
    proxyUrl = `http://us%40er:p%3Ass@127.0.0.1:${String(port)}`
  })

  afterAll(() => {
    proxy.close()
  })

  const through = (address: string, bypass = "", url = proxyUrl) =>
    providerFetch(
      { base_url: configured },
      resolvesTo(address),
      outboundProxy(url, bypass)
    )
  const call = (
    fetcher: typeof fetch,
    host = "one.test",
    init: BunFetchRequestInit = { tls: { ca } }
  ) => fetcher(`https://${host}/metadata`, init)

  const failure = async (work: Promise<unknown>): Promise<string> => {
    const error: unknown = await work.then(
      () => undefined,
      (e: unknown) => e
    )
    if (error instanceof ProxyFailed) {
      expect(error.message).not.toContain("p:ss")
      return error.detail
    }
    throw new Error(`expected a proxy failure, got ${String(error)}`)
  }

  it("is asked for by its checked address, under its own name", async () => {
    heads.length = 0
    seen.length = 0
    const guarded = through("203.0.113.10")
    expect((await call(guarded)).status).toBe(200)
    expect(heads[0]).toStartWith("CONNECT 203.0.113.10:443 HTTP/1.1\r\n")
    expect(heads[0]).toContain("Proxy-Authorization: Basic dXNAZXI6cDpzcw==")
    expect(seen[0]?.host).toBe("one.test")
    await expect(call(guarded, "three.test")).rejects.toMatchObject({
      code: "ERR_TLS_CERT_ALTNAME_INVALID",
    })
    await expect(call(guarded, "one.test", {})).rejects.toThrow(
      "self signed certificate"
    )
  })

  it("is never asked for when its address is refused", async () => {
    heads.length = 0
    for (const address of ["169.254.169.254", "64:ff9b::a9fe:a9fe", "::"]) {
      expect(await refusal(call(through(address)))).toBe("blocked_address")
    }
    expect(heads).toEqual([])
  })

  it.each([
    ["407 Proxy Authentication Required", "status_407"],
    ["403 Forbidden", "status_403"],
    ["502 Bad Gateway", "status_502"],
  ])("fails as the proxy's error when it answers %s", async (status, want) => {
    answerWith = status
    try {
      expect(await failure(call(through("203.0.113.10")))).toBe(want)
    } finally {
      answerWith = undefined
    }
  })

  it("fails as the proxy's error when it is down or the name is unknown", async () => {
    const down = through("203.0.113.10", "", "http://127.0.0.1:1")
    expect(await failure(call(down))).toBe("no_answer")
    const unknown = providerFetch(
      { base_url: configured },
      () => Promise.reject(new Error("ENOTFOUND")),
      outboundProxy(proxyUrl, "")
    )
    expect(await failure(call(unknown))).toBe("lookup")
  })

  it("reports the proxy as the reason of a failed model call", async () => {
    configureProxy(outboundProxy("http://127.0.0.1:1", ""))
    try {
      const session = createAnthropicSession(
        settings({ base_url: "https://203.0.113.10" }),
        start(),
        signal,
        { env: freshEnv() }
      )
      const error: unknown = await session
        .next(undefined, io())
        .catch((e: unknown) => e)
      expect(error).toMatchObject({
        failure: "provider_error",
        reason: "proxy_failed",
        reasonDetail: "no_answer",
      })
    } finally {
      configureProxy(undefined)
    }
  })

  it("is reached directly on loopback, or when its name or address is listed", async () => {
    heads.length = 0
    const url = `http://llm.example.com:${String(server.port)}/metadata`
    const direct = providerFetch(
      { base_url: configured },
      resolvesTo("127.0.0.1"),
      outboundProxy(proxyUrl, "")
    )
    expect((await direct(url)).status).toBe(200)
    expect(heads).toEqual([])
    const at = (address: string) => ({
      address,
      family: address.includes(":") ? 6 : 4,
    })
    for (const [bypass, host, address, want] of [
      ["private", "llm.corp", "10.0.0.5", true],
      ["private", "llm.corp", "fc00::1", true],
      ["", "llm.corp", "10.0.0.5", false],
      ["private", "llm.corp", "8.8.8.8", false],
      ["8.8.8.0/24", "llm.corp", "8.8.8.8", true],
      ["*.example.com", "llm.example.com.", "8.8.8.8", true],
      ["*.example.com", "example.com", "8.8.8.8", false],
      ["example.com", "example.com", "8.8.8.8", true],
      ["example.com", "llm.example.com", "8.8.8.8", false],
    ] as const) {
      expect(outboundProxy(proxyUrl, bypass).bypasses(host, at(address))).toBe(
        want
      )
    }
  })
})

describe("a provider that redirects", () => {
  it("to 169.254.169.254 is refused by both providers' calls and by the model list", async () => {
    const baseUrl = `http://127.0.0.1:${String(server.port)}`
    for (const create of [createAnthropicSession, createOpenAISession]) {
      seen.length = 0
      const session = create(settings({ base_url: baseUrl }), start(), signal, {
        env: freshEnv(),
      })
      const error: unknown = await session
        .next(undefined, io())
        .catch((e: unknown) => e)
      expect(error).toBeInstanceOf(CallError)
      expect(error).toMatchObject({
        failure: "provider_error",
        reason: "request_refused",
        reasonDetail: "redirect",
      })
      expect(seen).toHaveLength(1)
    }
    for (const provider of ["anthropic", "openai"] as const) {
      seen.length = 0
      const report = await listModels(
        {
          id: "r1",
          provider,
          base_url: baseUrl,
          private_networks: null,
          api_key: "sk-test-secret",
          timeout_seconds: 5,
        },
        signal
      )
      expect(report).toEqual({ id: "r1", failure: "unreachable" })
      expect(seen).toHaveLength(1)
    }
  })
})
