import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import {
  agentName,
  connectPrompt,
  disconnectLabel,
  disconnectTitle,
  modeLabel,
} from "@/connected-agents/rows"
import { fixture } from "@/test/api-fixtures"

import {
  agentLink,
  agentRefPath,
  findAgent,
  parseAgentRef,
  type AgentRef,
} from "./agent-ref"
import { connectClients, isNewConnection } from "./connect-clients"
import {
  costText,
  presenceLabel,
  scopeLine,
  statCells,
  type Stats,
} from "./stats"

const grantId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const accountId = "0a1b2c3d-0000-4000-8000-0000000000b1"

const observer = {
  enabled: true,
  provider: "anthropic",
  model: "claude",
  runtime: "sidecar" as const,
  scope: "you" as const,
  last_7_days: {
    runs: 0,
    failed: 0,
    cost_usd: 0,
    unpriced_runs: 0,
    median_queue_wait_seconds: null,
  },
}
const connected = fixture(componentSchemas.AgentConnectedList, {
  connected: [{ grant_id: grantId, client_name: "Claude Code" }],
}).connected
const serviceAccounts = fixture(componentSchemas.AgentServiceAccountList, {
  service_accounts: [{ id: accountId, name: "ci-bot" }],
}).service_accounts

const sources = { observer, connected, serviceAccounts }

describe("agent references", () => {
  it.each<[AgentRef, string]>([
    [{ kind: "observer" }, "observer"],
    [{ kind: "mcp", id: grantId }, `mcp-${grantId}`],
    [{ kind: "service_account", id: accountId }, `sa-${accountId}`],
  ])("writes %j as %s and reads it back", (ref, path) => {
    expect(agentRefPath(ref)).toBe(path)
    expect(parseAgentRef(path)).toEqual(ref)
    expect(agentLink(ref)).toEqual({
      to: "/agents/$agentRef",
      params: { agentRef: path },
    })
  })

  it.each([
    "",
    "Observer",
    "mcp-",
    "sa-",
    "mcp-a/b",
    `sa-${"x".repeat(65)}`,
    "user-123",
  ])("refuses %j", (text) => {
    expect(parseAgentRef(text)).toBeNull()
  })

  it("finds each kind of agent in the lists", () => {
    expect(findAgent({ kind: "observer" }, sources)).toEqual({
      kind: "observer",
      row: observer,
    })
    expect(findAgent({ kind: "mcp", id: grantId }, sources)).toMatchObject({
      kind: "mcp",
      row: { client_name: "Claude Code" },
    })
    expect(
      findAgent({ kind: "service_account", id: accountId }, sources)
    ).toMatchObject({ kind: "service_account", row: { name: "ci-bot" } })
  })

  it.each<AgentRef>([
    { kind: "mcp", id: "missing" },
    { kind: "service_account", id: "missing" },
  ])("finds nothing for an unknown %j", (ref) => {
    expect(findAgent(ref, sources)).toBeNull()
  })

  it.each<AgentRef>([
    { kind: "observer" },
    { kind: "mcp", id: grantId },
    { kind: "service_account", id: accountId },
  ])("waits while the list for %j is not loaded", (ref) => {
    expect(findAgent(ref, {})).toBeUndefined()
  })
})

describe("agent stats", () => {
  it.each([
    [null, "Not priced"],
    [0, "$0.00"],
    [0.004, "<$0.01"],
    [0.01, "$0.01"],
    [12.345, "$12.35"],
  ])("prices %s as %s", (cost, text) => {
    expect(costText(cost)).toBe(text)
  })

  const stats: Stats = {
    runs: 12,
    failed: 2,
    cost_usd: 1.5,
    unpriced_runs: 0,
    median_queue_wait_seconds: 42,
  }

  it("lists runs, failures, cost and median wait", () => {
    expect(statCells(stats)).toEqual([
      { label: "Runs", value: "12" },
      { label: "Failed", value: "2" },
      { label: "Cost", value: "$1.50", note: undefined },
      { label: "Median wait", value: "42 s" },
    ])
  })

  it("lists nothing without stats", () => {
    expect(statCells(null)).toEqual([])
  })

  it.each([
    [1, "at least $1.50", "1 run without usage"],
    [3, "at least $1.50", "3 runs without usage"],
  ])(
    "marks the cost a floor when %i runs have no usage",
    (runs, value, note) => {
      expect(statCells({ ...stats, unpriced_runs: runs })[2]).toEqual({
        label: "Cost",
        value,
        note,
      })
    }
  )

  it("does not call an unknown cost a floor", () => {
    expect(
      statCells({ ...stats, cost_usd: null, unpriced_runs: 2 })[2]?.value
    ).toBe("Not priced")
  })

  it.each([
    [null, "No runs"],
    [59.4, "59 s"],
    [90, "2 min"],
    [3599, "1 h"],
    [7200, "2 h"],
  ])("writes a median wait of %s seconds as %s", (seconds, text) => {
    expect(
      statCells({ ...stats, median_queue_wait_seconds: seconds })[3]?.value
    ).toBe(text)
  })

  it.each([
    ["workspace", "Last 7 days, everyone"],
    ["you", "Last 7 days, yours"],
  ] as const)("names the %s scope", (scope, text) => {
    expect(scopeLine(scope)).toBe(text)
  })

  const now = Date.parse("2026-12-04T12:00:00Z")

  it.each([
    ["working", null, "Working"],
    ["listening", null, "Listening"],
    ["offline", null, "Never seen"],
    ["offline", "2026-12-04T11:55:00Z", "Offline, last seen 5 min ago"],
    ["offline", "2026-12-03T12:00:00Z", "Offline, last seen yesterday"],
  ] as const)("says %s last seen %s as %s", (presence, seen, text) => {
    expect(presenceLabel(presence, seen, now)).toBe(text)
  })
})

describe("connecting a client", () => {
  it("offers Claude Code with its OAuth command", () => {
    expect(connectClients[0].label).toBe("Claude Code")
    expect(
      connectClients[0].snippet("https://observebase.example.com/mcp")
    ).toBe(
      "claude mcp add --transport http observebase https://observebase.example.com/mcp"
    )
  })

  it.each([
    [[], [], null],
    [["a"], ["a"], null],
    [["a"], ["a", "b"], "b"],
    [["a", "b"], ["b"], null],
  ])("finds a new connection from %j to %j", (before, after, added) => {
    expect(isNewConnection(before, after)).toBe(added)
  })
})

describe("connected agent rows", () => {
  const grant = fixture(componentSchemas.ConnectedAgent, {
    client: { name: "Claude Code" },
    user: { name: "Grace Hopper" },
  })

  it("labels modes", () => {
    expect(modeLabel("direct")).toBe("Direct")
    expect(modeLabel("propose")).toBe("Propose")
  })

  it("names an unnamed client", () => {
    expect(agentName(null)).toBe("Unnamed MCP client")
    expect(disconnectTitle(null)).toBe("Disconnect Unnamed MCP client?")
    expect(disconnectTitle("Cursor")).toBe("Disconnect Cursor?")
  })

  it.each([
    ["mine", "Disconnect Claude Code"],
    ["all", "Disconnect Claude Code of Grace Hopper"],
  ] as const)("labels the disconnect for %s grants", (scope, label) => {
    expect(disconnectLabel(grant, scope)).toBe(label)
  })

  it.each([
    [0, "none"],
    [1, "another"],
  ])("prompts for an agent after %i connections", (count, prompt) => {
    expect(connectPrompt(count)).toBe(prompt)
  })
})
