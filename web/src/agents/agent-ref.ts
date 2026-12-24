import type { ConnectedRow, ObserverAgent, ServiceAccountRow } from "./queries"

export type AgentRef =
  | { kind: "observer" }
  | { kind: "mcp"; id: string }
  | { kind: "service_account"; id: string }

export type FoundAgent =
  | { kind: "observer"; row: ObserverAgent }
  | { kind: "mcp"; row: ConnectedRow }
  | { kind: "service_account"; row: ServiceAccountRow }

const mcpPrefix = "mcp-"
const accountPrefix = "sa-"
const idPattern = /^[A-Za-z0-9_-]{1,64}$/

export function agentRefPath(ref: AgentRef): string {
  switch (ref.kind) {
    case "observer":
      return "observer"
    case "mcp":
      return `${mcpPrefix}${ref.id}`
    case "service_account":
      return `${accountPrefix}${ref.id}`
  }
}

export function agentLink(ref: AgentRef) {
  return {
    to: "/agents/$agentRef",
    params: { agentRef: agentRefPath(ref) },
  } as const
}

export function parseAgentRef(text: string): AgentRef | null {
  if (text === "observer") return { kind: "observer" }
  if (text.startsWith(mcpPrefix)) {
    const id = text.slice(mcpPrefix.length)
    return idPattern.test(id) ? { kind: "mcp", id } : null
  }
  if (text.startsWith(accountPrefix)) {
    const id = text.slice(accountPrefix.length)
    return idPattern.test(id) ? { kind: "service_account", id } : null
  }
  return null
}

export type AgentSources = {
  observer?: ObserverAgent | undefined
  connected?: readonly ConnectedRow[] | undefined
  serviceAccounts?: readonly ServiceAccountRow[] | undefined
}

export function findAgent(
  ref: AgentRef,
  sources: AgentSources
): FoundAgent | null | undefined {
  switch (ref.kind) {
    case "observer":
      return sources.observer === undefined
        ? undefined
        : { kind: "observer", row: sources.observer }
    case "mcp": {
      if (sources.connected === undefined) return undefined
      const row = sources.connected.find((item) => item.grant_id === ref.id)
      return row === undefined ? null : { kind: "mcp", row }
    }
    case "service_account": {
      if (sources.serviceAccounts === undefined) return undefined
      const row = sources.serviceAccounts.find((item) => item.id === ref.id)
      return row === undefined ? null : { kind: "service_account", row }
    }
  }
}
