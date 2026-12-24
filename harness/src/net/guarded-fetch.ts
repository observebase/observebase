import { lookup } from "node:dns/promises"
import { isIP } from "node:net"
import { checkServerIdentity } from "node:tls"
import {
  type Address,
  blockListOf,
  isIn,
  neverDialed,
  notPublic,
} from "./addresses"
import { configuredProxy, type OutboundProxy, ProxyFailed } from "./proxy"

export type Refusal = "blocked_address" | "redirect"

export class RefusedRequest extends Error {
  readonly refusal: Refusal

  constructor(refusal: Refusal) {
    super(`request refused: ${refusal}`)
    this.name = "RefusedRequest"
    this.refusal = refusal
  }
}

export type Resolve = (host: string) => Promise<Address[]>

export type ProviderAddress = {
  base_url: string
  private_networks?: string[] | null
}

const never = blockListOf(neverDialed)
const reserved = blockListOf(notPublic)

function refusalFor(provider: ProviderAddress): (address: Address) => boolean {
  if (provider.base_url === "") {
    return (address) => isIn(never, address) || isIn(reserved, address)
  }
  const listed = provider.private_networks
  if (listed === undefined || listed === null) {
    return (address) => isIn(never, address)
  }
  const allowed = blockListOf(listed)
  return (address) =>
    isIn(never, address) || (isIn(reserved, address) && !isIn(allowed, address))
}

const resolveIPv4First: Resolve = (host) =>
  lookup(host, { all: true, order: "ipv4first" })

function untilAborted<T>(
  work: Promise<T>,
  signal: AbortSignal | null | undefined
): Promise<T> {
  if (signal === null || signal === undefined) {
    return work
  }
  return new Promise((resolve, reject) => {
    signal.throwIfAborted()
    const stop = (): void => {
      const reason: unknown = signal.reason
      reject(reason instanceof Error ? reason : new Error("aborted"))
    }
    signal.addEventListener("abort", stop, { once: true })
    void work.then(resolve, reject).finally(() => {
      signal.removeEventListener("abort", stop)
    })
  })
}

function connectTo(
  { address, family }: Address,
  url: URL,
  host: string,
  init: BunFetchRequestInit
): Promise<Response> {
  const target = new URL(url)
  target.hostname = family === 6 ? `[${address}]` : address
  const headers = new Headers(init.headers)
  headers.set("host", url.host)
  return fetch(target, {
    ...init,
    headers,
    redirect: "manual",
    ...(isIP(host) === 0
      ? { tls: { ...init.tls, serverName: host.replace(/\.$/, "") } }
      : {}),
  })
}

async function connectThrough(
  proxy: OutboundProxy,
  address: Address,
  url: URL,
  host: string,
  init: BunFetchRequestInit
): Promise<Response> {
  let reachedTheTarget = url.protocol === "http:"
  const response = await connectTo(address, url, host, {
    ...init,
    proxy: proxy.url,
    keepalive: false,
    tls: {
      ...init.tls,
      checkServerIdentity: (_, certificate) => {
        reachedTheTarget = true
        return checkServerIdentity(host.replace(/\.$/, ""), certificate)
      },
    },
  }).catch((error: unknown) => {
    throw neverConnected(error) ? new ProxyFailed("no_answer") : error
  })
  if (response.status === 407 || !reachedTheTarget) {
    await response.body?.cancel()
    throw new ProxyFailed(`status_${String(response.status)}`)
  }
  return response
}

const neverConnectedCodes = new Set(["ConnectionRefused", "FailedToOpenSocket"])

function neverConnected(error: unknown): boolean {
  return (
    error instanceof Error &&
    "code" in error &&
    typeof error.code === "string" &&
    neverConnectedCodes.has(error.code)
  )
}

async function connectToFirst(
  addresses: Address[],
  connect: (address: Address) => Promise<Response>
): Promise<Response> {
  let failure: unknown = new RefusedRequest("blocked_address")
  for (const address of addresses) {
    try {
      return await connect(address)
    } catch (error) {
      if (!neverConnected(error)) {
        throw error
      }
      failure = error
    }
  }
  throw failure
}

export function providerFetch(
  provider: ProviderAddress,
  resolve: Resolve = resolveIPv4First,
  proxy: OutboundProxy | undefined = configuredProxy()
): typeof fetch {
  const refused = refusalFor(provider)
  const guarded = async (
    input: string | URL | Request,
    init: BunFetchRequestInit = {}
  ): Promise<Response> => {
    if (input instanceof Request) {
      throw new TypeError("a guarded fetch takes a URL")
    }
    const url = new URL(input)
    const host = url.hostname.replace(/^\[|\]$/g, "")
    const lookup = resolve(host).catch((error: unknown) => {
      throw proxy === undefined ? error : new ProxyFailed("lookup")
    })
    const addresses = await untilAborted(lookup, init.signal)
    const response = await connectToFirst(
      addresses.filter((address) => !refused(address)),
      (address) =>
        proxy === undefined || proxy.bypasses(host, address)
          ? connectTo(address, url, host, init)
          : connectThrough(proxy, address, url, host, init)
    )
    if (response.status >= 300 && response.status < 400) {
      await response.body?.cancel()
      throw new RefusedRequest("redirect")
    }
    return response
  }
  return Object.assign(guarded, { preconnect: () => undefined })
}
