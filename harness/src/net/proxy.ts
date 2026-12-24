import { type Address, blockListOf, isIn, notPublic } from "./addresses"

export class ProxyFailed extends Error {
  readonly detail: string

  constructor(detail: string) {
    super(`the outbound proxy failed: ${detail}`)
    this.name = "ProxyFailed"
    this.detail = detail
  }
}

export type OutboundProxy = {
  url: string
  bypasses: (host: string, address: Address) => boolean
}

const loopback = ["127.0.0.0/8", "::1/128"]

export function outboundProxy(url: string, bypass: string): OutboundProxy {
  const entries = bypass.split(",").filter((entry) => entry !== "")
  const direct = blockListOf([
    ...loopback,
    ...entries.filter((entry) => entry.includes("/")),
    ...(entries.includes("private") ? notPublic : []),
  ])
  const listed = (host: string): boolean =>
    entries.some((entry) =>
      entry.startsWith("*.") ? host.endsWith(entry.slice(1)) : host === entry
    )
  return {
    url,
    bypasses: (host, address) =>
      isIn(direct, address) || listed(host.replace(/\.$/, "")),
  }
}

let configured: OutboundProxy | undefined

export function configureProxy(proxy: OutboundProxy | undefined): void {
  configured = proxy
}

export const configuredProxy = (): OutboundProxy | undefined => configured
